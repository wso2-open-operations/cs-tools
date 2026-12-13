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
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const aiToolCSMPortalClientID = "csm-portal-backend-client"

type aiToolAccountRepo struct {
	repository.AccountRepository
	calls   int
	enabled *bool
}

func (r *aiToolAccountRepo) UpdateAccountTeams(_ context.Context, id string, _, _ *string, aiUseEnabled *bool) (repository.AccountRow, error) {
	r.calls++
	r.enabled = aiUseEnabled
	return repository.AccountRow{ID: id, Name: "Acme", AiUseEnabled: aiUseEnabled}, nil
}

func aiToolCtx(clientID, email string) context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{ClientID: clientID, UserEmail: email})
}

// TestUpdateAccount_AIToolUsageOnlyFromTheCSMPortalBackendActingForAPerson pins who may change
// the setting: the CSM portal backend with a signed-in internal person, and nobody
// else (another client, a service credential with no person, a customer).
func TestUpdateAccount_AIToolUsageOnlyFromTheCSMPortalBackendActingForAPerson(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	off := false
	cases := []struct {
		name      string
		access    AccessService
		ctx       context.Context
		clientID  string
		wantAllow bool
	}{
		{"csm portal backend for a person", internal, aiToolCtx(aiToolCSMPortalClientID, "admin@example.com"), aiToolCSMPortalClientID, true},
		{"another internal client", internal, aiToolCtx("other-client", "admin@example.com"), aiToolCSMPortalClientID, false},
		{"csm portal backend with no person", internal, aiToolCtx(aiToolCSMPortalClientID, ""), aiToolCSMPortalClientID, false},
		{"client id not configured", internal, aiToolCtx(aiToolCSMPortalClientID, "admin@example.com"), "", false},
		{"customer", stubAccessServiceWithScope{scope: AccessScope{}}, aiToolCtx(aiToolCSMPortalClientID, "c@example.com"), aiToolCSMPortalClientID, false},
		{"no access service", nil, aiToolCtx(aiToolCSMPortalClientID, "admin@example.com"), aiToolCSMPortalClientID, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &aiToolAccountRepo{}
			svc := WithAIToolUsageAdmin(NewAccountService(repo, tc.access), tc.clientID)
			got, err := svc.UpdateAccountTeams(tc.ctx, domain.UpdateAccountTeamsRequest{ID: healthDetailAccountID, AiUseEnabled: &off})
			if tc.wantAllow {
				if err != nil {
					t.Fatalf("UpdateAccountTeams: %v", err)
				}
				if repo.calls != 1 || repo.enabled == nil || *repo.enabled {
					t.Fatalf("repo calls = %d enabled = %v, want 1 and false", repo.calls, repo.enabled)
				}
				if got.AiUseEnabled == nil || *got.AiUseEnabled {
					t.Fatalf("AiUseEnabled = %v, want false", got.AiUseEnabled)
				}
				return
			}
			var forbidden *apierror.ForbiddenError
			if !errors.As(err, &forbidden) {
				t.Fatalf("err = %v, want ForbiddenError", err)
			}
			if repo.calls != 0 {
				t.Fatalf("repo was written %d times for a refused caller", repo.calls)
			}
		})
	}
}

// A team-only request keeps the rule it always had: any internal caller, no
// client check, and the AI tool setting is never written.
func TestUpdateAccount_TeamOnlyRequestNeedsNoPortalBackend(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	repo := &aiToolAccountRepo{}
	svc := WithAIToolUsageAdmin(NewAccountService(repo, internal), aiToolCSMPortalClientID)
	team := healthDetailAccountID
	if _, err := svc.UpdateAccountTeams(aiToolCtx("other-client", ""), domain.UpdateAccountTeamsRequest{ID: healthDetailAccountID, CreTeamID: &team}); err != nil {
		t.Fatalf("UpdateAccountTeams: %v", err)
	}
	if repo.calls != 1 || repo.enabled != nil {
		t.Fatalf("repo calls = %d enabled = %v, want 1 and nil", repo.calls, repo.enabled)
	}
}

func TestUpdateAccount_AIToolUsageRequestValidation(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	on := true
	svc := WithAIToolUsageAdmin(NewAccountService(&aiToolAccountRepo{}, internal), aiToolCSMPortalClientID)
	ctx := aiToolCtx(aiToolCSMPortalClientID, "admin@example.com")
	for name, req := range map[string]domain.UpdateAccountTeamsRequest{
		"malformed id": {ID: "not-a-uuid", AiUseEnabled: &on},
		"no field":     {ID: healthDetailAccountID},
	} {
		var verr *apierror.ValidationError
		if _, err := svc.UpdateAccountTeams(ctx, req); !errors.As(err, &verr) {
			t.Errorf("%s: err = %v, want ValidationError", name, err)
		}
	}
}

type aiUseReadRepo struct {
	repository.AccountRepository
	row repository.AccountRow
}

func (r aiUseReadRepo) GetAccountByID(context.Context, string) (repository.AccountRow, error) {
	return r.row, nil
}

// The account's AI use switch is returned to internal callers on an internal
// portal only, never to a customer or to staff reading through the customer
// portal's backend.
func TestGetAccountByID_AIUseSettingIsInternalOnly(t *testing.T) {
	off := false
	repo := aiUseReadRepo{row: repository.AccountRow{ID: healthDetailAccountID, Name: "Acme", AiUseEnabled: &off}}
	cases := []struct {
		name   string
		access AccessService
		want   bool
	}{
		{"internal staff", stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}, true},
		{"internal service client", stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true}}, true},
		{"staff through the customer portal", stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true}}, false},
		{"customer", stubAccessServiceWithScope{scope: AccessScope{}}, false},
		{"no access service", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewAccountService(repo, tc.access).GetAccountByID(context.Background(), healthDetailAccountID)
			if err != nil {
				t.Fatalf("GetAccountByID: %v", err)
			}
			if tc.want && (got.AiUseEnabled == nil || *got.AiUseEnabled) {
				t.Fatalf("IsAiUseEnabled = %v, want false", got.AiUseEnabled)
			}
			if !tc.want && got.AiUseEnabled != nil {
				t.Fatalf("IsAiUseEnabled = %v, want none", *got.AiUseEnabled)
			}
		})
	}
}

type createAccountRepo struct {
	repository.AccountRepository
	calls     int
	name      string
	createdBy string
}

func (r *createAccountRepo) CreateAccount(_ context.Context, name, createdBy string) (repository.AccountRow, error) {
	r.calls++
	r.name, r.createdBy = name, createdBy
	return repository.AccountRow{ID: healthDetailAccountID, Name: name}, nil
}

func TestCreateAccount_OnlyFromTheCSMPortalBackendActingForAPerson(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	cases := []struct {
		name      string
		ctx       context.Context
		clientID  string
		wantAllow bool
	}{
		{"csm portal backend for a person", aiToolCtx(aiToolCSMPortalClientID, "admin@example.com"), aiToolCSMPortalClientID, true},
		{"another internal client", aiToolCtx("other-client", "admin@example.com"), aiToolCSMPortalClientID, false},
		{"csm portal backend with no person", aiToolCtx(aiToolCSMPortalClientID, ""), aiToolCSMPortalClientID, false},
		{"client id not configured", aiToolCtx(aiToolCSMPortalClientID, "admin@example.com"), "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &createAccountRepo{}
			svc := WithAIToolUsageAdmin(NewAccountService(repo, internal), tc.clientID)
			got, err := svc.CreateAccount(tc.ctx, domain.CreateAccountRequest{Name: "  Acme Internal  "})
			if !tc.wantAllow {
				var forbidden *apierror.ForbiddenError
				if !errors.As(err, &forbidden) || repo.calls != 0 {
					t.Fatalf("err = %v, repo calls = %d, want ForbiddenError and no write", err, repo.calls)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateAccount: %v", err)
			}
			if repo.name != "Acme Internal" || repo.createdBy != "admin@example.com" || got.Name != "Acme Internal" {
				t.Fatalf("stored name %q by %q, returned %q", repo.name, repo.createdBy, got.Name)
			}
		})
	}
}

func TestCreateAccount_NameValidation(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	repo := &createAccountRepo{}
	svc := WithAIToolUsageAdmin(NewAccountService(repo, internal), aiToolCSMPortalClientID)
	ctx := aiToolCtx(aiToolCSMPortalClientID, "admin@example.com")
	for name, in := range map[string]string{"empty": "", "blank": "   ", "too long": strings.Repeat("a", maxAccountNameLength+1)} {
		var verr *apierror.ValidationError
		if _, err := svc.CreateAccount(ctx, domain.CreateAccountRequest{Name: in}); !errors.As(err, &verr) {
			t.Errorf("%s: err = %v, want ValidationError", name, err)
		}
	}
	if repo.calls != 0 {
		t.Fatalf("repo was written %d times for an invalid name", repo.calls)
	}
}

type createProjectRepo struct {
	repository.AccountRepository
	calls int
	got   domain.CreatedProject
}

func (r *createProjectRepo) CreateProject(_ context.Context, accountID, name, key, _ string) (domain.CreatedProject, error) {
	r.calls++
	r.got = domain.CreatedProject{AccountID: accountID, Name: name, Key: key}
	return r.got, nil
}

func TestCreateAccountProject(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	ctx := aiToolCtx(aiToolCSMPortalClientID, "admin@example.com")

	t.Run("trims the name and upper-cases the key", func(t *testing.T) {
		repo := &createProjectRepo{}
		svc := WithAIToolUsageAdmin(NewAccountService(repo, internal), aiToolCSMPortalClientID)
		if _, err := svc.CreateAccountProject(ctx, healthDetailAccountID, domain.CreateAccountProjectRequest{Name: " Platform ", Key: " plat-1 "}); err != nil {
			t.Fatalf("CreateAccountProject: %v", err)
		}
		if repo.got.Name != "Platform" || repo.got.Key != "PLAT-1" {
			t.Fatalf("stored %+v, want name Platform and key PLAT-1", repo.got)
		}
	})

	t.Run("refuses other callers", func(t *testing.T) {
		repo := &createProjectRepo{}
		svc := WithAIToolUsageAdmin(NewAccountService(repo, internal), aiToolCSMPortalClientID)
		_, err := svc.CreateAccountProject(aiToolCtx("other-client", "admin@example.com"), healthDetailAccountID, domain.CreateAccountProjectRequest{Name: "P", Key: "PLAT"})
		var forbidden *apierror.ForbiddenError
		if !errors.As(err, &forbidden) || repo.calls != 0 {
			t.Fatalf("err = %v, repo calls = %d, want ForbiddenError and no write", err, repo.calls)
		}
	})

	t.Run("validates the input", func(t *testing.T) {
		repo := &createProjectRepo{}
		svc := WithAIToolUsageAdmin(NewAccountService(repo, internal), aiToolCSMPortalClientID)
		for name, in := range map[string]struct {
			accountID string
			req       domain.CreateAccountProjectRequest
		}{
			"malformed account id": {"not-a-uuid", domain.CreateAccountProjectRequest{Name: "P", Key: "PLAT"}},
			"no name":              {healthDetailAccountID, domain.CreateAccountProjectRequest{Key: "PLAT"}},
			"no key":               {healthDetailAccountID, domain.CreateAccountProjectRequest{Name: "P"}},
			"key with a space":     {healthDetailAccountID, domain.CreateAccountProjectRequest{Name: "P", Key: "PL AT"}},
			"key starts with dash": {healthDetailAccountID, domain.CreateAccountProjectRequest{Name: "P", Key: "-PLAT"}},
			"one character key":    {healthDetailAccountID, domain.CreateAccountProjectRequest{Name: "P", Key: "P"}},
		} {
			var verr *apierror.ValidationError
			if _, err := svc.CreateAccountProject(ctx, in.accountID, in.req); !errors.As(err, &verr) {
				t.Errorf("%s: err = %v, want ValidationError", name, err)
			}
		}
		if repo.calls != 0 {
			t.Fatalf("repo was written %d times for invalid input", repo.calls)
		}
	})
}

func TestCreateAccount_NameLimitCountsCharacters(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	repo := &createAccountRepo{}
	svc := WithAIToolUsageAdmin(NewAccountService(repo, internal), aiToolCSMPortalClientID)
	ctx := aiToolCtx(aiToolCSMPortalClientID, "admin@example.com")
	if _, err := svc.CreateAccount(ctx, domain.CreateAccountRequest{Name: strings.Repeat("ශ", maxAccountNameLength)}); err != nil {
		t.Fatalf("a name of exactly %d multibyte characters: %v", maxAccountNameLength, err)
	}
}
