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
                                                       │ (unreadable: dead-letter; redelivery: publish again by delivery_id)
                                                       └──────────────────────────────► Event Hub ALERT_EVENT_HUB_TOPIC
                                                                                              │ alert.created
                                         AlertProcessor (lock, decide, link) ◄────────────────┘──► IncidentService
                                         attach with a note · ignore · create (linked when recently resolved)
```

| Requirement | How |
|---|---|
| Any number of clouds and queues | Queues are configuration per tier and cloud; one adapter per provider type (`internal/alertqueue`) |
| Priority before standard | The consumer's free worker takes a priority message first and publishes its alerts as soon as they commit |
| Never lose an alert | ACK only after the alerts commit AND `alert.created` is published, so a crash or a failed publish leaves the message to be redelivered; a redelivery is recognised by its `delivery_id` and publishes the stored alerts again; the processor retries a failed decision in place |
| Raw body kept | `alert.raw_body` on every alert; a message that cannot be read is dead-lettered with its reason |
| One incident : many alerts | `alert.incident_id`; an open incident of the fingerprint takes later alerts, each with a work note of its own |
| A problem that comes back | A re-fire within `ALERT_RELATED_INCIDENT_WINDOW` (2 min) of a resolve opens a new incident linked to the resolved one (`parent_incident_id`); it pages, nothing is reopened |
| No duplicate incident | Per-fingerprint advisory lock; exact correlation-id lookup before every create |
| Incidents like v1's | Same transforms and fingerprint (ported from alert-ingestion), same request mapping, correlation tag and creation note (from alert-core) |
| Safe rollout | `hybrid` logs decisions (`WOULD_*`) and raises nothing; `v2` raises |
| A lean alert table | `alert` holds the alert, its raw body, arrival, incident and `delivery_id`; no pipeline state (migration 0316) |

## Decisions and why

- **Store, commit, acknowledge, then decide separately.** Creating the incident before the queue acknowledgement
  would tie intake to the incident path: a slow create expires the queue lock and is created twice, an incident
  outage uses up the delivery count and dead-letters alerts mid-outage, and a half-failed multi-alert message
  re-raises what already worked.
- **Queued hand-off over Event Hubs, the queue message as the retry.** The processor consumes `alert.created` instead
  of polling. The conditions that keep the hop fast and safe:
  - one topic. The consumer publishes a message's alerts itself, right after the commit and before the ACK, so an
    alert reaches the topic in milliseconds and a message is only ACKed once its alerts are on the topic. A failed
    publish gives the message back, and so does a crash before the ACK. After 3 failures in a row a circuit breaker
    pauses every receiver, 1 s doubling to 30 s, so an Event Hub outage leaves messages in the queues instead of
    burning their delivery count; a success closes it;
  - a redelivery is recognised by the gateway's `delivery_id`, which every alert of a message keeps: the store takes a
    transaction lock on it and, finding its alerts already stored, stores nothing and returns them to publish again;
  - a 5 ms producer batch wait (`eventbus.PromptBatchTimeout`; kafka-go's default holds a lone record for a second). The
    producers that carry `incident.created` use it too, since every create publishes it inside the decision: with the
    default, a consumer raised about one new incident a second and a priority alert waited ~7 s in a 40-alert storm;
    with it, the whole storm was decided within 0.1 s.

  An earlier build kept the outbox, claim and decision state on the alert row and ran a sweep to publish what was
  missed and retry failed decisions. Migration 0316 drops that state: the queue's redelivery covers a missed publish,
  and the processor's in-place retry covers a failed decision. A relay woken by `pg_notify` was tried before that and
  needed a LISTEN connection outside the pool.

  The event carries the stored alert with its raw body and delivery id, so the processor decides from it and reads
  only the alert's tier, arrival and incident back, under its lock.
- **The `alert` table.** The pipeline stores alerts in the `alert` table that the earlier pipeline created (uuid id,
  ALT number, one column per field), and keeps nothing else there: number, tier, fields, raw body, arrival, incident
  and `delivery_id`. The fields stay in their columns, with no alert JSON: `alert.created` carries the alert rebuilt
  from them, so a field without a column (`assignment_group`, `source_topic`, `source_account`) is not carried.
- **Transforms ported, not shared.** The source transforms are a copy of alert-ingestion's (`internal/alertsource`),
  so a v2 alert has v1's canonical fields and fingerprint during the shadow run. Keep the two in step until v1 is
  retired.
- **Dead letters, not retries, for unreadable messages.** A message with no source, an unknown source, a body its
  transform refuses or no alerts stores nothing and is dead-lettered with the reason: the dead-letter queue keeps it
  for whoever looks into the source (the gateways' dead-letter notifiers report it), and it never blocks or loops the
  queue.
- **Open incident found by correlation tag.** alert-core's open incidents carry the same `[fp:<12>:<ms>]` tag, so
  during the overlap at cutover a v2 alert joins the incident v1 opened instead of paging again.
- **Attach while the incident is open, capped by `ALERT_PROCESSOR_MAX_INCIDENT_AGE` (24h).** Without a cap an incident
  left open for days would swallow a new outage of the same fingerprint.
- **A re-fire after a resolve is a new, linked incident, never a reopen.** Within `ALERT_RELATED_INCIDENT_WINDOW` of an
  incident of the fingerprint being resolved or closed, the new incident gets it as its parent, as related cases do:
  the problem is back, so it pages, and the link keeps the history. A resolved incident is left as it is, because a
  reopen would restart its SLA and hide that it was resolved. `0` turns the link off; raising the window (up to 7
  days) links recurrences over a longer span and never holds a page back.
- **A firing alert already resolved by a later alert raises nothing.** Alerts of one fingerprint are not strictly
  ordered (retries, partitions), so a resolve can be decided first. Before creating, the processor looks for a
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
- A decision that keeps failing is retried in place for about ten minutes (8 attempts, 5 s doubling to 5 min), which
  holds the later alerts of its partition; then the event is dropped and the alert stays unlinked, with an ERROR log.
- A message without a `delivery_id` is recognised on redelivery by its queue and message id instead, so the same
  message resent by the gateway as a new queue message is stored twice.
- In dual-write, a work note is mirrored to ServiceNow, so its alert id is a link only when `CSM_PORTAL_BASE_URL` is set.
- A graceful stop takes about 12 s (queue long polls, the consumers leaving their group). A platform that kills the
  process sooner leaves its `alert.created` consumers in the group, and the next start waits about a minute for their
  sessions to expire before deciding anything. Seen locally with a 10 s stop timeout.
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
- A priority alert can sit behind standard alerts already on the topic: there is one topic and no backpressure.
- The breaker is per replica; each replica finds the outage on its own.
- A redelivered message whose alerts were already published (a lost ACK) publishes them again; the processor skips
  an event for an alert already linked to an incident. An IGNORED alert is never linked, so a repeated event decides
  it again.

## Testing before staging

`scripts/csm-compose/alert-e2e.sh` runs the whole flow on the local stack: sample alerts of every source go to SQS
(LocalStack) and Service Bus (the emulator), and the harness checks in the database and the queues that each one was
stored with its raw body and linked to the right incident with the right work notes, or dead-lettered, in `v2` and in
`hybrid`. Scenarios and
what is not covered yet: `entity-service/CLAUDE.md`, "SRE alert pipeline (v2)".

## Phase 2 (before v2 replaces v1)

1. **Mute rules** once they are on main: hold back matching alerts (MUTED) and re-check them when the rule ends.
2. **Paging for what was not raised:** alerts left unlinked and dead-lettered messages per source.
3. **Severity escalation** on an attached incident (alert-core's `MoreSevere`).
4. **Observability:** breaker state, publish and decision lag, decision retries, oldest unlinked alert per tier.
5. **Shadow-run gates** in `hybrid`, daily (v1 purges after 7 days): every v1 fingerprint stored by v2, dead letters
   explained per source, logged decisions matching v1's incidents.
6. **Cutover runbook and retention** for the `alert` table.
