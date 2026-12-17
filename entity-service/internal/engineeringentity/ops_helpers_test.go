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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

type recorded struct {
	Method string
	URI    string
	Auth   string
	Body   map[string]any
}

// opsServer answers every /engineering/ request through handle and records it.
type opsServer struct {
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []recorded
	tokens int
}

func newOpsServer(t *testing.T, handle func(r recorded, w http.ResponseWriter)) *opsServer {
	t.Helper()
	o := &opsServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		o.mu.Lock()
		o.tokens++
		n := o.tokens
		o.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("token-%d", n), "expires_in": 3600})
	})
	mux.HandleFunc("/engineering/", func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{Method: r.Method, URI: r.URL.RequestURI(), Auth: r.Header.Get("Authorization")}
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &rec.Body)
		}
		o.mu.Lock()
		o.calls = append(o.calls, rec)
		o.mu.Unlock()
		handle(rec, w)
	})
	o.srv = httptest.NewServer(mux)
	t.Cleanup(o.srv.Close)
	return o
}

func (o *opsServer) client() *Client {
	return New(o.srv.URL+"/engineering", ClientCredentialsConfig{
		TokenURL: o.srv.URL + "/token", ClientID: "client-id-example", ClientSecret: testSecret,
	})
}

var testIssue = github.Issue{Owner: "example-org", Repository: "example-repo", Number: 7}

const testIssueURI = "/engineering/orgs/example-org/repos/example-org/example-repo/issues/7"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
