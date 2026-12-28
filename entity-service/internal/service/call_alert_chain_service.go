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
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// CallAlertChainService backs the portal's Call alerts tab: the call chains
// csm-notification-service runs for a case or an incident.
type CallAlertChainService interface {
	// Put stores a chain snapshot; a service credential only.
	Put(ctx context.Context, chainID string, report domain.CallAlertChainReport) error
	// List returns a case's or an incident's chains, newest first, to the
	// people who may stop calls.
	List(ctx context.Context, targetType, targetID string) (domain.CallAlertChainList, error)
}

type callAlertChainService struct {
	paging repository.PagingChainRepository
	chains repository.CallAlertChainRepository
	access AccessService
	// adminRoles is AUTH_ADMIN_ROLES, as on the stop service: who may stop
	// calls may read them.
	adminRoles []string
}

// NewCallAlertChainService constructs the service.
func NewCallAlertChainService(paging repository.PagingChainRepository, chains repository.CallAlertChainRepository,
	access AccessService, adminRoles []string) CallAlertChainService {
	return &callAlertChainService{paging: paging, chains: chains, access: access, adminRoles: adminRoles}
}

// Bounds on a snapshot. A chain has at most five levels; these leave room.
const (
	callAlertChainMaxLevels = 10
	// A level can plan many calls (17 people, 3 attempts each is 51); the
	// sender trims a level past this and says so with MORE_CALLS_NOT_SHOWN.
	callAlertChainMaxCalls    = 200
	callAlertChainMaxIssues   = 50
	callAlertChainListLimit   = 10
	callAlertChainNameMax     = 200
	callAlertChainTextMax     = 100
	callAlertChainEndMax      = 600
	callAlertChainMaxAttempts = 20
)

var (
	chainIDPattern    = regexp.MustCompile(`^(CRE|SRE):(case|incident):[0-9a-f-]{36}:[0-9]{1,13}$`)
	chainLevelPattern = regexp.MustCompile(`^L[0-9]$`)
	chainIssuePattern = regexp.MustCompile(`^[A-Z_]{1,40}$`)
	chainStatuses     = map[string]bool{"running": true, "acknowledged": true, "stopped": true, "ended": true, "finished": true}
	chainOutcomes     = map[string]bool{"scheduled": true, "called": true, "posted": true, "failed": true, "cancelled": true}
	chainChannels     = map[string]bool{"": true, "call": true, "chat": true, "both": true, "log": true}
)

// Put implements CallAlertChainService.
func (s *callAlertChainService) Put(ctx context.Context, chainID string, r domain.CallAlertChainReport) error {
	if err := RequireInternalCaller(ctx, s.access, "call alert chains are reported by internal services only"); err != nil {
		return err
	}
	if auth.IdentityFromContext(ctx).UserEmail != "" {
		return &apierror.ForbiddenError{Msg: "call alert chains are reported by a service credential, not a user"}
	}
	r.TargetID = strings.ToLower(strings.TrimSpace(r.TargetID))
	if err := validateChainReport(chainID, &r); err != nil {
		return err
	}
	row := repository.CallAlertChainRow{
		ChainID: chainID, TargetType: r.TargetType, TargetID: r.TargetID, Ladder: r.Ladder,
		Status: r.Status, EndReason: r.EndReason, StartedOn: r.StartedAt.UTC(), ReportedOn: r.ReportedAt.UTC(), Snapshot: r,
	}
	if r.Status != "running" {
		end := r.ReportedAt.UTC()
		if r.EndedAt != nil {
			end = r.EndedAt.UTC()
		}
		row.EndedOn = &end
		row.Snapshot.EndedAt = &end
		row.Snapshot.NextAt = nil
	}
	return s.chains.Upsert(ctx, row)
}

// validateChainReport checks a snapshot and tidies its free text.
func validateChainReport(chainID string, r *domain.CallAlertChainReport) error {
	bad := func(msg string) error { return &apierror.ValidationError{Msg: msg} }
	if r.TargetType != "case" && r.TargetType != "incident" {
		return bad("targetType must be case or incident")
	}
	if err := validateUUIDs("targetId", []string{r.TargetID}); err != nil {
		return err
	}
	if r.Ladder != "CRE" && r.Ladder != "SRE" {
		return bad("ladder must be CRE or SRE")
	}
	if r.StartedAt.IsZero() || r.ReportedAt.IsZero() {
		return bad("startedAt and reportedAt are required")
	}
	// The start is in milliseconds, so two chains started within one second
	// keep their own rows; whole seconds are still taken from an older sender.
	prefix := fmt.Sprintf("%s:%s:%s:", r.Ladder, r.TargetType, r.TargetID)
	if !chainIDPattern.MatchString(chainID) ||
		(chainID != prefix+strconv.FormatInt(r.StartedAt.UnixMilli(), 10) &&
			chainID != prefix+strconv.FormatInt(r.StartedAt.Unix(), 10)) {
		return bad("the chain id must be <ladder>:<targetType>:<targetId>:<startedAt as Unix milliseconds>")
	}
	if !chainStatuses[r.Status] {
		return bad("status must be running, acknowledged, stopped, ended or finished")
	}
	if r.Status == "running" && r.EndedAt != nil {
		return bad("a running chain has no endedAt")
	}
	if !chainChannels[r.Channel] {
		return bad("channel must be call, chat, both or log")
	}
	var err error
	if r.Reference, err = chainText("reference", r.Reference, callAlertChainTextMax, false); err != nil {
		return err
	}
	if r.Priority, err = chainText("priority", r.Priority, callAlertChainTextMax, false); err != nil {
		return err
	}
	if r.EndReason, err = chainText("endReason", r.EndReason, callAlertChainEndMax, false); err != nil {
		return err
	}
	if len(r.Levels) > callAlertChainMaxLevels {
		return bad(fmt.Sprintf("at most %d levels", callAlertChainMaxLevels))
	}
	if r.Levels == nil {
		r.Levels = []domain.CallAlertChainLevel{}
	}
	for i := range r.Levels {
		l := &r.Levels[i]
		if !chainLevelPattern.MatchString(l.Level) {
			return bad("a level is L0 to L9")
		}
		if l.Role, err = chainText("role", l.Role, callAlertChainTextMax, false); err != nil {
			return err
		}
		if len(l.Calls) > callAlertChainMaxCalls || len(l.Issues) > callAlertChainMaxIssues {
			return bad(fmt.Sprintf("a level has at most %d calls and %d issues", callAlertChainMaxCalls, callAlertChainMaxIssues))
		}
		if l.Calls == nil {
			l.Calls = []domain.CallAlertChainCall{}
		}
		for _, is := range l.Issues {
			if !chainIssuePattern.MatchString(is) {
				return bad("an issue is a reason code such as NO_NUMBER")
			}
		}
		for j := range l.Calls {
			c := &l.Calls[j]
			if c.Name, err = chainText("name", c.Name, callAlertChainNameMax, true); err != nil {
				return err
			}
			if !chainOutcomes[c.Outcome] {
				return bad("a call's outcome must be scheduled, called, posted, failed or cancelled")
			}
			if c.Attempt < 0 || c.Attempt > callAlertChainMaxAttempts {
				return bad("a call's attempt is out of range")
			}
		}
	}
	return nil
}

// chainText collapses control characters, trims and bounds a text field. A
// name must be present and is never an email: the tab shows it.
func chainText(field, v string, max int, name bool) (string, error) {
	t := strings.TrimSpace(strings.Join(strings.FieldsFunc(v, unicode.IsControl), " "))
	if utf8.RuneCountInString(t) > max {
		return "", &apierror.ValidationError{Msg: fmt.Sprintf("%s is at most %d characters", field, max)}
	}
	if name && (t == "" || strings.Contains(t, "@")) {
		return "", &apierror.ValidationError{Msg: "a call's name is required and is never an email"}
	}
	return t, nil
}

// List implements CallAlertChainService.
func (s *callAlertChainService) List(ctx context.Context, targetType, targetID string) (domain.CallAlertChainList, error) {
	if targetType != "case" && targetType != "incident" {
		return domain.CallAlertChainList{}, &apierror.ValidationError{Msg: "targetType must be case or incident"}
	}
	id := strings.ToLower(strings.TrimSpace(targetID))
	if err := validateUUIDs("targetId", []string{id}); err != nil {
		return domain.CallAlertChainList{}, err
	}
	_, a, err := stopCallsCaller(ctx, s.access, s.paging, s.adminRoles, "call alerts can only be seen by internal staff")
	if err != nil {
		return domain.CallAlertChainList{}, err
	}
	if !a.canStopCalls(targetType) {
		return domain.CallAlertChainList{}, stopRefusal(targetType, "see")
	}
	chains, err := s.chains.List(ctx, targetType, id, callAlertChainListLimit)
	if err != nil {
		return domain.CallAlertChainList{}, err
	}
	if chains == nil {
		chains = []domain.CallAlertChain{}
	}
	return domain.CallAlertChainList{Chains: chains}, nil
}
