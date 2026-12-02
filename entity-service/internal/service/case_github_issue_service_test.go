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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const cgiCaseID = "e0048c8e-1bd5-4a10-8d4e-64a2604bcb6e"

type fakeIssueCreator struct {
	owner, repo, title, body string
	labels                   []string
	calls                    int
	err                      error
}

func (f *fakeIssueCreator) CreateIssue(_ context.Context, owner, repo, title, body string, labels []string) (*github.CreatedIssue, error) {
	f.calls++
	f.owner, f.repo, f.title, f.body, f.labels = owner, repo, title, body, labels
	if f.err != nil {
		return nil, f.err
	}
	return &github.CreatedIssue{Number: 42, HTMLURL: "https://github.com/" + owner + "/" + repo + "/issues/42"}, nil
}

type fakeCGIRepo struct {
	accountID string
	mapping   *repository.RepoMapping
	linkErr   error
	// notLinked makes the link write report no row changed, as the real
	// one does for a case that vanished or already carries the number.
	notLinked bool
	linkedTo  int
	linkCalls int
}

func (f *fakeCGIRepo) AccountForCase(context.Context, string) (string, error) {
	return f.accountID, nil
}
func (f *fakeCGIRepo) RepoForAccount(context.Context, string) (*repository.RepoMapping, error) {
	return f.mapping, nil
}
func (f *fakeCGIRepo) SetCaseGithubIssueNumber(_ context.Context, _ string, n int) (bool, error) {
	f.linkCalls++
	if f.linkErr != nil {
		return false, f.linkErr
	}
	if f.notLinked {
		return false, nil
	}
	f.linkedTo = n
	return true, nil
}

// fakeCaseSvcForIssue supplies what this service reads: the case's state,
// and for the event, the view's other fields when a test sets view.
type fakeCaseSvcForIssue struct {
	state domain.CaseState
	view  *domain.CaseView
	err   error
	// goneAfter, when set, makes every read after the first fail with it:
	// the case vanished between the state gate and the link write.
	goneAfter error
	reads     int
}

func (f *fakeCaseSvcForIssue) GetCaseByID(context.Context, string) (domain.CaseView, error) {
	f.reads++
	if f.err != nil {
		return domain.CaseView{}, f.err
	}
	if f.goneAfter != nil && f.reads > 1 {
		return domain.CaseView{}, f.goneAfter
	}
	st := f.state
	if f.view != nil {
		cv := *f.view
		cv.State = &st
		return cv, nil
	}
	return domain.CaseView{State: &st}, nil
}

func cgiRequest() domain.CreateCaseGithubIssueRequest {
	return domain.CreateCaseGithubIssueRequest{
		CaseID:      cgiCaseID,
		Reason:      domain.CaseGithubIssueReasonDefault,
		Title:       "Gateway returns 502 under load",
		Description: "Sustained 502s above 400 rps.",
	}
}

func cgiService(gh githubIssueCreator, repo caseGithubIssueRepo, state domain.CaseState) CaseGithubIssueService {
	return NewCaseGithubIssueService(gh, repo, &fakeCaseSvcForIssue{state: state}, DefaultGithubLabels(), nil)
}

// cgiCaseView is a case with everything the event carries filled in.
func cgiCaseView() *domain.CaseView {
	sev := domain.CaseSeverityCritical
	typ := "case"
	return &domain.CaseView{
		ID:             cgiCaseID,
		Number:         "CS0000001",
		InternalID:     "WSO2-1000",
		Subject:        "Gateway returns 502 under load",
		Severity:       &sev,
		Type:           &typ,
		ProjectDetails: &domain.EntityRef{ID: "p1", Name: "Project One"},
		AccountDetails: &domain.AccountRef{ID: "a1", Name: "Acme", CreTeam: &domain.EntityRef{ID: "t1", Name: "Team Nova"}},
		DeployedProductDetails: &domain.DeployedProductRef{
			Product: &domain.EntityRef{ID: "pr1", Name: "Choreo"},
		},
	}
}

func cgiServiceWithPublisher(gh githubIssueCreator, repo caseGithubIssueRepo, publisher caseGithubIssuePublisher) CaseGithubIssueService {
	return NewCaseGithubIssueService(gh, repo, &fakeCaseSvcForIssue{state: domain.CaseStateOpen, view: cgiCaseView()}, DefaultGithubLabels(), publisher)
}

func cgiMappedRepo() *fakeCGIRepo {
	return &fakeCGIRepo{
		accountID: "a1",
		mapping:   &repository.RepoMapping{AccountID: "a1", AccountName: "Acme", Owner: "wso2", Repository: "choreo"},
	}
}

func TestCreateCaseGithubIssue_FilesAndLinks(t *testing.T) {
	gh, repo := &fakeIssueCreator{}, cgiMappedRepo()
	resp, err := cgiService(gh, repo, domain.CaseStateOpen).
		CreateCaseGithubIssue(context.Background(), cgiRequest())
	if err != nil {
		t.Fatalf("CreateCaseGithubIssue: %v", err)
	}
	if gh.owner != "wso2" || gh.repo != "choreo" {
		t.Errorf("filed in %s/%s, want wso2/choreo", gh.owner, gh.repo)
	}
	if resp.Issue.Number != 42 || resp.Issue.Repo != "wso2/choreo" {
		t.Errorf("response = %+v", resp.Issue)
	}
	// The whole point: the case is now linked, which is what opens gate 2.
	if repo.linkedTo != 42 {
		t.Errorf("case linked to issue %d, want 42", repo.linkedTo)
	}
}

// An issue filed from a case must be recognisable by our own inbound sync,
// which keys on the [CR]: title prefix and a CR class label -- not on a type
// label, which no product repository applies.
func TestCreateCaseGithubIssue_IsRecognisableByOurOwnInbound(t *testing.T) {
	gh := &fakeIssueCreator{}
	if _, err := cgiService(gh, cgiMappedRepo(), domain.CaseStateOpen).
		CreateCaseGithubIssue(context.Background(), cgiRequest()); err != nil {
		t.Fatalf("CreateCaseGithubIssue: %v", err)
	}
	if !IsChangeRequestTitle(gh.title) {
		t.Errorf("title %q carries no [CR]: prefix, so our webhook would ignore it", gh.title)
	}
	if _, ok := DefaultGithubLabels().ClassOf(gh.labels); !ok {
		t.Errorf("labels %v carry no single CR class label", gh.labels)
	}
}

// A title that already has the prefix is not given a second one.
func TestCreateCaseGithubIssue_DoesNotDoublePrefix(t *testing.T) {
	gh := &fakeIssueCreator{}
	req := cgiRequest()
	req.Title = "[CR]: already prefixed"
	if _, err := cgiService(gh, cgiMappedRepo(), domain.CaseStateOpen).
		CreateCaseGithubIssue(context.Background(), req); err != nil {
		t.Fatalf("CreateCaseGithubIssue: %v", err)
	}
	if gh.title != "[CR]: already prefixed" {
		t.Errorf("title = %q", gh.title)
	}
}

func TestCreateCaseGithubIssue_RepoOverrideWins(t *testing.T) {
	gh, repo := &fakeIssueCreator{}, cgiMappedRepo()
	req := cgiRequest()
	req.RepoOverride = &domain.CaseGithubIssueRepoOverride{Owner: "wso2-enterprise", Repo: "apim-internal"}
	if _, err := cgiService(gh, repo, domain.CaseStateOpen).
		CreateCaseGithubIssue(context.Background(), req); err != nil {
		t.Fatalf("CreateCaseGithubIssue: %v", err)
	}
	if gh.owner != "wso2-enterprise" || gh.repo != "apim-internal" {
		t.Errorf("override ignored: filed in %s/%s", gh.owner, gh.repo)
	}
}

// An account nobody has seeded has nowhere to file. Rejected before GitHub is
// called, so a misconfiguration cannot leave a stray issue behind.
func TestCreateCaseGithubIssue_NoMappingIsRejectedBeforeFiling(t *testing.T) {
	gh := &fakeIssueCreator{}
	repo := &fakeCGIRepo{accountID: "a1", mapping: nil}
	_, err := cgiService(gh, repo, domain.CaseStateOpen).
		CreateCaseGithubIssue(context.Background(), cgiRequest())
	if err == nil {
		t.Fatal("want an error")
	}
	if gh.calls != 0 {
		t.Errorf("filed an issue despite having no repository: %d calls", gh.calls)
	}
}

// THE PARTIAL FAILURE. The issue exists; the link does not. The error must
// carry the issue URL and number, or the issue is orphaned and a retry files a
// duplicate.
func TestCreateCaseGithubIssue_LinkFailureNamesTheOrphanedIssue(t *testing.T) {
	gh := &fakeIssueCreator{}
	repo := cgiMappedRepo()
	repo.linkErr = errors.New("connection refused")

	_, err := cgiService(gh, repo, domain.CaseStateOpen).
		CreateCaseGithubIssue(context.Background(), cgiRequest())
	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	for _, want := range []string{"issues/42", "#42"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not name the orphaned issue (%q missing): %s", want, msg)
		}
	}
	if !strings.Contains(msg, "duplicate") {
		t.Errorf("error does not warn that retrying duplicates the issue: %s", msg)
	}
}

// Validation parity with the ServiceNow implementation: the caller must not be
// able to tell which one answered.
func TestCreateCaseGithubIssue_ValidationMatchesTheServiceNowPath(t *testing.T) {
	cases := map[string]func(*domain.CreateCaseGithubIssueRequest){
		"no case id":       func(r *domain.CreateCaseGithubIssueRequest) { r.CaseID = "" },
		"case id not uuid": func(r *domain.CreateCaseGithubIssueRequest) { r.CaseID = "nope" },
		"bad reason":       func(r *domain.CreateCaseGithubIssueRequest) { r.Reason = "whatever" },
		"no title":         func(r *domain.CreateCaseGithubIssueRequest) { r.Title = "" },
		"no description":   func(r *domain.CreateCaseGithubIssueRequest) { r.Description = "" },
		"half an override": func(r *domain.CreateCaseGithubIssueRequest) {
			r.RepoOverride = &domain.CaseGithubIssueRepoOverride{Owner: "wso2"}
		},
	}
	for name, mangle := range cases {
		t.Run(name, func(t *testing.T) {
			gh := &fakeIssueCreator{}
			req := cgiRequest()
			mangle(&req)
			if _, err := cgiService(gh, cgiMappedRepo(), domain.CaseStateOpen).
				CreateCaseGithubIssue(context.Background(), req); err == nil {
				t.Fatal("want a validation error")
			}
			if gh.calls != 0 {
				t.Errorf("an invalid request reached GitHub")
			}
		})
	}
}

// The state gate, same set the ServiceNow API enforces.
func TestCreateCaseGithubIssue_ClosedCaseIsRefused(t *testing.T) {
	gh := &fakeIssueCreator{}
	_, err := cgiService(gh, cgiMappedRepo(), domain.CaseStateClosed).
		CreateCaseGithubIssue(context.Background(), cgiRequest())
	if err == nil {
		t.Fatal("want a conflict for a closed case")
	}
	if gh.calls != 0 {
		t.Errorf("filed an issue for a closed case")
	}
}

// THE EVENT. Filing a P0 issue announces it on the bus, keyed by the case,
// so the on-duty engineer for the product can be paged. Published only
// after the case is linked, carrying what a consumer needs to route and to
// show.
func TestCreateCaseGithubIssue_PublishesCaseGithubIssueCreated(t *testing.T) {
	gh, repo, pub := &fakeIssueCreator{}, cgiMappedRepo(), &fakePublisher{}
	ctx := auth.WithIdentity(context.Background(), auth.Identity{UserEmail: "engineer@example.com"})
	req := cgiRequest()
	label, level := "Type/Bug", "Priority/Immediate(P0)"
	req.IssueTypeLabel, req.PriorityLevel = &label, &level

	if _, err := cgiServiceWithPublisher(gh, repo, pub).CreateCaseGithubIssue(ctx, req); err != nil {
		t.Fatalf("CreateCaseGithubIssue: %v", err)
	}
	if len(pub.sent) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.sent))
	}
	got := pub.sent[0]
	if got.Type != events.TypeCaseGithubIssueCreated || got.EntityID != cgiCaseID {
		t.Fatalf("published %s keyed by %q, want %s keyed by the case", got.Type, got.EntityID, events.TypeCaseGithubIssueCreated)
	}
	var p events.CaseGithubIssueCreatedPayload
	if err := json.Unmarshal(got.Payload, &p); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	want := events.CaseGithubIssueCreatedPayload{
		CaseID: cgiCaseID, CaseNumber: "CS0000001", WSO2CaseID: "WSO2-1000",
		CaseTitle: "Gateway returns 502 under load", CaseType: "CASE", Severity: "CRITICAL",
		Product: "Choreo", Team: "Team Nova", ProjectID: "p1", AccountID: "a1",
		IssueURL: "https://github.com/wso2/choreo/issues/42", IssueNumber: 42, IssueRepo: "wso2/choreo",
		Reason: "default", IssueTypeLabel: "Type/Bug", PriorityLevel: "Priority/Immediate(P0)",
		FiledByEmail: "engineer@example.com",
	}
	if p != want {
		t.Errorf("payload = %+v\nwant      %+v", p, want)
	}
}

// P0 ONLY. The event pages someone, and only an immediate-attention issue
// warrants that: P1..P3 and a Patch (no priority at all) publish nothing.
func TestCreateCaseGithubIssue_OnlyP0Publishes(t *testing.T) {
	cases := map[string]struct {
		level *string
		want  bool
	}{
		"P0":               {strPtr("Priority/Immediate(P0)"), true},
		"P0 lowercase":     {strPtr("priority/immediate(p0)"), true},
		"P0 reworded":      {strPtr("P0 - Immediate"), true},
		"P1":               {strPtr("Priority/High(P1)"), false},
		"P2":               {strPtr("Priority/Medium(P2)"), false},
		"P3":               {strPtr("Priority/Low(P3)"), false},
		"P01 is not P0":    {strPtr("Priority/Immediate(P01)"), false},
		"P0 inside a word": {strPtr("Priority/XP0Y"), false},
		"no priority":      {nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			gh, repo, pub := &fakeIssueCreator{}, cgiMappedRepo(), &fakePublisher{}
			req := cgiRequest()
			req.PriorityLevel = tc.level
			if _, err := cgiServiceWithPublisher(gh, repo, pub).CreateCaseGithubIssue(context.Background(), req); err != nil {
				t.Fatalf("CreateCaseGithubIssue: %v", err)
			}
			want := 0
			if tc.want {
				want = 1
			}
			if len(pub.sent) != want {
				t.Errorf("published %d events, want %d", len(pub.sent), want)
			}
			if repo.linkedTo != 42 {
				t.Errorf("issue not linked as usual: %d", repo.linkedTo)
			}
		})
	}
}

// cgiP0Request is a request that qualifies for the event.
func cgiP0Request() domain.CreateCaseGithubIssueRequest {
	req := cgiRequest()
	req.PriorityLevel = strPtr("Priority/Immediate(P0)")
	return req
}

// A link write that changed no row because the case already carried this
// number announces nothing, and the request still succeeds.
func TestCreateCaseGithubIssue_UnchangedLinkPublishesNothing(t *testing.T) {
	gh, repo, pub := &fakeIssueCreator{}, cgiMappedRepo(), &fakePublisher{}
	repo.notLinked = true
	if _, err := cgiServiceWithPublisher(gh, repo, pub).CreateCaseGithubIssue(context.Background(), cgiP0Request()); err != nil {
		t.Fatalf("CreateCaseGithubIssue: %v", err)
	}
	if len(pub.sent) != 0 {
		t.Errorf("published %d events for a case the write did not link", len(pub.sent))
	}
}

// A link write that changed no row because the case is GONE is the orphaned
// issue again: an error naming the issue, and nothing announced.
func TestCreateCaseGithubIssue_VanishedCaseNamesTheOrphanedIssue(t *testing.T) {
	gh, repo, pub := &fakeIssueCreator{}, cgiMappedRepo(), &fakePublisher{}
	repo.notLinked = true
	caseSvc := &fakeCaseSvcForIssue{state: domain.CaseStateOpen, view: cgiCaseView(), goneAfter: errors.New("case not found")}
	svc := NewCaseGithubIssueService(gh, repo, caseSvc, DefaultGithubLabels(), pub)
	_, err := svc.CreateCaseGithubIssue(context.Background(), cgiP0Request())
	if err == nil {
		t.Fatal("want an error for a case that vanished before the link")
	}
	for _, want := range []string{"issues/42", "#42", "duplicate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not name the orphaned issue (%q missing): %s", want, err)
		}
	}
	if len(pub.sent) != 0 {
		t.Errorf("published %d events for a case that is gone", len(pub.sent))
	}
}

// An orphaned issue (filed, not linked) is not announced: a consumer paging
// someone must be able to reach the issue from the case.
func TestCreateCaseGithubIssue_LinkFailurePublishesNothing(t *testing.T) {
	gh, repo, pub := &fakeIssueCreator{}, cgiMappedRepo(), &fakePublisher{}
	repo.linkErr = errors.New("connection refused")
	if _, err := cgiServiceWithPublisher(gh, repo, pub).CreateCaseGithubIssue(context.Background(), cgiP0Request()); err == nil {
		t.Fatal("want an error")
	}
	if len(pub.sent) != 0 {
		t.Errorf("published %d events for an unlinked issue", len(pub.sent))
	}
}

// The publish is best effort: the issue exists and is linked, so a bus
// failure must not fail the request (a retry would file a duplicate).
func TestCreateCaseGithubIssue_PublishFailureDoesNotFailTheRequest(t *testing.T) {
	gh, repo := &fakeIssueCreator{}, cgiMappedRepo()
	resp, err := cgiServiceWithPublisher(gh, repo, &failingPublisher{}).CreateCaseGithubIssue(context.Background(), cgiP0Request())
	if err != nil {
		t.Fatalf("CreateCaseGithubIssue: %v", err)
	}
	if resp.Issue.Number != 42 || repo.linkedTo != 42 {
		t.Errorf("issue not filed and linked as usual: %+v, linked %d", resp.Issue, repo.linkedTo)
	}
}
