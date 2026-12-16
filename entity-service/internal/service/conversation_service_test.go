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
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	testConversationID        = "22222222-0000-4000-8000-000000000003"
	testConversationProjectID = "22222222-0000-4000-8000-000000000004"
)

// stubConversationRepo is a minimal repository.ConversationRepository whose
// unconfigured methods panic if called -- same convention as
// stubCallRequestRepo.
type stubConversationRepo struct {
	searchConversations func(ctx context.Context, req domain.SearchConversationsRequest, callerEmail string) ([]domain.SearchConversationView, int, error)
	updateConversation  func(ctx context.Context, id string, state domain.ConversationState, actorEmail string) (domain.UpdatedConversation, error)
	createConversation  func(ctx context.Context, in repository.CreateConversationInput) (domain.CreatedConversation, error)
}

func (s *stubConversationRepo) SearchConversations(ctx context.Context, req domain.SearchConversationsRequest, callerEmail string) ([]domain.SearchConversationView, int, error) {
	if s.searchConversations != nil {
		return s.searchConversations(ctx, req, callerEmail)
	}
	panic("not implemented")
}
func (s *stubConversationRepo) GetConversation(context.Context, string) (domain.ConversationDetails, error) {
	panic("not implemented")
}
func (s *stubConversationRepo) UpdateConversation(ctx context.Context, id string, state domain.ConversationState, actorEmail string) (domain.UpdatedConversation, error) {
	if s.updateConversation != nil {
		return s.updateConversation(ctx, id, state, actorEmail)
	}
	panic("not implemented")
}
func (s *stubConversationRepo) CreateConversation(ctx context.Context, in repository.CreateConversationInput) (domain.CreatedConversation, error) {
	if s.createConversation != nil {
		return s.createConversation(ctx, in)
	}
	panic("not implemented")
}

// TestConversationService_UpdateConversation_Succeeds covers the plain
// UpdateConversation success path.
func TestConversationService_UpdateConversation_Succeeds(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.UpdateConversationRequest{State: domain.ConversationStateClosed}

	repo := &stubConversationRepo{
		updateConversation: func(context.Context, string, domain.ConversationState, string) (domain.UpdatedConversation, error) {
			return domain.UpdatedConversation{ID: testConversationID}, nil
		},
	}
	svc := NewConversationService(repo)

	if _, err := svc.UpdateConversation(ctx, testConversationID, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestConversationService_CreateConversation_Postgres covers the native
// create: the row is attributed to the caller's token email, starts ACTIVE,
// carries the full first message as its description and a 100-rune subject,
// and leaves id/number for the repository to generate.
func TestConversationService_CreateConversation_Postgres(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	msg := strings.Repeat("é", 150)

	var got repository.CreateConversationInput
	repo := &stubConversationRepo{
		createConversation: func(_ context.Context, in repository.CreateConversationInput) (domain.CreatedConversation, error) {
			got = in
			return domain.CreatedConversation{ID: testConversationID, Number: "CS-PORTAL-000001"}, nil
		},
	}
	resp, err := NewConversationService(repo).CreateConversation(ctx, domain.CreateConversationRequest{
		ProjectID: testConversationProjectID, InitialMessage: msg,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Conversation.ID != testConversationID {
		t.Errorf("conversation id = %q, want %q", resp.Conversation.ID, testConversationID)
	}
	if got.ID != "" || got.Number != "" {
		t.Errorf("id/number = %q/%q, want both empty so the repository generates them", got.ID, got.Number)
	}
	if got.CreatedBy != "jane.doe@example.com" {
		t.Errorf("createdBy = %q, want the token email", got.CreatedBy)
	}
	if got.State != domain.ConversationStateActive {
		t.Errorf("state = %q, want ACTIVE", got.State)
	}
	if got.InitialMessage != msg {
		t.Error("initial message was not passed through in full")
	}
	if want := strings.Repeat("é", 100); got.Subject != want {
		t.Errorf("subject has %d runes, want 100", utf8.RuneCountInString(got.Subject))
	}
}

// TestConversationService_CreateConversation_Validation covers the checks
// that run before anything is written.
func TestConversationService_CreateConversation_Validation(t *testing.T) {
	svc := NewConversationService(&stubConversationRepo{}) // repo panics if reached
	withToken := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	cases := []struct {
		name string
		ctx  context.Context
		req  domain.CreateConversationRequest
		want any
	}{
		{"bad project id", withToken, domain.CreateConversationRequest{ProjectID: "nope", InitialMessage: "hi"}, &apierror.ValidationError{}},
		{"empty message", withToken, domain.CreateConversationRequest{ProjectID: testConversationProjectID}, &apierror.ValidationError{}},
		{"no token", context.Background(), domain.CreateConversationRequest{ProjectID: testConversationProjectID, InitialMessage: "hi"}, &apierror.UnauthorizedError{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateConversation(tc.ctx, tc.req)
			switch tc.want.(type) {
			case *apierror.ValidationError:
				var target *apierror.ValidationError
				if !errors.As(err, &target) {
					t.Errorf("err = %v, want a ValidationError", err)
				}
			case *apierror.UnauthorizedError:
				var target *apierror.UnauthorizedError
				if !errors.As(err, &target) {
					t.Errorf("err = %v, want an UnauthorizedError", err)
				}
			}
		})
	}
}

// The Support page's "Resolved via Chat (Last 30d)" list sends the window as an
// updated-date range; it must reach the repository untouched, and an inverted
// range is a 400 before anything is queried.
func TestConversationService_SearchConversations_UpdatedDateWindow(t *testing.T) {
	end := time.Now()
	start := end.Add(-30 * 24 * time.Hour)

	var got domain.SearchConversationsFilters
	repo := &stubConversationRepo{
		searchConversations: func(_ context.Context, req domain.SearchConversationsRequest, _ string) ([]domain.SearchConversationView, int, error) {
			got = req.Filters
			return nil, 0, nil
		},
	}
	svc := NewConversationService(repo)

	if _, err := svc.SearchConversations(context.Background(), domain.SearchConversationsRequest{
		Filters: domain.SearchConversationsFilters{
			ProjectIDs: []string{testConversationProjectID}, StartUpdatedDate: &start, EndUpdatedDate: &end,
		},
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.StartUpdatedDate == nil || !got.StartUpdatedDate.Equal(start) || got.EndUpdatedDate == nil || !got.EndUpdatedDate.Equal(end) {
		t.Errorf("window reaching the repository = %v..%v, want %v..%v", got.StartUpdatedDate, got.EndUpdatedDate, start, end)
	}

	_, err := svc.SearchConversations(context.Background(), domain.SearchConversationsRequest{
		Filters: domain.SearchConversationsFilters{
			ProjectIDs: []string{testConversationProjectID}, StartUpdatedDate: &end, EndUpdatedDate: &start,
		},
	})
	var verr *apierror.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("an end before the start = %v, want a ValidationError", err)
	}
}
