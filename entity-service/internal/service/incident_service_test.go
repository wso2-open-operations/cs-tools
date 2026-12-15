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
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// TestIncidentStateToEnum locks in the one deliberate mismatch between
// domain.IncidentState and incident_state_enum's real labels: "cancelled"
// is stored as 'CANCELED' (one L), not domain's "CANCELLED" (two Ls).
// Every other state matches by identity.
func TestIncidentStateToEnum(t *testing.T) {
	tests := []struct {
		state domain.IncidentState
		want  string
	}{
		{domain.IncidentStateNew, "NEW"},
		{domain.IncidentStateInProgress, "IN_PROGRESS"},
		{domain.IncidentStateOnHold, "ON_HOLD"},
		{domain.IncidentStateResolved, "RESOLVED"},
		{domain.IncidentStateClosed, "CLOSED"},
		{domain.IncidentStateCancelled, "CANCELED"},
	}
	for _, tt := range tests {
		if got := incidentStateToEnum(tt.state); got != tt.want {
			t.Errorf("incidentStateToEnum(%q) = %q, want %q", tt.state, got, tt.want)
		}
	}
}

// TestIncidentPriorityToEnum locks in that incident_priority_enum has no
// 'PLANNING' label at all (only CRITICAL/HIGH/MODERATE/LOW) -- a caller
// filtering by IncidentPriorityPlanning must be rejected, not silently cast
// into an invalid enum value.
func TestIncidentPriorityToEnum(t *testing.T) {
	tests := []struct {
		priority domain.IncidentPriority
		want     string
		wantOk   bool
	}{
		{domain.IncidentPriorityCritical, "CRITICAL", true},
		{domain.IncidentPriorityHigh, "HIGH", true},
		{domain.IncidentPriorityModerate, "MODERATE", true},
		{domain.IncidentPriorityLow, "LOW", true},
		{domain.IncidentPriorityPlanning, "", false},
	}
	for _, tt := range tests {
		got, ok := incidentPriorityToEnum(tt.priority)
		if ok != tt.wantOk || (ok && got != tt.want) {
			t.Errorf("incidentPriorityToEnum(%q) = (%q, %v), want (%q, %v)", tt.priority, got, ok, tt.want, tt.wantOk)
		}
	}
}

// stubIncidentRepo is a minimal repository.IncidentRepository whose
// unconfigured methods panic if called -- same convention as stubCaseRepo
// (case_service_test.go).
type stubIncidentRepo struct {
	createIncident               func(ctx context.Context, req domain.CreateIncidentRequest, priority string, subcategoryValue *string, createdBy string) (domain.CreateIncidentResponse, error)
	createIncidentFromServiceNow func(ctx context.Context, req domain.CreateIncidentRequest, id, number, createdBy string) (domain.CreateIncidentResponse, error)
	// fromServiceNowPriority / fromServiceNowSubcategory record what the dual-write create was asked to store.
	fromServiceNowPriority    string
	fromServiceNowSubcategory *string
	// checkIncidentFromServiceNow answers CheckIncidentFromServiceNow; unset, the check passes (it writes nothing either way).
	checkIncidentFromServiceNow func(ctx context.Context, req domain.CreateIncidentRequest, subcategoryValue *string, priority, createdBy string) error
	// calls records the order of the dual-write create's repository calls ("check", "create").
	calls                   []string
	createIncidentComment   func(ctx context.Context, incidentID string, commentType domain.CommentType, content, createdBy string) (domain.CaseComment, error)
	getIncidentByID         func(ctx context.Context, id string) (domain.IncidentView, error)
	updateIncidentLifecycle func(ctx context.Context, id string, u repository.IncidentLifecycleUpdate, actorEmail string) error
	// resolvedChildren is what UpdateIncidentLifecycle reports its cascade resolved, after a
	// successful updateIncidentLifecycle.
	resolvedChildren       []repository.ResolvedChildIncident
	applySpecialistHandoff func(ctx context.Context, id, actorEmail string, plan func(repository.SpecialistHandoffSnapshot) (repository.SpecialistHandoffPlan, error)) (repository.SpecialistHandoffWritten, error)
	searchActivities       func(ctx context.Context, req domain.SearchIncidentActivitiesRequest) ([]domain.CaseActivity, int, error)
	// recordedChanges collects every RecordIncidentFieldChanges call; recordChangesErr fails them.
	// Unlike the other hooks it is not a panic when unset: the activity write rides on every update.
	recordedChanges  []recordedIncidentChanges
	recordChangesErr error

	supportGroups map[string]string // service id -> support group id ("" = none); a key is a service that exists
	serviceNames  map[string]string // service id -> name; a key is a service that exists
	groupNames    map[string]string // group id -> name
	// allowedGroups is the support-group set IsSupportGroup answers from;
	// nil means every group in supportGroups (all active).
	allowedGroups map[string]bool
	// lookupErr fails both support-group lookups.
	lookupErr error
}

// SupportGroupOfService answers from the stub's per-service support groups.
func (s *stubIncidentRepo) SupportGroupOfService(_ context.Context, serviceID string) (repository.ServiceSupportGroup, error) {
	if s.lookupErr != nil {
		return repository.ServiceSupportGroup{}, s.lookupErr
	}
	group, ok := s.supportGroups[serviceID]
	name, named := s.serviceNames[serviceID]
	if !ok && !named {
		return repository.ServiceSupportGroup{}, nil
	}
	return repository.ServiceSupportGroup{Found: true, ServiceName: name, GroupID: group, GroupName: s.groupNames[group]}, nil
}

// IsSupportGroup answers from the stub's support-group set.
func (s *stubIncidentRepo) IsSupportGroup(_ context.Context, groupID string) (bool, error) {
	if s.lookupErr != nil {
		return false, s.lookupErr
	}
	if s.allowedGroups != nil {
		return s.allowedGroups[groupID], nil
	}
	for _, g := range s.supportGroups {
		if g != "" && g == groupID {
			return true, nil
		}
	}
	return false, nil
}

func (s *stubIncidentRepo) SearchIncidents(context.Context, domain.SearchIncidentsRequest, []string, []string, []string, []string, *bool, *bool, *time.Time, *time.Time) ([]domain.SearchIncidentView, int, error) {
	panic("not implemented")
}
func (s *stubIncidentRepo) AggregateIncidents(context.Context, domain.SearchIncidentsRequest, []string, []string, []string, []string, *bool, *bool, *time.Time, *time.Time, string, int) (domain.AggregateResponse, error) {
	panic("not implemented")
}
func (s *stubIncidentRepo) GetIncidentByID(ctx context.Context, id string) (domain.IncidentView, error) {
	if s.getIncidentByID != nil {
		return s.getIncidentByID(ctx, id)
	}
	panic("not implemented")
}
func (s *stubIncidentRepo) SearchIncidentActivities(ctx context.Context, req domain.SearchIncidentActivitiesRequest) ([]domain.CaseActivity, int, error) {
	if s.searchActivities != nil {
		return s.searchActivities(ctx, req)
	}
	panic("not implemented")
}

// CreateIncidentNotes hands each non-blank note to createIncidentComment, so tests that watch that hook
// see the same writes the transactional repository method makes.
func (s *stubIncidentRepo) CreateIncidentNotes(ctx context.Context, incidentID string, workNotes, additionalComments *string, createdBy string) error {
	for _, n := range []struct {
		text *string
		kind domain.CommentType
	}{{workNotes, domain.CommentTypeWorkNote}, {additionalComments, domain.CommentTypeComment}} {
		if n.text == nil || strings.TrimSpace(*n.text) == "" {
			continue
		}
		if _, err := s.CreateIncidentComment(ctx, incidentID, n.kind, *n.text, createdBy); err != nil {
			return err
		}
	}
	return nil
}

func (s *stubIncidentRepo) CreateIncidentComment(ctx context.Context, incidentID string, commentType domain.CommentType, content, createdBy string) (domain.CaseComment, error) {
	if s.createIncidentComment != nil {
		return s.createIncidentComment(ctx, incidentID, commentType, content, createdBy)
	}
	panic("not implemented")
}
func (s *stubIncidentRepo) CreateIncidentFromServiceNow(ctx context.Context, req domain.CreateIncidentRequest, subcategoryValue *string, id, number, priority, createdBy string) (domain.CreateIncidentResponse, error) {
	if s.createIncidentFromServiceNow != nil {
		s.calls = append(s.calls, "create")
		s.fromServiceNowPriority = priority
		s.fromServiceNowSubcategory = subcategoryValue
		return s.createIncidentFromServiceNow(ctx, req, id, number, createdBy)
	}
	panic("CreateIncidentFromServiceNow called unexpectedly: Postgres must stay untouched when ServiceNow never accepts the incident")
}
func (s *stubIncidentRepo) CheckIncidentFromServiceNow(ctx context.Context, req domain.CreateIncidentRequest, subcategoryValue *string, priority, createdBy string) error {
	s.calls = append(s.calls, "check")
	if s.checkIncidentFromServiceNow != nil {
		return s.checkIncidentFromServiceNow(ctx, req, subcategoryValue, priority, createdBy)
	}
	return nil
}
func (s *stubIncidentRepo) CreateIncident(ctx context.Context, req domain.CreateIncidentRequest, priority string, subcategoryValue *string, createdBy string) (domain.CreateIncidentResponse, error) {
	if s.createIncident != nil {
		return s.createIncident(ctx, req, priority, subcategoryValue, createdBy)
	}
	panic("CreateIncident called unexpectedly")
}
func (s *stubIncidentRepo) UpdateIncidentLifecycle(ctx context.Context, id string, u repository.IncidentLifecycleUpdate, actorEmail string) ([]repository.ResolvedChildIncident, error) {
	if s.updateIncidentLifecycle != nil {
		if err := s.updateIncidentLifecycle(ctx, id, u, actorEmail); err != nil {
			return nil, err
		}
		return s.resolvedChildren, nil
	}
	panic("UpdateIncidentLifecycle called unexpectedly")
}

// recordedIncidentChanges is one RecordIncidentFieldChanges call the stub saw.
type recordedIncidentChanges struct {
	incidentID string
	changes    []repository.IncidentFieldChange
	actorEmail string
}

func (s *stubIncidentRepo) RecordIncidentFieldChanges(_ context.Context, incidentID string, changes []repository.IncidentFieldChange, actorEmail string) error {
	s.recordedChanges = append(s.recordedChanges, recordedIncidentChanges{incidentID: incidentID, changes: changes, actorEmail: actorEmail})
	return s.recordChangesErr
}

func (s *stubIncidentRepo) ApplySpecialistHandoff(ctx context.Context, id, actorEmail string, plan func(repository.SpecialistHandoffSnapshot) (repository.SpecialistHandoffPlan, error)) (repository.SpecialistHandoffWritten, error) {
	if s.applySpecialistHandoff != nil {
		return s.applySpecialistHandoff(ctx, id, actorEmail, plan)
	}
	panic("ApplySpecialistHandoff called unexpectedly")
}

// stubUpdateIncidentUserRepo resolves any email to a fixed actor -- only
// GetUserByEmail is ever exercised by UpdateIncident's resolveActor call.
type stubUpdateIncidentUserRepo struct {
	stubUserRepo
	email string
	id    string
}

func (s stubUpdateIncidentUserRepo) GetUserByEmail(_ context.Context, _ string) (domain.User, error) {
	return domain.User{ID: s.id, Email: s.email}, nil
}

// newTestIncidentView is a minimal, valid domain.IncidentView returned by
// stubIncidentRepo.getIncidentByID in the UpdateIncident tests below --
// UpdateIncident re-reads the incident purely to build the response's
// IncidentView, so its exact contents don't matter to these tests beyond
// having a non-nil ID.
func newTestIncidentView(id string) domain.IncidentView {
	return domain.IncidentView{ID: &id}
}

// TestIncidentService_UpdateIncident_UnsupportedOnPlainDataSource guards the
// plain-PostgreSQL-only path: with no writeback (as NewIncidentService
// constructs), UpdateIncident must still 503, exactly as the original stub
// always did.
func TestIncidentService_UpdateIncident_UnsupportedOnPlainDataSource(t *testing.T) {
	svc := NewIncidentService(&stubIncidentRepo{}, nil)
	workNotes := "investigating"
	_, err := svc.UpdateIncident(context.Background(), domain.UpdateIncidentRequest{ID: testDeploymentUUID, WorkNotes: &workNotes})
	var se *apierror.ServiceUnavailableError
	if !errors.As(err, &se) {
		t.Fatalf("expected *apierror.ServiceUnavailableError, got %T: %v", err, err)
	}
}

// TestIncidentService_UpdateIncident_WorkNotesOnly covers the WorkNotes-only
// path: exactly one WORK_NOTE comment row is written.
func TestIncidentService_UpdateIncident_WorkNotesOnly(t *testing.T) {
	var mu sync.Mutex
	var gotCalls []struct {
		incidentID  string
		commentType domain.CommentType
		content     string
		createdBy   string
	}
	repo := &stubIncidentRepo{
		createIncidentComment: func(_ context.Context, incidentID string, commentType domain.CommentType, content, createdBy string) (domain.CaseComment, error) {
			mu.Lock()
			gotCalls = append(gotCalls, struct {
				incidentID  string
				commentType domain.CommentType
				content     string
				createdBy   string
			}{incidentID, commentType, content, createdBy})
			mu.Unlock()
			return domain.CaseComment{ID: "comment-1", CaseID: incidentID, Type: commentType, Content: content}, nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}

	userRepo := stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}
	svc := NewIncidentServiceWithPublisher(repo, userRepo, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	workNotes := "investigating the repeat alert"
	resp, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, WorkNotes: &workNotes})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Incident.ID == nil || *resp.Incident.ID != testDeploymentUUID {
		t.Errorf("response incident ID = %v, want %q", resp.Incident.ID, testDeploymentUUID)
	}

	mu.Lock()
	if len(gotCalls) != 1 {
		mu.Unlock()
		t.Fatalf("expected exactly 1 CreateIncidentComment call, got %d", len(gotCalls))
	}
	call := gotCalls[0]
	mu.Unlock()
	if call.incidentID != testDeploymentUUID || call.commentType != domain.CommentTypeWorkNote ||
		call.content != workNotes || call.createdBy != "jane.doe@example.com" {
		t.Errorf("unexpected CreateIncidentComment call: %+v", call)
	}

}

// TestIncidentService_UpdateIncident_NoForwardedTokenFallsBackToSystemActor
// pins the scenario this whole UpdateIncident extension exists for: an M2M
// caller with no end-user identity to forward at all (a machine client via
// csm-integration-service, both M2M-only by design -- see resolveActor's own
// doc comment). Unlike caseService.resolveActor, this must NOT 401 when
// context.Background() carries no x-user-id-token -- it must succeed, using
// incidentSystemActorEmail as comment.created_by.
func TestIncidentService_UpdateIncident_NoForwardedTokenFallsBackToSystemActor(t *testing.T) {
	var gotCreatedBy string
	repo := &stubIncidentRepo{
		createIncidentComment: func(_ context.Context, _ string, _ domain.CommentType, _ string, createdBy string) (domain.CaseComment, error) {
			gotCreatedBy = createdBy
			return domain.CaseComment{ID: "comment-1"}, nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	// GetUserByEmail must never be called on this path -- fail the test if it is.
	userRepo := stubUpdateIncidentUserRepo{email: ""}
	svc := NewIncidentServiceWithPublisher(repo, userRepo, nil)

	workNotes := "auto-attached repeat alert"
	resp, err := svc.UpdateIncident(context.Background(), domain.UpdateIncidentRequest{ID: testDeploymentUUID, WorkNotes: &workNotes})
	if err != nil {
		t.Fatalf("unexpected error with no forwarded token: %v", err)
	}
	if resp.Incident.ID == nil || *resp.Incident.ID != testDeploymentUUID {
		t.Errorf("response incident ID = %v, want %q", resp.Incident.ID, testDeploymentUUID)
	}
	if gotCreatedBy != incidentSystemActorEmail {
		t.Errorf("createdBy = %q, want the system actor fallback %q", gotCreatedBy, incidentSystemActorEmail)
	}

}

// TestIncidentService_UpdateIncident_AdditionalCommentsOnly is
// WorkNotesOnly's counterpart: AdditionalComments alone writes exactly one
// COMMENT row.
func TestIncidentService_UpdateIncident_AdditionalCommentsOnly(t *testing.T) {
	var mu sync.Mutex
	var gotType domain.CommentType
	var callCount int
	repo := &stubIncidentRepo{
		createIncidentComment: func(_ context.Context, incidentID string, commentType domain.CommentType, content, createdBy string) (domain.CaseComment, error) {
			mu.Lock()
			gotType = commentType
			callCount++
			mu.Unlock()
			return domain.CaseComment{ID: "comment-1", CaseID: incidentID, Type: commentType, Content: content}, nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	userRepo := stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}
	svc := NewIncidentServiceWithPublisher(repo, userRepo, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	comments := "customer notified"
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, AdditionalComments: &comments}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	mu.Lock()
	if callCount != 1 || gotType != domain.CommentTypeComment {
		mu.Unlock()
		t.Fatalf("expected exactly 1 CreateIncidentComment call with type COMMENT, got %d calls, type %v", callCount, gotType)
	}
	mu.Unlock()

}

// TestIncidentService_UpdateIncident_BothFieldsWriteTwoComments covers both
// WorkNotes and AdditionalComments set in the same call: two comment rows,
// one of each type.
func TestIncidentService_UpdateIncident_BothFieldsWriteTwoComments(t *testing.T) {
	var mu sync.Mutex
	var gotTypes []domain.CommentType
	repo := &stubIncidentRepo{
		createIncidentComment: func(_ context.Context, incidentID string, commentType domain.CommentType, content, createdBy string) (domain.CaseComment, error) {
			mu.Lock()
			gotTypes = append(gotTypes, commentType)
			mu.Unlock()
			return domain.CaseComment{ID: "comment-" + string(commentType), CaseID: incidentID, Type: commentType, Content: content}, nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	userRepo := stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}
	svc := NewIncidentServiceWithPublisher(repo, userRepo, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	workNotes := "internal note"
	comments := "customer-visible update"
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, WorkNotes: &workNotes, AdditionalComments: &comments}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotTypes) != 2 {
		t.Fatalf("expected 2 CreateIncidentComment calls, got %d: %v", len(gotTypes), gotTypes)
	}
	hasWorkNote, hasComment := false, false
	for _, ty := range gotTypes {
		if ty == domain.CommentTypeWorkNote {
			hasWorkNote = true
		}
		if ty == domain.CommentTypeComment {
			hasComment = true
		}
	}
	if !hasWorkNote || !hasComment {
		t.Errorf("expected one WORK_NOTE and one COMMENT, got %v", gotTypes)
	}
}

// TestIncidentService_UpdateIncident_RecordFieldsWritten is the
// edit dialog's save: the record's own fields used to be rejected (or, for
// impact/urgency/environment, answered with "at least one of state, ... must
// be provided"). They must reach the repository in their Postgres form, with
// ServiceNow's priority lookup attached.
func TestIncidentService_UpdateIncident_RecordFieldsWritten(t *testing.T) {
	var got repository.IncidentLifecycleUpdate
	called := false
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(_ context.Context, _ string, u repository.IncidentLifecycleUpdate, _ string) error {
			got, called = u, true
			return nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	subject := "Gateway 502s in us-east"
	impact := domain.IncidentImpactHigh
	urgency := domain.IncidentUrgencyLow
	category := domain.IncidentCategorySecurity
	subcategory := domain.IncidentSubcategoryPhishing
	contactType := domain.IncidentContactTypeSite247
	group := "77777777-7777-7777-7777-777777777777"
	service := "66666666-6666-6666-6666-666666666666"
	env := "production"
	envPtr := &env
	watchList := []string{"55555555-5555-5555-5555-555555555555"}
	req := domain.UpdateIncidentRequest{
		ID: testDeploymentUUID, Subject: &subject, Impact: &impact, Urgency: &urgency,
		Category: &category, Subcategory: &subcategory, ContactType: &contactType,
		AssignmentGroupID: &group, ServiceID: &service, Environment: &envPtr, WatchList: &watchList,
	}
	if _, err := svc.UpdateIncident(ctx, req); err != nil {
		t.Fatalf("UpdateIncident(record fields): %v", err)
	}
	if !called {
		t.Fatal("UpdateIncidentLifecycle was not called")
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	for name, pair := range map[string][2]string{
		"subject":     {str(got.Subject), subject},
		"impact":      {str(got.Impact), "HIGH"},
		"urgency":     {str(got.Urgency), "LOW"},
		"category":    {str(got.Category), "SECURITY"},
		"subcategory": {str(got.SubcategoryValue), "Phishing"},
		"contactType": {str(got.ContactType), "SITE_247"},
		"group":       {str(got.AssignmentGroupID), group},
		"service":     {str(got.ServiceID), service},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %q, want %q", name, pair[0], pair[1])
		}
	}
	if got.Environment == nil || *got.Environment == nil || **got.Environment != "production" {
		t.Errorf("environment not carried: %v", got.Environment)
	}
	if got.WatchList == nil || len(*got.WatchList) != 1 {
		t.Errorf("watch list not carried: %v", got.WatchList)
	}
	if got.PriorityFor == nil || got.PriorityFor("HIGH", "LOW") != "MODERATE" {
		t.Error("PriorityFor must be ServiceNow's impact x urgency lookup (HIGH x LOW = MODERATE)")
	}

}

// TestIncidentService_UpdateIncident_EnvironmentClear: an explicit null for
// environment clears it.
func TestIncidentService_UpdateIncident_EnvironmentClear(t *testing.T) {
	var got repository.IncidentLifecycleUpdate
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(_ context.Context, _ string, u repository.IncidentLifecycleUpdate, _ string) error {
			got = u
			return nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, nil)
	var cleared *string
	if _, err := svc.UpdateIncident(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")),
		domain.UpdateIncidentRequest{ID: testDeploymentUUID, Environment: &cleared}); err != nil {
		t.Fatalf("UpdateIncident(environment: null): %v", err)
	}
	if got.Environment == nil || *got.Environment != nil {
		t.Errorf("environment = %v, want an explicit clear", got.Environment)
	}
}

// TestIncidentService_UpdateIncident_ParentIncidentClear: an explicit null for
// parentIncidentId reaches the repository as a clear, and a set value as itself.
func TestIncidentService_UpdateIncident_ParentIncidentClear(t *testing.T) {
	var got repository.IncidentLifecycleUpdate
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(_ context.Context, _ string, u repository.IncidentLifecycleUpdate, _ string) error {
			got = u
			return nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, ParentIncidentID: new(*string)}); err != nil {
		t.Fatalf("UpdateIncident(parentIncidentId: null): %v", err)
	}
	if got.ParentIncidentID == nil || *got.ParentIncidentID != nil {
		t.Errorf("parentIncidentId = %v, want an explicit clear", got.ParentIncidentID)
	}

	parent := testIncidentUUID
	set := &parent
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, ParentIncidentID: &set}); err != nil {
		t.Fatalf("UpdateIncident(parentIncidentId: %s): %v", parent, err)
	}
	if got.ParentIncidentID == nil || *got.ParentIncidentID == nil || **got.ParentIncidentID != parent {
		t.Errorf("parentIncidentId = %v, want %s", got.ParentIncidentID, parent)
	}

	bad := "not-a-uuid"
	badPtr := &bad
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, ParentIncidentID: &badPtr}); err == nil {
		t.Error("a parentIncidentId that is not a UUID must be refused")
	}
}

// TestIncidentService_UpdateIncident_RecordFieldValidation: invalid fields are
// refused before anything is written.
func TestIncidentService_UpdateIncident_RecordFieldValidation(t *testing.T) {
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(context.Context, string, repository.IncidentLifecycleUpdate, string) error {
			panic("UpdateIncidentLifecycle must not be called for an invalid field")
		},
	}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	badImpact := domain.IncidentImpact("SEVERE")
	badCategory := domain.IncidentCategory("HARDWARE")
	badUUID := "not-a-uuid"
	longEnv := strings.Repeat("x", 41)
	longEnvPtr := &longEnv
	badWatchList := []string{"jane@example.com"}
	for name, req := range map[string]domain.UpdateIncidentRequest{
		"unknown impact":       {ID: testDeploymentUUID, Impact: &badImpact},
		"unknown category":     {ID: testDeploymentUUID, Category: &badCategory},
		"malformed serviceId":  {ID: testDeploymentUUID, ServiceID: &badUUID},
		"malformed group id":   {ID: testDeploymentUUID, AssignmentGroupID: &badUUID},
		"environment too long": {ID: testDeploymentUUID, Environment: &longEnvPtr},
		"watch list not ids":   {ID: testDeploymentUUID, WatchList: &badWatchList},
	} {
		_, err := svc.UpdateIncident(ctx, req)
		var ve *apierror.ValidationError
		if !asValidationError(err, &ve) {
			t.Errorf("%s: expected *apierror.ValidationError, got %T: %v", name, err, err)
		}
	}
}

// TestIncidentService_UpdateIncident_RequiresAtLeastOneField guards the
// "neither WorkNotes nor AdditionalComments set" case -- a request with no
// rejected fields either (an otherwise-empty UpdateIncidentRequest) must
// still fail, not silently no-op.
func TestIncidentService_UpdateIncident_RequiresAtLeastOneField(t *testing.T) {
	repo := &stubIncidentRepo{
		createIncidentComment: func(context.Context, string, domain.CommentType, string, string) (domain.CaseComment, error) {
			panic("CreateIncidentComment must not be called when neither field is set")
		},
	}
	userRepo := stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}
	svc := NewIncidentServiceWithPublisher(repo, userRepo, nil)

	_, err := svc.UpdateIncident(context.Background(), domain.UpdateIncidentRequest{ID: testDeploymentUUID})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestIncidentResolutionCodeToEnum locks in incident_resolution_code_enum's
// two spellings that differ from domain.IncidentResolutionCode's.
func TestIncidentResolutionCodeToEnum(t *testing.T) {
	cases := map[domain.IncidentResolutionCode]string{
		domain.IncidentResolutionCodeSolvedWorkaround:         "SOLVED_WORK_AROUND",
		domain.IncidentResolutionCodeSolvedPermanently:        "SOLVED_PERMANENTLY",
		domain.IncidentResolutionCodeNotSolvedNotReproducible: "NOT_SOLVED_NOT_REPRODUCIBLE",
		domain.IncidentResolutionCodeFalseAlarm:               "FALSE_ALARM",
		domain.IncidentResolutionCodeDuplicate:                "DUPLICATE",
		domain.IncidentResolutionCodeNotActionable:            "NOT_ACTIONABLE_ALERT",
	}
	for in, want := range cases {
		got, ok := incidentResolutionCodeToEnum(in)
		if !ok || got != want {
			t.Errorf("incidentResolutionCodeToEnum(%q) = %q, %v; want %q, true", in, got, ok, want)
		}
	}
	if _, ok := incidentResolutionCodeToEnum("NOT_A_CODE"); ok {
		t.Error("incidentResolutionCodeToEnum(NOT_A_CODE) ok = true, want false")
	}
}

// TestIncidentService_UpdateIncident_StartProgressClaims is the
// exact PATCH the portal's "In Progress" action sends for an unassigned
// incident: {state: IN_PROGRESS, assignedEngineerId: <me>}. It used to be
// rejected with a ValidationError (the "Invalid request payload." users saw);
// it must reach the repository mapped to Postgres labels, need nothing else
// (no assignment group).
func TestIncidentService_UpdateIncident_StartProgressClaims(t *testing.T) {
	engineer := "88888888-8888-8888-8888-888888888888"
	var gotID, gotActor string
	var got repository.IncidentLifecycleUpdate
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(_ context.Context, id string, u repository.IncidentLifecycleUpdate, actorEmail string) error {
			gotID, got, gotActor = id, u, actorEmail
			return nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	state := domain.IncidentStateInProgress
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &state, AssignedEngineerID: &engineer}); err != nil {
		t.Fatalf("UpdateIncident(IN_PROGRESS + claim): %v", err)
	}
	if gotID != testDeploymentUUID || gotActor != "jane.doe@example.com" {
		t.Errorf("repo got id=%q actor=%q", gotID, gotActor)
	}
	if got.State == nil || *got.State != "IN_PROGRESS" {
		t.Errorf("repo got state %v, want IN_PROGRESS", got.State)
	}
	if got.AssignedEngineerID == nil || *got.AssignedEngineerID != engineer {
		t.Errorf("repo got assignedEngineerId %v, want %q", got.AssignedEngineerID, engineer)
	}
}

// TestIncidentService_UpdateIncident_PlainPostgresClaimAndNote is the alert-born SRE incident on
// The engineer's claim (In Progress + assignee) and a work note in one PATCH
// are both written.
func TestIncidentService_UpdateIncident_PlainPostgresClaimAndNote(t *testing.T) {
	engineer := "88888888-8888-8888-8888-888888888888"
	var got repository.IncidentLifecycleUpdate
	var notes []string
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(_ context.Context, _ string, u repository.IncidentLifecycleUpdate, _ string) error {
			got = u
			return nil
		},
		createIncidentComment: func(_ context.Context, _ string, kind domain.CommentType, content, _ string) (domain.CaseComment, error) {
			notes = append(notes, string(kind)+":"+content)
			return domain.CaseComment{}, nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	state := domain.IncidentStateInProgress
	note := "taking this"
	resp, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{
		ID: testDeploymentUUID, State: &state, AssignedEngineerID: &engineer, WorkNotes: &note,
	})
	if err != nil {
		t.Fatalf("UpdateIncident on plain Postgres: %v", err)
	}
	if got.State == nil || *got.State != "IN_PROGRESS" || got.AssignedEngineerID == nil || *got.AssignedEngineerID != engineer {
		t.Errorf("lifecycle got state=%v assignee=%v, want IN_PROGRESS and %s", got.State, got.AssignedEngineerID, engineer)
	}
	if got.WorkNotes == nil || *got.WorkNotes != "taking this" || got.AdditionalComments != nil {
		t.Errorf("lifecycle update carried notes work=%v comment=%v, want the work note in the same transaction", got.WorkNotes, got.AdditionalComments)
	}
	if len(notes) != 0 {
		t.Errorf("notes written outside the lifecycle transaction: %v", notes)
	}
	if resp.Message != "Incident updated successfully" {
		t.Errorf("message = %q", resp.Message)
	}
}

// TestIncidentService_UpdateIncident_LifecycleFieldMapping covers the
// domain -> Postgres label mapping on the way to the repository, and the
// up-front rejection of values with no Postgres equivalent.
func TestIncidentService_UpdateIncident_LifecycleFieldMapping(t *testing.T) {
	var got repository.IncidentLifecycleUpdate
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(_ context.Context, _ string, u repository.IncidentLifecycleUpdate, _ string) error {
			got = u
			return nil
		},
		getIncidentByID: func(_ context.Context, id string) (domain.IncidentView, error) {
			return newTestIncidentView(id), nil
		},
	}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com", id: "99999999-9999-9999-9999-999999999999"}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	cancelled := domain.IncidentStateCancelled
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &cancelled}); err != nil {
		t.Fatalf("UpdateIncident(CANCELLED): %v", err)
	}
	if got.State == nil || *got.State != "CANCELED" {
		t.Errorf("CANCELLED mapped to %v, want CANCELED", got.State)
	}

	resolved := domain.IncidentStateResolved
	code := domain.IncidentResolutionCodeSolvedWorkaround
	notes := "restarted the gateway"
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &resolved, ResolutionCode: &code, ResolutionNotes: &notes}); err != nil {
		t.Fatalf("UpdateIncident(RESOLVED): %v", err)
	}
	if got.ResolutionCode == nil || *got.ResolutionCode != "SOLVED_WORK_AROUND" || got.ResolutionNotes == nil || *got.ResolutionNotes != notes {
		t.Errorf("resolution mapped to code=%v notes=%v", got.ResolutionCode, got.ResolutionNotes)
	}
	if got.DefaultResolvedByID == nil || *got.DefaultResolvedByID != "99999999-9999-9999-9999-999999999999" {
		t.Errorf("DefaultResolvedByID = %v, want the acting user's id", got.DefaultResolvedByID)
	}

	badState := domain.IncidentState("STARTED")
	badCode := domain.IncidentResolutionCode("FIXED")
	badUUID := "not-a-uuid"
	for name, req := range map[string]domain.UpdateIncidentRequest{
		"unknown state":            {ID: testDeploymentUUID, State: &badState},
		"unknown resolution code":  {ID: testDeploymentUUID, ResolutionCode: &badCode},
		"malformed assignee id":    {ID: testDeploymentUUID, AssignedEngineerID: &badUUID},
		"malformed resolved-by id": {ID: testDeploymentUUID, ResolvedByID: &badUUID},
	} {
		repo.updateIncidentLifecycle = func(context.Context, string, repository.IncidentLifecycleUpdate, string) error {
			panic("UpdateIncidentLifecycle must not be called for " + name)
		}
		_, err := svc.UpdateIncident(ctx, req)
		var ve *apierror.ValidationError
		if !asValidationError(err, &ve) {
			t.Errorf("%s: expected *apierror.ValidationError, got %T: %v", name, err, err)
		}
	}
}

// stopSignalFixture builds a dual-write incidentService whose repository answers GetIncidentByID
// with before on the first read and after on every later one -- the update reads the incident
// once before writing and once after.
func stopSignalFixture(t *testing.T, publisher EventPublisherService, before, after domain.IncidentView, beforeErr error) IncidentService {
	t.Helper()
	reads := 0
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(context.Context, string, repository.IncidentLifecycleUpdate, string) error { return nil },
		getIncidentByID: func(context.Context, string) (domain.IncidentView, error) {
			reads++
			if reads == 1 {
				return before, beforeErr
			}
			return after, nil
		},
	}
	return NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, publisher)
}

func incidentViewWith(state string, assignee *domain.EntityRef) domain.IncidentView {
	v := newTestIncidentView(testDeploymentUUID)
	v.State = &state
	v.AssignedTo = assignee
	return v
}

// TestIncidentService_UpdateIncident_ClaimSendsStopSignals: an engineer claiming a NEW incident
// (In Progress + assignee) sends incident.acknowledged and incident.assigned, which is what stops
// the SRE call-escalation ladder for an incident that lives only in Postgres.
func TestIncidentService_UpdateIncident_ClaimSendsStopSignals(t *testing.T) {
	engineer := domain.EntityRef{ID: "88888888-8888-8888-8888-888888888888", Name: "Jane Doe"}
	publisher := &mockEventPublisher{}
	svc := stopSignalFixture(t, publisher, incidentViewWith("NEW", nil), incidentViewWith("IN_PROGRESS", &engineer), nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	state := domain.IncidentStateInProgress
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &state, AssignedEngineerID: &engineer.ID}); err != nil {
		t.Fatalf("UpdateIncident: %v", err)
	}

	ack, ok := findPublishCall(publisher.calls, events.TypeIncidentAcknowledged)
	if !ok {
		t.Fatalf("incident.acknowledged not published; got %v", publishedTypes(publisher.calls))
	}
	var ackPayload events.IncidentAcknowledgedPayload
	if err := json.Unmarshal(ack.payload, &ackPayload); err != nil || ackPayload.PreviousState != "NEW" || ackPayload.NewState != "IN_PROGRESS" {
		t.Errorf("incident.acknowledged payload = %+v (err %v), want NEW -> IN_PROGRESS", ackPayload, err)
	}
	asg, ok := findPublishCall(publisher.calls, events.TypeIncidentAssigned)
	if !ok {
		t.Fatalf("incident.assigned not published; got %v", publishedTypes(publisher.calls))
	}
	var asgPayload events.IncidentAssignedPayload
	if err := json.Unmarshal(asg.payload, &asgPayload); err != nil || asgPayload.AssigneeID != engineer.ID || asgPayload.AssigneeName != "Jane Doe" {
		t.Errorf("incident.assigned payload = %+v (err %v), want %s / Jane Doe", asgPayload, err, engineer.ID)
	}
	if ack.entityID != testDeploymentUUID || asg.entityID != testDeploymentUUID {
		t.Errorf("events keyed by %q / %q, want the incident id", ack.entityID, asg.entityID)
	}
}

// TestIncidentService_UpdateIncident_NoStopSignalWithoutAChange: re-sending the state and assignee
// the incident already has, moving between two non-NEW states, or losing the before read sends
// nothing -- a no-op must not cancel a live ladder, and a guess is worse than silence.
func TestIncidentService_UpdateIncident_NoStopSignalWithoutAChange(t *testing.T) {
	engineer := domain.EntityRef{ID: "88888888-8888-8888-8888-888888888888", Name: "Jane Doe"}
	inProgress := domain.IncidentStateInProgress
	onHold := domain.IncidentStateOnHold
	for name, tc := range map[string]struct {
		before, after domain.IncidentView
		beforeErr     error
		state         *domain.IncidentState
	}{
		"same state and assignee re-sent": {incidentViewWith("IN_PROGRESS", &engineer), incidentViewWith("IN_PROGRESS", &engineer), nil, &inProgress},
		"not leaving NEW":                 {incidentViewWith("IN_PROGRESS", &engineer), incidentViewWith("ON_HOLD", &engineer), nil, &onHold},
		"before read failed":              {domain.IncidentView{}, incidentViewWith("IN_PROGRESS", &engineer), errors.New("db down"), &inProgress},
	} {
		t.Run(name, func(t *testing.T) {
			publisher := &mockEventPublisher{}
			svc := stopSignalFixture(t, publisher, tc.before, tc.after, tc.beforeErr)
			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
			if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: tc.state, AssignedEngineerID: &engineer.ID}); err != nil {
				t.Fatalf("UpdateIncident: %v", err)
			}
			for _, typ := range []events.Type{events.TypeIncidentAcknowledged, events.TypeIncidentAssigned} {
				if _, ok := findPublishCall(publisher.calls, typ); ok {
					t.Errorf("%s published for a no-op update", typ)
				}
			}
		})
	}
}

// testIncidentUUID is a fixed incident id for tests.
const testIncidentUUID = "66666666-6666-6666-6666-666666666666"
