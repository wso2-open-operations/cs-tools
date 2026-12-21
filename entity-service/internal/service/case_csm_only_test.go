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
	"slices"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type stubCSMOnlyItems struct {
	csmOnly bool
	err     error
}

func (s stubCSMOnlyItems) IsCatalogItemCSMOnly(context.Context, string) (bool, error) {
	return s.csmOnly, s.err
}

var (
	csmOnlyStaffScope      = AccessScope{Unrestricted: true}
	csmOnlyStaffViaCPScope = AccessScope{Unrestricted: true, ViaCustomerPortal: true}
	csmOnlyCustomerScope   = AccessScope{ProjectIDs: []string{"p1"}, ViaCustomerPortal: true}
)

func TestIsCSMPortalStaff(t *testing.T) {
	tests := []struct {
		name   string
		access AccessService
		want   bool
	}{
		{"CSM portal staff", stubAccess{scope: csmOnlyStaffScope}, true},
		{"staff via the customer portal", stubAccess{scope: csmOnlyStaffViaCPScope}, false},
		{"customer", stubAccess{scope: csmOnlyCustomerScope}, false},
		{"unresolvable caller", stubAccess{err: errors.New("no identity")}, false},
		{"no resolver", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isCSMPortalStaff(context.Background(), tt.access); got != tt.want {
				t.Fatalf("isCSMPortalStaff = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidateCSMOnlyCatalogItem(t *testing.T) {
	sr := domain.CreateCaseRequest{Type: "service_request", CatalogItemID: "9d48f18f-0ae3-466b-b0ab-fdd14038864b"}
	lookupErr := errors.New("db down")
	tests := []struct {
		name      string
		items     csmOnlyCatalogItems
		access    AccessService
		req       domain.CreateCaseRequest
		forbidden bool
		invalid   bool
		wantErr   error
	}{
		{name: "catalog item id not a UUID", items: stubCSMOnlyItems{csmOnly: true}, access: stubAccess{scope: csmOnlyStaffScope}, req: domain.CreateCaseRequest{Type: "service_request", CatalogItemID: "not-a-uuid"}, invalid: true},
		{name: "staff-only item, CSM portal staff", items: stubCSMOnlyItems{csmOnly: true}, access: stubAccess{scope: csmOnlyStaffScope}, req: sr},
		{name: "staff-only item, customer", items: stubCSMOnlyItems{csmOnly: true}, access: stubAccess{scope: csmOnlyCustomerScope}, req: sr, forbidden: true},
		{name: "staff-only item, staff via the customer portal", items: stubCSMOnlyItems{csmOnly: true}, access: stubAccess{scope: csmOnlyStaffViaCPScope}, req: sr, forbidden: true},
		{name: "staff-only item, unresolvable caller", items: stubCSMOnlyItems{csmOnly: true}, access: stubAccess{err: errors.New("no identity")}, req: sr, forbidden: true},
		{name: "ordinary item, customer", items: stubCSMOnlyItems{}, access: stubAccess{scope: csmOnlyCustomerScope}, req: sr},
		{name: "not a service request", items: stubCSMOnlyItems{csmOnly: true}, access: stubAccess{scope: csmOnlyCustomerScope}, req: domain.CreateCaseRequest{Type: "case"}},
		{name: "check not wired", items: nil, access: stubAccess{scope: csmOnlyCustomerScope}, req: sr},
		{name: "lookup fails", items: stubCSMOnlyItems{err: lookupErr}, access: stubAccess{scope: csmOnlyStaffScope}, req: sr, wantErr: lookupErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &caseService{access: tt.access}
			if tt.items != nil {
				s.csmOnlyItems = tt.items
			}
			err := s.validateCSMOnlyCatalogItem(context.Background(), tt.req)
			var forbidden *apierror.ForbiddenError
			var invalid *apierror.ValidationError
			switch {
			case tt.forbidden:
				if !errors.As(err, &forbidden) {
					t.Fatalf("err = %v, want ForbiddenError", err)
				}
			case tt.invalid:
				if !errors.As(err, &invalid) {
					t.Fatalf("err = %v, want ValidationError", err)
				}
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("err = %v, want nil", err)
			}
		})
	}
}

// panickingCSMOnlyItems fails the test if looked up: a caller who isn't CSM
// staff must take the usual path with no extra query.
type panickingCSMOnlyItems struct{ t *testing.T }

func (p panickingCSMOnlyItems) IsCatalogItemCSMOnly(context.Context, string) (bool, error) {
	p.t.Fatal("the catalog item was looked up for a caller who isn't CSM staff")
	return false, nil
}

func TestIsStaffOnlyItemRaisedByStaff(t *testing.T) {
	sr := domain.CreateCaseRequest{Type: "service_request", CatalogItemID: "9d48f18f-0ae3-466b-b0ab-fdd14038864b"}
	lookupErr := errors.New("db down")
	tests := []struct {
		name    string
		items   csmOnlyCatalogItems
		access  AccessService
		req     domain.CreateCaseRequest
		want    bool
		wantErr error
	}{
		{name: "staff-only item, CSM portal staff", items: stubCSMOnlyItems{csmOnly: true}, access: stubAccess{scope: csmOnlyStaffScope}, req: sr, want: true},
		{name: "ordinary item, CSM portal staff", items: stubCSMOnlyItems{}, access: stubAccess{scope: csmOnlyStaffScope}, req: sr},
		{name: "customer, not looked up", items: panickingCSMOnlyItems{t}, access: stubAccess{scope: csmOnlyCustomerScope}, req: sr},
		{name: "staff via the customer portal, not looked up", items: panickingCSMOnlyItems{t}, access: stubAccess{scope: csmOnlyStaffViaCPScope}, req: sr},
		{name: "catalog item id not a UUID", items: panickingCSMOnlyItems{t}, access: stubAccess{scope: csmOnlyStaffScope}, req: domain.CreateCaseRequest{Type: "service_request", CatalogItemID: "not-a-uuid"}},
		{name: "not a service request", items: panickingCSMOnlyItems{t}, access: stubAccess{scope: csmOnlyStaffScope}, req: domain.CreateCaseRequest{Type: "case"}},
		{name: "check not wired", items: nil, access: stubAccess{scope: csmOnlyStaffScope}, req: sr},
		{name: "lookup fails", items: stubCSMOnlyItems{err: lookupErr}, access: stubAccess{scope: csmOnlyStaffScope}, req: sr, wantErr: lookupErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &caseService{access: tt.access}
			if tt.items != nil {
				s.csmOnlyItems = tt.items
			}
			got, err := s.isStaffOnlyItemRaisedByStaff(context.Background(), tt.req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCatalogService_PassesCallerToRepo(t *testing.T) {
	ctx := context.Background()
	const productID = "00000000-0000-0000-0000-000000000001"
	const catalogID = "00000000-0000-0000-0000-000000000002"
	const itemID = "00000000-0000-0000-0000-000000000003"
	for _, tt := range []struct {
		name   string
		access AccessService
		want   bool
	}{
		{"CSM portal staff", stubAccess{scope: csmOnlyStaffScope}, true},
		{"customer", stubAccess{scope: csmOnlyCustomerScope}, false},
		{"no resolver", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubCatalogRepo{includeCSMOnly: !tt.want}
			svc := NewCatalogService(repo, tt.access)
			if _, err := svc.SearchCatalogs(ctx, domain.SearchCatalogsRequest{DeployedProductID: productID}); err != nil {
				t.Fatalf("SearchCatalogs: %v", err)
			}
			if repo.includeCSMOnly != tt.want {
				t.Fatalf("SearchCatalogs includeCSMOnly = %v, want %v", repo.includeCSMOnly, tt.want)
			}
			repo.includeCSMOnly = !tt.want
			if _, err := svc.GetCatalogItemVariables(ctx, catalogID, itemID); err != nil {
				t.Fatalf("GetCatalogItemVariables: %v", err)
			}
			if repo.includeCSMOnly != tt.want {
				t.Fatalf("GetCatalogItemVariables includeCSMOnly = %v, want %v", repo.includeCSMOnly, tt.want)
			}
		})
	}
}

func TestCaseService_CreateCase_StaffOnlyItemByStaffIsInternal(t *testing.T) {
	tests := []struct {
		name   string
		access stubAccess
		items  csmOnlyCatalogItems
		want   bool
	}{
		{"staff-only item, CSM portal staff", stubAccess{scope: csmOnlyStaffScope}, stubCSMOnlyItems{csmOnly: true}, true},
		{"ordinary item, CSM portal staff", stubAccess{scope: csmOnlyStaffScope}, stubCSMOnlyItems{}, false},
		{"ordinary item, customer", stubAccess{scope: csmOnlyCustomerScope}, stubCSMOnlyItems{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var created domain.CreateCaseRequest
			repo := &stubCaseRepo{
				createCase: func(_ context.Context, req domain.CreateCaseRequest) (domain.Case, error) {
					created = req
					return domain.Case{ID: "case-1"}, nil
				},
			}
			svc := WithCSMOnlyCatalogItemCheck(NewCaseService(repo, stubUserRepo{}, nil, tt.access, nil), tt.items)

			req := validServiceRequestCreateCaseRequest()
			req.CreatedBy = "system"
			if _, err := svc.CreateCase(context.Background(), req); err != nil {
				t.Fatalf("CreateCase: %v", err)
			}
			if created.IsInternal != tt.want {
				t.Fatalf("created IsInternal = %v, want %v", created.IsInternal, tt.want)
			}
		})
	}
}

func TestCaseRecipients_InternalCaseKeepsOnlyStaff(t *testing.T) {
	watchList := []domain.WatchListUser{{Email: "cre@wso2.com"}, {Email: "customer@example.com"}, {}}
	defaultWatchers := []string{"am@wso2.com", "owner@example.com"}
	for _, tt := range []struct {
		name     string
		internal bool
		want     []string
	}{
		{"internal case", true, []string{"cre@wso2.com", "am@wso2.com"}},
		{"ordinary case", false, []string{"cre@wso2.com", "customer@example.com", "am@wso2.com", "owner@example.com"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := caseRecipients(domain.CaseView{WatchList: watchList, IsInternal: tt.internal}, defaultWatchers)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("caseRecipients = %v, want %v", got, tt.want)
			}
		})
	}
}

// The case.created email for an internal case goes to WSO2 staff only: a
// customer on the watch list and a non-staff default watcher are both dropped.
func TestPublishCaseCreatedEvent_InternalCaseEmailsStaffOnly(t *testing.T) {
	pub := &mockEventPublisher{}
	cv := domain.CaseView{
		ID: "5e000000-0000-0000-0000-0000000d0044", Number: "CS0001", IsInternal: true,
		ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
		WatchList:      []domain.WatchListUser{{Email: "cre@wso2.com"}, {Email: "customer@example.com"}},
	}
	getCase := func(context.Context, string) (domain.CaseView, error) { return cv, nil }
	defaultWatchers := func(context.Context, string) ([]string, error) {
		return []string{"am@wso2.com", "owner@example.com"}, nil
	}

	publishCaseCreatedEvent(context.Background(), pub, getCase, nil, defaultWatchers, nil, nil, domain.CreateCaseRequest{Type: "service_request"}, cv.ID)

	if len(pub.calls) != 1 {
		t.Fatalf("published %v, want one case.created", publishedTypes(pub.calls))
	}
	var payload events.CaseCreatedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if want := []string{"cre@wso2.com", "am@wso2.com"}; !slices.Equal(payload.Recipients, want) {
		t.Errorf("Recipients = %v, want %v", payload.Recipients, want)
	}
}

// publishAnnouncementCreated runs publishCaseCreatedEvent for an announcement
// whose case view carries a watch list holding its author, standing in for a
// watcher row the announcement must ignore (the announcement audience is never
// sourced from the watch list). It returns the published recipients, or nil with
// published=false when nothing went out.
func publishAnnouncementCreated(t *testing.T, roleContacts, defaultWatchers []string) (recipients []string, published bool) {
	t.Helper()
	pub := &mockEventPublisher{}
	cv := domain.CaseView{
		ID: "00000000-0000-0000-0000-000000000001", Number: "CS0001",
		ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
		WatchList:      []domain.WatchListUser{{Email: "jane.doe@example.com"}},
	}
	getCase := func(context.Context, string) (domain.CaseView, error) { return cv, nil }
	byRole := func(context.Context, string, string) ([]string, error) { return roleContacts, nil }
	defaults := func(context.Context, string) ([]string, error) { return defaultWatchers, nil }

	publishCaseCreatedEvent(context.Background(), pub, getCase, announcementResolver(byRole, nil), defaults, nil, nil, domain.CreateCaseRequest{Type: "announcement", ProjectID: "proj-1"}, cv.ID)

	if len(pub.calls) == 0 {
		return nil, false
	}
	if len(pub.calls) != 1 {
		t.Fatalf("published %v, want at most one case.created", publishedTypes(pub.calls))
	}
	var payload events.CaseCreatedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload.Recipients, true
}

func TestPublishCaseCreatedEvent_AnnouncementRoleContactsAreRecipients(t *testing.T) {
	got, ok := publishAnnouncementCreated(t, []string{"john.roe@example.com"}, nil)
	if !ok {
		t.Fatal("nothing published, want one case.created")
	}
	if want := []string{"john.roe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

// With nobody in the role, the author on the watch list must not be emailed.
func TestPublishCaseCreatedEvent_AnnouncementNoRoleContactDoesNotFallBackToWatchList(t *testing.T) {
	if got, ok := publishAnnouncementCreated(t, nil, nil); ok {
		t.Fatalf("published to %v, want nothing", got)
	}
}

func TestPublishCaseCreatedEvent_AnnouncementNoRoleContactNotifiesOnlyDefaultWatchers(t *testing.T) {
	got, ok := publishAnnouncementCreated(t, nil, []string{"am@wso2.com"})
	if !ok {
		t.Fatal("nothing published, want one case.created to the default watchers")
	}
	if want := []string{"am@wso2.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

// A non-announcement type still notifies its watch list.
func TestPublishCaseCreatedEvent_NonAnnouncementStillUsesWatchList(t *testing.T) {
	pub := &mockEventPublisher{}
	cv := domain.CaseView{
		ID: "00000000-0000-0000-0000-000000000002", Number: "CS0002",
		ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
		WatchList:      []domain.WatchListUser{{Email: "jane.doe@example.com"}},
	}
	getCase := func(context.Context, string) (domain.CaseView, error) { return cv, nil }

	publishCaseCreatedEvent(context.Background(), pub, getCase, nil, nil, nil, nil, domain.CreateCaseRequest{Type: "service_request"}, cv.ID)

	if len(pub.calls) != 1 {
		t.Fatalf("published %v, want one case.created", publishedTypes(pub.calls))
	}
	var payload events.CaseCreatedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if want := []string{"jane.doe@example.com"}; !slices.Equal(payload.Recipients, want) {
		t.Errorf("Recipients = %v, want %v", payload.Recipients, want)
	}
}

// announcementEventFixture is an announcement case whose watch list holds its
// author (a stale row, as an earlier version subscribed the creator) and a
// locked stakeholder row, served by a stub repo whose role lookup records the
// role it was asked for.
type announcementEventFixture struct {
	svc       CaseService
	publisher *mockEventPublisher
	roles     *[]string
	repo      *stubCaseRepo
}

// classification is how the database classifies the announcement: "GENERAL",
// "SECURITY" (by type), "TAG" (type GENERAL but carrying the security tag) or
// "ERROR" (the classification read fails).
func newAnnouncementEventFixture(t *testing.T, classification string, contactsByRole map[string][]string) announcementEventFixture {
	t.Helper()
	announcementType := "GENERAL"
	if classification == "SECURITY" {
		announcementType = "SECURITY"
	}
	typ := "announcement"
	var roles []string
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			prior := domain.CaseStateWorkInProgress
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", Subject: "s", State: &prior,
				Type: &typ, AnnouncementType: &announcementType,
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList: []domain.WatchListUser{
					{Email: "jane.doe@example.com"},
					{Email: "am@wso2.com", Locked: true},
				},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
		announcementIsSecurity: func(context.Context, string) (bool, error) {
			switch classification {
			case "SECURITY", "TAG":
				return true, nil
			case "ERROR":
				return false, errors.New("classification unavailable")
			}
			return false, nil
		},
		projectContactEmailsByRole: func(_ context.Context, _, role string) ([]string, error) {
			roles = append(roles, role)
			return contactsByRole[role], nil
		},
		accountDefaultWatcherEmails: func(context.Context, string) ([]string, error) {
			return []string{"am@wso2.com"}, nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: "user-1", Email: "jane.doe@example.com", FirstName: "Jane", LastName: "Doe"}, nil
	}}
	publisher := &mockEventPublisher{}
	return announcementEventFixture{
		svc:       NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, nil),
		publisher: publisher,
		roles:     &roles,
		repo:      repo,
	}
}

func publishedRecipients(t *testing.T, pub *mockEventPublisher, eventType events.Type) ([]string, []string) {
	t.Helper()
	if len(pub.calls) != 1 || pub.calls[0].eventType != eventType {
		t.Fatalf("published %v, want one %s", publishedTypes(pub.calls), eventType)
	}
	var payload struct {
		Recipients         []string `json:"recipients"`
		CustomerRecipients []string `json:"customerRecipients"`
	}
	if err := json.Unmarshal(pub.calls[0].payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload.Recipients, payload.CustomerRecipients
}

// A comment on an announcement goes to the people the announcement itself went
// to (role contacts and default watchers), not to its author for having made it.
func TestAnnouncementCommentAdded_NotifiesRoleContactsNotAuthor(t *testing.T) {
	f := newAnnouncementEventFixture(t, "GENERAL", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, customers := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com", "john.roe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
	if want := []string{"john.roe@example.com"}; !slices.Equal(customers, want) {
		t.Errorf("CustomerRecipients = %v, want %v", customers, want)
	}
	if !slices.Equal(*f.roles, []string{"PORTAL_USER"}) {
		t.Errorf("role lookups = %v, want [PORTAL_USER]", *f.roles)
	}
}

func TestAnnouncementCommentAdded_SecurityAnnouncementUsesSecurityContacts(t *testing.T) {
	f := newAnnouncementEventFixture(t, "SECURITY", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}, "SECURITY_CONTACT": {"sam.poe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(*f.roles, []string{"SECURITY_CONTACT"}) {
		t.Errorf("role lookups = %v, want [SECURITY_CONTACT]", *f.roles)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com", "sam.poe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v (portal users must not be included)", got, want)
	}
}

// A security announcement in a project with no security contact goes to its
// portal users, on a later event as on creation.
func TestAnnouncementCommentAdded_SecurityWithoutSecurityContactFallsBackToPortalUsers(t *testing.T) {
	f := newAnnouncementEventFixture(t, "SECURITY", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(*f.roles, []string{"SECURITY_CONTACT", "PORTAL_USER"}) {
		t.Errorf("role lookups = %v, want [SECURITY_CONTACT PORTAL_USER]", *f.roles)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com", "john.roe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

// A general announcement never looks up security contacts.
func TestAnnouncementCommentAdded_GeneralNeverLooksUpSecurityContacts(t *testing.T) {
	f := newAnnouncementEventFixture(t, "GENERAL", map[string][]string{"SECURITY_CONTACT": {"sam.poe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(*f.roles, []string{"PORTAL_USER"}) {
		t.Errorf("role lookups = %v, want [PORTAL_USER]", *f.roles)
	}
}

// publishSecurityAnnouncementCreated runs case.created for a security
// announcement against a role-aware contact lookup, returning the recipients
// and the roles looked up.
func publishSecurityAnnouncementCreated(t *testing.T, security bool, contactsByRole map[string][]string, hasSecurityContact func(context.Context, string) (bool, error), defaultWatchers []string) (recipients []string, published bool, roles []string) {
	t.Helper()
	pub := &mockEventPublisher{}
	cv := domain.CaseView{
		ID: "00000000-0000-0000-0000-000000000004", Number: "CS0004",
		ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
	}
	getCase := func(context.Context, string) (domain.CaseView, error) { return cv, nil }
	byRole := func(_ context.Context, _, role string) ([]string, error) {
		roles = append(roles, role)
		return contactsByRole[role], nil
	}
	defaults := func(context.Context, string) ([]string, error) { return defaultWatchers, nil }

	publishCaseCreatedEvent(context.Background(), pub, getCase, announcementResolver(byRole, hasSecurityContact), defaults, nil, nil, domain.CreateCaseRequest{Type: "announcement", ProjectID: "proj-1", IsSecurityAnnouncement: security}, cv.ID)

	if len(pub.calls) == 0 {
		return nil, false, roles
	}
	var payload events.CaseCreatedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload.Recipients, true, roles
}

func TestPublishCaseCreatedEvent_SecurityAnnouncementPrefersSecurityContacts(t *testing.T) {
	got, ok, roles := publishSecurityAnnouncementCreated(t, true, map[string][]string{
		"PORTAL_USER": {"john.roe@example.com"}, "SECURITY_CONTACT": {"sam.poe@example.com"},
	}, nil, nil)
	if !ok || !slices.Equal(got, []string{"sam.poe@example.com"}) {
		t.Errorf("Recipients = %v (published %v), want only the security contact", got, ok)
	}
	if !slices.Equal(roles, []string{"SECURITY_CONTACT"}) {
		t.Errorf("role lookups = %v, want [SECURITY_CONTACT]", roles)
	}
}

func TestPublishCaseCreatedEvent_SecurityAnnouncementFallsBackToPortalUsers(t *testing.T) {
	got, ok, roles := publishSecurityAnnouncementCreated(t, true, map[string][]string{"PORTAL_USER": {"john.roe@example.com"}}, nil, nil)
	if !ok || !slices.Equal(got, []string{"john.roe@example.com"}) {
		t.Errorf("Recipients = %v (published %v), want the portal user", got, ok)
	}
	if !slices.Equal(roles, []string{"SECURITY_CONTACT", "PORTAL_USER"}) {
		t.Errorf("role lookups = %v, want [SECURITY_CONTACT PORTAL_USER]", roles)
	}
}

func TestPublishCaseCreatedEvent_SecurityAnnouncementWithNoContactsNotifiesOnlyDefaultWatchers(t *testing.T) {
	if got, ok, _ := publishSecurityAnnouncementCreated(t, true, nil, nil, nil); ok {
		t.Errorf("published to %v, want nothing", got)
	}
	got, ok, _ := publishSecurityAnnouncementCreated(t, true, nil, nil, []string{"am@wso2.com"})
	if !ok || !slices.Equal(got, []string{"am@wso2.com"}) {
		t.Errorf("Recipients = %v (published %v), want only the default watcher", got, ok)
	}
}

func TestPublishCaseCreatedEvent_GeneralAnnouncementIgnoresSecurityContacts(t *testing.T) {
	got, ok, roles := publishSecurityAnnouncementCreated(t, false, map[string][]string{
		"PORTAL_USER": {"john.roe@example.com"}, "SECURITY_CONTACT": {"sam.poe@example.com"},
	}, nil, nil)
	if !ok || !slices.Equal(got, []string{"john.roe@example.com"}) {
		t.Errorf("Recipients = %v (published %v), want only the portal user", got, ok)
	}
	if !slices.Equal(roles, []string{"PORTAL_USER"}) {
		t.Errorf("role lookups = %v, want [PORTAL_USER]", roles)
	}
}

// A work note stays staff-only: the role contact is dropped.
func TestAnnouncementCommentAdded_WorkNoteStaysStaffOnly(t *testing.T) {
	f := newAnnouncementEventFixture(t, "GENERAL", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeWorkNote, Content: "Internal note"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

func TestAnnouncementStatusChanged_NotifiesRoleContactsNotAuthor(t *testing.T) {
	f := newAnnouncementEventFixture(t, "GENERAL", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}})
	newState := domain.CaseStateWaitingOnWSO2
	if _, err := f.svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeStatusChanged)
	if want := []string{"am@wso2.com", "john.roe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

// createAndCountCreatorSubscriptions creates a case of reqType and returns how
// many times the creator was subscribed to its watch list.
func createAndCountCreatorSubscriptions(t *testing.T, req domain.CreateCaseRequest) int {
	t.Helper()
	subscribed := 0
	repo := &stubCaseRepo{
		createCase: func(_ context.Context, r domain.CreateCaseRequest) (domain.Case, error) {
			return domain.Case{ID: "00000000-0000-0000-0000-000000000003", Number: "CS0003", CreatedBy: r.CreatedBy}, nil
		},
		addCaseWatcherByEmailIfAbsent: func(context.Context, string, string) error {
			subscribed++
			return nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: "user-1", Email: "jane.doe@example.com"}, nil
	}}
	svc := NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.CreateCase(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return subscribed
}

func TestCreateCase_AnnouncementDoesNotSubscribeCreator(t *testing.T) {
	if n := createAndCountCreatorSubscriptions(t, validAnnouncementCreateCaseRequest()); n != 0 {
		t.Errorf("creator subscribed %d times for an announcement, want 0", n)
	}
}

func TestCreateCase_OtherTypesStillSubscribeCreator(t *testing.T) {
	if n := createAndCountCreatorSubscriptions(t, validCreateCaseRequest()); n != 1 {
		t.Errorf("creator subscribed %d times for a case, want 1", n)
	}
}

// A general-typed announcement carrying the security tag is a security
// announcement: only the security contacts get a comment, never the portal
// users, who cannot see it.
func TestAnnouncementCommentAdded_TagOnlySecurityAnnouncementUsesSecurityContacts(t *testing.T) {
	f := newAnnouncementEventFixture(t, "TAG", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}, "SECURITY_CONTACT": {"sam.poe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com", "sam.poe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

func TestAnnouncementCommentAdded_TagOnlySecurityWithoutSecurityContactFallsBackToPortalUsers(t *testing.T) {
	f := newAnnouncementEventFixture(t, "TAG", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com", "john.roe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

// If the classification cannot be read the announcement is treated as
// security: the audience is never widened by an error.
func TestAnnouncementCommentAdded_ClassificationErrorIsTreatedAsSecurity(t *testing.T) {
	f := newAnnouncementEventFixture(t, "ERROR", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}, "SECURITY_CONTACT": {"sam.poe@example.com"}})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com", "sam.poe@example.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

// announcementResolver binds resolveAnnouncementContacts to a role lookup and
// a security-contact check the way caseService.announcementContactEmails binds
// it to the repository. A nil check means "the project has none".
func announcementResolver(byRole func(context.Context, string, string) ([]string, error), hasSecurityContact func(context.Context, string) (bool, error)) func(context.Context, string, bool) ([]string, error) {
	if hasSecurityContact == nil {
		hasSecurityContact = func(context.Context, string) (bool, error) { return false, nil }
	}
	return func(ctx context.Context, projectID string, security bool) ([]string, error) {
		return resolveAnnouncementContacts(ctx, byRole, hasSecurityContact, projectID, security)
	}
}

func hasSecurityContact(v bool) func(context.Context, string) (bool, error) {
	return func(context.Context, string) (bool, error) { return v, nil }
}

// A security contact the database counts (state unset) but that has no
// emailable state: the portal users are denied the announcement, so they must
// not receive it. Only the default watchers do.
func TestPublishCaseCreatedEvent_SecurityAnnouncementWithUnemailableSecurityContactDoesNotFallBack(t *testing.T) {
	contacts := map[string][]string{"PORTAL_USER": {"john.roe@example.com"}}
	got, ok, _ := publishSecurityAnnouncementCreated(t, true, contacts, hasSecurityContact(true), nil)
	if ok {
		t.Errorf("published to %v, want nothing", got)
	}
	got, ok, _ = publishSecurityAnnouncementCreated(t, true, contacts, hasSecurityContact(true), []string{"am@wso2.com"})
	if !ok || !slices.Equal(got, []string{"am@wso2.com"}) {
		t.Errorf("Recipients = %v (published %v), want only the default watcher", got, ok)
	}
}

// If the check fails, no fallback: an error never widens the audience.
func TestPublishCaseCreatedEvent_SecurityAnnouncementContactCheckErrorDoesNotFallBack(t *testing.T) {
	failing := func(context.Context, string) (bool, error) { return false, errors.New("check unavailable") }
	got, ok, _ := publishSecurityAnnouncementCreated(t, true, map[string][]string{"PORTAL_USER": {"john.roe@example.com"}}, failing, []string{"am@wso2.com"})
	if !ok || !slices.Equal(got, []string{"am@wso2.com"}) {
		t.Errorf("Recipients = %v (published %v), want only the default watcher", got, ok)
	}
}

// With emailable security contacts the check is not consulted at all.
func TestPublishCaseCreatedEvent_SecurityAnnouncementWithSecurityEmailsSkipsTheContactCheck(t *testing.T) {
	called := false
	check := func(context.Context, string) (bool, error) { called = true; return false, nil }
	got, ok, _ := publishSecurityAnnouncementCreated(t, true, map[string][]string{"SECURITY_CONTACT": {"sam.poe@example.com"}, "PORTAL_USER": {"john.roe@example.com"}}, check, nil)
	if !ok || !slices.Equal(got, []string{"sam.poe@example.com"}) {
		t.Errorf("Recipients = %v (published %v), want only the security contact", got, ok)
	}
	if called {
		t.Error("the security-contact check ran although security contact emails were found")
	}
}

// The same rule on a later event.
func TestAnnouncementCommentAdded_UnemailableSecurityContactDoesNotFallBackToPortalUsers(t *testing.T) {
	f := newAnnouncementEventFixture(t, "SECURITY", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}})
	f.repo.projectHasSecurityContact = hasSecurityContact(true)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

func TestAnnouncementCommentAdded_SecurityContactCheckErrorDoesNotFallBackToPortalUsers(t *testing.T) {
	f := newAnnouncementEventFixture(t, "SECURITY", map[string][]string{"PORTAL_USER": {"john.roe@example.com"}})
	f.repo.projectHasSecurityContact = func(context.Context, string) (bool, error) { return false, errors.New("check unavailable") }
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "An update"}
	if _, err := f.svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := publishedRecipients(t, f.publisher, events.TypeCommentAdded)
	if want := []string{"am@wso2.com"}; !slices.Equal(got, want) {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}
