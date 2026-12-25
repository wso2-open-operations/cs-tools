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

	"github.com/jackc/pgx/v5"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"golang.org/x/sync/errgroup"
)

// SLAStatusRepository defines the read operations backing GET /sla-status —
// see domain.SLAStatus's own doc comment for what it replaced and why.
type SLAStatusRepository interface {
	// SearchActiveSLAStatuses returns every currently-active (sla.is_active =
	// true) clock across every case-like work item, one row per
	// (work_item, sla_policy.target), paginated. There used to be a
	// sourceFilter parameter here, scoping the result to sla.source='CSM' or
	// 'SERVICENOW' -- that column is gone (migration TODO): this engine's
	// own clock registration and the previous system's own sync job no
	// longer both write into "sla" at cutover, so there is nothing left to
	// distinguish a row by. Every caller (the CSM Portal's own SLA tab,
	// csm-notification-service's Redis-recovery reconciliation pass) now
	// gets every active clock, full stop. filters narrows the result by
	// severity/case type/case id-or-number-or-WSO2-id search/elapsed-percentage
	// bucket -- see domain.SLAStatusFilters' own doc comment; its zero value
	// applies no filtering at all.
	SearchActiveSLAStatuses(ctx context.Context, pagination domain.Pagination, filters domain.SLAStatusFilters) ([]domain.SLAStatus, int, error)

	// GetClockState returns one "sla" row for (workItemID, target) --
	// regardless of is_active -- so a caller can tell a genuinely resolved
	// clock (a real row, in a terminal stage) apart from one that was simply
	// never registered at all (no row found), which SearchActiveSLAStatuses's
	// own is_active-filtered list can never distinguish between (both look
	// like "not in the active list"). Added for csm-notification-service's
	// own pre-alert verification -- see that repo's own CLAUDE.md, "SLA
	// breach-alerting engine" -- which needs exactly that distinction to
	// avoid either suppressing a genuine alert over an unrelated
	// registration failure, or confirming the wrong clock incarnation after
	// a severity revision.
	//
	// slaID, when non-empty, narrows the lookup to that EXACT "sla" row
	// (its own primary key, domain.SLAClockState.ID/SLAStatus.ID) instead of
	// picking "whichever row is most recently started" -- the real fix for
	// the known, deliberate limitation this method's own history carried:
	// the per-policy registration guard lets two policies register clocks
	// against the same (work_item, target) at once (confirmed live, not
	// just a theoretical "Hosting case" example -- RESPONSE and RESOLUTION
	// both routinely carry more than one policy per case in real data), and
	// a caller that only ever asked by (work_item, target) had no way to
	// tell which of the two a given wake entry it already holds was
	// actually about. A slaID that matches no row for this (workItemID,
	// target) at all reports Found=false, same as no row existing. Passing
	// "" keeps the original, still-ambiguous "most recently started"
	// behavior, for a caller that genuinely doesn't know (or is discovering,
	// not verifying) which row it means -- see csm-notification-service's
	// own ReviseClocks, which deliberately calls this with "" because it's
	// finding out what entity-service's CURRENT policy resolution is, not
	// re-checking a specific one it already tracked.
	//
	// target must be a real sla_policy_target_enum label ("RESPONSE"/
	// "WORKAROUND"/"RESOLUTION"). domain.SLAClockState.Found is false, every
	// other field at its zero value, when no row exists for this
	// (workItemID, target) at all.
	GetClockState(ctx context.Context, workItemID, target, slaID string) (domain.SLAClockState, error)
}

type slaStatusRepo struct {
	db *Scoped
}

// NewSLAStatusRepository constructs an SLAStatusRepository backed by the
// given connection pool.
func NewSLAStatusRepository(db *Scoped) SLAStatusRepository {
	return &slaStatusRepo{db: db}
}

// activeSLAStatusCTE is shared by the count and page queries below. It picks
// the one relevant "sla" row per (work_item, sla_policy.target): "sla" can
// carry more than one row per pair (a policy reset re-applies the SLA, see
// the live count in CLAUDE.md), so this takes the most recently started one,
// falling back to most recently updated for the rare row with no start_on.
// sp.target IS NOT NULL excludes the handful of "sla" rows (3, checked live)
// whose policy has no target set at all -- nothing this endpoint could label
// as a clock type.
//
// Also carries schedule/business_pause_duration so the data query's own
// scanSLAStatus can apply the same business-day correction GetClockState
// already applies to a single clock -- see scanSLAStatus's own comment.
//
// Known, deliberate limitation (see entity-service/CLAUDE.md's own note):
// `DISTINCT ON (s.work_item_id, sp.target)` picks exactly one row per
// target, but the per-policy registration guard allows two policies to both
// have a genuinely open (is_active = TRUE) clock on the same target at
// once -- `s.is_active` already excludes every terminal row (CANCELLED/
// ACHIEVED/COMPLETED all set it FALSE), so the remaining ambiguity is
// narrower than GetClockState's own (which has none of that filter, by
// design -- see that method's own doc comment): only between two
// simultaneously-open rows, where `ORDER BY ... start_on DESC NULLS LAST,
// updated_on DESC` below picks the more recently started/updated one.
// Keying this read by clock id or policy instead of target would be the
// real fix, deliberately out of scope here.
const activeSLAStatusCTE = `
	WITH active_sla AS (
		SELECT DISTINCT ON (s.work_item_id, sp.target)
			s.id AS sla_id, s.work_item_id, sp.target, s.live_elapsed_percentage AS business_elapsed_percentage,
			s.live_has_breached AS has_breached, s.live_stage AS stage, s.start_on,
			s.paused_on, s.pause_duration, sp.duration,
			-- sp.duration, not s.duration: see migration 0272's own doc
			-- comment -- the stored sla.duration snapshot can be permanently
			-- wrong, sla_policy.duration can't stay wrong for more than the
			-- window of whatever corrupted it.
			COALESCE(sp.schedule, '') AS schedule, s.business_pause_duration,
			sp.applies_to IS NOT NULL AS product_discussion
		FROM sla_live s
		JOIN sla_policy sp ON sp.id = s.sla_policy_id
		WHERE s.is_active AND sp.target IS NOT NULL
		ORDER BY s.work_item_id, sp.target, s.start_on DESC NULLS LAST, s.updated_on DESC
	)`

// activeSLAStatusFromJoins resolves each row's case-like display data --
// mirrors caseRepo.GetCaseByID's own product/severity joins exactly (see
// that query's own comments for why), restricted to case-like types only.
// The account/project/project_type joins exist purely to feed
// csm-notification-service's own Chat-audience routing (Team, onboarding
// status, evaluation-account flag) — see domain.SLAStatus's own doc
// comment for each field.
const activeSLAStatusFromJoins = `
	FROM active_sla als
	JOIN work_item wi ON wi.id = als.work_item_id
	LEFT JOIN "case" c ON c.id = wi.id
	` + caseLikeJoins + `
	LEFT JOIN deployed_product dp ON dp.id = wi.deployed_product_id
	LEFT JOIN product prod ON prod.id = dp.product_id
	LEFT JOIN product_version pv ON pv.id = dp.version_id
	LEFT JOIN account a ON a.id = wi.account_id
	LEFT JOIN "group" cre ON cre.id = a.cre_team_id
	LEFT JOIN team cre_team ON cre_team.id = a.cre_team_id
	LEFT JOIN LATERAL (
		SELECT tm.user_id
		FROM team_member tm
		WHERE tm.team_id = a.cre_team_id AND tm.role = 'lead'
		ORDER BY tm.created_on, tm.user_id
		LIMIT 1
	) lead_tm ON TRUE
	LEFT JOIN "user" teamlead ON teamlead.id = lead_tm.user_id
	LEFT JOIN "user" ae ON ae.id = wi.assigned_to_id
	LEFT JOIN project p ON p.id = wi.project_id
	LEFT JOIN project_type pt ON pt.id = p.project_type_id
	WHERE wi.type = ANY(` + caseLikeWorkItemTypes + `)`

// evaluationSubscriptionProjectTypeName is project_type.name's exact value
// for the "Evaluation Subscription" type. Matched by name, not a hardcoded
// id: project_type isn't seeded by this repo's own migrations (it's
// populated by an external sync), so nothing guarantees a given row's id
// is the same across environments -- name has a UNIQUE constraint and is
// the stable, portable key here.
const evaluationSubscriptionProjectTypeName = "Evaluation Subscription"

// onboardingTeamKey is team.key's exact value for the Customer Onboarding
// team -- matched by key (UNIQUE), not name (team.name carries no such
// constraint), for the same "stable, portable, can't silently match the
// wrong row" reasoning evaluationSubscriptionProjectTypeName's own doc
// comment gives for matching project_type by name instead of id.
//
// slaClockStateOnboardingStatuses mirrors csm-notification-service's own
// chataudience.onboardingStatuses (internal/chataudience/resolve.go) --
// the same project.onboarding_status raw values that route an SLA breach
// alert to the Onboarding Chat audience also redirect GetClockState's own
// TeamEmail/TeamLeadName to the Customer Onboarding team instead of the
// case's real CRE team, so the breach email lands in the same team's inbox
// the Chat card now posts to. Kept in sync by hand across the two repos,
// like internal/events/internal/eventbus already are -- changing one
// without the other silently desyncs which team gets notified from which
// channel.
const onboardingTeamKey = "customer_onboarding_team"

var slaClockStateOnboardingStatuses = []string{"IN_PROGRESS", "NOT_STARTED"}

// stringOrEmpty returns "" for a nil column value rather than propagating a
// nil *string into a domain type's plain string fields. Shared across this
// package's repositories (was previously defined alongside the now-removed
// sla_clocks repository).
func stringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// nullIfEmpty returns nil for an empty string so it's stored as SQL NULL
// rather than an empty-string value — matches stringOrEmpty's read-back
// convention above.
func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// scanSLAStatus reads one row of SearchActiveSLAStatuses' data query.
//
// BusinessElapsedPercent is corrected the same way GetClockState's own doc
// comment explains: als.business_elapsed_percentage (sla_live's view column)
// is a flat wall-clock figure with no business-day calendar of its own, so
// for a still-running (IN_PROGRESS/BREACHED) clock bound to a 'WSO2 Business
// days' policy it is wrong -- a Friday-started clock 's "live" percentage
// drifts over the weekend when nothing should be accumulating at all. Before
// this fix, GetClockState (the single-clock detail view) silently
// overwrote that same wrong figure while this bulk path (the CSM Portal
// table view) did not, so the same clock showed two different percentages
// in the two views. Recomputed here via businessDayElapsedSnapshot -- the
// exact same formula GetClockState/CompleteClock/SetPaused/RecomputeActive
// all share -- rather than duplicated. A PAUSED or terminal row's stored
// figure was already frozen correctly, business-day-aware, at the moment it
// was written, so only the live stages are recomputed.
func scanSLAStatus(row interface{ Scan(...any) error }) (domain.SLAStatus, error) {
	var s domain.SLAStatus
	var target, severity, caseType string
	var caseNumber, wso2CaseID, caseTitle, engagementType, productName, state, teamName, onboardingStatus *string
	var teamEmail, teamLeadName, assigneeName, assigneeEmail *string
	var stage, schedule string
	var isEvaluation, productDiscussion bool
	var pauseDurationSeconds *int64
	var durationSeconds int64
	var businessPauseSeconds float64
	err := row.Scan(
		&s.ID, &s.CaseID, &target, &s.BusinessElapsedPercent, &s.HasBreached, &stage, &s.StartedOn,
		&s.PausedOn, &pauseDurationSeconds, &durationSeconds, &schedule, &businessPauseSeconds, &productDiscussion,
		&caseNumber, &wso2CaseID, &caseTitle, &caseType, &engagementType,
		&productName, &severity, &state, &teamName, &onboardingStatus, &isEvaluation,
		&teamEmail, &teamLeadName, &assigneeName, &assigneeEmail,
	)
	if err != nil {
		return domain.SLAStatus{}, err
	}
	s.ClockType = strings.ToLower(target)
	s.IsPaused = stage == "PAUSED"
	if pauseDurationSeconds != nil {
		s.PauseDurationSeconds = *pauseDurationSeconds
	}
	s.DurationSeconds = durationSeconds
	s.Schedule = schedule
	s.BusinessPauseDurationSeconds = int64(businessPauseSeconds)
	if _, breached, pct, ok := businessDayCorrectedLiveState(schedule, productDiscussion, stage, s.StartedOn, businessPauseSeconds, float64(durationSeconds)); ok {
		// Both BusinessElapsedPercent AND HasBreached are corrected together
		// here -- an earlier version of this method corrected only the
		// percentage, leaving HasBreached (and, in GetClockState's own
		// equivalent correction, Stage) to still come from sla_live's own
		// flat-time computation. That let a business-day clock report
		// HasBreached=true right next to a corrected percentage well under
		// 100 -- one response disagreeing with itself. See
		// businessDayCorrectedLiveState's own doc comment for the confirmed
		// example.
		s.BusinessElapsedPercent = pct
		s.HasBreached = breached
	}
	s.CaseNumber = stringOrEmpty(caseNumber)
	s.WSO2CaseID = stringOrEmpty(wso2CaseID)
	s.CaseTitle = stringOrEmpty(caseTitle)
	s.CaseType = caseType
	// engagement_type_enum is UPPER_SNAKE_CASE ("MIGRATION"); SLAStatus.EngagementType
	// carries the lowercase domain value ("migration"), same convention as
	// CaseView.EngagementType (case_repo.go) and CaseCreatedPayload.EngagementType.
	s.EngagementType = strings.ToLower(stringOrEmpty(engagementType))
	s.Product = stringOrEmpty(productName)
	s.State = stringOrEmpty(state)
	s.Team = stringOrEmpty(teamName)
	s.ProjectOnboardingStatus = stringOrEmpty(onboardingStatus)
	s.IsEvaluationAccount = isEvaluation
	s.TeamEmail = stringOrEmpty(teamEmail)
	s.TeamLeadName = stringOrEmpty(teamLeadName)
	s.AssigneeName = stringOrEmpty(assigneeName)
	s.AssigneeEmail = stringOrEmpty(assigneeEmail)
	if sev, ok := caseSeverityFromEnum[severity]; ok {
		s.Priority = strings.ToUpper(string(sev))
	}
	return s, nil
}

// appendSLAStatusFilterSQL appends filters' own bind values to *args (whose
// current contents already occupy $1..$len(*args)) and returns the
// "AND ..." SQL fragment referencing the newly appended placeholders. Used
// for both the count and data queries below, which otherwise share no
// argument numbering (the data query has its own leading
// evaluationSubscriptionProjectTypeName arg the count query doesn't need) --
// each call starts from that query's own *args, so the placeholder numbers
// always line up with what was actually appended to it.
//
// Severity/CaseType/Search are plain, already-selected columns with no
// business-day-correction problem (unlike ElapsedBucket -- see
// SearchActiveSLAStatuses' own doc comment on why that one is filtered in Go
// instead), so a WHERE clause here keeps SQL-side pagination intact for
// every search that doesn't also filter by elapsed-percentage bucket.
func appendSLAStatusFilterSQL(f domain.SLAStatusFilters, args *[]any) string {
	var b strings.Builder
	if f.Severity != "" {
		if code, ok := caseSeverityToEnum[f.Severity]; ok {
			*args = append(*args, code)
			fmt.Fprintf(&b, " AND c.severity = $%d", len(*args))
		}
	}
	if f.CaseType != "" {
		*args = append(*args, f.CaseType)
		fmt.Fprintf(&b, " AND wi.type::TEXT = $%d", len(*args))
	}
	if f.Search != "" {
		// Case id: exact match (it's a UUID, not a prefix/substring the way
		// number/WSO2 id are). Number/WSO2 id: case-insensitive substring,
		// sharing one wildcarded arg between both ILIKEs. escapeLikeWildcards
		// (plg_users_repo.go) makes a literal "%" or "_" in the search term
		// match itself rather than acting as an ILIKE pattern -- same
		// convention every other ILIKE search in this package follows.
		*args = append(*args, f.Search)
		exactIdx := len(*args)
		*args = append(*args, "%"+escapeLikeWildcards(f.Search)+"%")
		likeIdx := len(*args)
		fmt.Fprintf(&b, " AND (wi.id::TEXT = $%d OR wi.number ILIKE $%d ESCAPE '\\' OR wi.wso2_id ILIKE $%d ESCAPE '\\')", exactIdx, likeIdx, likeIdx)
	}
	return b.String()
}

// slaElapsedBucketMatches reports whether pct falls in the named bucket --
// the eleven fixed ranges the CSM Portal's SLA Engine admin table filters by
// (domain.SLAElapsedBucket* constants). "" (no bucket filter requested)
// always matches, so a caller that never asks for one can share this
// unconditionally. Each ten-point bucket's lower bound is inclusive, upper
// bound exclusive, except 90to100 (inclusive of exactly 100%) and over100
// (exclusive of it) -- a clock at exactly 100% belongs in the former, not
// the latter.
func slaElapsedBucketMatches(bucket string, pct float64) bool {
	switch bucket {
	case domain.SLAElapsedBucketUnder10:
		return pct < 10
	case domain.SLAElapsedBucket10To20:
		return pct >= 10 && pct < 20
	case domain.SLAElapsedBucket20To30:
		return pct >= 20 && pct < 30
	case domain.SLAElapsedBucket30To40:
		return pct >= 30 && pct < 40
	case domain.SLAElapsedBucket40To50:
		return pct >= 40 && pct < 50
	case domain.SLAElapsedBucket50To60:
		return pct >= 50 && pct < 60
	case domain.SLAElapsedBucket60To70:
		return pct >= 60 && pct < 70
	case domain.SLAElapsedBucket70To80:
		return pct >= 70 && pct < 80
	case domain.SLAElapsedBucket80To90:
		return pct >= 80 && pct < 90
	case domain.SLAElapsedBucket90To100:
		return pct >= 90 && pct <= 100
	case domain.SLAElapsedBucketOver100:
		return pct > 100
	default:
		return true
	}
}

// slaStatusMatches reports whether a row's already-corrected IsPaused/
// HasBreached pair satisfies the named status filter (domain.SLAStatus*
// constants). "" (no status filter requested) always matches. StatusPaused
// and StatusBreached are not mutually exclusive against the same row -- a
// clock can be paused after its own wall-clock time already ran out, and
// such a row matches either filter if selected, the same way the CSM
// Portal's own status chips show both at once for it (see
// domain.SLAStatus*'s own doc comment).
func slaStatusMatches(status string, isPaused, hasBreached bool) bool {
	switch status {
	case domain.SLAStatusPaused:
		return isPaused
	case domain.SLAStatusBreached:
		return hasBreached
	case domain.SLAStatusInProgress:
		return !isPaused && !hasBreached
	default:
		return true
	}
}

// SearchActiveSLAStatuses implements SLAStatusRepository.
//
// ElapsedBucket/Stage can't be a SQL WHERE/HAVING clause the way
// Severity/CaseType/Search are: scanSLAStatus's own BusinessElapsedPercent
// and HasBreached are only final after their Go-side business-day
// correction (see that function's own doc comment) -- the raw columns a SQL
// predicate would have to filter on, als.business_elapsed_percentage/
// als.has_breached, are wrong for exactly the still-running, 'WSO2 Business
// days'-scheduled clocks a bucket/status filter most needs to get right. So
// whenever either is set, this fetches every row matching the OTHER filters
// with no SQL LIMIT/OFFSET, corrects and buckets/matches each one in Go
// (scanSLAStatus already does the correction), and paginates the filtered
// slice in Go instead -- bounded by the same modest active-clock total
// maxSLAStatusLimit's own doc comment already describes (around 5,500 rows
// checked live), not a new, unbounded read.
func (r *slaStatusRepo) SearchActiveSLAStatuses(ctx context.Context, pagination domain.Pagination, filters domain.SLAStatusFilters) ([]domain.SLAStatus, int, error) {
	bucketed := filters.ElapsedBucket != "" || filters.Stage != ""

	countArgs := []any{}
	countFilterSQL := appendSLAStatusFilterSQL(filters, &countArgs)
	countQuery := activeSLAStatusCTE + `
		SELECT COUNT(*)
		` + activeSLAStatusFromJoins + countFilterSQL

	dataArgs := []any{evaluationSubscriptionProjectTypeName}
	dataFilterSQL := appendSLAStatusFilterSQL(filters, &dataArgs)
	dataQuery := activeSLAStatusCTE + `
		SELECT als.sla_id::TEXT, als.work_item_id::TEXT, als.target::TEXT, COALESCE(als.business_elapsed_percentage, 0), COALESCE(als.has_breached, FALSE), COALESCE(als.stage::TEXT, ''), als.start_on,
		       als.paused_on, EXTRACT(EPOCH FROM als.pause_duration)::BIGINT,
		       COALESCE(EXTRACT(EPOCH FROM als.duration), 0)::BIGINT,
		       als.schedule, COALESCE(EXTRACT(EPOCH FROM als.business_pause_duration), 0), als.product_discussion,
		       wi.number, wi.wso2_id, wi.subject, wi.type::TEXT, eng.type::TEXT,
		       prod.name || COALESCE(' ' || pv.version, ''), COALESCE(c.severity::TEXT, ''),
		       ` + caseLikeStateColumn + `,
		       cre.name, p.onboarding_status::TEXT, COALESCE(pt.name = $1, FALSE),
		       cre_team.group_email, COALESCE(teamlead.name, NULLIF(TRIM(CONCAT_WS(' ', teamlead.first_name, teamlead.last_name)), '')),
		       COALESCE(ae.name, NULLIF(TRIM(CONCAT_WS(' ', ae.first_name, ae.last_name)), '')), ae.email
		` + activeSLAStatusFromJoins + dataFilterSQL + `
		ORDER BY als.work_item_id, als.target`
	if !bucketed {
		dataArgs = append(dataArgs, pagination.Limit, pagination.Offset)
		dataQuery += fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(dataArgs)-1, len(dataArgs))
	}

	var total int
	var statuses []domain.SLAStatus

	// Both queries join caseLikeStateColumn/caseLikeJoins, which LEFT JOINs
	// the RLS-protected `announcement` table (migration 000085). This
	// endpoint has no caller-scoped filtering of its own -- it's an
	// internal-caller-only read (see SLAStatusRepository's doc comment) -- so
	// Unrestricted is the correct scope here, not a resolved user scope: it
	// still must be set explicitly, in the same transaction as each query,
	// or a restricted announcement's state/severity columns come back NULL
	// instead of their real values. Stamped onto ctx once, then both Scoped
	// calls below pick it up automatically -- same convention as
	// case_repo.go's GetCaseByID/SearchCases and global_search_repo.go's
	// runSearch, all of which take an explicit scope rather than relying on
	// whatever identity ctx already carries.
	ctx = WithCallerIdentity(ctx, SearchScope{Unrestricted: true})

	if bucketed {
		// One query, no SQL pagination: every matching row is corrected and
		// bucketed in Go below, so the count and the page both come from
		// this same result set rather than a separate COUNT(*).
		rows, err := r.db.Query(ctx, dataQuery, dataArgs...)
		if err != nil {
			return nil, 0, fmt.Errorf("query active sla statuses: %w", err)
		}
		defer rows.Close()
		// Non-nil even with zero rows: SearchSLAStatusResponse.Statuses has
		// no omitempty, so a nil slice here would serialize as JSON null
		// instead of [] -- the webapp reads statuses.length unconditionally.
		matched := make([]domain.SLAStatus, 0)
		for rows.Next() {
			st, err := scanSLAStatus(rows)
			if err != nil {
				return nil, 0, fmt.Errorf("scan sla status: %w", err)
			}
			if slaElapsedBucketMatches(filters.ElapsedBucket, st.BusinessElapsedPercent) && slaStatusMatches(filters.Stage, st.IsPaused, st.HasBreached) {
				matched = append(matched, st)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, 0, fmt.Errorf("iterate active sla statuses: %w", err)
		}
		total = len(matched)
		start := pagination.Offset
		if start > total {
			start = total
		}
		end := start + pagination.Limit
		if end > total {
			end = total
		}
		statuses = matched[start:end]
		return statuses, total, nil
	}

	eg, egCtx := errgroup.WithContext(ctx)
	eg.Go(func() error {
		if err := r.db.QueryRow(egCtx, countQuery, countArgs...).Scan(&total); err != nil {
			return fmt.Errorf("count active sla statuses: %w", err)
		}
		return nil
	})
	eg.Go(func() error {
		rows, err := r.db.Query(egCtx, dataQuery, dataArgs...)
		if err != nil {
			return fmt.Errorf("query active sla statuses: %w", err)
		}
		defer rows.Close()
		result := make([]domain.SLAStatus, 0, pagination.Limit)
		for rows.Next() {
			st, err := scanSLAStatus(rows)
			if err != nil {
				return fmt.Errorf("scan sla status: %w", err)
			}
			result = append(result, st)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate active sla statuses: %w", err)
		}
		statuses = result
		return nil
	})
	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}

	return statuses, total, nil
}

// clockStateABT is a clock's ABT as case events carry it: the account's CRE
// team name, and noABT only when the account was found and has no CRE team,
// or its CRE team is not a CRE ABT (notABT: a team row of another type). A
// team id whose group row is missing, or no account, is unknown ("", false).
func clockStateABT(accountFound, hasTeam, notABT bool, teamName string) (abtTeam string, noABT bool) {
	switch {
	case !accountFound:
		return "", false
	case !hasTeam, notABT:
		return "", true
	default:
		return teamName, false
	}
}

// GetClockState implements SLAStatusRepository. Deliberately reads
// sla_live (not the raw "sla" table), matching SearchActiveSLAStatuses's
// own convention, so a still-live clock's stage/has_breached reflect the
// current, recomputed-at-read-time truth rather than whatever
// RecomputeActive's last periodic pass happened to write. Joins
// work_item/account/"group"/"user" only for the four display-only
// AssigneeName/AssigneeEmail/TeamEmail/TeamLeadName fields -- the same
// joins SearchActiveSLAStatuses's own activeSLAStatusFromJoins already
// makes for the identical fields -- added once csm-notification-service's
// SLA breach email reaction needed them from the exact same call it
// already makes before sending a breach alert, rather than resolve any
// other case-like display data this method still has no need for.
// Also joins project/project_type for ProjectOnboardingStatus/
// IsEvaluationAccount, the same two facts SearchActiveSLAStatuses already
// resolves -- added so csm-notification-service's SLA breach Chat alert can
// route through chataudience.Resolve with the case's real team/onboarding/
// evaluation facts instead of the hardcoded false/"" it used before this.
//
// OnboardingTeamEmail is a SEPARATE field from TeamEmail, not a swap of it:
// TeamEmail/TeamLeadName always stay the case's real CRE team (cre_team),
// unaffected by onboarding status. OnboardingTeamEmail additionally resolves
// the Customer Onboarding team's own group_email (onboardingTeamKey)
// whenever p.onboarding_status is one of slaClockStateOnboardingStatuses,
// "" otherwise -- by explicit request, an onboarding-stage case's breach
// EMAIL should reach BOTH inboxes (the team actually working the case, and
// whoever is running the onboarding), the same two-audience shape its
// breach CHAT card now posts to (see chataudience.Resolve's own doc
// comment) -- csm-notification-service sends to both addresses together
// rather than this service picking one. Every other field (AssigneeName/
// AssigneeEmail, and the Stage/HasBreached/etc. clock state itself) is
// completely unaffected by onboarding status.
//
// AssignmentGroupName is an INCIDENT's current assignment group (NULL, so
// empty, for every other type -- the joins are restricted to incidents):
// csm-notification-service resolves it to the incident's SRE team(s), whose
// team.group_email/chat_webhook_url its incident SLA alert uses.
// AssignmentGroupTeamKey is the team whose id that group has: an SME team's
// escalation group shares its team's id (SpecialistHandoffGroupRepository.
// EnsureTeamGroups), so an incident escalated to an SME team names it. TeamEmail/
// TeamLeadName stay the account CRE team's for every type, as before.
//

// BusinessElapsedPercent is NOT simply read off sla_live's own
// live_elapsed_percentage for every row: that view has no business-day
// calendar of its own (it only knows the flat wall-clock formula --
// see migration 0204/0245's own doc comments), so for a still-running
// (IN_PROGRESS/BREACHED) clock bound to a 'WSO2 Business days' policy, this
// method instead computes the live figure itself, through
// businessDayElapsedSnapshot (sla_engine_repo.go -- the exact same formula
// CompleteClock/SetPaused/RecomputeActive use, reused rather than
// duplicated here). Every other case -- 24x7, or PAUSED/terminal regardless
// of schedule -- reads the view's own value directly, which is already
// correct for those (a PAUSED/terminal row's figure was already frozen
// correctly, business-day-aware, at the moment it was written).
func (r *slaStatusRepo) GetClockState(ctx context.Context, workItemID, target, slaID string) (domain.SLAClockState, error) {
	args := []any{workItemID, target, evaluationSubscriptionProjectTypeName, onboardingTeamKey, slaClockStateOnboardingStatuses}

	// slaID narrows the read to that exact row -- the real fix for this
	// method's own former "known, deliberate limitation": the per-policy
	// registration guard lets two policies register clocks against the
	// same (work_item, target) at once, and without a row id to disambiguate,
	// this read could only ever pick one by ORDER BY/LIMIT 1 below, with no
	// way for a caller to tell whether that was the SAME row a wake entry it
	// already holds is about. Still deliberately NOT given a stage filter
	// even with slaID set: this method's whole reason for existing (see its
	// own doc comment) is returning the row REGARDLESS of stage/is_active,
	// so a caller can distinguish "cleanly resolved" from "never
	// registered" from "superseded by a later incarnation" -- a CodeRabbit
	// review already caught and fixed the bug an active-only filter causes
	// here once, and that reasoning is unchanged by slaID's addition.
	slaIDFilter := ""
	if slaID != "" {
		args = append(args, slaID)
		slaIDFilter = fmt.Sprintf(" AND s.id = $%d::uuid", len(args))
	}
	query := `
		SELECT s.id::TEXT, s.is_active, s.live_stage::TEXT, s.live_has_breached, s.start_on,
		       s.paused_on, EXTRACT(EPOCH FROM s.pause_duration)::BIGINT,
		       COALESCE(EXTRACT(EPOCH FROM s.business_pause_duration), 0),
		       COALESCE(EXTRACT(EPOCH FROM sp.duration), 0),
		       COALESCE(s.live_elapsed_percentage, 0),
		       COALESCE(sp.schedule, ''), sp.applies_to IS NOT NULL,
		       cre_team.group_email,
		       COALESCE(teamlead.name, NULLIF(TRIM(CONCAT_WS(' ', teamlead.first_name, teamlead.last_name)), '')),
		       COALESCE(ae.name, NULLIF(TRIM(CONCAT_WS(' ', ae.first_name, ae.last_name)), '')), ae.email,
		       p.onboarding_status::TEXT, COALESCE(pt.name = $3, FALSE),
		       CASE WHEN p.onboarding_status::TEXT = ANY($5::TEXT[]) THEN onboarding_team.group_email ELSE NULL END,
		       incident_group.name, incident_group_team.key,
		       abt_account.id IS NOT NULL, abt_account.cre_team_id IS NOT NULL, abt_group.name,
		       abt_team.id IS NOT NULL AND lower(COALESCE(abt_team.type, '')) <> 'cre-abt'
		FROM sla_live s
		JOIN sla_policy sp ON sp.id = s.sla_policy_id
		JOIN work_item wi ON wi.id = s.work_item_id
		LEFT JOIN account a ON a.id = wi.account_id
		LEFT JOIN team cre_team ON cre_team.id = a.cre_team_id
		LEFT JOIN LATERAL (
			SELECT tm.user_id
			FROM team_member tm
			WHERE tm.team_id = a.cre_team_id AND tm.role = 'lead'
			ORDER BY tm.created_on, tm.user_id
			LIMIT 1
		) lead_tm ON TRUE
		LEFT JOIN "user" teamlead ON teamlead.id = lead_tm.user_id
		LEFT JOIN "group" incident_group ON incident_group.id = wi.assignment_group_id AND wi.type = 'INCIDENT'
		LEFT JOIN team incident_group_team ON incident_group_team.id = wi.assignment_group_id AND wi.type = 'INCIDENT'
		LEFT JOIN "user" ae ON ae.id = wi.assigned_to_id
		LEFT JOIN project p ON p.id = wi.project_id
		LEFT JOIN project_type pt ON pt.id = p.project_type_id
		LEFT JOIN team onboarding_team ON onboarding_team.key = $4
		-- The ABT is the project's account first, as case events resolve it (AccountCRETeam); cre_team above stays on wi.account_id as before.
		LEFT JOIN account abt_account ON abt_account.id = COALESCE(p.account_id, wi.account_id)
		LEFT JOIN "group" abt_group ON abt_group.id = abt_account.cre_team_id
		LEFT JOIN team abt_team ON abt_team.id = abt_account.cre_team_id
		WHERE s.work_item_id = $1::uuid AND sp.target::TEXT = $2` + slaIDFilter + `
		ORDER BY s.start_on DESC NULLS LAST, s.updated_on DESC
		LIMIT 1`

	// Scoped requires an identity on ctx even for a table with no RLS of its
	// own (see NewSLAEngineRepository's own doc comment for the identical
	// requirement) -- Unrestricted is correct here for the same reason
	// SearchActiveSLAStatuses stamps it: this is an internal-caller-only
	// read (SLAStatusService.requireInternalCaller) with no caller-scoped
	// filtering of its own to fall back to instead.
	ctx = WithCallerIdentity(ctx, SearchScope{Unrestricted: true})

	var state domain.SLAClockState
	var pauseDurationSeconds *int64
	var businessPauseSeconds, durationSeconds, viewPercent float64
	var schedule string
	var productDiscussion bool
	var teamEmail, teamLeadName, assigneeName, assigneeEmail, onboardingStatus, onboardingTeamEmail, assignmentGroupName, assignmentGroupTeamKey *string
	var isEvaluation, abtAccountFound, abtHasTeam, abtNotABT bool
	var abtTeamName *string
	err := r.db.QueryRow(ctx, query, args...).Scan(
		&state.ID, &state.IsActive, &state.Stage, &state.HasBreached, &state.StartedOn,
		&state.PausedOn, &pauseDurationSeconds,
		&businessPauseSeconds, &durationSeconds, &viewPercent, &schedule, &productDiscussion,
		&teamEmail, &teamLeadName, &assigneeName, &assigneeEmail,
		&onboardingStatus, &isEvaluation, &onboardingTeamEmail, &assignmentGroupName, &assignmentGroupTeamKey,
		&abtAccountFound, &abtHasTeam, &abtTeamName, &abtNotABT,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SLAClockState{}, nil
	}
	if err != nil {
		return domain.SLAClockState{}, fmt.Errorf("get sla clock state: %w", err)
	}
	if pauseDurationSeconds != nil {
		state.PauseDurationSeconds = *pauseDurationSeconds
	}
	state.Found = true
	state.IsPaused = state.Stage == "PAUSED"
	state.DurationSeconds = int64(durationSeconds)
	state.BusinessElapsedPercent = viewPercent
	state.Schedule = schedule
	state.BusinessPauseDurationSeconds = int64(businessPauseSeconds)
	state.TeamEmail = stringOrEmpty(teamEmail)
	state.TeamLeadName = stringOrEmpty(teamLeadName)
	state.AssigneeName = stringOrEmpty(assigneeName)
	state.AssigneeEmail = stringOrEmpty(assigneeEmail)
	state.ProjectOnboardingStatus = stringOrEmpty(onboardingStatus)
	state.IsEvaluationAccount = isEvaluation
	state.OnboardingTeamEmail = stringOrEmpty(onboardingTeamEmail)
	state.AssignmentGroupName = stringOrEmpty(assignmentGroupName)
	state.AssignmentGroupTeamKey = stringOrEmpty(assignmentGroupTeamKey)
	state.ABTTeam, state.NoABT = clockStateABT(abtAccountFound, abtHasTeam, abtNotABT, stringOrEmpty(abtTeamName))

	if correctedStage, breached, pct, ok := businessDayCorrectedLiveState(schedule, productDiscussion, state.Stage, state.StartedOn, businessPauseSeconds, durationSeconds); ok {
		// Stage AND HasBreached are now corrected together with the
		// percentage -- see businessDayCorrectedLiveState's own doc comment
		// for the confirmed, live-observed example this fixes (a clock
		// reporting BREACHED while its own corrected percentage read 58%).
		// csm-notification-service reads this exact response before sending
		// a breach alert, so an uncorrected Stage/HasBreached here could
		// previously trigger a false alert for a business-day clock that
		// was, in reality, nowhere near its deadline.
		state.Stage = correctedStage
		state.HasBreached = breached
		state.BusinessElapsedPercent = pct
	}
	return state, nil
}
