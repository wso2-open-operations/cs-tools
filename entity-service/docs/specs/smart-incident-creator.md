# Smart incident creator

One incident for a group of SRE alerts with one root cause: RIA's smart incident creator (its AlertBuffer,
WindowManager, WindowFlusher, IncidentCreator and PromptBuilder), ported into CSM. Part of the smart incident flows
(`smart-incidents.md`, which also holds the naming convention). It needs the alert pipeline (`sre-alerts-v2.md`):
`ALERTING_VERSION` `hybrid` or `v2`.

One incident for a group of alerts with one root cause, raised beside the default flow, which it never changes: every
alert still gets its own incident (or note) from the processor. Code: `service/smart_incident_creator.go`,
`repository/smart_incident_creator_repo.go`, `smartincident/creator_client.go` (the AI client), migrations 0387 (tables), 0388 (the
stored plan, `FAILED`, retention indexes) and 100038 (RLS, internal only). Wired in `server/alert_pipeline.go`,
stopped with the pipeline. Assigning and closing run in two loops, so a slow analysis never holds up assignment.

- **Mode** (`ALERT_SMART_INCIDENT_MODE`): `off` (default) starts nothing; `shadow` (needs `hybrid` or `v2`) closes
  windows, asks the AI and records the groups, raising nothing; `on` (needs `v2`) raises them.
- **Windows.** Every `ALERT_SMART_INCIDENT_POLL_INTERVAL` (default 15s) the creator, under an advisory lock one replica
  holds, puts the alerts of the last two windows that have none into a window of their deployment (the panel's key:
  trimmed, lower-case service and environment), in gateway order. After a stop (a deploy, an outage) it reads from
  two windows before the last assignment instead, at most an hour further back: alerts received in a longer stop are
  never windowed (their default incidents still cover them). A firing alert joins the open window covering its
  time or opens one of `ALERT_SMART_GROUP_WINDOW`; a resolving alert joins only a window that already holds its alert
  type; an alert with no service or environment is never grouped, nor is one of the **Default service**: a service the
  source transform filled in because the alert named none (`managed_services`, `Managed Services`;
  `alertsource/model.IsCatchAllService`, pinned against every source's sample) or the service
  `INCIDENT_DEFAULT_SERVICE_ID` names (looked up once per pass; a failed lookup fails the pass). Unrelated systems
  share those, so they name no deployment; each alert keeps its own incident. They are never assigned, so the
  unassigned-alerts query leaves them out before its batch limit (`SmartAlertExclusions`, the same rules in SQL,
  trimming every character Go's `unicode.IsSpace` counts, as the creator's `strings.TrimSpace` does; `btrim` alone
  trims only spaces); otherwise they would come back every pass and could fill the batch, keeping later alerts out of
  their windows until those left the look-back. A service that is merely unknown to
  the CMDB is still grouped under its own name. A window that opens right after the last one of
  its deployment points to it, and its incident's note names the earlier smart incidents.
- **Alert type = fingerprint** (the processor's identity). A type's last alert decides whether it is still firing.
- **Closing** (30s after `closes_on`, claimed with a 5 min lease, so two replicas never close one window; a
  worker that outlives its lease and is taken over is refused every later write for the window, its plan and groups
  included, `ErrSmartWindowClaimLost`, and stops):
  no firing type = `AUTO_RESOLVED`; one = `SINGLE_ALERT`, no AI call; two or more are sent to
  csm-ai-integration-service (`POST /ai/smart-incidents/analyse`), which groups them by root cause and ranks the
  causes with a confidence (0-100) and evidence alert ids. A group needs two or more firing types: one firing type,
  with or without resolving ones, raises nothing (its default incident covers it). Outcome `CREATED` or `NO_GROUP`.
- **The AI's answer is checked here too** (`smartWindowPlan`): only the window's own alert types are used, each in
  one group; the title becomes one plain line of at most 255 characters (an empty one gets "<service> <env>: N
  alerts"); the other text loses control characters and is capped at 4000; root causes need a description, are
  ranked by their place with a confidence clamped to 0-100, and keep only evidence ids of the window's alerts.
- **Decided once** (`on`): the groups are stored on the window (`plan`) before the first incident is created, so a
  retry raises the same groups under the same tags and never asks the model again.
- **What the AI gets: cleaned fields only**, one row per type: id, ALT number, source, metric, severity, category,
  firing or resolving, first and last received, fire count, plus the window's service and environment. Never the raw
  body, the alert identifier, the gateway's delivery id or any incident data (`client_test.go` pins the 10 keys).
- **AI failure.** A retryable failure (5xx, 429, timeout) releases the window to be tried again (a minute, doubling
  per attempt, at most 30), 3 attempts; then, or at once for a refusal (400, 422, not configured) or more than 50
  types, the window is left to the default flow: it closes `NO_GROUP` with `analysis_status` `FALLBACK` and raises no
  smart incident, since every alert already has its own incident from the processor. (It used to raise one
  "analysis unavailable" incident of every firing type; its resolve cascaded to unrelated incidents. Such incidents
  and stored plans from before still read and raise as they are.) A failure because the service is stopping is neither: the window is given back, claimable at once,
  and the attempt is not counted.
- **Create failure.** A create that fails is tried again on the same wait, against the same attempts; on the
  window's last attempt the window is closed `FAILED` with its error (`last_error`), each group recorded with the
  incident made for it, if any. `last_error` is the latest attempt's: claiming the window clears the one before.
- **The incident** (`on`): `CreateIncident` as the alert processor's caller, subject = the group's title, impact and
  urgency from its worst firing alert (never from the model), category `SECURITY` when an alert says so, else
  `SERVICE_INTERRUPTION`, the window's service (else `INCIDENT_DEFAULT_SERVICE_ID`). Correlation id
  `[smart:<window id>:<group>]`, looked up first, so a retry never raises it twice (the tag is only that key: whether
  an incident is smart is decided by its `smart_incident` row). The creation note lists the
  alerts (linked like the processor's notes) and their incidents, and says when the grouping is AI generated; it
  carries none of the model's text. The AI's title, summary, reasoning and root causes are kept in `smart_incident`
  and shown by the portal.
- **Recorded at once** (`RecordSmartIncidents`): each smart incident is recorded with its members right after its
  create, before its notes, and again when the window closes. So the resolve cascade works from the moment the notes
  promise it, also while a later group's failed create is waiting to be retried. A recorded group keeps its incident: a
  retry that cannot look it up, or finds another with the same tag, never clears or replaces it. The record locks the
  incident the group keeps first: one that already ended (someone resolved it before its members were recorded) resolved
  none of them, so their incidents get no note and stay open. Nor do they when a retry raised another incident than the
  one the group keeps: resolving that one reaches none of them. For the same reason a group whose incident has ended
  takes no member incident it did not have, neither from a retry nor when the window closes: the alert stays a member, but
  an incident the processor linked to it after that resolve stays open on its own instead of being listed under a smart
  incident that is over. The record gives way to a resolve: it waits 300ms at a time for a row that is being updated
  (an incident's or the window's), then lets go of the others and starts over, with no new attempt after 10s
  (`inRecordTx`). Without that, a resolve of a smart incident that is the parent of another one of the window could
  deadlock with it. When the attempts run out nothing of that record is written: the one made before the notes is logged
  and the alerts' incidents get no note; the close leaves the window open under its claim, and once the lease ends it is
  claimed again and closed from its stored plan.
- **Notes on the Activities tabs** (`addNotes`, `on` only): right after the record, the run that raised the smart
  incident adds the analysis as a second internal note on it (summary, reasoning, ranked root causes with confidence
  and evidence alert numbers, marked AI-generated, the model's text HTML-escaped; none for a group with no analysis,
  such as a leftover one), and on each of its alerts' own incidents, once per incident, an internal note naming it and
  saying that resolving it resolves this one (so an alert's incident shows the link in its Activities, not only in
  the Alerts tab's banner). Both go through `UpdateIncident`, so like the processor's attach notes they are
  stored under the system user (the creation note names `smart-incident`). A run that finds the incident by its tag writes none, so a
  retry never repeats them; a note that fails is logged and skipped (the window still closes `CREATED`), so a crash
  between the create and the notes leaves them unwritten. If the group could not be recorded, its alerts' incidents get
  no note (the analysis note is still added), and resolving the smart incident reaches them only once a retry or the
  window's close has recorded it. An alert that joined the window after the plan was stored is not in the
  group: a retry neither names it nor notes its incident. The alerts' incidents are read again after the analysis
  (`refreshIncidents`), so one the processor linked while it ran is in the creation note, gets its note and is recorded
  as a member (`withCurrentIncidents`, for a stored plan too), so it resolves with the smart incident; if that
  read fails, the ones known before it are used.
- **Calls** (`ALERT_SMART_INCIDENT_BY_CALL`: `on` or `off`, `true`/`false` accepted, default off; it replaced
  `ALERT_SMART_INCIDENT_PAGE`, which is no longer read): off, `incident.created` carries `suppressPaging: true`, so
  csm-notification-service posts the Chat card and starts the SLA clocks but places no call and starts no ladder. A
  later priority raise pages as usual. **Deploy csm-notification-service first**: it decodes the payload strictly.
- **Resolving a smart incident resolves its linked incidents**: the open incidents its alerts raised are resolved in
  the same update as its own, through the child-incident cascade (same code, notes and `resolved_with_parent`),
  each with the comment "Resolved with smart incident <number>.". A database without 0387 skips this
  (`to_regclass`). Not mirrored to ServiceNow under dual-write. The portal warns first, naming them.
- **Read API:** `GET /incidents/{id}/smart-incident` (internal only) returns `smartIncident` (the analysis, ranked root
  causes, the grouped alerts with their incidents and states) or `partOf` (the smart incidents an incident's alerts
  were grouped into). `POST /incidents/search` takes `filters.smartOnly` and returns `smart` on each row, both decided
  by a `smart_incident` row naming the incident, never by its correlation id, which any creator can set (PostgreSQL
  data sources; the ServiceNow one refuses `smartOnly`; a database without 0387 reads every incident as not smart).
- **Retention.** Once an hour the creator deletes the alert assignments of windows closed over 30 days ago (only
  assigning and closing read them) and those windows themselves when they raised no incident; a window that raised an
  incident is kept with its groups as that incident's record, so those rows grow with the smart incidents.
- **Not yet:** a firing alert of a type already in an open smart incident, arriving after its window closed, is not
  attached to it (late attach); it opens a new window.
- **Known limits**, each needing a rare order of events:
  - A worker that stalls past its lease between the tag lookup and the create can raise an incident after another worker
    closed the window. Nothing records it, so it is an ordinary incident: not shown as smart, and resolving it resolves
    no other.
  - While a window waits for a retry, an alert's incident linked late can join a smart incident that is still open. A
    resolve dialog opened before that does not name it, and the resolve takes it too.
  - A smart incident resolved before its first record, and still resolved when the window closes, does not get its alerts'
    incidents if it is reopened later: they stay open on their own and are resolved one by one. Reopened before a retry
    or the close records it, it does.

## Files

| Component | Files | Role |
|---|---|---|
| entity-service | `internal/service/smart_incident_creator.go` | windows, closing, the AI call, raising the incidents, retention |
| entity-service | `internal/repository/smart_incident_creator_repo.go` | the creator's storage: assign, claim, close, purge |
| entity-service | `internal/smartincident/creator_client.go` | client of `POST /ai/smart-incidents/analyse` (cleaned fields only) |
| entity-service | `internal/server/alert_pipeline.go` (`newSmartIncidentCreator`) | wiring, started and stopped with the pipeline |
| entity-service | `internal/config/alerting.go` | `ALERT_SMART_INCIDENT_*`, `ALERT_SMART_GROUP_WINDOW` |
| entity-service | `migrations/0387_smart_incident_tables.sql`, `0388_smart_incident_plan_and_retention.sql`, `100038_smart_incident_rls.sql` | tables, stored plan, retention indexes, RLS |
| entity-service, shared | `internal/domain/smart_incident.go`, `service/smart_incident_read_service.go`, `repository/smart_incident_read_repo.go`, `handler/smart_incident_handler.go` | types and the read API (`GET /incidents/{id}/smart-incident`) |
| csm-ai-integration-service | `internal/smartincidents/creator.go`, `internal/handler/smartincidents_creator.go` | the analysis: grouping by root cause, ranked causes, cleaning in and out |
| csm-notification-service | `internal/events/events.go`, `internal/dispatch/dispatch.go`, `internal/paging/engine.go` | `suppressPaging`: card and SLA clocks, no call (a general incident flag, not creator code) |
| csm-portal backend | `internal/handler/sre_alerts.go` (`GetIncidentSmartIncident`), `internal/entity/customer.go` | proxy of the read API |
| csm-portal webapp | `features/csm-operations/api/useSmartIncidents.ts`, `components/SmartIncidentPanel.tsx`, `components/SmartIncidentCascadeWarning.tsx`, `utils/smartIncidents.ts` | the incident page's panel and the resolve warning |

Tests sit beside each file (`*_test.go`, `*.test.tsx`). End to end with the real model: scenarios S16 (group), S17 (recover),
S18 (continue) and S19 (the Default service is never grouped) (`internal/server/alert_e2e_smart_test.go`, `scripts/csm-compose/alert-e2e.sh smart`, see `sre-alerts-v2-e2e.md`).

## Deploying it

Each hop holds only its own credential. The model key and base URL (`ANTHROPIC_API_KEY`, `CLAUDE_BASE_URL`) are set on
csm-ai-integration-service, and on nothing else; behind an Agent Manager AI gateway also `CLAUDE_API_KEY_HEADER` (the
header its provider's Security tab names, `API-Key` by default), or every call is a 401. entity-service needs the AI service's URL
(`ALERT_SMART_INCIDENT_AI_URL`) and, through the Choreo connection to it, `_TOKEN_URL`, `_CLIENT_ID` and
`_CLIENT_SECRET`; `ALERTING_VERSION=v2`; migrations 0387, 0388 and 100038; then `ALERT_SMART_INCIDENT_MODE=on`.
Deploy an AI service build that has `POST /ai/smart-incidents/analyse` first: against one without it every window
fails its analysis (404, permanent) and falls back at once, so each window of two or more firing types raises one smart
incident of all of them with no AI grouping or root causes (`analysis_status` `FALLBACK`).
