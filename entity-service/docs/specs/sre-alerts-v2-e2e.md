# SRE alerts v2: the end-to-end suite

The automated suite that shows the alert flow working through its three diagrams, from a monitoring source's request
to the incident, and fails when any step does not: Alert Edge -> queue -> CSM Consumer -> Alert Processor -> incident.
It POSTs real (scrubbed) sample alerts to the edge, which puts them on SQS or Service Bus, lets entity-service store and
decide them, and checks every step in the database and the queues, narrating each step on the console so a run can be
shown.

- Script: `scripts/csm-compose/alert-e2e.sh` (repo root).
- Scenarios: `entity-service/internal/server/alert_e2e_harness_test.go` (`TestServeAlertE2EHarness`, skipped unless
  `ALERT_E2E=1`); the edge stand-in and its scenarios: `alert_e2e_edge_test.go`; the read-only trace of real alerts
  (`alert-e2e.sh observe`): `alert_e2e_observe_test.go`.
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
sends to the real edge instead; without it, dev sends straight to the queues. The real edge's load balancer picks the
gateway, so there S1 reports the clouds it was seen to use (from each alert's `delivery_id`), and covers both only if
both are listed. The edge URL is shown as scheme, host and path only, never with a query or user that may hold a key.

## How to run it

To show a smart incident demo to people, follow `smart-incident-demo-runbook.md`; the table below is the reference.

| Target | Command | What it uses |
|---|---|---|
| Local | `scripts/csm-compose/alert-e2e.sh` | The edge stand-in, the base stack's `postgres` (and `kafka`, if running, for `incident.created`), a copy of `csm_platform` as `csm_alert_e2e`, LocalStack SQS, the Service Bus emulator, this checkout built as `alert-entity-service`. `ALERT_E2E_KEEP=1` leaves it up; `down` removes it. |
| CI | GitHub Actions, "SRE Alerts v2 End to End", Run workflow (or `alert-e2e.sh ci` on any machine) | The same, on a bare runner: it starts `postgres` itself and builds the database from every migration (backfills an empty database cannot take are listed and skipped) with one seeded user and service. |
| Smart (local) | `ALERT_E2E_AI_ENV_FILE=<file> scripts/csm-compose/alert-e2e.sh smart` | The local stack, plus `csm-ai-integration-service` with the model key, and the smart incident migrations (0387, 0388, 100038) on `csm_alert_e2e`. Runs S16 to S19 only. The file holds `ANTHROPIC_API_KEY` and `CLAUDE_BASE_URL` (and `CLAUDE_API_KEY_HEADER` for an Agent Manager gateway) and must be outside the repository; the script hands it to compose with `--env-file` and never prints it. `down` removes an AI service the run started, and recreates one that was already running with the stack's own settings. It calls the real model, billed: normally three times per run (S16 once, S17 and S19 never, S18 twice), more when a call is retried (the AI service's one retry, or entity-service retrying a failed window); the alerts are synthetic. The file must resolve outside the repository: symlinks are followed before the check. |
| Demo (local) | `ALERT_E2E_AI_ENV_FILE=<file> ALERT_E2E_DEMO_CHAT_FILE=<file> scripts/csm-compose/alert-e2e.sh demo [number\|name]` | One narrated demo, D1-D7 (below). With no name it lists them, numbered, and asks; Enter takes the last one run on that target (remembered in `${XDG_STATE_HOME:-~/.local/state}/alert-e2e/last-demo-local`, outside the repository, when a demo starts: one only picked, or stopped at a check or the dev confirmation, does not count); without a terminal it takes that default without asking. A number or name (or `ALERT_E2E_DEMO`) skips the menu, for scripts. D1 (`group`) is the smart run's stack, then S16's three alerts and two more fired while their window is open, followed step by step (queue, consumer, processor, window and its alert types, the second batch joining it, the model call, the analysis, the smart incident and its notes) and left open. It points the local `csm-portal-backend` at `alert-entity-service` and gives `csm-notification-service` the portal URL (`alert-e2e.demo.compose.yml`, layered over the compose files each was started with, so `sre-e2e.compose.yml`'s gateway shim stays), so the incident opens in the portal and its card goes to the room the notification service already routes the group to; the notification service's Chat lines are shown as `[chat]`. Optionally `ALERT_E2E_DEMO_CHAT_FILE` (outside the repository, `ALERT_E2E_DEMO_CHAT_WEBHOOK=<url>`) sends the cards to that space alone: the webhook is an `INCIDENT_CHAT_SPACES` entry under `#alert-e2e-demo` and `INCIDENT_CHAT_FANOUT` sends the group there, which wins over the group's Alert Settings room and the default-group fanout; without it the stack's own two values are kept. The `[chat]` follower is its own process group, stopped whole at the end or on an interrupted run. Every incident the run raises gets a card, the five alert incidents too. Refuses to start without the base stack's Kafka (no `incident.created`, so no card). D1 and D7 make one model call, D3 two, D6 three, the others none; afterwards the run prints the `token usage` line of each. D5 (`fallback`) stops `csm-ai-integration-service` before the alerts are sent and starts it again afterwards, whatever ends the run (an interrupt or a failing step too). If a compose file the portal backend or notification service was started with is gone, it stops before rewiring them. Nothing is removed afterwards: `down` removes the stack and recreates the portal backend and notification service from the files they were started with; if one cannot be recreated (a file gone), it says so, exits 1 and keeps its record, so `down` can be run again once that is fixed |
| Demo (dev) | `ALERT_E2E_DEV_CONFIRM=yes ALERT_E2E_DATABASE_URL=<read access> ALERT_E2E_EDGE_URL='https://<user>:<password>@<alert API>/{source}' alert-e2e.sh demo-dev [number\|name]` | The same menu (its own last choice, `last-demo-dev`), without D5, which is local only; the warning before the run names what the chosen demo raises and its model calls. D1 against what is deployed on dev; no containers. The alerts (three, then two more inside the window) go through dev's alert API like a monitoring source's (basic auth in the URL's user info, the APIM key asked for hidden, or `ALERT_E2E_EDGE_HEADER`); the alerts are found by their service (`e2e-orders-api-<run>`; D6 names its three services itself, `e2e-<service>-<run>`) since APIM returns no delivery id; every step is read from dev's database with `app.is_internal` set, so a role without BYPASSRLS sees the smart incident tables. The window's length and timing are dev's (`ALERT_SMART_GROUP_WINDOW`, 2 minutes by default). Raises 5 alert incidents and one smart incident there, left open; one billed model call on dev's AI service; the card goes where dev routes the Default service's group. `ALERT_E2E_PORTAL_URL` prints the whole portal link (no dev address is in the repository). Tested against a local stand-in of the alert API |
| Dev | `ALERT_E2E_DEV_CONFIRM=yes alert-e2e.sh dev` with the settings below | The dev environment's own edge (if `ALERT_E2E_EDGE_URL` is set), queues and database; no containers. Runs only the scenarios marked "dev": they write nothing to the database, but they raise real incidents there (on services named `e2e-...`), which may page whoever dev pages. |

Dev settings: `ALERT_E2E_DATABASE_URL` (read access is enough); `ALERT_E2E_EDGE_URL`, the URL monitoring sources send
to, with `{source}` and, if the tier is in the URL, `{tier}` (e.g. `https://<edge>/alerts/{source}/{tier}`), and
`ALERT_E2E_EDGE_HEADER`, one `Name: value` header it needs (a subscription key, say); the real edge does not say which
delivery id it gave a request, so the suite finds the alert by its service. SQS (`ALERT_E2E_SQS_PRIORITY_URL`,
`ALERT_E2E_SQS_STANDARD_URL`, optional `ALERT_E2E_SQS_ACCESS_KEY_ID`, `_SECRET_ACCESS_KEY`, `_REGION`) or Service Bus
(`ALERT_E2E_SERVICEBUS`, a connection string with Send rights, `ALERT_E2E_SB_PRIORITY`, `ALERT_E2E_SB_STANDARD`), or
both, still needed for S6, which sends straight to the queues. Dev runs `v2` only: `ALERT_E2E_MODE=hybrid` is refused
there, as S12 runs locally and in CI only. `ALERT_E2E_SOURCES` picks the sources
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

## Which run shows what

The suite's sample alerts are scrubbed copies of real ones, but a run on the local stack proves the code, not the
environment. Each level below adds what the one before cannot show; a release needs the first two, and each source the
third once before it goes live.

| Level | Run | What it adds | When |
|---|---|---|---|
| 1. The rules | `alert-e2e.sh` (local) or the workflow (CI) | Every rule of the three diagrams, repeatably, safely, in minutes; the default demo | Every change |
| 2. The environment | `alert-e2e.sh dev` on real Service Bus queues (and the real edge) | The deployment's settings, credentials, network and real queues (locks, dead-letter) | Before staging |
| 3. Real alerts | A source's own test alert to the dev edge, watched with `alert-e2e.sh observe` | The source's real payload and the real gateway's properties, end to end | Once per source before go-live; then hybrid on real traffic |

## Against real Azure Service Bus queues (dev)

The dev target sends the suite's alerts to the queues the dev deployment's consumer reads, and reads the dev database
to check what it did. Nothing in the repository changes; everything is set in the environment of the machine that
runs it.

1. **The deployment.** Dev runs this build with `ALERTING_VERSION=v2` (a `hybrid` deployment has no dev scenario yet)
   and reads its queues from `ALERT_SERVICEBUS_CONNECTION_STRING`, `ALERT_SERVICEBUS_PRIORITY_QUEUES` and
   `ALERT_SERVICEBUS_STANDARD_QUEUES`. The suite sends to those same queues: a queue no consumer reads only fills up.
2. **The queues.** One priority and one standard queue, as the local emulator has them
   (`scripts/csm-compose/alert-e2e/servicebus-config.json`): no sessions, lock duration 1 minute, max delivery count
   10, the dead-letter queue on. The consumer renews the lock while it holds a message and dead-letters what it cannot
   read.
3. **A policy for the suite.** A shared access policy on the namespace (or on each of the two queues) with **Send**
   only, to put alerts on the queues. Not Listen or Manage: the dev scenarios peek at no queue. Its connection string is `Endpoint=sb://<namespace>.servicebus.windows.net/;
   SharedAccessKeyName=<policy>;SharedAccessKey=<key>`. Keep it in a secrets manager or the shell's environment, never
   in a file in the repository.
4. **The network.** The machine reaches the namespace over AMQP (TCP 5671 out) and the dev database (VPN or a port
   forward). A GitHub runner usually reaches the first but not the second, so run it from a machine that has both.
5. **The database.** A read-only role on the dev database is enough. `alert` and the incident tables are FORCE ROW
   LEVEL SECURITY; the suite sets the internal identity (`app.is_internal`) on its connections, so the role needs no
   BYPASSRLS.
6. **Run it** (Service Bus alone is enough on dev; add the SQS settings to cover both clouds):

   ```bash
   export ALERT_E2E_DATABASE_URL='postgres://<read-only role>:<password>@<host>:5432/<database>?sslmode=require'
   export ALERT_E2E_SERVICEBUS='Endpoint=sb://<namespace>.servicebus.windows.net/;SharedAccessKeyName=<policy>;SharedAccessKey=<key>'
   export ALERT_E2E_SB_PRIORITY=<priority queue> ALERT_E2E_SB_STANDARD=<standard queue>
   export ALERT_E2E_EDGE_URL='https://<edge host>/alerts/{source}/{tier}'   # optional: through the real edge
   ALERT_E2E_DEV_CONFIRM=yes scripts/csm-compose/alert-e2e.sh dev
   ```

   It runs the dev scenarios (S1, S2, S3, S5, S6) and raises real incidents on services named `e2e-...`, which may
   page whoever dev pages; resolve them afterwards, the suite does not.

## Real alerts: watch one go through

`alert-e2e.sh observe` sends nothing. It reads the database and prints, for every alert received in a window, its way
through the three diagrams: the gateway that took it (from its `delivery_id`), the tier, when it was stored, and what
the processor did (raised an incident, with its number, state and a related parent; attached to one; or raised
nothing). Then it sums up per gateway and tier, with the time from the gateway to the incident. The table keeps no
decision, so the outcome is read from the links (the first alert linked to an incident raised it).

1. Fire a test alert at a real monitoring source whose webhook is the dev edge: the source's own "send test
   notification", or a test rule (for Prometheus, an Alertmanager receiver pointing at the dev edge and an alert added
   with `amtool alert add`). Use a service name you can find.
2. Watch it arrive:

   ```bash
   export ALERT_E2E_DATABASE_URL='postgres://<read-only role>:<password>@<host>:5432/<database>?sslmode=require'
   ALERT_E2E_OBSERVE_FOLLOW=10m ALERT_E2E_OBSERVE_SERVICE=<service> scripts/csm-compose/alert-e2e.sh observe
   ```

   Each alert prints as one line, for example
   `09:14:03  prometheus/critical  <service> (dev)  -> edge azure-apim -> priority -> consumer: stored ALT000000812 (+42ms) -> processor: new incident INC0000431 (+188ms) [NEW]`.
3. Clear the alert at the source: its resolve prints as `attached to INC...`, with the incident's OK note.

Settings: `ALERT_E2E_OBSERVE_SINCE` (how far back, default `30m`), `ALERT_E2E_OBSERVE_FOLLOW` (keep watching; prints an
alert once it is decided, or a minute after it was stored), `ALERT_E2E_OBSERVE_SOURCE`, `ALERT_E2E_OBSERVE_SERVICE`
(a substring), `ALERT_E2E_OBSERVE_LIMIT` (alerts read at a time, default 200; while following, each read goes on from
the first alert not printed yet), `ALERT_E2E_OBSERVE_INCLUDE_E2E=1` (also the suite's own `e2e-...` alerts, left out
by default). To see the suite's own run the same way, after `ALERT_E2E_KEEP=1 alert-e2e.sh`:

```bash
ALERT_E2E_OBSERVE_INCLUDE_E2E=1 ALERT_E2E_DATABASE_URL='postgres://postgres:devpassword@127.0.0.1:5433/csm_alert_e2e?sslmode=disable' \
  scripts/csm-compose/alert-e2e.sh observe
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
| S5 | A resolve with nothing open | Stored, nothing raised. The table keeps no decision: locally the empty queues show it was decided; on dev it is watched for a further 40 s, so only a decision later than that goes unseen | yes |
| S6 | A firing alert a later alert already resolved | The resolve (gateway-accepted later) is decided first; the firing alert is stored with its `received_at` as `gateway_received_on` and raises nothing (checked as S5) | yes |
| S7 | Re-fire inside and after the related incident window | Inside: a new incident whose parent is the resolved one, which stays resolved, with a note saying why; after: a new incident with no link | |
| S8 | An old open incident | Past `ALERT_PROCESSOR_MAX_INCIDENT_AGE` a resolve still attaches to it; a new firing alert opens a new incident | |
| S9 | One gateway delivery id sent through several tiers and clouds | Once the queues are empty (every copy taken): stored once, one incident, nothing dead-lettered. Not on dev: with other traffic on its queues, it cannot tell when every copy was taken | |
| S10 | A storm of 400 standard and 40 priority alerts, 16 requests at a time through the edge | One incident per fingerprint, no two fingerprints sharing one; priority p95 from the gateway's `received_at` (stamped when the stand-in gateway took the request, stored as `gateway_received_on`) to incident created under 5 s | |
| S11 | The database is down while alerts arrive | Postgres paused 25 s: every message stays on its queue, none acknowledged or dead-lettered; after: all stored once and decided | |
| S12 | Hybrid | Alerts stored with raw bodies; no incident, link or work note; the script checks the logged shadow decisions | |
| S13 | The edge: a gateway down | With the health check held, the first request finds it marked up, cannot reach it and is retried on the other gateway; once the health check marks it down, requests skip it; back up, it takes them again. Each step's route is checked, and each alert stored and raises its incident | |
| S14 | The edge: the queue refuses twice | The gateway's third try queues it: 202, stored once, an incident, nothing posted to Chat | |
| S15 | The edge: the queue stays down | After 3 tries the gateway posts "Not in CSM" to Chat (delivery id; neither the body nor its service in the post) and answers 202; with Chat down too, it logs the failure and answers 503. Either way the gateway put nothing on a queue, and nothing is stored | |
| S16 | Smart incidents, real model (`alert-e2e.sh smart` only) | Three alert types of one service and environment with one cause, in one request: each gets its own incident (the default flow); the window closes with analysis `OK` and outcome `CREATED`; every AI smart incident has two or more alert types, the tag `[smart:<window>:<group>]`, and members linked to their alerts' own incidents; resolving it through `PATCH /incidents/{id}` resolves those incidents. The model's titles and causes are printed, not checked: they vary by run | |
| S17 | Smart incidents: a window that recovers (`alert-e2e.sh smart` only) | Two alert types of one service fire (each its own incident), then resolve inside the same window (each resolve attached to its incident): the window holds all four alerts and closes `AUTO_RESOLVED` with analysis `SKIPPED`; no smart incident, no model call | |
| S18 | Smart incidents: the next window continues (`alert-e2e.sh smart` only) | S16's three alert types open a window; after it closes, and within one window length, two new types of the same deployment open a second: it is linked to the first (`previous_window_id`), both close `CREATED` with analysis `OK`, the second's smart incident has only the second batch's alerts and a note "Continues the smart incident(s) of the previous window:" naming the first's. Two model calls | |
| S19 | Smart incidents: the Default service (`alert-e2e.sh smart` only) | One request in an environment of the run: two alert types with no service (stored with Prometheus's fill-in `Managed Services`) and one with a service. Each gets its own incident; the labelled one opens a `SINGLE_ALERT` window (no model call), the unlabelled ones open none | |
| D1 | Smart incident demo, narrated (`alert-e2e.sh demo`, and on dev `demo-dev`) | S16's three alerts, then two more alert types of the same deployment (`demoLateAlerts`) fired 40s after the window opened (a third of a shorter window, such as the local 20s one), each step printed as it is read from the database: stored, decided (each its own incident), windowed with its alert types, the second batch joining the same window, the window closing, the model call on all five types, the analysis (title, summary, reasoning, ranked causes), the smart incident and its members, its analysis note and the note on each alert's own incident, and its portal link. Checks analysis `OK`, outcome `CREATED`, each member linked to its alert's own incident and every member incident noted; the smart incident is left open. Menu 1, `group`; one model call | |
| D2 | Recovery inside the window, narrated (menu 2, `recover`; S17's alerts) | Two alert types fire, each gets its own incident, and both recover 40s after the window opened (a third of a shorter window); the OK alerts reach the incidents their firing alerts raised and join the window. Checks outcome `AUTO_RESOLVED`, analysis `SKIPPED` and no smart incident: no model call. Prints the alert incidents' links | |
| D3 | The problem continues, narrated (menu 3, `continue`; S18's alerts) | S16's three alert types open window 1; half a window length after it closes, two new alert types of the same deployment (`smartContinueAlerts`) open window 2, linked to window 1 when it is created. Checks both windows `CREATED`/`OK`, window 2's previous window, and that window 2's smart incident's note names window 1's; every smart incident's analysis note and member notes. Two model calls; both smart incidents are left open | |
| D4 | The Default service, narrated (menu 4, `default-service`; S19's alerts) | One request in an environment of this run (`demo-<run>`): two alert types with no service (stored with the source's fill-in, the Default service) and one with the demo's service. Each gets its own incident; checks that only the labelled alert is windowed (no window for the fill-in service) and that its window closes `SINGLE_ALERT`: no model call | |
| D5 | The AI service down, narrated (menu 5, `fallback`; local only) | `alert-e2e.sh demo fallback` stops `csm-ai-integration-service` and sets `ALERT_E2E_DEMO_AI_DOWN=1` (the scenario refuses to run without it). S16's three alert types each get their own incident at once; the window's analysis fails on its three attempts (a minute, then two minutes apart, each error printed with any URL hidden) and checks outcome `NO_GROUP`, analysis `FALLBACK` after exactly three attempts, no smart incident. About four minutes with the 20s window | |
| D6 | Three services, three smart incidents, narrated (menu 6, `services`) | Three requests, one per service (`demoServiceFailures`: an expired certificate on `payments-api`, a broker that is down on `notifications`, a password attack on `login-service`), three alert types each. Each alert gets its own incident; checks one window per service, each `CREATED`/`OK`, each smart incident's category from its alerts (`SECURITY` for `login-service`), its members, analysis note and member notes, and prints its priority. Alert names must tell the cause: the model never sees the summary. `ALERT_E2E_DEMO_SERVICE` does not apply. Three model calls; the smart incidents are left open | |
| D7 | One service, two causes at once, narrated (menu 7, `two-causes`) | One request: three database alert types, two certificate ones (`demoTwoCauses`) and an unrelated one (`demoUnrelated`). They share one window; checks analysis `OK`, the notes, and that the window has exactly one smart incident per cause with the unrelated alert in none (`splitByCause`; a group may leave out an alert of its cause). Every smart incident counts, one of the alerts the model left out too. The split is the model's: when it differs, or it groups nothing (`NO_GROUP`), the demo prints what was raised and the links, then fails saying how. One model call; the smart incidents are left open | |
| — | No alert left unlinked | Every alert of the run is linked, except S5's and S6's | yes |

S7 and S8 write to the database (they resolve or age their own incidents), so they run locally and in CI only; S13 to
S15 need the stand-in, which they break on purpose.

## Not covered yet

The real edge's configuration (only reached on dev, through `ALERT_E2E_EDGE_URL`), a crash between storing and deciding, a crash mid-decision, the incident service failing (decide retries, then the
message comes back), two replicas, a graceful stop mid-burst, and a database refusing a message's rows (dead-letter
`StoreRefused`).
