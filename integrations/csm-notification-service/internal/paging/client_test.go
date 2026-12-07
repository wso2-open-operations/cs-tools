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

package paging

import (
	"context"
	"errors"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// entity-service decides whether a caller may read the rota from
// x-jwt-assertion's client_id, not from Authorization. A Choreo gateway
// translates one into the other in a real deployment; nothing does locally, so
// without this header every rota lookup is refused and every rung of a real
// ladder resolves to nobody.
//
// Verified against a running entity-service: the same endpoint answers 401
// without the header and 200 with it.
func TestEntityClient_SendsTheClientAssertion(t *testing.T) {
	var gotAssertion, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAssertion = r.Header.Get("x-jwt-assertion")
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"assignments":[],"count":0}`))
	}))
	defer srv.Close()

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-assertion-token","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()

	c := NewEntityClient(EntityConfig{
		BaseURL: srv.URL, TokenURL: tokenSrv.URL,
		ClientID: "csm-notification-service-dev-client", ClientSecret: "s",
	})
	if _, err := c.OnDutyAt(context.Background(), time.Now(), false); err != nil {
		t.Fatalf("OnDutyAt: %v", err)
	}
	if gotAssertion != "test-assertion-token" {
		t.Errorf("x-jwt-assertion = %q, want the access token", gotAssertion)
	}
	// Authorization still carries it too, which is what the gateway and every
	// other caller expect.
	if gotAuth == "" {
		t.Error("Authorization was dropped; the OAuth2 transport must still set it")
	}
}

// DialNumbers reads the number to call and its source; from an older
// entity-service, which sends only the paging-only number, it reads that with
// no source, so the resolver still puts the profile first.
func TestEntityClient_DialNumbers(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("emails")
		_, _ = w.Write([]byte(`{"contacts":[
		  {"userId":"u1","email":"A@example.com","dialPhone":"+94770000001","dialSource":"profile","profilePhone":"+94770000001","phone":"+94770000011"},
		  {"userId":"u2","email":"b@example.com","dialPhone":"","dialSource":"","profilePhone":"077","phone":""},
		  {"userId":"u3","email":"c@example.com","phone":"+94770000013","setBy":"lead@example.com"}]}`))
	}))
	defer srv.Close()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()

	c := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})
	got, err := c.DialNumbers(context.Background(), []string{"a@example.com", "b@example.com", "c@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "a@example.com,b@example.com,c@example.com" {
		t.Errorf("emails = %q", gotQuery)
	}
	want := map[string]DialNumber{
		"a@example.com": {Number: "+94770000001", Source: DialSourceProfile},
		"c@example.com": {Number: "+94770000013"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for e, w := range want {
		if got[e] != w {
			t.Errorf("%s = %+v, want %+v", e, got[e], w)
		}
	}
}

// Scenario: a failed SME alerts read keeps the status and drops the body:
// the caller wraps the error into its retry logs, and a body is not for logs.
func TestEntityClient_SMEGitIssueAlertsDropsTheBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"message":"secret upstream detail lead@example.com"}`))
	}))
	defer srv.Close()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()
	c := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})
	_, err := c.SMEGitIssueAlerts(context.Background())
	var ae *apierror.Error
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("err = %v, want the 503 status", err)
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "@example.com") {
		t.Fatalf("error carries the body: %q", err.Error())
	}
}

// Scenario: the SME Git issue status read asks entity-service for one issue
// by repository and number (query-escaped) and returns the body as sent; a
// failure keeps the status and drops the body.
func TestEntityClient_SMEGitIssueStatus(t *testing.T) {
	var gotPath, gotRepo, gotNumber string
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotRepo, gotNumber = r.URL.Path, r.URL.Query().Get("repository"), r.URL.Query().Get("number")
		if fail {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"secret upstream detail"}`))
			return
		}
		_, _ = w.Write([]byte(`{"found":true,"taken":true,"takenBy":"sme-lead"}`))
	}))
	defer srv.Close()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()
	c := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})
	raw, err := c.SMEGitIssueStatus(context.Background(), "example-org/repo&x=1", 42)
	if err != nil || !strings.Contains(string(raw), `"takenBy":"sme-lead"`) {
		t.Fatalf("raw %s, %v", raw, err)
	}
	if gotPath != "/sme-git-issues/status" || gotRepo != "example-org/repo&x=1" || gotNumber != "42" {
		t.Fatalf("asked %s repository=%q number=%q", gotPath, gotRepo, gotNumber)
	}
	fail = true
	_, err = c.SMEGitIssueStatus(context.Background(), "example-org/repo", 42)
	var ae *apierror.Error
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusNotFound || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v, want the 404 status and no body", err)
	}
}
