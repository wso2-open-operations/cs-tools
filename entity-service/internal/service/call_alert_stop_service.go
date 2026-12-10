// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// CallAlertStopService stops a running call alert by hand: a case's or an
// incident's chain, an SME Git issue's calls, or an alert email's ladder.
// It records who stopped what and why, and publishes paging.stop_requested
// on the main topic for csm-notification-service to act on.
type CallAlertStopService interface {
	// Permission reports whether the caller may stop call alerts.
	Permission(ctx context.Context) (domain.CallAlertStopPermission, error)
	// Stop records and publishes one stop.
	Stop(ctx context.Context, req domain.CallAlertStopRequest) (domain.CallAlertStop, error)
}

type callAlertStopService struct {
	paging    repository.PagingChainRepository
	stops     repository.CallAlertStopRepository
	access    AccessService
	publisher EventPublisherService
	// adminRoles is AUTH_ADMIN_ROLES: a token holding one is a portal admin
	// even without the stored admin role, as on the rota access tab.
	adminRoles []string
	now        func() time.Time
}

// NewCallAlertStopService constructs the service; a nil publisher makes
// every stop a 503 (nothing could reach the calls).
func NewCallAlertStopService(paging repository.PagingChainRepository, stops repository.CallAlertStopRepository,
	access AccessService, publisher EventPublisherService, adminRoles []string) CallAlertStopService {
	return &callAlertStopService{paging: paging, stops: stops, access: access, publisher: publisher,
		adminRoles: adminRoles, now: time.Now}
}

// callAlertStopReasonMax bounds the reason; it is shown on a Chat card.
const callAlertStopReasonMax = 500

// callAlertStopTargetMax is call_alert_stop.target_id's length.
const callAlertStopTargetMax = 300

// gitIssueTarget is owner/repo#number, as the SME Git issue calls key it.
var gitIssueTarget = regexp.MustCompile(`^[a-z0-9_.-]+/[a-z0-9_.-]+#[1-9][0-9]{0,9}$`)

// canStopCalls is who may stop a call alert by hand: a portal admin, a rota
// admin of any family (CRE, SRE, SME), and the CRE head or CS head. A team
// lead may not: a stop silences the calls for everyone.
func (a pagingAuthority) canStopCalls() bool {
	return a.portalAdmin || a.creRotaAdmin || a.sreRotaAdmin || a.smeRotaAdmin || a.head
}

// caller is the signed-in person and whether they may stop calls.
func (s *callAlertStopService) caller(ctx context.Context) (string, bool, error) {
	if err := RequireInternalCaller(ctx, s.access, "call alerts can only be stopped by internal staff"); err != nil {
		return "", false, err
	}
	id := auth.IdentityFromContext(ctx)
	email := id.UserEmail
	if email == "" {
		return "", false, &apierror.ForbiddenError{Msg: "stopping call alerts needs a user token, not a service credential"}
	}
	if holdsAnyRole(id.Roles, s.adminRoles) {
		return email, true, nil
	}
	c, err := s.paging.CallerAuthority(ctx, email)
	if err != nil {
		return "", false, err
	}
	return email, authorityOf(c).canStopCalls(), nil
}

// Permission implements CallAlertStopService.
func (s *callAlertStopService) Permission(ctx context.Context) (domain.CallAlertStopPermission, error) {
	_, ok, err := s.caller(ctx)
	if err != nil {
		return domain.CallAlertStopPermission{}, err
	}
	return domain.CallAlertStopPermission{CanStop: ok}, nil
}

// Stop implements CallAlertStopService.
func (s *callAlertStopService) Stop(ctx context.Context, req domain.CallAlertStopRequest) (domain.CallAlertStop, error) {
	target, err := normalizeStopTarget(req.TargetType, req.TargetID)
	if err != nil {
		return domain.CallAlertStop{}, err
	}
	reason, err := normalizeStopReason(req.Reason)
	if err != nil {
		return domain.CallAlertStop{}, err
	}
	email, ok, err := s.caller(ctx)
	if err != nil {
		return domain.CallAlertStop{}, err
	}
	if !ok {
		return domain.CallAlertStop{}, &apierror.ForbiddenError{
			Msg: "only a portal admin, a CRE, SRE or SME rota admin, or the CRE or CS head can stop call alerts"}
	}
	if s.publisher == nil {
		return domain.CallAlertStop{}, &apierror.ServiceUnavailableError{Msg: "call alerts cannot be stopped on this deployment"}
	}
	at := s.now().UTC()
	stop, name, err := s.stops.Create(ctx, repository.CallAlertStopRow{
		TargetType: req.TargetType, TargetID: target, Reason: reason, RequestedBy: email, RequestedOn: at,
	})
	if err != nil {
		return domain.CallAlertStop{}, err
	}
	if name == "" || strings.Contains(name, "@") {
		// The name goes on a Chat card and a case note: never an email.
		name = "someone"
	}
	payload, err := json.Marshal(events.PagingStopRequestedPayload{
		TargetType: req.TargetType, TargetID: target, Reason: reason,
		// Nanoseconds: the notification service compares it with when a
		// chain or page started, so a whole second would blur the cutoff.
		RequestedBy: name, RequestedAt: at.Format(time.RFC3339Nano),
	})
	if err != nil {
		return domain.CallAlertStop{}, fmt.Errorf("marshal stop request: %w", err)
	}
	if err := s.publisher.Publish(ctx, events.TypePagingStopRequested, target, payload); err != nil {
		slog.ErrorContext(ctx, "call alert stop: publish failed; nothing was stopped",
			"stopId", stop.ID, "targetType", req.TargetType)
		return domain.CallAlertStop{}, &apierror.ServiceUnavailableError{Msg: "the stop could not be sent; the calls go on. Try again."}
	}
	if err := s.stops.MarkPublished(ctx, stop.ID, s.now().UTC()); err != nil {
		// The stop went out; only the audit row's mark is missing.
		slog.WarnContext(ctx, "call alert stop: published, but the audit row was not marked", "stopId", stop.ID)
	}
	slog.InfoContext(ctx, "call alert stop requested", "stopId", stop.ID, "targetType", req.TargetType)
	stop.Status = domain.CallAlertStopSent
	return stop, nil
}

// normalizeStopTarget checks the target and returns its id as stored and
// published: a UUID for a case or incident, owner/repo#n in lower case for a
// Git issue, the trimmed rule name for an alert email.
func normalizeStopTarget(targetType, targetID string) (string, error) {
	id := strings.TrimSpace(targetID)
	switch targetType {
	case events.StopTargetCase, events.StopTargetIncident:
		// A fixed message: validateUUIDs echoes the value, and a stray value
		// (an email pasted into the field) would reach the error log.
		if !validate.IsUUID(id) {
			return "", &apierror.ValidationError{Msg: "targetId must be a UUID"}
		}
		return strings.ToLower(id), nil
	case events.StopTargetGitIssue:
		id = strings.ToLower(id)
		// call_alert_stop.target_id is VARCHAR(300); the pattern is ASCII only.
		if len(id) > callAlertStopTargetMax || !gitIssueTarget.MatchString(id) {
			return "", &apierror.ValidationError{Msg: "targetId must be a Git issue as owner/repository#number"}
		}
		return id, nil
	case events.StopTargetMailAlert:
		if id == "" || utf8.RuneCountInString(id) > 200 || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			return "", &apierror.ValidationError{Msg: "targetId must be the alert-email rule name"}
		}
		return id, nil
	default:
		return "", &apierror.ValidationError{Msg: "targetType must be case, incident, git_issue or mail_alert"}
	}
}

// normalizeStopReason trims the reason and requires one: the calls stop for
// everyone, so the room and the case note say why.
func normalizeStopReason(reason string) (string, error) {
	r := strings.Join(strings.FieldsFunc(reason, func(c rune) bool { return unicode.IsControl(c) }), " ")
	r = strings.TrimSpace(r)
	switch n := utf8.RuneCountInString(r); {
	case n < 3:
		return "", &apierror.ValidationError{Msg: "a reason of at least 3 characters is required"}
	case n > callAlertStopReasonMax:
		return "", &apierror.ValidationError{Msg: fmt.Sprintf("the reason is at most %d characters", callAlertStopReasonMax)}
	}
	return r, nil
}
