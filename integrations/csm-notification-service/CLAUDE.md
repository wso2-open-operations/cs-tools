# CSM Notification Service

Go background worker (`net/http`, Go 1.26+) — a pure Kafka consumer, no inbound API beyond a health check. csm-portal-backend and customer-portal-backend publish domain events (case created, comment added, status changed, case assigned, incident created) directly to Azure Event Hub; this service's own consumers read them back and send the actual notification — email, a Google Chat alert, or a voice call. Extracted from `apps/csm-portal/backend/internal/notifications` — that backend no longer owns or calls any notification client.

This service used to also expose `POST /events` (an HTTP ingest endpoint the backends called, which this service then published to Event Hub itself) and, before that, an even earlier `POST /notifications` direct channel-command stub. Both were removed once it was decided the backends should own producing to Event Hub directly — one fewer network hop, and this service no longer needs any inbound HTTP surface for events at all. Don't re-add a producer-side HTTP endpoint here without confirming that decision has changed.

## How this file is organised

This file holds only what applies to every change in this component. Feature notes live in topic files under `docs/agent-notes/` and are listed in the index at the end. Load a topic file before you touch the area it covers; do not load them all.

## Layout in brief

- `cmd/server/main.go`: wiring. Builds the channel clients, the dispatcher, the event bus consumers, and the optional SLA engine and call-escalation ladder.
- `internal/events`: event types, payload structs and `Validate`.
- `internal/eventbus`: the Kafka-compatible consumer, producer and dead-letter publishing.
- `internal/dispatch`: the one consumer handler. It routes each record on its `Type` to a `handle<Name>` method.
- `internal/notifications`: one client per channel, plus email templates and chat cards.
- `internal/recipientlinks`, `internal/entity`: per-recipient portal link resolution through entity-service.
- `internal/slaengine`, `internal/chataudience`, `internal/businessdays`: the SLA breach-alerting engine.
- `internal/paging`, `internal/escalation`, `internal/mailpaging`, `internal/smegitissue`, `flows/`: call escalation and paging.
- `docs/spec.md`: the functional specification of every notification this service sends. `README.md`: architecture, developer guide and configuration.

## Rules for every change

1. This service is a pure consumer. Do not add an inbound HTTP endpoint or inbound auth (see "Why no `Auth` middleware" below).
2. `events.Validate` is the only validation boundary. A new or changed payload gets its validation there, with tests.
3. No secrets in source or config files, and no personal data in logs: log ids and error summaries, never a recipient email or a full record value (see "Security" below).
4. Channel configuration is optional and read with `os.Getenv`. The main event bus settings (`EVENT_HUB_BROKER`, `EVENT_HUB_CONNECTION_STRING`, `EVENT_HUB_TOPIC`, `EVENT_HUB_DLQ_TOPIC`) are required and read with `mustEnv`. Topics read with `envOrDefault` keep their default (for example `CR_EVENT_HUB_TOPIC`). `SRE_EVENT_HUB_TOPIC` and `INCIDENT_EVENT_HUB_TOPIC` are optional and have no default: while one is unset, its separate consumers are not started. Keep that split, and do not make a defaulted or optional setting required.
5. Build spoken call markup with `encoding/xml` struct marshaling, never string concatenation.
6. Before opening a pull request run `go vet ./...` and `go test -race ./...`. When `go.mod` or `go.sum` changes, also run `govulncheck ./...`.
7. Cases and incidents are different entities with different events. Check which family a change belongs to (see the section below).
8. When a change makes a note in a topic file wrong, correct that topic file in the same pull request. Add new feature notes to a topic file, not to this file.

## Why no `Auth` middleware

The only route this service exposes is `GET /health` (Choreo's liveness probe), with no end-user or caller identity to check at all — everything else is Kafka consumption, not an HTTP request. Don't add inbound JWT/Bearer validation, or a new HTTP endpoint that would need it, without confirming this service is meant to have an inbound API surface again.

## Middleware chain

`SecurityHeaders → CorrelationID → Logger → Mux`

- `SecurityHeaders` (`internal/middleware/security_headers.go`): sets `X-Content-Type-Options: nosniff`, `Content-Security-Policy: upgrade-insecure-requests`, and `Strict-Transport-Security: max-age=31536000; includeSubDomains` on every response
- `CorrelationID` (`internal/middleware/correlation.go`): reads `X-CSM-Correlation-ID` from the incoming request or generates a UUID v4; ensures the ID carries a `cns-` prefix (CSM Notification Service) either way, without double-prefixing an ID that already has it; stores the ID in context for the slog handler; echoes the ID in the response header
- `Logger` (`internal/middleware/logger.go`): logs every completed request (method, path, status, elapsed) via slog

`middleware.ConfigureLogger()` must be called at startup — it wraps the default slog handler so every `slog.*Context(r.Context(), …)` call automatically includes `correlationID=<id>` when the context carries one.

## Cases and incidents are different entities

A **case** is entity-service's `POST /cases` and `domain.CaseView`, carried by
the `case.*` events. An **incident** is `POST /incidents` and
`domain.IncidentView`, carried by the `incident.*` events. Both families exist
here and they are not interchangeable: `case.comment_added` and
`incident.comment_added` are different payloads about different entities.
`dispatch` reacts to the case events; `internal/paging` reacts to both: CRE
paging starts from customer cases, SRE paging from SRE incidents and from a
case at S0 (see [`docs/agent-notes/case-paging.md`](docs/agent-notes/case-paging.md)).

**"SRE incident" is not a third thing.** `integrations/sre-alert-ingestion-service`
turns a vendor alert (Azure, Grafana, Site24x7, OpenSearch) into a platform
incident through that same `POST /incidents`, so an alert-born incident is
exactly what the `incident.*` events describe, and the call-escalation ladder
(see [`docs/agent-notes/incident-call-escalation.md`](docs/agent-notes/incident-call-escalation.md)) escalates it like any other. There is no separate SRE entity.

## Running locally

```bash
# from integrations/csm-notification-service
go run ./cmd/server/main.go
```

The server auto-loads `.env` from the working directory at startup (silently ignored if absent).

## Commands

```bash
go vet ./...              # vet
go test -race ./...       # vet + race-detector tests
go build -o server ./cmd/server   # compile
govulncheck ./...         # checks dependencies against Go's official vulnerability database
```

`govulncheck` does call-graph analysis, not just "is a vulnerable package present" — it only flags a vulnerability if your code's own call graph actually reaches the vulnerable function, so a clean result means more than a plain dependency-list scan would. If it errors with `package requires newer Go version go1.26 (application built with go1.25)`, the installed `govulncheck` binary itself was built with an older Go than this module's `go 1.26.0` directive — reinstall it with a toolchain that matches or exceeds that, e.g. from a directory using that toolchain, or `GOTOOLCHAIN=go1.26.5 go install golang.org/x/vuln/cmd/govulncheck@latest` (adjust the patch version to whatever's cached under `$(go env GOPATH)/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.*`), then invoke it the same way if it still misdetects its own Go version.

### Adding a new event type

1. **Payload struct** (`internal/events/events.go`) — add a `<Name>Payload` struct with every field its eventual `Render*` call needs (plus `Recipients []string` if it emails anyone — see `CaseCreatedPayload`), and a new `Type` constant added to `KnownTypes`. If it emails anyone, don't add a pre-built link field — add `ProjectID`/`CaseID` (for `groupByLink`) and, only if there's a specific comment to deep-link to, a `CommentID` (see `CommentAddedPayload`); `dispatch` builds the link itself via `internal/recipientlinks`
2. **Validation** (`internal/events/validate.go`, `Validate`) — add a case decoding and checking the new payload's required fields
3. **Dispatch** (`internal/dispatch/dispatch.go`) — add a case in `Handle`'s switch and a `handle<Name>` method following the existing ones' shape. A type published on a topic this service already consumes (e.g. `sre-events`, read through `HandleShared`) needs no new consumer — the one dispatcher routes on `Type`. A new `googleChatSender` method must also be added to every fake implementing it (`mockGoogleChatSender`, `blockingCaseAcknowledgedChatSender` in `dispatch_test.go`)
4. **Template**, if new — see "Adding a new channel"'s sibling process in `internal/notifications`
5. **Tests** — add validation tests (`internal/events/validate_test.go`) and dispatch tests (`internal/dispatch/dispatch_test.go`) following the existing per-type cases

## Adding a new channel

1. **Client** (`internal/notifications/<channel>.go`) — add `<Name>Config`/`<Name>Client`/`Send<Thing>` following `email.go`'s or `googlechat.go`'s shape, whichever auth scheme is closer
2. **`cmd/server/main.go`** — construct the new client from env vars (use `os.Getenv`, not `mustEnv`, unless the channel truly must be configured for the service to start), and pass it into `dispatch.NewDispatcher`
3. **`dispatch.Dispatcher`** — add a field for the new client, and call it from whichever `handle<Type>` method(s) should trigger it (a new field on an existing event's payload if it needs new caller-supplied data, or a new event type entirely — see "Adding a new event type")
4. **Payload fields**, if the new channel needs new ones on an existing event — add them to the relevant `*Payload` struct in `internal/events/events.go`; there's no `openapi.yaml` schema for these anymore (it only documents `/health` now — see "Event-driven notifications" in [`docs/agent-notes/event-pipeline.md`](docs/agent-notes/event-pipeline.md)), so that struct's own doc comments are the source of truth for the wire shape
5. **Tests** — add dispatch tests for the new channel's send path, following the existing per-type cases in `dispatch_test.go`

## Security

- **Never commit secrets** — client IDs/secrets, webhook URLs, service URLs with credentials, and the Event Hub connection string must not appear in source code or config files; use environment variables
- **No sensitive data in logs** — log only IDs and error summaries; this includes not logging the Event Hub connection string or full record values that might carry PII — every `case.*` payload's `recipients` array is real email addresses now (not a fixed test list), so this applies more directly than before, and `project_contact.invited`'s payload is one real customer contact's email and name (`handleProjectContactInvited` logs `membershipSfId`/`contactSfId`/`projectKey`, never the email). `internal/recipientlinks`'s role-lookup warnings are deliberately keyed on `caseID`/`roles`/`userType`, never the recipient's email — this was a real CodeRabbit-caught PII finding when the code lived in csm-portal-backend (fixed in `ea84cdf2e`); it must not be reintroduced now that the code has moved
- **No app-level inbound auth** — this is intentional (see above), not an oversight; don't "fix" it by bolting on JWT validation without confirming this service is meant to have an inbound API surface again
- **Input validation** — `events.Validate`, called from `dispatch.Dispatcher.Handle`, is now the only validation boundary this service has (no HTTP handler upstream anymore) — keep rejecting unexpected input there (JSON structure, required fields) rather than letting a malformed record reach a notification client
- **TwiML injection** — `MakeCall`'s spoken message is caller-supplied text, not trusted markup. `sayTwiML` (`twilio.go`) builds the `<Say>` document by `encoding/xml`-marshaling a typed struct (`twimlResponse`/`twimlSay`), never raw string concatenation — a message containing TwiML-shaped text (e.g. `</Say><Redirect>...`) must render as literal spoken text, not inject a different verb. `Voice`/`Language` go through the same struct as `xml:"...,attr"` fields, so they get correct attribute escaping too, even though today they're only ever operator-supplied config, not request input. Keep using `encoding/xml` struct marshaling (not string concatenation) for any future TwiML-building code in this package
- **Security fixes in PRs** — describe security-related changes in neutral functional terms only, not called out as security fixes in the title/description
- **Run `govulncheck ./...` on dependency changes** — alongside `gosec` (which only analyzes this repo's own code), run this whenever `go.mod`/`go.sum` changes (a new dependency, or a version bump) to catch known vulnerabilities in the dependency tree itself. It must report 0 vulnerabilities reachable from our code before opening a PR; a vulnerability present in a dependency but not reachable through anything we call is worth noting in the PR but isn't a blocker — see `internal/eventbus`'s `klauspost/compress` bump for a real precedent (GO-2026-5841, upgraded proactively even though unreachable, since the fix was free)

## Topic index

- [`docs/agent-notes/scope-and-recipients.md`](docs/agent-notes/scope-and-recipients.md): read when you need to know what is deliberately unfinished (SMS, dead-letter handling), or how email recipients and their portal links are resolved. Read it with `event-pipeline.md` before changing how the dispatcher groups recipients: it holds the current `customerRecipients` and internal-note rules.
- [`docs/agent-notes/channels.md`](docs/agent-notes/channels.md): read when changing a channel client in `internal/notifications` (email, chat webhooks and their audience routing, voice and SMS) or the entity client that backs link resolution.
- [`docs/agent-notes/event-pipeline.md`](docs/agent-notes/event-pipeline.md): read when changing `internal/events`, `internal/eventbus`, `internal/recipientlinks`, the dispatcher core, durable record dedup (and the `project.reactivated` exception to it, explained in `service-request-onboarding-project-events.md`), default CC and intended-recipient rows, the dead-letter queue, or consumer wiring in `cmd/server/main.go`.
- [`docs/agent-notes/case-events-email-and-chat.md`](docs/agent-notes/case-events-email-and-chat.md): read when changing what a `case.*` or `incident.created` event sends: email templates and rendering fixes, inline images, chat cards per case type, acknowledged, status changed and severity changed reactions.
- [`docs/agent-notes/service-request-onboarding-project-events.md`](docs/agent-notes/service-request-onboarding-project-events.md): read when changing `sr.*` chat alerts, the `project_contact.*` onboarding emails, `project.reactivated`, or the email branding settings (reply-to, support address, logo, company name).
- [`docs/agent-notes/event-driven-paging.md`](docs/agent-notes/event-driven-paging.md): read when changing SME calls for a Git issue (no calls while the saved SME alert setting is off; when it is on, P0 always passes the priority filter and P1 to P3 pass only when the saved priorities list them), alert-email phone escalation, stopping calls by hand, or reporting call chains to entity-service.
- [`docs/agent-notes/sla-engine-core.md`](docs/agent-notes/sla-engine-core.md): read when changing `internal/slaengine` clock registration, state effects, Redis storage, the ticker, pause and resume, reconcile, or the tier re-verification before an alert.
- [`docs/agent-notes/sla-engine-alerts-and-recalculation.md`](docs/agent-notes/sla-engine-alerts-and-recalculation.md): read when changing SLA breach emails and chat cards, which case types alert, chat audience resolution, the Recalculate SLA action, `ReviseClocks`, or incident SLA alerts.
- [`docs/agent-notes/incident-call-escalation.md`](docs/agent-notes/incident-call-escalation.md): read when changing `internal/paging` or `internal/escalation`: the call ladder, the SRE ladder and team schedule, or the Special Ops (SME) page.
- [`docs/agent-notes/case-paging.md`](docs/agent-notes/case-paging.md): read when changing paging that starts from a customer case (`cases.go`).
- [`docs/agent-notes/frustration-detection.md`](docs/agent-notes/frustration-detection.md): read when changing the `case.comment_added` frustration detection.
- [`docs/agent-notes/approval-emails.md`](docs/agent-notes/approval-emails.md): read when changing the `approval.requested` / `approval.decided` emails.
