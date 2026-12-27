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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// perIDMembershipService answers each id-keyed write with the error set for
// that id, and records the calls in order.
type perIDMembershipService struct {
	slowMembershipService
	errs  map[string]error
	calls []string
}

func (s *perIDMembershipService) UpdateRolesByID(_ context.Context, _, id string, req domain.UpdateProjectMembershipRolesRequest) (domain.ProjectMembership, error) {
	s.calls = append(s.calls, "roles "+id+" "+strings.Join(req.Roles, ","))
	return domain.ProjectMembership{ProjectContactID: id}, s.errs[id]
}

func (s *perIDMembershipService) DeactivateByID(_ context.Context, _, id string) error {
	s.calls = append(s.calls, "deactivate "+id)
	return s.errs[id]
}

func (s *perIDMembershipService) ResendInvitationByID(_ context.Context, _, id string) error {
	s.calls = append(s.calls, "resend "+id)
	return s.errs[id]
}

func postBulk(t *testing.T, svc *perIDMembershipService, body string, ctx context.Context) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{id}/memberships/bulk", NewProjectMembershipHandler(svc).BulkProjectMemberships)
	req := httptest.NewRequest(http.MethodPost, "/projects/p-1/memberships/bulk", strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestBulkProjectMemberships_ReportsEachMembershipOnItsOwn: one failing
// membership never stops or hides the others; each item carries the status its
// single write would have answered, and the order is the request's.
func TestBulkProjectMemberships_ReportsEachMembershipOnItsOwn(t *testing.T) {
	svc := &perIDMembershipService{errs: map[string]error{
		"00000000-0000-0000-0000-00000000000b": &apierror.NotFoundError{Msg: "contact not found on this project"},
		"00000000-0000-0000-0000-00000000000c": &apierror.ConflictError{Msg: "this is the last admin"},
		"00000000-0000-0000-0000-00000000000d": errors.New("pq: connection refused to 10.0.0.1"),
	}}
	rec := postBulk(t, svc, `{"action":"deactivate","projectContactIds":["00000000-0000-0000-0000-00000000000a","00000000-0000-0000-0000-00000000000b","00000000-0000-0000-0000-00000000000c","00000000-0000-0000-0000-00000000000d","00000000-0000-0000-0000-00000000000e"]}`, context.Background())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	var resp domain.BulkMembershipResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Succeeded != 2 || resp.Failed != 3 || resp.Skipped != 0 || len(resp.Results) != 5 {
		t.Fatalf("counts = %d/%d/%d over %d items", resp.Succeeded, resp.Failed, resp.Skipped, len(resp.Results))
	}
	want := []domain.BulkMembershipItem{
		{ProjectContactID: "00000000-0000-0000-0000-00000000000a", Status: "ok"},
		{ProjectContactID: "00000000-0000-0000-0000-00000000000b", Status: "failed", Code: 404, Message: "contact not found on this project"},
		{ProjectContactID: "00000000-0000-0000-0000-00000000000c", Status: "failed", Code: 409, Message: "this is the last admin"},
		{ProjectContactID: "00000000-0000-0000-0000-00000000000d", Status: "failed", Code: 500, Message: "internal server error"},
		{ProjectContactID: "00000000-0000-0000-0000-00000000000e", Status: "ok"},
	}
	for i, w := range want {
		if resp.Results[i] != w {
			t.Errorf("item %d = %+v, want %+v", i, resp.Results[i], w)
		}
	}
	if strings.Contains(rec.Body.String(), "10.0.0.1") {
		t.Error("an internal error's detail reached the response")
	}
}

// TestBulkProjectMemberships_ActionsAndDedupe: update_roles sends the roles to
// every membership, an id repeated in another case is acted on once.
func TestBulkProjectMemberships_ActionsAndDedupe(t *testing.T) {
	svc := &perIDMembershipService{}
	rec := postBulk(t, svc, `{"action":"update_roles","roles":["Portal user","Admin"],"projectContactIds":["00000000-0000-0000-0000-0000000000AA"," 00000000-0000-0000-0000-0000000000aa ","00000000-0000-0000-0000-0000000000bb"]}`, context.Background())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body)
	}
	if got := strings.Join(svc.calls, "|"); got != "roles 00000000-0000-0000-0000-0000000000AA Portal user,Admin|roles 00000000-0000-0000-0000-0000000000bb Portal user,Admin" {
		t.Errorf("calls = %s", got)
	}
	svc = &perIDMembershipService{}
	postBulk(t, svc, `{"action":"resend_invitation","projectContactIds":["00000000-0000-0000-0000-00000000000f"]}`, context.Background())
	if got := strings.Join(svc.calls, "|"); got != "resend 00000000-0000-0000-0000-00000000000f" {
		t.Errorf("calls = %s", got)
	}
}

// TestBulkProjectMemberships_RefusesABadRequestBeforeWritingAnything.
func TestBulkProjectMemberships_RefusesABadRequestBeforeWritingAnything(t *testing.T) {
	var ids []string
	for i := 0; i <= maxBulkMemberships; i++ {
		ids = append(ids, fmt.Sprintf("%q", fmt.Sprintf("00000000-0000-0000-0000-%012d", i)))
	}
	many := strings.Join(ids, ",")
	for name, body := range map[string]string{
		"unknown action":      `{"action":"delete","projectContactIds":["00000000-0000-0000-0000-00000000000a"]}`,
		"no action":           `{"projectContactIds":["00000000-0000-0000-0000-00000000000a"]}`,
		"no ids":              `{"action":"deactivate","projectContactIds":[]}`,
		"blank id":            `{"action":"deactivate","projectContactIds":["00000000-0000-0000-0000-00000000000a"," "]}`,
		"too many":            `{"action":"deactivate","projectContactIds":[` + many + `]}`,
		"roles missing":       `{"action":"update_roles","projectContactIds":["00000000-0000-0000-0000-00000000000a"]}`,
		"roles blank":         `{"action":"update_roles","roles":[" "],"projectContactIds":["00000000-0000-0000-0000-00000000000a"]}`,
		"id not a uuid":       `{"action":"deactivate","projectContactIds":["00000000-0000-0000-0000-00000000000a","not-a-uuid"]}`,
		"roles empty":         `{"action":"update_roles","roles":[],"projectContactIds":["00000000-0000-0000-0000-00000000000a"]}`,
		"roles on deactivate": `{"action":"deactivate","roles":["Admin"],"projectContactIds":["00000000-0000-0000-0000-00000000000a"]}`,
		"unknown field":       `{"action":"deactivate","projectContactIds":["00000000-0000-0000-0000-00000000000a"],"force":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := &perIDMembershipService{}
			rec := postBulk(t, svc, body, context.Background())
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400; body %s", rec.Code, rec.Body)
			}
			if len(svc.calls) != 0 {
				t.Errorf("wrote %v for a refused request", svc.calls)
			}
		})
	}
}

// TestBulkProjectMemberships_SkipsWhatItHasNoTimeFor: with the request nearly
// out of time no membership is started, and each is reported skipped so the
// caller can send them again.
func TestBulkProjectMemberships_SkipsWhatItHasNoTimeFor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), (bulkItemTimeout+bulkResponseMargin)/2)
	defer cancel()
	svc := &perIDMembershipService{}
	rec := postBulk(t, svc, `{"action":"deactivate","projectContactIds":["00000000-0000-0000-0000-00000000000a","00000000-0000-0000-0000-00000000000b"]}`, ctx)
	var resp domain.BulkMembershipResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Skipped != 2 || resp.Succeeded != 0 || len(svc.calls) != 0 {
		t.Errorf("resp = %+v, calls = %v", resp, svc.calls)
	}
}

// TestBulkProjectMemberships_AcceptsExactlyTheLimit: the limit itself is allowed,
// one more is refused (see the refusal test above).
func TestBulkProjectMemberships_AcceptsExactlyTheLimit(t *testing.T) {
	var ids []string
	for i := 0; i < maxBulkMemberships; i++ {
		ids = append(ids, fmt.Sprintf("%q", fmt.Sprintf("00000000-0000-0000-0000-%012d", i)))
	}
	svc := &perIDMembershipService{}
	rec := postBulk(t, svc, `{"action":"deactivate","projectContactIds":[`+strings.Join(ids, ",")+`]}`, context.Background())
	if rec.Code != http.StatusOK || len(svc.calls) != maxBulkMemberships {
		t.Errorf("status = %d, calls = %d", rec.Code, len(svc.calls))
	}
}
