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
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestServeAlertObserve traces the real alerts an environment received, through the three flow diagrams, without
// sending anything: for each alert, the gateway that took it (from its delivery_id), the tier, when it was stored, and
// what the alert processor did with it (raised an incident, attached to one, or raised nothing), with the incident's
// number and state. It reads the database only. scripts/csm-compose/alert-e2e.sh observe runs it; skipped unless
// ALERT_E2E_OBSERVE=1.
//
// The alert table keeps no decision, so the outcome is read from the links: the first alert linked to an incident
// raised it, a later one was attached to it, and an alert linked to none raised nothing (a resolve with nothing open, a
// firing alert a later alert already resolved, hybrid mode) or is still being decided.
//
// Settings: ALERT_E2E_DATABASE_URL (read access); ALERT_E2E_OBSERVE_SINCE (how far back, default 30m);
// ALERT_E2E_OBSERVE_FOLLOW (keep watching this long for new alerts, e.g. 10m, so a test alert fired at a real source
// can be watched arriving; default 0, report and stop); ALERT_E2E_OBSERVE_SOURCE and _SERVICE (only those; the service
// as a substring); ALERT_E2E_OBSERVE_INCLUDE_E2E=1 (also the suite's own e2e-... alerts, left out by default);
// ALERT_E2E_OBSERVE_LIMIT (most alerts reported, default 200).
func TestServeAlertObserve(t *testing.T) {
	if os.Getenv("ALERT_E2E_OBSERVE") != "1" {
		t.Skip("set ALERT_E2E_OBSERVE=1 (scripts/csm-compose/alert-e2e.sh observe does) to trace the alerts an environment received")
	}
	url := os.Getenv("ALERT_E2E_DATABASE_URL")
	if url == "" {
		t.Fatal("ALERT_E2E_DATABASE_URL is not set: the database to read the alerts from")
	}
	since := e2eDuration(t, "ALERT_E2E_OBSERVE_SINCE", 30*time.Minute)
	follow := e2eDuration(t, "ALERT_E2E_OBSERVE_FOLLOW", 0)
	limit := 200
	if v := os.Getenv("ALERT_E2E_OBSERVE_LIMIT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("ALERT_E2E_OBSERVE_LIMIT = %q, want a positive number", v)
		}
		limit = n
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	// alert is FORCE ROW LEVEL SECURITY: a role without BYPASSRLS sees its rows only as the internal identity.
	if _, err := conn.Exec(ctx, `SELECT set_config('app.is_internal', 'true', false)`); err != nil {
		t.Fatalf("set the internal identity: %v", err)
	}

	from := time.Now().Add(-since)
	o := &alertObserver{conn: conn, limit: limit, from: from, cursor: from, printed: map[string]bool{},
		source: os.Getenv("ALERT_E2E_OBSERVE_SOURCE"), service: os.Getenv("ALERT_E2E_OBSERVE_SERVICE"),
		withE2E: os.Getenv("ALERT_E2E_OBSERVE_INCLUDE_E2E") == "1"}
	fmt.Printf("Alerts received since %s UTC (%s ago)", o.from.UTC().Format("2006-01-02 15:04:05"), since)
	if o.source != "" || o.service != "" {
		fmt.Printf(", source %q, service containing %q", o.source, o.service)
	}
	fmt.Println()
	fmt.Println("each line: received at the gateway -> Alert Edge gateway -> queue tier -> CSM consumer (stored) -> alert processor (outcome)")
	// While following, an alert not decided yet waits for its decision instead of being printed as raising nothing.
	o.report(t, follow > 0)
	if follow > 0 {
		fmt.Printf("\nwatching for %s; fire a test alert at a monitoring source now\n", follow)
		end := time.Now().Add(follow)
		for time.Now().Before(end) {
			time.Sleep(5 * time.Second)
			o.report(t, true)
		}
	}
	o.summary()
}

type alertObserver struct {
	conn            *pgx.Conn
	limit           int
	from            time.Time
	cursor          time.Time // where the next read starts: the first alert not printed yet, or the last one read
	source, service string
	withE2E         bool
	printed         map[string]bool
	seen            []observedAlert
}

type observedAlert struct {
	number, source, service, environment, severity, tier, deliveryID string
	receivedOn, storedOn                                             time.Time
	incident, incidentState, parent                                  *string
	raised                                                           bool
	incidentCreated                                                  *time.Time
}

const observeQuery = `
SELECT a.number, coalesce(a.source, ''), coalesce(a.service, ''), coalesce(a.environment, ''), coalesce(a.severity, ''),
       a.tier, coalesce(a.delivery_id, ''), a.gateway_received_on, a.created_on,
       w.number, i.state::text, pw.number,
       a.incident_id IS NOT NULL AND a.number = (SELECT min(b.number) FROM alert b WHERE b.incident_id = a.incident_id),
       w.created_on
FROM alert a
LEFT JOIN incident i ON i.id = a.incident_id
LEFT JOIN work_item w ON w.id = a.incident_id
LEFT JOIN work_item pw ON pw.id = i.parent_incident_id
WHERE a.gateway_received_on >= $1
  AND ($2 = '' OR a.source = $2)
  AND ($3 = '' OR a.service ILIKE '%' || $3 || '%')
  AND ($4 OR coalesce(a.service, '') NOT LIKE 'e2e-%')
ORDER BY a.gateway_received_on, a.number
LIMIT $5`

// report prints the alerts not printed yet. While following, an alert still unlinked less than a minute after it was
// stored waits for its decision before it is printed. Each read starts at the cursor, so a window holding more than
// the limit still reaches the alerts that arrive while watching, and a pending alert is read again until it is printed.
func (o *alertObserver) report(t *testing.T, following bool) {
	t.Helper()
	rows, err := o.conn.Query(context.Background(), observeQuery, o.cursor, o.source, o.service, o.withE2E, o.limit)
	if err != nil {
		t.Fatalf("read the alerts: %v", err)
	}
	alerts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (observedAlert, error) {
		var a observedAlert
		err := r.Scan(&a.number, &a.source, &a.service, &a.environment, &a.severity, &a.tier, &a.deliveryID, &a.receivedOn,
			&a.storedOn, &a.incident, &a.incidentState, &a.parent, &a.raised, &a.incidentCreated)
		return a, err
	})
	if err != nil {
		t.Fatalf("read the alerts: %v", err)
	}
	if o.cursor.Equal(o.from) && len(alerts) == o.limit {
		fmt.Printf("(read %d at a time; set ALERT_E2E_OBSERVE_SINCE shorter or ALERT_E2E_OBSERVE_LIMIT higher to see the window at once)\n", o.limit)
	}
	var pendingFrom *time.Time
	for _, a := range alerts {
		if o.printed[a.number] {
			continue
		}
		if following && a.incident == nil && time.Since(a.storedOn) < time.Minute {
			if pendingFrom == nil {
				pendingFrom = &a.receivedOn
			}
			continue
		}
		o.printed[a.number] = true
		o.seen = append(o.seen, a)
		fmt.Println(a.line())
	}
	switch {
	case pendingFrom != nil:
		o.cursor = *pendingFrom
	case len(alerts) > 0:
		o.cursor = alerts[len(alerts)-1].receivedOn
	}
}

// line is one alert's way through the three diagrams.
func (a observedAlert) line() string {
	gateway, _, ok := strings.Cut(a.deliveryID, ":")
	switch {
	case a.deliveryID == "":
		gateway = "no delivery id"
	case !ok || strings.Contains(a.deliveryID, "/"):
		gateway = "no gateway delivery id"
	}
	what := a.source + "/" + cmpOr(a.severity, "-")
	who := a.service
	if a.environment != "" {
		who += " (" + a.environment + ")"
	}
	stored := a.storedOn.Sub(a.receivedOn).Round(time.Millisecond)
	outcome := "nothing raised (a resolve with nothing open, already resolved, hybrid, or not decided yet)"
	switch {
	case a.incident != nil && a.raised:
		outcome = "new incident " + *a.incident
		if a.incidentCreated != nil {
			outcome += fmt.Sprintf(" (+%s)", a.incidentCreated.Sub(a.receivedOn).Round(time.Millisecond))
		}
		if a.parent != nil {
			outcome += ", related to " + *a.parent
		}
	case a.incident != nil:
		outcome = "attached to " + *a.incident
	}
	if a.incidentState != nil {
		outcome += " [" + *a.incidentState + "]"
	}
	return fmt.Sprintf("%s  %-24s %-28s -> edge %s -> %s -> consumer: stored %s (+%s) -> processor: %s",
		a.receivedOn.UTC().Format("15:04:05"), what, who, gateway, a.tier, a.number, stored, outcome)
}

func (o *alertObserver) summary() {
	var raised, attached, none int
	var toIncident []time.Duration
	byRoute := map[string]int{}
	for _, a := range o.seen {
		switch {
		case a.incident != nil && a.raised:
			raised++
			if a.incidentCreated != nil {
				toIncident = append(toIncident, a.incidentCreated.Sub(a.receivedOn))
			}
		case a.incident != nil:
			attached++
		default:
			none++
		}
		gateway, _, _ := strings.Cut(a.deliveryID, ":")
		byRoute[gateway+" "+a.tier]++
	}
	fmt.Printf("\n%d alerts: %d raised an incident, %d attached to one, %d raised nothing\n", len(o.seen), raised, attached, none)
	routes := make([]string, 0, len(byRoute))
	for r, n := range byRoute {
		routes = append(routes, fmt.Sprintf("%s: %d", r, n))
	}
	slices.Sort(routes)
	if len(routes) > 0 {
		fmt.Printf("by gateway and tier: %s\n", strings.Join(routes, ", "))
	}
	if len(toIncident) > 0 {
		slices.Sort(toIncident)
		p95 := toIncident[(len(toIncident)*95+99)/100-1]
		fmt.Printf("received at the gateway to incident created: median %s, p95 %s\n",
			toIncident[len(toIncident)/2].Round(time.Millisecond), p95.Round(time.Millisecond))
	}
}
