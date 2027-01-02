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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// commentPayloadFor creates a public comment as engineer@example.com and returns
// the published case.comment_added payload.
func commentPayloadFor(t *testing.T, viaAs bool, repoSetup func(*stubCaseRepo), userLookup func(context.Context, string) (domain.User, error)) events.CommentAddedPayload {
	t.Helper()
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", Subject: "s",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
	}
	repoSetup(repo)
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, stubUserRepo{getUserByEmail: userLookup}, publisher, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Looking into it"}
	var err error
	if viaAs {
		// The M2M path writes the comment as an email with no user row behind it.
		_, err = svc.CreateCaseCommentAs(context.Background(), req, "bot@example.com")
	} else {
		_, err = svc.CreateCaseComment(ctx, req)
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	call, ok := findPublishCall(publisher.calls, events.TypeCommentAdded)
	if !ok {
		t.Fatalf("case.comment_added was not published: %v", publishedTypes(publisher.calls))
	}
	var payload events.CommentAddedPayload
	if err := json.Unmarshal(call.payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload
}

func knownUser(context.Context, string) (domain.User, error) {
	return domain.User{ID: "user-1", Email: "engineer@example.com", FirstName: "Jane", LastName: "Engineer"}, nil
}

func TestCommentAdded_AuthorIsProjectContact(t *testing.T) {
	for name, c := range map[string]struct {
		contact bool
	}{"a registered contact is a customer": {true}, "anyone else is not": {false}} {
		t.Run(name, func(t *testing.T) {
			var askedProject, askedUser string
			p := commentPayloadFor(t, false, func(r *stubCaseRepo) {
				r.isProjectContact = func(_ context.Context, projectID, email string) (bool, error) {
					askedProject, askedUser = projectID, email
					return c.contact, nil
				}
			}, knownUser)
			if p.AuthorIsProjectContact == nil || *p.AuthorIsProjectContact != c.contact {
				t.Errorf("AuthorIsProjectContact = %v, want %v", p.AuthorIsProjectContact, c.contact)
			}
			if askedProject != "proj-1" || askedUser != "engineer@example.com" {
				t.Errorf("asked about project %q email %q, want the case's project and the author's email", askedProject, askedUser)
			}
		})
	}
}

// When it cannot be decided the flag is left out, so the email service falls back and
// never labels someone as support on a guess.
func TestCommentAdded_AuthorIsProjectContactUnknown(t *testing.T) {
	t.Run("the author's email does not resolve to a user", func(t *testing.T) {
		p := commentPayloadFor(t, true, func(*stubCaseRepo) {}, func(context.Context, string) (domain.User, error) {
			return domain.User{}, errors.New("no such user")
		})
		if p.AuthorIsProjectContact != nil {
			t.Errorf("AuthorIsProjectContact = %v, want absent", *p.AuthorIsProjectContact)
		}
	})
	t.Run("the contact lookup fails", func(t *testing.T) {
		p := commentPayloadFor(t, false, func(r *stubCaseRepo) {
			r.isProjectContact = func(context.Context, string, string) (bool, error) { return false, errors.New("db down") }
		}, knownUser)
		if p.AuthorIsProjectContact != nil {
			t.Errorf("AuthorIsProjectContact = %v, want absent", *p.AuthorIsProjectContact)
		}
	})
}

func TestStatusChanged_ClosedByName(t *testing.T) {
	closed, working := domain.CaseStateClosed, domain.CaseStateWaitingOnWSO2
	run := func(t *testing.T, ctx context.Context, state domain.CaseState, lookup func(context.Context, string) (domain.User, error)) events.StatusChangedPayload {
		t.Helper()
		f := newAnnouncementEventFixture(t, "GENERAL", nil)
		svc := NewCaseService(f.repo, stubUserRepo{getUserByEmail: lookup}, f.publisher, alwaysUnrestrictedAccess{}, nil)
		if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &state}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		call, ok := findPublishCall(f.publisher.calls, events.TypeStatusChanged)
		if !ok {
			t.Fatalf("case.status_changed was not published: %v", publishedTypes(f.publisher.calls))
		}
		var p events.StatusChangedPayload
		if err := json.Unmarshal(call.payload, &p); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		return p
	}
	person := ContextForTest(t)

	t.Run("a person who closes it is named", func(t *testing.T) {
		if p := run(t, person, closed, knownUser); p.ClosedByName != "Jane Engineer" {
			t.Errorf("ClosedByName = %q, want %q", p.ClosedByName, "Jane Engineer")
		}
	})
	t.Run("the auto-closure workflow is the system", func(t *testing.T) {
		ctx := withAutoclosureActor(context.Background(), "system@example.com")
		if p := run(t, ctx, closed, knownUser); p.ClosedByName != "System" {
			t.Errorf("ClosedByName = %q, want System", p.ClosedByName)
		}
	})
	t.Run("another system process is the system", func(t *testing.T) {
		ctx := withSystemActor(context.Background(), "some-service")
		if p := run(t, ctx, closed, knownUser); p.ClosedByName != "System" {
			t.Errorf("ClosedByName = %q, want System", p.ClosedByName)
		}
	})
	t.Run("nobody known means nobody is named", func(t *testing.T) {
		if p := run(t, context.Background(), closed, knownUser); p.ClosedByName != "" {
			t.Errorf("ClosedByName = %q, want none", p.ClosedByName)
		}
	})
	t.Run("a person with no name on record is not named", func(t *testing.T) {
		nameless := func(context.Context, string) (domain.User, error) {
			return domain.User{ID: "u", Email: "x@example.com"}, nil
		}
		if p := run(t, person, closed, nameless); p.ClosedByName != "" {
			t.Errorf("ClosedByName = %q, want none", p.ClosedByName)
		}
	})
	// Who is the support team: a known person who is not a contact of the project.
	t.Run("a person who is not a contact is the support team", func(t *testing.T) {
		p := run(t, person, closed, knownUser)
		if !p.ClosedByIsSupport {
			t.Error("ClosedByIsSupport = false, want true for a closer who is not a contact")
		}
	})
	t.Run("a customer who closes their own case is not the support team", func(t *testing.T) {
		contact := newAnnouncementEventFixture(t, "GENERAL", nil)
		contact.repo.isProjectContact = func(context.Context, string, string) (bool, error) { return true, nil }
		svc := NewCaseService(contact.repo, stubUserRepo{getUserByEmail: knownUser}, contact.publisher, alwaysUnrestrictedAccess{}, nil)
		if _, err := svc.UpdateCase(person, domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		call, _ := findPublishCall(contact.publisher.calls, events.TypeStatusChanged)
		var p events.StatusChangedPayload
		_ = json.Unmarshal(call.payload, &p)
		if p.ClosedByName != "Jane Engineer" || p.ClosedByIsSupport {
			t.Errorf("got name %q support %v, want the customer's name and not support", p.ClosedByName, p.ClosedByIsSupport)
		}
	})
	t.Run("the system is not labelled as the support team", func(t *testing.T) {
		ctx := withAutoclosureActor(context.Background(), "system@example.com")
		if p := run(t, ctx, closed, knownUser); p.ClosedByIsSupport {
			t.Error("ClosedByIsSupport = true for the system")
		}
	})
	// Two requests can both read the case as open; the one that lost the race finds it
	// already closed under the row lock and must not be named as the closer.
	t.Run("a closer who lost a race is not named", func(t *testing.T) {
		f := newAnnouncementEventFixture(t, "GENERAL", nil)
		alreadyClosed := domain.CaseStateClosed
		f.repo.updateCasePrev = func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, *domain.CaseState, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, &alreadyClosed, nil
		}
		svc := NewCaseService(f.repo, stubUserRepo{getUserByEmail: knownUser}, f.publisher, alwaysUnrestrictedAccess{}, nil)
		if _, err := svc.UpdateCase(person, domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		call, _ := findPublishCall(f.publisher.calls, events.TypeStatusChanged)
		var p events.StatusChangedPayload
		_ = json.Unmarshal(call.payload, &p)
		if p.ClosedByName != "" || p.ClosedByIsSupport {
			t.Errorf("got name %q support %v, want nobody named", p.ClosedByName, p.ClosedByIsSupport)
		}
	})
	t.Run("only a closing names anyone", func(t *testing.T) {
		if p := run(t, person, working, knownUser); p.ClosedByName != "" {
			t.Errorf("ClosedByName = %q, want none for a change that is not a close", p.ClosedByName)
		}
	})
}

// ContextForTest is a context carrying a signed-in user's token.
func ContextForTest(t *testing.T) context.Context {
	t.Helper()
	return contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com"))
}
