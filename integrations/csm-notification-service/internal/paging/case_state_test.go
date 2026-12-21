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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// Scenario: the SME calls' case check reads GET /cases/{id} and returns the
// case's state as sent; a case with no state is empty; a failure keeps only
// its status.
func TestEntityClient_CaseState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/cases/case%2F1":
			_, _ = w.Write([]byte(`{"id":"case/1","state":"closed","description":"secret body"}`))
		case "/cases/no-state":
			_, _ = w.Write([]byte(`{"id":"no-state","state":null}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"case case-x not found for someone@example.com"}`))
		}
	}))
	defer srv.Close()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()
	c := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})

	if got, err := c.CaseState(context.Background(), "case/1"); err != nil || got != "closed" {
		t.Fatalf("CaseState = %q, %v; want closed", got, err)
	}
	if got, err := c.CaseState(context.Background(), "no-state"); err != nil || got != "" {
		t.Fatalf("CaseState with no state = %q, %v", got, err)
	}
	_, err := c.CaseState(context.Background(), "case-x")
	var ae *apierror.Error
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusNotFound || ae.Body != "" {
		t.Fatalf("err = %#v, want a 404 with no body", err)
	}
	if _, err := c.CaseState(context.Background(), " "); err == nil {
		t.Fatal("an empty case id was read")
	}
}
