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
	"slices"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

func TestSreAlertRepositoryIntegration_SearchesAndGets(t *testing.T) {
	pool := newAlertIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	store := NewAlertRepository(NewScoped(pool))
	seen := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	// One queue message of three alerts; every alert keeps the message's body.
	var rows []domain.NewAlert
	for i, env := range []string{"prod", "staging", "prod"} {
		row := integrationAlert("it-alert-sre", "cpu")
		row.ReceivedOn = seen.Add(time.Duration(i) * time.Minute)
		row.Alert = json.RawMessage(`{"source":"Prometheus","service":"it-alert-sre-svc","metric_name":"disk 100% full","severity":"critical","environment":"` + env + `","unique_identifier":"u` + string(rune('0'+i)) + `"}`)
		if i == 2 {
			row.Tier = domain.AlertTierStandard
		}
		rows = append(rows, row)
	}
	published, _, err := store.StoreAlerts(ctx, "it-alert-sre", rows)
	if err != nil || len(published) != 3 {
		t.Fatalf("StoreAlerts = %d alerts, %v; want 3", len(published), err)
	}
	numbers := []string{published[0].ID, published[1].ID, published[2].ID}
	repo := NewSreAlertRepository(NewScoped(pool))

	items, total, err := repo.Search(ctx, domain.SreAlertSearchFilters{Services: []string{"it-alert-sre-svc"}, Environments: []string{"prod"}},
		domain.SreAlertSort{Field: "receivedOn", Order: "desc"}, 0, 10)
	if err != nil || total != 2 || len(items) != 2 || items[0].Number != numbers[2] || items[1].Number != numbers[0] || items[0].Incident != nil || !validate.IsUUID(items[0].ID) {
		t.Fatalf("Search = %+v total %d, %v; want the two prod alerts newest first, each with its UUID as id and no incident", items, total, err)
	}
	if items[0].Tier != domain.SreAlertTierStandard || items[1].Tier != domain.SreAlertTierPriority || items[1].Source != "Prometheus" {
		t.Fatalf("tiers %q and %q, source %q; want the standard and priority tiers, and the alert's own source", items[0].Tier, items[1].Tier, items[1].Source)
	}
	if _, total, err := repo.Search(ctx, domain.SreAlertSearchFilters{Tiers: []domain.SreAlertTier{domain.SreAlertTierStandard}, Services: []string{"it-alert-sre-svc"}},
		domain.SreAlertSort{}, 0, 10); err != nil || total != 1 {
		t.Fatalf("search standard tier matched %d, %v; want 1", total, err)
	}
	// % in the search matches itself, not anything.
	if _, total, err := repo.Search(ctx, domain.SreAlertSearchFilters{SearchQuery: "100%", Services: []string{"it-alert-sre-svc"}},
		domain.SreAlertSort{}, 0, 10); err != nil || total != 3 {
		t.Fatalf("search 100%% matched %d, %v; want 3", total, err)
	}
	if _, total, err := repo.Search(ctx, domain.SreAlertSearchFilters{SearchQuery: "10_%", Services: []string{"it-alert-sre-svc"}},
		domain.SreAlertSort{}, 0, 10); err != nil || total != 0 {
		t.Fatalf("search 10_%% matched %d, %v; want 0, since _ is literal", total, err)
	}

	// The linked incident comes back as a record, and filters by its id.
	var incidentID string
	if err := NewScoped(pool).QueryRow(ctx, `SELECT i.id::text FROM incident i JOIN work_item w ON w.id = i.id LIMIT 1`).Scan(&incidentID); err == nil {
		if _, err := NewScoped(pool).Exec(ctx, `UPDATE alert SET incident_id = $2 WHERE number = $1`, numbers[0], incidentID); err != nil {
			t.Fatal(err)
		}
		linked, total, err := repo.Search(ctx, domain.SreAlertSearchFilters{IncidentID: incidentID}, domain.SreAlertSort{}, 0, 10)
		if err != nil || total < 1 || linked[0].Incident == nil || linked[0].Incident.ID != incidentID || linked[0].Incident.Number == "" || linked[0].Incident.State == "" {
			t.Fatalf("Search(incidentId) = %+v total %d, %v; want the linked alert with its incident's number and state", linked, total, err)
		}
	}

	byNumber, err := repo.Get(ctx, numbers[1])
	if err != nil || byNumber == nil || byNumber.Environment != "staging" || byNumber.AlertIdentifier == nil || *byNumber.AlertIdentifier != "u1" || byNumber.RawBody == nil || *byNumber.RawBody != `{"status":"firing"}` {
		t.Fatalf("Get(number) = %+v, %v; want the staging alert with its own raw body", byNumber, err)
	}
	if byNumber.DeliveryID == nil || *byNumber.DeliveryID != "it-alert-sre" {
		t.Fatalf("Get(number) delivery id %v, want it-alert-sre", byNumber.DeliveryID)
	}
	if byNumber.DefaultedFields == nil || len(byNumber.DefaultedFields) != 0 {
		t.Fatalf("Get(number) defaulted fields %v, want an empty list", byNumber.DefaultedFields)
	}
	// A field the source sent is a value; one it left empty is nil (null in JSON), not "".
	if byNumber.Severity == nil || *byNumber.Severity != "critical" || byNumber.Category != nil {
		t.Fatalf("Get(number) severity %v category %v; want critical, nil", byNumber.Severity, byNumber.Category)
	}
	// The portal's alert page opens an alert by its UUID; its ALT number finds it too.
	byID, err := repo.Get(ctx, items[0].ID)
	if err != nil || byID == nil || byID.Number != numbers[2] || byID.ID != items[0].ID {
		t.Fatalf("Get(uuid) = %+v, %v; want %s", byID, err, numbers[2])
	}
	if missing, err := repo.Get(ctx, "00000000-0000-4000-8000-000000000000"); err != nil || missing != nil {
		t.Fatalf("Get(unknown uuid) = %+v, %v; want nil", missing, err)
	}
	if missing, err := repo.Get(ctx, "not-an-alert"); err != nil || missing != nil {
		t.Fatalf("Get(not-an-alert) = %+v, %v; want nil for an unknown id", missing, err)
	}

	facets, err := repo.Facets(ctx, seen.Add(-time.Hour), 200)
	if err != nil || !slices.Contains(facets.Environments, "staging") || !slices.Contains(facets.Services, "it-alert-sre-svc") || !slices.Contains(facets.Sources, "Prometheus") {
		t.Fatalf("Facets = %+v, %v; want the stored environments, services and sources", facets, err)
	}
}
