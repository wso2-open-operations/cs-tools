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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestTokenFetchTimeout verifies that a stalled token endpoint fails requests
// within the configured timeout rather than blocking indefinitely.
func TestTokenFetchTimeout(t *testing.T) {
	// Must not be parallel: mutates package-level tokenFetchTimeout, which parallel tests read via NewCustomerEntityClient.

	// Token server that stalls longer than tokenFetchTimeout but returns eventually
	// so httptest.Server.Close() can drain cleanly.
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	defer tokenSrv.Close()

	// Use a short timeout so the test runs quickly.
	tokenFetchTimeout = 100 * time.Millisecond
	t.Cleanup(func() { tokenFetchTimeout = 10 * time.Second })

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      tokenSrv.URL,
		TokenURL:     tokenSrv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	start := time.Now()
	_, err := client.GetCase(context.Background(), "11111111-1111-1111-1111-111111111111")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error from hung token server, got nil")
	}
	// Should fail well within 1 s (configured at 100 ms); allow 2 s for CI jitter.
	if elapsed > 2*time.Second {
		t.Errorf("token fetch took %v; expected <2s with 100ms timeout", elapsed)
	}
}

// TestSearchTagsSendsPostWithBody pins the entity-service call shape for tag
// search: a POST to /tags/search carrying the caller's body byte-for-byte. The
// old contract was a GET with `q`/`limit` query params and is gone; asserting
// on the raw bytes (rather than decoding through a struct) is what makes this
// test able to catch a silent key rename.
func TestSearchTagsSendsPostWithBody(t *testing.T) {
	t.Parallel()

	const reqBody = `{"filters":{"searchQuery":"micro"},"limit":20}`

	var gotMethod, gotPath, gotRawQuery string
	var gotBody []byte

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/tags/search", func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotRawQuery = r.URL.RawQuery
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tags":[]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	if _, err := client.SearchTags(context.Background(), []byte(reqBody)); err != nil {
		t.Fatalf("SearchTags: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/tags/search" {
		t.Errorf("path = %q, want /tags/search", gotPath)
	}
	if gotRawQuery != "" {
		t.Errorf("query string = %q, want empty (the query moved into the body)", gotRawQuery)
	}
	if string(gotBody) != reqBody {
		t.Errorf("body = %s, want %s", gotBody, reqBody)
	}
}

func TestStartLogCollectionSendsPostWithBody(t *testing.T) {
	t.Parallel()

	const reqBody = `{"cluster":"dv-us-east","podName":"api-"}`

	var gotMethod, gotPath string
	var gotBody []byte

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/cases/", func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	if err := client.StartLogCollection(context.Background(), "4f0c1f5e-8a3b-4c1d-9e2f-1a2b3c4d5e6f", []byte(reqBody)); err != nil {
		t.Fatalf("StartLogCollection: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if want := "/cases/4f0c1f5e-8a3b-4c1d-9e2f-1a2b3c4d5e6f/log-collection"; gotPath != want {
		t.Errorf("path = %q, want %s", gotPath, want)
	}
	if string(gotBody) != reqBody {
		t.Errorf("body = %s, want %s", gotBody, reqBody)
	}
}

func TestPurgeLogCollectionSendsDelete(t *testing.T) {
	t.Parallel()

	var gotMethod, gotPath string

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/cases/", func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusAccepted)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	if err := client.PurgeLogCollection(context.Background(), "case-1"); err != nil {
		t.Fatalf("PurgeLogCollection: %v", err)
	}
	if gotMethod != http.MethodDelete {
		t.Errorf("method = %q, want DELETE", gotMethod)
	}
	if gotPath != "/cases/case-1/log-collection" {
		t.Errorf("path = %q, want /cases/case-1/log-collection", gotPath)
	}
}

// TestAggregateTimeCardsSendsPostWithBody pins the entity-service call shape
// for the time card aggregate: a POST to /time-cards/aggregate carrying the
// caller's body byte-for-byte.
func TestAggregateTimeCardsSendsPostWithBody(t *testing.T) {
	t.Parallel()

	const reqBody = `{"groupBy":"user","measure":"minutes","maxGroups":5}`

	var gotMethod, gotPath string
	var gotBody []byte

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/time-cards/aggregate", func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"groups":[],"othersCount":0,"totalRecords":0}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	if _, err := client.AggregateTimeCards(context.Background(), []byte(reqBody)); err != nil {
		t.Fatalf("AggregateTimeCards: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/time-cards/aggregate" {
		t.Errorf("path = %q, want /time-cards/aggregate", gotPath)
	}
	if string(gotBody) != reqBody {
		t.Errorf("body = %s, want %s", gotBody, reqBody)
	}
}

// TestGetGroupSendsGetToGroupsID pins the entity-service call shape for the
// group page opened from an approval stage: GET /groups/{id} (a "group" id,
// not the team lookup) with no body and the id escaped into the path.
func TestGetGroupSendsGetToGroupsID(t *testing.T) {
	t.Parallel()

	const id = "22222222-2222-4222-8222-222222222222"
	var gotMethod, gotPath string
	var gotBody []byte

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/groups/", func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"` + id + `","name":"CAB Approval","members":[],"total":0}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	raw, err := client.GetGroup(context.Background(), id)
	if err != nil {
		t.Fatalf("GetGroup: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	if gotPath != "/groups/"+id {
		t.Errorf("path = %q, want /groups/%s", gotPath, id)
	}
	if len(gotBody) != 0 {
		t.Errorf("body = %q, want none", gotBody)
	}
	if string(raw) == "" {
		t.Error("empty response")
	}
}

// TestGetCommentSendsGetToCommentsID pins the entity-service call shape
// CommentHandler relies on to learn a comment's author before deciding
// whether to allow an edit/delete (see comments.go's authorizeCommentActor):
// a GET to /comments/{id} with no body and the id escaped into the path.
func TestGetCommentSendsGetToCommentsID(t *testing.T) {
	t.Parallel()

	const id = "33333333-3333-4333-8333-333333333333"
	var gotMethod, gotPath string
	var gotBody []byte

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/comments/", func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"` + id + `","createdBy":{"email":"jane.doe@example.com"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	raw, err := client.GetComment(context.Background(), id)
	if err != nil {
		t.Fatalf("GetComment: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	if gotPath != "/comments/"+id {
		t.Errorf("path = %q, want /comments/%s", gotPath, id)
	}
	if len(gotBody) != 0 {
		t.Errorf("body = %q, want none", gotBody)
	}
	if string(raw) == "" {
		t.Error("empty response")
	}
}

func TestNewCustomerEntityClientTimeout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		cfg  time.Duration
		want time.Duration
	}{
		{"unset uses default", 0, 60 * time.Second},
		{"configured value applied", 90 * time.Second, 90 * time.Second},
	} {
		c := NewCustomerEntityClient(CustomerEntityConfig{Timeout: tc.cfg})
		if c.http.Timeout != tc.want {
			t.Errorf("%s: client timeout = %v, want %v", tc.name, c.http.Timeout, tc.want)
		}
	}
}

// TestCreateCaseForwardsBodyAndUserIDToken pins that POST /cases reaches the
// entity service with the caller's x-user-id-token (which it uses to decide
// whether the caller is internal) and with the watchList in the body intact.
func TestCreateCaseForwardsBodyAndUserIDToken(t *testing.T) {
	t.Parallel()

	const reqBody = `{"type":"case","watchList":["jane.doe@example.com"]}`

	var gotPath, gotToken string
	var gotBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/cases", func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotToken = r.Header.Get("x-user-id-token")
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"case-1"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL:      srv.URL,
		TokenURL:     srv.URL + "/token",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
	})

	ctx := WithUserIDToken(context.Background(), "user-id-token-value")
	if _, err := client.CreateCase(ctx, []byte(reqBody)); err != nil {
		t.Fatalf("CreateCase: %v", err)
	}
	if gotPath != "/cases" {
		t.Errorf("path = %q, want /cases", gotPath)
	}
	if gotToken != "user-id-token-value" {
		t.Errorf("x-user-id-token = %q, want user-id-token-value", gotToken)
	}
	if string(gotBody) != reqBody {
		t.Errorf("body = %s, want %s", gotBody, reqBody)
	}
}
