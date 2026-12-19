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

package engineeringentity

import (
	"fmt"
	"net/http"
	"testing"
)

func labelServer(t *testing.T, labels ...string) *opsServer {
	return newOpsServer(t, func(r recorded, w http.ResponseWriter) {
		items := []map[string]any{}
		for _, l := range labels {
			items = append(items, map[string]any{"name": l, "color": "ffffff"})
		}
		writeJSON(w, 200, map[string]any{"number": 7, "labels": items})
	})
}

func patchedLabels(t *testing.T, o *opsServer) []any {
	t.Helper()
	if len(o.calls) != 2 || o.calls[0].Method != "GET" || o.calls[0].URI != testIssueURI || o.calls[1].Method != "PATCH" {
		t.Fatalf("calls = %+v", o.calls)
	}
	l, _ := o.calls[1].Body["labels"].([]any)
	return l
}

func TestAddLabel(t *testing.T) {
	o := labelServer(t, "bug", "p1")
	if err := o.client().AddLabel(t.Context(), testIssue, "triaged"); err != nil {
		t.Fatal(err)
	}
	if l := patchedLabels(t, o); fmt.Sprint(l) != "[bug p1 triaged]" {
		t.Fatalf("labels = %v", l)
	}
}

func TestAddLabel_AlreadyPresentWritesNothing(t *testing.T) {
	o := labelServer(t, "bug")
	if err := o.client().AddLabel(t.Context(), testIssue, "bug"); err != nil {
		t.Fatal(err)
	}
	if len(o.calls) != 1 || o.calls[0].Method != "GET" {
		t.Fatalf("calls = %+v", o.calls)
	}
}

func TestRemoveLabel(t *testing.T) {
	o := labelServer(t, "bug", "p1", "triaged")
	if err := o.client().RemoveLabel(t.Context(), testIssue, "p1"); err != nil {
		t.Fatal(err)
	}
	if l := patchedLabels(t, o); fmt.Sprint(l) != "[bug triaged]" {
		t.Fatalf("labels = %v", l)
	}
}

func TestRemoveLabel_AbsentOrIssueMissingIsNotAnError(t *testing.T) {
	o := labelServer(t, "bug")
	if err := o.client().RemoveLabel(t.Context(), testIssue, "gone"); err != nil || len(o.calls) != 1 {
		t.Fatalf("err=%v calls=%d", err, len(o.calls))
	}
	missing := newOpsServer(t, func(_ recorded, w http.ResponseWriter) { writeJSON(w, 404, map[string]any{"message": "x"}) })
	if err := missing.client().RemoveLabel(t.Context(), testIssue, "bug"); err != nil {
		t.Fatalf("404 on remove must be success, got %v", err)
	}
}
