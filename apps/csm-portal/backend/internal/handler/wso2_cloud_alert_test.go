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
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

func TestWso2CloudRequestHandler_AlertsWhenAnAppliedChangeIsNotRecorded(t *testing.T) {
	saved := wso2CloudRecordBackoff
	wso2CloudRecordBackoff = time.Millisecond
	t.Cleanup(func() { wso2CloudRecordBackoff = saved })
	path := "/wso2-cloud-requests/" + wcrID

	approve := func(t *testing.T, resolveErr error) (*httptest.ResponseRecorder, string) {
		t.Helper()
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })
		fake := &fakeWso2CloudRequestClient{
			stored:   pendingWcr("engineer@wso2.com"),
			pathErrs: map[string]error{path + "/resolve": resolveErr},
		}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, &fakeApplier{}).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		return w, buf.String()
	}

	t.Run("entity-service down: alert logged and the approver told to approve again", func(t *testing.T) {
		w, logs := approve(t, &apierror.Error{StatusCode: http.StatusServiceUnavailable})
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "approve the request again") {
			t.Fatalf("status %d, body %s", w.Code, w.Body)
		}
		for _, want := range []string{
			"level=ERROR",
			"alert=" + wso2CloudAlertNotRecorded,
			"requestId=" + wcrID,
			"requestNumber=WCR0000001",
			"type=lock_user",
			"targetId=scim-1",
			"userID=u-approver",
		} {
			if !strings.Contains(logs, want) {
				t.Errorf("log missing %q: %s", want, logs)
			}
		}
		if strings.Contains(logs, "@wso2.com") {
			t.Errorf("log carries an email: %s", logs)
		}
	})

	t.Run("a refusal keeps entity-service's reason and still alerts", func(t *testing.T) {
		w, logs := approve(t, &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"no longer pending"}`})
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "no longer pending") {
			t.Fatalf("status %d, body %s", w.Code, w.Body)
		}
		if !strings.Contains(logs, "alert="+wso2CloudAlertNotRecorded) {
			t.Errorf("no alert logged: %s", logs)
		}
	})
}
