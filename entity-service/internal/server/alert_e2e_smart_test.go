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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// smartScenarioAlerts are S16's alert types: one service and environment, one cause (the database), as a deployment
// would raise them when its connection pool runs out. Synthetic: nothing here comes from a real system.
var smartScenarioAlerts = []struct{ name, severity, summary string }{
	{"DatabaseConnectionPoolExhausted", "critical", "database connection pool exhausted: 100 of 100 connections in use"},
	{"ApiHttp5xxRateHigh", "major", "HTTP 5xx rate above 20 percent on the orders API"},
	{"ApiLatencyP99High", "major", "orders API p99 latency above 5 seconds"},
}

// smartIncident is S16: the smart incident flow end to end, with the real model behind csm-ai-integration-service.
//
// Three alert types of one service share one cause. Each gets its own incident from the processor (the default flow,
// unchanged); the window closes, the model groups the alerts, and every group of two or more types becomes one smart
// incident linked to its alerts' incidents. Resolving the smart incident through the API resolves those incidents.
// The model's wording varies from run to run, so the checks are on the shape of what it decided, not its words.
func (h *alertE2E) smartIncident(t *testing.T) {
	ctx := context.Background()
	service := h.token("smart")
	now := time.Now().UTC().Format(time.RFC3339)
	var alerts []map[string]any
	for _, a := range smartScenarioAlerts {
		alerts = append(alerts, map[string]any{
			"status": "firing",
			"labels": map[string]string{"alertname": a.name, "severity": a.severity, "service": service,
				"environment": "e2e", "category": "service_interruption"},
			"annotations": map[string]string{"summary": a.summary},
			"startsAt":    now, "endsAt": "0001-01-01T00:00:00Z",
		})
	}
	body, err := json.Marshal(map[string]any{"receiver": "smart-e2e", "status": "firing", "version": "4", "alerts": alerts})
	if err != nil {
		t.Fatal(err)
	}
	s := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", service, body)
	say("one request with %d alert types of service %s, environment e2e (one cause: the database) -> %s", len(alerts), service, edgeHop(s))

	rows := h.waitLinked(t, time.Minute, s)[s.deliveryID]
	if len(rows) != len(alerts) {
		t.Fatalf("rows = %d, want %d", len(rows), len(alerts))
	}
	ownIncident := map[string]string{} // alert number -> its default incident
	for _, r := range rows {
		ownIncident[r.ID] = str(r.IncidentID)
		say("default flow: %s -> its own incident %s", r.ID, h.number(t, str(r.IncidentID)))
	}

	window := e2eDuration(t, "ALERT_E2E_SMART_WINDOW", 20*time.Second)
	// The window closes one window after its first alert and is claimed 30 s later; the model call takes up to 90 s.
	within := window + 30*time.Second + 2*time.Minute
	say("waiting for the window to close and the model to group it (up to %s)", within.Round(time.Second))
	var windowID, outcome, analysis, lastError string
	var attempts int
	eventually(t, within, "smart incident window closed", func() (bool, string) {
		err := h.db.QueryRow(ctx, `SELECT id::text, state, COALESCE(outcome, ''), COALESCE(analysis_status, ''), attempts, COALESCE(last_error, '')
			FROM smart_incident_window WHERE lower(service) = lower($1) ORDER BY opened_on LIMIT 1`, service).
			Scan(&windowID, new(string), &outcome, &analysis, &attempts, &lastError)
		if err != nil {
			return false, "no window yet: " + err.Error()
		}
		return outcome != "", fmt.Sprintf("window %s open (attempts %d, last error %q)", windowID, attempts, lastError)
	})
	say("window %s closed: outcome %s, analysis %s, attempt %d", windowID, outcome, analysis, attempts)
	if analysis != "OK" {
		t.Fatalf("analysis %s (last error %q): the model was not reached or its answer was not usable; see the AI service's log", analysis, lastError)
	}
	if outcome != "CREATED" {
		t.Fatalf("outcome %s: the model grouped no two of the alerts together, although they share one cause", outcome)
	}

	type smartRow struct{ id, incidentID, title string }
	var smart []smartRow
	rs, err := h.db.Query(ctx, `SELECT id::text, COALESCE(incident_id::text, ''), title FROM smart_incident
		WHERE window_id = $1::uuid AND ai_generated ORDER BY group_index`, windowID)
	if err != nil {
		t.Fatal(err)
	}
	for rs.Next() {
		var r smartRow
		if err := rs.Scan(&r.id, &r.incidentID, &r.title); err != nil {
			t.Fatal(err)
		}
		smart = append(smart, r)
	}
	rs.Close()
	if len(smart) == 0 {
		t.Fatal("outcome CREATED but no AI-generated smart incident recorded")
	}
	for _, si := range smart {
		if si.incidentID == "" {
			t.Fatalf("smart incident %q was recorded but not raised", si.title)
		}
		var tag string
		if err := h.db.QueryRow(ctx, `SELECT COALESCE(correlation_id, '') FROM incident WHERE id = $1::uuid`, si.incidentID).Scan(&tag); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(tag, "[smart:"+windowID+":") {
			t.Errorf("smart incident %s has correlation id %q, want [smart:%s:<group>]", h.number(t, si.incidentID), tag, windowID)
		}
		members := h.smartMembers(t, si.id)
		types := map[string]bool{}
		for _, m := range members {
			types[m.fingerprint] = true
			if want := ownIncident[m.alertNumber]; m.incidentID != want {
				t.Errorf("member %s links incident %s, want its own incident %s", m.alertNumber, h.number(t, m.incidentID), h.number(t, want))
			}
		}
		if len(types) < 2 {
			t.Errorf("smart incident %s has %d alert type(s), want two or more", h.number(t, si.incidentID), len(types))
		}
		say("smart incident %s %q: %d alerts of %d types, each linked to its own incident", h.number(t, si.incidentID), si.title, len(members), len(types))
		for _, c := range h.smartRootCauses(t, si.id) {
			say("  root cause %d (confidence %d): %s", c.rank, c.confidence, c.description)
		}
	}

	h.resolveSmartIncident(t, smart[0].incidentID)
	for _, m := range h.smartMembers(t, smart[0].id) {
		var state string
		eventually(t, 10*time.Second, "member incident resolved", func() (bool, string) {
			if err := h.db.QueryRow(ctx, `SELECT state::text FROM incident WHERE id = $1::uuid`, m.incidentID).Scan(&state); err != nil {
				return false, err.Error()
			}
			return state == "RESOLVED", "state " + state
		})
		say("resolve cascade: %s's incident %s is RESOLVED with its smart incident", m.alertNumber, h.number(t, m.incidentID))
	}
}

type smartMemberRow struct{ alertNumber, fingerprint, incidentID string }

func (h *alertE2E) smartMembers(t *testing.T, smartIncidentID string) []smartMemberRow {
	t.Helper()
	rs, err := h.db.Query(context.Background(), `SELECT a.number, m.fingerprint, COALESCE(m.incident_id::text, '')
		FROM smart_incident_member m JOIN alert a ON a.id = m.alert_id WHERE m.smart_incident_id = $1::uuid ORDER BY a.number`, smartIncidentID)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []smartMemberRow
	for rs.Next() {
		var m smartMemberRow
		if err := rs.Scan(&m.alertNumber, &m.fingerprint, &m.incidentID); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

type smartCauseRow struct {
	rank, confidence int
	description      string
}

func (h *alertE2E) smartRootCauses(t *testing.T, smartIncidentID string) []smartCauseRow {
	t.Helper()
	rs, err := h.db.Query(context.Background(), `SELECT rank, confidence_score, description FROM smart_incident_root_cause
		WHERE smart_incident_id = $1::uuid ORDER BY rank`, smartIncidentID)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []smartCauseRow
	for rs.Next() {
		var c smartCauseRow
		if err := rs.Scan(&c.rank, &c.confidence, &c.description); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// resolveSmartIncident resolves an incident through PATCH /incidents/{id}, as the portal does: the cascade to its
// members runs in the incident service, so an UPDATE in SQL would not show it. It calls as an internal service, with
// a mock-oidc token for a client in the e2e entity-service's M2M_CLIENT_IDS.
func (h *alertE2E) resolveSmartIncident(t *testing.T, incidentID string) {
	t.Helper()
	entity, oidc := os.Getenv("ALERT_E2E_ENTITY_URL"), os.Getenv("ALERT_E2E_OIDC_URL")
	if entity == "" || oidc == "" {
		t.Fatal("ALERT_E2E_ENTITY_URL and ALERT_E2E_OIDC_URL are needed to resolve the smart incident (alert-e2e.sh smart sets them)")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {"csm-integration-service-dev-client"}, "client_secret": {"dev"}}
	resp, err := client.PostForm(oidc+"/oauth2/token", form)
	if err != nil {
		t.Fatalf("mock-oidc token: %v", err)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	err = json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if err != nil || tok.AccessToken == "" {
		t.Fatalf("mock-oidc token: %v (status %d)", err, resp.StatusCode)
	}
	patch, _ := json.Marshal(map[string]string{"state": "RESOLVED", "resolutionCode": "SOLVED_PERMANENTLY",
		"resolutionNotes": "Resolved by the alert e2e suite (S16) to check the resolve cascade."})
	req, err := http.NewRequest(http.MethodPatch, entity+"/incidents/"+incidentID, bytes.NewReader(patch))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-jwt-assertion", tok.AccessToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("resolve smart incident: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		t.Fatalf("resolve smart incident %s: status %d: %s", h.number(t, incidentID), resp.StatusCode, msg)
	}
	say("resolved smart incident %s through PATCH /incidents/{id}", h.number(t, incidentID))
}
