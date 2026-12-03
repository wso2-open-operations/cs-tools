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
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	pdItem1 = "0190a4b0-0000-7000-8000-0000000000b1"
	pdItem2 = "0190a4b0-0000-7000-8000-0000000000b2"
)

type fakePDRepo struct {
	kase    repository.ProductWorkItemCase
	loadErr error

	byIssue    []string // successive FindByGitHubIssue answers; the last repeats
	findCalls  int
	mappedOK   bool
	mappedErr  error
	mappedArgs [][2]string

	beingCreated        bool
	beingCreatedErr     error
	beingCreatedWindows []time.Duration

	linkCreated bool
	linkErr     error
	activeLink  string                                  // ActiveLinkID's answer: "" = no active link to the case
	target      *repository.ProductDiscussionLinkTarget // LinkTarget's answer; nil = open, ACTIVE, no labels
	targetErr   error
	linkCalls   []string // "workItemID->caseID"
	registerErr error
	registered  []repository.ManualRegisterParams
	registerID  string
	detail      domain.ProductDiscussionDetail
	unlinkOK    bool
	unlinkErr   error
	unlinkArgs  []string
}

func (f *fakePDRepo) LoadCase(context.Context, string) (repository.ProductWorkItemCase, error) {
	return f.kase, f.loadErr
}
func (f *fakePDRepo) ListForCase(context.Context, string) ([]domain.ProductDiscussionSummary, error) {
	return []domain.ProductDiscussionSummary{{ID: pdItem1}}, nil
}
func (f *fakePDRepo) GetSummary(_ context.Context, id string) (domain.ProductDiscussionSummary, error) {
	return domain.ProductDiscussionSummary{ID: id, Number: "PD0000001"}, nil
}
func (f *fakePDRepo) GetDetail(context.Context, string) (domain.ProductDiscussionDetail, error) {
	return f.detail, nil
}
func (f *fakePDRepo) Search(context.Context, domain.SearchProductDiscussionsFilters, domain.Pagination) ([]domain.ProductDiscussionSummary, int, error) {
	return nil, 0, nil
}
func (f *fakePDRepo) FindByGitHubIssue(context.Context, string, string, int) (string, error) {
	i := f.findCalls
	f.findCalls++
	if len(f.byIssue) == 0 {
		return "", nil
	}
	if i >= len(f.byIssue) {
		i = len(f.byIssue) - 1
	}
	return f.byIssue[i], nil
}
func (f *fakePDRepo) MappedRepository(_ context.Context, o, r string) (string, string, bool, error) {
	f.mappedArgs = append(f.mappedArgs, [2]string{o, r})
	return "example-org", "is", f.mappedOK, f.mappedErr
}
func (f *fakePDRepo) IssueBeingCreated(_ context.Context, _, _ string, _ int, window time.Duration) (bool, error) {
	f.beingCreatedWindows = append(f.beingCreatedWindows, window)
	return f.beingCreated, f.beingCreatedErr
}
func (f *fakePDRepo) LinkExisting(_ context.Context, wi, caseID, _ string) (string, bool, error) {
	f.linkCalls = append(f.linkCalls, wi+"->"+caseID)
	return "link-1", f.linkCreated, f.linkErr
}
func (f *fakePDRepo) ActiveLinkID(context.Context, string, string) (string, error) {
	return f.activeLink, nil
}
func (f *fakePDRepo) LinkTarget(_ context.Context, wi string) (repository.ProductDiscussionLinkTarget, error) {
	if f.targetErr != nil {
		return repository.ProductDiscussionLinkTarget{}, f.targetErr
	}
	if f.target != nil {
		return *f.target, nil
	}
	return repository.ProductDiscussionLinkTarget{WorkItemID: wi, Number: "PD0000001", Owner: "example-org", Repository: "is",
		IssueNumber: 42, LinkState: "ACTIVE", Labels: []string{}}, nil
}
func (f *fakePDRepo) RegisterManualProductDiscussion(_ context.Context, p repository.ManualRegisterParams) (string, error) {
	f.registered = append(f.registered, p)
	return f.registerID, f.registerErr
}
func (f *fakePDRepo) Unlink(_ context.Context, caseID, wi, actor string) (bool, error) {
	f.unlinkArgs = []string{caseID, wi, actor}
	return f.unlinkOK, f.unlinkErr
}

type pdEnv struct {
	svc  ProductDiscussionService
	eng  *fakePWEng
	repo *fakePDRepo
}

func newPDEnv() *pdEnv {
	body := "Details.\n\nProduct : is-6.1.0\nPublic Git Issue : https://github.com/o/r/issues/1\nABT Team : Sirius\nOpened by : opener@wso2.com"
	eng := &fakePWEng{detail: engineeringentity.IssueDetail{
		NodeID: "I_n1", Number: 42, Title: " Broken thing ", Body: &body, State: "open",
		Labels: []string{"Origin/CS", "Type/Incident", "Priority/High(P2)"}, HTMLURL: "https://github.com/example-org/is/issues/42",
		CreatedAt: "2026-11-01T10:00:00Z", UpdatedAt: "2026-11-02T10:00:00Z",
	}}
	repo := &fakePDRepo{
		kase:     repository.ProductWorkItemCase{ID: pwCaseID, Number: "CS1", State: domain.CaseStateOpen},
		mappedOK: true, registerID: pdItem1,
	}
	return &pdEnv{svc: NewProductDiscussionService(eng, repo, internalAccess{}), eng: eng, repo: repo}
}

func (e *pdEnv) link(req domain.LinkProductDiscussionRequest) (domain.ProductDiscussionSummary, bool, error) {
	req.CaseID = pwCaseID
	return e.svc.Link(pwCtx(), req)
}

func byIssue() domain.LinkProductDiscussionRequest {
	return domain.LinkProductDiscussionRequest{Owner: "WSO2-Enterprise", Repository: "IS", IssueNumber: 42}
}

func TestProductDiscussionLink_ByWorkItemID(t *testing.T) {
	t.Run("new link is created", func(t *testing.T) {
		e := newPDEnv()
		e.repo.linkCreated = true
		sum, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		if err != nil || !created || sum.ID != pdItem1 {
			t.Fatalf("created=%v err=%v sum=%+v", created, err, sum)
		}
		if len(e.repo.linkCalls) != 1 || e.repo.linkCalls[0] != pdItem1+"->"+pwCaseID || e.eng.detailCalls != 0 {
			t.Errorf("link calls %v, github calls %d", e.repo.linkCalls, e.eng.detailCalls)
		}
	})
	t.Run("already linked to this case is idempotent", func(t *testing.T) {
		e := newPDEnv()
		e.repo.activeLink = "link-0"
		// LinkExisting still runs (a concurrent unlink could have removed the link);
		// it reports created=false, so nothing is written.
		_, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		if err != nil || created || len(e.repo.linkCalls) != 1 {
			t.Fatalf("created=%v err=%v calls=%v", created, err, e.repo.linkCalls)
		}
	})
	t.Run("an already-linked case re-linking a resolved issue stays a no-op", func(t *testing.T) {
		e := newPDEnv()
		e.repo.activeLink = "link-0"
		e.repo.target = &repository.ProductDiscussionLinkTarget{ResolvedOrClosed: true, LinkState: "ACTIVE"}
		_, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		if err != nil || created {
			t.Fatalf("created=%v err=%v", created, err)
		}
	})
	t.Run("an issue linked to another case links to this one too", func(t *testing.T) {
		e := newPDEnv()
		e.repo.linkCreated = true // the repository inserts: other cases' links do not matter
		_, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		if err != nil || !created || len(e.repo.linkCalls) != 1 {
			t.Fatalf("created=%v err=%v calls=%v", created, err, e.repo.linkCalls)
		}
	})
	t.Run("a resolved issue is a 409 issue_resolved", func(t *testing.T) {
		e := newPDEnv()
		e.repo.target = &repository.ProductDiscussionLinkTarget{ResolvedOrClosed: true, LinkState: "ACTIVE"}
		_, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || ce.Code != apierror.CodeIssueResolved || len(e.repo.linkCalls) != 0 {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("an inactive GitHub link is a 409 link_inactive", func(t *testing.T) {
		e := newPDEnv()
		e.repo.target = &repository.ProductDiscussionLinkTarget{LinkState: "DELETED"}
		_, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || ce.Code != apierror.CodeLinkInactive {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a patch issue is refused", func(t *testing.T) {
		e := newPDEnv()
		e.repo.target = &repository.ProductDiscussionLinkTarget{LinkState: "ACTIVE", Labels: []string{"Type/Patch"}}
		_, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("not a product discussion is a 404", func(t *testing.T) {
		e := newPDEnv()
		e.repo.targetErr = &apierror.NotFoundError{Msg: "product discussion not found"}
		_, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1})
		var nfe *apierror.NotFoundError
		if !errors.As(err, &nfe) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestProductDiscussionLink_ByIssue_KnownIssue(t *testing.T) {
	e := newPDEnv()
	e.repo.byIssue = []string{pdItem2}
	e.repo.linkCreated = true
	sum, created, err := e.link(byIssue())
	if err != nil || !created || sum.ID != pdItem2 {
		t.Fatalf("created=%v err=%v sum=%+v", created, err, sum)
	}
	if e.eng.detailCalls != 0 || len(e.repo.registered) != 0 || e.repo.linkCalls[0] != pdItem2+"->"+pwCaseID {
		t.Errorf("known issue must not call GitHub or register: github=%d registered=%d links=%v", e.eng.detailCalls, len(e.repo.registered), e.repo.linkCalls)
	}
}

func TestProductDiscussionLink_RegistersFromGitHub(t *testing.T) {
	e := newPDEnv()
	sum, created, err := e.link(byIssue())
	if err != nil || !created || sum.ID != pdItem1 {
		t.Fatalf("created=%v err=%v sum=%+v", created, err, sum)
	}
	if len(e.repo.registered) != 1 || len(e.repo.linkCalls) != 0 {
		t.Fatalf("registered=%d linkCalls=%v", len(e.repo.registered), e.repo.linkCalls)
	}
	p := e.repo.registered[0]
	if p.Issue.Owner != "example-org" || p.Issue.Repository != "is" || p.Issue.Number != 42 || p.Issue.NodeID != "I_n1" {
		t.Errorf("issue = %+v (the mapping's spelling is used)", p.Issue)
	}
	if p.CaseID != pwCaseID || p.Actor != pwEmail || p.Title != "Broken thing" || p.Priority != "P2" || p.Category != "Type/Incident" ||
		p.OpenedByEmail != "opener@wso2.com" || p.ABTTeam != "Sirius" || p.PublicIssueURL != "https://github.com/o/r/issues/1" {
		t.Errorf("params = %+v", p)
	}
	if p.State != "OPEN" || p.GitHubCreatedOn == nil || p.GitHubUpdatedOn == nil || p.GitHubClosedOn != nil {
		t.Errorf("state/timestamps = %s %v %v %v", p.State, p.GitHubCreatedOn, p.GitHubUpdatedOn, p.GitHubClosedOn)
	}
	if len(e.repo.mappedArgs) != 1 || e.repo.mappedArgs[0] != [2]string{"WSO2-Enterprise", "IS"} {
		t.Errorf("mapping lookup = %v", e.repo.mappedArgs)
	}
}

func TestProductDiscussionLink_RegisterRefusals(t *testing.T) {
	wantStatus400 := func(t *testing.T, err error, contains string) {
		t.Helper()
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || !strings.Contains(ve.Msg, contains) {
			t.Fatalf("err = %v, want a 400 containing %q", err, contains)
		}
	}
	t.Run("Type/Patch", func(t *testing.T) {
		e := newPDEnv()
		e.eng.detail.Labels = []string{"Origin/CS", "Type/Patch"}
		_, _, err := e.link(byIssue())
		wantStatus400(t, err, "Patch")
		if len(e.repo.registered) != 0 {
			t.Error("registered a patch")
		}
	})
	t.Run("legacy patch label", func(t *testing.T) {
		e := newPDEnv()
		e.eng.detail.Labels = []string{"patch"}
		_, _, err := e.link(byIssue())
		wantStatus400(t, err, "Patch")
	})
	t.Run("unmapped repository", func(t *testing.T) {
		e := newPDEnv()
		e.repo.mappedOK = false
		_, _, err := e.link(byIssue())
		wantStatus400(t, err, "This repository is not mapped to a product.")
		if e.eng.detailCalls != 0 {
			t.Error("called GitHub for an unmapped repository")
		}
	})
	t.Run("GitHub 404", func(t *testing.T) {
		e := newPDEnv()
		e.eng.detailErr = &engineeringentity.Error{StatusCode: http.StatusNotFound, Message: "x"}
		_, _, err := e.link(byIssue())
		var nfe *apierror.NotFoundError
		if !errors.As(err, &nfe) || nfe.Msg != "GitHub issue not found (pull requests cannot be linked)." {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("GitHub 5xx is a generic 502", func(t *testing.T) {
		e := newPDEnv()
		e.eng.detailErr = &engineeringentity.Error{StatusCode: 500, Message: "secret detail"}
		_, _, err := e.link(byIssue())
		var ufe *UpstreamFailureError
		if !errors.As(err, &ufe) || ufe.Status != http.StatusBadGateway || strings.Contains(ufe.Msg, "secret") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("GitHub rate limit is a 503", func(t *testing.T) {
		e := newPDEnv()
		e.eng.detailErr = &engineeringentity.Error{StatusCode: http.StatusTooManyRequests}
		_, _, err := e.link(byIssue())
		var ufe *UpstreamFailureError
		if !errors.As(err, &ufe) || ufe.Status != http.StatusServiceUnavailable {
			t.Fatalf("err = %v", err)
		}
	})
}

// A closed GitHub issue is not registered: a newly registered issue has no board
// status, so GitHub's state is its effective state and it is resolved.
func TestProductDiscussionLink_ClosedIssueIsRefused(t *testing.T) {
	e := newPDEnv()
	reason, closed := "completed", "2026-11-03T10:00:00Z"
	e.eng.detail.State, e.eng.detail.StateReason, e.eng.detail.ClosedAt = "closed", &reason, &closed
	_, _, err := e.link(byIssue())
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != apierror.CodeIssueResolved || len(e.repo.registered) != 0 {
		t.Fatalf("err = %v registered=%d", err, len(e.repo.registered))
	}
}

// Another request registered the issue between our lookup and our insert: the
// unique index refuses, and the link is made to the row that won, not a 500.
func TestProductDiscussionLink_RaceReReads(t *testing.T) {
	e := newPDEnv()
	e.repo.byIssue = []string{"", pdItem2} // first lookup: unknown; the re-read finds the winner
	e.repo.registerErr = repository.ErrGitHubIssueAlreadyLinked
	e.repo.linkCreated = true
	sum, created, err := e.link(byIssue())
	if err != nil || !created || sum.ID != pdItem2 {
		t.Fatalf("created=%v err=%v sum=%+v", created, err, sum)
	}
	if len(e.repo.linkCalls) != 1 || e.repo.linkCalls[0] != pdItem2+"->"+pwCaseID {
		t.Errorf("link calls = %v", e.repo.linkCalls)
	}
	// The winner is linked to another case: this case is linked too.
	e = newPDEnv()
	e.repo.byIssue = []string{"", pdItem2}
	e.repo.registerErr = repository.ErrGitHubIssueAlreadyLinked
	e.repo.linkCreated = true
	if _, created, err := e.link(byIssue()); err != nil || !created {
		t.Errorf("created=%v err=%v", created, err)
	}
	// Refused but nothing to re-read (node id clash): a 409, never a 500.
	e = newPDEnv()
	e.repo.registerErr = repository.ErrGitHubIssueAlreadyLinked
	_, _, err = e.link(byIssue())
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) {
		t.Errorf("err = %v", err)
	}
}

func TestProductDiscussionLink_CaseAndBodyValidation(t *testing.T) {
	var ve *apierror.ValidationError
	var nfe *apierror.NotFoundError
	var ce *apierror.ConflictError

	e := newPDEnv()
	e.repo.kase.State = domain.CaseStateClosed
	if _, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); !errors.As(err, &ce) {
		t.Errorf("closed case: %v", err)
	}
	// Every other state may be linked.
	for _, st := range []domain.CaseState{domain.CaseStateAwaitingInfo, domain.CaseStateSolutionProposed, domain.CaseStateWaitingOnWSO2} {
		e = newPDEnv()
		e.repo.kase.State = st
		e.repo.linkCreated = true
		if _, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err != nil {
			t.Errorf("state %s: %v", st, err)
		}
	}
	e = newPDEnv()
	e.repo.loadErr = &apierror.NotFoundError{Msg: "case not found"}
	if _, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); !errors.As(err, &nfe) {
		t.Errorf("not a case: %v", err)
	}
	for name, req := range map[string]domain.LinkProductDiscussionRequest{
		"neither":              {},
		"both":                 {WorkItemID: pdItem1, Owner: "o", Repository: "r", IssueNumber: 1},
		"partial triple":       {Owner: "o", Repository: "r"},
		"zero issue number":    {Owner: "o", Repository: "r", IssueNumber: 0, WorkItemID: ""},
		"negative issue":       {Owner: "o", Repository: "r", IssueNumber: -3},
		"malformed workItemId": {WorkItemID: "nope"},
	} {
		e = newPDEnv()
		if _, _, err := e.link(req); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestProductDiscussionUnlink(t *testing.T) {
	e := newPDEnv()
	e.repo.unlinkOK = true
	if err := e.svc.Unlink(pwCtx(), pwCaseID, pdItem1); err != nil {
		t.Fatal(err)
	}
	if len(e.repo.unlinkArgs) != 3 || e.repo.unlinkArgs[0] != pwCaseID || e.repo.unlinkArgs[1] != pdItem1 || e.repo.unlinkArgs[2] != pwEmail {
		t.Errorf("unlink args = %v", e.repo.unlinkArgs)
	}
	e.repo.unlinkOK = false
	var nfe *apierror.NotFoundError
	if err := e.svc.Unlink(pwCtx(), pwCaseID, pdItem1); !errors.As(err, &nfe) {
		t.Errorf("no active link: %v", err)
	}
	// The originating case's link is never removed: 409 originating_link.
	e.repo.unlinkErr = repository.ErrOriginatingCaseLink
	var ce *apierror.ConflictError
	if err := e.svc.Unlink(pwCtx(), pwCaseID, pdItem1); !errors.As(err, &ce) || ce.Code != apierror.CodeOriginatingLink {
		t.Errorf("originating link: %v", err)
	}
}

func TestProductDiscussionReads_CallersAndFilters(t *testing.T) {
	e := newPDEnv()
	custSvc := NewProductDiscussionService(e.eng, e.repo, customerAccess{})
	var fe *apierror.ForbiddenError
	if _, err := custSvc.ListForCase(pwCtx(), pwCaseID); !errors.As(err, &fe) {
		t.Errorf("customer list: %v", err)
	}
	if _, _, err := custSvc.Link(pwCtx(), domain.LinkProductDiscussionRequest{CaseID: pwCaseID, WorkItemID: pdItem1}); !errors.As(err, &fe) {
		t.Errorf("customer link: %v", err)
	}
	if err := custSvc.Unlink(pwCtx(), pwCaseID, pdItem1); !errors.As(err, &fe) {
		t.Errorf("customer unlink: %v", err)
	}

	var ve *apierror.ValidationError
	bad := map[string]domain.SearchProductDiscussionsFilters{
		"githubState":    {GitHubState: "MERGED"},
		"boardStatus":    {BoardStatuses: []string{"OPEN", "NOPE"}},
		"caseId":         {CaseID: "x"},
		"case+unmatched": {CaseID: pwCaseID, Unmatched: true},
		"long query":     {Query: strings.Repeat("a", 201)},
	}
	for name, f := range bad {
		if _, err := e.svc.Search(pwCtx(), domain.SearchProductDiscussionsRequest{Filters: f}); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.svc.Search(pwCtx(), domain.SearchProductDiscussionsRequest{Pagination: domain.Pagination{Limit: 51}}); !errors.As(err, &ve) {
		t.Errorf("limit 51: %v", err)
	}
	resp, err := e.svc.Search(pwCtx(), domain.SearchProductDiscussionsRequest{Filters: domain.SearchProductDiscussionsFilters{GitHubState: "closed"}})
	if err != nil || resp.Limit != 20 || resp.Offset != 0 {
		t.Errorf("defaults: %+v %v", resp, err)
	}
}

// An issue a case's create request has recorded (PENDING or GITHUB_CREATED) but not
// finished registering must not be registered by a manual link: that would steal it.
func TestProductDiscussionLink_RefusesAnIssueBeingCreatedFromACase(t *testing.T) {
	e := newPDEnv()
	e.repo.beingCreated = true
	_, _, err := e.link(byIssue())
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != apierror.CodeRequestInProgress || !strings.Contains(ce.Msg, "retry shortly") {
		t.Fatalf("err = %v, want a 409 request_in_progress", err)
	}
	if len(e.repo.registered) != 0 || e.eng.detailCalls != 0 {
		t.Errorf("registered=%d github reads=%d: nothing may happen", len(e.repo.registered), e.eng.detailCalls)
	}
	// A failed check is an error, not a registration.
	e = newPDEnv()
	e.repo.beingCreatedErr = errors.New("db down")
	if _, _, err := e.link(byIssue()); err == nil || len(e.repo.registered) != 0 {
		t.Fatalf("err = %v registered=%d", err, len(e.repo.registered))
	}
}

// Both link paths bound the create-request claim by productCreationClaimWindow.
func TestProductDiscussionLink_PassesTheCreationClaimWindow(t *testing.T) {
	e := newPDEnv()
	if _, _, err := e.link(byIssue()); err != nil {
		t.Fatal(err)
	}
	if len(e.repo.beingCreatedWindows) == 0 {
		t.Fatal("IssueBeingCreated not consulted")
	}
	for _, w := range e.repo.beingCreatedWindows {
		if w != productCreationClaimWindow {
			t.Errorf("window = %v, want %v", w, productCreationClaimWindow)
		}
	}
}

// Get returns the repository's detail with the standing applied: the issue body and the
// conversation are not part of it (they are read from GitHub), pending comments are.
func TestProductDiscussionGet_ReturnsThePendingComments(t *testing.T) {
	e := newPDEnv()
	e.repo.detail = domain.ProductDiscussionDetail{PendingComments: []domain.ProductDiscussionPendingComment{{CommandID: "c1", Body: "hi", Status: "FAILED"}}}
	d, err := e.svc.Get(pwCtx(), pdItem1)
	if err != nil || len(d.PendingComments) != 1 || d.PendingComments[0].Body != "hi" {
		t.Fatalf("detail = %+v err=%v", d, err)
	}
}

// fakePDLinkCommands records the GitHub comments a link queues.
type fakePDLinkCommands struct {
	inputs []repository.PortalCommentInput
	err    error
}

func (f *fakePDLinkCommands) InsertPortalComment(_ context.Context, in repository.PortalCommentInput) (repository.PortalCommentResult, error) {
	f.inputs = append(f.inputs, in)
	return repository.PortalCommentResult{}, f.err
}
func (f *fakePDLinkCommands) UserDisplayName(context.Context, string) (string, error) {
	return "", nil
}

func newPDEffectsEnv() (*pdEnv, *fakePWCases, *fakePDLinkCommands) {
	e := newPDEnv()
	cases, cmds := &fakePWCases{}, &fakePDLinkCommands{}
	e.svc = WithProductDiscussionLinkEffects(e.svc, cases, cmds)
	return e, cases, cmds
}

func TestProductDiscussionLinkEffects(t *testing.T) {
	t.Run("a new link writes one case note and queues one GitHub comment", func(t *testing.T) {
		e, cases, cmds := newPDEffectsEnv()
		e.repo.linkCreated = true
		if _, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err != nil || !created {
			t.Fatalf("created=%v err=%v", created, err)
		}
		if len(cases.notes) != 1 || !strings.HasPrefix(cases.notes[0], "Linked to product discussion PD0000001 by ") || strings.Contains(cases.notes[0], "github.com") || strings.Contains(cases.notes[0], "example-org") {
			t.Errorf("notes = %q", cases.notes)
		}
		if len(cmds.inputs) != 1 || cmds.inputs[0].IdempotencyKey != "case-link:link-1" || cmds.inputs[0].WorkItemID != pdItem1 ||
			cmds.inputs[0].GitHubBody != "Also affects WSO2 case CS1 (linked by "+pwEmail+")." {
			t.Errorf("commands = %+v", cmds.inputs)
		}
	})
	t.Run("a same-case re-link writes nothing", func(t *testing.T) {
		e, cases, cmds := newPDEffectsEnv()
		e.repo.activeLink = "link-0"
		if _, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err != nil || created {
			t.Fatalf("created=%v err=%v", created, err)
		}
		if len(cases.notes) != 0 || len(cmds.inputs) != 0 {
			t.Errorf("notes=%q commands=%+v", cases.notes, cmds.inputs)
		}
	})
	t.Run("a concurrent request that linked first writes nothing", func(t *testing.T) {
		e, cases, cmds := newPDEffectsEnv()
		e.repo.linkCreated = false // LinkExisting found the active link another request made
		if _, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err != nil || created {
			t.Fatalf("created=%v err=%v", created, err)
		}
		if len(cases.notes) != 0 || len(cmds.inputs) != 0 {
			t.Errorf("notes=%q commands=%+v", cases.notes, cmds.inputs)
		}
	})
	t.Run("no refusal writes a note or a comment", func(t *testing.T) {
		refusals := map[string]func(r *fakePDRepo){
			"closed case": func(r *fakePDRepo) { r.kase.State = domain.CaseStateClosed },
			"resolved": func(r *fakePDRepo) {
				r.target = &repository.ProductDiscussionLinkTarget{ResolvedOrClosed: true, LinkState: "ACTIVE"}
			},
			"patch": func(r *fakePDRepo) {
				r.target = &repository.ProductDiscussionLinkTarget{LinkState: "ACTIVE", Labels: []string{"Type/Patch"}}
			},
			"link inactive": func(r *fakePDRepo) { r.target = &repository.ProductDiscussionLinkTarget{LinkState: "DELETED"} },
			"in flight":     func(r *fakePDRepo) { r.beingCreated = true },
			"not found":     func(r *fakePDRepo) { r.targetErr = &apierror.NotFoundError{Msg: "product discussion not found"} },
		}
		for name, setup := range refusals {
			e, cases, cmds := newPDEffectsEnv()
			e.repo.linkCreated = true
			setup(e.repo)
			if _, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err == nil {
				t.Errorf("%s: no error", name)
			}
			if len(e.repo.linkCalls) != 0 || len(cases.notes) != 0 || len(cmds.inputs) != 0 {
				t.Errorf("%s: link calls %v, notes %q, commands %+v", name, e.repo.linkCalls, cases.notes, cmds.inputs)
			}
		}
	})
	t.Run("a failing note or queue never fails the request", func(t *testing.T) {
		e, cases, cmds := newPDEffectsEnv()
		e.repo.linkCreated = true
		cases.noteErr = errors.New("note failed")
		cmds.err = errors.New("queue failed")
		if _, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err != nil || !created {
			t.Fatalf("created=%v err=%v", created, err)
		}
		if len(cases.notes) != 1 || len(cmds.inputs) != 1 {
			t.Errorf("both effects must be attempted: notes=%q commands=%+v", cases.notes, cmds.inputs)
		}
	})
}

func TestProductDiscussionLinkNoteCarriesPortalLink(t *testing.T) {
	e, cases, _ := newPDEffectsEnv()
	e.svc = WithProductDiscussionPortalBaseURL(e.svc, "https://portal.example.test/")
	e.repo.linkCreated = true
	if _, created, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if len(cases.notes) != 1 || !strings.HasSuffix(cases.notes[0], ": https://portal.example.test/product-discussions/"+pdItem1) {
		t.Errorf("notes = %q", cases.notes)
	}
}

func TestProductDiscussionPortalURL(t *testing.T) {
	for _, tc := range []struct{ base, id, want string }{
		{"https://p.test", "abc", "https://p.test/product-discussions/abc"},
		{" https://p.test// ", "abc", "https://p.test/product-discussions/abc"},
		{"", "abc", ""},
		{"https://p.test", "", ""},
	} {
		if got := productDiscussionPortalURL(tc.base, tc.id); got != tc.want {
			t.Errorf("productDiscussionPortalURL(%q, %q) = %q, want %q", tc.base, tc.id, got, tc.want)
		}
	}
}

func TestProductDiscussionUnlinkEffects(t *testing.T) {
	t.Run("an unlink writes a case note and queues nothing", func(t *testing.T) {
		e, cases, cmds := newPDEffectsEnv()
		e.repo.unlinkOK = true
		if err := e.svc.Unlink(pwCtx(), pwCaseID, pdItem1); err != nil {
			t.Fatal(err)
		}
		if len(cases.notes) != 1 || !strings.HasPrefix(cases.notes[0], "Unlinked from product discussion PD0000001 by ") || strings.Contains(cases.notes[0], "example-org") || len(cmds.inputs) != 0 {
			t.Errorf("notes=%q commands=%+v", cases.notes, cmds.inputs)
		}
	})
	t.Run("the originating link is a 409 originating_link with no note", func(t *testing.T) {
		e, cases, cmds := newPDEffectsEnv()
		e.repo.unlinkErr = repository.ErrOriginatingCaseLink
		var ce *apierror.ConflictError
		err := e.svc.Unlink(pwCtx(), pwCaseID, pdItem1)
		if !errors.As(err, &ce) || ce.Code != apierror.CodeOriginatingLink || len(cases.notes) != 0 || len(cmds.inputs) != 0 {
			t.Fatalf("err=%v notes=%q commands=%+v", err, cases.notes, cmds.inputs)
		}
	})
	t.Run("no active link is a 404 with no note", func(t *testing.T) {
		e, cases, _ := newPDEffectsEnv()
		var nfe *apierror.NotFoundError
		if err := e.svc.Unlink(pwCtx(), pwCaseID, pdItem1); !errors.As(err, &nfe) || len(cases.notes) != 0 {
			t.Fatalf("err=%v notes=%q", err, cases.notes)
		}
	})
	t.Run("a failing note never fails the unlink", func(t *testing.T) {
		e, cases, _ := newPDEffectsEnv()
		e.repo.unlinkOK = true
		cases.noteErr = errors.New("note failed")
		if err := e.svc.Unlink(pwCtx(), pwCaseID, pdItem1); err != nil {
			t.Fatal(err)
		}
	})
}

// pagedComments is an engineering client whose comment listing is two pages, the earlier comment
// on the second page (the listing's order is not pinned).
type pagedComments struct {
	productDiscussionEngineering
	pages map[int][]engineeringentity.IssueComment
	reads []int
}

func (p *pagedComments) ListIssueComments(_ context.Context, _, _, _ string, _ int, q engineeringentity.ListCommentsQuery) ([]engineeringentity.IssueComment, error) {
	p.reads = append(p.reads, q.Page)
	return p.pages[q.Page], nil
}

type recordingFirstResponse struct {
	repository.ProductDiscussionRepository
	got []repository.FirstResponseComment
}

func (r *recordingFirstResponse) RecordFirstResponseCandidate(_ context.Context, c repository.FirstResponseComment) (repository.FirstResponseOutcome, error) {
	r.got = append(r.got, c)
	return repository.FirstResponseOutcome{Changed: true}, nil
}

func TestRecordFirstResponse_FindsTheEarliestCommentAcrossPages(t *testing.T) {
	login := "customer"
	mk := func(id int64, at string) engineeringentity.IssueComment {
		return engineeringentity.IssueComment{ID: id, Body: "b", AuthorLogin: &login, CreatedAt: at, UpdatedAt: at}
	}
	page1 := make([]engineeringentity.IssueComment, reconcileCommentPageSize)
	for i := range page1 {
		page1[i] = mk(int64(1000+i), "2026-11-20T10:00:00Z")
	}
	eng := &pagedComments{pages: map[int][]engineeringentity.IssueComment{
		1: page1,
		2: {mk(7, "2026-11-19T09:00:00Z")},
	}}
	rec := &recordingFirstResponse{}
	s := &productDiscussionService{eng: eng, repo: rec}
	s.recordFirstResponse(context.Background(), "wi-1", "example-org", "example-repo", 5)
	if len(eng.reads) != 2 {
		t.Fatalf("pages read = %v, want both", eng.reads)
	}
	if len(rec.got) != 1 || rec.got[0].CommentID != 7 {
		t.Fatalf("recorded = %+v, want only the page-2 comment 7", rec.got)
	}
}
