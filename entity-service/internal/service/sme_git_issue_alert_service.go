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
	"slices"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// SMEGitIssueAlertService serves the Alert Settings SME tab: who is called
// for a P0 Git issue opened from a CRE case, and the settings of those calls.
type SMEGitIssueAlertService interface {
	Get(ctx context.Context) (domain.SMEGitIssueAlerts, error)
	SetLead(ctx context.Context, teamKey, userID string, req domain.SetSMEGitIssueLeadRequest) (domain.SMEGitIssueTeam, error)
	RemoveLead(ctx context.Context, teamKey, userID string) error
	UpdateSettings(ctx context.Context, req domain.UpdateSMEGitIssueSettingsRequest) (domain.SMEGitIssueSettings, error)
	// CreateTeam adds a product SME team owning a repository.
	CreateTeam(ctx context.Context, req domain.CreateSMEGitIssueTeamRequest) (domain.SMEGitIssueTeam, error)
	// UpdateTeam renames a team or re-points its repository.
	UpdateTeam(ctx context.Context, teamKey string, req domain.UpdateSMEGitIssueTeamRequest) (domain.SMEGitIssueTeam, error)
	// AddMember puts a person on a team; only a member can be made its lead.
	AddMember(ctx context.Context, teamKey, userID string) (domain.SMEGitIssueTeam, error)
	// RemoveMember takes a person off a team; a lead must be removed as a lead first.
	RemoveMember(ctx context.Context, teamKey, userID string) error
}

// smeCallerAuthority is the one read of the paging chain repository this
// service needs: the caller's global roles and memberships.
type smeCallerAuthority interface {
	CallerAuthority(ctx context.Context, email string) (repository.PagingCaller, error)
}

type smeGitIssueAlertService struct {
	repo       repository.SMEGitIssueAlertRepository
	caller     smeCallerAuthority
	access     AccessService
	adminRoles []string // AUTH_ADMIN_ROLES: a token holding one is a portal admin
}

// NewSMEGitIssueAlertService constructs the service. adminRoles is
// AUTH_ADMIN_ROLES: a caller whose token holds one of them (exact,
// case-sensitive, as csm-portal-backend matches it) is a portal admin even
// without the stored admin role, as on the rota access tab.
func NewSMEGitIssueAlertService(repo repository.SMEGitIssueAlertRepository, caller smeCallerAuthority, access AccessService, adminRoles []string) SMEGitIssueAlertService {
	return &smeGitIssueAlertService{repo: repo, caller: caller, access: access, adminRoles: adminRoles}
}

const smeGitIssueInternalOnly = "SME Git issue alerts are only available to internal staff"

// canEdit: a portal admin (the stored role or an AUTH_ADMIN_ROLES token role),
// an SME rota admin or the CS head. A machine caller (no user email) edits
// nothing.
func (s *smeGitIssueAlertService) canEdit(ctx context.Context) (bool, string, error) {
	id := auth.IdentityFromContext(ctx)
	email := id.UserEmail
	if email == "" {
		return false, "", nil
	}
	if holdsAnyRole(id.Roles, s.adminRoles) {
		return true, email, nil
	}
	c, err := s.caller.CallerAuthority(ctx, email)
	if err != nil {
		return false, "", err
	}
	a := authorityOf(c)
	return a.portalAdmin || a.smeRotaAdmin || a.csHead, email, nil
}

func (s *smeGitIssueAlertService) requireEditor(ctx context.Context) (string, error) {
	if err := RequireInternalCaller(ctx, s.access, smeGitIssueInternalOnly); err != nil {
		return "", err
	}
	ok, email, err := s.canEdit(ctx)
	if err != nil {
		return "", err
	}
	if email == "" {
		return "", &apierror.ForbiddenError{Msg: "changing SME Git issue alerts needs a user token, not a service credential"}
	}
	if !ok {
		return "", &apierror.ForbiddenError{Msg: "only an SME rota admin, the CS head or a portal admin can change SME Git issue alerts"}
	}
	return email, nil
}

func (s *smeGitIssueAlertService) Get(ctx context.Context) (domain.SMEGitIssueAlerts, error) {
	if err := RequireInternalCaller(ctx, s.access, smeGitIssueInternalOnly); err != nil {
		return domain.SMEGitIssueAlerts{}, err
	}
	teams, err := s.repo.ListTeams(ctx)
	if err != nil {
		return domain.SMEGitIssueAlerts{}, err
	}
	if teams == nil {
		teams = []domain.SMEGitIssueTeam{}
	}
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return domain.SMEGitIssueAlerts{}, err
	}
	ok, _, err := s.canEdit(ctx)
	if err != nil {
		return domain.SMEGitIssueAlerts{}, err
	}
	return domain.SMEGitIssueAlerts{Teams: teams, Settings: settings, CanEdit: ok}, nil
}

func (s *smeGitIssueAlertService) SetLead(ctx context.Context, teamKey, userID string, req domain.SetSMEGitIssueLeadRequest) (domain.SMEGitIssueTeam, error) {
	actor, err := s.requireEditor(ctx)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if err := validateUUIDs("userId", []string{userID}); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	teamKey, err = smeTeamKey(teamKey)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	team, err := s.repo.GetTeam(ctx, teamKey)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if !isSMEMember(team, userID) {
		return domain.SMEGitIssueTeam{}, &apierror.ConflictError{Code: "sme_lead_not_member",
			Msg: "Only a member of the team can be its SME lead: add them to the team's members first."}
	}
	products, err := canonicalSMEProducts(team.Products, req.Products)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if err := s.repo.UpsertLead(ctx, actor, team.Key, userID, products); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	return s.repo.GetTeam(ctx, team.Key)
}

// smeGitIssuePriorities are the Git issue priorities that can call, in order.
var smeGitIssuePriorities = []string{"P0", "P1", "P2", "P3"}

// canonicalSMEPriorities returns P0 plus each requested priority once, in
// order (P0 always calls); anything that is not P0 to P3 (ignoring case and
// surrounding spaces) is refused.
func canonicalSMEPriorities(requested []string) ([]string, error) {
	on := map[string]bool{"P0": true}
	for _, p := range requested {
		k := strings.ToUpper(strings.TrimSpace(p))
		if !slices.Contains(smeGitIssuePriorities, k) {
			return nil, &apierror.ValidationError{Msg: fmt.Sprintf("%q is not a priority: send P0, P1, P2 or P3", strings.TrimSpace(p))}
		}
		on[k] = true
	}
	out := []string{}
	for _, p := range smeGitIssuePriorities {
		if on[p] {
			out = append(out, p)
		}
	}
	return out, nil
}

// smeTeamKey trims the team key and refuses an empty one: the repository reads
// an empty key as "every team", so " " would otherwise pick the first team.
func smeTeamKey(teamKey string) (string, error) {
	k := strings.TrimSpace(teamKey)
	if k == "" {
		return "", &apierror.ValidationError{Msg: "teamKey is required"}
	}
	return k, nil
}

// canonicalSMEProducts checks each requested product is one of the team's
// (ignoring case and surrounding spaces) and returns the team's own spelling,
// once each. An empty request is all products.
func canonicalSMEProducts(teamProducts, requested []string) ([]string, error) {
	known := make(map[string]string, len(teamProducts))
	for _, p := range teamProducts {
		known[strings.ToLower(strings.TrimSpace(p))] = p
	}
	out := []string{}
	seen := map[string]bool{}
	for _, p := range requested {
		k := strings.ToLower(strings.TrimSpace(p))
		if k == "" {
			// A blank entry is a mistake, not "all products": dropping it
			// could leave the list empty and widen the lead's scope.
			return nil, &apierror.ValidationError{Msg: "a product name is blank; leave products empty for all products"}
		}
		name, ok := known[k]
		if !ok {
			return nil, &apierror.ValidationError{Msg: fmt.Sprintf("%q is not one of this team's products", strings.TrimSpace(p))}
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, name)
		}
	}
	return out, nil
}

func (s *smeGitIssueAlertService) RemoveLead(ctx context.Context, teamKey, userID string) error {
	if _, err := s.requireEditor(ctx); err != nil {
		return err
	}
	if err := validateUUIDs("userId", []string{userID}); err != nil {
		return err
	}
	teamKey, err := smeTeamKey(teamKey)
	if err != nil {
		return err
	}
	removed, err := s.repo.DeleteLead(ctx, teamKey, userID)
	if err != nil {
		return err
	}
	if !removed {
		return &apierror.NotFoundError{Msg: "that person is not an SME lead of this team"}
	}
	return nil
}

// smeGitIssueLevels is how many calls a P0 Git issue gets: one per level of
// the team's SME roster, L1 at the first wait, L2 and L3 an interval apart
// (csm-notification-service, flows/sme.flow.yaml, rounds: 3).
const smeGitIssueLevels = 3

func (s *smeGitIssueAlertService) UpdateSettings(ctx context.Context, req domain.UpdateSMEGitIssueSettingsRequest) (domain.SMEGitIssueSettings, error) {
	actor, err := s.requireEditor(ctx)
	if err != nil {
		return domain.SMEGitIssueSettings{}, err
	}
	// Rounds is not checked: the calls are the SME roster's three levels
	// (L1, L2, L3), so whatever an older page sends, smeGitIssueLevels is
	// stored.
	if req.Enabled == nil || req.Channel == nil || req.InitialWaitMinutes == nil || req.IntervalMinutes == nil {
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "send enabled, channel, initialWaitMinutes and intervalMinutes"}
	}
	ch := strings.ToLower(strings.TrimSpace(*req.Channel))
	switch {
	case ch != "call" && ch != "both" && ch != "log":
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "channel must be call, both or log"}
	case *req.InitialWaitMinutes < 0 || *req.InitialWaitMinutes > 60:
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "the first call must be 0 to 60 minutes after the issue is created"}
	case *req.IntervalMinutes < 1 || *req.IntervalMinutes > 30:
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "the gap between calls must be 1 to 30 minutes"}
	}
	// nil keeps the stored priorities (an older page sends none).
	var priorities []string
	if req.Priorities != nil {
		p, err := canonicalSMEPriorities(*req.Priorities)
		if err != nil {
			return domain.SMEGitIssueSettings{}, err
		}
		priorities = p
	}
	var expected *time.Time
	if req.ExpectedUpdatedOn != nil && strings.TrimSpace(*req.ExpectedUpdatedOn) != "" {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*req.ExpectedUpdatedOn))
		if err != nil {
			return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "expectedUpdatedOn must be an RFC 3339 time"}
		}
		expected = &t
	}
	saved, stale, err := s.repo.UpdateSettings(ctx, actor, domain.SMEGitIssueSettings{
		Enabled: *req.Enabled, Channel: ch,
		InitialWaitMinutes: *req.InitialWaitMinutes, IntervalMinutes: *req.IntervalMinutes, Rounds: smeGitIssueLevels,
		Priorities: priorities,
	}, expected)
	if err != nil {
		return domain.SMEGitIssueSettings{}, err
	}
	if stale {
		who := saved.UpdatedBy
		if who == "" {
			who = "someone else"
		}
		return domain.SMEGitIssueSettings{}, &apierror.ConflictError{Code: "sme_settings_changed", Msg: fmt.Sprintf(
			"The SME call settings were changed by %s after you opened them. Reload to see the change, then save again.", who)}
	}
	return saved, nil
}
