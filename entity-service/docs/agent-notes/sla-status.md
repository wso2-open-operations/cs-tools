# SLA status, service offerings and task SLAs

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## SLA status

**Replaces the old `sla_clocks` table entirely** (removed in migration
`000079`) — see that migration's own comment, and the history below, for
why. `GET /sla-status` (`internal/domain/sla.go`'s `SLAStatus`,
`internal/repository/sla_status_repo.go`, `internal/service/sla_status_service.go`)
now reads SLA state **live from the `sla` table** (migration `0048`), which
ServiceNow's own SLA engine populates via sync — real
`businessElapsedPercent`/`hasBreached`/`stage` per `(work_item, sla_policy)`,
not a value this service computes, schedules, or approximates itself. There
is no registration step, no duration policy to guess, and no
pause/resume/completion to track in-process any more: the synced row already
reflects all of that, pauses included.

**History, for context on the removal.** `sla_clocks` was a stand-in built
*before* the `sla` table existed in Postgres: it hand-registered a clock per
case at creation time (`sn_case_service.go`'s old `publishSLAClockRegister`),
using a hardcoded severity->duration guess
(`internal/service/sla_policy.go`'s old `slaDurations`, approximating WSO2's
own [support policy](https://wso2.com/licenses/support-policy/6.0)) rather
than ServiceNow's real SLA computation, and needed a matching amount of
in-process bookkeeping to stay roughly correct (`applyResponseSLAOnComment`
completing the `response` clock early on a qualifying comment,
`applyCaseStateSLAEffects` pausing/resuming/completing `workaround`/
`resolution` on state changes) — all of that is now redundant: the `sla`
table already reflects a support-engineer response, a case being on hold, or
a case closing, because ServiceNow's own SLA engine reacted to those same
events on its own side and the sync carried the result in. Removing this
also fixed a real, if minor, side effect: the old `TestSNCaseService_CreateCase_PublishesCaseCreated`
test only passed some of the time because `publishSLAClockRegister` was a
second, unrelated `Publish` call folded into `CreateCase`'s response path.

**`GET /sla-status` returns every currently-active clock across every
case-like work item in one paginated list** (`sla.is_active = TRUE`,
joined through `sla_policy.target` for `clockType` — `response`/
`workaround`/`resolution`, lower-cased from `RESPONSE`/`WORKAROUND`/
`RESOLUTION`), not one clock for one case. **Historical note: an earlier
design had `integrations/csm-notification-service` poll this endpoint
continuously and diff `businessElapsedPercent` against what it already
alerted on itself — that poll was abandoned** (that repo's own
`internal/slaengine/client.go` doc comment: a single page measured
6-34+ seconds against real production data, reliably tripping the gateway
timeout) **in favor of a Redis-based engine that tracks and alerts entirely
on its own**, reacting to `case.*` events rather than polling this endpoint
at all. This is a genuinely different shape from every other paginated
endpoint in this file regardless: it returns every active case's SLA data
in one bulk list with no per-project/per-case filtering, so it has its own
pagination cap (`normalizeSLAStatusPagination` — default `500`, max `2000`)
well above the generic `20`/`50` `normalizePagination` uses everywhere else.

**`GET /projects/{id}/slas/report?from&to` is the project SLA report**
(`internalOnly`, `SlaReportService`/`slaReportRepo`, spec in `docs/sla.md`
"Project SLA report"): one project's cases created in the window, each with
its latest clock per target, plus a per-case-type-and-severity summary (95th
percentile of the *finished* clocks, and met/missed/running counts). Unlike
`GET /sla-status` it is historical, so it must **not** filter `is_active`, and
it takes the target from `sla_policy.duration` and the elapsed time from
`sla_live`, applying the same `businessDayCorrectedLiveState` correction the
other SLA reads do so its figures agree with the case SLA tab. The clocks are
limited to the window's cases inside the CTE so the view is not evaluated for
every clock.

**There used to be a `source` query param (`csm`/`servicenow`) narrowing the
result to one `sla.source` value — removed along with the column itself
(migration `0268`).** It existed so `csm-notification-service`'s Redis
engine could scope its own reconciliation read to just this engine's own,
much smaller row set, separate from the previous system's own
continuously-running sync job's rows in the same table. At cutover, that
sync job stops writing SLA rows into this table at all, so there is only
ever one writer left and nothing to distinguish a row by — `source=csm` and
`source=servicenow` would always have meant the same thing. `GET
/sla-status`/`GET /sla-status/clock-state` now simply return every active
clock, unconditionally; a caller that still sends `source` is just ignored,
not rejected.

**`is_active` is now actually cleared when a clock finishes — a real,
reported bug.** `SLAEngineRepository.CompleteClock`/`ReviseClocks` used to
only ever set `is_active = TRUE`, at `RegisterClock`'s own INSERT, and never
touch it again — so a clock that had genuinely, cleanly completed
(`ACHIEVED`) or been cancelled kept reporting as "currently active" to this
endpoint forever, which is exactly backwards from what `GET /sla-status`'s
own contract ("every *currently-active* clock") and
`csm-notification-service`'s `Reconcile` (which trusts this list to decide
what still needs tracking) both assume. `CompleteClock` now sets
`is_active = FALSE` alongside `stage = 'ACHIEVED'`, and `ReviseClocks`'
cancellation branch does the same alongside `stage = 'CANCELLED'` —
`BREACHED` is deliberately left `is_active = TRUE` (a clock whose
wall-clock duration ran out without yet being satisfied is not finished —
see `slaEngineOpenStageFilter`'s own doc comment), so this stays additive
to, not a relaxation of, the terminal-stage distinctions this engine
already makes everywhere else. Migration `0218` backfills every
already-terminal `source='CSM'` row this fix's own `UPDATE` statements
never touch (they only fire on a FUTURE `CompleteClock`/`ReviseClocks`
call) — without it, every clock that had already completed before this
shipped would stay stuck reporting "active" forever, including the exact
rows a real, reported false-alert incident traced back to.

**`GET /sla-status/clock-state` is a separate, dedicated endpoint for
checking ONE specific clock's real state — deliberately not a filter on
`GET /sla-status` itself.** Added for `csm-notification-service`'s own
pre-alert verification: a confirmed, reproduced incident had its Redis-held
completion state for a clock (its `alertedTier` cursor) silently fall out
of sync with reality — the Redis write that should have recorded a clock
finishing (on a case closing, or a qualifying comment) can fail with no
retry (see that repo's own `CLAUDE.md`, "ApplyStateEffects") — so a wake
entry scheduled when the clock was first registered could still fire a
breach alert for a clock that had, in truth, already completed cleanly.
An earlier version of this fix tried adding a `workItemId` filter to the
existing active-only `GET /sla-status` instead, and a CodeRabbit review
caught why that's insufficient: an **active-only** list can't tell "this
clock genuinely, cleanly resolved" apart from "this clock was never
registered here at all" (entity-service's own CSM registration is
best-effort, on a different trigger than the Redis side) or "a severity
revision replaced it with a brand new incarnation" — all three look
identical to that caller ("not in the active list" / "some other active row
of this type exists"), and treating either of the latter two as "resolved"
would wrongly suppress a genuine alert. `domain.SLAClockState`
(`Found`/`ID`/`IsActive`/`Stage`/`HasBreached`/`StartedOn`) exists
specifically to make those three distinguishable: `GetClockState` returns
one row for `(workItemID, target)`, **regardless of `is_active`**, with
`Found=false` (every other field zero) when no row exists at all. `StartedOn`
is what lets the caller compare clock *incarnations*, not just clock types,
after a severity revision. (The `source` query param this endpoint used to
also take was removed along with `sla.source` itself — a caller that still
sends one is simply ignored.)

**`slaId`, an optional third parameter, narrows the lookup to one exact
`sla` row instead of this method's own default — the real fix for a former
"known, deliberate limitation" here.** Without it, this method always
picked "whichever row is most recently started" for `(workItemID, target)`
— a real problem once a caller tracks a *specific* clock over time, because
the per-policy registration guard genuinely lets two policies both have a
*open* clock on the same target at once (confirmed live, not theoretical —
see `ActiveClockPolicies`' own doc comment below for the Hosting-case
example, and staging/production both show plenty of real `RESPONSE`/
`RESOLUTION` cases with more than one simultaneously-active policy). A
caller with no row id to disambiguate could have this method's own terminal-
stage answer about one sibling policy wrongly confirmed as "resolved" for a
DIFFERENT, still genuinely due sibling. `csm-notification-service` found
this the hard way: `verifyTierStillDue`'s own terminal-stage check (see that
repo's own `CLAUDE.md`) had to be reordered to close a real production false
alert, and a CodeRabbit review on that fix caught that the reordering could,
in the two-simultaneously-open-policies case, now wrongly suppress a
genuine alert instead. `ID` (this exact row's own primary key, on both
`SLAClockState` and `SLAStatus`) is what that service now remembers — in its
own Redis-held `ClockMeta.SLAID` — and passes back here as `slaId` every
time it re-checks a clock it already tracks, so entity-service's answer is
about THAT specific row, not an ambiguous "whichever one is newest." Passing
`slaId=""` (or omitting it) keeps the original behavior, for a caller that's
discovering entity-service's current policy resolution rather than
re-verifying one it already knows (`ReviseClocks`'s own
`refreshAndReconcileClock` call, deliberately — see that function's own doc
comment there). A `slaId` matching no row for the given `(workItemID,
target)` reports `Found=false`, same as no row existing at all.

**`GetClockState` also resolves `AssigneeName`/`AssigneeEmail`/`TeamEmail`/
`TeamLeadName`** (`work_item`/`account`/`"group"`/`"user"` joins, the exact
same joins/column expressions `SearchActiveSLAStatuses`'s own
`activeSLAStatusFromJoins`/`scanSLAStatus` already use for the identical
fields on `GET /sla-status`) — added once `csm-notification-service`'s SLA
breach email reaction needed them, specifically from this call rather than
a second round trip: that service already calls `GetClockState` once per
tier crossing, right before sending its Chat card, for the stale-alert
suppression check above. Resolving the email fields here too means that
one existing call now serves both purposes, with no second query against
`GET /sla-status`. This is the one deliberate widening of this method's
otherwise narrow scope (see its own doc comment on why it has no
work_item/case/announcement join otherwise) — purely for these four
display-only fields, nothing else case-like is added.

**`GetClockState` also resolves `ProjectOnboardingStatus`/`IsEvaluationAccount`**
(`project`/`project_type` joins, the same ones `SearchActiveSLAStatuses` already
uses for the identical two fields) — added because `csm-notification-service`'s
own SLA breach Chat alert had been routing with these two facts hardcoded to
`false`/`""` ever since `case.created` stopped carrying them, so an
onboarding-stage case's breach alert never reached the Onboarding Chat space
at all, regardless of the project's real `onboarding_status` (the
frustration-detection alert, which gets these facts off its own event
payload instead, never had this gap). `csm-notification-service`'s
`Engine.sendBreachAlert` now reads both straight off this same `GetClockState`
call — see that repo's own `CLAUDE.md`, "SLA breach-alerting engine", and
`internal/chataudience`'s own doc comments for the routing side of this fix
(onboarding now adds the Onboarding Chat audience on top of the case's own
team space, so both the team actually working the case and whoever is
running the onboarding see the alert — unlike an Evaluation Subscription
case, which routes to Evaluation alone).

**`GetClockState` also resolves `OnboardingTeamEmail`, a SEPARATE field from
`TeamEmail`, not a swap of it** — the Customer Onboarding team's own
`group_email` (`team.key = "customer_onboarding_team"`), populated only when
`ProjectOnboardingStatus` is `IN_PROGRESS`/`NOT_STARTED`, `""` otherwise.
`TeamEmail`/`TeamLeadName` always stay the case's real CRE team, completely
unaffected by onboarding status — an earlier version of this fix swapped
them to the onboarding team entirely, which a CodeRabbit review caught
pairing the Customer Onboarding team's lead with the CRE team's own name on
the displayed Chat card/email (`meta.Team`), a real mismatch. By explicit
request, an onboarding-stage case's breach EMAIL should reach BOTH inboxes —
`csm-notification-service`'s `sendBreachEmails` sends to `TeamEmail` and
`OnboardingTeamEmail` together in one email's "to" list, the same two-
audience shape its breach CHAT card now posts to — never one in place of
the other. Matched by `team.key` (UNIQUE), not `team.name` (`team.name`
carries no uniqueness constraint) — same reasoning
`evaluationSubscriptionProjectTypeName`'s own doc comment gives for matching
`project_type` by name instead of id. `slaClockStateOnboardingStatuses`
(`sla_status_repo.go`) mirrors `csm-notification-service`'s own
`chataudience.onboardingStatuses` by hand — keep the two in sync, or the
Chat card and the email end up disagreeing on whether a given case counts
as "onboarding." Every other field this method resolves (`AssigneeName`/
`AssigneeEmail`, and the clock state itself) is unaffected by onboarding
status.

**`SearchActiveSLAStatuses` also resolves `EngagementType`** (`eng.type::TEXT`,
lowercased — `caseLikeJoins`' own `engagement` table, already joined for every
other case-like field here) — added for `csm-notification-service`'s
`Engine.Reconcile`, its startup rebuild of Redis from this bulk endpoint, so a
migration engagement's clock metadata survives a Redis wipe/restart instead
of being rebuilt with `EngagementType` dropped to `""` (a CodeRabbit-caught
follow-up on the fix above: `ClockMeta.EngagementType` also needs a LIVE
refresh path, not just a durable one — see `events.CaseTypeChangedPayload`'s
own new `NewEngagementType` field and `case_type_transfer_service.go`'s
`publishCaseTypeChanged`, which populates it from a fresh `GetCaseByID` the
same way `Product`/`Team` already are, for the event-driven half of this).

**`GET /sla-status` is internal-caller-only** (`slaStatusService.
requireInternalCaller`, mirroring `onboarding_step_service.go`'s own helper
of the same name/reasoning) — `AccessService.ResolveScope`'s scope must be
`Unrestricted` (an `M2MClientIDs` client, or `CSMPortalBackendClientID` with a
matching-domain caller), refused with
`ForbiddenError` otherwise. This is the one Postgres-backed read in this
file that genuinely has no narrower scope to fall back to instead: it
returns every active case's clock — case number, title, product, severity —
in one bulk list with no per-project/per-case filtering of its own, unlike
every other endpoint `AccessService` scopes by project membership. `auth.
Middleware` itself lets an unauthenticated request through by design (see
its own doc comment — enforcement is each endpoint's own job), so without
this check this endpoint would have handed out every active case's SLA data
to any caller able to reach the service at all, token or not — a real gap
this closed, not a hypothetical one.

**`sla` can carry more than one row per `(work_item, target)`** (a policy
reset re-applies the SLA — 662 of ~124,600 pairs, checked live), so the
repository picks the most recently started one per pair (`DISTINCT ON`,
falling back to most recently updated for the rare row with no `start_on`)
rather than an arbitrary one. `businessElapsedPercent` and `hasBreached` are
read straight off the row — `hasBreached` is not re-derived from the
percentage even though the two agree in every row checked so far
(`>= 100%` exactly where `hasBreached` is true): ServiceNow's own verdict is
what should be trusted if that ever changes. The eight display fields
(case number/WSO2 case id/title/type/product/team/priority/state) mirror
`GetCaseByID`'s own product/severity joins exactly, and — unlike the old
design's point-in-time registration snapshot — are read live alongside the
SLA data on every call, so they can't go stale between registration and a
breach firing days later. `team` now resolves via `account.cre_team_id`
joined to `"group"` (added alongside `ProjectOnboardingStatus`/
`IsEvaluationAccount` below — was previously always empty on this data
source, since nothing in this schema resolved a case to a team before this).

**`ProjectOnboardingStatus`/`IsEvaluationAccount` exist purely for
`csm-notification-service`'s own SLA breach-alert Chat-audience routing** —
the same team/onboarding/evaluation facts that service's own
`internal/chataudience.Resolve` uses to route its Chat alerts, per explicit
product direction: only SLA breach and (eventually) a
customer-frustration-detector alert route by real per-team/audience
resolution this way — `case.created`/`case.acknowledged`/
`case.severity_changed` all route to a single fixed
`chataudience.IncidentMonitor` audience instead, with no team detection at
all, and the `incident.*` cards route by assignment group (`INCIDENT_CHAT_SPACES`). `ProjectOnboardingStatus`
is `project.onboarding_status`'s raw enum label (e.g. `"IN_PROGRESS"`), `""`
when the work item has no project or the column is unset.
`IsEvaluationAccount` is true when the project's `project_type` matches the
fixed `evaluationSubscriptionProjectTypeName` ("Evaluation Subscription",
matched by name — see that constant's own doc comment for why not a
hardcoded id). Both are resolved via `LEFT JOIN`s added to
`activeSLAStatusFromJoins` (`account`/`"group"` for `team`,
`project`/`project_type` for the other two) — best-effort display/routing
enrichment, not part of the SLA clock itself; a work item with no
project/account simply reports the zero value for each.

**`AssigneeName`/`AssigneeEmail`/`TeamEmail`/`TeamLeadName` exist purely for
`csm-notification-service`'s own SLA breach-alert EMAIL reaction** (the
assignee/team-group emails sent alongside the existing Chat alert — see that
repo's own `CLAUDE.md`, "SLA breach-alerting engine") — not used by anything
in this service itself. `AssigneeEmail`/`AssigneeName` resolve via a
`LEFT JOIN "user" ae ON ae.id = wi.assigned_to_id`; `TeamEmail` is
`team.group_email` — **not** `"group".group_email`, a real, reported
documentation bug: the two are different, independently-synced values for
the same team, and `team.group_email` is the one other proven code
(`TeamGroupEmails`, `migration_case_report_repo.go`) already relies on.

**`TeamLeadName` does NOT come from `"group".manager_id` — a real, reported
bug in an earlier version of this field, now fixed.** That earlier version
noted (wrongly) that "no dedicated team lead column exists on this schema" —
it does: `team_member.role = 'lead'` on the team whose id is
`account.cre_team_id`, the identical join `EscalationRepository.CaseTeamLeads`
already uses to notify team leads from the escalation ladder
(`escalation_repo.go`). `"group".manager_id` is an unrelated field — for most
teams it's simply unset (manual, staging-only edits aside), and even where
it is set, it does not name the team's actual lead. The fix is a
`LEFT JOIN LATERAL` picking one `team_member` row with `role = 'lead'`
(oldest membership first, `tm.created_on`) per `account.cre_team_id`, then
the usual `LEFT JOIN "user" teamlead` on that row's `user_id` — a team can
genuinely have more than one lead (`team_member.role` has no per-team
uniqueness constraint for `'lead'`, unlike the one-per-team
`'americas_team_lead'` role — see migration `0185`'s own doc comment), so
this field, being a single string, only ever shows one. All four fields are
still best-effort, same posture as `ProjectOnboardingStatus`/
`IsEvaluationAccount` above: a work item with no assignee/account/CRE
team/lead simply reports an empty string for the ones that don't resolve.

### `GET /sla-duration-policy` — now computed from `sla_policy`, not a static table

**The static `sla_duration_policy` reference table (migration `0192`) is
dropped** (`migrations/0261_drop_sla_duration_policy.sql`, written but not
yet applied to any database — it WILL run automatically the next time
`make migrate` runs, per this repo's own "Database migrations" convention
above; see that migration's own doc comment, corrected after a code review
caught it wrongly claiming the opposite) — it was a hand-seeded,
severity→duration reduction of WSO2's published [Enterprise Support
Policy](https://wso2.com/licenses/support-policy/6.0), independent of the
real `sla`/`sla_policy` tables and with no case-type/product/project-type/
account awareness at all. **The endpoint itself is still live** —
`integrations/csm-notification-service`'s `internal/paging` rung-escalation
email fetches it once at startup to display a case's own "response SLA
remaining time," a real, live consumer this was mistakenly assumed to be
dead for briefly before being restored. The wire shape (`domain.
SLADurationPolicyItem`/`SLADurationPolicyResponse`, severity as the same
uppercase English word a `case.*` event's `Priority` carries) is unchanged.

`service.SLADurationPolicyService`/`slaDurationPolicyService.
ListSLADurationPolicy` (`internal-caller-only`, same `RequireInternalCaller`
gate as `GET /sla-status`) now computes its response live, via
`repository.SLAEngineRepository.ListCandidatePolicies` — the same method
`slaPolicyResolver.resolve` uses — rather than reading the dropped table.
For each of the 5 severities × 3 clock targets, `resolveDurationPolicy`
evaluates every active `source='SERVICENOW'` case policy's `start_condition`
(`internal/slacondition`, same `isCasePolicy` classification
`sla_policy_resolver.go` uses), **routed through `slaPolicyConditionText`
first** — the same translation the engine's own resolver applies; this path
used to call `slacondition.Parse` directly on the still-raw, vendor-encoded
text, which never matched on real data at all (a confirmed, reported bug:
this endpoint returned nothing) — against a **synthetic** `CaseFacts`
describing a plain, brand-new case at that severity: `case_type=case`,
`state=OPEN`, `project_type=Subscription` (WSO2's own most common type —
picked so a project-type-gated policy like `"P1 - Workaround (Open
Source)"` can still resolve), `created_on=now` (every real `opened_at`/
`sys_created_on` condition in the table is a `>=` check, so the synthetic
case must be newer than the threshold, not older), and no
account/product/workaround/fix-ETA. This synthetic fact set, combined with
the translator's own Incident/Query severity swap and Hosting-discard
behavior (above), is what excludes every Hosting-family and
product/project-type-mismatched policy, with no separate exclusion list
needed.

**Tie-break when more than one policy matches** (real in the live data —
e.g. a severity-specific resolution policy and a Query-style resolution
policy with no priority condition at all, matching every non-Incident
severity, can both match S4/RESOLUTION): the policy whose **translated**
`start_condition` names the severity explicitly (`"priority=S<n>"`) wins
over one that applies generically — more specific beats more general; the
specificity needle itself is matched against the translated text too (the
raw text never contains this spelling at all — it stores a numeric code).
Still ambiguous after that (none currently are in the real table): lowest
`sla_policy.id` wins deterministically, logged — the same fallback
`slaPolicyResolver.resolve` itself uses. A severity/clock-type pair with no
matching policy at all is simply omitted from the response (no fallback
value), same "no fallback duration" posture the old static table's absent
entry had.

**`events.CommentAddedPayload.IsSupportEngineerResponse`** is the other
half of enabling that: true when a comment is a public comment
(`req.Type == domain.CommentTypeComment`) authored by a user holding
`CSEngineerRole` — computed once per comment and shared by both the
CSM-native SLA engine's own response-clock completion and this new payload
flag, via `case_service.go`'s `isSupportEngineerAuthor` (Postgres,
`UserRepository.GetUserRoles`) — see `CS_ENGINEER_ROLE`'s own `.env.example` doc comment. This lets
`csm-notification-service` complete a case's own response clock the moment
a qualifying reply lands, with no role/identity resolution of its own —
the one signal entity-service is uniquely positioned to compute, since it
owns the role data. `case.created`/`case.status_changed` already carry
everything else that service's own tracking needs (`Priority`/`CreatedAt`,
`NewStatus`), so neither payload needed any change for this.

**The CSM portal's "Recalculate SLA" admin action**
(`SLAStatusService.RequestRecalculation`, `POST /sla-engine/recalculate`) —
for recovering `csm-notification-service`'s own Redis-held SLA tracking
(the 50/75/100% tier wake index that service's own `internal/slaengine`
keeps, nowhere else — see that repo's own CLAUDE.md, "SLA breach-alerting
engine") when it no longer agrees with this service's durable record (e.g.
after a bulk resync of the underlying case data changes which `sla` rows
exist). Scoped to `GET /sla-status`'s own case-like work item types —
incidents have no breach-alerting tracking of any kind in
`csm-notification-service` today (not a gap this action introduces; see
that repo's own CLAUDE.md), so they're deliberately out of scope here too.
Admin-gated the same way `portalBannerService` is, not the way
`skillService`/`rotaAccessService`'s own admin checks are: `RequireInternalCaller`
(reached through the portal BFF, not a bare end-user token) plus trusting
the caller's client id (`CSM_PORTAL_BACKEND_CLIENT_ID`), not a second,
independently-configured `AUTH_ADMIN_ROLES` role list —
`requireCSMPortalBackendCaller` (`sla_status_service.go`), mirroring
`portalBannerService.requireCSMPortalBackendCaller` exactly. This replaced
an `AUTH_ADMIN_ROLES` check that caused a real, reported bug: a genuine
admin, already past csm-portal-backend's own PermAdmin gate on this route,
got a 403 from entity-service whenever its own, separately-configured
`AUTH_ADMIN_ROLES` list didn't happen to include that admin's exact role
name. `SearchActiveSLAStatuses`'s own `admin=true` request is gated the
same way, on the same `SLAStatusService`:
it publishes `events.TypeSLARecalculationRequested` (a fixed `"sla-engine"`
partition key — there is no single case this request is "about") and
returns, carrying no instruction of its own beyond "rebuild everything" —
the actual wipe-and-rebuild logic lives entirely on the consuming side,
since that is where the Redis state and the entity-service client it
rebuilds from already live. A nil `EventPublisherService` (Event Hub
publishing not configured) is a `ServiceUnavailableError`, not a silent
no-op — unlike every other `publishXxx`-style call site in this service,
the entire point of this action is telling the caller whether the request
actually went out.

**`GET /sla-status` itself grew an `admin` query param rather than gaining
a second `/manage` route for this**, since `RequireInternalCaller` already
let any CSM portal caller through with no role check at all (the portal
backend's own OAuth2 client id unlocks `Unrestricted` scope for any
`@wso2.com` caller — see `AccessService.ResolveScope`'s own
`CSMPortalBackendClientID` branch) — a second route gated identically
would not have actually restricted anything a query param on the
original couldn't. `admin=true` additionally requires
`requireCSMPortalBackendCaller` (the caller's client id, not
`AUTH_ADMIN_ROLES` — see "The CSM portal's 'Recalculate SLA' admin action"
above for why); omitting it (every pre-existing caller,
`csm-notification-service`'s own startup reconciliation included) is
byte-identical to before this parameter existed — it only ever narrows
who may ask for the admin view, never widens the plain one. The portal's
admin page sends it to show which clocks are currently running,
typically right after `POST /sla-engine/recalculate`.

**Why this is a published Kafka event rather than a direct call into
`csm-notification-service`**: that service deliberately has no inbound
HTTP surface beyond `GET /health` any more (see that repo's own CLAUDE.md,
"Event-driven notifications" — its last inbound endpoints were removed on
purpose, once the backends started producing to Event Hub directly) —
adding one back just for this one admin action would mean inventing new
inbound auth for a service that has never needed any. Publishing instead
reuses the exact same event-bus path every other cross-service signal in
this file already takes.

## Service offerings and task SLAs

`service_offering` (migration 0045) is Postgres-backed
(`service_offering_repo.go`): `POST /service-offerings/search`. `parent_id` (FK into `service`, migration 0044) maps to
`ServiceOffering.Service`; `SearchServiceOfferingsFilters.ServiceIDs` filters
on it.

`sla`/`sla_policy` (migrations 0047/0048) back `TaskSlaService`
(`task_sla_repo.go`): `POST /task-slas/search`/
`GET /task-slas/{id}`. Both tables are real and populated in the staging
database (66 `sla_policy` rows, 128k+ `sla` rows at the time this was
checked) -- unlike several other recently-added tables in this codebase,
this one could be verified against live data. `sla.stage`/`sla_policy`'s
various enum columns are rendered as space-separated title case
(`"IN_PROGRESS"` -> `"In Progress"`) as a human label, not a raw enum.

**`BusinessTimeLeft`/`BusinessElapsedTime`/`TaskSlaDefinitionDetail.Duration`
are now populated**, via `formatDurationSeconds` (`task_sla_repo.go`),
which renders an `EXTRACT(EPOCH FROM ...)` duration as a compact
human-readable string (e.g. `"9 Days 22 Hours 11 Minutes"`), dropping any
zero-value leading/trailing unit. This was previously left `nil` on the
belief that no rendering format could be confirmed -- but checking the
actual consumer (`apps/csm-portal/webapp`'s `caseSlaMapping.ts`/
`CaseSlaTable.tsx`, `apps/csm-portal/microapp`'s `SlaTab.tsx`) showed it
renders this string as a completely opaque label with no parsing at all
(`` `${value} left}` ``/`` `${value} elapsed}` ``), so any clear
human-readable rendering is safe -- unlike, say, `change_request_repo.go`'s
`calendar_duration`, which stays `nil` because nothing confirms its
consumer treats it the same way. `BusinessElapsedTime`/`BusinessTimeLeft`
map to `sla.business_duration`/`sla.remaining_business_duration`
respectively (confirmed against real rows: `business_duration` tracks
elapsed *business* time so far, matching `business_elapsed_percentage`'s
own existing semantics, and is a real, distinct value from the wall-clock
`sla.duration`/`remaining_actual_duration` columns whenever the policy's
schedule isn't 24x7); `TaskSlaDefinitionDetail.Duration` maps to
`sla_policy.duration` (the SLA policy's own target duration, e.g. `"4
Hours"`, `"15 Minutes"`) -- simply never selected before, not previously
believed unavailable.

**Still left `nil`, now confirmed rather than assumed**:
`ScheduleSource`/`Flow`/`Workflow`/`IsEnableLogging`/`DurationType` on the
definition detail have no backing column anywhere on `sla_policy` (checked
directly against the live schema's full column list, not just the
migration file); `ResetCondition` still has no matching column --
`reset_action` (already mapped to `ResetAction`) is a different concept
from a "reset condition" this field's name implies. `sla_policy` does have
its own `resume_condition` column (distinct from `pause_condition`, which
is mapped to `PauseCondition`), but `TaskSlaDefinitionDetail` has no field
for it at all -- a real, minor gap, left unselected rather than adding a
new response field speculatively.
