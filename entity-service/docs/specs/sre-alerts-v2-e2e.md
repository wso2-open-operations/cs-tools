# SRE alerts v2: the end-to-end suite

The automated suite that shows the alert flow working from a queued alert to its incident, and fails when any step
does not. It sends real (scrubbed) sample alerts to SQS and Service Bus, lets entity-service store and decide them,
and checks every step in the database and the queues, narrating each step on the console so a run can be shown.

- Script: `scripts/csm-compose/alert-e2e.sh` (repo root).
- Scenarios: `entity-service/internal/server/alert_e2e_harness_test.go` (`TestServeAlertE2EHarness`, skipped unless
  `ALERT_E2E=1`).
- Samples: `entity-service/internal/alertsource/testdata/samples`, one per source (`<source>.json`, and
  `<source>-resolved.json` where the source can resolve). `samples_test.go` keeps them valid in the ordinary test run.
- The flow it checks: `sre-alerts-v2.md` and the three flow diagrams (Edge, CSM Consumer, Alert Processor).

## How to run it

| Target | Command | What it uses |
|---|---|---|
| Local | `scripts/csm-compose/alert-e2e.sh` | The base stack's `postgres` (and `kafka`, if running, for `incident.created`), a copy of `csm_platform` as `csm_alert_e2e`, LocalStack SQS, the Service Bus emulator, this checkout built as `alert-entity-service`. `ALERT_E2E_KEEP=1` leaves it up; `down` removes it. |
| CI | GitHub Actions, "SRE Alerts v2 End to End", Run workflow (or `alert-e2e.sh ci` on any machine) | The same, on a bare runner: it starts `postgres` itself and builds the database from every migration (backfills an empty database cannot take are listed and skipped) with one seeded user and service. |
| Dev | `ALERT_E2E_DEV_CONFIRM=yes alert-e2e.sh dev` with the settings below | The dev environment's own queues and database; no containers. Runs only the scenarios marked "dev": they write nothing to the database, but they raise real incidents there (on services named `e2e-...`), which may page whoever dev pages. |

Dev settings: `ALERT_E2E_DATABASE_URL` (read access is enough); SQS (`ALERT_E2E_SQS_PRIORITY_URL`,
`ALERT_E2E_SQS_STANDARD_URL`, optional `ALERT_E2E_SQS_ACCESS_KEY_ID`, `_SECRET_ACCESS_KEY`, `_REGION`) or Service Bus
(`ALERT_E2E_SERVICEBUS`, a connection string with Send rights, `ALERT_E2E_SB_PRIORITY`, `ALERT_E2E_SB_STANDARD`), or
both; `ALERT_E2E_MODE` is what dev runs (`v2`, the default, or `hybrid`); `ALERT_E2E_SOURCES` picks the sources
(default `prometheus`). A GitHub runner reaches the queues but usually not the dev database, so the dev target runs
from a machine that can.

Each run prints, per scenario, `== S<n> <title>`, one line per step (sent, stored with its ALT number and raw body,
the incident it raised or joined by number, its work notes, dead-lettered, queues empty), then `PASSED` or `FAILED`.

## Scenarios

v2 first, then the service is restarted in hybrid for S12.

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
| S10 | A storm of 400 standard and 40 priority alerts | One incident per fingerprint; priority p95 from received to incident created under 5 s | |
| S11 | The database is down while alerts arrive | Postgres paused 25 s: every message stays on its queue, none acknowledged or dead-lettered; after: all stored once and decided | |
| S12 | Hybrid | Alerts stored with raw bodies; no incident, link or work note; the script checks the logged shadow decisions | |
| — | No alert left unlinked | Every alert of the run is linked, except S5's and S6's | yes |

S7 and S8 write to the database (they resolve or age their own incidents), so they run locally and in CI only.

## Not covered yet

A crash between storing and deciding, a crash mid-decision, the incident service failing (decide retries, then the
message comes back), two replicas, a graceful stop mid-burst, and a database refusing a message's rows (dead-letter
`StoreRefused`).
