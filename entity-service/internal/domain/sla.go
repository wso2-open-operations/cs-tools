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

package domain

import "time"

// SearchTaskSlasFilters holds optional filter criteria for POST /task-slas/search.
type SearchTaskSlasFilters struct {
	TaskIDs []string `json:"taskIds,omitempty"`
}

// SearchTaskSlasRequest is the request body for POST /task-slas/search.
type SearchTaskSlasRequest struct {
	Filters    *SearchTaskSlasFilters `json:"filters,omitempty"`
	Pagination Pagination             `json:"pagination"`
}

// TaskSlaDefinition is the SLA definition referenced by a task SLA record.
type TaskSlaDefinition struct {
	ID     *string `json:"id"`
	Name   *string `json:"name"`
	Type   *string `json:"type"`
	Target *string `json:"target"`
	// Schedule is the clock's schedule label exactly as the SLA engine reads
	// it (for example "WSO2 Business days" or "24 x 7"), so a client can tell
	// a business-day clock from a round-the-clock one. Null when the clock
	// has no schedule.
	Schedule *string `json:"schedule"`
}

// TaskSlaTaskRef is a reference to the task associated with a task SLA record.
type TaskSlaTaskRef struct {
	ID   *string `json:"id"`
	Name *string `json:"name"`
	Type *string `json:"type"`
}

// TaskSlaView is a single task SLA record in search results.
type TaskSlaView struct {
	ID                        string             `json:"id"`
	SlaDefinition             *TaskSlaDefinition `json:"slaDefinition"`
	Stage                     *string            `json:"stage"`
	Task                      *TaskSlaTaskRef    `json:"task"`
	BusinessTimeLeft          *string            `json:"businessTimeLeft"`
	BusinessElapsedTime       *string            `json:"businessElapsedTime"`
	BusinessElapsedPercentage *float64           `json:"businessElapsedPercentage"`
	StartTime                 *string            `json:"startTime"`
	EndTime                   *string            `json:"endTime"`
	// ScheduleState is computed at request time for an in-progress clock on
	// the business-days schedule only; null for every other schedule or stage.
	ScheduleState *TaskSlaScheduleState `json:"scheduleState"`
}

// TaskSlaScheduleState tells a client whether a business-day clock is
// counting right now and when that next changes, so no client has to
// hardcode the schedule's timezone or weekend rule.
type TaskSlaScheduleState struct {
	// Timezone is the IANA zone the schedule is defined in.
	Timezone string `json:"timezone"`
	// Counting is true when the current moment is on a business day.
	Counting bool `json:"counting"`
	// NextChangeOn is the next instant Counting flips (RFC 3339, UTC).
	NextChangeOn string `json:"nextChangeOn"`
}

// SearchTaskSlasResponse is the response for POST /task-slas/search.
type SearchTaskSlasResponse struct {
	TaskSlas []TaskSlaView `json:"slas"`
	Total    int           `json:"total"`
	Limit    int           `json:"limit"`
	Offset   int           `json:"offset"`
}

// TaskSlaDefinitionDetail is the extended SLA definition returned by GET /task-slas/{id}.
type TaskSlaDefinitionDetail struct {
	ID                 *string `json:"id"`
	Name               *string `json:"name"`
	Type               *string `json:"type"`
	Target             *string `json:"target"`
	Flow               *string `json:"flow"`
	Workflow           *string `json:"workflow"`
	IsEnableLogging    *bool   `json:"isEnableLogging"`
	DurationType       *string `json:"durationType"`
	Duration           *string `json:"duration"`
	ScheduleSource     *string `json:"scheduleSource"`
	Schedule           *string `json:"schedule"`
	TimezoneSource     *string `json:"timezoneSource"`
	Timezone           *string `json:"timezone"`
	StartCondition     *string `json:"startCondition"`
	IsRetroactiveStart *bool   `json:"isRetroactiveStart"`
	IsRetroactivePause *bool   `json:"isRetroactivePause"`
	WhenToCancel       *string `json:"whenToCancel"`
	CancelCondition    *string `json:"cancelCondition"`
	PauseCondition     *string `json:"pauseCondition"`
	WhenToResume       *string `json:"whenToResume"`
	StopCondition      *string `json:"stopCondition"`
	ResetCondition     *string `json:"resetCondition"`
	ResetAction        *string `json:"resetAction"`
}

// TaskSlaScheduleRef is the schedule reference returned by GET /task-slas/{id}.
type TaskSlaScheduleRef struct {
	ID       *string `json:"id"`
	Name     *string `json:"name"`
	Timezone *string `json:"timezone"`
}

// TaskSlaDetail is the full task SLA record returned by GET /task-slas/{id}.
type TaskSlaDetail struct {
	ID                        string                   `json:"id"`
	Task                      *TaskSlaTaskRef          `json:"task"`
	SlaDefinition             *TaskSlaDefinitionDetail `json:"slaDefinition"`
	Stage                     *string                  `json:"stage"`
	BusinessTimeLeft          *string                  `json:"businessTimeLeft"`
	BusinessElapsedTime       *string                  `json:"businessElapsedTime"`
	BusinessElapsedPercentage *float64                 `json:"businessElapsedPercentage"`
	StartTime                 *string                  `json:"startTime"`
	EndTime                   *string                  `json:"endTime"`
	Active                    *bool                    `json:"active"`
	Schedule                  *TaskSlaScheduleRef      `json:"schedule"`
}

// SLAStatus is one case-like work item's current standing against one SLA
// policy target (response/workaround/resolution), read live from the "sla"
// table ServiceNow's own SLA engine populates via sync — not a value this
// service computes or schedules itself. Replaces the old, hand-registered
// "sla_clocks" table (a stand-in built before real SLA data existed in
// Postgres, using a hardcoded severity->duration guess): see CLAUDE.md's
// "SLA status now reads the real sla table" section for the full history.
//
// ClockType is "response"/"workaround"/"resolution" — sla_policy.target
// lower-cased, kept as a plain string (not a fixed Go enum) so it stays the
// same wire vocabulary integrations/csm-notification-service's own
// clockType handling already expects.
type SLAStatus struct {
	CaseID string `json:"caseId"`
	// ID is this exact "sla" row's own primary key -- added so a caller
	// that remembers it (csm-notification-service's own Redis-held
	// ClockMeta) can later ask GetClockState for THIS SPECIFIC row again,
	// rather than "whichever row is most recently started" for (CaseID,
	// ClockType), which is ambiguous whenever two policies both have a
	// genuinely open clock on the same target at once -- see
	// SLAStatusRepository.GetClockState's own doc comment for the full
	// reasoning this closes.
	ID                     string  `json:"id,omitempty"`
	ClockType              string  `json:"clockType"`
	BusinessElapsedPercent float64 `json:"businessElapsedPercent"`
	// HasBreached mirrors sla.has_breached, ServiceNow's own verdict — not
	// re-derived from BusinessElapsedPercent here, even though the two agree
	// in every row checked so far (>=100% exactly where has_breached is
	// true): this field is what should be trusted if that ever changes.
	HasBreached bool `json:"hasBreached"`
	// IsPaused is sla.stage = 'PAUSED' (is_active stays true while paused —
	// see the "sla" table's own migration comment on the stage enum).
	IsPaused bool `json:"isPaused"`
	// StartedOn is sla.start_on — nullable because ServiceNow leaves it unset
	// on some real rows. No omitempty: absent must serialize as JSON null.
	StartedOn *time.Time `json:"startedOn"`
	// PausedOn is sla.paused_on — when the clock is CURRENTLY paused, the
	// instant that pause began; nil otherwise. Only ever non-nil alongside
	// IsPaused=true.
	PausedOn *time.Time `json:"pausedOn"`
	// PauseDurationSeconds is sla.pause_duration, the clock's total
	// accumulated time spent paused across every completed pause/resume
	// cycle so far (NOT including any currently-open pause — see PausedOn
	// for that) — whole seconds, not an ISO-8601 duration: a plain integer
	// needs no parsing. On a row this service's own SLA engine registered, this is
	// written by SLAEngineRepository.SetPaused, accumulated on every
	// resume; an externally-synced row carries whatever the sync writes. 0
	// for a clock
	// that has never been paused, not absent — this is what lets a caller
	// tell "never paused" (0) apart from "paused right now"
	// (IsPaused=true, PausedOn set) without a third state.
	PauseDurationSeconds int64 `json:"pauseDurationSeconds"`
	// BusinessPauseDurationSeconds is sla.business_pause_duration, the part of
	// PauseDurationSeconds that falls on business days: for a 'WSO2 Business
	// days' clock it is what a consumer adds to the policy duration to find the
	// real due instant (the flat total also counts weekends, which the business
	// arithmetic already skips). 0 for any other schedule, and for a clock never
	// paused.
	BusinessPauseDurationSeconds int64 `json:"businessPauseDurationSeconds"`
	// DurationSeconds is the resolved policy's own duration in whole
	// seconds (sla.duration) — added so csm-notification-service's SLA
	// breach engine can schedule its own tier checkpoints directly from
	// each clock's real, resolved policy at reconciliation time, with no
	// static duration table of its own left to consult (GET
	// /sla-duration-policy was removed — see entity-service's own
	// CLAUDE.md). 0 when the row has no duration recorded.
	DurationSeconds int64 `json:"durationSeconds"`
	// Schedule is the bound policy's own sla_policy.schedule value verbatim
	// (e.g. "WSO2 Business days", "24 x 7", or "" when the policy sets
	// none) — added so csm-notification-service can schedule its own tier/
	// breach wake-ups with the same business-day-aware due-instant
	// calculation this service's own engine uses (internal/businessdays)
	// instead of flat wall-clock Add(duration) math for a non-24x7 clock.
	// Every value other than "WSO2 Business days" is treated as plain 24x7
	// flat time by every reader of this field, same as this service's own
	// businessDayElapsedSnapshot does -- see slaScheduleWSO2BusinessDays's
	// own doc comment in internal/repository/sla_engine_repo.go.
	Schedule string `json:"schedule"`
	// The eight fields below are the same display-only shape SLAClock's
	// retired display fields carried, still populated live off the case's
	// current data (not a point-in-time snapshot, unlike the old design) —
	// see SearchSLAStatusResponse's own doc comment for why csm-notification-service
	// still needs them supplied here rather than looking them up itself.
	CaseNumber string `json:"caseNumber,omitempty"`
	WSO2CaseID string `json:"wso2CaseId,omitempty"`
	CaseTitle  string `json:"caseTitle,omitempty"`
	CaseType   string `json:"caseType,omitempty"`
	// EngagementType mirrors CaseCreatedPayload.EngagementType's own
	// convention (engagement.engagement_type, lowercased, e.g. "migration";
	// "" for every non-engagement case-like type) -- exists so
	// csm-notification-service's startup reconciliation (Engine.Reconcile,
	// GetActiveCSMSLAClocks) can rebuild a clock's Redis-held EngagementType
	// from this same durable source instead of silently dropping it to ""
	// on every restart, the identical reasoning CaseType itself already has
	// here.
	EngagementType string `json:"engagementType,omitempty"`
	Product        string `json:"product,omitempty"`
	// Team is the case's account's CRE team display name (account.cre_team_id
	// joined to "group") -- "" when the case has no account, or the account
	// has no CRE team assigned.
	Team     string `json:"team,omitempty"`
	Priority string `json:"priority,omitempty"`
	State    string `json:"state,omitempty"`
	// ProjectOnboardingStatus/IsEvaluationAccount exist purely for
	// csm-notification-service's own SLA breach-alert Chat-audience
	// routing, the same team/onboarding/evaluation facts case.created's own
	// Chat alert uses (see that payload's own doc comment on the
	// csm-notification-service side). ProjectOnboardingStatus is the
	// case's project.onboarding_status raw enum label (e.g. "IN_PROGRESS"),
	// "" when the case has no project or the column is unset.
	// IsEvaluationAccount is true when the project's project_type is
	// "Evaluation Subscription" (matched by project_type.name, not a
	// hardcoded id -- see evaluationSubscriptionProjectTypeName's own doc
	// comment). Both are best-effort display/routing enrichment, not part
	// of the SLA clock itself.
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
	// AssigneeName/AssigneeEmail/TeamEmail/TeamLeadName exist purely for
	// csm-notification-service's own SLA breach-alert EMAIL reaction (the
	// Chat alert above needs none of these) -- one email to the case's
	// assigned engineer, one to the case's team email group, both
	// addressed by these fields. AssigneeName/AssigneeEmail resolve
	// work_item.assigned_to_id the same way GetCaseByID's own
	// AssignedEngineer join does; "" when the case has no assignee.
	// TeamEmail is NOT the "group" row Team's own display name comes from
	// (account.cre_team_id -> "group") -- it is team.group_email, on the
	// team row with the SAME id (team.id and "group".id coincide for a
	// properly-synced CRE team -- see TeamLeadName's own doc comment
	// below), since "group".group_email and team.group_email are two
	// different, independently-synced values for the same team and
	// team.group_email is the one other proven code (TeamGroupEmails,
	// migration_case_report_repo.go) already relies on. "" when the case
	// has no account, the account has no CRE team, or that team has no
	// group_email set. TeamLeadName does NOT come from that same "group"
	// row at all either -- "group".manager_id is an unrelated field (a real,
	// reported bug: an earlier version of this resolved TeamLeadName from
	// it, which for most teams simply isn't set, and for any team where it
	// is set names the wrong person). The real team lead is
	// team_member.role = 'lead' on the team whose id is
	// account.cre_team_id -- the identical join CaseTeamLeads already uses
	// for the escalation ladder's own team-lead notifications
	// (escalation_repo.go), just picking one (oldest membership first) for
	// this single-string field, since a team can genuinely have more than
	// one lead (team_member.role has no uniqueness constraint for 'lead',
	// unlike the one-per-team 'americas_team_lead' role). All four are
	// best-effort display/routing enrichment, not part of the SLA clock
	// itself.
	AssigneeName  string `json:"assigneeName,omitempty"`
	AssigneeEmail string `json:"assigneeEmail,omitempty"`
	TeamEmail     string `json:"teamEmail,omitempty"`
	TeamLeadName  string `json:"teamLeadName,omitempty"`
}

// SearchSLAStatusResponse is the response for GET /sla-status — every
// currently-active (sla.is_active = true) clock across every case-like work
// item, paginated. An earlier design had integrations/csm-notification-service
// poll this continuously and diff BusinessElapsedPercent against what it
// already alerted on — abandoned (see that repo's own internal/slaengine/
// client.go doc comment: a single page measured 6-34+ seconds against real
// data, reliably tripping the gateway timeout) in favor of a Redis-based
// engine that tracks and alerts on its own, reacting to case.* events
// instead of polling this endpoint at all. That engine does still call this
// endpoint once, at process startup, with ?source=csm — a reconciliation
// pass that rebuilds its own Redis state from this durable record if Redis
// was ever wiped (see this field's own `source` query param doc comment).
// This service still has no scheduling of its own: the "sla" row this reads
// already reflects ServiceNow's own SLA computation for a source=SERVICENOW
// row, pauses included, with no separate due-date arithmetic of its own to
// get out of sync; a source=CSM row is this service's own CSM-native engine
// writing the same shape (see that engine's own CLAUDE.md section).
type SearchSLAStatusResponse struct {
	Statuses []SLAStatus `json:"statuses"`
	Total    int         `json:"total"`
	Limit    int         `json:"limit"`
	Offset   int         `json:"offset"`
}

// SLA elapsed-percentage bucket keys -- GET /sla-status's own elapsedBucket
// query param, and SLAStatusFilters.ElapsedBucket's accepted values. Fixed,
// named ranges rather than an open gte/lte pair (unlike the unrelated,
// generic taskSLABusinessElapsedPercent case-search filter in
// internal/service/sla_filters.go): the CSM Portal's SLA Engine admin table
// offers exactly these eleven buckets, not an arbitrary range. Ten percent
// wide each (0-10, 10-20, ... 90-100), plus a final open-ended "over100" for
// an already-breached clock whose elapsed time keeps climbing past its own
// duration -- replaced the original four coarser buckets (under50/50to75/
// 75to100/over100) at explicit request for finer-grained filtering. Each
// bucket's own lower bound is inclusive, its upper bound exclusive, except
// the final 90to100 bucket (inclusive of exactly 100%) and over100 (strictly
// greater than 100%) -- same boundary convention the original four buckets
// already used, just applied at every ten-point step instead of only three.
const (
	SLAElapsedBucketUnder10 = "under10"
	SLAElapsedBucket10To20  = "10to20"
	SLAElapsedBucket20To30  = "20to30"
	SLAElapsedBucket30To40  = "30to40"
	SLAElapsedBucket40To50  = "40to50"
	SLAElapsedBucket50To60  = "50to60"
	SLAElapsedBucket60To70  = "60to70"
	SLAElapsedBucket70To80  = "70to80"
	SLAElapsedBucket80To90  = "80to90"
	SLAElapsedBucket90To100 = "90to100"
	SLAElapsedBucketOver100 = "over100"
)

// SLA status/stage filter keys -- GET /sla-status's own status query param,
// and SLAStatusFilters.Stage's accepted values. Named after the same three
// states the CSM Portal's SLA Engine table already renders as status chips
// (scanSLAStatus's own IsPaused/HasBreached fields) rather than the raw
// sla_stage_enum label: a clock can be IsPaused AND HasBreached at once (a
// clock paused after its own wall-clock time ran out), which the UI already
// shows as both chips together -- StatusPaused/StatusBreached are therefore
// not mutually exclusive filter matches against the same row, same as the
// chips aren't mutually exclusive display states.
const (
	SLAStatusInProgress = "in_progress"
	SLAStatusPaused     = "paused"
	SLAStatusBreached   = "breached"
)

// SLAStatusFilters narrows GET /sla-status's result set for the CSM Portal's
// SLA Engine admin table. Every field's zero value ("") means "don't filter
// on this" -- a caller passing none of them gets exactly
// SearchActiveSLAStatuses' previous, unfiltered behavior, so this is purely
// additive for every existing caller (csm-notification-service's own
// startup reconciliation included).
type SLAStatusFilters struct {
	// Severity is one of CaseSeverity's own values (catastrophic/critical/
	// high/medium/low) -- a case-like row whose type carries no severity at
	// all (service_request/announcement) never matches a non-empty value.
	Severity CaseSeverity
	// CaseType is one of the five case-like work_item_type_enum labels,
	// uppercase (CASE/ENGAGEMENT/SERVICE_REQUEST/SECURITY_REPORT_ANALYSIS/
	// ANNOUNCEMENT).
	CaseType string
	// Search matches ONLY the case's own id (exact), number, or WSO2 case id
	// (both substring, case-insensitive) -- deliberately never title,
	// product, or any other field: this is a case-identity lookup, not a
	// general-purpose search box.
	Search string
	// ElapsedBucket is one of the SLAElapsedBucket* constants above, or ""
	// for no bucket filter. Applied AFTER the same business-day correction
	// scanSLAStatus already applies to BusinessElapsedPercent -- see
	// SLAStatusRepository.SearchActiveSLAStatuses's own doc comment for why
	// this can't be a plain SQL WHERE/HAVING clause.
	ElapsedBucket string
	// Stage is one of the SLAStatus* constants above, or "" for no status
	// filter. Matched against IsPaused/HasBreached, not the raw sla_stage_enum
	// column, for the same reason ElapsedBucket isn't matched against the
	// raw business_elapsed_percentage column -- see SearchActiveSLAStatuses'
	// own doc comment.
	Stage string
}

// SLAClockState is GET /sla-status/clock-state's response — the full,
// current state of exactly one (work item, clock target) "sla" row,
// regardless of whether it is currently "active" (unlike SLAStatus/
// SearchSLAStatusResponse, which only ever lists active rows at all).
// Added for csm-notification-service's own pre-alert verification: its
// Redis-held completion state for a clock can fall out of sync with this
// service's own durable record (see repository.SLAStatusRepository.
// GetClockState's own doc comment for the full reasoning), and an
// active-only list can't tell "this clock genuinely, cleanly finished" apart
// from "this clock was never registered here at all" or "a newer
// incarnation of this clock now exists" — both of which also come back as
// "not in the active list." This type carries enough to make all three
// distinguishable: Found (a row exists at all), IsActive/Stage/HasBreached
// (its current disposition), and StartedOn (the clock's own start instant,
// compared against csm-notification-service's own Redis-held value to tell
// one incarnation of a clock apart from another after a severity revision).
type SLAClockState struct {
	// Found is false, with every other field at its zero value, when no
	// "sla" row exists at all for the requested (work item, target, source).
	Found bool `json:"found"`
	// ID is this exact "sla" row's own primary key, the same column
	// SLAStatus.ID exposes -- a caller that already knows which specific
	// row it means (via GetClockState's own slaID parameter) gets it back
	// unchanged here; a caller that let this method pick "whichever row
	// is most recently started" gets whichever row that turned out to be,
	// so it can remember it for next time.
	ID          string     `json:"id,omitempty"`
	IsActive    bool       `json:"isActive"`
	Stage       string     `json:"stage"`
	HasBreached bool       `json:"hasBreached"`
	StartedOn   *time.Time `json:"startedOn"`
	// PausedOn/PauseDurationSeconds mirror SLAStatus's own fields of the
	// same name — see that type's doc comments. Added so a caller that
	// needs to rebuild its own notion of elapsed/remaining time from this
	// one row (csm-notification-service's own Redis-down recovery path,
	// Engine.Reconcile) has the accumulated pause total available without
	// a second round trip to GET /sla-status.
	PausedOn             *time.Time `json:"pausedOn"`
	PauseDurationSeconds int64      `json:"pauseDurationSeconds"`
	// IsPaused is Stage == "PAUSED", spelled out as its own bool (mirroring
	// SLAStatus.IsPaused) so a caller doesn't have to string-compare Stage
	// itself — added so csm-notification-service's own ApplyStateEffects can
	// derive a clock's real pause status from here instead of guessing it
	// from a hardcoded list of case states, which disagreed with the real,
	// per-policy pause_condition the condition-driven SLA engine
	// (internal/slacondition) now evaluates: not every policy pauses on the
	// identical set of states.
	IsPaused bool `json:"isPaused"`
	// BusinessElapsedPercent mirrors SLAStatus.BusinessElapsedPercent (same
	// name, same uncapped-past-100 convention, not capped/rounded). For a
	// still-running (IN_PROGRESS/BREACHED) clock backed by a 'WSO2 Business
	// days' policy, this is computed fresh, live, through
	// internal/businessdays — not read off sla_live's own stored/view
	// value, which has no business-day calendar of its own and would
	// otherwise show flat wall-clock time (see
	// repository.SLAStatusRepository.GetClockState's own doc comment).
	// Every other case (24x7, or PAUSED/terminal regardless of schedule)
	// reads sla_live's own live_elapsed_percentage directly, which is
	// already correct for those.
	BusinessElapsedPercent float64 `json:"businessElapsedPercent"`
	// DurationSeconds is the resolved policy's own duration in whole
	// seconds (sla.duration) — added so a caller can schedule its own tier
	// checkpoints directly from this clock's real, resolved policy, per
	// clock, rather than a flat severity-keyed table (see
	// SLADurationPolicyItem's own doc comment for the bulk-fetch
	// equivalent, SLAStatus.DurationSeconds). 0 when the row has no
	// duration recorded.
	DurationSeconds int64 `json:"durationSeconds"`
	// Schedule mirrors SLAStatus.Schedule -- see that field's own doc
	// comment for the full reasoning (business-day-aware wake-up
	// scheduling on the consumer side).
	Schedule string `json:"schedule"`
	// BusinessPauseDurationSeconds is sla.business_pause_duration -- the
	// clock's total business-hours-aware pause time accumulated across
	// every completed pause/resume cycle so far, distinct from
	// PauseDurationSeconds' own flat wall-clock total. A caller correcting
	// a business-day clock's own wake-up schedule after a resume (see
	// csm-notification-service's own Engine.resumeShift) needs THIS value,
	// not PauseDurationSeconds, to recompute the real due instant via
	// businessdays.AddBusinessDuration -- shifting by the flat pause
	// duration instead produced wake times off by as much as the number of
	// weekends/holidays the pause spanned. Always 0 for a 24x7-scheduled
	// clock (nothing ever writes this column for one).
	BusinessPauseDurationSeconds int64 `json:"businessPauseDurationSeconds"`
	// AssigneeName/AssigneeEmail/TeamEmail/TeamLeadName mirror SLAStatus's
	// own fields of the same name and the SAME resolution -- see that
	// type's own doc comment, in particular for why TeamLeadName is NOT
	// the account's CRE "group" row's own manager_id (a real, fixed bug)
	// but team_member.role = 'lead' on the team whose id is
	// account.cre_team_id, the same join CaseTeamLeads already uses.
	// Added so csm-notification-service's SLA breach email reaction can
	// read all four from the exact same read it already makes right
	// before sending a breach alert (GetClockState, for its own
	// stale-alert suppression check) rather than needing a second round
	// trip to GET /sla-status. "" when not resolvable (no assignee, no
	// team, or the team has no group_email/lead set) -- same as
	// SLAStatus's own posture.
	AssigneeName  string `json:"assigneeName,omitempty"`
	AssigneeEmail string `json:"assigneeEmail,omitempty"`
	TeamEmail     string `json:"teamEmail,omitempty"`
	TeamLeadName  string `json:"teamLeadName,omitempty"`
	// ProjectOnboardingStatus/IsEvaluationAccount mirror SLAStatus's own
	// fields of the same name and the same resolution (project.onboarding_status,
	// project_type.name = "Evaluation Subscription") -- added so
	// csm-notification-service's SLA breach Chat-alert routing can read real
	// team/onboarding/evaluation facts from this same call (GetClockState,
	// made right before sending a breach alert) instead of the hardcoded
	// false/"" it used to pass to chataudience.Resolve, now that
	// case.created no longer carries either fact itself.
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
	// OnboardingTeamEmail is the Customer Onboarding team's own group_email
	// (team.key = "customer_onboarding_team"), populated only when
	// ProjectOnboardingStatus is IN_PROGRESS/NOT_STARTED -- "" otherwise,
	// including when that team has no group_email configured. TeamEmail
	// above is always the case's real CRE team, never swapped for this one
	// -- csm-notification-service's breach email is meant to reach BOTH
	// inboxes for an onboarding-stage case (the team actually working the
	// case, and whoever is running the onboarding), not one in place of the
	// other, so it sends to TeamEmail and OnboardingTeamEmail together
	// rather than this service picking one.
	OnboardingTeamEmail string `json:"onboardingTeamEmail,omitempty"`
	// AssignmentGroupName is an incident's assignment group as it is now
	// (empty for every other work item type): csm-notification-service routes
	// an incident's SLA alert by it, so a reassigned incident alerts its new
	// group, whose group_email/manager TeamEmail/TeamLeadName already carry.
	AssignmentGroupName string `json:"assignmentGroupName,omitempty"`
	// AssignmentGroupTeamKey is the key of the team whose id the incident's
	// current assignment group has (empty when none, and for every other
	// type): a specialist handoff escalates an incident to its SME team's
	// group, which shares that team's id (EnsureTeamGroups), so an incident
	// escalated to an SME team names that team here.
	AssignmentGroupTeamKey string `json:"assignmentGroupTeamKey,omitempty"`
	// ABTTeam and NoABT route the clock's ABT case alert SLA cards, as on
	// case events: the CRE team (ABT) name of the account (the project's, else
	// the work item's), "" when unknown or none; NoABT only when that account
	// was found and has no CRE team.
	ABTTeam string `json:"abtTeam,omitempty"`
	NoABT   bool   `json:"noAbt,omitempty"`
}

// SLADurationPolicyItem is one (severity, clockType) duration row, computed
// live from the real, decoded sla_policy table (see
// service.SLADurationPolicyService's own doc comment for exactly how) —
// not a static reference table any more (the one that used to back this,
// sla_duration_policy, migration 0192, was dropped by migration 0261 once
// this endpoint stopped reading it). integrations/csm-notification-service's
// internal/paging rung-escalation email fetches the full set once at
// startup to display each case's own "response SLA remaining time" — the
// one remaining live consumer of this endpoint.
//
// Severity is the same uppercase English word every case.* event's own
// Priority field already carries (e.g. "CATASTROPHIC") — not the raw
// case_severity_enum label ("S0") sla_policy itself stores — so a consumer
// can match this response directly against a case.created payload's
// Priority with no translation of its own.
type SLADurationPolicyItem struct {
	Severity string `json:"severity"`
	// ClockType is "response" / "workaround" / "resolution" — matches
	// sla_policy.target's own lower-cased vocabulary (see SLAStatus.ClockType
	// above), so a consumer already matching on that string needs no second
	// vocabulary for this endpoint.
	ClockType string `json:"clockType"`
	// DurationSeconds is the resolved policy's duration in whole seconds —
	// not a formatted string (contrast TaskSlaDefinitionDetail.Duration
	// above) and not an ISO-8601 duration, since the one real consumer
	// (csm-notification-service) only ever needs to feed this straight into
	// a time.Duration, and a plain integer needs no parsing to get there.
	DurationSeconds int64 `json:"durationSeconds"`
}

// SLADurationPolicyResponse is the response for GET /sla-duration-policy —
// one row per (severity, clockType) pair a real sla_policy condition
// currently resolves for a plain, brand-new case at that severity,
// unpaginated (at most 15 rows: 5 severities × up to 3 clock types each).
type SLADurationPolicyResponse struct {
	Policies []SLADurationPolicyItem `json:"policies"`
}
