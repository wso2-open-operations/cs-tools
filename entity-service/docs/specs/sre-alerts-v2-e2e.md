# SRE alerts v2: the end-to-end suite

The automated suite that shows the alert flow working through its three diagrams, from a monitoring source's request
to the incident, and fails when any step does not: Alert Edge -> queue -> CSM Consumer -> Alert Processor -> incident.
It POSTs real (scrubbed) sample alerts to the edge, which puts them on SQS or Service Bus, lets entity-service store and
decide them, and checks every step in the database and the queues, narrating each step on the console so a run can be
shown.

- Script: `scripts/csm-compose/alert-e2e.sh` (repo root).
- Scenarios: `entity-service/internal/server/alert_e2e_harness_test.go` (`TestServeAlertE2EHarness`, skipped unless
  `ALERT_E2E=1`); the edge stand-in and its scenarios: `alert_e2e_edge_test.go`.
- Samples: `entity-service/internal/alertsource/testdata/samples`, one per source (`<source>.json`, and
  `<source>-resolved.json` where the source can resolve). `samples_test.go` keeps them valid in the ordinary test run.
- The flow it checks: `sre-alerts-v2.md` and the three flow diagrams (Edge, CSM Consumer, Alert Processor).

## The edge

The real Alert Edge is outside cs-tools: Cloudflare's load balancer and the gateways (Azure APIM, AWS API Gateway) are
configured there. Locally and in CI the suite runs an in-process stand-in that follows the Edge diagram, so the whole
flow runs; it proves the CSM side takes what the edge sends, not that the real edge is configured right.

- A load balancer over one pool of two gateways, `aws-apigw` (sends to SQS) and `azure-apim` (sends to Service Bus). A
  gateway it cannot reach is retried on the other; a health check every 0.5 s marks a gateway down, and up again.
- Each gateway takes `POST /alerts/{source}/{priority|standard}` and puts the body, as it came, on its cloud's queue for
  that tier with the properties `source`, `received_at` (when it took the request) and `delivery_id`
  (`<gateway>:<request id>`). It tries the send up to 3 times and answers 202.
- A send that still fails is posted to Chat ("Not in CSM", naming the delivery id, never the body) and answered 202; if
  Chat fails too, the failure is logged and answered 503, so the source sends again.
- The tier in the URL and the 3 tries are the stand-in's choices; the diagram does not fix them.

Scenarios pin a gateway (a header only the stand-in reads) to pick the cloud. On the dev target, `ALERT_E2E_EDGE_URL`
sends to the real edge instead; without it, dev sends straight to the queues.

## How to run it

| Target | Command | What it uses |
|---|---|---|
| Local | `scripts/csm-compose/alert-e2e.sh` | The edge stand-in, the base stack's `postgres` (and `kafka`, if running, for `incident.created`), a copy of `csm_platform` as `csm_alert_e2e`, LocalStack SQS, the Service Bus emulator, this checkout built as `alert-entity-service`. `ALERT_E2E_KEEP=1` leaves it up; `down` removes it. |
| CI | GitHub Actions, "SRE Alerts v2 End to End", Run workflow (or `alert-e2e.sh ci` on any machine) | The same, on a bare runner: it starts `postgres` itself and builds the database from every migration (backfills an empty database cannot take are listed and skipped) with one seeded user and service. |
| Dev | `ALERT_E2E_DEV_CONFIRM=yes alert-e2e.sh dev` with the settings below | The dev environment's own edge (if `ALERT_E2E_EDGE_URL` is set), queues and database; no containers. Runs only the scenarios marked "dev": they write nothing to the database, but they raise real incidents there (on services named `e2e-...`), which may page whoever dev pages. |

Dev settings: `ALERT_E2E_DATABASE_URL` (read access is enough); `ALERT_E2E_EDGE_URL`, the URL monitoring sources send
to, with `{source}` and, if the tier is in the URL, `{tier}` (e.g. `https://<edge>/alerts/{source}/{tier}`), and
`ALERT_E2E_EDGE_HEADER`, one `Name: value` header it needs (a subscription key, say); the real edge does not say which
delivery id it gave a request, so the suite finds the alert by its service. SQS (`ALERT_E2E_SQS_PRIORITY_URL`,
`ALERT_E2E_SQS_STANDARD_URL`, optional `ALERT_E2E_SQS_ACCESS_KEY_ID`, `_SECRET_ACCESS_KEY`, `_REGION`) or Service Bus
(`ALERT_E2E_SERVICEBUS`, a connection string with Send rights, `ALERT_E2E_SB_PRIORITY`, `ALERT_E2E_SB_STANDARD`), or
both, still needed for S6 and S9, which send straight to the queues; `ALERT_E2E_MODE` is what dev runs (`v2`, the default, or `hybrid`); `ALERT_E2E_SOURCES` picks the sources
(default `prometheus`). A GitHub runner reaches the queues but usually not the dev database, so the dev target runs
from a machine that can.

Each run prints, per scenario, `== S<n> <title>`, the path it takes (through the edge, or straight to the queue and
why), one line per step (the gateway that took it and what the load balancer skipped, the queue, stored with its ALT
number and raw body, the incident it raised or joined by number, its work notes, dead-lettered, queues empty), then
`PASSED` or `FAILED`. For example:

```text
== S1  every source, both tiers, both clouds
   path: monitoring source -> Alert Edge -> queue -> CSM consumer -> alert processor -> incident
   prometheus    priority -> edge aws-apigw 202 -> sqs priority -> consumer: stored ALT000000101 (raw body 745 B, as sent) -> processor: new incident INC0000201
```

## Scenarios

v2 first, then the service is restarted in hybrid for S12. Every scenario goes through the edge except S4, S6 and S9,
which send straight to the queues because they need messages a working gateway never sends (no source, a chosen
`received_at`, one delivery id resent).

| # | Scenario | Checks | Dev |
|---|---|---|---|
| S1 | Every source, both tiers, both clouds | One row per alert with the raw body byte for byte and its tier; a new incident each, with the alert correlation tag; nothing failed to publish; queues empty | yes, one source |
| S2 | One message with two alerts | Two rows under the message's one delivery id, each with the raw body, each its own incident | yes |
| S3 | A repeat and a resolve | Both repeats and the resolve attach to the open incident; four work notes (creation, two "Duplicate", one "OK"), each linking its alert | yes |
| S4 | Unreadable messages | No source, an unknown source, a refused body, an empty alert list: each dead-lettered, nothing stored | |
| S5 | A resolve with nothing open | Stored, nothing raised | yes |
| S6 | A firing alert a later alert already resolved | The resolve (gateway-accepted later) is decided first; the firing alert is stored with its `received_at` as `gateway_received_on` and raises nothing | yes |
| S7 | Re-fire inside and after the related incident window | Inside: a new incident whose parent is the resolved one, which stays resolved, with a note saying why; after: a new incident with no link | |
| S8 | An old open incident | Past `ALERT_PROCESSOR_MAX_INCIDENT_AGE` a resolve still attaches to it; a new firing alert opens a new incident | |
| S9 | One gateway delivery id sent through several tiers and clouds | Stored once, one incident, nothing dead-lettered | yes |
| S10 | A storm of 400 standard and 40 priority alerts, 16 requests at a time through the edge | One incident per fingerprint; priority p95 from accepted by the edge to incident created under 5 s | |
| S11 | The database is down while alerts arrive | Postgres paused 25 s: every message stays on its queue, none acknowledged or dead-lettered; after: all stored once and decided | |
| S12 | Hybrid | Alerts stored with raw bodies; no incident, link or work note; the script checks the logged shadow decisions | |
| S13 | The edge: a gateway down | Sent at once: the load balancer cannot reach it and retries the other gateway; once the health check marks it down, requests skip it; back up, it takes them again. Each alert stored and raises its incident | |
| S14 | The edge: the queue refuses twice | The gateway's third try queues it: 202, stored once, an incident, nothing posted to Chat | |
| S15 | The edge: the queue stays down | After 3 tries the gateway posts "Not in CSM" to Chat (delivery id, no body) and answers 202; with Chat down too, it logs the failure and answers 503. Nothing stored either way | |
| — | No alert left unlinked | Every alert of the run is linked, except S5's and S6's | yes |

S7 and S8 write to the database (they resolve or age their own incidents), so they run locally and in CI only; S13 to
S15 need the stand-in, which they break on purpose.

## Not covered yet

The real edge's configuration (only reached on dev, through `ALERT_E2E_EDGE_URL`), a crash between storing and deciding, a crash mid-decision, the incident service failing (decide retries, then the
message comes back), two replicas, a graceful stop mid-burst, and a database refusing a message's rows (dead-letter
`StoreRefused`).
