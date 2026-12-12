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

// CaseResponseMet reads GET /sla-status/clock-state for the case's RESPONSE
// clock: met only when the latest clock is ACHIEVED or COMPLETED. Every other
// answer (running, paused, breached and unanswered, cancelled by a
// conversion, no clock) is not met. A failure keeps only its status.
func TestEntityClient_CaseResponseMet(t *testing.T) {
	bodies := map[string]string{
		"achieved":    `{"found":true,"stage":"ACHIEVED","isActive":false,"hasBreached":false}`,
		"late":        `{"found":true,"stage":"ACHIEVED","isActive":false,"hasBreached":true}`,
		"completed":   `{"found":true,"stage":"COMPLETED","isActive":false}`,
		"lower":       `{"found":true,"stage":" achieved ","isActive":false}`,
		"running":     `{"found":true,"stage":"IN_PROGRESS","isActive":true}`,
		"paused":      `{"found":true,"stage":"PAUSED","isActive":true}`,
		"breached":    `{"found":true,"stage":"BREACHED","isActive":true,"hasBreached":true}`,
		"cancelled":   `{"found":true,"stage":"CANCELLED","isActive":false}`,
		"none":        `{"found":false}`,
		"notfound-ok": `{"found":false,"stage":"ACHIEVED"}`,
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		if r.URL.Path != "/sla-status/clock-state" || r.URL.Query().Get("target") != "RESPONSE" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		id := r.URL.Query().Get("workItemId")
		switch {
		case id == "broken":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"db down for someone@example.com"}`))
		case id == "garbled":
			_, _ = w.Write([]byte(`not json`))
		case bodies[id] != "":
			_, _ = w.Write([]byte(bodies[id]))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()
	c := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})
	ctx := context.Background()

	for id, want := range map[string]bool{
		"achieved": true, "late": true, "completed": true, "lower": true,
		"running": false, "paused": false, "breached": false, "cancelled": false,
		"none": false, "notfound-ok": false,
	} {
		got, err := c.CaseResponseMet(ctx, id)
		if err != nil || got != want {
			t.Errorf("CaseResponseMet(%s) = %v, %v; want %v", id, got, err, want)
		}
	}

	_, err := c.CaseResponseMet(ctx, "broken")
	var ae *apierror.Error
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusInternalServerError || ae.Body != "" {
		t.Fatalf("err = %#v, want a 500 with no body", err)
	}
	if _, err := c.CaseResponseMet(ctx, "garbled"); err == nil {
		t.Fatal("an unreadable answer was read as an answer")
	}
	if _, err := c.CaseResponseMet(ctx, "missing"); err == nil {
		t.Fatal("a 404 was read as an answer")
	}
	if _, err := c.CaseResponseMet(ctx, " "); err == nil {
		t.Fatal("an empty case id was read")
	}

	paths = nil
	_, _ = c.CaseResponseMet(ctx, "a&b=c")
	if len(paths) != 1 || paths[0] != "/sla-status/clock-state?workItemId=a%26b%3Dc&target=RESPONSE" {
		t.Fatalf("request = %v; want the id escaped and target=RESPONSE", paths)
	}
}

// NewEngine wires the entity client as the response reader, so a deployment
// needs no new setting; with no client there is no reader.
func TestNewEngine_WiresTheResponseReader(t *testing.T) {
	c := NewEntityClient(EntityConfig{BaseURL: "http://127.0.0.1:1"})
	if e := NewEngine(nil, nil, nil, nil, PortalLinks{}, nil, c, "", EngineConfig{Kind: LadderCRE}); e.responses == nil {
		t.Fatal("the entity client is not the response reader")
	}
	if e := NewEngine(nil, nil, nil, nil, PortalLinks{}, nil, nil, "", EngineConfig{Kind: LadderCRE}); e.responses != nil {
		t.Fatal("a nil entity client became a non-nil reader")
	}
}
