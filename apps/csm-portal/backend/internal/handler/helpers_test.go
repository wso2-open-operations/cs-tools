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

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/directory"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/updates"
)

// testUser is the authenticated user injected into request contexts. UserID is
// the identity provider's user id carried on the gateway-validated token — it
// is NOT the platform's own user record id (see testPlatformUserID). Roles
// holds every test role testAccessConfig() (access_test.go) grants a
// permission for, so testUser passes every viewer-audience handler's gate
// by default (PermViewerAccess, PermUsageMetricsViewer) — a test needing to
// exercise a denial builds its own narrower *middleware.UserInfo instead
// (see e.g. reports_test.go's
// TestGenerateTimelogsBreakdownReport_RejectsMissingViewerAccess).
var testUser = &middleware.UserInfo{
	Email:  "agent@example.com",
	UserID: "f2d9bf5b-7067-43dc-8578-802c8623af5d",
	Roles: []string{
		"test-sales-solutions", "test-escalator", "test-attachment-downloader",
		"test-usage-metrics-viewer", "test-viewer",
	},
}

// viewerAccessGuard is the shared AccessGuard every /spl/* handler test wires
// its handler with, built from the same testAccessConfig() (access_test.go)
// every non-SPL handler test already uses — one guard, one set of test role
// names, for the whole package.
var viewerAccessGuard = NewAccessGuard(testAccessConfig())

// testPlatformUserID is the id GET /users/me resolves for testUser: the
// platform's own user record id, from a different id space than
// testUser.UserID. Any check comparing a platform record's user reference
// against the caller must use this one; the two values are deliberately kept
// distinct here so a regression back to the token claim fails the tests.
const testPlatformUserID = "94a1b01b-1b3c-f050-cb68-98aebd4bcb27"

// withUser returns r with testUser stored in its context.
func withUser(r *http.Request) *http.Request {
	return r.WithContext(middleware.WithUserInfo(r.Context(), testUser))
}

// testCsEngineerUser holds PermWrite (test-cs-engineer) -- unlike testUser
// (deliberately SPL-only, see its own doc comment), for CreateCaseComment
// subtests exercising the PermWrite narrowing PermCreateWorkNote's own doc
// comment describes: a non-work_note (customer-visible) comment needs full
// PermWrite, which testUser doesn't hold. Identity resolution for the
// ownership check (resolveCurrentUserID) goes through the mocked entity
// client's GetUserMe, not this struct's own fields, so which UserInfo is
// injected doesn't affect it.
var testCsEngineerUser = &middleware.UserInfo{
	Email:  "engineer@example.com",
	UserID: "f2d9bf5b-7067-43dc-8578-802c8623af5e",
	Roles:  []string{"test-cs-engineer"},
}

// withCsEngineerUser returns r with testCsEngineerUser stored in its context.
func withCsEngineerUser(r *http.Request) *http.Request {
	return r.WithContext(middleware.WithUserInfo(r.Context(), testCsEngineerUser))
}

// testWorknoteCreatorUser holds ONLY PermCreateWorkNote (test-worknote-creator)
// -- not PermWrite -- for CreateCaseComment subtests pinning the boundary
// PermCreateWorkNote's own doc comment describes: this caller may post a
// work_note, never anything else.
var testWorknoteCreatorUser = &middleware.UserInfo{
	Email:     "worknote-creator@example.com",
	UserID:    "f2d9bf5b-7067-43dc-8578-802c8623af5f",
	FirstName: "Worknote",
	LastName:  "Creator",
	Roles:     []string{"test-worknote-creator"},
}

// withWorknoteCreatorUser returns r with testWorknoteCreatorUser stored in its context.
func withWorknoteCreatorUser(r *http.Request) *http.Request {
	return r.WithContext(middleware.WithUserInfo(r.Context(), testWorknoteCreatorUser))
}

// testProductTeamUser holds ONLY PermViewIncidents/PermCreateIncidentComment
// (test-product-team) -- not PermWrite -- for CreateIncidentComment
// subtests pinning the restricted-project boundary (see
// IncidentHandler.restrictedProjectTypes' own doc comment).
var testProductTeamUser = &middleware.UserInfo{
	Email:     "product-team@example.com",
	UserID:    "f2d9bf5b-7067-43dc-8578-802c8623af60",
	FirstName: "Product",
	LastName:  "Team",
	Roles:     []string{"test-product-team"},
}

// withProductTeamUser returns r with testProductTeamUser stored in its context.
func withProductTeamUser(r *http.Request) *http.Request {
	return r.WithContext(middleware.WithUserInfo(r.Context(), testProductTeamUser))
}

// ----- assertion helpers -----

// assertStatus fails if the recorded status code differs from want.
func assertStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Errorf("status = %d, want %d; body: %s", w.Code, want, w.Body.String())
	}
}

// assertContentType fails if the Content-Type header differs from want.
func assertContentType(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	if ct := w.Header().Get("Content-Type"); ct != want {
		t.Errorf("Content-Type = %q, want %q", ct, want)
	}
}

// assertErrorMessage decodes {"message":"..."} and checks the message field.
func assertErrorMessage(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	var body struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v; raw: %s", err, w.Body.String())
	}
	if body.Message != want {
		t.Errorf("message = %q, want %q", body.Message, want)
	}
}

// decodeJSON decodes the recorder body into T and returns it.
func decodeJSON[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(w.Body).Decode(&v); err != nil {
		t.Fatalf("decode response body: %v; raw: %s", err, w.Body.String())
	}
	return v
}

// ----- mock entity case client -----

type mockEntityCaseClient struct {
	createCaseProductWorkItemFn func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	createCaseFn                func(ctx context.Context, body []byte) ([]byte, error)
	patchCaseFn                 func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	createCaseCommentFn         func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	searchCommentsFn            func(ctx context.Context, body []byte) ([]byte, error)
	searchCaseEscalationsFn     func(ctx context.Context, caseID string) ([]byte, error)
	createCaseEscalationFn      func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	searchCaseActivitiesFn      func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	searchCasesFn               func(ctx context.Context, body []byte) ([]byte, error)
	aggregateCasesFn            func(ctx context.Context, body []byte) ([]byte, error)
	volumeTrendFn               func(ctx context.Context, body []byte) ([]byte, error)
	searchFeedbackFn            func(ctx context.Context, body []byte) ([]byte, error)
	aggregateFeedbackFn         func(ctx context.Context, body []byte) ([]byte, error)
	getCaseFn                   func(ctx context.Context, caseID string) ([]byte, error)
	getProductRepoMappingFn     func(ctx context.Context, name string) ([]byte, error)
	searchDeployedProductsFn    func(ctx context.Context, body []byte) ([]byte, error)
	searchCaseAttachmentsFn     func(ctx context.Context, body []byte) ([]byte, error)
	getCaseAttachmentFn         func(ctx context.Context, attachmentID string) ([]byte, error)
	confirmCaseAttachmentFn     func(ctx context.Context, attachmentID string) ([]byte, error)
	createCallRequestFn         func(ctx context.Context, body []byte) ([]byte, error)
	searchCallRequestsFn        func(ctx context.Context, body []byte) ([]byte, error)
	searchAllCallRequestsFn     func(ctx context.Context, body []byte) ([]byte, error)
	patchCallRequestFn          func(ctx context.Context, callRequestID string, body []byte) ([]byte, error)
	createCaseGithubIssueFn     func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	addCaseTagFn                func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	removeCaseTagFn             func(ctx context.Context, caseID, tagID string) ([]byte, error)
	searchTagsFn                func(ctx context.Context, body []byte) ([]byte, error)
	getCatalogItemVariablesFn   func(ctx context.Context, catalogID, catalogItemID string) ([]byte, error)
	getUserMeFn                 func(ctx context.Context) ([]byte, error)
	createUserFn                func(ctx context.Context, body []byte) ([]byte, error)
	createPendingVerificationFn func(ctx context.Context, body []byte) ([]byte, error)
	// getChangeRequestFn/getIncidentFn back the attachmentStorageEntityClient
	// interface (see attachment_storage.go) so this same mock serves
	// AttachmentStorageHandler's per-reference-type access checks.
	getChangeRequestFn func(ctx context.Context, id string) ([]byte, error)
	getIncidentFn      func(ctx context.Context, id string) ([]byte, error)
}

func (m *mockEntityCaseClient) GetChangeRequest(ctx context.Context, id string) ([]byte, error) {
	if m.getChangeRequestFn != nil {
		return m.getChangeRequestFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) GetIncident(ctx context.Context, id string) ([]byte, error) {
	if m.getIncidentFn != nil {
		return m.getIncidentFn(ctx, id)
	}
	return []byte(`{}`), nil
}

// GetUserMe defaults to the platform user record for testUser: note the id is
// deliberately NOT testUser.UserID, mirroring production where the identity
// provider's user id and the platform's own record id are unrelated values.
func (m *mockEntityCaseClient) GetUserMe(ctx context.Context) ([]byte, error) {
	if m.getUserMeFn != nil {
		return m.getUserMeFn(ctx)
	}
	return []byte(`{"id":"` + testPlatformUserID + `","email":"` + testUser.Email + `"}`), nil
}

func (m *mockEntityCaseClient) CreateUser(ctx context.Context, body []byte) ([]byte, error) {
	if m.createUserFn != nil {
		return m.createUserFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) CreatePendingVerification(ctx context.Context, body []byte) ([]byte, error) {
	if m.createPendingVerificationFn != nil {
		return m.createPendingVerificationFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) CreateCase(ctx context.Context, body []byte) ([]byte, error) {
	if m.createCaseFn != nil {
		return m.createCaseFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) PatchCase(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.patchCaseFn != nil {
		return m.patchCaseFn(ctx, caseID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) CreateCaseComment(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.createCaseCommentFn != nil {
		return m.createCaseCommentFn(ctx, caseID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) SearchComments(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchCommentsFn != nil {
		return m.searchCommentsFn(ctx, body)
	}
	return []byte(`{"comments":[],"total":0,"limit":20,"offset":0,"hasMore":false}`), nil
}

func (m *mockEntityCaseClient) SearchCaseEscalations(ctx context.Context, caseID string) ([]byte, error) {
	if m.searchCaseEscalationsFn != nil {
		return m.searchCaseEscalationsFn(ctx, caseID)
	}
	return []byte(`{"escalations":[]}`), nil
}

func (m *mockEntityCaseClient) CreateCaseEscalation(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.createCaseEscalationFn != nil {
		return m.createCaseEscalationFn(ctx, caseID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) SearchCaseActivities(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.searchCaseActivitiesFn != nil {
		return m.searchCaseActivitiesFn(ctx, caseID, body)
	}
	return []byte(`{"activities":[],"total":0,"limit":20,"offset":0,"hasMore":false}`), nil
}

func (m *mockEntityCaseClient) SearchCases(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchCasesFn != nil {
		return m.searchCasesFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) AggregateCases(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateCasesFn != nil {
		return m.aggregateCasesFn(ctx, body)
	}
	return []byte(`{"groups":[],"othersCount":0,"totalRecords":0}`), nil
}

func (m *mockEntityCaseClient) VolumeTrend(ctx context.Context, body []byte) ([]byte, error) {
	if m.volumeTrendFn != nil {
		return m.volumeTrendFn(ctx, body)
	}
	return []byte(`{"days":30,"series":[]}`), nil
}

func (m *mockEntityCaseClient) SearchFeedback(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchFeedbackFn != nil {
		return m.searchFeedbackFn(ctx, body)
	}
	return []byte(`{"results":[],"totalRecords":0}`), nil
}

func (m *mockEntityCaseClient) AggregateFeedback(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateFeedbackFn != nil {
		return m.aggregateFeedbackFn(ctx, body)
	}
	return []byte(`{"buckets":[],"totalRecords":0}`), nil
}

func (m *mockEntityCaseClient) GetCase(ctx context.Context, caseID string) ([]byte, error) {
	if m.getCaseFn != nil {
		return m.getCaseFn(ctx, caseID)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) GetProductRepoMapping(ctx context.Context, name string) ([]byte, error) {
	if m.getProductRepoMappingFn != nil {
		return m.getProductRepoMappingFn(ctx, name)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) SearchDeployedProducts(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchDeployedProductsFn != nil {
		return m.searchDeployedProductsFn(ctx, body)
	}
	return []byte(`{"deployedProducts":[],"hasMore":false}`), nil
}

func (m *mockEntityCaseClient) SearchCaseAttachments(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchCaseAttachmentsFn != nil {
		return m.searchCaseAttachmentsFn(ctx, body)
	}
	return []byte(`{"attachments":[],"total":0,"limit":20,"offset":0,"hasMore":false}`), nil
}

func (m *mockEntityCaseClient) CreateCallRequest(ctx context.Context, body []byte) ([]byte, error) {
	if m.createCallRequestFn != nil {
		return m.createCallRequestFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) SearchCallRequests(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchCallRequestsFn != nil {
		return m.searchCallRequestsFn(ctx, body)
	}
	return []byte(`{"callRequests":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityCaseClient) SearchAllCallRequests(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchAllCallRequestsFn != nil {
		return m.searchAllCallRequestsFn(ctx, body)
	}
	return []byte(`{"callRequests":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityCaseClient) PatchCallRequest(ctx context.Context, callRequestID string, body []byte) ([]byte, error) {
	if m.patchCallRequestFn != nil {
		return m.patchCallRequestFn(ctx, callRequestID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) CreateCaseGithubIssue(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.createCaseGithubIssueFn != nil {
		return m.createCaseGithubIssueFn(ctx, caseID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) CreateCaseProductWorkItem(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.createCaseProductWorkItemFn != nil {
		return m.createCaseProductWorkItemFn(ctx, caseID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityCaseClient) AddCaseTag(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.addCaseTagFn != nil {
		return m.addCaseTagFn(ctx, caseID, body)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111","label":"micro-gw","color":null}`), nil
}

func (m *mockEntityCaseClient) RemoveCaseTag(ctx context.Context, caseID, tagID string) ([]byte, error) {
	if m.removeCaseTagFn != nil {
		return m.removeCaseTagFn(ctx, caseID, tagID)
	}
	return nil, nil
}

func (m *mockEntityCaseClient) SearchTags(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchTagsFn != nil {
		return m.searchTagsFn(ctx, body)
	}
	return []byte(`{"tags":[]}`), nil
}

func (m *mockEntityCaseClient) GetCatalogItemVariables(ctx context.Context, catalogID, catalogItemID string) ([]byte, error) {
	if m.getCatalogItemVariablesFn != nil {
		return m.getCatalogItemVariablesFn(ctx, catalogID, catalogItemID)
	}
	return []byte(`{"variables":[]}`), nil
}

// ----- mock updates client -----

type mockUpdatesClient struct {
	productFn func(ctx context.Context) ([]updates.ProductUpdateLevel, error)
	searchFn  func(ctx context.Context, payload updates.SearchPayload, email string) (map[string]updates.UpdateLevelGroup, error)
}

func (m *mockUpdatesClient) GetProductUpdateLevels(ctx context.Context) ([]updates.ProductUpdateLevel, error) {
	if m.productFn != nil {
		return m.productFn(ctx)
	}
	return []updates.ProductUpdateLevel{}, nil
}

func (m *mockUpdatesClient) SearchUpdatesBetweenUpdateLevels(ctx context.Context, payload updates.SearchPayload, email string) (map[string]updates.UpdateLevelGroup, error) {
	if m.searchFn != nil {
		return m.searchFn(ctx, payload, email)
	}
	return map[string]updates.UpdateLevelGroup{}, nil
}

// ----- mock SCIM client -----

type mockSCIMClient struct {
	searchUserFn         func(ctx context.Context, email string) (*scim.UserInfo, error)
	searchExternalUserFn func(ctx context.Context, email string) (*scim.ExternalUserInfo, error)
	updateUserPhoneFn    func(ctx context.Context, userID, mobile string) (*string, error)
	getRoleFn            func(ctx context.Context, roleID string) ([]scim.RoleMember, error)
	getUserByIDFn        func(ctx context.Context, userID string) (scim.UserAssignments, error)
	lookupEmailByIDFn    func(ctx context.Context, userID string) (string, error)
	addRoleMembersFn     func(ctx context.Context, roleID string, emails []string) error
	removeRoleMembersFn  func(ctx context.Context, roleID string, emails []string) error
}

func (m *mockSCIMClient) SearchUser(ctx context.Context, email string) (*scim.UserInfo, error) {
	if m.searchUserFn != nil {
		return m.searchUserFn(ctx, email)
	}
	return nil, nil
}

func (m *mockSCIMClient) SearchExternalUser(ctx context.Context, email string) (*scim.ExternalUserInfo, error) {
	if m.searchExternalUserFn != nil {
		return m.searchExternalUserFn(ctx, email)
	}
	return nil, nil
}

func (m *mockSCIMClient) UpdateUserPhone(ctx context.Context, userID, mobile string) (*string, error) {
	if m.updateUserPhoneFn != nil {
		return m.updateUserPhoneFn(ctx, userID, mobile)
	}
	return nil, nil
}

func (m *mockSCIMClient) GetRole(ctx context.Context, roleID string) ([]scim.RoleMember, error) {
	if m.getRoleFn != nil {
		return m.getRoleFn(ctx, roleID)
	}
	return nil, nil
}

func (m *mockSCIMClient) GetUserByID(ctx context.Context, userID string) (scim.UserAssignments, error) {
	if m.getUserByIDFn != nil {
		return m.getUserByIDFn(ctx, userID)
	}
	return scim.UserAssignments{}, nil
}

func (m *mockSCIMClient) AddRoleMembers(ctx context.Context, roleID string, emails []string) error {
	if m.addRoleMembersFn != nil {
		return m.addRoleMembersFn(ctx, roleID, emails)
	}
	return nil
}

func (m *mockSCIMClient) LookupEmailByID(ctx context.Context, userID string) (string, error) {
	if m.lookupEmailByIDFn != nil {
		return m.lookupEmailByIDFn(ctx, userID)
	}
	return "", nil
}

func (m *mockSCIMClient) RemoveRoleMembers(ctx context.Context, roleID string, emails []string) error {
	if m.removeRoleMembersFn != nil {
		return m.removeRoleMembersFn(ctx, roleID, emails)
	}
	return nil
}

// ----- mock entity user client -----

type mockEntityUserClient struct {
	getUserMeFn              func(ctx context.Context) ([]byte, error)
	patchUserMeFn            func(ctx context.Context, body []byte) ([]byte, error)
	searchUsersFn            func(ctx context.Context, body []byte) ([]byte, error)
	getUserFn                func(ctx context.Context, id string) ([]byte, error)
	getUsersByIDsFn          func(ctx context.Context, body []byte) ([]byte, error)
	listSavedFilterViewsFn   func(ctx context.Context, listKey string) ([]byte, error)
	saveSavedFilterViewFn    func(ctx context.Context, body []byte) ([]byte, error)
	deleteSavedFilterViewFn  func(ctx context.Context, listKey, name string) ([]byte, error)
	reorderSavedFilterViewFn func(ctx context.Context, body []byte) ([]byte, error)
	createUserFn             func(ctx context.Context, body []byte) ([]byte, error)
	updateUserFn             func(ctx context.Context, id string, body []byte) ([]byte, error)
}

func (m *mockEntityUserClient) UpdateUser(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateUserFn != nil {
		return m.updateUserFn(ctx, id, body)
	}
	return []byte(`{"message":"User updated successfully","user":{"id":"` + id + `"}}`), nil
}

func (m *mockEntityUserClient) CreateUser(ctx context.Context, body []byte) ([]byte, error) {
	if m.createUserFn != nil {
		return m.createUserFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityUserClient) GetUser(ctx context.Context, id string) ([]byte, error) {
	if m.getUserFn != nil {
		return m.getUserFn(ctx, id)
	}
	return []byte(`{"id":"` + id + `","email":"","roles":[],"groups":[],"teams":[]}`), nil
}

func (m *mockEntityUserClient) GetUsersByIDs(ctx context.Context, body []byte) ([]byte, error) {
	if m.getUsersByIDsFn != nil {
		return m.getUsersByIDsFn(ctx, body)
	}
	return []byte(`{"users":[]}`), nil
}

// testTeamRegistry is a representative registry in its configured wire form: an
// account-based team with a family and a backing group id, a bare row with
// neither (some real rows legitimately have only two fields), and a team from
// the other discipline. Every name is an invented placeholder.
const testTeamRegistry = "abt-1|ABT One|cre-abt|aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa," +
	"abt-2|ABT Two," +
	"beta|Beta Team|sre-abt|bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

// testRoles is a two-entry allow-list, small enough that "the catalogue is
// exactly what was configured" is a cheap assertion.
const testRoles = "agent,timecard_approver"

// testDirectory builds the startup-resolved catalogue a handler is constructed
// with, from the same parse path main() uses.
func testDirectory(t *testing.T) *directory.Directory {
	t.Helper()
	teams, err := directory.ParseTeamRegistry(testTeamRegistry)
	if err != nil {
		t.Fatalf("ParseTeamRegistry(%q): %v", testTeamRegistry, err)
	}
	roles, err := directory.ParseRoles(testRoles)
	if err != nil {
		t.Fatalf("ParseRoles(%q): %v", testRoles, err)
	}
	dir, err := directory.New(teams, roles)
	if err != nil {
		t.Fatalf("directory.New: %v", err)
	}
	return dir
}

func (m *mockEntityUserClient) GetUserMe(ctx context.Context) ([]byte, error) {
	if m.getUserMeFn != nil {
		return m.getUserMeFn(ctx)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111","email":"","lastName":"","roles":[]}`), nil
}

func (m *mockEntityUserClient) PatchUserMe(ctx context.Context, body []byte) ([]byte, error) {
	if m.patchUserMeFn != nil {
		return m.patchUserMeFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityUserClient) SearchUsers(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchUsersFn != nil {
		return m.searchUsersFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityUserClient) ListSavedFilterViews(ctx context.Context, listKey string) ([]byte, error) {
	if m.listSavedFilterViewsFn != nil {
		return m.listSavedFilterViewsFn(ctx, listKey)
	}
	return []byte(`{"views":[]}`), nil
}

func (m *mockEntityUserClient) SaveSavedFilterView(ctx context.Context, body []byte) ([]byte, error) {
	if m.saveSavedFilterViewFn != nil {
		return m.saveSavedFilterViewFn(ctx, body)
	}
	return []byte(`{"views":[]}`), nil
}

func (m *mockEntityUserClient) DeleteSavedFilterView(ctx context.Context, listKey, name string) ([]byte, error) {
	if m.deleteSavedFilterViewFn != nil {
		return m.deleteSavedFilterViewFn(ctx, listKey, name)
	}
	return []byte(`{"views":[]}`), nil
}

func (m *mockEntityUserClient) ReorderSavedFilterView(ctx context.Context, body []byte) ([]byte, error) {
	if m.reorderSavedFilterViewFn != nil {
		return m.reorderSavedFilterViewFn(ctx, body)
	}
	return []byte(`{"views":[]}`), nil
}

// ----- mock entity account client -----

type mockEntityAccountClient struct {
	getAccountFn            func(ctx context.Context, id string) ([]byte, error)
	searchAccountsFn        func(ctx context.Context, body []byte) ([]byte, error)
	searchAccountContactsFn func(ctx context.Context, accountID string, body []byte) ([]byte, error)
	updateAccountTeamsFn    func(ctx context.Context, id string, body []byte) ([]byte, error)
}

func (m *mockEntityAccountClient) GetAccount(ctx context.Context, id string) ([]byte, error) {
	if m.getAccountFn != nil {
		return m.getAccountFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityAccountClient) SearchAccounts(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchAccountsFn != nil {
		return m.searchAccountsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityAccountClient) SearchAccountContacts(ctx context.Context, accountID string, body []byte) ([]byte, error) {
	if m.searchAccountContactsFn != nil {
		return m.searchAccountContactsFn(ctx, accountID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityAccountClient) UpdateAccountTeams(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateAccountTeamsFn != nil {
		return m.updateAccountTeamsFn(ctx, id, body)
	}
	return []byte(`{}`), nil
}

// ----- mock entity project client -----

type mockEntityProjectClient struct {
	getProjectFn            func(ctx context.Context, id string) ([]byte, error)
	getProjectMetadataFn    func(ctx context.Context, id string) ([]byte, error)
	searchProjectsFn        func(ctx context.Context, body []byte) ([]byte, error)
	aggregateProjectsFn     func(ctx context.Context, body []byte) ([]byte, error)
	searchProjectContactsFn func(ctx context.Context, projectID string, body []byte) ([]byte, error)
	getProjectContactFn     func(ctx context.Context, projectID, contactID string) ([]byte, error)
	updateProjectFn         func(ctx context.Context, id string, body []byte) ([]byte, error)
}

func (m *mockEntityProjectClient) GetProjectContact(ctx context.Context, projectID, contactID string) ([]byte, error) {
	if m.getProjectContactFn != nil {
		return m.getProjectContactFn(ctx, projectID, contactID)
	}
	return []byte(`{"id":"` + contactID + `","name":"","email":"","registrationState":"","notificationsEnabled":false,"roles":[]}`), nil
}

func (m *mockEntityProjectClient) GetProject(ctx context.Context, id string) ([]byte, error) {
	if m.getProjectFn != nil {
		return m.getProjectFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProjectClient) GetProjectMetadata(ctx context.Context, id string) ([]byte, error) {
	if m.getProjectMetadataFn != nil {
		return m.getProjectMetadataFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProjectClient) SearchProjects(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchProjectsFn != nil {
		return m.searchProjectsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProjectClient) AggregateProjects(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateProjectsFn != nil {
		return m.aggregateProjectsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProjectClient) SearchProjectContacts(ctx context.Context, projectID string, body []byte) ([]byte, error) {
	if m.searchProjectContactsFn != nil {
		return m.searchProjectContactsFn(ctx, projectID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProjectClient) UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateProjectFn != nil {
		return m.updateProjectFn(ctx, id, body)
	}
	return []byte(`{}`), nil
}

// ----- mock entity onboarding step client -----

type mockEntityOnboardingStepClient struct {
	searchOnboardingStepsFn func(ctx context.Context, req entity.OnboardingStepSearchRequest) (entity.OnboardingStepSearchResponse, error)
}

func (m *mockEntityOnboardingStepClient) SearchOnboardingSteps(ctx context.Context, req entity.OnboardingStepSearchRequest) (entity.OnboardingStepSearchResponse, error) {
	if m.searchOnboardingStepsFn != nil {
		return m.searchOnboardingStepsFn(ctx, req)
	}
	return entity.OnboardingStepSearchResponse{Steps: []entity.OnboardingStep{}}, nil
}

// ----- mock entity product client -----

type mockEntityProductClient struct {
	searchProductsFn        func(ctx context.Context, body []byte) ([]byte, error)
	searchProductVersionsFn func(ctx context.Context, productID string, body []byte) ([]byte, error)
	getProductRepoMappingFn func(ctx context.Context, name string) ([]byte, error)
}

func (m *mockEntityProductClient) SearchProducts(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchProductsFn != nil {
		return m.searchProductsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProductClient) SearchProductVersions(ctx context.Context, productID string, body []byte) ([]byte, error) {
	if m.searchProductVersionsFn != nil {
		return m.searchProductVersionsFn(ctx, productID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProductClient) GetProductRepoMapping(ctx context.Context, name string) ([]byte, error) {
	if m.getProductRepoMappingFn != nil {
		return m.getProductRepoMappingFn(ctx, name)
	}
	return []byte(`{}`), nil
}

// ----- mock entity incident client -----

type mockEntityIncidentClient struct {
	listSpecialistHandoffTeamsFn func(ctx context.Context, serviceID string) ([]byte, error)
	getIncidentCreateDefaultsFn  func(ctx context.Context) ([]byte, error)
	searchIncidentsFn            func(ctx context.Context, body []byte) ([]byte, error)
	aggregateIncidentsFn         func(ctx context.Context, body []byte) ([]byte, error)
	createIncidentFn             func(ctx context.Context, body []byte) ([]byte, error)
	getIncidentFn                func(ctx context.Context, id string) ([]byte, error)
	patchIncidentFn              func(ctx context.Context, id string, body []byte) ([]byte, error)
	createCommentFn              func(ctx context.Context, body []byte) ([]byte, error)
	searchCommentsFn             func(ctx context.Context, body []byte) ([]byte, error)
	searchIncidentActivitiesFn   func(ctx context.Context, id string, body []byte) ([]byte, error)
	handOffIncidentFn            func(ctx context.Context, id string, body []byte) ([]byte, error)
	getUserMeFn                  func(ctx context.Context) ([]byte, error)
	createUserFn                 func(ctx context.Context, body []byte) ([]byte, error)
}

func (m *mockEntityIncidentClient) CreateUser(ctx context.Context, body []byte) ([]byte, error) {
	if m.createUserFn != nil {
		return m.createUserFn(ctx, body)
	}
	return []byte(`{}`), nil
}

// GetUserMe defaults to the platform user record for testUser/testCsEngineerUser
// alike (the ownership check never reads user.UserID — see resolveCurrentUserID's
// own doc comment), matching mockEntityCaseClient's identical default.
func (m *mockEntityIncidentClient) GetUserMe(ctx context.Context) ([]byte, error) {
	if m.getUserMeFn != nil {
		return m.getUserMeFn(ctx)
	}
	return []byte(`{"id":"` + testPlatformUserID + `","email":"` + testUser.Email + `"}`), nil
}

func (m *mockEntityIncidentClient) SearchIncidents(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchIncidentsFn != nil {
		return m.searchIncidentsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityIncidentClient) AggregateIncidents(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateIncidentsFn != nil {
		return m.aggregateIncidentsFn(ctx, body)
	}
	return []byte(`{"groups":[],"othersCount":0,"totalRecords":0}`), nil
}

func (m *mockEntityIncidentClient) CreateIncident(ctx context.Context, body []byte) ([]byte, error) {
	if m.createIncidentFn != nil {
		return m.createIncidentFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityIncidentClient) GetIncident(ctx context.Context, id string) ([]byte, error) {
	if m.getIncidentFn != nil {
		return m.getIncidentFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityIncidentClient) PatchIncident(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.patchIncidentFn != nil {
		return m.patchIncidentFn(ctx, id, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityIncidentClient) CreateComment(ctx context.Context, body []byte) ([]byte, error) {
	if m.createCommentFn != nil {
		return m.createCommentFn(ctx, body)
	}
	return []byte(`{"message":"Comment created.","comment":{"id":"11111111-1111-1111-1111-111111111111","createdOn":"2026-01-01T00:00:00Z","createdBy":"user@example.com"}}`), nil
}

func (m *mockEntityIncidentClient) SearchComments(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchCommentsFn != nil {
		return m.searchCommentsFn(ctx, body)
	}
	return []byte(`{"comments":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityIncidentClient) SearchIncidentActivities(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.searchIncidentActivitiesFn != nil {
		return m.searchIncidentActivitiesFn(ctx, id, body)
	}
	return []byte(`{"activity":[],"total":0,"limit":20,"offset":0,"hasMore":false}`), nil
}

func (m *mockEntityIncidentClient) ListSpecialistHandoffTeams(ctx context.Context, serviceID string) ([]byte, error) {
	if m.listSpecialistHandoffTeamsFn != nil {
		return m.listSpecialistHandoffTeamsFn(ctx, serviceID)
	}
	return []byte(`{"teams":[]}`), nil
}

// GetIncidentCreateDefaults returns the mock's canned create-defaults body or error.
func (m *mockEntityIncidentClient) GetIncidentCreateDefaults(ctx context.Context) ([]byte, error) {
	if m.getIncidentCreateDefaultsFn != nil {
		return m.getIncidentCreateDefaultsFn(ctx)
	}
	return []byte(`{"defaultServiceId":null,"defaultGroup":null}`), nil
}

func (m *mockEntityIncidentClient) HandOffIncidentToSpecialist(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.handOffIncidentFn != nil {
		return m.handOffIncidentFn(ctx, id, body)
	}
	return []byte(`{"message":"Incident handed off to specialist group","handoff":{"assignmentGroup":{"id":"11111111-1111-1111-1111-111111111111","name":"Specialist Group"},"previousAssignmentGroup":null,"reasonCode":"no-runbook","reasonDescription":"Runbook is not available","escalationTeam":null,"task":{"id":"22222222-2222-2222-2222-222222222222","number":"TASK0000001","subject":"[Runbook Task] test"},"githubIssue":{"url":"https://github.com/example/repo/issues/1","number":1,"repo":"repo"},"githubIssueError":null,"incident":{}}}`), nil
}

// ----- mock entity problem client -----

type mockEntityProblemClient struct {
	searchProblemsFn    func(ctx context.Context, body []byte) ([]byte, error)
	aggregateProblemsFn func(ctx context.Context, body []byte) ([]byte, error)
	getProblemFn        func(ctx context.Context, id string) ([]byte, error)
	createProblemFn     func(ctx context.Context, body []byte) ([]byte, error)
	updateProblemFn     func(ctx context.Context, id string, body []byte) ([]byte, error)
}

func (m *mockEntityProblemClient) SearchProblems(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchProblemsFn != nil {
		return m.searchProblemsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProblemClient) AggregateProblems(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateProblemsFn != nil {
		return m.aggregateProblemsFn(ctx, body)
	}
	return []byte(`{"groups":[],"othersCount":0,"totalRecords":0}`), nil
}

func (m *mockEntityProblemClient) GetProblem(ctx context.Context, id string) ([]byte, error) {
	if m.getProblemFn != nil {
		return m.getProblemFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProblemClient) CreateProblem(ctx context.Context, body []byte) ([]byte, error) {
	if m.createProblemFn != nil {
		return m.createProblemFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityProblemClient) UpdateProblem(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateProblemFn != nil {
		return m.updateProblemFn(ctx, id, body)
	}
	return []byte(`{}`), nil
}

// ----- mock entity alert client -----

type mockEntityAlertClient struct {
	getAlertFn      func(ctx context.Context, id string) ([]byte, error)
	getSmartAlertFn func(ctx context.Context, id string) ([]byte, error)
}

func (m *mockEntityAlertClient) GetAlert(ctx context.Context, id string) ([]byte, error) {
	if m.getAlertFn != nil {
		return m.getAlertFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityAlertClient) GetSmartAlert(ctx context.Context, id string) ([]byte, error) {
	if m.getSmartAlertFn != nil {
		return m.getSmartAlertFn(ctx, id)
	}
	return []byte(`{}`), nil
}

// ----- mock entity incident task client -----

type mockEntityIncidentTaskClient struct {
	searchIncidentTasksFn    func(ctx context.Context, body []byte) ([]byte, error)
	aggregateIncidentTasksFn func(ctx context.Context, body []byte) ([]byte, error)
	getIncidentTaskFn        func(ctx context.Context, id string) ([]byte, error)
	updateIncidentTaskFn     func(ctx context.Context, id string, body []byte) ([]byte, error)
}

func (m *mockEntityIncidentTaskClient) UpdateIncidentTask(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateIncidentTaskFn != nil {
		return m.updateIncidentTaskFn(ctx, id, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityIncidentTaskClient) SearchIncidentTasks(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchIncidentTasksFn != nil {
		return m.searchIncidentTasksFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityIncidentTaskClient) AggregateIncidentTasks(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateIncidentTasksFn != nil {
		return m.aggregateIncidentTasksFn(ctx, body)
	}
	return []byte(`{"groups":[],"othersCount":0,"totalRecords":0}`), nil
}

func (m *mockEntityIncidentTaskClient) GetIncidentTask(ctx context.Context, id string) ([]byte, error) {
	if m.getIncidentTaskFn != nil {
		return m.getIncidentTaskFn(ctx, id)
	}
	return []byte(`{}`), nil
}

// ----- mock entity change request client -----

type mockEntityChangeRequestClient struct {
	createChangeRequestFn         func(ctx context.Context, body []byte) ([]byte, error)
	searchChangeRequestsFn        func(ctx context.Context, body []byte) ([]byte, error)
	aggregateChangeRequestsFn     func(ctx context.Context, body []byte) ([]byte, error)
	getChangeRequestFn            func(ctx context.Context, id string) ([]byte, error)
	patchChangeRequestFn          func(ctx context.Context, id string, body []byte) ([]byte, error)
	getChangeRequestApprovalsFn   func(ctx context.Context, id string) ([]byte, error)
	getChangeRequestLinkOptionsFn func(ctx context.Context, body []byte) ([]byte, error)
	createCommentFn               func(ctx context.Context, body []byte) ([]byte, error)
	searchCommentsFn              func(ctx context.Context, body []byte) ([]byte, error)
	decideChangeRequestApprovalFn func(ctx context.Context, id string, body []byte) ([]byte, error)
}

func (m *mockEntityChangeRequestClient) CreateChangeRequest(ctx context.Context, body []byte) ([]byte, error) {
	if m.createChangeRequestFn != nil {
		return m.createChangeRequestFn(ctx, body)
	}
	return []byte(`{"message":"Change request created.","changeRequest":{"id":"11111111-1111-1111-1111-111111111111","number":"CHG0001","createdOn":"2026-01-01T00:00:00Z","createdBy":"user@example.com"}}`), nil
}

func (m *mockEntityChangeRequestClient) SearchChangeRequests(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchChangeRequestsFn != nil {
		return m.searchChangeRequestsFn(ctx, body)
	}
	return []byte(`{"changeRequests":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityChangeRequestClient) AggregateChangeRequests(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateChangeRequestsFn != nil {
		return m.aggregateChangeRequestsFn(ctx, body)
	}
	return []byte(`{"groups":[],"othersCount":0,"totalRecords":0}`), nil
}

func (m *mockEntityChangeRequestClient) GetChangeRequest(ctx context.Context, id string) ([]byte, error) {
	if m.getChangeRequestFn != nil {
		return m.getChangeRequestFn(ctx, id)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityChangeRequestClient) PatchChangeRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.patchChangeRequestFn != nil {
		return m.patchChangeRequestFn(ctx, id, body)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111","updatedOn":"2026-01-01T00:00:00Z","updatedBy":"user@example.com"}`), nil
}

func (m *mockEntityChangeRequestClient) GetChangeRequestApprovals(ctx context.Context, id string) ([]byte, error) {
	if m.getChangeRequestApprovalsFn != nil {
		return m.getChangeRequestApprovalsFn(ctx, id)
	}
	return []byte(`{"approvals":[]}`), nil
}

func (m *mockEntityChangeRequestClient) GetChangeRequestLinkOptions(ctx context.Context, body []byte) ([]byte, error) {
	if m.getChangeRequestLinkOptionsFn != nil {
		return m.getChangeRequestLinkOptionsFn(ctx, body)
	}
	return []byte(`{"deployments":[],"deploymentProducts":[],"customerContacts":[]}`), nil
}

func (m *mockEntityChangeRequestClient) CreateComment(ctx context.Context, body []byte) ([]byte, error) {
	if m.createCommentFn != nil {
		return m.createCommentFn(ctx, body)
	}
	return []byte(`{"message":"Comment created.","comment":{"id":"11111111-1111-1111-1111-111111111111","createdOn":"2026-01-01T00:00:00Z","createdBy":"user@example.com"}}`), nil
}

func (m *mockEntityChangeRequestClient) SearchComments(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchCommentsFn != nil {
		return m.searchCommentsFn(ctx, body)
	}
	return []byte(`{"comments":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityChangeRequestClient) DecideChangeRequestApproval(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.decideChangeRequestApprovalFn != nil {
		return m.decideChangeRequestApprovalFn(ctx, id, body)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111","state":"approved"}`), nil
}

// ----- mock entity outage client -----

type mockEntityOutageClient struct {
	createOutageFn               func(ctx context.Context, body []byte) ([]byte, error)
	searchOutagesFn              func(ctx context.Context, body []byte) ([]byte, error)
	getOutageFn                  func(ctx context.Context, id string) ([]byte, error)
	patchOutageFn                func(ctx context.Context, id string, body []byte) ([]byte, error)
	addOutageCommunicationFn     func(ctx context.Context, id string, body []byte) ([]byte, error)
	searchOutageCommunicationsFn func(ctx context.Context, id string, body []byte) ([]byte, error)
	getOutageMetadataFn          func(ctx context.Context) ([]byte, error)
}

func (m *mockEntityOutageClient) CreateOutage(ctx context.Context, body []byte) ([]byte, error) {
	if m.createOutageFn != nil {
		return m.createOutageFn(ctx, body)
	}
	return []byte(`{"message":"Outage created successfully","outage":{"id":"11111111-1111-1111-1111-111111111111","number":"OUT0001881"}}`), nil
}

func (m *mockEntityOutageClient) SearchOutages(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchOutagesFn != nil {
		return m.searchOutagesFn(ctx, body)
	}
	return []byte(`{"outages":[],"total":0,"limit":20,"offset":0,"appliedBeginFrom":"","beginFromDefaulted":false}`), nil
}

func (m *mockEntityOutageClient) GetOutage(ctx context.Context, id string) ([]byte, error) {
	if m.getOutageFn != nil {
		return m.getOutageFn(ctx, id)
	}
	return []byte(`{"id":"` + id + `"}`), nil
}

func (m *mockEntityOutageClient) PatchOutage(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.patchOutageFn != nil {
		return m.patchOutageFn(ctx, id, body)
	}
	return []byte(`{"message":"Outage updated successfully","outage":{"id":"` + id + `"}}`), nil
}

func (m *mockEntityOutageClient) AddOutageCommunication(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.addOutageCommunicationFn != nil {
		return m.addOutageCommunicationFn(ctx, id, body)
	}
	return []byte(`{"message":"Communication added successfully","communication":{"id":"11111111-1111-1111-1111-111111111111"}}`), nil
}

func (m *mockEntityOutageClient) SearchOutageCommunications(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.searchOutageCommunicationsFn != nil {
		return m.searchOutageCommunicationsFn(ctx, id, body)
	}
	return []byte(`{"communications":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityOutageClient) GetOutageMetadata(ctx context.Context) ([]byte, error) {
	if m.getOutageMetadataFn != nil {
		return m.getOutageMetadataFn(ctx)
	}
	return []byte(`{"types":[],"statuses":[],"communicationChannels":[],"statusPageClouds":[]}`), nil
}

// ----- mock entity IT service client -----

type mockEntityITServiceClient struct {
	searchITServicesFn func(ctx context.Context, body []byte) ([]byte, error)
}

func (m *mockEntityITServiceClient) SearchITServices(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchITServicesFn != nil {
		return m.searchITServicesFn(ctx, body)
	}
	return []byte(`{"services":[],"total":0,"limit":20,"offset":0}`), nil
}

// ----- mock entity service offering client -----

type mockEntityServiceOfferingClient struct {
	searchServiceOfferingsFn func(ctx context.Context, body []byte) ([]byte, error)
}

func (m *mockEntityServiceOfferingClient) SearchServiceOfferings(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchServiceOfferingsFn != nil {
		return m.searchServiceOfferingsFn(ctx, body)
	}
	return []byte(`{"serviceOfferings":[],"total":0,"limit":20,"offset":0}`), nil
}

// ----- mock entity group client -----

type mockEntityGroupClient struct {
	searchGroupsFn func(ctx context.Context, body []byte) ([]byte, error)
	getGroupFn     func(ctx context.Context, id string) ([]byte, error)
}

func (m *mockEntityGroupClient) GetGroup(ctx context.Context, id string) ([]byte, error) {
	if m.getGroupFn != nil {
		return m.getGroupFn(ctx, id)
	}
	return []byte(`{"id":"` + id + `","name":"","description":null,"email":null,"manager":null,"members":[],"total":0}`), nil
}

func (m *mockEntityGroupClient) SearchGroups(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchGroupsFn != nil {
		return m.searchGroupsFn(ctx, body)
	}
	return []byte(`{"groups":[],"total":0,"limit":20,"offset":0}`), nil
}

// ----- mock entity configuration item client -----

type mockEntityConfigurationItemClient struct {
	searchConfigurationItemsFn func(ctx context.Context, body []byte) ([]byte, error)
}

func (m *mockEntityConfigurationItemClient) SearchConfigurationItems(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchConfigurationItemsFn != nil {
		return m.searchConfigurationItemsFn(ctx, body)
	}
	return []byte(`{"configurationItems":[],"total":0,"limit":20,"offset":0}`), nil
}

// ----- mock entity time-card client -----

type mockEntityTimeCardClient struct {
	searchTimeCardsFn    func(ctx context.Context, body []byte) ([]byte, error)
	aggregateTimeCardsFn func(ctx context.Context, body []byte) ([]byte, error)
	createTimeCardFn     func(ctx context.Context, body []byte) ([]byte, error)
	updateTimeCardFn     func(ctx context.Context, id string, body []byte) ([]byte, error)
	deleteTimeCardFn     func(ctx context.Context, id string) ([]byte, error)
}

// AggregateTimeCards calls aggregateTimeCardsFn when set, else answers an
// empty aggregate (no groups, zero totals).
func (m *mockEntityTimeCardClient) AggregateTimeCards(ctx context.Context, body []byte) ([]byte, error) {
	if m.aggregateTimeCardsFn != nil {
		return m.aggregateTimeCardsFn(ctx, body)
	}
	return []byte(`{"groups":[],"othersCount":0,"totalRecords":0,"othersMinutes":0,"totalMinutes":0}`), nil
}

func (m *mockEntityTimeCardClient) SearchTimeCards(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchTimeCardsFn != nil {
		return m.searchTimeCardsFn(ctx, body)
	}
	return []byte(`{"timeCards":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityTimeCardClient) CreateTimeCard(ctx context.Context, body []byte) ([]byte, error) {
	if m.createTimeCardFn != nil {
		return m.createTimeCardFn(ctx, body)
	}
	return []byte(`{"timeCard":{"id":"11111111-1111-1111-1111-111111111111","state":"submitted"}}`), nil
}

func (m *mockEntityTimeCardClient) UpdateTimeCard(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateTimeCardFn != nil {
		return m.updateTimeCardFn(ctx, id, body)
	}
	return []byte(`{"timeCard":{"id":"` + id + `","state":"submitted"}}`), nil
}

func (m *mockEntityTimeCardClient) DeleteTimeCard(ctx context.Context, id string) ([]byte, error) {
	if m.deleteTimeCardFn != nil {
		return m.deleteTimeCardFn(ctx, id)
	}
	return []byte(`{"message":"Time card deleted"}`), nil
}

// ----- mock entity deployment client -----

type mockEntityDeploymentClient struct {
	postDeploymentFn                 func(ctx context.Context, body []byte) ([]byte, error)
	searchDeploymentsFn              func(ctx context.Context, body []byte) ([]byte, error)
	searchDeployedProductsFn         func(ctx context.Context, body []byte) ([]byte, error)
	searchProjectsByProductVersionFn func(ctx context.Context, body []byte) ([]byte, error)
	patchDeploymentFn                func(ctx context.Context, deploymentID string, body []byte) ([]byte, error)
	setDeploymentAirGappedFn         func(ctx context.Context, deploymentID string, body []byte) ([]byte, error)
	postDeployedProductFn            func(ctx context.Context, body []byte) ([]byte, error)
	patchDeployedProductFn           func(ctx context.Context, deployedProductID string, body []byte) ([]byte, error)
}

func (m *mockEntityDeploymentClient) PostDeployment(ctx context.Context, body []byte) ([]byte, error) {
	if m.postDeploymentFn != nil {
		return m.postDeploymentFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityDeploymentClient) SearchDeployments(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchDeploymentsFn != nil {
		return m.searchDeploymentsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityDeploymentClient) SearchDeployedProducts(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchDeployedProductsFn != nil {
		return m.searchDeployedProductsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityDeploymentClient) SearchProjectsByProductVersion(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchProjectsByProductVersionFn != nil {
		return m.searchProjectsByProductVersionFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityDeploymentClient) PatchDeployment(ctx context.Context, deploymentID string, body []byte) ([]byte, error) {
	if m.patchDeploymentFn != nil {
		return m.patchDeploymentFn(ctx, deploymentID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityDeploymentClient) SetDeploymentAirGapped(ctx context.Context, deploymentID string, body []byte) ([]byte, error) {
	if m.setDeploymentAirGappedFn != nil {
		return m.setDeploymentAirGappedFn(ctx, deploymentID, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityDeploymentClient) PostDeployedProduct(ctx context.Context, body []byte) ([]byte, error) {
	if m.postDeployedProductFn != nil {
		return m.postDeployedProductFn(ctx, body)
	}
	return []byte(`{}`), nil
}

func (m *mockEntityDeploymentClient) PatchDeployedProduct(ctx context.Context, deployedProductID string, body []byte) ([]byte, error) {
	if m.patchDeployedProductFn != nil {
		return m.patchDeployedProductFn(ctx, deployedProductID, body)
	}
	return []byte(`{}`), nil
}

// ----- mock entity conversation client -----

type mockEntityConversationClient struct {
	searchCommentsFn      func(ctx context.Context, body []byte) ([]byte, error)
	searchConversationsFn func(ctx context.Context, body []byte) ([]byte, error)
}

func (m *mockEntityConversationClient) SearchComments(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchCommentsFn != nil {
		return m.searchCommentsFn(ctx, body)
	}
	return []byte(`{"comments":[],"total":0,"limit":20,"offset":0,"hasMore":false}`), nil
}

func (m *mockEntityConversationClient) SearchConversations(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchConversationsFn != nil {
		return m.searchConversationsFn(ctx, body)
	}
	return []byte(`{}`), nil
}

// ----- mock entity task SLA client -----

type mockEntityTaskSlaClient struct {
	searchTaskSlasFn func(ctx context.Context, body []byte) ([]byte, error)
	getTaskSlaFn     func(ctx context.Context, id string) ([]byte, error)
}

func (m *mockEntityTaskSlaClient) SearchTaskSlas(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchTaskSlasFn != nil {
		return m.searchTaskSlasFn(ctx, body)
	}
	return []byte(`{"slas":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityTaskSlaClient) GetTaskSla(ctx context.Context, id string) ([]byte, error) {
	if m.getTaskSlaFn != nil {
		return m.getTaskSlaFn(ctx, id)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111"}`), nil
}

// ----- mock entity task client -----

type mockEntityTaskClient struct {
	searchCaseTasksFn func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	searchTasksFn     func(ctx context.Context, body []byte) ([]byte, error)
	getTaskFn         func(ctx context.Context, id string) ([]byte, error)
	createCaseTaskFn  func(ctx context.Context, caseID string, body []byte) ([]byte, error)
	updateTaskFn      func(ctx context.Context, id string, body []byte) ([]byte, error)
}

func (m *mockEntityTaskClient) SearchCaseTasks(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.searchCaseTasksFn != nil {
		return m.searchCaseTasksFn(ctx, caseID, body)
	}
	return []byte(`{"tasks":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityTaskClient) SearchTasks(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchTasksFn != nil {
		return m.searchTasksFn(ctx, body)
	}
	return []byte(`{"tasks":[],"total":0,"limit":20,"offset":0}`), nil
}

func (m *mockEntityTaskClient) GetTask(ctx context.Context, id string) ([]byte, error) {
	if m.getTaskFn != nil {
		return m.getTaskFn(ctx, id)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111"}`), nil
}

func (m *mockEntityTaskClient) CreateCaseTask(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	if m.createCaseTaskFn != nil {
		return m.createCaseTaskFn(ctx, caseID, body)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111"}`), nil
}

func (m *mockEntityTaskClient) UpdateTask(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateTaskFn != nil {
		return m.updateTaskFn(ctx, id, body)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111"}`), nil
}

// ----- mock entity comment client -----

type mockEntityCommentClient struct {
	getCommentFn    func(ctx context.Context, id string) ([]byte, error)
	updateCommentFn func(ctx context.Context, id string, body []byte) ([]byte, error)
	deleteCommentFn func(ctx context.Context, id string) ([]byte, error)
}

// GetComment defaults to an author matching testUser.Email ("agent@example.com")
// so every existing UpdateComment/DeleteComment test, which authenticates as
// testUser via withUser and doesn't care about authorization specifically,
// passes CommentHandler's author check without having to set this up itself.
func (m *mockEntityCommentClient) GetComment(ctx context.Context, id string) ([]byte, error) {
	if m.getCommentFn != nil {
		return m.getCommentFn(ctx, id)
	}
	return []byte(`{"id":"` + id + `","createdBy":{"email":"agent@example.com"}}`), nil
}

func (m *mockEntityCommentClient) UpdateComment(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.updateCommentFn != nil {
		return m.updateCommentFn(ctx, id, body)
	}
	return []byte(`{"id":"` + id + `","content":"updated"}`), nil
}

func (m *mockEntityCommentClient) DeleteComment(ctx context.Context, id string) ([]byte, error) {
	if m.deleteCommentFn != nil {
		return m.deleteCommentFn(ctx, id)
	}
	return nil, nil
}

// ----- mockEntityAlertMuteRuleClient -----

type mockEntityAlertMuteRuleClient struct {
	searchFn func(ctx context.Context, body []byte) ([]byte, error)
	getFn    func(ctx context.Context, id string) ([]byte, error)
	createFn func(ctx context.Context, body []byte) ([]byte, error)
	patchFn  func(ctx context.Context, id string, body []byte) ([]byte, error)
	extendFn func(ctx context.Context, id string, body []byte) ([]byte, error)
	endFn    func(ctx context.Context, id string) ([]byte, error)
	deleteFn func(ctx context.Context, id string) error
}

func (m *mockEntityAlertMuteRuleClient) SearchAlertMuteRules(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchFn != nil {
		return m.searchFn(ctx, body)
	}
	return []byte(`{"alertMuteRules":[],"total":0,"offset":0,"limit":20}`), nil
}

func (m *mockEntityAlertMuteRuleClient) GetAlertMuteRule(ctx context.Context, id string) ([]byte, error) {
	if m.getFn != nil {
		return m.getFn(ctx, id)
	}
	return []byte(`{"id":"` + id + `"}`), nil
}

func (m *mockEntityAlertMuteRuleClient) CreateAlertMuteRule(ctx context.Context, body []byte) ([]byte, error) {
	if m.createFn != nil {
		return m.createFn(ctx, body)
	}
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111","number":"AMR0000001"}`), nil
}

func (m *mockEntityAlertMuteRuleClient) PatchAlertMuteRule(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.patchFn != nil {
		return m.patchFn(ctx, id, body)
	}
	return []byte(`{"id":"` + id + `"}`), nil
}

func (m *mockEntityAlertMuteRuleClient) ExtendAlertMuteRule(ctx context.Context, id string, body []byte) ([]byte, error) {
	if m.extendFn != nil {
		return m.extendFn(ctx, id, body)
	}
	return []byte(`{"id":"` + id + `"}`), nil
}

func (m *mockEntityAlertMuteRuleClient) EndAlertMuteRule(ctx context.Context, id string) ([]byte, error) {
	if m.endFn != nil {
		return m.endFn(ctx, id)
	}
	return []byte(`{"id":"` + id + `"}`), nil
}

func (m *mockEntityAlertMuteRuleClient) DeleteAlertMuteRule(ctx context.Context, id string) error {
	if m.deleteFn != nil {
		return m.deleteFn(ctx, id)
	}
	return nil
}

// ----- mockEntitySreAlertClient -----

type mockEntitySreAlertClient struct {
	searchFn func(ctx context.Context, body []byte) ([]byte, error)
	getFn    func(ctx context.Context, id string) ([]byte, error)
	facetsFn func(ctx context.Context) ([]byte, error)
	deployFn func(ctx context.Context, incidentID string) ([]byte, error)
	smartFn  func(ctx context.Context, incidentID string) ([]byte, error)
}

func (m *mockEntitySreAlertClient) GetIncidentSmartIncident(ctx context.Context, incidentID string) ([]byte, error) {
	if m.smartFn != nil {
		return m.smartFn(ctx, incidentID)
	}
	return []byte(`{"incidentId":"` + incidentID + `","smartIncident":null,"partOf":[]}`), nil
}

func (m *mockEntitySreAlertClient) GetIncidentDeploymentAlerts(ctx context.Context, incidentID string) ([]byte, error) {
	if m.deployFn != nil {
		return m.deployFn(ctx, incidentID)
	}
	return []byte(`{"status":"no_alerts","service":"","environment":"","windowStart":null,"windowEnd":null,"alerts":[],"total":0}`), nil
}

func (m *mockEntitySreAlertClient) SearchSreAlerts(ctx context.Context, body []byte) ([]byte, error) {
	if m.searchFn != nil {
		return m.searchFn(ctx, body)
	}
	return []byte(`{"alerts":[],"total":0,"offset":0,"limit":20}`), nil
}

func (m *mockEntitySreAlertClient) GetSreAlert(ctx context.Context, id string) ([]byte, error) {
	if m.getFn != nil {
		return m.getFn(ctx, id)
	}
	return []byte(`{"id":"` + id + `"}`), nil
}

func (m *mockEntitySreAlertClient) GetSreAlertFacets(ctx context.Context) ([]byte, error) {
	if m.facetsFn != nil {
		return m.facetsFn(ctx)
	}
	return []byte(`{"environments":[],"services":[],"severities":[],"sources":[]}`), nil
}
