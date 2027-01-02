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
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	approvalBannerID   = "7a000000-0000-4000-8000-000000000001"
	approvalRequestID  = "7a000000-0000-4000-8000-0000000000a1"
	approvalRequester  = "requester@example.test"
	approvalApprover   = "approver@example.test"
	approvalOtherEmail = "someone.else@example.test"
)

type fakeApprovalRepo struct {
	created   repository.ApprovalRequestCreate
	createRes domain.ApprovalRequest
	createErr error

	getRes *domain.ApprovalRequest

	searchFilter repository.ApprovalRequestFilter
	searchRes    []domain.ApprovalRequest

	decided    repository.ApprovalDecision
	decidedID  string
	decideRes  domain.ApprovalRequest
	decideErr  error
	decideCall int

	hashes map[string]string
	latest map[string]domain.ApprovalRequest
	// saved, savedCC and savedMessage are what SetEmailDetails was last given,
	// savedID the request it named. names answers FirstNames.
	saved        []string
	savedCC      []string
	savedMessage string
	savedID      string
	names        map[string]string
	// noPreview makes Preview answer that the banner is gone.
	noPreview bool
}

func (f *fakeApprovalRepo) Create(_ context.Context, req repository.ApprovalRequestCreate) (domain.ApprovalRequest, error) {
	f.created = req
	return f.createRes, f.createErr
}
func (f *fakeApprovalRepo) Get(context.Context, string) (*domain.ApprovalRequest, error) {
	return f.getRes, nil
}
func (f *fakeApprovalRepo) Preview(context.Context, domain.ApprovalRequest) (*domain.ApprovalBannerPreview, *domain.ApprovalAnnouncementPreview, error) {
	if f.noPreview {
		return nil, nil, nil
	}
	return &domain.ApprovalBannerPreview{HTML: "<p>x</p>"}, nil, nil
}
func (f *fakeApprovalRepo) Search(_ context.Context, filter repository.ApprovalRequestFilter) ([]domain.ApprovalRequest, int, error) {
	f.searchFilter = filter
	return f.searchRes, len(f.searchRes), nil
}
func (f *fakeApprovalRepo) Decide(_ context.Context, id string, d repository.ApprovalDecision) (domain.ApprovalRequest, error) {
	f.decideCall++
	f.decidedID, f.decided = id, d
	return f.decideRes, f.decideErr
}
func (f *fakeApprovalRepo) LatestForEntity(_ context.Context, entityType, entityID string) (*domain.ApprovalRequest, error) {
	if r, ok := f.latest[entityID]; ok {
		return &r, nil
	}
	return nil, nil
}
func (f *fakeApprovalRepo) LatestForEntityType(context.Context, string) (map[string]domain.ApprovalRequest, error) {
	return f.latest, nil
}
func (f *fakeApprovalRepo) SetEmailDetails(_ context.Context, id string, to, cc []string, message string) error {
	f.savedID, f.saved, f.savedCC, f.savedMessage = id, to, cc, message
	return nil
}
func (f *fakeApprovalRepo) FirstNames(context.Context, []string) (map[string]string, error) {
	return f.names, nil
}
func (f *fakeApprovalRepo) CurrentBannerHashes(context.Context, []string) (map[string]string, error) {
	return f.hashes, nil
}

type approvalFakePublisher struct {
	types    []events.Type
	payloads []json.RawMessage
	err      error
}

func (p *approvalFakePublisher) Publish(_ context.Context, t events.Type, _ string, payload json.RawMessage) error {
	p.types = append(p.types, t)
	p.payloads = append(p.payloads, payload)
	return p.err
}
func (p *approvalFakePublisher) Close() {}

func approvalPersonCtx(email string) context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{
		Validated: true, UserEmail: email, UserID: "idp-" + email, ClientID: testCSMPortalBackendClientID,
	})
}

func pendingBannerRequest() domain.ApprovalRequest {
	hash := "h1"
	return domain.ApprovalRequest{
		ID: approvalRequestID, EntityType: domain.ApprovalEntityBanner, EntityID: approvalBannerID,
		Title: "Banner: maintenance", Status: domain.ApprovalStatusPending,
		RequestedBy: approvalRequester, RequestedOn: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), ContentHash: &hash,
	}
}

func newApprovalTestService(repo *fakeApprovalRepo, pub EventPublisherService) ApprovalRequestService {
	return NewApprovalRequestService(repo, alwaysUnrestrictedAccess{}, testCSMPortalBackendClientID, pub)
}

func TestApprovalRequestRoutesOnlyAcceptTheCSMPortalBackendForAPerson(t *testing.T) {
	repo := &fakeApprovalRepo{}
	svc := newApprovalTestService(repo, nil)
	other := auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: approvalApprover, ClientID: "some-other-client"})
	noPerson := auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: testCSMPortalBackendClientID})
	for name, ctx := range map[string]context.Context{"other client": other, "no person": noPerson} {
		calls := map[string]func() error{
			"create": func() error {
				_, err := svc.Create(ctx, domain.CreateApprovalRequestRequest{EntityType: "banner", EntityID: approvalBannerID})
				return err
			},
			"get":     func() error { _, err := svc.Get(ctx, approvalRequestID); return err },
			"search":  func() error { _, err := svc.Search(ctx, domain.SearchApprovalRequestsRequest{}); return err },
			"approve": func() error { _, err := svc.Approve(ctx, approvalRequestID, ""); return err },
			"reject":  func() error { _, err := svc.Reject(ctx, approvalRequestID, "no"); return err },
			"cancel":  func() error { _, err := svc.Cancel(ctx, approvalRequestID); return err },
		}
		for op, call := range calls {
			var forbidden *apierror.ForbiddenError
			if err := call(); !errors.As(err, &forbidden) {
				t.Errorf("%s/%s: err = %v, want forbidden", name, op, err)
			}
		}
	}
	if repo.decideCall != 0 || repo.created.EntityID != "" {
		t.Fatal("the repository was reached")
	}
}

func TestApprovalRequestCreateValidatesAndPublishesRequested(t *testing.T) {
	repo := &fakeApprovalRepo{createRes: pendingBannerRequest(), names: map[string]string{approvalApprover: "Alex"}}
	pub := &approvalFakePublisher{}
	svc := newApprovalTestService(repo, pub)
	ctx := approvalPersonCtx(approvalRequester)

	for name, req := range map[string]domain.CreateApprovalRequestRequest{
		"unknown type":      {EntityType: "poster", EntityID: approvalBannerID},
		"announcement":      {EntityType: "announcement", EntityID: approvalBannerID},
		"bad id":            {EntityType: "banner", EntityID: "nope"},
		"title too long":    {EntityType: "banner", EntityID: approvalBannerID, Title: string(make([]rune, 201))},
		"summary too long":  {EntityType: "banner", EntityID: approvalBannerID, Summary: string(make([]rune, 2001))},
		"message too long":  {EntityType: "banner", EntityID: approvalBannerID, Message: string(make([]rune, domain.MaxApprovalMessageRunes+1))},
		"empty entity type": {EntityID: approvalBannerID},
	} {
		var ve *apierror.ValidationError
		if _, err := svc.Create(ctx, req); !errors.As(err, &ve) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
	if repo.created.EntityID != "" {
		t.Fatal("an invalid request reached the repository")
	}

	_, err := svc.Create(ctx, domain.CreateApprovalRequestRequest{
		EntityType: "banner", EntityID: approvalBannerID, Title: " Maintenance notice ",
		NotifyEmails: []string{approvalApprover, "APPROVER@example.test", approvalRequester, "not an email", "Name <a@example.test>", " second@example.test "},
		CCEmails:     []string{"cc@example.test", "SECOND@example.test", approvalRequester, "CC@example.test"},
		Message:      " <p>Please look at the dates.</p> ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if repo.created.RequestedBy != approvalRequester || repo.created.Title != "Maintenance notice" {
		t.Fatalf("created = %+v", repo.created)
	}
	if len(pub.types) != 1 || pub.types[0] != events.TypeApprovalRequested {
		t.Fatalf("published = %v", pub.types)
	}
	var got events.ApprovalRequestedPayload
	if err := json.Unmarshal(pub.payloads[0], &got); err != nil {
		t.Fatal(err)
	}
	want := []string{approvalApprover, "second@example.test"}
	if len(got.Recipients) != 2 || got.Recipients[0] != want[0] || got.Recipients[1] != want[1] {
		t.Fatalf("recipients = %v, want %v (deduplicated, requester and malformed removed)", got.Recipients, want)
	}
	if got.ApprovalID != approvalRequestID || got.EntityType != "banner" || got.RequestedBy != approvalRequester {
		t.Fatalf("payload = %+v", got)
	}
	if len(got.CCRecipients) != 1 || got.CCRecipients[0] != "cc@example.test" {
		t.Fatalf("cc = %v, want only cc@example.test (deduplicated, not repeated from To, requester removed)", got.CCRecipients)
	}
	if got.Message != "<p>Please look at the dates.</p>" || got.RecipientNames[approvalApprover] != "Alex" {
		t.Fatalf("message %q, names %v", got.Message, got.RecipientNames)
	}
	if repo.savedID != approvalRequestID || len(repo.saved) != 2 || repo.saved[0] != want[0] || repo.saved[1] != want[1] {
		t.Fatalf("saved %v for %q, want %v for the request", repo.saved, repo.savedID, want)
	}
	if len(repo.savedCC) != 1 || repo.savedCC[0] != "cc@example.test" || repo.savedMessage != got.Message {
		t.Fatalf("saved cc %v, message %q", repo.savedCC, repo.savedMessage)
	}
}

func TestApprovalRequestCreateWithoutTheEmailSendsAndSavesNothing(t *testing.T) {
	repo := &fakeApprovalRepo{createRes: pendingBannerRequest()}
	pub := &approvalFakePublisher{}
	no := false
	row, err := newApprovalTestService(repo, pub).Create(approvalPersonCtx(approvalRequester), domain.CreateApprovalRequestRequest{
		EntityType: "banner", EntityID: approvalBannerID, SendEmail: &no,
		NotifyEmails: []string{approvalApprover}, CCEmails: []string{"cc@example.test"}, Message: "<p>hi</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pub.types) != 0 {
		t.Fatalf("published %v for a request with no email", pub.types)
	}
	if repo.savedID != "" || len(row.Recipients) != 0 || len(row.CCRecipients) != 0 || row.Message != "" {
		t.Fatalf("saved %q, row %+v", repo.savedID, row)
	}
}

func TestCleanApprovalListsKeepsTheSplitAndTheCap(t *testing.T) {
	to, cc := cleanApprovalLists(
		[]string{"a@example.test", "A@example.test", "me@example.test"},
		[]string{"a@example.test", "b@example.test", "me@example.test", "bad"}, "me@example.test")
	if len(to) != 1 || to[0] != "a@example.test" || len(cc) != 1 || cc[0] != "b@example.test" {
		t.Fatalf("to %v, cc %v", to, cc)
	}
	var many []string
	for i := 0; i < 80; i++ {
		many = append(many, fmt.Sprintf("u%d@example.test", i))
	}
	to, cc = cleanApprovalLists(many[:50], many[50:], "")
	if len(to)+len(cc) != domain.MaxApprovalNotifyRecipients {
		t.Fatalf("to %d + cc %d, want %d in all", len(to), len(cc), domain.MaxApprovalNotifyRecipients)
	}
}

func TestApprovalRequestCreateWorksWithNoPublisherAndSurvivesAFailedPublish(t *testing.T) {
	repo := &fakeApprovalRepo{createRes: pendingBannerRequest()}
	req := domain.CreateApprovalRequestRequest{EntityType: "banner", EntityID: approvalBannerID, NotifyEmails: []string{approvalApprover}}
	if _, err := newApprovalTestService(repo, nil).Create(approvalPersonCtx(approvalRequester), req); err != nil {
		t.Fatalf("nil publisher: %v", err)
	}
	failing := &approvalFakePublisher{err: errors.New("event hub down")}
	if _, err := newApprovalTestService(repo, failing).Create(approvalPersonCtx(approvalRequester), req); err != nil {
		t.Fatalf("a failed publish failed the call: %v", err)
	}
}

func TestApprovalRequestCreateAnswersAlreadyPending(t *testing.T) {
	repo := &fakeApprovalRepo{createErr: &apierror.ConflictError{Msg: "pending", Code: domain.ApprovalCodeAlreadyPending}}
	pub := &approvalFakePublisher{}
	_, err := newApprovalTestService(repo, pub).Create(approvalPersonCtx(approvalRequester),
		domain.CreateApprovalRequestRequest{EntityType: "banner", EntityID: approvalBannerID})
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != domain.ApprovalCodeAlreadyPending {
		t.Fatalf("err = %v", err)
	}
	if len(pub.types) != 0 {
		t.Fatal("published for a request that was not created")
	}
}

func TestApprovalRequestDecisions(t *testing.T) {
	approved := pendingBannerRequest()
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	approved.Status, approved.ApprovedBy, approved.ApprovedOn = domain.ApprovalStatusApproved, strPtr(approvalApprover), &now

	t.Run("approve forwards the caller's identity and tells the requester", func(t *testing.T) {
		repo := &fakeApprovalRepo{decideRes: approved}
		pub := &approvalFakePublisher{}
		if _, err := newApprovalTestService(repo, pub).Approve(approvalPersonCtx(approvalApprover), approvalRequestID, " looks good "); err != nil {
			t.Fatal(err)
		}
		if repo.decided.Action != repository.ApprovalActionApprove || repo.decided.ActorEmail != approvalApprover ||
			repo.decided.ActorID != "idp-"+approvalApprover || repo.decided.Note != "looks good" || repo.decidedID != approvalRequestID {
			t.Fatalf("decided = %+v", repo.decided)
		}
		var got events.ApprovalDecidedPayload
		if len(pub.types) != 1 || pub.types[0] != events.TypeApprovalDecided {
			t.Fatalf("published = %v", pub.types)
		}
		_ = json.Unmarshal(pub.payloads[0], &got)
		if got.Decision != events.ApprovalDecisionApproved || got.DecidedBy != approvalApprover ||
			len(got.Recipients) != 1 || got.Recipients[0] != approvalRequester {
			t.Fatalf("payload = %+v", got)
		}
	})

	t.Run("the decision goes to the requester and everyone the request was emailed to", func(t *testing.T) {
		withList := approved
		withList.Recipients = []string{approvalApprover, "second@example.test", "APPROVER@example.test", approvalRequester}
		withList.CCRecipients = []string{"cc@example.test"}
		pub := &approvalFakePublisher{}
		if _, err := newApprovalTestService(&fakeApprovalRepo{decideRes: withList}, pub).Approve(approvalPersonCtx(approvalApprover), approvalRequestID, ""); err != nil {
			t.Fatal(err)
		}
		var got events.ApprovalDecidedPayload
		_ = json.Unmarshal(pub.payloads[0], &got)
		want := []string{approvalRequester, approvalApprover, "second@example.test"}
		if len(got.CCRecipients) != 1 || got.CCRecipients[0] != "cc@example.test" {
			t.Fatalf("cc = %v, want the request's Cc list", got.CCRecipients)
		}
		if len(got.Recipients) != len(want) {
			t.Fatalf("recipients = %v, want %v", got.Recipients, want)
		}
		for i := range want {
			if got.Recipients[i] != want[i] {
				t.Fatalf("recipients = %v, want %v", got.Recipients, want)
			}
		}
	})

	t.Run("reject needs a note and publishes rejected", func(t *testing.T) {
		rejected := pendingBannerRequest()
		rejected.Status, rejected.RejectedBy, rejected.RejectedOn, rejected.DecisionNote = domain.ApprovalStatusRejected, strPtr(approvalApprover), &now, strPtr("typo")
		repo := &fakeApprovalRepo{decideRes: rejected}
		pub := &approvalFakePublisher{}
		svc := newApprovalTestService(repo, pub)
		var ve *apierror.ValidationError
		if _, err := svc.Reject(approvalPersonCtx(approvalApprover), approvalRequestID, "  "); !errors.As(err, &ve) {
			t.Fatalf("err = %v, want a validation error", err)
		}
		if repo.decideCall != 0 {
			t.Fatal("a reject without a note reached the repository")
		}
		if _, err := svc.Reject(approvalPersonCtx(approvalApprover), approvalRequestID, "typo"); err != nil {
			t.Fatal(err)
		}
		var got events.ApprovalDecidedPayload
		_ = json.Unmarshal(pub.payloads[0], &got)
		if got.Decision != events.ApprovalDecisionRejected || got.Note != "typo" || got.DecidedBy != approvalApprover {
			t.Fatalf("payload = %+v", got)
		}
	})

	t.Run("cancel publishes nothing", func(t *testing.T) {
		cancelled := pendingBannerRequest()
		cancelled.Status = domain.ApprovalStatusCancelled
		repo := &fakeApprovalRepo{decideRes: cancelled}
		pub := &approvalFakePublisher{}
		if _, err := newApprovalTestService(repo, pub).Cancel(approvalPersonCtx(approvalRequester), approvalRequestID); err != nil {
			t.Fatal(err)
		}
		if repo.decided.Action != repository.ApprovalActionCancel || len(pub.types) != 0 {
			t.Fatalf("decided %+v, published %v", repo.decided, pub.types)
		}
	})

	t.Run("a refusal publishes nothing", func(t *testing.T) {
		repo := &fakeApprovalRepo{decideErr: &apierror.ForbiddenError{Msg: "self", Code: domain.ApprovalCodeSelfDecision}}
		pub := &approvalFakePublisher{}
		_, err := newApprovalTestService(repo, pub).Approve(approvalPersonCtx(approvalRequester), approvalRequestID, "")
		var fe *apierror.ForbiddenError
		if !errors.As(err, &fe) || fe.Code != domain.ApprovalCodeSelfDecision || len(pub.types) != 0 {
			t.Fatalf("err = %v, published %v", err, pub.types)
		}
	})

	t.Run("a bad id is refused before the repository", func(t *testing.T) {
		repo := &fakeApprovalRepo{}
		var ve *apierror.ValidationError
		if _, err := newApprovalTestService(repo, nil).Approve(approvalPersonCtx(approvalApprover), "x", ""); !errors.As(err, &ve) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestApprovalRequestSearchValidatesFiltersAndPagination(t *testing.T) {
	repo := &fakeApprovalRepo{}
	svc := newApprovalTestService(repo, nil)
	ctx := approvalPersonCtx(approvalApprover)
	var ve *apierror.ValidationError
	for name, req := range map[string]domain.SearchApprovalRequestsRequest{
		"type":   {EntityType: "poster"},
		"status": {Statuses: []string{"pending", "done"}},
		"id":     {EntityID: "nope"},
		"limit":  {Limit: 51},
	} {
		if _, err := svc.Search(ctx, req); !errors.As(err, &ve) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
	resp, err := svc.Search(ctx, domain.SearchApprovalRequestsRequest{EntityType: "banner", Statuses: []string{"pending"}})
	if err != nil {
		t.Fatal(err)
	}
	if repo.searchFilter.Limit != 20 || repo.searchFilter.Offset != 0 || resp.Limit != 20 {
		t.Fatalf("filter = %+v, resp = %+v", repo.searchFilter, resp)
	}
}

func TestApprovalRequestReadsMarkAnApprovedBannerStaleWhenItChanged(t *testing.T) {
	// The stale flag is judged against the same banner read as the preview.
	shown := domain.BannerContentHash("<p>x</p>", false, false, nil, nil)
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

	for name, tc := range map[string]struct {
		hash      string
		noPreview bool
		stale     bool
		banner    bool
	}{
		"unchanged":    {hash: shown, stale: false, banner: true},
		"changed":      {hash: "approved-hash", stale: true, banner: true},
		"banner gone":  {hash: shown, noPreview: true, stale: true, banner: false},
		"not approved": {hash: "approved-hash", stale: false, banner: true},
	} {
		t.Run(name, func(t *testing.T) {
			hash := tc.hash
			r := pendingBannerRequest()
			if name != "not approved" {
				r.Status, r.ApprovedBy, r.ApprovedOn, r.ContentHash = domain.ApprovalStatusApproved, strPtr(approvalApprover), &now, &hash
			}
			repo := &fakeApprovalRepo{getRes: &r, noPreview: tc.noPreview}
			got, err := newApprovalTestService(repo, nil).Get(approvalPersonCtx(approvalApprover), approvalRequestID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Stale != tc.stale || (got.Banner != nil) != tc.banner {
				t.Fatalf("stale = %v (want %v), banner preview = %v", got.Stale, tc.stale, got.Banner)
			}
		})
	}
}

func TestApprovalRequestGetAnswersNotFound(t *testing.T) {
	var nfe *apierror.NotFoundError
	if _, err := newApprovalTestService(&fakeApprovalRepo{}, nil).Get(approvalPersonCtx(approvalApprover), approvalRequestID); !errors.As(err, &nfe) {
		t.Fatalf("err = %v", err)
	}
}

func TestPortalBannerAdminListCarriesTheLatestApproval(t *testing.T) {
	hash := "h"
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	approved := pendingBannerRequest()
	approved.Status, approved.ApprovedBy, approved.ApprovedOn, approved.ContentHash = domain.ApprovalStatusApproved, strPtr(approvalApprover), &now, &hash
	approvals := &fakeApprovalRepo{
		latest: map[string]domain.ApprovalRequest{approvalBannerID: approved},
		hashes: map[string]string{approvalBannerID: "changed"},
	}
	banners := &recordingBannerRepo{rows: []domain.PortalBanner{{ID: approvalBannerID}, {ID: "no-request"}}}
	svc := WithBannerApprovals(newTestPortalBannerService(banners), approvals)
	got, err := svc.ListAdmin(bannerCSMPortalCtx())
	if err != nil {
		t.Fatal(err)
	}
	first, second := got.Banners[0], got.Banners[1]
	if first.Approval == nil || first.Approval.Status != domain.ApprovalStatusApproved || !first.Approval.Stale ||
		first.Approval.ApprovedBy == nil || *first.Approval.ApprovedBy != approvalApprover {
		t.Fatalf("approval = %+v", first.Approval)
	}
	if second.Approval != nil {
		t.Fatalf("a banner with no request carried %+v", second.Approval)
	}
}

func TestPortalBannerCreateCannotPublishDirectly(t *testing.T) {
	repo := &recordingBannerRepo{}
	svc := newTestPortalBannerService(repo)
	_, err := svc.Create(bannerCSMPortalCtx(), domain.SavePortalBannerRequest{Status: "published", HTML: "<p>x</p>"})
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != domain.ApprovalCodeRequired {
		t.Fatalf("err = %v, want 409 approval_required", err)
	}
	if repo.actor != "" {
		t.Fatal("the repository was reached")
	}
}

func TestAnnouncementSubmitAndApprovePublishApprovalEvents(t *testing.T) {
	announcementID := "7a000000-0000-4000-8000-0000000000b1"
	pending := domain.ApprovalRequest{
		ID: approvalRequestID, EntityType: domain.ApprovalEntityAnnouncement, EntityID: announcementID,
		Title: "Planned maintenance", Status: domain.ApprovalStatusPending, RequestedBy: approvalRequester,
		RequestedOn: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	}
	approvals := &fakeApprovalRepo{latest: map[string]domain.ApprovalRequest{announcementID: pending}}
	pub := &approvalFakePublisher{}
	repo := &fakeAnnouncementRequestRepo{getResult: domain.AnnouncementRequest{
		ID: announcementID, State: domain.AnnouncementRequestStateDraft, DryRunCaseID: strPtr("case-1"),
	}}
	svc := WithAnnouncementApprovals(NewAnnouncementRequestService(repo, nil, nil), approvals, pub)

	if _, err := svc.Submit(context.Background(), announcementID, domain.SubmitAnnouncementRequestRequest{
		ResolvedProjectIDs: []string{"p1"}, ActorID: "idp-1", NotifyEmails: []string{approvalApprover, approvalRequester},
	}); err != nil {
		t.Fatal(err)
	}
	if len(pub.types) != 1 || pub.types[0] != events.TypeApprovalRequested {
		t.Fatalf("after submit published %v", pub.types)
	}
	var requested events.ApprovalRequestedPayload
	_ = json.Unmarshal(pub.payloads[0], &requested)
	if requested.EntityType != "announcement" || len(requested.Recipients) != 1 || requested.Recipients[0] != approvalApprover {
		t.Fatalf("requested = %+v", requested)
	}
	if approvals.savedID != approvalRequestID || len(approvals.saved) != 1 || approvals.saved[0] != approvalApprover {
		t.Fatalf("saved %v for %q", approvals.saved, approvals.savedID)
	}

	// Submitted again with the email switched off: nothing more is published.
	no := false
	repo.getResult = domain.AnnouncementRequest{ID: announcementID, State: domain.AnnouncementRequestStateDraft, DryRunCaseID: strPtr("case-1")}
	if _, err := svc.Submit(context.Background(), announcementID, domain.SubmitAnnouncementRequestRequest{
		ResolvedProjectIDs: []string{"p1"}, ActorID: "idp-1", SendEmail: &no, NotifyEmails: []string{approvalApprover},
	}); err != nil {
		t.Fatal(err)
	}
	if len(pub.types) != 1 {
		t.Fatalf("a submit with no email published %v", pub.types)
	}
	repo.getResult = domain.AnnouncementRequest{ID: announcementID, State: domain.AnnouncementRequestStateDraft, DryRunCaseID: strPtr("case-1")}
	var ve *apierror.ValidationError
	if _, err := svc.Submit(context.Background(), announcementID, domain.SubmitAnnouncementRequestRequest{
		ResolvedProjectIDs: []string{"p1"}, ActorID: "idp-1", Message: string(make([]rune, domain.MaxApprovalMessageRunes+1)),
	}); !errors.As(err, &ve) {
		t.Fatalf("err = %v, want a validation error for a message that is too long", err)
	}

	approved := pending
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	approved.Status, approved.ApprovedBy, approved.ApprovedOn = domain.ApprovalStatusApproved, strPtr(approvalApprover), &now
	approvals.latest[announcementID] = approved
	repo.getResult = domain.AnnouncementRequest{ID: announcementID, State: domain.AnnouncementRequestStatePendingApproval}
	if _, err := svc.Approve(context.Background(), announcementID, "idp-2", approvalApprover); err != nil {
		t.Fatal(err)
	}
	if len(pub.types) != 2 || pub.types[1] != events.TypeApprovalDecided {
		t.Fatalf("after approve published %v", pub.types)
	}
}

func TestAnnouncementSubmitWorksWithoutApprovalsWired(t *testing.T) {
	repo := &fakeAnnouncementRequestRepo{getResult: domain.AnnouncementRequest{
		State: domain.AnnouncementRequestStateDraft, DryRunCaseID: strPtr("case-1"),
	}}
	svc := NewAnnouncementRequestService(repo, nil, nil)
	if _, err := svc.Submit(context.Background(), "id", domain.SubmitAnnouncementRequestRequest{ResolvedProjectIDs: []string{"p"}, ActorID: "a"}); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalRequestService_Get_NoBannerHtmlOnceTheRequestIsClosed(t *testing.T) {
	for _, status := range []string{domain.ApprovalStatusCancelled, domain.ApprovalStatusRejected} {
		r := pendingBannerRequest()
		r.Status = status
		got, err := newApprovalTestService(&fakeApprovalRepo{getRes: &r}, nil).Get(approvalPersonCtx(approvalApprover), approvalRequestID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Banner != nil {
			t.Errorf("%s: the banner's current HTML was returned", status)
		}
	}
}
