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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"golang.org/x/sync/errgroup"
)

// TimeCardRepository defines the persistence operations for the time_card
// and time_card_approver tables (migration 0041).
type TimeCardRepository interface {
	// SearchTimeCards returns a filtered, sorted, paginated slice of time
	// cards together with the total count of matching rows before
	// pagination. callerEmail is the caller's own resolved identity,
	// threaded down to this layer for a future authorization decision --
	// not enforced yet, same posture as AccountContactRepository's own
	// callerEmail parameter.
	SearchTimeCards(ctx context.Context, req domain.SearchTimeCardsRequest, callerEmail string) ([]domain.TimeCardView, int, error)
	// SearchCaseTimeCards returns the same filtered set as SearchTimeCards,
	// grouped and rolled up by case, together with the total count of
	// distinct matching cases before pagination. The returned project comes
	// from the case's own work_item.project_id, not any individual time
	// card's customer_project_id: the latter varies per row (in principle;
	// CreateTimeCard validates it against the case's project when supplied)
	// and grouping by it would fragment one case into multiple summary rows
	// while COUNT(DISTINCT tc.case_id) still counted it once. callerEmail is
	// threaded down for the same future-authorization reason as
	// SearchTimeCards.
	SearchCaseTimeCards(ctx context.Context, req domain.SearchTimeCardsRequest, callerEmail string) ([]domain.CaseTimeCardSummary, int, error)
	// AggregateTimeCards counts the time cards SearchTimeCards would match
	// for req.Filters, and sums their logged minutes, per value of
	// req.GroupBy. The service has already validated req (GroupBy, Measure,
	// and for "day" both dates and the window size); maxGroups is the
	// resolved cap (ignored for "day"). See domain.AggregateTimeCardsRequest
	// for the result's shape.
	AggregateTimeCards(ctx context.Context, req domain.AggregateTimeCardsRequest, maxGroups int) (domain.AggregateResponse, error)
	// CreateTimeCard inserts a new time card in the "submitted" state,
	// submitted by userID, plus one time_card_approver row per
	// req.ApproverIDs, all in one transaction. When req.ProjectID is
	// non-empty it must match the case's own project (work_item.project_id);
	// an empty req.ProjectID leaves customer_project_id NULL. Returns a
	// ValidationError if req.CaseID does not exist, req.ProjectID does not
	// match the case's project, or any approver id does not exist. The
	// card's own total minutes are limited to domain.MaxTimeCardMinutes by
	// the service layer; there is no cumulative per-case/per-day cap.
	CreateTimeCard(ctx context.Context, req domain.CreateTimeCardRequest, userID string) (domain.TimeCardView, error)
	// UpdateTimeCardFields applies req's non-nil editable fields (everything
	// except State/LeadComment, which go through TransitionTimeCardState
	// instead) to the time card identified by req.ID, replacing its approver
	// list wholesale when req.ApproverIDs is non-nil. Only the card's own
	// submitter (actorID) can edit it, and only while it is in the
	// "submitted" state -- both enforced atomically in the UPDATE's own
	// WHERE clause, not as a separate check, to avoid a TOCTOU gap. Returns
	// a ConflictError if the card does not exist, does not belong to
	// actorID, or is not in the "submitted" state (deliberately not
	// distinguished, the same as DeleteTimeCard below, so the response
	// can't be used to enumerate other users' card ids/states). Returns a
	// ValidationError if changing any of its five minute fields would
	// bring this card's own resulting total over domain.MaxTimeCardMinutes
	// (per card, not a cumulative daily total).
	UpdateTimeCardFields(ctx context.Context, req domain.UpdateTimeCardRequest, actorID string) (domain.TimeCardView, error)
	// TransitionTimeCardState sets the time card identified by id to state
	// ("approved" or "rejected", validated by the caller), recording
	// actorID as approved_by_id when approving and leadComment (if any)
	// regardless of which transition. May be done by either an eligible
	// approver (a row in time_card_approver for this card) or a holder of
	// the global "admin" role (approve-by-exception, not scoped to any
	// particular card's own approver list -- the same "admin" role
	// recompute_user_type, migration 0011, already treats as a distinct
	// global grant), in both cases other than the card's own submitter, and
	// only while the card is still "submitted" -- all checked and then acted
	// on inside one transaction (a SELECT ... FOR UPDATE followed by the
	// UPDATE) so a concurrent approver-list/role edit or a second transition
	// attempt can't slip through between the check and the write. Returns a
	// NotFoundError if id does not exist; a ForbiddenError if actorID is
	// neither an eligible approver nor an admin, or is the card's own
	// submitter (self-approval, blocked regardless of role); a
	// ConflictError if the card is not currently "submitted" (already
	// approved/rejected/processed/recalled).
	TransitionTimeCardState(ctx context.Context, id string, state domain.TimeCardState, leadComment *string, actorID string) (domain.TimeCardView, error)
	// OverrideApprovedTimeCardBillable sets is_billable on the time card
	// identified by id to isBillable, but only while the card is in the
	// "approved" state, recording actorID as updated_by. It is the one edit an
	// approved card accepts (UpdateTimeCardFields refuses anything outside the
	// "submitted" state). Unlike UpdateTimeCardFields it does not require
	// actorID to be the card's submitter: authorization (admin-only) is the
	// caller's responsibility and is not checked here. The state check and the
	// write happen in one transaction (SELECT ... FOR UPDATE then UPDATE) so a
	// concurrent state change cannot slip between them. Returns applied=false,
	// with no error and no write, when the card does not exist or is not
	// approved, so the caller can fall back to the regular edit path. On
	// success returns the refreshed view and the previous is_billable value
	// (a NULL column reads as false) for the caller's audit record. The
	// override is not sticky: a later case update that re-marks the case's
	// time cards (severity change across the LOW boundary, "patch" tag added
	// while LOW, case type transfer across that boundary) replaces it.
	OverrideApprovedTimeCardBillable(ctx context.Context, id string, isBillable bool, actorID string) (view domain.TimeCardView, previous bool, applied bool, err error)
	// DeleteTimeCard permanently deletes the time card identified by id, but
	// only if it belongs to submitterID and is still in the "submitted"
	// state. Returns a ConflictError otherwise (including if id does not
	// exist at all) -- by the time this is called the caller has already
	// resolved the card, so any mismatch here means it changed concurrently
	// or was never theirs to delete.
	DeleteTimeCard(ctx context.Context, id, submitterID string) error
	// SetTimeCardSNSysID best-effort persists ServiceNow's own sys_id for the
	// time card identified by id (migration 0135) -- called from
	// CreateTimeCard's async ServiceNow mirror success path, never from the
	// synchronous request path. A no-op (returns nil) if id does not exist.
	SetTimeCardSNSysID(ctx context.Context, id, snSysID string) error
	// GetTimeCardSNSysID returns the ServiceNow sys_id previously stored for
	// id by SetTimeCardSNSysID, or nil if none is stored yet. Returns a
	// NotFoundError if id does not exist -- callers that need this before a
	// DELETE (which removes the row entirely, taking sn_sys_id with it) must
	// call this first, synchronously, while the row still exists.
	GetTimeCardSNSysID(ctx context.Context, id string) (*string, error)
}

type timeCardRepo struct {
	db *Scoped
}

// NewTimeCardRepository constructs a TimeCardRepository backed by the given
// Scoped connection. time_card's project-membership visibility (migration
// 0144) is enforced entirely by Postgres RLS now -- this repository
// applies no project filtering of its own.
func NewTimeCardRepository(db *Scoped) TimeCardRepository {
	return &timeCardRepo{db: db}
}

// The five per-activity minute columns are wrapped in COALESCE(...,0) --
// same reasoning and same precedent as project_stats_repo.go's own
// timeCardMinutesExpr: these columns are nullable, and scanTimeCardView
// below scans them into plain (non-pointer) int locals, which errors
// ("cannot scan NULL into *int") the moment any one of them is NULL on any
// row this query returns. COALESCE at the SQL layer is the minimal,
// root-cause fix -- no Go struct/scan-target change is needed once the SQL
// itself guarantees non-NULL.
const timeCardSelectColumns = `
	tc.id, tc.work_date, tc.is_billable, tc.state::TEXT, tc.issue_complexity::TEXT,
	COALESCE(tc.analyzing_minutes,0), COALESCE(tc.setting_up_minutes,0), COALESCE(tc.reproducing_debugging_minutes,0),
	COALESCE(tc.providing_solution_minutes,0), COALESCE(tc.patching_minutes,0), tc.work_log_comment, tc.lead_comment,
	u.id, TRIM(COALESCE(u.name, CONCAT_WS(' ', u.first_name, u.last_name))),
	ab.id, TRIM(COALESCE(ab.name, CONCAT_WS(' ', ab.first_name, ab.last_name))),
	p.id, p.name,
	wi.id, wi.number, wi.subject`

// timeCardFromJoins joins work_item directly (not "case"): time_card.case_id
// now references work_item(id) generically (migration 0041's most recent
// revision), not "case"(id) specifically -- a time card can be logged
// against any case-like work_item type, not just CASE. Only wi.number/
// wi.subject are ever read for the case reference, so no "case"-specific
// column is needed here at all.
const timeCardFromJoins = `
	FROM time_card tc
	JOIN "user" u ON u.id = tc.user_id
	LEFT JOIN "user" ab ON ab.id = tc.approved_by_id
	LEFT JOIN project p ON p.id = tc.customer_project_id
	JOIN work_item wi ON wi.id = tc.case_id`

func scanTimeCardView(row interface{ Scan(...any) error }) (domain.TimeCardView, error) {
	var (
		v                                                      domain.TimeCardView
		workDate                                               *time.Time
		isBillable                                             *bool
		state, issueComplexity                                 *string
		analyzing, settingUp, reproducing, providing, patching int
		userID, userName                                       string
		approvedByID, approvedByName                           *string
		projectID, projectName                                 *string
		caseID, caseNumber, caseSubject                        string
	)
	err := row.Scan(
		&v.ID, &workDate, &isBillable, &state, &issueComplexity,
		&analyzing, &settingUp, &reproducing, &providing, &patching, &v.WorkLogComment, &v.RejectionReason,
		&userID, &userName,
		&approvedByID, &approvedByName,
		&projectID, &projectName,
		&caseID, &caseNumber, &caseSubject,
	)
	if err != nil {
		return domain.TimeCardView{}, err
	}
	// time_card_state_enum is UPPER_SNAKE_CASE (migration 0041's most recent
	// revision); domain.TimeCardState's own values are lowercase.
	if state != nil {
		lower := strings.ToLower(*state)
		v.State = &lower
	}
	// issue_complexity does NOT follow that same lowercase convention on the
	// wire -- the portal webapp's own IssueComplexity type is ServiceNow's
	// real "Issue Complexity" choice-list vocabulary ("N/A"/"Low"/"Medium"/
	// "High", exact case), matched with a strict-case allow-list on read
	// (KNOWN_ISSUE_COMPLEXITIES in that webapp's useTimeSheets.ts) that maps
	// anything else to unset rather than guessing. A plain strings.ToLower
	// here produced "not_applicable"/"low"/"medium"/"high", none of which
	// ever matched that allow-list -- every Postgres-sourced card's issue
	// complexity silently read back as unset, confirmed by tracing the
	// webapp's own read path. issueComplexityFromEnum reverses
	// normalizeIssueComplexity's own write-side mapping.
	if issueComplexity != nil {
		mapped := issueComplexityFromEnum(*issueComplexity)
		v.IssueComplexity = &mapped
	}

	v.TimeAnalyzing = analyzing
	v.TimeSettingUp = settingUp
	v.TimeReproducingDebugging = reproducing
	v.TimeProvidingSolution = providing
	v.TimePatching = patching
	v.TotalTime = float64(analyzing + settingUp + reproducing + providing + patching)
	if isBillable != nil {
		v.HasBillable = *isBillable
	}
	if workDate != nil {
		d := workDate.Format("2006-01-02")
		v.WorkDate = d
		// CreatedOn is deprecated and documented to carry the same value as
		// WorkDate until callers migrate off it -- see TimeCardView's own
		// doc comment.
		v.CreatedOn = d
	}
	v.User = &domain.TimeCardRef{ID: userID, Name: userName}
	if approvedByID != nil {
		name := ""
		if approvedByName != nil {
			name = *approvedByName
		}
		v.ApprovedBy = &domain.TimeCardRef{ID: *approvedByID, Name: name}
	}
	if projectID != nil {
		name := ""
		if projectName != nil {
			name = *projectName
		}
		v.Project = &domain.TimeCardRef{ID: *projectID, Name: name}
	}
	v.Case = &domain.TimeCardCaseRef{ID: caseID, Number: caseNumber, Name: caseSubject}
	return v, nil
}

// getTimeCardByID fetches the full view (including approvers) for one time
// card. Shared by CreateTimeCard/UpdateTimeCardFields/TransitionTimeCardState
// so all three return the exact same shape SearchTimeCards does.
func (r *timeCardRepo) getTimeCardByID(ctx context.Context, id string) (domain.TimeCardView, error) {
	return getTimeCardViewByID(ctx, r.db, id)
}

// timeCardQuerier is the Query+QueryRow subset both pgx.Tx and *Scoped
// satisfy, so the time card view read can run against either the pool or a
// transaction already in progress.
type timeCardQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// getTimeCardViewByID is getTimeCardByID against q, letting a caller read the
// view inside its own transaction (so a failed read rolls the write back).
func getTimeCardViewByID(ctx context.Context, q timeCardQuerier, id string) (domain.TimeCardView, error) {
	query := "SELECT " + timeCardSelectColumns + " " + timeCardFromJoins + " WHERE tc.id = $1"
	v, err := scanTimeCardView(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TimeCardView{}, &apierror.NotFoundError{Msg: "time card not found"}
	}
	if err != nil {
		return domain.TimeCardView{}, fmt.Errorf("get time card by id: %w", err)
	}

	approversByCard, err := getApproversFor(ctx, q, []string{id})
	if err != nil {
		return domain.TimeCardView{}, err
	}
	v.Approvers = approversByCard[id]
	return v, nil
}

// getApprovers batch-fetches the approver list for every id in timeCardIDs,
// avoiding one query per card.
func (r *timeCardRepo) getApprovers(ctx context.Context, timeCardIDs []string) (map[string][]domain.TimeCardRef, error) {
	return getApproversFor(ctx, r.db, timeCardIDs)
}

// getApproversFor is getApprovers against q (the pool or an open transaction).
func getApproversFor(ctx context.Context, q timeCardQuerier, timeCardIDs []string) (map[string][]domain.TimeCardRef, error) {
	out := map[string][]domain.TimeCardRef{}
	if len(timeCardIDs) == 0 {
		return out, nil
	}

	rows, err := q.Query(ctx, `
		SELECT tca.time_card_id, u.id, TRIM(COALESCE(u.name, CONCAT_WS(' ', u.first_name, u.last_name)))
		FROM time_card_approver tca
		JOIN "user" u ON u.id = tca.approver_id
		WHERE tca.time_card_id = ANY($1::uuid[])
		ORDER BY tca.created_on, tca.id`, timeCardIDs)
	if err != nil {
		return nil, fmt.Errorf("list time card approvers: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var timeCardID, userID, userName string
		if err := rows.Scan(&timeCardID, &userID, &userName); err != nil {
			return nil, fmt.Errorf("scan time card approver: %w", err)
		}
		out[timeCardID] = append(out[timeCardID], domain.TimeCardRef{ID: userID, Name: userName})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate time card approvers: %w", err)
	}
	return out, nil
}

// timeCardWhereClause builds the shared WHERE clause + args used by both
// SearchTimeCards and SearchCaseTimeCards, so the two can never drift out of
// sync on which cards a given filter set matches.
func timeCardWhereClause(f *domain.SearchTimeCardsFilters) (string, []any) {
	where := "WHERE 1=1"
	args := []any{}
	if f == nil {
		return where, args
	}

	argIdx := 1
	add := func(clause string, val any) {
		where += fmt.Sprintf(" AND "+clause, argIdx)
		args = append(args, val)
		argIdx++
	}

	if len(f.ProjectIDs) > 0 {
		add("tc.customer_project_id = ANY($%d::uuid[])", f.ProjectIDs)
	}
	if f.CaseID != nil {
		add("tc.case_id = $%d", *f.CaseID)
	}
	if f.UserID != nil {
		add("tc.user_id = $%d", *f.UserID)
	}
	if len(f.UserIDs) > 0 {
		add("tc.user_id = ANY($%d::uuid[])", f.UserIDs)
	}
	if len(f.TeamIDs) > 0 {
		// Today's roster: a card counts for the teams its engineer is in now,
		// whichever team they were in when they logged it.
		add("EXISTS (SELECT 1 FROM team_member tm WHERE tm.user_id = tc.user_id AND tm.team_id = ANY($%d::uuid[]))", f.TeamIDs)
	}
	if f.ApproverID != nil {
		// Their own cards are always excluded -- see SearchTimeCardsFilters.ApproverID's own doc comment.
		where += fmt.Sprintf(" AND EXISTS (SELECT 1 FROM time_card_approver tca WHERE tca.time_card_id = tc.id AND tca.approver_id = $%d) AND tc.user_id <> $%d", argIdx, argIdx)
		args = append(args, *f.ApproverID)
		argIdx++
	}
	if f.ApprovedByID != nil {
		add("tc.approved_by_id = $%d", *f.ApprovedByID)
	}
	if f.StartDate != nil {
		// ::text::date, not a direct ::date cast: pgx v5's date codec has no
		// encode plan for a raw Go string once the server infers the
		// parameter's OID as `date` (which a direct cast does) -- casting
		// through text first keeps the parameter bound as text (matching a
		// Go string's own default codec), with the date conversion then
		// happening server-side. See the identical fix in
		// change_request_repo.go's PlannedStartOn/PlannedEndOn handling.
		add("tc.work_date >= $%d::text::date", *f.StartDate)
	}
	if f.EndDate != nil {
		add("tc.work_date <= $%d::text::date", *f.EndDate)
	}
	if len(f.States) > 0 {
		// time_card_state_enum's labels are UPPER_SNAKE_CASE; domain.TimeCardState's
		// own values are lowercase.
		states := make([]string, len(f.States))
		for i, st := range f.States {
			states[i] = strings.ToUpper(string(st))
		}
		// ::text[] before ::time_card_state_enum[]: this repository never
		// registers time_card_state_enum/_time_card_state_enum with pgx, so
		// binding a []string directly to ANY($n::time_card_state_enum[])
		// has no encode plan for that array OID. Casting through text[]
		// first keeps the parameter bound as pgx's default []string codec,
		// with the enum conversion happening server-side -- same fix as
		// every other enum column in this file, just for an array bind.
		add("tc.state = ANY($%d::text[]::time_card_state_enum[])", states)
	}
	return where, args
}

// SearchTimeCards implements TimeCardRepository.
func (r *timeCardRepo) SearchTimeCards(ctx context.Context, req domain.SearchTimeCardsRequest, _ string) ([]domain.TimeCardView, int, error) {
	where, args := timeCardWhereClause(req.Filters)

	sortCol := "tc.updated_on"
	if req.SortBy.Field == domain.TimeCardSortFieldWorkDate {
		sortCol = "tc.work_date"
	}
	sortDir := "DESC"
	if req.SortBy.Order == domain.TimeCardSortOrderAsc {
		sortDir = "ASC"
	}

	countQuery := "SELECT COUNT(*) " + timeCardFromJoins + " " + where
	dataQuery := fmt.Sprintf("SELECT %s %s %s ORDER BY %s %s, tc.id LIMIT $%d OFFSET $%d",
		timeCardSelectColumns, timeCardFromJoins, where, sortCol, sortDir, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), req.Pagination.Limit, req.Pagination.Offset)

	var total int
	var views []domain.TimeCardView

	eg, egCtx := errgroup.WithContext(ctx)

	eg.Go(func() error {
		if err := r.db.QueryRow(egCtx, countQuery, args...).Scan(&total); err != nil {
			return fmt.Errorf("count time cards: %w", err)
		}
		return nil
	})

	eg.Go(func() error {
		rows, err := r.db.Query(egCtx, dataQuery, dataArgs...)
		if err != nil {
			return fmt.Errorf("query time cards: %w", err)
		}
		defer rows.Close()

		out := make([]domain.TimeCardView, 0, req.Pagination.Limit)
		for rows.Next() {
			v, err := scanTimeCardView(rows)
			if err != nil {
				return fmt.Errorf("scan time card: %w", err)
			}
			out = append(out, v)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate time cards: %w", err)
		}
		views = out
		return nil
	})

	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}

	ids := make([]string, len(views))
	for i, v := range views {
		ids[i] = v.ID
	}
	approversByCard, err := r.getApprovers(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range views {
		views[i].Approvers = approversByCard[views[i].ID]
	}

	return views, total, nil
}

// timeCardAggregateColumns maps an AggregateTimeCardsRequest.GroupBy value
// (other than "day", which has its own query) to the key and label it
// groups by. A card with no project has no "project" bucket; it is counted
// in "others", so every grouping adds up to the same totals. A label never
// reads empty or NULL: a user with no name falls back to their email, then
// user name; a project with no name to its key.
var timeCardAggregateColumns = map[string]struct{ key, label string }{
	domain.TimeCardGroupByState: {"tc.state::TEXT", "tc.state::TEXT"},
	domain.TimeCardGroupByUser: {"u.id::TEXT",
		"COALESCE(NULLIF(TRIM(COALESCE(u.name, CONCAT_WS(' ', u.first_name, u.last_name))), ''), u.email, u.user_name, u.id::TEXT)"},
	domain.TimeCardGroupByProject: {"p.id::TEXT", "COALESCE(NULLIF(TRIM(p.name), ''), p.key, p.id::TEXT)"},
}

// AggregateTimeCards implements TimeCardRepository.
func (r *timeCardRepo) AggregateTimeCards(ctx context.Context, req domain.AggregateTimeCardsRequest, maxGroups int) (domain.AggregateResponse, error) {
	if req.GroupBy == domain.TimeCardGroupByDay {
		return r.aggregateTimeCardsByDay(ctx, req)
	}
	if req.GroupBy == domain.TimeCardGroupByTeam {
		return r.aggregateTimeCardsByTeam(ctx, req, maxGroups)
	}
	col, ok := timeCardAggregateColumns[req.GroupBy]
	if !ok {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy contains invalid value: " + req.GroupBy}
	}
	rank := "bucket_count DESC, bucket_minutes DESC"
	if req.Measure == domain.TimeCardMeasureMinutes {
		rank = "bucket_minutes DESC, bucket_count DESC"
	}

	where, args := timeCardWhereClause(req.Filters)
	query := fmt.Sprintf(`
		SELECT %s AS bucket, %s AS bucket_label, COUNT(*) AS bucket_count, SUM(%s) AS bucket_minutes
		%s %s
		GROUP BY 1, 2
		ORDER BY %s, bucket_label, bucket`, col.key, col.label, timeCardMinutesExpr, timeCardFromJoins, where, rank)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return domain.AggregateResponse{}, fmt.Errorf("aggregate time cards: %w", err)
	}
	defer rows.Close()

	buckets, keyless, err := scanTimeCardBuckets(rows, req.GroupBy == domain.TimeCardGroupByState)
	if err != nil {
		return domain.AggregateResponse{}, err
	}
	shown := buckets
	if maxGroups > 0 && maxGroups < len(buckets) {
		shown = buckets[:maxGroups]
	}
	resp := timeCardAggregateResponse(shown)
	othersCount, othersMinutes := 0, 0
	for _, b := range buckets[len(shown):] {
		othersCount += b.Count
		othersMinutes += *b.TotalMinutes
	}
	othersCount += keyless.Count
	othersMinutes += *keyless.TotalMinutes
	resp.OthersCount = othersCount
	resp.OthersMinutes = &othersMinutes
	resp.TotalRecords += othersCount
	*resp.TotalMinutes += othersMinutes
	return resp, nil
}

// aggregateTimeCardsByDay is AggregateTimeCards for the "day" grouping: one
// bucket per day from Filters.StartDate to Filters.EndDate (the service has
// required both), in date order, a day with no cards included at zero.
func (r *timeCardRepo) aggregateTimeCardsByDay(ctx context.Context, req domain.AggregateTimeCardsRequest) (domain.AggregateResponse, error) {
	if req.Filters == nil || req.Filters.StartDate == nil || req.Filters.EndDate == nil {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy day requires filters.startDate and filters.endDate"}
	}
	where, args := timeCardWhereClause(req.Filters)
	args = append(args, *req.Filters.StartDate, *req.Filters.EndDate)
	// ::text::date for the series bounds, as in timeCardWhereClause's own
	// date filters.
	query := fmt.Sprintf(`
		WITH matched AS (
			SELECT tc.work_date AS work_date, %s AS minutes
			%s %s
		)
		SELECT to_char(d, 'YYYY-MM-DD') AS bucket, to_char(d, 'YYYY-MM-DD') AS bucket_label,
		       COUNT(m.work_date) AS bucket_count, COALESCE(SUM(m.minutes), 0) AS bucket_minutes
		FROM generate_series($%d::text::date, $%d::text::date, interval '1 day') AS d
		LEFT JOIN matched m ON m.work_date = d::date
		GROUP BY d
		ORDER BY d`, timeCardMinutesExpr, timeCardFromJoins, where, len(args)-1, len(args))

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return domain.AggregateResponse{}, fmt.Errorf("aggregate time cards by day: %w", err)
	}
	defer rows.Close()

	buckets, _, err := scanTimeCardBuckets(rows, false)
	if err != nil {
		return domain.AggregateResponse{}, err
	}
	resp := timeCardAggregateResponse(buckets)
	zero := 0
	resp.OthersMinutes = &zero
	return resp, nil
}

// aggregateTimeCardsByTeam is AggregateTimeCards for the "team" grouping: one
// bucket per team in Filters.TeamIDs (the service has required them), with the
// matched cards of that team's current members (team_member), a team with none
// at zero. A card counts once in each of those teams its engineer is in, so the
// totals are the buckets' sums, the top maxGroups shown and the rest in
// "others".
func (r *timeCardRepo) aggregateTimeCardsByTeam(ctx context.Context, req domain.AggregateTimeCardsRequest, maxGroups int) (domain.AggregateResponse, error) {
	if req.Filters == nil || len(req.Filters.TeamIDs) == 0 {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy team requires filters.teamIds"}
	}
	rank := "bucket_count DESC, bucket_minutes DESC"
	if req.Measure == domain.TimeCardMeasureMinutes {
		rank = "bucket_minutes DESC, bucket_count DESC"
	}
	where, args := timeCardWhereClause(req.Filters)
	args = append(args, req.Filters.TeamIDs)
	query := fmt.Sprintf(`
		WITH matched AS (
			SELECT tc.id AS id, tc.user_id AS user_id, %s AS minutes
			%s %s
		)
		SELECT t.id::TEXT AS bucket, t.name AS bucket_label,
		       COUNT(m.id) AS bucket_count, COALESCE(SUM(m.minutes), 0) AS bucket_minutes
		FROM team t
		LEFT JOIN matched m ON EXISTS (SELECT 1 FROM team_member tm WHERE tm.team_id = t.id AND tm.user_id = m.user_id)
		WHERE t.id = ANY($%d::uuid[])
		GROUP BY t.id, t.name
		ORDER BY %s, bucket_label, bucket`, timeCardMinutesExpr, timeCardFromJoins, where, len(args), rank)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return domain.AggregateResponse{}, fmt.Errorf("aggregate time cards by team: %w", err)
	}
	defer rows.Close()

	buckets, _, err := scanTimeCardBuckets(rows, false)
	if err != nil {
		return domain.AggregateResponse{}, err
	}
	shown := buckets
	if maxGroups > 0 && maxGroups < len(buckets) {
		shown = buckets[:maxGroups]
	}
	resp := timeCardAggregateResponse(shown)
	othersCount, othersMinutes := 0, 0
	for _, b := range buckets[len(shown):] {
		othersCount += b.Count
		othersMinutes += *b.TotalMinutes
	}
	resp.OthersCount = othersCount
	resp.OthersMinutes = &othersMinutes
	resp.TotalRecords += othersCount
	*resp.TotalMinutes += othersMinutes
	return resp, nil
}

// scanTimeCardBuckets reads AggregateTimeCards' (bucket, bucket_label,
// bucket_count, bucket_minutes) rows. lower lower-cases key and label, for
// the state grouping: time_card_state_enum's labels are UPPER_SNAKE_CASE,
// domain.TimeCardState's values (what the states filter accepts) lowercase.
// A row with no key (the cards with no project) is no bucket: its count and
// minutes come back as the second result, for the caller's "others".
func scanTimeCardBuckets(rows pgx.Rows, lower bool) ([]domain.AggregateBucket, domain.AggregateBucket, error) {
	var buckets []domain.AggregateBucket
	keylessMinutes := 0
	keyless := domain.AggregateBucket{TotalMinutes: &keylessMinutes}
	for rows.Next() {
		var key, label *string
		var count, minutes int
		if err := rows.Scan(&key, &label, &count, &minutes); err != nil {
			return nil, keyless, fmt.Errorf("scan time card bucket: %w", err)
		}
		if key == nil || label == nil {
			keyless.Count += count
			keylessMinutes += minutes
			continue
		}
		k, l := *key, *label
		if lower {
			k, l = strings.ToLower(k), strings.ToLower(l)
		}
		buckets = append(buckets, domain.AggregateBucket{Key: k, Label: l, Count: count, TotalMinutes: &minutes})
	}
	if err := rows.Err(); err != nil {
		return nil, keyless, fmt.Errorf("iterate time card buckets: %w", err)
	}
	return buckets, keyless, nil
}

// timeCardAggregateResponse is the response for buckets with nothing folded
// into "others" yet: totals are the buckets' own sums.
func timeCardAggregateResponse(buckets []domain.AggregateBucket) domain.AggregateResponse {
	total, minutes := 0, 0
	for _, b := range buckets {
		total += b.Count
		minutes += *b.TotalMinutes
	}
	if buckets == nil {
		buckets = []domain.AggregateBucket{}
	}
	return domain.AggregateResponse{Groups: buckets, TotalRecords: total, TotalMinutes: &minutes}
}

// SearchCaseTimeCards implements TimeCardRepository.
func (r *timeCardRepo) SearchCaseTimeCards(ctx context.Context, req domain.SearchTimeCardsRequest, _ string) ([]domain.CaseTimeCardSummary, int, error) {
	where, args := timeCardWhereClause(req.Filters)

	countQuery := fmt.Sprintf(`SELECT COUNT(DISTINCT tc.case_id) FROM time_card tc %s`, where)

	dataQuery := fmt.Sprintf(`
		SELECT wi.id, wi.number, wi.subject, wi.created_on, wi.updated_on, wi.created_by, wi.updated_by,
		       p.id, p.name,
		       COALESCE(SUM(tc.analyzing_minutes + tc.setting_up_minutes + tc.reproducing_debugging_minutes + tc.providing_solution_minutes + tc.patching_minutes), 0) AS total_minutes,
		       COUNT(tc.id) AS total_count,
		       COALESCE(SUM(CASE WHEN tc.is_billable THEN tc.analyzing_minutes + tc.setting_up_minutes + tc.reproducing_debugging_minutes + tc.providing_solution_minutes + tc.patching_minutes ELSE 0 END), 0) AS billable_minutes,
		       COUNT(*) FILTER (WHERE tc.is_billable) AS billable_count,
		       COALESCE(SUM(CASE WHEN NOT COALESCE(tc.is_billable, false) THEN tc.analyzing_minutes + tc.setting_up_minutes + tc.reproducing_debugging_minutes + tc.providing_solution_minutes + tc.patching_minutes ELSE 0 END), 0) AS non_billable_minutes,
		       COUNT(*) FILTER (WHERE NOT COALESCE(tc.is_billable, false)) AS non_billable_count
		FROM time_card tc
		JOIN work_item wi ON wi.id = tc.case_id
		LEFT JOIN project p ON p.id = wi.project_id
		%s
		GROUP BY wi.id, wi.number, wi.subject, wi.created_on, wi.updated_on, wi.created_by, wi.updated_by, p.id, p.name
		ORDER BY wi.updated_on DESC, wi.id
		LIMIT $%d OFFSET $%d`, where, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), req.Pagination.Limit, req.Pagination.Offset)

	var total int
	var summaries []domain.CaseTimeCardSummary

	eg, egCtx := errgroup.WithContext(ctx)

	eg.Go(func() error {
		if err := r.db.QueryRow(egCtx, countQuery, args...).Scan(&total); err != nil {
			return fmt.Errorf("count case time cards: %w", err)
		}
		return nil
	})

	eg.Go(func() error {
		rows, err := r.db.Query(egCtx, dataQuery, dataArgs...)
		if err != nil {
			return fmt.Errorf("query case time cards: %w", err)
		}
		defer rows.Close()

		out := make([]domain.CaseTimeCardSummary, 0, req.Pagination.Limit)
		for rows.Next() {
			var (
				caseID, caseNumber, caseSubject      string
				caseCreatedOn, caseUpdatedOn         time.Time
				createdBy, updatedBy                 string
				projectID, projectName               *string
				totalMinutes, totalCount             int
				billableMinutes, billableCount       int
				nonBillableMinutes, nonBillableCount int
			)
			if err := rows.Scan(
				&caseID, &caseNumber, &caseSubject, &caseCreatedOn, &caseUpdatedOn, &createdBy, &updatedBy,
				&projectID, &projectName,
				&totalMinutes, &totalCount, &billableMinutes, &billableCount, &nonBillableMinutes, &nonBillableCount,
			); err != nil {
				return fmt.Errorf("scan case time card: %w", err)
			}

			createdOnStr := caseCreatedOn.UTC().Format(time.RFC3339)
			summary := domain.CaseTimeCardSummary{
				Case: domain.CaseTimeCardCaseRef{
					ID:        caseID,
					Number:    caseNumber,
					Name:      caseSubject,
					UpdatedOn: caseUpdatedOn.UTC().Format(time.RFC3339),
					CreatedOn: &createdOnStr,
					CreatedBy: &createdBy,
					UpdatedBy: &updatedBy,
				},
				TotalTime:   float64(totalMinutes),
				TotalCount:  totalCount,
				Billable:    domain.CaseTimeCardBillingInfo{TotalTime: float64(billableMinutes), Count: billableCount},
				NonBillable: domain.CaseTimeCardBillingInfo{TotalTime: float64(nonBillableMinutes), Count: nonBillableCount},
			}
			if projectID != nil {
				name := ""
				if projectName != nil {
					name = *projectName
				}
				summary.Case.Project = &domain.EntityRef{ID: *projectID, Name: name}
			}
			out = append(out, summary)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate case time cards: %w", err)
		}
		summaries = out
		return nil
	})

	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}

	return summaries, total, nil
}

// normalizeIssueComplexity upper-cases a caller-supplied issue-complexity
// value, the same as every other write here already did, but first maps
// ServiceNow's own real "Issue Complexity" choice-list label "N/A" to
// time_card_issue_complexity_enum's real label "NOT_APPLICABLE" -- the two
// spellings have never agreed. The portal webapp's IssueComplexity type is
// deliberately "N/A"/"Low"/"Medium"/"High" (ServiceNow's own vocabulary,
// shared by both data sources on one contract), and the ServiceNow-backed
// write path forwards that string unchanged -- only Postgres has ever had an
// enum of its own to disagree with it. Confirmed live: every time card
// logged through the portal with the default "N/A" complexity against this
// data source failed the INSERT outright with "invalid input value for enum
// time_card_issue_complexity_enum" (SQLSTATE 22P02), since "N/A" ignored a
// Latin cast -- not a casing problem strings.ToUpper could ever fix on its
// own. "Low"/"Medium"/"High" already match the enum's own labels once
// upper-cased and pass through this helper unchanged.
func normalizeIssueComplexity(raw string) string {
	if strings.EqualFold(raw, "N/A") {
		return "NOT_APPLICABLE"
	}
	return strings.ToUpper(raw)
}

// issueComplexityFromEnum reverses normalizeIssueComplexity: maps a stored
// time_card_issue_complexity_enum label back to the exact casing the portal
// webapp's own IssueComplexity type expects. Falls back to the raw stored
// value, unmapped, for anything unrecognized (a future enum label added here
// without a matching case) -- the webapp's own strict-case allow-list
// (KNOWN_ISSUE_COMPLEXITIES in useTimeSheets.ts) already treats an unmapped
// value as unset rather than guessing, so there's nothing better to do with
// it here than pass it through unchanged.
func issueComplexityFromEnum(stored string) string {
	switch strings.ToUpper(stored) {
	case "NOT_APPLICABLE":
		return "N/A"
	case "LOW":
		return "Low"
	case "MEDIUM":
		return "Medium"
	case "HIGH":
		return "High"
	default:
		return stored
	}
}

// CreateTimeCard implements TimeCardRepository.
func (r *timeCardRepo) CreateTimeCard(ctx context.Context, req domain.CreateTimeCardRequest, userID string) (domain.TimeCardView, error) {
	id, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) (string, error) {
		return createTimeCardTx(ctx, tx, req, userID)
	})
	if err != nil {
		return domain.TimeCardView{}, err
	}
	return r.getTimeCardByID(ctx, id)
}

// createTimeCardTx is CreateTimeCard's body, run inside the transaction
// Scoped.InTx opens and sets identity on -- factored out so early returns
// stay plain `return "", err` instead of needing a second err-only variable
// alongside the id this method must also hand back to its caller.
func createTimeCardTx(ctx context.Context, tx pgx.Tx, req domain.CreateTimeCardRequest, userID string) (string, error) {
	// The case's own project is work_item.project_id -- case_id now
	// references work_item(id) generically (migration 0041's most recent
	// revision), not "case"(id) specifically, so this looks up work_item
	// directly rather than joining through "case".
	// time_card.customer_project_id is a separate, independently-settable
	// column, so without this check a caller could attach an unrelated
	// existing project to a case's time card. Validate a supplied
	// req.ProjectID against it in this same transaction; when none is
	// supplied, leave customer_project_id NULL (unchanged behavior) rather
	// than auto-filling it in.
	// The type filter matters, not just style: case_id's FK is into
	// work_item(id) generically, with no type constraint of its own, so
	// without this a time card could be logged against a CHANGE_REQUEST or
	// INCIDENT id -- caseLikeWorkItemTypes (case_repo.go) is the same
	// case/engagement/service_request/security_report_analysis/announcement
	// set every other case-scoped query in this codebase restricts to.
	var caseProjectID *string
	err := tx.QueryRow(ctx, `SELECT project_id FROM work_item WHERE id = $1 AND type = ANY(`+caseLikeWorkItemTypes+`)`, req.CaseID).Scan(&caseProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &apierror.NotFoundError{Msg: "case not found"}
	}
	if err != nil {
		return "", fmt.Errorf("look up case project: %w", err)
	}
	if req.ProjectID != "" && (caseProjectID == nil || *caseProjectID != req.ProjectID) {
		return "", &apierror.ValidationError{Msg: "projectId must match the case's own project"}
	}

	// 'SUBMITTED' (not 'submitted') and issue_complexity's ::text::enum cast:
	// time_card_state_enum/time_card_issue_complexity_enum are UPPER_SNAKE_CASE
	// (migration 0041's most recent revision). The ::text::enum cast on
	// issue_complexity -- not a direct ::enum cast -- avoids the same pgx v5
	// codec issue this file's date fields already work around: once the
	// server infers a parameter's OID as a custom enum type, pgx has no
	// binary encode plan for a raw Go string.
	// $1 is the same userID value bound into three different-typed columns
	// (created_by/updated_by are VARCHAR, user_id is UUID). Postgres unifies
	// a parameter's type across EVERY one of its usages in a statement, not
	// per-usage -- casting only one occurrence still left the other two
	// bare and in conflict ("inconsistent types deduced for parameter $1:
	// character varying versus uuid"), confirmed against a real connection.
	// Every usage needs its own explicit cast for each to independently
	// resolve, which is also why $1::text (not left bare) appears on the
	// created_by/updated_by usages here even though VARCHAR is the column's
	// native type. This was never caught before because every existing
	// test doubles CreateTimeCard's repository, never exercising this SQL
	// against real Postgres.
	const insertQuery = `
		INSERT INTO time_card (
			id, created_on, updated_on, created_by, updated_by,
			case_id, customer_project_id, user_id, work_date, is_billable, state,
			issue_complexity, work_log_comment,
			analyzing_minutes, setting_up_minutes, reproducing_debugging_minutes,
			providing_solution_minutes, patching_minutes
		) VALUES (
			gen_random_uuid(), NOW(), NOW(), $1::text, $1::text,
			$2, $3, $1::text::uuid, $4::text::date, $5, 'SUBMITTED',
			$6::text::time_card_issue_complexity_enum, $7, $8, $9, $10, $11, $12
		) RETURNING id`

	var issueComplexity *string
	if req.IssueComplexity != nil {
		normalized := normalizeIssueComplexity(*req.IssueComplexity)
		issueComplexity = &normalized
	}

	var id string
	err = tx.QueryRow(ctx, insertQuery,
		userID, req.CaseID, nullIfEmpty(req.ProjectID), req.Date, req.IsBillable,
		issueComplexity, req.WorkLogComment,
		req.TimeAnalyzing, req.TimeSettingUp, req.TimeReproducingDebugging, req.TimeProvidingSolution, req.TimePatching,
	).Scan(&id)
	if err != nil {
		if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return "", &apierror.ValidationError{Msg: "one or more referenced IDs do not exist: " + pgErr.Detail}
		}
		if IsRLSPolicyViolation(err) {
			// NotFoundError, not ValidationError, and no UUID echoed back --
			// matching call_request_repo.go's identical RLS-violation
			// mapping (and this whole PR's own convention throughout):
			// existence of a case outside the caller's project is never
			// revealed by the error's shape.
			return "", &apierror.NotFoundError{Msg: "case not found"}
		}
		return "", fmt.Errorf("insert time card: %w", err)
	}

	for _, approverID := range req.ApproverIDs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO time_card_approver (id, created_on, updated_on, created_by, updated_by, time_card_id, approver_id)
			 VALUES (gen_random_uuid(), NOW(), NOW(), $1, $1, $2, $3)`,
			userID, id, approverID,
		); err != nil {
			if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23503" {
				return "", &apierror.ValidationError{Msg: "one or more approver IDs do not exist: " + pgErr.Detail}
			}
			return "", fmt.Errorf("insert time card approver: %w", err)
		}
	}

	return id, nil
}

// UpdateTimeCardFields implements TimeCardRepository.
func (r *timeCardRepo) UpdateTimeCardFields(ctx context.Context, req domain.UpdateTimeCardRequest, actorID string) (domain.TimeCardView, error) {
	sets := []string{"updated_on = NOW()"}
	args := []any{}
	argIdx := 1

	add := func(assignment string, val any) {
		sets = append(sets, fmt.Sprintf(assignment, argIdx))
		args = append(args, val)
		argIdx++
	}

	add("updated_by = $%d", actorID)
	// actorArg is reused below in the WHERE clause's ownership check
	// (AND user_id = $actorArg) -- the same bound value backing SET
	// updated_by above, referenced a second time by its existing
	// placeholder rather than appended again.
	actorArg := argIdx - 1
	if req.Date != nil {
		add("work_date = $%d::text::date", *req.Date)
	}
	if req.IsBillable != nil {
		add("is_billable = $%d", *req.IsBillable)
	}
	if req.IssueComplexity != nil {
		add("issue_complexity = $%d::text::time_card_issue_complexity_enum", normalizeIssueComplexity(*req.IssueComplexity))
	}
	if req.WorkLogComment != nil {
		add("work_log_comment = $%d", *req.WorkLogComment)
	}
	if req.TimeAnalyzing != nil {
		add("analyzing_minutes = $%d", *req.TimeAnalyzing)
	}
	if req.TimeSettingUp != nil {
		add("setting_up_minutes = $%d", *req.TimeSettingUp)
	}
	if req.TimeReproducingDebugging != nil {
		add("reproducing_debugging_minutes = $%d", *req.TimeReproducingDebugging)
	}
	if req.TimeProvidingSolution != nil {
		add("providing_solution_minutes = $%d", *req.TimeProvidingSolution)
	}
	if req.TimePatching != nil {
		add("patching_minutes = $%d", *req.TimePatching)
	}

	args = append(args, req.ID)
	// user_id = $actorArg is the ownership check: without it, any
	// authenticated caller could edit any other user's submitted time card
	// (an IDOR) purely by knowing its id. Only the submitter may edit their
	// own card while it's submitted -- matching DeleteTimeCard's own
	// ownership guard below.
	query := fmt.Sprintf(`UPDATE time_card SET %s WHERE id = $%d AND user_id = $%d AND state = 'SUBMITTED' RETURNING id`, strings.Join(sets, ", "), argIdx, actorArg)

	// Only a change to one of the five minute fields can move the card's own
	// total, so an edit touching just e.g. workLogComment, date or approvers
	// skips the read below entirely.
	affectsTotal := req.TimeAnalyzing != nil || req.TimeSettingUp != nil ||
		req.TimeReproducingDebugging != nil || req.TimeProvidingSolution != nil || req.TimePatching != nil

	var id string
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if affectsTotal {
			var analyzing, settingUp, reproducing, providing, patching int
			// Every one of the five duration columns is nullable on a real
			// row (see
			// TestTimeCardIntegration_SearchTimeCardsToleratesNullDurationColumns's
			// own regression history above) -- COALESCE the minutes the same
			// way scanTimeCardView's own select list does. FOR UPDATE so a
			// concurrent edit of this same card can't slip a different
			// stored value in between this read and the UPDATE below.
			err := tx.QueryRow(ctx, `
				SELECT COALESCE(analyzing_minutes, 0), COALESCE(setting_up_minutes, 0),
				       COALESCE(reproducing_debugging_minutes, 0), COALESCE(providing_solution_minutes, 0),
				       COALESCE(patching_minutes, 0)
				FROM time_card WHERE id = $1 AND user_id = $2 AND state = 'SUBMITTED'
				FOR UPDATE`,
				req.ID, actorID,
			).Scan(&analyzing, &settingUp, &reproducing, &providing, &patching)
			if errors.Is(err, pgx.ErrNoRows) {
				return &apierror.ConflictError{Msg: "time card is not editable (it may not exist, may not belong to you, or is no longer in the submitted state)"}
			}
			if err != nil {
				return fmt.Errorf("read time card for total minutes check: %w", err)
			}
			merge := func(reqVal *int, current int) int {
				if reqVal != nil {
					return *reqVal
				}
				return current
			}
			newCardTotal := merge(req.TimeAnalyzing, analyzing) + merge(req.TimeSettingUp, settingUp) +
				merge(req.TimeReproducingDebugging, reproducing) + merge(req.TimeProvidingSolution, providing) +
				merge(req.TimePatching, patching)
			if newCardTotal > domain.MaxTimeCardMinutes {
				return &apierror.ValidationError{Msg: domain.MaxTimeCardMinutesMessage}
			}
		}

		if err := tx.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return &apierror.ConflictError{Msg: "time card is not editable (it may not exist, may not belong to you, or is no longer in the submitted state)"}
			}
			if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23503" {
				return &apierror.ValidationError{Msg: "one or more referenced IDs do not exist: " + pgErr.Detail}
			}
			return fmt.Errorf("update time card fields: %w", err)
		}

		if req.ApproverIDs != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM time_card_approver WHERE time_card_id = $1`, id); err != nil {
				return fmt.Errorf("clear time card approvers: %w", err)
			}
			for _, approverID := range req.ApproverIDs {
				if _, err := tx.Exec(ctx,
					`INSERT INTO time_card_approver (id, created_on, updated_on, created_by, updated_by, time_card_id, approver_id)
					 VALUES (gen_random_uuid(), NOW(), NOW(), $1, $1, $2, $3)`,
					actorID, id, approverID,
				); err != nil {
					if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23503" {
						return &apierror.ValidationError{Msg: "one or more approver IDs do not exist: " + pgErr.Detail}
					}
					return fmt.Errorf("insert time card approver: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return domain.TimeCardView{}, err
	}

	return r.getTimeCardByID(ctx, id)
}

// TransitionTimeCardState implements TimeCardRepository.
func (r *timeCardRepo) TransitionTimeCardState(ctx context.Context, id string, state domain.TimeCardState, leadComment *string, actorID string) (domain.TimeCardView, error) {
	var returnedID string
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		// Lock the actor's admin grant, if any, BEFORE the time_card row below
		// -- unlike the time_card_approver check (protected for free: every
		// approver-list edit's own UPDATE on this same time_card row, in
		// UpdateTimeCardFields, shares and serializes against the FOR UPDATE
		// lock taken just below), an "admin" grant lives in user_role/role,
		// a table with no relationship to any particular time_card row at
		// all. Without locking it here too, nothing in this transaction
		// would stop a concurrent DELETE FROM user_role revoking this exact
		// grant from landing in the gap between this eligibility check and
		// the UPDATE further down -- FOR UPDATE on time_card only ever locks
		// the time_card row, never this one. Locking it first, in its own
		// statement, means a concurrent revocation of this specific grant
		// blocks on this transaction committing/rolling back, the same
		// guarantee the approver-list case already had implicitly. Every
		// matching row is locked (user_role has no UNIQUE(user_id, role_id)
		// -- see this repository's own package doc on duplicate grants --
		// so more than one is possible), and zero rows (not currently an
		// admin) locks nothing, which is correct: there is no grant to
		// protect.
		adminGrantRows, err := tx.Query(ctx, `
			SELECT ur.id FROM user_role ur JOIN role r ON r.id = ur.role_id
			WHERE ur.user_id = $1 AND r.name = 'admin' FOR UPDATE OF ur`, actorID,
		)
		if err != nil {
			return fmt.Errorf("lock admin role grant: %w", err)
		}
		isAdmin := adminGrantRows.Next()
		adminGrantRows.Close()
		if err := adminGrantRows.Err(); err != nil {
			return fmt.Errorf("lock admin role grant: %w", err)
		}

		// Lock the row and check eligibility AND current state before writing
		// anything: only an approver on this specific card, OR a holder of the
		// global "admin" role locked above (approve-by-exception -- see that
		// role's own use in recompute_user_type, migration 0011), and in both
		// cases other than the card's own submitter, may transition it, and
		// only while it is still "submitted" -- without that state check, an
		// eligible approver could re-approve/reject an already approved/
		// rejected/processed/recalled card. FOR UPDATE holds the lock across
		// both statements in this transaction, closing the gap a plain
		// check-then-UPDATE would leave for a concurrent approver-list edit
		// (or a second transition attempt) to race through. Postgres applies
		// both the SELECT and UPDATE policies to a FOR UPDATE lock --
		// time_card's RLS policies (migration 0144) use the same
		// is_project_member condition for both, so a legitimate caller's own
		// row satisfies both together.
		var submitterID string
		var currentState *string
		var isApprover bool
		err = tx.QueryRow(ctx, `
			SELECT tc.user_id, tc.state::TEXT,
			       EXISTS (
			           SELECT 1 FROM time_card_approver tca WHERE tca.time_card_id = tc.id AND tca.approver_id = $2
			       )
			FROM time_card tc WHERE tc.id = $1 FOR UPDATE`, id, actorID,
		).Scan(&submitterID, &currentState, &isApprover)
		if errors.Is(err, pgx.ErrNoRows) {
			return &apierror.NotFoundError{Msg: "time card not found"}
		}
		if err != nil {
			return fmt.Errorf("check time card approver eligibility: %w", err)
		}
		if !(isApprover || isAdmin) || submitterID == actorID {
			return &apierror.ForbiddenError{Msg: "only an eligible approver, or an admin, other than the submitter, may approve or reject this time card"}
		}
		// time_card_state_enum is UPPER_SNAKE_CASE; domain.TimeCardStateSubmitted
		// is lowercase.
		if currentState == nil || strings.ToUpper(*currentState) != strings.ToUpper(string(domain.TimeCardStateSubmitted)) {
			return &apierror.ConflictError{Msg: "time card is not in the submitted state (it may already have been approved, rejected, processed, or recalled)"}
		}

		// $2's ::text::enum cast on SET (not a direct ::enum cast) avoids the
		// same pgx v5 codec issue this file's date fields already work around
		// -- see CreateTimeCard's own comment on this. The CASE WHEN comparison
		// stays a bare text comparison against the same (already-uppercased)
		// $2 value, matching case_repo.go's updateCaseQuery's identical pattern
		// for case_state_enum.
		const query = `
			UPDATE time_card
			SET state = $2::text::time_card_state_enum,
			    lead_comment = COALESCE($3, lead_comment),
			    approved_by_id = CASE WHEN $2 = 'APPROVED' THEN $4::uuid ELSE approved_by_id END,
			    updated_on = NOW(),
			    updated_by = $4
			WHERE id = $1
			RETURNING id`

		if err := tx.QueryRow(ctx, query, id, strings.ToUpper(string(state)), leadComment, actorID).Scan(&returnedID); err != nil {
			if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23503" {
				return &apierror.ValidationError{Msg: pgErr.Detail}
			}
			return fmt.Errorf("transition time card state: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.TimeCardView{}, err
	}

	return r.getTimeCardByID(ctx, returnedID)
}

// OverrideApprovedTimeCardBillable implements TimeCardRepository. The
// refreshed view is read in the same transaction as the write. The override is
// not sticky: a later severity change across the LOW boundary, a "patch" tag
// added while the case is LOW, or a case type transfer across that boundary
// re-marks every time card on the case (approved ones included), replacing it.
func (r *timeCardRepo) OverrideApprovedTimeCardBillable(ctx context.Context, id string, isBillable bool, actorID string) (domain.TimeCardView, bool, bool, error) {
	var previous, applied bool
	var view domain.TimeCardView
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		var current *bool
		var state *string
		err := tx.QueryRow(ctx, `SELECT is_billable, state::TEXT FROM time_card WHERE id = $1 FOR UPDATE`, id).Scan(&current, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read time card for billable override: %w", err)
		}
		// time_card_state_enum is UPPER_SNAKE_CASE; domain.TimeCardStateApproved
		// is lowercase.
		if state == nil || !strings.EqualFold(*state, string(domain.TimeCardStateApproved)) {
			return nil
		}
		if _, err := tx.Exec(ctx,
			`UPDATE time_card SET is_billable = $2, updated_on = NOW(), updated_by = $3 WHERE id = $1`,
			id, isBillable, actorID,
		); err != nil {
			return fmt.Errorf("override approved time card billable: %w", err)
		}
		// Read the refreshed view inside this transaction, before commit: a
		// failed read rolls the update back instead of leaving a persisted
		// change reported to the caller as an error.
		v, err := getTimeCardViewByID(ctx, tx, id)
		if err != nil {
			return err
		}
		view = v
		previous = current != nil && *current
		applied = true
		return nil
	})
	if err != nil {
		return domain.TimeCardView{}, false, false, err
	}
	if !applied {
		return domain.TimeCardView{}, false, false, nil
	}
	return view, previous, true, nil
}

// DeleteTimeCard implements TimeCardRepository.
func (r *timeCardRepo) DeleteTimeCard(ctx context.Context, id, submitterID string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM time_card WHERE id = $1 AND user_id = $2 AND state = 'SUBMITTED'`, id, submitterID)
	if err != nil {
		return fmt.Errorf("delete time card: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return &apierror.ConflictError{Msg: "time card cannot be deleted (it may not exist, may not belong to you, or is no longer in the submitted state)"}
	}
	return nil
}

// SetTimeCardSNSysID implements TimeCardRepository.
func (r *timeCardRepo) SetTimeCardSNSysID(ctx context.Context, id, snSysID string) error {
	_, err := r.db.Exec(ctx, `UPDATE time_card SET sn_sys_id = $1 WHERE id = $2`, snSysID, id)
	if err != nil {
		return fmt.Errorf("set time card sn sys id: %w", err)
	}
	return nil
}

// GetTimeCardSNSysID implements TimeCardRepository.
func (r *timeCardRepo) GetTimeCardSNSysID(ctx context.Context, id string) (*string, error) {
	var snSysID *string
	err := r.db.QueryRow(ctx, `SELECT sn_sys_id FROM time_card WHERE id = $1`, id).Scan(&snSysID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &apierror.NotFoundError{Msg: "time card not found"}
	}
	if err != nil {
		return nil, fmt.Errorf("get time card sn sys id: %w", err)
	}
	return snSysID, nil
}
