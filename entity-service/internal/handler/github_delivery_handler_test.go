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
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

type rawCapturingSync struct{ got service.Delivery }

func (r *rawCapturingSync) HandleWebhook(_ context.Context, d service.Delivery) (service.Outcome, error) {
	r.got = d
	return service.Outcome{Action: "x"}, nil
}
func (r *rawCapturingSync) CreateServiceRequestFromIssue(context.Context, domain.CreateServiceRequestFromIssueRequest) (domain.CreateServiceRequestFromIssueResponse, error) {
	return domain.CreateServiceRequestFromIssueResponse{}, nil
}

// The product discussion branch reads fields IssuePayload does not carry, so the handler
// must hand the service the body it received, untouched.
func TestGithubDeliveryHandler_PassesTheRawPayload(t *testing.T) {
	svc := &rawCapturingSync{}
	h := NewGithubDeliveryHandler(svc, map[string]bool{"internal": true})
	body := `{"id":"d1","event":"projects_v2_item","payload":{"action":"edited","projects_v2_item":{"content_node_id":"I_x"}}}`
	req := httptest.NewRequest(http.MethodPost, "/github/deliveries", strings.NewReader(body))
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{ClientID: "internal", Validated: true}))
	rec := httptest.NewRecorder()
	h.Handle(rec, req)
	if rec.Code != http.StatusOK || svc.got.ID != "d1" || svc.got.Payload.Action != "edited" ||
		string(svc.got.Raw) != `{"action":"edited","projects_v2_item":{"content_node_id":"I_x"}}` {
		t.Fatalf("code=%d delivery=%+v", rec.Code, svc.got)
	}
}

func (r *rawCapturingSync) SetServiceRequestSeverityFromIssue(context.Context, string, string, int, domain.CaseSeverity) (domain.SetIssueSeverityResponse, error) {
	return domain.SetIssueSeverityResponse{}, nil
}

type stubGithubSync struct{ out service.Outcome }

func (s stubGithubSync) HandleWebhook(context.Context, service.Delivery) (service.Outcome, error) {
	return s.out, nil
}
func (s stubGithubSync) CreateServiceRequestFromIssue(context.Context, domain.CreateServiceRequestFromIssueRequest) (domain.CreateServiceRequestFromIssueResponse, error) {
	return domain.CreateServiceRequestFromIssueResponse{}, nil
}
func (s stubGithubSync) SetServiceRequestSeverityFromIssue(context.Context, string, string, int, domain.CaseSeverity) (domain.SetIssueSeverityResponse, error) {
	return domain.SetIssueSeverityResponse{}, nil
}

// handledLogLine posts one delivery and returns the "delivery handled" log
// line, captured with a handler open to DEBUG.
func handledLogLine(t *testing.T, out service.Outcome) string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := NewGithubDeliveryHandler(stubGithubSync{out: out}, map[string]bool{"webhooks": true})
	body := `{"id":"d1","event":"issues","payload":{"action":"opened"}}`
	r := httptest.NewRequest(http.MethodPost, "/github/deliveries", strings.NewReader(body))
	r = r.WithContext(auth.WithIdentity(r.Context(), auth.Identity{Validated: true, ClientID: "webhooks"}))
	w := httptest.NewRecorder()
	h.Handle(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "github: delivery handled") {
			return line
		}
	}
	t.Fatalf("no delivery handled line in %q", buf.String())
	return ""
}

func TestGithubDeliveryHandler_SMETeamSkipLogsAtDebug(t *testing.T) {
	line := handledLogLine(t, service.Outcome{Skipped: service.SkipReasonSMETeamRepository})
	if !strings.Contains(line, "level=DEBUG") {
		t.Errorf("want the SME skip at DEBUG, got %s", line)
	}
}

func TestGithubDeliveryHandler_OtherOutcomesLogAtInfo(t *testing.T) {
	for name, out := range map[string]service.Outcome{
		"another skip": {Skipped: "repository example-org/other is not mapped to an account"},
		"a created":    {Action: "created", ChangeRequestID: "00000000-0000-0000-0000-000000000000"},
	} {
		t.Run(name, func(t *testing.T) {
			line := handledLogLine(t, out)
			if !strings.Contains(line, "level=INFO") {
				t.Errorf("want INFO, got %s", line)
			}
		})
	}
}
