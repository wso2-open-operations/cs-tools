# SLA clock engine: historical notes

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Real, condition-driven SLA clock engine (continued from [sla-clock-engine.md](sla-clock-engine.md))

### CSM-native SLA clock engine (historical — the resolution mechanism below no longer exists)

`internal/service/sla_engine_service.go` (`SLAEngineService`) is what actually
keeps the `sla` table populated for a case-like work item this deployment
creates itself — real, durable rows, not a value ServiceNow's
own sync computes. A case created here has no ServiceNow-synced `sla` row of its own
to read `GET /sla-status` from, so without this engine it would never get SLA tracking.

- **(Historical.) Durations used to come from deterministic, severity-keyed
  `sla_policy` rows this engine seeded itself** (migration
  `0203_csm_sla_policy_by_severity.sql`, deleted by migration `0259`) — not
  the real, ServiceNow-synced `sla_policy` rows, and not a hardcoded map (the
  now-deleted `sla_clocks` design's old approach — see "SLA status" above for
  that history). An earlier version of this resolver looked up the real
  synced rows by a guessed exact name (`"<P0-P3|Query> - <Response|
  Workaround|Resolution> (<Managed Services|Open Source>)"`, with the "plan"
  half itself guessed from a case's project subscription type), falling
  back to a loose pattern match when that guess missed — **confirmed, against
  real staging data, to silently find nothing for every LOW-severity case**:
  the real synced rows for "Query" (LOW) are named things like `QuerySLA` and
  `Onboarding Case Customer Query Response`, which never matched that assumed
  naming convention under either plan label or the pattern fallback, so
  `RegisterCaseClocks` registered nothing at all for any LOW-severity case —
  this is why a real SLA breach alert (fired correctly by
  `csm-notification-service`'s own Redis engine) never showed up in the CSM
  Portal UI (`GET /sla-status` reads this table) for a LOW/S4 case. Migration
  0203 seeded one `source='CSM'` row per `(severity, clock_type)` pair
  `sla_duration_policy` (migration 0192) already defines, named
  deterministically (`"<severity> - <target> (CSM)"`, e.g.
  `"S4 - RESPONSE (CSM)"`) and with durations copied straight from that same
  table — `resolve` did a single exact-name lookup keyed on severity
  alone. This superseded migration `0136_csm_p0_sla_policies.sql`'s narrower
  precedent (CSM rows for P0/Catastrophic only, under the old naming
  convention) — 0136's own rows are left in place (harmless, unreferenced)
  rather than dropped, same as 0203's.
- **`recomputeActiveBusinessDays`'s per-row `UPDATE` is stage-guarded,
  matching its flat-path sibling.** It reads candidate rows via a `SELECT`,
  computes each one's new figures in Go (the business-day math can't be
  inlined into the single `UPDATE ... FROM` the flat path uses), then
  writes each one back — two separate statements, unlike the flat path's
  one atomic `UPDATE`. A code review caught that the `UPDATE`'s own `WHERE`
  only matched the row's `id`, with no re-check of `stage`: a
  `CompleteClock`/`SetPaused`/`CancelClock` landing in the window between
  this method's `SELECT` and its own later `UPDATE` would get silently
  reverted back to `IN_PROGRESS`/`BREACHED` by this method's stale,
  pre-computed values. Fixed by adding `AND stage IN ('IN_PROGRESS',
  'BREACHED')` to the `UPDATE`'s own `WHERE` — the same two values the
  `SELECT` already scoped to — so a concurrent terminal write in that
  window is never clobbered; the update simply matches zero rows instead.
- **`internal/repository/sla_engine_repo.go`'s `RecomputeActive`** computes
  the same flat wall-clock formula it always has (`(NOW() - start_on) /
  duration * 100`, no business-hours calendar, same crudeness the old
  deleted design had) — but it is no longer run by a periodic background
  worker. `SLAEngineRecomputeWorker` (which used to call it every 45s over
  every active `source='CSM'` row — a continuous Postgres write with no
  bearing on alerting, since `csm-notification-service`'s Redis engine fires
  breach alerts independently of this table) has been deleted. The `sla_live`
  view (migration `0204_sla_live_view.sql`) reproduces the identical formula
  live, at read time, instead: every reader of
  `business_elapsed_percentage`/`has_breached`/`business_duration`/
  `remaining_business_duration`/`stage` (`GET /sla-status`,
  `POST /task-slas/search`, `GET /task-slas/{id}`, the case/incident
  SLA-breach search filters) now reads `sla_live`'s `live_*` columns instead
  of `sla`'s own stored ones for an `IN_PROGRESS`/`BREACHED` row; a
  `PAUSED`/`COMPLETED`/`ACHIEVED`/`CANCELLED` row is already frozen at
  whatever `SetPaused`/`CompleteClock` last wrote and the view simply passes
  those columns through unchanged. `RecomputeActive` itself was later removed
  from `SLAEngineRepository` entirely (see "Real, condition-driven SLA clock
  engine" above) — it was never referenced by any production code path, and
  `sla_live` plus the business-day correction helper already give every
  reader the correct, live figures with no separate recomputed state to
  keep in sync.
- **A BREACHED clock is not terminal — it keeps being recomputed, and stays
  completable, until its own genuine finishing event.** A real, reported bug
  had `RecomputeActive` stop touching a row the instant it first flipped to
  `BREACHED` (its `WHERE` clause only ever matched `IN_PROGRESS`), freezing
  `business_elapsed_percentage`/`business_duration` forever at whatever the
  breaching tick happened to compute — e.g. a response SLA observed stuck at
  "59m" elapsed long after real time had moved well past that, because
  nothing ever recomputed it again. `CompleteClock`/`SetPaused` had the
  matching half of the same bug: both excluded `BREACHED` via
  `slaEngineActiveStageFilter`, so a RESPONSE clock that breached before a
  support engineer ever replied silently ignored that reply's own
  `CompleteClock` call — matching zero rows instead of finally finalizing
  it. Fixed by giving `CompleteClock`/`SetPaused` their own, narrower
  `slaEngineOpenStageFilter` (excludes only `ACHIEVED`/`CANCELLED`/
  `COMPLETED` — the stages a clock genuinely never leaves — not `BREACHED`
  too), and widening `RecomputeActive`'s own `WHERE` to `stage IN
  ('IN_PROGRESS', 'BREACHED')` (still excluding `PAUSED`, for the same
  "pause must actually stop accumulation" reason it always did).
  `business_elapsed_percentage` is no longer capped at 100 either, in both
  `RecomputeActive` and `CompleteClock` — a clock now shows its real,
  uncapped overrun (e.g. 134%) for as long as it stays unanswered/BREACHED,
  and still shows that same true number once it's finally completed,
  instead of an identical-looking 100% regardless of how late the real
  completion actually was. The webapp's `CaseSlaTable` already handles a
  percentage above 100 correctly (clamps the progress-bar fill, shows the
  real number as text), confirmed before uncapping this.
- **`SetPaused` now accumulates real pause duration, not just a
  currently-paused flag.** `sla.pause_duration`/`business_pause_duration`
  (migration 0048) existed from the start for ServiceNow-synced rows but
  were never written for a `source='CSM'` row — `SetPaused` only ever reset
  `paused_on` to "now" on pause and cleared it to `NULL` on resume, with no
  running total anywhere. Fixed: `paused_on` is now only set on the FIRST
  pause of a run (`COALESCE(paused_on, NOW())` — a duplicate/idempotent
  pause call, e.g. a redelivered `case.status_changed`, no longer resets it
  and silently shrinks the apparent pause), and a resume adds the just-ended
  segment (`NOW() - paused_on`) onto `pause_duration` before clearing
  `paused_on` — one UPDATE, correct for repeat pauses, repeat resumes, and
  several pause/resume cycles on the same clock. `business_pause_duration`
  is deliberately left untouched (still NULL for every `source='CSM'` row):
  this engine has no business-hours calendar, so there's nothing correct to
  compute for it (see `RecomputeActive`'s own "flat wall-clock" doc comment
  below). `sla_live` (migration 0204) now subtracts `pause_duration` from
  its live elapsed-percentage/business-duration/remaining-duration/
  has-breached calculations for an `IN_PROGRESS`/`BREACHED` row (migration
  0245) — a currently-running clock's "live" numbers finally reflect actual
  working time, not wall-clock time since `start_on` regardless of how long
  it sat paused. `domain.SLAStatus`/`SLAClockState` both gained
  `PausedOn`/`PauseDurationSeconds` (whole seconds, same convention as
  `SLADurationPolicyItem.DurationSeconds`) so a caller can read this
  directly from `GET /sla-status`/`GET /sla-status/clock-state` instead of
  re-deriving it — `integrations/csm-notification-service`'s own Redis-based
  SLA tracker uses exactly this to reschedule a clock's not-yet-alerted
  tiers forward on resume, and to rebuild an accurate due-date schedule from
  this durable record if its own Redis is ever wiped (see that repo's own
  CLAUDE.md, "SLA breach-alerting engine" → "resumeShift"/"Reconcile").
- **`SetPaused` now also freezes `business_elapsed_percentage`/
  `business_duration`/`remaining_business_duration` at the instant a clock
  pauses — the identical gap `CompleteClock`'s own doc comment already
  describes fixing for completion, just never carried over to pausing.**
  `sla_live` only computes these three live for an `IN_PROGRESS`/`BREACHED`
  row; for `PAUSED` it passes the stored columns through unchanged (see that
  view's own doc comment) — so as long as `SetPaused` left them untouched, a
  paused clock's case-detail SLA tab/`GET /sla-status` reading fell back to
  whatever was stored at `RegisterClock` time (effectively 0% elapsed, the
  full target duration still "remaining"), not the clock's true elapsed time
  up to the pause. Confirmed live: a workaround/resolution clock paused
  minutes after a case was created showed "0 Minutes" elapsed and the full
  policy duration still "left," even though real working time had passed.
  The freeze point is `COALESCE(paused_on, NOW())` — the same expression
  `paused_on` itself is set from, not a bare `NOW()` — so a duplicate/
  idempotent pause call (a redelivered `case.status_changed`) re-derives the
  identical frozen snapshot instead of silently advancing it as if the clock
  kept accumulating elapsed time while paused; the elapsed math itself
  subtracts the pause total already completed before this pause began
  (`pause_duration`, left unmodified by the pause branch), mirroring
  `sla_live`'s own live formula just evaluated at the pause instant instead
  of at read time. Resuming leaves these three columns alone — once the
  clock goes back to `IN_PROGRESS`, `sla_live` resumes computing them live
  on every read regardless of whatever stale snapshot is still stored.
- **Cancellation now freezes the same three columns `CompleteClock`/
  `SetPaused` already freeze at their own transitions — a real, reported
  gap, confirmed against a live case.** `cancelClockFlat`/
  `cancelClockBusinessDays` (`CancelClock`/`CancelClockByPolicy`) and
  `ReviseClocks`' own `flatCancelQuery`/`reviseClocksCancelBusinessDays`
  (the severity-change cancellation path — by far the most common real
  trigger for a CANCELLED row) used to set only `has_breached` on
  cancellation, leaving `business_elapsed_percentage`/`business_duration`/
  `remaining_business_duration` at whatever they were before — effectively
  0 for a clock that had never paused, since nothing else writes these
  columns during `IN_PROGRESS` (`sla_live` computes them live for that
  stage; the stored columns are reached only by a PAUSED/terminal row's
  fallback — see that view's own doc comment). A clock cancelled by a
  severity change therefore displayed 0% elapsed and 0 business duration no
  matter how much real time had passed — confirmed live: three clocks that
  had genuinely run for over two minutes each, cancelled by a severity
  change, all read `business_elapsed_percentage = 0`. All four cancellation
  code paths now freeze the real elapsed figure at the moment of
  cancellation, reusing `completedElapsedExpr` on the flat side exactly the
  way `CompleteClock` does, and the same `businessdays.Elapsed`-based
  per-row computation `completeClockBusinessDays` already does on the
  business-day side. Unlike completion, a cancelled clock's `has_breached`
  can still be true (the two are independent facts: did it run past its
  duration, and was it later cancelled rather than satisfied) — this
  doesn't change that, only how much of the clock's own elapsed time is
  shown. Fixed intentionally, not accidentally: an earlier version of
  `cancelClockBusinessDays`'s own doc comment argued a cancelled clock "was
  never actually satisfied, so there's no real outcome to freeze" — true of
  the ACHIEVED/CANCELLED distinction itself, but `sla_live`'s own fallback
  for ANY non-live stage is these columns regardless of which terminal
  stage it is, so leaving them at 0 was never actually "no outcome", it was
  a wrong one.
- **A case closing now finalizes all three clock types, not just
  resolution.** `ApplyCaseStateEffects`'s `CaseStateClosed` branch used to
  only resume+complete `resolution` and merely pause `workaround` forever
  (a documented, carried-forward gap from the old deleted design) — and
  never touched `response` at all, leaving a case closed before anyone ever
  replied with its response clock permanently `IN_PROGRESS`/`BREACHED`.
  Closing now resumes+completes `workaround` the same way `resolution`
  already was, and completes `response` directly (it's never paused at any
  state) — all three unconditionally, every close, since `CompleteClock`'s
  own stage filter is a no-op for whichever clock(s) already reached a
  genuine completion (an engineer's reply, an earlier close) before this
  ran.
- **`caseService` hooks.** `SLAEngineService` is driven from `caseService`'s own
  lifecycle hooks (create / severity-change / qualifying-comment / state-change), best-effort,
  and SLA clock registration runs only after the case's `work_item` row exists
  (`sla.work_item_id` has a hard foreign key on `work_item(id)`, migration `0048`):
  - **`completeResponseSLAOnComment`** (`createCaseCommentAs`) — gated on
    the same `CSEngineerRole` (`CS_ENGINEER_ROLE`) config
    ("CS engineer" and "support engineer" are the same role), checked
    against `repository.UserRepository.GetUserRoles` (Postgres' own `user_role`
    table). Resolves the
    comment author via `userRepo.GetUserByEmail` then `GetUserRoles` —
    tolerates both failing (the M2M `CreateCaseCommentAs` path has no
    guaranteed user row, per that method's own doc comment) by skipping,
    the same "can't confirm, skip" posture `CSEngineerRole` itself uses
    when unconfigured.
  - **`ApplyCaseStateEffects`** (`UpdateCase`) — fires unconditionally
    whenever `req.State != nil`, not gated on a genuine change: every effect it applies is
    idempotent, so a no-op re-PATCH just harmlessly re-applies the same
    effect.
  - **`ReviseCaseClocks`** (`UpdateCase`) — gated on a genuine severity
    change (unlike the state hook above), reusing the same `GetCaseByID`
    fetch the `case.severity_changed` publish already does, rather than a
    second round trip.
- **The workaround clock's own "provided" signal used to force-complete it
  directly — a confirmed bug, now fixed.** `WorkaroundProvided` (a real
  field on `UpdateCaseRequest`/`CaseView`, the "Provide Workaround" action)
  is the one genuine "workaround was provided" signal anywhere in the domain
  model, but the real WORKAROUND-target policies' own `pause_condition` text
  already reads `"...ORu_workaround_providedISNOTEMPTY"` — providing a
  workaround is supposed to PAUSE that clock (the engineer is now waiting on
  the customer), not complete it outright; it only actually stops on
  `stateINCLOSED` or `fix_eta_sharedISNOTEMPTY`. A hardcoded
  `SLAEngineService.CompleteWorkaroundClock` hook, called whenever
  `WorkaroundProvided` was set `true`, bypassed that condition text entirely
  and force-completed the clock anyway. Fixed by replacing that hook (and
  `CompleteFixEtaSharedClocks` below) with `SLAEngineService.
  ApplyCaseFieldEffects` — the same stop/cancel/pause/resume condition
  evaluation `ApplyCaseStateEffects` already runs on a state change, just
  triggered by a field change instead, with no state override and no
  CLOSED safety net (see that method's own doc comment). Called from both
  `caseService.updateCaseFields` whenever the
  PATCH sets `WorkaroundProvided` or any of the three fix-ETA fields. One
  side benefit: a workaround RECALL (`WorkaroundProvided` back to `false`)
  is now picked up for free by the same policies' own `resume_condition`
  (`"u_workaround_providedISEMPTY^..."`) — there's no separate "uncomplete a
  clock" gap to accept any more, since nothing completes it in the first
  place.
- **`csm-notification-service`'s own Redis-based SLA engine** has to hear about a workaround
  being provided too. Setting `workaroundProvided:true` publishes a minimal event,
  `case.workaround_provided` (`events.WorkaroundProvidedPayload`, only the case id, no
  recipients, no Chat alert), via `publishWorkaroundProvidedEvent` from
  `caseService.updateCaseFields`, gated on `WorkaroundProvided != nil && *req.WorkaroundProvided`
  (narrower than the `ApplyCaseFieldEffects` call above, which also fires on `false` so the
  `resume_condition` can run; a recall is never published, since that service has no recall
  handling). `csm-notification-service` consumes it via `dispatch.handleWorkaroundProvided` ->
  `slaengine.Engine.CompleteWorkaroundClock`; see that repo's own `CLAUDE.md`.
- **`fix_eta_shared` used to be answered from `work_item.eta_shared_on` — a
  confirmed bug, now answered from the ETA values themselves.**
  `repository.CaseFacts.FixEtaShared` (the fact behind every policy's own
  `"...fix_eta_sharedISNOTEMPTY"` clause) used to be
  `wi.eta_shared_on IS NOT NULL`. `eta_shared_on` records a separate,
  explicit "Share fix ETA with customer" action (`domain.CaseView.
  EtaSharedOn`'s own doc comment),
  with no reliable connection to when the ETA values themselves were set —
  a case can sit for a long time with an ETA set but not yet shared, during
  which the real policy text already expects the clock to stop. Confirmed
  against a real case where setting an ETA value left the workaround clock
  running under the `eta_shared_on`-based reading. Fixed:
  `CaseFacts.FixEtaShared` is now `TRUE` when ANY of
  `best_case_eta`/`most_likely_eta`/`worst_case_eta` is set
  (`sla_engine_repo.go`'s `GetCaseFacts` query).
  A second, related hardcoded hook — `SLAEngineService.
  CompleteFixEtaSharedClocks`, which force-completed BOTH the workaround and
  resolution clocks whenever `GetCaseEtaSharedOn` returned non-nil,
  regardless of either clock's own condition text — was replaced at the
  same time by the generic `ApplyCaseFieldEffects` call described in the
  workaround bullet just above, now also triggered whenever any of the
  three fix-ETA fields is set. `eta_shared_on` itself is untouched and still
  read back into `CaseView.EtaSharedOn` for display — only the SLA
  condition fact changed what it's derived from.
- **`ApplyCaseFieldEffects` takes two overrides, `workaroundProvidedOverride`/
  `fixEtaSharedOverride`**, always `nil` on `caseService`'s call site: the write that just happened
  there IS this service's own Postgres row, already committed, so a fresh read is already correct.
- **Incidents are now wired into this same condition-driven engine too —
  previously case-only.** `repository.IncidentFacts`/`GetIncidentFacts`
  (small, no project/product/account-presence/response-comment concepts at
  all — an incident has none of those in this engine's vocabulary),
  `service.incidentConditionFacts` (the `slacondition.Facts` adapter),
  `isIncidentPolicy` (classifies a candidate the same strict-inclusion way
  `isCasePolicy` does, on `"business_service"` — the one marker confirmed
  incident-exclusive in the real table), and three new `SLAEngineService`
  methods — `RegisterIncidentClocks`/`ReviseIncidentClocks`/
  `ApplyIncidentStateEffects` — mirroring `RegisterCaseClocks`/
  `ReviseCaseClocks`/`ApplyCaseStateEffects` exactly. Wired into incident
  CREATE (`incidentService.createIncidentPortal`) and UPDATE (`UpdateIncident`, gated on `req.State`/a genuine priority change the same
  way the case side gates on a genuine severity change). `slaEngineRepo`'s
  write operations (`RegisterClock`/`CancelClock(ByPolicy)`/
  `CompleteClock(ByPolicy)`/`SetPaused(ByPolicy)`/`ActiveClockPolicies`/
  `ReviseClocks`) needed **no changes at all** — they were already generic
  over `workItemID`, since `sla` is keyed by `work_item_id`, not anything
  case-specific. `WithIncidentSLAEngine` is a decorator, not a
  constructor parameter (the constructor already has several
  positional-argument test call sites).

  **A separate translator was required, not a branch in the existing
  one — a real vocabulary collision, not a style choice.** Case and
  incident `sla_policy` rows share raw field *names* (`"priority"`,
  `"state"`) over completely different ServiceNow numeric code vocabularies:
  case state code `3` = `CLOSED`, incident state code `3` = `ON_HOLD`; case
  state code `6` = `SOLUTION_PROPOSED`, incident state code `6` = `RESOLVED`.
  Running an incident policy's condition text through the existing
  `translateSLACondition`/`slaCaseStateCodes` would have silently
  mistranslated `"Cloud Incident - High Priority"`'s own
  `stop_condition` (`stateIN3,6,7`) into `stateINCLOSED,SOLUTION_PROPOSED,7`
  — wrong on every value, confirmed by a test that asserts the two
  translators must NEVER agree on this input
  (`TestTranslateIncidentSLACondition_StateCodesDifferFromCaseTranslator`).
  `service.translateIncidentSLACondition` (`incident_sla_condition_translate.go`)
  is a fully separate function with its own `slaIncidentPriorityCodes`
  (`1`-`5` → `CRITICAL`/`HIGH`/`MODERATE`/`LOW`/`PLANNING`) and
  `slaIncidentStateCodes` (`1,2,3,6,7,8` →
  `NEW`/`IN_PROGRESS`/`ON_HOLD`/`RESOLVED`/`CLOSED`/`CANCELED`) maps — new
  `"business_service"`/`"category"` fields need no value translation at
  all, since ServiceNow's own raw sys_id/lowercase-label spellings already
  match `IncidentFacts`' output under `slacondition`'s case-insensitive
  comparison. Same "runs at evaluation time on every read, not a one-time
  migration" posture as the case translator, for the identical reason: the
  external sync job rewrites `sla_policy`'s raw text on every delta sync.

  **`incident_state_enum`'s real stored `CANCELED` value is spelled with
  ONE L; `domain.IncidentStateCancelled`'s Go constant is spelled
  `"CANCELLED"` with two** — confirmed directly against both the migration
  (`0058_incident_table.sql`) and staging. A pre-existing, unrelated
  mismatch, not fixed here — but `slaIncidentStateCodes`/`IncidentFacts`/
  the new `incidentStateDBLabel` map (`sla_engine_service.go`, normalizing
  an `ApplyIncidentStateEffects` caller's state override to the real DB
  spelling) all deliberately use `"CANCELED"` (one L), not the Go constant's
  string value — getting this wrong would make a just-cancelled incident's
  own clock silently fail to cancel by one letter, with no visible error
  (`slacondition`'s unknown/mismatched-clause failure mode is silent by
  design). Covered by
  `TestSLAEngineService_ApplyIncidentStateEffects_StateDBLabelNormalizesCancelledTypo`.

  **Only one real `sla_policy` row matches anything today** —
  `"Cloud Incident - High Priority"` (RESOLUTION, 4h, Choreo + Asgardeo
  `business_service` only, Critical/High priority,
  `category=service_interruption`), confirmed directly against the table,
  not assumed. No RESPONSE/WORKAROUND policy exists for incidents at all,
  and nothing covers Moderate/Low/Planning or any other service — the
  engine is wired generically (the same way `engagement`/`announcement`
  sit case-side with no confirmed policy coverage yet), but only this one
  policy actually registers a clock until more policy data exists. No new
  `sla_policy` row/migration was added as part of this — a pure code
  change.
