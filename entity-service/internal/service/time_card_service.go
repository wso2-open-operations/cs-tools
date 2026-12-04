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

package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// validateApproverIDsExcludeSubmitter rejects a request that names the
// submitting user as one of the time card's own approvers. This is the
// backend half of the "no self-approval" rule: TimeCardRepository.
// TransitionTimeCardState already refuses to let a submitter approve/reject
// their own card at decide-time, but until now nothing stopped that same
// submitter/approver pairing from being written in the first place, on
// either CreateTimeCard or UpdateTimeCardFields -- the webapp's own time
// card dialog already filters itself out of the approver picker, but that
// is a UI convenience only, not an enforced rule; a direct API call (or a
// stale client) could still persist it. Comparing against submitterID
// here, rather than re-reading the card's own stored user_id, is
// deliberately cheap and correct for both call sites: CreateTimeCard
// writes submitterID as the new card's own user_id, and
// UpdateTimeCardFields's own WHERE clause already requires the row's
// user_id to equal the acting caller before any update applies at all, so
// the two are guaranteed to be the same person by the time either request
// reaches the repository.
func validateApproverIDsExcludeSubmitter(approverIDs []string, submitterID string) error {
	for _, approverID := range approverIDs {
		if strings.EqualFold(approverID, submitterID) {
			return &apierror.ValidationError{Msg: "you cannot be your own time card approver"}
		}
	}
	return nil
}

var validTimeCardState = map[domain.TimeCardState]bool{
	domain.TimeCardStatePending:   true,
	domain.TimeCardStateSubmitted: true,
	domain.TimeCardStateApproved:  true,
	domain.TimeCardStateRejected:  true,
	domain.TimeCardStateProcessed: true,
	domain.TimeCardStateRecalled:  true,
}

type timeCardService struct {
	repo     repository.TimeCardRepository
	userRepo repository.UserRepository
	// snWriteback/snMirror back CreateTimeCard's, UpdateTimeCard's, and
	// DeleteTimeCard's best-effort, asynchronous ServiceNow mirror writes
	// under DATA_SOURCE=postgres-servicenow-dual-write -- both nil in every
	// other mode. Set only via NewTimeCardServiceWithSNWriteback.
	//
	// Update/DeleteTimeCard's mirrors need an id mapping CreateTimeCard
	// didn't used to record: unlike case/change_request/incident (whose
	// CREATE is ServiceNow-first under this data source, so their Postgres
	// id IS the real ServiceNow sys_id round-tripped through sysidToUUID),
	// CreateTimeCard is Postgres-first -- time_card.id is a plain
	// Postgres-generated UUID with no ServiceNow counterpart. Migration
	// 000088 adds time_card.sn_sys_id for exactly this: CreateTimeCard's own
	// mirror success path now persists it (best-effort, asynchronously --
	// see that method below), and Update/DeleteTimeCard's mirrors look it up
	// before dispatching, skipping silently (not erroring) when it is still
	// NULL.
	snWriteback *SNWritebackDispatcher
	snMirror    TimeCardService
	// projectHours, when set, refreshes the card's project hours after a
	// state transition commits. Optional: nil keeps the old behaviour.
	projectHours ProjectHoursRecomputer
}

// ProjectHoursRecomputer recomputes one project's allocated, consumed and
// remaining hours. QueryHourService implements it.
type ProjectHoursRecomputer interface {
	RecomputeProjectHours(ctx context.Context, projectID string) error
	// SiblingProjectIDs lists the other projects that share an opportunity
	// with projectID: the pools are shared, so they change together.
	SiblingProjectIDs(ctx context.Context, projectID string) ([]string, error)
}

// WithTimeCardProjectHours makes svc refresh a project's hours after each
// time card state transition (approve, reject). svc must be what
// NewTimeCardService or NewTimeCardServiceWithSNWriteback returned; any other
// value, or a nil recomputer, returns svc unchanged.
func WithTimeCardProjectHours(svc TimeCardService, r ProjectHoursRecomputer) TimeCardService {
	if s, ok := svc.(*timeCardService); ok && r != nil {
		s.projectHours = r
	}
	return svc
}

// refreshProjectHours is best-effort and runs after the transition has
// committed and the mirror has been dispatched: a failure is logged and the
// approval still succeeds, the hourly recompute heals the project. The card's
// own project is refreshed first, then every sibling project (one linked to
// any of the same opportunities, which shares the pools), deduplicated, each
// best-effort on its own. Only project ids are logged.
func (s *timeCardService) refreshProjectHours(ctx context.Context, view domain.TimeCardView) {
	if s.projectHours == nil || view.Project == nil || view.Project.ID == "" {
		return
	}
	ids := []string{view.Project.ID}
	siblings, err := s.projectHours.SiblingProjectIDs(ctx, view.Project.ID)
	if err != nil {
		slog.ErrorContext(ctx, "time card state change: sibling projects lookup failed",
			"projectId", view.Project.ID, "timeCardId", view.ID, "error", err)
	}
	seen := map[string]bool{view.Project.ID: true}
	for _, id := range siblings {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if err := s.projectHours.RecomputeProjectHours(ctx, id); err != nil {
			slog.ErrorContext(ctx, "time card state change: project hours recompute failed",
				"projectId", id, "timeCardId", view.ID, "error", err)
		}
	}
}

// NewTimeCardService constructs a TimeCardService backed by Postgres.
func NewTimeCardService(repo repository.TimeCardRepository, userRepo repository.UserRepository) TimeCardService {
	return &timeCardService{repo: repo, userRepo: userRepo}
}

// NewTimeCardServiceWithSNWriteback is NewTimeCardService plus the wiring
// DATA_SOURCE=postgres-servicenow-dual-write needs: CreateTimeCard dispatches
// a best-effort, asynchronous ServiceNow mirror write onto mirror after the
// Postgres write commits -- see CreateTimeCard's own doc comment, and
// timeCardService's own doc comment on why Update/DeleteTimeCard are not
// mirrored. A separate constructor rather than extending NewTimeCardService's
// own signature, same reasoning as NewCaseServiceWithSNWriteback's own doc
// comment.
func NewTimeCardServiceWithSNWriteback(repo repository.TimeCardRepository, userRepo repository.UserRepository, dispatcher *SNWritebackDispatcher, mirror TimeCardService) TimeCardService {
	return &timeCardService{repo: repo, userRepo: userRepo, snWriteback: dispatcher, snMirror: mirror}
}

// currentUserID resolves the caller's user id from their x-user-id-token --
// this data source has no other notion of who is calling, the same
// mechanism caseService.CreateCaseComment uses to attribute a case comment.
func (s *timeCardService) currentUserID(ctx context.Context) (string, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return "", &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return "", &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	user, err := s.userRepo.GetUserByEmail(ctx, email)
	if err != nil {
		return "", err
	}
	return user.ID, nil
}

func normalizeTimeCardSort(sort *domain.TimeCardSort) error {
	if sort.Field == "" {
		sort.Field = domain.TimeCardSortFieldUpdatedOn
	}
	if sort.Field != domain.TimeCardSortFieldUpdatedOn && sort.Field != domain.TimeCardSortFieldWorkDate {
		return &apierror.ValidationError{Msg: "sortBy.field contains invalid value: " + string(sort.Field)}
	}
	if sort.Order == "" {
		sort.Order = domain.TimeCardSortOrderDesc
	}
	if sort.Order != domain.TimeCardSortOrderAsc && sort.Order != domain.TimeCardSortOrderDesc {
		return &apierror.ValidationError{Msg: "sortBy.order contains invalid value: " + string(sort.Order)}
	}
	return nil
}

func validateTimeCardDate(field, value string) error {
	if _, err := time.Parse("2006-01-02", value); err != nil {
		return &apierror.ValidationError{Msg: field + " must be in YYYY-MM-DD format"}
	}
	return nil
}

// maxTimeCardTeamIDs is the most teams one time card filter may name: each is
// one more uuid in the query's team list, so the list is bounded for any
// caller, not only the AI dashboard generator (which allows 20). "All ABTs"
// on a dashboard sends every team of the family, well under this.
const maxTimeCardTeamIDs = 100

func validateTimeCardFilters(f *domain.SearchTimeCardsFilters) error {
	if f == nil {
		return nil
	}
	if len(f.TeamIDs) > maxTimeCardTeamIDs {
		return &apierror.ValidationError{Msg: fmt.Sprintf("teamIds must not contain more than %d values", maxTimeCardTeamIDs)}
	}
	for _, st := range f.States {
		if !validTimeCardState[st] {
			return &apierror.ValidationError{Msg: "states contains invalid value: " + string(st)}
		}
	}

	ids := append([]string{}, f.ProjectIDs...)
	ids = append(ids, f.UserIDs...)
	ids = append(ids, f.TeamIDs...)
	if f.CaseID != nil {
		ids = append(ids, *f.CaseID)
	}
	if f.UserID != nil {
		ids = append(ids, *f.UserID)
	}
	if f.ApproverID != nil {
		ids = append(ids, *f.ApproverID)
	}
	if f.ApprovedByID != nil {
		ids = append(ids, *f.ApprovedByID)
	}
	if len(ids) > 0 {
		if err := validateUUIDs("filters", ids); err != nil {
			return err
		}
	}

	if f.StartDate != nil {
		if err := validateTimeCardDate("startDate", *f.StartDate); err != nil {
			return err
		}
	}
	if f.EndDate != nil {
		if err := validateTimeCardDate("endDate", *f.EndDate); err != nil {
			return err
		}
	}
	return nil
}

func validateTimeCardMinutes(values ...int) error {
	total := 0
	for _, v := range values {
		if v < 0 {
			return &apierror.ValidationError{Msg: "time values must not be negative"}
		}
		// Reject each value on its own before summing: two huge values
		// would overflow the sum to a negative and slip past the total check.
		if v > domain.MaxTimeCardMinutes {
			return &apierror.ValidationError{Msg: domain.MaxTimeCardMinutesMessage}
		}
		total += v
	}
	// Per-card limit, not a daily total. On an update only the fields the
	// caller supplied are passed here, so this can only under-count: a
	// partial edit that is over the limit by itself is rejected here, and
	// the repository re-checks the card's merged total against its stored
	// values.
	if total > domain.MaxTimeCardMinutes {
		return &apierror.ValidationError{Msg: domain.MaxTimeCardMinutesMessage}
	}
	return nil
}

// defaultTimeCardMaxGroups is AggregateTimeCards' bucket cap when the request
// sets none, the same default as the change request aggregate. A "team"
// grouping has none by default: the caller has named the teams (at most
// maxTimeCardTeamIDs), and each gets its bucket, a team with no cards at 0.
const defaultTimeCardMaxGroups = 10

// validTimeCardGroupBy and validTimeCardMeasure are AggregateTimeCardsRequest's
// accepted GroupBy and (non-empty) Measure values.
var (
	validTimeCardGroupBy = map[string]bool{
		domain.TimeCardGroupByState:   true,
		domain.TimeCardGroupByUser:    true,
		domain.TimeCardGroupByProject: true,
		domain.TimeCardGroupByDay:     true,
		domain.TimeCardGroupByTeam:    true,
	}
	validTimeCardMeasure = map[string]bool{
		domain.TimeCardMeasureCount:   true,
		domain.TimeCardMeasureMinutes: true,
	}
)

// validateTimeCardAggregate checks everything AggregateTimeCards accepts
// beyond the search's own filters: groupBy, measure, maxGroups, and for "day"
// a window of both dates, in order, at most MaxTimeCardAggregateDays long.
// Filters must already have passed validateTimeCardFilters (the dates parse).
func validateTimeCardAggregate(req domain.AggregateTimeCardsRequest) error {
	if req.GroupBy == "" {
		return &apierror.ValidationError{Msg: "groupBy is required"}
	}
	if !validTimeCardGroupBy[req.GroupBy] {
		return &apierror.ValidationError{Msg: "groupBy contains invalid value: " + req.GroupBy}
	}
	if req.Measure != "" && !validTimeCardMeasure[req.Measure] {
		return &apierror.ValidationError{Msg: "measure contains invalid value: " + req.Measure}
	}
	if req.MaxGroups < 0 {
		return &apierror.ValidationError{Msg: "maxGroups must not be negative"}
	}
	if req.GroupBy == domain.TimeCardGroupByTeam && (req.Filters == nil || len(req.Filters.TeamIDs) == 0) {
		return &apierror.ValidationError{Msg: "groupBy team requires filters.teamIds"}
	}
	if req.GroupBy != domain.TimeCardGroupByDay {
		return nil
	}
	if req.Filters == nil || req.Filters.StartDate == nil || req.Filters.EndDate == nil {
		return &apierror.ValidationError{Msg: "groupBy day requires filters.startDate and filters.endDate"}
	}
	start, _ := time.Parse("2006-01-02", *req.Filters.StartDate)
	end, _ := time.Parse("2006-01-02", *req.Filters.EndDate)
	if end.Before(start) {
		return &apierror.ValidationError{Msg: "endDate must not be before startDate"}
	}
	if days := int(end.Sub(start).Hours()/24) + 1; days > domain.MaxTimeCardAggregateDays {
		return &apierror.ValidationError{Msg: fmt.Sprintf("groupBy day covers at most %d days", domain.MaxTimeCardAggregateDays)}
	}
	return nil
}

// AggregateTimeCards implements TimeCardService.
func (s *timeCardService) AggregateTimeCards(ctx context.Context, req domain.AggregateTimeCardsRequest) (domain.AggregateResponse, error) {
	if err := validateTimeCardFilters(req.Filters); err != nil {
		return domain.AggregateResponse{}, err
	}
	if err := validateTimeCardAggregate(req); err != nil {
		return domain.AggregateResponse{}, err
	}
	// The same minimum bar as SearchTimeCards: an authenticated caller,
	// results not scoped beyond what Postgres RLS already applies.
	if _, err := resolveCallerEmail(ctx); err != nil {
		return domain.AggregateResponse{}, err
	}
	maxGroups := req.MaxGroups
	if maxGroups == 0 && req.GroupBy == domain.TimeCardGroupByTeam {
		maxGroups = len(req.Filters.TeamIDs)
	} else if maxGroups == 0 {
		maxGroups = defaultTimeCardMaxGroups
	}
	return s.repo.AggregateTimeCards(ctx, req, maxGroups)
}

// SearchTimeCards implements TimeCardService.
func (s *timeCardService) SearchTimeCards(ctx context.Context, req domain.SearchTimeCardsRequest) (domain.SearchTimeCardsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchTimeCardsResponse{}, err
	}
	if err := normalizeTimeCardSort(&req.SortBy); err != nil {
		return domain.SearchTimeCardsResponse{}, err
	}
	if err := validateTimeCardFilters(req.Filters); err != nil {
		return domain.SearchTimeCardsResponse{}, err
	}

	// Requires a valid, authenticated caller (same minimum bar as every
	// write on this service) but does not yet scope results to what that
	// caller specifically owns/approves/manages -- entity-service has no
	// authorization model to build that against today. callerEmail is
	// threaded to the repository layer for that future decision, the same
	// deliberate, deferred-not-missing posture as
	// AccountContactRepository/ProjectContactRepository's own callerEmail
	// parameter.
	callerEmail, err := resolveCallerEmail(ctx)
	if err != nil {
		return domain.SearchTimeCardsResponse{}, err
	}

	views, total, err := s.repo.SearchTimeCards(ctx, req, callerEmail)
	if err != nil {
		return domain.SearchTimeCardsResponse{}, err
	}

	return domain.SearchTimeCardsResponse{
		TimeCards: views,
		Total:     total,
		Limit:     req.Pagination.Limit,
		Offset:    req.Pagination.Offset,
	}, nil
}

// SearchCaseTimeCards implements TimeCardService.
func (s *timeCardService) SearchCaseTimeCards(ctx context.Context, req domain.SearchTimeCardsRequest) (domain.SearchCaseTimeCardsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchCaseTimeCardsResponse{}, err
	}
	if err := validateTimeCardFilters(req.Filters); err != nil {
		return domain.SearchCaseTimeCardsResponse{}, err
	}

	// See SearchTimeCards' identical comment: requires authentication, does
	// not yet scope results to it.
	callerEmail, err := resolveCallerEmail(ctx)
	if err != nil {
		return domain.SearchCaseTimeCardsResponse{}, err
	}

	summaries, total, err := s.repo.SearchCaseTimeCards(ctx, req, callerEmail)
	if err != nil {
		return domain.SearchCaseTimeCardsResponse{}, err
	}

	return domain.SearchCaseTimeCardsResponse{
		Cases:  summaries,
		Total:  total,
		Limit:  req.Pagination.Limit,
		Offset: req.Pagination.Offset,
	}, nil
}

// CreateTimeCard implements TimeCardService.
func (s *timeCardService) CreateTimeCard(ctx context.Context, req domain.CreateTimeCardRequest) (domain.TimeCardMutationResponse, error) {
	ids := []string{req.CaseID}
	if req.ProjectID != "" {
		ids = append(ids, req.ProjectID)
	}
	ids = append(ids, req.ApproverIDs...)
	if err := validateUUIDs("id", ids); err != nil {
		return domain.TimeCardMutationResponse{}, err
	}
	if err := validateTimeCardDate("date", req.Date); err != nil {
		return domain.TimeCardMutationResponse{}, err
	}
	if err := validateTimeCardMinutes(req.TimeAnalyzing, req.TimeSettingUp, req.TimeReproducingDebugging, req.TimeProvidingSolution, req.TimePatching); err != nil {
		return domain.TimeCardMutationResponse{}, err
	}

	userID, err := s.currentUserID(ctx)
	if err != nil {
		return domain.TimeCardMutationResponse{}, err
	}
	if err := validateApproverIDsExcludeSubmitter(req.ApproverIDs, userID); err != nil {
		return domain.TimeCardMutationResponse{}, err
	}

	view, err := s.repo.CreateTimeCard(ctx, req, userID)
	if err != nil {
		return domain.TimeCardMutationResponse{}, err
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only (snWriteback/snMirror are both nil otherwise -- see
	// timeCardService's own doc comment). Postgres has already committed by
	// this point. On success, the ServiceNow-side id this mirror creates is
	// persisted back onto the Postgres row (migration 0135's
	// time_card.sn_sys_id) -- itself a second best-effort, asynchronous
	// write: if it fails, the row simply has no id yet, the same "not yet
	// mirrorable" state Update/DeleteTimeCard's mirrors already tolerate.
	if s.snWriteback != nil {
		mirrorReq := req
		pgID := view.ID
		s.snWriteback.Dispatch(ctx, "time_card", pgID, "create",
			map[string]any{"caseId": req.CaseID, "projectId": req.ProjectID, "date": req.Date},
			func(writeCtx context.Context) error {
				snResp, err := s.snMirror.CreateTimeCard(writeCtx, mirrorReq)
				if err != nil {
					return err
				}
				if snResp.TimeCard == nil {
					slog.WarnContext(writeCtx, "sn writeback: time card create mirror succeeded but returned no time card to read its sys_id from",
						"timeCardId", pgID)
					return nil
				}
				snSysID := uuidToSysid(snResp.TimeCard.ID)
				if setErr := s.repo.SetTimeCardSNSysID(writeCtx, pgID, snSysID); setErr != nil {
					slog.WarnContext(writeCtx, "sn writeback: time card created in ServiceNow but persisting its sys_id back onto Postgres failed -- update/delete mirrors for this row will keep skipping until this is fixed",
						"timeCardId", pgID, "error", setErr)
				}
				return nil
			},
		)
	}

	return domain.TimeCardMutationResponse{Message: "Time card created successfully", TimeCard: &view}, nil
}

// isBillableOnlyUpdate reports whether req carries isBillable and nothing
// else (no state, leadComment, date, approvers, complexity, work log comment
// or minutes) -- the only shape that can override an approved time card.
func isBillableOnlyUpdate(req domain.UpdateTimeCardRequest) bool {
	return req.IsBillable != nil && req.State == nil && req.LeadComment == nil && req.Date == nil &&
		req.ApproverIDs == nil && req.IssueComplexity == nil && req.WorkLogComment == nil &&
		req.TimeAnalyzing == nil && req.TimeSettingUp == nil && req.TimeReproducingDebugging == nil &&
		req.TimeProvidingSolution == nil && req.TimePatching == nil
}

// UpdateTimeCard implements TimeCardService.
//
// A request carrying only isBillable on an already approved card overrides
// that flag (Postgres only: no external mirror write; the card's project
// hours are refreshed and an audit log line records who changed it, from what
// to what). Any other edit of an approved card is refused as before. This
// service does not check the caller's role for the override: the caller must
// already have restricted it to admins. The override is not sticky: a later
// case update that re-marks the case's time cards (a severity change across
// the LOW boundary, a "patch" tag added while LOW, or a case type transfer
// across that boundary) replaces it, approved cards included.
func (s *timeCardService) UpdateTimeCard(ctx context.Context, req domain.UpdateTimeCardRequest) (domain.TimeCardMutationResponse, error) {
	ids := append([]string{req.ID}, req.ApproverIDs...)
	if err := validateUUIDs("id", ids); err != nil {
		return domain.TimeCardMutationResponse{}, err
	}

	actorID, err := s.currentUserID(ctx)
	if err != nil {
		return domain.TimeCardMutationResponse{}, err
	}

	if req.State != nil {
		if *req.State != domain.TimeCardStateApproved && *req.State != domain.TimeCardStateRejected {
			return domain.TimeCardMutationResponse{}, &apierror.ValidationError{Msg: "state must be \"approved\" or \"rejected\""}
		}
		if *req.State == domain.TimeCardStateRejected && (req.LeadComment == nil || *req.LeadComment == "") {
			return domain.TimeCardMutationResponse{}, &apierror.ValidationError{Msg: "leadComment is required when rejecting"}
		}
		view, err := s.repo.TransitionTimeCardState(ctx, req.ID, *req.State, req.LeadComment, actorID)
		if err != nil {
			return domain.TimeCardMutationResponse{}, err
		}
		s.dispatchTimeCardUpdateMirror(ctx, req)
		s.refreshProjectHours(ctx, view)
		return domain.TimeCardMutationResponse{Message: "Time card updated successfully", TimeCard: &view}, nil
	}

	// An isBillable-only request may be an admin's override of an already
	// approved card. Try that first; applied=false (card missing or not
	// approved) falls through to the regular submitted-card edit below.
	if isBillableOnlyUpdate(req) {
		view, previous, applied, err := s.repo.OverrideApprovedTimeCardBillable(ctx, req.ID, *req.IsBillable, actorID)
		if err != nil {
			return domain.TimeCardMutationResponse{}, err
		}
		if applied {
			// Deliberately no dispatchTimeCardUpdateMirror: the external
			// mirror rejects edits on non-submitted cards, so this override
			// is Postgres-only.
			slog.InfoContext(ctx, "approved time card billable overridden",
				"audit", true, "action", "time-card-billable-override", "callerId", actorID,
				"correlationId", middleware.CorrelationIDFromContext(ctx), "timeCardId", req.ID,
				"from", previous, "to", *req.IsBillable)
			s.refreshProjectHours(ctx, view)
			return domain.TimeCardMutationResponse{Message: "Time card updated successfully", TimeCard: &view}, nil
		}
	}

	if req.Date != nil {
		if err := validateTimeCardDate("date", *req.Date); err != nil {
			return domain.TimeCardMutationResponse{}, err
		}
	}
	minutes := []int{}
	for _, v := range []*int{req.TimeAnalyzing, req.TimeSettingUp, req.TimeReproducingDebugging, req.TimeProvidingSolution, req.TimePatching} {
		if v != nil {
			minutes = append(minutes, *v)
		}
	}
	if err := validateTimeCardMinutes(minutes...); err != nil {
		return domain.TimeCardMutationResponse{}, err
	}
	if err := validateApproverIDsExcludeSubmitter(req.ApproverIDs, actorID); err != nil {
		return domain.TimeCardMutationResponse{}, err
	}

	view, err := s.repo.UpdateTimeCardFields(ctx, req, actorID)
	if err != nil {
		return domain.TimeCardMutationResponse{}, err
	}
	s.dispatchTimeCardUpdateMirror(ctx, req)
	return domain.TimeCardMutationResponse{Message: "Time card updated successfully", TimeCard: &view}, nil
}

// dispatchTimeCardUpdateMirror dispatches UpdateTimeCard's best-effort
// ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write only
// (a no-op when snWriteback is nil). Called from both of UpdateTimeCard's
// return paths (state transition and field edit) with the same, unmodified
// req -- snMirror.UpdateTimeCard already rejects combining a state
// transition with field edits (see its own doc comment), the same mutual
// exclusion the Postgres path above already enforces, so req needs no
// branch-specific handling here. The SN sys_id lookup happens inside the
// dispatched closure, after any earlier-queued job for this same time card
// (e.g. the CREATE mirror that persists it) has already applied -- the
// dispatcher serializes jobs per entity key precisely so this ordering
// holds.
func (s *timeCardService) dispatchTimeCardUpdateMirror(ctx context.Context, req domain.UpdateTimeCardRequest) {
	if s.snWriteback == nil {
		return
	}
	mirrorReq := req
	s.snWriteback.Dispatch(ctx, "time_card", req.ID, "update",
		map[string]any{"id": req.ID, "state": req.State},
		func(writeCtx context.Context) error {
			snSysID, lookupErr := s.repo.GetTimeCardSNSysID(writeCtx, req.ID)
			if lookupErr != nil {
				return lookupErr
			}
			if snSysID == nil || *snSysID == "" {
				slog.InfoContext(writeCtx, "sn writeback: time card update mirror skipped, no ServiceNow mapping stored yet", "timeCardId", req.ID)
				return nil
			}
			mirrorReq.ID = sysidToUUID(*snSysID)
			_, err := s.snMirror.UpdateTimeCard(writeCtx, mirrorReq)
			return err
		},
	)
}

// DeleteTimeCard implements TimeCardService.
func (s *timeCardService) DeleteTimeCard(ctx context.Context, req domain.DeleteTimeCardRequest) (domain.DeleteTimeCardResponse, error) {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return domain.DeleteTimeCardResponse{}, err
	}

	userID, err := s.currentUserID(ctx)
	if err != nil {
		return domain.DeleteTimeCardResponse{}, err
	}

	// The SN sys_id must be read BEFORE the Postgres delete below: DeleteTimeCard
	// removes the row entirely, taking time_card.sn_sys_id with it, so this is
	// the last point at which it can be looked up. Postgres deletion is
	// authoritative and must proceed regardless of whether the row happens to
	// have a ServiceNow mapping yet: a genuinely successful lookup that finds
	// no mapping is skipped silently below, but a real lookup error is
	// recorded as a failed writeback (sn_writeback_failures) instead of being
	// discarded.
	var snSysID *string
	var snLookupErr error
	if s.snWriteback != nil {
		snSysID, snLookupErr = s.repo.GetTimeCardSNSysID(ctx, req.ID)
	}

	if err := s.repo.DeleteTimeCard(ctx, req.ID, userID); err != nil {
		return domain.DeleteTimeCardResponse{}, err
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only. Postgres has already committed (the row is gone) by this point;
	// skip silently (not an error) if no ServiceNow mapping was ever stored.
	if s.snWriteback != nil && snLookupErr != nil {
		lookupErr := snLookupErr
		s.snWriteback.Dispatch(ctx, "time_card", req.ID, "delete",
			map[string]any{"id": req.ID},
			func(context.Context) error {
				return lookupErr
			},
		)
	} else if s.snWriteback != nil && snSysID != nil && *snSysID != "" {
		mirrorReq := domain.DeleteTimeCardRequest{ID: sysidToUUID(*snSysID)}
		s.snWriteback.Dispatch(ctx, "time_card", req.ID, "delete",
			map[string]any{"id": req.ID},
			func(writeCtx context.Context) error {
				_, err := s.snMirror.DeleteTimeCard(writeCtx, mirrorReq)
				return err
			},
		)
	}

	return domain.DeleteTimeCardResponse{Message: "Time card deleted successfully"}, nil
}
