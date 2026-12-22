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
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// demoScenario is one narrated demo of the smart incident creator. alert-e2e.sh lists them, numbered in this order
// (its DEMOS, kept in step by TestDemoMenuMatchesTheHarness), and ALERT_E2E_DEMO picks one by number or key.
type demoScenario struct {
	id, key, title string
	// calls is how many billed model calls a run makes.
	calls int
	// localOnly marks a demo that needs the local stack (it stops a service), refused on the dev target.
	localOnly bool
	run       func(*alertE2E, *testing.T)
}

var demoScenarios = []demoScenario{
	{"D1", "group", "Group related alerts: one window, late alerts join it, AI analysis, smart incident and its notes", 1, false, (*alertE2E).smartDemo},
	{"D2", "recover", "Every alert type recovers inside its window: no smart incident, no model call", 0, false, (*alertE2E).demoRecover},
	{"D3", "continue", "The problem grows after its window closed: the next window continues the smart incident", 2, false, (*alertE2E).demoContinue},
	{"D4", "default-service", "Alerts with no service of their own (the Default service) are never grouped", 0, false, (*alertE2E).demoDefaultService},
	{"D5", "fallback", "The AI service is down: every alert still gets its incident and the window falls back", 0, true, (*alertE2E).demoFallback},
	{"D6", "services", "Three services fail for different reasons: each gets its own smart incident", 3, false, (*alertE2E).demoServices},
	{"D7", "two-causes", "Two unrelated failures of one service at once: the AI separates them into two smart incidents", 1, false, (*alertE2E).demoTwoCausesAtOnce},
}

// pickDemo is the demo a choice names, by its number in the list or its key (case and spaces ignored); empty is the
// first. A local-only demo is refused on the dev target.
func pickDemo(choice string, dev bool) (demoScenario, error) {
	c := strings.ToLower(strings.TrimSpace(choice))
	if c == "" {
		c = demoScenarios[0].key
	}
	keys := make([]string, 0, len(demoScenarios))
	for i, d := range demoScenarios {
		keys = append(keys, d.key)
		if c != d.key && c != strconv.Itoa(i+1) {
			continue
		}
		if dev && d.localOnly {
			return demoScenario{}, fmt.Errorf("demo %d (%s) is local only: it stops a service of the local stack", i+1, d.key)
		}
		return d, nil
	}
	return demoScenario{}, fmt.Errorf("no demo %q: want 1-%d or one of %s", choice, len(demoScenarios), strings.Join(keys, ", "))
}

// demoLateAlerts are D1's second batch: two more alert types of the same deployment and cause, fired while its window
// is still open, so the demo shows alerts joining an open window and the analysis covering all of them. Synthetic.
var demoLateAlerts = []struct{ name, severity, summary string }{
	{"DatabaseSlowQueries", "major", "orders database queries above 2 seconds while waiting for a connection"},
	{"OrderQueueBacklogHigh", "minor", "order processing queue backlog above 1000 messages"},
}

// demoLateAfter is how long after the window opened D1 fires its second batch (and D2 its recovery): well inside a 2m
// window, so the batch joins it, and late enough to show the window already holding the first.
const demoLateAfter = 40 * time.Second

// prometheusFiring is an Alertmanager webhook body firing alerts for one service and environment.
func prometheusFiring(t *testing.T, service, env string, specs []struct{ name, severity, summary string }) []byte {
	t.Helper()
	return prometheusBody(t, service, env, specs, false)
}

// prometheusBody is an Alertmanager webhook body for one service and environment, every alert firing or every alert
// resolved. It says each alert as it builds it.
func prometheusBody(t *testing.T, service, env string, specs []struct{ name, severity, summary string }, resolved bool) []byte {
	t.Helper()
	var alerts []map[string]any
	for _, a := range specs {
		alerts = append(alerts, prometheusAlert(a.name, a.severity, a.summary, service, env, resolved))
	}
	return prometheusRequest(t, alerts, resolved)
}

// prometheusAlert is one Alertmanager alert; an empty service leaves the label out, as a source that knows none does.
func prometheusAlert(name, severity, summary, service, env string, resolved bool) map[string]any {
	status, ends, now := "firing", "0001-01-01T00:00:00Z", time.Now().UTC().Format(time.RFC3339)
	if resolved {
		status, ends = "resolved", now
	}
	labels := map[string]string{"alertname": name, "severity": severity, "environment": env, "category": "service_interruption"}
	if service != "" {
		labels["service"] = service
	}
	shown := service
	if shown == "" {
		shown = "(no service)"
	}
	say("%-32s %-8s %-9s %-24s %s", name, severity, status, shown, summary)
	return map[string]any{"status": status, "labels": labels, "annotations": map[string]string{"summary": summary},
		"startsAt": now, "endsAt": ends}
}

func prometheusRequest(t *testing.T, alerts []map[string]any, resolved bool) []byte {
	t.Helper()
	status := "firing"
	if resolved {
		status = "resolved"
	}
	body, err := json.Marshal(map[string]any{"receiver": "smart-demo", "status": status, "version": "4", "alerts": alerts})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// noteText is a work note as plain text for the terminal: line breaks for <br>, no other markup.
func noteText(note string) string {
	return html.UnescapeString(strings.ReplaceAll(note, "<br>", "\n"))
}

// urlPattern finds URLs in an error before it is printed: a failed call's error can name a host.
var urlPattern = regexp.MustCompile(`https?://[^\s"']+`)

func scrubURLs(s string) string { return urlPattern.ReplaceAllString(s, "<url>") }

// demoRun narrates one demo: numbered steps, each read from the database as it happens, never assumed.
type demoRun struct {
	h   *alertE2E
	t   *testing.T
	d   demoSettings
	n   int
	own map[string]string // alert number -> the incident the default flow gave it
}

func (h *alertE2E) newDemoRun(t *testing.T) *demoRun {
	return &demoRun{h: h, t: t, d: newDemoSettings(h.dev, h.run, os.Getenv), own: map[string]string{}}
}

func (r *demoRun) step(format string, args ...any) {
	r.n++
	fmt.Printf("\n[%s] STEP %d  %s\n", time.Now().Format("15:04:05"), r.n, fmt.Sprintf(format, args...))
}

// gateway is the step a request takes into CSM: dev's alert API, or the local Alert Edge.
func (r *demoRun) gateway() string {
	if r.h.dev {
		return "Dev's alert API (APIM) takes the request and its gateway puts it on a queue"
	}
	return "The Alert Edge takes the request and a gateway puts it on a queue"
}

// send puts one Prometheus request through the edge. token finds it on dev, where the edge gives no delivery id: the
// service of one of its alerts.
func (r *demoRun) send(token string, body []byte) e2eSent {
	s := r.h.send(r.t, e2eCloudSQS, e2eTierPriority, "prometheus", token, body)
	say("%s", edgeHop(s))
	return s
}

// decided waits until the request's alerts are stored and each linked to an incident, says each, and remembers which
// incident each alert got. how says what happened to them ("its own incident", "attached to").
func (r *demoRun) decided(s e2eSent, how string) []e2eRow {
	rows := r.h.waitLinked(r.t, time.Minute, s)[s.deliveryID]
	for _, row := range rows {
		r.own[row.ID] = str(row.IncidentID)
		say("stored %s -> %s %s", row.ID, how, r.h.number(r.t, str(row.IncidentID)))
	}
	return rows
}

// demoWindow is one smart incident window as the demos read it.
type demoWindow struct {
	id, previous   string
	opened, closes time.Time
}

func (w demoWindow) length() time.Duration { return w.closes.Sub(w.opened) }

// window waits for the nth window (1 is the first) of a service and environment and says it.
func (r *demoRun) window(service, env string, nth int) demoWindow {
	var w demoWindow
	eventually(r.t, time.Minute, fmt.Sprintf("window %d opened", nth), func() (bool, string) {
		err := r.h.db.QueryRow(context.Background(), `SELECT id::text, COALESCE(previous_window_id::text, ''), opened_on, closes_on
			FROM smart_incident_window WHERE lower(service) = lower($1) AND lower(environment) = lower($2)
			ORDER BY opened_on, id OFFSET $3 LIMIT 1`, service, env, nth-1).Scan(&w.id, &w.previous, &w.opened, &w.closes)
		return err == nil, "no window yet (the creator windows new alerts every poll)"
	})
	say("window %s, %s long, closes at %s", w.id, w.length().Round(time.Second), w.closes.Local().Format("15:04:05"))
	return w
}

// alertsIn waits until a window holds want alerts and says them.
func (r *demoRun) alertsIn(w demoWindow, want int) []string {
	var alerts []string
	eventually(r.t, time.Minute, "alerts windowed", func() (bool, string) {
		alerts = alerts[:0]
		rs, err := r.h.db.Query(context.Background(), `SELECT a.number, a.metric_name, a.severity FROM smart_incident_window_alert wa
			JOIN alert a ON a.id = wa.alert_id WHERE wa.window_id = $1::uuid ORDER BY a.number`, w.id)
		if err != nil {
			return false, err.Error()
		}
		defer rs.Close()
		for rs.Next() {
			var num, metric, sev string
			if err := rs.Scan(&num, &metric, &sev); err != nil {
				return false, err.Error()
			}
			alerts = append(alerts, fmt.Sprintf("%s  %s (%s)", num, metric, sev))
		}
		return len(alerts) == want, fmt.Sprintf("%d of %d alerts windowed", len(alerts), want)
	})
	for _, a := range alerts {
		say("  %s", a)
	}
	return alerts
}

// at waits until t, saying what happens then.
func (r *demoRun) at(t time.Time, what string) {
	if wait := time.Until(t); wait > 0 {
		say("%s at %s", what, t.Local().Format("15:04:05"))
		time.Sleep(wait)
	}
}

// openLeft fails unless the window is open long enough for one more request to reach it: an alert joins the window
// that covers the time its gateway received it, and the margin covers the hop to the gateway.
func (r *demoRun) openLeft(w demoWindow) time.Duration {
	left := time.Until(w.closes)
	if left < min(10*time.Second, w.length()/4) {
		r.t.Fatalf("only %s left in window %s: too little for the next alerts to join it", left.Round(time.Second), w.id)
	}
	return left
}

// closed counts down to the window's close.
func (r *demoRun) closed(w demoWindow) {
	for left := time.Until(w.closes); left > 0; left = time.Until(w.closes) {
		say("closing in %s", left.Round(time.Second))
		time.Sleep(min(left, 10*time.Second))
	}
	say("closed at %s; the creator claims it 30s later", w.closes.Local().Format("15:04:05"))
}

// demoOutcome is how the creator closed a window.
type demoOutcome struct {
	outcome, analysis, lastError string
	attempts                     int
}

// failedAttempt reports whether the window's latest attempt failed and has not been said yet; failedFor is the last
// attempt said to have failed. A claim clears the error of the attempt before it, so an error is always this one's.
func failedAttempt(o demoOutcome, failedFor int) bool {
	return o.outcome == "" && o.lastError != "" && o.attempts > failedFor
}

// outcome waits until the creator has closed the window, saying each attempt as it happens (claimed says what a claim
// does), each failed one with its error and when it is tried again (failedAttempt).
func (r *demoRun) outcome(w demoWindow, within time.Duration, claimed string) demoOutcome {
	var o demoOutcome
	var retryAt time.Time
	said, failedFor, lastSaid := 0, 0, time.Now()
	say("waiting for the creator to claim the window (30s after it closed)")
	eventually(r.t, within, "window closed by the creator", func() (bool, string) {
		err := r.h.db.QueryRow(context.Background(), `SELECT COALESCE(outcome, ''), COALESCE(analysis_status, ''), attempts,
			COALESCE(last_error, ''), COALESCE(claimed_until, 'epoch'::timestamptz) FROM smart_incident_window WHERE id = $1::uuid`, w.id).
			Scan(&o.outcome, &o.analysis, &o.attempts, &o.lastError, &retryAt)
		if err != nil {
			return false, err.Error()
		}
		switch {
		case o.attempts > said:
			said, lastSaid = o.attempts, time.Now()
			say("claimed (attempt %d): %s", o.attempts, claimed)
		case failedAttempt(o, failedFor):
			failedFor, lastSaid = o.attempts, time.Now()
			say("attempt %d failed: %s", o.attempts, scrubURLs(o.lastError))
			say("the creator tries again at %s", retryAt.Local().Format("15:04:05"))
		case o.outcome == "" && time.Since(lastSaid) >= 10*time.Second:
			lastSaid = time.Now()
			if o.attempts == 0 || failedFor == o.attempts {
				say("... waiting for the creator")
			} else {
				say("... the analysis is running")
			}
		}
		return o.outcome != "", fmt.Sprintf("attempt %d, not closed yet", o.attempts)
	})
	say("closed: outcome %s, analysis %s, after %d attempt(s)", o.outcome, o.analysis, o.attempts)
	return o
}

// analysed waits for an analysed window, fails unless the model grouped it, and says the analysis of each smart
// incident: title, summary, reasoning and ranked root causes.
func (r *demoRun) analysed(w demoWindow) []smartIncidentRow {
	o := r.outcome(w, 30*time.Second+2*time.Minute, "analysis request sent to csm-ai-integration-service -> Claude")
	if o.analysis != "OK" || o.outcome != "CREATED" {
		r.t.Fatalf("window %s: analysis %s, outcome %s (last error %q); see the AI service's log", w.id, o.analysis, o.outcome, scrubURLs(o.lastError))
	}
	smart := r.h.smartIncidentsOf(r.t, w.id)
	if len(smart) == 0 {
		r.t.Fatal("outcome CREATED but no AI-generated smart incident recorded")
	}
	r.analyses(smart)
	return smart
}

// modelAnswered reports whether a closed window holds the model's answer, a grouping of nothing included.
func modelAnswered(o demoOutcome) bool {
	return o.analysis == "OK" && (o.outcome == "CREATED" || o.outcome == "NO_GROUP")
}

// answered waits for an analysed window like analysed, but takes any answer of the model: it returns every smart
// incident of the window, one of the alerts the model left out too, and none when it grouped nothing.
func (r *demoRun) answered(w demoWindow) []smartIncidentRow {
	o := r.outcome(w, 30*time.Second+2*time.Minute, "analysis request sent to csm-ai-integration-service -> Claude")
	if !modelAnswered(o) {
		r.t.Fatalf("window %s: analysis %s, outcome %s (last error %q); see the AI service's log", w.id, o.analysis, o.outcome, scrubURLs(o.lastError))
	}
	smart := r.h.allSmartIncidentsOf(r.t, w.id)
	r.analyses(smart)
	return smart
}

// analyses says each smart incident's analysis.
func (r *demoRun) analyses(smart []smartIncidentRow) {
	for _, si := range smart {
		if !si.ai {
			say("title:     %s (no analysis: the alerts the model left out)", si.title)
			continue
		}
		var summary, reasoning string
		if err := r.h.db.QueryRow(context.Background(), `SELECT COALESCE(summary, ''), COALESCE(reasoning, '') FROM smart_incident WHERE id = $1::uuid`, si.id).
			Scan(&summary, &reasoning); err != nil {
			r.t.Fatal(err)
		}
		say("title:     %s", si.title)
		say("summary:   %s", summary)
		say("reasoning: %s", reasoning)
		for _, c := range r.h.smartRootCauses(r.t, si.id) {
			say("root cause %d (confidence %d): %s", c.rank, c.confidence, c.description)
		}
	}
}

// raised checks each smart incident was raised and each member links its alert's own incident, and says them.
func (r *demoRun) raised(smart []smartIncidentRow) {
	for _, si := range smart {
		if si.incidentID == "" {
			r.t.Fatalf("smart incident %q was recorded but not raised", si.title)
		}
		how := "AI-generated"
		if !si.ai {
			how = "the alerts the model left out"
		}
		if r.h.dev {
			say("smart incident %s  (%s; it places calls only if dev's ALERT_SMART_INCIDENT_BY_CALL is on)", r.h.number(r.t, si.incidentID), how)
		} else {
			say("smart incident %s  (%s, no call placed: ALERT_SMART_INCIDENT_BY_CALL is off)", r.h.number(r.t, si.incidentID), how)
		}
		for _, m := range r.h.smartMembers(r.t, si.id) {
			if want := r.own[m.alertNumber]; m.incidentID != want {
				r.t.Errorf("member %s links incident %s, want its own incident %s", m.alertNumber, r.h.number(r.t, m.incidentID), r.h.number(r.t, want))
			}
			say("  %s -> its incident %s", m.alertNumber, r.h.number(r.t, m.incidentID))
		}
	}
}

// notes waits for each smart incident's analysis note and checks every member incident has a note naming it.
func (r *demoRun) notes(smart []smartIncidentRow) {
	for _, si := range smart {
		number := r.h.number(r.t, si.incidentID)
		if si.ai { // a group of the alerts the model left out has no analysis to note
			var analysisNote string
			eventually(r.t, 30*time.Second, "analysis note", func() (bool, string) {
				for _, n := range r.h.workNotes(r.t, si.incidentID) {
					if strings.HasPrefix(n, "Smart incident analysis") {
						analysisNote = n
					}
				}
				return analysisNote != "", "no analysis note yet on " + number
			})
			say("%s: %s", number, strings.SplitN(noteText(analysisNote), "\n", 2)[0])
		}
		noted := map[string]bool{}
		for _, m := range r.h.smartMembers(r.t, si.id) {
			if noted[m.incidentID] {
				continue
			}
			noted[m.incidentID] = true
			var memberNote string
			for _, n := range r.h.workNotes(r.t, m.incidentID) {
				if strings.Contains(n, "into smart incident "+number) {
					memberNote = n
				}
			}
			if memberNote == "" {
				r.t.Errorf("incident %s has no note naming smart incident %s", r.h.number(r.t, m.incidentID), number)
				continue
			}
			say("%s: %s", r.h.number(r.t, m.incidentID), strings.SplitN(noteText(memberNote), "\n", 2)[0])
		}
	}
}

// links says the portal link of each incident, and writes them to ALERT_E2E_DEMO_RESULT_FILE when it is set.
func (r *demoRun) links(what string, incidentIDs ...string) {
	r.step("Open %s in the CSM portal", what)
	var lines []string
	for _, id := range incidentIDs {
		say("%s: %s", r.h.number(r.t, id), r.d.incidentLink(id))
		lines = append(lines, r.h.number(r.t, id)+" "+id)
	}
	if r.h.dev && r.d.portal == "" {
		say("(set ALERT_E2E_PORTAL_URL to the dev portal's address to print the whole link)")
	}
	if f := os.Getenv("ALERT_E2E_DEMO_RESULT_FILE"); f != "" {
		if err := os.WriteFile(f, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
}

// ownIncidents is every incident the default flow gave the run's alerts, each once, in alert order.
func (r *demoRun) ownIncidents(rows ...[]e2eRow) []string {
	var ids []string
	seen := map[string]bool{}
	for _, rs := range rows {
		for _, row := range rs {
			if id := str(row.IncidentID); id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// smartDemo is D1, the narrated demo of the smart incident creator: S16's three alerts of one deployment, then two more
// of it while its window is still open, followed step by step from the monitoring source to the smart incident, its
// analysis note and the notes on each alert's own incident. The smart incident is left open so it can be shown in the
// portal and in Google Chat. Locally (`alert-e2e.sh demo`) it runs against the local stack; on the dev target
// (`alert-e2e.sh demo-dev`) it sends through dev's alert API and reads dev's database, and the window's length and
// timing are dev's own.
func (h *alertE2E) smartDemo(t *testing.T) {
	r := h.newDemoRun(t)
	service, env := r.d.service, r.d.env

	r.step("A monitoring source (Prometheus) fires %d alerts for service %s, environment %s", len(smartScenarioAlerts), service, env)
	body := prometheusFiring(t, service, env, smartScenarioAlerts)
	r.step("%s", r.gateway())
	s := r.send(service, body)
	say("delivery id %s", s.deliveryID)

	r.step("CSM's alert consumer reads the message from the queue and stores the alerts")
	stored := h.waitStored(t, time.Minute, s)[s.deliveryID]
	for _, row := range stored {
		say("stored %s (tier %s, gateway received %s)", row.ID, row.Tier, row.ReceivedOn.Local().Format("15:04:05"))
	}

	r.step("The alert processor decides each alert: a new incident per alert type (the default flow, unchanged)")
	for _, row := range h.waitLinked(t, time.Minute, s)[s.deliveryID] {
		r.own[row.ID] = str(row.IncidentID)
		say("%s -> incident %s", row.ID, h.number(t, str(row.IncidentID)))
	}

	r.step("The smart incident creator puts the alerts of service %s / %s into one window", service, env)
	w := r.window(service, env, 1)
	say("alert types found in the window: %d", len(r.alertsIn(w, len(stored))))

	r.at(w.opened.Add(min(demoLateAfter, w.length()/3)), "the window is open; the next alerts fire")
	r.step("While the window is open (%s left), the source fires %d more alerts of the same deployment", r.openLeft(w).Round(time.Second), len(demoLateAlerts))
	late := r.send(service, prometheusFiring(t, service, env, demoLateAlerts))
	lateStored := r.decided(late, "its own incident")
	say("they join the same window %s:", w.id)
	types := r.alertsIn(w, len(stored)+len(lateStored))
	say("it now holds %d alert types", len(types))

	r.step("The window closes; more alerts of this deployment would join it until then")
	r.closed(w)

	r.step("The creator sends the %d alert types (cleaned fields only, no raw payloads) to csm-ai-integration-service, which asks Claude to group them by root cause", len(types))
	smart := r.analysed(w)

	r.step("The creator raises the smart incident and links each alert's own incident to it")
	r.raised(smart)

	r.step("The creator writes the analysis as an internal note on the smart incident, and on each alert's own incident a note naming it (Activities tab)")
	r.notes(smart)

	if h.dev {
		r.step("incident.created goes out on the event hub; csm-notification-service posts the card to the assignment group's Google Chat room")
	} else {
		r.step("incident.created goes out on the event hub; csm-notification-service posts the card to Google Chat (see the [chat] lines)")
	}
	var ids []string
	for _, si := range smart {
		ids = append(ids, si.incidentID)
	}
	r.links("the smart incident", ids...)
}

// demoRecover is D2 (S17, narrated): two alert types of one deployment fire, each gets its own incident, and both
// recover while their window is open. When the window closes no type is still firing, so it closes AUTO_RESOLVED:
// nothing to analyse, no model call, no smart incident. The default flow's incidents stay open with an OK note each.
func (h *alertE2E) demoRecover(t *testing.T) {
	r := h.newDemoRun(t)
	service, env := r.d.service, r.d.env

	r.step("A monitoring source (Prometheus) fires %d alert types for service %s, environment %s", len(smartRecoverAlerts), service, env)
	body := prometheusBody(t, service, env, smartRecoverAlerts, false)
	r.step("%s; each alert gets its own incident (the default flow, unchanged)", r.gateway())
	fired := r.decided(r.send(service, body), "its own incident")

	r.step("The smart incident creator puts the alerts of service %s / %s into one window", service, env)
	w := r.window(service, env, 1)
	r.alertsIn(w, len(fired))

	r.at(w.opened.Add(min(demoLateAfter, w.length()/3)), "the window is open; the alerts recover")
	r.step("While the window is open (%s left), both alert types recover", r.openLeft(w).Round(time.Second))
	body = prometheusBody(t, service, env, smartRecoverAlerts, true)
	resolved := r.decided(r.send(service, body), "the OK alert is attached to its incident")
	for _, row := range resolved {
		if !slicesContain(r.ownIncidents(fired), str(row.IncidentID)) {
			t.Errorf("resolve %s reached incident %s, not one its firing alerts raised", row.ID, h.number(t, str(row.IncidentID)))
		}
	}
	say("the window takes the recoveries in too:")
	r.alertsIn(w, len(fired)+len(resolved))

	r.step("The window closes")
	r.closed(w)

	r.step("The creator claims the window: no alert type is still firing, so there is nothing to analyse")
	o := r.outcome(w, 30*time.Second+time.Minute, "every alert type in it has recovered")
	if o.outcome != "AUTO_RESOLVED" || o.analysis != "SKIPPED" {
		t.Fatalf("window %s: outcome %s, analysis %s; want AUTO_RESOLVED, SKIPPED", w.id, o.outcome, o.analysis)
	}
	if si := h.smartIncidentsOf(t, w.id); len(si) != 0 {
		t.Fatalf("window %s recorded %d smart incident(s), want none", w.id, len(si))
	}
	say("no smart incident and no model call: the problem cleared before the window closed")

	r.links("the alerts' own incidents (each with its OK note)", r.ownIncidents(fired)...)
}

// demoContinue is D3 (S18, narrated): the problem grows after its window closed. S16's three alert types open a window
// that the model groups into a smart incident; two new alert types of the same deployment, fired within one window
// length of its close, open a second window linked to the first, and its smart incident says it continues the first.
// Two model calls.
func (h *alertE2E) demoContinue(t *testing.T) {
	r := h.newDemoRun(t)
	service, env := r.d.service, r.d.env

	r.step("A monitoring source (Prometheus) fires %d alert types for service %s, environment %s (one cause: the database)", len(smartScenarioAlerts), service, env)
	body := prometheusFiring(t, service, env, smartScenarioAlerts)
	r.step("%s; each alert gets its own incident (the default flow, unchanged)", r.gateway())
	first := r.decided(r.send(service, body), "its own incident")

	r.step("The smart incident creator puts them into window 1")
	w1 := r.window(service, env, 1)
	r.alertsIn(w1, len(first))

	r.step("Window 1 closes")
	r.closed(w1)

	r.at(w1.closes.Add(w1.length()/2), "the problem grows; the next alerts fire")
	r.step("After window 1 closed, and within one window length of its close, %d new alert types of the same deployment fire", len(smartContinueAlerts))
	body = prometheusFiring(t, service, env, smartContinueAlerts)
	second := r.decided(r.send(service, body), "its own incident")

	r.step("The creator opens window 2 for them and links it to window 1: the same problem continues")
	w2 := r.window(service, env, 2)
	r.alertsIn(w2, len(second))
	if w2.previous != w1.id {
		t.Fatalf("window 2 links %q, want window 1 %s", w2.previous, w1.id)
	}
	say("window 2's previous window is window 1 (%s)", w1.id)

	r.step("Window 1: Claude groups its %d alert types and the creator raises its smart incident", len(first))
	firstSmart := r.analysed(w1)
	r.raised(firstSmart)
	var previous []string
	for _, si := range firstSmart {
		previous = append(previous, h.number(t, si.incidentID))
	}

	r.step("Window 2 closes")
	r.closed(w2)

	r.step("Window 2: Claude groups its %d new alert types; its smart incident continues window 1's", len(second))
	secondSmart := r.analysed(w2)
	r.raised(secondSmart)
	for _, si := range secondSmart {
		var continues string
		for _, n := range h.workNotes(t, si.incidentID) {
			if strings.Contains(n, "Continues the smart incident(s) of the previous window:") {
				continues = n
			}
		}
		for _, p := range previous {
			if !strings.Contains(continues, p) {
				t.Errorf("smart incident %s's note does not name the previous smart incident %s", h.number(t, si.incidentID), p)
			}
		}
		say("%s's note: continues the smart incident(s) of the previous window: %s", h.number(t, si.incidentID), strings.Join(previous, ", "))
	}

	r.step("Each smart incident's analysis is an internal note on it, and each alert's own incident names its smart incident")
	all := append(append([]smartIncidentRow{}, firstSmart...), secondSmart...)
	r.notes(all)

	var ids []string
	for _, si := range all {
		ids = append(ids, si.incidentID)
	}
	r.links("both smart incidents", ids...)
}

// demoDefaultService is D4 (S19, narrated): alerts that name no service get the source's fill-in service (Prometheus:
// "Managed Services"), which unrelated systems share, so the creator never windows them. One request, in an
// environment of this run, carries two alert types with no service and one with a service: each gets its own
// incident; only the labelled one gets a window, which closes SINGLE_ALERT with no model call.
func (h *alertE2E) demoDefaultService(t *testing.T) {
	r := h.newDemoRun(t)
	service, env := r.d.service, "demo-"+h.run

	r.step("A monitoring source (Prometheus) fires 3 alert types in environment %s: 2 name no service, 1 names %s", env, service)
	body := prometheusRequest(t, []map[string]any{
		prometheusAlert("DiskUsageHigh", "major", "disk usage above 90 percent on a shared host", "", env, false),
		prometheusAlert("MemoryUsageHigh", "major", "memory usage above 90 percent on a shared host", "", env, false),
		prometheusAlert("ApiLatencyP99High", "major", "orders API p99 latency above 2 seconds", service, env, false),
	}, false)
	r.step("%s; each alert gets its own incident (the default flow, unchanged)", r.gateway())
	sent := r.send(service, body)
	rows := r.decided(sent, "its own incident")
	var filled string
	if err := h.db.QueryRow(context.Background(), `SELECT COALESCE(service, '') FROM alert WHERE delivery_id = $1 AND lower(COALESCE(service, '')) <> lower($2) LIMIT 1`,
		sent.deliveryID, service).Scan(&filled); err != nil {
		t.Fatal(err)
	}
	say("the 2 alerts with no service were stored with the source's fill-in service %q: the Default service", filled)

	r.step("The smart incident creator windows the labelled alert only")
	w := r.window(service, env, 1)
	r.alertsIn(w, 1)
	var others int
	if err := h.db.QueryRow(context.Background(), `SELECT count(*) FROM smart_incident_window WHERE lower(environment) = lower($1) AND lower(service) <> lower($2)`,
		env, service).Scan(&others); err != nil {
		t.Fatal(err)
	}
	if others != 0 {
		t.Fatalf("%d window(s) opened for the alerts with no service, want none: %q is the Default service", others, filled)
	}
	say("no window for the %q alerts: they may come from unrelated systems, so they are never grouped", filled)

	r.step("The window closes")
	r.closed(w)

	r.step("The creator claims it: one alert type is nothing to group")
	o := r.outcome(w, 30*time.Second+time.Minute, "a single alert type, no model call")
	if o.outcome != "SINGLE_ALERT" {
		t.Fatalf("window %s: outcome %s, want SINGLE_ALERT", w.id, o.outcome)
	}
	say("no smart incident and no model call; every alert kept its own incident")

	r.links("the alerts' own incidents", r.ownIncidents(rows)...)
}

// demoFallback is D5, local only: the AI service is down (alert-e2e.sh stops it first, ALERT_E2E_DEMO_AI_DOWN=1). Three
// related alert types still get their own incidents at once, as always; the window's analysis fails on each of its 3
// attempts (a minute, then two, apart), and the window falls back: NO_GROUP, analysis FALLBACK, no smart incident.
// Nothing is lost while the AI is away. About 4 minutes with the local 20s window.
func (h *alertE2E) demoFallback(t *testing.T) {
	if os.Getenv("ALERT_E2E_DEMO_AI_DOWN") != "1" {
		t.Fatal("run it with alert-e2e.sh demo fallback: it stops csm-ai-integration-service first and starts it again after")
	}
	r := h.newDemoRun(t)
	service, env := r.d.service, r.d.env

	r.step("csm-ai-integration-service is stopped: the creator cannot reach the AI")
	r.step("A monitoring source (Prometheus) fires %d alert types for service %s, environment %s", len(smartScenarioAlerts), service, env)
	body := prometheusFiring(t, service, env, smartScenarioAlerts)
	r.step("%s; each alert gets its own incident at once (the default flow never waits for the AI)", r.gateway())
	rows := r.decided(r.send(service, body), "its own incident")

	r.step("The smart incident creator puts them into one window")
	w := r.window(service, env, 1)
	r.alertsIn(w, len(rows))

	r.step("The window closes")
	r.closed(w)

	r.step("The creator asks the AI service, which is down: it tries 3 times, a minute and then two minutes apart, then falls back")
	o := r.outcome(w, 30*time.Second+5*time.Minute, "analysis request sent to csm-ai-integration-service")
	if o.outcome != "NO_GROUP" || o.analysis != "FALLBACK" || o.attempts != 3 {
		t.Fatalf("window %s: outcome %s, analysis %s after %d attempt(s); want NO_GROUP, FALLBACK after 3", w.id, o.outcome, o.analysis, o.attempts)
	}
	if si := h.smartIncidentsOf(t, w.id); len(si) != 0 {
		t.Fatalf("window %s recorded %d smart incident(s), want none", w.id, len(si))
	}

	r.step("Nothing was lost: every alert still has its own incident, and no smart incident was raised")
	for _, row := range rows {
		say("%s -> its own incident %s", row.ID, h.number(t, r.own[row.ID]))
	}

	r.links("the alerts' own incidents", r.ownIncidents(rows)...)
}

func slicesContain(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// demoSettings are a demo's service, environment and portal. On dev the service starts with "e2e-", as every alert the
// harness sends there does, and the portal link has no host unless ALERT_E2E_PORTAL_URL gives one: the repository is
// public, so no dev address is written into it.
type demoSettings struct {
	service, env, portal string
	mark, run            string // what named puts around a service's name
}

// named is the name of a service a demo picks itself (D6), of this run and marked as a test on dev.
func (d demoSettings) named(service string) string { return d.mark + service + "-" + d.run }

func newDemoSettings(dev bool, run string, getenv func(string) string) demoSettings {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	mark, portal := "", "http://localhost:3001"
	if dev {
		mark, portal = "e2e-", ""
	}
	return demoSettings{
		service: get("ALERT_E2E_DEMO_SERVICE", mark+"orders-api") + "-" + run,
		env:     get("ALERT_E2E_DEMO_ENVIRONMENT", "production"),
		portal:  strings.TrimRight(get("ALERT_E2E_PORTAL_URL", portal), "/"),
		mark:    mark,
		run:     run,
	}
}

// incidentLink is the incident's page in the CSM portal.
func (d demoSettings) incidentLink(id string) string {
	return d.portal + "/operations/incidents/" + id
}

// harnessNeedsQueues says whether the harness must be given queues to send to. Only the demos on the dev target send
// nothing straight to a queue, so with dev's alert API (ALERT_E2E_EDGE_URL) they need none.
func harnessNeedsQueues(dev bool, mode, edgeURL string) bool {
	return !(dev && mode == "demo" && edgeURL != "")
}
