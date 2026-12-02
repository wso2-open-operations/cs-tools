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

package entity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// newTestClient returns a Client pointed at upstream, with a stub token server.
func newTestClient(t *testing.T, upstream *httptest.Server) *Client {
	t.Helper()
	return NewClient(Config{
		BaseURL:      upstream.URL,
		TokenURL:     tokenServer(t).URL,
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})
}

// TestProductAPIReadRequestURIs pins the exact GET URIs of the CSM Product API
// reads, including when the optional query parameter is omitted.
func TestProductAPIReadRequestURIs(t *testing.T) {
	var got []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		got = append(got, r.URL.RequestURI())
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	client := newTestClient(t, upstream)
	ctx := context.Background()
	for _, call := range []func() ([]byte, error){
		func() ([]byte, error) { return client.ListReleaseLines(ctx, false) },
		func() ([]byte, error) { return client.ListReleaseLines(ctx, true) },
		func() ([]byte, error) { return client.ListCarbonPlatformHistory(ctx) },
		func() ([]byte, error) { return client.ListCarbonKernelReleases(ctx) },
	} {
		if _, err := call(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	want := []string{"/release-lines", "/release-lines?includeRetired=true", "/carbon-platform-history", "/carbon-kernel-releases"}
	if len(got) != len(want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("request %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestListProductVersionsPages verifies the request body and that pages are
// followed until hasMore is false, rows kept in order.
func TestListProductVersionsPages(t *testing.T) {
	var reqs []productVersionsSearch
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/product-versions/search" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var req productVersionsSearch
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("body %s: %v", raw, err)
		}
		reqs = append(reqs, req)
		// Two rows a page, three rows in all.
		var rows []string
		for i := req.Pagination.Offset; i < req.Pagination.Offset+2 && i < 3; i++ {
			rows = append(rows, `{"id":"`+strconv.Itoa(i)+`"}`)
		}
		more := req.Pagination.Offset+len(rows) < 3
		body := `{"productVersions":[` + strings.Join(rows, ",") + `],"hasMore":` + strconv.FormatBool(more) + `}`
		_, _ = w.Write([]byte(body))
	}))
	defer upstream.Close()

	got, err := newTestClient(t, upstream).ListProductVersions(context.Background(), "support-matrix")
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"productVersions":[{"id":"0"},{"id":"1"},{"id":"2"}]}`; string(got) != want {
		t.Errorf("body = %s, want %s", got, want)
	}
	if len(reqs) != 2 || reqs[0].Pagination.Offset != 0 || reqs[1].Pagination.Offset != 2 {
		t.Fatalf("requests = %+v", reqs)
	}
	for _, r := range reqs {
		if r.Feed != "support-matrix" || !r.ExcludeRetired || r.Pagination.Limit != productVersionsPageSize {
			t.Errorf("request = %+v", r)
		}
	}
}

// TestListProductVersionsEmpty verifies an empty feed is an empty list, not null.
func TestListProductVersionsEmpty(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"productVersions":[],"hasMore":false}`))
	}))
	defer upstream.Close()

	got, err := newTestClient(t, upstream).ListProductVersions(context.Background(), "")
	if err != nil || string(got) != `{"productVersions":[]}` {
		t.Fatalf("got %s, %v", got, err)
	}
}
