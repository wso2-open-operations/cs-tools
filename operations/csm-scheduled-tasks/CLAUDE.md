# CSM Scheduled Tasks

A single Choreo Scheduled Task that internally fans out to any number of independently-scheduled
sub-crons on one shared driver cadence. Go 1.26+, no HTTP surface at all — Choreo invokes this
binary fresh on its own trigger, `main` runs exactly one `engine.Engine.Tick` over the registered
task list, and exits. There is no internal ticker/cron loop; Choreo's own trigger IS the driver.

This process has no database of its own — durable claim/retry state lives in entity-service's
`scheduled_task_run` table (see "Scheduled task runs" in [`entity-service/docs/agent-notes/configuration-and-operations.md`](../../entity-service/docs/agent-notes/configuration-and-operations.md#scheduled-task-runs)), the same
division of labor `integrations/csm-notification-service`'s `internal/slaengine` uses.

## How this file is organised

This file holds only what applies to every change in this component. Per-task notes live in topic files under `docs/agent-notes/` and are listed in the index at the end. Load a topic file before you touch the task it covers; do not load them all. `docs/sub-crons.md` is the human-readable tour of every registered task.

## Rules for every change

1. `cmd/server` is the only `package main`. Do not add a second one anywhere in this module (see the section below).
2. A handler is `func(ctx context.Context) error` and knows nothing about retries, periods or the ledger. If it depends on its period, it reads it with `schedule.PeriodFromContext`.
3. A task's `Name` is the ledger key and the key of both override maps. Treat a rename as a breaking change.
4. Schedules and recipients come from `SUB_CRON_SCHEDULES` and `SUB_CRON_RECIPIENTS`, never a new per-task variable. Leave `To` and `Cc` unset in the struct literal.
5. This process has no database of its own and no HTTP surface. Scheduler state (the claim, attempt and retry rows of a run) lives only in the entity-service ledger. A task's own business data does not go in the ledger: write it through the API of the service that owns it, as `acp_closure` does for project state and suspension history.
6. Cron expressions are read in the container's time zone and every schedule here assumes UTC. The deployment must set `TZ=UTC` in the component's environment and not rely on the platform default; a non-UTC container shifts every period key (see "Housekeeping" in [`docs/agent-notes/housekeeping-run-now-alerting.md`](docs/agent-notes/housekeeping-run-now-alerting.md#housekeeping)).
7. Before opening a pull request run `go vet ./...` and `go test -race ./...`.
8. When a change makes a note in a topic file wrong, correct that topic file in the same pull request. Add new task notes to a topic file, not to this file.

## The core mechanism: period keys

For a sub-cron's cron expression `E` and a point in time `now`, `internal/schedule.PeriodKey(E,
now)` returns `E`'s most recent scheduled firing time ≤ `now` (via
`github.com/adhocore/gronx.PrevTickBefore`). A daily expression returns the *same* timestamp for
every call between that firing and its next one — every tick in between re-derives the identical
key, so retries land on the same ledger row instead of a new one, no matter how many hours or days
pass.

A row keeps retrying on every eligible tick until either it succeeds (done, forever, for that
period), or the *next* period comes due while it's still unresolved — at which point entity-service
marks it **superseded** (abandoned; only the newest period gets chased from then on). This is what
bounds the ledger to at most one open row per task at any time, and is why there is no
`max_attempts` anywhere in this design: a broken job just keeps retrying — and alerting — until
either it's fixed or its own next period supersedes it.

## Engine tick — one pass, one rule

`engine.Engine.Tick` does exactly one thing per registered task, once per invocation:

1. Compute the task's current period key.
2. Call `POST /scheduled-tasks/attempts` (`internal/ledger.Client.Attempt`) — entity-service
   atomically decides allow/deny: a period this task hasn't seen before first supersedes any other
   still-open row for the same task, then claims fresh; an existing row whose retry time has
   arrived is bumped and claimed; anything else is denied.
3. If allowed, run `Task.Handler` with the claimed period in its context (`schedule.WithPeriod`; a handler that
   depends on its period reads it with `schedule.PeriodFromContext` rather than re-deriving it from the clock, which
   after slow earlier tasks in the same tick can already be the next period), then report back via
   `PATCH /scheduled-tasks/attempts/{id}`
   (one endpoint for both outcomes, `internal/ledger.Client.Complete`/`Fail` on the Go side) —
   `Complete` (success) or `Fail` (failure —
   sets `nextRetryOn`, never a permanent give-up state).

A denied claim (not this task's window, or the period already done) is logged at debug only, so a
tick's info output is the tasks that ran plus one `tick complete` summary line.

There is deliberately no second "sweep" pass here: an earlier design had one whose job was to
rescue an old failed period after the calendar moved past it, but once the rule became "only ever
chase the newest period," there is nothing left to rescue — an unresolved old period is meant to be
abandoned, not resurrected. See `internal/engine/engine.go`'s own package doc for the full
reasoning, and the design artifact linked from the PR that introduced this component for the
worked examples that led here.

## Adding a sub-cron

`internal/housekeeping` (registered as `"housekeeping_cleanup"` in `cmd/server/main.go`) is the
first real one, and doubles as the worked example for adding another:

1. Write the handler: `func(ctx context.Context) error` — return nil on success, a non-nil error
   (with enough detail to be useful in an alert email) on failure. It does not need to know
   anything about retries, periods, or the ledger — the engine handles all of that.
   `housekeeping.CleanupResolvedRuns(ledgerClient, retention)` returns exactly this shape, closing
   over the ledger client and a retention `time.Duration` rather than taking them as `Handler`
   arguments (the engine only ever calls `Handler(ctx)`, nothing else).
2. Add a `registry.Task{Name, Schedule, Handler, ...}` entry to the `tasks` slice in
   `cmd/server/main.go`, with a sensible default `Schedule` hardcoded in code. `Name` is the
   entity-service ledger key **and** the key both `SUB_CRON_SCHEDULES` and `SUB_CRON_RECIPIENTS`
   (step 4) look it up by — treat a rename like a breaking API change: it orphans the task's prior
   history in entity-service, and silently stops matching any existing schedule *or* recipients
   override in either config (they're two separate JSON maps — see step 4 — but both keyed on this
   same exact `Name`, so a rename has to be updated in both at once).
3. Leave `To`/`Cc` unset in the struct literal itself — they're populated from config, not
   hardcoded (see step 4, and "Alerting" in [`docs/agent-notes/housekeeping-run-now-alerting.md`](docs/agent-notes/housekeeping-run-now-alerting.md)).
4. Wire up both config surfaces for it, by exact `Name`:
   - Schedule: `scheduleFor(scheduleOverrides, "<task.Name>", "<default>")` for the task's
     `Schedule` field, where `scheduleOverrides := parseSubCronSchedules(os.Getenv("SUB_CRON_SCHEDULES"))`
     is computed once, above the `tasks` slice, and reused for every task in it.
   - Recipients: `recipientsFor(recipientOverrides, "<task.Name>")` returns `(to, cc []string)`
     for the task's `To`/`Cc` fields, where `recipientOverrides := parseSubCronRecipients(os.Getenv("SUB_CRON_RECIPIENTS"))`
     is likewise computed once and reused — leave both unset (call returns `nil, nil`) unless
     `SUB_CRON_RECIPIENTS` actually mentions this task.

Every task's cadence and per-task recipients can both be set without a code change:
`SUB_CRON_SCHEDULES` is `{"<task.Name>": "<cron expression>"}`; `SUB_CRON_RECIPIENTS` is
`{"<task.Name>": {"to": [...], "cc": [...]}}` — both single JSON objects shared by the whole
registry, rather than a dedicated env var per task that would need inventing again for every new
sub-cron added here. `scheduleFor`/`recipientsFor` look up each task's override by its exact
`Name`; anything not mentioned just keeps its own hardcoded default (schedule) or gets nil (To/Cc).

## Retry backoff

`registry.Task.RetryBackoff` defaults to the driver's own interval (`DRIVER_INTERVAL`, see [`docs/agent-notes/environment-and-branding.md`](docs/agent-notes/environment-and-branding.md))
when zero — there is no point backing off shorter than how often this process even runs. Set it
explicitly only if a specific task needs to back off harder than "every tick."

`registry.Task.MaxAttempts` (0, the default, is no cap) limits how many times one period is
attempted, the first run included. A failed attempt that reaches it gets no retry: the ledger has
no "give up" state, so the engine gives it a retry time ten years out, the next period's claim
supersedes the row as usual, and the failure alert says no retry is coming. Only for a task whose
retry repeats something outward (today `acp_closure`, 2: see "ACP closure" in [`docs/agent-notes/acp-closure-and-reopen-check.md`](docs/agent-notes/acp-closure-and-reopen-check.md)).

## `cmd/server` is the ONLY package main in this component

> **Do not add a second directory under `cmd/`, and do not add `package main`
> anywhere else in this module. It breaks the Choreo build.**

Choreo builds this with the Google Go buildpack, which picks the package to
build by running

```
go list -f '{{if eq .Name "main"}}{{.Dir}}{{end}}' ./...
```

With exactly one result it builds that. With two it cannot choose, falls back
to the module root, finds no `.go` files there and fails the build with

```
no Go files in /workspace
```

The failure names neither of the offending directories, so it reads like a
broken build path rather than an extra main package. It has happened twice:
`cmd/availdiff`, then `cmd/mockdashboard`.

A development tool that needs its own entry point belongs outside this
module, or as a test helper, or behind `GOOGLE_BUILDABLE=./cmd/server` set on
the Choreo build — but the default assumption here is one `cmd/` directory.

## Running locally

```bash
# from operations/csm-scheduled-tasks
go run ./cmd/server
```

Runs exactly one tick against whatever `CUSTOMER_ENTITY_SERVICE_BASE_URL` points at, then exits — there is
no server to leave running.

## Commands

```bash
go vet ./...              # vet
go test -race ./...       # race-detector tests
```

## Topic index

- [`docs/agent-notes/housekeeping-run-now-alerting.md`](docs/agent-notes/housekeeping-run-now-alerting.md): read when adding or changing any sub-cron schedule (it holds the `TZ=UTC` requirement), the housekeeping task, `--run-now`, failure alerting, per-task report emails, or considering event publishing.
- [`docs/agent-notes/environment-and-branding.md`](docs/agent-notes/environment-and-branding.md): read when adding or changing an environment variable, or the logo and company name used in emails.
- [`docs/agent-notes/case-reports-closure-and-maintenance.md`](docs/agent-notes/case-reports-closure-and-maintenance.md): read when changing the stale cases or open cases reports, case auto-closure, audit log maintenance, usage rollups, the unresolved products digest, or looking for the outage emails that moved out.
- [`docs/agent-notes/rota-holiday-availability.md`](docs/agent-notes/rota-holiday-availability.md): read when changing rota reminders, holiday availability reminders, or availability recalculation.
- [`docs/agent-notes/acp-closure-and-reopen-check.md`](docs/agent-notes/acp-closure-and-reopen-check.md): read when changing the `acp_closure` sub-cron or the ACP reopen check (see also `docs/acp-closure.md`).
- [`docs/agent-notes/plg.md`](docs/agent-notes/plg.md): read when changing PLG signup ingestion, the weekly PLG overview report, or PLG registration validation.
- [`docs/agent-notes/periodic-usage-and-time-card-reports.md`](docs/agent-notes/periodic-usage-and-time-card-reports.md): read when changing the deprecated, regression, EOL or account manager product usage reports, the weekly excluded-projects report, or the monthly time card report.
