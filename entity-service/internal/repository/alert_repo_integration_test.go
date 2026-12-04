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
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Runs against a database with migrations 0306, 0308, 0309, 0315, 0316, 0317 and 100029 (alert) applied, and only when
// ENTITY_TEST_DATABASE_URL is set. Every alert row it writes has a delivery id starting it-alert- and is removed again.

func newAlertIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("ENTITY_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	// Row-level security hides the table from anyone but the system identity, so cleanup runs as it too.
	clean := func() {
		if _, err := NewScoped(pool).Exec(WithSystemIdentity(ctx), `DELETE FROM alert WHERE delivery_id LIKE 'it-alert-%'`); err != nil {
			t.Fatalf("clean: %v", err)
		}
	}
	clean()
	t.Cleanup(clean)
	return pool
}

func integrationAlert(deliveryID, metric string) domain.NewAlert {
	return domain.NewAlert{
		Alert:      json.RawMessage(`{"source":"Prometheus","service":"svc-it","metric_name":"` + metric + `","environment":"prod","unique_identifier":"u-it","severity":"critical"}`),
		Tier:       domain.AlertTierPriority,
		DeliveryID: deliveryID,
		RawBody:    []byte(`{"status":"firing"}`),
		ReceivedOn: time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC),
	}
}

func TestAlertRepositoryIntegration_StoresEveryAlertWithItsBody(t *testing.T) {
	pool := newAlertIntegrationPool(t)
	repo := NewAlertRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())

	withNUL := integrationAlert("it-alert-1", "mem")
	withNUL.RawBody = []byte("x\x00y")
	published, stored, err := repo.StoreAlerts(ctx, "it-alert-1", []domain.NewAlert{integrationAlert("it-alert-1", "cpu"), withNUL})
	if err != nil || !stored || len(published) != 2 {
		t.Fatalf("StoreAlerts = %d alerts, stored %v, %v; want 2 stored", len(published), stored, err)
	}
	for i, a := range published {
		if len(a.ID) != len("ALT000000000") || !strings.HasPrefix(a.ID, "ALT") || (i > 0 && a.ID <= published[i-1].ID) || a.DeliveryID != "it-alert-1" {
			t.Fatalf("published = %+v, want ALT numbers, ascending, with the delivery id", published)
		}
	}

	rows, err := NewScoped(pool).Query(ctx, `SELECT number, metric_name, severity, tier, raw_body FROM alert WHERE delivery_id = 'it-alert-1' ORDER BY number`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var number, metric, severity, tier string
		var raw []byte
		if err := rows.Scan(&number, &metric, &severity, &tier, &raw); err != nil {
			t.Fatal(err)
		}
		got = append(got, number+" "+metric+" "+severity+" "+tier+" "+string(raw))
	}
	want := []string{published[0].ID + ` cpu critical priority {"status":"firing"}`, published[1].ID + " mem critical priority x\x00y"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want every alert with its fields and its own raw body (NUL kept): %q", got, want)
	}
}

// A redelivered message is found by its delivery id: nothing is stored again, and the stored alerts come back to decide again.
func TestAlertRepositoryIntegration_RedeliveredMessageStoresNothingNew(t *testing.T) {
	pool := newAlertIntegrationPool(t)
	repo := NewAlertRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	first, stored, err := repo.StoreAlerts(ctx, "it-alert-10", []domain.NewAlert{integrationAlert("it-alert-10", "cpu"), integrationAlert("it-alert-10", "mem")})
	if err != nil || !stored {
		t.Fatalf("StoreAlerts = %v, stored %v", err, stored)
	}
	// The redelivery carries different alerts: what comes back is what the first delivery stored, not the retry's input.
	again, stored, err := repo.StoreAlerts(ctx, "it-alert-10", []domain.NewAlert{integrationAlert("it-alert-10", "disk"), integrationAlert("it-alert-10", "net")})
	if err != nil || stored || len(again) != 2 {
		t.Fatalf("redelivery = %d alerts, stored %v, %v; want the 2 stored alerts back and nothing new", len(again), stored, err)
	}
	for i, wantMetric := range []string{"cpu", "mem"} {
		var a map[string]any
		if err := json.Unmarshal(again[i].Alert, &a); err != nil {
			t.Fatal(err)
		}
		if again[i].ID != first[i].ID || a["metric_name"] != wantMetric || string(again[i].RawBody) != `{"status":"firing"}` || again[i].DeliveryID != "it-alert-10" {
			t.Fatalf("redelivered alert %d = %+v (%v), want the stored %s alert %s", i, again[i], a, wantMetric, first[i].ID)
		}
	}
	var n int
	if err := NewScoped(pool).QueryRow(ctx, `SELECT count(*) FROM alert WHERE delivery_id = 'it-alert-10'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows = %d (%v), want 2", n, err)
	}
}

// A field the source sent none of is stored NULL, and comes back empty.
func TestAlertRepositoryIntegration_StoresAMissingFieldAsNull(t *testing.T) {
	pool := newAlertIntegrationPool(t)
	repo := NewAlertRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	bare := integrationAlert("it-alert-40", "cpu")
	bare.Alert = json.RawMessage(`{"metric_name":"cpu"}`)
	if _, _, err := repo.StoreAlerts(ctx, "it-alert-40", []domain.NewAlert{bare}); err != nil {
		t.Fatal(err)
	}
	var nulls int
	if err := NewScoped(pool).QueryRow(ctx, `SELECT num_nulls(source, service, environment, alert_identifier) FROM alert WHERE delivery_id = 'it-alert-40'`).Scan(&nulls); err != nil || nulls != 4 {
		t.Fatalf("NULL fields = %d (%v), want source, service, environment and alert identifier NULL", nulls, err)
	}
	again, stored, err := repo.StoreAlerts(ctx, "it-alert-40", []domain.NewAlert{bare})
	if err != nil || stored || len(again) != 1 {
		t.Fatalf("redelivery = %d alerts, stored %v, %v", len(again), stored, err)
	}
	var a map[string]any
	if err := json.Unmarshal(again[0].Alert, &a); err != nil || a["source"] != "" || a["metric_name"] != "cpu" {
		t.Fatalf("read back %v (%v), want the NULL fields empty", a, err)
	}
}

func TestAlertRepositoryIntegration_RefusesAnUnknownTier(t *testing.T) {
	pool := newAlertIntegrationPool(t)
	badTier := integrationAlert("it-alert-21", "cpu")
	badTier.Tier = "urgent"
	if _, _, err := NewAlertRepository(NewScoped(pool)).StoreAlerts(WithSystemIdentity(context.Background()), "it-alert-21", []domain.NewAlert{badTier}); err == nil {
		t.Fatal("an unknown tier was stored")
	}
}

func TestAlertRepositoryIntegration_NotVisibleWithoutInternalIdentity(t *testing.T) {
	pool := newAlertIntegrationPool(t)
	ctx := context.Background()
	var bypass bool
	if err := pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass); err != nil {
		t.Fatal(err)
	}
	if bypass {
		t.Skip("ENTITY_TEST_DATABASE_URL connects as a role that bypasses row-level security; use an ordinary role to run this test")
	}
	if _, _, err := NewAlertRepository(NewScoped(pool)).StoreAlerts(WithSystemIdentity(ctx), "it-alert-30", []domain.NewAlert{integrationAlert("it-alert-30", "cpu")}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM alert WHERE delivery_id LIKE 'it-alert-%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows visible without the internal identity = %d (%v), want 0", n, err)
	}
}
