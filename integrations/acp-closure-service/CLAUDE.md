# ACP Closure Service

**Superseded by `operations/csm-scheduled-tasks`' `acp_closure` sub-cron.**
`main` refuses to start unless `DRY_RUN=true` and `IS_EMAIL_SEND_ENABLED=false`,
so this service can only decide and log, never run for real beside
`acp_closure`. Its rules are frozen: change `internal/acp` there instead. The
rest of this file describes the service as built.

Go port of Phase 1 of the Account Closure Process (ACP) — subscription
end-date closure only. Ports the decision/action logic from
`docs/legacy-servicenow-reference/ACPMainProcess.js` and
`ACPActionModules.js` (repo root); invoice/compliance logic (Phase 2) in
those files is reference-only and out of scope here.

## How this file is organised

This file holds only what applies to every change in this component. Feature notes live in topic files under `docs/agent-notes/` and are listed in the index at the end. Load a topic file before you touch the area it covers; do not load them all.

## Rules for every change

1. This service is superseded and its rules are frozen. A rule change belongs in the `acp_closure` sub-cron of `operations/csm-scheduled-tasks`, not here.
2. It is a run-to-completion command, not a server. Do not add a ticker, long-running state or an HTTP endpoint.
3. Keep decision logic in the pure packages and I/O in `internal/sweep` (see "Package layout" below).
4. Do not add a direct entity-service client (see the section below).
5. Tests use hand-rolled mocks and real, previously confirmed response shapes as fixtures (see "Testing conventions" below).
6. No log line carries personal data, in any mode: no name, no email address and no message body, wherever in the component the log call is. Counts, ids, the subject and the project name are fine (detail in [`docs/agent-notes/notices-and-email.md`](docs/agent-notes/notices-and-email.md)).
7. Before opening a pull request run `make test`.
8. When a change makes a note in a topic file wrong, correct that topic file in the same pull request.

## Shape: run-to-completion CLI, not a server

Every other Go component in this repo (`entity-service`,
`apps/csm-portal/backend`, `integrations/csm-integration-service`) is an
HTTP server. This one isn't: `cmd/acp-closure/main.go` performs one full
sweep and exits. A Choreo Task component's cron owns the schedule — there is
no in-process ticker, no long-running state, no health endpoint.

## Calls csm-integration-service, not entity-service directly

`internal/entity` is an HTTP client for `csm-integration-service`
(`integrations/csm-integration-service`), not entity-service. This was a
deliberate choice, not an oversight: `csm-integration-service` was built
with this automation specifically in mind (its `UpdateProject` client method
carries a comment to that effect), and the API team pointed us at its
`openapi.yaml` directly when asked how to call the API. Do not add a direct
entity-service client here without revisiting that decision.

`internal/entity.Client` deliberately does not implement the
`x-user-id-token` pass-through that `csm-integration-service`'s own entity
client has — this component is a headless batch job with no end-user
session, ever, so that code path would be permanently dead here.

## Package layout and the pure/I-O split

- `internal/closure` — pure decision logic. `Decide(now, endDate,
  lastNoticeWindow) Decision` reports what's due (which notice window, and
  whether suspend applies) given the confirmed 90/60/30/15/7/0 cascading
  thresholds. No I/O, no sequencing, no recipient logic. `Decision.ShouldSuspend`
  has no idempotency signal of its own — it fires on every day-0 evaluation
  regardless of `lastNoticeWindow`, because the real suspend-idempotency
  signal (`closureStatus`) isn't a parameter this function receives at all;
  callers must check it themselves (`sweep.suspend` does).
- `internal/recipients` — pure customer-contact and Account-Manager-email
  resolution. `ResolveCustomerContacts` implements the three-tier fallback
  (business-contact-role Project Contacts → account-level Primary Contacts →
  signal to nudge the Account Manager instead). Each tier returns **every**
  match, not the first; `HasBusinessContacts` reports whether tier 1 alone
  resolves, so callers can skip fetching account contacts — see "The customer notice goes to every customer
  contact" in [`docs/agent-notes/notices-and-email.md`](docs/agent-notes/notices-and-email.md). `AccountManagerEmail`
  extracts an email from an already-fetched `PersonRef`, treating "no AM
  assigned" and "AM assigned but no email" both as legitimate absence
  (`""`), not errors — many real accounts have incomplete role assignments.
  `Contact` (`{Name, Email}`) is the resolved-recipient shape shared with
  `notify.Recipients`.
- `internal/suspensionstate` — translates between
  `suspensionProcessState`'s real wire shape (see [`docs/agent-notes/cascade-rules.md`](docs/agent-notes/cascade-rules.md)) and
  `closure.NoticeWindow`. `WithSubscriptionEndDateState` only ever touches
  the `based_on_subscription_end_date` key; `based_on_due_invoices` and
  `based_on_compliance` (Phase 2, legacy-owned) must survive every write
  byte-for-byte untouched — this is covered by a dedicated regression test
  using a realistic multi-section payload, not a trivial empty case.
- `internal/notify` — `Notice`/`Recipients` shape, `LoggingNotifier`, and
  `EmailNotifier` (real sending — see "Real email sending" in [`docs/agent-notes/notices-and-email.md`](docs/agent-notes/notices-and-email.md)).
- `internal/emailservice` — HTTP client for WSO2's internal email
  notification service, satisfying `EmailNotifier`'s `Sender` interface.
- `internal/sweep` — orchestration. `Run` paginates `/projects/search` (or,
  when `TEST_PROJECT_ID` is set, fetches exactly one project via
  `GetProject` and skips pagination entirely); `processProject` evaluates
  and acts on a single project.

Each pure package has an I/O counterpart living in `sweep` (e.g.
`resolveAccountContacts` does the `GetAccount` call and DTO parsing, then
hands parsed data to `recipients.AccountManagerEmail`). Keep new decision
logic in the pure packages and I/O in `sweep` — this split is what makes the
decision logic cheaply testable without mocks.

## Testing conventions

- Hand-rolled mocks (function-field structs, e.g. `mockEntityReader`,
  `mockProjectUpdater`, `mockNotifier` in `internal/sweep/helpers_test.go`),
  matching `csm-integration-service`'s own test convention — no mocking
  library.
- Prefer real, previously-confirmed response shapes as test fixtures over
  synthetic/trivial ones where the exact shape matters (e.g.
  `TestProject_ParsesNestedAccountFromRealGetProjectResponse`,
  `TestWithSubscriptionEndDateState_PreservesOtherSectionsByteForByte` use
  the literal JSON confirmed via Postman against the dedicated test
  project/account) — this catches shape mismatches that a hand-written
  trivial fixture would silently paper over.
- TDD throughout: red before green, one seam at a time. Seams under test:
  `closure.Decide`, `recipients.ResolveCustomerContacts` /
  `HasBusinessContacts` /
  `AccountManagerEmail`, `suspensionstate.LastNoticeWindow` /
  `WithSubscriptionEndDateState`, `sweep.processProject`, `sweep.Run`, the
  pure subject/body builders (`internalNoticeSubject`,
  `customerNoticeSubject`, `internalNoticeBody`, `customerNoticeBody` in
  `sweep.go`) tested directly rather than only through `processProject`,
  `emailservice.Client.SendEmail` (against a real `httptest.Server`, same
  pattern as `entity.Client`), and `notify.EmailNotifier.Send` (recipient
  mapping, the WSO2-only filter, HTML conversion — via a hand-rolled
  `mockEmailSender`, no real HTTP involved at that layer).
  `main.go` and the two logging/no-op implementations
  (`notify.LoggingNotifier`, `sweep.DryRunProjectUpdater`) are deliberately
  untested, matching this repo's convention that wiring-only code and
  behaviorless placeholders don't need dedicated tests.

## Topic index

- [`docs/agent-notes/data-sources-and-clients.md`](docs/agent-notes/data-sources-and-clients.md): read when changing what is read from or written to each source, where business contacts come from, or the shared transport guards of the HTTP clients.
- [`docs/agent-notes/cascade-rules.md`](docs/agent-notes/cascade-rules.md): read when reading or comparing the closure decision rules: cross-cascade ordering, end-date and invoice suspension, partner and opportunity conditions, invoice pagination, the shape of `suspensionProcessState`, or known differences from live behaviour.
- [`docs/agent-notes/run-controls.md`](docs/agent-notes/run-controls.md): read when changing dry-run injection, `TEST_PROJECT_ID`, the weekend skip, or `EXCLUDED_PROJECT_IDS`.
- [`docs/agent-notes/notices-and-email.md`](docs/agent-notes/notices-and-email.md): read when changing who receives a notice, notice content, record links in internal notices, or real email sending.
