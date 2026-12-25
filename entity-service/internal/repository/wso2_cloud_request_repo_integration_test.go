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

// This is an integration test: it applies migrations 0311 and 0312 (with 0180's number series) in a private schema and runs
// WSO2CloudRequestRepository against it. Skipped without a DSN:
//
//	WSO2_CLOUD_REQUEST_TEST_DSN=postgres://... go test ./internal/repository/ -run WSO2CloudRequest

package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func wso2CloudRequestTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("WSO2_CLOUD_REQUEST_TEST_DSN")
	if dsn == "" {
		t.Skip("WSO2_CLOUD_REQUEST_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("wcr_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect to schema: %v", err)
	}
	t.Cleanup(pool.Close)

	// 0180's number_series table and next_series_number function, which 0311's number default needs.
	numbering, err := os.ReadFile("../../migrations/0180_native_number_series.sql")
	if err != nil {
		t.Fatalf("read 0180: %v", err)
	}
	for _, part := range []struct{ from, to string }{
		{"CREATE TABLE number_series (", ");"},
		{"CREATE OR REPLACE FUNCTION next_series_number(", "$$ LANGUAGE plpgsql;"},
	} {
		sql := string(numbering)
		start := strings.Index(sql, part.from)
		if start < 0 {
			t.Fatalf("0180 has no %q", part.from)
		}
		end := strings.Index(sql[start:], part.to)
		if end < 0 {
			t.Fatalf("0180 has no end for %q", part.from)
		}
		if _, err := pool.Exec(ctx, sql[start:start+end+len(part.to)]); err != nil {
			t.Fatalf("apply 0180 part %q: %v", part.from, err)
		}
	}
	for _, name := range []string{"0311_wso2_cloud_request.sql", "0312_wso2_cloud_request_salesforce.sql", "0313_wso2_cloud_request_ai_credit_limit.sql", "0314_wso2_cloud_request_drop_target_label.sql", "0325_wso2_cloud_request_audit.sql", "0390_wso2_cloud_request_project_pending.sql"} {
		migration, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		// Twice: each migration must be safe to re-run.
		for i := 0; i < 2; i++ {
			if _, err := pool.Exec(ctx, string(migration)); err != nil {
				t.Fatalf("apply %s (run %d): %v", name, i+1, err)
			}
		}
	}
	return pool
}

// wantCheckViolation fails unless err is the named CHECK constraint refusing a row (SQLSTATE 23514), so a broken
// setup or another error cannot pass for the schema's refusal.
func wantCheckViolation(t *testing.T, what string, err error, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != constraint {
		t.Errorf("%s: got %v, want CHECK %s", what, err, constraint)
	}
}

func TestWSO2CloudRequestIntegration_Lifecycle(t *testing.T) {
	pool := wso2CloudRequestTestPool(t)
	repo := repository.NewWSO2CloudRequestRepository(pool)
	ctx := context.Background()

	product, sub, plan, prevPlan := "identity", "sub-1", "enterprise-identity", "payg-identity"
	upgradeReq := domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: "org-1",
		Product: &product, SubscriptionID: &sub, PlanCode: &plan,
	}
	full := upgradeReq
	full.PreviousPlanCode = &prevPlan
	upgrade, err := repo.Create(ctx, "engineer@wso2.com", full)
	if err != nil {
		t.Fatalf("create upgrade: %v", err)
	}
	if upgrade.Number != "WCR0000001" || upgrade.Status != domain.WSO2CloudRequestPending || upgrade.RequestedBy != "engineer@wso2.com" {
		t.Fatalf("created %+v", upgrade)
	}
	if *upgrade.Product != product || *upgrade.SubscriptionID != sub || *upgrade.PlanCode != plan || *upgrade.PreviousPlanCode != prevPlan ||
		upgrade.BillingAccountID != nil {
		t.Fatalf("upgrade fields %+v", upgrade)
	}

	// The billing account is set once: a second write (same or different id) changes nothing.
	withAccount, err := repo.SetBillingAccount(ctx, upgrade.ID, "ba-1")
	if err != nil || withAccount == nil || *withAccount.BillingAccountID != "ba-1" {
		t.Fatalf("set billing account: %v / %v", withAccount, err)
	}
	if again, err := repo.SetBillingAccount(ctx, upgrade.ID, "ba-2"); err != nil || again != nil {
		t.Fatalf("second billing account write: %v / %v", again, err)
	}

	// One pending request per type and target.
	_, err = repo.Create(ctx, "other@wso2.com", upgradeReq)
	var conflict *apierror.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("second pending upgrade: got %v, want ConflictError", err)
	}

	reason := "Customer reported a compromised account"
	lock, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestLockUser, TargetID: "scim-1", Reason: &reason,
	})
	if err != nil {
		t.Fatalf("create lock: %v", err)
	}
	if lock.Number <= upgrade.Number || lock.PlanCode != nil || lock.SubscriptionID != nil {
		t.Fatalf("lock %+v", lock)
	}
	// A billing account belongs to an upgrade only.
	if got, err := repo.SetBillingAccount(ctx, lock.ID, "ba-3"); err != nil || got != nil {
		t.Fatalf("billing account on a lock: %v / %v", got, err)
	}

	// The database refuses a plan on a non-upgrade, and an upgrade without one, even if the service were bypassed.
	_, err = repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestDeleteUser, TargetID: "scim-2", PlanCode: &plan, SubscriptionID: &sub,
	})
	wantCheckViolation(t, "delete_user with a plan", err, "wso2_cloud_request_upgrade_has_plan")
	// Only one of the two upgrade fields on a non-upgrade is refused too.
	_, err = repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestDeleteUser, TargetID: "scim-2", PlanCode: &plan,
	})
	wantCheckViolation(t, "delete_user with a plan code only", err, "wso2_cloud_request_upgrade_has_plan")
	_, err = repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: "org-9", SubscriptionID: &sub,
	})
	wantCheckViolation(t, "upgrade without a plan", err, "wso2_cloud_request_upgrade_has_plan")
	// A decision records who and when, both or neither.
	_, err = pool.Exec(ctx, `INSERT INTO wso2_cloud_request (type, target_id, requested_by, status, resolved_by)
		VALUES ('unlock_user', 'u-9', 'e@wso2.com', 'rejected', 'a@wso2.com')`)
	wantCheckViolation(t, "rejected with no resolved_on", err, "wso2_cloud_request_resolution_matches_status")

	// Resolve once; a second resolve finds nothing pending.
	remark := "No Enterprise contract yet"
	rejected, err := repo.Resolve(ctx, upgrade.ID, domain.WSO2CloudRequestRejected, "approver@wso2.com", &remark)
	if err != nil || rejected == nil {
		t.Fatalf("resolve: %v / %v", rejected, err)
	}
	if rejected.Status != domain.WSO2CloudRequestRejected || rejected.ResolvedBy == nil || *rejected.ResolvedBy != "approver@wso2.com" ||
		rejected.ResolvedOn == nil || rejected.Remark == nil || *rejected.Remark != remark {
		t.Fatalf("rejected %+v", rejected)
	}
	again, err := repo.Resolve(ctx, upgrade.ID, domain.WSO2CloudRequestApproved, "approver@wso2.com", nil)
	if err != nil || again != nil {
		t.Fatalf("second resolve: %v / %v", again, err)
	}

	if got, err := repo.SetBillingAccount(ctx, upgrade.ID, "ba-1"); err != nil || got != nil {
		t.Fatalf("billing account on a resolved request: %v / %v", got, err)
	}

	// Once resolved, the same target can be asked about again.
	if _, err := repo.Create(ctx, "engineer@wso2.com", upgradeReq); err != nil {
		t.Fatalf("new upgrade after the first was resolved: %v", err)
	}

	// Search: by status, by type, by requester (any case), newest first, with a total.
	page, total, err := repo.Search(ctx, domain.SearchWSO2CloudRequestsRequest{
		Filters:    domain.SearchWSO2CloudRequestsFilters{Statuses: []domain.WSO2CloudRequestStatus{domain.WSO2CloudRequestPending}},
		Pagination: domain.Pagination{Limit: 10},
	})
	if err != nil || total != 2 || len(page) != 2 || page[0].Number <= page[1].Number {
		t.Fatalf("pending search: total %d, %d rows, err %v, first %+v", total, len(page), err, page)
	}
	requester := "ENGINEER@wso2.com"
	page, total, err = repo.Search(ctx, domain.SearchWSO2CloudRequestsRequest{
		Filters:    domain.SearchWSO2CloudRequestsFilters{RequestedBy: &requester, Types: []domain.WSO2CloudRequestType{domain.WSO2CloudRequestLockUser}},
		Pagination: domain.Pagination{Limit: 10},
	})
	if err != nil || total != 1 || page[0].ID != lock.ID {
		t.Fatalf("requester+type search: total %d, err %v", total, err)
	}
	page, total, err = repo.Search(ctx, domain.SearchWSO2CloudRequestsRequest{Pagination: domain.Pagination{Limit: 1, Offset: 1}})
	if err != nil || total != 3 || len(page) != 1 {
		t.Fatalf("paged search: total %d, %d rows, err %v", total, len(page), err)
	}

	// Cancel: only a pending request is deleted.
	if ok, err := repo.Delete(ctx, upgrade.ID); err != nil || ok {
		t.Fatalf("delete resolved: %v / %v", ok, err)
	}
	if ok, err := repo.Delete(ctx, lock.ID); err != nil || !ok {
		t.Fatalf("delete pending: %v / %v", ok, err)
	}
	var notFound *apierror.NotFoundError
	if _, err := repo.Get(ctx, lock.ID); !errors.As(err, &notFound) {
		t.Fatalf("deleted request: got %v, want NotFoundError", err)
	}

	// A cancelled request's number is not given out again (numbers can have gaps: the refused insert above took one).
	next, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestLockUser, TargetID: "scim-1", Reason: &reason,
	})
	if err != nil || next.Number <= lock.Number {
		t.Fatalf("next number %q after %q: %v", next.Number, lock.Number, err)
	}
}

func TestWSO2CloudRequestIntegration_SalesforceLink(t *testing.T) {
	pool := wso2CloudRequestTestPool(t)
	repo := repository.NewWSO2CloudRequestRepository(pool)
	ctx := context.Background()

	product, sub, plan := "identity", "sub-1", "enterprise-identity"
	customer, internal := domain.WSO2CloudUpgradeCustomer, domain.WSO2CloudUpgradeInternal
	account, project, region := "001000000000001AAA", "a0P000000000001AAA", "eu"
	req := domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: "org-1",
		Product: &product, SubscriptionID: &sub, PlanCode: &plan,
		UpgradeKind: &customer, SalesforceAccountID: &account, SalesforceProjectID: &project, Region: &region,
	}
	up, err := repo.Create(ctx, "engineer@wso2.com", req)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if *up.UpgradeKind != customer || *up.SalesforceAccountID != account || *up.SalesforceProjectID != project ||
		*up.Region != region || up.SalesforceLinkStatus != nil {
		t.Fatalf("created %+v", up)
	}

	// A pending request is never linked.
	if got, err := repo.SetSalesforceLink(ctx, up.ID, domain.WSO2CloudSalesforceLinked, nil); err != nil || got != nil {
		t.Fatalf("link while pending: %v / %v", got, err)
	}
	approveClaimed(t, repo, up.ID)
	reason := "Salesforce could not be reached. Retry later."
	failed, err := repo.SetSalesforceLink(ctx, up.ID, domain.WSO2CloudSalesforceFailed, &reason)
	if err != nil || failed == nil || *failed.SalesforceLinkStatus != domain.WSO2CloudSalesforceFailed ||
		*failed.SalesforceLinkError != reason || failed.SalesforceLinkedOn != nil {
		t.Fatalf("failed link: %+v / %v", failed, err)
	}
	linked, err := repo.SetSalesforceLink(ctx, up.ID, domain.WSO2CloudSalesforceLinked, nil)
	if err != nil || linked == nil || *linked.SalesforceLinkStatus != domain.WSO2CloudSalesforceLinked ||
		linked.SalesforceLinkError != nil || linked.SalesforceLinkedOn == nil {
		t.Fatalf("linked: %+v / %v", linked, err)
	}
	// A late failure does not overwrite a recorded link.
	if got, err := repo.SetSalesforceLink(ctx, up.ID, domain.WSO2CloudSalesforceFailed, &reason); err != nil || got != nil {
		t.Fatalf("failure after a link: %+v / %v", got, err)
	}

	// An internal upgrade has a region, no account, and is never linked.
	usRegion := "us"
	internalReq := req
	internalReq.TargetID, internalReq.UpgradeKind, internalReq.SalesforceAccountID, internalReq.SalesforceProjectID, internalReq.Region =
		"org-2", &internal, nil, nil, &usRegion
	in, err := repo.Create(ctx, "engineer@wso2.com", internalReq)
	if err != nil {
		t.Fatalf("create internal: %v", err)
	}
	if in.Region == nil || *in.Region != "us" {
		t.Fatalf("internal upgrade region: %v", in.Region)
	}
	approveClaimed(t, repo, in.ID)
	if got, err := repo.SetSalesforceLink(ctx, in.ID, domain.WSO2CloudSalesforceLinked, nil); err != nil || got != nil {
		t.Fatalf("link internal: %v / %v", got, err)
	}

	// The table refuses a customer upgrade without an account, and an account on an internal one.
	for name, c := range map[string]struct{ constraint, sql string }{
		"customer without an account": {"wso2_cloud_request_upgrade_salesforce_fields", `INSERT INTO wso2_cloud_request (type, target_id, subscription_id, plan_code, requested_by, upgrade_kind, region)
			VALUES ('upgrade_organization', 'org-3', 's', 'p', 'e@wso2.com', 'customer', 'eu')`},
		"internal with an account": {"wso2_cloud_request_upgrade_salesforce_fields", `INSERT INTO wso2_cloud_request (type, target_id, subscription_id, plan_code, requested_by, upgrade_kind, sf_account_id)
			VALUES ('upgrade_organization', 'org-4', 's', 'p', 'e@wso2.com', 'internal', '001000000000001AAA')`},
		"project on an internal upgrade": {"wso2_cloud_request_project_on_customer", `INSERT INTO wso2_cloud_request (type, target_id, subscription_id, plan_code, requested_by, upgrade_kind, region, sf_project_id)
			VALUES ('upgrade_organization', 'org-8', 's', 'p', 'e@wso2.com', 'internal', 'us', 'a0P000000000001AAA')`},
		"project on an upgrade with no kind": {"wso2_cloud_request_project_on_customer", `INSERT INTO wso2_cloud_request (type, target_id, subscription_id, plan_code, requested_by, sf_project_id)
			VALUES ('upgrade_organization', 'org-9', 's', 'p', 'e@wso2.com', 'a0P000000000001AAA')`},
		"kind on a lock": {"wso2_cloud_request_upgrade_kind_check", `INSERT INTO wso2_cloud_request (type, target_id, reason, requested_by, upgrade_kind)
			VALUES ('lock_user', 'u-1', 'r', 'e@wso2.com', 'internal')`},
		"customer without a region": {"wso2_cloud_request_upgrade_salesforce_fields", `INSERT INTO wso2_cloud_request (type, target_id, subscription_id, plan_code, requested_by, upgrade_kind, sf_account_id)
			VALUES ('upgrade_organization', 'org-5', 's', 'p', 'e@wso2.com', 'customer', '001000000000001AAA')`},
		"region on an upgrade with no kind": {"wso2_cloud_request_upgrade_salesforce_fields", `INSERT INTO wso2_cloud_request (type, target_id, subscription_id, plan_code, requested_by, region)
			VALUES ('upgrade_organization', 'org-6', 's', 'p', 'e@wso2.com', 'eu')`},
		"a link on an approved upgrade with no kind": {"wso2_cloud_request_link_on_approved_customer", `INSERT INTO wso2_cloud_request
			(type, target_id, subscription_id, plan_code, requested_by, status, resolved_by, resolved_on, sf_link_status)
			VALUES ('upgrade_organization', 'org-7', 's', 'p', 'e@wso2.com', 'approved', 'a@wso2.com', NOW(), 'linked')`},
	} {
		_, err := pool.Exec(ctx, c.sql)
		wantCheckViolation(t, name, err, c.constraint)
	}
}

func TestWSO2CloudRequestIntegration_Claim(t *testing.T) {
	pool := wso2CloudRequestTestPool(t)
	repo := repository.NewWSO2CloudRequestRepository(pool)
	ctx := context.Background()

	reason := "compromised"
	lock, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestLockUser, TargetID: "scim-1", Reason: &reason,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	claimed, err := repo.Claim(ctx, lock.ID, "approver@wso2.com", time.Minute)
	if err != nil || claimed == nil || *claimed.ApplyClaimedBy != "approver@wso2.com" || claimed.ApplyClaimedUntil == nil {
		t.Fatalf("claim: %+v / %v", claimed, err)
	}
	// While it is claimed nobody else may claim, reject or cancel it, and a second claim by the same approver is
	// refused too (a second click must not apply the change twice).
	for _, by := range []string{"other@wso2.com", "APPROVER@wso2.com"} {
		if got, err := repo.Claim(ctx, lock.ID, by, time.Minute); err != nil || got != nil {
			t.Fatalf("second claim by %s: %+v / %v", by, got, err)
		}
	}
	no := "no"
	for _, by := range []string{"other@wso2.com", "approver@wso2.com"} {
		if got, err := repo.Resolve(ctx, lock.ID, domain.WSO2CloudRequestRejected, by, &no); err != nil || got != nil {
			t.Fatalf("reject while claimed, by %s: %+v / %v", by, got, err)
		}
	}
	if ok, err := repo.Delete(ctx, lock.ID); err != nil || ok {
		t.Fatalf("cancel while claimed: %v / %v", ok, err)
	}
	// Released, it can be cancelled again; claimed again, its approver records the approval, which drops the claim.
	if ok, err := repo.ReleaseClaim(ctx, lock.ID, "other@wso2.com"); err != nil || ok {
		t.Fatalf("release by someone else: %v / %v", ok, err)
	}
	if ok, err := repo.ReleaseClaim(ctx, lock.ID, "Approver@wso2.com"); err != nil || !ok {
		t.Fatalf("release: %v / %v", ok, err)
	}
	// An approval needs the approver's own live claim: none, someone else's, or a lapsed one is refused.
	if got, err := repo.Resolve(ctx, lock.ID, domain.WSO2CloudRequestApproved, "approver@wso2.com", nil); err != nil || got != nil {
		t.Fatalf("approve with no claim: %+v / %v", got, err)
	}
	if _, err := repo.Claim(ctx, lock.ID, "other@wso2.com", time.Minute); err != nil {
		t.Fatalf("claim by other: %v", err)
	}
	if got, err := repo.Resolve(ctx, lock.ID, domain.WSO2CloudRequestApproved, "approver@wso2.com", nil); err != nil || got != nil {
		t.Fatalf("approve under someone else's claim: %+v / %v", got, err)
	}
	if ok, err := repo.ReleaseClaim(ctx, lock.ID, "other@wso2.com"); err != nil || !ok {
		t.Fatalf("release by other: %v / %v", ok, err)
	}
	if _, err := repo.Claim(ctx, lock.ID, "approver@wso2.com", time.Millisecond); err != nil {
		t.Fatalf("short claim: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if got, err := repo.Resolve(ctx, lock.ID, domain.WSO2CloudRequestApproved, "approver@wso2.com", nil); err != nil || got != nil {
		t.Fatalf("approve under a lapsed claim: %+v / %v", got, err)
	}
	// The same person on another of the company's domains holds their own claim.
	if _, err := repo.Claim(ctx, lock.ID, "approver@choreolabs.example", time.Minute); err != nil {
		t.Fatalf("claim again: %v", err)
	}
	approved, err := repo.Resolve(ctx, lock.ID, domain.WSO2CloudRequestApproved, "approver@wso2.com", nil)
	if err != nil || approved == nil || approved.ApplyClaimedBy != nil || approved.ApplyClaimedUntil != nil {
		t.Fatalf("approve by the claimer: %+v / %v", approved, err)
	}

	// A lapsed claim stands in nobody's way.
	unlock, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUnlockUser, TargetID: "scim-1",
	})
	if err != nil {
		t.Fatalf("create unlock: %v", err)
	}
	if _, err := repo.Claim(ctx, unlock.ID, "approver@wso2.com", time.Millisecond); err != nil {
		t.Fatalf("short claim: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if ok, err := repo.Delete(ctx, unlock.ID); err != nil || !ok {
		t.Fatalf("cancel after the claim lapsed: %v / %v", ok, err)
	}
	// A claim needs a pending request.
	if got, err := repo.Claim(ctx, lock.ID, "approver@wso2.com", time.Minute); err != nil || got != nil {
		t.Fatalf("claim on an approved request: %+v / %v", got, err)
	}
}

func TestWSO2CloudRequestIntegration_ContractEnd(t *testing.T) {
	pool := wso2CloudRequestTestPool(t)
	repo := repository.NewWSO2CloudRequestRepository(pool)
	ctx := context.Background()

	product, sub, plan, end := "identity", "sub-1", "enterprise-identity", "2030-11-30"
	created, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: "org-1",
		Product: &product, SubscriptionID: &sub, PlanCode: &plan, ContractEnd: &end,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ContractEnd == nil || *created.ContractEnd != end {
		t.Fatalf("created contract end %v, want %s", created.ContractEnd, end)
	}
	read, err := repo.Get(ctx, created.ID)
	if err != nil || read.ContractEnd == nil || *read.ContractEnd != end {
		t.Fatalf("read contract end %v / %v", read.ContractEnd, err)
	}

	// A contract end belongs to an upgrade only.
	_, err = pool.Exec(ctx, `UPDATE wso2_cloud_request SET type = 'lock_user', subscription_id = NULL, plan_code = NULL,
		product = NULL WHERE id = $1::uuid`, created.ID)
	wantCheckViolation(t, "contract end on a lock", err, "wso2_cloud_request_contract_end_on_upgrade")
}

func TestWSO2CloudRequestIntegration_CreditLimit(t *testing.T) {
	pool := wso2CloudRequestTestPool(t)
	repo := repository.NewWSO2CloudRequestRepository(pool)
	ctx := context.Background()

	reason, region, expires, plan := "Ticket https://example.com/T-1: PoC this month", "us", "2030-11-30", "free"
	limit, previous := int64(40000), int64(20000)
	created, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestRaiseAICreditLimit, TargetID: "org-1", Reason: &reason,
		Region: &region, CreditLimit: &limit, CreditLimitExpiresOn: &expires, PreviousCreditLimit: &previous,
		CreditPlanCode: &plan,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	read, err := repo.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if read.CreditLimit == nil || *read.CreditLimit != limit || read.CreditLimitExpiresOn == nil || *read.CreditLimitExpiresOn != expires ||
		read.PreviousCreditLimit == nil || *read.PreviousCreditLimit != previous || read.CreditPlanCode == nil || *read.CreditPlanCode != plan ||
		read.Region == nil || *read.Region != region {
		t.Fatalf("read back %+v", read)
	}

	// One pending raise per organization.
	_, err = repo.Create(ctx, "other@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestRaiseAICreditLimit, TargetID: "org-1", Reason: &reason,
		Region: &region, CreditLimit: &limit, CreditLimitExpiresOn: &expires,
	})
	var conflict *apierror.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("second pending raise: got %v, want ConflictError", err)
	}

	// The table refuses what the service would: a raise with no region or no limit, credit fields elsewhere.
	_, err = pool.Exec(ctx, `UPDATE wso2_cloud_request SET region = NULL WHERE id = $1::uuid`, created.ID)
	wantCheckViolation(t, "raise with no region", err, "wso2_cloud_request_upgrade_salesforce_fields")
	_, err = pool.Exec(ctx, `UPDATE wso2_cloud_request SET credit_limit = NULL WHERE id = $1::uuid`, created.ID)
	wantCheckViolation(t, "raise with no limit", err, "wso2_cloud_request_credit_limit_fields")
	_, err = pool.Exec(ctx, `UPDATE wso2_cloud_request SET credit_limit = 0 WHERE id = $1::uuid`, created.ID)
	wantCheckViolation(t, "raise with a zero limit", err, "wso2_cloud_request_credit_limit_fields")
	lock, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestLockUser, TargetID: "scim-1", Reason: &reason,
	})
	if err != nil {
		t.Fatalf("create lock: %v", err)
	}
	_, err = pool.Exec(ctx, `UPDATE wso2_cloud_request SET credit_limit = 10 WHERE id = $1::uuid`, lock.ID)
	wantCheckViolation(t, "credit limit on a lock", err, "wso2_cloud_request_credit_limit_fields")
}

// Every write names the person it is made for (app.audit_actor), which the audit log reads (migration 0325). A
// trigger in the test schema captures the setting on each update and delete, standing in for the audit log.
func TestWSO2CloudRequestIntegration_WritesNameTheActor(t *testing.T) {
	pool := wso2CloudRequestTestPool(t)
	repo := repository.NewWSO2CloudRequestRepository(pool)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		CREATE TABLE seen_actor (op TEXT NOT NULL, actor TEXT);
		CREATE FUNCTION note_actor() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO seen_actor (op, actor) VALUES (TG_OP, NULLIF(current_setting('app.audit_actor', true), ''));
			RETURN NULL;
		END $$;
		CREATE TRIGGER note_actor AFTER UPDATE OR DELETE ON wso2_cloud_request FOR EACH ROW EXECUTE FUNCTION note_actor();`); err != nil {
		t.Fatalf("set up the actor trigger: %v", err)
	}
	seen := func() []string {
		t.Helper()
		rows, err := pool.Query(ctx, "SELECT op || ':' || COALESCE(actor, '-') FROM seen_actor")
		if err != nil {
			t.Fatalf("read seen actors: %v", err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatalf("scan: %v", err)
			}
			out = append(out, s)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM seen_actor")
		return out
	}
	want := func(what string, got []string, expected ...string) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(expected) {
			t.Fatalf("%s: seen %v, want %v", what, got, expected)
		}
	}

	product, sub, plan := "identity", "sub-1", "identity-enterprise"
	upgrade, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{
		Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: "org-1",
		Product: &product, SubscriptionID: &sub, PlanCode: &plan,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	approver := repository.WithAuditActor(ctx, "approver@wso2.com")
	if c, err := repo.Claim(approver, upgrade.ID, "approver@wso2.com", time.Minute); err != nil || c == nil {
		t.Fatalf("claim: %+v / %v", c, err)
	}
	if b, err := repo.SetBillingAccount(approver, upgrade.ID, "ba-1"); err != nil || b == nil {
		t.Fatalf("billing account: %+v / %v", b, err)
	}
	if ok, err := repo.ReleaseClaim(approver, upgrade.ID, "approver@wso2.com"); err != nil || !ok {
		t.Fatalf("release: %v / %v", ok, err)
	}
	// An approval needs the approver's own live claim, so the retry claims again first.
	if c, err := repo.Claim(approver, upgrade.ID, "approver@wso2.com", time.Minute); err != nil || c == nil {
		t.Fatalf("claim again: %+v / %v", c, err)
	}
	if r, err := repo.Resolve(approver, upgrade.ID, domain.WSO2CloudRequestApproved, "approver@wso2.com", nil); err != nil || r == nil {
		t.Fatalf("resolve: %+v / %v", r, err)
	}
	want("an approval", seen(), "UPDATE:approver@wso2.com", "UPDATE:approver@wso2.com", "UPDATE:approver@wso2.com",
		"UPDATE:approver@wso2.com", "UPDATE:approver@wso2.com")

	// A write that changes nothing still commits cleanly, and a refused one (no row) is not an error.
	if got, err := repo.Claim(approver, upgrade.ID, "approver@wso2.com", time.Minute); err != nil || got != nil {
		t.Fatalf("claim an approved request: %+v / %v", got, err)
	}

	lock, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestUnlockUser, TargetID: "scim-1"})
	if err != nil {
		t.Fatalf("create unlock: %v", err)
	}
	if ok, err := repo.Delete(repository.WithAuditActor(ctx, "engineer@wso2.com"), lock.ID); err != nil || !ok {
		t.Fatalf("cancel: %v / %v", ok, err)
	}
	want("a cancellation", seen(), "DELETE:engineer@wso2.com")

	// With no actor the write runs as before and names nobody.
	other, err := repo.Create(ctx, "engineer@wso2.com", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestEnableUser, TargetID: "scim-2"})
	if err != nil {
		t.Fatalf("create enable: %v", err)
	}
	if ok, err := repo.Delete(ctx, other.ID); err != nil || !ok {
		t.Fatalf("cancel without an actor: %v / %v", ok, err)
	}
	want("no actor", seen(), "DELETE:-")
}

// approveClaimed claims a pending request and approves it, as the CSM backend does: an approval needs the
// approver's own live claim.
func approveClaimed(t *testing.T, repo repository.WSO2CloudRequestRepository, id string) {
	t.Helper()
	ctx := context.Background()
	if got, err := repo.Claim(ctx, id, "approver@wso2.com", time.Minute); err != nil || got == nil {
		t.Fatalf("claim %s: %+v / %v", id, got, err)
	}
	if got, err := repo.Resolve(ctx, id, domain.WSO2CloudRequestApproved, "approver@wso2.com", nil); err != nil || got == nil {
		t.Fatalf("approve %s: %+v / %v", id, got, err)
	}
}

func TestWSO2CloudRequestIntegration_ProjectBooking(t *testing.T) {
	pool := wso2CloudRequestTestPool(t)
	repo := repository.NewWSO2CloudRequestRepository(pool)
	ctx := context.Background()

	product, sub, plan := "identity", "sub-1", "enterprise-identity"
	customer := domain.WSO2CloudUpgradeCustomer
	account, project, region := "001000000000001AAA", "a0P000000000001AAA", "eu"
	upgrade := func(org string) domain.CreateWSO2CloudRequestRequest {
		return domain.CreateWSO2CloudRequestRequest{
			Type: domain.WSO2CloudRequestUpgradeOrganization, TargetID: org,
			Product: &product, SubscriptionID: &sub, PlanCode: &plan,
			UpgradeKind: &customer, SalesforceAccountID: &account, SalesforceProjectID: &project, Region: &region,
		}
	}
	booked := func(org, exclude string) bool {
		t.Helper()
		b, err := repo.ProjectBookedByOtherOrg(ctx, project, org, exclude)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	a, err := repo.Create(ctx, "engineer@wso2.com", upgrade("org-a"))
	if err != nil {
		t.Fatalf("create a: %v", err)
	}
	// Pending for org-a: booked for another org, not for org-a itself (in any case), nor when left out.
	if !booked("org-b", "") || booked("ORG-A", "") || booked("org-b", a.ID) {
		t.Fatal("pending booking read wrong")
	}
	// A second pending customer upgrade of another org on the same project is refused by the index.
	var ce *apierror.ConflictError
	if _, err := repo.Create(ctx, "engineer@wso2.com", upgrade("org-b")); !errors.As(err, &ce) || ce.Code != apierror.CodeWSO2CloudProjectTaken {
		t.Fatalf("second pending on the project: %v, want a ConflictError %s", err, apierror.CodeWSO2CloudProjectTaken)
	}
	// Approved and not linked yet still books it; linked, Salesforce shows the project's org instead.
	approveClaimed(t, repo, a.ID)
	if !booked("org-b", "") {
		t.Fatal("approved, not linked: not booked")
	}
	if _, err := repo.SetSalesforceLink(ctx, a.ID, domain.WSO2CloudSalesforceLinked, nil); err != nil {
		t.Fatal(err)
	}
	if booked("org-b", "") {
		t.Fatal("linked: still booked here")
	}
	// The same org may upgrade another product into its project later.
	if _, err := repo.Create(ctx, "engineer@wso2.com", upgrade("org-a")); err != nil {
		t.Fatalf("same org again: %v", err)
	}
}
