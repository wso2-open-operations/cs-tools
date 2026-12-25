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

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
)

const testDeploymentUUID = "22222222-2222-2222-2222-222222222222"

// contextWithUserIDToken builds a context carrying the given x-user-id-token,
// going through the real middleware so the private context key stays
// encapsulated in the middleware package.
func contextWithUserIDToken(token string) context.Context {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	if token != "" {
		req.Header.Set("x-user-id-token", token)
	}
	var captured context.Context
	middleware.UserIDToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), req)
	return captured
}

func asValidationError(err error, target **apierror.ValidationError) bool {
	v, ok := err.(*apierror.ValidationError)
	if ok {
		*target = v
	}
	return ok
}

// validCreateIncidentRequest returns a minimally valid CreateIncidentRequest so
// that only the field under test needs to be overridden per case.
func validCreateIncidentRequest() domain.CreateIncidentRequest {
	return domain.CreateIncidentRequest{
		CallerID:  testCaseUUID,
		Category:  domain.IncidentCategoryInquiry,
		ServiceID: testCaseUUID,
		Impact:    domain.IncidentImpactLow,
		Urgency:   domain.IncidentUrgencyLow,
		Subject:   "subject",
	}
}

// publishedTypes lists what was actually published, for a failure message
// that says what turned up instead of what was expected.
func publishedTypes(calls []mockPublishCall) []events.Type {
	types := make([]events.Type, 0, len(calls))
	for _, c := range calls {
		types = append(types, c.eventType)
	}
	return types
}

func boolPtr(b bool) *bool { return &b }

// findPublishCall returns the first recorded call of the given event type.
// Tests assert on the call they care about rather than on the total publish
// count: one mutation legitimately publishes several unrelated events (a
// created case emits both case.created and sla.clock.register), and counting
// them couples every such test to every future publisher.
func findPublishCall(calls []mockPublishCall, t events.Type) (mockPublishCall, bool) {
	for _, c := range calls {
		if c.eventType == t {
			return c, true
		}
	}
	return mockPublishCall{}, false
}

const testProjectUUID = "66666666-6666-6666-6666-666666666666"

const testDeployedProdID = "33333333-3333-3333-3333-333333333333"

const testCaseUUID = "11111111-1111-1111-1111-111111111111"

func intPtr(n int) *int { return &n }

// waitFor polls until cond returns true or the timeout elapses, failing the
// test on timeout — Dispatch is fire-and-forget, so tests observe its
// background worker's effect rather than a return value.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

// fakeSLAEngineService records every call this file's tests care about,
// standing in for the real repository-backed SLAEngineService (see
// sla_engine_service_test.go for that one's own dedicated tests) so these
// tests only verify caseService's own hook wiring: which severity/
// projectId/caseId/state actually reach SLAEngineService, not the
// resolver/repository logic behind it.
type fakeSLAEngineService struct {
	registerCalls     []fakeSLARegisterCall
	reviseCalls       []fakeSLARegisterCall
	completeCalls     []string // caseID (response clock)
	fieldEffectsCalls []fakeSLAFieldEffectsCall
	stateCalls        []fakeSLAStateCall

	registerIncidentCalls []fakeSLAIncidentRegisterCall
	reviseIncidentCalls   []fakeSLAIncidentRegisterCall
	incidentStateCalls    []fakeSLAIncidentStateCall
}

type fakeSLARegisterCall struct {
	caseID    string
	severity  *domain.CaseSeverity
	projectID string
}

type fakeSLAStateCall struct {
	caseID string
	state  domain.CaseState
}

type fakeSLAFieldEffectsCall struct {
	caseID                     string
	workaroundProvidedOverride *bool
	fixEtaSharedOverride       *bool
}

type fakeSLAIncidentRegisterCall struct {
	incidentID string
	priority   *domain.IncidentPriority
}

type fakeSLAIncidentStateCall struct {
	incidentID string
	state      domain.IncidentState
}

func (f *fakeSLAEngineService) RegisterCaseClocks(_ context.Context, caseID string, severity *domain.CaseSeverity, projectID string) {
	f.registerCalls = append(f.registerCalls, fakeSLARegisterCall{caseID, severity, projectID})
}

func (f *fakeSLAEngineService) ReviseCaseClocks(_ context.Context, caseID string, severity *domain.CaseSeverity, projectID string) {
	f.reviseCalls = append(f.reviseCalls, fakeSLARegisterCall{caseID, severity, projectID})
}

func (f *fakeSLAEngineService) CompleteResponseClock(_ context.Context, caseID string) {
	f.completeCalls = append(f.completeCalls, caseID)
}

func (f *fakeSLAEngineService) ApplyCaseFieldEffects(_ context.Context, caseID string, workaroundProvidedOverride, fixEtaSharedOverride *bool) {
	f.fieldEffectsCalls = append(f.fieldEffectsCalls, fakeSLAFieldEffectsCall{caseID, workaroundProvidedOverride, fixEtaSharedOverride})
}

func (f *fakeSLAEngineService) ApplyCaseStateEffects(_ context.Context, caseID string, state domain.CaseState) {
	f.stateCalls = append(f.stateCalls, fakeSLAStateCall{caseID, state})
}

func (f *fakeSLAEngineService) RegisterIncidentClocks(_ context.Context, incidentID string, priority *domain.IncidentPriority) {
	f.registerIncidentCalls = append(f.registerIncidentCalls, fakeSLAIncidentRegisterCall{incidentID, priority})
}

func (f *fakeSLAEngineService) ReviseIncidentClocks(_ context.Context, incidentID string, priority *domain.IncidentPriority) {
	f.reviseIncidentCalls = append(f.reviseIncidentCalls, fakeSLAIncidentRegisterCall{incidentID, priority})
}

func (f *fakeSLAEngineService) ApplyIncidentStateEffects(_ context.Context, incidentID string, state domain.IncidentState) {
	f.incidentStateCalls = append(f.incidentStateCalls, fakeSLAIncidentStateCall{incidentID, state})
}

func (f *fakeSLAEngineService) RecalculateCasePauseTotals(_ context.Context, _ string) (CaseSLAPauseRecalcReport, error) {
	return CaseSLAPauseRecalcReport{}, nil
}

// mockEventPublisher is a minimal EventPublisherService test double that
// records every Publish call rather than actually reaching Event Hub.
type mockEventPublisher struct {
	calls []mockPublishCall
	err   error
	// onPublish, when set, sees each Publish call's context.
	onPublish func(ctx context.Context)
}

type mockPublishCall struct {
	eventType events.Type
	entityID  string
	payload   json.RawMessage
}

func (m *mockEventPublisher) Publish(ctx context.Context, eventType events.Type, entityID string, payload json.RawMessage) error {
	if m.onPublish != nil {
		m.onPublish(ctx)
	}
	m.calls = append(m.calls, mockPublishCall{eventType, entityID, payload})
	return m.err
}

func (m *mockEventPublisher) Close() {}

// mustJSONString encodes s as a JSON string literal, for embedding

// isValidationError is a small helper so the table test above stays readable.
func isValidationError(err error, target **apierror.ValidationError) bool {
	ve, ok := err.(*apierror.ValidationError)
	if ok {
		*target = ve
	}
	return ok
}

const (
	snChoreoServiceID   = "b9c999f8-1b86-a010-00ae-86acdd4bcb61"
	snAsgardeoServiceID = "97ed1b8b-1ba2-6c10-00ae-86acdd4bcbd3"
)
