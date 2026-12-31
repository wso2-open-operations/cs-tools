# SLA clock engine

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Real, condition-driven SLA clock engine

`internal/service/sla_engine_service.go`/`sla_policy_resolver.go` were
rewritten to evaluate the real, decoded `sla_policy` conditions directly
(migrations `0250`-`0258`) instead of the deterministic, severity-keyed
`source='CSM'` policies described in "CSM-native SLA clock engine" below
(migration `0203`, now deleted — migration `0259` removed all 16 of those
rows). That whole subsection is **historical**: kept because the low-level
repository mechanics it documents (`CompleteClock`'s real elapsed-time math,
`SetPaused`'s accumulated pause duration, the `is_active`/`BREACHED`-is-not-
terminal fixes) are still true of the new
engine, which builds directly on that same `sla_engine_repo.go` — only the
*resolution* mechanism (how a policy is chosen) and `ApplyCaseStateEffects`
(how state changes are applied) actually changed. Read this section first;
treat every mention of "severity-keyed", "deterministically named `(CSM)`
row" or a hardcoded pause/resume/complete switch in the section below as
superseded.

**Why**: the name-keyed lookup this replaces was confirmed to silently
resolve nothing for most of the real table's 42 policies written by the
external sync job, which are gated on far more than severity (case type,
product, project type, account presence, creation date, whether a CS
engineer has already replied) and in several cases (`ServiceRequest SLA`,
the Query/SecReport Analysis family) on no severity at all.

- **`internal/slacondition`** parses one condition column
  (`start_condition`/`stop_condition`/`pause_condition`/`resume_condition`/
  `cancel_condition`) into an AST — `^NQ` splits OR'd `AndGroup`s, `^` ANDs
  terms within a group, `^OR` ORs a run of clauses into one term — and
  evaluates it against a `slacondition.Facts` implementation
  (`service.caseConditionFacts`, wrapping `repository.CaseFacts`). Unknown
  fields (the incident/escalation-only `business_service`/`category`/
  `active_escalation.*`/`escalation_severity`/`source_table`) and the
  space-containing `NOT IN` operator are parsed defensively — never panic,
  an unknown clause just always evaluates false.
- **The one incident policy, "Cloud Incident - High Priority", is stored
  decoded too (migration `0293`)**: `priorityINCRITICAL,HIGH^category=SERVICE_INTERRUPTION`
  starts its 4 h, 24 x 7 resolution clock for an incident of **any** service;
  On Hold, Resolved and Closed stop it as met; Canceled, a category change
  or a priority drop below High cancel it. The raw row's two
  `business_service` clauses (a gate on two named services) were dropped on
  purpose, so `isIncidentPolicy` now also recognises a row by a
  `category=`/`category!=` clause, not only by `business_service`.
  `translateIncidentSLACondition` still runs over the row at read time and
  leaves decoded text unchanged, so an environment that has not applied
  `0293` yet keeps evaluating the raw, service-gated row as before.
- **`repository.SLAEngineRepository.GetCaseFacts`** reads a case's current
  `state`/`priority`/`case_type`/`project_type`/`product`/
  `cs_engineer_response_comment`/workaround-provided/fix-ETA-shared/
  has-account/created-on fresh from Postgres (`work_item`/`"case"`/
  `project`/`project_type`/`deployed_product`/`product`, reusing
  `case_repo.go`'s own `caseLikeRowTypeColumn`/`caseLikeStateColumn`/
  `caseLikeJoins`). `cs_engineer_response_comment` has no dedicated column
  anywhere in this schema — it's a live `EXISTS` over `comment` joined to
  `"user"` (by email) and from there to `user_role`/`role`, true when a
  public (`type = 'COMMENT'`, never `WORK_NOTE`) comment was authored by a
  user holding the `CS_ENGINEER_ROLE` role (`slaEngineRepo.csEngineerRole`)
  — the same role `caseService.isSupportEngineerAuthor` checks before ever
  completing the RESPONSE clock, so the two agree: a case never reads as
  "already responded" from a commenter who could never actually complete
  that clock. `CS_ENGINEER_ROLE` unset makes this always false. Previous
  revisions derived this from the RESPONSE clock reaching `ACHIEVED`, then
  from any `user_type = 'INTERNAL'` commenter — both were confirmed wrong
  (a cancelled-but-never-achieved clock undercounted; any internal
  commenter overcounted against the narrower completion check) and are no
  longer how this works. `RegisterCaseClocks`/`ReviseCaseClocks` override
  `CaseFacts.Severity` from their own `severity *domain.CaseSeverity`
  parameter (a caller's in-flight value may be more current than a fresh
  read); `ApplyCaseStateEffects`
  overrides `CaseFacts.State` from its own `state` parameter the same way.
  **`case_type` can only ever be
  `case`/`engagement`/`service_request`/`security_report_analysis`/
  `announcement`** — `hosting`/`hosting_query`/
  `hosting_task` are real values in the sync job's own decoded vocabulary
  but `work_item_type_enum` has no matching label at all, so no Postgres
  `work_item` row can ever carry one; a policy conditioned on one of those
  three simply never matches. By explicit product decision these three are
  discarded outright, not a gap to close — Hosting-specific policies are no
  longer maintained upstream. Incident vs. Query is a related but distinct
  gap that IS closed, not structural: both decode to the identical
  `work_item.type`, but the translator (`sn_sla_condition_translate.go`)
  recovers the distinction from severity instead (Incident = S0-S3, Query =
  S4, confirmed against the real policy data) — see that file's own doc
  comment on `translateIncidentQueryCaseType`.
- **`slaPolicyResolver.resolve(ctx, target, facts)`** (target =
  `RESPONSE`/`WORKAROUND`/`RESOLUTION`) replaces the old severity-keyed
  `resolve`: it lists every active candidate for that target written by the
  external sync job (`ListCandidatePolicies`), classifies each as a genuine
  case policy via `isCasePolicy` (an explicit `case_type` token, or any
  other field that exists ONLY in this engine's own `CaseFacts` vocabulary —
  `account`, `product`, `project_type`, `cs_engineer_response_comment`,
  `u_workaround_provided`, `fix_eta_shared`, `opened_at`, `sys_created_on`
  — as long as none of the incident/escalation-only skip markers are
  present). **Deliberately excludes `priority`/`state`** — an earlier
  version included them, but a code review caught that both are generic
  field names real non-case rows also use with no skip marker present (an
  onboarding-task `stage=1^state=4` row, a bare-priority `"IR"` incident
  row — both in migration `0250`'s own data): either used to be
  misclassified as a case policy purely for containing the literal
  substring `"priority"`/`"state"`, risking a spurious match via
  `slacondition`'s not-equal-on-absent-field semantics. `isCasePolicy` is a
  strict inclusion check now — a policy must name a field this engine
  knows is case-exclusive, never "priority"/"state" alone — evaluates each
  survivor's `start_condition` against `facts`, and returns **every**
  match, not just one: `RegisterClock`/`ReviseClocks` register one clock
  per matching policy (see `ActiveClockPolicies`' own doc comment), since
  the real data has cases where two distinct policies legitimately both
  apply to the same target at once (a Hosting case's open-source-track and
  managed-services-track resolution clocks both ran historically). An
  earlier revision picked only the lowest-id match and silently dropped the
  rest — found, during review, to also silently double-register two
  functionally-identical RESPONSE policies for a security-report case
  (`"SecReport Analysis response (1 hour)"` and `"P1 - Response (Open
  Source)"`'s own SRA branch, confirmed against real staging data: same
  target, same duration, same trigger) once every-match registration
  shipped — **resolved**: the dedicated SRA policy was kept and the SRA
  branch stripped out of `"P1 - Response (Open Source)"` entirely (data
  migration, not code — applied directly to staging, same convention as
  every other `sla_policy` row fix; see "Database migrations" below). Zero
  matches is logged and treated as "no clock registered", exactly like the
  old design's absent map entry.
- **Clock registration at CREATE time is scoped to `slaClockEligibleCreateTypes`
  (`sla_engine_service.go`)**, not every case-like `req.Type` — checked at the
  creation call site (`case_service.go`'s `CreateCase`) before calling
  `RegisterCaseClocks`. This used to be
  hardcoded to `"case"` alone, on the (now outdated) assumption that no other
  type had sla_policy coverage this resolver could cleanly match.
  `security_report_analysis` and `service_request` have since been confirmed
  clean (one RESPONSE, one RESOLUTION policy each — see the duplicate-policy
  fix just above and "Database migrations" below) and were added to the set.
  A real, confirmed-live gap this closed: every `service_request` case ever
  created — Customer Portal included — had registered **zero** SLA clocks
  from creation onward, despite `"ServiceRequest SLA"` being an active,
  correctly-matching RESPONSE policy the whole time; the gate, not the
  policy, was the problem. `engagement`/`announcement` remain excluded — no
  clean, confirmed sla_policy coverage exists for either yet, and
  registering clocks against the wrong or duplicate policy is worse than
  registering none. `ReviseCaseClocks`/`ApplyCaseStateEffects` (severity and
  state changes, below) are **not** gated this way — they already run for
  every case-like type, so a case of an eligible type that somehow missed
  clock registration at creation still picks it up on its first severity or
  state change.
- **`RegisterCaseClocks`/`ReviseCaseClocks`** iterate all three targets
  (`slaTargetOrder`) and resolve each independently — a clock target is
  registered only when some real policy's `start_condition` actually
  matches the case right now, not because a fixed severity→clock-types map
  said it should. This is a genuine behavior change for a LOW/S4 "case"
  (not one of the four specific WSO2-product-gated "[Cloud] P4" rows): the
  real table has no plain RESPONSE policy for `case_type=case^priority=S4`
  today, so such a case can register **no** clocks at all, where the old
  design always registered at least a RESPONSE clock from its own
  CSM-seeded fallback. This reflects the real, current policy table, not a
  regression to patch over here.
- **`ApplyCaseStateEffects`** no longer hardcodes a per-state
  pause/resume/complete switch. For each of the case's three targets with a
  currently open clock, it reads that clock's own bound policy
  (`ActiveClockPolicy` — the policy it was actually registered against,
  never a fresh re-resolution, so a clock never silently switches policies
  mid-flight) and evaluates, in order: `stop_condition` (→ `CompleteClock`),
  `cancel_condition` (→ the new `CancelClock`), `pause_condition` (→
  `SetPaused(true)`), `resume_condition` (→ `SetPaused(false)`); neither
  matching leaves the clock untouched. Closing a case completes every
  still-open clock whose own `stop_condition`/`cancel_condition` evaluation
  didn't already settle it — most real policies' `stop_condition` already
  includes `stateINCLOSED`/`state=CLOSED` so this safety net is usually a
  no-op in practice, but it is an explicit, unconditional CLOSED-transition
  completion (added back after a code review flagged its absence as a real
  risk: a clock must never be left running forever just because its
  specific policy's `stop_condition` text didn't happen to include a
  CLOSED-matching clause), not an inference from the condition data alone.
  `CompleteClock`/`CancelClock` are themselves idempotent against an
  already-settled clock, so this costs nothing extra when the
  condition-based path already handled it. RESPONSE is still never paused,
  same as before — not a special case here either, simply because no real
  RESPONSE policy has a `pause_condition` at all.
- **`internal/businessdays.Elapsed(start, end)`** is the new, from-scratch
  business-day calendar: Monday-Friday counts in full (not an 8-5 window),
  Saturday/Sunday never counts, day boundaries decided in `America/
  New_York` (blank-imports `time/tzdata` so this works with no system
  tzdata installed). Used wherever a clock's bound policy has
  `schedule = 'WSO2 Business days'` — `sla_engine_repo.go`'s
  `CompleteClock`/`SetPaused`/`RecomputeActive` each split into a `*Flat`
  path (unchanged flat-SQL wall-clock math, scoped away from business-day
  rows) and a `*BusinessDays` path (reads raw `start_on`/`paused_on`/
  `pause_duration`/`business_pause_duration` under a row lock, computes in
  Go, writes the result back) — deliberately in Go, not hand-rolled as a
  second SQL formula, per explicit instruction. Each pause/resume cycle's
  real business-day seconds are accumulated into `business_pause_duration`
  (an existing, previously-unused `sla` column) at the moment it closes, so
  multiple pause cycles are each measured against their own real calendar
  span rather than approximated from a single cumulative total. **Remaining
  display-only gap**: `sla_live` (migration `0204`/`0245`) itself still
  computes its own `live_*` columns with flat wall-clock SQL for any
  `IN_PROGRESS`/`BREACHED` row, business-day schedule or not — it has no
  calendar of its own and fixing it there would mean either hand-rolling
  this same calendar in SQL, or moving `GET /sla-status`/
  `POST /task-slas/search`'s read path into Go. A business-day clock's raw
  `sla_live.live_elapsed_percentage` can therefore drift briefly between
  whatever last wrote the base `sla` row (registration, pause, resume,
  completion) and the next one of those events — self-correcting at the
  next write, never persisted wrong. **What IS fixed (a code review caught
  this as a real, user-visible bug, not just a display nuance)**: both
  readers of that raw figure now correct it in Go before it ever reaches a
  caller, for a still-live (`IN_PROGRESS`/`BREACHED`) row bound to a
  `'WSO2 Business days'` policy — `SLAStatusRepository.GetClockState`
  (single-clock detail) did this from the start; `SearchActiveSLAStatuses`
  (bulk `GET /sla-status`, the CSM Portal table view) did not, so the exact
  same clock showed two different percentages in the two views. Both now
  call the same shared `businessDayElapsedSnapshot` helper
  (`sla_engine_repo.go`) for a live business-day row and leave every other
  row (24x7, or `PAUSED`/terminal regardless of schedule) reading
  `sla_live`'s own value unchanged, since those are already correct.
- **`sla_live` computes live figures from `sla_policy.duration` (joined on
  `sla_policy_id`), not from `sla.duration` (migration `0272`) — a real
  production incident, not a preemptive change.** `sla.duration` used to be
  the only input: a one-time snapshot of `sla_policy.duration`, copied in by
  `registerClockExec` at clock registration and never re-read after. That
  was only as safe as `sla_policy.duration` being trustworthy at the exact
  instant a clock registered — and it wasn't: the external sync job that
  populates `sla_policy` intermittently wrote a transient, wrong duration
  into it (the previous system has no real value configured for this field
  on several policies at all, and parsing its placeholder encoding can yield
  a small non-zero number instead of NULL), and any clock that happened to
  register during that window permanently baked the wrong number into its
  own `sla.duration`, with no way to self-correct once `sla_policy.duration`
  was right again moments later — confirmed against real production rows
  across more than a day of ordinary case/incident creation, not a single
  bulk event. Migration `0267`'s own fix (excluding a zero/NULL duration
  from `ListCandidatePolicies`' own candidate matching) only ever prevented
  a clock from registering AT ALL against a zero-duration policy; it did
  nothing for a transient NON-zero-but-wrong value, which is exactly what
  kept recurring. `sla.duration` itself is unchanged by this fix — still
  written at registration, still a useful historical record of what a clock's
  target was understood to be — it's simply no longer trusted for any LIVE
  calculation (`sla_engine_repo.go`'s own `cancelClock`/`completeClock`/
  `setPaused`/`ReviseClocks`, flat and business-day branches alike, read
  `sp.duration` the same way, everywhere `sla_policy` is already joined).
  Fixing only `sla_live` and leaving the rest reading the stale column would
  have left every one of those write paths free to keep baking in a
  wrong value read moments before a sync correction. A live join can never
  itself go stale the way a snapshot can: a future recurrence of the same
  upstream sync bug can only be wrong for as long as `sla_policy.duration`
  itself is wrong, and self-corrects the moment that's fixed — no backfill
  of already-registered clocks is ever needed again for this specific
  failure mode. (Already-broken clocks from before this fix still needed a
  one-time manual backfill of their stored `sla.duration` — not a migration,
  since it's data, not schema.)
- **`sla.source` is gone (migration `0268`) — this engine's clocks used to be
  tagged `source='CSM'`, kept apart from a separate, continuously-running
  external sync job's own `'SERVICENOW'`-tagged rows in the same table.**
  That column (migration `0134`'s enum) existed purely to stop the two from
  colliding on the same `(work_item_id, target)` pair, each silently
  overwriting state the other owned — see `repository.SLAEngineRepository`'s
  own doc comment, still accurate on the mechanism even though the column
  itself is gone. At the cutover migration `0268` ships with, that sync job
  stops writing SLA rows into this table at all, so there is only ever one
  writer left (`sla_engine_repo.go`) and
  nothing left to tag a row by. Every row already in the table at cutover —
  regardless of what it was previously tagged — is simply adopted in place:
  its own `start_on`/`duration`/`pause_duration` already reflect genuine
  elapsed and paused time, so this engine's stop/pause/resume/cancel
  evaluation picks it up and continues it correctly with no separate
  backfill step. `RegisterClock`'s own per-`(work_item, sla_policy)`
  uniqueness guard (`NOT EXISTS` against `sla`, no source filter any more)
  means a case that already has a row for a given policy simply keeps using
  that same row going forward — a fresh insert for the same pair is
  correctly refused, not duplicated. `GetClockState`/`SearchActiveSLAStatuses`
  no longer take a `source` parameter at all (see "SLA status" above).
- **Raw, vendor-encoded condition text is translated at evaluation time, not
  pre-decoded by a migration.** `sla_policy` is written by the external sync
  job on a recurring schedule, mapping its own `start`/`stop`/`pause`/
  `resume`/`cancel_condition` text verbatim on every delta sync and full
  backfill — a one-time data migration that rewrites the stored text into
  readable form would be silently reverted the next time that job runs.
  `service.translateSLACondition` (the one adapter in this package that names the previous system) instead
  converts a policy's raw condition text — sys_ids, `u_`-prefixed field
  names, numeric state/priority codes, the trailing `EQ` terminator — into
  `internal/slacondition`'s own neutral predicate vocabulary on every read,
  gated on `SLAPolicyRef.Source == "SERVICENOW"` (any other source is
  assumed already-neutral and parsed as-is, so a future admin-authored
  policy per the SLA admin-configuration work is never translated). The
  case_type/product/project_type sys_id maps are hand-maintained Go tables,
  a
  value added upstream with no entry here fails closed (never matches), not
  silently. `slacondition.Condition.UnknownClauses()` is logged as a WARN
  whenever a translated condition still contains an unrecognized clause, so
  a translation gap is visible rather than a silent, permanent "never
  matches."
- **A target can resolve to more than one applicable policy at once, and
  every one gets its own, independent clock** —
  `slaPolicyResolver.resolve` returns every match, not just one;
  `RegisterClock`'s own uniqueness guard is scoped to `(work_item, target,
  sla_policy_id)`, not just `(work_item, target)`, so two distinct policies
  of the same target never block each other's registration.
  `ActiveClockPolicies` (plural) returns every currently open clock's bound
  policy for a target, and `ApplyCaseStateEffects` evaluates each one
  independently against its own condition columns via
  `CompleteClockByPolicy`/`CancelClockByPolicy`/`SetPausedByPolicy` — a
  per-policy-scoped sibling of `CompleteClock`/`CancelClock`/`SetPaused`,
  which stay as bulk, policy-agnostic operations for the callers that
  genuinely mean "every open clock of this type" (a qualifying comment, a
  workaround provided, a fix ETA shared). `CompleteClock`/`SetPaused`'s bulk
  form runs both the flat and business-day branches and combines their
  results (not "first branch to report a hit wins") for exactly this
  reason: two simultaneously-open policies of the same target can be on
  different schedules.
  `ApplyCaseStateEffects`'s own re-registration pass (below) skips a policy
  whose `cancel_condition` or `stop_condition` already holds against the
  case's current facts — registering a clock only to have the very next
  pass cancel or complete it at ~0% elapsed produced junk terminal rows
  with no real tracking value.
- **Known, accepted limitation: a read of one target returns only one row,
  even when two policies are simultaneously open on it.**
  `GetClockState`/`SearchActiveSLAStatuses`/the Redis clock
  `csm-notification-service` keeps are all keyed by `(work_item, target)`,
  not by clock id or policy — `GetClockState` deliberately has no stage
  filter at all (it must surface a terminal row to let a caller distinguish
  "cleanly resolved" from "never registered", a CodeRabbit-caught bug from
  an earlier round — do not add one), so the two reads pick different rows
  by different rules (`SearchActiveSLAStatuses` already excludes terminal
  rows via `is_active`; `GetClockState` does not). The real fix is keying
  the read and the Redis clock by policy, not target; deliberately out of
  scope while this is rare in practice.
- **`retroactive`/`when_to_cancel`/`when_to_resume` are read from
  `sla_policy` and change registration/cancellation/resume behavior**,
  not just display (`task_sla_repo.go` already read them for display only).
  `SLAPolicyRef.Retroactive`: a newly registered clock starts backdated to
  the case's own creation instant instead of `NOW()` — real policies set
  this on every P1-P3 response definition. `WhenToCancel`:
  `"START_CONDITIONS_ARE_NOT_MET"` (used by every policy whose own
  `cancel_condition` is empty) cancels once the policy's own
  `start_condition` stops matching, instead of never cancelling at all;
  `"NEVER"` never cancels via this mechanism; the default,
  `"CANCEL_CONDITIONS_ARE_MET"`, is the original condition-only behavior.
  `WhenToResume`: `"PAUSE_CONDITIONS_ARE_NOT_MET"` resumes a paused clock
  once its own `pause_condition` stops matching, for policies that carry no
  separate `resume_condition` at all; the default,
  `"RESUME_CONDITIONS_ARE_MET"`, is the original behavior. `ApplyCaseStateEffects`
  also re-resolves and attempts registration of every policy newly
  applicable to the case's current facts on every call, not just at case
  creation and severity change — `RegisterClock`'s own per-policy
  uniqueness guard makes this a no-op for a policy already registered, so a
  `start_condition` that only becomes true later in a case's lifecycle is
  now picked up on the next state-changing update.
  **Known, accepted simplification: `Retroactive` always backdates to case
  CREATION, regardless of which call site registers the clock** — correct
  for a policy registered at creation (every real P1/managed-services
  retroactive definition), an approximation for one that only becomes
  applicable LATER (e.g. a severity change into P2/P3 via this same
  re-registration pass), which upstream anchors to the triggering update
  instead — `sla_policy` has no column distinguishing the two anchors. See
  `registerCaseSLAClockStartOn`'s own doc comment.
- **"Already responded" is derived live from whether an INTERNAL-type user
  authored a public comment on the case, not from the response clock's own
  stage.** The response clock can be `CANCELLED` by a severity revision
  without ever reaching `ACHIEVED`, or never exist at all (an S0/S4 case has
  no response policy) — deriving "already responded" from the clock's own
  history meant a case genuinely already answered could still read as
  unanswered, letting a later severity change start a brand-new response
  clock on a case an engineer had already replied to. `GetCaseFacts`'s
  `CSEngineerResponseComment` is an `EXISTS` over `comment` joined to
  `"user"` by email (`cm.type = 'COMMENT'`, never `WORK_NOTE`, AND
  `u.user_type = 'INTERNAL'` — the real, role-membership-derived column this
  schema already keeps for this distinction), computed fresh on every read:
  no stored column, no backfill needed, and it already reflects every reply
  ever made, including ones posted before this engine existed.
- **Business-day `stage`/`has_breached` are corrected consistently with the
  already-corrected elapsed percentage, in every read path** —
  `businessDayCorrectedLiveState` (`sla_engine_repo.go`) is the one shared
  helper `GetClockState`, `SearchActiveSLAStatuses`, and
  `TaskSlaRepository`'s both read paths (`SearchTaskSlas`/`GetTaskSla`, the
  `POST /task-slas/search` case-detail SLA tab — previously missed
  entirely) all call for a live (`IN_PROGRESS`/`BREACHED`), 'WSO2 Business
  days'-scheduled row. Before this, only the elapsed *percentage* was
  corrected in some of these paths; `stage`/`has_breached` still came from
  `sla_live`'s own flat-wall-clock computation, so a clock could report
  `BREACHED` with a corrected percentage well under 100 in the same
  response.
- **`TaskSlaRepository`'s own business-day correction still fed itself from `sla.duration` after migration `0272` — a real, reported case, not a theoretical gap.** `migration 0272`'s own fix (above) made `sla_live`'s flat-time columns and `GetClockState`/`SearchActiveSLAStatuses` read `sla_policy.duration` exclusively, but `task_sla_repo.go`'s two queries (`SearchTaskSlas`'s `taskSlaViewColumns`, backing `POST /slas/search` — the case-detail SLA tab — and `GetTaskSla`) still computed the duration fed into `businessDayCorrectedLiveState` as `COALESCE(sla.duration, sla_policy.duration)`, preferring the clock's own frozen snapshot. A real case showed exactly the failure this invites: its `sla.duration` was permanently stuck at a value over an order of magnitude smaller than its policy's real duration, so the business-day correction confidently reported 1000%+ elapsed and `BREACHED` for a clock that was, by its own policy's real duration, only a fraction elapsed and still in progress — the portal's SLA tab and the raw `sla`/`sla_policy` tables visibly disagreed. Fixed the same way migration `0272` already decided for every other read path: `pol.duration` only, `sla.duration` never consulted. `GetTaskSla` already separately selected a pure `pol.duration` value (`policyDurationSecs`, for the definition's own displayed duration) — the fix removes the redundant, wrong-preferring second column entirely and reuses that one value for both purposes.
- **`RecomputeActive` was removed, not wired to a periodic worker** — see
  "CSM-native SLA clock engine" below for why a background recompute worker
  was already removed once before. `sla_live` (migration `0204`/`0245`)
  already computes `stage`/`has_breached`/the elapsed figures live, at read
  time, purely from the stored row's own instants — a periodic Go-side
  recompute of the same formula had no observable effect reads didn't
  already get from the view, and its own flat-wall-clock math ignored
  `pause_duration` entirely (a real bug: a paused clock would be marked
  breached early). Correctness for every LIVE read now goes through
  `sla_live` plus `businessDayCorrectedLiveState` above — there is no
  separate persisted "recomputed" state to keep in sync for a row that's
  still running. `has_breached` on a row that STOPS running (completion,
  cancellation) is a different concern and IS still written explicitly, at
  the moment it happens: `completeClockFlat`/`completeClockBusinessDays` set
  it from the same pause-aware elapsed-vs-duration comparison they already
  use for the percentage, and `ReviseClocks`' cancellation does the same
  (split flat/business-day the same way completion is, since a bulk SQL
  statement can't express a business-day calendar) — without this, a clock
  that ran out the wall clock without a periodic sweep ever marking it
  `BREACHED` first would complete or cancel with `has_breached` silently
  left at its stale prior value.
- **Incident vs. Query is resolved by severity, not by case_type — the two
  underlying case_type sys_ids both map to the identical `work_item.type`
  ('CASE'), and Postgres carries nothing else that could ever tell them
  apart.** Confirmed directly: Incident is case severity S0-S3, Query is S4
  (`case_severity_enum` has exactly five values — "not S4" and "S4" are
  complete, non-overlapping characterizations of the two).
  `translateIncidentQueryCaseType` (`sn_sla_condition_translate.go`) swaps a
  `case_type=<Incident/Query sys_id>` clause's FIELD to `priority`
  (`!=S4`/`=S4` respectively) rather than translating its value the way
  every other `case_type` sys_id does — case_type alone has no value that
  could carry this distinction. Not applied inside an `IN`/`NOT IN` list
  (confirmed absent from every real, active case-policy row).
- **Hosting/Hosting Query/Hosting Task are discarded by explicit product
  decision — won't be maintained.** Their sys_ids are deliberately NOT in
  `slaCaseTypeSysIDs`, so a clause naming one falls through to the generic
  "no translation known" path and stays raw, untranslated text: a real,
  decoded `CaseType` value can never equal a raw sys_id, so every policy
  gated on one of these three types is permanently inert (a positive clause
  always false, a negated one vacuously true) — achieved with no
  special-case code, not a bug to fix. The Admin Task sys_id
  (`slaAdminTaskCaseTypeSysID`) is the same: never covered by
  `snCaseTypeSysidMap` from the start, and confirmed with the team that
  Admin Task cases are no longer created at all, so it stays unmapped too.
- **A second, known, accepted limitation: the business-day schedule is
  matched on `sla_policy.schedule`'s literal display name** (`"WSO2 Business
  days"`), not a schedule id or a separate calendar table — confirmed, no
  such column exists in the live schema. A schedule renamed upstream, or a
  second business-day calendar ever introduced, silently falls back to flat
  24x7 time (the resolver logs a WARN for an unrecognized schedule name).
  Revisit once the SLA admin-configuration work gives calendars a real,
  stable identifier to key on instead.
- **Clock registration/revision runs BEFORE the matching `case.*` event
  publish, in every call site that does both — this order is load-bearing.**
  `csm-notification-service`'s own `RegisterClocks`/`ApplyStateEffects`
  handlers react to `case.created`/`case.status_changed`/
  `case.severity_changed` by reading the clock straight back from
  entity-service (`GetClockState`), with only a short, bounded retry for
  "not found yet" — publishing first can let that read race ahead of this
  service's own write, and the retry doesn't cover "found, but reflecting
  the pre-transition state" at all. `case_service.go`'s `createCasePostgres`/`UpdateCase` (the severity-changed branch) all register
  or revise clocks (and, for a state change, apply SLA effects) before
  calling their own `publishCaseCreated`/`publishStatusChanged`/
  `publishSeverityChanged`.

- **`POST /cases/{id}/sla/recalculate` (CaseSLARecalcService, admin-only) corrects a case's stored pause_duration/business_pause_duration by replaying its real history, not by trusting what's currently on the row.** A single clock's own `start_on`/`pause_duration`/`business_pause_duration` are write-path state, accumulated incrementally at each live pause/resume event (`setPaused`) — if any one of those writes was ever wrong (the exact class of bug the business-day-elapsed-time fixes elsewhere in this file exist to close), nothing afterward self-corrects it; this action is the one place that does, by rebuilding the total from scratch. Decision order mirrors `applyCaseStateEffectsForPolicy` exactly (`decidePauseTransition`, `sla_case_recalc_service.go`) — stop/cancel/pause/resume, in that order, evaluated against the case's REAL state at each point in its own `work_item_activity` history, with every other fact (severity, product, etc.) pinned to today's current value. That's not an approximation: anything that would make a different fact change mid-clock (a severity revision, a case-type transfer) already cancels the clock outright and registers a fresh one (`ReviseCaseClocks`) rather than merely pausing the old one, so within one clock's own lifetime state is structurally the only fact that can ever matter to its own pause/resume decision.
  - **A case with no history is left alone.** A case with zero state-activity rows has `HasHistory: false` in the response and every one of its clocks is left exactly as it is — never guessed at from an empty log. This is the common case for a real case today, not a rare edge case.
  - **A later severity/case-type-change activity row (after the clock's own `start_on`) disqualifies that clock from correction entirely**, reported with a reason rather than corrected: if one happened, the real engine would already have cancelled this clock and registered a different one in its place, so finding one here means this row is either stale or something else is inconsistent.
  - **Both `IN_PROGRESS` and `PAUSED` clocks are corrected — only a terminal one (`COMPLETED`/`ACHIEVED`/`CANCELLED`/`BREACHED`) is skipped.** A `PAUSED` clock's own `business_elapsed_percentage`/`business_duration`/`remaining_business_duration` were frozen using its pause total at the exact moment it was written (`setPausedFlat`/`setPausedBusinessDays`); correcting `pause_duration`/`business_pause_duration` underneath it without also recomputing that frozen snapshot would leave the two disagreeing, so this recomputes and overwrites all five columns together (`UpdateClockPausedSnapshot`), using the exact same freeze formula those two functions already use, anchored on the clock's own `paused_on` instant rather than `NOW()`. The replay's own still-open trailing segment (from the last known state change up to now) is never folded into a `PAUSED` clock's total — only completed pause spans are, the same way the live engine's own incremental accumulation only ever grows on resume.
  - **If the replay itself concludes something the live engine disagrees with** (the clock should already have stopped/been cancelled partway through its own history, or its paused/running state at the end of the replay doesn't match what the live row says), that clock is reported and skipped, never force-corrected — a genuine disagreement needs a person, not a guess.
  - **A clock whose own pause_condition/resume_condition references anything other than `state` is skipped entirely, never replayed** (`clockPauseResumeReferencesOnlyState`). A real WORKAROUND-target policy's own `pause_condition` can reference `u_workaround_provided` instead of state — replaying that against `currentFacts`' today's-value snapshot rather than that fact's own history would misjudge the clock's past pause/resume state wherever that fact's value differed from today's, so such a clock is reported and skipped up front rather than silently mis-corrected.
  - **`work_item_activity`'s own "state" rows are recorded under their ServiceNow-style display label** (`"Awaiting Info"`, the same vocabulary `caseStateDisplayLabel` writes), **never the raw `case_state_enum` value** (`AWAITING_INFO`) every `pause_condition`/`resume_condition` is actually authored against — `normalizeActivityState` converts every recorded label back into that enum vocabulary (via `snCaseLikeStateLabels`) before it's ever compared against a condition. An activity row whose own state value this table doesn't recognize skips that clock rather than silently matching nothing.
  - **Admin-gated the same way `POST /sla-engine/recalculate` already is**: `CaseSLARecalcService` wraps `SLAEngineService` with its own `requireCSMPortalBackendCaller` check (trusting csm-portal-backend's own `PermAdmin` route gate, confirming only that the caller really is csm-portal-backend — see that method's own doc comment for why this doesn't *also* independently re-check an `AUTH_ADMIN_ROLES` list). Deliberately a separate wrapper type rather than adding `access`/`csmPortalBackendClientID` fields onto `SLAEngineService` itself: that interface's other dozen-plus methods are purely internal (called from case/incident handling code, never directly from an HTTP request) and are already constructed with no access dependency in several existing test files.

The historical subsection of this section continues in [sla-clock-engine-historical.md](sla-clock-engine-historical.md).
