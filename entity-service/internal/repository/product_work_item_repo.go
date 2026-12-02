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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Creation request statuses and kinds (work_item_creation_request, migration 0312_product_discussions.sql).
const (
	CreationStatusPending       = "PENDING"
	CreationStatusGitHubCreated = "GITHUB_CREATED"
	CreationStatusCompleted     = "COMPLETED"
	CreationStatusFailed        = "FAILED"
)

// ErrIssueClaimed is returned by RecordGitHubCreated when another creation request already records
// the same GitHub issue: one issue belongs to one request.
var ErrIssueClaimed = errors.New("github issue already recorded by another creation request")

// CreationInFlight reports whether another attempt holds the row, the one lease rule every caller
// shares. A PENDING row counts as held for lease when it has recorded no outcome and for
// ambiguousLease when it carries an ambiguity note (zero disables that gate). A GITHUB_CREATED row
// is held for lease while its tail runs (no note); a note written by a failed tail frees it at once.
func CreationInFlight(cr CreationRequest, lease, ambiguousLease time.Duration) bool {
	// updated_on is the database's NOW(), so the age is measured on the database clock (ReadAt);
	// the app clock is only the fallback for a request built by hand.
	var age time.Duration
	if cr.ReadAt.IsZero() {
		age = time.Since(cr.UpdatedOn)
	} else {
		age = cr.ReadAt.Sub(cr.UpdatedOn)
	}
	switch cr.Status {
	case CreationStatusPending:
		return (cr.Error == nil && age < lease) || (cr.Error != nil && age < ambiguousLease)
	case CreationStatusGitHubCreated:
		return cr.Error == nil && age < lease
	}
	return false
}

// ProductWorkItemCase is what creating a product work item needs to know about
// its case, read in one statement. The footer fields are computed here from the
// database, the same values the portal backend derived from GetCase.
type ProductWorkItemCase struct {
	ID         string
	Number     string
	InternalID string
	State      domain.CaseState
	WorkState  domain.CaseWorkState
	ProjectID  *string
	AccountID  *string
	// ProductName is the deployed product's catalogue name, DisplayName its
	// versioned display name; both "" when the case has no deployed product.
	ProductName string
	DisplayName string
	// ProductSlug is "<product code>-<version>" when the case names a deployment
	// and its deployed product has both, else "".
	ProductSlug string
	// Team is the account's CRE team name, "" when the account has none (the
	// footer then says undefined, as it always has on Postgres).
	Team string
}

// CreationRequest is one work_item_creation_request row.
type CreationRequest struct {
	ID               string
	CaseID           string
	IdempotencyKey   string
	RequestHash      string
	Kind             string
	Status           string
	GitHubOwner      *string
	GitHubRepository *string
	GitHubNumber     *int
	GitHubNodeID     *string
	GitHubHTMLURL    *string
	WorkItemID       *string
	Response         json.RawMessage
	Error            *string
	CreatedOn        time.Time
	UpdatedOn        time.Time
	// ReadAt is the database's statement_timestamp() when the row was read (zero for a hand-built value); the
	// lease age is ReadAt - UpdatedOn, both on the database clock.
	ReadAt time.Time
	// CreatedBy is the requester's email (the actor that inserted the row).
	CreatedBy string

	// Inserted is true when this call created the row.
	Inserted bool
	// RetryOfFailed is true when the row was FAILED (a definite failure) and this
	// call has claimed it for a retry.
	RetryOfFailed bool
	// InFlight is true when another attempt holds the row (CreationInFlight). A GITHUB_CREATED
	// or PENDING row that is not in flight is claimed by Begin for this call; exactly one caller
	// gets it.
	InFlight bool
}

// BeginCreationParams are the arguments of BeginCreationRequest.
type BeginCreationParams struct {
	CaseID, Key, Hash, Kind, Actor string
	// Lease is how long a PENDING attempt without a recorded outcome counts as
	// in flight.
	Lease time.Duration
	// AmbiguousLease is the least time since its last write before a PENDING row
	// that carries an ambiguity note (Error set) may be resumed by another
	// attempt; shorter than that it counts as in flight. Zero disables the gate.
	AmbiguousLease time.Duration
	// Snapshot is what an unfinished request keeps in the row's response column for the
	// reconcile's recovery (it searches GitHub by title): the kind and the title, never the
	// description or any other issue text. COMPLETED replaces it with the answer, an abandoned
	// request drops it. The insert stores it; a claim of a row that lost it (a FAILED one) puts it back.
	Snapshot []byte
}

// GitHubIssueRef is the GitHub issue a creation request recorded.
type GitHubIssueRef struct {
	Owner, Repository string
	Number            int
	NodeID, HTMLURL   string
}

// RegisterParams are the arguments of RegisterProductDiscussion and RegisterUntrackedPatch.
type RegisterParams struct {
	RequestID string
	CaseID    string
	CaseKey   string // idempotency key, for the advisory lock
	Actor     string
	// ActorEmail is the caller's email (comment author, opened_by_email).
	ActorEmail string

	Issue GitHubIssueRef
	// GitHubCreatedOn is the issue's created_at as GitHub reports it; nil when
	// the detail read failed.
	GitHubCreatedOn *time.Time

	// Product discussion only.
	Title          string
	Priority       string
	Category       string
	ABTTeam        string
	PublicIssueURL string
	Labels         []string

	// Respond builds the stored and returned response. workItemID and number are
	// "" for an untracked patch.
	Respond func(workItemID, number string) any
}

// RegisterOutcome is what a registration or completion produced.
type RegisterOutcome struct {
	Response json.RawMessage
	// Replayed is true when the request was already COMPLETED (a concurrent or
	// earlier attempt won) and nothing was written; Response is then the stored one.
	Replayed bool
	// WorkItemID and Number name the registered product discussion (RegisterProductDiscussion).
	WorkItemID, Number string
}

// ProductWorkItemRepository holds the database steps of POST
// /cases/{id}/product-work-items.
type ProductWorkItemRepository interface {
	LoadCase(ctx context.Context, caseID string) (ProductWorkItemCase, error)
	// BeginCreationRequest inserts the PENDING row (or finds the existing one)
	// and claims it for this attempt, in one short transaction under an advisory
	// lock on (case, key).
	BeginCreationRequest(ctx context.Context, p BeginCreationParams) (CreationRequest, error)
	// IssueClaims returns who claims a GitHub issue: the creation requests that record it (any
	// status) and whether a product discussion is linked to it.
	IssueClaims(ctx context.Context, owner, repository string, number int) (IssueClaims, error)
	// RecordGitHubCreated records the issue on the request (GITHUB_CREATED, a fresh lease for its
	// tail). It is ErrIssueClaimed when another creation request already records that issue: one
	// issue belongs to one request.
	RecordGitHubCreated(ctx context.Context, requestID, actor string, ref GitHubIssueRef) error
	// RecordOutcome records a failure: definite true marks the request FAILED (the
	// issue certainly was not created); false leaves it PENDING with the note, so
	// the next attempt looks for the issue before creating again. On a GITHUB_CREATED request
	// (a failed tail) only a non-definite outcome is written: the note frees it at once, the
	// status stays.
	RecordOutcome(ctx context.Context, requestID, actor, note string, definite bool) error
	// AbandonCreation marks an unfinished request (PENDING, or GITHUB_CREATED when its
	// registration can never succeed) FAILED for good with the reason in its error column, and
	// removes its stored snapshot, so nothing of it is looked at again. A request that recorded an
	// issue keeps the issue's columns, so the issue stays claimed.
	AbandonCreation(ctx context.Context, requestID, actor, note string) error
	// RegisterProductDiscussion writes the product discussion, its GitHub link and its case
	// link in one transaction and records work_item_id on the request (status stays
	// GITHUB_CREATED). If the request already has a work item it writes nothing and
	// returns that one, so a retry never inserts a second.
	RegisterProductDiscussion(ctx context.Context, p RegisterParams) (RegisterOutcome, error)
	// CompleteRequest marks the request COMPLETED with the stored response, after the
	// case's work note (and patch tag) were written through the case service.
	CompleteRequest(ctx context.Context, p RegisterParams) (RegisterOutcome, error)
	// FindTwinCreations returns the other creation requests of the same case, requester and
	// request hash created within p.Within of p.Around (before or after) that are unfinished
	// (PENDING or GITHUB_CREATED) or COMPLETED, oldest first. It only reads.
	FindTwinCreations(ctx context.Context, p TwinCreationParams) ([]CreationRequest, error)
	// CompleteServedRequest marks a PENDING or GITHUB_CREATED request COMPLETED with the answer
	// (and work item) of the twin that served it; servedBy is that request's id.
	CompleteServedRequest(ctx context.Context, requestID, actor, servedBy string, workItemID *string, response json.RawMessage) error
	// ListStaleCreations lists, by id after afterID, the unfinished creation requests
	// that carry a stored request, were last written more than olderThan ago and
	// created less than newerThan ago.
	ListStaleCreations(ctx context.Context, afterID string, olderThan, newerThan time.Duration, limit int) ([]CreationRequest, error)
}

// TwinCreationParams are the arguments of FindTwinCreations.
type TwinCreationParams struct {
	CaseID, Requester, Hash, ExcludeID string
	Around                             time.Time
	Within                             time.Duration
}

// IssueClaims is what holds a GitHub issue: the creation requests recording it and whether a
// product discussion is linked to it.
type IssueClaims struct {
	Linked   bool
	Requests []CreationRequest
}

type productWorkItemRepo struct {
	db *Scoped
}

// NewProductWorkItemRepository returns the Postgres implementation.
func NewProductWorkItemRepository(db *Scoped) ProductWorkItemRepository {
	return &productWorkItemRepo{db: db}
}

// LoadCase implements ProductWorkItemRepository. Only a case-like work item
// answers, as GetCaseByID does; any other id is "case not found".
func (r *productWorkItemRepo) LoadCase(ctx context.Context, caseID string) (ProductWorkItemCase, error) {
	ctx = WithSystemIdentity(ctx)
	var c ProductWorkItemCase
	var internalID, state, workState, prodName, dispName, slug, team *string
	err := r.db.QueryRow(ctx, `
		SELECT wi.id::TEXT, wi.number, wi.wso2_id, `+caseLikeStateColumn+`, `+caseLikeWorkStateColumn+`,
		       wi.project_id::TEXT, wi.account_id::TEXT,
		       prod.name, prod.name || COALESCE(' ' || pv.version, ''),
		       CASE WHEN wi.deployment_id IS NOT NULL
		             AND NULLIF(BTRIM(prod.code), '') IS NOT NULL AND NULLIF(BTRIM(pv.version), '') IS NOT NULL
		            THEN BTRIM(prod.code) || '-' || BTRIM(pv.version) END,
		       NULLIF(BTRIM(cre.name), '')
		FROM work_item wi
		LEFT JOIN "case" c ON c.id = wi.id
		`+caseLikeJoins+`
		LEFT JOIN account a ON a.id = wi.account_id
		LEFT JOIN "group" cre ON cre.id = a.cre_team_id
		LEFT JOIN deployed_product dp ON dp.id = wi.deployed_product_id
		LEFT JOIN product prod ON prod.id = dp.product_id
		LEFT JOIN product_version pv ON pv.id = dp.version_id
		WHERE wi.id = $1::uuid AND wi.type = ANY(`+caseLikeWorkItemTypes+`)`, caseID,
	).Scan(&c.ID, &c.Number, &internalID, &state, &workState, &c.ProjectID, &c.AccountID, &prodName, &dispName, &slug, &team)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProductWorkItemCase{}, &apierror.NotFoundError{Msg: "case not found"}
	}
	if err != nil {
		return ProductWorkItemCase{}, fmt.Errorf("load case for product work item: %w", err)
	}
	c.InternalID = stringOrEmpty(internalID)
	c.ProductName = strings.TrimSpace(stringOrEmpty(prodName))
	c.DisplayName = strings.TrimSpace(stringOrEmpty(dispName))
	c.ProductSlug = stringOrEmpty(slug)
	c.Team = stringOrEmpty(team)
	if state != nil {
		c.State = domain.CaseState(strings.ToLower(*state))
	}
	if workState != nil {
		c.WorkState = domain.CaseWorkState(strings.ToLower(*workState))
	}
	return c, nil
}

const creationRequestColumns = `id::TEXT, case_id::TEXT, idempotency_key, request_hash, kind, status,
	github_owner, github_repository, github_issue_number, github_node_id, github_html_url,
	work_item_id::TEXT, response, error, created_on, updated_on, created_by, statement_timestamp()`

func scanCreationRequest(row pgx.Row) (CreationRequest, error) {
	var cr CreationRequest
	var resp []byte
	err := row.Scan(&cr.ID, &cr.CaseID, &cr.IdempotencyKey, &cr.RequestHash, &cr.Kind, &cr.Status,
		&cr.GitHubOwner, &cr.GitHubRepository, &cr.GitHubNumber, &cr.GitHubNodeID, &cr.GitHubHTMLURL,
		&cr.WorkItemID, &resp, &cr.Error, &cr.CreatedOn, &cr.UpdatedOn, &cr.CreatedBy, &cr.ReadAt)
	if len(resp) > 0 {
		cr.Response = json.RawMessage(resp)
	}
	return cr, err
}

// lockCreationKey takes the transaction-scoped advisory lock that serialises the
// database steps of every attempt for one (case, key). It is held to the end of
// the transaction and never across the GitHub call.
func lockCreationKey(ctx context.Context, tx pgx.Tx, caseID, key string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1 || ':' || $2, 0))`, caseID, key); err != nil {
		return fmt.Errorf("lock creation request: %w", err)
	}
	return nil
}

// BeginCreationRequest implements ProductWorkItemRepository.
func (r *productWorkItemRepo) BeginCreationRequest(ctx context.Context, p BeginCreationParams) (CreationRequest, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (CreationRequest, error) {
		if err := lockCreationKey(ctx, tx, p.CaseID, p.Key); err != nil {
			return CreationRequest{}, err
		}
		cr, err := scanCreationRequest(tx.QueryRow(ctx, `
			INSERT INTO work_item_creation_request (idempotency_key, case_id, request_hash, kind, created_by, updated_by, response)
			VALUES ($1, $2::uuid, $3, $4, $5, $5, $6::jsonb)
			ON CONFLICT (case_id, idempotency_key) DO NOTHING
			RETURNING `+creationRequestColumns, p.Key, p.CaseID, p.Hash, p.Kind, p.Actor, snapshotArg(p.Snapshot)))
		if err == nil {
			cr.Inserted = true
			return cr, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return CreationRequest{}, fmt.Errorf("insert creation request: %w", err)
		}
		// Fresh read under the lock: another attempt may have moved the row on.
		cr, err = scanCreationRequest(tx.QueryRow(ctx,
			`SELECT `+creationRequestColumns+` FROM work_item_creation_request WHERE case_id = $1::uuid AND idempotency_key = $2 FOR UPDATE`,
			p.CaseID, p.Key))
		if err != nil {
			return CreationRequest{}, fmt.Errorf("read creation request: %w", err)
		}
		if cr.RequestHash != p.Hash {
			return cr, nil // the caller answers 409 idempotency_key_reused; nothing is claimed
		}
		if CreationInFlight(cr, p.Lease, p.AmbiguousLease) {
			cr.InFlight = true
			return cr, nil
		}
		keepStatus := ""
		switch cr.Status {
		case CreationStatusPending:
		case CreationStatusGitHubCreated:
			// Its tail is claimed like a PENDING attempt: one runner at a time.
			keepStatus = CreationStatusGitHubCreated
		case CreationStatusFailed:
			if cr.GitHubNumber != nil {
				// Abandoned after its issue was recorded: it resumes where it knows the issue.
				keepStatus = CreationStatusGitHubCreated
				cr.Status = CreationStatusGitHubCreated
			} else {
				// A definite failure: this attempt retries the create.
				cr.Status = CreationStatusPending
				cr.RetryOfFailed = true
			}
		default:
			return cr, nil // COMPLETED needs no claim
		}
		// Claim: a fresh lease for this attempt and no recorded outcome.
		if _, err := tx.Exec(ctx, `
			UPDATE work_item_creation_request SET status = COALESCE(NULLIF($4, ''), 'PENDING'), error = NULL, updated_on = NOW(), updated_by = $2,
			       response = COALESCE(response, $3::jsonb)
			WHERE id = $1::uuid`, cr.ID, p.Actor, snapshotArg(p.Snapshot), keepStatus); err != nil {
			return CreationRequest{}, fmt.Errorf("claim creation request: %w", err)
		}
		cr.Error = nil
		return cr, nil
	})
}

// IssueClaims implements ProductWorkItemRepository.
func (r *productWorkItemRepo) IssueClaims(ctx context.Context, owner, repository string, number int) (IssueClaims, error) {
	ctx = WithSystemIdentity(ctx)
	var out IssueClaims
	if err := r.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM github_issue_link
		                WHERE lower(owner) = lower($1) AND lower(repository) = lower($2) AND issue_number = $3)`,
		owner, repository, number).Scan(&out.Linked); err != nil {
		return IssueClaims{}, fmt.Errorf("check issue linked: %w", err)
	}
	rows, err := r.db.Query(ctx, `
		SELECT `+creationRequestColumns+` FROM work_item_creation_request
		 WHERE lower(github_owner) = lower($1) AND lower(github_repository) = lower($2) AND github_issue_number = $3
		 ORDER BY created_on, id`, owner, repository, number)
	if err != nil {
		return IssueClaims{}, fmt.Errorf("list issue claims: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		cr, err := scanCreationRequest(rows)
		if err != nil {
			return IssueClaims{}, fmt.Errorf("scan issue claim: %w", err)
		}
		out.Requests = append(out.Requests, cr)
	}
	return out, rows.Err()
}

// RecordGitHubCreated implements ProductWorkItemRepository. The issue is locked while it is
// recorded, so two requests (a retry and a twin that both found it) cannot both record it.
func (r *productWorkItemRepo) RecordGitHubCreated(ctx context.Context, requestID, actor string, ref GitHubIssueRef) error {
	ctx = WithSystemIdentity(ctx)
	_, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) (struct{}, error) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('issue:' || lower($1::text) || '/' || lower($2::text) || '#' || $3::int::text, 0))`,
			ref.Owner, ref.Repository, ref.Number); err != nil {
			return struct{}{}, fmt.Errorf("lock github issue: %w", err)
		}
		var taken bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM work_item_creation_request
			                WHERE id <> $4::uuid AND lower(github_owner) = lower($1) AND lower(github_repository) = lower($2)
			                  AND github_issue_number = $3)`, ref.Owner, ref.Repository, ref.Number, requestID).Scan(&taken); err != nil {
			return struct{}{}, fmt.Errorf("check github issue recorded: %w", err)
		}
		if taken {
			return struct{}{}, ErrIssueClaimed
		}
		tag, err := tx.Exec(ctx, `
			UPDATE work_item_creation_request
			   SET status = 'GITHUB_CREATED', github_owner = $2, github_repository = $3, github_issue_number = $4,
			       github_node_id = NULLIF($5, ''), github_html_url = NULLIF($6, ''), error = NULL,
			       updated_on = NOW(), updated_by = $7
			 WHERE id = $1::uuid AND status IN ('PENDING', 'GITHUB_CREATED')`,
			requestID, ref.Owner, ref.Repository, ref.Number, ref.NodeID, ref.HTMLURL, actor)
		if err != nil {
			return struct{}{}, fmt.Errorf("record github created: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return struct{}{}, fmt.Errorf("record github created: creation request %s is not pending", requestID)
		}
		return struct{}{}, nil
	})
	if errors.Is(err, ErrIssueClaimed) {
		return ErrIssueClaimed
	}
	return err
}

// RecordOutcome implements ProductWorkItemRepository.
func (r *productWorkItemRepo) RecordOutcome(ctx context.Context, requestID, actor, note string, definite bool) error {
	ctx = WithSystemIdentity(ctx)
	status := CreationStatusPending
	if definite {
		status = CreationStatusFailed
	}
	if len(note) > 500 {
		note = note[:500]
	}
	_, err := r.db.Exec(ctx, `
		UPDATE work_item_creation_request
		   SET status = CASE WHEN status = 'GITHUB_CREATED' THEN status ELSE $2 END, error = $3, updated_on = NOW(), updated_by = $4
		 WHERE id = $1::uuid AND (status IN ('PENDING', 'FAILED') OR (status = 'GITHUB_CREATED' AND NOT $5::boolean))`,
		requestID, status, note, actor, definite)
	if err != nil {
		return fmt.Errorf("record creation outcome: %w", err)
	}
	return nil
}

// AbandonCreation implements ProductWorkItemRepository.
func (r *productWorkItemRepo) AbandonCreation(ctx context.Context, requestID, actor, note string) error {
	ctx = WithSystemIdentity(ctx)
	if len(note) > 500 {
		note = note[:500]
	}
	_, err := r.db.Exec(ctx, `
		UPDATE work_item_creation_request SET status = 'FAILED', error = $2, response = NULL, updated_on = NOW(), updated_by = $3
		 WHERE id = $1::uuid AND status IN ('PENDING', 'FAILED')`, requestID, note, actor)
	if err != nil {
		return fmt.Errorf("abandon creation request: %w", err)
	}
	return nil
}

// lockedRequest re-reads the creation request under the advisory lock and
// reports a COMPLETED one so registration never runs twice. workItemID is the
// work item already registered for the request, "" if none.
func lockedRequest(ctx context.Context, tx pgx.Tx, p RegisterParams) (done *RegisterOutcome, workItemID string, err error) {
	if err := lockCreationKey(ctx, tx, p.CaseID, p.CaseKey); err != nil {
		return nil, "", err
	}
	var status string
	var resp []byte
	var wi *string
	err = tx.QueryRow(ctx, `SELECT status, response, work_item_id::text FROM work_item_creation_request WHERE id = $1::uuid FOR UPDATE`, p.RequestID).Scan(&status, &resp, &wi)
	if err != nil {
		return nil, "", fmt.Errorf("re-read creation request: %w", err)
	}
	if status == CreationStatusCompleted {
		return &RegisterOutcome{Response: json.RawMessage(resp), Replayed: true}, "", nil
	}
	if wi != nil {
		workItemID = *wi
	}
	return nil, workItemID, nil
}

// RegisterProductDiscussion implements ProductWorkItemRepository: the product discussion, its
// GitHub link and its case link in one transaction, and work_item_id on the request
// (status stays GITHUB_CREATED until CompleteRequest). It never sets a
// work_item.github_* column: migration 0206's trigger would forward the case's
// comments to the product repository.
func (r *productWorkItemRepo) RegisterProductDiscussion(ctx context.Context, p RegisterParams) (RegisterOutcome, error) {
	if strings.TrimSpace(p.CaseID) == "" {
		return RegisterOutcome{}, &apierror.ValidationError{Msg: "A case is required to register a product discussion."}
	}
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (RegisterOutcome, error) {
		done, existing, err := lockedRequest(ctx, tx, p)
		if err != nil {
			return RegisterOutcome{}, err
		}
		if done != nil {
			return *done, nil
		}
		if existing != "" {
			var number string
			if err := tx.QueryRow(ctx, `SELECT number FROM work_item WHERE id = $1::uuid`, existing).Scan(&number); err != nil {
				return RegisterOutcome{}, fmt.Errorf("read registered work item: %w", err)
			}
			return RegisterOutcome{WorkItemID: existing, Number: number}, nil
		}
		workItemID, number, err := insertProductDiscussionRows(ctx, tx, productDiscussionRows{
			CaseID: p.CaseID, Actor: p.ActorEmail, Title: p.Title, Priority: p.Priority, Category: p.Category,
			OpenedByEmail: p.ActorEmail, ABTTeam: p.ABTTeam, PublicIssueURL: p.PublicIssueURL,
			Issue: p.Issue, Labels: p.Labels, GitHubCreatedOn: p.GitHubCreatedOn, LinkSource: "CREATION",
			ResolveOpenedByUser: true,
		})
		if errors.Is(err, ErrGitHubIssueAlreadyLinked) {
			return RegisterOutcome{}, &apierror.ConflictError{Msg: "This GitHub issue is already linked to another work item."}
		}
		if err != nil {
			return RegisterOutcome{}, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE work_item_creation_request
			   SET work_item_id = $2::uuid, github_node_id = COALESCE(NULLIF($3, ''), github_node_id),
			       github_html_url = COALESCE(NULLIF($4, ''), github_html_url), updated_on = NOW(), updated_by = $5
			 WHERE id = $1::uuid`, p.RequestID, workItemID, p.Issue.NodeID, p.Issue.HTMLURL, p.Actor); err != nil {
			return RegisterOutcome{}, fmt.Errorf("record work item on creation request: %w", err)
		}
		return RegisterOutcome{WorkItemID: workItemID, Number: number}, nil
	})
}

// CompleteRequest implements ProductWorkItemRepository.
func (r *productWorkItemRepo) CompleteRequest(ctx context.Context, p RegisterParams) (RegisterOutcome, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (RegisterOutcome, error) {
		done, existing, err := lockedRequest(ctx, tx, p)
		if err != nil {
			return RegisterOutcome{}, err
		}
		if done != nil {
			return *done, nil
		}
		var wi *string
		var number string
		if existing != "" {
			if err := tx.QueryRow(ctx, `SELECT number FROM work_item WHERE id = $1::uuid`, existing).Scan(&number); err != nil {
				return RegisterOutcome{}, fmt.Errorf("read registered work item: %w", err)
			}
			wi = &existing
		}
		response, err := json.Marshal(p.Respond(existing, number))
		if err != nil {
			return RegisterOutcome{}, fmt.Errorf("marshal response: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE work_item_creation_request
			   SET status = 'COMPLETED', work_item_id = $2::uuid, response = $3::jsonb, error = NULL,
			       github_owner = $4, github_repository = $5, github_issue_number = $6,
			       github_node_id = COALESCE(NULLIF($7, ''), github_node_id), github_html_url = COALESCE(NULLIF($8, ''), github_html_url),
			       updated_on = NOW(), updated_by = $9
			 WHERE id = $1::uuid`,
			p.RequestID, wi, response, p.Issue.Owner, p.Issue.Repository, p.Issue.Number, p.Issue.NodeID, p.Issue.HTMLURL, p.Actor); err != nil {
			return RegisterOutcome{}, fmt.Errorf("complete creation request: %w", err)
		}
		return RegisterOutcome{Response: response, WorkItemID: existing, Number: number}, nil
	})
}

// snapshotArg is the jsonb argument for a snapshot: NULL when there is none.
func snapshotArg(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// FindTwinCreations implements ProductWorkItemRepository.
func (r *productWorkItemRepo) FindTwinCreations(ctx context.Context, p TwinCreationParams) ([]CreationRequest, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT `+creationRequestColumns+` FROM work_item_creation_request
		 WHERE case_id = $1::uuid AND created_by = $2 AND request_hash = $3 AND id <> $4::uuid
		   AND status IN ('PENDING', 'GITHUB_CREATED', 'COMPLETED')
		   AND created_on > $5::timestamptz - make_interval(secs => $6)
		   AND created_on < $5::timestamptz + make_interval(secs => $6)
		 ORDER BY created_on, id`,
		p.CaseID, p.Requester, p.Hash, p.ExcludeID, p.Around, p.Within.Seconds())
	if err != nil {
		return nil, fmt.Errorf("find twin creation requests: %w", err)
	}
	defer rows.Close()
	var out []CreationRequest
	for rows.Next() {
		cr, err := scanCreationRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("scan twin creation request: %w", err)
		}
		out = append(out, cr)
	}
	return out, rows.Err()
}

// CompleteServedRequest implements ProductWorkItemRepository.
func (r *productWorkItemRepo) CompleteServedRequest(ctx context.Context, requestID, actor, servedBy string, workItemID *string, response json.RawMessage) error {
	ctx = WithSystemIdentity(ctx)
	_, err := r.db.Exec(ctx, `
		UPDATE work_item_creation_request
		   SET status = 'COMPLETED', work_item_id = $2::uuid, response = $3::jsonb, error = $4,
		       updated_on = NOW(), updated_by = $5
		 WHERE id = $1::uuid AND status IN ('PENDING', 'GITHUB_CREATED')`,
		requestID, workItemID, string(response), "served by creation request "+servedBy, actor)
	if err != nil {
		return fmt.Errorf("complete served creation request: %w", err)
	}
	return nil
}

// ListStaleCreations implements ProductWorkItemRepository.
func (r *productWorkItemRepo) ListStaleCreations(ctx context.Context, afterID string, olderThan, newerThan time.Duration, limit int) ([]CreationRequest, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT `+creationRequestColumns+` FROM work_item_creation_request
		 WHERE status IN ('PENDING', 'GITHUB_CREATED') AND response IS NOT NULL
		   AND updated_on < NOW() - make_interval(secs => $2)
		   AND created_on > NOW() - make_interval(secs => $3)
		   AND ($1::text = '' OR id > NULLIF($1::text, '')::uuid)
		 ORDER BY id LIMIT $4`, afterID, olderThan.Seconds(), newerThan.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("list stale creation requests: %w", err)
	}
	defer rows.Close()
	var out []CreationRequest
	for rows.Next() {
		cr, err := scanCreationRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("scan stale creation request: %w", err)
		}
		out = append(out, cr)
	}
	return out, rows.Err()
}

// ErrGitHubIssueAlreadyLinked is returned by insertProductDiscussionRows when the
// GitHub issue (or its node id) already has a github_issue_link row.
var ErrGitHubIssueAlreadyLinked = errors.New("github issue already linked to a work item")

// productDiscussionRows is everything the shared product discussion insert writes: the
// work_item copied from the case, product_discussion, github_issue_link and the
// AFFECTS link to the case.
type productDiscussionRows struct {
	CaseID, Actor, Title, Priority, Category string
	OpenedByEmail, ABTTeam, PublicIssueURL   string
	Issue                                    GitHubIssueRef
	// State is OPEN or CLOSED; "" means OPEN.
	State, StateReason                               string
	Labels                                           []string
	GitHubCreatedOn, GitHubUpdatedOn, GitHubClosedOn *time.Time
	// LinkSource is the AFFECTS link's source: CREATION, MANUAL or BACKFILL.
	LinkSource string
	// Unmatched registers the issue without a case (backfill only): no account,
	// project or AFFECTS link. CaseID must then be "", and must be set otherwise;
	// an empty CaseID without Unmatched is an error, never an unmatched item.
	Unmatched bool
	// ResolveOpenedByUser sets opened_by_user_id from OpenedByEmail. True only
	// where the email is the authenticated caller's (the create path); false
	// where it was read from a user-editable issue body (registered from GitHub).
	ResolveOpenedByUser bool
}

// errProductDiscussionCaseRequired is returned when a product discussion is registered
// with no case and without asking for an unmatched one.
var errProductDiscussionCaseRequired = errors.New("a case id is required to register a product discussion (Unmatched was not set)")

// insertProductDiscussionRows writes the four rows of a product discussion inside tx (three
// when Unmatched: an unmatched issue has no case, so no account, project or
// AFFECTS link) and
// returns the new work item's id and PD number. It never sets a work_item.github_*
// column (migration 0206's trigger would push the case's comments to the
// repository). A github_issue_link unique violation (23505) is
// ErrGitHubIssueAlreadyLinked; the transaction is then unusable and the caller
// must return the error so it rolls back.
func insertProductDiscussionRows(ctx context.Context, tx pgx.Tx, in productDiscussionRows) (workItemID, number string, err error) {
	if in.Unmatched != (in.CaseID == "") {
		return "", "", errProductDiscussionCaseRequired
	}
	if in.Unmatched {
		// Unmatched (backfill): no case to copy the account and project from, and
		// no AFFECTS link; the issue shows up in the unmatched list.
		err = tx.QueryRow(ctx, `
			INSERT INTO work_item (created_on, updated_on, created_by, updated_by, number, subject, type)
			VALUES (NOW(), NOW(), $1, $1, next_work_item_number('PRODUCT_DISCUSSION'), $2, 'PRODUCT_DISCUSSION')
			RETURNING id::TEXT, number`, in.Actor, in.Title).Scan(&workItemID, &number)
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO work_item (created_on, updated_on, created_by, updated_by, number, subject, type, account_id, project_id)
			SELECT NOW(), NOW(), $2, $2, next_work_item_number('PRODUCT_DISCUSSION'), $3, 'PRODUCT_DISCUSSION', c.account_id, c.project_id
			  FROM work_item c WHERE c.id = $1::uuid
			RETURNING id::TEXT, number`, in.CaseID, in.Actor, in.Title).Scan(&workItemID, &number)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", &apierror.NotFoundError{Msg: "case not found"}
	}
	if err != nil {
		return "", "", fmt.Errorf("insert product discussion work item: %w", err)
	}
	// The footer values come from the user-editable issue body: cap them to the
	// column widths (migration 0312_product_discussions.sql) so a long line cannot fail the insert.
	priority := truncateColumn(in.Priority, 50)
	category := truncateColumn(in.Category, 100)
	openedByEmail := truncateColumn(in.OpenedByEmail, 255)
	abtTeam := truncateColumn(in.ABTTeam, 255)
	if _, err := tx.Exec(ctx, `
		INSERT INTO product_discussion (id, priority, category, opened_by_user_id, opened_by_email, abt_team, public_issue_url)
		VALUES ($1::uuid, NULLIF($2, ''), NULLIF($3, ''),
		        CASE WHEN $7::boolean THEN (SELECT u.id FROM "user" u WHERE LOWER(u.email) = LOWER($4) ORDER BY u.id LIMIT 1) END,
		        NULLIF($4, ''), NULLIF($5, ''), NULLIF($6, ''))`,
		workItemID, priority, category, openedByEmail, abtTeam, in.PublicIssueURL, in.ResolveOpenedByUser); err != nil {
		return "", "", fmt.Errorf("insert product discussion: %w", err)
	}
	if in.Labels == nil {
		in.Labels = []string{} // labels must be a JSON array, never null
	}
	labels, err := json.Marshal(in.Labels)
	if err != nil {
		return "", "", fmt.Errorf("marshal labels: %w", err)
	}
	state := in.State
	if state == "" {
		state = "OPEN"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO github_issue_link (work_item_id, owner, repository, issue_number, node_id, html_url, github_state, state_reason, labels,
		                               github_created_on, github_updated_on, github_closed_on)
		VALUES ($1::uuid, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), $7, NULLIF($8, ''), $9::jsonb, $10, $11, $12)`,
		workItemID, in.Issue.Owner, in.Issue.Repository, in.Issue.Number, in.Issue.NodeID, in.Issue.HTMLURL, state, in.StateReason,
		labels, in.GitHubCreatedOn, in.GitHubUpdatedOn, in.GitHubClosedOn); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return "", "", ErrGitHubIssueAlreadyLinked
		}
		return "", "", fmt.Errorf("insert github issue link: %w", err)
	}
	if in.Unmatched {
		return workItemID, number, nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO work_item_link (from_id, to_id, kind, source, created_by, updated_by)
		VALUES ($1::uuid, $2::uuid, 'AFFECTS', $4, $3, $3)`, workItemID, in.CaseID, in.Actor, in.LinkSource); err != nil {
		return "", "", fmt.Errorf("insert work item link: %w", err)
	}
	return workItemID, number, nil
}
