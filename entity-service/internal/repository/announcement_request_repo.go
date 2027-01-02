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
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"golang.org/x/sync/errgroup"
)

// AnnouncementRequestRepository defines the persistence operations for the
// announcement_requests table — see domain.AnnouncementRequest's doc comment
// for what it's for. Every method here is a plain data operation; the state
// machine and its gating rules live one layer up, in the service.
type AnnouncementRequestRepository interface {
	Create(ctx context.Context, req domain.CreateAnnouncementRequestRequest) (domain.AnnouncementRequest, error)
	Get(ctx context.Context, id string) (domain.AnnouncementRequest, error)
	Search(ctx context.Context, req domain.SearchAnnouncementRequestsRequest) ([]domain.AnnouncementRequest, int, error)
	// Update applies a plain content update (subject/description/security
	// flag/audience definition — whichever fields are non-nil) with no
	// state change, atomically conditioned on the row still being in
	// expectedState (see the implementation's own doc comment for why).
	// The service layer is responsible for deciding whether a
	// revert-to-draft side effect applies instead before calling this.
	Update(ctx context.Context, id string, expectedState domain.AnnouncementRequestState, req domain.UpdateAnnouncementRequestRequest) (domain.AnnouncementRequest, error)
	// RecordDryRun sets dry_run_case_id/dry_run_on/dry_run_by.
	RecordDryRun(ctx context.Context, id string, req domain.RecordAnnouncementDryRunRequest) (domain.AnnouncementRequest, error)
	// Submit moves state to pending_approval, freezes resolved_project_ids/
	// resolved_project_count, and sets submitted_by/submitted_on. The
	// caller (service layer) has already validated the current state and
	// the dry-run precondition before this is called.
	Submit(ctx context.Context, id string, req domain.SubmitAnnouncementRequestRequest) (domain.AnnouncementRequest, error)
	// Approve moves state to approved and sets approved_by/approved_on.
	Approve(ctx context.Context, id, actorID, actorEmail string) (domain.AnnouncementRequest, error)
	// SetSchedule sets or clears scheduled_on (nil clears it) — only
	// callable while the row is approved. The service layer has already
	// validated the current state, the actor, and (if non-nil) that
	// scheduledFor is in the future.
	SetSchedule(ctx context.Context, id string, scheduledFor *time.Time) (domain.AnnouncementRequest, error)
	// ClaimForAutoPublish atomically marks a due, approved row as "being
	// auto-published right now" (publish_claimed_on = NOW()), so a second,
	// overlapping AutoPublish attempt for the same row can't also start
	// fanning out to the same projects. Only succeeds when the row is
	// approved, due (scheduled_on <= NOW()), and not already claimed within
	// staleAfter -- an older claim is assumed abandoned (the process that
	// held it crashed or was killed) and can be reclaimed. Callers must
	// release the claim (ReleaseAutoPublishClaim) once their attempt ends,
	// success or failure.
	ClaimForAutoPublish(ctx context.Context, id string, staleAfter time.Duration) (domain.AnnouncementRequest, error)
	// ReleaseAutoPublishClaim clears publish_claimed_on unconditionally --
	// safe to call even if the row has since moved to published, or was
	// never claimed at all.
	ReleaseAutoPublishClaim(ctx context.Context, id string) error
	// ClaimForPublish is ClaimForAutoPublish for a person's own Publish: it
	// needs no schedule, and a row already claimed and not stale is refused
	// with a 409 saying so. The same claim column keeps the browser-driven send
	// and the automatic one from running together.
	ClaimForPublish(ctx context.Context, id string, staleAfter time.Duration) (domain.AnnouncementRequest, error)
	// RevertToDraft moves state back to draft, clearing
	// resolved_project_ids/resolved_project_count/dry_run_case_id/
	// dry_run_on/dry_run_by/submitted_by/submitted_on, and — in the same
	// statement — applies whatever content fields the caller also supplied
	// (the "edit while pending_approval" path is one atomic operation, not
	// a revert followed by a separate update).
	RevertToDraft(ctx context.Context, id string, req domain.UpdateAnnouncementRequestRequest) (domain.AnnouncementRequest, error)
	// MarkPublished moves state to published, sets published_by/published_on,
	// and stores caseIDs as published_case_ids.
	MarkPublished(ctx context.Context, id, actorID, actorEmail string, caseIDs []string) (domain.AnnouncementRequest, error)
	// CreateUpdate inserts a new announcement_request_updates row, pending
	// approval, and opens its approval request in the same transaction.
	CreateUpdate(ctx context.Context, announcementRequestID, content, createdBy, createdByEmail string) (domain.AnnouncementRequestUpdate, error)
	// GetUpdate returns one update of the announcement, or a NotFoundError.
	GetUpdate(ctx context.Context, announcementRequestID, updateID string) (domain.AnnouncementRequestUpdate, error)
	// ClaimUpdatePost takes the post claim on an approved update, refusing (409)
	// while another person's claim has not lapsed; ReleaseUpdatePostClaim gives
	// it back. Mirrors ClaimForPublish.
	ClaimUpdatePost(ctx context.Context, announcementRequestID, updateID string, staleAfter time.Duration) (domain.AnnouncementRequestUpdate, error)
	ReleaseUpdatePostClaim(ctx context.Context, announcementRequestID, updateID string) error
	// RecordUpdateDeliveries records cases an approved follow-up was posted to;
	// a case already recorded is left as it is.
	RecordUpdateDeliveries(ctx context.Context, announcementRequestID, updateID string, caseIDs []string) (domain.AnnouncementRequestUpdate, error)
	// MarkUpdatePosted moves an approved update to posted and clears its claim.
	MarkUpdatePosted(ctx context.Context, announcementRequestID, updateID, actorID string) (domain.AnnouncementRequestUpdate, error)
	// ListUpdates returns every update for announcementRequestID, newest first.
	ListUpdates(ctx context.Context, announcementRequestID string) ([]domain.AnnouncementRequestUpdate, error)
	// UpsertDeliveries records (inserts or overwrites) one delivery row per
	// input, keyed on (announcementRequestID, projectID) — see
	// announcement_request_deliveries' own migration doc comment for why
	// this is an upsert rather than a plain insert.
	UpsertDeliveries(ctx context.Context, announcementRequestID string, deliveries []domain.RecordAnnouncementRequestDeliveryInput) ([]domain.AnnouncementRequestDelivery, error)
	// ListDeliveries returns every delivery recorded for announcementRequestID.
	ListDeliveries(ctx context.Context, announcementRequestID string) ([]domain.AnnouncementRequestDelivery, error)
}

type announcementRequestRepo struct {
	db *pgxpool.Pool
}

// NewAnnouncementRequestRepository constructs an AnnouncementRequestRepository
// backed by the given connection pool.
func NewAnnouncementRequestRepository(db *pgxpool.Pool) AnnouncementRequestRepository {
	return &announcementRequestRepo{db: db}
}

// announcementRequestColumns is the column list shared by every query that
// returns a full row, kept in one place so it can't drift out of sync with
// scanAnnouncementRequest's field order.
// PublishClaimStaleAfter is how long a publish claim is honored once taken; it
// must outlast the longest send (the auto-publish handler timeout).
const PublishClaimStaleAfter = 13 * time.Minute

const announcementRequestColumns = `
	id, kind, state, subject, description, announcement_type::TEXT,
	audience_definition, resolved_project_ids, resolved_project_count,
	dry_run_case_id, dry_run_on, dry_run_by,
	created_by, created_by_email, created_on, updated_on,
	submitted_by, submitted_by_email, submitted_on,
	approved_by, approved_by_email, approved_on,
	published_by, published_by_email, published_on,
	published_case_ids, due_on, scheduled_on`

func scanAnnouncementRequest(row pgx.Row) (domain.AnnouncementRequest, error) {
	var r domain.AnnouncementRequest
	var resolvedProjectIDsRaw, publishedCaseIDsRaw []byte
	var announcementType string
	if err := row.Scan(
		&r.ID, &r.Kind, &r.State, &r.Subject, &r.Description, &announcementType,
		&r.AudienceDefinition, &resolvedProjectIDsRaw, &r.ResolvedProjectCount,
		&r.DryRunCaseID, &r.DryRunAt, &r.DryRunBy,
		&r.CreatedBy, &r.CreatedByEmail, &r.CreatedAt, &r.UpdatedAt,
		&r.SubmittedBy, &r.SubmittedByEmail, &r.SubmittedAt,
		&r.ApprovedBy, &r.ApprovedByEmail, &r.ApprovedAt,
		&r.PublishedBy, &r.PublishedByEmail, &r.PublishedAt,
		&publishedCaseIDsRaw, &r.DueOn, &r.ScheduledFor,
	); err != nil {
		return domain.AnnouncementRequest{}, err
	}
	// The domain's IsSecurityAnnouncement stays a plain bool (no wire-contract
	// change for existing callers) even though storage is now the same
	// announcement_type_enum the "announcement" table uses -- see this
	// migration's own comment (0151_announcement_requests_announcement_type).
	r.IsSecurityAnnouncement = announcementType == "SECURITY"
	// resolved_project_ids/published_case_ids are JSONB and nil until
	// Submit/MarkPublished respectively — decoded explicitly (not left to
	// pgx's default codec) so a NULL column reads back as a nil slice
	// rather than requiring a *[]string juggling act at every call site.
	if len(resolvedProjectIDsRaw) > 0 {
		if err := json.Unmarshal(resolvedProjectIDsRaw, &r.ResolvedProjectIDs); err != nil {
			return domain.AnnouncementRequest{}, fmt.Errorf("decode resolved_project_ids: %w", err)
		}
	}
	if len(publishedCaseIDsRaw) > 0 {
		if err := json.Unmarshal(publishedCaseIDsRaw, &r.PublishedCaseIDs); err != nil {
			return domain.AnnouncementRequest{}, fmt.Errorf("decode published_case_ids: %w", err)
		}
	}
	return r, nil
}

// Create implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) Create(ctx context.Context, req domain.CreateAnnouncementRequestRequest) (domain.AnnouncementRequest, error) {
	audience := req.AudienceDefinition
	if len(audience) == 0 {
		audience = json.RawMessage(`{}`)
	}
	query := `
		INSERT INTO announcement_requests (kind, subject, description, announcement_type, audience_definition, created_by, created_by_email)
		VALUES ($1, $2, $3, $4::announcement_type_enum, $5, $6, NULLIF($7, ''))
		RETURNING ` + announcementRequestColumns

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query,
		req.Kind, req.Subject, req.Description, announcementTypeEnumValue(req.IsSecurityAnnouncement), audience, req.CreatedBy, req.CreatedByEmail,
	))
	if err != nil {
		return domain.AnnouncementRequest{}, fmt.Errorf("create announcement_request: %w", err)
	}
	return ar, nil
}

// Get implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) Get(ctx context.Context, id string) (domain.AnnouncementRequest, error) {
	query := `SELECT ` + announcementRequestColumns + ` FROM announcement_requests WHERE id = $1`

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementRequest{}, &apierror.NotFoundError{Msg: "announcement request not found: " + id}
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("get announcement_request: %w", err)
	}
	return ar, nil
}

// Search implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) Search(ctx context.Context, req domain.SearchAnnouncementRequestsRequest) ([]domain.AnnouncementRequest, int, error) {
	// state, states and created_by are all optional filters; NULL on the
	// unused side of each OR makes an unset filter match every row without
	// needing to build the WHERE clause dynamically. states is a text[]
	// (nil when the caller sent none -- pgx encodes a nil slice as NULL, so an
	// empty list means "no state filter," never "match nothing"). The
	// service layer rejects state and states together, so at most one of
	// $1/$4 is ever set. readyForScheduledPublish works the same way via NOT
	// $3::boolean: when false the whole OR branch is unconditionally true (no
	// extra restriction), when true it requires state = 'approved' and a
	// scheduled_on that has already arrived -- the one query
	// operations/csm-scheduled-tasks' publish_scheduled_announcements
	// sub-cron needs (the service layer validates this is never combined
	// with an explicit State or States).
	const where = `WHERE ($1::text IS NULL OR state = $1)
		AND ($2::text IS NULL OR created_by = $2)
		AND (NOT $3::boolean OR (state = 'approved' AND scheduled_on IS NOT NULL AND scheduled_on <= NOW()))
		AND ($4::text[] IS NULL OR state = ANY($4::text[]))`
	countQuery := `SELECT COUNT(*) FROM announcement_requests ` + where
	dataQuery := `SELECT ` + announcementRequestColumns + ` FROM announcement_requests ` + where + `
		ORDER BY created_on DESC, id
		LIMIT $5 OFFSET $6`

	var state *string
	if req.State != nil {
		s := string(*req.State)
		state = &s
	}
	var states []string
	for _, st := range req.States {
		states = append(states, string(st))
	}

	var total int
	var requests []domain.AnnouncementRequest
	eg, egCtx := errgroup.WithContext(ctx)
	eg.Go(func() error {
		return r.db.QueryRow(egCtx, countQuery, state, req.CreatedBy, req.ReadyForScheduledPublish, states).Scan(&total)
	})
	eg.Go(func() error {
		rows, err := r.db.Query(egCtx, dataQuery, state, req.CreatedBy, req.ReadyForScheduledPublish, states, req.Pagination.Limit, req.Pagination.Offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			ar, err := scanAnnouncementRequest(rows)
			if err != nil {
				return err
			}
			requests = append(requests, ar)
		}
		return rows.Err()
	})
	if err := eg.Wait(); err != nil {
		return nil, 0, fmt.Errorf("search announcement_requests: %w", err)
	}
	return requests, total, nil
}

// Update implements AnnouncementRequestRepository. COALESCE keeps whichever
// column a nil pointer didn't touch; audienceSet/audience mirror that same
// "only overwrite if actually provided" behavior for the JSONB column,
// which COALESCE alone can't express cleanly for a byte-slice parameter.
//
// expectedState is part of the WHERE clause, not just a service-layer
// precondition check beforehand — the service calls this for two different
// states (draft's plain edit, approved's in-place edit), and without the
// state repeated here atomically, a concurrent transition racing this call
// (e.g. someone submitting the draft, or publishing the approved request,
// in the gap between the service's own Get and this UPDATE) could silently
// apply a draft-shaped or approved-shaped edit to a row that's moved on to
// a different state by the time this actually runs.
func (r *announcementRequestRepo) Update(ctx context.Context, id string, expectedState domain.AnnouncementRequestState, req domain.UpdateAnnouncementRequestRequest) (domain.AnnouncementRequest, error) {
	query := `
		UPDATE announcement_requests SET
			subject = COALESCE($2, subject),
			description = COALESCE($3, description),
			announcement_type = COALESCE($4::announcement_type_enum, announcement_type),
			audience_definition = CASE WHEN $5::boolean THEN $6 ELSE audience_definition END,
			updated_on = NOW()
		WHERE id = $1 AND state = $7
		RETURNING ` + announcementRequestColumns

	audienceSet := len(req.AudienceDefinition) > 0
	var audience json.RawMessage
	if audienceSet {
		audience = req.AudienceDefinition
	} else {
		audience = json.RawMessage(`null`)
	}

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query,
		id, req.Subject, req.Description, announcementTypeEnumValuePtr(req.IsSecurityAnnouncement), audienceSet, audience, expectedState,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "update")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("update announcement_request: %w", err)
	}
	return ar, nil
}

// onConflictOrNotFound turns a pgx.ErrNoRows from a conditional UPDATE
// (WHERE id = $1 AND state = '<expected>', possibly with more preconditions)
// into the right error. The service layer already confirmed the row exists
// via its own Get immediately before calling into one of these methods, so
// a 0-rows result here means the precondition it checked no longer holds —
// a genuine race between two concurrent transitions on the same request,
// which the WHERE clause exists specifically to close atomically rather
// than silently letting the second writer clobber the first. Re-checking
// via a second Get (rather than assuming ConflictError outright) keeps this
// correct in the one case that isn't a race: the row was deleted entirely
// between the two calls.
func (r *announcementRequestRepo) onConflictOrNotFound(ctx context.Context, id, action string) error {
	if _, err := r.Get(ctx, id); err != nil {
		return err
	}
	return &apierror.ConflictError{Msg: action + ": the request's state changed before this could be applied — reload and try again"}
}

// RecordDryRun implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) RecordDryRun(ctx context.Context, id string, req domain.RecordAnnouncementDryRunRequest) (domain.AnnouncementRequest, error) {
	query := `
		UPDATE announcement_requests SET
			dry_run_case_id = $2, dry_run_on = NOW(), dry_run_by = $3, updated_on = NOW()
		WHERE id = $1 AND state = 'draft'
		RETURNING ` + announcementRequestColumns

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query, id, req.CaseID, req.ActorID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "record dry run")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("record announcement_request dry run: %w", err)
	}
	return ar, nil
}

// Submit implements AnnouncementRequestRepository. The WHERE clause repeats
// both preconditions the service layer already checked (state = draft, a
// dry run recorded) so a concurrent RevertToDraft racing this call can't
// leave a pending_approval row with no valid dry run behind it.
func (r *announcementRequestRepo) Submit(ctx context.Context, id string, req domain.SubmitAnnouncementRequestRequest) (domain.AnnouncementRequest, error) {
	projectIDs, err := json.Marshal(req.ResolvedProjectIDs)
	if err != nil {
		return domain.AnnouncementRequest{}, fmt.Errorf("marshal resolved project ids: %w", err)
	}
	query := `
		UPDATE announcement_requests SET
			state = 'pending_approval',
			resolved_project_ids = $2,
			resolved_project_count = $3,
			submitted_by = $4, submitted_by_email = NULLIF($5, ''), submitted_on = NOW(),
			due_on = NOW() + INTERVAL '1 month',
			updated_on = NOW()
		WHERE id = $1 AND state = 'draft' AND dry_run_case_id IS NOT NULL
		RETURNING ` + announcementRequestColumns

	// The approval request is opened in the same transaction, so a request in
	// pending approval always has one waiting for a decision.
	var ar domain.AnnouncementRequest
	err = withTx(ctx, r.db, "submit announcement_request", func(tx pgx.Tx) error {
		var scanErr error
		ar, scanErr = scanAnnouncementRequest(tx.QueryRow(ctx, query, id, projectIDs, len(req.ResolvedProjectIDs), req.ActorID, req.ActorEmail))
		if scanErr != nil {
			return scanErr
		}
		return openAnnouncementApproval(ctx, tx, ar.ID, ar.Subject, ar.Description, req.ActorID, req.ActorEmail)
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "submit for approval")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("submit announcement_request: %w", err)
	}
	return ar, nil
}

// Approve implements AnnouncementRequestRepository. The announcement's own
// approval request (opened at submit; created here for one submitted before
// approval requests existed) is decided in the same transaction, by the same
// rules as POST /approval-requests/{id}/approve: never by the person who wrote
// or submitted it.
func (r *announcementRequestRepo) Approve(ctx context.Context, id, actorID, actorEmail string) (domain.AnnouncementRequest, error) {
	approver := actorEmail
	if approver == "" {
		approver = actorID
	}
	var ar domain.AnnouncementRequest
	err := withTx(ctx, r.db, "approve announcement_request", func(tx pgx.Tx) error {
		// The announcement row first, as its other writers take the locks.
		var state, subject, description, submittedBy string
		var submittedByEmail *string
		err := tx.QueryRow(ctx, `SELECT state, subject, description, COALESCE(submitted_by, ''), submitted_by_email
			FROM announcement_requests WHERE id = $1::uuid FOR UPDATE`, id).
			Scan(&state, &subject, &description, &submittedBy, &submittedByEmail)
		if errors.Is(err, pgx.ErrNoRows) {
			return &apierror.NotFoundError{Msg: "announcement request not found: " + id}
		}
		if err != nil {
			return err
		}
		if state != string(domain.AnnouncementRequestStatePendingApproval) {
			return &apierror.ConflictError{Msg: "only a request pending approval can be approved, not " + state}
		}
		var approvalID string
		err = tx.QueryRow(ctx, `SELECT id::text FROM approval_request
			WHERE entity_type = $2 AND entity_id = $1::uuid AND status = 'pending'`,
			id, domain.ApprovalEntityAnnouncement).Scan(&approvalID)
		if errors.Is(err, pgx.ErrNoRows) {
			email := ""
			if submittedByEmail != nil {
				email = *submittedByEmail
			}
			if err := openAnnouncementApproval(ctx, tx, id, subject, description, submittedBy, email); err != nil {
				return err
			}
			err = tx.QueryRow(ctx, `SELECT id::text FROM approval_request
				WHERE entity_type = $2 AND entity_id = $1::uuid AND status = 'pending'`,
				id, domain.ApprovalEntityAnnouncement).Scan(&approvalID)
		}
		if err != nil {
			return err
		}
		if _, err := decideApprovalTx(ctx, tx, approvalID, ApprovalDecision{
			Action: ApprovalActionApprove, ActorEmail: approver, ActorID: actorID,
		}); err != nil {
			return err
		}
		ar, err = scanAnnouncementRequest(tx.QueryRow(ctx, `SELECT `+announcementRequestColumns+` FROM announcement_requests WHERE id = $1`, id))
		return err
	})
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	return ar, nil
}

// SetSchedule implements AnnouncementRequestRepository. Only callable from
// approved — the state condition below matches Approve's own race-closing
// shape (a concurrent Publish racing this call can't leave a published row
// with a stale schedule silently reapplied).
func (r *announcementRequestRepo) SetSchedule(ctx context.Context, id string, scheduledFor *time.Time) (domain.AnnouncementRequest, error) {
	query := `
		UPDATE announcement_requests SET
			scheduled_on = $2, updated_on = NOW()
		WHERE id = $1 AND state = 'approved'
		RETURNING ` + announcementRequestColumns

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query, id, scheduledFor))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "schedule")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("schedule announcement_request: %w", err)
	}
	return ar, nil
}

// ClaimForAutoPublish implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) ClaimForAutoPublish(ctx context.Context, id string, staleAfter time.Duration) (domain.AnnouncementRequest, error) {
	query := `
		UPDATE announcement_requests SET
			publish_claimed_on = NOW()
		WHERE id = $1 AND state = 'approved'
			AND scheduled_on IS NOT NULL AND scheduled_on <= NOW()
			AND (publish_claimed_on IS NULL OR publish_claimed_on <= NOW() - ($2 * INTERVAL '1 second'))
		RETURNING ` + announcementRequestColumns

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query, id, staleAfter.Seconds()))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "claim for auto-publish")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("claim announcement_request for auto-publish: %w", err)
	}
	return ar, nil
}

// ClaimForPublish implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) ClaimForPublish(ctx context.Context, id string, staleAfter time.Duration) (domain.AnnouncementRequest, error) {
	query := `
		UPDATE announcement_requests SET
			publish_claimed_on = NOW()
		WHERE id = $1 AND state = 'approved'
			AND (publish_claimed_on IS NULL OR publish_claimed_on <= NOW() - ($2 * INTERVAL '1 second'))
		RETURNING ` + announcementRequestColumns

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query, id, staleAfter.Seconds()))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			current, getErr := r.Get(ctx, id)
			if getErr != nil {
				return domain.AnnouncementRequest{}, getErr
			}
			if current.State == domain.AnnouncementRequestStateApproved {
				return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "someone else is sending this announcement right now"}
			}
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "claim for publish")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("claim announcement_request for publish: %w", err)
	}
	return ar, nil
}

// ReleaseAutoPublishClaim implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) ReleaseAutoPublishClaim(ctx context.Context, id string) error {
	if _, err := r.db.Exec(ctx, `UPDATE announcement_requests SET publish_claimed_on = NULL WHERE id = $1`, id); err != nil {
		return fmt.Errorf("release announcement_request auto-publish claim: %w", err)
	}
	return nil
}

// RevertToDraft implements AnnouncementRequestRepository. Callable from
// pending_approval, or from approved when the content changed — the state
// condition below prevents this racing a concurrent Approve or Publish. An
// approved request loses its approval and schedule, and is refused (409) while
// a send holds an active claim.
func (r *announcementRequestRepo) RevertToDraft(ctx context.Context, id string, req domain.UpdateAnnouncementRequestRequest) (domain.AnnouncementRequest, error) {
	query := `
		UPDATE announcement_requests SET
			state = 'draft',
			subject = COALESCE($2, subject),
			description = COALESCE($3, description),
			announcement_type = COALESCE($4::announcement_type_enum, announcement_type),
			audience_definition = CASE WHEN $5::boolean THEN $6 ELSE audience_definition END,
			resolved_project_ids = NULL, resolved_project_count = NULL,
			dry_run_case_id = NULL, dry_run_on = NULL, dry_run_by = NULL,
			submitted_by = NULL, submitted_by_email = NULL, submitted_on = NULL,
			approved_by = NULL, approved_by_email = NULL, approved_on = NULL,
			scheduled_on = NULL, publish_claimed_on = NULL,
			updated_on = NOW()
		WHERE id = $1 AND (state = 'pending_approval'
			OR (state = 'approved' AND (publish_claimed_on IS NULL
				OR publish_claimed_on <= NOW() - ($7 * INTERVAL '1 second'))))
		RETURNING ` + announcementRequestColumns

	audienceSet := len(req.AudienceDefinition) > 0
	var audience json.RawMessage
	if audienceSet {
		audience = req.AudienceDefinition
	} else {
		audience = json.RawMessage(`null`)
	}

	// An edit takes the announcement out of review, so the approval request
	// waiting on it is closed in the same transaction.
	var ar domain.AnnouncementRequest
	err := withTx(ctx, r.db, "revert announcement_request to draft", func(tx pgx.Tx) error {
		var scanErr error
		ar, scanErr = scanAnnouncementRequest(tx.QueryRow(ctx, query,
			id, req.Subject, req.Description, announcementTypeEnumValuePtr(req.IsSecurityAnnouncement), audienceSet, audience,
			PublishClaimStaleAfter.Seconds(),
		))
		if scanErr != nil {
			return scanErr
		}
		return cancelAnnouncementApproval(ctx, tx, id, req.ActorID)
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if current, getErr := r.Get(ctx, id); getErr == nil && current.State == domain.AnnouncementRequestStateApproved {
				return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "this announcement is being sent right now; edit it after the send ends"}
			}
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "revert to draft")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("revert announcement_request to draft: %w", err)
	}
	return ar, nil
}

// MarkPublished implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) MarkPublished(ctx context.Context, id, actorID, actorEmail string, caseIDs []string) (domain.AnnouncementRequest, error) {
	caseIDsJSON, err := json.Marshal(caseIDs)
	if err != nil {
		return domain.AnnouncementRequest{}, fmt.Errorf("marshal published case ids: %w", err)
	}
	query := `
		UPDATE announcement_requests SET
			state = 'published', published_by = $2, published_by_email = NULLIF($3, ''), published_on = NOW(),
			published_case_ids = $4, publish_claimed_on = NULL, updated_on = NOW()
		WHERE id = $1 AND state = 'approved'
		RETURNING ` + announcementRequestColumns

	ar, err := scanAnnouncementRequest(r.db.QueryRow(ctx, query, id, actorID, actorEmail, caseIDsJSON))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementRequest{}, r.onConflictOrNotFound(ctx, id, "publish")
		}
		return domain.AnnouncementRequest{}, fmt.Errorf("mark announcement_request published: %w", err)
	}
	return ar, nil
}

const announcementUpdateColumns = `u.id, u.announcement_request_id, u.content, u.created_by, u.created_by_email, u.created_on,
	u.state, u.posted_on,
	COALESCE((SELECT array_agg(d.case_id ORDER BY d.created_on) FROM announcement_request_update_deliveries d WHERE d.update_id = u.id), '{}'::text[]),
	(SELECT a.id::text FROM approval_request a WHERE a.entity_type = 'announcement_update' AND a.entity_id = u.id
		ORDER BY a.requested_on DESC LIMIT 1)`

func scanAnnouncementUpdate(row pgx.Row) (domain.AnnouncementRequestUpdate, error) {
	var u domain.AnnouncementRequestUpdate
	err := row.Scan(&u.ID, &u.AnnouncementRequestID, &u.Content, &u.CreatedBy, &u.CreatedByEmail, &u.CreatedOn,
		&u.State, &u.PostedOn, &u.PostedCaseIDs, &u.ApprovalID)
	return u, err
}

// CreateUpdate implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) CreateUpdate(ctx context.Context, announcementRequestID, content, createdBy, createdByEmail string) (domain.AnnouncementRequestUpdate, error) {
	var out domain.AnnouncementRequestUpdate
	err := withTx(ctx, r.db, "create announcement_request_update", func(tx pgx.Tx) error {
		var subject string
		if err := tx.QueryRow(ctx, `SELECT subject FROM announcement_requests WHERE id = $1::uuid FOR SHARE`, announcementRequestID).Scan(&subject); err != nil {
			return err
		}
		var id string
		if err := tx.QueryRow(ctx, `INSERT INTO announcement_request_updates (announcement_request_id, content, created_by, created_by_email, state)
			VALUES ($1, $2, $3, NULLIF($4, ''), 'pending_approval') RETURNING id::text`,
			announcementRequestID, content, createdBy, createdByEmail).Scan(&id); err != nil {
			return err
		}
		if err := openAnnouncementUpdateApproval(ctx, tx, id, subject, content, createdBy, createdByEmail); err != nil {
			return err
		}
		u, err := scanAnnouncementUpdate(tx.QueryRow(ctx, `SELECT `+announcementUpdateColumns+` FROM announcement_request_updates u WHERE u.id = $1::uuid`, id))
		out = u
		return err
	})
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, fmt.Errorf("create announcement_request_update: %w", err)
	}
	return out, nil
}

// ListUpdates implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) ListUpdates(ctx context.Context, announcementRequestID string) ([]domain.AnnouncementRequestUpdate, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+announcementUpdateColumns+`
		 FROM announcement_request_updates u
		 WHERE u.announcement_request_id = $1
		 ORDER BY u.created_on DESC`, announcementRequestID)
	if err != nil {
		return nil, fmt.Errorf("list announcement_request_updates: %w", err)
	}
	defer rows.Close()

	updates := []domain.AnnouncementRequestUpdate{}
	for rows.Next() {
		u, err := scanAnnouncementUpdate(rows)
		if err != nil {
			return nil, fmt.Errorf("scan announcement_request_update: %w", err)
		}
		updates = append(updates, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate announcement_request_updates: %w", err)
	}
	return updates, nil
}

// GetUpdate implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) GetUpdate(ctx context.Context, announcementRequestID, updateID string) (domain.AnnouncementRequestUpdate, error) {
	u, err := scanAnnouncementUpdate(r.db.QueryRow(ctx, `SELECT `+announcementUpdateColumns+`
		FROM announcement_request_updates u WHERE u.id = $2::uuid AND u.announcement_request_id = $1::uuid`, announcementRequestID, updateID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AnnouncementRequestUpdate{}, &apierror.NotFoundError{Msg: "announcement update not found: " + updateID}
	}
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, fmt.Errorf("get announcement_request_update: %w", err)
	}
	return u, nil
}

// ClaimUpdatePost implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) ClaimUpdatePost(ctx context.Context, announcementRequestID, updateID string, staleAfter time.Duration) (domain.AnnouncementRequestUpdate, error) {
	tag, err := r.db.Exec(ctx, `UPDATE announcement_request_updates SET post_claimed_on = NOW()
		WHERE id = $2::uuid AND announcement_request_id = $1::uuid AND state = 'approved'
			AND (post_claimed_on IS NULL OR post_claimed_on <= NOW() - ($3 * INTERVAL '1 second'))`,
		announcementRequestID, updateID, staleAfter.Seconds())
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, fmt.Errorf("claim announcement_request_update for posting: %w", err)
	}
	current, getErr := r.GetUpdate(ctx, announcementRequestID, updateID)
	if getErr != nil {
		return domain.AnnouncementRequestUpdate{}, getErr
	}
	if tag.RowsAffected() == 0 {
		if current.State == domain.AnnouncementUpdateApproved {
			return domain.AnnouncementRequestUpdate{}, &apierror.ConflictError{Msg: "someone else is posting this follow-up right now"}
		}
		return domain.AnnouncementRequestUpdate{}, &apierror.ConflictError{Msg: "only an approved follow-up can be posted, not " + current.State}
	}
	return current, nil
}

// ReleaseUpdatePostClaim implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) ReleaseUpdatePostClaim(ctx context.Context, announcementRequestID, updateID string) error {
	if _, err := r.db.Exec(ctx, `UPDATE announcement_request_updates SET post_claimed_on = NULL
		WHERE id = $2::uuid AND announcement_request_id = $1::uuid`, announcementRequestID, updateID); err != nil {
		return fmt.Errorf("release announcement_request_update post claim: %w", err)
	}
	return nil
}

// RecordUpdateDeliveries implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) RecordUpdateDeliveries(ctx context.Context, announcementRequestID, updateID string, caseIDs []string) (domain.AnnouncementRequestUpdate, error) {
	current, err := r.GetUpdate(ctx, announcementRequestID, updateID)
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, err
	}
	if current.State != domain.AnnouncementUpdateApproved {
		return domain.AnnouncementRequestUpdate{}, &apierror.ConflictError{Msg: "only an approved follow-up can be posted, not " + current.State}
	}
	if _, err := r.db.Exec(ctx, `INSERT INTO announcement_request_update_deliveries (update_id, case_id)
		SELECT $1::uuid, c FROM unnest($2::text[]) AS c ON CONFLICT DO NOTHING`, updateID, caseIDs); err != nil {
		return domain.AnnouncementRequestUpdate{}, fmt.Errorf("record announcement_request_update deliveries: %w", err)
	}
	return r.GetUpdate(ctx, announcementRequestID, updateID)
}

// MarkUpdatePosted implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) MarkUpdatePosted(ctx context.Context, announcementRequestID, updateID, actorID string) (domain.AnnouncementRequestUpdate, error) {
	tag, err := r.db.Exec(ctx, `UPDATE announcement_request_updates SET state = 'posted', posted_by = $3, posted_on = NOW(), post_claimed_on = NULL
		WHERE id = $2::uuid AND announcement_request_id = $1::uuid AND state = 'approved'`, announcementRequestID, updateID, actorID)
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, fmt.Errorf("mark announcement_request_update posted: %w", err)
	}
	current, getErr := r.GetUpdate(ctx, announcementRequestID, updateID)
	if getErr != nil {
		return domain.AnnouncementRequestUpdate{}, getErr
	}
	if tag.RowsAffected() == 0 {
		return domain.AnnouncementRequestUpdate{}, &apierror.ConflictError{Msg: "only an approved follow-up can be marked posted, not " + current.State}
	}
	return current, nil
}

// announcementRequestDeliveryColumns is the column list shared by every
// query returning a full delivery row, kept in one place so it can't drift
// out of sync with scanAnnouncementRequestDelivery's field order.
const announcementRequestDeliveryColumns = `
	id, announcement_request_id, project_id, case_id, status, error_message, created_on, updated_on`

func scanAnnouncementRequestDelivery(row pgx.Row) (domain.AnnouncementRequestDelivery, error) {
	var d domain.AnnouncementRequestDelivery
	if err := row.Scan(
		&d.ID, &d.AnnouncementRequestID, &d.ProjectID, &d.CaseID, &d.Status, &d.ErrorMessage,
		&d.CreatedOn, &d.UpdatedOn,
	); err != nil {
		return domain.AnnouncementRequestDelivery{}, err
	}
	return d, nil
}

// UpsertDeliveries implements AnnouncementRequestRepository. Runs every
// input's upsert inside one transaction — a Publish fan-out pass either
// records completely or not at all, never a partial batch that could leave
// this table disagreeing with what the caller's own in-memory tally says
// happened for that same pass.
func (r *announcementRequestRepo) UpsertDeliveries(ctx context.Context, announcementRequestID string, deliveries []domain.RecordAnnouncementRequestDeliveryInput) ([]domain.AnnouncementRequestDelivery, error) {
	if len(deliveries) == 0 {
		return nil, nil
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("upsert announcement_request_deliveries: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	query := `
		INSERT INTO announcement_request_deliveries
			(announcement_request_id, project_id, case_id, status, error_message)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (announcement_request_id, project_id) DO UPDATE SET
			case_id = EXCLUDED.case_id,
			status = EXCLUDED.status,
			error_message = EXCLUDED.error_message,
			updated_on = NOW()
		RETURNING ` + announcementRequestDeliveryColumns

	results := make([]domain.AnnouncementRequestDelivery, 0, len(deliveries))
	for _, d := range deliveries {
		row, err := scanAnnouncementRequestDelivery(tx.QueryRow(ctx, query,
			announcementRequestID, d.ProjectID, d.CaseID, d.Status, d.ErrorMessage,
		))
		if err != nil {
			return nil, fmt.Errorf("upsert announcement_request_delivery for project %s: %w", d.ProjectID, err)
		}
		results = append(results, row)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("upsert announcement_request_deliveries: commit: %w", err)
	}
	return results, nil
}

// ListDeliveries implements AnnouncementRequestRepository.
func (r *announcementRequestRepo) ListDeliveries(ctx context.Context, announcementRequestID string) ([]domain.AnnouncementRequestDelivery, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+announcementRequestDeliveryColumns+`
		 FROM announcement_request_deliveries
		 WHERE announcement_request_id = $1
		 ORDER BY created_on`, announcementRequestID)
	if err != nil {
		return nil, fmt.Errorf("list announcement_request_deliveries: %w", err)
	}
	defer rows.Close()

	deliveries := []domain.AnnouncementRequestDelivery{}
	for rows.Next() {
		d, err := scanAnnouncementRequestDelivery(rows)
		if err != nil {
			return nil, fmt.Errorf("scan announcement_request_delivery: %w", err)
		}
		deliveries = append(deliveries, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate announcement_request_deliveries: %w", err)
	}
	return deliveries, nil
}
