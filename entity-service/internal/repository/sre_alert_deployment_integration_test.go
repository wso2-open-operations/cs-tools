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

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// deploymentAlert is one stored alert for the deployment tests: its service and environment as the source sent them.
type deploymentAlert struct {
	name, service, environment string
	at                         time.Time
	incident                   string // "" for none
}

// Runs against a database with the alert migrations applied (see alert_repo_integration_test.go), and only when
// ENTITY_TEST_DATABASE_URL is set. It writes its own incidents, service and alerts, and removes them again.

// The incidents and the service the deployment tests own.
const (
	itDeployIncidentA     = "22222222-0000-4000-8000-0000000000a1"
	itDeployIncidentB     = "22222222-0000-4000-8000-0000000000a2"
	itDeployIncidentBlank = "22222222-0000-4000-8000-0000000000a3"
	itDeployIncidentEmpty = "22222222-0000-4000-8000-0000000000a4"
	itDeployIncidentRLS   = "22222222-0000-4000-8000-0000000000a5"
	itDeployService       = "22222222-0000-4000-8000-0000000000b1"
	// itDeployOtherService is a default service id that is not the incident's: it only has to differ.
	itDeployOtherService = "22222222-0000-4000-8000-0000000000b2"
)

var itDeployIncidents = []string{itDeployIncidentA, itDeployIncidentB, itDeployIncidentBlank, itDeployIncidentEmpty, itDeployIncidentRLS}

// newDeploymentIntegrationPool is newAlertIntegrationPool plus the test's incidents (incident A on its own service),
// removed before and after.
func newDeploymentIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := newAlertIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	ids := "'" + strings.Join(itDeployIncidents, "', '") + "'"
	clean := func() {
		for _, q := range []string{
			`DELETE FROM alert WHERE delivery_id LIKE 'it-alert-deploy-%'`,
			`DELETE FROM incident WHERE id IN (` + ids + `)`,
			`DELETE FROM work_item WHERE id IN (` + ids + `)`,
			`DELETE FROM service WHERE id = '` + itDeployService + `'`,
		} {
			if _, err := db.Exec(ctx, q); err != nil {
				t.Fatalf("clean: %v", err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
	if _, err := db.Exec(ctx, `INSERT INTO service (id, created_on, updated_on, created_by, updated_by, name, number)
		VALUES ($1, now(), now(), 'it', 'it', 'IT Deploy Service', 'SVC-IT-DEPLOY')`, itDeployService); err != nil {
		t.Fatalf("insert service: %v", err)
	}
	for i, id := range itDeployIncidents {
		if _, err := db.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
			VALUES ($1::uuid, now(), now(), 'it', 'it', $2, 'it deploy', 'INCIDENT')`, id, fmt.Sprintf("INC-IT-DEPLOY-%d", i)); err != nil {
			t.Fatalf("insert work_item: %v", err)
		}
		if _, err := db.Exec(ctx, `INSERT INTO incident (id, state, correlation_id) VALUES ($1, 'NEW'::incident_state_enum, $2)`,
			id, "it-deploy-"+id); err != nil {
			t.Fatalf("insert incident: %v", err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE incident SET service_id = $2 WHERE id = $1`, itDeployIncidentA, itDeployService); err != nil {
		t.Fatalf("set incident service: %v", err)
	}
	return pool
}

// storeDeploymentAlerts stores each alert in its own delivery and links it to its incident; it returns ALT numbers by name.
func storeDeploymentAlerts(t *testing.T, ctx context.Context, db *Scoped, alerts []deploymentAlert) map[string]string {
	t.Helper()
	store := NewAlertRepository(db)
	numbers := map[string]string{}
	for _, a := range alerts {
		row := integrationAlert("it-alert-deploy-"+a.name, "cpu-"+a.name)
		row.ReceivedOn = a.at
		body, err := json.Marshal(map[string]string{"source": "Prometheus", "service": a.service, "environment": a.environment,
			"metric_name": "cpu-" + a.name, "severity": "critical", "unique_identifier": "u-" + a.name})
		if err != nil {
			t.Fatal(err)
		}
		row.Alert = body
		published, _, err := store.StoreAlerts(ctx, "it-alert-deploy-"+a.name, []domain.NewAlert{row})
		if err != nil || len(published) != 1 {
			t.Fatalf("store %s: %d alerts, %v", a.name, len(published), err)
		}
		numbers[a.name] = published[0].ID
		if a.incident != "" {
			if _, err := db.Exec(ctx, `UPDATE alert SET incident_id = $2::uuid WHERE number = $1`, published[0].ID, a.incident); err != nil {
				t.Fatal(err)
			}
		}
	}
	return numbers
}

func alertNumbers(items []domain.SreAlertListItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Number
	}
	return out
}

func TestSreAlertRepositoryIntegration_DeploymentAlerts(t *testing.T) {
	pool := newDeploymentIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	a, b, blank, empty := itDeployIncidentA, itDeployIncidentB, itDeployIncidentBlank, itDeployIncidentEmpty
	first := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	const window = 2 * time.Minute

	n := storeDeploymentAlerts(t, ctx, db, []deploymentAlert{
		// Incident a's alerts: its first alert sets the deployment, spelled with spaces and capitals.
		{name: "first", service: " It-Deploy-Svc ", environment: "PROD", at: first, incident: a},
		{name: "own", service: "it-deploy-svc", environment: "prod", at: first.Add(30 * time.Second), incident: a},
		// Same deployment, other spellings, inside the window.
		{name: "other-incident", service: "it-deploy-svc", environment: "prod", at: first.Add(time.Minute), incident: b},
		{name: "edge-before", service: "IT-DEPLOY-SVC", environment: "Prod", at: first.Add(-window)},
		{name: "edge-after", service: "it-deploy-svc", environment: "prod", at: first.Add(window)},
		// Outside the window by one second.
		{name: "before", service: "it-deploy-svc", environment: "prod", at: first.Add(-window - time.Second)},
		{name: "after", service: "it-deploy-svc", environment: "prod", at: first.Add(window + time.Second)},
		// Same service, another environment, and another service.
		{name: "staging", service: "it-deploy-svc", environment: "staging", at: first.Add(10 * time.Second)},
		{name: "other-svc", service: "it-deploy-other", environment: "prod", at: first.Add(10 * time.Second)},
		// An incident whose first alert names no service.
		{name: "blank", service: "  ", environment: "prod", at: first, incident: blank},
	})
	repo := NewSreAlertRepository(db)
	q := domain.DeploymentAlertsQuery{IncidentID: a, Window: window, Limit: 100}

	got, err := repo.DeploymentAlerts(ctx, q)
	if err != nil || got == nil {
		t.Fatalf("DeploymentAlerts = %+v, %v; want a result", got, err)
	}
	want := []string{n["edge-before"], n["other-incident"], n["edge-after"]}
	if got.Status != domain.DeploymentAlertsListed || got.Total != 3 || len(got.Alerts) != 3 ||
		got.Alerts[0].Number != want[0] || got.Alerts[1].Number != want[1] || got.Alerts[2].Number != want[2] {
		t.Fatalf("alerts %v total %d status %q; want %v oldest first, total 3: the same deployment (case and spaces folded), "+
			"inside the window edges, never the incident's own alerts, another environment or service", alertNumbers(got.Alerts), got.Total, got.Status, want)
	}
	if got.Service != "it-deploy-svc" || got.Environment != "prod" {
		t.Fatalf("deployment %q / %q, want the folded key it-deploy-svc / prod", got.Service, got.Environment)
	}
	if got.WindowStart == nil || !got.WindowStart.Equal(first.Add(-window)) || got.WindowEnd == nil || !got.WindowEnd.Equal(first.Add(window)) {
		t.Fatalf("window %v - %v, want the first alert +- 2m", got.WindowStart, got.WindowEnd)
	}
	if inc := got.Alerts[1].Incident; inc == nil || inc.ID != b || inc.Number == "" || inc.State == "" {
		t.Fatalf("the other incident's alert has incident %+v, want incident %s with its number and state", inc, b)
	}
	if got.Alerts[0].Incident != nil {
		t.Fatalf("an unlinked alert has incident %+v, want none", got.Alerts[0].Incident)
	}

	capped, err := repo.DeploymentAlerts(ctx, domain.DeploymentAlertsQuery{IncidentID: a, Window: window, Limit: 2})
	if err != nil || capped.Total != 3 || len(capped.Alerts) != 2 || capped.Alerts[0].Number != want[0] {
		t.Fatalf("limit 2: %v total %d, %v; want the two oldest and the full total 3", alertNumbers(capped.Alerts), capped.Total, err)
	}

	// The incident's service is the default one (an alert whose service CSM does not know): no panel. Another default
	// service changes nothing.
	def, err := repo.DeploymentAlerts(ctx, domain.DeploymentAlertsQuery{IncidentID: a, Window: window, Limit: 100, DefaultServiceID: strings.ToUpper(itDeployService)})
	if err != nil || def.Status != domain.DeploymentAlertsDefaultService || len(def.Alerts) != 0 || def.WindowStart != nil {
		t.Fatalf("default service: %+v, %v; want status default_service and no alerts", def, err)
	}
	other, err := repo.DeploymentAlerts(ctx, domain.DeploymentAlertsQuery{IncidentID: a, Window: window, Limit: 100, DefaultServiceID: itDeployOtherService})
	if err != nil || other.Status != domain.DeploymentAlertsListed || other.Total != 3 {
		t.Fatalf("another default service: %+v, %v; want the listed alerts", other, err)
	}

	for name, tc := range map[string]struct {
		incident string
		status   domain.DeploymentAlertsStatus
	}{
		"first alert names no service": {blank, domain.DeploymentAlertsNoDeployment},
		"incident has no alert":        {empty, domain.DeploymentAlertsNoAlerts},
	} {
		got, err := repo.DeploymentAlerts(ctx, domain.DeploymentAlertsQuery{IncidentID: tc.incident, Window: window, Limit: 100})
		if err != nil || got == nil || got.Status != tc.status || len(got.Alerts) != 0 || got.Total != 0 {
			t.Fatalf("%s: %+v, %v; want status %q and no alerts", name, got, err, tc.status)
		}
	}

	if missing, err := repo.DeploymentAlerts(ctx, domain.DeploymentAlertsQuery{IncidentID: "00000000-0000-4000-8000-000000000000", Window: window, Limit: 100}); err != nil || missing != nil {
		t.Fatalf("unknown incident: %+v, %v; want nil", missing, err)
	}
}

func TestSreAlertRepositoryIntegration_DeploymentAlertsHiddenWithoutInternalIdentity(t *testing.T) {
	pool := newDeploymentIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	var bypass bool
	if err := pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass); err != nil {
		t.Fatal(err)
	}
	if bypass {
		t.Skip("ENTITY_TEST_DATABASE_URL connects as a role that bypasses row-level security; use an ordinary role to run this test")
	}
	db := NewScoped(pool)
	inc := []string{itDeployIncidentRLS}
	first := time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)
	storeDeploymentAlerts(t, ctx, db, []deploymentAlert{
		{name: "rls-first", service: "it-deploy-rls", environment: "prod", at: first, incident: inc[0]},
		{name: "rls-other", service: "it-deploy-rls", environment: "prod", at: first.Add(time.Minute)},
	})
	customer := WithCallerIdentity(context.Background(), SearchScope{})
	got, err := NewSreAlertRepository(db).DeploymentAlerts(customer, domain.DeploymentAlertsQuery{IncidentID: inc[0], Window: 2 * time.Minute, Limit: 100})
	if err != nil {
		t.Fatalf("DeploymentAlerts as a customer: %v", err)
	}
	// Nothing about the deployment may show, not only the rows: no total, no key and no window.
	if got != nil && (len(got.Alerts) != 0 || got.Total != 0 || got.Service != "" || got.Environment != "" ||
		got.WindowStart != nil || got.WindowEnd != nil) {
		t.Fatalf("a caller that is not internal saw %v (total %d, deployment %q / %q, window %v - %v), want nothing",
			alertNumbers(got.Alerts), got.Total, got.Service, got.Environment, got.WindowStart, got.WindowEnd)
	}
}
