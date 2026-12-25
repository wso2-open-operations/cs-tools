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
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

func TestCreateComment(t *testing.T) {
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) {
		writeJSON(w, 201, map[string]any{"id": 42, "nodeId": "n", "body": "hello", "createdAt": "2026-01-02T03:04:05Z", "updatedAt": "2026-01-02T03:04:05Z"})
	})
	got, err := o.client().CreateComment(t.Context(), testIssue, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 42 || got.Body != "hello" || !got.CreatedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("comment = %+v", got)
	}
	c := o.calls[0]
	if c.Method != "POST" || c.URI != testIssueURI+"/comments" || c.Body["body"] != "hello" || c.Auth != "Bearer token-1" {
		t.Fatalf("request = %+v", c)
	}
	if _, err := o.client().CreateComment(t.Context(), testIssue, "  "); err == nil {
		t.Fatal("empty comment must be refused")
	}
}

func TestListComments_PagesUntilShortPage(t *testing.T) {
	o := newOpsServer(t, func(r recorded, w http.ResponseWriter) {
		n := 100
		if strings.HasSuffix(r.URI, "page=3") {
			n = 1
		}
		items := make([]map[string]any, n)
		for i := range items {
			items[i] = map[string]any{"id": i + 1, "body": "b", "authorLogin": "jane-doe-example", "createdAt": "2026-01-02T03:04:05Z", "htmlUrl": "https://example.com/c"}
		}
		if n == 1 {
			items[0]["authorLogin"] = nil
		}
		writeJSON(w, 200, items)
	})
	got, err := o.client().ListComments(t.Context(), testIssue)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 201 || got[0].User.Login != "jane-doe-example" || got[200].User.Login != "" || got[0].HTMLURL != "https://example.com/c" {
		t.Fatalf("len=%d first=%+v last=%+v", len(got), got[0], got[200])
	}
	want := []string{"?perPage=100&page=1", "?perPage=100&page=2", "?perPage=100&page=3"}
	for i, w := range want {
		if o.calls[i].Method != "GET" || o.calls[i].URI != testIssueURI+"/comments"+w {
			t.Fatalf("call %d = %+v", i, o.calls[i])
		}
	}
}

func TestListComments_PageCap(t *testing.T) {
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) {
		items := make([]map[string]any, 100)
		for i := range items {
			items[i] = map[string]any{"id": i, "createdAt": "2026-01-02T03:04:05Z"}
		}
		writeJSON(w, 200, items)
	})
	if _, err := o.client().ListComments(t.Context(), testIssue); err == nil || len(o.calls) != 50 {
		t.Fatalf("err=%v calls=%d, want an error after 50 pages", err, len(o.calls))
	}
}

func TestListComments_BadTimestamp(t *testing.T) {
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) {
		writeJSON(w, 200, []map[string]any{{"id": 1, "createdAt": "yesterday"}})
	})
	if _, err := o.client().ListComments(t.Context(), testIssue); err == nil {
		t.Fatal("an unreadable timestamp must be an error")
	}
}

func TestSetLabelsAndSetState(t *testing.T) {
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) { writeJSON(w, 200, map[string]any{"number": 7}) })
	c := o.client()
	if err := c.SetLabels(t.Context(), testIssue, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetLabels(t.Context(), testIssue, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.SetState(t.Context(), testIssue, github.StateClosed); err != nil {
		t.Fatal(err)
	}
	if err := c.SetState(t.Context(), testIssue, "bogus"); err == nil {
		t.Fatal("unknown state must be refused")
	}
	for i, c := range o.calls {
		if c.Method != "PATCH" || c.URI != testIssueURI {
			t.Fatalf("call %d = %+v", i, c)
		}
	}
	if len(o.calls) != 3 {
		t.Fatalf("calls = %d", len(o.calls))
	}
	if l, _ := o.calls[0].Body["labels"].([]any); len(l) != 2 {
		t.Fatalf("labels body = %v", o.calls[0].Body)
	}
	if l, ok := o.calls[1].Body["labels"].([]any); !ok || len(l) != 0 {
		t.Fatalf("nil labels must send an empty array, got %v", o.calls[1].Body)
	}
	if o.calls[2].Body["state"] != "closed" || len(o.calls[2].Body) != 1 {
		t.Fatalf("state body = %v", o.calls[2].Body)
	}
}
