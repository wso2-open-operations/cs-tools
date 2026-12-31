# Cascade rules and state shape

Read when reading or comparing the closure decision rules: cross-cascade ordering, end-date and invoice suspension, partner and opportunity conditions, invoice pagination, the shape of `suspensionProcessState`, or known differences from live behaviour.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Cross-cascade ordering and the in-memory "already closed" gate

`processProject` (`sweep.go`) evaluates both closure reasons —
`buildSubscriptionCascade` and `buildInvoiceCascade` — *before* acting on
either, collecting a `cascadeDecision{decision, act}` for each one that
fires, then sorts them by `decision.DaysRemaining` ascending (most overdue
first) and executes them one at a time. This mirrors legacy's own two-phase
shape exactly: `ACPMainProcess.js`'s `calculateProjectSuspension` computes a
`Decision` for every reason first, sorts `sorted_by_days_left` ascending,
and only then does `actionHandler` act on them in that order.

This isn't just about which email goes out first — it's what makes the
"already closed" gate correct at all. Legacy's `checkForOpenProject` reads
the project's single shared `u_wso2_closure_state` field before every
`actionSendEmailNotification` call, so when the more-urgent reason suspends
a project partway through a run, the next (less-urgent) reason sees that
and skips its own notification (`IGNORED`) — legacy only ever sends one
cascade's notice per run, even when multiple reasons fire at once.

`processProject` reproduces that with an **in-memory** `alreadyClosed bool`
that starts from `proj.ClosureState` (closed from a *previous* run) and
flips to `true` the instant a cascade's own `decision.ShouldSuspend` is
true (closed *by this run*) — never a live API re-fetch between cascades.
This went through two wrong versions before landing here, both caught via
real live tests against the dedicated test project, worth recording so the
reasoning isn't re-litigated:

1. **Fixed order, stale snapshot.** The very first version ran
   subscription-then-invoice unconditionally, gated only by
   `proj.ClosureState` fetched once at the top of the run — a snapshot that
   could never reflect a same-run suspend from the other cascade. A live
   test where a project qualified for both reasons at once sent two
   separate "Project Suspension Notice" emails (same subject, genuinely
   different bodies) plus two byte-for-byte-identical no-business-contact
   nudge emails — nothing legacy would ever produce.
2. **Dynamic order, live re-fetch.** The next version fixed the ordering
   (sort by `DaysRemaining`, matching legacy) and added a `GetProject`
   re-fetch of `closureState` right before the second cascade acts, trying
   to reproduce legacy's live DB read. This is *wrong for this backend*: a
   second live test showed the re-fetch, issued mere seconds after the
   first cascade's `suspend()` PATCH, still read the pre-suspend value —
   the same read-after-write staleness this backend has shown
   repeatedly throughout this project (see "Known discrepancies" and prior
   handoffs — never trust a PATCH's own success response, or even one GET
   right after it, as proof a write is live). Both cascades notified anyway,
   identical symptom to version 1.

The in-memory `alreadyClosed` tracking sidesteps the staleness problem
entirely rather than racing it: `decision.ShouldSuspend` is computed
locally in this same process, not read back from an API that might not
have caught up yet, so there is nothing to be stale. If you're ever tempted
to add a live re-check back here for extra safety, don't — this has been
tried twice and failed both times for the same underlying reason.

Suspend itself is **not** affected by any of this: `suspend`/`suspendInvoice`
guard on their own per-dimension field (`EndDateClosureState`/
`InvoiceDueDateClosureState`), fetched once from `proj` — these are
genuinely independent per-reason dimensions, so one cascade's suspend can
never be mistaken for the other's.

**`suspensionProcessState` needs the same in-memory tracking.** Each
cascade's record write (`recordNoticeSent` / `recordInvoiceNoticeSent`)
replaces the *whole* object, keeping the other cascade's section as it
finds it. Both used to build from `proj.SuspensionProcessState`, the
start-of-run snapshot, so when both fired in one run the second write put
the first cascade's section back to its pre-run value. This was seen on
staging (project `81953721…`, 2026-09-28, reproduced deliberately): the
invoice cascade recorded `suspend`, then the subscription cascade's
`IGNORED` record reset `based_on_due_invoices` to `open`. ServiceNow then
set the project's closure states back to `Open` (evidently re-deriving
them from this history), and the next run suspended it and emailed the
customer again, every day. `processProject` now keeps one `history` copy
for the run and passes it to each cascade's `act`; each record write
builds on it and updates it after a successful PATCH.
`TestProcessProject_BothCascadesFireSameRun_HistoryWritesDoNotClobberEachOther`
covers both orders. As with `alreadyClosed`, don't fix this with a live
re-fetch: the backend isn't read-after-write consistent.

**A renewal resets a track's saved state to `open`** (`resetToOpen`,
`sweep.go`). Legacy recomputed each track's `event_type` from its date on
every run and saved it, so a date more than 90 days away saved `open` and
the next term's reminders started over. This port only wrote when a notice
fired, so a project renewed after its 30-day reminder kept
`30_days_notice` and silently skipped its next 90, 60 and 30-day reminders.
Now, when a track doesn't fire and has a notice recorded, its section is
saved as `{"event_type":"open"}` if:

- end date: the end date is more than 90 days away;
- invoice: there is no due invoice (paid), the account is a Partner without
  a primary partner, or the suspend date is more than 90 days away.

A track is reset only while its own closure state (`endDateClosureState` /
`invoiceDueDateClosureState`) is still `Open`; the other track may be
suspended. Example: the contract is renewed and an unpaid invoice suspends
the project in the same run. The end-date record is reset to `open` (that
track really was renewed), the project stays Suspended through
`invoiceDueDateClosureState`, and no email goes out. Legacy did the same: it
recomputed each track from its own date on every run, whatever the other
track's state. The reset never changes a closure state, so it never reopens
anything; the overall `closureState` is derived from the closure states
only. A track that is itself suspended keeps its record until someone
reopens it (CSM closure state and Salesforce State), which stays manual;
once reopened, the next run resets the record. A failed invoice lookup is not
"no due invoice" and never resets. The reset sends no email, writes nothing
in a dry run, and logs `state reset to open`. Tests: `renewal_test.go`.

## End-date suspension writes "Closed", invoice suspension "Suspended"

`suspend` (`sweep.go`) writes `endDateClosureState: "Closed"`; `suspendInvoice`
writes `invoiceDueDateClosureState: "Suspended"`. This is legacy's split.
ServiceNow's "Update WSO2 Closure State" business rule sets the overall state
to Suspended when the end-date state is **Closed** or the invoice (or
compliance) state is **Suspended**; an end-date "Suspended" did not count
there. Salesforce's `Closure_State_End_Date_Based__c` picklist has `CLOSED`
and no `SUSPENDED`. CSM's own roll-up (`wso2ClosureStateRule` in
entity-service) accepts both, so the overall `closureState` is "Suspended"
either way.

Earlier builds wrote "Suspended" to the end-date field, so staging projects
suspended before this change hold that value. The guard treats any value
other than "Open" as already suspended, so both are skipped. Don't narrow it
to one exact value.

## isPartner does not gate the invoice cascade on its own

`buildInvoiceCascade` (`invoice_orchestrate.go`) does **not** check
`isPartner` before fetching invoice/account data, and does not disable the
cascade on `isPartner` alone. Legacy's `calculateEventTypeFromDate`
(`ACPMainProcess.js`) checks `hasPrimaryPartner` **first, unconditionally**
— a project whose account has *both* `isPartner=true` and
`hasPrimaryPartner=true` still fires, via the grace-period (`parterLed`)
path — and only disables the cascade via `isPartner` once `hasPrimaryPartner`
is confirmed false. Legacy also fetches due invoices unconditionally
regardless of `isPartner` at all (`ACPInvoiceUtils.fetchDueInvoicesByProject`
takes no `isPartner` parameter). The gate actually applied is
`isPartner && !hasPrimaryPartner`, checked only after both facts are known —
not `isPartner` alone, checked first.

A prior version of this function got this wrong: it gated on `isPartner`
alone as an early return, before `hasPrimaryPartner` was ever fetched. That
silently disabled the `isPartner=true`/`hasPrimaryPartner=true` combination
entirely — a real behavioral gap versus legacy, not a documented
simplification, caught by `/code-review`'s Spec axis rather than by any live
test (this combination didn't show up in the projects tested against). If
you're tempted to reintroduce an early `isPartner` check for efficiency
(skip fetching invoice data for obviously-disabled accounts), don't — there
is no way to know the cascade is actually disabled without `hasPrimaryPartner`,
which requires the same `GetAccount` call regardless.

## Only Closed Won opportunities' invoices count

`eligibleOpportunity` (`invoice_resolve.go`) applies legacy's full check
from `ACPInvoiceUtils.fetchDueInvoicesByProject`: `stage` must equal
`"50 - Closed Won"` exactly, and the text EULA field must be non-null and
not `"Customer contract"`. A null or any other stage is ineligible, as in
legacy's equality check.

The stage half was missing until the Opportunity API started returning
`stage` (added by the sales-entity-service team; confirmed present on both `GET /opportunities/{id}`
and `/opportunities/search`). Before that, an unpaid invoice on a
not-yet-won opportunity (e.g. `"45 - Proposal"`) could drive invoice
notices and suspension, which legacy never did. The shared test
opportunity ("ACP Partner Opportunity") is Closed Won in staging, so the
test projects' invoice cascade is unaffected.

## Invoice-side searches must paginate

`fetchAllProjectOpportunityLinks`/`fetchAllInvoicesForOpportunity`
(`invoice_resolve.go`) page through `/project-opportunity-links/search` and
`/invoices/search` exactly like `Run` already does for `/projects/search` —
`pagination.limit`/`offset` on the request, looping until `hasMore` is false
or a page comes back empty. `resolveDueInvoice` originally sent neither
search with a `pagination` field at all and never checked the response's
`hasMore` (CodeRabbit, PR #1933) — a project or opportunity with more rows
than a single page would silently have the rest ignored, up to and including
a genuinely more-overdue eligible invoice sitting on a page 2 that was never
fetched. Both response schemas carry `total`/`limit`/`offset`/`hasMore`
identically to `ProjectSearchResponse`, so there was no API-shape reason for
the gap — just an oversight when this file was first written.

## An invoice-cascade build failure doesn't block the subscription cascade

`processProject`'s two build steps are treated differently on error
(CodeRabbit, PR #1933). A `buildSubscriptionCascade` error still aborts the
whole call immediately — its only failure mode is a corrupt
`suspensionProcessState` (pure parsing, no I/O), which is genuinely unsafe
to decide *anything* from, including whether the invoice cascade's own
section of that same JSON blob can be trusted. A `buildInvoiceCascade`
error — far more likely to be a transient upstream failure
(`SearchProjectOpportunityLinks`/`SearchInvoices`/`GetOpportunity`) or one
malformed ServiceNow-synced row (bad date, bad EULA-version string) rather
than a genuinely corrupt project — is logged and does **not** stop the
already-built subscription cascade from executing, since it doesn't depend
on invoice data at all. The invoice error is still returned once the
execution loop finishes (deferred, not swallowed), so `Run` still counts the
project as failed — but only after the subscription cascade got its fair
shot at a real, time-sensitive day-0 suspend that has nothing to do with
invoices. Before this fix, a single bad invoice row could silently block a
project's subscription-based suspend on every sweep until the invoice-side
issue was fixed.

## suspensionProcessState's real shape

Free-form JSON written by an existing, live ServiceNow suspension flow —
**not** something this component's design invented. Confirmed via a real
write against the dedicated test project
(`00000000-0000-4000-8000-000000000001`):

```json
{
  "based_on_subscription_end_date": {"event_type": "30_days_notice", "actionSendEmailNotification": "SUCCESSFUL"},
  "based_on_due_invoices": {"event_type": "7_days_notice", "actionSendEmailNotification": "SUCCESSFUL", "actionServicePortalAnnouncement": "SUCCESSFUL"},
  "based_on_compliance": {"event_type": "open"}
}
```

This matches legacy's exact structure (`event_type` + per-action
`SUCCESSFUL`/`FAILED`/`IGNORED` results, three top-level dimensions). Phase 1
only ever reads/writes `based_on_subscription_end_date` — the other two
dimensions belong to Phase 2 / legacy and must never be touched.

## Known discrepancies between documented/coded behavior and live behavior

Confirmed via direct Postman testing against staging — each of these is a
case where reading a sibling service's source or docs would have given the
wrong answer:

- **Page size.** entity-service's own `maxLimit` constant
  (`entity-service/internal/service/user_service.go`) states `100`. The
  real, live maximum for `/projects/search` is **50** — `limit: 51` returns
  a 400. `internal/sweep/run.go`'s `pageSize` is set to `50` with this
  documented inline. If entity-service's constant is ever corrected, verify
  live behavior again before changing this — don't just copy the new
  constant.
- **PATCH /projects/{id} under M2M-only auth.** `csm-integration-service`'s
  own `CLAUDE.md` states this endpoint "currently receives a mapped 401 from
  `mapUpstreamError`, unconditionally" under M2M-only auth. Confirmed via
  direct, repeated testing (including after a fresh merge, to rule out
  staleness) that this is not true in practice: the endpoint accepts
  M2M-only writes successfully, including real writes to
  `suspensionProcessState`. Flagging discrepancies like this rather than
  silently trusting either source is a deliberate practice on this
  component — verify against real behavior before code changes that depend
  on an assumption from documentation or source reading alone.
- **`account` on `/projects/search` items.** For a period during this
  component's development, entity-service's `ProjectView` type had no
  account reference at all on search results (only the single-project
  detail endpoint carried one). That gap was closed
  (`domain.ProjectView.Account`) partway through this component's build.
  `internal/sweep/types.go`'s `project.Account` has always expected the
  nested `{id, name}` shape; only the doc comment needed correcting once the
  broader `SearchProjects` gap closed.
- **Project key field name.** `csm-integration-service`'s own `openapi.yaml`
  documents this field as `projectKey` on the `Project` schema. The real,
  live `GetProject` response actually names it `key` (confirmed directly by
  the user via Postman against the dedicated test project — the response
  had `"key": "APPSUB"`, no `projectKey` field at all). `internal/sweep/
  types.go`'s `project.ProjectKey` was tagged `json:"projectKey"` for a
  while as a result — silently, always empty on every real response, since
  the tag never matched anything on the wire. Caught only because the
  notice-content redesign started actually reading and logging the value;
  before that, nothing exercised it. Now tagged `json:"key"`, confirmed
  against the real response. If this ever gets "corrected" back to
  `projectKey` by an openapi.yaml update, verify live behavior again before
  copying it — don't just trust the spec.
