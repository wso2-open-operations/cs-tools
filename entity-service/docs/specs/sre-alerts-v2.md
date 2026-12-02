# SRE alerts v2, phase 1: queues to incidents

How an SRE alert gets from the cloud queues to a CSM incident inside entity-service, why it is built this way, and
what phase 2 adds before v2 replaces the v1 services (`integrations/sre-alert-ingestion-service`,
`integrations/sre-alert-core-service`). Settings and file names are in `entity-service/CLAUDE.md`, "SRE alert
pipeline (v2)".

## Flow

```
gateways ──► priority queues (Service Bus, SQS) ─┐
         └─► standard queues (Service Bus, SQS) ─┴─► AlertConsumer ──► alert (raw body + one column per field)
                                                       │ COMMIT, then publish alert.created, then ACK
                                                       ├──────────────────────────────► Event Hub ALERT_EVENT_HUB_TOPIC
                       AlertSweep (every ALERT_SWEEP_INTERVAL: missed, due, stale) ──┘        │ alert.created
                                         AlertProcessor (claim, lock, decide) ◄───────────────┘──► IncidentService
                                         attach · ignore · create (linked when recently resolved) · rolled-up notes
```

| Requirement | How |
|---|---|
| Any number of clouds and queues | Queues are configuration per tier and cloud; one adapter per provider type (`internal/alertqueue`) |
| Priority before standard | The consumer's free worker takes a priority message first and publishes its alerts as soon as they commit; the sweep takes priority rows first too |
| Never lose an alert | ACK only after the rows commit AND `alert.created` is published; dedup on `(message_id, message_index)`, the message id being the gateway's `delivery_id` when it sent one; the row is the outbox and a sweep publishes what was missed or left undecided; claims on a lease; retries, then FAILED |
| Raw body kept | `alert.raw_body` on every message's first row; a message that cannot be read is an error row, dead-lettered only if even that row is refused |
| One incident : many alerts | `alert.incident_id`; an open incident of the fingerprint created within `ALERT_PROCESSOR_MAX_INCIDENT_AGE` (10 min) takes later alerts, each with a work note (or rolled up, when an interval is set) |
| A problem that comes back | A re-fire within `ALERT_RELATED_INCIDENT_WINDOW` (2 min) of a resolve opens a new incident linked to the resolved one (`parent_incident_id`); it pages, nothing is reopened |
| No duplicate incident | Per-fingerprint advisory lock; exact correlation-id lookup before every create |
| Incidents like v1's | Same transforms and fingerprint (ported from alert-ingestion), same request mapping, correlation tag and creation note (from alert-core) |
| Safe rollout | `hybrid` records decisions (SHADOWED) and raises nothing; `v2` raises |

## Decisions and why

- **Store, commit, acknowledge, then decide separately.** Creating the incident before the queue acknowledgement
  would tie intake to the incident path: a slow create expires the queue lock and is created twice, an incident
  outage uses up the delivery count and dead-letters alerts mid-outage, and a half-failed multi-alert message
  re-raises what already worked.
- **Queued hand-off over Event Hubs, the alert row as the outbox.** The processor consumes `alert.created` instead of
  polling. The conditions that keep the hop fast and safe:
  - one topic. The consumer publishes a message's alerts itself, right after the commit and before the ACK, so an
    alert reaches the topic in milliseconds and a message is only ACKed once its alerts are on the topic. A failed
    publish gives the message back (redelivery stores nothing new and publishes again). After 3 failures in a row a
    circuit breaker pauses every receiver, 1 s doubling to 30 s, so an Event Hub outage leaves messages in the queues
    instead of burning their delivery count; a success closes it;
  - a 5 ms producer batch wait (`eventbus.PromptBatchTimeout`; kafka-go's default holds a lone record for a second). The
    producers that carry `incident.created` use it too, since every create publishes it inside the decision: with the
    default, a consumer raised about one new incident a second and a priority alert waited ~7 s in a 40-alert storm;
    with it, the whole storm was decided within 0.1 s.
  - no row lock held while publishing: mark and commit, publish, and give back on failure;
  - a sweep (`AlertSweep`, every `ALERT_SWEEP_INTERVAL`, 1 min, and at start) as the safety net: rows never published
    and older than 1 min (a crash between the commit and the publish), rows whose retry is due, and rows published
    over 5 min ago but undecided and unclaimed (Event Hubs has no per-message acknowledgement or dead letter). A due
    retry is published by the next sweep, so the 5 s backoff steps wait up to an interval.

  This replaced a relay woken by `pg_notify` with backpressure: it needed a LISTEN connection outside the pool (and
  a session-mode connection), and an ACK before the publish left a stored alert one crash away from depending on the
  sweep alone.

  The event carries ids only: the processor decides from the row, which stays the record, and an alert can hold
  customer details the topic would otherwise keep for its retention. One table, no separate outbox: the outbox state
  (`published_on`) lives on the alert row.
- **The `alert` table.** The pipeline stores alerts in the `alert` table that the earlier pipeline created (uuid id,
  ALT number, one column per field). Migration 0315 adds the outbox, claim and decision columns to it, records the rows
  already there as processed, and moves the rows of the `sre_alert` table an earlier build of this pipeline used into
  it before dropping `sre_alert`. The fields stay in their columns, with no alert JSON: `alert.created` carries the
  alert rebuilt from them, so a field without a column (`source_topic`, `source_account`) is not carried.
- **Transforms ported, not shared.** The source transforms are a copy of alert-ingestion's (`internal/alertsource`),
  so a v2 alert has v1's canonical fields and fingerprint during the shadow run. Keep the two in step until v1 is
  retired.
- **Error rows, not retries, for unreadable messages.** A message with no source, an unknown source, a body its
  transform refuses or no alerts is stored as an ERROR row with its raw body and completed: it is kept for whoever
  looks into the source, and never blocks or loops the queue.
- **Open incident found by correlation tag.** alert-core's open incidents carry the same `[fp:<12>:<ms>]` tag, so
  during the overlap at cutover a v2 alert joins the incident v1 opened instead of paging again.
- **One incident per fingerprint for a window, `ALERT_PROCESSOR_MAX_INCIDENT_AGE` (10 min).** An open incident created
  within the window takes the fingerprint's alerts; after it, a firing alert raises a new incident, as the team's design
  asks (a configurable window of a few minutes). The cost: an outage that keeps firing pages again every window. A
  longer window (24h was the first default) pages once per outage; without a cap an incident left open for days would
  swallow a new outage of the same fingerprint.
- **A re-fire after a resolve is a new, linked incident, never a reopen.** Within `ALERT_RELATED_INCIDENT_WINDOW` of an
  incident of the fingerprint being resolved or closed, the new incident gets it as its parent, as related cases do:
  the problem is back, so it pages, and the link keeps the history. A resolved incident is left as it is, because a
  reopen would restart its SLA and hide that it was resolved. `0` turns the link off; raising the window (up to 7
  days) links recurrences over a longer span and never holds a page back.
- **A firing alert already resolved by a later alert raises nothing.** Alerts of one fingerprint are not strictly
  ordered (retries, partitions), so a resolve can be decided first. Before creating, the processor looks for a
  resolving alert of the fingerprint received after the firing one; with one, the firing alert is IGNORED.
- **A work note per repeat by default, rolled up when `ALERT_WORK_NOTE_ROLLUP_INTERVAL` is set.** `0`, the default,
  writes alert-core's note word for word for every repeat, as v1 did. A storm then writes a note per duplicate; an
  interval (5 min, say) sums the repeats in between into one note with their counts. The note's alerts are marked in the fingerprint-locked transaction that writes it, so a
  decision and the sweep never both note them.
- **In entity-service.** The consumer needs a long-running process to hold long polls and renew locks, and the
  processor needs the database and the in-process incident service. A separate deployment of the same image with only
  the alert workers on is the way to scale or isolate it later.

## Known limits of phase 1

- **No mute rules.** Alert mute rules are not applied; a muted alert in v1 raises an incident here. Phase 2.
- An alert that joins an open incident adds a rolled-up note but no severity escalation.
- A work note commits in the incident service's own transaction: a crash before the alert transaction commits writes
  it again on the next sweep (a duplicate note, never a lost one).
- The roll-up's last alerts wait for the next sweep after the interval, so they reach the incident up to
  `ALERT_SWEEP_INTERVAL` late.
- A graceful stop takes about 12 s (queue long polls, the consumers leaving their group). A platform that kills the
  process sooner leaves its `alert.created` consumers in the group, and the next start waits about a minute for their
  sessions to expire before deciding anything. Seen locally with a 10 s stop timeout.
- Right after a replica stops, its last queue long poll can still take a message, which then waits out the queue's
  visibility timeout or lock before another replica gets it (seen locally: up to about a minute, not every time).
- In `hybrid` nothing is raised, so a repeat of a fingerprint records `WOULD_CREATE` again, not `WOULD_ATTACH`: compare
  the shadow run with v1 per fingerprint, not per alert.
- Nothing pages on a FAILED alert or a dead-lettered message beyond the ERROR log.
- Alerts of one fingerprint are serialized, not strictly ordered: under retries a later alert can be decided first.
- One AWS region and one Service Bus namespace.
- AWS Budgets alerts are not supported: a budget notification (a plain-text SNS message) is stored like any non-JSON
  SNS message, with metric name `SNS Message Parse Error`, identified by its SNS `MessageId` (else its topic) so
  notifications from different accounts or budgets never share an incident while a redelivery folds into its own.
  v1's alert-ingestion maps budgets and leaves a plain-text message unidentified, so for those the shadow run's
  fingerprints differ from v1's.
- A priority alert can sit behind standard alerts already on the topic: there is one topic and no backpressure.
- The breaker is per replica; each replica finds the outage on its own.
- A redelivered message whose alerts were already published (a lost ACK) publishes them again; the processor skips
  an event for an alert it already decided.
- A message is stored once per gateway `delivery_id` (its `delivery_id` property, no `/`), whichever queue or cloud it came
  through, so a request the gateway sent twice raises one incident; a message without one is stored once per
  `<queue>/<message id>`, which always has a `/`, so the two keys never collide. A redelivery is checked for first,
  under both keys (one stored before the gateway sent delivery ids keeps its queue key), so it reserves no new ALT
  numbers; two deliveries at the same moment can still both reserve, leaving a gap.
- The processor joins its consumer group only once the topic exists. kafka-go assigns a member that joins while the
  topic is missing no partitions, and its partition watcher does not rebalance once the topic appears, so the
  processor read nothing until restarted (staging, 2026-11-30). Event Hubs does not create a hub on first use.

## Testing before staging

`scripts/csm-compose/alert-e2e.sh` runs the whole flow on the local stack: sample alerts of every source go to SQS
(LocalStack) and Service Bus (the emulator), and the harness checks in the database that each one was stored with its
raw body, published, decided and turned into the right incident and work notes, in `v2` and in `hybrid`. Scenarios and
what is not covered yet: `entity-service/CLAUDE.md`, "SRE alert pipeline (v2)".

## Phase 2 (before v2 replaces v1)

1. **Mute rules** once they are on main: hold back matching alerts (MUTED) and re-check them when the rule ends.
2. **Paging for what was not raised:** FAILED rows, dead-lettered messages and error rows per source.
3. **Severity escalation** on an attached incident (alert-core's `MoreSevere`).
4. **Observability:** breaker state, sweep publishes, publish and decision lag, oldest waiting alert per tier, counts by status.
5. **Shadow-run gates** in `hybrid`, daily (v1 purges after 7 days): every v1 fingerprint stored by v2, error rows
   explained per source, no unexplained dead letters, decisions matching v1's incidents.
6. **Cutover runbook and retention** for the `alert` table.
