# Runbook: the smart incident demos

How to run the narrated smart incident demos, locally or on dev: what to prepare, the commands, what to show, how to
clean up, and what to do when a step fails. How the feature works: `smart-incident-creator.md`. Every setting and what
each demo checks: `sre-alerts-v2-e2e.md`.

Run every command from the repository root. Keep keys, passwords and webhooks outside the repository, and never paste
them into a command: type them at a hidden prompt or read them from a file.

## Pick a demo

| # | Name | What it shows | Raises | Billed model calls | Narration, local | On dev |
|---|---|---|---|---|---|---|
| 1 | `group` | The main story: related alerts become one smart incident with an AI analysis | 5 alert incidents, 1 smart incident | 1 | 1 min | about 3 min |
| 2 | `recover` | Alerts that recover in time raise no smart incident | 2 alert incidents | 0 | 1 min | about 3 min |
| 3 | `continue` | The problem grows: a second smart incident continues the first | 5 alert incidents, 2 smart incidents | 2 | 1.5 min | about 6 min |
| 4 | `default-service` | Alerts that name no service are never grouped | 3 alert incidents | 0 | 1 min | about 3 min |
| 5 | `fallback` | The AI service is down and nothing is lost | 3 alert incidents | 0 | 4 min | not available |
| 6 | `services` | Three services fail for different reasons: three different smart incidents, one of them a security incident | 9 alert incidents, 3 smart incidents | 3 | 1.5 min | about 4 min |
| 7 | `two-causes` | One service fails in two ways at once: the AI separates the causes and leaves an unrelated alert out | 6 alert incidents, 2 smart incidents | 1 | 1 min | about 3 min |

- The local times start once the stack is up, which takes a minute or two more. The dev times assume its default 2 minute
  window.
- **Short on time:** run 1. **To show the safety net too:** run 1, then 5. **To show
  different kinds of problems:** run 6.
- **Billed calls:** with `claude-haiku-5-5` a call has cost less than 0.1 US cent. A retried call is billed again. Get
  the go-ahead of whoever pays for the key before a demo that makes calls.

## Local demo

### Before the day

1. Install Docker with Compose v2, Go (the version in `entity-service/go.mod`) and Python 3.
2. Create a file **outside the repository** with the model key, readable by you only (`chmod 600`). Demos 2, 4 and 5
   need it too, although they make no call:

   ```text
   ANTHROPIC_API_KEY=<key>
   CLAUDE_BASE_URL=<the model API's or gateway's base URL>
   CLAUDE_API_KEY_HEADER=<only for a gateway that reads the key from another header>
   ```

3. Optional, for Google Chat cards: a second file outside the repository with one line,
   `ALERT_E2E_DEMO_CHAT_WEBHOOK=<the demo space's webhook URL>`. Cards then go to that space only. Without it they go
   wherever your local notification service already sends that group's cards; with nothing configured there, no card is
   sent and the `[chat]` lines say so.
4. Rehearse the demo once, so that the images are built.

### 1. Start the stack

```bash
docker compose up -d
```

```bash
docker compose ps
```

`postgres`, `kafka`, `csm-portal-backend`, `csm-portal-webapp` and `csm-notification-service` must be running.

### 2. Clear the previous demo

```bash
scripts/csm-compose/alert-e2e.sh down
```

Always do this first: a demo does not start while the previous one is still up. `down` deletes the previous demo's
incidents, so take any screenshots before it.

### 3. Run the demo

```bash
export ALERT_E2E_AI_ENV_FILE=<path to the model key file>
```

```bash
export ALERT_E2E_DEMO_CHAT_FILE=<path to the Chat file>
```

(Leave the second one out if you have no Chat file.)

```bash
scripts/csm-compose/alert-e2e.sh demo
```

It lists the demos. Type a number or a name; Enter takes the last one run locally. To skip the list, name the demo:
`scripts/csm-compose/alert-e2e.sh demo 1`.

The stack starts first, then each step prints as `STEP <n>`. The run ends with `PASSED`, the portal links of what it
raised, and the cost of each model call, a retried one too. Everything stays up so that you can show the portal.

### 4. Show it in the portal

1. Open http://localhost:3001 and sign in with the email `jane.doe@example.com` and the group `cs_engineer`. The local
   sign-in checks no password.
2. Open the link the demo printed, or go to Incidents and turn on "Smart incidents only".
3. Follow "What to say" below.

### 5. Clean up

```bash
scripts/csm-compose/alert-e2e.sh down
```

It removes the demo's containers and database, and points the portal and notification service back at the normal local
stack. Until you run it, the local portal shows the demo's data.

## Dev demo

A dev demo raises **real incidents on dev**, leaves them open, posts their Chat cards, and may page whoever dev
pages for that group. Tell them first.

### Before the day

1. Dev must run a build with everything the demo checks. Demos 1, 3, 6 and 7 check the notes on the Activities tabs: on an
   older build they raise the incidents, make the billed calls, and then fail.
2. On dev's entity-service, `ALERTING_VERSION` is `v2`, `ALERT_SMART_INCIDENT_MODE` is `on`, and
   `ALERT_SMART_INCIDENT_AI_URL` with its credentials reaches the AI service.
3. Your machine reaches dev's database (VPN), with a role that can read it.
4. You have the alert API's address, its user and password, and its subscription key.

### 1. Set the connection

`read -rs` hides what you paste and keeps it out of the shell's history. Paste the value, then press Enter.

```bash
read -rs ALERT_E2E_DATABASE_URL && export ALERT_E2E_DATABASE_URL
```

The form is `postgres://<read-only role>:<password>@<host>:5432/<database>?sslmode=require`.

```bash
read -rs ALERT_E2E_EDGE_URL && export ALERT_E2E_EDGE_URL
```

The form is `https://<user>:<password>@<alert API>/{source}`. Keep `{source}` as it is, and URL-encode any special
character in the password.

```bash
export ALERT_E2E_PORTAL_URL=<the dev portal's address>
```

### 2. See what it will do

```bash
scripts/csm-compose/alert-e2e.sh demo-dev 1
```

Without the confirmation it sends nothing: it prints what the demo raises and what it costs, then stops.

### 3. Run it

```bash
ALERT_E2E_DEV_CONFIRM=yes scripts/csm-compose/alert-e2e.sh demo-dev 1
```

It asks for the subscription key, hidden, then prints the same steps as the local demo. Leave the number out to pick
from the list. Set the confirmation on this one command only, not with `export`, so that a later run asks again.

### 4. Clean up

Nothing is cleaned up for you. In the dev portal:

- **Demos 1, 3, 6 and 7:** resolve each smart incident. The alert incidents it grouped resolve with it; the portal names them
  first. The AI can leave alerts out of the group, and the demo still passes: open every alert incident the run printed
  (`-> incident INC...` or `its own incident INC...`). If it names a smart incident that is still open, resolve that one
  first: alerts the AI left out can get a smart incident of their own, which only demo 7 lists. Then resolve any alert
  incident that is still open. In demo 7 one always is: the unrelated alert's.
- **Demos 2 and 4:** resolve each alert incident the run listed.
- **A demo you stopped, or that failed before it listed the incidents:** alerts already sent still raise theirs. Wait a few
  minutes, so that the window can close too. Then search the portal's alert list (`/operations/alerts`) for each service name
  the run printed in STEP 1 (`e2e-...`; for demo 4 filter by the environment it printed, `demo-...`, since two of its
  alerts have no service of their own), open every alert's incident and resolve what is still open, a smart incident first.

Then close the terminal, so that the settings are gone.

## What to say

For demo 1, the one to show first:

| When | Show | Say |
|---|---|---|
| Alerts are decided | The terminal | "Every alert still gets its own incident at once. The AI delays nothing and replaces nothing." |
| The second batch arrives | The window's list growing | "More alerts of the same service and environment join while the window is open." |
| The window closes | The countdown | "Only cleaned fields go to the model, never the raw alert." |
| The analysis prints | Title, summary, ranked root causes | "It groups by root cause and says how sure it is. It is marked AI-generated: verify before acting." |
| The portal, smart incident | The Alerts tab, then the Activities tab | "One place for the whole problem, with the analysis kept as an internal note." |
| The portal, one of its alert incidents | The banner on its Alerts tab, and its note | "Someone who opens a single alert's incident is led to the bigger picture." |
| Resolve the smart incident | The warning that names the linked incidents | "Resolving the smart incident resolves the incidents behind it." |

The other demos, in one line each:

- **2, `recover`:** "The problem cleared by itself, so nobody gets a smart incident and no model call is made."
- **3, `continue`:** "The problem grew after the first analysis. The second smart incident names the first."
- **4, `default-service`:** "Alerts with no service may come from unrelated systems, so we never guess that they belong
  together."
- **5, `fallback`:** "The AI service is stopped. Every alert already has its incident; after three tries the window closes
  with no smart incident." The waits between the tries take over 3 minutes: talk over them.
- **6, `services`:** "An expired certificate, a broken message broker and a password attack at the same time. Each
  service gets its own analysis, and the priority and category come from its alerts, not from the AI."
- **7, `two-causes`:** "Same service, same minute, but two different problems. The AI separates them, and leaves out the
  alert that belongs to neither."

The model's wording changes from run to run, so do not promise an exact title or number of root causes.
Demo 7 depends most on the model: if it groups the alerts differently, the demo still prints what it raised, then ends as
failed and says how it differs. Rehearse it, and have demo 6 ready instead.

## When something goes wrong

| What you see | Why | What to do |
|---|---|---|
| `database "csm_alert_e2e" is being accessed by other users` | The previous demo is still up | `scripts/csm-compose/alert-e2e.sh down`, then run it again |
| `the base stack's postgres is not running`, or `the demo needs the base stack's kafka` | The local stack is not up | `docker compose up -d`, then run it again |
| `set ALERT_E2E_AI_ENV_FILE to a file outside the repository`, `is not a readable file`, or `is inside the repository` | The model key file is missing or in the wrong place | Export the right path in this terminal |
| `csm-ai-integration-service started without a model key` | The file has no `ANTHROPIC_API_KEY` | Fix the file, `scripts/csm-compose/alert-e2e.sh down`, run it again |
| `was started with <file>, which no longer exists` | The portal backend or notification service was started from a compose file that is gone | Start the two again with `docker compose up -d --force-recreate --no-deps csm-portal-backend csm-notification-service`, then `scripts/csm-compose/alert-e2e.sh down`, then run it again |
| `attempt 1 failed: ...`, or `analysis FALLBACK, outcome NO_GROUP`, in demo 1 or 3 | The model call failed: a wrong key or URL, a gateway refusing it, or the model API busy. It is tried three times, but the demo may stop waiting before that | Local: `docker compose logs csm-ai-integration-service`. Dev: the entity-service and AI service logs, and the AI URL and credentials |
| `no analysis note yet` on dev | Dev runs a build without the notes | Deploy a build that has them. The incidents are already raised: resolve them |
| `'fallback' is local only` | Demo 5 stops a service | `scripts/csm-compose/alert-e2e.sh demo 5` |
| You must stop a demo | | Ctrl-C once, and wait for the prompt; `signal: interrupt` and `FAIL` are normal then. Demo 5 starts the AI service again on its way out. Alerts already sent stay, on dev too: see "Clean up" |
| `csm-ai-integration-service is still stopped`, or `could not be started again` | Docker could not start it after demo 5 | `docker compose start csm-ai-integration-service` |
| `down` says a service is still pointed at the demo | One of its compose files is gone | Fix the error it prints, then run `scripts/csm-compose/alert-e2e.sh down` again |

**If the demo fails in front of people:** run demo 2 or 4. They need no model, and still show the alerts, their incidents
and the window.
