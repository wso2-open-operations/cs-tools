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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource"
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

// TestDemoSettingsNamed: a demo of several services names each one after the run, marked as a test on dev.
func TestDemoSettingsNamed(t *testing.T) {
	none := func(string) string { return "" }
	if got := newDemoSettings(false, "r1", none).named("payments-api"); got != "payments-api-r1" {
		t.Errorf("local: %q", got)
	}
	if got := newDemoSettings(true, "r1", none).named("payments-api"); got != "e2e-payments-api-r1" {
		t.Errorf("dev: %q", got)
	}
}

// TestDemoFailuresAreStoredAsMeant sends each failure of D6 and D7 through the Prometheus transform: enough alert types
// to be grouped, no type twice, under the service given, a security failure as a security alert.
func TestDemoFailuresAreStoredAsMeant(t *testing.T) {
	reg, err := alertsource.New()
	if err != nil {
		t.Fatal(err)
	}
	transform, ok := reg.Lookup("prometheus")
	if !ok {
		t.Fatal("no prometheus transform")
	}
	services, security := map[string]bool{}, 0
	for _, f := range append(append([]demoFailure{}, demoServiceFailures...), demoTwoCauses...) {
		if len(f.alerts) < 2 {
			t.Errorf("%s: %d alert type(s), a smart incident needs two", f.cause, len(f.alerts))
		}
		alerts, err := transform(prometheusRequest(t, f.firing("svc-r1", "production"), false))
		if err != nil {
			t.Fatalf("%s: %v", f.cause, err)
		}
		if len(alerts) != len(f.alerts) {
			t.Fatalf("%s: %d alerts from %d", f.cause, len(alerts), len(f.alerts))
		}
		seen := map[string]bool{}
		for i, a := range alerts {
			if a.Service != "svc-r1" || a.Environment != "production" || a.MetricName != f.alerts[i].name || seen[a.MetricName] {
				t.Errorf("%s: alert %d stored as service %q environment %q metric %q", f.cause, i+1, a.Service, a.Environment, a.MetricName)
			}
			seen[a.MetricName] = true
			if a.Category != f.category {
				t.Errorf("%s: %s has category %q, want %q", f.cause, a.MetricName, a.Category, f.category)
			}
		}
	}
	for _, f := range demoServiceFailures {
		if f.service == "" || services[f.service] {
			t.Errorf("D6 service %q is empty or used twice: its failures would share a window", f.service)
		}
		services[f.service] = true
		if f.category == "security" {
			security++
		}
	}
	if len(demoServiceFailures) != 3 || security != 1 {
		t.Errorf("D6 has %d failures, %d of them security; want 3 and 1", len(demoServiceFailures), security)
	}
}

// TestSplitByCause: D7 passes only when the model made one group per cause and left the unrelated alert out.
func TestSplitByCause(t *testing.T) {
	db := []string{demoTwoCauses[0].alerts[0].name, demoTwoCauses[0].alerts[1].name}
	tls := []string{demoTwoCauses[1].alerts[0].name, demoTwoCauses[1].alerts[1].name}
	for _, tc := range []struct {
		name   string
		groups [][]string
		want   string
	}{
		{"one group per cause", [][]string{db, tls}, ""},
		{"in either order", [][]string{tls, db}, ""},
		{"one group for everything", [][]string{append(append([]string{}, db...), tls...)}, "1 smart incident"},
		{"no group", nil, "0 smart incident"},
		{"a group mixes the causes", [][]string{{db[0], tls[0]}, {db[1], tls[1]}}, "mixes"},
		{"the unrelated alert is grouped", [][]string{append([]string{demoUnrelated.name}, db...), tls}, demoUnrelated.name},
		{"one cause split in two", [][]string{db, db}, "share"},
		{"the alerts the model left out became a third", [][]string{db, tls, {demoTwoCauses[0].alerts[2].name, demoUnrelated.name}}, "3 smart incident"},
	} {
		err := splitByCause(tc.groups)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one saying %q", tc.name, err, tc.want)
		}
	}
}

// TestModelAnswered: D7 goes on when the model answered, whether or not it grouped anything; every other close is a failure.
func TestModelAnswered(t *testing.T) {
	for _, tc := range []struct {
		analysis, outcome string
		want              bool
	}{
		{"OK", "CREATED", true},
		{"OK", "NO_GROUP", true},
		{"FALLBACK", "NO_GROUP", false},
		{"OK", "FAILED", false},
		{"SKIPPED", "AUTO_RESOLVED", false},
		{"", "", false},
	} {
		if got := modelAnswered(demoOutcome{analysis: tc.analysis, outcome: tc.outcome}); got != tc.want {
			t.Errorf("analysis %q, outcome %q: %v, want %v", tc.analysis, tc.outcome, got, tc.want)
		}
	}
}

// TestAIGeneratedOnly: the leftover group is a smart incident too, but not one of the model's.
func TestAIGeneratedOnly(t *testing.T) {
	got := aiGeneratedOnly([]smartIncidentRow{{id: "a", ai: true}, {id: "leftover"}, {id: "b", ai: true}})
	if len(got) != 2 || got[0].id != "a" || got[1].id != "b" {
		t.Errorf("got %+v, want a and b", got)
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
