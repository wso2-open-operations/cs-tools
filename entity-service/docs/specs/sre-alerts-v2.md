# SRE alerts v2, phase 1: queues to incidents

How an SRE alert gets from the cloud queues to a CSM incident inside entity-service, why it is built this way, and
what phase 2 adds before v2 replaces the v1 services (`integrations/sre-alert-ingestion-service`,
`integrations/sre-alert-core-service`). Settings and file names are in `entity-service/CLAUDE.md`, "SRE alert
pipeline (v2)".

## Flow

```
gateways ──► priority queues (Service Bus, SQS) ─┐
         └─► standard queues (Service Bus, SQS) ─┴─► AlertConsumer ──► alert (raw body + one column per field)
                                                       │ COMMIT, then decide each alert in the same worker, then ACK
                                                       │ (unreadable: dead-letter; redelivery: decide again by delivery_id)
                                                       ▼
                                         AlertProcessor.Decide (lock, decide, link) ──► IncidentService
                                         attach with a note · ignore · create (linked when recently resolved)
```

| Requirement | How |
|---|---|
| Any number of clouds and queues | Queues are configuration per tier and cloud; one adapter per provider type (`internal/alertqueue`) |
| Priority before standard | The consumer's free worker takes a priority message first and decides its alerts as soon as they commit |
| Never lose an alert | ACK only after the alerts commit AND are decided, so a crash or a decision that failed for a reason a retry can fix leaves the message to be redelivered; a redelivery is recognised by its `delivery_id` and decides the stored alerts again, skipping those already linked. A decision no retry fixes (a create CSM refuses as invalid) is logged at ERROR and acknowledged, leaving the alert stored and unlinked for investigation |
| Raw body kept | `alert.raw_body` on every alert; a message that cannot be read is dead-lettered with its reason |
| One incident : many alerts | `alert.incident_id`; an open incident of the fingerprint takes later alerts, each with a work note of its own |
| A problem that comes back | A re-fire within `ALERT_RELATED_INCIDENT_WINDOW` (2 min) of a resolve opens a new incident linked to the resolved one (`parent_incident_id`); it pages, nothing is reopened |
| No duplicate incident | Per-fingerprint advisory lock; exact correlation-id lookup before every create |
| Incidents like v1's | Same transforms and fingerprint (ported from alert-ingestion), same request mapping, correlation tag and creation note (from alert-core) |
| Safe rollout | `hybrid` logs decisions (`WOULD_*`) and raises nothing; `v2` raises |
| A lean alert table | `alert` holds the alert, its raw body, arrival, incident and `delivery_id`; no pipeline state (migration 0316) |

## Decisions and why

- **Store, commit, decide, then acknowledge, in one worker, with no hop between.** The consumer calls the processor
  directly for each alert it stored, so there is no topic, producer, consumer group or second retry path to run, and
  an alert is decided as soon as it is stored. What used to argue for deciding after the acknowledgement is handled
  in the worker:
  - a slow create cannot expire the queue lock: the held message's lock (or visibility) is renewed every 20 s until
    it is settled;
  - an incident or database outage does not burn the delivery count: a failed decision is retried while the message
    is held (8 attempts, 5 s doubling to 5 min, about ten minutes), and after 3 messages in a row fail the breaker
    pauses every receiver, 1 s doubling to 30 s;
  - a half-failed multi-alert message re-raises nothing: its redelivery finds the stored alerts by `delivery_id`, the
    processor skips those already linked, and a create whose link was lost is found by the alert's own tag.

  An earlier build handed alerts to the processor over Event Hubs (`alert.created`), kept the outbox, claim and
  decision state on the alert row, and ran a sweep to publish what was missed and retry failed decisions. Migration
  0316 drops that state, and the direct call drops the topic: the queue's redelivery covers what was not decided.
- **The `alert` table.** The pipeline stores alerts in the `alert` table that the earlier pipeline created (uuid id,
  ALT number, one column per field), and keeps nothing else there: number, tier, fields, raw body, arrival, incident
  and `delivery_id`. The fields stay in their columns, with no alert JSON: the processor decides the alert rebuilt
  from them, so a field without a column (`assignment_group`, `source_topic`, `source_account`) is not used.
- **Transforms ported, not shared.** The source transforms are a copy of alert-ingestion's (`internal/alertsource`),
  so a v2 alert has v1's canonical fields and fingerprint during the shadow run. Keep the two in step until v1 is
  retired.
- **Dead letters, not retries, for unreadable messages.** A message with no source, an unknown source, a body its
  transform refuses or no alerts stores nothing and is dead-lettered with the reason: the dead-letter queue keeps it
  for whoever looks into the source (the gateways' dead-letter notifiers report it), and it never blocks or loops the
  queue.
- **Open incident found by correlation tag.** alert-core's open incidents carry the same `[fp:<12>:<ms>]` tag, so
  during the overlap at cutover a v2 alert joins the incident v1 opened instead of paging again.
- **Attach while the incident is open, capped by `ALERT_PROCESSOR_MAX_INCIDENT_AGE` (10m: one incident per fingerprint
  for that window).** Without a cap an incident left open for days would swallow a new outage of the same fingerprint.
  The cap applies to firing alerts only: a resolving alert raises nothing, so it reaches the open incident at any age,
  or an incident older than the cap would never get its "OK alert received." note.
- **A re-fire after a resolve is a new, linked incident, never a reopen.** Within `ALERT_RELATED_INCIDENT_WINDOW` of an
  incident of the fingerprint being resolved or closed, the new incident gets it as its parent, as related cases do:
  the problem is back, so it pages, and the link keeps the history. A resolved incident is left as it is, because a
  reopen would restart its SLA and hide that it was resolved. `0` turns the link off; raising the window (up to 7
  days) links recurrences over a longer span and never holds a page back.
- **A firing alert already resolved by a later alert raises nothing.** Alerts of one fingerprint are not strictly
  ordered (retries, redeliveries, several workers), so a resolve can be decided first. Before creating, the processor looks for a
  resolving alert with the fingerprint's fields received after the firing one; with one, the firing alert is IGNORED.
- **A work note per repeat, as alert-core writes it.** Each alert that joins an open incident adds alert-core's note
  word for word ("Duplicate alert received." or "OK alert received."), written in the fingerprint-locked transaction
  that links it, so a failed note rolls the attach back and the retry notes it. The creation note is short, in the
  same shape. Every note links its alert id to the alert's page in the CSM portal.
- **In entity-service.** The consumer needs a long-running process to hold long polls and renew locks, and the
  processor needs the database and the in-process incident service. A separate deployment of the same image with only
  the alert workers on is the way to scale or isolate it later.

## Known limits of phase 1

- **No mute rules.** Alert mute rules are not applied; a muted alert in v1 raises an incident here. Phase 2.
- An alert that joins an open incident adds a work note but no severity escalation.
- A storm of repeats writes one note per alert on the open incident.
- A work note commits in the incident service's own transaction: a failure before the link commits writes it again
  on the retry (a duplicate note, never a lost one).
- A decision that keeps failing for a reason a retry can fix is retried for about ten minutes while the message is
  held (no delivery is used meanwhile; a shutdown stops the waits), then the
  message is given back; the queue redelivers it until its delivery limit, then dead-letters it. Its alerts stay
  stored and unlinked meanwhile. A decision no retry fixes is logged at ERROR and the message acknowledged: the alert
  stays stored and unlinked, and only that log shows it.
- A message's alerts are decided one after another in one worker, so a large batch holds that worker for longer.
- A message without a `delivery_id` is recognised on redelivery by its queue and message id instead, so the same
  message resent by the gateway as a new queue message is stored twice.
- In dual-write, a work note is mirrored to ServiceNow, so its alert id is a link only when `CSM_PORTAL_BASE_URL` is set.
- A graceful stop waits for the messages in flight to be stored and decided; a platform that kills the process sooner
  leaves them to be redelivered, which decides them then.
- Right after a replica stops, its last queue long poll can still take a message, which then waits out the queue's
  visibility timeout or lock before another replica gets it (seen locally: up to about a minute, not every time).
- In `hybrid` nothing is raised, so a repeat of a fingerprint logs `WOULD_CREATE` again, not `WOULD_ATTACH`: compare
  the shadow run with v1 per fingerprint, not per alert. The shadow decisions are only in the logs.
- Nothing pages on an alert left unlinked beyond the ERROR log.
- Alerts of one fingerprint are serialized, not strictly ordered: under retries a later alert can be decided first.
- One AWS region and one Service Bus namespace.
- AWS Budgets alerts are not supported: a budget notification (a plain-text SNS message) is stored like any non-JSON
  SNS message, with metric name `SNS Message Parse Error`, identified by its SNS `MessageId` (else its topic) so
  notifications from different accounts or budgets never share an incident while a redelivery folds into its own.
  v1's alert-ingestion maps budgets and leaves a plain-text message unidentified, so for those the shadow run's
  fingerprints differ from v1's.
- A priority message waits only for a free worker; a worker busy deciding a large standard message is not interrupted.
- The breaker is per replica; each replica finds the outage on its own.
- A redelivered message whose alerts were already decided (a lost ACK) decides them again; the processor skips an
  alert already linked to an incident. An IGNORED alert is never linked, so a redelivery decides it again.

## Testing before staging

`scripts/csm-compose/alert-e2e.sh` runs the whole flow automatically: sample alerts of every source are POSTed to the
Alert Edge (a stand-in locally and in CI), which queues them on SQS and Service Bus, and the suite checks in the database and the queues that each one was stored with its raw body and linked
to the right incident with the right work notes, or dead-lettered, in `v2` and in `hybrid`, locally, in CI or against the
dev environment. Scenarios and how to run it: `sre-alerts-v2-e2e.md`.

## Smart incidents, slice 1: the deployment panel

Read only: it shows a grouping, it makes none. `GET /incidents/{id}/deployment-alerts` (internal only; the portal's
incident page, Alerts tab, under the incident's own alerts) lists other alerts from the same deployment as the
incident's first alert.

- **Deployment key:** `lower(btrim(service))` and `lower(btrim(environment))` of the first alert (the oldest linked
  one, by `gateway_received_on` then number). Computed in SQL in `SreAlertRepository.DeploymentAlerts` and nowhere
  else, so the later slices that group by it use the same rule.
- **Window:** `ALERT_SMART_GROUP_WINDOW` (default 2m, at most 1h) either side of that alert, both edges included.
- **Listed:** every alert with that key in the window except the incident's own, oldest first, at most 100, each with
  the incident it went to (or none). `total` counts them all; it comes from the same statement as the page
  (`count(*) OVER ()`), so the two never disagree.
- **No list** (`status`): `no_alerts` (none linked), `no_deployment` (a blank service or environment), and
  `default_service` (the incident is on `INCIDENT_DEFAULT_SERVICE_ID`: CSM did not know the alert's service, so the
  name is not one to group by). An unknown incident is a 404. The portal shows a generic line for a status it does
  not know, so a new status never leaves the card empty.
- **No new index.** `alert_gateway_received_on_idx` bounds the rows to the window before the key is compared. An
  index on the key waits until the key is final (slice A).
- **Not in the alert pipeline:** it reads the stored alerts, so it works under every `ALERTING_VERSION`.

## Smart incidents, phase 2 part 1: the creator (RIA's IncidentCreator, ported)

One incident for a group of alerts with one root cause, raised beside the default flow, which it never changes: every
alert still gets its own incident (or note) from the processor. Code: `service/smart_incident_worker.go`,
`repository/smart_incident_repo.go`, `internal/smartincident` (the AI client), migrations 0323 (tables), 0324 (the
stored plan, `FAILED`, retention indexes) and 100031 (RLS, internal only). Wired in `server/alert_pipeline.go`,
stopped with the pipeline. Assigning and closing run in two loops, so a slow analysis never holds up assignment.

- **Mode** (`ALERT_SMART_INCIDENT_MODE`): `off` (default) starts nothing; `shadow` (needs `hybrid` or `v2`) closes
  windows, asks the AI and records the groups, raising nothing; `on` (needs `v2`) raises them.
- **Windows.** Every `ALERT_SMART_INCIDENT_POLL_INTERVAL` (default 15s) the worker, under an advisory lock one replica
  holds, puts the alerts of the last two windows that have none into a window of their deployment (the panel's key:
  trimmed, lower-case service and environment), in gateway order. After a stop (a deploy, an outage) it reads from
  two windows before the last assignment instead, at most an hour further back: alerts received in a longer stop are
  never windowed (their default incidents still cover them). A firing alert joins the open window covering its
  time or opens one of `ALERT_SMART_GROUP_WINDOW`; a resolving alert joins only a window that already holds its alert
  type; an alert with no service or environment is never grouped. A window that opens right after the last one of
  its deployment points to it, and its incident's note names the earlier smart incidents.
- **Alert type = fingerprint** (the processor's identity). A type's last alert decides whether it is still firing.
- **Closing** (30s after `closes_on`, claimed with a 5 min lease, so two replicas never close one window):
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
  types, the window falls back to one smart incident of every firing type (`analysis_status` `FALLBACK`, not marked
  AI generated). A failure because the service is stopping is neither: the window is given back, claimable at once,
  and the attempt is not counted.
- **Create failure.** A create that fails is tried again on the same wait, against the same attempts; on the
  window's last attempt the window is closed `FAILED` with its error (`last_error`), each group recorded with the
  incident made for it, if any.
- **The incident** (`on`): `CreateIncident` as the alert processor's caller, subject = the group's title, impact and
  urgency from its worst firing alert (never from the model), category `SECURITY` when an alert says so, else
  `SERVICE_INTERRUPTION`, the window's service (else `INCIDENT_DEFAULT_SERVICE_ID`). Correlation id
  `[smart:<window id>:<group>]`, looked up first, so a retry never raises it twice (the tag is only that key: whether
  an incident is smart is decided by its `smart_incident` row). The creation note lists the
  alerts (linked like the processor's notes) and their incidents, and says when the grouping is AI generated; it
  carries none of the model's text. The AI's title, summary, reasoning and root causes are kept in `smart_incident`
  and shown by the portal.
- **Paging** (`ALERT_SMART_INCIDENT_PAGE`, default false): off, `incident.created` carries `suppressPaging: true`, so
  csm-notification-service posts the Chat card and starts the SLA clocks but places no call and starts no ladder. A
  later priority raise pages as usual. **Deploy csm-notification-service first**: it decodes the payload strictly.
- **Resolving a smart incident resolves its linked incidents**: the open incidents its alerts raised are resolved in
  the same update as its own, through the child-incident cascade (same code, notes and `resolved_with_parent`),
  each with the comment "Resolved with smart incident <number>.". A database without 0323 skips this
  (`to_regclass`). Not mirrored to ServiceNow under dual-write. The portal warns first, naming them.
- **Read API:** `GET /incidents/{id}/smart-incident` (internal only) returns `smartIncident` (the analysis, ranked root
  causes, the grouped alerts with their incidents and states) or `partOf` (the smart incidents an incident's alerts
  were grouped into). `POST /incidents/search` takes `filters.smartOnly` and returns `smart` on each row, both decided
  by a `smart_incident` row naming the incident, never by its correlation id, which any creator can set (PostgreSQL
  data sources; the ServiceNow one refuses `smartOnly`; a database without 0323 reads every incident as not smart).
- **Retention.** Once an hour the worker deletes the alert assignments of windows closed over 30 days ago (only
  assigning and closing read them) and those windows themselves when they raised no incident; a window that raised an
  incident is kept with its groups as that incident's record, so those rows grow with the smart incidents.
- **Not yet:** a firing alert of a type already in an open smart incident, arriving after its window closed, is not
  attached to it (late attach); it opens a new window.

## Phase 2 (before v2 replaces v1)

1. **Mute rules** once they are on main: hold back matching alerts (MUTED) and re-check them when the rule ends.
2. **Paging for what was not raised:** alerts left unlinked and dead-lettered messages per source.
3. **Severity escalation** on an attached incident (alert-core's `MoreSevere`).
4. **Observability:** breaker state, decision lag, decision retries, oldest unlinked alert per tier.
5. **Shadow-run gates** in `hybrid`, daily (v1 purges after 7 days): every v1 fingerprint stored by v2, dead letters
   explained per source, logged decisions matching v1's incidents.
6. **Cutover runbook and retention** for the `alert` table.
