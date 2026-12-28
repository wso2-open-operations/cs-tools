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
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// stubTimeCardRepo is a minimal repository.TimeCardRepository whose
// unconfigured methods panic if called -- same convention as
// stubCallRequestRepo (call_request_service_test.go).
type stubTimeCardRepo struct {
	createTimeCard          func(ctx context.Context, req domain.CreateTimeCardRequest, userID string) (domain.TimeCardView, error)
	updateTimeCardFields    func(ctx context.Context, req domain.UpdateTimeCardRequest, actorID string) (domain.TimeCardView, error)
	transitionTimeCardState func(ctx context.Context, id string, state domain.TimeCardState, leadComment *string, actorID string) (domain.TimeCardView, error)
	deleteTimeCard          func(ctx context.Context, id, submitterID string) error
	setTimeCardSNSysID      func(ctx context.Context, id, snSysID string) error
	getTimeCardSNSysID      func(ctx context.Context, id string) (*string, error)
	aggregateTimeCards      func(ctx context.Context, req domain.AggregateTimeCardsRequest, maxGroups int) (domain.AggregateResponse, error)
}

func (s *stubTimeCardRepo) SearchTimeCards(context.Context, domain.SearchTimeCardsRequest, string) ([]domain.TimeCardView, int, error) {
	panic("not implemented")
}

// AggregateTimeCards calls aggregateTimeCards; a test that reaches it
// without setting it panics, as the stub's other methods do.
func (s *stubTimeCardRepo) AggregateTimeCards(ctx context.Context, req domain.AggregateTimeCardsRequest, maxGroups int) (domain.AggregateResponse, error) {
	if s.aggregateTimeCards == nil {
		panic("not implemented")
	}
	return s.aggregateTimeCards(ctx, req, maxGroups)
}
func (s *stubTimeCardRepo) SearchCaseTimeCards(context.Context, domain.SearchTimeCardsRequest, string) ([]domain.CaseTimeCardSummary, int, error) {
	panic("not implemented")
}
func (s *stubTimeCardRepo) CreateTimeCard(ctx context.Context, req domain.CreateTimeCardRequest, userID string) (domain.TimeCardView, error) {
	if s.createTimeCard != nil {
		return s.createTimeCard(ctx, req, userID)
	}
	panic("not implemented")
}
func (s *stubTimeCardRepo) UpdateTimeCardFields(ctx context.Context, req domain.UpdateTimeCardRequest, actorID string) (domain.TimeCardView, error) {
	if s.updateTimeCardFields != nil {
		return s.updateTimeCardFields(ctx, req, actorID)
	}
	panic("not implemented")
}
func (s *stubTimeCardRepo) TransitionTimeCardState(ctx context.Context, id string, state domain.TimeCardState, leadComment *string, actorID string) (domain.TimeCardView, error) {
	if s.transitionTimeCardState != nil {
		return s.transitionTimeCardState(ctx, id, state, leadComment, actorID)
	}
	panic("not implemented")
}
func (s *stubTimeCardRepo) DeleteTimeCard(ctx context.Context, id, submitterID string) error {
	if s.deleteTimeCard != nil {
		return s.deleteTimeCard(ctx, id, submitterID)
	}
	panic("not implemented")
}
func (s *stubTimeCardRepo) SetTimeCardSNSysID(ctx context.Context, id, snSysID string) error {
	if s.setTimeCardSNSysID != nil {
		return s.setTimeCardSNSysID(ctx, id, snSysID)
	}
	return nil
}
func (s *stubTimeCardRepo) GetTimeCardSNSysID(ctx context.Context, id string) (*string, error) {
	if s.getTimeCardSNSysID != nil {
		return s.getTimeCardSNSysID(ctx, id)
	}
	return nil, nil
}

// testApproverUUID is a distinct id from testUUID (the submitting caller's
// own resolved user id in these tests) specifically so ApproverIDs never
// accidentally names the submitter as their own approver -- validateApproverIDsExcludeSubmitter
// would otherwise reject every one of these requests.
const testApproverUUID = "77777777-0000-4000-8000-000000000003"

func validCreateTimeCardRequest() domain.CreateTimeCardRequest {
	return domain.CreateTimeCardRequest{
		CaseID: testUUID, ProjectID: testUUID, Date: "2026-09-01",
		ApproverIDs: []string{testApproverUUID}, TimeAnalyzing: 10,
	}
}

// TestTimeCardService_CreateTimeCard_RejectsSelfApprover verifies the
// backend half of the "no self-approval" rule: a submitter naming
// themselves as their own card's approver is rejected before the
// repository is ever called.
func TestTimeCardService_CreateTimeCard_RejectsSelfApprover(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateTimeCardRequest{
		CaseID: testUUID, Date: "2026-09-01",
		ApproverIDs: []string{testUUID}, TimeAnalyzing: 10,
	}

	repo := &stubTimeCardRepo{
		createTimeCard: func(context.Context, domain.CreateTimeCardRequest, string) (domain.TimeCardView, error) {
			t.Fatal("repository.CreateTimeCard must not be called when the submitter named themselves as their own approver")
			return domain.TimeCardView{}, nil
		},
	}
	svc := NewTimeCardService(repo, stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	})

	_, err := svc.CreateTimeCard(ctx, req)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if got := err.Error(); got != "you cannot be your own time card approver" {
		t.Errorf("error = %q, want the self-approval message", got)
	}
}

// TestTimeCardService_UpdateTimeCard_RejectsSelfApprover is the same check
// on the field-edit path: UpdateTimeCardFields's own WHERE clause already
// guarantees the row's submitter equals the acting caller, so comparing
// ApproverIDs against actorID here is both cheap and correct.
func TestTimeCardService_UpdateTimeCard_RejectsSelfApprover(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.UpdateTimeCardRequest{ID: testUUID, ApproverIDs: []string{testUUID}}

	repo := &stubTimeCardRepo{
		updateTimeCardFields: func(context.Context, domain.UpdateTimeCardRequest, string) (domain.TimeCardView, error) {
			t.Fatal("repository.UpdateTimeCardFields must not be called when the actor named themselves as their own approver")
			return domain.TimeCardView{}, nil
		},
	}
	svc := NewTimeCardService(repo, stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	})

	_, err := svc.UpdateTimeCard(ctx, req)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if got := err.Error(); got != "you cannot be your own time card approver" {
		t.Errorf("error = %q, want the self-approval message", got)
	}
}

// TestTimeCardService_CreateTimeCard_PerCardLimit: the limit is 480 minutes
// per card (sum of the five duration fields). 481 is rejected before the
// repository is called, 480 is accepted, and a second card on the same
// case/day is judged on its own, not against a cumulative total.
func TestTimeCardService_CreateTimeCard_PerCardLimit(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	}

	t.Run("481 minutes in one field is rejected", func(t *testing.T) {
		req := validCreateTimeCardRequest()
		req.TimeAnalyzing = 481
		repo := &stubTimeCardRepo{
			createTimeCard: func(context.Context, domain.CreateTimeCardRequest, string) (domain.TimeCardView, error) {
				t.Fatal("repository.CreateTimeCard must not be called for an over-limit card")
				return domain.TimeCardView{}, nil
			},
		}
		_, err := NewTimeCardService(repo, userRepo).CreateTimeCard(ctx, req)
		if err == nil || err.Error() != domain.MaxTimeCardMinutesMessage {
			t.Fatalf("error = %v, want %q", err, domain.MaxTimeCardMinutesMessage)
		}
	})

	t.Run("481 minutes summed across fields is rejected", func(t *testing.T) {
		req := validCreateTimeCardRequest()
		req.TimeAnalyzing, req.TimeSettingUp, req.TimeReproducingDebugging, req.TimeProvidingSolution, req.TimePatching = 100, 100, 100, 100, 81
		repo := &stubTimeCardRepo{
			createTimeCard: func(context.Context, domain.CreateTimeCardRequest, string) (domain.TimeCardView, error) {
				t.Fatal("repository.CreateTimeCard must not be called for an over-limit card")
				return domain.TimeCardView{}, nil
			},
		}
		_, err := NewTimeCardService(repo, userRepo).CreateTimeCard(ctx, req)
		if err == nil || err.Error() != domain.MaxTimeCardMinutesMessage {
			t.Fatalf("error = %v, want %q", err, domain.MaxTimeCardMinutesMessage)
		}
	})

	t.Run("values whose sum would overflow are rejected", func(t *testing.T) {
		req := validCreateTimeCardRequest()
		req.TimeAnalyzing, req.TimeSettingUp = math.MaxInt64, 1
		repo := &stubTimeCardRepo{
			createTimeCard: func(context.Context, domain.CreateTimeCardRequest, string) (domain.TimeCardView, error) {
				t.Fatal("repository.CreateTimeCard must not be called for an over-limit card")
				return domain.TimeCardView{}, nil
			},
		}
		_, err := NewTimeCardService(repo, userRepo).CreateTimeCard(ctx, req)
		if err == nil || err.Error() != domain.MaxTimeCardMinutesMessage {
			t.Fatalf("error = %v, want %q", err, domain.MaxTimeCardMinutesMessage)
		}
	})

	t.Run("480 then 30 on the same case and day are both accepted", func(t *testing.T) {
		calls := 0
		repo := &stubTimeCardRepo{
			createTimeCard: func(context.Context, domain.CreateTimeCardRequest, string) (domain.TimeCardView, error) {
				calls++
				return domain.TimeCardView{ID: testUUID}, nil
			},
		}
		svc := NewTimeCardService(repo, userRepo)
		for _, minutes := range []int{480, 30} {
			req := validCreateTimeCardRequest()
			req.TimeAnalyzing = minutes
			if _, err := svc.CreateTimeCard(ctx, req); err != nil {
				t.Fatalf("CreateTimeCard(%d) error = %v, want success", minutes, err)
			}
		}
		if calls != 2 {
			t.Errorf("repository.CreateTimeCard calls = %d, want 2", calls)
		}
	})
}

// TestTimeCardService_UpdateTimeCard_PerCardLimit: an edit supplying
// over-limit minutes is rejected before the repository is called; the
// merged-total check against stored values is the repository's own (see its
// integration tests).
func TestTimeCardService_UpdateTimeCard_PerCardLimit(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	}
	over, ok := 481, 480

	repo := &stubTimeCardRepo{
		updateTimeCardFields: func(_ context.Context, req domain.UpdateTimeCardRequest, _ string) (domain.TimeCardView, error) {
			if req.TimeAnalyzing != nil && *req.TimeAnalyzing > domain.MaxTimeCardMinutes {
				t.Fatal("repository.UpdateTimeCardFields must not be called for an over-limit card")
			}
			return domain.TimeCardView{ID: testUUID}, nil
		},
	}
	svc := NewTimeCardService(repo, userRepo)

	_, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, TimeAnalyzing: &over})
	if err == nil || err.Error() != domain.MaxTimeCardMinutesMessage {
		t.Fatalf("UpdateTimeCard(481) error = %v, want %q", err, domain.MaxTimeCardMinutesMessage)
	}
	if _, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, TimeAnalyzing: &ok}); err != nil {
		t.Fatalf("UpdateTimeCard(480) error = %v, want success", err)
	}
}

// TestValidateApproverIDsExcludeSubmitter pins the helper's own contract
// directly, including the case-insensitive comparison (ids can arrive with
// different casing from different callers).
func TestValidateApproverIDsExcludeSubmitter(t *testing.T) {
	tests := []struct {
		name        string
		approverIDs []string
		submitterID string
		wantErr     bool
	}{
		{"no approvers", nil, testUUID, false},
		{"unrelated approver", []string{testApproverUUID}, testUUID, false},
		{"self among several", []string{testApproverUUID, testUUID}, testUUID, true},
		{"self, different case", []string{strings.ToUpper(testUUID)}, testUUID, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateApproverIDsExcludeSubmitter(tt.approverIDs, tt.submitterID)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateApproverIDsExcludeSubmitter(%v, %q) error = %v, wantErr %v", tt.approverIDs, tt.submitterID, err, tt.wantErr)
			}
		})
	}
}

func strPtrTC(s string) *string { return &s }

// recordingProjectHours records which projects were asked to recompute.
type recordingProjectHours struct {
	mu       sync.Mutex
	ids      []string
	err      error
	siblings []string
	sibErr   error
	// failFor makes the recompute of these projects fail, others succeed.
	failFor map[string]bool
}

func (r *recordingProjectHours) SiblingProjectIDs(context.Context, string) ([]string, error) {
	return r.siblings, r.sibErr
}

func (r *recordingProjectHours) RecomputeProjectHours(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
	if r.failFor[id] {
		return errors.New("recompute failed")
	}
	return r.err
}

func (r *recordingProjectHours) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ids...)
}

const testHoursProjectUUID = "99999999-0000-4000-8000-000000000009"

func projectHoursTestService(t *testing.T, hours ProjectHoursRecomputer) (TimeCardService, *stubTimeCardRepo) {
	t.Helper()
	repo := &stubTimeCardRepo{
		transitionTimeCardState: func(_ context.Context, id string, _ domain.TimeCardState, _ *string, _ string) (domain.TimeCardView, error) {
			return domain.TimeCardView{ID: id, Project: &domain.TimeCardRef{ID: testHoursProjectUUID, Name: "Project"}}, nil
		},
		updateTimeCardFields: func(context.Context, domain.UpdateTimeCardRequest, string) (domain.TimeCardView, error) {
			return domain.TimeCardView{ID: testUUID, Project: &domain.TimeCardRef{ID: testHoursProjectUUID}}, nil
		},
	}
	users := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	}
	svc := NewTimeCardService(repo, users)
	return WithTimeCardProjectHours(svc, hours), repo
}

// A state transition refreshes the card's project exactly once; a plain field
// edit does not.
func TestTimeCardService_UpdateTimeCard_RefreshesProjectHoursOnStateChange(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	approved, rejected := domain.TimeCardStateApproved, domain.TimeCardStateRejected

	for _, tc := range []struct {
		name string
		req  domain.UpdateTimeCardRequest
		want []string
	}{
		{"approve", domain.UpdateTimeCardRequest{ID: testUUID, State: &approved}, []string{testHoursProjectUUID}},
		{"reject", domain.UpdateTimeCardRequest{ID: testUUID, State: &rejected, LeadComment: strPtrTC("not billable")}, []string{testHoursProjectUUID}},
		{"field edit", domain.UpdateTimeCardRequest{ID: testUUID, WorkLogComment: strPtrTC("updated")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hours := &recordingProjectHours{}
			svc, _ := projectHoursTestService(t, hours)
			if _, err := svc.UpdateTimeCard(ctx, tc.req); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := hours.calls(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("recomputed = %v, want %v", got, tc.want)
			}
		})
	}
}

// The hook is best-effort: its failure does not fail the approval.
func TestTimeCardService_UpdateTimeCard_ProjectHoursFailureKeepsApproval(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	approved := domain.TimeCardStateApproved

	hours := &recordingProjectHours{err: errors.New("database unavailable")}
	svc, _ := projectHoursTestService(t, hours)

	resp, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, State: &approved})
	if err != nil {
		t.Fatalf("approval must succeed when the project hours recompute fails: %v", err)
	}
	if resp.TimeCard == nil {
		t.Error("response carries no time card")
	}
	if got := hours.calls(); len(got) != 1 {
		t.Errorf("recompute calls = %v, want exactly one", got)
	}
}

// An approval also refreshes every sibling project (one sharing an opportunity
// with the card's project), once each even when listed twice or when the list
// repeats the card's own project, and one failing project does not stop the
// others or the approval.
func TestTimeCardService_UpdateTimeCard_RefreshesSiblingProjects(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	approved := domain.TimeCardStateApproved
	hours := &recordingProjectHours{
		siblings: []string{"sib-b", testHoursProjectUUID, "sib-a", "sib-b", ""},
		failFor:  map[string]bool{"sib-b": true},
	}
	svc, _ := projectHoursTestService(t, hours)
	if _, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, State: &approved}); err != nil {
		t.Fatalf("approval must succeed: %v", err)
	}
	want := []string{testHoursProjectUUID, "sib-b", "sib-a"}
	if got := hours.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("recomputed = %v, want %v", got, want)
	}
}

// A failed sibling lookup still refreshes the card's own project.
func TestTimeCardService_UpdateTimeCard_SiblingLookupFailureStillRefreshesOwnProject(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	approved := domain.TimeCardStateApproved
	hours := &recordingProjectHours{sibErr: errors.New("lookup failed")}
	svc, _ := projectHoursTestService(t, hours)
	if _, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, State: &approved}); err != nil {
		t.Fatalf("approval must succeed: %v", err)
	}
	if got := hours.calls(); !reflect.DeepEqual(got, []string{testHoursProjectUUID}) {
		t.Errorf("recomputed = %v", got)
	}
}

// Without the optional dependency the service behaves as before.
func TestTimeCardService_UpdateTimeCard_NoProjectHoursRecomputer(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	approved := domain.TimeCardStateApproved
	svc, _ := projectHoursTestService(t, nil)
	if _, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, State: &approved}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestTimeCardService_MultipleApprovers: several approvers pass through to the
// repository as given, repeated ids are dropped (the junction table is unique
// on card+approver, so a repeat would otherwise surface as a 500), the
// submitter anywhere in the list is rejected, and on an edit a nil list stays
// nil (leave unchanged) while an empty list stays empty (clear).
func TestTimeCardService_MultipleApprovers(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	}
	a := "77777777-0000-4000-8000-0000000000a1"
	b := "77777777-0000-4000-8000-0000000000b2"
	c := "77777777-0000-4000-8000-0000000000c3"

	t.Run("create dedupes, keeps order, case-insensitive", func(t *testing.T) {
		var got []string
		repo := &stubTimeCardRepo{
			createTimeCard: func(_ context.Context, r domain.CreateTimeCardRequest, _ string) (domain.TimeCardView, error) {
				got = r.ApproverIDs
				return domain.TimeCardView{}, nil
			},
		}
		req := validCreateTimeCardRequest()
		req.ApproverIDs = []string{a, b, strings.ToUpper(a), c, b}
		if _, err := NewTimeCardService(repo, userRepo).CreateTimeCard(ctx, req); err != nil {
			t.Fatalf("CreateTimeCard: %v", err)
		}
		if want := []string{a, b, c}; !reflect.DeepEqual(got, want) {
			t.Errorf("approvers passed to repo = %v, want %v", got, want)
		}
	})

	t.Run("create rejects the submitter anywhere in the list", func(t *testing.T) {
		repo := &stubTimeCardRepo{
			createTimeCard: func(context.Context, domain.CreateTimeCardRequest, string) (domain.TimeCardView, error) {
				t.Fatal("repository must not be called")
				return domain.TimeCardView{}, nil
			},
		}
		req := validCreateTimeCardRequest()
		req.ApproverIDs = []string{a, testUUID, c}
		if _, err := NewTimeCardService(repo, userRepo).CreateTimeCard(ctx, req); err == nil {
			t.Fatal("expected an error, got nil")
		}
	})

	t.Run("update: nil stays nil, empty stays empty, list is deduped", func(t *testing.T) {
		var got []string
		repo := &stubTimeCardRepo{
			updateTimeCardFields: func(_ context.Context, r domain.UpdateTimeCardRequest, _ string) (domain.TimeCardView, error) {
				got = r.ApproverIDs
				return domain.TimeCardView{}, nil
			},
		}
		svc := NewTimeCardService(repo, userRepo)
		for _, tc := range []struct {
			in, want []string
		}{
			{nil, nil},
			{[]string{}, []string{}},
			{[]string{a, a, b}, []string{a, b}},
		} {
			if _, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, ApproverIDs: tc.in}); err != nil {
				t.Fatalf("UpdateTimeCard(%v): %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) || (got == nil) != (tc.want == nil) {
				t.Errorf("UpdateTimeCard(%v): repo got %#v, want %#v", tc.in, got, tc.want)
			}
		}
	})
}
