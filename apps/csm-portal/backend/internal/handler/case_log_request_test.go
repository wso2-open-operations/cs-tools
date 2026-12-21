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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

const (
	testLogItemID         = "9d48f18f-0ae3-466b-b0ab-fdd14038864b"
	testLogCaseID         = "22222222-2222-2222-2222-222222222222"
	testLogCaseNumber     = "CS0012345"
	testLogCreateResponse = `{"message":"Case created successfully.","case":{"id":"` + testLogCaseID + `","number":"` + testLogCaseNumber + `"}}`
)

type dispatchCall struct {
	purge  bool
	caseID string
	body   []byte
	ctxErr error
}

// mockPipelineDispatcher returns errs in order, then nil. A non-nil release
// holds every call until it is closed.
type mockPipelineDispatcher struct {
	mu      sync.Mutex
	calls   []dispatchCall
	errs    []error
	release chan struct{}
}

func (m *mockPipelineDispatcher) StartLogCollection(ctx context.Context, caseID string, body []byte) error {
	return m.record(ctx, dispatchCall{caseID: caseID, body: body})
}

func (m *mockPipelineDispatcher) PurgeLogCollection(ctx context.Context, caseID string) error {
	return m.record(ctx, dispatchCall{purge: true, caseID: caseID})
}

func (m *mockPipelineDispatcher) record(ctx context.Context, call dispatchCall) error {
	if m.release != nil {
		<-m.release
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	call.ctxErr = ctx.Err()
	m.calls = append(m.calls, call)
	if n := len(m.calls); n <= len(m.errs) {
		return m.errs[n-1]
	}
	return nil
}

// noDispatchRetryWait makes retries immediate.
func noDispatchRetryWait(t *testing.T) {
	t.Helper()
	prev := dispatchRetryDelays
	dispatchRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { dispatchRetryDelays = prev })
}

const testLogCatalogID = "63cafc50-1ba2-0210-609e-8666624bcb38"

// testLogQuestionIDs are made up, unlike any environment's: answers are
// matched by question name.
var testLogQuestionIDs = map[string]string{
	clusterQuestion:       "a0000000-0000-4000-8000-000000000001",
	environmentQuestion:   "a0000000-0000-4000-8000-000000000002",
	namespaceQuestion:     "a0000000-0000-4000-8000-000000000003",
	podNameQuestion:       "a0000000-0000-4000-8000-000000000004",
	startTimeQuestion:     "a0000000-0000-4000-8000-000000000005",
	endTimeQuestion:       "a0000000-0000-4000-8000-000000000006",
	namedEmailsQuestion:   "a0000000-0000-4000-8000-000000000007",
	componentIDQuestion:   "a0000000-0000-4000-8000-000000000008",
	environmentIDQuestion: "a0000000-0000-4000-8000-000000000009",
	searchTextQuestion:    "a0000000-0000-4000-8000-00000000000a",
}

// logRequestBody submits answers, keyed by question name, the way the portal
// does: by question id.
func logRequestBody(itemID string, answers map[string]string) string {
	type variable struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	}
	vars := []variable{}
	for name, v := range answers {
		vars = append(vars, variable{testLogQuestionIDs[name], v})
	}
	b, _ := json.Marshal(map[string]any{
		"type":          "service_request",
		"projectId":     "proj-1",
		"catalogId":     testLogCatalogID,
		"catalogItemId": itemID,
		"variables":     vars,
	})
	return string(b)
}

// logRequestQuestions is the item's questions as the entity service lists
// them; renamed gives some of them another name.
func logRequestQuestions(renamed map[string]string) []byte {
	type question struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	questions := []question{}
	for name, id := range testLogQuestionIDs {
		if newName, ok := renamed[name]; ok {
			name = newName
		}
		questions = append(questions, question{id, name})
	}
	b, _ := json.Marshal(map[string]any{"variables": questions})
	return b
}

func completeLogRequestAnswers() map[string]string {
	return map[string]string{
		clusterQuestion:       "choreo-dev-cdp-log-collector",
		environmentQuestion:   "production",
		namespaceQuestion:     "dp-a",
		podNameQuestion:       "orders-api",
		startTimeQuestion:     "2026-11-12T08:00:00.000Z",
		endTimeQuestion:       "2026-11-12T09:00:00.000Z",
		namedEmailsQuestion:   "one@example.com, two@example.com",
		componentIDQuestion:   "3f2504e0-4f89-41d3-9a0c-0305e82c3301",
		environmentIDQuestion: "9b6b4d1e-2c3a-4f5b-8d7e-1a2b3c4d5e6f",
		searchTextQuestion:    " ",
	}
}

type logCollectionTest struct {
	h      *CaseHandler
	disp   *mockPipelineDispatcher
	client *mockEntityCaseClient
	notes  []string
	tags   []string
}

func newLogCollectionTest(t *testing.T, disp *mockPipelineDispatcher, createErr error) *logCollectionTest {
	t.Helper()
	lt := &logCollectionTest{disp: disp}
	var mu sync.Mutex
	client := &mockEntityCaseClient{
		createCaseFn: func(context.Context, []byte) ([]byte, error) {
			if createErr != nil {
				return nil, createErr
			}
			return []byte(testLogCreateResponse), nil
		},
		createCaseCommentFn: func(ctx context.Context, caseID string, body []byte) ([]byte, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var note struct{ Type, Content string }
			if err := json.Unmarshal(body, &note); err != nil || note.Type != "work_note" || caseID != testLogCaseID {
				t.Errorf("work note = %s on case %s, want a work_note on %s", body, caseID, testLogCaseID)
			}
			mu.Lock()
			lt.notes = append(lt.notes, note.Content)
			mu.Unlock()
			return []byte(`{}`), nil
		},
		addCaseTagFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
			var tag struct{ Label string }
			if err := json.Unmarshal(body, &tag); err != nil || caseID != testLogCaseID {
				t.Errorf("tag = %s on case %s, want a label on %s", body, caseID, testLogCaseID)
			}
			mu.Lock()
			lt.tags = append(lt.tags, tag.Label)
			mu.Unlock()
			return []byte(`{"id":"44444444-4444-4444-4444-444444444444","label":"` + tag.Label + `"}`), nil
		},
		getCatalogItemVariablesFn: func(_ context.Context, catalogID, catalogItemID string) ([]byte, error) {
			if catalogID != testLogCatalogID || !strings.EqualFold(catalogItemID, testLogItemID) {
				t.Errorf("questions read for %s/%s, want %s/%s", catalogID, catalogItemID, testLogCatalogID, testLogItemID)
			}
			return logRequestQuestions(nil), nil
		},
	}
	lt.client = client
	lt.h = NewCaseHandler(client).WithLogCollection(disp, LogCollectionConfig{CatalogItemID: testLogItemID})
	return lt
}

// formBefore0348 lists the item's questions as they are before migration
// 0348: the component question is still named "component".
func (lt *logCollectionTest) formBefore0348() {
	lt.client.getCatalogItemVariablesFn = func(context.Context, string, string) ([]byte, error) {
		return logRequestQuestions(map[string]string{componentIDQuestion: componentQuestion}), nil
	}
}

// create calls CreateCase and waits for the background start to finish.
func (lt *logCollectionTest) create(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(body)))
	w := httptest.NewRecorder()
	lt.h.CreateCase(w, r)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !lt.h.WaitForLogCollection(ctx) {
		t.Fatal("the background start did not finish")
	}
	return w
}

func TestCreateCase_LogCollection(t *testing.T) {
	noDispatchRetryWait(t)

	t.Run("starts the pipeline for a Component Log Request and notes it on the case", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		w := lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		assertStatus(t, w, http.StatusCreated)
		if len(lt.disp.calls) != 1 {
			t.Fatalf("dispatch calls = %d, want 1", len(lt.disp.calls))
		}
		c := lt.disp.calls[0]
		if c.purge || c.caseID != testLogCaseID {
			t.Errorf("call = %+v, want a start of %s", c, testLogCaseID)
		}
		var got map[string]any
		if err := json.Unmarshal(c.body, &got); err != nil {
			t.Fatalf("body %s: %v", c.body, err)
		}
		// The entity service adds the case and the requester itself; the
		// blank search text is left out.
		want := map[string]any{
			"cluster":       "choreo-dev-cdp-log-collector",
			"environment":   "production",
			"podName":       "orders-api",
			"startTime":     "2026-11-12T08:00:00.000Z",
			"endTime":       "2026-11-12T09:00:00.000Z",
			"namedEmails":   "one@example.com, two@example.com",
			"namespace":     "dp-a",
			"componentId":   "3f2504e0-4f89-41d3-9a0c-0305e82c3301",
			"environmentId": "9b6b4d1e-2c3a-4f5b-8d7e-1a2b3c4d5e6f",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("body = %v\nwant   %v", got, want)
		}
		if len(lt.notes) != 1 || !strings.HasPrefix(lt.notes[0], "Log collection started.") {
			t.Errorf("work notes = %q", lt.notes)
		}
		if !reflect.DeepEqual(lt.tags, []string{"component-log-request"}) {
			t.Errorf("tags = %q, want the log request tag", lt.tags)
		}
	})

	t.Run("still notes the start when the tag cannot be added", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.client.addCaseTagFn = func(context.Context, string, []byte) ([]byte, error) {
			return nil, &apierror.Error{StatusCode: http.StatusInternalServerError}
		}
		lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		if len(lt.notes) != 1 || !strings.HasPrefix(lt.notes[0], "Log collection started.") {
			t.Errorf("work notes = %q", lt.notes)
		}
	})

	t.Run("answers before the dispatch, which keeps the request's values but not its cancellation", func(t *testing.T) {
		disp := &mockPipelineDispatcher{release: make(chan struct{})}
		lt := newLogCollectionTest(t, disp, nil)
		ctx, cancelRequest := context.WithCancel(context.Background())
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(logRequestBody(testLogItemID, completeLogRequestAnswers()))).WithContext(ctx))
		w := httptest.NewRecorder()

		answered := make(chan struct{})
		go func() {
			lt.h.CreateCase(w, r)
			close(answered)
		}()
		select {
		case <-answered:
		case <-time.After(5 * time.Second):
			close(disp.release)
			t.Fatal("CreateCase waited for the dispatch")
		}
		assertStatus(t, w, http.StatusCreated)
		cancelRequest()
		close(disp.release)
		waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if !lt.h.WaitForLogCollection(waitCtx) {
			t.Fatal("the background start did not finish")
		}

		if len(disp.calls) != 1 || disp.calls[0].ctxErr != nil {
			t.Fatalf("calls = %+v, want one with a live context", disp.calls)
		}
	})

	t.Run("leaves other service requests alone", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		w := lt.create(t, logRequestBody("33333333-3333-3333-3333-333333333333", completeLogRequestAnswers()))

		assertStatus(t, w, http.StatusCreated)
		if len(lt.disp.calls) != 0 || len(lt.notes) != 0 {
			t.Errorf("calls = %d, notes = %q; want none", len(lt.disp.calls), lt.notes)
		}
	})

	t.Run("leaves a case alone even if it names the item", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		body := strings.Replace(logRequestBody(testLogItemID, completeLogRequestAnswers()), `"service_request"`, `"case"`, 1)
		lt.create(t, body)

		if len(lt.disp.calls) != 0 {
			t.Errorf("dispatch calls = %d, want 0", len(lt.disp.calls))
		}
	})

	t.Run("does nothing when the create fails", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, &apierror.Error{StatusCode: http.StatusForbidden, Body: `{"message":"forbidden"}`})
		w := lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		assertStatus(t, w, http.StatusForbidden)
		if len(lt.disp.calls) != 0 || len(lt.notes) != 0 {
			t.Errorf("calls = %d, notes = %q; want none", len(lt.disp.calls), lt.notes)
		}
	})

	t.Run("does nothing when not configured", func(t *testing.T) {
		client := &mockEntityCaseClient{
			createCaseFn: func(context.Context, []byte) ([]byte, error) { return []byte(testLogCreateResponse), nil },
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(logRequestBody(testLogItemID, completeLogRequestAnswers()))))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)
		h.WaitForLogCollection(context.Background())

		assertStatus(t, w, http.StatusCreated)
	})

	t.Run("does not dispatch with required answers missing, and says which", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		answers := completeLogRequestAnswers()
		delete(answers, clusterQuestion)
		answers[podNameQuestion] = "  "
		delete(answers, componentIDQuestion)
		delete(answers, namespaceQuestion)
		lt.create(t, logRequestBody(testLogItemID, answers))

		if len(lt.disp.calls) != 0 || len(lt.tags) != 0 {
			t.Errorf("dispatch calls = %d, tags = %q; want none", len(lt.disp.calls), lt.tags)
		}
		if len(lt.notes) != 1 || !strings.Contains(lt.notes[0], "Cluster, one of Pod Name, Component ID or Namespace") {
			t.Errorf("work notes = %q, want one naming Cluster and the pod, component ID or namespace", lt.notes)
		}
	})

	t.Run("starts the pipeline with a component ID alone", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		answers := completeLogRequestAnswers()
		for _, id := range []string{environmentQuestion, namespaceQuestion, podNameQuestion, environmentIDQuestion} {
			delete(answers, id)
		}
		lt.create(t, logRequestBody(testLogItemID, answers))

		if len(lt.disp.calls) != 1 {
			t.Fatalf("dispatch calls = %d, want 1; notes = %q", len(lt.disp.calls), lt.notes)
		}
		var got map[string]any
		if err := json.Unmarshal(lt.disp.calls[0].body, &got); err != nil {
			t.Fatalf("body %s: %v", lt.disp.calls[0].body, err)
		}
		want := map[string]any{
			"cluster":     "choreo-dev-cdp-log-collector",
			"startTime":   "2026-11-12T08:00:00.000Z",
			"endTime":     "2026-11-12T09:00:00.000Z",
			"namedEmails": "one@example.com, two@example.com",
			"componentId": "3f2504e0-4f89-41d3-9a0c-0305e82c3301",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("body = %v\nwant   %v", got, want)
		}
	})

	t.Run("sends a component name from the form before migration 0348 as the component", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.formBefore0348()
		answers := completeLogRequestAnswers()
		answers[componentIDQuestion] = "orders-api"
		lt.create(t, logRequestBody(testLogItemID, answers))

		if len(lt.disp.calls) != 1 {
			t.Fatalf("dispatch calls = %d, want 1; notes = %q", len(lt.disp.calls), lt.notes)
		}
		var got map[string]any
		if err := json.Unmarshal(lt.disp.calls[0].body, &got); err != nil {
			t.Fatalf("body %s: %v", lt.disp.calls[0].body, err)
		}
		if got["component"] != "orders-api" || got["componentId"] != nil {
			t.Errorf("component = %v, componentId = %v; want the name as the component and no ID", got["component"], got["componentId"])
		}
	})

	t.Run("sends a component ID from the form before migration 0348 as the ID", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.formBefore0348()
		lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		if len(lt.disp.calls) != 1 {
			t.Fatalf("dispatch calls = %d, want 1; notes = %q", len(lt.disp.calls), lt.notes)
		}
		var got map[string]any
		if err := json.Unmarshal(lt.disp.calls[0].body, &got); err != nil {
			t.Fatalf("body %s: %v", lt.disp.calls[0].body, err)
		}
		if got["componentId"] != "3f2504e0-4f89-41d3-9a0c-0305e82c3301" || got["component"] != nil {
			t.Errorf("componentId = %v, component = %v; want the ID only", got["componentId"], got["component"])
		}
	})

	t.Run("does not start with an ID that is not a UUID, and says which", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		answers := completeLogRequestAnswers()
		answers[componentIDQuestion] = "orders-api"
		answers[environmentIDQuestion] = "production"
		lt.create(t, logRequestBody(testLogItemID, answers))

		if len(lt.disp.calls) != 0 || len(lt.tags) != 0 {
			t.Errorf("dispatch calls = %d, tags = %q; want none", len(lt.disp.calls), lt.tags)
		}
		if len(lt.notes) != 1 || !strings.Contains(lt.notes[0], "must be UUIDs, as on the CRE case: Component ID, Environment ID") {
			t.Errorf("work notes = %q, want one naming Component ID and Environment ID", lt.notes)
		}
	})

	t.Run("does not start when the form's questions cannot be read, and says so", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.client.getCatalogItemVariablesFn = func(context.Context, string, string) ([]byte, error) {
			return nil, &apierror.Error{StatusCode: http.StatusNotFound, Body: "upstream detail"}
		}
		lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		if len(lt.disp.calls) != 0 || len(lt.tags) != 0 {
			t.Errorf("dispatch calls = %d, tags = %q; want none", len(lt.disp.calls), lt.tags)
		}
		if len(lt.notes) != 1 || !strings.Contains(lt.notes[0], "the form's questions could not be read") {
			t.Errorf("work notes = %q, want one saying the questions could not be read", lt.notes)
		}
		if strings.Contains(lt.notes[0], "upstream detail") {
			t.Error("the work note carries the upstream response body")
		}
	})

	t.Run("retries reading the form's questions", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		reads := 0
		lt.client.getCatalogItemVariablesFn = func(context.Context, string, string) ([]byte, error) {
			reads++
			if reads == 1 {
				return nil, &apierror.Error{StatusCode: http.StatusServiceUnavailable}
			}
			return logRequestQuestions(nil), nil
		}
		lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		if reads != 2 || len(lt.disp.calls) != 1 {
			t.Errorf("reads = %d, dispatch calls = %d; want 2 and 1", reads, len(lt.disp.calls))
		}
	})

	t.Run("does not count a component name as the component ID", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.formBefore0348()
		answers := completeLogRequestAnswers()
		answers[componentIDQuestion] = "orders-api"
		delete(answers, podNameQuestion)
		delete(answers, namespaceQuestion)
		lt.create(t, logRequestBody(testLogItemID, answers))

		if len(lt.disp.calls) != 0 {
			t.Errorf("dispatch calls = %d, want 0", len(lt.disp.calls))
		}
		if len(lt.notes) != 1 || !strings.Contains(lt.notes[0], "one of Pod Name, Component ID or Namespace") {
			t.Errorf("work notes = %q, want one naming the pod, component ID or namespace", lt.notes)
		}
	})

	t.Run("still answers 201 when the dispatch fails, and notes the failure", func(t *testing.T) {
		forbidden := &apierror.Error{StatusCode: http.StatusForbidden, Body: "token detail"}
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{errs: []error{forbidden}}, nil)
		w := lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		assertStatus(t, w, http.StatusCreated)
		if len(lt.notes) != 1 {
			t.Fatalf("work notes = %q, want one", lt.notes)
		}
		if !strings.Contains(lt.notes[0], "could not be started (the entity service answered 403)") {
			t.Errorf("work note = %q", lt.notes[0])
		}
		if strings.Contains(lt.notes[0], "token detail") {
			t.Error("the work note carries the upstream response body")
		}
		if len(lt.tags) != 0 {
			t.Errorf("tags = %q; a request that never started has no logs to delete", lt.tags)
		}
	})
	t.Run("matches the catalog item id in any case", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.create(t, logRequestBody(strings.ToUpper(testLogItemID), completeLogRequestAnswers()))

		if len(lt.disp.calls) != 1 {
			t.Errorf("dispatch calls = %d, want 1", len(lt.disp.calls))
		}
	})

	t.Run("notes the failure even after the start deadline has passed", func(t *testing.T) {
		prev := logCollectionStartTimeout
		logCollectionStartTimeout = time.Nanosecond
		t.Cleanup(func() { logCollectionStartTimeout = prev })
		unavailable := &apierror.Error{StatusCode: http.StatusServiceUnavailable}
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{errs: []error{unavailable, unavailable, unavailable}}, nil)
		lt.create(t, logRequestBody(testLogItemID, completeLogRequestAnswers()))

		if len(lt.notes) != 1 || !strings.Contains(lt.notes[0], "could not be started") {
			t.Errorf("work notes = %q, want the failure note", lt.notes)
		}
	})
}

const (
	taggedLogCase   = `{"id":"` + testLogCaseID + `","state":"work_in_progress","tags":[{"id":"t1","label":"urgent"},{"id":"t2","label":"component-log-request"}]}`
	untaggedLogCase = `{"id":"` + testLogCaseID + `","state":"work_in_progress","tags":[{"id":"t1","label":"urgent"}]}`
)

// patch calls PatchCase on the test case and waits for background dispatches.
func (lt *logCollectionTest) patch(t *testing.T, currentCase, body string) *httptest.ResponseRecorder {
	t.Helper()
	lt.client.getCaseFn = func(context.Context, string) ([]byte, error) { return []byte(currentCase), nil }
	if lt.client.patchCaseFn == nil {
		lt.client.patchCaseFn = func(context.Context, string, []byte) ([]byte, error) {
			return []byte(`{"id":"` + testLogCaseID + `"}`), nil
		}
	}
	r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testLogCaseID, strings.NewReader(body)))
	r.SetPathValue("id", testLogCaseID)
	w := httptest.NewRecorder()
	lt.h.PatchCase(w, r)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !lt.h.WaitForLogCollection(ctx) {
		t.Fatal("the background purge did not finish")
	}
	return w
}

func TestPatchCase_LogPurge(t *testing.T) {
	noDispatchRetryWait(t)
	const closeBody = `{"state":"closed"}`

	t.Run("closing a log request asks the pipeline to delete its logs", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		w := lt.patch(t, taggedLogCase, closeBody)

		assertStatus(t, w, http.StatusOK)
		if len(lt.disp.calls) != 1 {
			t.Fatalf("dispatch calls = %d, want 1", len(lt.disp.calls))
		}
		if c := lt.disp.calls[0]; !c.purge || c.caseID != testLogCaseID {
			t.Errorf("call = %+v, want a purge of %s", c, testLogCaseID)
		}
		if len(lt.notes) != 0 {
			t.Errorf("work notes = %q, want none", lt.notes)
		}
	})

	t.Run("leaves other cases alone", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.patch(t, untaggedLogCase, closeBody)
		lt.patch(t, `{"id":"`+testLogCaseID+`","state":"work_in_progress","tags":null}`, closeBody)

		if len(lt.disp.calls) != 0 {
			t.Errorf("dispatch calls = %d, want 0", len(lt.disp.calls))
		}
	})

	t.Run("only on close", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.patch(t, taggedLogCase, `{"state":"solution_proposed"}`)
		lt.patch(t, taggedLogCase, `{"workState":"investigating"}`)
		lt.patch(t, taggedLogCase, `{"subject":"renamed"}`)

		if len(lt.disp.calls) != 0 {
			t.Errorf("dispatch calls = %d, want 0", len(lt.disp.calls))
		}
	})

	t.Run("not when the close fails", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
		lt.client.patchCaseFn = func(context.Context, string, []byte) ([]byte, error) {
			return nil, &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"conflict"}`}
		}
		w := lt.patch(t, taggedLogCase, closeBody)

		assertStatus(t, w, http.StatusConflict)
		if len(lt.disp.calls) != 0 {
			t.Errorf("dispatch calls = %d, want 0", len(lt.disp.calls))
		}
	})

	t.Run("retries, then notes a failure on the case without the upstream body", func(t *testing.T) {
		unavailable := &apierror.Error{StatusCode: http.StatusServiceUnavailable, Body: "token detail"}
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{errs: []error{unavailable, unavailable, unavailable}}, nil)
		w := lt.patch(t, taggedLogCase, closeBody)

		assertStatus(t, w, http.StatusOK)
		if len(lt.disp.calls) != 3 {
			t.Errorf("dispatch calls = %d, want 3", len(lt.disp.calls))
		}
		if len(lt.notes) != 1 {
			t.Fatalf("work notes = %q, want one", lt.notes)
		}
		if !strings.Contains(lt.notes[0], "could not be scheduled for deletion (the entity service answered 503)") {
			t.Errorf("work note = %q", lt.notes[0])
		}
		if strings.Contains(lt.notes[0], "token detail") {
			t.Error("the work note carries the upstream response body")
		}
	})

	t.Run("a retry that succeeds notes nothing", func(t *testing.T) {
		lt := newLogCollectionTest(t, &mockPipelineDispatcher{errs: []error{&apierror.Error{StatusCode: http.StatusBadGateway}}}, nil)
		lt.patch(t, taggedLogCase, closeBody)

		if len(lt.disp.calls) != 2 || len(lt.notes) != 0 {
			t.Errorf("calls = %d, notes = %q; want 2 and none", len(lt.disp.calls), lt.notes)
		}
	})

	t.Run("answers before the dispatch, which keeps the request's values but not its cancellation", func(t *testing.T) {
		disp := &mockPipelineDispatcher{release: make(chan struct{})}
		lt := newLogCollectionTest(t, disp, nil)
		lt.client.getCaseFn = func(context.Context, string) ([]byte, error) { return []byte(taggedLogCase), nil }
		lt.client.patchCaseFn = func(context.Context, string, []byte) ([]byte, error) { return []byte(`{}`), nil }
		ctx, cancelRequest := context.WithCancel(context.Background())
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testLogCaseID, strings.NewReader(closeBody)).WithContext(ctx))
		r.SetPathValue("id", testLogCaseID)
		w := httptest.NewRecorder()

		answered := make(chan struct{})
		go func() {
			lt.h.PatchCase(w, r)
			close(answered)
		}()
		select {
		case <-answered:
		case <-time.After(5 * time.Second):
			close(disp.release)
			t.Fatal("PatchCase waited for the dispatch")
		}
		assertStatus(t, w, http.StatusOK)
		cancelRequest()
		close(disp.release)
		waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if !lt.h.WaitForLogCollection(waitCtx) {
			t.Fatal("the background purge did not finish")
		}

		if len(disp.calls) != 1 || disp.calls[0].ctxErr != nil {
			t.Fatalf("calls = %+v, want one with a live context", disp.calls)
		}
	})

	t.Run("does nothing when not configured", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn:   func(context.Context, string) ([]byte, error) { return []byte(taggedLogCase), nil },
			patchCaseFn: func(context.Context, string, []byte) ([]byte, error) { return []byte(`{}`), nil },
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testLogCaseID, strings.NewReader(closeBody)))
		r.SetPathValue("id", testLogCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		h.WaitForLogCollection(context.Background())

		assertStatus(t, w, http.StatusOK)
	})

}

func TestDispatchWithRetry(t *testing.T) {
	noDispatchRetryWait(t)
	status := func(code int) error { return &apierror.Error{StatusCode: code} }
	network := errors.New("dial tcp: connection refused")

	for _, tc := range []struct {
		name      string
		errs      []error
		wantCalls int
		wantErr   bool
	}{
		{"succeeds first time", nil, 1, false},
		{"retries a 5xx", []error{status(http.StatusBadGateway)}, 2, false},
		{"retries a 429", []error{status(http.StatusTooManyRequests)}, 2, false},
		{"retries a network error", []error{network, network}, 3, false},
		{"gives up after three attempts", []error{status(500), status(503), status(502), nil}, 3, true},
		{"does not retry a 400", []error{status(http.StatusBadRequest)}, 1, true},
		{"does not retry a 403", []error{status(http.StatusForbidden)}, 1, true},
		{"does not retry a 404", []error{status(http.StatusNotFound)}, 1, true},
		{"does not retry a 409", []error{status(http.StatusConflict)}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disp := &mockPipelineDispatcher{errs: tc.errs}
			failures := 0
			err := dispatchWithRetry(context.Background(), func(ctx context.Context) error {
				return disp.StartLogCollection(ctx, testLogCaseID, nil)
			}, func(int, error) { failures++ })

			if len(disp.calls) != tc.wantCalls {
				t.Errorf("calls = %d, want %d", len(disp.calls), tc.wantCalls)
			}
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, want error %v", err, tc.wantErr)
			}
			if wantFailures := min(len(tc.errs), tc.wantCalls); failures != wantFailures {
				t.Errorf("failures reported = %d, want %d", failures, wantFailures)
			}
		})
	}

	t.Run("stops waiting when the context ends", func(t *testing.T) {
		dispatchRetryDelays = []time.Duration{time.Hour, time.Hour}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		disp := &mockPipelineDispatcher{errs: []error{status(503), status(503), status(503)}}
		start := time.Now()
		err := dispatchWithRetry(ctx, func(ctx context.Context) error {
			return disp.StartLogCollection(ctx, testLogCaseID, nil)
		}, func(int, error) {})

		if err == nil || len(disp.calls) != 1 || time.Since(start) > 5*time.Second {
			t.Errorf("err = %v, calls = %d after %v; want the first error, at once", err, len(disp.calls), time.Since(start))
		}
	})
}

func TestLogSafeError(t *testing.T) {
	tokenFailure := fmt.Errorf("entity: POST /cases: %w", &url.Error{Op: "Post", URL: "https://example.com/token", Err: &oauth2.RetrieveError{
		Response: &http.Response{StatusCode: http.StatusUnauthorized, Status: "401 Unauthorized"},
		Body:     []byte(`{"secret":"from the token endpoint"}`),
	}})
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"an upstream error keeps only its status", &apierror.Error{StatusCode: http.StatusBadGateway, Body: "secret"}, "upstream returned 502"},
		{"a wrapped token failure keeps only its status", tokenFailure, "token endpoint returned 401"},
		{"a token failure without a response", &oauth2.RetrieveError{Body: []byte("secret")}, "token request failed"},
		{"any other error is logged as it is", errors.New("dial tcp: connection refused"), "dial tcp: connection refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := logSafeError(tc.err); got != tc.want {
				t.Errorf("logSafeError = %q, want %q", got, tc.want)
			}
		})
	}
}

// Question ids sent in upper case, or padded, are matched like the lower-case
// ones the entity service lists.
func TestCreateCase_LogCollectionMatchesUpperCaseQuestionIDs(t *testing.T) {
	noDispatchRetryWait(t)
	body := logRequestBody(testLogItemID, completeLogRequestAnswers())
	for _, id := range testLogQuestionIDs {
		body = strings.ReplaceAll(body, `"`+id+`"`, `" `+strings.ToUpper(id)+` "`)
	}
	lt := newLogCollectionTest(t, &mockPipelineDispatcher{}, nil)
	w := lt.create(t, body)

	assertStatus(t, w, http.StatusCreated)
	if len(lt.disp.calls) != 1 {
		t.Fatalf("dispatch calls = %d, want 1 (work notes %q)", len(lt.disp.calls), lt.notes)
	}
}
