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
	"reflect"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const logCollectionTestCaseID = "4f0c1f5e-8a3b-4c1d-9e2f-1a2b3c4d5e6f"

var logCollectionTestNow = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type logCollectionCases struct {
	CaseService
	view domain.CaseView
	err  error
}

func (c *logCollectionCases) GetCaseByID(context.Context, string) (domain.CaseView, error) {
	return c.view, c.err
}

type recordedDispatch struct {
	owner, repo, eventType string
	payload                map[string]any
}

type recordingDispatcher struct {
	calls []recordedDispatch
	err   error
}

func (d *recordingDispatcher) Dispatch(_ context.Context, owner, repo, eventType string, payload map[string]any) error {
	d.calls = append(d.calls, recordedDispatch{owner, repo, eventType, payload})
	return d.err
}

func openServiceRequest() domain.CaseView {
	srType := "service_request"
	return domain.CaseView{
		ID:        logCollectionTestCaseID,
		Number:    "CS0012345",
		Type:      &srType,
		CreatedOn: logCollectionTestNow.Add(-time.Minute),
	}
}

func validLogCollectionRequest() domain.StartLogCollectionRequest {
	return domain.StartLogCollectionRequest{
		Cluster:     "dv-us-east",
		Environment: "Production",
		PodName:     "api-",
		StartTime:   "2026-12-03T08:00:00Z",
		EndTime:     "2026-12-03T09:00:00Z",
		NamedEmails: "engineer@wso2.com",
	}
}

func csmPortalUserCtx() context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{
		Validated: true, UserEmail: "engineer@wso2.com", ClientID: testCSMPortalBackendClientID,
	})
}

func newTestLogCollectionService(cases *logCollectionCases, gh *recordingDispatcher, repo string) *logCollectionService {
	s := NewLogCollectionService(cases, alwaysUnrestrictedAccess{}, gh, repo, testCSMPortalBackendClientID).(*logCollectionService)
	s.now = func() time.Time { return logCollectionTestNow }
	return s
}

func TestLogCollectionStartDispatchesTheRequest(t *testing.T) {
	gh := &recordingDispatcher{}
	svc := newTestLogCollectionService(&logCollectionCases{view: openServiceRequest()}, gh, "wso2-cs/saas-sre-automations")
	req := validLogCollectionRequest()
	req.Cluster = "  dv-us-east  "
	req.Namespace = "dp-dev-org"

	if err := svc.Start(csmPortalUserCtx(), logCollectionTestCaseID, req); err != nil {
		t.Fatal(err)
	}
	if len(gh.calls) != 1 {
		t.Fatalf("dispatches = %d, want 1", len(gh.calls))
	}
	got := gh.calls[0]
	if got.owner != "wso2-cs" || got.repo != "saas-sre-automations" || got.eventType != "request_logs" {
		t.Fatalf("dispatch = %s/%s %s", got.owner, got.repo, got.eventType)
	}
	want := map[string]any{
		"case_id":      logCollectionTestCaseID,
		"request_id":   "CS0012345",
		"requested_by": "engineer@wso2.com",
		"cluster":      "dv-us-east",
		"pod_name":     "api-",
		"start_time":   "2026-12-03T08:00:00Z",
		"end_time":     "2026-12-03T09:00:00Z",
		"named_emails": "engineer@wso2.com",
		"options":      map[string]any{"environment": "Production", "namespace": "dp-dev-org"},
	}
	if !reflect.DeepEqual(got.payload, want) {
		t.Fatalf("payload = %v, want %v", got.payload, want)
	}
}

func TestLogCollectionStartDispatchesARequestByComponentID(t *testing.T) {
	gh := &recordingDispatcher{}
	svc := newTestLogCollectionService(&logCollectionCases{view: openServiceRequest()}, gh, "wso2-cs/saas-sre-automations")
	req := validLogCollectionRequest()
	req.PodName = ""
	req.Environment = ""
	req.ComponentID = " 3F2504E0-4F89-41D3-9A0C-0305E82C3301 "
	req.EnvironmentID = "9b6b4d1e-2c3a-4f5b-8d7e-1a2b3c4d5e6f"

	if err := svc.Start(csmPortalUserCtx(), logCollectionTestCaseID, req); err != nil {
		t.Fatal(err)
	}
	if len(gh.calls) != 1 {
		t.Fatalf("dispatches = %d, want 1", len(gh.calls))
	}
	got := gh.calls[0].payload
	if got["pod_name"] != "" {
		t.Errorf("pod_name = %v, want empty", got["pod_name"])
	}
	// The pipeline lower-cases the IDs itself, so they are passed on as typed.
	wantOptions := map[string]any{
		"component_id":   "3F2504E0-4F89-41D3-9A0C-0305E82C3301",
		"environment_id": "9b6b4d1e-2c3a-4f5b-8d7e-1a2b3c4d5e6f",
	}
	if !reflect.DeepEqual(got["options"], wantOptions) {
		t.Fatalf("options = %v, want %v", got["options"], wantOptions)
	}
}

func TestLogCollectionStartRefusesTheRequest(t *testing.T) {
	closedOn := logCollectionTestNow.Add(-time.Second)
	closedState := domain.CaseStateClosed
	incident := "incident"
	tests := []struct {
		name         string
		ctx          context.Context
		unconfigured bool
		view         func(*domain.CaseView)
		getErr       error
		req          func(*domain.StartLogCollectionRequest)
		wantErr      any
	}{
		{
			name: "another client",
			ctx: auth.WithIdentity(context.Background(), auth.Identity{
				Validated: true, UserEmail: "engineer@wso2.com", ClientID: "some-other-client",
			}),
			wantErr: &apierror.ForbiddenError{},
		},
		{
			name:    "no signed-in person",
			ctx:     auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: testCSMPortalBackendClientID}),
			wantErr: &apierror.ForbiddenError{},
		},
		{
			name:         "not configured",
			unconfigured: true,
			wantErr:      &apierror.ServiceUnavailableError{},
		},
		{
			name:    "a required answer missing",
			req:     func(r *domain.StartLogCollectionRequest) { r.Cluster = "  " },
			wantErr: &apierror.ValidationError{},
		},
		{
			name:    "no pod name, component ID or namespace",
			req:     func(r *domain.StartLogCollectionRequest) { r.PodName = "  " },
			wantErr: &apierror.ValidationError{},
		},
		{
			name: "a component ID that is not a UUID",
			req: func(r *domain.StartLogCollectionRequest) {
				r.PodName = ""
				r.ComponentID = "orders-api"
			},
			wantErr: &apierror.ValidationError{},
		},
		{
			name:    "an environment ID that is not a UUID",
			req:     func(r *domain.StartLogCollectionRequest) { r.EnvironmentID = "production" },
			wantErr: &apierror.ValidationError{},
		},
		{
			name:    "unknown case",
			getErr:  &apierror.NotFoundError{Msg: "case not found"},
			wantErr: &apierror.NotFoundError{},
		},
		{
			name:    "not a service request",
			view:    func(v *domain.CaseView) { v.Type = &incident },
			wantErr: &apierror.ConflictError{},
		},
		{
			name:    "closed",
			view:    func(v *domain.CaseView) { v.ClosedOn = &closedOn },
			wantErr: &apierror.ConflictError{},
		},
		{
			name:    "closed state with no closing time",
			view:    func(v *domain.CaseView) { v.State = &closedState },
			wantErr: &apierror.ConflictError{},
		},
		{
			name: "created too long ago",
			view: func(v *domain.CaseView) {
				v.CreatedOn = logCollectionTestNow.Add(-logCollectionStartWindow - time.Second)
			},
			wantErr: &apierror.ConflictError{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := tt.ctx
			if ctx == nil {
				ctx = csmPortalUserCtx()
			}
			repo := "wso2-cs/saas-sre-automations"
			if tt.unconfigured {
				repo = ""
			}
			view := openServiceRequest()
			if tt.view != nil {
				tt.view(&view)
			}
			req := validLogCollectionRequest()
			if tt.req != nil {
				tt.req(&req)
			}
			gh := &recordingDispatcher{}
			svc := newTestLogCollectionService(&logCollectionCases{view: view, err: tt.getErr}, gh, repo)

			err := svc.Start(ctx, logCollectionTestCaseID, req)
			if err == nil || reflect.TypeOf(err) != reflect.TypeOf(tt.wantErr) {
				t.Fatalf("err = %T %v, want %T", err, err, tt.wantErr)
			}
			if len(gh.calls) != 0 {
				t.Fatal("dispatched anyway")
			}
		})
	}
}

func TestLogCollectionStartReportsAFailedDispatchAsUnavailable(t *testing.T) {
	gh := &recordingDispatcher{err: errors.New("github: 502: Bad Gateway")}
	svc := newTestLogCollectionService(&logCollectionCases{view: openServiceRequest()}, gh, "wso2-cs/saas-sre-automations")

	err := svc.Start(csmPortalUserCtx(), logCollectionTestCaseID, validLogCollectionRequest())
	var unavailable *apierror.ServiceUnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("err = %T %v", err, err)
	}
}

func TestLogCollectionPurgeDispatchesForATaggedCase(t *testing.T) {
	view := openServiceRequest()
	view.Tags = []domain.Tag{{ID: "t1", Label: "Component-Log-Request"}}
	gh := &recordingDispatcher{}
	svc := newTestLogCollectionService(&logCollectionCases{view: view}, gh, "wso2-cs/saas-sre-automations")

	if err := svc.Purge(csmPortalUserCtx(), logCollectionTestCaseID); err != nil {
		t.Fatal(err)
	}
	want := []recordedDispatch{{"wso2-cs", "saas-sre-automations", "purge_case", map[string]any{"case_id": logCollectionTestCaseID}}}
	if !reflect.DeepEqual(gh.calls, want) {
		t.Fatalf("dispatches = %v, want %v", gh.calls, want)
	}
}

func TestLogCollectionPurgeRefusesAnUntaggedCase(t *testing.T) {
	gh := &recordingDispatcher{}
	svc := newTestLogCollectionService(&logCollectionCases{view: openServiceRequest()}, gh, "wso2-cs/saas-sre-automations")

	err := svc.Purge(csmPortalUserCtx(), logCollectionTestCaseID)
	var conflict *apierror.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %T %v", err, err)
	}
	if len(gh.calls) != 0 {
		t.Fatal("dispatched anyway")
	}
}

func TestLogCollectionPurgeRefusesAnotherClient(t *testing.T) {
	view := openServiceRequest()
	view.Tags = []domain.Tag{{Label: logRequestTag}}
	gh := &recordingDispatcher{}
	svc := newTestLogCollectionService(&logCollectionCases{view: view}, gh, "wso2-cs/saas-sre-automations")
	ctx := auth.WithIdentity(context.Background(), auth.Identity{
		Validated: true, UserEmail: "engineer@wso2.com", ClientID: "some-other-client",
	})

	err := svc.Purge(ctx, logCollectionTestCaseID)
	var forbidden *apierror.ForbiddenError
	if !errors.As(err, &forbidden) {
		t.Fatalf("err = %T %v", err, err)
	}
	if len(gh.calls) != 0 {
		t.Fatal("dispatched anyway")
	}
}

// A malformed case id is refused as such, before the configuration is checked,
// so it reads as the caller's mistake rather than an unavailable service.
func TestLogCollectionRefusesAMalformedCaseID(t *testing.T) {
	gh := &recordingDispatcher{}
	svc := newTestLogCollectionService(&logCollectionCases{view: openServiceRequest()}, gh, "")

	for name, call := range map[string]func() error{
		"start": func() error { return svc.Start(csmPortalUserCtx(), "case-1", validLogCollectionRequest()) },
		"purge": func() error { return svc.Purge(csmPortalUserCtx(), "case-1") },
	} {
		var invalid *apierror.ValidationError
		if err := call(); !errors.As(err, &invalid) {
			t.Errorf("%s: err = %T %v, want a ValidationError", name, err, err)
		}
	}
	if len(gh.calls) != 0 {
		t.Fatal("dispatched anyway")
	}
}
