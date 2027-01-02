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

// The approval request SQL against a live PostgreSQL: the second-person rule
// and the pending-only rule under the row lock, the banner content hash that
// gates publishing, and the announcement state moving with its request. The
// service tests use fakes, so none of this is visible to them. Skipped unless
// ENTITY_TEST_DATABASE_URL is set; apply every migration first (see
// schedule_repo_integration_test.go):
//
//	ENTITY_TEST_DATABASE_URL="postgres:///entity_test" go test -v -run ApprovalIntegration ./internal/repository/

package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	apRequester = "ap.requester@example.test"
	apApprover  = "ap.approver@example.test"
)

type approvalFixture struct {
	pool      *pgxpool.Pool
	approvals repository.ApprovalRequestRepository
	banners   repository.PortalBannerRepository
	anns      repository.AnnouncementRequestRepository
	tag       string
}

func newApprovalFixture(t *testing.T) *approvalFixture {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	f := &approvalFixture{
		pool:      pool,
		approvals: repository.NewApprovalRequestRepository(pool),
		banners:   repository.NewPortalBannerRepository(pool),
		anns:      repository.NewAnnouncementRequestRepository(pool),
		tag:       fmt.Sprintf("approval-it-%d", time.Now().UnixNano()),
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM approval_request WHERE created_by = $1 OR requested_by IN ($2, $3)
			OR entity_id IN (SELECT id FROM portal_banner WHERE created_by = $1)
			OR entity_id IN (SELECT id FROM announcement_requests WHERE created_by = $1)`, f.tag, apRequester, apApprover)
		_, _ = pool.Exec(ctx, `DELETE FROM portal_banner WHERE created_by = $1`, f.tag)
		_, _ = pool.Exec(ctx, `DELETE FROM announcement_requests WHERE created_by = $1`, f.tag)
	})
	return f
}

func (f *approvalFixture) draftBanner(t *testing.T, html string) domain.PortalBanner {
	t.Helper()
	b, err := f.banners.Create(context.Background(), f.tag, domain.SavePortalBannerRequest{
		Status: domain.PortalBannerDraft, SortOrder: 0, VisibleInCsmPortal: true, HTML: html,
	})
	if err != nil {
		t.Fatalf("create banner: %v", err)
	}
	return b
}

func (f *approvalFixture) saveBanner(b domain.PortalBanner, status, html string) (*domain.PortalBanner, error) {
	return f.banners.Update(context.Background(), f.tag, b.ID, domain.SavePortalBannerRequest{
		Status: status, SortOrder: b.SortOrder, VisibleInCustomerPortal: b.VisibleInCustomerPortal,
		VisibleInCsmPortal: b.VisibleInCsmPortal, HTML: html, StartsAt: b.StartsAt, ExpiresAt: b.ExpiresAt,
	})
}

func (f *approvalFixture) ask(t *testing.T, b domain.PortalBanner) domain.ApprovalRequest {
	t.Helper()
	req, err := f.approvals.Create(context.Background(), repository.ApprovalRequestCreate{
		EntityType: domain.ApprovalEntityBanner, EntityID: b.ID, RequestedBy: apRequester,
	})
	if err != nil {
		t.Fatalf("create approval request: %v", err)
	}
	return req
}

func wantCode(t *testing.T, err error, want string) {
	t.Helper()
	var ce *apierror.ConflictError
	var fe *apierror.ForbiddenError
	switch {
	case errors.As(err, &ce):
		if ce.Code != want {
			t.Fatalf("conflict code = %q, want %q (%v)", ce.Code, want, err)
		}
	case errors.As(err, &fe):
		if fe.Code != want {
			t.Fatalf("forbidden code = %q, want %q (%v)", fe.Code, want, err)
		}
	default:
		t.Fatalf("err = %v, want code %q", err, want)
	}
}

func TestApprovalIntegrationBannerFlow(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()
	b := f.draftBanner(t, `<div data-banner="1">Maintenance on Friday</div>`)

	t.Run("a draft banner is asked for once", func(t *testing.T) {
		req := f.ask(t, b)
		if req.Status != domain.ApprovalStatusPending || req.ContentHash == nil || req.RequestedBy != apRequester {
			t.Fatalf("request = %+v", req)
		}
		if req.Title != "Banner: Maintenance on Friday" {
			t.Fatalf("title = %q", req.Title)
		}
		_, err := f.approvals.Create(ctx, repository.ApprovalRequestCreate{EntityType: domain.ApprovalEntityBanner, EntityID: b.ID, RequestedBy: apRequester})
		wantCode(t, err, domain.ApprovalCodeAlreadyPending)
	})

	pending, err := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityBanner, b.ID)
	if err != nil || pending == nil {
		t.Fatalf("latest = %v, %v", pending, err)
	}

	t.Run("a banner cannot publish while only pending", func(t *testing.T) {
		_, err := f.saveBanner(b, domain.PortalBannerPublished, b.HTML)
		wantCode(t, err, domain.ApprovalCodeRequired)
	})

	t.Run("the requester can neither approve nor reject their own request", func(t *testing.T) {
		for _, action := range []string{repository.ApprovalActionApprove, repository.ApprovalActionReject} {
			_, err := f.approvals.Decide(ctx, pending.ID, repository.ApprovalDecision{Action: action, ActorEmail: "AP.Requester@example.test", Note: "n"})
			wantCode(t, err, domain.ApprovalCodeSelfDecision)
		}
	})

	t.Run("only the requester can cancel", func(t *testing.T) {
		_, err := f.approvals.Decide(ctx, pending.ID, repository.ApprovalDecision{Action: repository.ApprovalActionCancel, ActorEmail: apApprover})
		wantCode(t, err, domain.ApprovalCodeRequesterOnly)
	})

	t.Run("another person approves, once", func(t *testing.T) {
		got, err := f.approvals.Decide(ctx, pending.ID, repository.ApprovalDecision{Action: repository.ApprovalActionApprove, ActorEmail: apApprover, Note: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != domain.ApprovalStatusApproved || got.ApprovedBy == nil || *got.ApprovedBy != apApprover || got.ApprovedOn == nil {
			t.Fatalf("approved = %+v", got)
		}
		_, err = f.approvals.Decide(ctx, pending.ID, repository.ApprovalDecision{Action: repository.ApprovalActionApprove, ActorEmail: apApprover})
		wantCode(t, err, domain.ApprovalCodeNotPending)
	})

	t.Run("the approved content publishes, a changed one does not", func(t *testing.T) {
		if _, err := f.saveBanner(b, domain.PortalBannerPublished, b.HTML); err != nil {
			t.Fatalf("publish approved content: %v", err)
		}
		_, err := f.saveBanner(b, domain.PortalBannerPublished, `<div data-banner="1">Maintenance on Saturday</div>`)
		wantCode(t, err, domain.ApprovalCodeRequired)
	})

	t.Run("an approval no longer covers the banner once it changed", func(t *testing.T) {
		hashes, err := f.approvals.CurrentBannerHashes(ctx, []string{b.ID})
		if err != nil || hashes[b.ID] == "" {
			t.Fatalf("hashes = %v, %v", hashes, err)
		}
		approved, _ := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityBanner, b.ID)
		if approved.ContentHash == nil || *approved.ContentHash != hashes[b.ID] {
			t.Fatal("the stored hash does not match the banner it was taken from")
		}
		// Unpublish and edit: the old approval no longer matches.
		if _, err := f.saveBanner(b, domain.PortalBannerUnpublished, `<div data-banner="1">Maintenance on Saturday</div>`); err != nil {
			t.Fatal(err)
		}
		hashes, _ = f.approvals.CurrentBannerHashes(ctx, []string{b.ID})
		if *approved.ContentHash == hashes[b.ID] {
			t.Fatal("a changed banner kept its hash")
		}
	})

	t.Run("a published banner is not asked for", func(t *testing.T) {
		pb := f.draftBanner(t, "<p>live</p>")
		f.approveBanner(t, pb)
		if _, err := f.saveBanner(pb, domain.PortalBannerPublished, pb.HTML); err != nil {
			t.Fatal(err)
		}
		_, err := f.approvals.Create(ctx, repository.ApprovalRequestCreate{EntityType: domain.ApprovalEntityBanner, EntityID: pb.ID, RequestedBy: apRequester})
		wantCode(t, err, domain.ApprovalCodeNotApplicable)
	})

	t.Run("a banner published before approvals existed can still be reordered", func(t *testing.T) {
		pb := f.draftBanner(t, "<p>legacy</p>")
		f.approveBanner(t, pb)
		if _, err := f.saveBanner(pb, domain.PortalBannerPublished, pb.HTML); err != nil {
			t.Fatal(err)
		}
		// A banner from before approvals has no request row at all.
		if _, err := f.pool.Exec(ctx, `DELETE FROM approval_request WHERE entity_id = $1::uuid`, pb.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.saveBanner(pb, domain.PortalBannerPublished, pb.HTML); err != nil {
			t.Fatalf("saving unchanged published content: %v", err)
		}
		_, err := f.saveBanner(pb, domain.PortalBannerPublished, "<p>legacy, edited</p>")
		wantCode(t, err, domain.ApprovalCodeRequired)
	})

	t.Run("a later rejection outweighs an earlier approval of the same content", func(t *testing.T) {
		b := f.draftBanner(t, "<p>flip</p>")
		f.approveBanner(t, b)
		again := f.ask(t, b)
		if _, err := f.approvals.Decide(ctx, again.ID, repository.ApprovalDecision{Action: repository.ApprovalActionReject, ActorEmail: apApprover, Note: "changed my mind"}); err != nil {
			t.Fatal(err)
		}
		_, err := f.saveBanner(b, domain.PortalBannerPublished, b.HTML)
		wantCode(t, err, domain.ApprovalCodeRequired)
	})

	t.Run("an unknown banner is not found", func(t *testing.T) {
		_, err := f.approvals.Create(ctx, repository.ApprovalRequestCreate{
			EntityType: domain.ApprovalEntityBanner, EntityID: "7a000000-0000-4000-8000-00000000dead", RequestedBy: apRequester,
		})
		var nf *apierror.NotFoundError
		if !errors.As(err, &nf) {
			t.Fatalf("err = %v", err)
		}
	})
}

func (f *approvalFixture) approveBanner(t *testing.T, b domain.PortalBanner) {
	t.Helper()
	req := f.ask(t, b)
	if _, err := f.approvals.Decide(context.Background(), req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionApprove, ActorEmail: apApprover}); err != nil {
		t.Fatalf("approve: %v", err)
	}
}

func TestApprovalIntegrationBannerEditsAndStaleApprovals(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()

	t.Run("saving different content closes the pending request", func(t *testing.T) {
		b := f.draftBanner(t, "<p>one</p>")
		req := f.ask(t, b)
		if _, err := f.saveBanner(b, domain.PortalBannerDraft, "<p>two</p>"); err != nil {
			t.Fatal(err)
		}
		got, _ := f.approvals.Get(ctx, req.ID)
		if got.Status != domain.ApprovalStatusCancelled || got.CancelledOn == nil {
			t.Fatalf("request = %+v", got)
		}
	})

	t.Run("saving the same content keeps it pending", func(t *testing.T) {
		b := f.draftBanner(t, "<p>same</p>")
		req := f.ask(t, b)
		if _, err := f.saveBanner(b, domain.PortalBannerDraft, "<p>same</p>"); err != nil {
			t.Fatal(err)
		}
		got, _ := f.approvals.Get(ctx, req.ID)
		if got.Status != domain.ApprovalStatusPending {
			t.Fatalf("status = %s", got.Status)
		}
	})

	t.Run("approving a banner that changed behind the request is refused", func(t *testing.T) {
		b := f.draftBanner(t, "<p>before</p>")
		req := f.ask(t, b)
		if _, err := f.pool.Exec(ctx, `UPDATE portal_banner SET html = '<p>after</p>' WHERE id = $1::uuid`, b.ID); err != nil {
			t.Fatal(err)
		}
		_, err := f.approvals.Decide(ctx, req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionApprove, ActorEmail: apApprover})
		wantCode(t, err, domain.ApprovalCodeContentChanged)
		got, _ := f.approvals.Get(ctx, req.ID)
		if got.Status != domain.ApprovalStatusPending {
			t.Fatalf("a refused approval changed the request: %s", got.Status)
		}
	})

	t.Run("rejecting keeps the note and publishing stays blocked", func(t *testing.T) {
		b := f.draftBanner(t, "<p>rejected</p>")
		req := f.ask(t, b)
		got, err := f.approvals.Decide(ctx, req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionReject, ActorEmail: apApprover, Note: "wrong date"})
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != domain.ApprovalStatusRejected || got.DecisionNote == nil || *got.DecisionNote != "wrong date" {
			t.Fatalf("rejected = %+v", got)
		}
		_, err = f.saveBanner(b, domain.PortalBannerPublished, b.HTML)
		wantCode(t, err, domain.ApprovalCodeRequired)
		// A rejected request leaves room for a new one.
		f.ask(t, b)
	})

	t.Run("the requester withdraws, then asks again", func(t *testing.T) {
		b := f.draftBanner(t, "<p>withdrawn</p>")
		req := f.ask(t, b)
		if _, err := f.approvals.Decide(ctx, req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionCancel, ActorEmail: apRequester}); err != nil {
			t.Fatal(err)
		}
		f.ask(t, b)
	})

	t.Run("search filters and counts", func(t *testing.T) {
		b := f.draftBanner(t, "<p>searchable</p>")
		f.ask(t, b)
		rows, total, err := f.approvals.Search(ctx, repository.ApprovalRequestFilter{
			EntityType: domain.ApprovalEntityBanner, EntityID: b.ID, Statuses: []string{domain.ApprovalStatusPending}, Limit: 10,
		})
		if err != nil || total != 1 || len(rows) != 1 {
			t.Fatalf("rows = %d total = %d err = %v", len(rows), total, err)
		}
		rows, total, _ = f.approvals.Search(ctx, repository.ApprovalRequestFilter{EntityID: b.ID, Statuses: []string{domain.ApprovalStatusApproved}, Limit: 10})
		if total != 0 || len(rows) != 0 {
			t.Fatalf("approved filter returned %d rows", len(rows))
		}
		rows, _, _ = f.approvals.Search(ctx, repository.ApprovalRequestFilter{EntityID: b.ID, RequestedBy: "AP.REQUESTER@example.test", Limit: 10})
		if len(rows) != 1 {
			t.Fatalf("requestedBy is not case-insensitive: %d rows", len(rows))
		}
	})
}

func (f *approvalFixture) pendingAnnouncement(t *testing.T) domain.AnnouncementRequest {
	t.Helper()
	ctx := context.Background()
	ann, err := f.anns.Create(ctx, domain.CreateAnnouncementRequestRequest{
		Kind: domain.AnnouncementRequestKindCustomer, Subject: "Planned maintenance", Description: "Details", CreatedBy: f.tag,
	})
	if err != nil {
		t.Fatalf("create announcement: %v", err)
	}
	if _, err := f.anns.RecordDryRun(ctx, ann.ID, domain.RecordAnnouncementDryRunRequest{CaseID: "dry-run-case", ActorID: f.tag}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	submitted, err := f.anns.Submit(ctx, ann.ID, domain.SubmitAnnouncementRequestRequest{
		ResolvedProjectIDs: []string{"p1"}, ActorID: "idp-submitter", ActorEmail: apRequester,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	return submitted
}

func TestApprovalIntegrationAnnouncementFlow(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()

	t.Run("submit opens a request that carries the subject", func(t *testing.T) {
		ann := f.pendingAnnouncement(t)
		req, err := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityAnnouncement, ann.ID)
		if err != nil || req == nil {
			t.Fatalf("request = %v, %v", req, err)
		}
		if req.Status != domain.ApprovalStatusPending || req.Title != "Planned maintenance" || req.RequestedBy != apRequester {
			t.Fatalf("request = %+v", req)
		}
		bp, ap, err := f.approvals.Preview(ctx, *req)
		if err != nil || bp != nil || ap == nil || ap.Subject != "Planned maintenance" {
			t.Fatalf("preview = %+v, %v", ap, err)
		}
	})

	t.Run("the submitter and the author cannot approve", func(t *testing.T) {
		ann := f.pendingAnnouncement(t)
		for name, who := range map[string][2]string{
			"submitter by email": {"someone", "AP.Requester@example.test"},
			"submitter by id":    {"idp-submitter", ""},
			"author by id":       {f.tag, ""},
		} {
			if _, err := f.anns.Approve(ctx, ann.ID, who[0], who[1]); err == nil {
				t.Fatalf("%s: approved", name)
			} else {
				wantCode(t, err, domain.ApprovalCodeSelfDecision)
			}
		}
		got, _ := f.anns.Get(ctx, ann.ID)
		if got.State != domain.AnnouncementRequestStatePendingApproval {
			t.Fatalf("a refused approval moved the announcement to %s", got.State)
		}
	})

	t.Run("another person approves, which approves the request too", func(t *testing.T) {
		ann := f.pendingAnnouncement(t)
		got, err := f.anns.Approve(ctx, ann.ID, "idp-approver", apApprover)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != domain.AnnouncementRequestStateApproved || got.ApprovedBy == nil || *got.ApprovedBy != "idp-approver" {
			t.Fatalf("announcement = %+v", got)
		}
		req, _ := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityAnnouncement, ann.ID)
		if req.Status != domain.ApprovalStatusApproved || req.ApprovedBy == nil || *req.ApprovedBy != apApprover {
			t.Fatalf("request = %+v", req)
		}
		// Approving again is a conflict.
		_, err = f.anns.Approve(ctx, ann.ID, "idp-approver", apApprover)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) {
			t.Fatalf("second approve err = %v", err)
		}
	})

	t.Run("an announcement submitted before approval requests existed is approved and recorded", func(t *testing.T) {
		ann := f.pendingAnnouncement(t)
		if _, err := f.pool.Exec(ctx, `DELETE FROM approval_request WHERE entity_type = 'announcement' AND entity_id = $1::uuid`, ann.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.anns.Approve(ctx, ann.ID, "idp-approver", apApprover); err != nil {
			t.Fatal(err)
		}
		req, _ := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityAnnouncement, ann.ID)
		if req == nil || req.Status != domain.ApprovalStatusApproved || req.RequestedBy != apRequester {
			t.Fatalf("request = %+v", req)
		}
	})

	t.Run("editing a pending announcement closes its request", func(t *testing.T) {
		ann := f.pendingAnnouncement(t)
		subject := "Edited subject"
		if _, err := f.anns.RevertToDraft(ctx, ann.ID, domain.UpdateAnnouncementRequestRequest{Subject: &subject, ActorID: "idp-editor"}); err != nil {
			t.Fatal(err)
		}
		req, _ := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityAnnouncement, ann.ID)
		if req.Status != domain.ApprovalStatusCancelled {
			t.Fatalf("status = %s", req.Status)
		}
	})

	t.Run("the generic route approves an announcement and sends a rejected one back to draft", func(t *testing.T) {
		ann := f.pendingAnnouncement(t)
		req, _ := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityAnnouncement, ann.ID)
		if _, err := f.approvals.Decide(ctx, req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionApprove, ActorEmail: apApprover, ActorID: "idp-approver"}); err != nil {
			t.Fatal(err)
		}
		got, _ := f.anns.Get(ctx, ann.ID)
		if got.State != domain.AnnouncementRequestStateApproved || got.ApprovedBy == nil || *got.ApprovedBy != "idp-approver" {
			t.Fatalf("announcement = %+v", got)
		}

		other := f.pendingAnnouncement(t)
		req, _ = f.approvals.LatestForEntity(ctx, domain.ApprovalEntityAnnouncement, other.ID)
		if _, err := f.approvals.Decide(ctx, req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionReject, ActorEmail: apApprover, Note: "needs a rewrite"}); err != nil {
			t.Fatal(err)
		}
		got, _ = f.anns.Get(ctx, other.ID)
		if got.State != domain.AnnouncementRequestStateDraft || got.DryRunCaseID != nil || got.ResolvedProjectIDs != nil {
			t.Fatalf("rejected announcement = %+v", got)
		}
	})

	t.Run("the author cannot approve through the generic route either", func(t *testing.T) {
		ann := f.pendingAnnouncement(t)
		req, _ := f.approvals.LatestForEntity(ctx, domain.ApprovalEntityAnnouncement, ann.ID)
		_, err := f.approvals.Decide(ctx, req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionApprove, ActorEmail: apApprover, ActorID: f.tag})
		wantCode(t, err, domain.ApprovalCodeSelfDecision)
	})
}

func TestApprovalIntegrationTwoApproversAtOnceHaveOneWinner(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()
	b := f.draftBanner(t, "<p>race</p>")
	req := f.ask(t, b)
	errs := make(chan error, 2)
	for _, who := range []string{apApprover, "ap.second@example.test"} {
		go func() {
			_, err := f.approvals.Decide(ctx, req.ID, repository.ApprovalDecision{Action: repository.ApprovalActionApprove, ActorEmail: who})
			errs <- err
		}()
	}
	wins := 0
	for range 2 {
		if err := <-errs; err == nil {
			wins++
		} else {
			wantCode(t, err, domain.ApprovalCodeNotPending)
		}
	}
	if wins != 1 {
		t.Fatalf("%d approvers won, want 1", wins)
	}
}
