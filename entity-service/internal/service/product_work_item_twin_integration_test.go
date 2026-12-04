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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// A create whose answer was lost must not leave a duplicate issue (a new key for the same request
// is a twin of the earlier one) or an orphan (the reconcile finishes or abandons it), against
// PostgreSQL with a fake engineering entity and the real case, tag-rule and SLA wiring. Skipped
// without ENTITY_TEST_DATABASE_URL.

const (
	pwdCase2ID = "77000000-0000-4000-8000-0000000000c2"
	pwdTitle   = "Same title after a lost answer"
	pwdOther   = "other.engineer@wso2.com"
)

// countingSLA wraps the real SLA engine and counts the registrations the create flow makes.
type countingSLA struct {
	WorkItemSLAEngine
	mu         sync.Mutex
	registered []string
	errs       []error
}

func (c *countingSLA) RegisterWorkItemClocks(ctx context.Context, id string) error {
	c.mu.Lock()
	c.registered = append(c.registered, id)
	c.mu.Unlock()
	err := c.WorkItemSLAEngine.RegisterWorkItemClocks(ctx, id)
	if err != nil {
		c.mu.Lock()
		c.errs = append(c.errs, err)
		c.mu.Unlock()
	}
	return err
}

func (c *countingSLA) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.registered)
}

type pwdEnv struct {
	pool *pgxpool.Pool
	svc  ProductWorkItemService
	repo repository.ProductWorkItemRepository
	eng  *fakePWEng
	sla  *countingSLA
	next int // the next GitHub issue number the fake creates
}

func newPWDEnv(t *testing.T) *pwdEnv {
	t.Helper()
	pool := pwiPool(t)
	pwiSeed(t, pool)
	// A second case on the same account, project and deployed product.
	if _, err := pool.Exec(context.Background(), `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, account_id, project_id, deployment_id, deployed_product_id)
		   VALUES ($1, now(), now(), 'test', 'test', 'PWI-CASE-2', 'PWI-WSO2-2', 'pwi case 2', 'CASE', $2, $3, $4, $5)`, pwdCase2ID, pwiAccountID, pwiProjectID, pwiDeployID, pwiDPID); err != nil {
		t.Fatalf("seed second case: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO "case" (id, autoclose_enabled, state, work_state) VALUES ($1, false, 'WORK_IN_PROGRESS', 'ONGOING')`, pwdCase2ID); err != nil {
		t.Fatalf("seed second case: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM work_item_creation_request WHERE case_id = $1`, pwdCase2ID)
	})
	cases := NewCaseService(repository.NewCaseRepository(repository.NewScoped(pool)), repository.NewUserRepository(pool), nil, internalAccess{}, repository.NewProjectContactRepository(pool))
	rule := NewProductDiscussionCaseTagRule(repository.NewProductDiscussionCaseTagRepository(repository.NewScoped(pool)), cases)
	sla := &countingSLA{WorkItemSLAEngine: NewWorkItemSLAEngine(repository.NewSLAEngineRepository(repository.NewScoped(pool), ""))}
	repo := repository.NewProductWorkItemRepository(repository.NewScoped(pool))
	e := &pwdEnv{pool: pool, repo: repo, eng: &fakePWEng{}, sla: sla, next: 300}
	e.svc = WithProductWorkItemSLA(WithProductCaseTagRule(
		NewProductWorkItemService(e.eng, repo, repository.NewProductRepoMappingRepository(pool), cases, internalAccess{}), rule), sla)
	e.arm()
	return e
}

// arm makes the next create succeed on GitHub with a fresh issue number.
func (e *pwdEnv) arm() {
	e.next++
	node := "I_pwd" + time.Now().Format("150405.000000") + strconv.Itoa(e.next)
	e.eng.createErr = nil
	e.eng.createRef = engineeringentity.IssueRef{ID: int64(e.next), NodeID: node, Number: e.next}
	e.eng.detail = engineeringentity.IssueDetail{NodeID: node, Number: e.next, HTMLURL: "https://github.com/pwi-org/pwi-repo/issues/" + strconv.Itoa(e.next),
		CreatedAt: "2026-11-18T10:00:00Z"}
}

func pwdCtx(email string) context.Context {
	return repository.WithSystemIdentity(auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: email}))
}

// pwdServiceCtx is what the reconcile runs under: a service credential, no user.
func pwdServiceCtx() context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: "csm-scheduled-tasks"})
}

func pwdReq(caseID, key, title string) domain.CreateProductWorkItemRequest {
	return domain.CreateProductWorkItemRequest{CaseID: caseID, IdempotencyKey: key, Title: title, Description: "It fails.",
		IssueTypeLabel: "Type/Discussion", PriorityLevel: "Priority/High", UpdateLevel: "U7"}
}

// lose runs a create whose answer GitHub's side never delivers: the engineering
// entity times out. withIssue says whether the issue exists on GitHub anyway.
func (e *pwdEnv) lose(t *testing.T, email, caseID, key, title string, withIssue bool) {
	t.Helper()
	e.loseReq(t, email, pwdReq(caseID, key, title), withIssue)
}

func (e *pwdEnv) loseReq(t *testing.T, email string, req domain.CreateProductWorkItemRequest, withIssue bool) {
	t.Helper()
	n := len(e.eng.createCalls)
	e.eng.createErr = errors.New("timeout")
	_, _, err := e.svc.CreateProductWorkItem(pwdCtx(email), req)
	wantStatus(t, err, 502)
	if len(e.eng.createCalls) != n+1 {
		t.Fatalf("the lost create did not reach GitHub")
	}
	if withIssue {
		body := e.eng.createCalls[n].body
		e.eng.list = append(e.eng.list, engineeringentity.IssueDetail{Number: e.next, Title: req.Title, Body: &body, NodeID: e.eng.detail.NodeID})
	}
	e.arm()
}

func (e *pwdEnv) age(t *testing.T, caseID, key, created, updated string) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE work_item_creation_request SET created_on = NOW() - $3::interval, updated_on = NOW() - $4::interval
		WHERE case_id = $1::uuid AND idempotency_key = $2`, caseID, key, created, updated); err != nil {
		t.Fatal(err)
	}
}

func (e *pwdEnv) pdCount(t *testing.T) int {
	return pwiCount(t, e.pool, `SELECT count(*) FROM work_item WHERE account_id = $1::uuid AND type = 'PRODUCT_DISCUSSION'`, pwiAccountID)
}

func (e *pwdEnv) notes(t *testing.T) int {
	return pwiCount(t, e.pool, `SELECT count(*) FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE' AND content LIKE 'Product discussion opened%'`, pwiCaseID)
}

type pwdRow struct {
	Status    string
	Error     *string
	WorkItem  *string
	CreatedOn time.Time
	GHNumber  *int
	Response  []byte
}

func (e *pwdEnv) row(t *testing.T, caseID, key string) pwdRow {
	t.Helper()
	var r pwdRow
	if err := e.pool.QueryRow(context.Background(), `SELECT status, error, work_item_id::text, created_on, github_issue_number, response FROM work_item_creation_request
		WHERE case_id = $1::uuid AND idempotency_key = $2`, caseID, key).Scan(&r.Status, &r.Error, &r.WorkItem, &r.CreatedOn, &r.GHNumber, &r.Response); err != nil {
		t.Fatalf("row %s: %v", key, err)
	}
	return r
}

func (e *pwdEnv) create(t *testing.T, email, caseID, key string) (domain.CreateProductWorkItemResponse, bool, error) {
	t.Helper()
	return e.svc.CreateProductWorkItem(pwdCtx(email), pwdReq(caseID, key, pwdTitle))
}

// reconcile runs the reconcile's creations phase once.
func (e *pwdEnv) reconcile(t *testing.T) domain.ProductDiscussionReconcileResponse {
	t.Helper()
	sync := &productDiscussionSync{now: time.Now, reserve: 15 * time.Second, defaultBudget: 30 * time.Second, creations: AsProductCreationRecovery(e.svc)}
	var resp domain.ProductDiscussionReconcileResponse
	r := &reconcileRun{resp: &resp, budget: sync.newBudget(pwdServiceCtx()), limit: 500}
	if _, _, err := sync.creationsPhase(pwdServiceCtx(), r, &reconcileCursor{Phase: phaseCreations}); err != nil {
		t.Fatalf("creations phase: %v", err)
	}
	return resp
}

func wantInProgress(t *testing.T, err error) {
	t.Helper()
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != apierror.CodeRequestInProgress {
		t.Fatalf("err = %v, want 409 %s", err, apierror.CodeRequestInProgress)
	}
}

// The main case: the server finished, the answer was lost, the dialog was reopened and sent the
// same request under a new key. One issue, one work item, both keys answer the same.
func TestProductWorkItemTwin_LostAnswerAfterCompletedNewKeyFilesOneIssue(t *testing.T) {
	e := newPWDEnv(t)
	first, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-1")
	if err != nil || !created || first.WorkItem == nil {
		t.Fatalf("first: created=%v err=%v", created, err)
	}
	e.arm() // a second create would get a different issue
	second, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	if err != nil || created || second.WorkItem == nil || second.WorkItem.ID != first.WorkItem.ID || second.Issue != first.Issue {
		t.Fatalf("new key: created=%v err=%v resp=%+v, want the first answer", created, err, second)
	}
	if len(e.eng.createCalls) != 1 || e.pdCount(t) != 1 || e.notes(t) != 1 || e.sla.count() != 1 {
		t.Fatalf("one issue, one work item, one note, one clock expected: creates=%d work items=%d notes=%d clocks=%d",
			len(e.eng.createCalls), e.pdCount(t), e.notes(t), e.sla.count())
	}
	for _, key := range []string{"pwd-1", "pwd-2"} {
		again, created, err := e.create(t, pwEmail, pwiCaseID, key)
		if err != nil || created || again.WorkItem == nil || again.WorkItem.ID != first.WorkItem.ID || again.Issue != first.Issue {
			t.Errorf("replay %s: created=%v err=%v resp=%+v", key, created, err, again)
		}
	}
	r := e.row(t, pwiCaseID, "pwd-2")
	if r.Status != "COMPLETED" || r.WorkItem == nil || *r.WorkItem != first.WorkItem.ID || r.Error == nil || !strings.HasPrefix(*r.Error, "served by") || r.GHNumber != nil {
		t.Errorf("new key's row: %+v", r)
	}
	if len(e.eng.createCalls) != 1 {
		t.Errorf("a replay filed an issue")
	}
}

func TestProductWorkItemTwin_NotATwinFilesANewIssue(t *testing.T) {
	for _, tc := range []struct {
		name   string
		email  string
		caseID string
		edit   func(*domain.CreateProductWorkItemRequest)
		setup  func(*testing.T, *pwdEnv)
	}{
		{name: "identical after 16 minutes", email: pwEmail, caseID: pwiCaseID,
			setup: func(t *testing.T, e *pwdEnv) { e.age(t, pwiCaseID, "pwd-1", "16 minutes", "16 minutes") }},
		{name: "changed description", email: pwEmail, caseID: pwiCaseID, edit: func(r *domain.CreateProductWorkItemRequest) { r.Description = "It fails differently." }},
		{name: "changed priority", email: pwEmail, caseID: pwiCaseID, edit: func(r *domain.CreateProductWorkItemRequest) { r.PriorityLevel = "Priority/Low" }},
		{name: "changed type", email: pwEmail, caseID: pwiCaseID, edit: func(r *domain.CreateProductWorkItemRequest) { r.IssueTypeLabel = "Type/Incident" }},
		{name: "different requester", email: pwdOther, caseID: pwiCaseID},
		{name: "different case", email: pwEmail, caseID: pwdCase2ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPWDEnv(t)
			if _, _, err := e.create(t, pwEmail, pwiCaseID, "pwd-1"); err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				tc.setup(t, e)
			}
			e.arm()
			req := pwdReq(tc.caseID, "pwd-2", pwdTitle)
			if tc.edit != nil {
				tc.edit(&req)
			}
			resp, created, err := e.svc.CreateProductWorkItem(pwdCtx(tc.email), req)
			if err != nil || !created || resp.WorkItem == nil {
				t.Fatalf("created=%v err=%v resp=%+v", created, err, resp)
			}
			if len(e.eng.createCalls) != 2 {
				t.Errorf("creates = %d, want a new issue (2 in all)", len(e.eng.createCalls))
			}
		})
	}
}

func TestProductWorkItemTwin_TwinInFlightIs409ThenTheReplayIsServed(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, true)
	// Left as the lost create left it: touched seconds ago, inside the ambiguous lease.
	_, _, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	wantInProgress(t, err)
	if len(e.eng.createCalls) != 1 || e.pdCount(t) != 0 {
		t.Fatalf("nothing may be filed: creates=%d work items=%d", len(e.eng.createCalls), e.pdCount(t))
	}
	// A3: the refused key's row records the outcome; it is not left PENDING with no note and a full lease.
	r := e.row(t, pwiCaseID, "pwd-2")
	if r.Error == nil || r.Status == "COMPLETED" {
		t.Fatalf("the refused key's row = %+v, want an outcome recorded", r)
	}
	// The twin's own retry completes it.
	e.age(t, pwiCaseID, "pwd-1", "3 minutes", "3 minutes")
	first, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-1")
	if err != nil || !created || first.WorkItem == nil {
		t.Fatalf("twin retry: created=%v err=%v", created, err)
	}
	// The replay of the new key is not held up and is served by it.
	again, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	if err != nil || created || again.WorkItem == nil || again.WorkItem.ID != first.WorkItem.ID {
		t.Fatalf("replay: created=%v err=%v resp=%+v", created, err, again)
	}
	if len(e.eng.createCalls) != 1 || e.pdCount(t) != 1 || e.notes(t) != 1 {
		t.Errorf("once: creates=%d work items=%d notes=%d", len(e.eng.createCalls), e.pdCount(t), e.notes(t))
	}
}

// A stale twin (left PENDING) whose issue exists: the new key adopts it. The twin's later same-key
// retry and the reconcile both end served by the new key, not FAILED, with no second issue.
func TestProductWorkItemTwin_StaleTwinWithIssueIsAdoptedByTheNewKey(t *testing.T) {
	for _, via := range []string{"retry", "reconcile"} {
		t.Run(via, func(t *testing.T) {
			e := newPWDEnv(t)
			e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, true)
			if via == "retry" {
				e.age(t, pwiCaseID, "pwd-1", "3 minutes", "3 minutes")
			} else {
				e.age(t, pwiCaseID, "pwd-1", "12 minutes", "11 minutes") // a twin (under 15 minutes apart) and stale for the reconcile
			}
			r1 := e.row(t, pwiCaseID, "pwd-1")
			second, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
			if err != nil || !created || second.WorkItem == nil {
				t.Fatalf("new key: created=%v err=%v", created, err)
			}
			if len(e.eng.createCalls) != 1 || e.pdCount(t) != 1 {
				t.Fatalf("the twin's issue must be adopted: creates=%d work items=%d", len(e.eng.createCalls), e.pdCount(t))
			}
			// A2: the search reached back to the earliest twin, not just the new row.
			if want := r1.CreatedOn.Add(-time.Minute).UTC().Format(time.RFC3339); e.eng.listCalls[0].Since != want {
				t.Errorf("search since = %s, want %s (the earlier twin's creation minus a minute)", e.eng.listCalls[0].Since, want)
			}
			switch via {
			case "retry":
				got, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-1")
				if err != nil || created || got.WorkItem == nil || got.WorkItem.ID != second.WorkItem.ID {
					t.Fatalf("twin retry: created=%v err=%v resp=%+v", created, err, got)
				}
			case "reconcile":
				if got := e.reconcile(t); got.CreationsRecovered != 1 || got.CreationsAbandoned != 0 || got.Failed != 0 {
					t.Fatalf("reconcile: %+v", got)
				}
			}
			r := e.row(t, pwiCaseID, "pwd-1")
			if r.Status != "COMPLETED" || r.WorkItem == nil || *r.WorkItem != second.WorkItem.ID || r.Error == nil || !strings.HasPrefix(*r.Error, "served by") {
				t.Errorf("twin's row = %+v, want COMPLETED, served by the new key", r)
			}
			if len(e.eng.createCalls) != 1 || e.pdCount(t) != 1 || e.notes(t) != 1 {
				t.Errorf("no second issue: creates=%d work items=%d notes=%d", len(e.eng.createCalls), e.pdCount(t), e.notes(t))
			}
		})
	}
}

// A twin that has its issue recorded (GITHUB_CREATED) but nobody runs: the new key finds the issue
// held by it, finishes the twin's registration and is served by it.
func TestProductWorkItemTwin_StaleGitHubCreatedTwinIsFinishedAndServes(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, true)
	issue := e.eng.list[0].Number
	r1, err := e.repo.BeginCreationRequest(pwdCtx(pwEmail), repository.BeginCreationParams{CaseID: pwiCaseID, Key: "pwd-1", Hash: hashProductRequest(pwdReq(pwiCaseID, "pwd-1", pwdTitle)),
		Kind: domain.ProductWorkItemKindProductDiscussion, Actor: pwEmail, Lease: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.repo.RecordGitHubCreated(pwdCtx(pwEmail), r1.ID, pwEmail, repository.GitHubIssueRef{Owner: "pwi-org", Repository: "pwi-repo", Number: issue, NodeID: e.eng.detail.NodeID}); err != nil {
		t.Fatal(err)
	}
	e.age(t, pwiCaseID, "pwd-1", "3 minutes", "3 minutes")
	resp, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	if err != nil || !created || resp.WorkItem == nil {
		t.Fatalf("new key: created=%v err=%v", created, err)
	}
	if len(e.eng.createCalls) != 1 || e.pdCount(t) != 1 || e.notes(t) != 1 {
		t.Fatalf("one issue, one item, one note: creates=%d work items=%d notes=%d", len(e.eng.createCalls), e.pdCount(t), e.notes(t))
	}
	for _, key := range []string{"pwd-1", "pwd-2"} {
		if r := e.row(t, pwiCaseID, key); r.Status != "COMPLETED" || r.WorkItem == nil || *r.WorkItem != resp.WorkItem.ID {
			t.Errorf("%s: %+v", key, r)
		}
	}
}

// A stale twin whose issue does not exist: the new key files ONE issue, the twin's later retry is
// served by it.
func TestProductWorkItemTwin_StaleTwinWithoutIssueNewKeyCreatesOne(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, false)
	e.age(t, pwiCaseID, "pwd-1", "3 minutes", "3 minutes")
	second, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	if err != nil || !created || second.WorkItem == nil {
		t.Fatalf("new key: created=%v err=%v", created, err)
	}
	if len(e.eng.createCalls) != 2 || e.pdCount(t) != 1 {
		t.Fatalf("the lost create plus one real one: creates=%d work items=%d", len(e.eng.createCalls), e.pdCount(t))
	}
	got, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-1")
	if err != nil || created || got.WorkItem == nil || got.WorkItem.ID != second.WorkItem.ID {
		t.Fatalf("twin retry: created=%v err=%v resp=%+v", created, err, got)
	}
	if len(e.eng.createCalls) != 2 || e.pdCount(t) != 1 || e.notes(t) != 1 {
		t.Errorf("creates=%d work items=%d notes=%d", len(e.eng.createCalls), e.pdCount(t), e.notes(t))
	}
}

// A2: the older key is replayed while a newer twin exists; its issue is found, not duplicated.
func TestProductWorkItemTwin_OlderKeyReplayWithNewerTwinSearchesFromTheOlderRow(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, true)
	e.age(t, pwiCaseID, "pwd-1", "10 minutes", "3 minutes")
	r1 := e.row(t, pwiCaseID, "pwd-1")
	issueUpdated := r1.CreatedOn.Add(30 * time.Second) // the issue was filed just after the older request began
	issues := append([]engineeringentity.IssueDetail(nil), e.eng.list...)
	e.eng.listErr = nil
	// GitHub lists only issues updated since the window's start.
	e.eng.pageFn = func(q engineeringentity.ListIssueDetailsQuery) []engineeringentity.IssueDetail {
		start, err := time.Parse(time.RFC3339, q.Since)
		if q.Page > 1 || err != nil || start.After(issueUpdated) {
			return nil
		}
		return issues
	}
	// The newer twin: stale, left PENDING with a note, no issue of its own.
	ctx := pwdCtx(pwEmail)
	r2, err := e.repo.BeginCreationRequest(ctx, repository.BeginCreationParams{CaseID: pwiCaseID, Key: "pwd-2", Hash: hashProductRequest(pwdReq(pwiCaseID, "pwd-2", pwdTitle)),
		Kind: domain.ProductWorkItemKindProductDiscussion, Actor: pwEmail, Lease: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.repo.RecordOutcome(ctx, r2.ID, pwEmail, "create ended without a clear answer", false); err != nil {
		t.Fatal(err)
	}
	e.age(t, pwiCaseID, "pwd-2", "5 minutes", "3 minutes")

	got, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-1")
	if err != nil || !created || got.WorkItem == nil {
		t.Fatalf("older key replay: created=%v err=%v", created, err)
	}
	if len(e.eng.createCalls) != 1 || e.pdCount(t) != 1 {
		t.Fatalf("the older row's issue must be adopted, not duplicated: creates=%d work items=%d", len(e.eng.createCalls), e.pdCount(t))
	}
	if want := r1.CreatedOn.Add(-time.Minute).UTC().Format(time.RFC3339); e.eng.listCalls[0].Since != want {
		t.Errorf("search since = %s, want the older row's creation minus a minute (%s)", e.eng.listCalls[0].Since, want)
	}
	// The newer twin's retry is served by it.
	again, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	if err != nil || created || again.WorkItem == nil || again.WorkItem.ID != got.WorkItem.ID {
		t.Fatalf("newer twin: created=%v err=%v resp=%+v", created, err, again)
	}
}

// A3: a failing attempt records its outcome on its own key's row.
func TestProductWorkItemTwin_FailedAttemptRecordsItsOutcomeOnItsOwnRow(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, false)
	e.age(t, pwiCaseID, "pwd-1", "3 minutes", "3 minutes")
	e.eng.createErr = errors.New("timeout")
	_, _, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	wantStatus(t, err, 502)
	if r := e.row(t, pwiCaseID, "pwd-2"); r.Status != "PENDING" || r.Error == nil {
		t.Errorf("pwd-2's row = %+v, want PENDING with the ambiguity note (not a NULL error)", r)
	}
	// And a definite refusal is FAILED.
	e.eng.createErr = &engineeringentity.Error{StatusCode: 422, GitHubStatus: 422}
	_, _, err = e.create(t, pwEmail, pwiCaseID, "pwd-3")
	if err == nil {
		t.Fatal("refusal answered")
	}
	if r := e.row(t, pwiCaseID, "pwd-3"); r.Error == nil {
		t.Errorf("pwd-3's row = %+v, want its outcome recorded", r)
	}
}

// A4: a user retry and the reconcile both take a GITHUB_CREATED row that nobody runs; exactly one
// runs the tail (work note, registration, SLA clock). Real concurrency, many iterations.
func TestProductWorkItemTwin_GitHubCreatedRowIsFinishedByExactlyOneRunner(t *testing.T) {
	e := newPWDEnv(t)
	ctx := pwdCtx(pwEmail)
	for i := 0; i < 24; i++ {
		key := fmt.Sprintf("pwd-race-%d", i)
		req := pwdReq(pwiCaseID, key, pwdTitle)
		e.arm()
		issue := e.next
		cr, err := e.repo.BeginCreationRequest(ctx, repository.BeginCreationParams{CaseID: pwiCaseID, Key: key, Hash: hashProductRequest(req),
			Kind: domain.ProductWorkItemKindProductDiscussion, Actor: pwEmail, Lease: time.Minute, Snapshot: creationSnapshotOf(domain.ProductWorkItemKindProductDiscussion, pwdTitle)})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.repo.RecordGitHubCreated(ctx, cr.ID, pwEmail, repository.GitHubIssueRef{Owner: "pwi-org", Repository: "pwi-repo", Number: issue, NodeID: e.eng.detail.NodeID}); err != nil {
			t.Fatal(err)
		}
		e.age(t, pwiCaseID, key, "12 minutes", "11 minutes")
		stale := repository.CreationRequest{ID: cr.ID, CaseID: pwiCaseID, IdempotencyKey: key, RequestHash: cr.RequestHash, Kind: cr.Kind, CreatedBy: pwEmail}

		notesBefore := pwiCount(t, e.pool, `SELECT count(*) FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE' AND content LIKE $2`, pwiCaseID, "Product discussion opened%")
		clocksBefore, itemsBefore := e.sla.count(), e.pdCount(t)

		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make(chan error, 8)
		for g := 0; g < 4; g++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				if _, _, err := e.svc.CreateProductWorkItem(pwdCtx(pwEmail), req); err != nil {
					var ce *apierror.ConflictError
					if !errors.As(err, &ce) || ce.Code != apierror.CodeRequestInProgress {
						errs <- fmt.Errorf("user retry: %w", err)
					}
				}
			}()
			go func() {
				defer wg.Done()
				<-start
				if _, err := AsProductCreationRecovery(e.svc).RecoverCreation(pwdServiceCtx(), stale); err != nil {
					errs <- fmt.Errorf("reconcile: %w", err)
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("iteration %d: %v", i, err)
		}
		if n := pwiCount(t, e.pool, `SELECT count(*) FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE' AND content LIKE $2`, pwiCaseID, "Product discussion opened%") - notesBefore; n != 1 {
			t.Fatalf("iteration %d: %d work notes written, want exactly 1", i, n)
		}
		if n := e.pdCount(t) - itemsBefore; n != 1 {
			t.Fatalf("iteration %d: %d work items registered, want exactly 1", i, n)
		}
		if n := e.sla.count() - clocksBefore; n != 1 {
			t.Fatalf("iteration %d: %d clock registrations, want exactly 1", i, n)
		}
		if r := e.row(t, pwiCaseID, key); r.Status != "COMPLETED" {
			t.Fatalf("iteration %d: row = %+v", i, r)
		}
	}
}

// A failed tail frees the row at once: the retry the caller is told to make is not refused.
func TestProductWorkItemTwin_FailedTailFreesTheLeaseForTheRetry(t *testing.T) {
	e := newPWDEnv(t)
	e.eng.createErr = nil
	// The work note fails once: the caller is told to retry.
	if _, err := e.pool.Exec(context.Background(), `UPDATE work_item SET type = type WHERE id = $1`, pwiCaseID); err != nil {
		t.Fatal(err)
	}
	ctx := pwdCtx(pwEmail)
	req := pwdReq(pwiCaseID, "pwd-1", pwdTitle)
	cr, err := e.repo.BeginCreationRequest(ctx, repository.BeginCreationParams{CaseID: pwiCaseID, Key: "pwd-1", Hash: hashProductRequest(req),
		Kind: domain.ProductWorkItemKindProductDiscussion, Actor: pwEmail, Lease: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.repo.RecordGitHubCreated(ctx, cr.ID, pwEmail, repository.GitHubIssueRef{Owner: "pwi-org", Repository: "pwi-repo", Number: e.next, NodeID: e.eng.detail.NodeID}); err != nil {
		t.Fatal(err)
	}
	// Fresh GITHUB_CREATED, no note: a runner holds it.
	_, _, err = e.svc.CreateProductWorkItem(ctx, req)
	wantInProgress(t, err)
	// A runner that failed writes a note: the next retry takes it.
	if err := e.repo.RecordOutcome(ctx, cr.ID, pwEmail, "registration stopped at work note", false); err != nil {
		t.Fatal(err)
	}
	if r := e.row(t, pwiCaseID, "pwd-1"); r.Status != "GITHUB_CREATED" || r.Error == nil {
		t.Fatalf("row = %+v, want GITHUB_CREATED with the note", r)
	}
	if _, created, err := e.svc.CreateProductWorkItem(ctx, req); err != nil || !created {
		t.Fatalf("retry: created=%v err=%v", created, err)
	}
	if len(e.eng.createCalls) != 0 {
		t.Errorf("the retry must not file an issue")
	}
}

func TestProductWorkItemRecovery_FinishesAnOrphanWhoseIssueExists(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, true)
	// Younger than 10 minutes: left alone.
	if got := e.reconcile(t); got.CreationsRecovered+got.CreationsAbandoned+got.Failed != 0 {
		t.Fatalf("a fresh request was touched: %+v", got)
	}
	e.age(t, pwiCaseID, "pwd-1", "30 minutes", "30 minutes")
	if got := e.reconcile(t); got.CreationsRecovered != 1 || got.CreationsAbandoned != 0 || got.Failed != 0 {
		t.Fatalf("recovery: %+v", got)
	}
	if len(e.eng.createCalls) != 1 || e.pdCount(t) != 1 {
		t.Errorf("recovery must not create: creates=%d work items=%d", len(e.eng.createCalls), e.pdCount(t))
	}
	if r := e.row(t, pwiCaseID, "pwd-1"); r.Status != "COMPLETED" {
		t.Errorf("row = %+v", r)
	}
	if n := pwiCount(t, e.pool, `SELECT count(*) FROM github_issue_link gl JOIN work_item w ON w.id = gl.work_item_id WHERE w.account_id = $1::uuid`, pwiAccountID); n != 1 {
		t.Errorf("links = %d", n)
	}
	if n := pwiCount(t, e.pool, `SELECT count(*) FROM work_item_link WHERE to_id = $1::uuid AND kind = 'AFFECTS' AND source = 'CREATION'`, pwiCaseID); n != 1 {
		t.Errorf("case links = %d", n)
	}
	// Idempotent: the next run has nothing to do, and the key's replay answers.
	if got := e.reconcile(t); got.CreationsRecovered+got.CreationsAbandoned+got.Failed != 0 {
		t.Errorf("second run: %+v", got)
	}
	if _, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-1"); err != nil || created {
		t.Errorf("replay: created=%v err=%v", created, err)
	}
}

// A8: the recovery runs through the real case service, tag rule and SLA engine, under the
// reconcile's service identity, and writes for the right case as the requester.
func TestProductWorkItemRecovery_WritesThroughTheRealCaseWiringAsTheRequester(t *testing.T) {
	for _, kind := range []string{"Type/Discussion", "Type/Patch"} {
		t.Run(kind, func(t *testing.T) {
			e := newPWDEnv(t)
			req := pwdReq(pwiCaseID, "pwd-1", pwdTitle)
			req.IssueTypeLabel = kind
			e.loseReq(t, pwdOther, req, true)
			// A recovered request has no text of its own: the type, priority and public URL come from the issue.
			e.eng.detail.Labels = []string{"Origin/CS", kind, "Priority/High(P1)"}
			e.age(t, pwiCaseID, "pwd-1", "30 minutes", "30 minutes")
			// The case tag rule and the clocks must be written by this one recovery.
			if got := e.reconcile(t); got.CreationsRecovered != 1 || got.Failed != 0 {
				t.Fatalf("recovery: %+v", got)
			}
			url := e.eng.detail.HTMLURL // what the recovery's read of the issue answers
			wantNote := "Product discussion opened%"
			if kind == "Type/Patch" {
				wantNote = "GitHub issue filed: " + url // no product discussion exists for a patch
			}
			if n := pwiCount(t, e.pool, `SELECT count(*) FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE' AND content LIKE $2 AND created_by = $3`, pwiCaseID, wantNote, pwdOther); n != 1 {
				t.Errorf("work notes by the requester = %d, want 1", n)
			}
			if n := pwiCount(t, e.pool, `SELECT count(*) FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE'`, pwdCase2ID); n != 0 {
				t.Errorf("the other case got %d notes", n)
			}
			tag := func(name string) int {
				return pwiCount(t, e.pool, `SELECT count(*) FROM work_item_tag wit JOIN tag ON tag.id = wit.tag_id WHERE wit.work_item_id = $1::uuid AND lower(tag.name) = $2`, pwiCaseID, name)
			}
			if kind == "Type/Patch" {
				if tag("patch") != 1 || e.pdCount(t) != 0 || e.sla.count() != 0 {
					t.Errorf("patch: patch tag=%d work items=%d clocks=%d, want 1, 0, 0", tag("patch"), e.pdCount(t), e.sla.count())
				}
				return
			}
			if tag("s_dip") != 1 {
				t.Errorf("s_dip tags = %d, want 1", tag("s_dip"))
			}
			if e.pdCount(t) != 1 || e.sla.count() != 1 {
				t.Fatalf("work items=%d clock registrations=%d, want 1 each", e.pdCount(t), e.sla.count())
			}
			wi := e.sla.registered[0]
			if n := pwiCount(t, e.pool, `SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS'`, wi, pwiCaseID); n != 1 {
				t.Errorf("the clocks were registered for work item %s, which is not linked to the case (%d links)", wi, n)
			}
			if n := pwiCount(t, e.pool, `SELECT count(*) FROM sla WHERE work_item_id = $1::uuid`, wi); n < 1 {
				t.Errorf("no SLA rows for the work item (registration errors: %v)", e.sla.errs)
			}
			if n := pwiCount(t, e.pool, `SELECT count(*) FROM product_discussion WHERE id = $1::uuid AND opened_by_email = $2`, wi, pwdOther); n != 1 {
				t.Errorf("the discussion's opener is not the requester")
			}
		})
	}
}

func TestProductWorkItemRecovery_AbandonsOnlyAfterACompleteSearch(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, false)
	e.age(t, pwiCaseID, "pwd-1", "30 minutes", "30 minutes")
	// The search stops at its page limit with full pages: not finding the issue proves nothing.
	e.eng.pageFn = func(q engineeringentity.ListIssueDetailsQuery) []engineeringentity.IssueDetail {
		var out []engineeringentity.IssueDetail
		for i := 0; i < adoptionPageSize; i++ {
			body := "unrelated"
			out = append(out, engineeringentity.IssueDetail{Number: 10000 + q.Page*1000 + i, Title: "other", Body: &body})
		}
		return out
	}
	if got := e.reconcile(t); got.CreationsAbandoned != 0 || got.CreationsRecovered != 0 || got.Failed != 1 {
		t.Fatalf("truncated search: %+v, want the request kept and counted in failed", got)
	}
	r := e.row(t, pwiCaseID, "pwd-1")
	if r.Status != "PENDING" || r.Error == nil || len(r.Response) == 0 {
		t.Fatalf("row after a truncated search = %+v, want PENDING with a note and its snapshot", r)
	}
	// A complete search that finds nothing abandons it.
	e.age(t, pwiCaseID, "pwd-1", "30 minutes", "30 minutes")
	e.eng.pageFn = func(engineeringentity.ListIssueDetailsQuery) []engineeringentity.IssueDetail { return nil }
	if got := e.reconcile(t); got.CreationsAbandoned != 1 || got.Failed != 0 {
		t.Fatalf("complete search: %+v", got)
	}
	if r := e.row(t, pwiCaseID, "pwd-1"); r.Status != "FAILED" || len(r.Response) != 0 {
		t.Errorf("abandoned row = %+v", r)
	}
}

// In the user's flow a truncated search still creates (as before); it can duplicate an issue that
// lies beyond the page limit.
func TestProductWorkItemTwin_TruncatedSearchInTheUsersFlowStillCreates(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, false)
	e.age(t, pwiCaseID, "pwd-1", "3 minutes", "3 minutes")
	e.eng.pageFn = func(q engineeringentity.ListIssueDetailsQuery) []engineeringentity.IssueDetail {
		var out []engineeringentity.IssueDetail
		for i := 0; i < adoptionPageSize; i++ {
			body := "unrelated"
			out = append(out, engineeringentity.IssueDetail{Number: 10000 + q.Page*1000 + i, Title: "other", Body: &body})
		}
		return out
	}
	resp, created, err := e.create(t, pwEmail, pwiCaseID, "pwd-2")
	if err != nil || !created || resp.WorkItem == nil || len(e.eng.createCalls) != 2 {
		t.Fatalf("created=%v err=%v creates=%d", created, err, len(e.eng.createCalls))
	}
}

func TestProductWorkItemRecovery_DefiniteErrorAbandonsTransientKeeps(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, true)
	e.age(t, pwiCaseID, "pwd-1", "30 minutes", "30 minutes")
	// Transient: GitHub fails; the request stays for the next run.
	e.eng.listErr = &engineeringentity.Error{StatusCode: 500}
	if got := e.reconcile(t); got.Failed != 1 || got.CreationsAbandoned != 0 {
		t.Fatalf("transient: %+v", got)
	}
	if r := e.row(t, pwiCaseID, "pwd-1"); r.Status != "PENDING" || len(r.Response) == 0 {
		t.Fatalf("transient: row = %+v", r)
	}
	// Definite: the repository is no longer mapped. Abandoned at once, with the reason.
	e.eng.listErr = nil
	e.age(t, pwiCaseID, "pwd-1", "30 minutes", "30 minutes")
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM product_repo_mapping WHERE product_name = 'PWI Test Product'`); err != nil {
		t.Fatal(err)
	}
	if got := e.reconcile(t); got.CreationsAbandoned != 1 || got.Failed != 0 {
		t.Fatalf("definite: %+v", got)
	}
	r := e.row(t, pwiCaseID, "pwd-1")
	if r.Status != "FAILED" || r.Error == nil || !strings.Contains(*r.Error, "abandoned by the reconcile") || len(r.Response) != 0 {
		t.Errorf("abandoned row = %+v", r)
	}
	if got := e.reconcile(t); got.CreationsAbandoned+got.Failed+got.CreationsRecovered != 0 {
		t.Errorf("the abandoned request was looked at again: %+v", got)
	}
}

func TestProductWorkItemRecovery_LeavesRequestsOutsideTheWindow(t *testing.T) {
	e := newPWDEnv(t)
	e.lose(t, pwEmail, pwiCaseID, "pwd-1", pwdTitle, true)
	list := func() int {
		got, err := e.repo.ListStaleCreations(context.Background(), "", productRecoverAfter, productRecoverWithin, 20)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	e.age(t, pwiCaseID, "pwd-1", "25 hours", "25 hours")
	if list() != 0 {
		t.Fatal("a request older than 24 hours was listed")
	}
	e.age(t, pwiCaseID, "pwd-1", "23 hours", "23 hours")
	if list() != 1 {
		t.Fatal("a request of 23 hours was not listed")
	}
	e.age(t, pwiCaseID, "pwd-1", "23 hours", "5 minutes")
	if list() != 0 {
		t.Fatal("a request touched 5 minutes ago was listed")
	}
}

// The row of an unfinished creation request keeps the kind and the title and nothing of the
// issue's text, in every state.
func TestProductWorkItemCreationSnapshot_HoldsNoIssueTextAtAnyState(t *testing.T) {
	const secret1 = "SECRET-DESCRIPTION-ONE"
	e := newPWDEnv(t)
	row := func(key string) (whole string, response map[string]any, status string) {
		t.Helper()
		var raw []byte
		if err := e.pool.QueryRow(context.Background(), `SELECT row_to_json(r)::text, r.status, r.response FROM work_item_creation_request r
			WHERE case_id = $1::uuid AND idempotency_key = $2`, pwiCaseID, key).Scan(&whole, &status, &raw); err != nil {
			t.Fatal(err)
		}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &response)
		}
		return
	}
	noText := func(when, key string) {
		t.Helper()
		whole, _, _ := row(key)
		for _, text := range []string{secret1, "It fails.", "ReproducingSteps"} {
			if strings.Contains(whole, text) {
				t.Errorf("%s: the creation request row holds issue text %q: %s", when, text, whole)
			}
		}
	}
	lostReq := pwdReq(pwiCaseID, "pwd-1", pwdTitle)
	lostReq.Description, lostReq.ReproducingSteps = secret1, secret1

	// PENDING: the create ended without an answer.
	e.eng.createErr = errors.New("timeout")
	if _, _, err := e.svc.CreateProductWorkItem(pwdCtx(pwEmail), lostReq); err == nil {
		t.Fatal("the lost create answered")
	}
	whole, response, status := row("pwd-1")
	if status != "PENDING" || len(response) != 2 || response["kind"] != "PRODUCT_DISCUSSION" || response["title"] != pwdTitle {
		t.Fatalf("PENDING snapshot = %v (%s), want only kind and title", response, whole)
	}
	noText("pending", "pwd-1")

	// COMPLETED replaces it with the answer.
	e.age(t, pwiCaseID, "pwd-1", "3 minutes", "3 minutes")
	e.arm()
	if _, created, err := e.svc.CreateProductWorkItem(pwdCtx(pwEmail), lostReq); err != nil || !created {
		t.Fatalf("retry: created=%v err=%v", created, err)
	}
	noText("completed", "pwd-1")
	if _, resp, st := row("pwd-1"); st != "COMPLETED" || resp["message"] == nil {
		t.Errorf("status %s response %v, want COMPLETED with the answer", st, resp)
	}

	// FAILED after the reconcile abandons an orphan: no snapshot is kept.
	e.arm()
	orphan := pwdReq(pwiCaseID, "pwd-3", "Another title")
	orphan.Description = secret1
	e.eng.createErr = errors.New("timeout")
	if _, _, err := e.svc.CreateProductWorkItem(pwdCtx(pwEmail), orphan); err == nil {
		t.Fatal("the lost create answered")
	}
	e.age(t, pwiCaseID, "pwd-3", "30 minutes", "30 minutes")
	e.eng.pageFn = func(engineeringentity.ListIssueDetailsQuery) []engineeringentity.IssueDetail { return nil }
	if got := e.reconcile(t); got.CreationsAbandoned != 1 {
		t.Fatalf("abandon: %+v", got)
	}
	if whole, response, status := row("pwd-3"); status != "FAILED" || response != nil {
		t.Errorf("abandoned row: status %s response %v (%s), want FAILED and no snapshot", status, response, whole)
	}
	noText("abandoned", "pwd-3")
}

func TestDefiniteRecoveryError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&apierror.NotFoundError{Msg: "case not found"}, true},
		{&apierror.ValidationError{Msg: msgProductRepoNotMapped}, true},
		{&apierror.ConflictError{Msg: "This GitHub issue is already linked to another work item."}, true},
		{&apierror.ConflictError{Msg: "busy", Code: apierror.CodeRequestInProgress}, false},
		{errNoStoredTitle, true},
		{errAdoptionTruncated, false},
		{&engineeringentity.Error{StatusCode: 500}, false},
		{&apierror.ServiceUnavailableError{Msg: msgProductNotRecorded}, false},
		{errors.New("connection reset"), false},
		{context.DeadlineExceeded, false},
	} {
		if got := definiteRecoveryError(tc.err); got != tc.want {
			t.Errorf("definiteRecoveryError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
