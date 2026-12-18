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

package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These run in every go test: they pin what D1 does differently on the dev target without reaching dev.

func TestDemoSettings(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		name                 string
		dev                  bool
		vars                 map[string]string
		service, environment string
		link                 string
	}{
		{"local defaults", false, nil, "orders-api-r1", "production", "http://localhost:3001/operations/incidents/i1"},
		{"dev marks the service as a test and links no host it does not know", true, nil,
			"e2e-orders-api-r1", "production", "/operations/incidents/i1"},
		{"dev with the portal given", true, map[string]string{"ALERT_E2E_PORTAL_URL": " https://portal.example/ "},
			"e2e-orders-api-r1", "production", "https://portal.example/operations/incidents/i1"},
		{"overrides", true, map[string]string{"ALERT_E2E_DEMO_SERVICE": "payments", "ALERT_E2E_DEMO_ENVIRONMENT": "staging"},
			"payments-r1", "staging", "/operations/incidents/i1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDemoSettings(c.dev, "r1", env(c.vars))
			if d.service != c.service || d.env != c.environment {
				t.Errorf("service %q env %q, want %q %q", d.service, d.env, c.service, c.environment)
			}
			if got := d.incidentLink("i1"); got != c.link {
				t.Errorf("link %q, want %q", got, c.link)
			}
		})
	}
}

func TestHarnessNeedsQueues(t *testing.T) {
	cases := []struct {
		dev        bool
		mode, edge string
		want       bool
	}{
		{false, "demo", "", true},                   // local always sends through both clouds
		{true, "v2", "https://edge/{source}", true}, // dev S-scenarios may send straight to a queue
		{true, "demo", "https://edge/{source}", false},
		{true, "demo", "", true}, // no edge: the demo can only send to a queue
	}
	for _, c := range cases {
		if got := harnessNeedsQueues(c.dev, c.mode, c.edge); got != c.want {
			t.Errorf("dev=%v mode=%s edge=%q: %v, want %v", c.dev, c.mode, c.edge, got, c.want)
		}
	}
}

// TestPostEdgeDevAlertAPI: dev's alert API takes basic auth and an APIM key header; the basic auth rides in the edge
// URL's user info, the key in ALERT_E2E_EDGE_HEADER, and neither is ever shown.
func TestPostEdgeDevAlertAPI(t *testing.T) {
	var path, user, pass, key, ctype, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, key, ctype = r.URL.Path, r.Header.Get("Ocp-Apim-Subscription-Key"), r.Header.Get("Content-Type")
		user, pass, _ = r.BasicAuth()
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	edgeURL := strings.Replace(srv.URL, "http://", "http://test:secret@", 1) + "/alerts/{source}"
	h := &alertE2E{edgeURL: edgeURL, edgeHeader: "Ocp-Apim-Subscription-Key: k-123", edgeClient: srv.Client()}

	a, err := h.postEdge(context.Background(), e2eCloudSQS, e2eTierPriority, "prometheus", []byte(`{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if a.status != http.StatusAccepted || path != "/alerts/prometheus" || user != "test" || pass != "secret" ||
		key != "k-123" || ctype != "application/json" || body != `{"x":1}` {
		t.Errorf("got status %d path %q auth %q/%q key %q type %q body %q", a.status, path, user, pass, key, ctype, body)
	}
	if l := edgeLabel(edgeURL); strings.Contains(l, "secret") || strings.Contains(l, "test@") {
		t.Errorf("edge label %q shows the user info", l)
	}
}
