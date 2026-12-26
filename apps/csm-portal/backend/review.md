# Pre-PR self-review checklist — csm-portal/backend

Run this against the staged diff before every commit, and against the branch diff versus the target branch before opening or updating a PR
(after a commit the staged diff is empty), touching this app. Check every item
below and call out anything that matches as a finding before proceeding to commit or open the PR — don't
just silently fix and move on, say what was found and why.

Every item here comes from this codebase's own documented failure history (`CLAUDE.md` has dozens
of "a real, reported bug" / "found live" write-ups) — not generic code-review advice. If a new
failure class turns up during review that isn't on this list, add it here in the same style
(short, one line, grounded in what actually happened) so the next review catches it too.

## Cross-cutting

- [ ] No secret, token, webhook URL, or `.env`/`Config.toml` staged in the diff.
- [ ] No PII (customer/user email, name, phone) in a log line — IDs and sanitized summaries only.
- [ ] No raw upstream error body / driver error echoed to a caller — it can leak schema internals
      or an upstream's internal message.
- [ ] Every SQL value is parameterized — never string-interpolated, even for a value that "can't"
      contain user input.
- [ ] New/changed endpoint has an access-control check — route-level permission, or an in-handler
      check if the route is shared across audiences. Don't assume the route floor alone is enough.
- [ ] New behavior has a test exercising it, not just a happy-path smoke test.
- [ ] If this diff introduces a new convention/pattern/gotcha, `CLAUDE.md` is updated in the same
      PR — don't leave the next reader to rediscover it. Keep the addition short.
- [ ] `gosec -fmt=text ./...` and `govulncheck ./...` both clean before opening the PR (`GOTOOLCHAIN=auto`
      for gosec; bump `go.mod`'s `go` directive to the latest `1.26.x` patch if the only finding is
      a stdlib CVE tied to the toolchain version). A finding that is a false positive is silenced with
      `// #nosec Gxxx -- reason` on the flagged line: gosec ignores `//nolint:gosec` (golangci-lint's
      syntax), which left two config-file reads flagged while looking suppressed.
- [ ] A string constant whose name contains "cred" (`...AICredits...`) is flagged by gosec as a hardcoded
      credential (G101); gosec must still report 0, so name it after what it is (`...AIUsage...`).
- [ ] Commits/PR carry this session's attribution lines, not an older convention from memory.
- [ ] `git fetch upstream dev-app-csm-portal` + `git merge-tree --write-tree HEAD upstream/dev-app-csm-portal`
      checked clean before pushing — the target branch moves fast; don't trust a merge that was
      clean an hour ago (see the repo-root `CLAUDE.md`).
- [ ] No real name/email/URL/org-specific identifier copied from a screenshot, pasted log, or API
      response into code, tests, docs, or commit/PR text — use a generic placeholder.
- [ ] No ticket/issue number or repo name cited in a code comment — explain the why directly.
- [ ] A per-route `http.NewResponseController(w).SetWriteDeadline(...)` does nothing here: the logger's
      response writer has no `Unwrap`, the error is ignored, and the 60 s REST write timeout still applies — keep a
      route's own deadline under it (found reviewing the GitHub asset proxy).
- [ ] Every `route(...)` added in `cmd/server/main.go` has its path in `openapi.yaml`. Choreo's gateway serves only
      the paths in that file, so a route missing there answers 404 with no CORS header (the browser shows
      "Failed to fetch") even though the handler exists — `POST /projects/{id}/contacts/remove` did this.
- [ ] A route that forwards to entity-service declares 503 in `openapi.yaml`: an upstream 502, 503 or 504 is answered as one
      (the monthly-active-users route declared none; caught in review).
- [ ] An error answered after an irreversible call is not documented as "nothing changed": the change may be applied and unrecorded (caught in review on the customer upgrade).

## API design and naming

- [ ] New endpoint: name/shape checked against GitHub's REST API conventions
      (https://docs.github.com/en/rest) — plural-noun resources, nesting for ownership, the HTTP
      verb carries the action (no verbs in paths), consistent query-param names.
- [ ] Before adding an endpoint, checked whether an existing one can serve it (an optional
      filter/field). Reuse only if existing callers' behavior and response shape stay unchanged.
- [ ] Non-breaking for others: existing routes, request/response fields, status codes, enum values and
      columns are unchanged or only added to. A removal/rename/tightening needs a stated migration plan.
- [ ] Methods, variables and types are named for what they mean (`caseID`, `fetchOpenCases` — not
      `id2`, `doStuff`) and follow Go idiom (MixedCaps, no package-name stutter).

## Access control

- [ ] A new route picks the narrowest correct `Perm*` for `route(...)` — don't default to
      `PermWrite` for something that should be `PermAdmin`-only or gated by a dedicated role.
- [ ] A permission that only applies to part of a shared endpoint's body (not the whole route) is
      checked in-handler by inspecting the decoded/raw body keys case-insensitively — a check that
      only looks for one exact key spelling can be walked around, since the upstream JSON decoder
      matches case-insensitively.
- [ ] A new `AUTH_<ROLE>_ROLES` env var has no default — an unset/empty value must mean "nobody
      holds this role," never "everyone does," and startup should warn about it.
- [ ] A check deciding "may this caller act on a resource they didn't create" is a real author/role
      comparison in this backend, not assumed to already be enforced by a downstream service that
      in fact performs no such check of its own.
- [ ] A field this backend injects into a forwarded body from the URL (`referenceId`, `asAdmin`, …)
      first deletes every caller spelling of that key under `strings.EqualFold`, not just the exact
      one — Go marshals map keys sorted and the upstream decoder lets the last case-insensitive
      match win, so a caller-sent `referenceid` sorted after the injected value and overrode it
      (caught in review on the incident-comment route).
- [ ] A body rewrite or check keyed on an exact JSON key (`filters`, `searchQuery`) also covers the other casings the upstream decoder accepts, and a key spelled twice is refused: `{"Filters":{...}}` skipped the user-search email drop (caught in review on the Asgardeo ID search).
- [ ] A failed SCIM call logs `scimFailureCause(err)`, never the raw `err`: its text carries up to 256 bytes of the response body (missed on the Asgardeo ID lookup, caught in review).
- [ ] A failed WSO2 Cloud Directory call logs `directoryCause`, never the transport error: its text carries the request URL and the token endpoint's answer (caught in review).
- [ ] A per-user limit counts the upstream calls a request makes, not the request: a WSO2 Cloud lookup with no `?region=` can ask every region (it was counted once; caught in review), and never less than that to fit a low limit: a setting that cannot hold one request fails startup.
- [ ] A route that applies something without waiting for approval checks the permission approving needs, not only the one for raising it: a customer upgrade was applied for anyone with `PermWrite` (caught in review).
- [ ] A retried write that is refused with a 409 is read again before it is called a failure: the first attempt may have been recorded and only its answer lost (caught in review on `/resolve`).

## Upstream passthrough

- [ ] A raw `[]byte` passthrough response doesn't leak an internal field a customer-portal-facing
      API already redacts — recheck if the same data shape is reused anywhere outside internal
      staff view.
- [ ] A new upstream error path uses `mapUpstreamErrorGeneric` by default; only use `mapUpstreamError`
      (which echoes the upstream message) for the handful of PATCH/lifecycle endpoints where the
      upstream 4xx reason is genuinely caller-actionable.
- [ ] An upstream client built on `clientcredentials` stops at the first redirect (`CheckRedirect`) on both
      clients: the API client (`oauth2.Transport` adds the token to every hop) and the token client passed in as
      `oauth2.HTTPClient` (Go copies its Basic-auth client secret to a same-host redirect, plain http included).
      Found moving the alert-core client off its shared token.
- [ ] A body forwarded to entity-service after an irreversible step (a WSO2 Cloud change) is checked first as
      entity-service decodes it (unknown keys, trailing data) — the approval body was once checked only for
      `status`, so a body entity-service refused left the change applied and unrecorded.
- [ ] An irreversible change applied before its decision is recorded holds a claim from before the change
      until the record is written, so a reject, cancel or second approval cannot land in between.
- [ ] A setting keyed by a name the upstream owns (WSO2 Cloud product codes) is checked against a real environment's
      answer, not only a fake's: `WSO2_CLOUD_ENTERPRISE_PLANS` used `identity`/`integration` while Dev's subscriptions say
      `identity-platform`/`integration-platform`, so every upgrade form refused until the keys were corrected.
- [ ] A filter/search param added to a handler is verified against a real, locally-run upstream
      service — not just a hand-written fake — before trusting that it actually narrows results.
      A fake proves the Go code calls the client correctly; it never proves the filter works.

- [ ] A field a route ignores (`expectedUpdatedOn` on an ABT space create) is dropped before the body is validated, or a
      garbled value 400s a request that would never use it.
- [ ] A shape check does not borrow another route's pattern for a value with a wider source: `rotaTeamKeyRe` refused
      ABT team keys with spaces (0152 derives `team.key` from the lower-cased name), which entity-service accepts.

## Config / vocabulary

- [ ] `CSM_TEAM_REGISTRY` / `CSM_USER_ROLES` stay flat single-line strings — no nested-collection
      config; the deployment platform can't deploy one.
- [ ] A new `CSM_MIGRATION_*` cutover flag is off unless its value is exactly `"true"`, and "off"
      means the route/handler isn't constructed at all, not merely a no-op at call time.

## Routing

- [ ] A new route pattern is checked for `net/http.ServeMux` ambiguity against existing patterns
      with a similar wildcard shape — an ambiguous pair panics the whole server at startup, and has
      actually done so in production in this family of backends (see the equivalent entry in
      customer-portal/backend's own `review.md`).
