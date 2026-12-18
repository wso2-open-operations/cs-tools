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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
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

	publishCaseCreatedEvent(context.Background(), pub, getCase, nil, defaultWatchers, nil, domain.CreateCaseRequest{Type: "service_request"}, cv.ID)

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
// whose watch list holds only its author (as CreateCase leaves it), returning
// the published recipients, or nil with published=false when nothing went out.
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

	publishCaseCreatedEvent(context.Background(), pub, getCase, byRole, defaults, nil, domain.CreateCaseRequest{Type: "announcement", ProjectID: "proj-1"}, cv.ID)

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

	publishCaseCreatedEvent(context.Background(), pub, getCase, nil, nil, nil, domain.CreateCaseRequest{Type: "service_request"}, cv.ID)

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
