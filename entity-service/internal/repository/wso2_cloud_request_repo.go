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
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// WSO2CloudRequestRepository reads and writes the WSO2 Cloud tab's requests (migration 0311).
type WSO2CloudRequestRepository interface {
	// Create stores a pending request raised by requestedBy; a ConflictError when a request of the same type for the
	// same target is already pending.
	Create(ctx context.Context, requestedBy string, req domain.CreateWSO2CloudRequestRequest) (domain.WSO2CloudRequest, error)
	// Get returns the request with that id; a NotFoundError when there is none.
	Get(ctx context.Context, id string) (domain.WSO2CloudRequest, error)
	// Search returns a page of requests, newest first, and how many match.
	Search(ctx context.Context, req domain.SearchWSO2CloudRequestsRequest) ([]domain.WSO2CloudRequest, int, error)
	// Resolve moves a pending request to approved or rejected and drops its claim; nil when the request is no
	// longer pending (or gone), so a request is never resolved twice. An approval needs resolvedBy's own live claim
	// (the change was applied under it); a rejection needs no live claim at all, so nobody, the holder included,
	// rejects a claimed request.
	Resolve(ctx context.Context, id string, status domain.WSO2CloudRequestStatus, resolvedBy string, remark *string) (*domain.WSO2CloudRequest, error)
	// SetBillingAccount records the billing account of a pending upgrade that has none yet; nil when nothing was
	// written (no such request, not an upgrade, not pending, or it already has one).
	SetBillingAccount(ctx context.Context, id, billingAccountID string) (*domain.WSO2CloudRequest, error)
	// SetSalesforceLink records the outcome of linking an approved customer upgrade's org in Salesforce (linkError is
	// nil when linked); nil when nothing was written (no such request, or not an approved customer upgrade).
	SetSalesforceLink(ctx context.Context, id string, status domain.WSO2CloudSalesforceLinkStatus, linkError *string) (*domain.WSO2CloudRequest, error)
	// Delete removes a pending request; false when there is no pending request with that id, or it is claimed.
	Delete(ctx context.Context, id string) (bool, error)
	// Claim marks a pending request as being applied by claimedBy until ttl from now; nil when it is not pending or
	// anyone, claimedBy included, holds a claim that has not lapsed (so a second click cannot apply it twice).
	Claim(ctx context.Context, id, claimedBy string, ttl time.Duration) (*domain.WSO2CloudRequest, error)
	// ReleaseClaim drops claimedBy's claim on a request; false when they hold none.
	ReleaseClaim(ctx context.Context, id, claimedBy string) (bool, error)
	// ProjectBookedByOtherOrg says whether a customer upgrade of an org other than orgID names the Salesforce project
	// and is pending, or approved and not linked yet (its link may still be made). excludeID ("" for none) is left out.
	ProjectBookedByOtherOrg(ctx context.Context, sfProjectID, orgID, excludeID string) (bool, error)
}

// wso2CloudClaimFree holds when no claim stands in the way: there is none, or it has lapsed.
const wso2CloudClaimFree = `(apply_claimed_until IS NULL OR apply_claimed_until <= NOW())`

// wso2CloudClaimHeldBy holds when the person in the given parameter holds a claim that has not lapsed. A person is
// matched as the service's sameWSO2CloudPerson does: the same email, or the same name before the @ on another of the
// company's domains (case ignored).
const wso2CloudClaimHeldBy = `(apply_claimed_until > NOW() AND split_part(LOWER(apply_claimed_by), '@', 1) = split_part(LOWER(%s), '@', 1))`

type wso2CloudRequestRepo struct {
	db *pgxpool.Pool
}

// NewWSO2CloudRequestRepository constructs a Postgres-backed WSO2CloudRequestRepository.
func NewWSO2CloudRequestRepository(db *pgxpool.Pool) WSO2CloudRequestRepository {
	return &wso2CloudRequestRepo{db: db}
}

const wso2CloudRequestColumns = `id::text, number, type, target_id, reason, customer_consent,
	product, subscription_id, plan_code, previous_plan_code, billing_account_id,
	upgrade_kind, sf_account_id, sf_project_id, region, sf_link_status, sf_link_error, sf_linked_on,
	to_char(contract_end, 'YYYY-MM-DD'), credit_limit, to_char(credit_limit_expires_on, 'YYYY-MM-DD'),
	previous_credit_limit, credit_plan_code, status, requested_by, requested_on, resolved_by, resolved_on, remark, apply_claimed_by, apply_claimed_until`

func scanWSO2CloudRequest(row pgx.Row) (domain.WSO2CloudRequest, error) {
	var r domain.WSO2CloudRequest
	var upgradeKind, linkStatus *string
	err := row.Scan(&r.ID, &r.Number, &r.Type, &r.TargetID, &r.Reason, &r.CustomerConsent,
		&r.Product, &r.SubscriptionID, &r.PlanCode, &r.PreviousPlanCode,
		&r.BillingAccountID, &upgradeKind, &r.SalesforceAccountID, &r.SalesforceProjectID, &r.Region, &linkStatus, &r.SalesforceLinkError,
		&r.SalesforceLinkedOn, &r.ContractEnd, &r.CreditLimit, &r.CreditLimitExpiresOn, &r.PreviousCreditLimit,
		&r.CreditPlanCode, &r.Status, &r.RequestedBy, &r.RequestedOn, &r.ResolvedBy, &r.ResolvedOn, &r.Remark,
		&r.ApplyClaimedBy, &r.ApplyClaimedUntil)
	if err != nil {
		return r, err
	}
	if upgradeKind != nil {
		k := domain.WSO2CloudUpgradeKind(*upgradeKind)
		r.UpgradeKind = &k
	}
	if linkStatus != nil {
		st := domain.WSO2CloudSalesforceLinkStatus(*linkStatus)
		r.SalesforceLinkStatus = &st
	}
	return r, nil
}

func upgradeKindParam(k *domain.WSO2CloudUpgradeKind) any {
	if k == nil {
		return nil
	}
	return string(*k)
}

func (r *wso2CloudRequestRepo) Create(ctx context.Context, requestedBy string, req domain.CreateWSO2CloudRequestRequest) (domain.WSO2CloudRequest, error) {
	out, err := scanWSO2CloudRequest(r.db.QueryRow(ctx,
		`INSERT INTO wso2_cloud_request
		   (type, target_id, reason, customer_consent, product, subscription_id, plan_code,
		    previous_plan_code, requested_by, upgrade_kind, sf_account_id, sf_project_id, region, contract_end,
		    credit_limit, credit_limit_expires_on, previous_credit_limit, credit_plan_code)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14::date,
		         $15::bigint, $16::date, $17::bigint, $18)
		 RETURNING `+wso2CloudRequestColumns,
		string(req.Type), req.TargetID, req.Reason, req.CustomerConsent, req.Product, req.SubscriptionID,
		req.PlanCode, req.PreviousPlanCode, requestedBy,
		upgradeKindParam(req.UpgradeKind), req.SalesforceAccountID, req.SalesforceProjectID, req.Region, req.ContractEnd,
		req.CreditLimit, req.CreditLimitExpiresOn, req.PreviousCreditLimit, req.CreditPlanCode))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "wso2_cloud_request_one_pending_key" {
			return out, &apierror.ConflictError{Msg: "a " + strings.ReplaceAll(string(req.Type), "_", " ") +
				" request for this target is already pending"}
		}
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "wso2_cloud_request_project_pending_key" {
			return out, &apierror.ConflictError{
				Msg:  "another customer upgrade naming this Salesforce project is already pending; choose another project of the account",
				Code: apierror.CodeWSO2CloudProjectTaken,
			}
		}
		return out, fmt.Errorf("create wso2 cloud request: %w", err)
	}
	return out, nil
}

func (r *wso2CloudRequestRepo) Get(ctx context.Context, id string) (domain.WSO2CloudRequest, error) {
	out, err := scanWSO2CloudRequest(r.db.QueryRow(ctx,
		`SELECT `+wso2CloudRequestColumns+` FROM wso2_cloud_request WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, &apierror.NotFoundError{Msg: "WSO2 Cloud request not found"}
	}
	if err != nil {
		return out, fmt.Errorf("get wso2 cloud request: %w", err)
	}
	return out, nil
}

func (r *wso2CloudRequestRepo) Search(ctx context.Context, req domain.SearchWSO2CloudRequestsRequest) ([]domain.WSO2CloudRequest, int, error) {
	var where []string
	var args []any
	add := func(clause string, arg any) {
		args = append(args, arg)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	f := req.Filters
	if len(f.Statuses) > 0 {
		statuses := make([]string, len(f.Statuses))
		for i, s := range f.Statuses {
			statuses[i] = string(s)
		}
		add("status = ANY($%d::text[])", statuses)
	}
	if len(f.Types) > 0 {
		types := make([]string, len(f.Types))
		for i, t := range f.Types {
			types[i] = string(t)
		}
		add("type = ANY($%d::text[])", types)
	}
	if f.TargetID != nil {
		// Case-insensitive: an organization's id is stored in lower case, and one typed in upper case must find it
		// whatever the types filter.
		add("LOWER(target_id) = LOWER($%d)", *f.TargetID)
	}
	if f.RequestedBy != nil {
		add("LOWER(requested_by) = LOWER($%d)", *f.RequestedBy)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	out := []domain.WSO2CloudRequest{}
	eg, egCtx := errgroup.WithContext(ctx)
	eg.Go(func() error {
		if err := r.db.QueryRow(egCtx, `SELECT COUNT(*) FROM wso2_cloud_request`+whereSQL, args...).Scan(&total); err != nil {
			return fmt.Errorf("count wso2 cloud requests: %w", err)
		}
		return nil
	})
	eg.Go(func() error {
		pageArgs := append(append([]any{}, args...), req.Pagination.Limit, req.Pagination.Offset)
		rows, err := r.db.Query(egCtx,
			`SELECT `+wso2CloudRequestColumns+` FROM wso2_cloud_request`+whereSQL+
				fmt.Sprintf(` ORDER BY requested_on DESC, number DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2),
			pageArgs...)
		if err != nil {
			return fmt.Errorf("search wso2 cloud requests: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			item, err := scanWSO2CloudRequest(rows)
			if err != nil {
				return fmt.Errorf("search wso2 cloud requests: scan: %w", err)
			}
			out = append(out, item)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("search wso2 cloud requests: %w", err)
		}
		return nil
	})
	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// writeAsActor runs one write in its own transaction that first names the person it is made for (app.audit_actor,
// from WithAuditActor), so the audit log records them rather than the database role. With no actor on the context
// the write runs as it did before.
func (r *wso2CloudRequestRepo) writeAsActor(ctx context.Context, fn func(q querier) error) error {
	actor := AuditActorFromContext(ctx)
	if actor == "" {
		return fn(r.db)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin wso2 cloud request write: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT set_config('app.audit_actor', $1, true)", actor); err != nil {
		return fmt.Errorf("set audit actor: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// writeRowAsActor is writeAsActor for a write that returns the request (UPDATE ... RETURNING).
func (r *wso2CloudRequestRepo) writeRowAsActor(ctx context.Context, sql string, args ...any) (domain.WSO2CloudRequest, error) {
	var out domain.WSO2CloudRequest
	err := r.writeAsActor(ctx, func(q querier) error {
		var scanErr error
		out, scanErr = scanWSO2CloudRequest(q.QueryRow(ctx, sql, args...))
		return scanErr
	})
	return out, err
}

func (r *wso2CloudRequestRepo) Resolve(ctx context.Context, id string, status domain.WSO2CloudRequestStatus, resolvedBy string, remark *string) (*domain.WSO2CloudRequest, error) {
	out, err := r.writeRowAsActor(ctx,
		`UPDATE wso2_cloud_request
		    SET status = $2::text, resolved_by = $3, resolved_on = NOW(), remark = $4,
		        apply_claimed_by = NULL, apply_claimed_until = NULL
		  WHERE id = $1::uuid AND status = 'pending'
		    AND CASE WHEN $2::text = 'approved' THEN `+fmt.Sprintf(wso2CloudClaimHeldBy, "$3")+` ELSE `+wso2CloudClaimFree+` END
		  RETURNING `+wso2CloudRequestColumns,
		id, string(status), resolvedBy, remark)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve wso2 cloud request: %w", err)
	}
	return &out, nil
}

func (r *wso2CloudRequestRepo) SetBillingAccount(ctx context.Context, id, billingAccountID string) (*domain.WSO2CloudRequest, error) {
	out, err := r.writeRowAsActor(ctx,
		`UPDATE wso2_cloud_request
		    SET billing_account_id = $2
		  WHERE id = $1::uuid AND status = 'pending' AND type = 'upgrade_organization' AND billing_account_id IS NULL
		  RETURNING `+wso2CloudRequestColumns,
		id, billingAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("set wso2 cloud request billing account: %w", err)
	}
	return &out, nil
}

func (r *wso2CloudRequestRepo) SetSalesforceLink(ctx context.Context, id string, status domain.WSO2CloudSalesforceLinkStatus, linkError *string) (*domain.WSO2CloudRequest, error) {
	out, err := r.writeRowAsActor(ctx,
		`UPDATE wso2_cloud_request
		    SET sf_link_status = $2::text, sf_link_error = $3,
		        sf_linked_on = CASE WHEN $2::text = 'linked' THEN NOW() ELSE sf_linked_on END
		  WHERE id = $1::uuid AND status = 'approved' AND upgrade_kind = 'customer'
		    AND sf_link_status IS DISTINCT FROM 'linked'
		  RETURNING `+wso2CloudRequestColumns,
		id, string(status), linkError)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("set wso2 cloud request salesforce link: %w", err)
	}
	return &out, nil
}

func (r *wso2CloudRequestRepo) Delete(ctx context.Context, id string) (bool, error) {
	var deleted bool
	err := r.writeAsActor(ctx, func(q querier) error {
		tag, err := q.Exec(ctx, `DELETE FROM wso2_cloud_request WHERE id = $1::uuid AND status = 'pending' AND `+wso2CloudClaimFree, id)
		deleted = err == nil && tag.RowsAffected() > 0
		return err
	})
	if err != nil {
		return false, fmt.Errorf("delete wso2 cloud request: %w", err)
	}
	return deleted, nil
}

func (r *wso2CloudRequestRepo) Claim(ctx context.Context, id, claimedBy string, ttl time.Duration) (*domain.WSO2CloudRequest, error) {
	out, err := r.writeRowAsActor(ctx,
		`UPDATE wso2_cloud_request
		    SET apply_claimed_by = $2, apply_claimed_until = NOW() + make_interval(secs => $3)
		  WHERE id = $1::uuid AND status = 'pending' AND `+wso2CloudClaimFree+`
		  RETURNING `+wso2CloudRequestColumns,
		id, claimedBy, ttl.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim wso2 cloud request: %w", err)
	}
	return &out, nil
}

func (r *wso2CloudRequestRepo) ReleaseClaim(ctx context.Context, id, claimedBy string) (bool, error) {
	var released bool
	err := r.writeAsActor(ctx, func(q querier) error {
		tag, err := q.Exec(ctx,
			`UPDATE wso2_cloud_request SET apply_claimed_by = NULL, apply_claimed_until = NULL
			  WHERE id = $1::uuid AND split_part(LOWER(apply_claimed_by), '@', 1) = split_part(LOWER($2), '@', 1)`, id, claimedBy)
		released = err == nil && tag.RowsAffected() > 0
		return err
	})
	if err != nil {
		return false, fmt.Errorf("release wso2 cloud request claim: %w", err)
	}
	return released, nil
}

func (r *wso2CloudRequestRepo) ProjectBookedByOtherOrg(ctx context.Context, sfProjectID, orgID, excludeID string) (bool, error) {
	var booked bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS (
		   SELECT 1 FROM wso2_cloud_request
		    WHERE upgrade_kind = 'customer' AND sf_project_id = $1 AND LOWER(target_id) <> LOWER($2)
		      AND id::text <> $3::text
		      AND (status = 'pending' OR (status = 'approved' AND sf_link_status IS DISTINCT FROM 'linked')))`,
		sfProjectID, orgID, excludeID).Scan(&booked)
	if err != nil {
		return false, fmt.Errorf("check wso2 cloud request project booking: %w", err)
	}
	return booked, nil
}
