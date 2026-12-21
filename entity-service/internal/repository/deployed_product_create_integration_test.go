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

// DeployedProductRepository.CreateDeployedProduct, the plain PostgreSQL
// create, against a real database with all migrations applied: the number
// comes from the IBITM series and lands past every IBITM number already
// stored even when the sequence was never seeded, the deployment must belong
// to the project and the version to the product, and a customer can create
// only in their own project. Reuses the deployment RLS fixture. Skipped
// without CASE_STATS_TEST_DSN (a login that does not bypass row-level
// security).
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run DeployedProductCreate

package repository_test

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	dpcVersionID      = "a6000000-0000-0000-0000-000000000001" // a version of depProductID
	dpcOtherProductID = "a4000000-0000-0000-0000-000000000002"
	dpcOtherVersionID = "a6000000-0000-0000-0000-000000000002" // a version of dpcOtherProductID
	dpcSyncedDPID     = "a5000000-0000-0000-0000-0000000000c1"
	dpcSyncedNumber   = 9999990                                // far above anything a real database holds
	dpcInternalAppID  = "a4000000-0000-0000-0000-000000000003" // an INTERNAL_APP product
	dpcServiceID      = "a4000000-0000-0000-0000-000000000004" // a SERVICE (cloud) product with no version
	dpcServiceVerID   = "a6000000-0000-0000-0000-000000000003" // a version of dpcServiceID
	dpcActor          = "dpc-actor@test.local"
	dpcCollider       = "dpc-collider@test.local" // rows that take a number between advance and insert
)

var ibitmNumber = regexp.MustCompile(`^IBITM([0-9]{7,})$`)

func TestDeployedProductCreateIntegration(t *testing.T) {
	pool := caseStatsPool(t)
	seedDeploymentRLSFixture(t, pool)
	sys := repository.WithSystemIdentity(context.Background())
	scoped := repository.NewScoped(pool)
	repo := repository.NewDeployedProductRepository(scoped)
	now := time.Now().UTC()

	cleanup := func() {
		_, _ = scoped.Exec(sys, `DELETE FROM deployed_product WHERE created_by IN ($1, $2, $3)`, depCreatedBy, dpcActor, dpcCollider)
		_, _ = pool.Exec(sys, `UPDATE project SET project_type_id = NULL WHERE id = $1`, depProjectOne)
		_, _ = pool.Exec(sys, `DELETE FROM project_type WHERE created_by = 'dpc-test'`)
		_, _ = pool.Exec(sys, `DELETE FROM product_version WHERE id IN ($1, $2, $3)`, dpcVersionID, dpcOtherVersionID, dpcServiceVerID)
		_, _ = pool.Exec(sys, `DELETE FROM product WHERE id IN ($1, $2, $3)`, dpcOtherProductID, dpcInternalAppID, dpcServiceID)
	}
	// Registered before the fixture's own cleanup runs (LIFO), so the rows
	// referencing the fixture's product and deployments go first.
	t.Cleanup(cleanup)
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(sys, sql, args...); err != nil {
			t.Fatalf("seed (%.80s): %v", sql, err)
		}
	}
	mustExec(`INSERT INTO product (id, created_on, updated_on, created_by, updated_by, manufacturer, category, name)
		VALUES ($1, $2, $2, 'test', 'test', 'WSO2', 'SOFTWARE', 'DPC Other Product')`, dpcOtherProductID, now)
	mustExec(`INSERT INTO product (id, created_on, updated_on, created_by, updated_by, manufacturer, category, name)
		VALUES ($1, $2, $2, 'test', 'test', 'WSO2', 'INTERNAL_APP', 'DPC Internal App')`, dpcInternalAppID, now)
	mustExec(`INSERT INTO product (id, created_on, updated_on, created_by, updated_by, manufacturer, category, name)
		VALUES ($1, $2, $2, 'test', 'test', 'WSO2', 'SERVICE', 'DPC Cloud Service')`, dpcServiceID, now)
	mustExec(`INSERT INTO product_version (id, created_on, updated_on, created_by, updated_by, version, product_id)
		VALUES ($1, $2, $2, 'test', 'test', 'dpc-svc-1', $3)`, dpcServiceVerID, now, dpcServiceID)
	mustExec(`INSERT INTO product_version (id, created_on, updated_on, created_by, updated_by, version, product_id)
		VALUES ($1, $2, $2, 'test', 'test', 'dpc-1.0', $3)`, dpcVersionID, now, depProductID)
	mustExec(`INSERT INTO product_version (id, created_on, updated_on, created_by, updated_by, version, product_id)
		VALUES ($1, $2, $2, 'test', 'test', 'dpc-2.0', $3)`, dpcOtherVersionID, now, dpcOtherProductID)
	// A deployed product synced from ServiceNow, holding a high IBITM number.
	if _, err := scoped.Exec(sys, `INSERT INTO deployed_product (id, created_on, updated_on, created_by, updated_by, number, active, project_id, deployment_id, product_id, version_id)
		VALUES ($1, $2, $2, $3, $3, $4, TRUE, $5, $6, $7, $8)`,
		dpcSyncedDPID, now, depCreatedBy, "IBITM"+strconv.Itoa(dpcSyncedNumber), depProjectOne, depDeployOne, depProductID, dpcVersionID); err != nil {
		t.Fatalf("seed synced deployed product: %v", err)
	}
	// The sequence as it is before the cutover seed: never advanced.
	mustExec(`SELECT setval('ibitm_number_seq', 1, false)`)

	member := depCtx(repository.SearchScope{ViewerEmail: depMemberOne})
	internal := depCtx(repository.SearchScope{Unrestricted: true})
	cores := 4
	category := "MS"
	req := func(project, deployment, product, version string) domain.CreateDeployedProductRequest {
		return domain.CreateDeployedProductRequest{ProjectID: project, DeploymentID: deployment, ProductID: product, VersionID: version, Cores: &cores, Category: &category}
	}
	numberOf := func(t *testing.T, id string) int {
		t.Helper()
		var number string
		if err := scoped.QueryRow(sys, `SELECT number FROM deployed_product WHERE id = $1`, id).Scan(&number); err != nil {
			t.Fatalf("read number: %v", err)
		}
		m := ibitmNumber.FindStringSubmatch(number)
		if m == nil {
			t.Fatalf("number %q is not IBITM + 7 digits", number)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}

	t.Run("numbered past every stored IBITM number with an unseeded sequence", func(t *testing.T) {
		created, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, depProductID, dpcVersionID), dpcActor)
		if err != nil {
			t.Fatalf("CreateDeployedProduct: %v", err)
		}
		if got := numberOf(t, created.ID); got != dpcSyncedNumber+1 {
			t.Errorf("number = IBITM%07d, want IBITM%07d", got, dpcSyncedNumber+1)
		}
		if created.CreatedBy != dpcActor {
			t.Errorf("createdBy = %q, want %q", created.CreatedBy, dpcActor)
		}
		var cores int
		var category, project string
		if err := scoped.QueryRow(sys, `SELECT core_count, product_category::text, project_id::text FROM deployed_product WHERE id = $1`, created.ID).Scan(&cores, &category, &project); err != nil {
			t.Fatalf("read row: %v", err)
		}
		if cores != 4 || category != "MS" || project != depProjectOne {
			t.Errorf("row = cores %d, category %s, project %s", cores, category, project)
		}
	})

	t.Run("a second create takes the next number", func(t *testing.T) {
		created, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, depProductID, dpcVersionID), dpcActor)
		if err != nil {
			t.Fatalf("CreateDeployedProduct: %v", err)
		}
		if got := numberOf(t, created.ID); got != dpcSyncedNumber+2 {
			t.Errorf("number = IBITM%07d, want IBITM%07d", got, dpcSyncedNumber+2)
		}
	})

	t.Run("an internal project takes an INTERNAL_APP product without a version and refuses software", func(t *testing.T) {
		if _, err := pool.Exec(sys, `UPDATE account SET is_internal = TRUE WHERE id = (SELECT account_id FROM project WHERE id = $1)`, depProjectOne); err != nil {
			t.Fatalf("mark project internal: %v", err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(sys, `UPDATE account SET is_internal = FALSE WHERE id = (SELECT account_id FROM project WHERE id = $1)`, depProjectOne)
		})
		created, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, dpcInternalAppID, ""), dpcActor)
		if err != nil {
			t.Fatalf("CreateDeployedProduct(INTERNAL_APP): %v", err)
		}
		var version *string
		if err := scoped.QueryRow(sys, `SELECT version_id::text FROM deployed_product WHERE id = $1`, created.ID).Scan(&version); err != nil {
			t.Fatalf("read row: %v", err)
		}
		if version != nil {
			t.Errorf("version_id = %q, want NULL", *version)
		}
		_, err = repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, depProductID, dpcVersionID), dpcActor)
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("software in an internal project: err = %v, want a validation error", err)
		}
	})

	createdByActor := func(t *testing.T) int {
		t.Helper()
		var n int
		if err := scoped.QueryRow(sys, `SELECT count(*) FROM deployed_product WHERE created_by = $1`, dpcActor).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}

	t.Run("a customer creates in their own project", func(t *testing.T) {
		if _, err := repo.CreateDeployedProduct(member, req(depProjectOne, depDeployOne, depProductID, dpcVersionID), dpcActor); err != nil {
			t.Fatalf("CreateDeployedProduct as a member: %v", err)
		}
	})

	refused := map[string]struct {
		ctx context.Context
		req domain.CreateDeployedProductRequest
	}{
		"deployment of another project (internal caller)": {internal, req(depProjectOne, depDeployTwo, depProductID, dpcVersionID)},
		"version of another product":                      {internal, req(depProjectOne, depDeployOne, depProductID, dpcOtherVersionID)},
		"deployment that does not exist":                  {internal, req(depProjectOne, "a3000000-0000-0000-0000-0000000000ff", depProductID, dpcVersionID)},
		"INTERNAL_APP product in an ordinary project":     {internal, req(depProjectOne, depDeployOne, dpcInternalAppID, "")},
		"software product without a version":              {internal, req(depProjectOne, depDeployOne, depProductID, "")},
		"customer, another project's deployment":          {member, req(depProjectTwo, depDeployTwo, depProductID, dpcVersionID)},
	}
	for name, c := range refused {
		t.Run("refused: "+name, func(t *testing.T) {
			var before int
			_ = scoped.QueryRow(sys, `SELECT count(*) FROM deployed_product WHERE created_by = $1`, dpcActor).Scan(&before)
			_, err := repo.CreateDeployedProduct(c.ctx, c.req, dpcActor)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("want a ValidationError, got %v", err)
			}
			var after int
			_ = scoped.QueryRow(sys, `SELECT count(*) FROM deployed_product WHERE created_by = $1`, dpcActor).Scan(&after)
			if after != before {
				t.Errorf("a refused create wrote a row")
			}
		})
	}

	// takeNextNumber commits, from another connection, a deployed product that
	// holds the number the create's insert is about to draw: what a sync still
	// running would do between the sequence advance and the insert.
	takeNextNumber := func(t *testing.T) int {
		t.Helper()
		var next int
		if err := scoped.QueryRow(sys, `SELECT CASE WHEN is_called THEN last_value + 1 ELSE last_value END FROM ibitm_number_seq`).Scan(&next); err != nil {
			t.Fatalf("read ibitm_number_seq: %v", err)
		}
		if _, err := scoped.Exec(sys, `INSERT INTO deployed_product (id, created_on, updated_on, created_by, updated_by, number, active, project_id, deployment_id, product_id, version_id)
			VALUES (gen_random_uuid(), NOW(), NOW(), $1, $1, 'IBITM' || lpad($2::bigint::text, 7, '0'), TRUE, $3, $4, $5, $6)`,
			dpcCollider, next, depProjectOne, depDeployOne, depProductID, dpcVersionID); err != nil {
			t.Fatalf("take number %d: %v", next, err)
		}
		return next
	}

	t.Run("a number taken before the insert is retried once and succeeds", func(t *testing.T) {
		calls, taken := 0, 0
		t.Cleanup(repository.SetBeforeDeployedProductInsert(func(context.Context) {
			calls++
			if calls == 1 {
				taken = takeNextNumber(t)
			}
		}))
		created, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, depProductID, dpcVersionID), dpcActor)
		if err != nil {
			t.Fatalf("CreateDeployedProduct: %v", err)
		}
		if calls != 2 {
			t.Errorf("insert attempts = %d, want 2 (one collision, one retry)", calls)
		}
		if got := numberOf(t, created.ID); got != taken+1 {
			t.Errorf("number = IBITM%07d, want IBITM%07d (past the number taken in between)", got, taken+1)
		}
	})

	t.Run("a number taken before both attempts is a 409 and writes nothing", func(t *testing.T) {
		calls := 0
		t.Cleanup(repository.SetBeforeDeployedProductInsert(func(context.Context) {
			calls++
			takeNextNumber(t)
		}))
		before := createdByActor(t)
		_, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, depProductID, dpcVersionID), dpcActor)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) {
			t.Fatalf("want a ConflictError, got %v", err)
		}
		if calls != 2 {
			t.Errorf("insert attempts = %d, want 2 (no retry after the second collision)", calls)
		}
		if after := createdByActor(t); after != before {
			t.Errorf("a refused create wrote %d row(s)", after-before)
		}
	})

	// The cloud-project cases come last: each successful create takes a number,
	// and the collision cases above assume the series is still short of the
	// point where IBITM numbers gain a digit.
	// setProjectType points the fixture project at the project_type of this name,
	// creating the row when the database has none (a migrated database has no
	// "Cloud Support": those type rows come from synced reference data).
	setProjectType := func(t *testing.T, name string) {
		t.Helper()
		mustExec(`INSERT INTO project_type (id, created_on, updated_on, created_by, updated_by, name, description, is_active)
			VALUES (gen_random_uuid(), $1, $1, 'dpc-test', 'dpc-test', $2, 'test', TRUE) ON CONFLICT (name) DO NOTHING`, now, name)
		mustExec(`UPDATE project SET project_type_id = (SELECT id FROM project_type WHERE name = $1) WHERE id = $2`, name, depProjectOne)
	}
	versionOf := func(t *testing.T, id string) *string {
		t.Helper()
		var v *string
		if err := scoped.QueryRow(sys, `SELECT version_id::text FROM deployed_product WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatalf("read row: %v", err)
		}
		return v
	}

	for _, typeName := range []string{"Cloud Support", "Cloud Evaluation Support"} {
		t.Run("a "+typeName+" project takes a SERVICE product without a version", func(t *testing.T) {
			setProjectType(t, typeName)
			created, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, dpcServiceID, ""), dpcActor)
			if err != nil {
				t.Fatalf("CreateDeployedProduct(SERVICE, no version): %v", err)
			}
			if v := versionOf(t, created.ID); v != nil {
				t.Errorf("version_id = %q, want NULL", *v)
			}
			// A version of the product is still accepted, as before.
			created, err = repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, dpcServiceID, dpcServiceVerID), dpcActor)
			if err != nil {
				t.Fatalf("CreateDeployedProduct(SERVICE, its version): %v", err)
			}
			if v := versionOf(t, created.ID); v == nil || *v != dpcServiceVerID {
				t.Errorf("version_id = %v, want %s", v, dpcServiceVerID)
			}
			// A version of another product is not.
			_, err = repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, dpcServiceID, dpcVersionID), dpcActor)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("SERVICE with another product's version: err = %v, want a validation error", err)
			}
			// Software still needs its version here.
			_, err = repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, depProductID, ""), dpcActor)
			if !errors.As(err, &ve) {
				t.Errorf("software without a version in a cloud project: err = %v, want a validation error", err)
			}
		})
	}

	t.Run("a project of another type still needs a version for a SERVICE product", func(t *testing.T) {
		setProjectType(t, "Managed Cloud Subscription")
		before := createdByActor(t)
		_, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, dpcServiceID, ""), dpcActor)
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("SERVICE without a version in another type: err = %v, want a validation error", err)
		}
		// With its version it is accepted, as before this rule.
		if _, err := repo.CreateDeployedProduct(internal, req(depProjectOne, depDeployOne, dpcServiceID, dpcServiceVerID), dpcActor); err != nil {
			t.Fatalf("SERVICE with its version in another type: %v", err)
		}
		if after := createdByActor(t); after != before+1 {
			t.Errorf("rows written = %d, want 1", after-before)
		}
	})
}
