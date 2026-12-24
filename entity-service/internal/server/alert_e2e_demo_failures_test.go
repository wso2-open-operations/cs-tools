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
	"fmt"
	"slices"
	"strings"
	"testing"
)

// demoFailure is one thing going wrong: the alert types it raises, all with the one cause. The model sees an alert's
// name, source, severity and category but not its summary, so the names alone must tell the cause. Synthetic.
type demoFailure struct {
	// service is the service that fails (D6), before the run is added; empty when the demo gives one service.
	service, cause, category string
	alerts                   []struct{ name, severity, summary string }
}

// firing is the failure's alerts for one service and environment, as Alertmanager sends them.
func (f demoFailure) firing(service, env string) []map[string]any {
	var alerts []map[string]any
	for _, a := range f.alerts {
		alert := prometheusAlert(a.name, a.severity, a.summary, service, env, false)
		alert["labels"].(map[string]string)["category"] = f.category
		alerts = append(alerts, alert)
	}
	return alerts
}

// demoServiceFailures are D6's: three services, each with a failure of its own, one of them a security problem and one
// less severe than the others.
var demoServiceFailures = []demoFailure{
	{"payments-api", "an expired certificate", "service_interruption", []struct{ name, severity, summary string }{
		{"TlsCertificateExpired", "critical", "the payment gateway certificate expired"},
		{"TlsHandshakeFailuresHigh", "major", "TLS handshakes to the payment gateway fail: 95 percent"},
		{"PaymentGatewayCallsFailing", "major", "calls to the payment gateway fail: 90 percent"},
	}},
	{"notifications", "a message broker that is down", "service_interruption", []struct{ name, severity, summary string }{
		{"KafkaBrokerDown", "minor", "1 of 3 Kafka brokers is down"},
		{"KafkaConsumerLagHigh", "minor", "consumer lag above 50000 messages"},
		{"EmailDeliveryDelayed", "warning", "emails leave the queue more than 10 minutes late"},
	}},
	{"login-service", "a password guessing attack", "security", []struct{ name, severity, summary string }{
		{"BruteForceLoginAttemptsDetected", "critical", "one network tries many passwords on many accounts"},
		{"FailedLoginRateHigh", "major", "failed logins above 200 a minute"},
		{"AccountLockoutsSpike", "major", "40 accounts locked in 5 minutes"},
	}},
}

// demoTwoCauses are D7's: two unrelated failures of one service at the same time.
var demoTwoCauses = []demoFailure{
	{"", "the database", "service_interruption", []struct{ name, severity, summary string }{
		{"DatabaseConnectionPoolExhausted", "critical", "database connection pool exhausted: 100 of 100 connections in use"},
		{"DatabaseQueryTimeoutsHigh", "major", "database queries timing out: 30 percent above 10 seconds"},
		{"DatabaseSlowQueries", "major", "database queries above 2 seconds while waiting for a connection"},
	}},
	{"", "an expired certificate", "service_interruption", []struct{ name, severity, summary string }{
		{"TlsCertificateExpired", "critical", "the public certificate expired"},
		{"TlsHandshakeFailuresHigh", "major", "TLS handshakes from clients fail: 95 percent"},
	}},
}

// demoUnrelated is D7's sixth alert: neither failure explains it, so it belongs in no group.
var demoUnrelated = struct{ name, severity, summary string }{
	"NightlyReportJobDiskUsageHigh", "warning", "disk usage above 80 percent on the nightly report job's host"}

// splitByCause reports how the alert types of D7's smart incidents differ from one group per cause with the unrelated
// alert in none; nil when they do not. A group may leave out an alert of its cause.
func splitByCause(groups [][]string) error {
	if len(groups) != len(demoTwoCauses) {
		return fmt.Errorf("%d smart incident(s), want %d, one per cause", len(groups), len(demoTwoCauses))
	}
	seen := map[int]bool{}
	for i, g := range groups {
		cause := -1
		for _, metric := range g {
			if metric == demoUnrelated.name {
				return fmt.Errorf("smart incident %d holds %s, which neither cause explains", i+1, metric)
			}
			c := slices.IndexFunc(demoTwoCauses, func(f demoFailure) bool {
				return slices.ContainsFunc(f.alerts, func(a struct{ name, severity, summary string }) bool { return a.name == metric })
			})
			if cause >= 0 && c != cause {
				return fmt.Errorf("smart incident %d mixes the causes: %s", i+1, strings.Join(g, ", "))
			}
			cause = c
		}
		if seen[cause] {
			return fmt.Errorf("two smart incidents share one cause: %s", strings.Join(g, ", "))
		}
		seen[cause] = true
	}
	return nil
}

// smartMetrics is the alert types of a smart incident, in alert order.
func (r *demoRun) smartMetrics(si smartIncidentRow) []string {
	var metrics []string
	if err := r.h.db.QueryRow(context.Background(), `SELECT COALESCE(array_agg(a.metric_name ORDER BY a.number), '{}')
		FROM smart_incident_member m JOIN alert a ON a.id = m.alert_id WHERE m.smart_incident_id = $1::uuid`, si.id).Scan(&metrics); err != nil {
		r.t.Fatal(err)
	}
	return metrics
}

// ranks says the category and priority the smart incidents were raised with, and checks the category is the failure's:
// both come from the alerts, never from the model.
func (r *demoRun) ranks(smart []smartIncidentRow, f demoFailure) {
	want := "SERVICE_INTERRUPTION"
	if f.category == "security" {
		want = "SECURITY"
	}
	for _, si := range smart {
		var category, priority string
		if err := r.h.db.QueryRow(context.Background(), `SELECT COALESCE(category::text, ''), COALESCE(priority::text, '') FROM incident WHERE id = $1::uuid`,
			si.incidentID).Scan(&category, &priority); err != nil {
			r.t.Fatal(err)
		}
		say("%s: category %s, priority %s (from its alerts, not from the model)", r.h.number(r.t, si.incidentID), category, priority)
		if category != want {
			r.t.Errorf("smart incident %s has category %s, want %s", r.h.number(r.t, si.incidentID), category, want)
		}
	}
}

// demoServices is D6: three services fail at about the same time, each for a reason of its own. Alerts are only ever
// grouped within one service and environment, so each service gets its own window, its own analysis and its own smart
// incident. Three model calls. ALERT_E2E_DEMO_SERVICE does not apply: the demo names its services.
func (h *alertE2E) demoServices(t *testing.T) {
	r := h.newDemoRun(t)
	env := r.d.env

	r.step("A monitoring source (Prometheus) fires alerts for %d services in environment %s, each failing for its own reason", len(demoServiceFailures), env)
	var services []string
	var bodies [][]byte
	for _, f := range demoServiceFailures {
		service := r.d.named(f.service)
		services = append(services, service)
		say("%s: %s", service, f.cause)
		bodies = append(bodies, prometheusRequest(t, f.firing(service, env), false))
	}
	r.step("%s, one request per service", r.gateway())
	var sent []e2eSent
	for i, body := range bodies {
		sent = append(sent, r.send(services[i], body))
	}

	r.step("Each alert gets its own incident (the default flow, unchanged)")
	counts := make([]int, len(sent))
	for i, s := range sent {
		counts[i] = len(r.decided(s, "its own incident"))
	}

	r.step("The smart incident creator opens one window per service: alerts of different services are never grouped")
	var windows []demoWindow
	for i, service := range services {
		say("%s:", service)
		w := r.window(service, env, 1)
		r.alertsIn(w, counts[i])
		windows = append(windows, w)
	}

	r.step("The windows close")
	last := slices.MaxFunc(windows, func(a, b demoWindow) int { return a.closes.Compare(b.closes) })
	r.closed(last)

	var all []smartIncidentRow
	for i, w := range windows {
		f := demoServiceFailures[i]
		r.step("%s: Claude analyses its %d alert types and the creator raises its smart incident", services[i], counts[i])
		smart := r.analysed(w)
		r.raised(smart)
		r.ranks(smart, f)
		all = append(all, smart...)
	}

	r.step("Each smart incident's analysis is an internal note on it, and each alert's own incident names its smart incident")
	r.notes(all)

	r.links(fmt.Sprintf("the %d smart incidents", len(all)), smartIncidentIDs(all)...)
}

// demoTwoCausesAtOnce is D7: one service has two unrelated failures at the same time, and an alert neither explains. They
// share one window and one model call; the model tells the causes apart, so each gets its own smart incident and the
// unrelated alert keeps only its own incident. The split is the model's, so it can differ from run to run, grouping
// nothing or leaving out alerts that then get a smart incident of their own included: the demo still shows what was
// raised, and fails saying how it differs.
func (h *alertE2E) demoTwoCausesAtOnce(t *testing.T) {
	r := h.newDemoRun(t)
	service, env := r.d.service, r.d.env

	r.step("A monitoring source (Prometheus) fires alerts for service %s, environment %s: two failures at once, and one unrelated alert", service, env)
	var alerts []map[string]any
	for _, f := range demoTwoCauses {
		say("cause: %s", f.cause)
		alerts = append(alerts, f.firing(service, env)...)
	}
	say("unrelated:")
	alerts = append(alerts, prometheusAlert(demoUnrelated.name, demoUnrelated.severity, demoUnrelated.summary, service, env, false))
	body := prometheusRequest(t, alerts, false)
	r.step("%s; each alert gets its own incident (the default flow, unchanged)", r.gateway())
	rows := r.decided(r.send(service, body), "its own incident")

	r.step("The smart incident creator puts them all into one window: same service, same environment")
	w := r.window(service, env, 1)
	r.alertsIn(w, len(rows))

	r.step("The window closes")
	r.closed(w)

	r.step("One model call: Claude separates the %d alert types by root cause", len(rows))
	smart := r.answered(w)

	r.step("The creator raises one smart incident per group")
	r.raised(smart)
	var groups [][]string
	grouped := map[string]bool{}
	for _, si := range smart {
		metrics := r.smartMetrics(si)
		groups = append(groups, metrics)
		say("%s: %s", h.number(t, si.incidentID), strings.Join(metrics, ", "))
		for _, m := range h.smartMembers(t, si.id) {
			grouped[m.alertNumber] = true
		}
	}
	for _, row := range rows {
		if !grouped[row.ID] {
			say("%s is in no smart incident: it keeps only its own incident %s", row.ID, h.number(t, str(row.IncidentID)))
		}
	}

	if len(smart) > 0 {
		r.step("Each smart incident's analysis is an internal note on it, and each grouped alert's own incident names its smart incident")
		r.notes(smart)
		r.links(fmt.Sprintf("the %d smart incident(s)", len(smart)), smartIncidentIDs(smart)...)
	} else {
		var own []string
		for _, row := range rows {
			own = append(own, str(row.IncidentID))
		}
		r.links("the alerts' own incidents: the model grouped nothing", own...)
	}
	if err := splitByCause(groups); err != nil {
		t.Errorf("the model grouped the alerts differently this time: %v. Its wording and grouping can vary; run the demo again", err)
	}
}

func smartIncidentIDs(smart []smartIncidentRow) []string {
	var ids []string
	for _, si := range smart {
		ids = append(ids, si.incidentID)
	}
	return ids
}
