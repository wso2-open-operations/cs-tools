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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func strp(s string) *string { return &s }

// problemDetailStub answers the pre-move requirement check and the
// post-write re-read: a problem that already has an assignee and fix notes,
// so every move's requirements are met.
func problemDetailStub(context.Context, string) (domain.ProblemDetail, error) {
	id, notes := testDeploymentUUID, "rotate logs"
	return domain.ProblemDetail{ID: &id, AssignedTo: &domain.EntityRef{ID: testUUID, Name: "Jane"}, FixNotes: &notes}, nil
}

func userCtxProblem(t *testing.T) context.Context {
	return contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
}

// The table is ServiceNow's ProblemUtils._PROBLEM_TRANSITIONS (101 New, 102
// Assess, 103 RCA, 104 Fix in Progress, 106 Resolved, 107 Closed), in
// problem_state_enum labels.
func TestProblemTransitions_MatchServiceNow(t *testing.T) {
	want := map[string][2]string{
		"assess":  {"NEW", "ASSESS"},
		"confirm": {"ASSESS", "ROOT_CAUSE_ANALYSIS"},
		"fix":     {"ROOT_CAUSE_ANALYSIS", "FIX_IN_PROGRESS"},
		"resolve": {"FIX_IN_PROGRESS", "RESOLVED"},
		"close":   {"RESOLVED", "CLOSED"},
	}
	if len(problemTransitions) != len(want) {
		t.Fatalf("transitions = %d, want %d", len(problemTransitions), len(want))
	}
	for name, ft := range want {
		got, ok := problemTransitions[name]
		if !ok || got.Name != name || got.From != ft[0] || got.To != ft[1] {
			t.Errorf("%s = %+v, want %s -> %s", name, got, ft[0], ft[1])
		}
	}
}

// DATA_SOURCE=postgres: the move and its fields go to Postgres in one call,
// with the from-state enforced; there is no ServiceNow to call.
func TestUpdateProblem_PlainPostgres_TransitionEnforcesFromState(t *testing.T) {
	var gotT repository.ProblemTransition
	var gotEnforce bool
	var gotReq domain.UpdateProblemRequest
	repo := &stubProblemRepo{
		applyProblemTransition: func(_ context.Context, req domain.UpdateProblemRequest, tr repository.ProblemTransition, enforce bool, actor string) (time.Time, error) {
			gotReq, gotT, gotEnforce = req, tr, enforce
			if actor != "jane.doe@example.com" {
				t.Errorf("actor = %q", actor)
			}
			return time.Now(), nil
		},
		getProblem: problemDetailStub,
	}
	svc := NewProblemService(repo)
	if _, err := svc.UpdateProblem(userCtxProblem(t), domain.UpdateProblemRequest{
		ID: testDeploymentUUID, Transition: strp(" fix "), CauseNotes: strp("disk full"), FixNotes: strp("rotate logs"),
	}); err != nil {
		t.Fatalf("UpdateProblem: %v", err)
	}
	if gotT != problemTransitions["fix"] || !gotEnforce {
		t.Errorf("transition %+v enforce %v, want fix with the from-state enforced", gotT, gotEnforce)
	}
	if strOrEmpty(gotReq.CauseNotes) != "disk full" || strOrEmpty(gotReq.FixNotes) != "rotate logs" {
		t.Errorf("fields did not ride along with the move: %+v", gotReq)
	}
}

// DATA_SOURCE=postgres: plain fields (now including the assignment group)
// are written.
func TestUpdateProblem_PlainPostgres_FieldsIncludingAssignmentGroup(t *testing.T) {
	var got domain.UpdateProblemRequest
	repo := &stubProblemRepo{
		updateProblemFields: func(_ context.Context, req domain.UpdateProblemRequest, _ string) (time.Time, error) {
			got = req
			return time.Now(), nil
		},
		getProblem: problemDetailStub,
	}
	if _, err := NewProblemService(repo).UpdateProblem(userCtxProblem(t), domain.UpdateProblemRequest{
		ID: testDeploymentUUID, AssignmentGroupID: strp(testUUID),
	}); err != nil {
		t.Fatalf("UpdateProblem: %v", err)
	}
	if strOrEmpty(got.AssignmentGroupID) != testUUID {
		t.Errorf("assignmentGroupId = %v, want %s", got.AssignmentGroupID, testUUID)
	}
}

// An unknown transition is refused before anything is called.
func TestUpdateProblem_UnknownTransitionRejected(t *testing.T) {
	for name, svc := range map[string]ProblemService{
		"postgres": NewProblemService(&stubProblemRepo{}),
	} {
		_, err := svc.UpdateProblem(userCtxProblem(t), domain.UpdateProblemRequest{ID: testDeploymentUUID, Transition: strp("reopen")})
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: err = %T %v, want a ValidationError", name, err, err)
		}
	}
}

// ServiceNow's state model wants an assignee for Assess and fix notes for
// Resolved (discovery script 61). A move missing one is a 400 before
// Postgres is written -- the stub repo panics if it is reached.
func TestUpdateProblem_TransitionRequirements(t *testing.T) {
	bare := func(context.Context, string) (domain.ProblemDetail, error) {
		id := testDeploymentUUID
		return domain.ProblemDetail{ID: &id}, nil
	}
	for name, svc := range map[string]ProblemService{
		"postgres": NewProblemService(&stubProblemRepo{getProblem: bare}),
	} {
		for _, c := range []struct {
			req  domain.UpdateProblemRequest
			want string
		}{
			{domain.UpdateProblemRequest{ID: testDeploymentUUID, Transition: strp("assess")}, "assess needs an assignee"},
			{domain.UpdateProblemRequest{ID: testDeploymentUUID, Transition: strp("resolve")}, "resolve needs fix notes"},
			{domain.UpdateProblemRequest{ID: testDeploymentUUID, Transition: strp("resolve"), FixNotes: strp(" ")}, "resolve needs fix notes"},
		} {
			_, err := svc.UpdateProblem(userCtxProblem(t), c.req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) || !strings.Contains(ve.Msg, c.want) {
				t.Errorf("%s %s: err = %v, want a ValidationError %q", name, *c.req.Transition, err, c.want)
			}
		}
	}
}

// A requirement met by the request itself passes: the assignee or fix notes
// ride along with the move, as in ServiceNow's own Assess / Resolve dialogs.
func TestUpdateProblem_RequirementsMetByTheRequest(t *testing.T) {
	bare := func(context.Context, string) (domain.ProblemDetail, error) {
		id := testDeploymentUUID
		return domain.ProblemDetail{ID: &id}, nil
	}
	var moved []string
	repo := &stubProblemRepo{
		getProblem: bare,
		applyProblemTransition: func(_ context.Context, _ domain.UpdateProblemRequest, tr repository.ProblemTransition, _ bool, _ string) (time.Time, error) {
			moved = append(moved, tr.Name)
			return time.Now(), nil
		},
	}
	svc := NewProblemService(repo)
	for _, req := range []domain.UpdateProblemRequest{
		{ID: testDeploymentUUID, Transition: strp("assess"), AssignedToID: strp(testUUID)},
		{ID: testDeploymentUUID, Transition: strp("resolve"), FixNotes: strp("patched the gateway")},
		{ID: testDeploymentUUID, Transition: strp("confirm")},
	} {
		if _, err := svc.UpdateProblem(userCtxProblem(t), req); err != nil {
			t.Errorf("%s: %v", *req.Transition, err)
		}
	}
	if strings.Join(moved, ",") != "assess,resolve,confirm" {
		t.Errorf("moved = %v", moved)
	}
}

// The portal sends targetResolutionDate as ServiceNow's "YYYY-MM-DD
// HH:mm:ss" (UTC) -- the format this API documents. Postgres must get the
// same instant as RFC3339.
func TestUpdateProblem_TargetDateAcceptsThePortalFormat(t *testing.T) {
	for in, want := range map[string]string{
		"2026-10-06 00:00:00":       "2026-10-06T00:00:00Z",
		"2026-10-06T05:30:00+05:30": "2026-10-06T00:00:00Z",
	} {
		var toPG string
		repo := &stubProblemRepo{
			updateProblemFields: func(_ context.Context, req domain.UpdateProblemRequest, _ string) (time.Time, error) {
				toPG = strOrEmpty(req.TargetResolutionDate)
				return time.Now(), nil
			},
			getProblem: problemDetailStub,
		}
		svc := NewProblemService(repo)
		if _, err := svc.UpdateProblem(userCtxProblem(t), domain.UpdateProblemRequest{ID: testDeploymentUUID, TargetResolutionDate: strp(in)}); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if toPG != want {
			t.Errorf("%s: Postgres got %q, want %q", in, toPG, want)
		}
	}
}

// A blank value in the request is what the save would write, so it must not
// pass on the strength of what the problem already has: resolve with
// fixNotes "" would clear the stored notes and resolve without any.
func TestUpdateProblem_BlankRequestValueOverridesStoredOne(t *testing.T) {
	svc := NewProblemService(&stubProblemRepo{getProblem: problemDetailStub}) // has an assignee and fix notes
	_, err := svc.UpdateProblem(userCtxProblem(t), domain.UpdateProblemRequest{
		ID: testDeploymentUUID, Transition: strp("resolve"), FixNotes: strp(""),
	})
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "resolve needs fix notes") {
		t.Errorf("err = %v, want the fix-notes ValidationError", err)
	}
}

// problemInState answers GetProblem with a problem in the given state,
// owned or not, for the implied-assess tests.
func problemInState(state string, owned bool) func(context.Context, string) (domain.ProblemDetail, error) {
	return func(context.Context, string) (domain.ProblemDetail, error) {
		id := testDeploymentUUID
		d := domain.ProblemDetail{ID: &id, State: &state}
		if owned {
			d.AssignedTo = &domain.EntityRef{ID: testUUID, Name: "Jane Doe"}
		}
		return d, nil
	}
}

// Postgres-only: an owner on a NEW problem is a plain field write. No read
// of the current problem, no transition (the stub repo panics on either).
func TestUpdateProblem_PlainPostgres_OwnerOnNewProblemStaysFieldsOnly(t *testing.T) {
	var fieldsWrites int
	repo := &stubProblemRepo{
		updateProblemFields: func(context.Context, domain.UpdateProblemRequest, string) (time.Time, error) {
			fieldsWrites++
			return time.Now(), nil
		},
	}
	svc := NewProblemService(repo)
	repo.getProblem = func(context.Context, string) (domain.ProblemDetail, error) {
		// Only the post-write re-read may call this, once.
		return problemInState("NEW", true)(context.Background(), "")
	}
	if _, err := svc.UpdateProblem(userCtxProblem(t), domain.UpdateProblemRequest{ID: testDeploymentUUID, AssignedToID: strp(testUUID)}); err != nil {
		t.Fatalf("UpdateProblem: %v", err)
	}
	if fieldsWrites != 1 {
		t.Errorf("fields writes = %d, want 1", fieldsWrites)
	}
}
