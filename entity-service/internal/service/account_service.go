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

// Package service is declared in interfaces.go.
package service

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// maxAccountNameLength matches account.name and project.name, both VARCHAR(255): characters, not bytes.
const maxAccountNameLength = 255

// projectKeyPattern is what a typed project key must look like once upper-cased.
var projectKeyPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{1,49}$`)

type accountService struct {
	repo repository.AccountRepository
	// access decides who may see the account's ARR. Nil means nobody does.
	access AccessService
	// csmPortalBackendClientID is the only client that may change an account's AI
	// tool setting (see UpdateAccountTeams). Empty means nobody may.
	csmPortalBackendClientID string
}

// NewAccountService constructs an AccountService backed by the given repository.
// access may be nil, in which case commercial fields (the account's ARR) are
// never returned.
func NewAccountService(repo repository.AccountRepository, access AccessService) AccountService {
	return &accountService{repo: repo, access: access}
}

// callerMaySeeCommercialData is true for internal staff on an internal portal.
// A customer, WSO2 staff looking at a customer's view through the customer
// portal's backend, and machine-to-machine clients (M2M_CLIENT_IDS: unrestricted
// but not a person, so no HasInternalAccess) never see commercial data; an
// identity that cannot be resolved is not trusted. Nothing but the CSM portal
// reads the ARR, so a service that needs it later is a deliberate change here.
func (s *accountService) callerMaySeeCommercialData(ctx context.Context) bool {
	if s.access == nil {
		return false
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return false
	}
	return scope.Unrestricted && scope.HasInternalAccess && !scope.ViaCustomerPortal
}

// callerMayReadAccountSettings is true for internal callers on an internal
// portal: staff and internal service clients. A customer and WSO2 staff looking
// at a customer's view through the customer portal's backend never get the
// account's internal settings (the AI use switch); an identity that cannot be
// resolved is not trusted.
func (s *accountService) callerMayReadAccountSettings(ctx context.Context) bool {
	if s.access == nil {
		return false
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return false
	}
	return scope.Unrestricted && !scope.ViaCustomerPortal
}

// WithAIToolUsageAdmin lets the CSM portal backend, acting for a signed-in
// internal person, send isAiUseEnabled on PATCH /accounts/{id}. Whether the person is an
// admin is that backend's own PermAdmin check on its route, not a second role
// list here (the same split as who may de-escalate a case). Any other service
// is returned unchanged.
func WithAIToolUsageAdmin(svc AccountService, csmPortalBackendClientID string) AccountService {
	if s, ok := svc.(*accountService); ok {
		s.csmPortalBackendClientID = csmPortalBackendClientID
	}
	return svc
}

// requireAIToolAdminCaller admits only the CSM portal backend acting for a
// signed-in internal person to change the AI tool setting.
func (s *accountService) requireAIToolAdminCaller(ctx context.Context) error {
	return s.requireCSMPortalAdminCaller(ctx, "the AI tool setting")
}

// requireCSMPortalAdminCaller admits only the CSM portal backend acting for a
// signed-in internal person; what names the action in the refusals.
func (s *accountService) requireCSMPortalAdminCaller(ctx context.Context, what string) error {
	if s.access == nil {
		return &apierror.ForbiddenError{Msg: what + " is only available to internal staff"}
	}
	if err := RequireInternalCaller(ctx, s.access, what+" is only available to internal staff"); err != nil {
		return err
	}
	id := auth.IdentityFromContext(ctx)
	if id.UserEmail == "" {
		return &apierror.ForbiddenError{Msg: what + " needs a user token, not a service credential"}
	}
	if s.csmPortalBackendClientID == "" || id.ClientID != s.csmPortalBackendClientID {
		return &apierror.ForbiddenError{Msg: what + " can only be changed through the CSM Portal"}
	}
	return nil
}

// CreateAccount implements AccountService.
func (s *accountService) CreateAccount(ctx context.Context, req domain.CreateAccountRequest) (domain.AccountDetail, error) {
	if err := s.requireCSMPortalAdminCaller(ctx, "creating an account"); err != nil {
		return domain.AccountDetail{}, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxAccountNameLength {
		return domain.AccountDetail{}, &apierror.ValidationError{Msg: fmt.Sprintf("name is required and at most %d characters", maxAccountNameLength)}
	}
	row, err := s.repo.CreateAccount(ctx, name, auth.IdentityFromContext(ctx).UserEmail)
	if err != nil {
		return domain.AccountDetail{}, err
	}
	return accountRowToDetail(row), nil
}

// SearchAccounts implements AccountService.
func (s *accountService) SearchAccounts(ctx context.Context, req domain.SearchAccountsRequest) (domain.SearchAccountsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchAccountsResponse{}, err
	}
	if err := validateSearchQuery(req.Filters.SearchQuery); err != nil {
		return domain.SearchAccountsResponse{}, err
	}
	rows, total, err := s.repo.SearchAccounts(ctx, req)
	if err != nil {
		return domain.SearchAccountsResponse{}, err
	}

	accounts := make([]domain.AccountView, 0, len(rows))
	for _, row := range rows {
		accounts = append(accounts, accountRowToView(row))
	}

	return domain.SearchAccountsResponse{
		Accounts: accounts,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
		HasMore:  req.Pagination.Offset+len(accounts) < total,
	}, nil
}

// GetAccountByID implements AccountService.
func (s *accountService) GetAccountByID(ctx context.Context, id string) (domain.AccountDetail, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.AccountDetail{}, err
	}
	row, err := s.repo.GetAccountByID(ctx, id)
	if err != nil {
		return domain.AccountDetail{}, err
	}
	detail := accountRowToDetail(row)
	if !s.callerMayReadAccountSettings(ctx) {
		detail.AiUseEnabled = nil
	}
	if s.callerMaySeeCommercialData(ctx) {
		if row.ArrToday != nil {
			v := strconv.FormatFloat(*row.ArrToday, 'f', -1, 64)
			detail.ArrToday = &v
		}
	}
	return detail, nil
}

// GetAccountHealthDetail implements AccountService.
func (s *accountService) GetAccountHealthDetail(ctx context.Context, id string) (domain.AccountHealthDetail, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.AccountHealthDetail{}, err
	}
	row, err := s.repo.GetAccountHealthDetail(ctx, id)
	if err != nil {
		return domain.AccountHealthDetail{}, err
	}
	projects := make([]domain.ProjectHealthDetail, 0, len(row.Projects))
	for _, p := range row.Projects {
		detail := p.Detail
		detail.GoLiveStatus = accountGoLiveStatus(p.GoLiveState, row.GoLiveMonths, row.ActivationDate)
		projects = append(projects, detail)
	}
	return domain.AccountHealthDetail{AccountName: row.AccountName, CustomerProjects: projects}, nil
}

// UpdateAccountTeams implements AccountService.
func (s *accountService) UpdateAccountTeams(ctx context.Context, req domain.UpdateAccountTeamsRequest) (domain.AccountDetail, error) {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return domain.AccountDetail{}, err
	}
	if req.CreTeamID == nil && req.SreTeamID == nil && req.AiUseEnabled == nil {
		return domain.AccountDetail{}, &apierror.ValidationError{Msg: "at least one of creTeamId, sreTeamId or isAiUseEnabled must be provided"}
	}
	ids := []string{}
	if req.CreTeamID != nil {
		ids = append(ids, *req.CreTeamID)
	}
	if req.SreTeamID != nil {
		ids = append(ids, *req.SreTeamID)
	}
	if err := validateUUIDs("creTeamId/sreTeamId", ids); err != nil {
		return domain.AccountDetail{}, err
	}

	if req.AiUseEnabled != nil {
		if err := s.requireAIToolAdminCaller(ctx); err != nil {
			return domain.AccountDetail{}, err
		}
	}

	row, err := s.repo.UpdateAccountTeams(ctx, req.ID, req.CreTeamID, req.SreTeamID, req.AiUseEnabled)
	if err != nil {
		return domain.AccountDetail{}, err
	}
	detail := accountRowToDetail(row)
	if !s.callerMayReadAccountSettings(ctx) {
		detail.AiUseEnabled = nil
	}
	return detail, nil
}

// CreateAccountProject implements AccountService.
func (s *accountService) CreateAccountProject(ctx context.Context, accountID string, req domain.CreateAccountProjectRequest) (domain.CreatedProject, error) {
	if err := s.requireCSMPortalAdminCaller(ctx, "creating a project"); err != nil {
		return domain.CreatedProject{}, err
	}
	if err := validateUUIDs("id", []string{accountID}); err != nil {
		return domain.CreatedProject{}, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxAccountNameLength {
		return domain.CreatedProject{}, &apierror.ValidationError{Msg: fmt.Sprintf("name is required and at most %d characters", maxAccountNameLength)}
	}
	key := strings.ToUpper(strings.TrimSpace(req.Key))
	if !projectKeyPattern.MatchString(key) {
		return domain.CreatedProject{}, &apierror.ValidationError{Msg: "key must be 2 to 50 letters, digits or hyphens, starting with a letter or digit"}
	}
	return s.repo.CreateProject(ctx, accountID, name, key, auth.IdentityFromContext(ctx).UserEmail)
}

// accountTeamRef builds an EntityRef from a joined "group" id/name pair,
// returning nil when the id is absent (no team linked) -- same nil
// convention as accountPersonRef, just for a group rather than a user.
func accountTeamRef(id, name *string) *domain.EntityRef {
	if id == nil || *id == "" {
		return nil
	}
	var teamName string
	if name != nil {
		teamName = *name
	}
	return &domain.EntityRef{ID: *id, Name: teamName}
}

// accountPersonRef builds a PersonRef from a joined person id/name/email triple,
// returning nil when the id is absent (no owner/manager linked).
func accountPersonRef(id, name, email *string) *domain.PersonRef {
	if id == nil || *id == "" {
		return nil
	}
	var personName string
	if name != nil {
		personName = *name
	}
	return &domain.PersonRef{ID: *id, Name: personName, Email: email}
}

func dateOnlyOrNil(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

func boolOrFalse(b *bool) bool {
	return b != nil && *b
}

// accountIsPartner applies the Salesforce membership mapping's partner rule
// (classification "Partner") to the account row.
func accountIsPartner(classification *string) *bool {
	v := classification != nil && strings.EqualFold(strings.TrimSpace(*classification), salesforceAccountClassificationPartner)
	return &v
}

// accountRowCommonFields maps the fields shared between the search view and
// the account detail response. SupportTier is not available in the Postgres
// schema and is always nil; ArrToday is set separately by GetAccountByID.
func accountRowCommonFields(row repository.AccountRow) (classification string, technicalOwner, accountManager, renewalAccountManager, customerSuccessManager *domain.PersonRef, creTeam, sreTeam *domain.EntityRef) {
	if row.Classification != nil {
		classification = *row.Classification
	}
	technicalOwner = accountPersonRef(row.TechnicalOwnerID, row.TechnicalOwnerName, row.TechnicalOwnerEmail)
	accountManager = accountPersonRef(row.AccountManagerID, row.AccountManagerName, row.AccountManagerEmail)
	renewalAccountManager = accountPersonRef(row.RenewalAccountManagerID, row.RenewalAccountManagerName, row.RenewalAccountManagerEmail)
	customerSuccessManager = accountPersonRef(row.CustomerSuccessManagerID, row.CustomerSuccessManagerName, row.CustomerSuccessManagerEmail)
	creTeam = accountTeamRef(row.CreTeamID, row.CreTeamName)
	sreTeam = accountTeamRef(row.SreTeamID, row.SreTeamName)
	return
}

func accountRowToView(row repository.AccountRow) domain.AccountView {
	classification, technicalOwner, accountManager, renewalAccountManager, customerSuccessManager, creTeam, sreTeam := accountRowCommonFields(row)
	createdBy := row.CreatedBy

	return domain.AccountView{
		ID:                     row.ID,
		Name:                   row.Name,
		Number:                 row.Number,
		Classification:         classification,
		Pod:                    row.Pod,
		SfID:                   row.SfID,
		Region:                 row.Region,
		SubRegion:              row.SubRegion,
		Country:                row.Country,
		City:                   row.City,
		DriveLocation:          row.DriveLocation,
		SupportTier:            nil,
		ArrToday:               nil,
		TechnicalOwner:         technicalOwner,
		AccountManager:         accountManager,
		RenewalAccountManager:  renewalAccountManager,
		CustomerSuccessManager: customerSuccessManager,
		CreTeam:                creTeam,
		SreTeam:                sreTeam,
		ActivationDate:         dateOnlyOrNil(row.ActivationDate),
		DeactivationDate:       dateOnlyOrNil(row.DeactivationDate),
		HasAgent:               boolOrFalse(row.HasAgent),
		HasKbReferences:        boolOrFalse(row.HasKbReferences),
		IsInternal:             row.IsInternal,
		CreatedOn:              row.CreatedOn.Format(time.RFC3339),
		CreatedBy:              &createdBy,
		UpdatedOn:              row.UpdatedOn.Format(time.RFC3339),
		IsPartner:              accountIsPartner(row.Classification),
		HasPrimaryPartner:      &row.HasPrimaryPartner,
		LifeCycle:              row.LifeCycle,
		HealthSummary:          accountHealthSummaryFromRow(row),
	}
}

// accountHealthSummaryFromRow maps the health columns a health-summary search
// read onto the response shape, or returns nil when the search did not ask
// for them.
func accountHealthSummaryFromRow(row repository.AccountRow) *domain.AccountSearchHealthSummary {
	h := row.Health
	if h == nil {
		return nil
	}
	return &domain.AccountSearchHealthSummary{
		GoLiveStatus:           accountGoLiveStatus(h.GoLiveState, h.GoLiveMonths, row.ActivationDate),
		HasRecentCases:         h.HasRecentCases,
		HasEolProduct:          h.HasEolProduct,
		HasAbandonedMigrations: h.HasAbandonedMigrations,
		HasMigrationDelays:     h.HasMigrationDelays,
		HasRecentEscalations:   h.HasRecentEscalations,
		NoSupportCases6mo:      !h.HasRecentCases,
		HealthStatus:           h.HealthStatus,
	}
}

// accountGoLiveStatus builds the display status for the state the search
// computed. Pending has four variants, told apart by the activation date and
// the whole months elapsed since it (nil months: no date, or one in the
// future).
func accountGoLiveStatus(state string, months *int, activation *time.Time) domain.AccountGoLiveStatus {
	switch state {
	case "success":
		return domain.AccountGoLiveStatus{Status: "Has Gone Live", State: "success"}
	case "failure":
		return domain.AccountGoLiveStatus{Status: "Hasn't Gone Live in 6 months", IsRisk: true, State: "failure"}
	}
	switch {
	case activation == nil:
		return domain.AccountGoLiveStatus{Status: "N/A (No Start Date)", State: "pending"}
	case months == nil:
		return domain.AccountGoLiveStatus{Status: "N/A (Activation Date in Future)", State: "pending"}
	case *months == 0:
		return domain.AccountGoLiveStatus{Status: "Recently Activated (Less than a month)", State: "pending"}
	case *months == 1:
		return domain.AccountGoLiveStatus{Status: "Hasn't Gone Live Since 1 month", State: "pending"}
	default:
		return domain.AccountGoLiveStatus{Status: fmt.Sprintf("Hasn't Gone Live Since %d months", *months), State: "pending"}
	}
}

func accountRowToDetail(row repository.AccountRow) domain.AccountDetail {
	classification, technicalOwner, accountManager, renewalAccountManager, customerSuccessManager, creTeam, sreTeam := accountRowCommonFields(row)
	createdBy := row.CreatedBy

	return domain.AccountDetail{
		ID:                     row.ID,
		Name:                   row.Name,
		Number:                 row.Number,
		Classification:         classification,
		Pod:                    row.Pod,
		SfID:                   row.SfID,
		Region:                 row.Region,
		Country:                row.Country,
		City:                   row.City,
		DriveLocation:          row.DriveLocation,
		SupportTier:            nil,
		ArrToday:               nil,
		TechnicalOwner:         technicalOwner,
		AccountManager:         accountManager,
		RenewalAccountManager:  renewalAccountManager,
		CustomerSuccessManager: customerSuccessManager,
		CreTeam:                creTeam,
		SreTeam:                sreTeam,
		ActivationDate:         dateOnlyOrNil(row.ActivationDate),
		DeactivationDate:       dateOnlyOrNil(row.DeactivationDate),
		HasAgent:               boolOrFalse(row.HasAgent),
		HasKbReferences:        boolOrFalse(row.HasKbReferences),
		IsInternal:             row.IsInternal,
		CreatedOn:              row.CreatedOn.Format(time.RFC3339),
		CreatedBy:              &createdBy,
		UpdatedOn:              row.UpdatedOn.Format(time.RFC3339),
		IsPartner:              accountIsPartner(row.Classification),
		HasPrimaryPartner:      &row.HasPrimaryPartner,
		LifeCycle:              row.LifeCycle,
		AiUseEnabled:           row.AiUseEnabled,
	}
}
