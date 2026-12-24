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
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const testWCRID = "0d2f0b2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"

// testWCRCSMClient is the CSM portal backend's client id in these tests; wcrUserCtx calls through it.
const testWCRCSMClient = "csm-portal-backend"

// fakeWCRRepo records what reaches the repository.
type fakeWCRRepo struct {
	created     []domain.CreateWSO2CloudRequestRequest
	createdBy   string
	stored      *domain.WSO2CloudRequest
	resolveArgs []string
	resolveNil  bool
	deleteOK    bool
	searched    *domain.SearchWSO2CloudRequestsRequest
	// setAccount is what SetBillingAccount returns; setArgs what it was called with.
	setAccount *domain.WSO2CloudRequest
	setArgs    []string
	// linkArgs records SetSalesforceLink calls; linkNil makes it write nothing.
	linkArgs []linkCall
	linkNil  bool
	// claimArgs records Claim calls; claimNil makes it claim nothing. released records ReleaseClaim calls.
	claimArgs []string
	claimNil  bool
	released  []string
	// claimedAt is when Claim grants the claim; zero is now.
	claimedAt time.Time
	// projectBooked is what ProjectBookedByOtherOrg answers; bookingArgs what it was asked.
	projectBooked bool
	bookingArgs   []string
}

func (f *fakeWCRRepo) Create(_ context.Context, by string, req domain.CreateWSO2CloudRequestRequest) (domain.WSO2CloudRequest, error) {
	f.created = append(f.created, req)
	f.createdBy = by
	return domain.WSO2CloudRequest{ID: testWCRID, Type: req.Type, RequestedBy: by, Status: domain.WSO2CloudRequestPending}, nil
}

func (f *fakeWCRRepo) Get(context.Context, string) (domain.WSO2CloudRequest, error) {
	if f.stored == nil {
		return domain.WSO2CloudRequest{}, &apierror.NotFoundError{Msg: "WSO2 Cloud request not found"}
	}
	return *f.stored, nil
}

func (f *fakeWCRRepo) Claim(_ context.Context, id, by string, ttl time.Duration) (*domain.WSO2CloudRequest, error) {
	f.claimArgs = []string{id, by}
	if f.claimNil {
		return nil, nil
	}
	at := f.claimedAt
	if at.IsZero() {
		at = time.Now()
	}
	until := at.Add(ttl)
	f.stored.ApplyClaimedBy, f.stored.ApplyClaimedUntil = &by, &until
	out := *f.stored
	return &out, nil
}

func (f *fakeWCRRepo) ReleaseClaim(_ context.Context, id, by string) (bool, error) {
	f.released = append(f.released, id+" "+by)
	if f.stored != nil {
		f.stored.ApplyClaimedBy, f.stored.ApplyClaimedUntil = nil, nil
	}
	return true, nil
}

// withClaim gives r a claim by who that lapses in d (negative: already lapsed).
func withClaim(r *domain.WSO2CloudRequest, who string, d time.Duration) *domain.WSO2CloudRequest {
	until := time.Now().Add(d)
	r.ApplyClaimedBy, r.ApplyClaimedUntil = &who, &until
	return r
}

func (f *fakeWCRRepo) Search(_ context.Context, req domain.SearchWSO2CloudRequestsRequest) ([]domain.WSO2CloudRequest, int, error) {
	f.searched = &req
	return []domain.WSO2CloudRequest{}, 0, nil
}

func (f *fakeWCRRepo) Resolve(_ context.Context, id string, status domain.WSO2CloudRequestStatus, by string, _ *string) (*domain.WSO2CloudRequest, error) {
	f.resolveArgs = []string{id, string(status), by}
	if f.resolveNil {
		return nil, nil
	}
	out := *f.stored
	out.Status = status
	out.ResolvedBy = &by
	return &out, nil
}

func (f *fakeWCRRepo) Delete(context.Context, string) (bool, error) { return f.deleteOK, nil }

func (f *fakeWCRRepo) ProjectBookedByOtherOrg(_ context.Context, project, org, exclude string) (bool, error) {
	f.bookingArgs = []string{project, org, exclude}
	return f.projectBooked, nil
}

func (f *fakeWCRRepo) SetBillingAccount(_ context.Context, id, accountID string) (*domain.WSO2CloudRequest, error) {
	f.setArgs = []string{id, accountID}
	return f.setAccount, nil
}

func (f *fakeWCRRepo) SetSalesforceLink(_ context.Context, id string, status domain.WSO2CloudSalesforceLinkStatus, linkError *string) (*domain.WSO2CloudRequest, error) {
	f.linkArgs = append(f.linkArgs, linkCall{id: id, status: status, linkError: linkError})
	if f.stored == nil || f.linkNil {
		return nil, nil
	}
	out := *f.stored
	out.SalesforceLinkStatus = &status
	out.SalesforceLinkError = linkError
	return &out, nil
}

type linkCall struct {
	id        string
	status    domain.WSO2CloudSalesforceLinkStatus
	linkError *string
}

func wcrUserCtx(email string) context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: email, ClientID: testWCRCSMClient})
}

// wcrUpgrade is a complete upgrade request; tests change one field at a time.
func wcrUpgrade() domain.CreateWSO2CloudRequestRequest {
	return domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: testCloudOrgID,
		Product: strp("identity"), SubscriptionID: strp("sub-1"), PlanCode: strp("enterprise-identity"),
		UpgradeKind: kindp(domain.WSO2CloudUpgradeInternal), Region: strp("us"),
	}
}

func kindp(k domain.WSO2CloudUpgradeKind) *domain.WSO2CloudUpgradeKind { return &k }

func withUpgrade(change func(*domain.CreateWSO2CloudRequestRequest)) domain.CreateWSO2CloudRequestRequest {
	r := wcrUpgrade()
	change(&r)
	return r
}

func TestWSO2CloudRequestService_CreateValidation(t *testing.T) {
	cases := []struct {
		name    string
		req     domain.CreateWSO2CloudRequestRequest
		wantErr string
	}{
		{"unknown type", domain.CreateWSO2CloudRequestRequest{Type: "rename_user", TargetID: "u1"}, "not a valid WSO2 Cloud request type"},
		{"no target id", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestUnlockUser, TargetID: "  "}, "targetId is required"},
		{"lock needs a reason", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestLockUser, TargetID: "u1", Reason: strp("   ")}, "reason is required for a lock user request"},
		{"disable needs a reason", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestDisableUser, TargetID: "u1"}, "reason is required for a disable user request"},
		{"upgrade needs a subscription", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.SubscriptionID = strp(" ") }), "subscriptionId is required"},
		{"upgrade needs a plan", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.PlanCode = nil }), "planCode is required"},
		{"plan already held", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.PreviousPlanCode = strp("enterprise-identity") }), "already on"},
		{"long plan code", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.PlanCode = strp(strings.Repeat("p", 101)) }), "planCode must be at most 100 characters"},
		{"plan only on an upgrade", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestDeleteOrganization, TargetID: testCloudOrgID, PlanCode: strp("x")}, "only accepted on an upgrade_organization request"},
		{"long reason", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestLockUser, TargetID: "u1", Reason: strp(strings.Repeat("x", 2001))}, "reason must be at most 2000 characters"},
		{"contract end not a date", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.ContractEnd = strp("30/11/2027") }), "contractEnd must be a date"},
		{"contract end in the past", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.ContractEnd = strp("2001-01-01") }), "contractEnd must be after today"},
		{"contract end too far ahead", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.ContractEnd = strp("2999-01-01") }), "within 10 years"},
		{"raise needs a region", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.Region = nil }), "region is required for a raise_ai_credit_limit request"},
		{"raise needs a limit", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.CreditLimit = nil }), "creditLimit is required"},
		{"raise limit too small", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.CreditLimit = int64p(0) }), "creditLimit must be between 1 and 100000000"},
		{"raise limit too large", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.CreditLimit = int64p(100_000_001) }), "creditLimit must be between 1 and 100000000"},
		{"raise needs an end date", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.CreditLimitExpiresOn = nil }), "creditLimitExpiresOn is required"},
		{"raise end date in the past", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.CreditLimitExpiresOn = strp("2001-01-01") }), "must not be before today"},
		{"raise end date too far", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.CreditLimitExpiresOn = strp("2999-01-01") }), "within a year"},
		{"raise needs a reason", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.Reason = nil }), "reason is required for a raise ai credit limit request"},
		{"raise takes no plan", wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) { r.PlanCode = strp("x") }), "only accepted on an upgrade_organization request"},
		{"credit limit only on a raise", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.CreditLimit = int64p(10) }), "only accepted on a raise_ai_credit_limit request"},
		{"contract end only on an upgrade", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestDeleteOrganization, TargetID: testCloudOrgID, ContractEnd: strp("2030-01-01")}, "only accepted on an upgrade_organization request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeWCRRepo{}
			svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
			_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), tc.req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) || !strings.Contains(ve.Msg, tc.wantErr) {
				t.Fatalf("got %v, want a ValidationError containing %q", err, tc.wantErr)
			}
			if len(repo.created) != 0 {
				t.Fatalf("a refused request reached the repository")
			}
		})
	}
}

func TestWSO2CloudRequestService_CreateNormalisesAndUsesTheToken(t *testing.T) {
	repo := &fakeWCRRepo{}
	svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
	_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: " " + testCloudOrgID + " ",
		Reason: strp("  "), Product: strp(" identity "), SubscriptionID: strp(" sub-1 "), PlanCode: strp(" enterprise-identity "),
		PreviousPlanCode: strp(""),
		UpgradeKind:      kindp(domain.WSO2CloudUpgradeInternal), Region: strp(" EU "), ContractEnd: strp(" 2030-11-30 "),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := repo.created[0]
	if got.TargetID != testCloudOrgID || got.Reason != nil {
		t.Fatalf("not normalised: %+v", got)
	}
	if got.Region == nil || *got.Region != "eu" {
		t.Fatalf("an internal upgrade keeps its region, lower-cased: %v", got.Region)
	}
	if *got.Product != "identity" || *got.SubscriptionID != "sub-1" || *got.PlanCode != "enterprise-identity" || got.PreviousPlanCode != nil {
		t.Fatalf("plan fields: %+v", got)
	}
	if got.ContractEnd == nil || *got.ContractEnd != "2030-11-30" {
		t.Fatalf("contract end: %v", got.ContractEnd)
	}
	if repo.createdBy != "engineer@wso2.com" {
		t.Fatalf("requested by %q, want the token's email", repo.createdBy)
	}
}

func TestWSO2CloudRequestService_InternalCallersOnly(t *testing.T) {
	repo := &fakeWCRRepo{}
	svc := NewWSO2CloudRequestService(repo, customerAccess{}, nil, testWCRCSMClient)
	_, err := svc.Create(wcrUserCtx("customer@example.com"), domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestUnlockUser, TargetID: "u1"})
	var fe *apierror.ForbiddenError
	if !errors.As(err, &fe) {
		t.Fatalf("got %v, want ForbiddenError", err)
	}
}

func TestWSO2CloudRequestService_CreateNeedsAPerson(t *testing.T) {
	svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, nil, testWCRCSMClient)
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: "m2m"})
	_, err := svc.Create(ctx, domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestUnlockUser, TargetID: "u1"})
	var ue *apierror.UnauthorizedError
	if !errors.As(err, &ue) {
		t.Fatalf("got %v, want UnauthorizedError", err)
	}
}

func TestWSO2CloudRequestService_Resolve(t *testing.T) {
	pending := func() *domain.WSO2CloudRequest {
		return &domain.WSO2CloudRequest{ID: testWCRID, RequestedBy: "Requester@wso2.com", Status: domain.WSO2CloudRequestPending}
	}
	t.Run("reject needs a remark", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: pending()}, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.Resolve(wcrUserCtx("approver@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestRejected, Remark: strp(" ")})
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "remark is required") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("status must be a decision", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: pending()}, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.Resolve(wcrUserCtx("approver@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestPending})
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("the requester cannot resolve their own request", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: pending()}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.Resolve(wcrUserCtx("requester@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
		var fe *apierror.ForbiddenError
		if !errors.As(err, &fe) {
			t.Fatalf("got %v, want ForbiddenError", err)
		}
		if repo.resolveArgs != nil {
			t.Fatalf("a refused resolve reached the repository")
		}
	})
	t.Run("already resolved", func(t *testing.T) {
		stored := pending()
		stored.Status = domain.WSO2CloudRequestApproved
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: stored}, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.Resolve(wcrUserCtx("approver@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) {
			t.Fatalf("got %v, want ConflictError", err)
		}
	})
	t.Run("resolved by someone else in between", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: withClaim(pending(), "approver@wso2.com", time.Minute), resolveNil: true}, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.Resolve(wcrUserCtx("approver@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) {
			t.Fatalf("got %v, want ConflictError", err)
		}
	})
	t.Run("approve", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: withClaim(pending(), "approver@wso2.com", time.Minute)}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		out, err := svc.Resolve(wcrUserCtx("approver@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
		if err != nil {
			t.Fatal(err)
		}
		if out.Status != domain.WSO2CloudRequestApproved || repo.resolveArgs[2] != "approver@wso2.com" {
			t.Fatalf("got %+v / %v", out, repo.resolveArgs)
		}
	})
	// An approval is recorded only under the approver's own live claim: the change was applied under it, and a lapsed
	// one may have let someone else claim and apply it again.
	for _, tc := range []struct {
		name   string
		stored *domain.WSO2CloudRequest
	}{
		{"approving without a claim is refused", pending()},
		{"approving under a lapsed claim is refused", withClaim(pending(), "approver@wso2.com", -time.Second)},
		{"approving under someone else's claim is refused", withClaim(pending(), "other@wso2.com", time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeWCRRepo{stored: tc.stored}
			_, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Resolve(wcrUserCtx("approver@wso2.com"), testWCRID,
				domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
			var ce *apierror.ConflictError
			if !errors.As(err, &ce) || repo.resolveArgs != nil {
				t.Fatalf("got %v (resolve %v), want a ConflictError and no write", err, repo.resolveArgs)
			}
		})
	}
	t.Run("a claim taken on the approver's other email domain is theirs", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: withClaim(pending(), "Approver@choreolabs.example", time.Minute)}
		if _, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Resolve(wcrUserCtx("approver@wso2.com"), testWCRID,
			domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the requester on another email domain is still the requester", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: withClaim(pending(), "requester@choreolabs.example", time.Minute)}
		_, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Resolve(wcrUserCtx("requester@choreolabs.example"), testWCRID,
			domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
		var fe *apierror.ForbiddenError
		if !errors.As(err, &fe) || repo.resolveArgs != nil {
			t.Fatalf("got %v, want ForbiddenError", err)
		}
	})
	t.Run("approving checks the dates again", func(t *testing.T) {
		stored := withClaim(pending(), "approver@wso2.com", time.Minute)
		// Yesterday: the claim was taken at most a few minutes ago, so this is past whatever the time of day.
		stored.Type, stored.ContractEnd = domain.WSO2CloudRequestUpgradeOrganization, strp(time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly))
		repo := &fakeWCRRepo{stored: stored}
		_, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Resolve(wcrUserCtx("approver@wso2.com"), testWCRID,
			domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "contract end") || repo.resolveArgs != nil {
			t.Fatalf("got %v, want the contract end ConflictError", err)
		}
	})
	t.Run("unknown request", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.Resolve(wcrUserCtx("approver@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
		var ne *apierror.NotFoundError
		if !errors.As(err, &ne) {
			t.Fatalf("got %v, want NotFoundError", err)
		}
	})
}

func TestWSO2CloudRequestService_Delete(t *testing.T) {
	t.Run("only a pending request", func(t *testing.T) {
		stored := &domain.WSO2CloudRequest{ID: testWCRID, Status: domain.WSO2CloudRequestRejected}
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: stored}, internalAccess{}, nil, testWCRCSMClient)
		err := svc.Delete(wcrUserCtx("a@wso2.com"), testWCRID)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) {
			t.Fatalf("got %v, want ConflictError", err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, nil, testWCRCSMClient)
		var ne *apierror.NotFoundError
		if err := svc.Delete(wcrUserCtx("a@wso2.com"), testWCRID); !errors.As(err, &ne) {
			t.Fatalf("got %v, want NotFoundError", err)
		}
	})
	t.Run("bad id", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, nil, testWCRCSMClient)
		var ve *apierror.ValidationError
		if err := svc.Delete(wcrUserCtx("a@wso2.com"), "nope"); !errors.As(err, &ve) {
			t.Fatalf("got %v, want ValidationError", err)
		}
	})
}

func TestWSO2CloudRequestService_SearchValidatesFilters(t *testing.T) {
	repo := &fakeWCRRepo{}
	svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
	_, err := svc.Search(wcrUserCtx("a@wso2.com"), domain.SearchWSO2CloudRequestsRequest{
		Filters: domain.SearchWSO2CloudRequestsFilters{Statuses: []domain.WSO2CloudRequestStatus{"cancelled"}},
	})
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("got %v, want ValidationError", err)
	}
	out, err := svc.Search(wcrUserCtx("a@wso2.com"), domain.SearchWSO2CloudRequestsRequest{
		Filters: domain.SearchWSO2CloudRequestsFilters{TargetID: strp("  ")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if repo.searched.Filters.TargetID != nil || out.Limit != defaultLimit {
		t.Fatalf("blank target id kept or no default limit: %+v / %+v", repo.searched.Filters, out)
	}
}

func TestWSO2CloudRequestService_SetBillingAccount(t *testing.T) {
	pendingUpgrade := func(account *string) *domain.WSO2CloudRequest {
		return &domain.WSO2CloudRequest{ID: testWCRID, Type: domain.WSO2CloudRequestUpgradeOrganization,
			Status: domain.WSO2CloudRequestPending, BillingAccountID: account}
	}
	t.Run("records a trimmed id", func(t *testing.T) {
		repo := &fakeWCRRepo{setAccount: pendingUpgrade(strp("ba-1"))}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		got, err := svc.SetBillingAccount(wcrUserCtx("approver@wso2.com"), testWCRID, domain.SetWSO2CloudBillingAccountRequest{BillingAccountID: " ba-1 "})
		if err != nil || *got.BillingAccountID != "ba-1" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if repo.setArgs[1] != "ba-1" {
			t.Fatalf("repository got %q", repo.setArgs[1])
		}
	})
	t.Run("the same id again is accepted", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: pendingUpgrade(strp("ba-1"))}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		if _, err := svc.SetBillingAccount(wcrUserCtx("approver@wso2.com"), testWCRID, domain.SetWSO2CloudBillingAccountRequest{BillingAccountID: "ba-1"}); err != nil {
			t.Fatal(err)
		}
	})
	cases := []struct {
		name   string
		stored *domain.WSO2CloudRequest
		body   string
		check  func(error) bool
	}{
		{"blank id", nil, " ", func(err error) bool { var ve *apierror.ValidationError; return errors.As(err, &ve) }},
		{"not found", nil, "ba-1", func(err error) bool { var ne *apierror.NotFoundError; return errors.As(err, &ne) }},
		{"a different id", pendingUpgrade(strp("ba-0")), "ba-1", func(err error) bool { var ce *apierror.ConflictError; return errors.As(err, &ce) }},
		{"not an upgrade", &domain.WSO2CloudRequest{ID: testWCRID, Type: domain.WSO2CloudRequestLockUser, Status: domain.WSO2CloudRequestPending}, "ba-1",
			func(err error) bool { var ve *apierror.ValidationError; return errors.As(err, &ve) }},
		{"already resolved", &domain.WSO2CloudRequest{ID: testWCRID, Type: domain.WSO2CloudRequestUpgradeOrganization, Status: domain.WSO2CloudRequestRejected}, "ba-1",
			func(err error) bool { var ce *apierror.ConflictError; return errors.As(err, &ce) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: tc.stored}, internalAccess{}, nil, testWCRCSMClient)
			_, err := svc.SetBillingAccount(wcrUserCtx("approver@wso2.com"), testWCRID, domain.SetWSO2CloudBillingAccountRequest{BillingAccountID: tc.body})
			if !tc.check(err) {
				t.Fatalf("unexpected error %v", err)
			}
		})
	}
	t.Run("needs a user token", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.SetBillingAccount(context.Background(), testWCRID, domain.SetWSO2CloudBillingAccountRequest{BillingAccountID: "ba-1"})
		var ue *apierror.UnauthorizedError
		if !errors.As(err, &ue) {
			t.Fatalf("got %v", err)
		}
	})
}

// An approval's dates are checked as of when its claim was taken: a claim taken just before midnight (UTC) still
// records an upgrade whose contract ends the next day, though that day has begun by the time it is recorded.
func TestWSO2CloudDatesCheckedAtClaimTime(t *testing.T) {
	midnight := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	until := midnight.Add(wso2CloudClaimTTL - 2*time.Minute) // taken at 23:58 the day before
	r := domain.WSO2CloudRequest{Type: domain.WSO2CloudRequestUpgradeOrganization, ContractEnd: strp("2026-12-22"), ApplyClaimedUntil: &until}
	if got := wso2CloudClaimTakenAt(r); !got.Equal(midnight.Add(-2 * time.Minute)) {
		t.Fatalf("claim taken at %v", got)
	}
	if err := checkWSO2CloudDatesStillAhead(r, wso2CloudClaimTakenAt(r)); err != nil {
		t.Fatalf("checked at the claim: %v", err)
	}
	if err := checkWSO2CloudDatesStillAhead(r, midnight.Add(time.Minute)); err == nil {
		t.Fatal("checked after midnight: want the contract end refused")
	}
}

// Through Claim and Resolve, with the clock either side of midnight (UTC) on the day the contract ends.
func TestWSO2CloudRequestService_ApprovalAcrossMidnight(t *testing.T) {
	midnight := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	before, after := midnight.Add(-time.Minute), midnight.Add(time.Minute)
	setup := func(claimedAt time.Time) (*fakeWCRRepo, *wso2CloudRequestService) {
		repo := &fakeWCRRepo{claimedAt: claimedAt, stored: &domain.WSO2CloudRequest{
			ID: testWCRID, Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: testCloudOrgID,
			RequestedBy: "requester@wso2.com", Status: domain.WSO2CloudRequestPending, ContractEnd: strp("2026-12-22"),
		}}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).(*wso2CloudRequestService)
		svc.now = func() time.Time { return before }
		return repo, svc
	}
	ctx := wcrUserCtx("approver@wso2.com")

	t.Run("claimed before midnight, recorded after it", func(t *testing.T) {
		repo, svc := setup(before)
		if _, err := svc.Claim(ctx, testWCRID); err != nil {
			t.Fatal(err)
		}
		svc.now = func() time.Time { return after }
		if _, err := svc.Resolve(ctx, testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved}); err != nil {
			t.Fatalf("the change was applied under a claim taken in time, but its approval was refused: %v", err)
		}
		if repo.resolveArgs == nil {
			t.Fatal("the approval was not recorded")
		}
	})
	t.Run("midnight passes before the claim is granted", func(t *testing.T) {
		repo, svc := setup(after)
		_, err := svc.Claim(ctx, testWCRID)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "contract end") {
			t.Fatalf("got %v, want the contract end ConflictError", err)
		}
		if repo.claimArgs == nil || len(repo.released) != 1 {
			t.Fatalf("claimed %v, released %v: want the claim taken and released", repo.claimArgs, repo.released)
		}
	})
}

func TestCheckWSO2CloudContractEnd(t *testing.T) {
	now := time.Date(2026, 12, 3, 23, 30, 0, 0, time.UTC)
	for value, ok := range map[string]bool{
		"2026-12-03": false, // today
		"2026-12-04": true,
		"2036-12-03": true, // ten years ahead
		"2036-12-04": false,
		"2027-02-30": false,
	} {
		if err := checkWSO2CloudContractEnd(value, now); (err == nil) != ok {
			t.Errorf("%s: %v, want ok=%v", value, err, ok)
		}
	}
}

func int64p(v int64) *int64 { return &v }

// wcrRaise is a complete AI credit limit request, changed by change.
func wcrRaise(change func(*domain.CreateWSO2CloudRequestRequest)) domain.CreateWSO2CloudRequestRequest {
	r := domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestRaiseAICreditLimit, TargetID: testCloudOrgID,
		Reason: strp("https://example.com/T-1 PoC"), Region: strp("us"),
		CreditLimit: int64p(40000), CreditLimitExpiresOn: strp(time.Now().UTC().AddDate(0, 1, 0).Format(time.DateOnly)),
	}
	change(&r)
	return r
}

func TestWSO2CloudRequestService_CreateCreditLimit(t *testing.T) {
	repo := &fakeWCRRepo{}
	svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
	expires := time.Now().UTC().Format(time.DateOnly) // today is allowed: the override lasts to the end of it
	_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), wcrRaise(func(r *domain.CreateWSO2CloudRequestRequest) {
		r.Region, r.CreditLimitExpiresOn = strp(" EU "), strp(" "+expires+" ")
		r.PreviousCreditLimit, r.CreditPlanCode = int64p(20000), strp(" free ")
	}))
	if err != nil {
		t.Fatal(err)
	}
	got := repo.created[0]
	if *got.Region != "eu" || *got.CreditLimit != 40000 || *got.CreditLimitExpiresOn != expires ||
		*got.PreviousCreditLimit != 20000 || *got.CreditPlanCode != "free" {
		t.Fatalf("stored %+v", got)
	}
}

func TestWSO2CloudRequestService_OrganizationTargetsAreStoredLowerCase(t *testing.T) {
	upper := strings.ToUpper(testCloudOrgID)
	repo := &fakeWCRRepo{}
	svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
	if _, err := svc.Create(wcrUserCtx("engineer@wso2.com"), withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.TargetID = " " + upper + " " })); err != nil {
		t.Fatal(err)
	}
	if got := repo.created[0].TargetID; got != testCloudOrgID {
		t.Fatalf("stored target %q, want the organization's UUID lower-cased", got)
	}
	for _, typ := range []domain.WSO2CloudRequestType{
		domain.WSO2CloudRequestDeleteOrganization, domain.WSO2CloudRequestUpgradeOrganization, domain.WSO2CloudRequestRaiseAICreditLimit,
	} {
		if got := canonicalWSO2CloudTarget(typ, upper); got != testCloudOrgID {
			t.Fatalf("%s: %q, want it lower-cased", typ, got)
		}
	}
	if got := canonicalWSO2CloudTarget(domain.WSO2CloudRequestLockUser, "User-ABC"); got != "User-ABC" {
		t.Fatalf("a user's id is opaque and keeps its case: %q", got)
	}
}

func TestWSO2CloudRequestService_SearchTargetFilter(t *testing.T) {
	// The repository compares the target case-insensitively (an upper-case org UUID finds its requests with or
	// without a types filter), so the service passes it on as typed; a search for organization requests only must
	// name a UUID.
	upper := strings.ToUpper(testCloudOrgID)
	for _, tc := range []struct {
		name    string
		target  string
		types   []domain.WSO2CloudRequestType
		wantErr bool
	}{
		{"organization types", upper, []domain.WSO2CloudRequestType{domain.WSO2CloudRequestUpgradeOrganization}, false},
		{"no types", upper, nil, false},
		{"mixed types", upper, []domain.WSO2CloudRequestType{domain.WSO2CloudRequestLockUser, domain.WSO2CloudRequestUpgradeOrganization}, false},
		{"organization types need a UUID", "..", []domain.WSO2CloudRequestType{domain.WSO2CloudRequestDeleteOrganization}, true},
		{"user types take any id", "user-1", []domain.WSO2CloudRequestType{domain.WSO2CloudRequestLockUser}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeWCRRepo{}
			svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
			_, err := svc.Search(wcrUserCtx("e@wso2.com"), domain.SearchWSO2CloudRequestsRequest{
				Filters: domain.SearchWSO2CloudRequestsFilters{TargetID: strp(tc.target), Types: tc.types},
			})
			var ve *apierror.ValidationError
			if tc.wantErr {
				if !errors.As(err, &ve) || repo.searched != nil {
					t.Fatalf("err = %v, searched = %v; want a ValidationError and no search", err, repo.searched)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := *repo.searched.Filters.TargetID; got != tc.target {
				t.Fatalf("filter = %q, want %q", got, tc.target)
			}
		})
	}
}
