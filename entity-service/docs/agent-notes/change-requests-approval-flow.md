# Change requests: approval flow by change type

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Change requests: approval flow (parent section starts in [change-requests-overview.md](change-requests-overview.md))

### Approval flow by change type (current behaviour)

> **This section is the current contract and supersedes the Assess/Authorize/
> "Move to Assess" history further down wherever they differ** (that history
> is kept for the reasoning behind individual mechanisms). Code:
> `change_request_approval_flow.go` plus `patchChangeRequestTx` /
> `DecideChangeRequestApproval` in `change_request_repo.go`; migration
> `0188_change_request_approval_groups.sql`.

**A change request is created with exactly one of three types** — `standard`,
`normal`, `emergency` (ServiceNow's own "What type of change is required?":
Normal "requires one or more approvals", Standard "does not require approval",
Emergency "must be implemented as soon as possible"). `type` is **required** on
create: `repository.ValidateCreateChangeRequestType` is applied by the
create and the csm-portal BFF. `azure`/`infra`/…
still exist on synced legacy rows and read back fine but cannot be chosen at
create. **The type is locked by state, like the Customer Project and the two boxes** (rule 2b of
"Customer requirements lock", `checkChangeTypeEdit`): free while the change is New (a NULL state counts
as New), and from Request Approval on a PATCH naming a different type is a 400 `type can no longer be
changed: the change type decides the approval flow, which is fixed once approval has been requested
(current state: <state>). Cancel this change request and clone it to use another type.` in EVERY later
state, while resending the stored type (a whole-form PATCH) is an accepted no-op. It used to be the COUNT
of approval stages that locked it, which a Standard change never has (Request Approval writes no stage), so
a Standard change could be re-typed after Request Approval; the stage-count check stays as a second line for a REAL
change of type (`the change type cannot be changed once approval has been requested`) -- and no longer refuses a
resend of the stored type (`resendsStoredChangeType`), which a Normal or Emergency change, having a stage, used to be
punished for although the state rule accepts it.
`TestChangeRequestLockIntegration_TheTypeIsFrozenAfterNew` (every state x every type, the Standard-after-Request-Approval
case and the Normal-with-a-stage resend through the real flow, an unsupported type).

| Type | Flow |
|---|---|
| Normal | New →(**Request Approval**)→ Assess `[Peer Approval]` → Authorize `[CAB Approval]` → **Scheduled automatically on CAB approval** → Implement → Review → Closed |
| Emergency | New →(**Request Approval**)→ Authorize `[ONE stage: CAB Approval, in the existing "CAB Approval" group; no Peer, no Assess]` → **Scheduled automatically on that CAB approval** → Implement → Review → Closed |
| Standard | New →(**Request Approval**)→ **Scheduled** (no approval stages at all) → Implement → Review → Closed |

Two off-ramps/loops sit outside the table: **Roll back** (from Review / Customer
Review, final) and **Re-schedule** (a loop out of Customer Approval that asks the
customer again: the state does not move and nothing goes through CAB again; see
"A customer's proposed time" below).

The table is the flow with both creation-form checkboxes **unticked**. With
**Customer Approval** ticked, every "→ Scheduled" above becomes "→ **Customer
Approval** → (the customer's own approval) → Scheduled"; with **Customer Review**
ticked, "Review → Closed" becomes "Review → **Customer Review** → (the customer's
own review) → Closed". See "Customer Approval / Customer Review checkboxes" below.

**Compliance rule: no staff action records the customer's approval or review on
the customer's behalf.** The customer's answer is the customer's decision and
ServiceNow's record of it is audited; a decision made for the customer and stored
as theirs would be a compliance problem. A change in Customer Approval / Customer
Review therefore moves on **only through the customer's own answer**, given in the
Customer Portal (`PATCH {isCustomerApproved|isCustomerReviewed}` from a registered
contact, or the decision route on their own approver row -- "Customer answers
through PATCH" below). There is no "Bypass customer approval" / "Bypass customer
review" (they were a manual `{state: scheduled}` / `{state: closed}` that stamped
the flag): the refusal is the same whatever the project, the contacts or the
stage (see the first bullet after the table). What staff keep: **Cancel** (any
non-final state), **Re-schedule** out of Customer Approval (the customer is asked
again) and **Roll back** out of Customer Review (while nobody is being asked).
Emergency changes are acted on without the customer's consent: they do not tick
the customer boxes, and cannot (see "Emergency: one CAB stage, no customer step" below).
Same rule for every door: the PATCH, the decision route (a
caller decides only their own `REQUESTED` row), create and clone (always New), the
GitHub sync's `SetState` (refuses to leave a customer state).

* **The transition graph of `PATCH {state}`** (`change_request_transitions.go`).
  One table, `changeRequestForwardNextStates` + `changeRequestRollbackFrom` + Cancel from every
  non-final state, is read twice: `legalChangeRequestNextStates` renders it as `legalNextStates`
  and `checkStaffStateRequest` enforces it in `patchChangeRequestTx` (right after the row lock),
  so what the portal offers is exactly what the service accepts. A staff request may name the
  state the change is already in (a resend: no move) or a move out of it:

  | from | staff may request by PATCH |
  |---|---|
  | new (or NULL) | `assess` (Request Approval), `canceled` |
  | assess | `canceled` only: the **peer approval** moves it on (Assess -> Authorize is the cascade's) |
  | authorize | `canceled` only: the **CAB approval** moves it on (to scheduled, or customer_approval -- never customer_approval for an Emergency change) |
  | customer_approval | `authorize` (Re-schedule / Propose a different time: **the state does not move**), `canceled`: the **customer's answer** moves it on -- and WSO2's **Accept proposed time** (`confirmCustomerUpdatedDate`, no state named), only while the customer's own proposal waits |
  | scheduled | `implement`, `canceled` |
  | implement | `review`, `canceled` |
  | review | `closed` (or `customer_review` when `customerReviewRequired`), `rollback`, `canceled` |
  | customer_review | `rollback` (while nobody is asked), `canceled`: the **customer's review** moves it on |
  | closed, canceled, rollback | **nothing: final** |

  Every other request is a 400 and writes nothing: from a **final** state
  `state "implement" cannot be set manually from canceled: a change request that is canceled
  cannot be moved` (likewise `closed`, and `rolled back` -- this replaces the rollback-only
  guard: a change canceled in Customer Approval used to be revivable to Implement / Review /
  Closed / Customer Review with no customer answer, and `{state: implement}` from New, Assess or
  Authorize used to skip Peer and CAB approval and the customer); a **jump** `state "implement"
  cannot be set manually from assess: it is waiting for its peer approval, which moves it on by
  itself; the moves open to staff from assess are: only canceled` (what the change waits for,
  then the open moves); out of a customer state the customer-answer refusals below
  (`refuseStaffExitFromCustomerState`); `scheduled` / `customer_approval` / `authorize` (outside
  Re-schedule) / `rollback` (outside the review states) / `assess` (not New) / `new` keep the
  refusal of their own -- **also when the change is already in that state** (a resent
  `{state: scheduled}` is still a 400: staff never name it; the other resends -- `new`, `assess`,
  `implement`, `review`, `customer_review`, `closed`, `canceled` -- are accepted no-ops). Through
  the API the requested state must be the exact lower-case value: `changeRequestService.PatchChangeRequest`
  refuses anything else (`" IMPLEMENT "` included) with a 400 `state contains invalid value: X`
  before the repository runs. The repository itself trims and folds case (`" IMPLEMENT "` is
  `implement` there, and a value that is not a state is a 400 `state "X" is not a change request
  state`), which only a caller inside the service, such as the repository tests, reaches.
  **`legalNextStates` of Assess no longer lists `authorize`**: the PATCH always refused
  Assess -> Authorize (only the peer approval takes it), so the portal was offered an edge the
  service would not accept; `assess` offers `["canceled"]`. A NULL state is New for the PATCH
  but has no `legalNextStates` (as it never had). Tests: `TestChangeRequestStaffTargets`,
  `TestCheckStaffStateRequest_*`, `TestTransitionRefusalMessages` (unit) and
  `TestChangeRequestTransitionsIntegration_*` (every state by every request, with every box
  combination, native and migrated-shaped rows; Cancel-then-revive from every customer-state
  exit and from Closed / Rollback; no step skipped; spelling), run as a superuser and as `csm_app`.
* **"Request Approval" is the one human action out of New** and is always sent
  as `{state: "assess"}` (legalNextStates of New is `["assess","canceled"]` for
  every type — the webapp contract). The state written is chosen from the type,
  never by the caller: Assess / Authorize / Scheduled. It is only legal from New
  (a resend that matches the resulting state is an idempotent no-op; anything
  else is a 400). It still requires an assigned team.
* **There is no "Schedule" action.** `scheduled` is never in `legalNextStates`
  and a manual `{state: "scheduled"}` (or `"authorize"` / `"customer_approval"`)
  PATCH is rejected (400) **from every state, `customer_approval` included**:
  Scheduled is reached only by the CAB approval cascade, by Request Approval
  on a Standard change, or -- out of `customer_approval` -- by the customer's own
  approval. Out of `customer_approval` the 400 is `state "scheduled" cannot be set
  manually from customer_approval: the customer's approval can only be given by
  the customer in the Customer Portal; cancel the change or re-schedule it
  instead`, whatever the project (none, no contacts, only the creator), whether
  anybody was asked, whether a stage is live or already decided, and with or
  without `isCustomerApproved` in the body (`customerOutcomeRefusal`). The
  same holds for `{state: "closed"}` out of `customer_review` (`... from
  customer_review: the customer's review can only be given by the customer in the
  Customer Portal; roll the change back or cancel it instead`, or `... cancel the
  change instead` while the customer group is being asked, because a failed
  review is then theirs to give too), and for **every other destination** out of a
  customer state but Cancel, Re-schedule (`customer_approval`) and Roll back
  (`customer_review`) -- `{state: "implement"}` would skip the customer exactly as
  `scheduled` would (`refuseStaffExitFromCustomerState`, which keeps the customer's wording
  for these two states; staying where it is, e.g. a resent Request Approval on a Standard
  change, is not an exit). A refused PATCH writes nothing
  (state, flags, approver rows and `updated_on` stay). Nor can staff send the
  customer's flags: `isCustomerApproved` / `isCustomerReviewed` from anyone but
  the customer (an internal caller, staff who also hold an external record, an
  internal client credential), true or false, alone or with a state, is a 400
  `isCustomerApproved cannot be set on the customer's behalf: the customer's
  approval can only be given by the customer in the Customer Portal` (likewise
  `isCustomerReviewed`; `refuseStaffCustomerOutcomeFlags`) -- refused, not
  ignored. The CSM portal has no "Bypass customer approval" / "Bypass customer
  review" entries in its "Change state" menu any more.
  `legalNextStates` per state (the single source of truth the webapp renders): new
  `[assess, canceled]`, assess `[canceled]` (the peer approval moves it on), authorize
  `[canceled]` (the CAB approval does),
  customer_approval `[authorize, canceled]` (`authorize` = Re-schedule / Propose a different time;
  the state does not move; WSO2's Accept proposed time is not a state: it is its own request,
  `confirmCustomerUpdatedDate`, so `scheduled` is still never offered), scheduled
  `[implement, canceled]`, implement `[review, canceled]`, review
  `[closed, rollback, canceled]` -- or `[customer_review, rollback, canceled]` when
  `customerReviewRequired` --, customer_review `[rollback, canceled]`, terminal
  states none. **While a live Customer Review stage exists (the project's contacts
  are being asked, see "Customer Group" below) `customer_review` offers only
  `[canceled]`**: the manual `rollback` is withdrawn and refused too (a member's
  rejection rolls the change back). `customer_approval` is `[authorize, canceled]`
  live or not (Re-schedule stays: an internal user may re-plan, which supersedes
  the pending request -- and, with nobody to ask, is refused).
* **Re-schedule** (the process diagram's "Time Change" loop). In
  `customer_approval`, `PATCH {state: "authorize", plannedStartOn?,
  plannedEndOn?}` asks the customer about a new planned time. **`authorize` is the
  wire name of the loop, not a destination: the change STAYS in `customer_approval`
  and nothing goes through CAB again** (the change itself has not changed, only
  its time -- the user's rule; the old loop through CAB is deleted,
  `provisionReauthorizationStage`). It is the one manual way to use `authorize`; from any
  other state the PATCH is a 400 `state "authorize" cannot be set manually: it is
  reached automatically through the approval flow (Request Approval, then peer
  approval); it can only be set by hand to re-schedule a change from
  customer_approval`. **"Time Change = Yes" is enforced** when no customer proposal
  waits: the request must carry a start and/or end that differs from the stored
  instant, else 400 `re-scheduling requires a changed planned start or end: ...` (a
  bound that is not a date-time: 400 `plannedStartOn must be a valid date-time, either
  RFC 3339 ... or YYYY-MM-DD HH:MM:SS in UTC ...`, see "The planned window is parsed
  here"; an end before the start: 400 `the planned start must not be after the planned
  end`; an end equal to the start: 400 `... must not be the same as the planned end: the
  window must have a duration`). The on-hold gate applies; the whole PATCH is one
  transaction, so a re-schedule that cannot be satisfied changes nothing.
  Effects: the new window is applied; the customers' pending request is cancelled
  (the stage stays as a record, `cancelLiveCustomerStages`) and a fresh "Customer
  Approval" stage is provisioned for the project's registered contacts
  (`provisionCustomerStage`), one `REQUESTED` row each, the creator listed cancelled:
  the customer is asked again **at once**, for every change that is in Customer Approval (Normal and
  Standard reach it; an Emergency change never enters it, but one that is already there -- from before
  the rule, or migrated -- is re-scheduled and asked again like any other, and a Re-schedule nobody
  can be asked about is refused whole -- `TestChangeRequestFlowIntegration_RescheduleLegacyEmergencyInCustomerApproval`). The Review checkpoint is still provisioned later (only the FIRST
  stage of each label counts for the ordinal, `provisionApprovalStage`). Stage order
  after one loop of a Normal change: Peer, CAB, Customer Approval (cancelled),
  Customer Approval (live). **A Re-schedule writes no flag at all**: not our own
  `customer_approval_required` (it used to write true, because the CAB cascade that
  ended the loop read it; the loop no longer reaches the cascade) and never the
  sync-owned `is_customer_approval_required`. **It is refused when nobody can be asked**
  (`requireSomebodyToAsk`, the function Request Approval's refusal uses, same text:
  `customer approval is required but nobody on this project can be asked (no
  registered contact other than the requester): register a contact for the project
  first`; a change with no Customer Project at all is not judged, as there): it used to
  be accepted and leave the change waiting. The loop can be repeated.
  **Old-flow changes still in flight** (a Normal change re-scheduled
  before this loop changed: in `authorize` with a fresh CAB stage live and the
  customer's request cancelled) finish through the CAB as they always did, with no data
  fix: approval cascades to `customer_approval` and asks the customers afresh
  (`TestChangeRequestFlowIntegration_StaleApprovals_OldFlowRescheduleStillFinishesThroughTheCAB`).
  Tests: `TestChangeRequestFlowIntegration_Reschedule*`,
  `TestChangeRequestRescheduleLegacyIntegration_*` (native and migrated-shaped rows,
  Normal and Standard, a project with contacts, with none -- refused -- and with no
  project, and the customer's own proposal).
* **Roll back** (`rollback`) is the failed-review off-ramp of the process
  diagram and is offered from exactly two states, `review` (internal review
  failed) and `customer_review` (customer review failed), whether or not
  `customerReviewRequired` is set (`changeRequestRollbackFrom`). A manual
  `{state: "rollback"}` from any other state is a 400 `state "rollback" can only
  be set from review or customer_review`; from `customer_review` with a live
  customer stage it is refused like a manual `closed` (the group's members
  decide; their rejection already yields `rollback`). The on-hold gate applies.
  Rolling back stamps no `is_customer_review_required` (`isCustomerReviewed`
  alongside it is a 400, as it is from staff in any request), provisions no stage, and **cancels every still-
  `REQUESTED` approver row** of the change (all stages stay as a record; the
  customer-group rejection cascade does the same). **`rollback` is final**:
  `legalNextStates` is none and any other state PATCH out of it is a 400
  (`state "implement" cannot be set manually from rollback: a change request that is rolled
  back cannot be moved`, the same refusal as for closed and canceled; a repeated
  `{state: rollback}` keeps `state "rollback" can only be set from review or customer_review`). Cancel and
  Close do the same since "An approval is only actionable in its stage's state"
  (below): every `closed` / `canceled` / `rollback` change has no `REQUESTED` row
  left, internal stages included (this supersedes the earlier "Cancel does not
  cancel the internal stages' pending approvers"). Project stats "outstanding" counting is unchanged by this.
* **An approval is only actionable in its stage's state** (bug: an internal
  reviewer kept Approve / Reject on the *Review* stage of a change that was
  already `closed`, and while it waited at `customer_review` for the customer).
  Deciding Review changes no state -- a human moves the change on -- and nothing
  used to cancel the Review stage's other approvers when it left Review, so their
  rows stayed `REQUESTED` for ever. Now every stage is tied to the one state in
  which it can be decided (`approvalStageDecidableState`,
  `change_request_approval_flow.go`; the kind comes from `classifyApprovalStage`:
  explicit `checkpoint_label` first, the legacy positional fallback second):

  | Stage kind (label) | Decidable only while the change is in |
  |---|---|
  | Peer Approval (`Assess`) | `assess` |
  | CAB Approval (`Authorize`; also the label an earlier build wrote for an Emergency change, `ECAB Approval`) | `authorize` |
  | Review | `review` |
  | Customer Approval | `customer_approval` |
  | Customer Review | `customer_review` |

  A stage of unknown kind (`stageKindOther`: a ServiceNow-synced stage past the
  first two positions, or with an unrecognised label) and a change with a NULL or
  unknown state are **never guarded** -- ServiceNow-synced data behaves as before.
  It is enforced four ways:
  * **Auto-cancel** -- `reconcileStaleApprovers`, run in the same transaction at
    the end of every path that writes `change_request.state`: `patchChangeRequestTx`
    (whenever the PATCH carries a state: forward moves, Re-schedule, Roll back,
    Cancel, Close, the customer outcomes, on-hold-off-and-advance) and
    `DecideChangeRequestApproval` (after its cascades: Peer -> Authorize, CAB
    -> Scheduled / Customer Approval, the customer stages' outcomes) and the
    GitHub sync's state writer (`githubMutationRepository.SetState`, a closed issue
    closing the change). It sets
    to `CANCELLED` (stamping `updated_on` / `updated_by`) every still-`REQUESTED`
    row of every stage whose decidable state is not the change's *current* state --
    and **every** still-`REQUESTED` row once the change is `closed`, `canceled` or
    `rollback`. It runs after the stage the new state needs was provisioned, so
    that stage (the Review stage on entering Review, a customer stage, the fresh
    CAB stage of an old-flow Re-schedule still in flight) is kept; the
    superseded customer stage of a Re-schedule stays as a cancelled record. Examples: Review -> Customer Review /
    Closed / Rollback / Canceled cancels the Review approvers; leaving Customer
    Approval cancels the customer's. Request Approval (New -> Assess provisions
    Peer for `assess`; an Emergency's New -> Authorize provisions its one CAB stage for
    `authorize`; Standard has no stage) is unaffected.
  * **Decision guard** -- `DecideChangeRequestApproval` resolves the caller's
    pending stage (their oldest `REQUESTED` row on a stage decidable in the
    current state, else their oldest one) and, when that stage's kind has a
    decidable state and the change is in another *known* state, refuses with a
    **409** `ConflictError` and changes nothing: `this approval is no longer
    pending: the change request is in <State>, but the <Stage> stage can only be
    decided while it is in <State>` (e.g. `... is in Closed, but the Review stage
    can only be decided while it is in Review`). The who-may-decide checks
    (creator, internal-only) come first. This covers rows the reconcile never saw
    (written before it existed, or by a path that does not run it -- e.g. a
    direct database write or the ServiceNow sync). The decision's UPDATE is narrowed to the
    resolved stage, so a caller holding a stale row and a live one decides only the
    live one. The BFF passes the 409 message through on the decision endpoint
    (`mapApprovalDecisionError`), as it does a 403's.
  * **`canDecide`** is `false` for a `REQUESTED` row whose stage's decidable state
    is not the change's current state (`markCanDecide`), so the webapp (which
    renders Approve / Reject from `canDecide`, never from the state) disables them.
  * **Migration 0193** (`0193_change_request_cancel_stale_approvals.sql`) is the
    data fix for rows written before this: idempotent, it cancels every `REQUESTED`
    row (a) of any change that is `CLOSED` / `CANCELED` / `ROLLBACK`, and (b) of
    a stage with an explicit `checkpoint_label` (the map above, in a SQL `CASE`,
    legacy `Assess` / `Authorize` included) whose state differs from the change's
    current state. It never touches rows of a stage with a NULL / unrecognised
    label unless (a), a change with a NULL state, rows that are not `REQUESTED`, or
    the change request itself; `updated_by` is
    `migration:0193_change_request_cancel_stale_approvals`. It flags the session
    internal (`set_config('app.is_internal', 'true', false)`, cleared at the end)
    because `approval_stage_approver` is FORCE row-level secured. Safe to re-run.

  Tests: `change_request_stale_approvals_integration_test.go`
  (`TestChangeRequestFlowIntegration_StaleApprovals_*`: the Review -> Customer
  Review -> Closed lifecycle with stages / row statuses / `canDecide` after every
  step, Review -> Closed, Roll back, Cancel from every state, the Re-schedule loop,
  Emergency (its one CAB stage) / Standard unaffected, the guard on crafted legacy rows, unguarded
  ServiceNow-style stages, the GitHub state write, the migration) and the unit tests
  `TestApprovalStageDecidableState*` / `TestApprovalStageOutOfState` /
  `TestStaleApprovalRefusal` in `change_request_repo_test.go`.
* **Approver pools are INTERNAL-only.** Every internal stage (Peer, CAB,
  Review) is decided by WSO2 staff, who see every project; an external
  (customer) user sees only the projects they are a registered contact of, so an
  approver row for one could never be found, let alone decided. A pool is
  therefore filtered, when it is resolved, to **active** (`"user".is_active`,
  NULL counting as active) users whose **`"user".user_type = 'INTERNAL'`** (the
  type `recompute_user_type()` derives from the `internal`/`admin` roles;
  `EXTERNAL`, `SYSTEM` and `NOT_AVAILABLE` users are never eligible) —
  `internalApproverIDs` / `onlyInternalApprovers` in
  `change_request_approval_flow.go`, applied to the peer pool (assigned group and
  the `Devops Approval` fallback), the CAB group and the Review pool. The
  same test is applied again at decision time (`approverDecisionBlock`, also what
  drives `canDecide`): a non-internal user holding an internal-stage row is
  refused with a 403 (`only active internal (Choreo Labs) users can approve or reject
  the <stage> stage ...`) and gets `canDecide=false`. The customer stages
  (below) are the exception: their approvers are the project's registered
  customer contacts, external by nature. An internal stage whose group has
  members but no eligible internal one is a 400 that says so (`... has no active
  internal (Choreo Labs) members to provision as <stage> approvers: external/customer
  users and inactive users cannot approve an internal stage`).
* **Approver pools.**
  * *Peer Approval* — Normal only. **Every active internal member of the change's
    assigned group** (`team_member.group_id`), whatever team type that group is.
    The creator is still listed, as a `CANCELLED` row, and never counts towards
    the pool. Who is experienced enough to peer-approve is decided when people
    are added to the group (membership management), **not** when the stage is
    provisioned. The pool is the **`Devops Approval`** group
    (`domain.PeerApprovalFallbackGroupName`, the ServiceNow flow's peer approval
    group, same rules) only when there is no assigned group or the assigned group
    yields nobody eligible (no active internal member other than the creator).
    Neither → 400 "no eligible peer approvers" (which, when the `Devops Approval`
    group has no members at all, also says the sync from the previous system does not mirror
    that group's membership -- see "Empty approver groups" below).
  * *CAB Approval* — the one group (`CAB Approval`) of **both** the Normal change's
    second stage, **right after** peer approval, and the Emergency change's ONLY
    stage (the previous system has no Emergency CAB: an Emergency change is approved by the
    same CAB group, and a migrated Emergency change has exactly that one stage and
    no Peer stage). For Normal it is provisioned inside the peer-approval decision's
    transaction; if it cannot be (nobody eligible) the peer decision is **rolled
    back** with a 400 rather than stranding the change in Authorize. For Emergency
    it is provisioned by Request Approval (position 0). Request
    Approval also pre-validates the CAB pool so the failure is early.
  * Standard: no stage.
  * *Review* — assigned team, provisioned on a `{state: "review"}` PATCH once
    exactly two stages exist, i.e. Normal only. Its approvers can only decide
    while the change is in `review`: moving on (Customer Review / Closed /
    Rollback / Canceled) cancels the rows nobody answered.
* **Local seed personas** (`scripts/csm-compose/seed-entity-service.sql`) — a
  separate set of people for exercising the approval and customer-approval flows
  locally, so the fixtures do not hang on jane.doe / john.smith (whose rows stay:
  cases, time cards, the customer portal and other seed data use them). All on
  `example.com`; `user_type` is *derived* from the role by
  `recompute_user_type()`, not set by hand.

  | Persona | Email | Role → `user_type` | Seats |
  |---|---|---|---|
  | Alice Perera | `alice.perera@example.com` | `internal` → INTERNAL | group "Example Corp ABT" (901, the assigned group of every fixture), "CAB Approval" (also the Emergency change's one stage), "Devops Approval"; peer approver on CHG-FIXED-003 (requested) / -004 (approved) |
  | Bob Fernando | `bob.fernando@example.com` | `internal` → INTERNAL | same groups; peer approver on -003 (requested) / -004 (cancelled) |
  | Carol Silva | `carol.silva@example.com` | `internal` → INTERNAL | same groups; peer approver on -003 (requested) / -004 (cancelled) |
  | Dave Mendis | `dave.mendis@example.com` | `customer` → EXTERNAL | registered `PORTAL_USER` contact of project 401 "Example Corp Production"; Customer Approval approver on CHG-FIXED-007, Customer Review on -008 (requested) |
  | Erin Jayawardena | `erin.jayawardena@example.com` | `customer` → EXTERNAL | same as Dave |
  | Mira Santos | `mira.santos@lumenworks.example` | `customer` → EXTERNAL | registered `PORTAL_USER` contact of the generated project **"Lumen Works Platform"** (found by name — its id is random per database; a no-op where no such project exists, picked up by the next seed run after the seed-generator created it): its Customer Group, the people asked at Customer Approval / Customer Review |
  | Noel Prasad | `noel.prasad@lumenworks.example` | `customer` → EXTERNAL | same as Mira |

  * **Who can give the customer's answer, locally**: only the customer personas -- dave and
    erin (project 401), mira and noel (Lumen Works Platform) -- in the customer portal, on
    the change requests of their own project. alice, bob and carol (internal) are the CAB /
    peer approvers and the staff in the CSM portal: on CHG-FIXED-007 / -008 (or any change in a
    customer state) their `{state: "scheduled"}` / `{state: "closed"}` and their
    `isCustomerApproved` / `isCustomerReviewed` are 400s, and `POST .../approvals/decision` is a
    403 while the stage is live (a 404 when none is); there is no bypass. They can Cancel,
    Re-schedule (`customer_approval`) and Roll back (`customer_review`, when nobody is asked).
  * jane.doe (internal) is the requester persona: still a *team* member of Example
    Corp ABT (so `/users/me` and `GET /teams/{id}/members` keep working) but
    deliberately out of the *group* (`team_member.group_id` NULL), and in no CAB /
    Devops group. john.smith (a customer) is still in the assigned group on
    purpose — the standing probe of the INTERNAL-only pools: Request Approval on
    CHG-FIXED-002 provisions alice, bob and carol, never john. Neither is a
    registered contact of project 401 any more (Other Corp's sam.other is
    unchanged).
  * The seed also removes the **old group-based Customer Group** (groups 911 / 912,
    "Example Corp Customer Approvers", with their memberships) from a database seeded
    by an earlier version: the Customer Group is now the project's registered contacts
    and nothing references those groups. Re-run the seed with
    `docker-compose up -d migrate`.
  * The **`Devops Approval`** group (the peer fallback) is seeded with the three
    internal personas — it is created only when no group of that name exists.
  * **The local stack connects as `csm_app`, not `postgres`.** A superuser skips every
    row-level-security policy, `FORCE ROW LEVEL SECURITY` or not, so with entity-service on
    `postgres` the `work_item` project-membership policies never applied: a customer could read
    another project's change request (and its approver list) by id. `migrate-and-seed.sh` creates
    `csm_app` (`NOSUPERUSER NOBYPASSRLS`) and re-grants it after every migration pass;
    `docker-compose.yml` points entity-service's `DB_USER` at it. Migrations and seeds still run as
    `postgres`. Verified as `csm_app`: dave asking for a Lumen Works change request gets 404 on the
    detail, the PATCH and the decision (200 with an empty list on `/approvals`); mira likewise for
    project 401; each customer reads and answers their own. Integration tests that use
    `CHANGE_REQUEST_TEST_DSN` still connect as `postgres` (a superuser), so they see the
    superuser behaviour.
  * **Local fixtures are dev-only, and the sync owns the schema.** Files under
    `scripts/csm-compose/fixtures/` are named for the migration they follow and run straight
    after it (recorded as `fixture:<version>` in the stack's own `schema_migrations`; safe to
    re-run). They load rows ServiceNow would supply (`0031_project_type_table.sql`, the
    `0121_timezone_table.sql` stand-in time zones) or converge an OLD local volume to the
    sync's table (`0136_change_request_deployment_table.sql`: a volume built before the sync's
    0136 was mirrored has that junction without its `id`, and the sync's `CREATE TABLE IF NOT
    EXISTS` leaves it so). They are not migrations and nothing outside the compose stack runs
    them; they never declare a table, column or type for the repo, because csm-sync-service's
    ServiceNow schema is the authority and `entity-service/migrations/` only mirrors it.
  * **Traps** (both from `seed-team-schedule.sql`): never grant the `internal`
    role to a customer (`recompute_user_type()` checks internal before external,
    so that customer becomes INTERNAL and gets unrestricted scope), and the
    personas' `user_role` rows carry **no** `created_by` — that file deletes every
    `created_by = 'seed'` internal grant of anyone outside its own roster.
  * **Self-healing.** Most seed rows are `ON CONFLICT DO NOTHING`, which would
    leave a database seeded before the personas on jane/john for ever. The
    personas and the eight `CHG-FIXED-*` fixtures are therefore upserted /
    deleted-and-reinserted: re-running the seed (`docker-compose -p <project> up
    -d migrate`, which runs it every time) removes jane/john's contact, CAB and
    approver rows (and the personas' old ECAB group seats), installs the personas' and **resets the fixtures to their
    starting state** (state, stamps, stages, approvers), so no volume wipe is
    needed. The Playwright suite re-runs the seed before it starts.
  * **Who the customer portal's real-stack specs play**
    (`apps/customer-portal/webapp/tests/e2e/specs/local/`, "State-changing local specs" in its
    README). dave and erin answer, reject, review and propose on **CHG-FIXED-007 / -008**, and on
    **CHG-FIXED-005** (the Standard change: `PATCH {state: assess}` by alice through the CSM BFF
    puts it in Customer Approval with both contacts asked). **alice** is the CAB approver who
    approves a customer's proposed window (`POST /change-requests/{id}/approvals/decision`) so the
    change returns to Customer Approval; **mira** (Lumen Works Platform) is "a customer of another
    project" and must get 404 on project 401's change requests. The specs re-seed in the stack's
    Postgres (`E2E_POSTGRES_CONTAINER`, never a guessed name) before every test and after their
    file, and read raw rows back as `postgres`, which is why the fixtures' approver rows are asserted
    exactly: after one proposal loop the history is the cancelled Customer Approval rows, the CAB
    stage, then fresh Customer Approval rows for dave and erin. Their planned dates are NULL in the
    seed, so a proposal there is a whole new window. entity-service reads the zone-less
    `YYYY-MM-DD HH:MM:SS` both portals send as UTC itself (`change_request_window.go`), not in the
    database session's `TimeZone`, so the specs hold on a database set to any zone.
  * **What the customers can see in the customer portal.** The portal's Operations
    menu (Service requests, Change requests) comes from `GET /projects/{id}/features`,
    i.e. the project's `project_type` flags `has_service_request_read_access` /
    `has_change_request_read_access` (migration 0130). The local fixture row
    "Subscription" (`…a3`, the type of projects 401 / 402) is created with every flag
    FALSE, so the seed **sets those two flags** (an `UPDATE` of that one
    `created_by = 'local-fixture'` row, so it also corrects a database seeded earlier;
    no other flag or type is touched), and moves **"Lumen Works Platform"** (random
    project type, per database) onto "Subscription" when its type does not grant change
    request read access. (`"user".timezone`, which `GET /users/me` selects, is the
    sync's: `0122_user_add_timezone.sql` adds it, so the seed no longer does.)
  * **How each caller is scoped in the compose stack** (`AccessService.ResolveScope`;
    `docker-compose.yml`'s entity-service block). A caller that is in none of
    `M2M_CLIENT_IDS` / `CSM_PORTAL_BACKEND_CLIENT_ID` / `CUSTOMER_PORTAL_BACKEND_CLIENT_ID`
    is resolved from its forwarded `x-user-id-token` alone (INTERNAL → everything,
    EXTERNAL → the projects they are a registered contact of), which is how both portal
    backends already behave here; `CUSTOMER_PORTAL_BACKEND_CLIENT_ID` makes that a
    guarantee for the customer backend (it stays scoped even if also listed in
    `M2M_CLIENT_IDS`). `CSM_PORTAL_BACKEND_CLIENT_ID` / `CSM_PORTAL_USER_DOMAIN` stay
    unset: the staff and customer personas share `example.com`. `M2M_CLIENT_IDS` lists only
    the pure machine-to-machine services (`csm-integration-service`,
    `csm-notification-service`); the old `AUTH_INTERNAL_CLIENT_IDS` is read by nothing.
  * Tests: `TestChangeRequestSeedIntegration_*` (personas, fixture approvers, the
    seeded assigned group / CAB end to end (Normal and Emergency), the Devops fallback, and the
    seed's self-healing from the old shape inside a rolled-back transaction),
    `_SeedCustomerGroupFixtures`, `_CustomerPortalEntitlements` (the project type
    flags and Lumen's type, from the old shape, twice, with nothing else touched).
* **`CAB Approval` and `ECAB Approval` groups** are created by migration 0188
  (fixed ids `00000000-0000-4000-8000-00000000ca01` / `…eca1`) only when no group
  of that name exists, idempotently; membership is NOT seeded (set by an operator;
  the local compose seed adds the three internal personas to CAB — see "Local seed
  personas"). **Only the CAB group is resolved**: the previous system has no Emergency CAB,
  so nothing resolves the ECAB group any more (no constant, no checkpoint, no pool).
  Its row is left in place -- migration 0188 is untouched, and an in-flight Emergency
  change from before this rule may still point a stage at it (see "Emergency: one CAB
  stage, no customer step" below).
  Groups are resolved **by name**; members are `team_member.group_id` (and
  `team_member.team_id` of a team with that name, which is how the CR-notice
  flow addresses them).
* **The creator may not approve at any stage** (peer, CAB) — they may
  still cancel. The creator is the user whose email is `work_item.created_by`
  or who is `change_request.requested_by_user_id`. They are provisioned
  `CANCELLED` where they are in a pool, and `DecideChangeRequestApproval`
  refuses them with a 403 even if a `REQUESTED` row exists.
* **Only active internal users may decide an internal stage** — not
  provisioned, and refused (403) at decision time even if a stale row exists
  (e.g. a customer who was a member of the team before the pools were
  INTERNAL-only). There is no endpoint in this repo that edits group membership
  (it comes from the ServiceNow sync), so provisioning + decision time are the
  enforcement points.
* **`canDecide`** on each approver in `GET /change-requests/{id}/approvals` is
  true only on the calling user's own `REQUESTED` row when they may actually
  decide it (not creator; an active internal user on an internal stage; and the
  change is in the state the row's stage belongs to -- see "An approval is only
  actionable in its stage's state"). Additive, advisory; the
  decision endpoint re-checks.
* **Rejections** of the internal stages keep the existing behaviour: siblings
  cancelled, no state change in either direction. (A *customer contact's*
  rejection does move the change — see "Customer Group" below.)
* Stage labels (`approval_stage.checkpoint_label`) written now are `Peer Approval`,
  `CAB Approval`, `Review`, plus the customer group's (project contacts') `Customer
  Approval` / `Customer Review`; pre-existing `Assess`/`Authorize`
  labels (and unlabeled positional stages) are still recognised as peer/CAB, and so is
  **`ECAB Approval`**, the label an earlier build wrote on an Emergency change's only stage:
  it is no longer written (`approvalStageLabelHistoricECAB`), only RECOGNISED, as the CAB
  stage (see "Emergency: one CAB stage, no customer step" below).

### Emergency: one CAB stage, no customer step

The previous system has **no Emergency CAB** (and no "ECAB Approval" group). An Emergency change there is
`New → Request Approval → Authorize → Scheduled`, approved by the same **`CAB Approval`** group a
Normal change's second stage is, with no Peer / Assess stage; a change migrated from the previous system has
exactly that one stage (no label, group `CAB Approval`, position 0). An earlier build of this service
invented an "ECAB Approval" stage in a group of its own; that is gone.

* **The flow.** `changeRequestFlowForModel("EMERGENCY")` → Request Approval writes `authorize` and
  provisions **one stage**, `CAB Approval`, on the CAB group (`changeRequestEmergencyCABCheckpoint`:
  the CAB checkpoint at position 0), its approvers the active internal members of that group (the
  creator listed `CANCELLED`). Approving it moves the change to `scheduled`. Nothing else is asked.
  There is no ECAB stage kind, group-name constant or checkpoint any more; `ECABApprovalGroupName`
  and `stageKindECAB` are deleted, migration 0188 is untouched and its `ECAB Approval` group row is
  left where it is (unused; its seed memberships are removed, `seed-entity-service.sql`).
* **An Emergency change is recognised by `change_request.change_model = 'EMERGENCY'`** (the
  `emergency` API type), read as text so it reads the same on every shape of the enum column
  (`isEmergencyModel`, `effectiveChangeModel` -- the type the change will have once a PATCH is written).
  Every place that routes on it: Request Approval's flow, the decision cascade, the customer gates
  (below), `runtimeApprovalStageKind` (an Emergency change in Authorize has no peer stage, so a stage
  on it is the CAB's), the approvals read's display, `provisionCustomerStage`, the GitHub sync's state
  writer and the detail's `legalNextStates`.
* **Historic `ECAB Approval` stages (an in-flight Emergency change from before this change, on a
  development database).** The label is **not written any more but is still recognised**
  (`approvalStageLabelHistoricECAB`, `classifyApprovalStage`): such a stage is **shown under the label it
  was written with**, and it is **decided as the CAB stage** -- the approvers it already asked (its
  `REQUESTED` rows, from the old ECAB group) can approve or reject it while the change is in Authorize;
  approving schedules the change. Nobody who was not asked can decide it (a decision needs the caller's
  own `REQUESTED` row; **no CAB member is added to it**), the creator rule and the internal-only rule hold,
  a resent Request Approval provisions nothing further (the stage count), and once the change has left
  Authorize the stage is stale like any CAB stage (409 on a decision, cancelled by the next state move).
  Tests: `TestChangeRequestEmergencyIntegration_AHistoricECABStageStillDecides`.
* **An Emergency change takes no customer step.** The two creation-form boxes
  (`customerApprovalRequired` / `customerReviewRequired`, our migration-0189 columns) cannot be set on
  one, and the flow ignores whatever the stored boxes say for one:
  * **Refused (400)**, every time with the reason `Emergency changes proceed without customer consent, so
    customer approval and customer review cannot be required`, followed by the field(s): a **create**
    (`ValidateCreateChangeRequestCustomerGates`, applied by the plain create, the create that calls the previous system first
    -- *before* it is called -- and both repository creates); a **PATCH that turns a box on** on a
    stored Emergency change, in every state (`checkEmergencyCustomerConsent`, rule 2c of the creation-phase
    gate, before the lock's own box rules); and a **PATCH that re-types a change INTO Emergency while a box
    stays ticked** (`... : turn off customerApprovalRequired before changing the type to emergency`; the
    boxes may be turned off in the same request; after Request Approval the type is frozen and keeps its own
    message). A write of the value a box already holds is the usual no-op: a legacy ticked box is not rewritten
    and a whole-form resend of it is accepted.
  * **Ignored by the flow** (`effectiveCustomerGates`: both read false for an Emergency change, the stored
    value left alone): CAB approval → `scheduled` (never `customer_approval`), Review → `closed` offered (never
    `customer_review`; `{state: customer_review}` is refused with the Emergency reason), Request Approval needs
    no project for a ticked box, `legalNextStates`, the GitHub sync's `SetState`, the nobody-to-ask checks.
    **Reads are untouched**: `customerApprovalRequired` / `customerReviewRequired` and the sync's
    `isCustomerApproved` / `isCustomerReviewed` show what is stored. This is what keeps a MIGRATED
    Emergency change (whose requirement flags `is_customer_*_required` are the sync's, overwritten on every
    delta and never written by this service) and a row an earlier build created with a box ticked on the
    Emergency flow.
  * **An Emergency change that is ALREADY in a customer state is not stranded.** The rule keeps a change
    from *entering* Customer Approval / Customer Review; it does not look at the type once a change is
    waiting there (a row from before the rule, or a migrated one that the previous system itself sent
    to the customer). `provisionCustomerStage` and `legacyStageWouldBeProvisioned` therefore treat it like
    any other change: `customerCanAnswer` is true for the project's contacts, the customer's first act gives
    a migrated row the stage its answer is recorded on (Customer Approval -> Scheduled, Customer Review ->
    Closed, a rejection -> Canceled / Rollback), a Re-schedule or a counter-proposal to a customer's
    proposed time supersedes the request and **asks the contacts again** (a fresh stage, nothing through
    CAB again), and one nobody can be asked about is refused whole with the customers' request untouched
    (`requireSomebodyToAskForWindow`) -- a customer's request is never cancelled without a replacement.
    `..._RescheduleLegacyEmergencyInCustomerApproval`, `..._LegacyBoxesAreIgnoredByTheGate`,
    `..._MigratedEmergencyInACustomerStateIsAnswerable`.
  * **Clone / duplicate** is the webapp prefilling the create form from a change; there is no clone
    endpoint here. An Emergency clone cannot carry a ticked box because the create refuses one.
* **A migrated Emergency change** (one unlabeled stage in the CAB group at position 0, `raw_status` and approver
  `state` in the sync's UPPER_SNAKE spelling, the sync's `is_customer_*_required` possibly set, our own columns
  false) **decides, schedules and displays as the CAB stage**: `runtimeApprovalStageKind` reads it as CAB by its
  group, `changeRequestApprovalStageLabel` names it `CAB Approval` (not the positional `Assess`),
  CAB approval → `scheduled`, the sync's flags untouched.
  `TestChangeRequestEmergencyIntegration_MigratedEmergencyDisplaysDecidesAndSchedulesAsCAB`,
  `..._AFinishedMigratedEmergencyStillReadsAsCAB`.
* **Empty approver groups -- an operations matter, stated plainly.** A group may have no members: that is
  an operations matter, and the refusal names the group. So in an environment where nobody maintains the
  membership of the `CAB Approval` or `Devops Approval` group **a new Emergency change (and a
  Normal change's CAB step) is refused at Request Approval** with `the "CAB Approval" group has no members to
  provision as CAB Approval approvers: the sync from the previous system does not mirror the membership of the "CAB Approval"
  group: it is maintained in the portal database (one team_member row per approver, with group_id set to that
  group)`; the peer pool's refusal says the same of `Devops Approval` when that fallback is empty. There is no
  admin screen and no schema for it (decided: a data / operations matter for now): somebody adds the approvers'
  `team_member` rows (`group_id` = the group's id; the local compose seed does it for its three personas).
  `TestChangeRequestFlowIntegration_NormalRequiresEligibleCABApprovers`.
* **Tests** (real Postgres, as the superuser, as `csm_app` and on a copy whose approval tables have the
  sync's enum columns): `change_request_emergency_integration_test.go` (create / PATCH / re-type refusals,
  legacy boxes ignored, migrated shape, finished migrated shape, historic ECAB), the rewritten
  `EmergencyLifecycle`, `EmergencyNeverReachesACustomerState`, `RescheduleLegacyEmergencyInCustomerApproval`,
  `CustomerGroupEmergencyNeverAsksTheCustomer`; pure: `change_request_emergency_test.go` (`legalNextStates` per
  state for an Emergency change, the gate helpers, the display, both rules' tables),
  `TestRuntimeApprovalStageKind`, `TestClassifyApprovalStage`, `TestChangeRequestFlowForModel`.
