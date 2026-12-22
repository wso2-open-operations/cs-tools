# CSM AI Integration Service

Go HTTP server (`net/http`, Go 1.26+) that holds **every call the CSM platform makes to Claude**. Today
that is dashboard generation for the CSM portal, email domain classification for csm-scheduled-tasks and
smart incident analysis for entity-service;
other AI features join under `/ai/`. It is the only component with a Claude client, the Anthropic SDK and the model credentials: the CSM portal backend
(`apps/csm-portal/backend`) must hold none of them.

## What lives here and what does not

| Here | In the CSM portal backend |
|---|---|
| The Claude client (gateway base URL, API key, model, timeout, retries) | Authentication and permissions of the end user (`PermWrite` for generation) |
| The catalogue the model reads (built into the binary) | The route the webapp calls (`/dashboards/generate`) |
| Building the prompt (catalogue + the team list the backend sends + prompt + current draft) | Validating what the model wrote (`dashboard.ParseGenerated`, the per-type rules) |
| The call, its timeout, and reading the answer (the JSON objects, a decline, a refusal, a truncation) | The team registry and the team key -> id / name swap; saving and sharing |
| Mapping those outcomes to a stable error vocabulary | The sample generators used when this service is not configured |

The backend sends each request's **team list** (from its `CSM_TEAM_REGISTRY`); this service never reads
the registry itself, so it is configured in one place.

## Routes

| Route | Status |
|---|---|
| `GET /health` | liveness, always 200 |
| `POST /ai/dashboards/generate` | the JSON dashboard generator (`internal/dashboards`, `internal/handler`) |
| `POST /ai/email-domains/classify` | the email domain classifier (`internal/emaildomains`, `internal/handler`) |
| `POST /ai/smart-incidents/analyse` | the smart incident creator's analysis (`internal/smartincidents/creator.go`, `internal/handler/smartincidents_creator.go`) |

### `POST /ai/dashboards/generate`

Body `{prompt, draft?, teams, playbookAnswers?}`: the prompt (trimmed, 1-2000 characters), the dashboard being edited in the
definition file format (the backend's `draftToDefinition`; absent or null on a first message; at most 64 KiB,
the size entity-service allows a saved definition), the teams a dashboard can filter by
(`{key, name, family, field}`, only teams with a group) and the PLG playbook tasks a widget can filter or
group by answer (`{code, name, valueType, options: [{code, label}]}`, `valueType` `SINGLE_SELECT` or
`CHECKLIST`; at most 200, each with 1 to 100 options; absent when there are none). Unknown fields are a 400,
so this service is deployed before a backend that sends a new one. The draft cap bounds what
one call can send the model; the per-user rate limit is the CSM portal backend's.

The service makes one call and returns **every JSON object in the reply, in order** (`candidates`), or the
model's sentence when its last object is the catalogue's refusal shape `{"error": "..."}` (`declined`), plus
`usage`. It does **not** judge the candidates: the backend runs `dashboard.ParseGenerated` from the last one
back and keeps the first that passes, so the per-type rules live in one place. A candidate may carry a
top-level `note` (catalogue section 1: a request that cannot be built exactly gets the closest dashboard, and
the note says what differs); it is passed on like the rest of the object, and the backend takes it off and
starts the chat reply with it. `declined` is only for a request nothing close answers. Errors are `{code, message}`;
the backend maps the code to its own status and user-facing text:

| Status | `code` | When |
|---|---|---|
| 400 | `invalid_request` | the body, prompt, draft, teams or playbook answers |
| 503 | `not_configured` | no `ANTHROPIC_API_KEY` |
| 422 | `refused` | the model refused (stop reason `refusal`) |
| 502 | `truncated` / `unusable` | the reply was cut off / holds nothing usable (no JSON object; for code, no usable code block) |
| 504 | `timeout` | the model call ran out of time (`CLAUDE_TIMEOUT`) |
| 429 | `usage_limit` | the gateway answered 429 (a request, token or spend limit on the AI side), also after the SDK's one retry; the user is told the AI's usage limit was reached, not that it could not be reached |
| 502 | `model_call_failed` | any other call failure, an overloaded gateway (529 / 503) included; a gateway 401/403 is this service's key problem, never passed on |

### `POST /ai/email-domains/classify`

Body `{domain}`, the domain alone: never an email or a local part. Called by csm-scheduled-tasks'
`plg_registration_validation`, which reads the owner's email, keeps the domain and decides role mailboxes
itself. The answer is `{domain, classification, source, usage}`, `classification` being a portal option code
of `REGISTERED_EMAIL_CLASSIFICATION`, decided in this order (`source`):

| Rule | `classification` | `source` |
|---|---|---|
| `wso2.com` or a subdomain | `INTERNAL` | `rules` |
| On the disposable list | `DISPOSABLE` | `rules` |
| A free provider (`gmail.com`, ...) | `PERSONAL` | `rules` |
| Answered by the model in the last 24 hours | the cached answer | `cache` |
| DNS finds no mail server and no address (the domain does not exist) | `DISPOSABLE` | `rules` |
| Otherwise, one model call (`EMAIL_DOMAIN_MODEL`, structured output) | `CORPORATE`, `PERSONAL`, `DISPOSABLE` or `UNKNOWN` | `model` |

- **The disposable list** is a committed copy of the curated disposable-email-domains blocklist (CC0),
  `internal/emaildomains/disposable_domains.txt`, built into the binary: no outbound call. A DISPOSABLE
  answer abandons the signup, so the list changes only by PR, where the diff is reviewed. Refresh it with
  `make disposable-list` (monthly is plenty: a domain not on it yet goes to the model) and never edit it by
  hand. `TestTheCommittedListIsSafe` fails if it names a free provider or a WSO2 domain. A real provider
  the upstream list wrongly carries (`21cn.com`) goes in `notDisposable`, which is dropped on load, and in
  `freeProviders`, so every regenerated list stays corrected.
- **Logs never hold a gateway reply**: the SDK's error text includes the gateway's response body, which
  could echo the domain, so a failed call is logged as its status only (`modelErrorForLog`).
- **DNS never blocks a classification**: only a definite "not found" for both the mail server and the
  address makes a domain DISPOSABLE. Any other DNS failure (a timeout, a refused or blocked query) is logged
  as a warning, without the domain, and the model decides. Names are looked up with a trailing dot, so the
  cluster's search domains are not tried first.
- **The cache** holds model answers only (not `UNKNOWN`), per instance, in memory, at most 10,000 domains.
- **Errors**: 400 `invalid_request` (the body or the domain), 503 `not_configured` (only when the model is
  needed), and the model errors as for dashboards. The caller leaves the
  classification unset and tries again on its next run.
- **The prompt** holds the domain and nothing else; the system prompt says it is not on the small lists. Logs never hold the domain: the classification, `source` and token usage only.

### `POST /ai/smart-incidents/analyse`

Called by entity-service's smart incident flow (`ALERT_SMART_INCIDENT_MODE`) with one window of SRE alerts of one
service and environment. It is RIA's smart incident creator's analysis (its `PromptBuilder` and its Claude client's
`_validateAndSanitize`), ported rule by rule, not copied: the confidence bands (90-100 the failing component, 50-80
one or two hops away, 20-49 a distant symptom, 0-19 unrelated), a separate root cause per cascade layer, the alerts
inside `<alert_data>` tags marked untrusted, plain text only. Two things differ from RIA: the model **groups** the
alerts by root cause (one smart incident per group) instead of describing the window as one incident, and it sees
**only the cleaned fields**.

- **Body** `{service, environment, windowStart, windowEnd, alerts}`: both window times set and the end not before
  the start, 2 to 50 alerts, one per alert type (fingerprint), ids unique, at least one `firing`. Each alert is `{id, number, source, metricName, severity,
  category, state, firstReceivedOn, lastReceivedOn, fireCount}` and nothing else (unknown fields are a 400). Raw
  bodies, the source's alert identifier, delivery ids, URLs, architecture documents, change records, past
  incidents and runbooks are never sent, by decision: alert data must not reach the AI beyond these fields. Even so,
  every field is cleaned again before the call (`cleanInput`): control characters and the boundary tags removed,
  links, email addresses, cloud resource names (ARNs) and IP addresses (IPv4, and IPv6 in any form, compressed
  `fd00::1` included, and one followed by a colon) replaced, and every whitespace run, line breaks included, made one
  space. Only a run that parses as an address is replaced, so a time (`10:30:45`) or a name like `db:ab:cd` stays.
  The service and environment are inside the `<alert_data>` block with the alerts (they come from the alert source's
  payload), never in the instructions around it. The alerts' own ids are not sent: the model sees `alert-1` to `alert-N` in the
  request's order (`promptID`), because cleaning could leave two ids the same (two addresses both read `[ip]`).
- **Grouping rules** (from the Claude tooling POC, where rules in the prompt took the answer from wrong 0/6 to
  right 3/3): a group needs at least two firing alerts, and a firing alert nothing else explains goes in
  `ungrouped`, never a group of its own or an empty one; alerts group only when one failure explains both (a
  dependency read from the sources and metric names, the cause first, its symptoms within 15 minutes); an alert
  that looks recurring with its own pattern stays ungrouped; the root cause names the failing component, and a
  change only when the alerts show one (this service has no change records, by decision).
- **Answer** `{groups: [{title, summary, reasoning, alertIds, rootCauses: [{rank, description, confidenceScore,
  evidence}], leftover}], usage}`. The model answers in a JSON schema (structured output: `groups` and
  `ungrouped`), then `readReply` checks
  it: ids must be ones the model was given, mapped back to the request's ids, and each alert is in at most one group (the first kept group that names it); a group with fewer than two
  firing alerts is dropped (its monitors have recovered, or its one firing alert stands alone; entity-service's
  `smartWindowPlan` drops such a group too), so a resolving alert placed nowhere is not returned; evidence is
  limited to the group's own alerts, and a root cause none of them backs is dropped; confidence is clamped to 0-100; text loses control characters, markup, links
  and the boundary tags and is capped (title 160 characters); at most 50 groups and 20 root causes each. **Root
  causes are ranked in code**, not by the model: confidence, then evidence count, then the earliest evidence alert
  (an alert with no first-received time is left out of that; a cause with none ranks after one with a time)
  (rank 1 is the most likely). Firing alerts the model placed nowhere (neither in a kept group, nor in `ungrouped`
  or a one-alert group) go in one group with `leftover: true` and no root causes, so no alert is lost; an alert
  judged alone is not leftover, and keeps the incident entity-service gave it. No group at all is a valid answer
  (`groups: []`) when the model judged the firing alerts alone. A reply that names no known alert anywhere is
  `unusable`.
- **Errors** as for dashboards: 400 `invalid_request`, 503 `not_configured`, then the model's. entity-service
  retries a failed window and falls back after its last attempt; this service makes one call per request, with
  two SDK retries of its own (the shared client's one is for the interactive calls), so two gateway 503s in a row
  still end in an answer. The timeout bounds the whole call, retries included.
- **Timeout** `SMART_INCIDENT_TIMEOUT`, default 90s, its own (each attempt and the whole call), not `CLAUDE_TIMEOUT`:
  this call is the longest. Keep it under entity-service's smart incident client timeout (120s).
- **Model** `SMART_INCIDENT_MODEL`, default `claude-haiku-5-5` (chosen for its cost per window, 2026-12-15; set
  `claude-opus-5-5` for the most capable grouping), up to 8192 output tokens, the system prompt cached.
- **Logs** hold counts only (alerts, groups, tokens, outcome, duration), never an alert field or the model's text.

### `POST /ai/email-domains/classify`

Body `{domain}`, the domain alone: never an email or a local part. An internationalised domain is converted to punycode first (`golang.org/x/net/idna`); only a domain that cannot be converted is a 400. Called by csm-scheduled-tasks'
`plg_registration_validation`, which reads the owner's email, keeps the domain and decides role mailboxes
itself. The answer is `{domain, classification, source, usage}`, `classification` being a portal option code
of `REGISTERED_EMAIL_CLASSIFICATION`, decided in this order (`source`):

| Rule | `classification` | `source` |
|---|---|---|
| `wso2.com` or `choreolabs.com`, or a subdomain of either | `INTERNAL` | `rules` |
| On the disposable list, or a subdomain of a listed domain | `DISPOSABLE` | `rules` |
| A free provider (`gmail.com`, ...) | `PERSONAL` | `rules` |
| Answered by the model in the last 24 hours | the cached answer | `cache` |
| DNS finds no mail server and no address (the domain does not exist) | `DISPOSABLE` | `rules` |
| Otherwise, one model call (`EMAIL_DOMAIN_MODEL`, structured output) | `CORPORATE`, `PERSONAL`, `DISPOSABLE` or `UNKNOWN` | `model` |

- **The disposable list** is a committed copy of the curated disposable-email-domains blocklist (CC0),
  `internal/emaildomains/disposable_domains.txt`, built into the binary: no outbound call. A DISPOSABLE
  answer abandons the signup, so the list changes only by PR, where the diff is reviewed. Refresh it with
  `make disposable-list` (monthly is plenty: a domain not on it yet goes to the model) and never edit it by
  hand. `TestTheCommittedListIsSafe` fails if it names a free provider or a WSO2 domain. A real provider
  the upstream list wrongly carries (`21cn.com`) goes in `notDisposable`, which is dropped on load, and in
  `freeProviders`, so every regenerated list stays corrected.
- **Logs never hold a gateway reply**: the SDK's error text includes the gateway's response body, which
  could echo the domain, so a failed call is logged as its status only (`modelErrorForLog`).
- **A domain with no DNS records is DISPOSABLE, deliberately.** It applies only to a definitive not-found
  answer for both the mail server and the address; the signup is then abandoned, since a domain that does not
  resolve cannot receive mail. The accepted cost: a brand-new domain whose DNS records do not exist yet is
  abandoned as disposable too. Do not soften this rule without that trade-off in mind.
- **DNS never blocks a classification**: only a definite "not found" for both the mail server and the
  address makes a domain DISPOSABLE. Any other DNS failure (a timeout, a refused or blocked query) is logged
  as a warning, without the domain, and the model decides. Names are looked up with a trailing dot, so the
  cluster's search domains are not tried first.
- **The cache** holds model answers only (not `UNKNOWN`), per instance, in memory, at most 10,000 domains.
  When full it evicts the oldest entry (FIFO), never the whole cache, so a flood of distinct domains cannot flush it.
- **Throttle**: at most 8 classifications in flight (`maxInFlightClassifications`, per instance); beyond that
  429 `busy` with `Retry-After`, before any DNS lookup or model call. Each distinct valid domain costs a DNS
  lookup (up to 3 s) and a model call. The caller treats any non-200 as a failed classification and retries on
  its next run. `busy` is this service's own limit; `usage_limit` (also 429) is the gateway's.
- **Errors**: 400 `invalid_request` (the body or the domain), 503 `not_configured` (only when the model is
  needed), and the model errors as for dashboards. The caller leaves the
  classification unset and tries again on its next run.
- **The prompt** holds the domain and nothing else; the system prompt says it is not on the small lists. Logs never hold the domain: the classification, `source` and token usage only.

## Model settings

`ANTHROPIC_API_KEY` (a secret) and `CLAUDE_BASE_URL` go together: the key is the CSM AI gateway's, so
**`CLAUDE_BASE_URL` is required whenever the key is set**, and a key without it fails the start
(`loadConfig`). `CLAUDE_API_KEY_HEADER` names the header the gateway reads the key from (default `x-api-key`,
the SDK's): an Agent Manager AI gateway reads the one its provider's Security tab names, `API-Key` by default,
and answers 401 "Valid API key required" to a key in `x-api-key`. When it is set, `x-api-key` is not sent
(`claude.NewClient`), so the key goes no further than the gateway. There is deliberately no fallback to the Anthropic API's own address: with the gateway's
key it would start looking healthy and fail every call. Without a key the service still starts with model
calls off (the AI routes answer 503 `not_configured`), so a local stack needs no secrets. In Choreo both
are set per environment in Configs & Secrets (the key as a secret).

## Auth model

- **Inbound: no authentication in the application.** The Choreo endpoint is **Organization**-visible
  (`.choreo/component.yaml`), and the callers are the CSM portal backend, csm-scheduled-tasks and entity-service, all
  through the platform's shared OAuth2 client-credentials app (the same pattern as
  `csm-notification-service`). The backend has already authenticated and authorised the end user. Do
  not make the endpoint Public, and do not add end-user token validation here without confirming that
  assumption has changed.
- **The end user's id is forwarded, for the logs only.** The backend sends the signed-in user's id
  (never their email) as `X-CSM-User-ID`; `middleware.UserID` puts it in the context and the log handler
  adds it to every line as `userID`. Nothing is authorised by it, and the model call is the same for
  every user. A header over 128 characters is ignored.

## Token usage log

Every model call writes one line, `dashboard generate: token usage` (`logUsage` in
`internal/dashboards/generate.go`), `email domain classify: token usage` (`internal/emaildomains`) or
`smart incident analyse: token usage` (`internal/smartincidents`, which adds `alerts` and `groups`), whatever
its outcome, since every reply spends tokens:

| Field | |
|---|---|
| `userID`, `correlationID` | added by the log handler from the request (the same keys as the CSM portal backend's lines) |
| `model` | `CLAUDE_MODEL`, or `EMAIL_DOMAIN_MODEL` for a domain, or `SMART_INCIDENT_MODEL` for a smart incident |
| `outcome` | `ok`, `declined`, `refused`, `truncated`, `unusable`, `usage_limit` (no reply: the gateway's 429, with 0 tokens), or `failed` (no reply: any other gateway error, a connection failure or a timeout, with 0 tokens) |
| `stopReason` | the model's, empty when `failed` |
| `inputTokens` | input neither read from nor written to the prompt cache: mostly the user message once the system prompt is cached (see "Prompt caching") |
| `cacheCreationInputTokens`, `cacheReadInputTokens` | input written to / read from the prompt cache: the system prompt, on a call that found no cache / within its lifetime |
| `outputTokens` | the reply's |
| `durationMs` | the model call alone, the SDK's retry included |
| `estimatedCostUSD` | smart incident line only: the call's cost at list price, from the four token counts and `modelPrices` in `internal/smartincidents/creator.go` (Haiku 5.5's higher price over a 100K-token prompt included). An estimate for the log, not a bill: a gateway may charge differently. A model not in the table logs `costEstimate: unknown model` instead; add its price there |

The line goes to the service's log (stderr), like every other line, so in Choreo it is under the
component's Observability -> Logs; search for `token usage`, or a `userID`. No file is written: a
Choreo container's file system is read-only apart from `/tmp`, which a restart wipes. A request that
fails before the call (an invalid body, `not_configured`) writes no usage line.

## Prompt caching

The system prompt (the catalogue, the Teams section and the PLG playbook answers section) is the same for every user and call of one
deployment (the playbook answers change only when a PLG admin edits a playbook, and the backend sorts them), so `Generate` marks it with `cache_control` (`ephemeral`, the default 5-minute lifetime, renewed
by each hit). A call within that time reads it at the model's cache-hit price (0.05 times the input
price on Sonnet 5.5, the default, and Opus 5.5; 0.1 times on most other models); the first call after it
expires writes it at 1.25 times. Generation happens in short sessions (a prompt, then follow-ups), so the
5-minute lifetime fits: a 1-hour cache would cost 2 times at the start of nearly every session. Anything
that changes per request must stay after the system prompt (the prompt and the draft are in the user
message), or no call would find the cache. A deployment's input is `inputTokens` plus the two cache counts
of the token usage line; a warm call shows most of it in `cacheReadInputTokens`.

## Catalogue

The model is given a catalogue: what a dashboard definition may contain, written for the model
(`internal/catalogue/catalogue.md`). It is **built into the binary** (embedded at build time) and nothing
at run time replaces it: a catalogue change is a code change, reviewed like one, and reaches a deployment
with the next build. `CATALOGUE_DIR` and `CATALOGUE_FILE`, which once named a mounted copy, are no longer
read; a deployment still setting either starts normally and logs a warning naming them, so they can be
removed.

**Editing `catalogue.md` can break a backend test, by design.** The backend's
`TestParseGenerated_TheCatalogueExampleIsValid` (`apps/csm-portal/backend/internal/dashboard`) reads this
file and runs its section 10 example through the backend's own check, and
`TestParseGenerated_TheCatalogueTimeCardTotalsExamplesAreValid` does the same for every grouped time card
example in section 5a (at least three), and `TestParseGenerated_TheCataloguePlgExamplesAreValid` for every
PLG example in section 5e (filling in `id`, `displayName` and `gridWidth` when the example leaves them
out), so the catalogue and the rules that judge the model's output cannot drift apart. After editing it, run the backend's
`go test ./internal/dashboard`, then the three steps above. In the local stack, an edit to the built-in catalogue needs this service's
image rebuilt (`docker compose up -d --build csm-ai-integration-service`), not the backend's.

**The chat tells users what they can ask about.** The webapp's `GenerateChatPanel` (`ASK_ABOUT`) lists, in
plain words, the data types and filters this catalogue supports. It is not generated from this file: a data
type or filter added here (or taken out) is changed in that list in the same change.

**The model writes names as the user wrote them.** Products, versions, projects (key or name),
customers (name or account number) and regions (the customer's sales region) are written as the request gives them, never ids; the backend
resolves them after the reply and tells the user when one names nothing or several, so the catalogue
never asks the model to refuse a name as not exact (the backend's
`TestParseGenerated_TheCatalogue{Product,ProductVersion,Project,Region}ExamplesAreValid` run section 7's
examples through its check, as the tests above do for theirs). An edit's draft holds the resolved `projectId` /
`accountId` filters, which the model keeps as they are. The `{"error": ...}` text is shown to the user
(section 1: at most two plain sentences, no field names or catalogue words), and a "not", "except" or
"without" the catalogue has no filter for is declined rather than dropped. Never put a real customer's
name, project key or account number in the catalogue: the repository is public; the examples use
made-up or seed names.

The Teams section is not in the file: the backend sends the team list with each request and
`internal/teams` appends it to the catalogue (the same text the backend wrote before the move). Nor is the
"PLG playbook answers" section: the backend reads the playbooks with each request and `internal/playbooks`
appends their tasks and answer codes after the Teams section, so the catalogue's section 5e names no code
of its own beyond an example; the backend checks every code the model writes against the same list.

## Conventions

- Middleware chain: `SecurityHeaders -> CorrelationID -> UserID -> Logger -> Mux`, as in
  `csm-integration-service` plus `UserID`. Correlation IDs carry the `cai-` prefix.
- **No prompts, drafts or model answers in logs.** They are users' text; log lengths, token counts,
  outcome and duration only.
- The server's `WriteTimeout` follows the model's: the longer of `CLAUDE_TIMEOUT` and `SMART_INCIDENT_TIMEOUT`
  plus a minute, never under two minutes
  (`writeTimeout` in `cmd/server/main.go`), because a generate call waits for the model. The backend's own
  client timeout (`CSM_AI_INTEGRATION_SERVICE_TIMEOUT`, 55 s) must stay above `CLAUDE_TIMEOUT` (45 s).
- Update `openapi.yaml` with every route change: Choreo's gateway publishes it and answers 404 for an operation it
  does not list, before the request reaches the service (the smart incident analysis was unreachable on dev that way
  until 2026-12-19). Routes live in one list, `routes()` in `cmd/server/routes.go`; `TestRoutesInOpenAPI` fails when
  that list and `openapi.yaml` disagree, and `TestSmartIncidentSchemasMatchTheCode` when the smart incident schemas
  and the Go types' JSON fields do (the handler rejects unknown request fields, so a field only the spec lists is a 400).

## Commands

```bash
make test    # vet + race-detector tests
make build   # tests, then compiles ./cmd/server
```

Run gosec and govulncheck before a PR, as for the other Go services.
