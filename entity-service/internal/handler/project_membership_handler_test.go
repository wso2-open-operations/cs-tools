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
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
)

// slowMembershipService takes `delay` to answer every write, standing in for
// a membership write held up by slow Salesforce calls.
type slowMembershipService struct{ delay time.Duration }

func (s slowMembershipService) Invite(context.Context, string, domain.CreateProjectMembershipRequest) (domain.ProjectMembership, error) {
	time.Sleep(s.delay)
	return domain.ProjectMembership{ProjectContactID: "pc-1", State: domain.MembershipStateInvited}, nil
}

func (s slowMembershipService) ValidateInvitation(context.Context, string, domain.ValidateProjectMembershipRequest) (domain.ProjectMembershipValidation, error) {
	time.Sleep(s.delay)
	return domain.ProjectMembershipValidation{Valid: true}, nil
}

func (s slowMembershipService) UpdateRoles(context.Context, string, string, domain.UpdateProjectMembershipRolesRequest) (domain.ProjectMembership, error) {
	time.Sleep(s.delay)
	return domain.ProjectMembership{}, nil
}

func (s slowMembershipService) Deactivate(context.Context, string, string) error {
	time.Sleep(s.delay)
	return nil
}

func (s slowMembershipService) ResendInvitation(context.Context, string, string) error {
	time.Sleep(s.delay)
	return nil
}

// serveWithWriteTimeout runs handler behind the production logging and
// recovery wrappers on a real server whose WriteTimeout is writeTimeout, and
// POSTs to it.
func serveWithWriteTimeout(t *testing.T, writeTimeout time.Duration, register func(*http.ServeMux)) (*http.Response, error) {
	t.Helper()
	mux := http.NewServeMux()
	register(mux)
	srv := &http.Server{Handler: middleware.Recovery(middleware.Logger(mux)), WriteTimeout: writeTimeout}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	client := &http.Client{Timeout: 5 * time.Second}
	return client.Post("http://"+ln.Addr().String()+"/projects/p-1/contacts", "application/json",
		bytes.NewBufferString(`{"email":"jane@acme.com","roles":["Portal user"]}`))
}

// TestInviteProjectContact_AnswersPastTheServerWriteTimeout: an invitation
// that outlasts the server-wide WriteTimeout must still get its answer to the
// caller, not a closed connection after the write has committed.
func TestInviteProjectContact_AnswersPastTheServerWriteTimeout(t *testing.T) {
	h := NewProjectMembershipHandler(slowMembershipService{delay: 300 * time.Millisecond})

	resp, err := serveWithWriteTimeout(t, 100*time.Millisecond, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /projects/{id}/contacts", h.InviteProjectContact)
	})

	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", resp.StatusCode, body)
	}
}

// TestServerWriteTimeout_DropsASlowHandlerWithoutTheExtension is the control:
// without extendWriteDeadline the same slow handler loses its response, which
// is the failure the extension exists to prevent.
func TestServerWriteTimeout_DropsASlowHandlerWithoutTheExtension(t *testing.T) {
	resp, err := serveWithWriteTimeout(t, 100*time.Millisecond, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /projects/{id}/contacts", func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(http.StatusCreated)
		})
	})

	if err == nil {
		resp.Body.Close()
		t.Fatalf("got status %d, want the connection dropped", resp.StatusCode)
	}
}

// refusingMembershipService answers every dry run with a refusal, or fails
// it with err when set.
type refusingMembershipService struct {
	slowMembershipService
	err error
}

func (s refusingMembershipService) ValidateInvitation(context.Context, string, domain.ValidateProjectMembershipRequest) (domain.ProjectMembershipValidation, error) {
	if s.err != nil {
		return domain.ProjectMembershipValidation{}, s.err
	}
	return domain.ProjectMembershipValidation{Reason: domain.MembershipValidationForbidden, Message: "domain not allowed"}, nil
}

// TestValidateProjectContact_RefusalIsA200: a refused invitation is the
// answer to the question asked, so it comes back 200 with valid=false; only
// a failed check is an error status.
func TestValidateProjectContact_RefusalIsA200(t *testing.T) {
	cases := []struct {
		name       string
		svc        refusingMembershipService
		wantStatus int
		wantBody   string
	}{
		{"refused", refusingMembershipService{}, http.StatusOK, `"valid":false`},
		{"check failed", refusingMembershipService{err: &apierror.ServiceUnavailableError{Msg: "salesentity down"}}, http.StatusServiceUnavailable, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewProjectMembershipHandler(tc.svc)
			mux := http.NewServeMux()
			mux.HandleFunc("POST /projects/{id}/contacts/validate", h.ValidateProjectContact)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/projects/p-1/contacts/validate", bytes.NewBufferString(`{"email":"jane@acme.com"}`))
			req.Header.Set("Content-Type", "application/json")
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantBody != "" && !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("body = %s, want it to contain %s", rec.Body.String(), tc.wantBody)
			}
		})
	}
}

// recordingInternalService records what the internal-member handler passes on.
type recordingInternalService struct {
	projectID, email string
}

func (s *recordingInternalService) AddInternalMember(_ context.Context, projectID string, req domain.CreateProjectMembershipRequest) (domain.ProjectMembership, error) {
	s.projectID, s.email = projectID, req.Email
	return domain.ProjectMembership{ProjectID: projectID, Email: req.Email, State: domain.MembershipStateRegistered}, nil
}

func (s *recordingInternalService) RemoveInternalMember(_ context.Context, projectID, email string) error {
	s.projectID, s.email = projectID, email
	return nil
}

func (s *recordingInternalService) UpdateInternalMemberRoles(_ context.Context, projectID string, req domain.UpdateInternalMembershipRolesRequest) (domain.ProjectMembership, error) {
	s.projectID, s.email = projectID, req.Email
	return domain.ProjectMembership{ProjectID: projectID, Email: req.Email, Roles: req.Roles}, nil
}

// TestInternalMemberHandler_UpdateRolesReadsTheEmailFromTheBody: the address
// comes from the body, not the URL, and the answer is 200 with the membership.
func TestInternalMemberHandler_UpdateRolesReadsTheEmailFromTheBody(t *testing.T) {
	svc := &recordingInternalService{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{id}/internal-contacts/roles", NewInternalMemberHandler(svc).UpdateInternalContactRoles)

	req := httptest.NewRequest(http.MethodPost, "/projects/p-1/internal-contacts/roles", strings.NewReader(`{"email":"jane@wso2.com","roles":["Portal user","Admin"]}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	if svc.projectID != "p-1" || svc.email != "jane@wso2.com" || !strings.Contains(rec.Body.String(), "Admin") {
		t.Errorf("updated (%q, %q), body %s", svc.projectID, svc.email, rec.Body)
	}
}

func TestInternalMemberHandler_AddAnswers201(t *testing.T) {
	svc := &recordingInternalService{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{id}/internal-contacts", NewInternalMemberHandler(svc).AddInternalContact)

	req := httptest.NewRequest(http.MethodPost, "/projects/p-1/internal-contacts", strings.NewReader(`{"email":"jane@wso2.com","roles":["Portal user"]}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body)
	}
	if svc.projectID != "p-1" || svc.email != "jane@wso2.com" {
		t.Errorf("added (%q, %q), want (p-1, jane@wso2.com)", svc.projectID, svc.email)
	}
}

// TestInternalMemberHandler_RemoveReadsTheEmailFromTheBody: the address comes
// from the body, not the URL, and the answer is 204.
func TestInternalMemberHandler_RemoveReadsTheEmailFromTheBody(t *testing.T) {
	svc := &recordingInternalService{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{id}/internal-contacts/remove", NewInternalMemberHandler(svc).RemoveInternalContact)

	req := httptest.NewRequest(http.MethodPost, "/projects/p-1/internal-contacts/remove", strings.NewReader(`{"email":"jane@wso2.com"}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204; body %s", rec.Code, rec.Body)
	}
	if svc.projectID != "p-1" || svc.email != "jane@wso2.com" {
		t.Errorf("removed (%q, %q), want (p-1, jane@wso2.com)", svc.projectID, svc.email)
	}
}
