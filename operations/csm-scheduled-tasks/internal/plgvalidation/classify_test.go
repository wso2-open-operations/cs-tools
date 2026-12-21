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

package plgvalidation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeServer serves a token and the two calls the clients make.
func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/token":
			_, _ = io.WriteString(w, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`)
		case r.Header.Get("Authorization") != "Bearer t":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodGet && r.URL.Path == "/users/u-1/email":
			_, _ = io.WriteString(w, `{"userUuid":"u-1","email":"jane@acme.example"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/ai/email-domains/classify":
			raw, _ := io.ReadAll(r.Body)
			if string(raw) != `{"domain":"acme.example"}` {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"domain":"acme.example","classification":"CORPORATE","source":"model"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"email":"must-not-leak@acme.example"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestClients(t *testing.T) {
	srv := fakeServer(t)
	cfg := Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret"}
	ctx := context.Background()

	dir, err := NewDirectoryClient(DirectoryConfig{Config: cfg, UserEmailPath: "/users/{userId}/email"})
	if err != nil {
		t.Fatal(err)
	}
	if email, err := dir.UserEmail(ctx, "u-1"); err != nil || email != "jane@acme.example" {
		t.Errorf("UserEmail = %q, %v", email, err)
	}
	if _, err := dir.UserEmail(ctx, "u-2"); err == nil || strings.Contains(err.Error(), "@") {
		t.Errorf("missing user: err %v, want a status and no body", err)
	}

	ai, err := NewAIClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if class, err := ai.Classify(ctx, "acme.example"); err != nil || class != "CORPORATE" {
		t.Errorf("Classify = %q, %v", class, err)
	}
}

func TestClassifyValidatesTheReply(t *testing.T) {
	reply, status := "", http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			_, _ = io.WriteString(w, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	ai, err := NewAIClient(Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ reply, want string }{
		{`{"classification":"corporate"}`, "CORPORATE"},
		{` {"classification":" Unknown "}`, "UNKNOWN"},
		{`{"classification":""}`, ""},
		{`{}`, ""},
		{`{"classification":"WEIRD"}`, ""},
	} {
		reply = c.reply
		got, err := ai.Classify(context.Background(), "acme.example")
		if (c.want == "") != (err != nil) || got != c.want {
			t.Errorf("reply %s: got %q, err %v, want %q", c.reply, got, err, c.want)
		}
	}
	status = http.StatusTooManyRequests
	if _, err := ai.Classify(context.Background(), "acme.example"); !errors.Is(err, ErrThrottled) {
		t.Errorf("429: err = %v, want ErrThrottled", err)
	}
}

// Each lookup goes to the Cloud of the organisation's region; none or an unknown one uses the default.
func TestRegionalDirectoryPicksTheCloudOfTheRegion(t *testing.T) {
	serve := func(email string) *httptest.Server {
		return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]string{"email": email})
		}))
	}
	us, eu := serve("a@us.example"), serve("a@eu.example")
	defer us.Close()
	defer eu.Close()
	client := func(srv *httptest.Server) *DirectoryClient {
		c := &DirectoryClient{http: srv.Client(), baseURL: srv.URL, path: "/users/{userId}/email"}
		return c
	}
	dir := NewRegionalDirectory(client(us), map[string]*DirectoryClient{"us": client(us), "eu": client(eu)})
	for region, want := range map[string]string{
		"eu": "a@eu.example", " EU ": "a@eu.example", "us": "a@us.example",
		"": "a@us.example", "apac": "a@us.example",
	} {
		if email, err := dir.UserEmail(context.Background(), region, "u-1"); err != nil || email != want {
			t.Errorf("region %q: %q, %v; want %q", region, email, err, want)
		}
	}
}
