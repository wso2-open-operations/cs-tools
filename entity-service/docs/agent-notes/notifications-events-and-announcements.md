# Notifications, events, announcements and banners

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Case emails say who is a project contact (`customerRecipients`)

The five `case.*` email events (created, comment added, status changed, assigned, severity changed) carry `customerRecipients`, the part of `recipients` who get the customer-portal link: the case's watchers who are contacts of its project in state `REGISTERED`, `INVITED` or `RE-INVITED` (so an external user is never sent the CSM link; a `DEACTIVATED` contact or one with no state is not a contact, and an external watcher who is neither is left off the watch list, by `fetchCaseWatchers` and again by the pre-send `caseEventWatchList`, which keeps the same three states; `WatchListUser.IsProjectContact`, read by `fetchCaseWatchers` through `account_contact.user_id`), whatever their user type, so an internal user added as a contact is treated as a customer. A default watcher is never one (the five stakeholders and the onboarding owner, even when also a contact), nor is the case's assigned engineer (`withAssignedEngineer`: an internal user who is both gets the CSM link, since work notes exist only there; a customer project's engineer is not a contact, so nothing changes), nobody is one on an internal case (`work_item.is_internal`, hidden from the customer portal, so a customer link could not open it), and for an announcement every recipient resolved from the project's contacts is. Always sent (`caseCustomerRecipients`, never nil): `[]` means nobody is a contact. csm-notification-service sends them the customer link and everyone else the CSM link; a consumer without the field classifies by role. The events also carry `recipientUserIds` (lowercased email to user id, from the watch list, stakeholders included), which the consumer logs instead of addresses. Deploy csm-notification-service first, it decodes strictly.

## Announcements never name their author

An announcement's own `createdBy` is `domain.SystemUserReference()` (`email: "system"`, `name: "System"`) on
`GET /cases/{id}`, case search and the registry rows. The real creator stays in `work_item.created_by`.

Comments show their real author, except an announcement update the CSM portal fans out to each case. That one
sends `asSystem: true` on `POST /cases/{id}/comments`. It is honoured only for the CSM portal backend
(`CSM_PORTAL_BACKEND_CLIENT_ID`) and only on an announcement; otherwise it is ignored (the ServiceNow data
source ignores it too: announcement requests have no ServiceNow equivalent). The stored `created_by`
is then `system` (the poster stays in `announcement_request_updates`) and the create response says `system`
too. Reads map it with
`domain.NewAuthorReference`. Comments fanned out before this keep their real author.

## Event Hub publishing

_The rest of this section lives in another file: the case and incident publishers, their payloads and the deployment order requirements are in [membership-registration.md](membership-registration.md), from the paragraph that begins "Publishers (all best-effort and logged on failure"._

`internal/eventbus` (a minimal Kafka producer for Azure Event Hub's
Kafka-compatible endpoint, `EVENT_HUB_BROKER`/`EVENT_HUB_CONNECTION_STRING`/
`EVENT_HUB_TOPIC`) and `internal/events` (`Envelope{Type, EntityID, Payload}`,
the wire shape `csm-notification-service` consumes) are ported from
`apps/csm-portal/backend`'s own copies of the same packages — that backend's
`internal/eventbus`/`internal/events` predate these and remain in place; the
two are kept in sync by hand, same as `csm-notification-service`'s own copy.

`service.EventPublisherService` (`internal/service/event_publisher_service.go`)
wraps a `kafkaProducer` (satisfied by `*eventbus.Producer`) and publishes a
domain event via `Publish(ctx, eventType, entityID, payload)`, keyed by
`entityID` so every event about the same case/incident stays ordered on the
same partition. The case/incident producers set `BatchTimeout: eventbus.PromptBatchTimeout`
(5 ms): `Publish` is synchronous and sits inside requests and the alert processor's decisions, and
kafka-go's default would hold each lone record for a second. If Event Hub doesn't acknowledge the publish, it durably
records the failure via `EventPublishFailureService.CreateEventPublishFailure`
— called directly, in-process, unlike `apps/csm-portal/backend`'s own
`eventpublisher.Publisher`, which has to reach this same table over HTTP
(`POST /event-publish-failures`) since it lives in a different service.

**Wired in**: `NewEventPublisherService` is constructed in
`internal/server/routes.go` (not `cmd/api/main.go` — `NewRouter` owns the
whole dependency graph; see "Adding a new entity" below), gated on
`cfg.EventHubBroker != "" && cfg.EventPublishingEnabled` — the same
optional-wiring convention `apps/csm-portal/backend/cmd/server/main.go`
used to use for its own now-removed Event Hub pipeline, but keyed on Event
Hub config specifically, not `cfg.DataSource`: publishing is a distinct
concern from which backend serves reads. `EventPublishingEnabled` is a
second, independent kill switch on top of `EventHubBroker` — it defaults to
`false` (`EVENT_PUBLISHING_ENABLED` must be exactly `"true"`), so an
environment can have Event Hub fully configured and still publish nothing
until this is explicitly turned on; every publisher call site already
handles `eventPublisher == nil` as a no-op, so this required no changes
anywhere except `config.go`/`routes.go` themselves. `Config.Validate`
rejects a partial Event Hub configuration (e.g. `EVENT_HUB_BROKER` set but
`EVENT_HUB_CONNECTION_STRING`/`EVENT_HUB_TOPIC` empty) at startup — all
three must be set together or not at all, since `NewRouter`'s gate only
checks `EventHubBroker`, and constructing `EventPublisherService` with a
missing connection string or topic would make every publish attempt fail
silently while the deployment otherwise looks healthy;
`EventPublishingEnabled` isn't part of that all-or-nothing group — it's
just a bool, either `"true"` or not. `NewRouter` returns the constructed
`EventPublisherService` (nil if unconfigured) alongside the `http.Handler`,
threaded through `server.New` to `cmd/api/main.go`, which calls `Close()` on
it during shutdown, after `srv.Shutdown`.

## SRE alert pipeline (v2)

Turns SRE alerts from the alerting gateways' queues into incidents, in `hybrid` (shadow) or `v2` (live); off in `v1`.
Design, decisions, limits and phase 2: `docs/specs/sre-alerts-v2.md`. Wired in `server/alert_pipeline.go`, started
from `routes.go` after the incident service is fully built, and stopped first in `closePublishers`.

- **Consumer** (`service/alert_consumer.go`; adapters `internal/alertqueue/servicebus`, `internal/alertqueue/sqs`).
  Receivers long-poll every configured queue; a free worker takes a priority message before a standard one. Intake
  is bounded by 2 × `ALERT_CONSUMER_CONCURRENCY` tokens; with queues in both tiers each tier has its own half
  (`alertIntakeTokens`), so a standard long poll on an empty queue never holds the capacity a priority message needs.
  An SQS receive has a deadline (`receiveTimeout`, the 20 s poll plus 20 s), so a stalled connection gives its tokens
  back. A held message's lock (Service Bus) or visibility (SQS) is renewed every 20 s until it is settled. An alert's
  `gateway_received_on` is the gateway's `received_at` property, else when the queue accepted the message, else now: it
  survives a redelivery, so a fire whose first store failed still sorts before a resolve stored meanwhile. The `source` message
  property picks the transform in `internal/alertsource` (a copy of alert-ingestion's, kept in step until v1 is
  retired). AWS handles CloudWatch alarms only: an AWS Budgets notification is plain-text SNS and takes the
  `SNS Message Parse Error` fallback, identified by its SNS `MessageId` (else its topic) so notifications from different
  accounts or budgets never share an incident. Every alert a transform returns carries the request body as `raw_payload` (`model.Alert.RawPayload`, set by
  the registry; it replaced `description`), and every alert's row keeps it, byte for byte, in `raw_body`. A message
  with no source, an unknown source, a body the transform refuses or no alerts stores nothing and is dead-lettered
  with the reason (`domain.AlertError*`). The worker then has the processor decide each stored alert, in message order,
  in the same goroutine (`decideThenComplete`, `AlertDecider`): there is no Event Hub between them. The message is
  completed only after its alerts commit **and** are decided; a crash, a database outage or a decision that keeps
  failing leaves it to be delivered again. A decision that fails for a reason a retry can fix is retried while the
  message is held (`alertDecideRetryDelays`: 8 attempts, 5 s doubling to 5 min, about ten minutes, its lock renewed,
  so an outage that long uses no delivery; a shutdown ends the waits), then the message is given back. The gateway's `delivery_id` message property (its id for the request:
  `azure-apim:<request id>` from the Azure gateway, the same request id as the message id) is stored on every alert of
  the message, and is how a redelivery is recognised: `StoreAlerts` takes a transaction lock on it and, when the
  delivery id already has alerts, stores nothing and returns them, so the redelivery decides them again (the processor
  skips those already linked). It is used only as sent: one that is empty, longer than 255 characters, would be cleaned
  (NUL, invalid UTF-8) or has a `/` gives way to the queue's own identity for the message, `<queue>/<message id>`
  (`storeKey`; `queue-message-sha256/<hex>` when too long for the column), which its redeliveries keep too. Every queue
  key has a `/` and no gateway key does, so the two never match. Deciding does
  not share the store's 30 s deadline: each decision has its own 60 s timeout. After 3 messages in a row whose
  store or decisions failed the breaker (`alertDecideBreaker`) pauses every receiver, 1 s doubling to 30 s, so a database or
  CSM outage keeps messages in the queues instead of using up their delivery count; a message decided in full closes it. A failed store is retried while the message is held (0.5 s, 1 s, 2 s, `alertStoreRetryDelays`), so a
  database blip costs no delivery; a refusal is not retried, and the message is dead-lettered (`StoreRefused`). Stored
  text is cleaned of NUL characters and invalid UTF-8 (`storableAlert`; the raw body is taken as received), so one
  bad field cannot make the database refuse a whole batch; each field is also cut to its column's length, and the
  fields alert has no column for (`assignment_group`, `source_topic`, `source_account`) are left out.
- **Store** (`repository/alert_repo.go`, migrations 0306, 0308, 0309, 0315, 0316, 0317, 100029). The table is `alert`; it is
  internal only (RLS); every reader and writer uses the system identity. It holds the alert alone: `id` (a UUID the
  table generates), its ALT `number` (from `alert_seq`), `tier` (`priority` or `standard`), the fields `source`,
  `service`, `environment`, `metric_name`, `severity`, `category` and `alert_identifier` (the source's own id for the
  alert, the canonical alert's `unique_identifier`; each field NULL when the source sent none, read back as empty, so
  the fingerprint is unchanged), `raw_body`, `gateway_received_on`, `created_on`, `incident_id` and `delivery_id`.
  0317 renamed `unique_identifier` and `received_on` to these names and dropped `description`, which the pipeline
  never wrote. The alert API names it `alertIdentifier` and keeps `receivedOn` for `gateway_received_on`, and returns
  `deliveryId`; the portal labels the time "Gateway received". No pipeline state is kept on the row: 0316 drops the outbox, claim, decision,
  error-row and note columns 0315 had added, and `assignment_group`, after deleting the error rows and copying each
  message's body onto all its alerts. It refuses to run while the old build has unfinished work there (undecided
  alerts, or attached alerts waiting for their rolled-up note): run the old build until it is done, or
  `SET app.alert_trim_discard_pending = 'true'` in the session to drop it knowingly.
- **Processor** (`service/alert_processor.go`, rules in `alert_incident_rules.go`, `repository/alert_processor_repo.go`,
  migrations 0309, 0310, 0316). Called by the consumer's worker (`Decide`) with each alert as its columns hold it.
  Under `pg_advisory_xact_lock` on the fingerprint (computed from the alert's fields), the alert's row is locked
  (`AlertToDecide`, which also gives its tier and `gateway_received_on`); an alert already linked to an incident (its message
  delivered again) is skipped, so it is decided once. Then:
  1. an open incident (NEW, IN_PROGRESS, ON_HOLD) tagged `[fp:<12>:`, within `ALERT_PROCESSOR_MAX_INCIDENT_AGE` for a
     firing alert and at any age for a resolving one (so an incident always gets its recovery), takes
     the alert (ATTACHED), with a work note of its own: alert-core's `BuildWorkNote` text word for word ("Duplicate
     alert received." for a firing alert, "OK alert received." for a resolving one), through
     `UpdateIncident{WorkNotes}` (the system actor);
  2. a resolving alert (OK, Clear) with none raises nothing (IGNORED);
  3. so does a firing alert when a resolving alert with the same fingerprint fields (a NULL column matching an empty
     field) was received after it (IGNORED, `alert_identity_received_idx`): the resolve was decided first;
  4. otherwise `CreateIncident` (alert-core's request mapping, correlation id `[fp:<12>:<ms>]`, looked up first so a
     lost create is found, not repeated), with a short creation note ("New alert received.", the alert, metric and
     source). When an incident of the fingerprint was resolved or closed within `ALERT_RELATED_INCIDENT_WINDOW`
     (`resolved_on`, set on entering RESOLVED), the new one gets it as `parentIncidentId` (RELATED), like related
     cases; the resolved one is never reopened or changed. Else CREATED.

  The alert is linked to its incident (`incident_id`) in the same transaction; the decision itself is only logged.
  Every alert work note links its alert id to its portal page, `<CSM_PORTAL_BASE_URL>/operations/alerts/<id>`, or
  `/operations/alerts/<id>` when that is unset (it opens from the portal's own incident page) — except under
  `DATA_SOURCE=postgres-servicenow-dual-write`, where the note is mirrored to ServiceNow and an unset URL leaves the
  id as text (`RelativeAlertLinks`). Before anything else, a create of this alert that reached CSM on an earlier
  attempt is found by the alert's own tag and linked, so it is never noted as a repeat of itself; the alerts of one
  message share that tag, so an incident that already has an alert linked counts as another alert's (`IncidentHasAlerts`). A note that fails for a
  reason a retry can fix rolls the attach back; a note the incident refuses (gone, invalid) is dropped and the alert
  stays attached. `hybrid` logs `WOULD_CREATE` / `WOULD_ATTACH` / `WOULD_RELATE` / `WOULD_IGNORE` ("alert shadowed")
  and raises, notes and links nothing. An error a retry can fix (the database or CSM unreachable) is returned to the
  consumer, which retries and then gives the queue message back (see above); an alert that is not stored, or a create
  refused as invalid, is logged at ERROR and not retried. No mute rules yet.
- **Not audited.** 0315 excludes `alert` from the audit log.
- **Smart incidents** (`service/smart_incident_creator.go`, migrations 0387, 0388 and 100038, off unless
  `ALERT_SMART_INCIDENT_MODE`): beside the processor, never changing it. Alerts of one deployment are windowed
  (`ALERT_SMART_GROUP_WINDOW`), except those of the Default service (a source's fill-in for no service, or
  `INCIDENT_DEFAULT_SERVICE_ID`'s service); a closed window with two or more firing alert types (fingerprints) is grouped by root
  cause by csm-ai-integration-service (cleaned fields only) and each group of two or more types gets one incident
  (`[smart:<window>:<group>]`), calls only with `ALERT_SMART_INCIDENT_BY_CALL`. The run that raises it records it with
  its alerts' incidents (`RecordSmartIncidents`, so resolving it already works while the window waits for a retry; if that
  record fails, those incidents get no note, and resolving it reaches them only once a retry or the window's close has
  recorded it; a recorded group keeps its incident whatever a retry brings, and takes no new member incident once that one
  has ended), then
  adds the analysis as a second internal note on it and a note naming it on each of those incidents (`addNotes`; a
  retry that finds it by its tag adds none). Every write for a claimed window names its claim (`ClaimedUntil`), so a worker
  past its lease cannot overwrite the one that took over (`ErrSmartWindowClaimLost`). Resolving it resolves the open incidents its alerts raised
  (`cascadeChildIncidentResolution`). Read with `GET /incidents/{id}/smart-incident`; listed with
  `filters.smartOnly`, both from its `smart_incident` row. The groups are stored before the first create, so a retry
  raises the same ones; old windows are purged hourly (30 days). Details: `docs/specs/smart-incident-creator.md`; the
  flows and their naming convention (`smart_incident_<flow>` in every layer): `docs/specs/smart-incidents.md`.
- **Deployment panel** (`GET /incidents/{id}/deployment-alerts`, `SreAlertRepository.DeploymentAlerts`): other alerts of
  the incident's first alert's service and environment (lower case, trimmed) within `ALERT_SMART_GROUP_WINDOW` of it.
  Read only; the deployment key is computed in that query alone. See `docs/specs/sre-alerts-v2.md`.

Tests: `alert_consumer_test.go` (decide before complete, retries, redelivery, dead-lettering, the breaker),
`alert_processor_test.go` (service, fakes),
`internal/alertqueue/*/queue_test.go`, `internal/alertsource/...` (the ported transform tests),
`config/alerting_test.go`, and against real Postgres (skipped without `ENTITY_TEST_DATABASE_URL`; run as a role
without BYPASSRLS so the RLS test runs) `alert_repo_integration_test.go`, `alert_processor_repo_integration_test.go` and
`sre_alert_deployment_integration_test.go` (the deployment panel).

**End to end, before staging:** `scripts/csm-compose/alert-e2e.sh` runs the automated suite in
`internal/server/alert_e2e_harness_test.go` (S1-S15, and S16-S19 for smart incidents with the real model, `alert-e2e.sh smart`; narrated step by step; `alert-e2e.sh demo` lists the narrated smart incident demos D1-D7 by number and runs the one picked (Enter repeats the last one), wired to the local portal and a Chat space; `alert-e2e.sh demo-dev` does the same against dev, through its alert API, after `ALERT_E2E_DEV_CONFIRM=yes`, D5 excepted; their order is `demoScenarios`, which the script's `DEMOS` must match; how to present one: `docs/specs/smart-incident-demo-runbook.md`) through the three flow diagrams: alerts are
POSTed to the Alert Edge (locally a stand-in, `alert_e2e_edge_test.go`, since the real edge is Cloudflare and gateway
configuration outside cs-tools), queued, stored by the consumer and decided by the processor up to the incident. It runs
locally (`postgres` from the base stack, LocalStack SQS, the Service Bus emulator with `ACCEPT_EULA=Y`, this build as
`alert-entity-service`), in CI (`ci`, the "SRE Alerts v2 End to End" workflow, on demand, with a database built from
every migration) or against the dev environment (`dev`, its own edge via `ALERT_E2E_EDGE_URL`, queues and database, safe
scenarios only, after `ALERT_E2E_DEV_CONFIRM=yes`). `alert-e2e.sh observe` sends nothing: it traces the real alerts
an environment received, each to its incident, from the database alone. Scenarios,
settings and what is not covered: `docs/specs/sre-alerts-v2-e2e.md`. A new behaviour of the pipeline gets a scenario
there.

## Service request events (`sr.*`)

`SRNoticeService` (`internal/service/sr_notice_service.go`) ports ServiceNow's
"SR New Request - Acknowledge & Chat Alert" flow (discovery scripts 73/74) and
publishes three events to the operations topic (`SRE_EVENT_HUB_TOPIC`,
sre-events), not the case topic: SRs belong to SRE. Types and payloads are in
`internal/events/service_request.go`; csm-notification-service turns them into
Chat cards in the SR's SRE-team space.

- `sr.created`: every SR created
  (`caseService.CreateCase`).
  **An SR created from a GitHub issue** (`githubSyncService`; numbered natively -- CS number and
  `<KEY>-<n>` id -- when the repository maps to a project, `SR-GH-` series otherwise) gets the same `OnCreated` -- assignment, acknowledgement and
  `sr.created` -- (`WithGithubSRNotices`, routes.go): it exists
  only in Postgres, so no ServiceNow flow ever announces it. Only a new record;
  a delivery that finds the issue's record already there announces nothing.
- `sr.acknowledged`: when the SR's account SRE team is in
  `SR_ALERT_SRE_TEAM_IDS`, the SR is first assigned to that team, then gets
  ServiceNow's acknowledgement comment (word for word) and is moved to OPEN --
  a no-op for a native SR, which is created OPEN. The comment is written
  straight to the table, so no `case.comment_added` fires: the flow saves with
  `setWorkflow(false)`. ServiceNow acknowledges only when its card was sent;
  here the gate is the team being listed (product decision, 2026-10-07).
- `sr.comment_added`: every comment or work note on an SR, from
  `createCaseCommentAs`, independent of
  `case.comment_added`'s recipient gate. Carries the author and the SR's tags;
  the consumer decides the devops-sm customer-comment alert.

Every `sr.*` payload carries the account's SRE team as `sreTeamId`/`sreTeamName`
(the `"group"`) and `sreTeamKey` (`team.key` of the team whose id is that group's
id, e.g. `apollo_sre_group`): the consumer's `SRE_EVENTS_WEBHOOK` key for the
team's SR and customer-comments Chat spaces. Deploy csm-notification-service
before entity-service sends `sreTeamKey`: it decodes `sr.*` payloads strictly.

Wired in `routes.go` only when there is an SRE topic and a publisher: the
acknowledgement must never be posted with no card announcing the SR.

## Allocation events (`POST /customer-engagements/allocation-events`)

Ports ServiceNow `processAllocationEvent` for allocation-app events, in one transaction, exactly as ServiceNow does: allocation types 76/83 find or create the Firefighting engagement by engagement id; every other type finds by line item only, or skips. Internal clients only. A skip answers 200 with a `reason`; only 5xx is retryable. Migration 0187's unique indexes back the `ON CONFLICT` upserts that make repeats safe. Stages and tasks are not ported. Stop csm-sync's `u_customer_engagement*` jobs before turning the flag on: their `delete_sync` removes rows written here.

## Portal banners: admin-gated on the caller's client id, not `AUTH_ADMIN_ROLES`

`PortalBannerService` (`internal/service/portal_banner_service.go`) is the one
admin-gated feature in this service that does **not** check
`holdsAnyRole(id.Roles, cfg.AuthAdminRoles)` the way its siblings (rota
access, SLA status's `admin=true`, skills, schedule admin) do. Its own
`requireCSMPortalBackendCaller` instead checks `id.ClientID ==
cfg.CSMPortalBackendClientID` directly — the same config value
`AccessService.ResolveScope` already uses to grant `Unrestricted` scope for a
`@<CSM_PORTAL_USER_DOMAIN>` caller, read here a second time for a narrower
purpose. **Deliberate, reported-live decision**: `AUTH_ADMIN_ROLES` has to be
configured identically in two separately-deployed services (csm-portal-backend
and this one) for the two to agree on who is an admin, and nothing in code
enforces that — a real admin was rejected here (403 "only a CSM admin can
change banners") because this service's own copy of `AUTH_ADMIN_ROLES` was
unset while csm-portal-backend's was correctly configured, even though
csm-portal-backend's own `PermAdmin` gate on this exact route (and the
webapp's identical frontend gate) had already recognized the caller as an
admin. Since every real "is this person an admin" decision for banners
already happens exactly once, in csm-portal-backend's `PermAdmin` check
before it ever proxies the request here, re-deriving the same answer from a
second, independently-configured role list added nothing but a second place
for the two services to silently disagree. Trusting the caller's client id
instead means there is only one admin check left for banners, and it lives
in the one service that actually resolves it from the live, normalized
`GET /users/me` role list the frontend also trusts — not a stale or
differently-shaped copy. This is narrower than csm-portal-backend's own
`AUTH_ADMIN_ROLES`-based `PermAdmin` gate being wrong in general: it only
removes the second, redundant check here, for this one feature, by explicit
decision — the other `AUTH_ADMIN_ROLES`-gated features above were not
touched, since each of them is reachable by more than just csm-portal-backend
(or is reasoned about independently) and a blanket switch away from
`AUTH_ADMIN_ROLES` was never the ask.

## Announcement requests

`announcement_requests` (migration `0042`, `internal/domain/announcement_request.go`'s
`AnnouncementRequest`, `internal/repository/announcement_request_repo.go`,
`internal/service/announcement_request_service.go`) is durable state for an
announcement that hasn't been published yet — `draft -> pending_approval ->
approved -> published`. Like `event_publish_failures`/`scheduled_task_run`, it has no
ServiceNow equivalent. It exists purely to let the CSM portal remember an
announcement is mid-flight while the real approval decision happens over
email, entirely outside this service — there is no approver role, no email
sending, and no preview-rendering component here. The dry-run case the
caller's own mechanism already creates (a real case in a test project) *is*
the preview the approver reviews; this service just records that one
happened (`dryRunCaseId`/`dryRunAt`/`dryRunBy`) and refuses `Submit` until it
has (see `AnnouncementRequestService.Submit`'s own doc comment) — submitting
for approval without one would send an approval request for content nobody
has actually seen rendered.

`audienceDefinition` is an opaque JSON blob (whichever shape the caller's own
create form builds) that this service never interprets, so a draft can be
re-opened and re-edited without re-deriving anything. `resolvedProjectIds` is
a *different* field: the actual resolved project id list, frozen by the
caller (with whatever exclusions it applies — see `AnnouncementHandler`'s
`injectExcludeProjectKeys` in `csm-portal-backend`) at the moment of
`Submit`, never re-resolved later. That's a deliberate choice: the frozen
snapshot is what the dry-run link and the approval email actually describe,
so `Publish` must send to exactly that list, not to whatever "all customer
projects" happens to resolve to by the time someone gets around to
publishing.

**Editing behaves differently depending on the row's current state — this is
the one piece of real business logic here, not just CRUD.** `Update` (backing
`PATCH /announcement-requests/{id}`) branches on the row's current state,
fetched fresh immediately before deciding what to do:
- `draft` → a plain field update, no state change.
- `pending_approval` → the same field update, but reverts to `draft` as one
  atomic side effect, clearing the frozen `resolvedProjectIds` snapshot and
  the dry-run record. The content is out for real review over email at this
  point, so a silent change under the reviewer isn't safe, and the old dry
  run no longer describes whatever's about to be re-submitted.
- `approved` → subject/description/`isSecurityAnnouncement` may still be
  updated in place with **no** state change and **no** audience change (an
  audience-change attempt here is rejected outright) — a human has already
  said yes over email, so this is a deliberate, explicitly-accepted
  trade-off: a post-approval edit is not re-verified against a fresh dry run
  before `Publish` sends whatever's currently there.
- `published` → rejected outright; nothing about a published request is
  editable through this entity again.

**Every state-transition write is atomically conditioned on the state (and,
for `Submit`, the dry-run precondition) it requires, inside the `UPDATE`'s
own `WHERE` clause — not just checked beforehand in the service layer.** A
service-layer "fetch current state, validate, then write" sequence is not
atomic against two concurrent transitions on the same row (e.g. one caller's
`Submit` racing another's `RecordDryRun`-clearing `RevertToDraft`); without
the state repeated in the `WHERE` clause itself, the slower writer would
silently apply its own stale-precondition write after the faster one already
moved the row on. Every mutating repository method (`Update`, `RecordDryRun`,
`Submit`, `Approve`, `RevertToDraft`, `MarkPublished`) follows this shape;
`announcementRequestRepo.onConflictOrNotFound` is what a 0-row `UPDATE ...
RETURNING` turns into — a `ConflictError` if the row still exists (the
precondition changed underneath the caller, a real race) or the propagated
`NotFoundError` if it doesn't (checked via one extra `Get`, only on this rare
path, so the common case stays a single round trip).

**`POST /announcement-requests/search` filters by state two ways, and they are
mutually exclusive.** `state` (one value) is the original field; `states` (a
list) matches a request in *any* of the listed states and returns them as one
merged list — ordered newest-first and paginated as a whole, so `total`/`hasMore`
describe the merged result rather than one state. The repository query is
`state = ANY($4::text[])` against a nil-when-empty `text[]`, so an omitted or
empty `states` means "no state filter," never "match nothing." `Search` rejects
`state` + `states` together (judged by the field being *sent*, so an explicit
`"states": []` alongside `state` is rejected too), any state outside the four
lifecycle values, and `readyForScheduledPublish` combined with either (that flag is the
`csm-scheduled-tasks` cron's own "approved and due" query and ignores state
filters by design). `state` is deliberately kept rather than folded into
`states`: the registry's published-requests lookup and the cron both send it,
and the handler's `decodeRequest` rejects unknown JSON fields, so a client that
sends only `state` (as the CSM portal's Requests tab does for a one-state
selection) keeps working against a build that predates `states`.

This service never creates the real per-project cases itself — `MarkPublished`
only records that publishing happened, by whom, and when. The actual fan-out
(`POST /cases` per project) is, and remains, the caller's own job, unchanged
from before this entity existed; there is deliberately no persisted
per-project delivery ledger here either — that belongs to a future batch
entity, not this one.

## POST /announcements/registry/rows: the grouped registry, paged in SQL

The CSM announcement registry shows one row per published announcement request (a "batch") plus
one row per announcement case no published request lists. `POST /announcements/registry/cases`
returns every matching case so the portal backend can group them itself, which needs a row cap
(`maxAnnouncementRegistryRows`, 10,000): with no filter the default view exceeds it and the read
fails with a 400. `POST /announcements/registry/rows` does the grouping, ordering and pagination
in one SQL statement instead, so **no cap applies**, and the registry list should read it.
The cases route is unchanged and stays for callers that still want the flat case list.

Internal callers only (`internalOnly` on the route plus `RequireInternalCaller` in the service),
and read through `repository.Scoped` like the cases
route. Request: the `POST /cases/search` body; `type` is forced to announcement, `anyOf` is
rejected, `pagination` applies to the grouped rows (`normalizePagination`: default 20, max 50).
Response: `{rows, total, limit, offset, hasMore}`; `total` counts rows, not cases.

Rules the query implements (all in `announcement_registry_repo.go`):

- A case belongs to a batch when its id is in `published_case_ids` (JSONB array of id strings) of
  an `announcement_requests` row with state `published`. One batch row per request, however many
  of its cases match the filters. Elements that are not UUIDs are ignored (the cast sits inside a
  `CASE`, so one bad element never fails the query).
- A case listed by two published requests belongs to the **oldest** (`created_on`, then the
  greater `id`): the owner the previous client-side grouping ended with. It never appears twice.
- Row order equals the previous walk over cases in `updated_on DESC NULLS LAST, id` order, with a
  group placed at its first matching case: groups are keyed by owner and ordered by that first
  case's `(updated_on, id)`.
- A batch lists **all** of its request's `published_case_ids`, in that order, independent of the
  filters (filters choose which rows appear, never which members a row shows). Members are
  resolved for the returned page only; ids with no visible announcement case are skipped.
- Batch fields come from the request (creator email, else creator id; the request's timestamps;
  `resolved_project_count`, else the number of published ids; security flag from
  `announcement_type`). Case rows carry the case's own fields with the state lower-cased.
- The total comes from the same statement (a `tot` CTE left-joined to the page), so an empty page, from an offset past the end or a search with no hits, still returns one row that carries the total and no extra query runs. `hasMore` is never true for an empty page.
- The repository refuses any scope that is not `Unrestricted` with a `ForbiddenError`, in addition to the service and route checks.

Cost: the statement reads every matching case and every published request's id list once, so it
is linear in announcements plus published members and does not depend on the offset. Measured on
75,000 announcement cases and 1,200 published requests of 50 members (16,200 rows), as a role
without BYPASSRLS and `work_mem` at 4 MB, it takes about 210 ms for page 0 and for deep or past-the-end
offsets alike. The `OFFSET 0` inside the `owners` lateral subquery is a deliberate planner fence: it makes
the strict UUID check (regex plus cast) run once per published id instead of for the filter and again for
the sort key (about 310 ms before). The strict regex stays on purpose: `pg_input_is_valid` would also
accept braced and hyphen-less ids and change which cases group. No index is needed or added: what is
left is the sort over the unnested member ids, which no index on these tables avoids.

Tests: `announcement_registry_rows_integration_test.go` (needs
`ANNOUNCEMENT_VISIBILITY_TEST_DSN`, skipped without it) ports the old client-side grouping as an
oracle and requires identical rows, order, total and members across filters and pages, plus the
member rule, the two-owners rule, a 12,500-announcement volume case, an empty-page total check and the 403. Assertions are scoped to
the tests' own seeded projects, so they hold on a database that already holds other announcements
(only the pre-existing paged-search equivalence test depends on the total announcement count staying
under the old 10,000 cap).
