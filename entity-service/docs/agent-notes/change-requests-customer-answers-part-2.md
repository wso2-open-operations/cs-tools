# Change requests: customer answers through PATCH, part 2

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Change requests: customer answers, part 2 (continued from [change-requests-customer-answers-part-1.md](change-requests-customer-answers-part-1.md))

_Parts of this file are the earlier Assess, Authorize and Review history, kept for its reasoning. Where it differs from [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour), that section is the contract._

**The third approval checkpoint, Review ("Internal Review" in real
ServiceNow's own workflow), gets the identical auto-provisioning treatment as
Assess and Authorize** — the same gap, two lifecycle steps later, at the
Review state of `changeRequestForwardNextStates`
(...→Implement→Review→{Closed, CustomerReview}→Closed). Same product decision
as Authorize: this reuses the SAME assigned team
(`work_item.assignment_group_id`), the identical self-approval-exclusion and
dead-end-guard rules, via `changeRequestReviewCheckpoint =
changeRequestApprovalCheckpoint{Position: 2, Label: "Review"}` — the next
ordinal after Authorize, created via the exact same `provisionApprovalStage`
every earlier checkpoint already calls; nothing about those rules is
checkpoint-specific, only the ordinal/label differs.

_Historical: the approval cascade no longer stops at Authorize; CAB approval now moves a change on to Scheduled or Customer Approval. The current contract is [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour)._

**Review has only ONE real entry point, not two — confirmed before writing
any code, not assumed.** Authorize's own write-up above documents two real
entry points precisely because `DecideChangeRequestApproval`'s state cascade
exists at all for Assess→Authorize. Reading that method in full (including
its own doc comment's explicit scoping) confirms it stops there: "The state
cascade is deliberately scoped to Assess→Authorize only — Authorize's own
outgoing approval gate (into Scheduled or Customer Approval) is a separate,
deferred piece of work." No cascading approval-decision mechanism exists
anywhere in this repository past Authorize, so a change request reaches
Review exclusively through a direct `{state: "review"}` PATCH, via
Authorize→Scheduled→Implement→Review (or the Customer Approval detour) —
the same generic `if req.State != nil { ... }` trigger in
`patchChangeRequestTx` every earlier checkpoint already uses, with no second
call site to wire into `DecideChangeRequestApproval` the way Authorize's own
cascade path required. Unlike Authorize, there is therefore no best-effort/
fails-loudly asymmetry to document for Review: its one entry point fails
loudly, exactly like Authorize's own direct-PATCH entry point does, for the
same reason — a direct PATCH caller can see and immediately correct a
`ValidationError`. Same "no compulsory assignedTeamId gate" reasoning as
Authorize applies too: by the time a change request reaches Review through
its only normal path, a team is already guaranteed to be on the record, so a
third hard gate would be redundant product surface for a case that shouldn't
occur; a direct PATCH that skips straight to Review with no team ever
assigned is still caught by `provisionApprovalStage`'s own "no members"
check.

**The labeling collision above is now fixed, via migration `0179`.** Adding
the Review checkpoint at position 2 collided with `changeRequestApprovalStagePosition`'s
pre-existing hardcoded "position ≥ 2 → Customer Approval" default (written
when position 2 was still purely theoretical) — a real change request that
actually took the Authorize→Customer Approval branch would land ITS stage at
the same ordinal, and `approval_stage` had no column recording which
lifecycle transition a given row was actually for, so position alone could
never tell the two apart once both were possible at the same ordinal.

Resolved with `approval_stage.checkpoint_label` (migration `0179`, nullable
`VARCHAR(50)`): `provisionApprovalStage` now writes its own `checkpoint.Label`
("Assess"/"Authorize"/"Review") directly onto every stage it creates, rather
than leaving it to be inferred later from sibling count.
`changeRequestApprovalStageLabel` (the new wrapper `buildChangeRequestApprovals`
actually calls) prefers this explicit label when present, and only falls
back to the original `changeRequestApprovalStagePosition` ordinal heuristic
when it's NULL — true for every ServiceNow-synced stage (that system has no
equivalent concept to sync) and any stage provisioned before this column
existed, so neither needs a backfill and nothing synced is reinterpreted.
Every checkpoint this codebase provisions going forward (Customer Approval,
Review again, Customer Review) must keep writing its own explicit label the
same way — the ordinal heuristic is now purely legacy-fallback plumbing, not
something new checkpoints should ever rely on again.

**Fields still with no real column anywhere, left unset rather than
guessed at** (see `ChangeRequestRepository`'s own doc comment for the full
list): `ConfigurationItemID` (no CMDB table exists in this schema at all);
`Type` (`domain.ChangeRequestType` — standard/normal/emergency/... — has
**no** relationship to `change_request.change_request_type`, whose real enum
values are `INFRA`/`GENERAL`, a completely different classification, not a
subset of the domain enum); `ApprovedBy`/`ApprovedOn` on
`domain.ChangeRequest` (no approver/date columns exist). `Duration`
(`cr.calendar_duration`, an `INTERVAL`) is also left unset — no confirmed
display format to render it in.

**`LegalNextStates` used to be on the list above too ("a ServiceNow
workflow-engine computation with nothing to derive it from here") — it no
longer is.** Its absence was reported live: a change
request could be created, but the CSM Portal's own lifecycle action bar
(`ChangeRequestActionBar.tsx`) renders nothing at all when
`legalNextStates` is empty — the reported symptom was "create works, but no
way to promote it," for every change request, not just one. `changeRequestForwardNextStates`/`legalChangeRequestNextStates`
(`change_request_repo.go`) now compute it: a forward-only graph
(New→Assess→Authorize→{Scheduled, Customer Approval}→Implement→
Review→{Closed, Customer Review}→Closed). Every edge except
`CustomerApproval`'s and `CustomerReview`'s own outgoing move (see below)
was read directly off a real change request sitting in that exact state
on the live ServiceNow instance (its own `state` field's dropdown, which
ServiceNow itself only ever populates with the choices it currently
considers legal) — confirmed, not guessed. `"canceled"` is additionally
offered alongside the forward move(s) from every non-terminal state, since
the Cancel Change action was observed available on every reachable state.
`Rollback`/`Closed`/`Canceled`
return `nil` (terminal, no legal forward move), matching ServiceNow's own
answer for a record with none.

> **Historical — superseded by "Approval flow by change type" and "Customer
> Approval / Customer Review checkboxes" above.** Authorize no longer offers
> Scheduled / Customer Approval to a human, and Review's branch is now decided by
> `customerReviewRequired` instead of offering both. Kept for the reasoning.

**Authorize and Review each have two confirmed forward moves, not one —
found the hard way.** A first revision of this map picked a single "common
case" edge for each (Authorize→Scheduled, Review→Closed), reasoning that
`domain.ChangeRequest.HasCustomerApproved`/`HasCustomerReviewed`
(`change_request.customer_approval`/`customer_review`) record whether the
customer **has already** signed off, not whether a given change request
**requires** that gate, so they can't be used to decide the branch — true,
but it was resting on an unverified assumption that one branch was simply
the common case. Checking several more real records directly disproved
that: two Authorize-state records with no other visible difference in the
fields this schema exposes (same type, both approval/review booleans
false) had dropdowns offering `Scheduled` on one and `Customer Approval` on
the other — and the identical split was found for Review (`Closed` on one
record, `Customer Review` on another, again with no discriminating field
found). Whatever ServiceNow actually keys this decision on is not visible
anywhere in this schema, so both confirmed branches are now offered for
each of these two states rather than guessing which one applies to a given
record. This means an engineer can be offered an action ServiceNow's own
workflow would consider illegal for that specific record — an accepted
risk here, matching `PatchChangeRequest`'s own pre-existing lack of a
legal-transition check (any enum value is accepted and
written directly; this map doesn't change that).
Revisit if the real gating field is ever identified.

**This risk only actually reaches an engineer for the Review branch.** The
webapp's own `ChangeRequestActionBar.tsx` hardcodes `"customer_approval"`
into its `NEVER_OFFERED_TARGETS` list — reached only by ServiceNow's own
approval process, never human-enterable there, per that list's own doc
comment — and filters it out unconditionally regardless of what
`legalNextStates` returns, so Authorize's `Customer Approval` entry is
accurate data that never becomes a clickable button. `"customer_review"`
carries no such exclusion, so Review's `Customer Review` entry does render
as a real, selectable action.

`CustomerApproval`/`CustomerReview`'s own **outgoing** edges (what a change
request already sitting in one of those two states advances to) are a
separate, smaller gap: no real change request was found sitting in either
state despite specifically checking, so both are inferred by sequence
position (`CustomerApproval` precedes `Scheduled`; `CustomerReview`
precedes `Closed`) rather than confirmed live.

**Change request creation always sets `state = 'NEW'` explicitly.** The column has
no `NOT NULL`/`DEFAULT`; leaving it unset produced a bug reported
live: a freshly created change request had `state = NULL`, and
`legalChangeRequestNextStates(nil)` returns `nil` — so a brand new change
request offered no promote action whatsoever, not even the one every
change request always starts with. Every change
request begins at New unconditionally (the org's Change Management process flow).
`CreateChangeRequestRequest.State` is still accepted on the wire (it's
shared with `PatchChangeRequestRequest`) but has no effect at creation and
is intentionally ignored by this insert.

_Historical: leaving New is now the Request Approval action. It is legal only from New, needs an assigned team, and the type decides the state written (Assess, Authorize, or Scheduled for a Standard change). See [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour)._

**New→Assess is a plain, ungated state change — `RequestApproval` has
nothing to do with it.** An earlier revision of this section documented the
New→Assess promote action as sending `{requestApproval: true}` (see
`ChangeRequestActionBar.tsx`/`buildTransitionPatch` on the frontend) rather
than `{state: "assess"}`, and had `PatchChangeRequest` locally force
`state = 'ASSESS'` whenever `RequestApproval` was true and `req.State`
wasn't itself separately provided — modeling New→Assess as a special
"request approval" ceremony, gated on the record actually being in New
(rejecting with a `ConflictError` otherwise). **Checked against the real
ServiceNow instance and confirmed wrong**: New→Assess is a plain, direct,
ungated state change — like picking a new value from a dropdown — with no
relationship to approval at all. The frontend now sends a plain
`{state: "assess"}` for this transition, exactly like every other one, and
`PatchChangeRequest` handles it generically via its existing
`if req.State != nil { ... }` branch, with no special casing for New→Assess.

`RequestApproval` is now a pure bookkeeping flag: `{requestApproval: true}`
still sets `change_request.approval = 'REQUESTED'` (other code/displays may
still care about that field), but has **no state-transition side effect at
all**, and is no longer gated on the caller's current state — it can be sent
against a change request in any state and only ever touches `approval`.

The one real approval-gated transition remains **Assess→Authorize**, handled
entirely by the separate `POST /change-requests/{id}/approvals/decision`
endpoint (`DecideChangeRequestApproval`) — unrelated to `RequestApproval` and
unchanged by any of this.

_Historical: the cascade is no longer scoped to Assess→Authorize. CAB approval in Authorize now moves the change to Scheduled or Customer Approval. See [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour)._

**That cascade did not actually exist when this section was first written.**
An earlier revision of this same fix claimed `DecideChangeRequestApproval`
"already cascades `change_request.state` forward on approval" — that claim
was false, based on a misread of an unrelated earlier test, and was never
actually verified. Live testing (after the direct "Change state -> Authorize"
button was removed, leaving the Approvers section the only path to Authorize)
showed approving did nothing at all to `change_request.state`. Fixed
properly: `DecideChangeRequestApproval` now applies the same
first-responder-wins quorum rule `buildChangeRequestApprovals` uses at read
time — a single approval, provided nobody on the same stage has rejected,
both (1) advances `change_request.state` from Assess to Authorize and (2)
cancels every other still-`REQUESTED` approver on that same stage, matching
real ServiceNow's own observed behavior on a genuine multi-approver group
(confirmed live: only the 1-2 who actually responded were left
Approved/Rejected, every other pending approver on the same group was moved
to Cancelled, not left sitting at Requested indefinitely). **A rejection
used to do neither** — see the dedicated writeup just below, which closes
that gap. The state cascade itself is still deliberately scoped to
Assess→Authorize only — a decision on an Authorize-stage approver still
cancels its own siblings, but has no state-cascade effect yet.

_Historical for the customer stages: a rejection of an internal stage still leaves the state alone, but a customer's rejection now moves the change (Customer Approval to Canceled, Customer Review to Rollback). See [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour)._

**A rejection now cancels its stage's other pending siblings too — exactly
like an approval does, at every checkpoint — but still never touches
`change_request.state`, in either direction.** This was a real, confirmed
gap, not a deliberate asymmetry: `decideChangeRequestApprovalQuery` only
ever flipped the acting approver's own row and returned, so a rejected
stage's other `REQUESTED` approvers were left sitting there forever, with
no way to tell "this stage was rejected" apart from "nobody has looked at
it yet" short of reading every row — exactly the same dead-end the original
cancellation fix (above) already closed for approvals, just left open on
the rejection side. `DecideChangeRequestApproval` now runs the identical
`UPDATE approval_stage_approver SET state = 'CANCELLED' ... WHERE stage_id
= $1 AND state = 'REQUESTED'` on a rejection too (factored into a shared
`cancelSiblingApprovalStageApprovers` helper both branches now call), at
Assess, Authorize, and Review alike — sibling-cancellation was never
Assess-specific to begin with, only the state cascade is.

`change_request.state` is deliberately left completely untouched by a
rejection, both before and after this fix — no forward advance (obviously:
nothing was approved) and, just as deliberately, **no backward rollback
either**. A live investigation of the real ServiceNow "Change Request -
Normal" workflow (wso2sndev.service-now.com) found a genuinely complex
reject/rollback pattern threaded through it — "Set Values — `cancelled when
reject`", "Set Values — `Rollback when reviews rejected`", and a dedicated
"Rollback To — `Rollback to Customer Approval Process`" activity that moves
`change_request.state` BACKWARD to an earlier stage — but that investigation
was ACL-blocked on the actual condition scripts before it could confirm
either which earlier state a given rejection rolls back to, or under what
precise conditions it does so. Implementing a guess at that targeted
rollback would be inventing product semantics with no confirmed basis
(the same discipline this file's own "On hold" section above and its
`CustomerApproval`/`CustomerReview` outgoing-edges writeup already apply to
similarly unconfirmed SN behavior), so this is left as a known, explicitly
flagged, accepted gap rather than a guess: a rejected change request simply
stays exactly where it already was.

**The "already-resolved stage" edge case this needed a decision on**: can a
rejection ever land on a stage some OTHER decision already resolved, and if
so, what should happen? Two sub-cases, handled differently and on purpose:

- A sibling of the SAME stage-resolving decision (the normal case this fix
  itself creates) can never reach this branch at all — every decision in
  this method runs inside a transaction that first locks the owning
  `change_request` row (`SELECT ... FOR UPDATE`), serializing every
  decision against every other one for the same change request, so the
  moment any decision (approval or rejection) cancels a stage's other
  `REQUESTED` siblings, a later decision attempt on one of those siblings
  fails at `decideChangeRequestApprovalQuery`'s own
  `state = 'REQUESTED'` WHERE clause first (`NotFoundError`, "no pending
  approval found") — it never even gets a `stageID` to act on, let alone
  reaches the cancellation code.
- Data this method did NOT itself create or resolve — a ServiceNow-synced
  stage, or one seeded before this fix shipped — has no such guarantee: an
  `APPROVED` row can legitimately coexist with other still-`REQUESTED` rows
  that were never cancelled, because whatever created them predates (or is
  outside) this method's own cancellation discipline. For exactly this
  case, the rejection branch checks `hasApproval` (mirroring the existing
  approval branch's own `hasRejection` check) before cancelling anything,
  and skips cancellation entirely when the stage already has an `APPROVED`
  row — a late/duplicate rejection on an already-resolved stage is a no-op
  on its siblings, not a destructive retroactive cancellation of approvers
  an earlier approval had every right to leave alone. Covered by
  `TestChangeRequestIntegration_DecideRejectionDoesNotDisturbAlreadyApprovedStage`,
  which seeds exactly this shape directly (bypassing
  `DecideChangeRequestApproval` for the approval, the way a sync would) and
  confirms the untouched sibling survives.

`TestChangeRequestIntegration_DecideRejectionCancelsSiblingApprovers` and
`...CancelsSiblingApproversAtEveryCheckpoint` (table-driven over Authorize
and Review, using a synthetic earlier-`approval_stage` history to push the
real stage to each ordinal — the same mechanism
`changeRequestApprovalStagePosition`/`isAssessStage` already read) are the
regression guards for the cancellation itself; the existing
`TestChangeRequestIntegration_DecideApprovalRejectionDoesNotCascade` already
covered (and still covers) the single-approver no-state-change case this
fix does not alter.

`domain.ChangeRequestApprover` also gained `CreatedOn`/`Comments` (both
`*string`, both read from `approval_stage_approver.created_on`/`.comments`
via `changeRequestApprovalApproversQuery`) to support a full UI redesign:
the CSM Portal's own Approvers list used to nest approvers under a
collapsible per-stage accordion card — reported live as confusing (an
approver looking for their own pending decision gained nothing from first
finding "their" stage card and expanding it) — and now renders as one flat
table (State/Approver/Assignment group/Comments/Created/Approved on),
matching real ServiceNow's own Approvers list layout exactly, with every
approver from every stage shown together rather than grouped.

**Linking** — `CaseID` (`work_item.parent_id`, the generic self-reference, migration
0039, not case-specific) and `AssignedEngineerID` are still PATCH-only. The
Customer Project / Deployments / Deployment products fields can now be set at
creation too (migration 0191, see "Customer project, deployments and deployment
products" below); `SearchChangeRequestView.Project`/`Case`
can still be empty (`EntityRef{}`)/`nil` for a change request that was created
without them and never linked — a real, valid state for this schema, not a bug.

**"On hold" is now a real, enforced concept — it had no representation
anywhere in this schema at all before.** A live investigation of the real
ServiceNow "Change Request - Normal" workflow (wso2sndev.service-now.com, all
56 activities mapped end to end) found "on hold" threaded through nearly
every stage transition: activities named "Assess and On hold" / "Authorize
and On hold" / "Internal Review and On hold", each immediately followed by
an `If — "Check if Change is \"On hold\""` branch that, when true, runs a
`Wait for condition — "Wait for On hold to be false"` before that stage's
own approval/transition logic is allowed to proceed at all. Nothing in
entity-service modeled any of this — no column, no gate, nothing — so a
change request here never stopped advancing through its lifecycle
regardless of any ServiceNow-side hold, a confirmed, real gap between this
mirror and the system it models.

- **Schema** (migration 0178): `change_request.is_on_hold BOOLEAN`,
  `on_hold_reason TEXT`. (`on_hold_started_on` was added here originally and dropped
  again in migration 0190 — ServiceNow has no equivalent field and nothing consumed it.) Shape follows two
  existing precedents in this same table rather than inventing a third: the
  boolean naming matches `is_customer_approval_required`/`is_customer_review_required`/
  `is_planning_visible_to_customers` (migration 0043), and the
  flag-plus-"since" pairing mirrors `work_item.workaround_provided_on`/
  `workaround_provided_by_user_id` (migration 0021) — a nullable TIMESTAMPTZ
  recording *when* a state began, not a second boolean. `on_hold_reason` is
  free TEXT, matching every other free-text change_request column here
  (`justification`/`impact_description`/...): there is no fixed, closed
  vocabulary of hold reasons anywhere to draw an ENUM from. All three are
  nullable with no DEFAULT, so a record that predates this migration simply
  reads as "never on hold" (`OnHold` nil on the wire) rather than `false` —
  the same "a record predating a column has no opinion on it" posture this
  file already documents for e.g. `account.deleted_on`.
- **Domain** (`internal/domain/change_request_search.go`, `change_request_write.go`): `SearchChangeRequestView` (and
  therefore `ChangeRequest`, which embeds it) gained `OnHold *bool`/
  `OnHoldReason *string` on the read side.
  `PatchChangeRequestRequest` gained `OnHold *bool`/`OnHoldReason *string` on
  the write side — plain optional pointers, not the tri-state
  pointer-to-pointer convention the Group C1/C2 "field-parity additions"
  use: `OnHoldReason` has no standalone "explicit clear" wire shape of its
  own (clearing it always goes through `OnHold: false` instead — see below),
  so a second level of nil-ness would have nothing to express.
- **Combinable, not exclusive — a deliberate, documented choice.** The task
  that added this asked for a reasoned choice between the two, matching
  whichever existing pattern this endpoint already follows most
  consistently. `UpdateCaseRequest` (case's own PATCH) has a real exclusive/
  combinable split (`state`/`watchList`/`assigneeEmail`/`parentId`/
  `acknowledge` mutually exclusive; `subject`/`description`/... freely
  combinable — see "PATCH /cases/{id}" above) — but `PatchChangeRequestRequest`
  has **no such grouping at all**: every existing field on this PATCH (state,
  impact, assignedTeamId, justification, requestApproval, ...) is already
  independently settable and freely combinable with every other field, with
  only one blanket "at least one field must be provided" check. Introducing
  a new exclusive group just for `onHold` would be inventing a new pattern
  for this one endpoint rather than following its own established one, so
  `OnHold`/`OnHoldReason` are fully combinable — including with `State`
  itself, which is exactly what the simultaneous-clear-and-advance behavior
  below depends on.
- **The gate** (`patchChangeRequestTx`, immediately after `work_item`'s own
  `UPDATE ... RETURNING id` succeeds — **not** before any write runs, see
  below for why): a PATCH that sets `state` is rejected with a
  `ValidationError` when `change_request.is_on_hold` is **currently**
  `true` — read fresh inside the same transaction, locked `FOR UPDATE`,
  never from whatever this same PATCH's own `crSets` might also be setting.

  **Caught on review, fixed before merge**: an earlier revision ran this
  check first, as a plain unlocked `SELECT`, before `work_item` was ever
  touched. That left a real race — a concurrent `{onHold: true}`-only PATCH
  could commit in the window between this read and this transaction's own
  later writes, letting a state-changing PATCH land against a record that
  was actually on hold by the time it committed. The fix isn't simply
  adding `FOR UPDATE` at that same early spot, though: every PATCH,
  state-changing or not, always writes `work_item` first (`wiSets` above
  always includes at least `updated_on`/`updated_by`) and `change_request`
  second (`crSets`, whenever it's non-empty) — so locking `change_request`
  at the old, earlier position would make this one code path take the
  *opposite* lock order from every other PATCH, and two transactions taking
  the same pair of locks in opposite orders is exactly how Postgres
  deadlocks. Moving the gate to run after `work_item` is already locked
  keeps the order consistently `work_item` → `change_request` everywhere.
  **The one deliberate
  exception**: `{state: X, onHold: false}` in the same request is allowed
  straight through — "take it off hold and advance in one call" (an
  approver clearing a hold and immediately promoting the record) is a
  legitimate, common single action, not two separate PATCHes, so a request
  that is *also* turning `OnHold` off is excluded from the gate rather than
  rejected by it. Taking a record off hold with no state change at all
  (`{onHold: false}` alone) is **never** blocked by anything, regardless of
  the record's current lifecycle state, terminal states included. A PATCH
  that never touches `state` at all (editing `description`, say) is
  completely unaffected by this gate either way, on-hold or not —
  deliberately: being on hold only ever blocks *advancing the lifecycle*,
  never any other field.
- **The write semantics** (same function, in the `change_request` `UPDATE`'s
  own field-by-field block): `OnHold: true` sets `is_on_hold = true`
  and sets `on_hold_reason` to `OnHoldReason` if provided in the same
  request, else clears it to `NULL` (a fresh hold event does not inherit a
  stale reason text from whatever hold period preceded it). `OnHold: false`
  always clears `on_hold_reason` to `NULL` regardless of whether `OnHoldReason` also accompanies the same request —
  taking a record off hold wins over setting a reason in the same call.
  `OnHoldReason` sent alone (`OnHold` omitted) only updates the reason text,
  letting a caller correct or add a reason on an existing hold without
  resending `OnHold` itself; it has no effect on `is_on_hold`
  and is not validated against the record's current
  on-hold status (a reason sent while not on hold is written but harmless —
  not cross-validated, matching this PATCH's existing "don't over-engineer a
  rarely-meaningful combination" posture elsewhere in this same field set).
- **Not done here, deliberately**: no search filter on `isOnHold` and no
  `AggregateChangeRequests` grouping by it — out of scope for this pass,
  following the same "accepted, not wired" posture `changeRequestWhereClause`
  already documents for `assignmentGroupId`. The webapp's own on-hold toggle
  and a blocked-reason display on the action bar are a deliberate follow-up
  cycle once this API contract exists, not part of this change.

**The customer's outcome flags are the customer's alone.**
`PatchChangeRequestRequest.IsCustomerApproved` / `IsCustomerReviewed`
(`domain.ChangeRequest.HasCustomerApproved` / `HasCustomerReviewed` on the read side;
columns `is_customer_approval_required` / `is_customer_review_required`, migration 0043,
plain booleans, no `approval_stage` involvement of their own) used to be written
straight through in `patchChangeRequestTx` from any caller, then (a first fix) from an
internal caller or a registered `PORTAL_USER` contact, one-way-locked
(`authorizeChangeRequestCustomerFlagWrite`). **Compliance rule (the user's decision):
no staff action records the customer's approval or review on the customer's behalf**
-- the answer is the customer's decision and ServiceNow's record of it is audited --
so that function, and the internal caller's right to stamp the flags, are gone:

- **A request that carries either flag from anyone but the customer is a 400** -- the
  caller is not an external customer answering (`IsExternalCaller`, which already
  returned through `answerCustomerStageViaPatch`): internal staff, staff who also hold
  an external record, an internal client credential, a context with no identity. True
  or false, alone or with a state or other fields, whatever is stored (a no-op
  `true` -> `true` is refused too): `isCustomerApproved cannot be set on the customer's
  behalf: the customer's approval can only be given by the customer in the Customer
  Portal` (likewise `isCustomerReviewed` / "review"; `refuseStaffCustomerOutcomeFlags`,
  decided before anything is looked at or written). Refused, never silently ignored,
  so a client that still sends them (the CSM microapp's edit dialog did) learns it.
- **The flags are stamped by exactly one thing**: the customer's own answer
  (`applyCustomerStageOutcome`, true only), through `PATCH {isCustomerApproved|
  isCustomerReviewed}` from a registered contact or the decision route -- see "Customer
  answers through PATCH". The one-way lock stays there: a rejection of a flag already
  `true` is a 400 `locked once set to true`. There is no override path for anyone.
- **Who is "a registered contact"**: `callerIsRegisteredPortalContact` -- a
  `project_contact` of the change request's OWN project (`work_item.project_id`), in
  state `REGISTERED`, holding the `PORTAL_USER` project role via `project_contact_group`
  -> `project_group_role` -> `project_role` (the join chain
  `CaseRepository.ProjectContactEmailsByRole` / `ProjectContactRepository` use). It has
  no shortcut for an internal caller any more, so nothing built on it can let staff answer
  for the customer.
- **A project with no qualifying contact** simply has nobody who can answer: the change
  request waits in the customer state (cancel, re-schedule or, for a review, roll back; a
  contact registered later is asked when the stored `projectId` is restated). Request Approval
  refuses to send a change there (rule 7 of the customer requirements lock, same test as the
  provisioning), so this is a legacy row or the residual edge (every contact deactivated after
  Request Approval).
- The CSM BFF refuses the two flags from its staff callers.
- **Tests**: `change_request_no_bypass_integration_test.go` (`TestChangeRequestNoBypassIntegration_*`),
  `change_request_repo_integration_test.go` (`TestChangeRequestIntegration_PatchCustomerFlag*`:
  staff refused whatever is stored; the registered contact, a contact of another project, a
  contact with no `PORTAL_USER` role and an invited one against the customer's own answer; the
  lock on a flag already true), `change_request_repo_test.go` (`TestRefuseStaffCustomerOutcomeFlags`,
  `TestRefuseStaffExitFromCustomerState`). **Environment quirk**: the local docker-compose
  stack's `CHANGE_REQUEST_TEST_DSN` connects as the `postgres` role, a Postgres superuser, which
  bypasses every RLS policy, so a "different project" / "invited contact" PATCH is refused by this
  code's own `ForbiddenError` instead of `work_item`'s RLS `NotFoundError`; the tests' doc comments
  say so, and the suite is also run as `csm_app` (RLS enforced).
