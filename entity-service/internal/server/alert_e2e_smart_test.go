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

// smartScenarioAlerts are S16's alert types (and S18's first batch): one service and environment, one cause (the database), as a deployment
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

// smartRecoverAlerts are S17's alert types: two of one service and environment that fire and recover inside one
// window. Synthetic.
var smartRecoverAlerts = []struct{ name, severity, summary string }{
	{"DiskUsageHigh", "major", "disk usage above 90 percent on the orders database host"},
	{"DiskIoWaitHigh", "major", "disk IO wait above 40 percent on the orders database host"},
}

// smartContinueAlerts are S18's second batch: two new alert types of S16's deployment, its cause still growing.
// Synthetic.
var smartContinueAlerts = []struct{ name, severity, summary string }{
	{"DatabaseQueryTimeoutsHigh", "critical", "orders database queries timing out: 30 percent above 10 seconds"},
	{"ApiReadinessProbeFailing", "major", "orders API readiness probe failing on 4 of 6 pods"},
}

// smartRecover is S17: a window whose alert types all recover before it closes raises nothing and calls no model.
//
// Two alert types of one service fire and get their own incidents (the default flow). Inside the same window both
// recover: each resolve reaches its own incident, and the window takes it in because it holds the type. When the window
// closes no type is still firing, so it is AUTO_RESOLVED: no analysis, no smart incident.
func (h *alertE2E) smartRecover(t *testing.T) {
	ctx := context.Background()
	service := h.token("smart-recover")
	window := e2eDuration(t, "ALERT_E2E_SMART_WINDOW", 20*time.Second)

	fire := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", service, smartPrometheusBody(t, service, smartRecoverAlerts, false))
	say("one request with %d firing alert types of service %s, environment e2e -> %s", len(smartRecoverAlerts), service, edgeHop(fire))
	fired := h.waitLinked(t, window, fire)[fire.deliveryID]
	if len(fired) != len(smartRecoverAlerts) {
		t.Fatalf("rows = %d, want %d", len(fired), len(smartRecoverAlerts))
	}
	opened := earliestReceived(fired)
	closes := opened.Add(window)
	own := map[string]bool{}
	for _, r := range fired {
		own[str(r.IncidentID)] = true
		say("default flow: %s -> its own incident %s", r.ID, h.number(t, str(r.IncidentID)))
	}
	// The resolves must reach the window before it closes, or they are not in it and the window has two firing types.
	if left := time.Until(closes); left < 3*time.Second {
		t.Fatalf("the firing alerts were decided with %s of the %s window left: raise ALERT_E2E_SMART_WINDOW", left.Round(time.Second), window)
	}

	resolve := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", service, smartPrometheusBody(t, service, smartRecoverAlerts, true))
	say("the same %d alert types resolve, inside the window -> %s", len(smartRecoverAlerts), edgeHop(resolve))
	resolved := h.waitLinked(t, 30*time.Second, resolve)[resolve.deliveryID]
	if len(resolved) != len(smartRecoverAlerts) {
		t.Fatalf("resolve rows = %d, want %d", len(resolved), len(smartRecoverAlerts))
	}
	for _, r := range resolved {
		if !r.ReceivedOn.Before(closes) {
			t.Fatalf("resolve %s received at %s, after the window closed at %s: raise ALERT_E2E_SMART_WINDOW", r.ID, r.ReceivedOn.Format(time.RFC3339), closes.Format(time.RFC3339))
		}
		if !own[str(r.IncidentID)] {
			t.Errorf("resolve %s reached incident %s, not one its firing alerts raised", r.ID, h.number(t, str(r.IncidentID)))
		}
		say("default flow: resolve %s -> attached to %s", r.ID, h.number(t, str(r.IncidentID)))
	}

	// No model call here: the window is claimed 30 s after it closes and decided at once.
	wins := h.waitSmartWindows(t, service, 1, window+time.Minute)
	if len(wins) != 1 {
		t.Fatalf("windows = %d, want 1: every alert was inside one window", len(wins))
	}
	w := wins[0]
	say("window %s closed: outcome %s, analysis %s", w.id, w.outcome, w.analysis)
	if w.outcome != "AUTO_RESOLVED" || w.analysis != "SKIPPED" {
		t.Errorf("window %s: outcome %s, analysis %s; want AUTO_RESOLVED, SKIPPED (no type was still firing)", w.id, w.outcome, w.analysis)
	}
	var members int
	if err := h.db.QueryRow(ctx, `SELECT count(*) FROM smart_incident_window_alert WHERE window_id = $1::uuid`, w.id).Scan(&members); err != nil {
		t.Fatal(err)
	}
	if want := 2 * len(smartRecoverAlerts); members != want {
		t.Errorf("window %s holds %d alerts, want %d (each type's fire and its resolve)", w.id, members, want)
	}
	if si := h.smartIncidentsOf(t, w.id); len(si) != 0 {
		t.Errorf("window %s recorded %d smart incident(s), want none", w.id, len(si))
	}
	say("no smart incident and no model call: every alert type recovered inside the window")
}

// smartContinue is S18: a problem that grows after its window closed. The deployment's next window is linked to the
// previous one, and its smart incident's note names the previous smart incident.
//
// S16's three alert types (one cause) open a window. After it closes, and within one window length of its close, two
// new alert types of the same deployment open a second window, linked to the first (previous_window_id). The model
// groups each window (two calls); the second's smart incident says "Continues the smart incident(s) of the previous
// window: <the first's number>", and its members are the second batch's alerts only.
func (h *alertE2E) smartContinue(t *testing.T) {
	service := h.token("smart-continue")
	window := e2eDuration(t, "ALERT_E2E_SMART_WINDOW", 20*time.Second)

	first := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", service, smartPrometheusBody(t, service, smartScenarioAlerts, false))
	say("first batch: %d alert types of service %s, environment e2e (one cause: the database) -> %s", len(smartScenarioAlerts), service, edgeHop(first))
	firstRows := h.waitLinked(t, time.Minute, first)[first.deliveryID]
	if len(firstRows) != len(smartScenarioAlerts) {
		t.Fatalf("first batch rows = %d, want %d", len(firstRows), len(smartScenarioAlerts))
	}
	opened := earliestReceived(firstRows)
	// A window opened up to one window length after the previous one closes is linked to it: send the second batch
	// halfway into that span (the first window closes at opened + window).
	if wait := time.Until(opened.Add(window + window/2)); wait > 0 {
		say("waiting %s for the first window to close", wait.Round(time.Second))
		time.Sleep(wait)
	}

	second := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", service, smartPrometheusBody(t, service, smartContinueAlerts, false))
	say("second batch: %d new alert types of the same deployment -> %s", len(smartContinueAlerts), edgeHop(second))
	secondRows := h.waitLinked(t, time.Minute, second)[second.deliveryID]
	if len(secondRows) != len(smartContinueAlerts) {
		t.Fatalf("second batch rows = %d, want %d", len(secondRows), len(smartContinueAlerts))
	}
	secondAlerts := map[string]bool{}
	for _, r := range secondRows {
		if r.ReceivedOn.Before(opened.Add(window)) || r.ReceivedOn.After(opened.Add(2*window)) {
			t.Fatalf("second batch alert %s received %s after the first; want between %s and %s: raise ALERT_E2E_SMART_WINDOW",
				r.ID, r.ReceivedOn.Sub(opened).Round(time.Second), window, 2*window)
		}
		secondAlerts[r.ID] = true
	}

	// Each window is claimed 30 s after it closes, and the windows are closed one at a time: two model calls of up to
	// 90 s each, in turn.
	wins := h.waitSmartWindows(t, service, 2, window+30*time.Second+4*time.Minute)
	if len(wins) != 2 {
		t.Fatalf("windows = %d, want 2: one per batch", len(wins))
	}
	w1, w2 := wins[0], wins[1]
	for i, w := range wins {
		say("window %d (%s) closed: outcome %s, analysis %s, attempt %d", i+1, w.id, w.outcome, w.analysis, w.attempts)
		if w.analysis != "OK" {
			t.Fatalf("window %d analysis %s (last error %q): the model was not reached or its answer was not usable; see the AI service's log", i+1, w.analysis, w.lastError)
		}
		if w.outcome != "CREATED" {
			t.Fatalf("window %d outcome %s: the model grouped no two of its alerts together, although they share one cause", i+1, w.outcome)
		}
	}
	if w1.previous != "" {
		t.Errorf("first window links window %s, want none: its service is new", w1.previous)
	}
	if w2.previous != w1.id {
		t.Fatalf("second window links %q, want the first window %s", w2.previous, w1.id)
	}
	say("second window %s is linked to the first, %s", w2.id, w1.id)

	firstSmart, secondSmart := h.smartIncidentsOf(t, w1.id), h.smartIncidentsOf(t, w2.id)
	if len(firstSmart) == 0 || len(secondSmart) == 0 {
		t.Fatalf("smart incidents: %d in the first window, %d in the second; want at least one each", len(firstSmart), len(secondSmart))
	}
	var previous []string
	for _, si := range firstSmart {
		if si.incidentID == "" {
			t.Fatalf("smart incident %q of the first window was recorded but not raised", si.title)
		}
		previous = append(previous, h.number(t, si.incidentID))
	}
	for _, si := range secondSmart {
		if si.incidentID == "" {
			t.Fatalf("smart incident %q of the second window was recorded but not raised", si.title)
		}
		for _, m := range h.smartMembers(t, si.id) {
			if !secondAlerts[m.alertNumber] {
				t.Errorf("smart incident %s has member %s, which is not a second batch alert", h.number(t, si.incidentID), m.alertNumber)
			}
		}
		var continues string
		for _, n := range h.workNotes(t, si.incidentID) {
			if strings.Contains(n, "Continues the smart incident(s) of the previous window:") {
				continues = n
			}
		}
		if continues == "" {
			t.Errorf("smart incident %s has no note continuing the previous window's smart incidents %v", h.number(t, si.incidentID), previous)
			continue
		}
		for _, p := range previous {
			if !strings.Contains(continues, p) {
				t.Errorf("smart incident %s's note does not name the previous smart incident %s", h.number(t, si.incidentID), p)
			}
		}
		say("smart incident %s %q continues %s", h.number(t, si.incidentID), si.title, strings.Join(previous, ", "))
	}
}

// smartDefaultService is S19: alerts that name no service get the source's fill-in service (Prometheus: "Managed
// Services"), which unrelated systems share, so they are never grouped.
//
// One request carries two alert types with no service label and one with a service, all in an environment of this run.
// Each gets its own incident (the default flow). The labelled alert opens a window of its own (SINGLE_ALERT, no model
// call), which shows the creator assigned this request; the two unlabelled types open none.
func (h *alertE2E) smartDefaultService(t *testing.T) {
	ctx := context.Background()
	env := h.token("smart-default")
	service := h.token("smart-labelled")
	now := time.Now().UTC().Format(time.RFC3339)
	alert := func(name, severity string, labels map[string]string) map[string]any {
		labels["alertname"], labels["severity"], labels["environment"], labels["category"] = name, severity, env, "service_interruption"
		return map[string]any{"status": "firing", "labels": labels, "annotations": map[string]string{"summary": name},
			"startsAt": now, "endsAt": "0001-01-01T00:00:00Z"}
	}
	body, err := json.Marshal(map[string]any{"receiver": "smart-e2e", "status": "firing", "version": "4", "alerts": []map[string]any{
		alert("DiskUsageHigh", "major", map[string]string{}),
		alert("MemoryUsageHigh", "major", map[string]string{}),
		alert("ApiLatencyP99High", "major", map[string]string{"service": service}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	s := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", env, body)
	say("one request in environment %s: 2 alert types with no service, 1 of service %s -> %s", env, service, edgeHop(s))
	rows := h.waitLinked(t, time.Minute, s)[s.deliveryID]
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	for _, r := range rows {
		say("default flow: %s -> its own incident %s", r.ID, h.number(t, str(r.IncidentID)))
	}
	var filled string
	if err := h.db.QueryRow(ctx, `SELECT COALESCE(service, '') FROM alert WHERE delivery_id = $1 AND COALESCE(service, '') <> $2 LIMIT 1`,
		s.deliveryID, service).Scan(&filled); err != nil {
		t.Fatal(err)
	}
	say("the unlabelled alerts were stored with the source's fill-in service %q", filled)

	window := e2eDuration(t, "ALERT_E2E_SMART_WINDOW", 20*time.Second)
	wins := h.waitSmartWindows(t, service, 1, window+time.Minute)
	if len(wins) != 1 || wins[0].outcome != "SINGLE_ALERT" {
		t.Fatalf("labelled alert's windows %+v, want one SINGLE_ALERT window", wins)
	}
	say("labelled alert: window %s closed %s, analysis %s (no model call)", wins[0].id, wins[0].outcome, wins[0].analysis)
	var unlabelled int
	if err := h.db.QueryRow(ctx, `SELECT count(*) FROM smart_incident_window WHERE lower(environment) = lower($1) AND lower(service) <> lower($2)`,
		env, service).Scan(&unlabelled); err != nil {
		t.Fatal(err)
	}
	if unlabelled != 0 {
		t.Fatalf("%d window(s) opened for the unlabelled alerts, want none: %q is the Default service", unlabelled, filled)
	}
	say("no window for the %q alerts: the Default service is never grouped", filled)
}

// smartPrometheusBody is one Prometheus request with the given alert types of service in environment e2e, all firing
// or all resolved.
func smartPrometheusBody(t *testing.T, service string, types []struct{ name, severity, summary string }, resolved bool) []byte {
	t.Helper()
	status, ends := "firing", "0001-01-01T00:00:00Z"
	now := time.Now().UTC().Format(time.RFC3339)
	if resolved {
		status, ends = "resolved", now
	}
	var alerts []map[string]any
	for _, a := range types {
		alerts = append(alerts, map[string]any{
			"status": status,
			"labels": map[string]string{"alertname": a.name, "severity": a.severity, "service": service,
				"environment": "e2e", "category": "service_interruption"},
			"annotations": map[string]string{"summary": a.summary},
			"startsAt":    now, "endsAt": ends,
		})
	}
	body, err := json.Marshal(map[string]any{"receiver": "smart-e2e", "status": status, "version": "4", "alerts": alerts})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// earliestReceived is when the gateway accepted the first of rows: a window opens at its first alert's time.
func earliestReceived(rows []e2eRow) time.Time {
	var first time.Time
	for _, r := range rows {
		if first.IsZero() || r.ReceivedOn.Before(first) {
			first = r.ReceivedOn
		}
	}
	return first
}

type smartWindowRow struct {
	id, outcome, analysis, previous, lastError string
	attempts                                   int
}

// waitSmartWindows waits until service has at least n windows, every one of them closed, and returns them oldest first.
func (h *alertE2E) waitSmartWindows(t *testing.T, service string, n int, within time.Duration) []smartWindowRow {
	t.Helper()
	var wins []smartWindowRow
	eventually(t, within, fmt.Sprintf("%d smart incident window(s) closed", n), func() (bool, string) {
		rs, err := h.db.Query(context.Background(), `SELECT id::text, COALESCE(outcome, ''), COALESCE(analysis_status, ''),
			COALESCE(previous_window_id::text, ''), COALESCE(last_error, ''), attempts
			FROM smart_incident_window WHERE lower(service) = lower($1) ORDER BY opened_on, id`, service)
		if err != nil {
			return false, err.Error()
		}
		defer rs.Close()
		wins = wins[:0]
		open := 0
		for rs.Next() {
			var w smartWindowRow
			if err := rs.Scan(&w.id, &w.outcome, &w.analysis, &w.previous, &w.lastError, &w.attempts); err != nil {
				return false, err.Error()
			}
			if w.outcome == "" {
				open++
			}
			wins = append(wins, w)
		}
		if err := rs.Err(); err != nil {
			return false, err.Error()
		}
		return len(wins) >= n && open == 0, fmt.Sprintf("%d window(s), %d still open", len(wins), open)
	})
	return wins
}

type smartIncidentRow struct {
	id, incidentID, title string
	ai                    bool // the model's group, not one of the alerts it left out
}

// aiGeneratedOnly keeps the model's own groups.
func aiGeneratedOnly(all []smartIncidentRow) []smartIncidentRow {
	var out []smartIncidentRow
	for _, si := range all {
		if si.ai {
			out = append(out, si)
		}
	}
	return out
}

// smartIncidentsOf returns a window's AI-generated smart incidents in group order.
func (h *alertE2E) smartIncidentsOf(t *testing.T, windowID string) []smartIncidentRow {
	t.Helper()
	return aiGeneratedOnly(h.allSmartIncidentsOf(t, windowID))
}

// allSmartIncidentsOf returns every smart incident of a window in group order, the one of the alerts the model left out
// (leftover) too.
func (h *alertE2E) allSmartIncidentsOf(t *testing.T, windowID string) []smartIncidentRow {
	t.Helper()
	rs, err := h.db.Query(context.Background(), `SELECT id::text, COALESCE(incident_id::text, ''), title, ai_generated FROM smart_incident
		WHERE window_id = $1::uuid ORDER BY group_index`, windowID)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []smartIncidentRow
	for rs.Next() {
		var r smartIncidentRow
		if err := rs.Scan(&r.id, &r.incidentID, &r.title, &r.ai); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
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
