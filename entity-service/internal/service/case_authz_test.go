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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

var (
	// A registered contact of the case's project: scoped to its projects.
	customerSideScope = AccessScope{Unrestricted: false, ProjectIDs: []string{"6fa0b42d-1bfa-a694-a002-c9d3604bcb77"}}
	internalScope     = AccessScope{Unrestricted: true}
	// A user with both an internal and a customer record.
	mixedIdentityScope = AccessScope{Unrestricted: false, HasInternalAccess: true}
)

func isForbidden(err error) bool {
	var f *apierror.ForbiddenError
	return errors.As(err, &f)
}

// authzCaseService builds a caseService whose repository fails the test on any
// write the field rules should have stopped, and answers the writes a
// customer-side field is allowed to reach.
func authzCaseService(t *testing.T, scope AccessScope) (*caseService, *int) {
	t.Helper()
	writes := 0
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{}, nil
		},
		updateCaseFields: func(context.Context, domain.UpdateCaseRequest, string, string) (time.Time, error) {
			writes++
			return time.Now(), nil
		},
		updateCase: func(context.Context, domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			writes++
			return domain.Case{}, nil, nil
		},
		updateCaseAssignee: func(context.Context, string, *string, string) (time.Time, bool, error) {
			writes++
			return time.Now(), true, nil
		},
	}
	users := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "u-1", Email: email}, nil
	}}
	return NewCaseService(repo, users, nil, stubAccess{scope: scope}, nil).(*caseService), &writes
}

func TestCaseUpdateFieldRules_CustomerSideRefusedForEachInternalOnlyField(t *testing.T) {
	const caseID = testDeploymentUUID
	yes := true
	sev := domain.CaseSeverityMedium
	ws := domain.CaseWorkState("in_progress")
	assignee := []byte(`"jane.doe@example.com"`)
	parent := "33333333-3333-3333-3333-333333333333"
	eta := "2026-10-01"
	hold := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	related := "44444444-4444-4444-4444-444444444444"

	cases := []struct {
		name  string
		req   domain.UpdateCaseRequest
		field string
	}{
		{"severity", domain.UpdateCaseRequest{ID: caseID, Severity: &sev}, "severity"},
		{"workState", domain.UpdateCaseRequest{ID: caseID, WorkState: &ws}, "workState"},
		{"assignee", domain.UpdateCaseRequest{ID: caseID, AssigneeEmail: assignee}, "assigneeEmail"},
		{"parent", domain.UpdateCaseRequest{ID: caseID, ParentID: &parent}, "parentId"},
		{"acknowledge", domain.UpdateCaseRequest{ID: caseID, Acknowledge: &yes}, "acknowledge"},
		{"markFixIssued", domain.UpdateCaseRequest{ID: caseID, MarkFixIssued: &yes}, "markFixIssued"},
		{"bestCaseFixEta", domain.UpdateCaseRequest{ID: caseID, BestCaseFixEta: &eta}, "bestCaseFixEta"},
		{"mostLikelyFixEta", domain.UpdateCaseRequest{ID: caseID, MostLikelyFixEta: &eta}, "mostLikelyFixEta"},
		{"worstCaseFixEta", domain.UpdateCaseRequest{ID: caseID, WorstCaseFixEta: &eta}, "worstCaseFixEta"},
		{"relatedCase", domain.UpdateCaseRequest{ID: caseID, RelatedCaseID: &related}, "relatedCaseId"},
		{"workaround", domain.UpdateCaseRequest{ID: caseID, WorkaroundProvided: &yes}, "workaroundProvided"},
		{"autocloseHold", domain.UpdateCaseRequest{ID: caseID, AutocloseHoldUntil: &hold}, "autocloseHoldUntil"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, writes := authzCaseService(t, customerSideScope)
			_, err := svc.UpdateCase(context.Background(), tc.req)
			if !isForbidden(err) {
				t.Fatalf("want ForbiddenError, got %v", err)
			}
			if got := internalOnlyCaseUpdateFields(tc.req); len(got) != 1 || got[0] != tc.field {
				t.Errorf("rule table named %v, want [%s]", got, tc.field)
			}
			if *writes != 0 {
				t.Errorf("repository was written %d time(s) for a refused request", *writes)
			}
		})
	}
}

func TestCaseUpdateFieldRules_InternalCallersUnaffected(t *testing.T) {
	eta := "2026-10-01"
	subject := "A subject"
	for name, scope := range map[string]AccessScope{"unrestricted": internalScope, "mixed identity": mixedIdentityScope} {
		t.Run(name, func(t *testing.T) {
			svc, writes := authzCaseService(t, scope)
			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
			if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, BestCaseFixEta: &eta, Subject: &subject}); err != nil {
				t.Fatalf("internal caller refused: %v", err)
			}
			if *writes != 1 {
				t.Errorf("writes = %d, want 1", *writes)
			}
		})
	}
}

// A customer-side caller keeps every field the customer portal sends: the
// subject, description and deployment fields, and the state move to closed.
func TestCaseUpdateFieldRules_CustomerSideKeepsItsOwnFields(t *testing.T) {
	subject := "A subject"
	description := "A description"
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	t.Run("subject and description", func(t *testing.T) {
		svc, writes := authzCaseService(t, customerSideScope)
		if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, Subject: &subject, Description: &description}); err != nil {
			t.Fatalf("customer-side content update refused: %v", err)
		}
		if *writes != 1 {
			t.Errorf("writes = %d, want 1", *writes)
		}
	})

	t.Run("state closed", func(t *testing.T) {
		svc, writes := authzCaseService(t, customerSideScope)
		open := domain.CaseStateWorkInProgress
		closed := domain.CaseStateClosed
		svc.repo.(*stubCaseRepo).getCaseByID = func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{State: &open}, nil
		}
		if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}); err != nil {
			t.Fatalf("customer-side close refused: %v", err)
		}
		if *writes != 1 {
			t.Errorf("writes = %d, want 1", *writes)
		}
	})
}

// Non-customer states are refused by the transition table, which this change
// leaves in place: a customer-side caller cannot move a case to an
// engineer-side state.
func TestCaseUpdateFieldRules_CustomerSideCannotMoveToEngineerStates(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	for _, to := range []domain.CaseState{domain.CaseStateOpen, domain.CaseStateWorkInProgress, domain.CaseStateAwaitingInfo, domain.CaseStateSolutionProposed} {
		t.Run(string(to), func(t *testing.T) {
			svc, writes := authzCaseService(t, customerSideScope)
			from := domain.CaseStateWaitingOnWSO2
			svc.repo.(*stubCaseRepo).getCaseByID = func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
				return domain.CaseView{State: &from}, nil
			}
			state := to
			_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &state})
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("want the transition table's ValidationError, got %v", err)
			}
			if *writes != 0 {
				t.Errorf("writes = %d, want 0", *writes)
			}
		})
	}
}

func TestCaseUpdateFieldRules_WatchersFromACustomerSide(t *testing.T) {
	const staffID = "00000000-0000-0000-0000-000000000001"
	staff := domain.UserDetail{UserType: domain.UserTypeInternal, Email: "staff.member@example.com"}
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "actor@example.com"))
	ids := []string{staffID}

	t.Run("replace list: staff who is not a contact is refused", func(t *testing.T) {
		svc, written := watchListTestService("", staff)
		svc.(*caseService).access = stubAccess{scope: customerSideScope}
		_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids})
		var ve *apierror.ValidationError
		if !asValidationError(err, &ve) {
			t.Fatalf("want ValidationError, got %v", err)
		}
		if *written {
			t.Error("watch list was written")
		}
	})

	t.Run("delta: staff who is not a contact is refused", func(t *testing.T) {
		svc, _ := watchListTestService("", staff)
		svc.(*caseService).access = stubAccess{scope: customerSideScope}
		_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, AddWatchers: ids})
		var ve *apierror.ValidationError
		if !asValidationError(err, &ve) {
			t.Fatalf("want ValidationError, got %v", err)
		}
	})

	t.Run("a registered contact is accepted", func(t *testing.T) {
		svc, written := watchListTestService("REGISTERED", domain.UserDetail{})
		svc.(*caseService).access = stubAccess{scope: customerSideScope}
		svc.(*caseService).userRepo = stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testDeploymentUUID, Email: "actor@example.com"}, nil
		}}
		if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids}); err != nil {
			t.Fatalf("registered contact refused: %v", err)
		}
		if !*written {
			t.Error("watch list was not written")
		}
	})

	t.Run("an internal caller can still add staff", func(t *testing.T) {
		svc, written := watchListTestService("", staff)
		svc.(*caseService).access = stubAccess{scope: internalScope}
		if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids}); err != nil {
			t.Fatalf("internal caller refused: %v", err)
		}
		if !*written {
			t.Error("watch list was not written")
		}
	})
}

func TestCaseComments_NonPublicTypesNeedAnInternalCaller(t *testing.T) {
	const caseID = "55555555-5555-5555-5555-555555555555"
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	for _, typ := range []domain.CommentType{domain.CommentTypeWorkNote, domain.CommentTypeActivity} {
		t.Run("customer side "+string(typ), func(t *testing.T) {
			written := false
			svc := &caseService{
				repo: &stubCaseRepo{createCaseComment: func(context.Context, domain.CreateCaseCommentRequest, *time.Time) (domain.CaseComment, error) {
					written = true
					return domain.CaseComment{}, nil
				}},
				userRepo: actorUserRepo(t),
				access:   stubAccess{scope: customerSideScope},
			}
			_, err := svc.CreateCaseComment(ctx, domain.CreateCaseCommentRequest{CaseID: caseID, Type: typ, Content: "text"})
			if !isForbidden(err) {
				t.Fatalf("want ForbiddenError, got %v", err)
			}
			if written {
				t.Error("comment was written")
			}
		})
	}

	t.Run("customer side public comment is allowed", func(t *testing.T) {
		svc := &caseService{
			repo: &stubCaseRepo{
				createCaseComment: func(context.Context, domain.CreateCaseCommentRequest, *time.Time) (domain.CaseComment, error) {
					return domain.CaseComment{ID: "c-1"}, nil
				},
				// A customer reply reads the case to decide a state change.
				getCaseByID: func(_ context.Context, id string, _ repository.SearchScope) (domain.CaseView, error) {
					return domain.CaseView{ID: id}, nil
				},
			},
			userRepo: actorUserRepo(t),
			access:   stubAccess{scope: customerSideScope},
		}
		if _, err := svc.CreateCaseComment(ctx, domain.CreateCaseCommentRequest{CaseID: caseID, Type: domain.CommentTypeComment, Content: "text"}); err != nil {
			t.Fatalf("public comment refused: %v", err)
		}
	})

	t.Run("internal work note is allowed", func(t *testing.T) {
		svc := &caseService{
			repo: &stubCaseRepo{createCaseComment: func(context.Context, domain.CreateCaseCommentRequest, *time.Time) (domain.CaseComment, error) {
				return domain.CaseComment{ID: "c-1"}, nil
			}},
			userRepo: actorUserRepo(t),
			access:   stubAccess{scope: internalScope},
		}
		if _, err := svc.CreateCaseComment(ctx, domain.CreateCaseCommentRequest{CaseID: caseID, Type: domain.CommentTypeWorkNote, Content: "text"}); err != nil {
			t.Fatalf("internal work note refused: %v", err)
		}
	})
}

func TestCaseTags_NeedAnInternalCaller(t *testing.T) {
	const caseID = "55555555-5555-5555-5555-555555555555"
	const tagID = "66666666-6666-6666-6666-666666666666"
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	newSvc := func(scope AccessScope, calls *int) *caseService {
		return &caseService{
			repo: &stubCaseRepo{
				addCaseTag: func(context.Context, string, string, string) (domain.Tag, error) {
					*calls++
					return domain.Tag{}, nil
				},
				removeCaseTag: func(context.Context, string, string, string) error {
					*calls++
					return nil
				},
			},
			userRepo: actorUserRepo(t),
			access:   stubAccess{scope: scope},
		}
	}

	var calls int
	if _, err := newSvc(customerSideScope, &calls).AddCaseTag(ctx, caseID, "label"); !isForbidden(err) {
		t.Errorf("customer-side AddCaseTag: want ForbiddenError, got %v", err)
	}
	if err := newSvc(customerSideScope, &calls).RemoveCaseTag(ctx, caseID, tagID); !isForbidden(err) {
		t.Errorf("customer-side RemoveCaseTag: want ForbiddenError, got %v", err)
	}
	if calls != 0 {
		t.Errorf("repository reached %d time(s) for refused tag edits", calls)
	}
	if _, err := newSvc(internalScope, &calls).AddCaseTag(ctx, caseID, "label"); err != nil {
		t.Errorf("internal AddCaseTag: %v", err)
	}
	if err := newSvc(internalScope, &calls).RemoveCaseTag(ctx, caseID, tagID); err != nil {
		t.Errorf("internal RemoveCaseTag: %v", err)
	}
	if calls != 2 {
		t.Errorf("repository calls = %d, want 2", calls)
	}
	// The service's own bookkeeping writes use the *As variants, which are not
	// gated: they act for the service, not for the signed-in caller.
	calls = 0
	if _, err := newSvc(customerSideScope, &calls).AddCaseTagAs(ctx, caseID, "label", "system@example.com"); err != nil {
		t.Errorf("AddCaseTagAs must not be gated by the caller's scope: %v", err)
	}
}

func TestCaseReads_WorkNotesAbsentForCustomerSidePresentForInternal(t *testing.T) {
	const caseID = "55555555-5555-5555-5555-555555555555"
	workNote := domain.CommentTypeWorkNote
	public := domain.CommentTypeComment
	history := domain.CommentTypeActivity

	t.Run("comments", func(t *testing.T) {
		var sawExclude bool
		rows := func(_ context.Context, req domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error) {
			sawExclude = req.ExcludeWorkNotes
			if req.ExcludeWorkNotes {
				return []domain.CaseComment{{ID: "1", Type: public}, {ID: "3", Type: history}}, 2, nil
			}
			return []domain.CaseComment{
				{ID: "1", Type: public},
				{ID: "2", Type: workNote},
				{ID: "3", Type: history},
			}, 3, nil
		}
		svc := &caseService{repo: &stubCaseRepo{searchCaseComments: rows}, access: stubAccess{scope: customerSideScope}}
		resp, err := svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{CaseID: caseID})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Comments) != 2 || resp.Total != 2 {
			t.Fatalf("customer side saw %d comments (total %d), want 2", len(resp.Comments), resp.Total)
		}
		for _, c := range resp.Comments {
			if c.Type == workNote {
				t.Error("work note served to a customer-side caller")
			}
		}
		if !sawExclude {
			t.Error("the work note exclusion was not passed to the repository for a customer-side caller")
		}

		svc.access = stubAccess{scope: internalScope}
		resp, err = svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{CaseID: caseID})
		if err != nil || len(resp.Comments) != 3 {
			t.Fatalf("internal caller: %d comments, err %v; want 3", len(resp.Comments), err)
		}
		if sawExclude {
			t.Error("the work note exclusion was passed for an internal caller")
		}
	})

	t.Run("comments: defence filter leaves total as the repository reported it", func(t *testing.T) {
		// A repository that ignored the exclusion: the page is filtered, the
		// total is not adjusted page-locally.
		rows := func(context.Context, domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error) {
			return []domain.CaseComment{{ID: "1", Type: public}, {ID: "2", Type: workNote}}, 7, nil
		}
		svc := &caseService{repo: &stubCaseRepo{searchCaseComments: rows}, access: stubAccess{scope: customerSideScope}}
		resp, err := svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{CaseID: caseID})
		if err != nil || len(resp.Comments) != 1 || resp.Total != 7 {
			t.Fatalf("got %d comments, total %d, err %v; want 1, 7", len(resp.Comments), resp.Total, err)
		}
	})

	t.Run("comments filtered to work notes", func(t *testing.T) {
		svc := &caseService{repo: &stubCaseRepo{}, access: stubAccess{scope: customerSideScope}}
		_, err := svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{CaseID: caseID, Filters: &domain.CommentFilters{Type: &workNote}})
		if !isForbidden(err) {
			t.Fatalf("want ForbiddenError, got %v", err)
		}
	})

	t.Run("activity", func(t *testing.T) {
		var sawExclude bool
		feed := func(_ context.Context, req domain.SearchCaseActivitiesRequest) ([]domain.CaseActivity, int, error) {
			sawExclude = req.ExcludeWorkNotes != nil && *req.ExcludeWorkNotes
			return []domain.CaseActivity{
				{Type: domain.ActivityTypeComment, CommentType: &public},
				{Type: domain.ActivityTypeComment, CommentType: &workNote},
				{Type: domain.ActivityTypeComment, CommentType: &history},
				{Type: domain.ActivityTypeFieldChange},
			}, 4, nil
		}
		svc := &caseService{repo: &stubCaseRepo{searchCaseActivities: feed}, access: stubAccess{scope: customerSideScope}}
		resp, err := svc.SearchCaseActivities(context.Background(), domain.SearchCaseActivitiesRequest{CaseID: caseID})
		if err != nil {
			t.Fatal(err)
		}
		if !sawExclude {
			t.Error("the query was not asked to leave work notes out")
		}
		if len(resp.Activity) != 3 || resp.Total != 3 {
			t.Fatalf("customer side saw %d entries (total %d), want 3", len(resp.Activity), resp.Total)
		}
		for _, a := range resp.Activity {
			if a.CommentType != nil && *a.CommentType == workNote {
				t.Error("work note served to a customer-side caller")
			}
		}

		sawExclude = false
		svc.access = stubAccess{scope: internalScope}
		resp, err = svc.SearchCaseActivities(context.Background(), domain.SearchCaseActivitiesRequest{CaseID: caseID})
		if err != nil || len(resp.Activity) != 4 || sawExclude {
			t.Fatalf("internal caller: %d entries, exclude=%v, err %v; want 4, false", len(resp.Activity), sawExclude, err)
		}
	})
}

func TestCommentService_WorkNotes(t *testing.T) {
	const refID = "55555555-5555-5555-5555-555555555555"
	workNote := commentTypeToEnum[domain.CommentTypeWorkNote]
	public := commentTypeToEnum[domain.CommentTypeComment]
	jane := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	users := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
		getUserRoles: func(context.Context, string) ([]string, error) { return nil, nil },
	}
	withScope := func(scope *AccessScope) context.Context {
		if scope == nil {
			return jane
		}
		return repository.WithCallerIdentity(jane, *scope)
	}
	list := &stubCommentRepo{searchComments: func(_ context.Context, _ string, _ domain.ReferenceType, _ *string, _, excludeWorkNotes bool, _ domain.Pagination) ([]repository.CommentRow, int, error) {
		if excludeWorkNotes {
			return []repository.CommentRow{{ID: "1", Type: &public}}, 1, nil
		}
		return []repository.CommentRow{{ID: "1", Type: &public}, {ID: "2", Type: &workNote}}, 2, nil
	}}

	for name, tc := range map[string]struct {
		scope *AccessScope
		want  int
	}{
		"customer side":                {&customerSideScope, 1},
		"internal":                     {&internalScope, 2},
		"no caller placed on request":  {nil, 1},
		"mixed identity with internal": {&mixedIdentityScope, 2},
	} {
		t.Run("read "+name, func(t *testing.T) {
			svc := NewCommentService(list, users)
			resp, err := svc.SearchComments(withScope(tc.scope), domain.SearchCommentsRequest{ReferenceID: refID, ReferenceType: domain.ReferenceTypeCase})
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.Comments) != tc.want || resp.Total != tc.want {
				t.Fatalf("got %d comments (total %d), want %d", len(resp.Comments), resp.Total, tc.want)
			}
		})
	}

	t.Run("read passes the work note exclusion down and leaves total alone", func(t *testing.T) {
		var gotExclude bool
		repo := &stubCommentRepo{searchComments: func(_ context.Context, _ string, _ domain.ReferenceType, _ *string, _, excludeWorkNotes bool, _ domain.Pagination) ([]repository.CommentRow, int, error) {
			gotExclude = excludeWorkNotes
			// A repository that ignored the exclusion, with more rows on other pages.
			return []repository.CommentRow{{ID: "1", Type: &public}, {ID: "2", Type: &workNote}}, 9, nil
		}}
		svc := NewCommentService(repo, users)
		resp, err := svc.SearchComments(withScope(&customerSideScope), domain.SearchCommentsRequest{ReferenceID: refID, ReferenceType: domain.ReferenceTypeCase})
		if err != nil || !gotExclude || len(resp.Comments) != 1 || resp.Total != 9 {
			t.Fatalf("exclude=%v comments=%d total=%d err=%v; want true, 1, 9", gotExclude, len(resp.Comments), resp.Total, err)
		}
	})

	t.Run("read of the work note type is refused for a customer side", func(t *testing.T) {
		svc := NewCommentService(list, users)
		wn := domain.CommentTypeWorkNote
		_, err := svc.SearchComments(withScope(&customerSideScope), domain.SearchCommentsRequest{ReferenceID: refID, ReferenceType: domain.ReferenceTypeCase, Filters: &domain.CommentFilters{Type: &wn}})
		if !isForbidden(err) {
			t.Fatalf("want ForbiddenError, got %v", err)
		}
	})

	create := &stubCommentRepo{createComment: func(_ context.Context, _ string, _ domain.ReferenceType, _, _, by string) (repository.CommentRow, error) {
		return repository.CommentRow{ID: "c-1", WorkItemID: refID, CreatedBy: by}, nil
	}}
	req := func(typ domain.CommentType) domain.CreateCommentRequest {
		return domain.CreateCommentRequest{ReferenceID: refID, ReferenceType: domain.ReferenceTypeCase, Type: typ, Content: "text"}
	}
	t.Run("work note write refused for a customer side", func(t *testing.T) {
		_, err := NewCommentService(create, users).CreateComment(withScope(&customerSideScope), req(domain.CommentTypeWorkNote))
		if !isForbidden(err) {
			t.Fatalf("want ForbiddenError, got %v", err)
		}
	})
	t.Run("work note write refused when no caller is placed", func(t *testing.T) {
		_, err := NewCommentService(create, users).CreateComment(withScope(nil), req(domain.CommentTypeWorkNote))
		if !isForbidden(err) {
			t.Fatalf("want ForbiddenError, got %v", err)
		}
	})
	t.Run("work note write allowed for an internal caller", func(t *testing.T) {
		if _, err := NewCommentService(create, users).CreateComment(withScope(&internalScope), req(domain.CommentTypeWorkNote)); err != nil {
			t.Fatalf("internal work note refused: %v", err)
		}
	})
	t.Run("public comment allowed for a customer side", func(t *testing.T) {
		if _, err := NewCommentService(create, users).CreateComment(withScope(&customerSideScope), req(domain.CommentTypeComment)); err != nil {
			t.Fatalf("public comment refused: %v", err)
		}
	})
}

func TestProjectUpdateFieldRules(t *testing.T) {
	const projectID = "11111111-1111-1111-1111-111111111111"
	s := "OPEN"
	date := "2026-01-01"
	yes := true
	raw := []byte(`{"a":1}`)
	internalOnly := map[string]domain.ProjectUpdateRequest{
		"endDateClosureState":             {EndDateClosureState: &s},
		"invoiceDueDateClosureState":      {InvoiceDueDateClosureState: &s},
		"complianceViolationClosureState": {ComplianceViolationClosureState: &s},
		"closureState":                    {ClosureState: &s},
		"suspensionProcessState":          {SuspensionProcessState: raw},
		"suspensionProcessOverridden":     {SuspensionProcessOverridden: &yes},
		"onboardingStatus":                {OnboardingStatus: &s},
		"onboardingStartDate":             {OnboardingStartDate: &date},
	}
	customerScope := AccessScope{ProjectIDs: []string{projectID}}
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	for name, req := range internalOnly {
		t.Run("customer side refused "+name, func(t *testing.T) {
			repo := &stubProjectUpdateRepo{}
			svc := NewProjectUpdateService(repo, testProjectUserRepo(), stubAccess{scope: customerScope})
			_, err := svc.UpdateProject(ctx, projectID, req)
			if !isForbidden(err) || repo.called {
				t.Fatalf("err = %v, repo.called = %v; want ForbiddenError and no write", err, repo.called)
			}
		})
		t.Run("internal allowed "+name, func(t *testing.T) {
			repo := &stubProjectUpdateRepo{}
			svc := NewProjectUpdateService(repo, testProjectUserRepo(), stubAccess{scope: internalScope})
			// An invalid date or owner is a 400 from the repository layer's own
			// validation in some of these; what matters here is that the field
			// rule does not refuse.
			if _, err := svc.UpdateProject(ctx, projectID, req); isForbidden(err) {
				t.Fatalf("internal caller refused: %v", err)
			}
		})
	}

	// What the customer portal sends for a project's own settings.
	for name, req := range map[string]domain.ProjectUpdateRequest{
		"hasAgent":            {HasAgent: &yes},
		"hasKbReferences":     {HasKbReferences: &yes},
		"verificationEnabled": {VerificationEnabled: &yes},
	} {
		t.Run("customer side allowed "+name, func(t *testing.T) {
			repo := &stubProjectUpdateRepo{}
			svc := NewProjectUpdateService(repo, testProjectUserRepo(), stubAccess{scope: customerScope})
			if _, err := svc.UpdateProject(ctx, projectID, req); err != nil || !repo.called {
				t.Fatalf("err = %v, repo.called = %v; want the write to go through", err, repo.called)
			}
		})
	}
}

// A customer-side caller who escalates their own case still gets the system
// work note recorded: it is the service's own bookkeeping write, not the
// caller's, so the caller-facing comment rule does not apply to it.
func TestCaseEscalation_CustomerSideCallerStillGetsSystemWorkNote(t *testing.T) {
	var systemNotes []domain.CreateCaseCommentRequest
	caseSvc := &caseService{
		repo: &stubCaseRepo{
			createCaseCommentAsSystem: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
				systemNotes = append(systemNotes, req)
				return domain.CaseComment{ID: "c-1", Type: req.Type}, nil
			},
		},
		userRepo: actorUserRepo(t),
		access:   stubAccess{scope: customerSideScope},
	}
	svc := NewCaseEscalationService(&recordingEscalations{}, caseSvc)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	if _, err := svc.CreateCaseEscalation(ctx, workNoteTestCaseID, nil, nil); err != nil {
		t.Fatalf("CreateCaseEscalation: %v", err)
	}
	if len(systemNotes) != 1 || systemNotes[0].Type != domain.CommentTypeWorkNote || systemNotes[0].CaseID != workNoteTestCaseID {
		t.Fatalf("system work note not written for a customer-side caller: %+v", systemNotes)
	}
}

// Editing and deleting a comment is not something a customer-side caller does
// (the customer portal has no such call and the routes are internal only), so
// the service refuses it for work notes and for another user's comment alike.
func TestCommentService_EditAndDeleteNeedAnInternalCaller(t *testing.T) {
	const id = "55555555-5555-5555-5555-555555555555"
	workNote := commentTypeToEnum[domain.CommentTypeWorkNote]
	public := commentTypeToEnum[domain.CommentTypeComment]
	jane := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	users := stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
	}}
	writes := 0
	repo := &stubCommentRepo{
		getCommentByID: func(context.Context, string) (repository.CommentRow, error) {
			return repository.CommentRow{ID: id, Type: &workNote, CreatedBy: "someone.else@example.com"}, nil
		},
		updateComment: func(context.Context, string, string, string) (repository.CommentRow, error) {
			writes++
			return repository.CommentRow{ID: id, Type: &public}, nil
		},
		softDeleteComment: func(context.Context, string, string) error {
			writes++
			return nil
		},
	}
	svc := NewCommentService(repo, users)

	for name, ctx := range map[string]context.Context{
		"customer side":  repository.WithCallerIdentity(jane, customerSideScope),
		"no caller seen": jane,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := svc.UpdateComment(ctx, domain.UpdateCommentRequest{ID: id, Content: "edited"}); !isForbidden(err) {
				t.Errorf("UpdateComment: want ForbiddenError, got %v", err)
			}
			if err := svc.DeleteComment(ctx, id); !isForbidden(err) {
				t.Errorf("DeleteComment: want ForbiddenError, got %v", err)
			}
		})
	}
	if writes != 0 {
		t.Fatalf("repository written %d time(s) for refused requests", writes)
	}

	internalCtx := repository.WithCallerIdentity(jane, internalScope)
	if _, err := svc.UpdateComment(internalCtx, domain.UpdateCommentRequest{ID: id, Content: "edited"}); err != nil {
		t.Errorf("internal UpdateComment: %v", err)
	}
	if err := svc.DeleteComment(internalCtx, id); err != nil {
		t.Errorf("internal DeleteComment: %v", err)
	}
	if writes != 2 {
		t.Errorf("internal writes = %d, want 2", writes)
	}
}

// TestValidateWatchList_ScopeLookupFailureIsReturned pins that a failed scope
// lookup on this write path is reported as itself, not as the misleading
// "not a registered contact" 400 a customer-side downgrade would give, and that
// the no-op path does not resolve the scope at all.
func TestValidateWatchList_ScopeLookupFailureIsReturned(t *testing.T) {
	const projectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	cv := domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}}
	lookupErr := &apierror.ServiceUnavailableError{Msg: "access lookup unavailable"}
	svc := &caseService{access: stubAccess{err: lookupErr}}

	err := svc.validateWatchListProjectMembership(context.Background(), cv, []string{"11111111-1111-1111-1111-111111111111"})
	var unavailable *apierror.ServiceUnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("want the ServiceUnavailableError from the lookup, got %v", err)
	}

	if err := svc.validateWatchListProjectMembership(context.Background(), cv, nil); err != nil {
		t.Fatalf("an empty list must not resolve the scope, got %v", err)
	}
}
