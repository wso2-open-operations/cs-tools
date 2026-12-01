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
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// One product discussion linked to many cases, against PostgreSQL: the link and unlink
// effects, the refusals, the s_dip rule, concurrent links, the reads, the
// dashboard and the backfill. Skipped without ENTITY_TEST_DATABASE_URL.
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/service/ -run MultiCase

const (
	mcCaseB     = "77000000-0000-4000-8000-0000000000f2"
	mcCaseC     = "77000000-0000-4000-8000-0000000000f3"
	mcIssueBase = "77000000-0000-4000-8000-0000000000d"
	mcProduct   = "MC Product"
	mcNumberA   = "PWI-CASE-1" // the number of the fixture case
)

type mcEnv struct {
	t     *testing.T
	pool  *pgxpool.Pool
	ctx   context.Context
	svc   ProductDiscussionService
	repo  repository.ProductDiscussionRepository
	cases CaseService
	rule  ProductDiscussionCaseTagRule
	next  int
}

func newMCEnv(t *testing.T) *mcEnv {
	pool := pwiPool(t)
	pwiSeed(t, pool)
	// As the router stamps an internal caller: the user's email, an unrestricted scope.
	e := &mcEnv{t: t, pool: pool, ctx: repository.WithSystemIdentity(pwCtx())}
	for id, num := range map[string]string{mcCaseB: "MC-CASE-B", mcCaseC: "MC-CASE-C"} {
		e.exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, account_id, project_id)
			VALUES ($1::uuid, NOW(), NOW(), 'test', 'test', $2, $2, 'mc case', 'CASE', $3, $4)`, id, num, pwiAccountID, pwiProjectID)
		e.exec(`INSERT INTO "case" (id, autoclose_enabled, state) VALUES ($1::uuid, false, 'OPEN')`, id)
	}
	e.cases = NewCaseService(repository.NewCaseRepository(repository.NewScoped(pool)), repository.NewUserRepository(pool), nil, internalAccess{}, repository.NewProjectContactRepository(pool))
	e.rule = NewProductDiscussionCaseTagRule(repository.NewProductDiscussionCaseTagRepository(repository.NewScoped(pool)), e.cases)
	e.repo = repository.NewProductDiscussionRepository(repository.NewScoped(pool))
	e.svc = WithProductDiscussionLinkEffects(WithProductDiscussionCaseTagRule(NewProductDiscussionService(&fakePWEng{}, e.repo, internalAccess{}), e.rule),
		e.cases, repository.NewGitHubCommandRepository(repository.NewScoped(pool)))
	return e
}

func (e *mcEnv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("exec (%.70s): %v", sql, err)
	}
}

func (e *mcEnv) count(sql string, args ...any) int {
	e.t.Helper()
	return pwiCount(e.t, e.pool, sql, args...)
}

// issue inserts a product discussion with a GitHub link (no work item link) and returns
// its id. board "" = not on a board.
func (e *mcEnv) issue(board, state string) string {
	e.t.Helper()
	e.next++
	id := fmt.Sprintf("%s%d", mcIssueBase, e.next)
	e.exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type, account_id, project_id)
		VALUES ($1::uuid, NOW(), NOW(), 'test', 'test', $2, 'mc issue', 'PRODUCT_DISCUSSION', $3, $4)`, id, fmt.Sprintf("MC-PD-%d", e.next), pwiAccountID, pwiProjectID)
	e.exec(`INSERT INTO product_discussion (id) VALUES ($1::uuid)`, id)
	var b any
	if board != "" {
		b = board
	}
	e.exec(`INSERT INTO github_issue_link (work_item_id, owner, repository, issue_number, html_url, github_state, board_status)
		VALUES ($1::uuid, 'mc-org', 'mc-repo', $2, $3, $4, $5)`, id, 8000+e.next, fmt.Sprintf("https://github.com/mc-org/mc-repo/issues/%d", 8000+e.next), state, b)
	return id
}

func (e *mcEnv) number(issueID string) string {
	var n string
	if err := e.pool.QueryRow(context.Background(), `SELECT number FROM work_item WHERE id = $1::uuid`, issueID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// rawLink inserts a work item link with a fixed creation time.
func (e *mcEnv) rawLink(issueID, caseID, source string, active bool, createdOn time.Time) {
	e.t.Helper()
	e.exec(`INSERT INTO work_item_link (from_id, to_id, kind, source, is_active, created_on, created_by, updated_by)
		VALUES ($1::uuid, $2::uuid, 'AFFECTS', $3, $4, $5, 'test', 'test')`, issueID, caseID, source, active, createdOn)
}

func (e *mcEnv) link(caseID, issueID string) (domain.ProductDiscussionSummary, bool, error) {
	return e.svc.Link(e.ctx, domain.LinkProductDiscussionRequest{CaseID: caseID, WorkItemID: issueID})
}

func (e *mcEnv) activeLinks(issueID string) int {
	return e.count(`SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND kind = 'AFFECTS' AND is_active`, issueID)
}

func (e *mcEnv) pairLinks(issueID, caseID string) int {
	return e.count(`SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS'`, issueID, caseID)
}

// notes counts the case's work notes that start with prefix (never all notes: the
// s_dip rule writes its own).
func (e *mcEnv) notes(caseID, prefix string) int {
	return e.count(`SELECT count(*) FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE' AND left(content, $3) = $2`, caseID, prefix, len(prefix))
}

func (e *mcEnv) addComments(issueID string) int {
	return e.count(`SELECT count(*) FROM github_command WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT'`, issueID)
}

func (e *mcEnv) sdip(caseID string) int {
	return e.count(`SELECT count(*) FROM work_item_tag wit JOIN tag ON tag.id = wit.tag_id WHERE wit.work_item_id = $1::uuid AND lower(tag.name) = 's_dip'`, caseID)
}

func mcWantConflict(t *testing.T, name string, err error, code string) {
	t.Helper()
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != code {
		t.Errorf("%s: err = %v, want a 409 %s", name, err, code)
	}
}

const mcSearchableIssues = `SELECT count(*) FROM work_item wi JOIN product_discussion pd ON pd.id = wi.id JOIN github_issue_link g ON g.work_item_id = wi.id WHERE wi.type = 'PRODUCT_DISCUSSION'`

const mcLinkedNote = "Linked to product discussion "

// A second case links an issue raised from another case; a repeat is a no-op.
func TestMultiCaseIntegration_SecondCaseLinksAndRelinks(t *testing.T) {
	e := newMCEnv(t)
	issue := e.issue("", "OPEN")
	e.rawLink(issue, pwiCaseID, "CREATION", true, time.Now().Add(-time.Hour))
	pd := e.number(issue)

	sum, created, err := e.link(mcCaseB, issue)
	if err != nil || !created {
		t.Fatalf("link: created=%v err=%v", created, err)
	}
	if e.activeLinks(issue) != 2 || len(sum.LinkedCases) != 2 {
		t.Errorf("active links = %d, linkedCases = %+v", e.activeLinks(issue), sum.LinkedCases)
	}
	check := func(stage string) {
		t.Helper()
		if n := e.notes(mcCaseB, mcLinkedNote); n != 1 {
			t.Errorf("%s: case B link notes = %d, want 1", stage, n)
		}
		var content string
		if err := e.pool.QueryRow(context.Background(), `SELECT content FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE' AND left(content, $2) = $3`, mcCaseB, len(mcLinkedNote), mcLinkedNote).Scan(&content); err != nil {
			t.Fatal(err)
		}
		if want := mcLinkedNote + pd + " by "; !strings.HasPrefix(content, want) || strings.Contains(content, "mc-org") {
			t.Errorf("%s: note = %q", stage, content)
		}
		if n := e.notes(pwiCaseID, mcLinkedNote); n != 0 {
			t.Errorf("%s: the originating case got %d link notes", stage, n)
		}
		if n := e.addComments(issue); n != 1 {
			t.Fatalf("%s: ADD_COMMENT commands = %d, want 1", stage, n)
		}
		var body, key string
		if err := e.pool.QueryRow(context.Background(), `SELECT payload->>'body', idempotency_key FROM github_command WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT'`, issue).Scan(&body, &key); err != nil {
			t.Fatal(err)
		}
		var linkID string
		if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND is_active`, issue, mcCaseB).Scan(&linkID); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(body, "Also affects WSO2 case MC-CASE-B (linked by ") || !strings.HasSuffix(body, ").") {
			t.Errorf("%s: command body = %q", stage, body)
		}
		if key != "case-link:"+linkID {
			t.Errorf("%s: idempotency key = %q, want case-link:%s", stage, key, linkID)
		}
		if n := e.count(`SELECT count(*) FROM comment WHERE work_item_id = $1::uuid`, issue); n != 0 {
			t.Errorf("%s: comment rows on the issue = %d, want none (the note is only a command)", stage, n)
		}
		if n := e.count(`SELECT count(*) FROM github_command WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT' AND payload->>'text' = $2`, issue, body); n != 1 {
			t.Errorf("%s: commands whose text is the note = %d, want 1", stage, n)
		}
	}
	check("after the link")

	_, created, err = e.link(mcCaseB, issue)
	if err != nil || created {
		t.Fatalf("re-link: created=%v err=%v", created, err)
	}
	check("after the re-link")
	if e.activeLinks(issue) != 2 || e.pairLinks(issue, mcCaseB) != 1 {
		t.Errorf("a re-link changed the links: active %d, pair rows %d", e.activeLinks(issue), e.pairLinks(issue, mcCaseB))
	}
}

func TestMultiCaseIntegration_Refusals(t *testing.T) {
	e := newMCEnv(t)
	type refusal struct {
		name  string
		setup func(issue string)
		check func(t *testing.T, err error)
	}
	conflict := func(code string) func(*testing.T, error) {
		return func(t *testing.T, err error) { mcWantConflict(t, "", err, code) }
	}
	for _, r := range []refusal{
		{"closed case", func(string) { e.exec(`UPDATE "case" SET state = 'CLOSED' WHERE id = $1::uuid`, mcCaseB) }, conflict(apierror.CodeCaseClosed)},
		{"resolved on the board", func(i string) {
			e.exec(`UPDATE github_issue_link SET board_status = 'RESOLVED' WHERE work_item_id = $1::uuid`, i)
		}, conflict(apierror.CodeIssueResolved)},
		{"closed on GitHub", func(i string) {
			e.exec(`UPDATE github_issue_link SET github_state = 'CLOSED' WHERE work_item_id = $1::uuid`, i)
		}, conflict(apierror.CodeIssueResolved)},
		{"patch", func(i string) {
			e.exec(`UPDATE github_issue_link SET labels = '["Type/Patch"]'::jsonb WHERE work_item_id = $1::uuid`, i)
		}, func(t *testing.T, err error) {
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("patch: err = %v, want a 422", err)
			}
		}},
		{"inactive GitHub link", func(i string) {
			e.exec(`UPDATE github_issue_link SET link_state = 'DELETED' WHERE work_item_id = $1::uuid`, i)
		}, conflict(apierror.CodeLinkInactive)},
		{"creation in flight", func(string) {
			e.exec(`INSERT INTO work_item_creation_request (idempotency_key, case_id, request_hash, kind, status, github_owner, github_repository, github_issue_number, created_by, updated_by)
				VALUES ('mc-flight', $1::uuid, 'h', 'PRODUCT_DISCUSSION', 'GITHUB_CREATED', 'MC-ORG', 'mc-REPO', $2, 'test', 'test')`, pwiCaseID, 8000+e.next)
		}, conflict(apierror.CodeRequestInProgress)},
	} {
		t.Run(r.name, func(t *testing.T) {
			e.exec(`UPDATE "case" SET state = 'OPEN' WHERE id = $1::uuid`, mcCaseB)
			issue := e.issue("", "OPEN")
			e.rawLink(issue, pwiCaseID, "CREATION", true, time.Now())
			r.setup(issue)
			_, created, err := e.link(mcCaseB, issue)
			if err == nil || created {
				t.Fatalf("created=%v err=%v, want a refusal", created, err)
			}
			r.check(t, err)
			if e.pairLinks(issue, mcCaseB) != 0 || e.notes(mcCaseB, mcLinkedNote) != 0 || e.addComments(issue) != 0 {
				t.Errorf("a refusal wrote: link rows %d, notes %d, commands %d", e.pairLinks(issue, mcCaseB), e.notes(mcCaseB, mcLinkedNote), e.addComments(issue))
			}
			e.exec(`DELETE FROM work_item_creation_request WHERE idempotency_key = 'mc-flight'`)
		})
	}

	t.Run("a reopened issue is linkable", func(t *testing.T) {
		e.exec(`UPDATE "case" SET state = 'OPEN' WHERE id = $1::uuid`, mcCaseB)
		issue := e.issue("RESOLVED", "OPEN")
		e.rawLink(issue, pwiCaseID, "CREATION", true, time.Now())
		// Refused while resolved; a GitHub reopen newer than any board event reopens it.
		if _, _, err := e.link(mcCaseB, issue); err == nil {
			t.Fatal("a resolved issue was linked")
		}
		e.exec(`INSERT INTO work_item_status_event (work_item_id, to_status, waits_on, occurred_on, source, dedupe_key, raw_status)
			VALUES ($1::uuid, 'REOPENED', 'PRODUCT_TEAM', NOW(), 'WEBHOOK', 'mc-reopen', NULL)`, issue)
		if _, created, err := e.link(mcCaseB, issue); err != nil || !created {
			t.Fatalf("reopened issue: created=%v err=%v", created, err)
		}
	})
}

func TestMultiCaseIntegration_Unlink(t *testing.T) {
	e := newMCEnv(t)
	issue := e.issue("", "OPEN")
	e.rawLink(issue, pwiCaseID, "CREATION", true, time.Now().Add(-time.Hour))
	if _, created, err := e.link(mcCaseB, issue); err != nil || !created {
		t.Fatalf("link B: created=%v err=%v", created, err)
	}
	commands := e.addComments(issue)

	// The originating case's link stays.
	err := e.svc.Unlink(e.ctx, pwiCaseID, issue)
	mcWantConflict(t, "originating", err, apierror.CodeOriginatingLink)
	if e.count(`SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND is_active`, issue, pwiCaseID) != 1 {
		t.Error("the originating link was deactivated")
	}
	if e.notes(pwiCaseID, "Unlinked from product discussion") != 0 {
		t.Error("a refused unlink wrote a note")
	}

	if err := e.svc.Unlink(e.ctx, mcCaseB, issue); err != nil {
		t.Fatalf("unlink B: %v", err)
	}
	if e.count(`SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND is_active`, issue, mcCaseB) != 0 || e.activeLinks(issue) != 1 {
		t.Errorf("after the unlink: active links = %d", e.activeLinks(issue))
	}
	if n := e.notes(mcCaseB, "Unlinked from product discussion "); n != 1 {
		t.Errorf("unlink notes on B = %d, want 1", n)
	}
	if e.addComments(issue) != commands || e.count(`SELECT count(*) FROM github_command WHERE work_item_id = $1::uuid`, issue) != commands {
		t.Error("an unlink queued a GitHub command")
	}
	var nfe *apierror.NotFoundError
	if err := e.svc.Unlink(e.ctx, mcCaseB, issue); !errors.As(err, &nfe) {
		t.Errorf("unlinking again: %v", err)
	}
	// Linking B again after the unlink is a new link: a new note and comment.
	if _, created, err := e.link(mcCaseB, issue); err != nil || !created {
		t.Fatalf("re-link after unlink: created=%v err=%v", created, err)
	}
	if e.notes(mcCaseB, mcLinkedNote) != 2 || e.addComments(issue) != commands+1 {
		t.Errorf("a new link after an unlink: notes %d, commands %d", e.notes(mcCaseB, mcLinkedNote), e.addComments(issue))
	}
}

func TestMultiCaseIntegration_SDIPFollowsTheLinks(t *testing.T) {
	e := newMCEnv(t)
	sys := repository.WithSystemIdentity(e.ctx)
	issue := e.issue("", "OPEN")
	e.rawLink(issue, pwiCaseID, "CREATION", true, time.Now().Add(-time.Hour))
	if err := e.rule.ApplyCaseTagRuleForCase(sys, pwiCaseID); err != nil {
		t.Fatal(err)
	}
	if e.sdip(pwiCaseID) != 1 || e.sdip(mcCaseB) != 0 {
		t.Fatalf("before: s_dip on A = %d, on B = %d", e.sdip(pwiCaseID), e.sdip(mcCaseB))
	}
	if _, _, err := e.link(mcCaseB, issue); err != nil {
		t.Fatal(err)
	}
	if e.sdip(mcCaseB) != 1 {
		t.Errorf("linking an open issue left s_dip on B = %d, want 1", e.sdip(mcCaseB))
	}
	if n := e.count(`SELECT count(*) FROM work_item_tag WHERE work_item_id = $1::uuid AND created_by = $2`, mcCaseB, productDiscussionTagActor); n != 1 {
		t.Errorf("s_dip on B was added by someone else (system-added tags = %d)", n)
	}
	if err := e.svc.Unlink(e.ctx, mcCaseB, issue); err != nil {
		t.Fatal(err)
	}
	if e.sdip(mcCaseB) != 0 {
		t.Errorf("after the unlink s_dip on B = %d, want 0", e.sdip(mcCaseB))
	}
	if e.sdip(pwiCaseID) != 1 {
		t.Errorf("A lost its own s_dip: %d", e.sdip(pwiCaseID))
	}
}

func TestMultiCaseIntegration_ConcurrentLinks(t *testing.T) {
	e := newMCEnv(t)
	issue := e.issue("", "OPEN")
	const n = 10

	var wg sync.WaitGroup
	results := make([]bool, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, results[i], errs[i] = e.repo.LinkExisting(context.Background(), issue, mcCaseB, "racer")
		}()
	}
	close(start)
	wg.Wait()
	created := 0
	for i := range results {
		if errs[i] != nil {
			t.Errorf("LinkExisting %d: %v", i, errs[i])
		}
		if results[i] {
			created++
		}
	}
	if created != 1 || e.pairLinks(issue, mcCaseB) != 1 || e.activeLinks(issue) != 1 {
		t.Errorf("created %d times, pair rows %d, active %d; want 1, 1, 1", created, e.pairLinks(issue, mcCaseB), e.activeLinks(issue))
	}

	// Links and unlinks of the same pair racing: never two active rows, never an error.
	start = make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for round := 0; round < 5; round++ {
				if i%2 == 0 {
					if _, _, err := e.repo.LinkExisting(context.Background(), issue, mcCaseB, "racer"); err != nil {
						t.Errorf("LinkExisting (goroutine %d): %v", i, err)
					}
				} else if _, err := e.repo.Unlink(context.Background(), mcCaseB, issue, "racer"); err != nil {
					t.Errorf("Unlink (goroutine %d): %v", i, err)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if a := e.count(`SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS' AND is_active`, issue, mcCaseB); a > 1 {
		t.Errorf("active rows for the pair = %d, want at most 1", a)
	}
}

func linkedIDs(items []domain.ProductDiscussionLinkedCase) string {
	var b strings.Builder
	for _, c := range items {
		fmt.Fprintf(&b, "%s/%s/%v ", c.ID, c.LinkSource, c.Originating)
	}
	return b.String()
}

func TestMultiCaseIntegration_Reads(t *testing.T) {
	e := newMCEnv(t)
	issue := e.issue("", "OPEN")
	base := time.Now().Add(-time.Hour).UTC()
	// Inserted out of order: the originating link still comes first.
	e.rawLink(issue, mcCaseC, "MANUAL", true, base.Add(2*time.Minute))
	e.rawLink(issue, mcCaseB, "MANUAL", true, base.Add(time.Minute))
	e.rawLink(issue, pwiCaseID, "CREATION", true, base.Add(3*time.Minute))
	pd := e.number(issue)

	want := []domain.ProductDiscussionLinkedCase{
		{ID: pwiCaseID, Number: mcNumberA, LinkSource: "CREATION", Originating: true},
		{ID: mcCaseB, Number: "MC-CASE-B", LinkSource: "MANUAL"},
		{ID: mcCaseC, Number: "MC-CASE-C", LinkSource: "MANUAL"},
	}
	checkLinked := func(name string, got []domain.ProductDiscussionLinkedCase) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: linkedCases = %s", name, linkedIDs(got))
		}
		for i := range want {
			if got[i].ID != want[i].ID || got[i].Number != want[i].Number || got[i].LinkSource != want[i].LinkSource || got[i].Originating != want[i].Originating || got[i].LinkedOn.IsZero() {
				t.Errorf("%s: linkedCases[%d] = %+v, want %+v", name, i, got[i], want[i])
			}
		}
	}
	checkOriginating := func(name string, s domain.ProductDiscussionSummary) {
		t.Helper()
		if s.Case == nil || s.Case.ID != pwiCaseID || s.Case.Number != mcNumberA || s.LinkSource == nil || *s.LinkSource != "CREATION" {
			t.Errorf("%s: case = %+v, linkSource = %v; want case A, CREATION", name, s.Case, s.LinkSource)
		}
		if s.LinkedOn == nil || !s.LinkedOn.Truncate(time.Millisecond).Equal(base.Add(3*time.Minute).Truncate(time.Millisecond)) {
			t.Errorf("%s: linkedOn = %v, want the originating link's time", name, s.LinkedOn)
		}
	}

	list, err := e.svc.ListForCase(e.ctx, mcCaseB)
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != issue {
		t.Fatalf("ListForCase(B) = %+v, %v", list, err)
	}
	checkOriginating("list", list.Items[0])
	checkLinked("list", list.Items[0].LinkedCases)

	byCase, err := e.svc.Search(e.ctx, domain.SearchProductDiscussionsRequest{Filters: domain.SearchProductDiscussionsFilters{CaseID: mcCaseC}, Pagination: domain.Pagination{Limit: 50}})
	if err != nil || len(byCase.Items) != 1 || byCase.Total != 1 || byCase.Items[0].ID != issue {
		t.Fatalf("Search(caseId C) = %+v, %v", byCase, err)
	}
	checkLinked("search by case", byCase.Items[0].LinkedCases)

	all, err := e.svc.Search(e.ctx, domain.SearchProductDiscussionsRequest{Pagination: domain.Pagination{Limit: 50}})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, it := range all.Items {
		if it.ID == issue {
			seen++
		}
	}
	if all.Total != e.count(mcSearchableIssues) || seen != 1 {
		t.Errorf("unfiltered search: total %d (issues in the database %d), issue listed %d times", all.Total, e.count(mcSearchableIssues), seen)
	}
	byQuery, err := e.svc.Search(e.ctx, domain.SearchProductDiscussionsRequest{Filters: domain.SearchProductDiscussionsFilters{Query: pd}, Pagination: domain.Pagination{Limit: 50}})
	if err != nil || byQuery.Total != 1 || len(byQuery.Items) != 1 {
		t.Errorf("Search(query) = total %d items %d, %v", byQuery.Total, len(byQuery.Items), err)
	}
	unmatched, err := e.svc.Search(e.ctx, domain.SearchProductDiscussionsRequest{Filters: domain.SearchProductDiscussionsFilters{Unmatched: true, Query: pd}, Pagination: domain.Pagination{Limit: 50}})
	if err != nil || unmatched.Total != 0 || len(unmatched.Items) != 0 {
		t.Errorf("Search(unmatched) = total %d items %d, %v; a linked issue is not unmatched", unmatched.Total, len(unmatched.Items), err)
	}

	sum, err := e.repo.GetSummary(e.ctx, issue)
	if err != nil {
		t.Fatal(err)
	}
	checkOriginating("summary", sum)
	checkLinked("summary", sum.LinkedCases)
	det, err := e.svc.Get(e.ctx, issue)
	if err != nil {
		t.Fatal(err)
	}
	checkOriginating("detail", det.ProductDiscussionSummary)
	checkLinked("detail", det.LinkedCases)
	if !reflect.DeepEqual(sum.LinkedCases, det.LinkedCases) {
		t.Errorf("summary and detail disagree: %s vs %s", linkedIDs(sum.LinkedCases), linkedIDs(det.LinkedCases))
	}

	// Only a BACKFILL link: that case, not originating.
	bf := e.issue("", "OPEN")
	e.rawLink(bf, mcCaseB, "BACKFILL", true, base)
	got, err := e.svc.Get(e.ctx, bf)
	if err != nil || got.Case == nil || got.Case.ID != mcCaseB || got.LinkSource == nil || *got.LinkSource != "BACKFILL" ||
		len(got.LinkedCases) != 1 || got.LinkedCases[0].Originating || got.LinkedCases[0].ID != mcCaseB {
		t.Errorf("backfill-only issue = case %+v linkSource %v linkedCases %s, %v", got.Case, got.LinkSource, linkedIDs(got.LinkedCases), err)
	}
	// No active link: no case and an empty (not null) list.
	none := e.issue("", "OPEN")
	e.rawLink(none, mcCaseB, "MANUAL", false, base)
	got, err = e.svc.Get(e.ctx, none)
	if err != nil || got.Case != nil || got.LinkSource != nil || got.LinkedOn != nil || got.LinkedCases == nil || len(got.LinkedCases) != 0 {
		t.Errorf("unlinked issue = case %+v linkSource %v linkedCases %#v, %v", got.Case, got.LinkSource, got.LinkedCases, err)
	}
}

func TestMultiCaseIntegration_Dashboard(t *testing.T) {
	e := newMCEnv(t)
	cleanup := func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM product_repo_mapping WHERE product_name = $1`, mcProduct)
	}
	cleanup()
	t.Cleanup(cleanup)
	ist := time.FixedZone("IST", 5*3600+30*60)
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, ist)
	opened := time.Date(2026, 11, 10, 10, 0, 0, 0, ist)
	e.exec(`INSERT INTO product_repo_mapping (created_by, updated_by, product_name, owner, repository, github_label, board_project_number)
		VALUES ('test', 'test', $1, 'mc-org', 'mc-repo', 'mc/a', 21)`, mcProduct)

	issue := e.issue("WAITING_ON_PRODUCT_TEAM", "OPEN")
	e.exec(`UPDATE work_item SET created_on = $2, updated_on = $2 WHERE id = $1::uuid`, issue, opened)
	e.exec(`UPDATE product_discussion SET priority = 'P1' WHERE id = $1::uuid`, issue)
	e.exec(`UPDATE github_issue_link SET board_status_raw = 'WOP', board_project_number = 21, github_created_on = $2, last_synced_on = $3 WHERE work_item_id = $1::uuid`, issue, opened, now.Add(-time.Hour))
	e.exec(`INSERT INTO sla (created_on, updated_on, created_by, updated_by, work_item_id, sla_policy_id, schedule, is_active, stage, has_breached,
	        start_on, duration, business_pause_duration, business_elapsed_percentage)
	      SELECT $1, $1, 'test', 'test', $2::uuid, sp.id, sp.schedule, true, 'IN_PROGRESS'::sla_stage_enum, true, $1, sp.duration, '0'::interval, 150
	        FROM sla_policy sp WHERE sp.name = 'Product Discussion P1 Resolution' AND sp.applies_to = 'PRODUCT_DISCUSSION'`, opened, issue)
	e.rawLink(issue, mcCaseC, "MANUAL", true, opened.Add(2*time.Hour))
	e.rawLink(issue, mcCaseB, "MANUAL", true, opened.Add(time.Hour))
	e.rawLink(issue, pwiCaseID, "CREATION", true, opened.Add(3*time.Hour))
	pd := e.number(issue)

	svc := NewProductDiscussionDashboardService(repository.NewProductDiscussionDashboardRepository(repository.NewScoped(e.pool)), func() time.Time { return now })
	req := ProductDiscussionDashboardRequest{From: "2026-11-09", To: "2026-11-16", Products: []string{mcProduct}}
	ctx := e.ctx
	three, err := svc.Dashboard(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if three.Totals.Open != 1 || three.Totals.WaitingOnProductTeam != 1 || three.Totals.UnmatchedOpen != 0 || len(three.ByProduct) != 1 || three.ByProduct[0].Open != 1 {
		t.Errorf("an issue linked to three cases is counted %d times (totals %+v, byProduct %+v), want once", three.Totals.Open, three.Totals, three.ByProduct)
	}
	if three.BlockedCases.Total != 3 || len(three.BlockedCases.Cases) != 3 {
		t.Fatalf("blocked cases = %+v, want the three linked cases", three.BlockedCases)
	}
	numbers := map[string]bool{}
	for _, c := range three.BlockedCases.Cases {
		numbers[c.CaseNumber] = true
		if len(c.Issues) != 1 || c.Issues[0].Number != pd {
			t.Errorf("blocked case %s names %+v, want the issue %s", c.CaseNumber, c.Issues, pd)
		}
	}
	if !numbers[mcNumberA] || !numbers["MC-CASE-B"] || !numbers["MC-CASE-C"] {
		t.Errorf("blocked case numbers = %v", numbers)
	}
	if len(three.BreachedOpen) != 1 || three.BreachedOpen[0].Number != pd {
		t.Fatalf("breachedOpen = %+v, want the issue once", three.BreachedOpen)
	}
	it := three.BreachedOpen[0]
	if it.Case == nil || it.Case.ID != pwiCaseID || len(it.LinkedCases) != 3 {
		t.Errorf("item case = %+v, linkedCases = %+v; want the originating case and three entries", it.Case, it.LinkedCases)
	}

	// The same data with one link: identical counts.
	e.exec(`UPDATE work_item_link SET is_active = false WHERE from_id = $1::uuid AND source = 'MANUAL'`, issue)
	one, err := svc.Dashboard(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(three.Totals, one.Totals) || !reflect.DeepEqual(three.ByProduct, one.ByProduct) || !reflect.DeepEqual(three.Trend, one.Trend) {
		t.Errorf("counts differ with the number of links:\nthree %+v %+v %+v\none   %+v %+v %+v", three.Totals, three.ByProduct, three.Trend, one.Totals, one.ByProduct, one.Trend)
	}
	if one.BlockedCases.Total != 1 || len(one.BreachedOpen) != 1 || len(one.BreachedOpen[0].LinkedCases) != 1 {
		t.Errorf("one link: blocked %+v, breached %+v", one.BlockedCases, one.BreachedOpen)
	}
}

func TestMultiCaseIntegration_BackfillAttachCase(t *testing.T) {
	e := newMCEnv(t)
	rec := repository.NewProductDiscussionReconcileRepository(repository.NewScoped(e.pool))
	ctx := context.Background()
	// A case with no account and no project, to tell whether they were copied.
	const caseX = "77000000-0000-4000-8000-0000000000f4"
	e.exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type)
		VALUES ($1::uuid, NOW(), NOW(), 'test', 'test', 'MC-CASE-X', 'MC-CASE-X', 'mc case x', 'CASE')`, caseX)
	e.exec(`INSERT INTO "case" (id, autoclose_enabled, state) VALUES ($1::uuid, false, 'OPEN')`, caseX)
	t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DELETE FROM work_item WHERE id = $1::uuid`, caseX) })
	accountOf := func(issue string) (account, project *string) {
		if err := e.pool.QueryRow(ctx, `SELECT account_id::text, project_id::text FROM work_item WHERE id = $1::uuid`, issue).Scan(&account, &project); err != nil {
			t.Fatal(err)
		}
		return
	}

	t.Run("an inactive link to the case blocks the attach", func(t *testing.T) {
		for _, source := range []string{"CREATION", "MANUAL", "BACKFILL"} {
			issue := e.issue("", "OPEN")
			e.rawLink(issue, caseX, source, false, time.Now())
			attached, err := rec.BackfillAttachCase(ctx, issue, caseX, "backfill")
			if err != nil || attached {
				t.Errorf("%s: attached=%v err=%v, want false", source, attached, err)
			}
			if e.pairLinks(issue, caseX) != 1 || e.activeLinks(issue) != 0 {
				t.Errorf("%s: pair rows %d, active %d; the removed link must stay removed", source, e.pairLinks(issue, caseX), e.activeLinks(issue))
			}
		}
	})
	t.Run("an issue with an active link to another case gets the footer case added", func(t *testing.T) {
		issue := e.issue("", "OPEN")
		e.rawLink(issue, pwiCaseID, "MANUAL", true, time.Now().Add(-time.Hour))
		attached, err := rec.BackfillAttachCase(ctx, issue, caseX, "backfill")
		if err != nil || !attached {
			t.Fatalf("attached=%v err=%v", attached, err)
		}
		if e.count(`SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND is_active AND source = 'BACKFILL'`, issue, caseX) != 1 ||
			e.count(`SELECT count(*) FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND is_active AND source = 'MANUAL'`, issue, pwiCaseID) != 1 {
			t.Error("the footer case was not attached as BACKFILL, or the existing link changed")
		}
		if a, p := accountOf(issue); a == nil || *a != pwiAccountID || p == nil || *p != pwiProjectID {
			t.Errorf("account/project = %v/%v, want the existing link's (unchanged)", a, p)
		}
		// A second run is a no-op.
		if again, err := rec.BackfillAttachCase(ctx, issue, caseX, "backfill"); err != nil || again {
			t.Errorf("second run: attached=%v err=%v", again, err)
		}
	})
	t.Run("an issue with no link rows is attached and takes the case's account and project", func(t *testing.T) {
		issue := e.issue("", "OPEN")
		e.exec(`UPDATE work_item SET account_id = NULL, project_id = NULL WHERE id = $1::uuid`, issue)
		e.exec(`UPDATE work_item SET account_id = $2::uuid, project_id = $3::uuid WHERE id = $1::uuid`, caseX, pwiAccountID, pwiProjectID)
		attached, err := rec.BackfillAttachCase(ctx, issue, caseX, "backfill")
		if err != nil || !attached {
			t.Fatalf("attached=%v err=%v", attached, err)
		}
		if a, p := accountOf(issue); a == nil || *a != pwiAccountID || p == nil || *p != pwiProjectID {
			t.Errorf("account/project = %v/%v, want copied from the case", a, p)
		}
		if e.activeLinks(issue) != 1 {
			t.Errorf("active links = %d", e.activeLinks(issue))
		}
	})
}
