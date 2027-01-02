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
	"html"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Decisions ApprovalRequestRepository.Decide takes.
const (
	ApprovalActionApprove = "approve"
	ApprovalActionReject  = "reject"
	ApprovalActionCancel  = "cancel"
)

// ApprovalRequestCreate is what Create needs. Title and Summary may be empty
// for a banner: the title is then built from the banner's text.
type ApprovalRequestCreate struct {
	EntityType      string
	EntityID        string
	Title           string
	Summary         string
	RequestedBy     string
	RequestedByName string
}

// ApprovalDecision is who decides a pending request and how. ActorID is the
// identity provider's id for the person; it is what an announcement stores as
// its approver, and may be empty (the email is used then).
type ApprovalDecision struct {
	Action     string
	ActorEmail string
	ActorName  string
	ActorID    string
	Note       string
}

// ApprovalRequestFilter selects the rows Search returns.
type ApprovalRequestFilter struct {
	EntityType  string
	EntityID    string
	Statuses    []string
	RequestedBy string
	Limit       int
	Offset      int
}

// ApprovalRequestRepository reads and writes approval_request (migration 0337).
type ApprovalRequestRepository interface {
	// Create opens a pending request for a banner (the only entity opened
	// through this call; an announcement's is opened by its own submit). It
	// locks the banner row, refuses one that is published, takes the content
	// hash from the row as it is, and answers 409 approval_already_pending when
	// the banner already has a pending request.
	Create(ctx context.Context, req ApprovalRequestCreate) (domain.ApprovalRequest, error)
	// Get returns the request, or nil when there is none.
	Get(ctx context.Context, id string) (*domain.ApprovalRequest, error)
	// Preview returns what the request is about as the approver sees it. Both
	// are nil when the entity no longer exists.
	Preview(ctx context.Context, req domain.ApprovalRequest) (*domain.ApprovalBannerPreview, *domain.ApprovalAnnouncementPreview, error)
	// Search returns one page, newest first, and the total.
	Search(ctx context.Context, filter ApprovalRequestFilter) ([]domain.ApprovalRequest, int, error)
	// Decide approves, rejects or cancels a pending request in one transaction,
	// with the row locked: the status, the second-person rule and (banner) the
	// content hash are checked on the row as it is now.
	Decide(ctx context.Context, id string, d ApprovalDecision) (domain.ApprovalRequest, error)
	// LatestForEntity returns the newest request for the entity, or nil.
	LatestForEntity(ctx context.Context, entityType, entityID string) (*domain.ApprovalRequest, error)
	// CurrentBannerHashes returns the content hash of each listed banner as it is
	// now, keyed by banner id; a banner that no longer exists is left out.
	CurrentBannerHashes(ctx context.Context, bannerIDs []string) (map[string]string, error)
	// LatestForEntityType returns the newest request of each entity of the type,
	// keyed by entity id.
	LatestForEntityType(ctx context.Context, entityType string) (map[string]domain.ApprovalRequest, error)
	// SetEmailDetails records who was emailed about the request (to: the
	// approvers, cc: the people the requester added) and the requester's note.
	SetEmailDetails(ctx context.Context, id string, to, cc []string, message string) error
	// FirstNames returns the first name of each listed address that has a user
	// row with one, keyed by the lower-cased address.
	FirstNames(ctx context.Context, emails []string) (map[string]string, error)
}

type approvalRequestRepo struct {
	db *pgxpool.Pool
}

// NewApprovalRequestRepository constructs a Postgres-backed ApprovalRequestRepository.
func NewApprovalRequestRepository(db *pgxpool.Pool) ApprovalRequestRepository {
	return &approvalRequestRepo{db: db}
}

const approvalRequestColumns = `id::text, entity_type, entity_id::text, title, summary, status, content_hash,
	requested_by, requested_by_name, requested_on, approved_by, approved_on, rejected_by, rejected_on,
	decision_note, cancelled_on, recipients, cc_recipients, COALESCE(request_message, '')`

func scanApprovalRequest(row pgx.Row) (domain.ApprovalRequest, error) {
	var a domain.ApprovalRequest
	err := row.Scan(&a.ID, &a.EntityType, &a.EntityID, &a.Title, &a.Summary, &a.Status, &a.ContentHash,
		&a.RequestedBy, &a.RequestedByName, &a.RequestedOn, &a.ApprovedBy, &a.ApprovedOn, &a.RejectedBy, &a.RejectedOn,
		&a.DecisionNote, &a.CancelledOn, &a.Recipients, &a.CCRecipients, &a.Message)
	if a.Recipients == nil {
		a.Recipients = []string{}
	}
	if a.CCRecipients == nil {
		a.CCRecipients = []string{}
	}
	return a, err
}

var (
	htmlTagPattern   = regexp.MustCompile(`<[^>]*>`)
	whitespacePatten = regexp.MustCompile(`\s+`)
)

// approvalPlainText is html as one line of text: tags dropped, entities
// decoded, whitespace collapsed.
func approvalPlainText(markup string) string {
	return strings.TrimSpace(whitespacePatten.ReplaceAllString(html.UnescapeString(htmlTagPattern.ReplaceAllString(markup, " ")), " "))
}

// bannerApprovalTitle is the title of a banner's request when the caller gave
// none: "Banner: " and the first words of its text.
func bannerApprovalTitle(bannerHTML string) string {
	text := approvalPlainText(bannerHTML)
	if text == "" {
		return "Banner"
	}
	if utf8.RuneCountInString(text) > 80 {
		text = string([]rune(text)[:80]) + "…"
	}
	return "Banner: " + text
}

func (r *approvalRequestRepo) Create(ctx context.Context, req ApprovalRequestCreate) (domain.ApprovalRequest, error) {
	var out domain.ApprovalRequest
	err := withTx(ctx, r.db, "create approval request", func(tx pgx.Tx) error {
		var status, html string
		var customer, csm bool
		var startsOn, expiresOn *time.Time
		err := tx.QueryRow(ctx, `SELECT status, html, visible_in_customer_portal, visible_in_csm_portal, starts_on, expires_on
			FROM portal_banner WHERE id = $1::uuid FOR UPDATE`, req.EntityID).Scan(&status, &html, &customer, &csm, &startsOn, &expiresOn)
		if errors.Is(err, pgx.ErrNoRows) {
			return &apierror.NotFoundError{Msg: "banner not found"}
		}
		if err != nil {
			return err
		}
		if status == domain.PortalBannerPublished {
			return &apierror.ConflictError{Msg: "a published banner does not need approval; unpublish it first to change it", Code: domain.ApprovalCodeNotApplicable}
		}
		title := req.Title
		if title == "" {
			title = bannerApprovalTitle(html)
		}
		hash := domain.BannerContentHash(html, customer, csm, startsOn, expiresOn)
		row := tx.QueryRow(ctx, `INSERT INTO approval_request (
				entity_type, entity_id, title, summary, content_hash,
				requested_by, requested_by_name, created_by, updated_by)
			VALUES ($1, $2::uuid, $3, NULLIF($4, ''), $5, $6, NULLIF($7, ''), $6, $6)
			RETURNING `+approvalRequestColumns,
			domain.ApprovalEntityBanner, req.EntityID, title, req.Summary, hash, req.RequestedBy, req.RequestedByName)
		out, err = scanApprovalRequest(row)
		return mapPendingViolation(err)
	})
	return out, err
}

// mapPendingViolation turns the one-pending-per-entity index into its 409.
func mapPendingViolation(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "approval_request_one_pending" {
		return &apierror.ConflictError{Msg: "an approval request for this is already pending", Code: domain.ApprovalCodeAlreadyPending}
	}
	return err
}

func (r *approvalRequestRepo) Get(ctx context.Context, id string) (*domain.ApprovalRequest, error) {
	a, err := scanApprovalRequest(r.db.QueryRow(ctx, `SELECT `+approvalRequestColumns+` FROM approval_request WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get approval request: %w", err)
	}
	return &a, nil
}

func (r *approvalRequestRepo) Preview(ctx context.Context, req domain.ApprovalRequest) (*domain.ApprovalBannerPreview, *domain.ApprovalAnnouncementPreview, error) {
	switch req.EntityType {
	case domain.ApprovalEntityBanner:
		var p domain.ApprovalBannerPreview
		err := r.db.QueryRow(ctx, `SELECT html, visible_in_customer_portal, visible_in_csm_portal, starts_on, expires_on, created_by
			FROM portal_banner WHERE id = $1::uuid`, req.EntityID).
			Scan(&p.HTML, &p.VisibleInCustomerPortal, &p.VisibleInCsmPortal, &p.StartsAt, &p.ExpiresAt, &p.CreatedBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("approval request banner preview: %w", err)
		}
		return &p, nil, nil
	case domain.ApprovalEntityAnnouncementUpdate:
		// The announcement the follow-up belongs to, plus the follow-up's text.
		var announcementID, content string
		err := r.db.QueryRow(ctx, `SELECT announcement_request_id::text, content FROM announcement_request_updates WHERE id = $1::uuid`, req.EntityID).
			Scan(&announcementID, &content)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("approval request follow-up preview: %w", err)
		}
		_, p, err := r.Preview(ctx, domain.ApprovalRequest{EntityType: domain.ApprovalEntityAnnouncement, EntityID: announcementID})
		if err != nil || p == nil {
			return nil, nil, err
		}
		p.UpdateContent = content
		return nil, p, nil
	case domain.ApprovalEntityAnnouncement:
		var p domain.ApprovalAnnouncementPreview
		var dryRunCaseID, createdBy *string
		var kind string
		var definition []byte
		var projectCount *int
		err := r.db.QueryRow(ctx, `SELECT subject, description, announcement_type::TEXT = 'SECURITY', dry_run_case_id::TEXT, created_by_email,
				kind::TEXT, audience_definition, resolved_project_count
			FROM announcement_requests WHERE id = $1::uuid`, req.EntityID).
			Scan(&p.Subject, &p.Description, &p.IsSecurityAnnouncement, &dryRunCaseID, &createdBy, &kind, &definition, &projectCount)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("approval request announcement preview: %w", err)
		}
		if dryRunCaseID != nil {
			p.DryRunCaseID = *dryRunCaseID
		}
		if createdBy != nil {
			p.CreatedBy = *createdBy
		}
		p.DryRunProjectID = r.sampleCaseProjectID(ctx, p.DryRunCaseID)
		count := -1
		if projectCount != nil {
			count = *projectCount
		}
		p.Audience = domain.DescribeAnnouncementAudience(kind, definition, count, r.eolProductLabel(ctx, definition))
		p.Projects, p.ProjectsMore = r.selectedProjects(ctx, definition)
		return nil, &p, nil
	}
	return nil, nil, nil
}

func (r *approvalRequestRepo) Search(ctx context.Context, f ApprovalRequestFilter) ([]domain.ApprovalRequest, int, error) {
	const where = `WHERE ($1 = '' OR entity_type = $1)
		  AND ($2 = '' OR entity_id = NULLIF($2, '')::uuid)
		  AND (cardinality($3::text[]) = 0 OR status = ANY($3))
		  AND ($4 = '' OR LOWER(requested_by) = LOWER($4))`
	statuses := f.Statuses
	if statuses == nil {
		statuses = []string{}
	}
	var total int
	if err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM approval_request `+where,
		f.EntityType, f.EntityID, statuses, f.RequestedBy).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count approval requests: %w", err)
	}
	rows, err := r.db.Query(ctx, `SELECT `+approvalRequestColumns+` FROM approval_request `+where+`
		ORDER BY requested_on DESC, id LIMIT $5 OFFSET $6`,
		f.EntityType, f.EntityID, statuses, f.RequestedBy, f.Limit, f.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("search approval requests: %w", err)
	}
	defer rows.Close()
	out := []domain.ApprovalRequest{}
	for rows.Next() {
		a, err := scanApprovalRequest(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("search approval requests: scan: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("search approval requests: %w", err)
	}
	return out, total, nil
}

func (r *approvalRequestRepo) LatestForEntity(ctx context.Context, entityType, entityID string) (*domain.ApprovalRequest, error) {
	a, err := scanApprovalRequest(r.db.QueryRow(ctx, `SELECT `+approvalRequestColumns+` FROM approval_request
		WHERE entity_type = $1 AND entity_id = $2::uuid ORDER BY requested_on DESC, id LIMIT 1`, entityType, entityID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("latest approval request: %w", err)
	}
	return &a, nil
}

func (r *approvalRequestRepo) LatestForEntityType(ctx context.Context, entityType string) (map[string]domain.ApprovalRequest, error) {
	rows, err := r.db.Query(ctx, `SELECT DISTINCT ON (entity_id) `+approvalRequestColumns+` FROM approval_request
		WHERE entity_type = $1 ORDER BY entity_id, requested_on DESC, id`, entityType)
	if err != nil {
		return nil, fmt.Errorf("latest approval requests: %w", err)
	}
	defer rows.Close()
	out := map[string]domain.ApprovalRequest{}
	for rows.Next() {
		a, err := scanApprovalRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("latest approval requests: scan: %w", err)
		}
		out[a.EntityID] = a
	}
	return out, rows.Err()
}

func (r *approvalRequestRepo) Decide(ctx context.Context, id string, d ApprovalDecision) (domain.ApprovalRequest, error) {
	var out domain.ApprovalRequest
	err := withTx(ctx, r.db, "decide approval request", func(tx pgx.Tx) error {
		var err error
		out, err = decideApprovalTx(ctx, tx, id, d)
		return err
	})
	return out, err
}

// withTx runs fn in a transaction, rolled back on any error. A refusal
// (apierror) is returned as it is, so callers still see its status.
func withTx(ctx context.Context, db *pgxpool.Pool, op string, fn func(tx pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("%s: begin tx: %w", op, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		var ve *apierror.ValidationError
		var ce *apierror.ConflictError
		var fe *apierror.ForbiddenError
		var nfe *apierror.NotFoundError
		if errors.As(err, &ve) || errors.As(err, &ce) || errors.As(err, &fe) || errors.As(err, &nfe) {
			return err
		}
		return fmt.Errorf("%s: %w", op, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("%s: commit: %w", op, err)
	}
	return nil
}

// isApprovalRequester is whether the person deciding is the one who asked. A
// request opened with no email on file stores the actor's id as its requester,
// so the id is compared too.
func isApprovalRequester(requestedBy string, d ApprovalDecision) bool {
	return sameApprovalActor(requestedBy, d.ActorEmail) || sameApprovalActor(requestedBy, d.ActorID)
}

func sameApprovalActor(a, b string) bool {
	return a != "" && strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// decideApprovalTx is the one place a request is decided. It locks the row and
// applies every rule to it as it is under that lock: pending only, the second
// person (the requester can neither approve nor reject; only the requester can
// cancel), and, when approving a banner, that the banner is still what was
// shown. An announcement's own state moves in the same transaction.
func decideApprovalTx(ctx context.Context, tx pgx.Tx, id string, d ApprovalDecision) (domain.ApprovalRequest, error) {
	// The entity row is locked before the request row, the order its own writers
	// (a banner save, an announcement submit or edit) take them in, so a decision
	// and such a write wait for each other instead of deadlocking.
	var entityType, entityID string
	err := tx.QueryRow(ctx, `SELECT entity_type, entity_id::text FROM approval_request WHERE id = $1::uuid`, id).Scan(&entityType, &entityID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ApprovalRequest{}, &apierror.NotFoundError{Msg: "approval request not found"}
	}
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	switch entityType {
	case domain.ApprovalEntityBanner:
		_, err = tx.Exec(ctx, `SELECT 1 FROM portal_banner WHERE id = $1::uuid FOR UPDATE`, entityID)
	case domain.ApprovalEntityAnnouncement:
		_, err = tx.Exec(ctx, `SELECT 1 FROM announcement_requests WHERE id = $1::uuid FOR UPDATE`, entityID)
	case domain.ApprovalEntityAnnouncementUpdate:
		_, err = tx.Exec(ctx, `SELECT 1 FROM announcement_request_updates WHERE id = $1::uuid FOR UPDATE`, entityID)
	}
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	cur, err := scanApprovalRequest(tx.QueryRow(ctx, `SELECT `+approvalRequestColumns+` FROM approval_request WHERE id = $1::uuid FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ApprovalRequest{}, &apierror.NotFoundError{Msg: "approval request not found"}
	}
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	if cur.Status != domain.ApprovalStatusPending {
		return domain.ApprovalRequest{}, &apierror.ConflictError{Msg: "only a pending request can be decided, not " + cur.Status, Code: domain.ApprovalCodeNotPending}
	}
	switch d.Action {
	case ApprovalActionCancel:
		if !isApprovalRequester(cur.RequestedBy, d) {
			return domain.ApprovalRequest{}, &apierror.ForbiddenError{Msg: "only the person who asked can cancel the request", Code: domain.ApprovalCodeRequesterOnly}
		}
	case ApprovalActionApprove, ApprovalActionReject:
		if isApprovalRequester(cur.RequestedBy, d) {
			return domain.ApprovalRequest{}, &apierror.ForbiddenError{Msg: "the person who asked cannot approve or reject their own request", Code: domain.ApprovalCodeSelfDecision}
		}
	default:
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "unknown decision"}
	}

	switch cur.EntityType {
	case domain.ApprovalEntityBanner:
		if d.Action == ApprovalActionApprove {
			if err := checkBannerStillMatches(ctx, tx, cur); err != nil {
				return domain.ApprovalRequest{}, err
			}
		}
	case domain.ApprovalEntityAnnouncement:
		if err := applyAnnouncementDecision(ctx, tx, cur, d); err != nil {
			return domain.ApprovalRequest{}, err
		}
	case domain.ApprovalEntityAnnouncementUpdate:
		if err := applyUpdateDecision(ctx, tx, cur, d); err != nil {
			return domain.ApprovalRequest{}, err
		}
	}

	var row pgx.Row
	switch d.Action {
	case ApprovalActionApprove:
		row = tx.QueryRow(ctx, `UPDATE approval_request SET status = 'approved', approved_by = $2, approved_on = NOW(),
				decision_note = NULLIF($3, ''), updated_on = NOW(), updated_by = $2
			WHERE id = $1::uuid RETURNING `+approvalRequestColumns, id, d.ActorEmail, d.Note)
	case ApprovalActionReject:
		row = tx.QueryRow(ctx, `UPDATE approval_request SET status = 'rejected', rejected_by = $2, rejected_on = NOW(),
				decision_note = $3, updated_on = NOW(), updated_by = $2
			WHERE id = $1::uuid RETURNING `+approvalRequestColumns, id, d.ActorEmail, d.Note)
	default:
		row = tx.QueryRow(ctx, `UPDATE approval_request SET status = 'cancelled', cancelled_on = NOW(),
				updated_on = NOW(), updated_by = $2
			WHERE id = $1::uuid RETURNING `+approvalRequestColumns, id, d.ActorEmail)
	}
	return scanApprovalRequest(row)
}

// checkBannerStillMatches re-reads the banner under its own lock and refuses
// the approval when it is gone or no longer what the request recorded.
func checkBannerStillMatches(ctx context.Context, tx pgx.Tx, req domain.ApprovalRequest) error {
	var html string
	var customer, csm bool
	var startsOn, expiresOn *time.Time
	err := tx.QueryRow(ctx, `SELECT html, visible_in_customer_portal, visible_in_csm_portal, starts_on, expires_on
		FROM portal_banner WHERE id = $1::uuid FOR UPDATE`, req.EntityID).Scan(&html, &customer, &csm, &startsOn, &expiresOn)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.ConflictError{Msg: "the banner no longer exists", Code: domain.ApprovalCodeContentChanged}
	}
	if err != nil {
		return err
	}
	if req.ContentHash == nil || *req.ContentHash != domain.BannerContentHash(html, customer, csm, startsOn, expiresOn) {
		return &apierror.ConflictError{Msg: "the banner changed after approval was requested; cancel this request and ask again", Code: domain.ApprovalCodeContentChanged}
	}
	return nil
}

// applyAnnouncementDecision moves the announcement request the approval is for:
// approve sets it approved (never by its own creator or submitter), reject and
// cancel send it back to draft, as an edit of a pending request does, so the
// dry run and the frozen audience are done again before the next submit.
func applyAnnouncementDecision(ctx context.Context, tx pgx.Tx, req domain.ApprovalRequest, d ApprovalDecision) error {
	var state, createdBy, submittedBy string
	var createdByEmail, submittedByEmail *string
	err := tx.QueryRow(ctx, `SELECT state, created_by, created_by_email, COALESCE(submitted_by, ''), submitted_by_email
		FROM announcement_requests WHERE id = $1::uuid FOR UPDATE`, req.EntityID).
		Scan(&state, &createdBy, &createdByEmail, &submittedBy, &submittedByEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.ConflictError{Msg: "the announcement no longer exists", Code: domain.ApprovalCodeContentChanged}
	}
	if err != nil {
		return err
	}
	if state != "pending_approval" {
		return &apierror.ConflictError{Msg: "only a request pending approval can be decided, not " + state, Code: domain.ApprovalCodeNotPending}
	}
	if d.Action == ApprovalActionApprove {
		byID := d.ActorID != "" && (d.ActorID == createdBy || d.ActorID == submittedBy)
		byEmail := (createdByEmail != nil && sameApprovalActor(*createdByEmail, d.ActorEmail)) ||
			(submittedByEmail != nil && sameApprovalActor(*submittedByEmail, d.ActorEmail))
		if byID || byEmail {
			return &apierror.ForbiddenError{Msg: "the person who wrote or submitted an announcement cannot approve it", Code: domain.ApprovalCodeSelfDecision}
		}
		actorID := d.ActorID
		if actorID == "" {
			actorID = d.ActorEmail
		}
		_, err := tx.Exec(ctx, `UPDATE announcement_requests SET state = 'approved', approved_by = $2,
				approved_by_email = NULLIF($3, ''), approved_on = NOW(), updated_on = NOW()
			WHERE id = $1::uuid AND state = 'pending_approval'`, req.EntityID, actorID, d.ActorEmail)
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE announcement_requests SET state = 'draft',
			resolved_project_ids = NULL, resolved_project_count = NULL,
			dry_run_case_id = NULL, dry_run_on = NULL, dry_run_by = NULL,
			submitted_by = NULL, submitted_by_email = NULL, submitted_on = NULL, updated_on = NOW()
		WHERE id = $1::uuid AND state = 'pending_approval'`, req.EntityID)
	return err
}

// openAnnouncementApproval records that an announcement went to pending
// approval: one pending row, replaced in place when one is already there.
func openAnnouncementApproval(ctx context.Context, q querier, announcementID, subject, description, actorID, actorEmail string) error {
	requestedBy := actorEmail
	if requestedBy == "" {
		requestedBy = actorID
	}
	title := truncateRunes(strings.TrimSpace(subject), domain.MaxApprovalTitleRunes)
	if title == "" {
		title = "Announcement"
	}
	_, err := q.Exec(ctx, `INSERT INTO approval_request (
			entity_type, entity_id, title, summary, requested_by, created_by, updated_by)
		VALUES ($1, $2::uuid, $3, NULLIF($4, ''), $5, $5, $5)
		ON CONFLICT (entity_type, entity_id) WHERE status = 'pending'
		DO UPDATE SET title = EXCLUDED.title, summary = EXCLUDED.summary, requested_by = EXCLUDED.requested_by,
			requested_on = NOW(), updated_on = NOW(), updated_by = EXCLUDED.updated_by`,
		domain.ApprovalEntityAnnouncement, announcementID, title,
		truncateRunes(strings.TrimSpace(description), domain.MaxApprovalSummaryRunes), requestedBy)
	return err
}

// openAnnouncementUpdateApproval records that a follow-up is waiting for a
// decision: one pending request, titled after the announcement, with the
// follow-up's text (plain, cut to the summary limit) as its summary.
func openAnnouncementUpdateApproval(ctx context.Context, q querier, updateID, announcementSubject, content, actorID, actorEmail string) error {
	requestedBy := actorEmail
	if requestedBy == "" {
		requestedBy = actorID
	}
	title := truncateRunes("Update: "+strings.TrimSpace(announcementSubject), domain.MaxApprovalTitleRunes)
	_, err := q.Exec(ctx, `INSERT INTO approval_request (
			entity_type, entity_id, title, summary, requested_by, created_by, updated_by)
		VALUES ($1, $2::uuid, $3, NULLIF($4, ''), $5, $5, $5)`,
		domain.ApprovalEntityAnnouncementUpdate, updateID, title,
		truncateRunes(approvalPlainText(content), domain.MaxApprovalSummaryRunes), requestedBy)
	return err
}

// applyUpdateDecision moves a follow-up with its approval request: approved
// becomes approved, a rejection or a withdrawal declines it. The same person
// who wrote it cannot approve it (the generic requester check covers the
// requester; this covers the author when another person submitted, which cannot
// happen today but is cheap to keep true).
func applyUpdateDecision(ctx context.Context, tx pgx.Tx, req domain.ApprovalRequest, d ApprovalDecision) error {
	var state string
	err := tx.QueryRow(ctx, `SELECT state FROM announcement_request_updates WHERE id = $1::uuid FOR UPDATE`, req.EntityID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.ConflictError{Msg: "the follow-up no longer exists", Code: domain.ApprovalCodeContentChanged}
	}
	if err != nil {
		return err
	}
	if state != domain.AnnouncementUpdatePendingApproval {
		return &apierror.ConflictError{Msg: "only a follow-up pending approval can be decided, not " + state, Code: domain.ApprovalCodeNotPending}
	}
	next := domain.AnnouncementUpdateDeclined
	if d.Action == ApprovalActionApprove {
		next = domain.AnnouncementUpdateApproved
	}
	_, err = tx.Exec(ctx, `UPDATE announcement_request_updates SET state = $2 WHERE id = $1::uuid`, req.EntityID, next)
	return err
}

// cancelAnnouncementApproval closes the announcement's pending request, when it
// has one, because the announcement left pending approval (it was edited).
func cancelAnnouncementApproval(ctx context.Context, q querier, announcementID, actor string) error {
	_, err := q.Exec(ctx, `UPDATE approval_request SET status = 'cancelled', cancelled_on = NOW(),
			updated_on = NOW(), updated_by = $2
		WHERE entity_type = $3 AND entity_id = $1::uuid AND status = 'pending'`,
		announcementID, actor, domain.ApprovalEntityAnnouncement)
	return err
}

func (r *approvalRequestRepo) CurrentBannerHashes(ctx context.Context, bannerIDs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(bannerIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.Query(ctx, `SELECT id::text, html, visible_in_customer_portal, visible_in_csm_portal, starts_on, expires_on
		FROM portal_banner WHERE id = ANY($1::uuid[])`, bannerIDs)
	if err != nil {
		return nil, fmt.Errorf("current banner hashes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, html string
		var customer, csm bool
		var startsOn, expiresOn *time.Time
		if err := rows.Scan(&id, &html, &customer, &csm, &startsOn, &expiresOn); err != nil {
			return nil, fmt.Errorf("current banner hashes: scan: %w", err)
		}
		out[id] = domain.BannerContentHash(html, customer, csm, startsOn, expiresOn)
	}
	return out, rows.Err()
}

// eolProductLabel names the product version an end-of-life audience targets, or
// "" when the audience has none or it cannot be read; the audience text then
// falls back to a generic wording rather than failing the preview.
func (r *approvalRequestRepo) eolProductLabel(ctx context.Context, definition []byte) string {
	var def struct {
		ProductVersionID string `json:"productVersionId"`
	}
	if json.Unmarshal(definition, &def) != nil || def.ProductVersionID == "" {
		return ""
	}
	var name, version string
	if err := r.db.QueryRow(ctx, `SELECT p.name, pv.version FROM product_version pv JOIN product p ON p.id = pv.product_id
		WHERE pv.id = $1::uuid`, def.ProductVersionID).Scan(&name, &version); err != nil {
		return ""
	}
	return strings.TrimSpace(name + " " + version)
}

func (r *approvalRequestRepo) SetEmailDetails(ctx context.Context, id string, to, cc []string, message string) error {
	if to == nil {
		to = []string{}
	}
	if cc == nil {
		cc = []string{}
	}
	_, err := r.db.Exec(ctx,
		`UPDATE approval_request SET recipients = $2, cc_recipients = $3, request_message = NULLIF($4::text, '') WHERE id = $1::uuid`,
		id, to, cc, message)
	return err
}

func (r *approvalRequestRepo) FirstNames(ctx context.Context, emails []string) (map[string]string, error) {
	names := map[string]string{}
	if len(emails) == 0 {
		return names, nil
	}
	lowered := make([]string, len(emails))
	for i, e := range emails {
		lowered[i] = strings.ToLower(strings.TrimSpace(e))
	}
	// A person may have more than one row; the lowest id is used, as the other
	// name lookups by email do.
	rows, err := r.db.Query(ctx, `
		SELECT DISTINCT ON (LOWER(email)) LOWER(email),
		       COALESCE(NULLIF(TRIM(first_name), ''), NULLIF(SPLIT_PART(TRIM(name), ' ', 1), ''))
		  FROM "user"
		 WHERE LOWER(email) = ANY($1::text[])
		 ORDER BY LOWER(email), id`, lowered)
	if err != nil {
		return nil, fmt.Errorf("approval first names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var email string
		var first *string
		if err := rows.Scan(&email, &first); err != nil {
			return nil, fmt.Errorf("approval first names: %w", err)
		}
		if first != nil && *first != "" {
			names[email] = *first
		}
	}
	return names, rows.Err()
}
