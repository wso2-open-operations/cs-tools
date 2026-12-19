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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// actorRecordingRepo notes, for each write, the person the audit log would name (migration 0325 audits the table).
type actorRecordingRepo struct {
	*fakeWCRRepo
	actors map[string]string
}

func (r *actorRecordingRepo) note(ctx context.Context, write string) {
	r.actors[write] = repository.AuditActorFromContext(ctx)
}

func (r *actorRecordingRepo) Resolve(ctx context.Context, id string, status domain.WSO2CloudRequestStatus, by string, remark *string) (*domain.WSO2CloudRequest, error) {
	r.note(ctx, "Resolve")
	return r.fakeWCRRepo.Resolve(ctx, id, status, by, remark)
}

func (r *actorRecordingRepo) Claim(ctx context.Context, id, by string, ttl time.Duration) (*domain.WSO2CloudRequest, error) {
	r.note(ctx, "Claim")
	return r.fakeWCRRepo.Claim(ctx, id, by, ttl)
}

func (r *actorRecordingRepo) ReleaseClaim(ctx context.Context, id, by string) (bool, error) {
	r.note(ctx, "ReleaseClaim")
	return r.fakeWCRRepo.ReleaseClaim(ctx, id, by)
}

func (r *actorRecordingRepo) Delete(ctx context.Context, id string) (bool, error) {
	r.note(ctx, "Delete")
	return r.fakeWCRRepo.Delete(ctx, id)
}

func (r *actorRecordingRepo) SetBillingAccount(ctx context.Context, id, accountID string) (*domain.WSO2CloudRequest, error) {
	r.note(ctx, "SetBillingAccount")
	return r.fakeWCRRepo.SetBillingAccount(ctx, id, accountID)
}

func (r *actorRecordingRepo) SetSalesforceLink(ctx context.Context, id string, status domain.WSO2CloudSalesforceLinkStatus, linkError *string) (*domain.WSO2CloudRequest, error) {
	r.note(ctx, "SetSalesforceLink")
	return r.fakeWCRRepo.SetSalesforceLink(ctx, id, status, linkError)
}

// auditPendingUpgrade is a pending upgrade raised by someone other than the approver.
func auditPendingUpgrade() *domain.WSO2CloudRequest {
	return &domain.WSO2CloudRequest{ID: testWCRID, Type: domain.WSO2CloudRequestUpgradeOrganization,
		RequestedBy: "requester@wso2.com", Status: domain.WSO2CloudRequestPending}
}

// Every write to a request names the person it is made for, so the audit log records them rather than the
// database role.
func TestWSO2CloudRequestService_WritesNameThePerson(t *testing.T) {
	const approver = "approver@wso2.com"
	newRepo := func(stored *domain.WSO2CloudRequest) *actorRecordingRepo {
		return &actorRecordingRepo{fakeWCRRepo: &fakeWCRRepo{stored: stored, deleteOK: true}, actors: map[string]string{}}
	}
	check := func(t *testing.T, repo *actorRecordingRepo, write string) {
		t.Helper()
		got, ok := repo.actors[write]
		if !ok {
			t.Fatalf("%s did not reach the repository", write)
		}
		if got != approver {
			t.Fatalf("%s named %q, want %q", write, got, approver)
		}
	}

	t.Run("resolve, claim and release", func(t *testing.T) {
		repo := newRepo(auditPendingUpgrade())
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		if _, err := svc.Claim(wcrUserCtx(approver), testWCRID); err != nil {
			t.Fatal(err)
		}
		if err := svc.ReleaseClaim(wcrUserCtx(approver), testWCRID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Resolve(wcrUserCtx(approver), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved}); err != nil {
			t.Fatal(err)
		}
		for _, write := range []string{"Claim", "ReleaseClaim", "Resolve"} {
			check(t, repo, write)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		repo := newRepo(auditPendingUpgrade())
		if err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Delete(wcrUserCtx(approver), testWCRID); err != nil {
			t.Fatal(err)
		}
		check(t, repo, "Delete")
	})
	t.Run("the billing account", func(t *testing.T) {
		repo := newRepo(auditPendingUpgrade())
		repo.setAccount = auditPendingUpgrade()
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		if _, err := svc.SetBillingAccount(wcrUserCtx(approver), testWCRID, domain.SetWSO2CloudBillingAccountRequest{BillingAccountID: "ba-1"}); err != nil {
			t.Fatal(err)
		}
		check(t, repo, "SetBillingAccount")
	})
	t.Run("the Salesforce link", func(t *testing.T) {
		repo := newRepo(storedCustomerUpgrade())
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, subscribedSF(), testWCRCSMClient)
		if _, err := svc.LinkSalesforce(wcrUserCtx(approver), testWCRID, "acme"); err != nil {
			t.Fatal(err)
		}
		check(t, repo, "SetSalesforceLink")
	})
}
