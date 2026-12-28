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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/wso2cloud"
)

func TestWso2CloudRequestHandler_DecisionBodyIsCheckedFirst(t *testing.T) {
	for _, body := range []string{
		`{"status":"approved","unexpected":true}`,
		`{"status":"approved"} {"status":"rejected"}`,
		`{"status":"approved"`,
	} {
		t.Run(body, func(t *testing.T) {
			fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@wso2.com")}
			applier := &fakeApplier{}
			w := httptest.NewRecorder()
			NewWso2CloudRequestHandler(fake, applier).ResolveRequest(w, wcrRequest(http.MethodPost, body, wcrApprover))
			if w.Code != http.StatusBadRequest || len(applier.applied) != 0 || len(fake.calls) != 0 {
				t.Fatalf("status %d, applied %d, calls %+v; want 400 and nothing done", w.Code, len(applier.applied), fake.calls)
			}
		})
	}
	t.Run("keys in any case and a remark are accepted, as entity-service accepts them", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@wso2.com")}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, &fakeApplier{}).ResolveRequest(w, wcrRequest(http.MethodPost, `{"Status":"approved","remark":"ok"}`, wcrApprover))
		if w.Code != http.StatusOK || !fake.resolved() {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
	})
}

func TestWso2CloudRequestHandler_ApprovalHoldsAClaim(t *testing.T) {
	path := "/wso2-cloud-requests/" + wcrID
	t.Run("a request someone else is applying is refused before anything is applied", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{
			stored:   pendingWcr("engineer@wso2.com"),
			pathErrs: map[string]error{path + "/claim": &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"this request is being approved by other@wso2.com"}`}},
		}
		applier := &fakeApplier{}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, applier).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		if w.Code != http.StatusConflict || len(applier.applied) != 0 || fake.resolved() {
			t.Fatalf("status %d, applied %d, calls %+v", w.Code, len(applier.applied), fake.calls)
		}
		if !strings.Contains(w.Body.String(), "being approved by other@wso2.com") {
			t.Errorf("body = %s, want entity-service's reason", w.Body)
		}
	})
	t.Run("an approval that was applied but not recorded keeps its claim", func(t *testing.T) {
		saved := wso2CloudRecordBackoff
		wso2CloudRecordBackoff = time.Millisecond
		t.Cleanup(func() { wso2CloudRecordBackoff = saved })
		fake := &fakeWso2CloudRequestClient{
			stored:   pendingWcr("engineer@wso2.com"),
			pathErrs: map[string]error{path + "/resolve": &apierror.Error{StatusCode: http.StatusServiceUnavailable}},
		}
		applier := &fakeApplier{}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, applier).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		if len(applier.applied) != 1 || fake.released() {
			t.Fatalf("applied %d, calls %+v; the claim must stay so nobody rejects an applied change", len(applier.applied), fake.calls)
		}
	})
	t.Run("an approval WSO2 Cloud may have applied keeps its claim and records nothing", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@wso2.com")}
		applier := &fakeApplier{err: fmt.Errorf("PATCH /x: %w", wso2cloud.ErrOutcomeUnknown)}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, applier).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		if w.Code != http.StatusServiceUnavailable || fake.released() || fake.resolved() {
			t.Fatalf("status %d, calls %+v; want 503 with the claim kept and nothing recorded", w.Code, fake.calls)
		}
		if !strings.Contains(w.Body.String(), "approve the request again") {
			t.Errorf("body = %s, want the approver told to approve again", w.Body)
		}
	})
	t.Run("an approval WSO2 Cloud refused releases its claim", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@wso2.com")}
		applier := &fakeApplier{err: &wso2cloud.APIError{Status: http.StatusBadRequest, Message: "usage is over the plan's limits"}}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, applier).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		if w.Code != http.StatusConflict || !fake.released() {
			t.Fatalf("status %d, calls %+v; a refusal must release the claim", w.Code, fake.calls)
		}
	})
}

func TestWso2CloudRequestHandler_DryRunWritesNothingToSalesforce(t *testing.T) {
	base := "/wso2-cloud-requests/" + wcrID
	t.Run("a customer upgrade is approved but not linked", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: customerUpgradeWcr("engineer@wso2.com"), byPath: map[string]string{
			base + "/salesforce-account": `{"hasActiveSubscription":true}`,
		}}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, wso2cloud.DryRun{}).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		if w.Code != http.StatusOK || !fake.resolved() || fake.calledPath(http.MethodPut, base+"/salesforce-link") {
			t.Fatalf("status %d, calls %+v; want approved and no Salesforce link", w.Code, fake.calls)
		}
	})
	t.Run("a link retry is refused", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, wso2cloud.DryRun{}).LinkSalesforce(w, wcrRequest(http.MethodPut, "", wcrApprover))
		if w.Code != http.StatusConflict || len(fake.calls) != 0 {
			t.Fatalf("status %d, calls %+v; want 409 and no call", w.Code, fake.calls)
		}
	})
}

func TestWso2CloudRequestHandler_ApprovalRemarkIsCheckedFirst(t *testing.T) {
	for name, body := range map[string]string{
		"too long": `{"status":"approved","remark":"` + strings.Repeat("x", 2001) + `"}`,
		"a NUL":    `{"status":"approved","remark":"a\u0000b"}`,
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@wso2.com")}
			applier := &fakeApplier{}
			w := httptest.NewRecorder()
			NewWso2CloudRequestHandler(fake, applier).ResolveRequest(w, wcrRequest(http.MethodPost, body, wcrApprover))
			if w.Code != http.StatusBadRequest || len(applier.applied) != 0 || len(fake.calls) != 0 {
				t.Fatalf("status %d, applied %d, calls %+v; want 400 and nothing done", w.Code, len(applier.applied), fake.calls)
			}
		})
	}
	t.Run("2000 characters after trimming is accepted", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@wso2.com")}
		w := httptest.NewRecorder()
		body := `{"status":"approved","remark":"  ` + strings.Repeat("x", 2000) + `  "}`
		NewWso2CloudRequestHandler(fake, &fakeApplier{}).ResolveRequest(w, wcrRequest(http.MethodPost, body, wcrApprover))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
	})
}

func TestWso2CloudRequestHandler_AppliesTheRequestAsClaimed(t *testing.T) {
	path := "/wso2-cloud-requests/" + wcrID
	// Read before the claim: no billing account. Claimed: an earlier approval recorded one.
	before := pendingWcr("engineer@wso2.com")
	claimed := strings.Replace(before, `"status":"pending"`, `"status":"pending","billingAccountId":"ba-earlier"`, 1)
	fake := &fakeWso2CloudRequestClient{stored: before, byPath: map[string]string{path + "/claim": claimed}}
	applier := &fakeApplier{}
	w := httptest.NewRecorder()
	NewWso2CloudRequestHandler(fake, applier).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
	if w.Code != http.StatusOK || len(applier.applied) != 1 {
		t.Fatalf("status %d, applied %d", w.Code, len(applier.applied))
	}
	if got := applier.applied[0].BillingAccountID; got == nil || *got != "ba-earlier" {
		t.Fatalf("applied with billing account %v, want the one recorded before the claim was taken", got)
	}
}

func TestWso2CloudRequestHandler_RecordingAnAppliedChangeIsRetried(t *testing.T) {
	saved := wso2CloudRecordBackoff
	wso2CloudRecordBackoff = time.Millisecond
	t.Cleanup(func() { wso2CloudRecordBackoff = saved })
	path := "/wso2-cloud-requests/" + wcrID

	t.Run("a brief outage is ridden out", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@wso2.com"), failTimes: map[string]int{path + "/resolve": 2}}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, &fakeApplier{}).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
	})
	t.Run("a refusal is not retried", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{
			stored:   pendingWcr("engineer@wso2.com"),
			pathErrs: map[string]error{path + "/resolve": &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"no"}`}},
		}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, &fakeApplier{}).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		resolves := 0
		for _, c := range fake.calls {
			if strings.HasSuffix(c.path, "/resolve") {
				resolves++
			}
		}
		if w.Code != http.StatusConflict || resolves != 1 {
			t.Fatalf("status %d, resolve calls %d; want 409 and one call", w.Code, resolves)
		}
	})
}
