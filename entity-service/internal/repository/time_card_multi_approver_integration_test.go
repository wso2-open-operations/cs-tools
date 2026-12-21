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

// Integration tests for a time card with several approvers: create, read back,
// replace on edit, decide by any one listed approver (and not by an outsider),
// and the approver filter on search (no fan-out of one card into many rows).
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run TimeCardMultiApprover

package repository_test

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	tcMAProject   = "48111111-0000-0000-0000-000000000001"
	tcMACase      = "48555555-0000-0000-0000-000000000001"
	tcMASubmitter = "48222222-0000-0000-0000-00000000000a"
	tcMAApproverA = "48222222-0000-0000-0000-00000000000b"
	tcMAApproverB = "48222222-0000-0000-0000-00000000000c"
	tcMAApproverC = "48222222-0000-0000-0000-00000000000d"
	tcMAOutsider  = "48222222-0000-0000-0000-00000000000e"
	tcMAMissing   = "48222222-0000-0000-0000-0000000000ff"
)

func seedTimeCardMultiApprover(t *testing.T) (context.Context, repository.TimeCardRepository, func(sql string, args ...any)) {
	t.Helper()
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	scoped := repository.NewScoped(pool)
	users := []string{tcMASubmitter, tcMAApproverA, tcMAApproverB, tcMAApproverC, tcMAOutsider}

	cleanup := func() {
		_, _ = scoped.Exec(ctx, `DELETE FROM time_card WHERE created_by = 'tc-multi-approver-test' OR user_id = ANY($1::uuid[])`, users)
		_, _ = scoped.Exec(ctx, `DELETE FROM work_item WHERE created_by = 'tc-multi-approver-test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = ANY($1::uuid[])`, users)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id = $1`, tcMAProject)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := scoped.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed (%.60s): %v", sql, err)
		}
	}
	mustExec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, sf_id, end_date)
	          VALUES ($1, now(), now(), 'tc-multi-approver-test', 'tc-multi-approver-test', 'TCMULTIAPP', 'sf-tcmultiapp', (now() + INTERVAL '30 days')::date)`, tcMAProject)
	for i, u := range users {
		email := []string{"submitter", "approver-a", "approver-b", "approver-c", "outsider"}[i] + "-tcma@example.com"
		mustExec(`INSERT INTO "user" (id, created_on, updated_on, user_name, email, is_active) VALUES ($1, now(), now(), $2, $2, true)`, u, email)
	}
	mustExec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id)
	          VALUES ($1, now(), now(), 'tc-multi-approver-test', 'tc-multi-approver-test', 'TCMA01', 'TCMA-1', 'a case', 'CASE', $2)`, tcMACase, tcMAProject)
	mustExec(`INSERT INTO "case" (id, state, severity) VALUES ($1, 'OPEN', 'S2')`, tcMACase)
	return ctx, repository.NewTimeCardRepository(scoped), mustExec
}

func tcMAIDs(refs []domain.TimeCardRef) []string {
	ids := make([]string, 0, len(refs))
	for _, r := range refs {
		ids = append(ids, r.ID)
	}
	sort.Strings(ids)
	return ids
}

func tcMAEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sa, sb := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(sa)
	sort.Strings(sb)
	for i := range sa {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}

func newTCMACard(approvers []string) domain.CreateTimeCardRequest {
	return domain.CreateTimeCardRequest{
		CaseID: tcMACase, ProjectID: tcMAProject, Date: "2026-03-02",
		ApproverIDs: approvers, IsBillable: true, TimeAnalyzing: 30,
	}
}

func TestTimeCardMultiApproverIntegration_CreateReadReplace(t *testing.T) {
	ctx, repo, _ := seedTimeCardMultiApprover(t)
	three := []string{tcMAApproverA, tcMAApproverB, tcMAApproverC}

	view, err := repo.CreateTimeCard(ctx, newTCMACard(three), tcMASubmitter)
	if err != nil {
		t.Fatalf("CreateTimeCard with 3 approvers: %v", err)
	}
	if got := tcMAIDs(view.Approvers); !tcMAEqual(got, three) {
		t.Errorf("create response approvers = %v, want %v", got, three)
	}

	// Read back through search: one row, all three approvers.
	views, total, err := repo.SearchTimeCards(ctx, domain.SearchTimeCardsRequest{
		Filters:    &domain.SearchTimeCardsFilters{CaseID: ptrTo(tcMACase)},
		Pagination: domain.Pagination{Limit: 10},
	}, "")
	if err != nil || total != 1 || len(views) != 1 {
		t.Fatalf("search: err=%v total=%d rows=%d, want one card", err, total, len(views))
	}
	if got := tcMAIDs(views[0].Approvers); !tcMAEqual(got, three) {
		t.Errorf("search approvers = %v, want %v", got, three)
	}

	// Edit replaces the list wholesale: 3 -> 2 (one kept, one new) -> 1 -> 0 -> 3 again.
	for _, next := range [][]string{
		{tcMAApproverA, tcMAOutsider},
		{tcMAApproverC},
		{},
		three,
	} {
		upd, err := repo.UpdateTimeCardFields(ctx, domain.UpdateTimeCardRequest{ID: view.ID, ApproverIDs: next}, tcMASubmitter)
		if err != nil {
			t.Fatalf("UpdateTimeCardFields(%v): %v", next, err)
		}
		if got := tcMAIDs(upd.Approvers); !tcMAEqual(got, next) {
			t.Errorf("after edit to %v, approvers = %v", next, got)
		}
	}

	// A nil list (field omitted) leaves the approvers untouched.
	upd, err := repo.UpdateTimeCardFields(ctx, domain.UpdateTimeCardRequest{ID: view.ID, WorkLogComment: ptrTo("only the comment changes")}, tcMASubmitter)
	if err != nil {
		t.Fatalf("UpdateTimeCardFields(no approverIds): %v", err)
	}
	if got := tcMAIDs(upd.Approvers); !tcMAEqual(got, three) {
		t.Errorf("approvers after an edit that omits the list = %v, want unchanged %v", got, three)
	}
}

// An unknown approver id fails the whole create (ValidationError) and nothing
// is persisted: the card insert and the approver inserts share one transaction.
// (Repeated ids are deduplicated by the service layer, not here.)
func TestTimeCardMultiApproverIntegration_UnknownApproverIsValidationErrorAndRollsBack(t *testing.T) {
	ctx, repo, _ := seedTimeCardMultiApprover(t)

	_, err := repo.CreateTimeCard(ctx, newTCMACard([]string{tcMAApproverA, tcMAMissing}), tcMASubmitter)
	var verr *apierror.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("CreateTimeCard with an unknown approver: error = %v, want a ValidationError", err)
	}
	_, total, err := repo.SearchTimeCards(ctx, domain.SearchTimeCardsRequest{
		Filters:    &domain.SearchTimeCardsFilters{CaseID: ptrTo(tcMACase)},
		Pagination: domain.Pagination{Limit: 10},
	}, "")
	if err != nil || total != 0 {
		t.Errorf("after the failed create: err=%v total=%d, want no card persisted", err, total)
	}
}

func TestTimeCardMultiApproverIntegration_AnyListedApproverCanDecide(t *testing.T) {
	ctx, repo, _ := seedTimeCardMultiApprover(t)
	listed := []string{tcMAApproverA, tcMAApproverB, tcMAApproverC}

	// Each listed approver can approve their own card; the outsider and the
	// submitter cannot.
	for _, tc := range []struct {
		actor   string
		allowed bool
	}{
		{tcMAOutsider, false},
		{tcMASubmitter, false},
		{tcMAApproverB, true},
	} {
		view, err := repo.CreateTimeCard(ctx, newTCMACard(listed), tcMASubmitter)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		_, err = repo.TransitionTimeCardState(ctx, view.ID, domain.TimeCardStateApproved, nil, tc.actor)
		var forbidden *apierror.ForbiddenError
		switch {
		case tc.allowed && err != nil:
			t.Errorf("actor %s: approve error = %v, want success", tc.actor, err)
		case !tc.allowed && !errors.As(err, &forbidden):
			t.Errorf("actor %s: approve error = %v, want ForbiddenError", tc.actor, err)
		}
	}

	// The first and last listed approvers (not just the middle one) can also decide.
	for _, actor := range []string{tcMAApproverA, tcMAApproverC} {
		view, err := repo.CreateTimeCard(ctx, newTCMACard(listed), tcMASubmitter)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		rejected, err := repo.TransitionTimeCardState(ctx, view.ID, domain.TimeCardStateRejected, ptrTo("needs detail"), actor)
		if err != nil {
			t.Errorf("approver %s reject: %v", actor, err)
		} else if rejected.State == nil || *rejected.State != string(domain.TimeCardStateRejected) {
			t.Errorf("approver %s: state = %v, want rejected", actor, rejected.State)
		}
	}

	// After an edit removes an approver, they can no longer decide.
	view, err := repo.CreateTimeCard(ctx, newTCMACard(listed), tcMASubmitter)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repo.UpdateTimeCardFields(ctx, domain.UpdateTimeCardRequest{ID: view.ID, ApproverIDs: []string{tcMAApproverA}}, tcMASubmitter); err != nil {
		t.Fatalf("edit: %v", err)
	}
	var forbidden *apierror.ForbiddenError
	if _, err := repo.TransitionTimeCardState(ctx, view.ID, domain.TimeCardStateApproved, nil, tcMAApproverC); !errors.As(err, &forbidden) {
		t.Errorf("removed approver approve error = %v, want ForbiddenError", err)
	}
}

func TestTimeCardMultiApproverIntegration_ApproverFilterNoFanOut(t *testing.T) {
	ctx, repo, _ := seedTimeCardMultiApprover(t)
	all := []string{tcMAApproverA, tcMAApproverB, tcMAApproverC}

	if _, err := repo.CreateTimeCard(ctx, newTCMACard(all), tcMASubmitter); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repo.CreateTimeCard(ctx, newTCMACard([]string{tcMAApproverA}), tcMASubmitter); err != nil {
		t.Fatalf("create: %v", err)
	}

	for _, tc := range []struct {
		approver string
		want     int
	}{
		{tcMAApproverA, 2}, {tcMAApproverB, 1}, {tcMAApproverC, 1}, {tcMAOutsider, 0},
	} {
		views, total, err := repo.SearchTimeCards(ctx, domain.SearchTimeCardsRequest{
			Filters:    &domain.SearchTimeCardsFilters{ProjectIDs: []string{tcMAProject}, ApproverID: ptrTo(tc.approver)},
			Pagination: domain.Pagination{Limit: 50},
		}, "")
		if err != nil {
			t.Fatalf("search as approver %s: %v", tc.approver, err)
		}
		if total != tc.want || len(views) != tc.want {
			t.Errorf("approver %s: total=%d rows=%d, want %d (no duplicates from several approvers per card)", tc.approver, total, len(views), tc.want)
		}
		seen := map[string]bool{}
		for _, v := range views {
			if seen[v.ID] {
				t.Errorf("approver %s: card %s returned twice", tc.approver, v.ID)
			}
			seen[v.ID] = true
		}
	}

	// Unfiltered: two cards, not four (approver rows)
	_, total, err := repo.SearchTimeCards(ctx, domain.SearchTimeCardsRequest{
		Filters:    &domain.SearchTimeCardsFilters{ProjectIDs: []string{tcMAProject}},
		Pagination: domain.Pagination{Limit: 50},
	}, "")
	if err != nil || total != 2 {
		t.Errorf("unfiltered total = %d (err %v), want 2", total, err)
	}
}
