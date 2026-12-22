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

func pendingWCR() *domain.WSO2CloudRequest {
	return &domain.WSO2CloudRequest{ID: testWCRID, RequestedBy: "requester@wso2.com", Status: domain.WSO2CloudRequestPending}
}

// claimedWCR is a pending request whose approval someone else is applying.
func claimedWCR() *domain.WSO2CloudRequest {
	r := pendingWCR()
	until := time.Now().Add(time.Minute)
	r.ApplyClaimedBy, r.ApplyClaimedUntil = strp("other@wso2.com"), &until
	return r
}

func TestWSO2CloudRequestService_WritesOnlyThroughTheCSMBackend(t *testing.T) {
	other := auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "approver@wso2.com", ClientID: "some-other-client"})
	calls := map[string]func(WSO2CloudRequestService) error{
		"resolve": func(s WSO2CloudRequestService) error {
			_, err := s.Resolve(other, testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved})
			return err
		},
		"claim":   func(s WSO2CloudRequestService) error { _, err := s.Claim(other, testWCRID); return err },
		"release": func(s WSO2CloudRequestService) error { return s.ReleaseClaim(other, testWCRID) },
		"delete":  func(s WSO2CloudRequestService) error { return s.Delete(other, testWCRID) },
		"billing account": func(s WSO2CloudRequestService) error {
			_, err := s.SetBillingAccount(other, testWCRID, domain.SetWSO2CloudBillingAccountRequest{BillingAccountID: "ba-1"})
			return err
		},
		"salesforce link": func(s WSO2CloudRequestService) error {
			_, err := s.LinkSalesforce(other, testWCRID, "acme")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			repo := &fakeWCRRepo{stored: pendingWCR(), deleteOK: true}
			err := call(NewWSO2CloudRequestService(repo, internalAccess{}, subscribedSF(), testWCRCSMClient))
			var fe *apierror.ForbiddenError
			if !errors.As(err, &fe) || !strings.Contains(fe.Msg, "through the CSM Portal") {
				t.Fatalf("got %v, want the CSM Portal refusal", err)
			}
			if repo.resolveArgs != nil || repo.claimArgs != nil || repo.released != nil || repo.setArgs != nil {
				t.Fatalf("nothing should reach the repository: %+v", repo)
			}
		})
	}
	t.Run("no CSM backend client configured refuses too", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: pendingWCR()}, internalAccess{}, nil, "")
		_, err := svc.Claim(wcrUserCtx("approver@wso2.com"), testWCRID)
		var fe *apierror.ForbiddenError
		if !errors.As(err, &fe) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestWSO2CloudRequestService_Claim(t *testing.T) {
	t.Run("an approver claims a pending request", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: pendingWCR()}
		got, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Claim(wcrUserCtx("approver@wso2.com"), testWCRID)
		if err != nil || got.ApplyClaimedBy == nil || *got.ApplyClaimedBy != "approver@wso2.com" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if repo.claimArgs[1] != "approver@wso2.com" {
			t.Fatalf("claimed by %v", repo.claimArgs)
		}
	})
	t.Run("the requester cannot claim their own request", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: pendingWCR()}
		_, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Claim(wcrUserCtx("Requester@wso2.com"), testWCRID)
		var fe *apierror.ForbiddenError
		if !errors.As(err, &fe) || repo.claimArgs != nil {
			t.Fatalf("got %v, claim %v", err, repo.claimArgs)
		}
	})
	t.Run("a request someone else is applying is a conflict that does not name them (it is logged)", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: claimedWCR(), claimNil: true}
		_, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Claim(wcrUserCtx("approver@wso2.com"), testWCRID)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "being approved") || strings.Contains(ce.Msg, "@") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a request no longer pending is a conflict", func(t *testing.T) {
		stored := pendingWCR()
		stored.Status = domain.WSO2CloudRequestRejected
		_, err := NewWSO2CloudRequestService(&fakeWCRRepo{stored: stored}, internalAccess{}, nil, testWCRCSMClient).Claim(wcrUserCtx("approver@wso2.com"), testWCRID)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "already been rejected") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a request whose dates have passed is not claimed", func(t *testing.T) {
		yesterday := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
		today := time.Now().UTC().Format(time.DateOnly)
		for name, stored := range map[string]*domain.WSO2CloudRequest{
			"contract end yesterday": {ID: testWCRID, RequestedBy: "requester@wso2.com", Status: domain.WSO2CloudRequestPending,
				Type: domain.WSO2CloudRequestUpgradeOrganization, ContractEnd: strp(yesterday)},
			"contract end today": {ID: testWCRID, RequestedBy: "requester@wso2.com", Status: domain.WSO2CloudRequestPending,
				Type: domain.WSO2CloudRequestUpgradeOrganization, ContractEnd: strp(today)},
			"allowance ended yesterday": {ID: testWCRID, RequestedBy: "requester@wso2.com", Status: domain.WSO2CloudRequestPending,
				Type: domain.WSO2CloudRequestRaiseAICreditLimit, CreditLimitExpiresOn: strp(yesterday)},
		} {
			t.Run(name, func(t *testing.T) {
				repo := &fakeWCRRepo{stored: stored}
				_, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Claim(wcrUserCtx("approver@wso2.com"), testWCRID)
				var ce *apierror.ConflictError
				if !errors.As(err, &ce) || repo.claimArgs != nil {
					t.Fatalf("got %v, claim %v", err, repo.claimArgs)
				}
			})
		}
	})
	t.Run("an allowance ending today can still be claimed", func(t *testing.T) {
		// A fixed clock, so the test cannot straddle UTC midnight.
		now := time.Date(2026, 12, 3, 23, 59, 0, 0, time.UTC)
		stored := pendingWCR()
		stored.Type = domain.WSO2CloudRequestRaiseAICreditLimit
		stored.CreditLimitExpiresOn = strp("2026-12-03")
		if err := checkWSO2CloudDatesStillAhead(*stored, now); err != nil {
			t.Fatalf("ending today: %v", err)
		}
		stored.CreditLimitExpiresOn = strp("2026-12-02")
		if err := checkWSO2CloudDatesStillAhead(*stored, now); err == nil {
			t.Fatal("an allowance that ended yesterday must be refused")
		}
	})
	t.Run("release drops the caller's claim", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: pendingWCR()}
		if err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).ReleaseClaim(wcrUserCtx("approver@wso2.com"), testWCRID); err != nil {
			t.Fatal(err)
		}
		if len(repo.released) != 1 || repo.released[0] != testWCRID+" approver@wso2.com" {
			t.Fatalf("released %v", repo.released)
		}
	})
}

func TestWSO2CloudRequestService_ClaimedRequestCannotBeRejectedOrCancelled(t *testing.T) {
	t.Run("reject", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: claimedWCR(), resolveNil: true}
		_, err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Resolve(wcrUserCtx("approver@wso2.com"), testWCRID,
			domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestRejected, Remark: strp("no")})
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "cannot be decided now") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: claimedWCR(), deleteOK: false}
		err := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient).Delete(wcrUserCtx("requester@wso2.com"), testWCRID)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "cannot be cancelled now") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestWSO2CloudRequestService_RejectsNULCharacters(t *testing.T) {
	svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: pendingWCR()}, internalAccess{}, nil, testWCRCSMClient)
	_, err := svc.Create(wcrUserCtx("e@wso2.com"), domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestLockUser, TargetID: "u1", Reason: strp("A\x00B"),
	})
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "reason must not contain a NUL") {
		t.Fatalf("create: got %v", err)
	}
	_, err = svc.Resolve(wcrUserCtx("approver@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestRejected, Remark: strp("no\x00")})
	if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "remark must not contain a NUL") {
		t.Fatalf("resolve: got %v", err)
	}
	_, err = svc.SetBillingAccount(wcrUserCtx("approver@wso2.com"), testWCRID, domain.SetWSO2CloudBillingAccountRequest{BillingAccountID: "ba\x00"})
	if !errors.As(err, &ve) {
		t.Fatalf("billing account: got %v", err)
	}
}

func TestWSO2CloudRequestService_LinkSalesforceEdges(t *testing.T) {
	t.Run("a late failure does not overwrite a link made meanwhile", func(t *testing.T) {
		stored := storedCustomerUpgrade()
		linked := domain.WSO2CloudSalesforceLinked
		sf := subscribedSF()
		sf.linkErr = &apierror.ServiceUnavailableError{Msg: "slow"}
		repo := &fakeWCRRepo{stored: stored, linkNil: true}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient)
		// The early "already linked" check passed; another call stored linked before this one finished.
		sf.onLink = func() { stored.SalesforceLinkStatus = &linked }
		got, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme")
		if err != nil || got.SalesforceLinkStatus == nil || *got.SalesforceLinkStatus != linked {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("a caller that gave up still has the outcome recorded", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
		ctx, cancel := context.WithCancel(wcrUserCtx("approver@wso2.com"))
		sf := subscribedSF()
		sf.onLink = cancel
		sf.linkErr = context.Canceled
		_, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).LinkSalesforce(ctx, testWCRID, "acme")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		if len(repo.linkArgs) != 1 || repo.linkArgs[0].status != domain.WSO2CloudSalesforceFailed ||
			!strings.Contains(*repo.linkArgs[0].linkError, "may or may not") {
			t.Fatalf("recorded %+v", repo.linkArgs)
		}
	})
	t.Run("the link call leaves time to record its outcome", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if d, ok := linkTimeout(ctx); !ok || d > 3*time.Second+100*time.Millisecond {
			t.Fatalf("link timeout %v (%v) leaves too little of an 8s deadline", d, ok)
		}
		if d, ok := linkTimeout(context.Background()); !ok || d != wso2CloudLinkTimeout {
			t.Fatalf("no deadline: %v", d)
		}
	})
	t.Run("a short budget is not raised", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5500*time.Millisecond)
		defer cancel()
		if d, ok := linkTimeout(ctx); !ok || d > 600*time.Millisecond {
			t.Fatalf("with 5.5s left the link may take about 0.5s, got %v (%v)", d, ok)
		}
	})
	t.Run("with no budget left the link is skipped and recorded as failed", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(wcrUserCtx("approver@wso2.com"), 4*time.Second)
		defer cancel()
		if _, ok := linkTimeout(ctx); ok {
			t.Fatal("4s left is less than the time reserved to record the outcome")
		}
		repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
		sf := subscribedSF()
		if _, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).LinkSalesforce(ctx, testWCRID, "acme"); err != nil {
			t.Fatal(err)
		}
		if len(sf.links) != 0 {
			t.Fatal("Salesforce must not be called with no time left")
		}
		if len(repo.linkArgs) != 1 || repo.linkArgs[0].status != domain.WSO2CloudSalesforceFailed ||
			!strings.Contains(*repo.linkArgs[0].linkError, "no time left") {
			t.Fatalf("recorded %+v", repo.linkArgs)
		}
	})
}
