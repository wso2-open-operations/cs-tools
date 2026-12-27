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
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// bulkFake is a membership client that also answers the bulk call: every
// membership is "ok" except those named in failures.
type bulkFake struct {
	*fakeMemberships
	batches  []entity.BulkProjectMembershipsRequest
	failures map[string]entity.BulkProjectMembershipItem
	err      error
	omit     map[string]bool
}

func (b *bulkFake) BulkProjectMemberships(_ context.Context, _ string, req entity.BulkProjectMembershipsRequest) (entity.BulkProjectMembershipsResponse, error) {
	b.batches = append(b.batches, req)
	if b.err != nil {
		return entity.BulkProjectMembershipsResponse{}, b.err
	}
	var out entity.BulkProjectMembershipsResponse
	for _, id := range req.ProjectContactIDs {
		if b.omit[id] {
			continue
		}
		if f, ok := b.failures[id]; ok {
			out.Results = append(out.Results, f)
			continue
		}
		out.Results = append(out.Results, entity.BulkProjectMembershipItem{ProjectContactID: id, Status: "ok"})
	}
	return out, nil
}

func bulkMux(portal bool, f *bulkFake) *http.ServeMux {
	h := NewContactHandler(&fakeProjectResolver{}, &fakeLegacyContacts{}, f, portal)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{id}/memberships/bulk", h.BulkProjectMemberships)
	return mux
}

func newBulkFake(admin bool) *bulkFake {
	roles := []string{"external", "customer"}
	if admin {
		roles = append(roles, "customer_admin")
	}
	return &bulkFake{fakeMemberships: &fakeMemberships{
		roles:    roles,
		contacts: []entity.ProjectContact{{Email: testCaller, RegistrationState: "REGISTERED", Roles: []string{"PORTAL_USER"}}},
	}}
}

func bulkIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("aaaaaaaa-0000-0000-0000-%012d", i+1)
	}
	return ids
}

func bulkBody(action string, ids []string, extra string) string {
	return fmt.Sprintf(`{"action":%q,"membershipIds":["%s"]%s}`, action, strings.Join(ids, `","`), extra)
}

func bulkPath() string { return "/projects/" + testProjectUUID + "/memberships/bulk" }

// TestBulkProjectMemberships_SplitsIntoBatchesAndReportsEachContact: seven
// contacts go to entity-service as a batch of five and a batch of two, and the
// answer keeps request order with one outcome each.
func TestBulkProjectMemberships_SplitsIntoBatchesAndReportsEachContact(t *testing.T) {
	ids := bulkIDs(7)
	f := newBulkFake(true)
	f.failures = map[string]entity.BulkProjectMembershipItem{
		ids[1]: {ProjectContactID: ids[1], Status: "failed", Code: 409, Message: "this is the last admin"},
	}
	rec := serveContact(bulkMux(true, f), http.MethodPost, bulkPath(), bulkBody("update_roles", ids, `,"isLead":true,"isPortalUser":true`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body)
	}
	if len(f.batches) != 2 || len(f.batches[0].ProjectContactIDs) != 5 || len(f.batches[1].ProjectContactIDs) != 2 {
		t.Fatalf("batches = %+v", f.batches)
	}
	if got := strings.Join(f.batches[0].Roles, ","); got != "Portal user,Lead" {
		t.Errorf("roles sent = %q", got)
	}
	var resp dto.BulkMembershipResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Succeeded != 6 || resp.Failed != 1 || resp.Skipped != 0 || len(resp.Results) != 7 {
		t.Fatalf("resp = %+v", resp)
	}
	if r := resp.Results[1]; r.MembershipID != ids[1] || r.Status != "failed" || r.Code != 409 || r.Message != "this is the last admin" {
		t.Errorf("failed item = %+v", r)
	}
}

// TestBulkProjectMemberships_AnIdWithNoResultIsFailedNotAssumedDone.
func TestBulkProjectMemberships_AnIdWithNoResultIsFailedNotAssumedDone(t *testing.T) {
	ids := bulkIDs(2)
	f := newBulkFake(true)
	f.omit = map[string]bool{ids[1]: true}
	rec := serveContact(bulkMux(true, f), http.MethodPost, bulkPath(), bulkBody("deactivate", ids, ""))
	var resp dto.BulkMembershipResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Succeeded != 1 || resp.Failed != 1 || resp.Results[1].Status != "failed" {
		t.Errorf("resp = %+v", resp)
	}
}

// TestBulkProjectMemberships_RefusesBeforeWriting: a bad body, a caller who is
// not a project admin, or the flag off never reaches entity-service.
func TestBulkProjectMemberships_RefusesBeforeWriting(t *testing.T) {
	ids := bulkIDs(2)
	tests := []struct {
		name   string
		portal bool
		admin  bool
		body   string
		want   int
	}{
		{"flag off", false, true, bulkBody("deactivate", ids, ""), http.StatusNotFound},
		{"not an admin", true, false, bulkBody("deactivate", ids, ""), http.StatusForbidden},
		{"unknown action", true, true, bulkBody("delete", ids, ""), http.StatusBadRequest},
		{"no roles for update_roles", true, true, bulkBody("update_roles", ids, ""), http.StatusBadRequest},
		{"roles on deactivate", true, true, bulkBody("deactivate", ids, `,"isLead":true`), http.StatusBadRequest},
		{"an email as id", true, true, `{"action":"deactivate","membershipIds":["jane@example.com"]}`, http.StatusBadRequest},
		{"no ids", true, true, `{"action":"deactivate","membershipIds":[]}`, http.StatusBadRequest},
		{"too many", true, true, bulkBody("deactivate", bulkIDs(maxBulkMemberships+1), ""), http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newBulkFake(tc.admin)
			rec := serveContact(bulkMux(tc.portal, f), http.MethodPost, bulkPath(), tc.body)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body)
			}
			if len(f.batches) != 0 {
				t.Errorf("reached entity-service: %v", f.batches)
			}
		})
	}
}

// TestBulkProjectMemberships_AFirstBatchRefusalIsTheAnswer: when entity-service
// refuses the whole request, nothing was written and its reason is returned.
func TestBulkProjectMemberships_AFirstBatchRefusalIsTheAnswer(t *testing.T) {
	f := newBulkFake(true)
	f.err = &apierror.Error{StatusCode: http.StatusBadRequest, Body: "roles: not valid"}
	rec := serveContact(bulkMux(true, f), http.MethodPost, bulkPath(), bulkBody("deactivate", bulkIDs(7), ""))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "roles: not valid") {
		t.Errorf("status = %d; body %s", rec.Code, rec.Body)
	}
	if len(f.batches) != 1 {
		t.Errorf("batches = %d, want the first only", len(f.batches))
	}
}

// TestBulkProjectMemberships_AnUnknownOutcomeIsSaidSo: a batch whose call timed
// out may have changed things, so the items say the result is not known.
func TestBulkProjectMemberships_AnUnknownOutcomeIsSaidSo(t *testing.T) {
	f := newBulkFake(true)
	f.err = context.DeadlineExceeded
	rec := serveContact(bulkMux(true, f), http.MethodPost, bulkPath(), bulkBody("deactivate", bulkIDs(2), ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body)
	}
	var resp dto.BulkMembershipResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Failed != 2 || resp.Results[0].Code != http.StatusGatewayTimeout || !strings.Contains(resp.Results[0].Message, "Refresh") {
		t.Errorf("resp = %+v", resp)
	}
}
