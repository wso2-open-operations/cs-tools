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

package moesif

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// serveRaw answers every search with body and records the request bodies.
func serveRaw(t *testing.T, status int, body string, queries *[]map[string]any) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("authorization = %q", got)
		}
		if queries != nil {
			raw, _ := io.ReadAll(r.Body)
			var q map[string]any
			_ = json.Unmarshal(raw, &q)
			*queries = append(*queries, q)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL + "/v1", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func firstSeenQuery() FirstSeenQuery {
	return FirstSeenQuery{
		From: from, To: to,
		ActionField: "action_name.raw", Actions: []string{"amp.console.session.start"},
		GroupField: "metadata.platform.raw", CompanyField: "company_id.raw",
	}
}

func TestFirstSeenReadsOneRowPerGroupAndCompany(t *testing.T) {
	var queries []map[string]any
	c := serveRaw(t, 200, `{"aggregations":{"group":{"buckets":[
		{"key":"Agent Manager","company":{"sum_other_doc_count":0,"buckets":[
			{"key":"a","first":{"value":1795523388812}},
			{"key":"b","first":{"value":1795590884757}}]}},
		{"key":"Integration Platform","company":{"sum_other_doc_count":0,"buckets":[
			{"key":"a","first":{"value":null}},
			{"key":"c","first":{"value":1796010308000}}]}}]}}}`, &queries)
	rows, truncated, err := c.FirstSeen(context.Background(), firstSeenQuery())
	if err != nil || truncated {
		t.Fatalf("first seen: %v, truncated %v", err, truncated)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %+v, want 3 (a row with no time is dropped)", rows)
	}
	if rows[0].Group != "Agent Manager" || rows[0].Company != "a" || !rows[0].At.Equal(time.UnixMilli(1795523388812).UTC()) {
		t.Errorf("first row = %+v", rows[0])
	}

	// The filter is a query (aggregations ignore a post_filter), no hits are asked for, and the
	// earliest time is a min aggregation per company.
	q := queries[0]
	if q["size"] != float64(0) || q["post_filter"] != nil {
		t.Errorf("size/post_filter = %v / %v", q["size"], q["post_filter"])
	}
	body := toJSONString(t, q)
	for _, want := range []string{`"query":{"bool":{"filter":[{"terms":{"action_name.raw":["amp.console.session.start"]}}]}}`,
		`"terms":{"field":"metadata.platform.raw"`, `"terms":{"field":"company_id.raw","size":5000}`, `"min":{"field":"request.time"}`} {
		if !strings.Contains(body, want) {
			t.Errorf("the request body lacks %s:\n%s", want, body)
		}
	}
}

func TestFirstSeenReportsATruncatedGroup(t *testing.T) {
	c := serveRaw(t, 200, `{"aggregations":{"group":{"buckets":[
		{"key":"Agent Manager","company":{"sum_other_doc_count":7,"buckets":[{"key":"a","first":{"value":1795523388812}}]}}]}}}`, nil)
	rows, truncated, err := c.FirstSeen(context.Background(), firstSeenQuery())
	if err != nil || !truncated || len(rows) != 1 {
		t.Errorf("rows %d, truncated %v, err %v; want the rows read and truncated", len(rows), truncated, err)
	}
}

func TestFirstSeenErrors(t *testing.T) {
	for name, status := range map[string]int{"unavailable": 503, "refused": 400} {
		c := serveRaw(t, status, `{}`, nil)
		if _, _, err := c.FirstSeen(context.Background(), firstSeenQuery()); err == nil || (name == "unavailable") != errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	c := serveRaw(t, 200, `not json`, nil)
	if _, _, err := c.FirstSeen(context.Background(), firstSeenQuery()); err == nil {
		t.Error("an unreadable response was accepted")
	}
	if _, _, err := c.FirstSeen(context.Background(), FirstSeenQuery{From: from, To: to}); err == nil {
		t.Error("a query with no fields was accepted")
	}
}

func toJSONString(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// More platforms than one read holds: a configured product may be the one cut off, so the read
// reports itself truncated instead of looking complete.
func TestFirstSeenReportsTruncatedGroups(t *testing.T) {
	c := serveRaw(t, 200, `{"aggregations":{"group":{"sum_other_doc_count":12,"buckets":[
		{"key":"Agent Manager","company":{"sum_other_doc_count":0,"buckets":[{"key":"a","first":{"value":1795523388812}}]}}]}}}`, nil)
	rows, truncated, err := c.FirstSeen(context.Background(), firstSeenQuery())
	if err != nil || !truncated || len(rows) != 1 {
		t.Errorf("rows %d, truncated %v, err %v; want the rows read and truncated", len(rows), truncated, err)
	}
	complete := serveRaw(t, 200, `{"aggregations":{"group":{"sum_other_doc_count":0,"buckets":[]}}}`, nil)
	if _, truncated, err := complete.FirstSeen(context.Background(), firstSeenQuery()); err != nil || truncated {
		t.Errorf("a complete read: truncated %v, err %v", truncated, err)
	}
}
