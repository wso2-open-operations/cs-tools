# Pre-PR self-review checklist — entity-service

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
- [ ] A warning raised from a SQL trigger or function names SQLSTATE, never `SQLERRM`: some errors quote the value that was refused, and the server log has more readers than the table it guards (found reviewing the fail-open audit trigger).
- [ ] An approval rule (a second person, only the owner may cancel) is checked in the service on the row as it is under its lock, never only by hiding a button, and an approval re-checks what it applies: the target may have changed since the request (found building the audit change requests).
- [ ] No raw upstream error body / driver error (`pgErr.Detail`, a raw `err.Error()`) echoed to a
      caller — it can leak schema internals or an upstream's internal message.
- [ ] Every SQL value is parameterized — never string-interpolated, even for a value that "can't"
      contain user input.
- [ ] New/changed endpoint has an access-control check — route-level permission, or an in-handler
      check if the route is shared across audiences. Don't assume the route floor alone is enough.
- [ ] New behavior has a test exercising it, not just a happy-path smoke test.
- [ ] A live-database test (`ENTITY_TEST_DATABASE_URL`) deletes only the rows it created, when it
      ends: one cleared every saved ABT space and left "Abtfix" teams in CSM Portal's dropdown.
- [ ] Live-database tests run against a throwaway database, never a stack's working one: running the
      whole `internal/repository` package on the local stack's `csm_platform` deleted its seed users.
- [ ] If this diff introduces a new convention/pattern/gotcha, `CLAUDE.md` is updated in the same
      PR — don't leave the next reader to rediscover it. Keep the addition short.
- [ ] `gosec -fmt=text ./...` and `govulncheck ./...` both clean before opening the PR (`GOTOOLCHAIN=auto`
      for gosec; bump `go.mod`'s `go` directive to the latest `1.26.x` patch if the only finding is
      a stdlib CVE tied to the toolchain version).
- [ ] Commits/PR carry this session's attribution lines, not an older convention from memory.
- [ ] `git fetch upstream main` + `git merge-tree --write-tree HEAD upstream/main` checked clean
      before pushing — `upstream/main` moves fast; don't trust a merge that was clean an hour ago
      (see the repo-root `CLAUDE.md`).
- [ ] No real name/email/URL/org-specific identifier copied from a screenshot, pasted log, or API
      response into code, tests, docs, or commit/PR text — use a generic placeholder.
- [ ] No ticket/issue number or repo name cited in a code comment — explain the why directly.
- [ ] An HTTP client error is not printed whole when its URL may carry a key (a query token, a user in the URL): a
      `*url.Error`'s text includes the full URL, so show its cause and the host only (found in the alert e2e suite's
      `ALERT_E2E_EDGE_URL` diagnostics).
- [ ] A per-request context deadline longer than `REQUEST_TIMEOUT` / `SERVER_WRITE_TIMEOUT` (60 s by
      default) never takes effect — the middleware and the server cut the request first; size it under them
      (found reviewing the GitHub asset proxy).

- [ ] A description with a comma or colon inside a one-line `{...}` schema in `openapi.yaml` is quoted: unquoted, the comma
      ends the value and the rest becomes an empty key, so the file parses but the gateway refuses the spec ("Unable to
      parse the swagger definition", `periodStart` of the product discussion dashboard). Run `.github/scripts/check-openapi-specs.py`.

- [ ] A change to which days a Team Schedule window is worked (the special rotation) reaches every place that asks: `applyRangeTx`, the
      import's overlap check (`worksOn`) and leave cut (`cutLeaveUnderAssignment`), move rows (`team_schedule_shift_works_on`), readiness
      and the portal's grid; the import once cut leave from special days that `applyRangeTx` then skipped, so the leave was lost.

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
- [ ] A new route is in `openapi.yaml` (`routes_contract_test.go`) and the file still parses as YAML:
      that test reads paths only, so an unquoted `: ` in a description broke the document unnoticed.

## Nullability / scanning

- [ ] A newly-read column that is nullable in the schema is scanned into a pointer local, never
      directly into a non-pointer struct field — `NULL` into `*string`/`*time.Time` etc. is fine,
      into a plain field panics (`cannot scan NULL into *string`). This has crashed multiple search
      endpoints in production.
- [ ] A field read from an optional column keeps a pointer on the wire (or `stringOrEmpty`/
      equivalent default) rather than silently becoming `""` for "unset" and a real empty string
      both — don't collapse "absent" and "empty" unless the field already doesn't need to tell
      them apart.

## Joins

- [ ] A join onto an optional relationship (deployment, project, account, a second extension table)
      is `LEFT JOIN`, not `INNER JOIN` — an `INNER JOIN` on an optional FK has caused false 404s
      and silently dropped valid rows from search results more than once here.
- [ ] A query added to one of a pair of structurally-identical statements (e.g. a COUNT and its
      matching page query, or `GetByID` vs `Search`) selects the same columns/joins as its sibling
      — drift between the two has produced a `total` that disagrees with the rendered list.

## Enums

- [ ] A new Postgres enum value/column written or filtered from Go confirms the Go string's case
      matches the Postgres label exactly (`UPPER_SNAKE` vs lowercase is the usual mismatch), or
      goes through an explicit `xToEnum`/`xFromEnum` mapping function when the two vocabularies
      don't line up 1:1 (severity S0-S4 vs catastrophic/critical/etc. is the canonical example).
- [ ] A value bound into a `WHERE` clause against an enum column is compared as the column's own
      type, not cast to `::text` first — a `::text` cast defeats that column's index.

## Migrations

- [ ] New migration is `NNNN_<description>.sql`, forward-only, one file, in `migrations/` — never
      the old `000NNN_x.up.sql`/`.down.sql` shape.
- [ ] Picked the next free number by checking `operations/csm-sync-service/migrations/` too when
      the migration touches a shared table — not just this repo's own highest number. A second
      PR adding a migration at the same moment is also normal; don't assume a number collision in
      review means something is wrong (filename is the tracking key, not the number).
- [ ] An `ALTER TYPE ... ADD VALUE` is the only statement in its file (can't share a transaction
      with a later statement using the new value).
- [ ] A migration that defines or touches an RLS policy goes in the `1NNNNN_*.sql` track, not the
      4-digit sequence.
- [ ] A `register_audit` (0295) table is written in a transaction that sets `app.audit_actor`
      (`nameTheActor` sets only `app.actor`); a table holding a secret is `exclude_from_audit`ed.
- [ ] A SQL function that deletes data on a schedule (`audit_delete_expired_partitions`) refuses an argument that would
      delete everything (a retention of 0 or less put the cutoff in the future), and a test pins its boundary
      (a partition ending exactly at the cutoff goes, the next one stays).
- [ ] Renaming an already-applied migration file is never done — the filename is the identity; a
      rename makes it look new and re-run from scratch.
- [ ] A migration is changed in place only while it has never left the branch: a database that ran
      it keeps the old shape silently (`CREATE TABLE IF NOT EXISTS` skips).

## Access / security

- [ ] A new endpoint that touches case/project/account data calls `AccessService.ResolveScope`
      (or inherits it) rather than assuming every caller may see everything — most endpoints in
      this codebase still don't do this; don't add a new one to that pile without checking.
- [ ] A new table protected by row-level security is written to under the caller's own identity
      context, not as a superuser/bypass path, unless there's a documented, deliberate reason
      (internal ingest, migration backfill).
- [ ] A branch of `ResolveScope` / `scopeForUser` that returns an `Unrestricted` scope with no `ViewerEmail`
      sets `AuditActor` to the person when there is one (never `ViewerEmail`, which `user_service.go` reads
      as "CSM portal caller") — staff using a portal had no email on their scope, so the audit log named
      the database role. A CSM portal scope already carries the person in `ViewerEmail` and leaves
      `AuditActor` empty: the audit trigger falls back to `ViewerEmail`.
- [ ] A customer-visible response doesn't leak an internal-only field (WSO2 team routing, Salesforce
      ids, another customer's data) — check the field against what the BFF layer is expected to
      trim, don't assume entity-service's own shape is already customer-safe.

## PATCH / request-shape correctness

- [ ] A PATCH with mutually-exclusive field groups validates the combination before writing
      anything — a new field slotted into an existing "exclusive" or "combinable" bundle without
      updating the count/check has let an invalid combination silently go through before.
- [ ] A dynamic value formatted into a Chat-card/HTML-ish string goes through the existing escaping
      helper (`caseAlertLine` or equivalent) — a raw `%.2f` against an already-`fmt.Sprint`-ed value
      produces a literal `%!f(string=...)` in production output; format numbers before handing them
      to the helper.

## Event-driven / idempotency

- [ ] A new Kafka/event-driven side effect has its own claim/release key if it can be retried
      independently of the record's primary success path — a side effect with no tracking of its
      own gets repeated (a second Chat post, a second email) when an unrelated part of the same
      handler keeps failing and retrying.
- [ ] A claim is released on `NoMoreRetries`/final-attempt semantics, never on a single concurrent
      call's own success alone — two in-flight calls for the same record is a real, recurring race
      in this codebase, and releasing too early lets a losing call's retry resend something a
      still-in-flight winner already sent.
- [ ] An Idempotency-Key replay checks the stored command's *payload direction*, not just its kind
      — a close and a re-open are both SET_STATE, so a key reused across them replayed the wrong
      command until the repository and the service both compared the payload state (found reviewing
      product discussion re-open).
- [ ] An Idempotency-Key replay also checks the requester and the request body against the stored
      command — keyed on (work item, key) alone, a different body or another user's reuse of the key
      returned the earlier command as if it were theirs (found reviewing product discussion writes).
- [ ] JSON `null` decodes into a nil map or slice with no error, so a decoded map is checked for nil before
      anything writes to it; a write to a nil map panics, and in a background consumer one bad payload stops the service.
- [ ] A Service Bus peek-lock consumer renews each message's lock from pickup through settlement; time spent in a
      local buffer or a slow database counts against the lock just like processing does.
- [ ] A cleanup that reads rows, acts on them, then deletes by a broader predicate does not delete
      rows committed in between (Read Committed gives each statement a new snapshot) — the holiday
      tag cleanup forgot a placement whose tag it never saw, orphaning the tag; a writer acting on
      data read earlier rechecks it (and locks it) in its own transaction.
- [ ] A queue consumer completes (ACKs) a message only after its rows commit (the alert consumer: and after its
      `alert.created` is published), and renews the message's lock or visibility from pickup through settlement; time
      a message waits in a local buffer counts against the lock.
- [ ] A consumer that gives a message back on a downstream failure (a publish) stops receiving while it keeps failing
      (the alert consumer's breaker), or an outage burns every message's delivery count and dead-letters them.
- [ ] A write through another service while a transaction is open (an incident work note under the alert fingerprint
      lock) commits on its own: mark what it covered in the open transaction, and say which way a crash between the two
      fails (the alert notes: written twice, never lost).
- [ ] A mode or flag that turns on a producer (a consumer storing rows, an outbox sweep) also starts whatever acts on
      its output, or is refused; stored alerts that nothing turns into incidents are silently lost pages.
- [ ] A SQL parameter whose only uses are in `CASE` branches or next to `NULL` has an explicit cast (`$4::timestamptz`);
      Postgres infers `text` and the statement fails at runtime, which a unit test with a fake repository never shows.
- [ ] A kafka-go producer on a latency path sets `eventbus.Config.BatchTimeout` to a few ms: the default holds a lone
      record for a second (seen in the first alert.created publisher, and in every `incident.created` until it got
      `eventbus.PromptBatchTimeout`).
- [ ] A long poll or other network call made while holding shared capacity (intake tokens, a lock) has its own deadline:
      SQS `WaitTimeSeconds` bounds only the broker's wait, not a stalled connection or the SDK's retries.
- [ ] Receivers of different priorities do not draw from one shared capacity pool: a standard long poll on an empty
      queue held the tokens a priority message needed (the alert consumer now gives each tier its own half).
- [ ] An event's time comes from its source (the gateway's `received_at`, then the queue's enqueue time), never from when
      it was processed: a redelivered fire stamped late sorts after the resolve that cleared it.
- [ ] Text from an outside payload is cleaned of NUL characters and invalid UTF-8 before it reaches a `text` or `jsonb`
      column; otherwise one bad field makes the database refuse the whole batch, and the good alerts with it.
- [ ] A kafka-go consumer group joins only once its topic exists (`eventbus.Consumer.Run` waits for it): a member that
      joined while the Event Hub was missing was assigned nothing and never rebalanced, so the alert processor read
      nothing until a restart, and `WatchPartitionChanges` did not cover it.
- [ ] A redelivery checks whether its message is already stored before it takes ids from a sequence: `ON CONFLICT DO
      NOTHING` still uses up the ids reserved for it, and the alert numbers had a gap per redelivery.
- [ ] A message is deduplicated on the id its sender keeps across retries (the gateway's `delivery_id`), not only on the
      queue's message id, which a re-send to another queue does not keep.
- [ ] A key taken from a sender's field and a key the code builds share one column only if they cannot collide (the
      gateway's `delivery_id` may not contain the `/` every `<queue>/<message id>` key has), and a change of key looks the
      row up under the old key too, or a message stored before the change is stored again after it.
- [ ] A kafka-go call made on its own connection (a partition lookup) closes that connection when its context ends:
      kafka-go bounds the TCP and TLS handshakes by the context but not the SASL handshake.
- [ ] A table rename or move in a 4-digit migration keeps every RLS-track (`1NNNNN`) file that names the old table working on a
      fresh database (phase 2 runs after every 4-digit file, so it finds only the new name) and re-makes anything keyed
      by the table's name, such as its `audit_config` exclusion; moving the alert pipeline off `sre_alert` needed both
      (100029_sre_alert_rls was removed, and 0315 excludes `alert` from the audit log).
- [ ] A limit on what a new alert may join (the open-incident age cap) applies to firing alerts only: a resolving alert
      raises nothing, so a capped lookup drops it and leaves an incident older than the cap with no recovery note.
- [ ] A retried job keyed by an idempotency tag stores the decision the tag names before acting on it: the smart
      incident worker asked the model again on every retry, so `[smart:<window>:<group>]` found an incident made for a
      different grouping; a failure that is not the decider's (a create) also counts against the attempts, or it retries forever.
- [ ] A background loop's look-back is longer than anything else in that loop can block, or runs in its own loop: the smart
      incident flush (an AI call of up to 120 s per window) shared one goroutine with a 4.5-minute assignment look-back.
- [ ] A value another service returns is checked against what the table allows (a CHECK, a primary key, a column length)
      before it is stored: one duplicate rank or confidence of 150 from the model would fail the window's write on every retry.
- [ ] An update that writes a row and its secret table (a webhook URL) does both in one `inTx`,
      or a failed second write leaves new fields beside the old URL.
- [ ] An update re-validates a reference (a team key) only when it changes, or a sync that
      reclassifies the target locks the row for good.
- [ ] A create that leaves out a scope field (`teamKey`) is refused, not read as the widest scope.
- [ ] A blank value that trims to the widest scope (`teamKey` " " → every ABT) is refused; only the explicit empty value means it.
- [ ] A create or update returns what its own transaction saved, not a read after commit: a failed re-read told the client a committed create failed, and a retry made a second ABT space.
- [ ] A PATCH merges absent fields into the row under its lock (`FOR UPDATE`, then a fresh read), not into a copy read earlier, or it puts back a field a concurrent change set (the ABT space's team).
- [ ] A read that pairs rows from several tables for another service (ABT spaces with their webhook URLs and the ABT list) takes them from one snapshot, and leaves out rows whose reference no longer qualifies.
- [ ] An `exclude_from_audit` on a table holding a secret also stores the secret column as excluded (`register_audit` first): the audit admin screen offers to turn an excluded table on with its stored columns (0345).
- [ ] A result saved after a slow outside call is saved only if what the call used is still current (the ABT test card checks `webhook_set_at`): a URL replaced mid-test was shown as tested.
- [ ] A claim before an outside call checks that what was read is still current too (the ABT test claim compares `webhook_set_at`): a URL replaced between the read and the claim got a card and started the cooldown.
- [ ] A reference checked before a write's transaction is checked again inside it, with its row held (`FOR SHARE`): a sync could reclassify an ABT team between the service's read and the ABT space's insert.
- [ ] A role that is given per team (`americas_team_lead`) grants only with the team it is on: the ABT spaces let that role on any CRE team manage every space.
- [ ] A migration step that writes a setting an admin can change later (`exclude_from_audit`, `register_audit`) is guarded so a re-run keeps the admin's choice: re-running 0343 switched the ABT webhook table's auditing back off.
- [ ] A live-database test of lock waiting waits until the second transaction is seen waiting (`pg_stat_activity`, its own `application_name`), never on a fixed sleep: a slow run passed or failed by timing.
- [ ] A live-database test names its fixtures uniquely per run and registers each cleanup as soon as the row exists: fixed ids and keys let two runs on one database delete each other's rows.
- [ ] Two screens guarded by the same right call one function for it (`managesCREAlerts`).
- [ ] A severity on a case.* payload goes through `eventSeverity`, not `cv.Severity` (a service
      request's severity is internal).
- [ ] A role is matched the same way everywhere it gates access (exactly, as `authorityOf` does).
- [ ] A routing field whose source may leave it out (ServiceNow's case view omits `creTeam`) falls back to Postgres and keeps "unknown" apart from "none": an empty ABT team would have sent an ABT's case to the "No ABT assigned" spaces.
- [ ] A guard on a settings row that a function also copies into a trigger (`register_audit` builds `csm_audit_row_change` from its arguments, not from `audit_config`) refuses a bad value; quietly fixing the row would leave the row and the trigger disagreeing (0347).
- [ ] An edit dialog saves against the version it opened (`expectedUpdatedOn`, compared under the row lock): a merge-only PATCH let a second editor's save overwrite the first's unseen (ABT spaces).
- [ ] A lookup added to an existing event's publish (the ABT team from Postgres) runs on the parent context with its own short timeout, outside the publish timeout: inside it, a slow Postgres failed the status, severity and escalation events and their emails.
- [ ] A switch that gates new event fields is off at its zero value, not only in config: the ABT fields' package default was on, so a publisher not wired through `cmd/api/main.go` sent fields an older strict consumer dead-letters.
- [ ] A row version compared for optimistic locking (`updated_on` vs `expectedUpdatedOn`) is stamped with `clock_timestamp()`: `now()` is the transaction's start, so a change that waited on the row lock stamped a time before the change it waited for.
- [ ] A refusal a database guard can raise on an approval path (the 0347 trigger under `register_audit`) is named (`CONSTRAINT`), mapped to a plain 4xx, and refused when the request is filed too: it reached the approver as a raw 500 and the request could never be approved.
- [ ] A lookup added to an event's publish runs after the publisher's early returns (no project, no recipients) and on the same cancellation as the publish (`context.WithoutCancel` for `case.escalated`): it ran for unsent events, and a cancelled request lost the ABT of an event that was still sent.
