# Run controls: dry-run, test project scoping, weekends, excluded projects

Read when changing dry-run injection, `TEST_PROJECT_ID`, the weekend skip, or `EXCLUDED_PROJECT_IDS`.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Dry-run is an injection choice, not a branch

_Superseded: `main` now exits unless `DRY_RUN=true` and `IS_EMAIL_SEND_ENABLED=false`, so real writes and real email sending are disabled and neither can be tested through `main`. See the notice at the top of [`CLAUDE.md`](../../CLAUDE.md)._

`DRY_RUN` never appears as an `if` inside `processProject` or `Run`. Both
have exactly two side-effecting dependencies — `projectUpdater` (writes) and
`notifier` (sends) — expressed as small interfaces. `main.go` decides which
concrete implementation to inject for `projectUpdater` based on `DRY_RUN`:
`sweep.DryRunProjectUpdater` (silently no-ops, writes neither CSM nor
Salesforce — see the notice-content-redesign section below for why it
deliberately doesn't log) vs. the real `*sweep.Writer`. Reads (`SearchProjects`, `GetAccount`,
`SearchProjectContacts`, `SearchAccountContacts`) are never dry-run-gated —
fetching and deciding has no write effect to protect against.

`notifier` is chosen the same way — injection, not a branch inside
`processProject`/`Run` — but on a **separate** flag, `IS_EMAIL_SEND_ENABLED`,
not `DRY_RUN`. This is deliberate: writing real project state and sending a
real email to a real person are different risks, and conflating them into
one flag would make it impossible to (for example) safely test the write
path against a real project while emails stay log-only, or vice versa. See
"Real email sending" below for `notify.EmailNotifier`, the real
implementation `main.go` injects when `IS_EMAIL_SEND_ENABLED=true`.

If you add a new side-effecting call, give it the same treatment: define a
minimal interface, inject the real implementation and a logging one, and
never branch on a config flag inside the orchestration logic itself. Give
it its own flag rather than reusing `DRY_RUN`/`IS_EMAIL_SEND_ENABLED` unless
the risk it protects against is genuinely the same as one of theirs.

## TEST_PROJECT_ID scoping

`Run`'s `projectID` parameter, when non-empty, makes the broad
`SearchProjects` pagination loop structurally unreachable for that
invocation — it returns after evaluating the one fetched project, before the
loop's `offset := 0` line. This is what backs safe testing against a single
dedicated project without risk of touching every open project in an
environment.

## No runs on weekends

No emails may go out on Saturday or Sunday (business requirement). `main`
checks `isWeekend(time.Now())` right after the startup log line and exits 0
before building any client — no reads, no writes, no sends. "Weekend" is
judged in UTC+05:30 (`operationsZone`), not Choreo's UTC clock; a fixed
offset rather than a named zone, so the container needs no tzdata. This
applies to every run, including `TEST_PROJECT_ID`-scoped ones — there's no
override flag.

The whole run is skipped, deliberately, rather than running and only
holding back the sends:

- **Skipping the run loses nothing.** Notice windows and suspension are
  threshold-based (`daysRemaining <= window`, see `closure.Decide`), so
  Monday's run sends whatever came due over the weekend. The windows are at
  least 7 days apart, so a two-day gap can never skip past a whole window.
  The trade-off, accepted explicitly: a day 0 that lands on a weekend
  suspends on Monday, so the customer gets up to two extra days.
- **Holding back only the sends would break the cascade.** A Saturday
  day-0 run would still suspend the project, and Monday's run would then
  seed `alreadyClosed` from the now-closed project and skip its suspension
  notice for good (see "Cross-cascade ordering" above). Suspending on
  schedule while emailing later would need the notify/suspend coupling
  reworked. Don't attempt it without revisiting this.

The Choreo cron should also be set to weekdays only (`30 9 * * 1-5`, i.e.
09:30 Mon–Fri — Choreo evaluates this component's cron in UTC+05:30, which
is why the original daily `30 9 */1 * *` fired at 09:30 local, not UTC) so
weekend invocations don't happen at all. This
guard is defence in depth for a manual trigger or a mis-edited cron.

## EXCLUDED_PROJECT_IDS — deliberate exclusion, not a bug workaround

`Run`'s `excludedProjectIDs` parameter (backed by the `EXCLUDED_PROJECT_IDS`
env var, comma-separated, parsed by `main.go`'s `parseExcludedProjectIDs`) is
a set of project IDs the sweep skips entirely — not fetched in detail, not
evaluated, not counted as a failure, just logged and counted in
`Result.ProjectsExcluded`. This applies uniformly to both the broad sweep and
the `TEST_PROJECT_ID`-scoped path: if the scoped `projectID` is itself
excluded, `GetProject` is never called at all.

This came out of a real production incident (a project returning `500` on
both `GET` and `PATCH` — a genuine data problem on the entity-service side,
confirmed by the fact that even a bare read failed, not just the write) and
a design review about how to handle it. The
resulting agreement, worth preserving verbatim since it's easy to
misapply this mechanism otherwise:

- **This is for deliberate, verified business exclusions only** — a project
  someone has actually decided should never go through ACP, for a real
  business reason. It is explicitly **not** a workaround for data bugs like
  the incident that prompted it. A project excluded here produces zero log
  signal about whatever might actually be wrong with it — the opposite of
  what you want when something is broken and needs fixing.
- **Expected to be empty almost all the time in production.** It's fine —
  expected, even — for this to hold real entries in dev/staging (e.g.
  keeping a known-broken test project out of the way while iterating).
- The real incident that prompted this discussion was **not** resolved by
  adding the project to this list — it needed (and still needs, as of this
  writing) an actual data-level fix from whoever owns `entity-service`. See
  the "known discrepancies" pattern elsewhere in this file for the general
  practice of escalating rather than silently working around upstream
  problems.
- **Visibility was the sticking point in the design discussion**: the
  concern was "if we skip a project entirely, how do we know something's
  still wrong with it, or that it's since been fixed?" The answer landed on:
  every excluded project ID is logged (`"project excluded from evaluation"`)
  each time the sweep would otherwise have touched it, and the full
  configured list is logged once at startup (`"excludedProjectIDs"` on the
  `"acp-closure-service starting"` line) — so the exclusion itself stays
  visible in the logs even though the project's own data never gets
  evaluated. This does *not* answer "is the underlying issue still there" —
  that still requires someone to actually go check, same as before.
