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
	"encoding/json"
	"fmt"
	"html"
	"os"
	"strings"
	"testing"
	"time"
)

// demoLateAlerts are D1's second batch: two more alert types of the same deployment and cause, fired while its window
// is still open, so the demo shows alerts joining an open window and the analysis covering all of them. Synthetic.
var demoLateAlerts = []struct{ name, severity, summary string }{
	{"DatabaseSlowQueries", "major", "orders database queries above 2 seconds while waiting for a connection"},
	{"OrderQueueBacklogHigh", "minor", "order processing queue backlog above 1000 messages"},
}

// demoLateAfter is how long after the window opened D1 fires its second batch: well inside a 2m window, so the batch
// joins it, and late enough to show the window already holding the first.
const demoLateAfter = 40 * time.Second

// prometheusFiring is an Alertmanager webhook body firing alerts for one service and environment.
func prometheusFiring(t *testing.T, service, env string, specs []struct{ name, severity, summary string }) []byte {
	t.Helper()
	var alerts []map[string]any
	now := time.Now().UTC().Format(time.RFC3339)
	for _, a := range specs {
		say("%-32s %-8s %s", a.name, a.severity, a.summary)
		alerts = append(alerts, map[string]any{
			"status": "firing",
			"labels": map[string]string{"alertname": a.name, "severity": a.severity, "service": service,
				"environment": env, "category": "service_interruption"},
			"annotations": map[string]string{"summary": a.summary},
			"startsAt":    now, "endsAt": "0001-01-01T00:00:00Z",
		})
	}
	body, err := json.Marshal(map[string]any{"receiver": "smart-demo", "status": "firing", "version": "4", "alerts": alerts})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// noteText is a work note as plain text for the terminal: line breaks for <br>, no other markup.
func noteText(note string) string {
	return html.UnescapeString(strings.ReplaceAll(note, "<br>", "\n"))
}

// smartDemo is D1, the narrated demo of the smart incident creator: S16's three alerts of one deployment, then two more
// of it while its window is still open, followed step by step from the monitoring source to the smart incident, its
// analysis note and the notes on each alert's own incident. The smart incident is left open so it can be shown in the
// portal and in Google Chat. Each step is read from the database as it happens, never assumed. Locally (`alert-e2e.sh demo`)
// it runs against the local stack; on the dev target (`alert-e2e.sh demo-dev`) it sends through dev's alert API and
// reads dev's database, and the window's length and timing are dev's own.
func (h *alertE2E) smartDemo(t *testing.T) {
	ctx := context.Background()
	d := newDemoSettings(h.dev, h.run, os.Getenv)
	service, env := d.service, d.env
	n := 0
	step := func(format string, args ...any) {
		n++
		fmt.Printf("\n[%s] STEP %d  %s\n", time.Now().Format("15:04:05"), n, fmt.Sprintf(format, args...))
	}

	step("A monitoring source (Prometheus) fires %d alerts for service %s, environment %s", len(smartScenarioAlerts), service, env)
	body := prometheusFiring(t, service, env, smartScenarioAlerts)

	if h.dev {
		step("Dev's alert API (APIM) takes the request and its gateway puts it on a queue")
	} else {
		step("The Alert Edge takes the request and a gateway puts it on a queue")
	}
	s := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", service, body)
	say("%s", edgeHop(s))
	say("delivery id %s", s.deliveryID)

	step("CSM's alert consumer reads the message from the queue and stores the alerts")
	stored := h.waitStored(t, time.Minute, s)[s.deliveryID]
	for _, r := range stored {
		say("stored %s (tier %s, gateway received %s)", r.ID, r.Tier, r.ReceivedOn.Local().Format("15:04:05"))
	}

	step("The alert processor decides each alert: a new incident per alert type (the default flow, unchanged)")
	own := map[string]string{}
	for _, r := range h.waitLinked(t, time.Minute, s)[s.deliveryID] {
		own[r.ID] = str(r.IncidentID)
		say("%s -> incident %s", r.ID, h.number(t, str(r.IncidentID)))
	}

	step("The smart incident creator puts the alerts of service %s / %s into one window", service, env)
	var windowID string
	var opened, closes time.Time
	eventually(t, time.Minute, "window opened", func() (bool, string) {
		err := h.db.QueryRow(ctx, `SELECT id::text, opened_on, closes_on FROM smart_incident_window WHERE lower(service) = lower($1)
			ORDER BY opened_on LIMIT 1`, service).Scan(&windowID, &opened, &closes)
		return err == nil, "no window yet (the creator windows new alerts every poll)"
	})
	var types []string
	windowed := func(want int) {
		eventually(t, time.Minute, "alert types windowed", func() (bool, string) {
			types = types[:0]
			rs, err := h.db.Query(ctx, `SELECT a.number, a.metric_name, a.severity FROM smart_incident_window_alert wa
				JOIN alert a ON a.id = wa.alert_id WHERE wa.window_id = $1::uuid ORDER BY a.number`, windowID)
			if err != nil {
				return false, err.Error()
			}
			defer rs.Close()
			for rs.Next() {
				var num, metric, sev string
				if err := rs.Scan(&num, &metric, &sev); err != nil {
					return false, err.Error()
				}
				types = append(types, fmt.Sprintf("%s  %s (%s)", num, metric, sev))
			}
			return len(types) == want, fmt.Sprintf("%d of %d alerts windowed", len(types), want)
		})
	}
	windowed(len(stored))
	say("window %s, %s long, closes at %s", windowID, closes.Sub(opened).Round(time.Second), closes.Local().Format("15:04:05"))
	say("alert types found in the window: %d", len(types))
	for _, ty := range types {
		say("  %s", ty)
	}

	// An alert joins the window that covers the time its gateway received it, so the second batch only has to reach the
	// gateway before the window closes; the margin covers the hop to it.
	length := closes.Sub(opened)
	lateAt := opened.Add(min(demoLateAfter, length/3))
	if wait := time.Until(lateAt); wait > 0 {
		say("the window is open; the next alerts fire at %s", lateAt.Local().Format("15:04:05"))
		time.Sleep(wait)
	}
	if left, margin := time.Until(closes), min(10*time.Second, length/4); left < margin {
		t.Fatalf("only %s left in window %s: too little for the second batch to join it", left.Round(time.Second), windowID)
	}
	step("While the window is open (%s left), the source fires %d more alerts of the same deployment", time.Until(closes).Round(time.Second), len(demoLateAlerts))
	late := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", service, prometheusFiring(t, service, env, demoLateAlerts))
	say("%s", edgeHop(late))
	lateStored := h.waitStored(t, time.Minute, late)[late.deliveryID]
	for _, r := range h.waitLinked(t, time.Minute, late)[late.deliveryID] {
		own[r.ID] = str(r.IncidentID)
		say("stored %s -> its own incident %s (the default flow)", r.ID, h.number(t, str(r.IncidentID)))
	}
	windowed(len(stored) + len(lateStored))
	say("they join the same window %s: it now holds %d alert types", windowID, len(types))
	for _, ty := range types {
		say("  %s", ty)
	}

	step("The window closes; more alerts of this deployment would join it until then")
	for left := time.Until(closes); left > 0; left = time.Until(closes) {
		say("closing in %s", left.Round(time.Second))
		time.Sleep(min(left, 10*time.Second))
	}
	say("closed at %s; the creator claims it %s later", closes.Local().Format("15:04:05"), "30s")

	step("The creator sends the %d alert types (cleaned fields only, no raw payloads) to csm-ai-integration-service, which asks Claude to group them by root cause", len(types))
	var outcome, analysis, lastError string
	var attempts, said int
	lastSaid := time.Now()
	say("waiting for the creator to claim the window (30s after it closed)")
	eventually(t, 30*time.Second+2*time.Minute, "window analysed", func() (bool, string) {
		err := h.db.QueryRow(ctx, `SELECT COALESCE(outcome, ''), COALESCE(analysis_status, ''), attempts, COALESCE(last_error, '')
			FROM smart_incident_window WHERE id = $1::uuid`, windowID).Scan(&outcome, &analysis, &attempts, &lastError)
		if err != nil {
			return false, err.Error()
		}
		switch {
		case attempts > said:
			said = attempts
			lastSaid = time.Now()
			say("claimed (attempt %d): analysis request sent to csm-ai-integration-service -> Claude", attempts)
		case outcome == "" && time.Since(lastSaid) >= 10*time.Second:
			lastSaid = time.Now()
			if attempts == 0 {
				say("... not claimed yet")
			} else {
				say("... Claude is analysing the window")
			}
		}
		return outcome != "", fmt.Sprintf("attempt %d, waiting for the analysis", attempts)
	})
	say("analysis %s on attempt %d, outcome %s", analysis, attempts, outcome)
	if analysis != "OK" || outcome != "CREATED" {
		t.Fatalf("window %s: analysis %s, outcome %s (last error %q); see the AI service's log", windowID, analysis, outcome, lastError)
	}

	step("Claude's analysis: the alerts share one root cause")
	smart := h.smartIncidentsOf(t, windowID)
	if len(smart) == 0 {
		t.Fatal("outcome CREATED but no AI-generated smart incident recorded")
	}
	for _, si := range smart {
		var summary, reasoning string
		if err := h.db.QueryRow(ctx, `SELECT COALESCE(summary, ''), COALESCE(reasoning, '') FROM smart_incident WHERE id = $1::uuid`, si.id).
			Scan(&summary, &reasoning); err != nil {
			t.Fatal(err)
		}
		say("title:     %s", si.title)
		say("summary:   %s", summary)
		say("reasoning: %s", reasoning)
		for _, c := range h.smartRootCauses(t, si.id) {
			say("root cause %d (confidence %d): %s", c.rank, c.confidence, c.description)
		}
	}

	step("The creator raises the smart incident and links each alert's own incident to it")
	for _, si := range smart {
		if si.incidentID == "" {
			t.Fatalf("smart incident %q was recorded but not raised", si.title)
		}
		if h.dev {
			say("smart incident %s  (AI-generated; it places calls only if dev's ALERT_SMART_INCIDENT_BY_CALL is on)", h.number(t, si.incidentID))
		} else {
			say("smart incident %s  (AI-generated, no call placed: ALERT_SMART_INCIDENT_BY_CALL is off)", h.number(t, si.incidentID))
		}
		for _, m := range h.smartMembers(t, si.id) {
			if want := own[m.alertNumber]; m.incidentID != want {
				t.Errorf("member %s links incident %s, want its own incident %s", m.alertNumber, h.number(t, m.incidentID), h.number(t, want))
			}
			say("  %s -> its incident %s", m.alertNumber, h.number(t, m.incidentID))
		}
	}

	step("The creator writes the analysis as an internal note on the smart incident, and on each alert's own incident a note naming it (Activities tab)")
	for _, si := range smart {
		number := h.number(t, si.incidentID)
		var analysisNote string
		eventually(t, 30*time.Second, "analysis note", func() (bool, string) {
			for _, n := range h.workNotes(t, si.incidentID) {
				if strings.HasPrefix(n, "Smart incident analysis") {
					analysisNote = n
				}
			}
			return analysisNote != "", "no analysis note yet on " + number
		})
		say("%s: %s", number, strings.SplitN(noteText(analysisNote), "\n", 2)[0])
		noted := map[string]bool{}
		for _, m := range h.smartMembers(t, si.id) {
			if noted[m.incidentID] {
				continue
			}
			noted[m.incidentID] = true
			var memberNote string
			for _, n := range h.workNotes(t, m.incidentID) {
				if strings.Contains(n, "into smart incident "+number) {
					memberNote = n
				}
			}
			if memberNote == "" {
				t.Errorf("incident %s has no note naming smart incident %s", h.number(t, m.incidentID), number)
				continue
			}
			say("%s: %s", h.number(t, m.incidentID), strings.SplitN(noteText(memberNote), "\n", 2)[0])
		}
	}

	if h.dev {
		step("incident.created goes out on the event hub; csm-notification-service posts the card to the assignment group's Google Chat room")
	} else {
		step("incident.created goes out on the event hub; csm-notification-service posts the card to Google Chat (see the [chat] lines)")
	}
	step("Open it in the CSM portal")
	for _, si := range smart {
		say("smart incident %s: %s", h.number(t, si.incidentID), d.incidentLink(si.incidentID))
	}
	if h.dev && d.portal == "" {
		say("(set ALERT_E2E_PORTAL_URL to the dev portal's address to print the whole link)")
	}
	if f := os.Getenv("ALERT_E2E_DEMO_RESULT_FILE"); f != "" {
		var lines []string
		for _, si := range smart {
			lines = append(lines, h.number(t, si.incidentID)+" "+si.incidentID)
		}
		if err := os.WriteFile(f, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// demoSettings are D1's service, environment and portal. On dev the service starts with "e2e-", as every alert the
// harness sends there does, and the portal link has no host unless ALERT_E2E_PORTAL_URL gives one: the repository is
// public, so no dev address is written into it.
type demoSettings struct{ service, env, portal string }

func newDemoSettings(dev bool, run string, getenv func(string) string) demoSettings {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	service, portal := "orders-api", "http://localhost:3001"
	if dev {
		service, portal = "e2e-orders-api", ""
	}
	return demoSettings{
		service: get("ALERT_E2E_DEMO_SERVICE", service) + "-" + run,
		env:     get("ALERT_E2E_DEMO_ENVIRONMENT", "production"),
		portal:  strings.TrimRight(get("ALERT_E2E_PORTAL_URL", portal), "/"),
	}
}

// incidentLink is the incident's page in the CSM portal.
func (d demoSettings) incidentLink(id string) string {
	return d.portal + "/operations/incidents/" + id
}

// harnessNeedsQueues says whether the harness must be given queues to send to. Only D1 on the dev target sends nothing
// straight to a queue, so with dev's alert API (ALERT_E2E_EDGE_URL) it needs none.
func harnessNeedsQueues(dev bool, mode, edgeURL string) bool {
	return !(dev && mode == "demo" && edgeURL != "")
}
