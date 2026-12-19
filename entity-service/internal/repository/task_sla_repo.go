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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/businessdays"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"golang.org/x/sync/errgroup"
)

// TaskSlaRepository defines the read operations for sla (migration 0048),
// joined against sla_policy (migration 0047) and work_item for the task
// reference. BusinessTimeLeft/BusinessElapsedTime/TaskSlaDefinitionDetail.Duration
// are rendered from real INTERVAL columns via formatDurationSeconds -- safe to
// invent a display format for, unlike change_request_repo.go's calendar_duration
// (left nil), because the only consumer (apps/csm-portal/webapp's
// caseSlaMapping.ts/CaseSlaTable.tsx, apps/csm-portal/microapp's SlaTab.tsx)
// renders this string as an opaque label with no parsing at all ("{value}
// left"/"{value} elapsed"), so any clear human-readable rendering is safe.
// ScheduleSource/Flow/Workflow/IsEnableLogging/DurationType/ResetCondition on
// the definition detail remain nil: sla_policy has no backing column for any
// of them (confirmed against the live schema, migration 0047's full column
// list), and -- for ResetCondition specifically -- the column that does exist
// is resume_condition, a different concept from the reset_action enum this
// field would need to derive from.
type TaskSlaRepository interface {
	// SearchTaskSlas returns a filtered, paginated slice of task SLA
	// records together with the total count of matching rows before
	// pagination.
	SearchTaskSlas(ctx context.Context, taskIDs []string, limit, offset int) ([]domain.TaskSlaView, int, error)
	// GetTaskSla returns the full detail of a single task SLA record by its
	// UUID, or a NotFoundError if no matching row exists.
	GetTaskSla(ctx context.Context, id string) (domain.TaskSlaDetail, error)
}

type taskSlaRepo struct {
	db *Scoped
}

// NewTaskSlaRepository constructs a TaskSlaRepository backed by the given
// Scoped connection. Migration 0153 disables RLS on sla, so access is
// enforced by internalOnly on every task-SLA route; this repository applies
// no project filtering of its own.
func NewTaskSlaRepository(db *Scoped) TaskSlaRepository {
	return &taskSlaRepo{db: db}
}

// taskSlaViewColumns/taskSlaViewJoins read sla_live (migration 0204), not
// "sla" directly, so business_elapsed_percentage/business_duration/
// remaining_business_duration/stage reflect this moment, not whatever a
// since-removed periodic worker last wrote -- see that view's own doc
// comment. Aliased "sla" so every other column reference here is unchanged.
//
// sla.schedule/business_pause_duration and pol.duration are read here
// purely to feed scanTaskSlaView's own business-day correction
// (businessDayCorrectedLiveState) -- sla_live has no business-day calendar
// of its own, so for a 'WSO2 Business days' clock its live_stage/
// live_elapsed_percentage are flat-wall-clock figures that can disagree with
// each other (see that helper's own doc comment for a confirmed example).
// This endpoint (POST /task-slas/search, the case detail SLA tab) had no
// correction at all before -- the gap GetClockState/SearchActiveSLAStatuses
// already had was fixed first and this one was missed.
//
// pol.duration only, never sla.duration -- a real, reported case showed
// sla.duration permanently frozen at a value that disagreed with its own
// policy's current duration by over an order of magnitude, which this
// correction then confidently reported as 1000%+ breached instead of the
// real, business-day-correct figure still in progress. Migration 0272
// already made exactly this call for sla_live's
// own flat-time columns and for GetClockState/SearchActiveSLAStatuses (see
// that migration's own doc comment: "an sla row no longer carries its own
// frozen target at all for live purposes") -- this endpoint's own
// correction was simply missed when that landed, still coalescing onto the
// clock's own frozen sla.duration first. There is no longer a "the two can
// legitimately differ" case this is trading away: sla.duration was never
// re-read after clock registration in the first place, so trusting it over
// the policy's current value only ever risks reproducing the exact
// incident above, never buys anything a live-correct figure needs.
const taskSlaViewColumns = `
	sla.id, sla.live_stage::TEXT,
	sla.work_item_id, wi.number, wi.type::TEXT,
	pol.id, pol.name, pol.target::TEXT,
	sla.live_elapsed_percentage,
	EXTRACT(EPOCH FROM sla.live_business_duration), EXTRACT(EPOCH FROM sla.live_remaining_business_duration),
	sla.start_on, sla.end_on,
	COALESCE(sla.schedule, ''), COALESCE(EXTRACT(EPOCH FROM sla.business_pause_duration), 0),
	COALESCE(EXTRACT(EPOCH FROM pol.duration), 0), COALESCE(pol.applies_to IS NOT NULL, FALSE)`

const taskSlaViewJoins = `
	FROM sla_live sla
	LEFT JOIN work_item wi ON wi.id = sla.work_item_id
	LEFT JOIN sla_policy pol ON pol.id = sla.sla_policy_id`

// taskSlaNow is the clock scheduleState is computed against; tests replace it.
var taskSlaNow = time.Now

// taskSlaScheduleState returns the live counting state for an in-progress
// clock on the business-days schedule, nil for any other schedule or stage.
func taskSlaScheduleState(schedule, stage string, now time.Time) *domain.TaskSlaScheduleState {
	if schedule != slaScheduleWSO2BusinessDays || stage != "IN_PROGRESS" {
		return nil
	}
	return &domain.TaskSlaScheduleState{
		Timezone:     businessdays.LocationName,
		Counting:     businessdays.IsBusinessDay(now),
		NextChangeAt: businessdays.NextBusinessDayBoundary(now).UTC().Format(time.RFC3339),
	}
}

func scanTaskSlaView(row interface{ Scan(...any) error }) (domain.TaskSlaView, error) {
	var v domain.TaskSlaView
	var (
		stage                        *string
		taskID, taskNumber, taskType *string
		polID, polName, polTarget    *string
		elapsedPct                   *float64
		businessDurationSecs         *float64
		remainingBusinessSecs        *float64
		startOn, endOn               *time.Time
		schedule                     string
		businessPauseSeconds         float64
		policyDurationSeconds        float64
		productDiscussion            bool
	)
	if err := row.Scan(
		&v.ID, &stage,
		&taskID, &taskNumber, &taskType,
		&polID, &polName, &polTarget,
		&elapsedPct,
		&businessDurationSecs, &remainingBusinessSecs,
		&startOn, &endOn,
		&schedule, &businessPauseSeconds, &policyDurationSeconds, &productDiscussion,
	); err != nil {
		return domain.TaskSlaView{}, err
	}
	if stage != nil {
		if correctedStage, _, pct, ok := businessDayCorrectedLiveState(schedule, productDiscussion, *stage, startOn, businessPauseSeconds, policyDurationSeconds); ok {
			stage = &correctedStage
			elapsedPct = &pct
		}
	}
	if stage != nil {
		v.Stage = taskSlaStageDisplay(*stage)
		v.ScheduleState = taskSlaScheduleState(schedule, *stage, taskSlaNow())
	}
	if taskID != nil {
		ref := &domain.TaskSlaTaskRef{ID: taskID, Name: taskNumber}
		if taskType != nil {
			lower := strings.ToLower(*taskType)
			ref.Type = &lower
		}
		v.Task = ref
	}
	if polID != nil {
		def := &domain.TaskSlaDefinition{ID: polID, Name: polName}
		if polTarget != nil {
			lower := strings.ToLower(*polTarget)
			def.Target = &lower
		}
		if schedule != "" {
			sched := schedule
			def.Schedule = &sched
		}
		v.SlaDefinition = def
	}
	v.BusinessElapsedPercentage = elapsedPct
	v.BusinessElapsedTime = formatDurationSecondsPtr(businessDurationSecs)
	v.BusinessTimeLeft = formatDurationSecondsPtr(remainingBusinessSecs)
	if startOn != nil {
		s := startOn.UTC().Format(time.RFC3339)
		v.StartTime = &s
	}
	if endOn != nil {
		s := endOn.UTC().Format(time.RFC3339)
		v.EndTime = &s
	}
	return v, nil
}

// formatDurationSecondsPtr renders an optional duration (seconds, as
// EXTRACT(EPOCH FROM ...) returns) as a compact human-readable string (e.g.
// "2 Days 3 Hours 15 Minutes"), or nil when the source column was NULL.
// Negative values (possible in principle for an already-breached SLA's
// "remaining" column) clamp to zero rather than rendering a negative
// duration -- this codebase has no "overdue by" display convention to
// invent instead.
func formatDurationSecondsPtr(seconds *float64) *string {
	if seconds == nil {
		return nil
	}
	s := formatDurationSeconds(*seconds)
	return &s
}

func formatDurationSeconds(totalSeconds float64) string {
	if totalSeconds < 0 {
		totalSeconds = 0
	}
	total := int64(totalSeconds + 0.5)
	days := total / 86400
	hours := (total % 86400) / 3600
	minutes := (total % 3600) / 60

	unit := func(n int64, label string) string {
		if n == 1 {
			return fmt.Sprintf("1 %s", label)
		}
		return fmt.Sprintf("%d %ss", n, label)
	}

	parts := make([]string, 0, 3)
	if days > 0 {
		parts = append(parts, unit(days, "Day"))
	}
	if hours > 0 {
		parts = append(parts, unit(hours, "Hour"))
	}
	if minutes > 0 || len(parts) == 0 {
		parts = append(parts, unit(minutes, "Minute"))
	}
	return strings.Join(parts, " ")
}

// taskSlaStageDisplay renders sla_stage_enum's SNAKE_UPPER_CASE labels
// (e.g. "IN_PROGRESS") as space-separated title case ("In Progress").
func taskSlaStageDisplay(raw string) *string {
	words := strings.Split(strings.ToLower(raw), "_")
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	s := strings.Join(words, " ")
	return &s
}

// SearchTaskSlas implements TaskSlaRepository.
func (r *taskSlaRepo) SearchTaskSlas(ctx context.Context, taskIDs []string, limit, offset int) ([]domain.TaskSlaView, int, error) {
	// Product-discussion (internal-only) clocks are never served here.
	where := "WHERE 1=1 AND (wi.type IS NULL OR NOT work_item_type_is_internal_only(wi.type))"
	args := []any{}
	if len(taskIDs) > 0 {
		args = append(args, taskIDs)
		where += fmt.Sprintf(" AND sla.work_item_id = ANY($%d::uuid[])", len(args))
	}

	countQuery := "SELECT COUNT(*) " + taskSlaViewJoins + " " + where
	dataQuery := fmt.Sprintf(
		`SELECT %s %s %s ORDER BY sla.created_on DESC, sla.id LIMIT $%d OFFSET $%d`,
		taskSlaViewColumns, taskSlaViewJoins, where, len(args)+1, len(args)+2,
	)
	dataArgs := append(append([]any{}, args...), limit, offset)

	var total int
	var views []domain.TaskSlaView

	eg, egCtx := errgroup.WithContext(ctx)

	eg.Go(func() error {
		if err := r.db.QueryRow(egCtx, countQuery, args...).Scan(&total); err != nil {
			return fmt.Errorf("count task slas: %w", err)
		}
		return nil
	})

	eg.Go(func() error {
		rows, err := r.db.Query(egCtx, dataQuery, dataArgs...)
		if err != nil {
			return fmt.Errorf("query task slas: %w", err)
		}
		defer rows.Close()

		result := make([]domain.TaskSlaView, 0, limit)
		for rows.Next() {
			v, err := scanTaskSlaView(rows)
			if err != nil {
				return fmt.Errorf("scan task sla: %w", err)
			}
			result = append(result, v)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate task slas: %w", err)
		}
		views = result
		return nil
	})

	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}

	return views, total, nil
}

// GetTaskSla implements TaskSlaRepository.
func (r *taskSlaRepo) GetTaskSla(ctx context.Context, id string) (domain.TaskSlaDetail, error) {
	row := r.db.QueryRow(ctx, `
		SELECT sla.id, sla.live_stage::TEXT, sla.is_active,
		       sla.work_item_id, wi.number, wi.type::TEXT,
		       pol.id, pol.name, pol.target::TEXT,
		       pol.retroactive, pol.retroactive_pause,
		       pol.when_to_cancel::TEXT, pol.cancel_condition,
		       pol.when_to_resume::TEXT, pol.pause_condition,
		       pol.start_condition, pol.stop_condition,
		       pol.timezone_source::TEXT, pol.reset_action::TEXT,
		       EXTRACT(EPOCH FROM pol.duration),
		       sla.schedule, sla.timezone,
		       sla.live_elapsed_percentage,
		       EXTRACT(EPOCH FROM sla.live_business_duration), EXTRACT(EPOCH FROM sla.live_remaining_business_duration),
		       sla.start_on, sla.end_on,
		       COALESCE(EXTRACT(EPOCH FROM sla.business_pause_duration), 0),
		       COALESCE(pol.applies_to IS NOT NULL, FALSE)
		FROM sla_live sla
		LEFT JOIN work_item wi ON wi.id = sla.work_item_id
		LEFT JOIN sla_policy pol ON pol.id = sla.sla_policy_id
		WHERE sla.id = $1 AND (wi.type IS NULL OR NOT work_item_type_is_internal_only(wi.type))`, id,
	)

	var (
		v                             domain.TaskSlaDetail
		stage                         *string
		taskID, taskNumber, taskType  *string
		polID, polName, polTarget     *string
		retroactive, retroactivePause *bool
		whenToCancel, cancelCondition *string
		whenToResume, pauseCondition  *string
		startCondition, stopCondition *string
		timezoneSource, resetAction   *string
		policyDurationSecs            *float64
		schedule, timezone            *string
		elapsedPct                    *float64
		businessDurationSecs          *float64
		remainingBusinessSecs         *float64
		startOn, endOn                *time.Time
		businessPauseSeconds          float64
		productDiscussion             bool
	)
	err := row.Scan(
		&v.ID, &stage, &v.Active,
		&taskID, &taskNumber, &taskType,
		&polID, &polName, &polTarget,
		&retroactive, &retroactivePause,
		&whenToCancel, &cancelCondition,
		&whenToResume, &pauseCondition,
		&startCondition, &stopCondition,
		&timezoneSource, &resetAction,
		&policyDurationSecs,
		&schedule, &timezone,
		&elapsedPct,
		&businessDurationSecs, &remainingBusinessSecs,
		&startOn, &endOn,
		&businessPauseSeconds, &productDiscussion,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TaskSlaDetail{}, &apierror.NotFoundError{Msg: "task sla not found"}
	}
	if err != nil {
		return domain.TaskSlaDetail{}, fmt.Errorf("get task sla: %w", err)
	}

	// Business-day correction -- see taskSlaViewColumns' own doc comment for
	// why sla_live's own live_stage/live_elapsed_percentage can disagree for
	// a 'WSO2 Business days' clock, businessDayCorrectedLiveState's own doc
	// comment for the confirmed example, and that same doc comment for why
	// this uses pol.duration only, never sla.duration. policyDurationSecs is
	// the one duration value read here now -- also reused for the
	// definition's own displayed Duration field below, rather than reading
	// it twice under two different names.
	if stage != nil && schedule != nil && policyDurationSecs != nil {
		if correctedStage, _, pct, ok := businessDayCorrectedLiveState(*schedule, productDiscussion, *stage, startOn, businessPauseSeconds, *policyDurationSecs); ok {
			stage = &correctedStage
			elapsedPct = &pct
		}
	}

	if stage != nil {
		v.Stage = taskSlaStageDisplay(*stage)
	}
	if taskID != nil {
		ref := &domain.TaskSlaTaskRef{ID: taskID, Name: taskNumber}
		if taskType != nil {
			lower := strings.ToLower(*taskType)
			ref.Type = &lower
		}
		v.Task = ref
	}
	if polID != nil {
		def := &domain.TaskSlaDefinitionDetail{ID: polID, Name: polName}
		if polTarget != nil {
			lower := strings.ToLower(*polTarget)
			def.Target = &lower
		}
		def.IsRetroactiveStart = retroactive
		def.IsRetroactivePause = retroactivePause
		if whenToCancel != nil {
			lower := strings.ToLower(*whenToCancel)
			def.WhenToCancel = &lower
		}
		def.CancelCondition = cancelCondition
		if whenToResume != nil {
			lower := strings.ToLower(*whenToResume)
			def.WhenToResume = &lower
		}
		def.PauseCondition = pauseCondition
		def.StartCondition = startCondition
		def.StopCondition = stopCondition
		if timezoneSource != nil {
			lower := strings.ToLower(*timezoneSource)
			def.TimezoneSource = &lower
		}
		if resetAction != nil {
			lower := strings.ToLower(*resetAction)
			def.ResetAction = &lower
		}
		if schedule != nil {
			def.Schedule = schedule
		}
		def.Duration = formatDurationSecondsPtr(policyDurationSecs)
		v.SlaDefinition = def
	}
	if schedule != nil {
		v.Schedule = &domain.TaskSlaScheduleRef{Name: schedule, Timezone: timezone}
	}
	v.BusinessElapsedPercentage = elapsedPct
	v.BusinessElapsedTime = formatDurationSecondsPtr(businessDurationSecs)
	v.BusinessTimeLeft = formatDurationSecondsPtr(remainingBusinessSecs)
	if startOn != nil {
		s := startOn.UTC().Format(time.RFC3339)
		v.StartTime = &s
	}
	if endOn != nil {
		s := endOn.UTC().Format(time.RFC3339)
		v.EndTime = &s
	}
	return v, nil
}
