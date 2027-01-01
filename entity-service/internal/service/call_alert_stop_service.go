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
)

// CallAlertStopService stops a running call alert by hand: a case's or an
// incident's chain, an SME Git issue's calls, or an alert email's ladder.
// It records who stopped what and why, and publishes paging.stop_requested
// on the main topic for csm-notification-service to act on.
type CallAlertStopService interface {
	// Permission reports whether the caller may stop call alerts of
	// targetType (case, incident, git_issue, mail_alert), or of any target
	// when targetType is empty.
	Permission(ctx context.Context, targetType string) (domain.CallAlertStopPermission, error)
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

// canStopCalls is who may stop a call alert by hand, per target. The portal
// admin and the CRE head and CS head may stop any. Otherwise only the rota
// admin of the family whose calls they are: CRE for a case, SRE for an
// incident. A case's calls may also be stopped by the Americas Team Lead, who
// covers CRE through the night with nobody else there to do it. A Git issue's
// or an alert email's calls take a rota admin of any family (CRE, SRE, SME),
// and no target named (the question "may this person stop anything?") any of
// the people above. No other team lead may: a stop silences the calls for
// everyone.
func (a pagingAuthority) canStopCalls(targetType string) bool {
	if a.portalAdmin || a.head {
		return true
	}
	anyRotaAdmin := a.creRotaAdmin || a.sreRotaAdmin || a.smeRotaAdmin
	switch targetType {
	case events.StopTargetCase:
		return a.creRotaAdmin || a.americasLead
	case events.StopTargetIncident:
		return a.sreRotaAdmin
	case "":
		return anyRotaAdmin || a.americasLead
	default:
		return anyRotaAdmin
	}
}

// stopRefusal is the 403 for a caller who may not stop targetType's calls.
func stopRefusal(targetType, verb string) error {
	switch targetType {
	case events.StopTargetCase:
		return &apierror.ForbiddenError{Msg: "only a portal admin, a CRE rota admin, the Americas Team Lead, or the CRE or CS head can " + verb + " a case's call alerts"}
	case events.StopTargetIncident:
		return &apierror.ForbiddenError{Msg: "only a portal admin, an SRE rota admin, or the CRE or CS head can " + verb + " an incident's call alerts"}
	default:
		return &apierror.ForbiddenError{Msg: "only a portal admin, a CRE, SRE or SME rota admin, or the CRE or CS head can " + verb + " call alerts"}
	}
}

// caller is the signed-in person and what they may stop.
func (s *callAlertStopService) caller(ctx context.Context) (string, pagingAuthority, error) {
	return stopCallsCaller(ctx, s.access, s.paging, s.adminRoles, "call alerts can only be stopped by internal staff")
}

// stopCallsCaller is the signed-in person and their paging authority, whose
// canStopCalls also decides who sees the Call alerts tab. A token holding an
// AUTH_ADMIN_ROLES role (adminRoles) is a portal admin, as on the rota access
// tab. internalMsg is the refusal for a caller who is not internal staff.
func stopCallsCaller(ctx context.Context, access AccessService, paging repository.PagingChainRepository, adminRoles []string, internalMsg string) (string, pagingAuthority, error) {
	if err := RequireInternalCaller(ctx, access, internalMsg); err != nil {
		return "", pagingAuthority{}, err
	}
	id := auth.IdentityFromContext(ctx)
	email := id.UserEmail
	if email == "" {
		return "", pagingAuthority{}, &apierror.ForbiddenError{Msg: "call alerts need a user token, not a service credential"}
	}
	if holdsAnyRole(id.Roles, adminRoles) {
		return email, pagingAuthority{portalAdmin: true, leadOf: map[string]bool{}, headOf: map[string]bool{}}, nil
	}
	c, err := paging.CallerAuthority(ctx, email)
	if err != nil {
		return "", pagingAuthority{}, err
	}
	return email, authorityOf(c), nil
}

// Permission implements CallAlertStopService.
func (s *callAlertStopService) Permission(ctx context.Context, targetType string) (domain.CallAlertStopPermission, error) {
	switch targetType {
	case "", events.StopTargetCase, events.StopTargetIncident, events.StopTargetGitIssue, events.StopTargetMailAlert:
	default:
		return domain.CallAlertStopPermission{}, &apierror.ValidationError{Msg: "targetType must be case, incident, git_issue or mail_alert"}
	}
	_, a, err := s.caller(ctx)
	if err != nil {
		return domain.CallAlertStopPermission{}, err
	}
	return domain.CallAlertStopPermission{CanStop: a.canStopCalls(targetType)}, nil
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
	email, a, err := s.caller(ctx)
	if err != nil {
		return domain.CallAlertStop{}, err
	}
	if !a.canStopCalls(req.TargetType) {
		return domain.CallAlertStop{}, stopRefusal(req.TargetType, "stop")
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
	// The stop request is committed, so the publish and its mark outlive a
	// caller that has gone: without the publish the calls go on.
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishStopRequestedTimeout)
	defer cancel()
	if err := s.publisher.Publish(pubCtx, events.TypePagingStopRequested, target, payload); err != nil {
		slog.ErrorContext(ctx, "call alert stop: publish failed; nothing was stopped",
			"stopId", stop.ID, "targetType", req.TargetType)
		return domain.CallAlertStop{}, &apierror.ServiceUnavailableError{Msg: "the stop could not be sent; the calls go on. Try again."}
	}
	if err := s.stops.MarkPublished(pubCtx, stop.ID, s.now().UTC()); err != nil {
		// The stop went out; only the audit row's mark is missing.
		slog.WarnContext(ctx, "call alert stop: published, but the audit row was not marked", "stopId", stop.ID)
	}
	slog.InfoContext(ctx, "call alert stop requested", "stopId", stop.ID, "targetType", req.TargetType)
	stop.Status = domain.CallAlertStopSent
	return stop, nil
}

// publishStopRequestedTimeout bounds the paging stop publish and the audit
// row's mark.
const publishStopRequestedTimeout = 5 * time.Second

// normalizeStopTarget checks the target and returns its id as stored and
// published: a UUID for a case or incident, owner/repo#n in lower case for a
// Git issue, the trimmed rule name for an alert email.
func normalizeStopTarget(targetType, targetID string) (string, error) {
	id := strings.TrimSpace(targetID)
	switch targetType {
	case events.StopTargetCase, events.StopTargetIncident:
		// validateUUIDs echoes the value in its message, and a stray value
		// (an email pasted into the field) would reach the error log, so its
		// error is swapped for a fixed one.
		if validateUUIDs("targetId", []string{id}) != nil {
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
