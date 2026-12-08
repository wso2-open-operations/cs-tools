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
	enabled bool
}

func (r *aiToolAccountRepo) SetAIToolUsageEnabled(_ context.Context, id string, enabled bool) (repository.AccountRow, error) {
	r.calls++
	r.enabled = enabled
	return repository.AccountRow{ID: id, Name: "Acme", AiToolUsageEnabled: &enabled}, nil
}

func aiToolCtx(clientID, email string) context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{ClientID: clientID, UserEmail: email})
}

// TestSetAIToolUsage_OnlyTheCSMPortalBackendActingForAPerson pins who may change
// the setting: the CSM portal backend with a signed-in internal person, and nobody
// else (another client, a service credential with no person, a customer).
func TestSetAIToolUsage_OnlyTheCSMPortalBackendActingForAPerson(t *testing.T) {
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
			got, err := svc.SetAIToolUsage(tc.ctx, domain.SetAccountAIToolUsageRequest{ID: healthDetailAccountID, Enabled: &off})
			if tc.wantAllow {
				if err != nil {
					t.Fatalf("SetAIToolUsage: %v", err)
				}
				if repo.calls != 1 || repo.enabled {
					t.Fatalf("repo calls = %d enabled = %v, want 1 and false", repo.calls, repo.enabled)
				}
				if got.AiToolUsageEnabled == nil || *got.AiToolUsageEnabled {
					t.Fatalf("AiToolUsageEnabled = %v, want false", got.AiToolUsageEnabled)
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

func TestSetAIToolUsage_ValidatesTheRequest(t *testing.T) {
	internal := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}
	on := true
	svc := WithAIToolUsageAdmin(NewAccountService(&aiToolAccountRepo{}, internal), aiToolCSMPortalClientID)
	ctx := aiToolCtx(aiToolCSMPortalClientID, "admin@example.com")
	for name, req := range map[string]domain.SetAccountAIToolUsageRequest{
		"malformed id":    {ID: "not-a-uuid", Enabled: &on},
		"missing enabled": {ID: healthDetailAccountID},
	} {
		var verr *apierror.ValidationError
		if _, err := svc.SetAIToolUsage(ctx, req); !errors.As(err, &verr) {
			t.Errorf("%s: err = %v, want ValidationError", name, err)
		}
	}
}
