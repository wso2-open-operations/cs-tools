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
	"strings"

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
}

// smeCallerAuthority is the one read of the paging chain repository this
// service needs: the caller's global roles and memberships.
type smeCallerAuthority interface {
	CallerAuthority(ctx context.Context, email string) (repository.PagingCaller, error)
}

type smeGitIssueAlertService struct {
	repo   repository.SMEGitIssueAlertRepository
	caller smeCallerAuthority
	access AccessService
}

// NewSMEGitIssueAlertService constructs the service.
func NewSMEGitIssueAlertService(repo repository.SMEGitIssueAlertRepository, caller smeCallerAuthority, access AccessService) SMEGitIssueAlertService {
	return &smeGitIssueAlertService{repo: repo, caller: caller, access: access}
}

const smeGitIssueInternalOnly = "SME Git issue alerts are only available to internal staff"

// canEdit: a portal admin, an SME rota admin or the CS head. A machine caller
// (no user email) edits nothing.
func (s *smeGitIssueAlertService) canEdit(ctx context.Context) (bool, string, error) {
	email := auth.IdentityFromContext(ctx).UserEmail
	if email == "" {
		return false, "", nil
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
	team, err := s.repo.GetTeam(ctx, strings.TrimSpace(teamKey))
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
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
			continue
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
	removed, err := s.repo.DeleteLead(ctx, strings.TrimSpace(teamKey), userID)
	if err != nil {
		return err
	}
	if !removed {
		return &apierror.NotFoundError{Msg: "that person is not an SME lead of this team"}
	}
	return nil
}

func (s *smeGitIssueAlertService) UpdateSettings(ctx context.Context, req domain.UpdateSMEGitIssueSettingsRequest) (domain.SMEGitIssueSettings, error) {
	actor, err := s.requireEditor(ctx)
	if err != nil {
		return domain.SMEGitIssueSettings{}, err
	}
	if req.Enabled == nil || req.Channel == nil || req.InitialWaitMinutes == nil || req.IntervalMinutes == nil || req.Rounds == nil {
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "send enabled, channel, initialWaitMinutes, intervalMinutes and rounds"}
	}
	ch := strings.ToLower(strings.TrimSpace(*req.Channel))
	switch {
	case ch != "call" && ch != "both" && ch != "log":
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "channel must be call, both or log"}
	case *req.InitialWaitMinutes < 0 || *req.InitialWaitMinutes > 60:
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "the first call must be 0 to 60 minutes after the issue is created"}
	case *req.IntervalMinutes < 1 || *req.IntervalMinutes > 30:
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "the gap between calls must be 1 to 30 minutes"}
	case *req.Rounds < 1 || *req.Rounds > 10:
		return domain.SMEGitIssueSettings{}, &apierror.ValidationError{Msg: "the number of calls must be 1 to 10"}
	}
	return s.repo.UpdateSettings(ctx, actor, domain.SMEGitIssueSettings{
		Enabled: *req.Enabled, Channel: ch,
		InitialWaitMinutes: *req.InitialWaitMinutes, IntervalMinutes: *req.IntervalMinutes, Rounds: *req.Rounds,
	})
}
