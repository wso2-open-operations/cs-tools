# Change requests: customer answers through PATCH, part 1

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Change requests: customer answers, part 1 (parent section starts in [change-requests-overview.md](change-requests-overview.md))

### Customer answers through PATCH (customer portal)

_Parts of this file are the earlier Assess, Authorize and Review history, kept for its reasoning. Where it differs from [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour), that section is the contract._

The customer portal was built against ServiceNow, where the customer's answer is
`PATCH /change-requests/{id}` with `{isCustomerApproved: true|false}` in Customer
Approval, `{isCustomerReviewed: true|false}` in Customer Review, or
`{plannedStartOn}` to propose a new implementation time (which waits for WSO2's answer). Those
requests and the Approvals-tab decisions are **one mechanism with two doors**.
Code: `change_request_customer_outcome.go` (`classifyExternalPatch`,
`answerCustomerStageViaPatch`; the proposal is `proposeCustomerTime` in
`change_request_customer_proposal.go`), hooked at the top of
`patchChangeRequestTx`; the shared implementation is
`decideChangeRequestApprovalTx` (what `DecideChangeRequestApproval` runs).

**Who is "a customer" here: an external caller** -- a resolved identity with
`SearchScope.Unrestricted == false` and `HasInternalAccess == false`
(`IsExternalCaller`). Internal staff (and the system identity, and staff who also
hold an external record) are NOT the customer: their PATCH keeps the whole contract
except the customer's answer -- `isCustomerApproved` / `isCustomerReviewed` from them
is a 400 (it used to be a bookkeeping stamp of the flag that moved nothing), and so is
the manual `{state: scheduled|closed}` out of the customer states (see "There is no
"Schedule" action"). A staff user who is also a registered contact answers through the
decision route on their own `REQUESTED` row, like anyone.

* **Whitelist.** An external caller's PATCH may carry exactly one of the customer's
  answer (`isCustomerApproved` **or** `isCustomerReviewed`, optionally with
  `expectedPlannedStartOn` / `expectedPlannedEndOn`, see "The answer is bound to the
  window the customer saw") or a proposed window
  (`plannedStartOn` and/or `plannedEndOn`), and **nothing else**: any other field
  -- title, state, project, assignee, `requestApproval`, `onHold`, comment,
  `customerApprovalRequired`, a field added later -- is a **403** `customers can
  only record the customer's approval or review ... or propose a new
  implementation time ...`, checked by clearing those fields and requiring the
  rest of the request to be empty. Row-level security lets *any* member of the
  project update the row and has no notion of fields, so this is the layer that says
  what a customer may change; the portal in front of it is not relied on. Both
  outcomes in one request, or an answer together with a window, is a 400.
* **The answer is a decision.** `{isCustomerApproved}` is the caller deciding their
  own pending approval on the Customer Approval stage, `{isCustomerReviewed}` on the
  Customer Review stage -- `answerCustomerStageViaPatch` ends in
  `decideChangeRequestApprovalTx`, so the calling contact's row becomes
  `APPROVED` / `REJECTED`, the siblings `CANCELLED`, the state moves and the flag is
  stamped by the approving outcome, once:

  | PATCH from a registered contact | State | Flag | Rows |
  |---|---|---|---|
  | `{isCustomerApproved: true}` in `customer_approval` | `scheduled` | `is_customer_approval_required = true` | caller `APPROVED`, siblings `CANCELLED` |
  | `{isCustomerApproved: false}` | `canceled` | not stamped | caller `REJECTED`, siblings `CANCELLED` |
  | `{isCustomerReviewed: true}` in `customer_review` | `closed` | `is_customer_review_required = true` | caller `APPROVED`, siblings `CANCELLED` |
  | `{isCustomerReviewed: false}` | `rollback` | not stamped | caller `REJECTED`, siblings `CANCELLED` |

  (`TestChangeRequestCustomerOutcomeIntegration_PatchEqualsDecisionRoute` drives
  each row through both doors and requires identical state, flags and rows.) What
  the old code did instead -- measured, not assumed: with a live stage a contact's
  `{isCustomerApproved: true}` stamped the flag and left the change in Customer
  Approval with every approver row still `REQUESTED`; a second contact's approve
  was a silent no-op and their reject a 400 "locked"; without a live stage it was
  the same stamp-and-stay.
* **Refusals, in order** (the first to fail wins; nothing is written until all
  pass, the whole PATCH is one transaction): change request not visible to the caller
  (not designated to them and not legacy, see above) -> 404, before the request is
  even classified; caller not a **registered `PORTAL_USER` contact of the change
  request's own project** (another project's contact, a contact with no
  `PORTAL_USER` role, an invited one, a non-contact, an unknown user) -> **403**;
  change request not in the answer's state (Customer Approval for
  `isCustomerApproved`, Customer Review for `isCustomerReviewed`) -> **409**, the
  stale-approval message (`this approval is no longer pending: the change request
  is in Scheduled, but the Customer Approval stage can only be decided while it is in
  Customer Approval`) -- which is also what the second contact gets after the first
  answered; a rejection of a flag already `true` -> 400 `locked once set to true`;
  an answer that names the window it was given for (`expectedPlannedStartOn` /
  `expectedPlannedEndOn`) while the stored window is another -> **409** `the planned
  implementation time of this change request changed after you opened it (it is now
  ... to ...)`;
  no live customer request and none could be created -> **409** `no customer approval
  is pending on this change request: it has not been requested from the project's
  registered contacts, so there is nothing to answer here` (WSO2 does not answer in the
  customer's place: the manual `{state: scheduled|closed}` is a 400 too): for a **legacy** change request waiting in
  the state the first customer act *creates* the stage instead (see "An in-flight legacy
  change request"), so the 409 is left for a project with nobody to ask but the creator,
  or a stage already decided; a strict change request nobody was asked about is not
  visible at all (404); then the decision's own rules: the
  creator -> 403 `the creator of a change request cannot approve it`, a contact who
  was not asked (registered after the request went out, inactive user) -> 403 `only
  members of the customer group ...`.
* **`customerCanAnswer` -- what the portal offers.** The change request detail
  (`GET /change-requests/{id}`, and the PATCH receipt, which is the same read:
  `GetChangeRequestByID`) carries `customerCanAnswer` for an external caller: the
  per-viewer "may I answer this now", so the customer portal shows Approve / Reject /
  Propose from the server's answer instead of guessing. `hasCustomerApproved` /
  `hasCustomerReviewed` cannot be that guess: they are the recorded OUTCOME
  (`is_customer_approval_required` / `is_customer_review_required`, NULL until the
  customer has approved), false for exactly as long as the change waits for the
  customer. `customerCanAnswer` is computed by `customerCanAnswer` (read-only, no
  locks) and is **true exactly when the answer would be accepted**: the change is in
  Customer Approval / Customer Review; the viewer is a registered `PORTAL_USER` contact
  of its project; the customer's request is live (a stage of that state with a
  `REQUESTED` row) -- or, for a **legacy** change request waiting in that state with
  no stage at all, it would be created by the viewer's own act and they would be one
  of the people asked (`legacyStageWouldBeProvisioned`, read-only); the viewer holds a `REQUESTED` row on that stage (so not a contact
  registered afterwards, not one a sibling's answer or a Re-schedule cancelled); and
  `approverDecisionBlock` lets them (the creator never). It reuses the answer path's
  helpers (`liveCustomerStageForState`, `customerApproverUserID`,
  `changeRequestCreatorsForApprover`, `callerIsRegisteredPortalContact`), the
  same ones `markCanDecide` is built on for the Approvals tab, so the three cannot
  drift. A `*bool` with `omitempty`: **present (true/false) only for an external
  caller**; **absent** for staff / internal callers /
  the system identity and when the check itself
  failed (logged) -- absent means unknown, which is not false, and a client then
  keeps what it did before the field existed. Never on search rows, and nothing else
  about the approvals (approver identities, stages) is added to the customer's
  detail. It flips to false in the very PATCH receipt of the caller's answer or
  proposal (it only writes `customer_updated_on`: the customers' request stays live, the
  contact can still answer the CURRENT plan), and stays true for the fresh rows a Re-schedule or
  WSO2's different time provisions at once (every type: nothing goes through CAB).
  It does not look at `onHold`: a held change refuses a *proposal* (409), not an
  answer, so a client offers Propose New Time when `customerCanAnswer && state ==
  customer_approval && !onHold`; entity-service's detail carries `onHold`, and the
  customer portal's backend-v2 passes it on as the boolean `isOnHold` (never the
  reason). `customerCanAnswer` is also the *propose* signal: the
  proposal is gated on the same pending-row test (`customerHasRequestedRow`), so a
  contact told false can neither answer nor propose. Tests:
  `TestChangeRequestCustomerCanAnswerIntegration_*` (lifecycle, after any answer
  through either door, who may answer with the PATCH as the oracle, nobody asked,
  Re-schedule / proposal / counter / decline flips, not on search rows),
  `TestCustomerCanAnswer_NeedsNoQueryOutsideTheCustomerStates`,
  `TestMarkCustomerCanAnswer_WhoIsToldWhat`,
  `TestChangeRequest_CustomerCanAnswerJSONContract`.
* **The answer is bound to the window the customer saw.** `{isCustomerApproved |
  isCustomerReviewed, expectedPlannedStartOn?, expectedPlannedEndOn?}`: each bound
  named must still equal the stored one when the answer is recorded
  (`checkExpectedSchedule`, under the change request's row lock, right after the
  stale-state check), else 409 and nothing changes. After a Re-schedule or WSO2's
  different time the change is still in Customer Approval and the contacts are asked
  again with fresh rows, so the stale-state check alone passes for a page opened before
  it -- without this a stale tab approved a window its reader never saw. A pending
  proposal does not move the plan, so an Approve given for the plan the page showed is
  recorded for THAT plan. Omitted: no check (an answer
  sent as before is recorded as before, and so is every integrator's). The fields
  belong to a customer's answer only (alone or beside a proposal is a 400); from WSO2 they
  accompany only the answer to a proposal -- Accept proposed time or a staff
  `{state: "authorize"}` -- where they are required / checked under the same lock
  (`expectedScheduleConflict`, 409 ending `read it again before responding`). They are compared as instants (any of the accepted layouts;
  not held to the year range, since they are never written). The customer portal sends
  the `startDate` / `endDate` it read.
* **Propose new implementation time = a START that waits for WSO2.** `{plannedStartOn,
  plannedEndOn?}` from a registered contact in `customer_approval` is the customer proposing
  a new START (`proposeCustomerTime`; the mechanism is "A customer's proposed time" below).
  It is checked, in order, under the row lock: the window parses (nothing but a date-time in
  range reaches SQL) and is still to come (400 `... is in the past`); the caller is a registered
  contact of the project (403) and not the creator (403); the change is in `customer_approval`
  (409); it has a live customer stage (409 when nobody was asked; a legacy change is given its
  stage here, `ensureCustomerStageForLegacy`) on which the caller holds a `REQUESTED` row (403
  `only members of the customer group ... who have been asked`); a start was sent (an end alone
  is 400 `a proposed implementation time needs a new start: send plannedStartOn`); the change is
  not on hold (409); no approval that is not the customer's is still being asked (409 `this change
  request is also waiting for an approval that is not the customer's, so a new time cannot be
  proposed for it right now`: an unactionable proposal is refused, never written); the planned
  window has a length to keep (409 `this change request has no planned window to move, so a new
  time cannot be proposed for it`); an end that rides with the start is exactly start + the planned
  length (400 `a proposed time moves the start and keeps the planned length of 2 hours:
  plannedEndOn must be <RFC 3339>, or be left out`: the portal's dialog sends the derived end so a
  server that still takes a whole window keeps working); the start is not the planned start (400
  `plannedStartOn is the planned start already: propose a different start`), nor the standing
  proposal (400 `that time is already proposed and is waiting for Choreo Labs' response`) nor one WSO2
  already declined (400 `Choreo Labs asked for a different time than that one: propose another start`).
  Then ONE write: `customer_updated_on = start`, the answer cleared, and the record of who
  proposed it (`customer_proposed_by_user_id` / `_for` / `_on`, see **Who proposed it** above).
  The change stays in Customer Approval; the planned window, every stage and approver row and
  the state are untouched.
* **The planned window is parsed here, not by Postgres** (`change_request_window.go`,
  applied at the top of `patchChangeRequestTx` for every caller, and on create). It used
  to be bound as `$n::text::timestamptz`, which accepts `infinity`, `-infinity`, `now`,
  `tomorrow`, `epoch`, a bare date, a zone name, years up to 294276, and reads a value
  with no zone in the database *session's* `TimeZone`. Measured on the local stack, a
  customer's `{plannedEndOn: "infinity"}` was stored and the PATCH answered 500 (the
  read-back failed after the commit), after which `GET /change-requests/{id}` was a 500
  for everybody and, once the change was in Customer Approval, so was the project's
  whole change request search. Now exactly two layouts are accepted: RFC 3339 with a
  zone designator, and `YYYY-MM-DD HH:MM:SS` as **UTC**, in the years 2000 to 2100 --
  anything else is a 400 `plannedStartOn must be a valid date-time, either RFC 3339
  (2030-03-01T09:00:00Z) or YYYY-MM-DD HH:MM:SS in UTC, in the years 2000 to 2100` --
  and what reaches SQL is the parsed instant re-written as RFC 3339 UTC, so the stored
  value no longer depends on the session. `changeRequestSelectColumns` also reads
  `start_on` / `end_on` through `isfinite(...)` (and the detail read `customer_updated_on` /
  `work_start_on` / `work_end_on`), so a row that holds an infinity by some other door reads as
  having no planned time instead of failing the scan (and with it the detail or the whole list).
  `TestChangeRequestCustomerProposalIntegration_*` pins the
  proposal (start plus the end that keeps the length) for Normal / Standard, the messages for a bad window
  (unchanged, ends before it starts, empty, in the past, not a date), the hostile values,
  UTC under a Colombo / Los Angeles session and a non-finite row that still reads.
* **Lock order.** The answer and the proposal take the `work_item` row first (a
  `PATCH`'s own `updated_on` / `updated_by` bump, `lockCustomerAnswerRow`, which reads the last writer under the
  same lock before it stamps the caller: `lockWorkItemKeepingWriter`), then
  `change_request` -- the order every other PATCH takes -- so a customer's answer and
  a concurrent edit cannot deadlock. Two contacts answering at once serialise on the
  `change_request` lock: one answers, the other gets the 409
  (`TestChangeRequestCustomerOutcomeIntegration_ConcurrentAnswers`).
* **Exposure of internal states: closed.** A customer's reads and writes of a change
  request are decided by the visibility rule ("Customer visibility and the cutover"
  above): New / Assess / Authorize change requests that were never designated to them are
  absent and 404 by id, here and through backend-v2 (whose interim state narrowing is
  superseded by it and must go). `GET /change-requests/{id}/approvals` does not name WSO2's internal
  approvers to a customer -- the Customer Approval / Customer Review stages are given
  whole, every other stage (Peer, CAB, Review, and a historic ECAB) as its label and status only, no
  approver names, ids or group (`redactInternalApprovalStages`,
  `TestChangeRequestCustomerPrivacyIntegration_ApprovalsHideWhoApprovesInternally`).
* Tests: `TestChangeRequestCustomerOutcomeIntegration_*` (real Postgres,
  `CHANGE_REQUEST_TEST_DSN`: lifecycle, rejections, PATCH == decision route, out of
  state, who may answer, nobody asked, the flag lock, the whitelist, concurrency,
  the proposal that waits, then Accept / a different time), `TestChangeRequestCustomerPrivacyIntegration_*` (the
  answer bound to the window seen, the approvals a customer reads),
  `TestChangeRequestIntegration_PatchCustomerFlag*`
  (the original flag authorisation, rewritten: staff can no longer send the flags),
  `TestClassifyExternalPatch`,
  `TestIsExternalCaller`, `TestStateForMessage`, `TestNormalizePlannedTimestamp_*`,
  `TestRequireFutureWindow`, `TestRedactInternalApprovalStages`. The integration DSN connects as a
  Postgres superuser, which bypasses row-level security: what they assert is this
  repository's own checks, never RLS.

**`scanChangeRequestView`/`scanChangeRequestViewAndDetail` had a
scan-destination bug** found in production logs: `wi.created_on`/
`wi.updated_on` (`TIMESTAMPTZ`) were scanned directly into
`&v.CreatedOn`/`&v.UpdatedOn`, both `string` fields on
`SearchChangeRequestView` (RFC3339-formatted, like `PlannedStartOn`) — pgx
v5 can't scan a binary-format timestamptz into a `*string`
(`SearchChangeRequests` failed on every call with "can't scan into dest\[20\]
... cannot scan timestamptz ... in binary format"). Fixed the same way
`PlannedStartOn`/`PlannedEndOn` already were: scan into an intermediate
`time.Time`, then `.UTC().Format(time.RFC3339)` into the string field.
Both approval methods (`GetChangeRequestApprovals`, `DecideChangeRequestApproval`)
are not -- see below for why. (`CreateChangeRequest` used to be on this list
too, blocked on the same `work_item.number` gap `CaseRepository.CreateCase`
had; both are now implemented, via `next_work_item_number('CHANGE_REQUEST')` (originally
`next_portal_work_item_number()`) -- see
"CreateCase and case numbers" above and `ChangeRequestRepository.CreateChangeRequest`'s
own doc comment. Unlike case, `change_request` is excluded from
`work_item_wso2_id_required_by_type`, so no `wso2_id` generation is needed
here at all.)

- **`GetChangeRequestApprovals`/`DecideChangeRequestApproval`**: these
  model multiple approval *stages*, each with multiple *approvers* and
  per-approver status (`domain.ChangeRequestApproval`/`ChangeRequestApprover`).
  This schema has only one summary `change_request.approval` column
  (`REQUESTED`/`APPROVED`/`REJECTED`/`NOT_REQUESTED`) — no approval-stage or
  approver table at all. There's nothing to serve either method from
  without a schema change, so both always return a `ServiceUnavailableError`
  on Postgres.

**`ServiceID`/`ServiceOfferingID` are now wired up** (migration 0046 added
`change_request.service_id`/`service_offering_id`, FKs into `service`/
`service_offering`, migrations 0044/0045): readable via
`SearchChangeRequestView.Service`/`ServiceOffering` and writable via
`PatchChangeRequestRequest.ServiceID`/`ServiceOfferingID`. `service`/
`service_offering` also got their own Postgres implementations
(`it_service_repo.go`/`service_offering_repo.go`) backing `POST /services/
search` and `POST /service-offerings/search`.

**`AssignedTeamID` is now read** — `work_item.assignment_group_id` (migration
0075, a FK into `group`), via `changeRequestFromJoins`' own `"group" ag`
join, back as `domain.ChangeRequest.AssignedTeam`. A real, reported bug: the
CSM Portal's own action bar at the time required `assignedTeam` to be set
before it would let a change request advance to Assess at all, and since
this was never read, *no* change request could ever be promoted past New
through the portal — confirmed live against a real
change request with a genuine ServiceNow Assignment group ("Devops"), whose
`AssignedEngineer` synced and displayed correctly while `AssignedTeam`
always showed empty. This proved `csm-sync-service` already populates
`work_item.assignment_group_id` for change requests the same way it does
for every other `work_item` type, so the fix is read-only — no create/patch
write-path changes were needed alongside it.

_Historical where this says New→Assess is a plain, ungated PATCH: leaving New is now the Request Approval action, which the service checks. See [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour)._

**That frontend gate was briefly believed stale, removed, then confirmed
real and reinstated — with real teeth this time.** It was carried over
unchanged from when New→Assess sent a ServiceNow "Request Approval" action
(which genuinely needed a team), and since that transition became a plain,
ungated `{state: "assess"}` PATCH (see "New→Assess is a plain, ungated state
change" below) it looked like a stale leftover with nothing left to gate —
removed for exactly that reason. **This was then confirmed wrong by explicit
product decision**: an assigned team is still compulsory before Assess, for
a different and still-current reason — see the approver auto-provisioning
paragraph below, which needs a team to have anyone to provision at all.
`ChangeRequestActionBar.tsx`'s `TARGET_BLOCKED_REASON` has an `assess` entry
again. This time the requirement is **also enforced server-side**, in
`PatchChangeRequest` itself — not just the frontend courtesy check — so no
direct API caller can bypass it: a `{state: "assess"}` PATCH with no
`assignedTeamId` in the same request, and none already on the record, is
rejected with a `ValidationError` before anything is written.

**Writing `AssignedTeamID` is now wired too.** `PatchChangeRequestRequest.
AssignedTeamID` sets `work_item.assignment_group_id` the same way
`AssignedEngineerID` sets `assigned_to_id` immediately above it in
`PatchChangeRequest`; a `23503` FK violation maps to the friendly field name
`assignedTeamId` via `changeRequestPatchFKField`, same convention as every
other FK column on this PATCH. Verified live against the local compose
stack: setting it to a real seeded `"group"` row round-trips correctly and
survives a reload; setting it to a well-formed but unknown id produces a
clean `assignedTeamId does not refer to an existing record` validation error
instead of a raw Postgres error. Writing it at **create** time
(`CreateChangeRequestRequest.GroupID`) remains unwired — a separate,
different field with no confirmed equivalence to this one. Filtering search
results by it (the parsed filter array's `assignmentGroupId`) is also still
unwired — see `changeRequestWhereClause`'s own comment.

**The moment a change request actually enters Assess, the assigned team's
own members are auto-provisioned as that stage's approvers.** By explicit
product decision: a real change request was found live sitting in Assess
with its own Approvals tab completely empty — "no approval stages recorded
for this change request" — with no way for anyone to ever approve it into
Authorize, because nothing anywhere writes `approval_stage`/
`approval_stage_approver` rows on this data source; those are normally only
ever populated by `csm-sync-service` mirroring ServiceNow's own
`sysapproval_group`/`sysapproval_approver` tables, and this particular
record evidently had none synced (or none in ServiceNow at all — the two
cases can't be told apart from here). `PatchChangeRequest` now closes that
gap itself: whenever a `{state: "assess"}` patch succeeds and the work item
has no `approval_stage` row yet, it creates one (`assignment_group_id` = the
effective assigned team from this same request or already on the record),
then inserts one `REQUESTED` `approval_stage_approver` row for every
`team_member` whose **`group_id`** (not `team_id` — see below) matches that
team, all inside the same transaction as the state write. `GetChangeRequestApprovals`
needed no changes at all — it already renders whatever `approval_stage`/
`approval_stage_approver` rows exist, regardless of who wrote them.

**The change request's own requester is provisioned `CANCELLED`, not
`REQUESTED`, when they are also a member of the assigned team** — mirroring
ServiceNow's own real self-approval-prevention behavior, confirmed live
against a real ServiceNow record (wso2sndev.service-now.com, CHG0039122,
inspected directly) rather than guessed: that record's own requester was
also a member of the group an approval stage was generated for, and their
`sysapproval_approver` row came back already in `Cancelled` state — the
record's own activity log shows this as the very first "Field changes"
entry at creation, not a later transition away from `Requested`. Every
other team member's row is `Requested` exactly as before. The row still
gets created, same as real ServiceNow — it's just born cancelled rather
than omitted. `requested_by_user_id` is read fresh from `change_request`
inside the same transaction (not from the request's own
`RequestedByID`, which is only set when this particular PATCH is the one
changing it) so this reflects the change request's post-PATCH value, since
the `crSets` UPDATE earlier in this same transaction may have just set it.
**Reintroduces the identical dead-end risk the empty-group check above
already guards against, in a new shape**: if excluding the requester would
leave zero `REQUESTED` approvers — the requester is the assigned team's
only member, or every member happens to be the requester via some data
anomaly — the whole `{state: "assess"}` PATCH is rejected with a
`ValidationError` ("the assigned team has no members other than the
requester to provision as Assess approvers"), checked before the
`approval_stage` row is created, same ordering discipline as the
empty-group check.

Scoped to "no `approval_stage` exists yet" so a resent `{state: "assess"}`
(a retry, or an unrelated field edit while already in Assess) can never
duplicate the stage or re-seed approvers over whatever
`DecideChangeRequestApproval` has since done to it — that method owns
everything about an existing stage from the moment this provisioning step
creates it.

**Two correctness issues caught on CodeRabbit review of this same addition,
both fixed here:**

1. **An assigned team with no members used to still create an empty stage.**
   The original ordering created `approval_stage` first, then queried
   `team_member` — if that query came back empty, the transaction still
   committed a stage with zero approvers, and since "no `approval_stage`
   exists yet" is exactly the condition this whole block gates on, a later
   `{state: "assess"}` PATCH would never retry provisioning either: the
   change request was left stuck in Assess with an approval nobody could
   ever decide. Fixed by querying and validating `team_member` **before**
   creating the stage: an empty result now rejects the whole PATCH with a
   `ValidationError` ("the assigned team has no members to provision as
   Assess approvers") and leaves no `approval_stage` row behind at all,
   rather than committing a dead-end one.
2. **`team_member` has no unique constraint on `(user_id, group_id)`.** A
   duplicated membership row would have queued one `approval_stage_approver`
   INSERT per duplicate, seeding two `REQUESTED` rows for the same person.
   The query is now `SELECT DISTINCT user_id`, not `SELECT user_id`.

**`team_member.group_id` is the real column for this, and it is distinct
from `team_member.team_id`.** `team_member` carries both: `team_id`
(`NOT NULL`) is the hand-curated internal team registry's own FK (`team`,
migration 0033 — what `GetUserGroups` reads; `POST /groups/search` now reads `"group"`), while
`group_id` (nullable) is a separate FK into the same `"group"` table
`work_item.assignment_group_id`/`approval_stage.assignment_group_id`
reference. These are two distinct tables with two distinct id spaces in
general — checked directly: `team_member.group_id` was unpopulated (0 of
160 rows) in the local compose stack's own seed data, and only one `team`
row happens to share an id with a `"group"` row at all (the local seed
script's own "Example Corp ABT" fixture, deliberately given matching ids
purely for that one fixture's convenience, not a general guarantee). Do not
substitute `team_id` for this lookup even though the one local test fixture
would appear to work either way — `group_id` is the column whose FK
actually points at the same `"group"` row the rest of this feature uses
everywhere else, and is presumably populated in real synced environments by
`csm-sync-service` mirroring ServiceNow's own `sys_user_grmember`, the same
way `assignment_group_id` itself is populated from `sys_user_group`.

**(Superseded — see "Approval flow by change type" above: the second stage is now the separate `CAB Approval` group, not the assigned team, and is only provisioned by the peer-approval cascade, never by a direct `{state: "authorize"}` PATCH.) The second approval checkpoint, Authorize ("Risk approvals" in real
ServiceNow), got the identical auto-provisioning treatment as Assess**
— the same gap, one lifecycle step later: a change request that reaches
Authorize with nothing in `approval_stage`/`approval_stage_approver` for it
is just as stuck as the original Assess-empty-Approvals-tab bug this whole
feature exists to fix. By explicit product decision this reuses the SAME
assigned team (`work_item.assignment_group_id`) Assess already uses — there
is no confirmed evidence ServiceNow uses a separate CAB-specific group for
this gate, so none is invented here — with the identical self-approval-
exclusion and dead-end-guard rules, just parameterized by which checkpoint
is being gated ("Assess"/"Authorize" in the `ValidationError` messages).

**Refactored first, rather than duplicating the ~140-line Assess block.**
`provisionApprovalStage(ctx, tx, workItemID, assignedTeamID, actorEmail,
checkpoint)` (`change_request_repo.go`) is the single implementation both
checkpoints now call: query-and-validate `team_member` before creating
anything (the CodeRabbit-fixed empty-group ordering), the self-approval
exclusion and its own dead-end guard, `DISTINCT` deduplication, one
`approval_stage` row plus one `approval_stage_approver` row per member. The
two Assess-only `ValidationError` messages ("the assigned team has no
members ... as Assess approvers", "... no members other than the requester
... as Assess approvers") are unchanged in wording for Assess itself —
`checkpoint.Label` is simply `"Assess"` there, `"Authorize"` for the new
caller.

**The design question this needed answering: how does a second checkpoint's
provisioning tell "no stage exists yet for ME" apart from "a stage already
exists for an EARLIER checkpoint"?** Migration 0089's `approval_stage` has
no column recording which lifecycle transition a given row belongs to, and
adding one was considered and rejected: every stage this repository has
ever created (Assess's, going back to the original addition) and every
stage `csm-sync-service` has ever mirrored in from ServiceNow's own
`sysapproval_group` would need a backfill to populate it, and this schema
already has an established, working answer to "which checkpoint is this"
that needs no new column and no backfill at all — a stage's zero-based
**ordinal position** among `approval_stage` rows for the same
`work_item_id`, ordered by `created_on`. `changeRequestApprovalStagePosition`
(the read path, `GetChangeRequestApprovals`) already derives a stage's
label — "Assess"/"Authorize"/"Customer Approval" — purely from this
ordinal, and `DecideChangeRequestApproval`'s own `isAssessStage` check (see
below) already gates its state cascade on the identical ordinal rather than
on `change_request.state` alone. Reusing that same convention for
provisioning, instead of inventing a second, parallel way to answer the
same question, keeps every consumer of "which checkpoint is this stage" —
old and new — in agreement with no migration required.

Concretely: `changeRequestApprovalCheckpoint{Position, Label}` carries the
expected ordinal (`changeRequestAssessCheckpoint` = 0,
`changeRequestAuthorizeCheckpoint` = 1), and `provisionApprovalStage` only
creates a stage when `COUNT(*) FROM approval_stage WHERE work_item_id = $1`
**exactly equals** `checkpoint.Position` — not merely "less than or equal",
and not "not yet exists at this checkpoint's label". Fewer existing stages
than `Position` means an earlier checkpoint's own stage hasn't been created
yet, and provisioning this one anyway would land it at the wrong ordinal
and be silently mislabeled the next time `GetChangeRequestApprovals` reads
it back (e.g. an Authorize stage created with zero prior stages would read
back as "Assess"); more existing stages means this checkpoint (or a later
one) already has its stage — the exact generalization of the original
Assess-only "no `approval_stage` exists yet" guard
(`TestChangeRequestIntegration_PatchAssessDoesNotReprovisionWhenStageExists`'s
own invariant), which this change keeps enforcing unchanged for Assess
(`Position: 0`, i.e. still exactly "no stage exists at all yet") while
extending the identical mechanism to Authorize. An Assess stage already
existing does not block Authorize's own provisioning (it's precisely the
precondition Authorize's `Position: 1` expects), and vice versa — confirmed
by `TestChangeRequestIntegration_AssessAndAuthorizeStagesCoexist`, which
runs the real Assess→decide→Authorize flow end to end and checks both
stages' approvers are independently correct and neither clobbers the other.

_Historical: a direct `{state: "authorize"}` PATCH is now refused. Authorize is entered only by the peer approval cascade, or by Request Approval on an Emergency change. See [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour)._

**Wired into both of Authorize's real entry points, with deliberately
different failure handling at each.** A change request reaches Authorize
two ways, mirroring the two ways Assess provisioning
already triggers (a direct `{state: "assess"}` PATCH, generically, and
nothing else — Assess has no cascade of its own):

1. **A direct `{state: "authorize"}` PATCH** (`patchChangeRequestTx`) — the
   generic `if req.State != nil { ... }` trigger, exactly mirroring Assess's
   own. Resolves the effective assigned team the identical way Assess does
   (`req.AssignedTeamID` from this same request, else whatever is already on
   `work_item.assignment_group_id`), then calls `provisionApprovalStage`.
   Unlike Assess, there is **no** new compulsory "assignedTeamId is
   required" gate added for this transition — by the time a change request
   reaches Authorize through its one real, normal path (Assess's own
   compulsory gate, then approval), a team is already guaranteed to be on
   the record, so inventing a second hard gate here would be redundant
   product surface for a case that shouldn't occur. A direct PATCH that
   skips Assess entirely (no legal-transition
   order is enforced — see this file's own "LegalNextStates" history above) with no team
   ever assigned is still caught: `provisionApprovalStage`'s own "no
   members" check treats a nil/empty team the same as an assigned-but-empty
   group, so the whole PATCH is rejected with the same `ValidationError`
   shape rather than silently leaving Authorize stageless. **This path fails
   loudly** — a `ValidationError` from `provisionApprovalStage` rolls back
   the whole PATCH, same as Assess, since a direct PATCH caller can see and
   immediately correct it.
2. **`DecideChangeRequestApproval`'s own Assess→Authorize cascade** — the
   `isAssessStage`-gated branch that already flips `change_request.state` to
   `AUTHORIZE` on a resolving approval (see that method's own doc comment
   above). This is the path a change request actually reaches Authorize
   through in production, not the direct PATCH above (there is no "Change
   state → Authorize" button; the Approvers section is the only route).
   Immediately after the state write, this reads the assigned team fresh off
   `work_item` (this method carries no `PatchChangeRequestRequest` of its
   own) and calls the identical `provisionApprovalStage`. **This path is
   deliberately best-effort** — a provisioning failure (no team, an empty
   group, a requester-only group) is logged (`slog.WarnContext`) and
   swallowed, never returned from `DecideChangeRequestApproval` itself. This
   is a considered asymmetry, not an oversight: by the time provisioning
   runs here, the approver's own decision has already been recorded and
   `change_request.state` has already genuinely advanced — rolling that
   whole transaction back because some OTHER, future checkpoint's team
   configuration has a problem would turn a real, valid approval into a
   confusing failure for the person who just approved it, over something
   entirely outside their action. This matches the same "a downstream side
   effect must never fail the primary mutation" convention this file's own
   `publishXxx` helpers already follow elsewhere in this service. The
   practical effect of this is the known, accepted gap it creates: a change
   request whose assigned team has no members (or only the requester) by
   the time the Assess→Authorize cascade fires lands in Authorize with no
   approval stage of its own — exactly the dead-end this whole feature
   exists to prevent, just for this one specific, narrow precondition
   failure on this one specific entry point, logged rather than silent.

   **Caught on review, fixed before merge**: "logged and swallowed" only
   actually held for `provisionApprovalStage`'s own `ValidationError`
   returns (empty group, requester-only group), which happen before any SQL
   write runs. A failure at the *database* level inside it instead — a
   constraint violation, a bad cast — poisons the whole surrounding
   Postgres transaction: every later statement, including this method's own
   eventual `COMMIT`, would then fail with "current transaction is
   aborted," silently rolling back the very approval decision this
   best-effort block exists to protect — defeating its entire stated
   purpose for exactly the class of failure it was least prepared for. The
   call is now wrapped in its own `SAVEPOINT` (`tx.Begin(ctx)` on an
   already-open pgx `Tx` issues one): a failure rolls back only that
   savepoint — undoing just provisioning's own half-written statements —
   and the outer transaction, decision and all, commits normally; only a
   genuine failure to open or release the savepoint itself (vanishingly
   rare — e.g. the connection dying) propagates as a real error.

This subsection continues in [change-requests-customer-answers-part-2.md](change-requests-customer-answers-part-2.md).
