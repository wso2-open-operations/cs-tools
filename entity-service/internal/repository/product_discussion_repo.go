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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// productDiscussionOriginLinkJoinFor is the lateral join that picks the originating
// active AFFECTS link of the product discussion wiAlias names, as alias l: the CREATION
// link, else the earliest active one. Every reader of the originating case uses
// it, so the ordering rule lives here only.
func productDiscussionOriginLinkJoinFor(wiAlias string) string {
	return strings.ReplaceAll(`
	  LEFT JOIN LATERAL (
	      SELECT ol.id, ol.to_id, ol.source, ol.created_on
	        FROM work_item_link ol
	       WHERE ol.from_id = WI.id AND ol.kind = 'AFFECTS' AND ol.is_active
	       ORDER BY (ol.source = 'CREATION') DESC, ol.created_on, ol.id
	       LIMIT 1) l ON TRUE`, "WI.", wiAlias+".")
}

// productDiscussionOriginLinkJoin is productDiscussionOriginLinkJoinFor the work_item alias wi.
var productDiscussionOriginLinkJoin = productDiscussionOriginLinkJoinFor("wi")

// ProductDiscussionSelectSQL selects the columns of one ProductDiscussionSummary row, one
// row per PRODUCT_DISCUSSION work item; l is its originating active AFFECTS link (if
// any), the others are read by attachLinkedCases. It ends before WHERE, so every
// reader adds its own conditions. Exported so the integration test can run it
// under a customer session and see that row-level security hides every row.
var ProductDiscussionSelectSQL = `
	SELECT wi.id::TEXT, wi.number, wi.subject,
	       g.owner, g.repository, g.issue_number, g.html_url, g.github_state, g.state_reason, g.labels,
	       g.board_status, g.board_status_raw, pd.priority, pd.category,
	       l.to_id::TEXT, cs.number, l.source, l.created_on,
	       GREATEST(g.github_updated_on,
	                (SELECT MAX(e.occurred_on) FROM work_item_status_event e WHERE e.work_item_id = wi.id)),
	       g.link_state,
	       NOT ` + productDiscussionEffectiveOpenSQL("wi", "g") + `
	  FROM work_item wi
	  JOIN product_discussion pd ON pd.id = wi.id
	  JOIN github_issue_link g ON g.work_item_id = wi.id` + productDiscussionOriginLinkJoin + `
	  LEFT JOIN work_item cs ON cs.id = l.to_id`

func scanProductDiscussionSummary(row pgx.Row) (domain.ProductDiscussionSummary, error) {
	var s domain.ProductDiscussionSummary
	var labels []byte
	var caseID, caseNumber *string
	err := row.Scan(&s.ID, &s.Number, &s.Title,
		&s.GitHub.Owner, &s.GitHub.Repository, &s.GitHub.IssueNumber, &s.GitHub.HTMLURL, &s.GitHub.State, &s.GitHub.StateReason, &labels,
		&s.BoardStatus, &s.BoardStatusRaw, &s.Priority, &s.Category,
		&caseID, &caseNumber, &s.LinkSource, &s.LinkedOn, &s.LastActivityOn, &s.LinkState, &s.ResolvedOrClosed)
	if err != nil {
		return s, err
	}
	s.LinkedCases = []domain.ProductDiscussionLinkedCase{}
	s.GitHub.Labels = []string{}
	if len(labels) > 0 {
		if err := json.Unmarshal(labels, &s.GitHub.Labels); err != nil {
			return s, fmt.Errorf("decode labels: %w", err)
		}
	}
	s.NonStandardColumn = s.BoardStatus != nil && *s.BoardStatus == "OTHER"
	if caseID != nil {
		s.Case = &domain.ProductDiscussionCaseRef{ID: *caseID, Number: stringOrEmpty(caseNumber)}
	}
	return s, nil
}

// attachLinkedCases fills LinkedCases of every item with one query: the active
// AFFECTS links, the originating one (source CREATION) first, then by link time.
func attachLinkedCases(ctx context.Context, db *Scoped, items []domain.ProductDiscussionSummary) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	index := make(map[string]int, len(items))
	for i := range items {
		ids[i] = items[i].ID
		index[items[i].ID] = i
		if items[i].LinkedCases == nil {
			items[i].LinkedCases = []domain.ProductDiscussionLinkedCase{}
		}
	}
	rows, err := db.Query(ctx, `
		SELECT l.from_id::TEXT, l.to_id::TEXT, cs.number, l.source, l.created_on
		  FROM work_item_link l JOIN work_item cs ON cs.id = l.to_id
		 WHERE l.from_id = ANY($1::uuid[]) AND l.kind = 'AFFECTS' AND l.is_active
		 ORDER BY l.from_id, (l.source = 'CREATION') DESC, l.created_on, l.id`, ids)
	if err != nil {
		return fmt.Errorf("list linked cases of product discussions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fromID string
		var c domain.ProductDiscussionLinkedCase
		var number *string
		if err := rows.Scan(&fromID, &c.ID, &number, &c.LinkSource, &c.LinkedOn); err != nil {
			return fmt.Errorf("scan linked case: %w", err)
		}
		c.Number = stringOrEmpty(number)
		c.Originating = c.LinkSource == "CREATION"
		if i, ok := index[fromID]; ok {
			items[i].LinkedCases = append(items[i].LinkedCases, c)
		}
	}
	return rows.Err()
}

// ManualRegisterParams are the arguments of RegisterManualProductDiscussion.
type ManualRegisterParams struct {
	CaseID, Actor, Title, Priority, Category string
	OpenedByEmail, ABTTeam, PublicIssueURL   string
	Issue                                    GitHubIssueRef
	State, StateReason                       string
	Labels                                   []string
	GitHubCreatedOn, GitHubUpdatedOn         *time.Time
	GitHubClosedOn                           *time.Time
}

// ProductDiscussionRepository is the read side and the manual link of product discussions.
// Every method runs under the system identity: the routes are internal-only.
type ProductDiscussionRepository interface {
	// LoadCase is the case a link is made to (404 unless case-like).
	LoadCase(ctx context.Context, caseID string) (ProductWorkItemCase, error)
	ListForCase(ctx context.Context, caseID string) ([]domain.ProductDiscussionSummary, error)
	// GetSummary returns one product discussion's summary row (404 for another type).
	GetSummary(ctx context.Context, id string) (domain.ProductDiscussionSummary, error)
	GetDetail(ctx context.Context, id string) (domain.ProductDiscussionDetail, error)
	Search(ctx context.Context, f domain.SearchProductDiscussionsFilters, p domain.Pagination) ([]domain.ProductDiscussionSummary, int, error)
	// FindByGitHubIssue returns the work item that has a github_issue_link for the
	// issue (owner and repository compared case-insensitively), "" if none.
	FindByGitHubIssue(ctx context.Context, owner, repository string, number int) (string, error)
	// MappedRepository returns the owner and repository, as spelled by the first
	// matching product_repo_mapping row (any row, active or not), and whether one
	// exists.
	MappedRepository(ctx context.Context, owner, repository string) (owner2, repository2 string, ok bool, err error)
	// IssueBeingCreated reports whether a case's create request (PENDING or
	// GITHUB_CREATED, not yet COMPLETED or FAILED) claims the GitHub issue: it is
	// mid-registration, and a manual link must not register it first. A request
	// claims the issue only while it is recent (updated within window); an older
	// one is treated as abandoned.
	IssueBeingCreated(ctx context.Context, owner, repository string, number int, window time.Duration) (bool, error)
	// LinkExisting links a product discussion to a case with source MANUAL and returns
	// the id of the active link to that case; created is false when the case
	// already had one (nothing is written). 404 when the work item is not a
	// product discussion. An issue may be linked to many cases; it rests on the
	// one-active-link-per-pair unique index, so concurrent calls cannot both insert.
	LinkExisting(ctx context.Context, workItemID, caseID, actor string) (linkID string, created bool, err error)
	// ActiveLinkID returns the id of the active AFFECTS link of the product discussion to
	// the case, "" when there is none.
	ActiveLinkID(ctx context.Context, workItemID, caseID string) (string, error)
	// LinkTarget reads what a link to a case checks about a product discussion; 404
	// unless the work item is a product discussion.
	LinkTarget(ctx context.Context, workItemID string) (ProductDiscussionLinkTarget, error)
	// RegisterManualProductDiscussion writes a product discussion, its GitHub link and a MANUAL
	// case link in one transaction. ErrGitHubIssueAlreadyLinked when the issue got a
	// link first.
	RegisterManualProductDiscussion(ctx context.Context, p ManualRegisterParams) (workItemID string, err error)
	// Unlink deactivates the active AFFECTS link of the product discussion to the case;
	// false when there was none. ErrOriginatingCaseLink (nothing changed) for the
	// link the issue was raised with (source CREATION).
	Unlink(ctx context.Context, caseID, workItemID, actor string) (bool, error)
}

// ProductDiscussionLinkTarget is what a link to a case checks about a product discussion.
type ProductDiscussionLinkTarget struct {
	WorkItemID, Number string // Number = the PD number
	Owner, Repository  string
	IssueNumber        int
	HTMLURL            *string
	LinkState          string
	Labels             []string
	ResolvedOrClosed   bool
}

// ErrOriginatingCaseLink is Unlink's answer for the link the issue was raised
// with (source CREATION): it is never removed.
var ErrOriginatingCaseLink = errors.New("the originating case link cannot be removed")

type productDiscussionRepo struct {
	db    *Scoped
	cases *productWorkItemRepo
}

// NewProductDiscussionRepository returns the Postgres implementation.
func NewProductDiscussionRepository(db *Scoped) ProductDiscussionRepository {
	return &productDiscussionRepo{db: db, cases: &productWorkItemRepo{db: db}}
}

func (r *productDiscussionRepo) LoadCase(ctx context.Context, caseID string) (ProductWorkItemCase, error) {
	return r.cases.LoadCase(ctx, caseID)
}

func (r *productDiscussionRepo) ListForCase(ctx context.Context, caseID string) ([]domain.ProductDiscussionSummary, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, ProductDiscussionSelectSQL+`
	 WHERE wi.type = 'PRODUCT_DISCUSSION' AND EXISTS (SELECT 1 FROM work_item_link fl WHERE fl.from_id = wi.id AND fl.to_id = $1::uuid AND fl.kind = 'AFFECTS' AND fl.is_active)
	 ORDER BY wi.created_on DESC, wi.id DESC`, caseID)
	if err != nil {
		return nil, fmt.Errorf("list product discussions of case: %w", err)
	}
	defer rows.Close()
	out := []domain.ProductDiscussionSummary{}
	for rows.Next() {
		s, err := scanProductDiscussionSummary(rows)
		if err != nil {
			return nil, fmt.Errorf("scan product discussion: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := attachLinkedCases(ctx, r.db, out); err != nil {
		return nil, err
	}
	return out, attachProductDiscussionClocks(ctx, r.db, out)
}

func (r *productDiscussionRepo) GetSummary(ctx context.Context, id string) (domain.ProductDiscussionSummary, error) {
	ctx = WithSystemIdentity(ctx)
	if !validate.IsUUID(id) {
		return domain.ProductDiscussionSummary{}, &apierror.NotFoundError{Msg: "product discussion not found"}
	}
	s, err := scanProductDiscussionSummary(r.db.QueryRow(ctx, ProductDiscussionSelectSQL+` WHERE wi.type = 'PRODUCT_DISCUSSION' AND wi.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, &apierror.NotFoundError{Msg: "product discussion not found"}
	}
	if err != nil {
		return s, fmt.Errorf("get product discussion: %w", err)
	}
	one := []domain.ProductDiscussionSummary{s}
	if err := attachLinkedCases(ctx, r.db, one); err != nil {
		return s, err
	}
	if err := attachProductDiscussionClocks(ctx, r.db, one); err != nil {
		return s, err
	}
	return one[0], nil
}

func (r *productDiscussionRepo) GetDetail(ctx context.Context, id string) (domain.ProductDiscussionDetail, error) {
	ctx = WithSystemIdentity(ctx)
	var d domain.ProductDiscussionDetail
	var err error
	d.ProductDiscussionSummary, err = r.GetSummary(ctx, id)
	if err != nil {
		return d, err
	}
	err = r.db.QueryRow(ctx, `
		SELECT pd.opened_by_email, pd.abt_team, pd.public_issue_url, wi.created_on, g.last_synced_on
		  FROM work_item wi
		  JOIN product_discussion pd ON pd.id = wi.id
		  JOIN github_issue_link g ON g.work_item_id = wi.id
		 WHERE wi.id = $1::uuid`, id).Scan(&d.OpenedByEmail, &d.ABTTeam, &d.PublicIssueURL, &d.CreatedOn, &d.LastSyncedOn)
	if err != nil {
		return d, fmt.Errorf("get product discussion extension: %w", err)
	}

	// The portal comments that are not on GitHub: an unsent, failed or (recently)
	// cancelled ADD_COMMENT command. A delivered one is on GitHub, not here.
	prows, err := r.db.Query(ctx, `
		SELECT `+githubCommandColumns+` FROM github_command
		 WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT'
		   AND (status IN ('PENDING', 'FAILED')
		        OR (status = 'CANCELLED' AND updated_on > NOW() - make_interval(secs => $2::int)))
		 ORDER BY created_on ASC, id ASC`, id, int(cancelledCommentShownFor.Seconds()))
	if err != nil {
		return d, fmt.Errorf("list product discussion pending comments: %w", err)
	}
	defer prows.Close()
	d.PendingComments = []domain.ProductDiscussionPendingComment{}
	for prows.Next() {
		c, err := scanGitHubCommand(prows)
		if err != nil {
			return d, fmt.Errorf("scan product discussion pending comment: %w", err)
		}
		if pc := c.PendingComment(); pc != nil {
			d.PendingComments = append(d.PendingComments, *pc)
		}
	}
	if err := prows.Err(); err != nil {
		return d, err
	}
	prows.Close()

	erows, err := r.db.Query(ctx, `
		SELECT id::TEXT, from_status, to_status, waits_on, occurred_on, actor, source, raw_status
		  FROM work_item_status_event WHERE work_item_id = $1::uuid ORDER BY occurred_on ASC, id ASC`, id)
	if err != nil {
		return d, fmt.Errorf("list product discussion status history: %w", err)
	}
	defer erows.Close()
	d.StatusHistory = []domain.ProductDiscussionStatusEvent{}
	for erows.Next() {
		var e domain.ProductDiscussionStatusEvent
		if err := erows.Scan(&e.ID, &e.FromStatus, &e.ToStatus, &e.WaitsOn, &e.OccurredOn, &e.Actor, &e.Source, &e.RawStatus); err != nil {
			return d, fmt.Errorf("scan product discussion status event: %w", err)
		}
		d.StatusHistory = append(d.StatusHistory, e)
	}
	if err := erows.Err(); err != nil {
		return d, err
	}
	erows.Close()

	cmds, err := listGitHubCommands(ctx, r.db, id)
	if err != nil {
		return d, err
	}
	d.Commands = make([]domain.GitHubCommand, 0, len(cmds))
	for _, c := range cmds {
		d.Commands = append(d.Commands, c.Domain())
	}
	return d, nil
}

func (r *productDiscussionRepo) Search(ctx context.Context, f domain.SearchProductDiscussionsFilters, p domain.Pagination) ([]domain.ProductDiscussionSummary, int, error) {
	ctx = WithSystemIdentity(ctx)
	conds := []string{"wi.type = 'PRODUCT_DISCUSSION'"}
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, strings.ReplaceAll(cond, "$$", fmt.Sprintf("$%d", len(args))))
	}
	if f.CaseID != "" {
		add("EXISTS (SELECT 1 FROM work_item_link fl WHERE fl.from_id = wi.id AND fl.to_id = $$::uuid AND fl.kind = 'AFFECTS' AND fl.is_active)", f.CaseID)
	}
	if f.Unmatched {
		conds = append(conds, "l.id IS NULL")
	}
	if f.GitHubState != "" {
		add("g.github_state = $$", f.GitHubState)
	}
	if len(f.BoardStatuses) > 0 {
		add("g.board_status = ANY($$::text[])", f.BoardStatuses)
	}
	if f.Owner != "" {
		add("lower(g.owner) = lower($$)", f.Owner)
	}
	if f.Repository != "" {
		add("lower(g.repository) = lower($$)", f.Repository)
	}
	if f.Query != "" {
		args = append(args, "%"+escapeLikeWildcards(f.Query)+"%")
		cond := fmt.Sprintf(`(wi.number ILIKE $%[1]d ESCAPE '\' OR wi.subject ILIKE $%[1]d ESCAPE '\'`, len(args))
		if n, ok := digitsToInt(f.Query); ok {
			args = append(args, n)
			cond += fmt.Sprintf(" OR g.issue_number = $%d", len(args))
		}
		conds = append(conds, cond+")")
	}
	if f.Mine {
		args = append(args, f.MineEmail)
		n := len(args)
		// created_by / opened_by_email are emails; the case's assignee is a user row.
		conds = append(conds, fmt.Sprintf(`(lower(wi.created_by) = lower($%[1]d) OR lower(pd.opened_by_email) = lower($%[1]d)
		    OR EXISTS (SELECT 1 FROM work_item_link ml
		                 JOIN work_item mc ON mc.id = ml.to_id
		                 JOIN "user" mu ON mu.id = mc.assigned_to_id
		                WHERE ml.from_id = wi.id AND ml.kind = 'AFFECTS' AND ml.is_active AND lower(mu.email) = lower($%[1]d)))`, n))
	}
	where := " WHERE " + strings.Join(conds, " AND ")

	var total int
	if err := r.db.QueryRow(ctx, `
		SELECT count(*) FROM work_item wi
		  JOIN product_discussion pd ON pd.id = wi.id
		  JOIN github_issue_link g ON g.work_item_id = wi.id
		  `+productDiscussionOriginLinkJoin+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count product discussions: %w", err)
	}
	pageArgs := append(append([]any{}, args...), p.Limit, p.Offset)
	from, order := ProductDiscussionSelectSQL, "wi.created_on DESC, wi.id DESC"
	if f.Sort == domain.ProductDiscussionSortPausedSince || f.Sort == domain.ProductDiscussionSortSLAPercentage {
		// The newest resolution clock row decides the order: the same row the clock read
		// attaches (productDiscussionClockWhereFor,  productDiscussionClockRank). The percentage is the
		// stored column, which is as of the last engine write.
		from += ` LEFT JOIN LATERAL (
		    SELECT s.paused_on, s.business_elapsed_percentage AS pct
		      FROM sla s JOIN sla_policy sp ON sp.id = s.sla_policy_id
		     WHERE s.work_item_id = wi.id AND ` + productDiscussionClockWhereFor(productDiscussionTargetResolution) + `
		     ORDER BY ` + productDiscussionClockRank + ` LIMIT 1) ck ON TRUE`
		if f.Sort == domain.ProductDiscussionSortPausedSince {
			order = "ck.paused_on ASC NULLS LAST, " + order
		} else {
			order = "ck.pct DESC NULLS LAST, " + order
		}
	}
	rows, err := r.db.Query(ctx, from+where+fmt.Sprintf(
		" ORDER BY %s LIMIT $%d OFFSET $%d", order, len(args)+1, len(args)+2), pageArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("search product discussions: %w", err)
	}
	defer rows.Close()
	out := []domain.ProductDiscussionSummary{}
	for rows.Next() {
		s, err := scanProductDiscussionSummary(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan product discussion: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	if err := attachLinkedCases(ctx, r.db, out); err != nil {
		return nil, 0, err
	}
	if err := attachProductDiscussionClocks(ctx, r.db, out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// digitsToInt parses a query made only of 1 to 9 digits.
func digitsToInt(s string) (int, bool) {
	if s == "" || len(s) > 9 {
		return 0, false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func (r *productDiscussionRepo) FindByGitHubIssue(ctx context.Context, owner, repository string, number int) (string, error) {
	ctx = WithSystemIdentity(ctx)
	var id string
	err := r.db.QueryRow(ctx, `
		SELECT work_item_id::TEXT FROM github_issue_link
		 WHERE lower(owner) = lower($1) AND lower(repository) = lower($2) AND issue_number = $3`, owner, repository, number).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find github issue link: %w", err)
	}
	return id, nil
}

func (r *productDiscussionRepo) MappedRepository(ctx context.Context, owner, repository string) (string, string, bool, error) {
	ctx = WithSystemIdentity(ctx)
	var o, rp string
	err := r.db.QueryRow(ctx, `
		SELECT owner, repository FROM product_repo_mapping
		 WHERE lower(btrim(owner)) = lower($1) AND lower(btrim(repository)) = lower($2)
		 ORDER BY is_active DESC, created_on LIMIT 1`, strings.TrimSpace(owner), strings.TrimSpace(repository)).Scan(&o, &rp)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("find product repo mapping: %w", err)
	}
	return strings.TrimSpace(o), strings.TrimSpace(rp), true, nil
}

func (r *productDiscussionRepo) IssueBeingCreated(ctx context.Context, owner, repository string, number int, window time.Duration) (bool, error) {
	ctx = WithSystemIdentity(ctx)
	var claimed bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM work_item_creation_request
		                WHERE status IN ('PENDING', 'GITHUB_CREATED')
		                  AND lower(github_owner) = lower($1) AND lower(github_repository) = lower($2) AND github_issue_number = $3
		                  AND updated_on > NOW() - make_interval(secs => $4))`,
		owner, repository, number, window.Seconds()).Scan(&claimed)
	if err != nil {
		return false, fmt.Errorf("check issue being created: %w", err)
	}
	return claimed, nil
}

type linkExistingResult struct {
	id      string
	created bool
}

func (r *productDiscussionRepo) LinkExisting(ctx context.Context, workItemID, caseID, actor string) (string, bool, error) {
	ctx = WithSystemIdentity(ctx)
	if !validate.IsUUID(workItemID) {
		return "", false, &apierror.NotFoundError{Msg: "product discussion not found"}
	}
	res, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) (linkExistingResult, error) {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM work_item wi JOIN product_discussion pd ON pd.id = wi.id WHERE wi.id = $1::uuid AND wi.type = 'PRODUCT_DISCUSSION'`, workItemID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return linkExistingResult{}, &apierror.NotFoundError{Msg: "product discussion not found"}
		}
		if err != nil {
			return linkExistingResult{}, fmt.Errorf("check product discussion: %w", err)
		}
		// Two passes: the active link can vanish (an unlink) between the insert
		// finding it taken and the read; the second insert then succeeds.
		for range 2 {
			var linkID string
			err = tx.QueryRow(ctx, `
				INSERT INTO work_item_link (from_id, to_id, kind, source, created_by, updated_by)
				VALUES ($1::uuid, $2::uuid, 'AFFECTS', 'MANUAL', $3, $3)
				ON CONFLICT (from_id, to_id) WHERE kind = 'AFFECTS' AND is_active DO NOTHING
				RETURNING id::TEXT`, workItemID, caseID, actor).Scan(&linkID)
			if err == nil {
				return linkExistingResult{id: linkID, created: true}, nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return linkExistingResult{}, fmt.Errorf("insert work item link: %w", err)
			}
			err = tx.QueryRow(ctx, `
				SELECT id::TEXT FROM work_item_link
				 WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS' AND is_active`, workItemID, caseID).Scan(&linkID)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return linkExistingResult{}, fmt.Errorf("read active link: %w", err)
			}
			return linkExistingResult{id: linkID}, nil
		}
		return linkExistingResult{}, fmt.Errorf("link product discussion: the active link kept changing")
	})
	return res.id, res.created, err
}

func (r *productDiscussionRepo) ActiveLinkID(ctx context.Context, workItemID, caseID string) (string, error) {
	ctx = WithSystemIdentity(ctx)
	if !validate.IsUUID(workItemID) || !validate.IsUUID(caseID) {
		return "", nil
	}
	var id string
	err := r.db.QueryRow(ctx, `
		SELECT id::TEXT FROM work_item_link
		 WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS' AND is_active`, workItemID, caseID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read active link: %w", err)
	}
	return id, nil
}

func (r *productDiscussionRepo) LinkTarget(ctx context.Context, workItemID string) (ProductDiscussionLinkTarget, error) {
	ctx = WithSystemIdentity(ctx)
	var t ProductDiscussionLinkTarget
	if !validate.IsUUID(workItemID) {
		return t, &apierror.NotFoundError{Msg: "product discussion not found"}
	}
	var labels []byte
	err := r.db.QueryRow(ctx, `
		SELECT wi.id::TEXT, wi.number, g.owner, g.repository, g.issue_number, g.html_url, g.link_state, g.labels,
		       NOT `+productDiscussionEffectiveOpenSQL("wi", "g")+`
		  FROM work_item wi
		  JOIN product_discussion pd ON pd.id = wi.id
		  JOIN github_issue_link g ON g.work_item_id = wi.id
		 WHERE wi.id = $1::uuid AND wi.type = 'PRODUCT_DISCUSSION'`, workItemID).Scan(
		&t.WorkItemID, &t.Number, &t.Owner, &t.Repository, &t.IssueNumber, &t.HTMLURL, &t.LinkState, &labels, &t.ResolvedOrClosed)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, &apierror.NotFoundError{Msg: "product discussion not found"}
	}
	if err != nil {
		return t, fmt.Errorf("read product discussion link target: %w", err)
	}
	t.Labels = []string{}
	if len(labels) > 0 {
		if err := json.Unmarshal(labels, &t.Labels); err != nil {
			return t, fmt.Errorf("decode labels: %w", err)
		}
	}
	return t, nil
}

// RecordFirstResponseCandidate considers one GitHub comment as the issue's first reply
// (see productDiscussionSyncRepo.RecordFirstResponseCandidate); the manual link uses it
// right after registering.
func (r *productDiscussionRepo) RecordFirstResponseCandidate(ctx context.Context, c FirstResponseComment) (FirstResponseOutcome, error) {
	return (&productDiscussionSyncRepo{db: r.db}).RecordFirstResponseCandidate(ctx, c)
}

func (r *productDiscussionRepo) RegisterManualProductDiscussion(ctx context.Context, p ManualRegisterParams) (string, error) {
	if strings.TrimSpace(p.CaseID) == "" {
		return "", &apierror.ValidationError{Msg: "A case is required to register a product discussion."}
	}
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (string, error) {
		id, _, err := insertProductDiscussionRows(ctx, tx, productDiscussionRows{
			CaseID: p.CaseID, Actor: p.Actor, Title: p.Title, Priority: p.Priority, Category: p.Category,
			OpenedByEmail: p.OpenedByEmail, ABTTeam: p.ABTTeam, PublicIssueURL: p.PublicIssueURL,
			Issue: p.Issue, State: p.State, StateReason: p.StateReason, Labels: p.Labels,
			GitHubCreatedOn: p.GitHubCreatedOn, GitHubUpdatedOn: p.GitHubUpdatedOn, GitHubClosedOn: p.GitHubClosedOn,
			// opened_by_email is read from the issue body, which anyone who can edit the
			// issue can change: stored for display, never resolved to a user id.
			LinkSource: "MANUAL", ResolveOpenedByUser: false,
		})
		return id, err
	})
}

func (r *productDiscussionRepo) Unlink(ctx context.Context, caseID, workItemID, actor string) (bool, error) {
	ctx = WithSystemIdentity(ctx)
	if !validate.IsUUID(workItemID) || !validate.IsUUID(caseID) {
		return false, nil
	}
	tag, err := r.db.Exec(ctx, `
		UPDATE work_item_link SET is_active = false, updated_on = NOW(), updated_by = $3
		 WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS' AND is_active AND source <> 'CREATION'`, workItemID, caseID, actor)
	if err != nil {
		return false, fmt.Errorf("unlink product discussion: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return true, nil
	}
	var originating bool
	if err := r.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM work_item_link
		                WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS' AND is_active AND source = 'CREATION')`,
		workItemID, caseID).Scan(&originating); err != nil {
		return false, fmt.Errorf("check originating link: %w", err)
	}
	if originating {
		return false, ErrOriginatingCaseLink
	}
	return false, nil
}
