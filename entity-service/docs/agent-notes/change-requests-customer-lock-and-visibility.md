# Change requests: customer requirements lock and customer visibility

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Change requests: lock and visibility (parent section starts in [change-requests-overview.md](change-requests-overview.md))

### Customer requirements lock (what can still be edited once approval is requested)

Decision (the product owner's, 2026-10-06): *who the customer is* (the Customer
Project, from which the read-only Customer Group is derived) and *whether the
customer is asked* (the two creation-form boxes `customer_approval_required` /
`customer_review_required`, the **requirements** -- not the `is_customer_*_required`
outcome stamps) are fixed when the change is created; Request Approval freezes the
project and makes the boxes add-only. Code: `change_request_customer_lock.go` (the
rules, pure functions), the creation-phase gate in `patchChangeRequestTx`,
`validateCustomerGateEdits`, `lockChangeRequestForPatch`, `planChangeRequestLinks`,
`checkSingularDeploymentFields`. **No column, no table, no enum, no migration, no
"reached" marker, no backfill.**

*Creation phase = the stored state is `NEW` (or NULL, a pre-lifecycle row, which counts
as New).* A change can never return to New, so "it is in New" already says "approval has
not been requested". The rule is a pure function of (stored state, stored value,
requested value, whether the change has a Customer Project).

| State | Project change | Project resend | Box off -> on (project stored) | Box off -> on (no project) | Box on -> off | `{state: "new"}` |
|---|---|---|---|---|---|---|
| New / NULL | ok | ok | ok | ok | ok | ok (no-op) |
| Assess, Authorize | **400 frozen** | ok | ok | **400 needs a project** | **400 cannot turn off** | **400** |
| Customer Approval, Scheduled, Implement, Review | **400 frozen** | ok | approval box **400 gate passed**; review box ok | approval **400 gate passed**; review **400 needs a project** | **400** | **400** |
| Customer Review, Rollback, Closed, Canceled | **400 frozen** | ok | **400 gate passed** | **400 gate passed** | **400** | **400** (Rollback, Closed, Canceled: "... cannot be moved") |

(`approvalRequirementEditable` = New / Assess / Authorize, `reviewRequirementEditable` =
everything up to and including Review: the cut-offs are the ones that existed before
the lock. "Project stored" is the **stored** project: none can be set after New. An "ok" in
the box off -> on column of a state after New is "ok **if somebody can be asked on that
project**": otherwise **400 nobody to ask**, rule 4b below, which needs the database and so
is not a column of the pure truth table.)
The same table is `TestCustomerRequirementsLock_TruthTable` (Go, unit, row ids
`<STATE>/<column>`, outcome codes `ok / frozen / cannot-turn-off / gate-passed /
needs-project / return-to-new / final`); the CSM Edit dialog computes the same
rule client-side from the stored (state, flag, hasProject) and keeps a Vitest table with
**the same row ids and outcome codes** (no file is shared between the modules). The server
stays the authority and answers 400.

The rules, in the order they are applied (**the first failing one wins, every refusal is a
400, a refused PATCH writes nothing -- not even the rest of the same request**):

1. `{state: "new"}` on a change that has left New -> `state "new" cannot be set: a change
   request that has left New cannot return to it. Cancel it and clone it instead.` (On a
   closed, canceled or rolled-back change the refusal is the final-state one, `state "new" cannot
   be set manually from closed: a change request that is closed cannot be moved`.)
2. `projectId` that differs from the stored one (NULL -> X included) after New ->
   `projectId can no longer be changed: the Customer Project is fixed once approval has
   been requested (current state: X). Cancel this change request and clone it to use
   another project.` The stored value resent is an accepted no-op (a client that sends the
   whole form back is not punished).
3. A box ticked -> unticked after New -> `customerApprovalRequired can no longer be turned
   off: once approval has been requested a customer requirement can be added but never
   removed (current state: X). Cancel and clone to correct it.` (`customerReviewRequired`
   likewise.)
4. A box unticked -> ticked after New: the gate's own cut-off first (`customerApprovalRequired
   can no longer be changed: the change request has already passed the approval stage ...`
   / `customerReviewRequired can no longer be changed: ... already left the review stage
   ...`), then, when the change has no Customer Project, `customerApprovalRequired cannot be
   turned on: this change request has no Customer Project, and one can no longer be set
   after approval was requested. Cancel and clone it with a project.`
4b. A box turned ON after New (rule 4 let it through: its gate is ahead and the change has a
   project) when the project has **nobody who can be asked** -> `customer approval is required
   but nobody on this project can be asked (no registered contact other than the requester):
   register a contact for the project first` (`customer review is ...` for the review box,
   `customer approval and customer review are ...` when both are turned on in the one PATCH --
   only the boxes being turned on are named). The change would otherwise reach a gate nobody can
   answer. Only the turning-on is judged (`checkTickedBoxCanBeAsked`): a box already ticked, a
   resend, an unticked box, and every other edit are never re-judged, whatever the project's
   contacts have become since.
5. Deployments / deployment products keep the until-implement window and must belong to
   the (frozen) project -- also `deploymentId` / `deployedProductId`, which used to skip
   the list rules: another project's -> 400 `deploymentId does not belong to the change
   request's project: <id>`; a change with no project takes none (`deploymentId requires a
   Customer Project`); a changed value past `implement` -> `deploymentId can no longer be
   changed ...`; the stored value resent is accepted in every state.
6. **Request Approval guard.** `{state: "assess"}` (the Request Approval action) on a change
   still in New is refused when the effective approval box or review box (the request's
   value, else the stored one) is set and the effective project (the request's `projectId`,
   else the stored one) is empty -> `approval cannot be requested: the customer's approval
   and/or review is required but no Customer Project is set, so there is nobody to ask.
   Select a Customer Project first (or clear the requirement).` For every type that can carry a
   box (a Standard change would otherwise land in Customer Approval with nobody to ask; an Emergency
   change's boxes are ignored, so it is never refused for one -- see "Emergency: one CAB stage, no
   customer step"), in the same PATCH
   that clears the box or chooses the project it is accepted, and a RESEND of
   `{state: "assess"}` on a change that already left New is the idempotent no-op it always
   was, even for a legacy change that ticked a box with no project. (The CSM webapp mirrors
   the guard by disabling Request Approval with the reason "Select a Customer Project before
   requesting approval" through `TARGET_BLOCKED_REASON`; that is the CSM webapp's change, the
   server above is the authority.)
7. **Request Approval needs somebody to ask** (the product owner's decision, "Refuse Request
   Approval"). `{state: "assess"}` on a change still in New is refused when the effective approval
   box or review box (the request's value, else the stored one) is set, the effective project is
   set, and that project has **nobody who can be asked** -> `customer approval is required but
   nobody on this project can be asked (no registered contact other than the requester): register a
   contact for the project first` (`customer review is required but ...` for the review box,
   `customer approval and customer review are required but ...` when both are set). It runs AFTER
   rule 6, which keeps its own message and precedence for a change with no project. For every type
   that goes through Request Approval and can ask the customer (Normal waits in Assess, Standard lands
   in Customer Approval or Scheduled; an Emergency change never asks the customer, so it is not refused
   here whatever its stored boxes say); a refused request writes nothing, not even the rest of its fields. **Why:** with no
   staff action that answers for the customer (the Bypass is gone), a change that reaches Customer
   Approval / Customer Review with nobody to answer can only be cancelled (or rolled back from
   Review), an invitation to cancel and clone just to get past a gate.
   - **"Somebody who can be asked" is not a second definition: it is the one the stage
     provisioning uses.** `customerGroupCanBeAsked` = `customerContactUserIDs(project)` -- the
     project's `REGISTERED` portal-user contacts (`PORTAL_USER` project role) whose `"user"` row
     exists and is active (never an `INVITED` / `RE-INVITED` / `DEACTIVATED` contact, never one
     with only the `SECURITY_CONTACT` role, never one whose user is deactivated or missing) --
     and `changeRequestCreatorUserIDs` (the requester never approves their own change), judged by
     `anyContactToAsk`, which `provisionCustomerStage` and the read-only
     `legacyStageWouldBeProvisioned` call too. The refusal therefore predicts exactly the
     "nobody asked" outcome (`..._TheRefusalPredictsTheProvisioningOutcome` proves it, per
     situation, against the provisioning). The stored legacy `customer_group_id` is ignored, as it
     is by the provisioning.
   - **Reads our boxes only.** The requirement is `customer_approval_required` /
     `customer_review_required` (migration 0189), the very read rule 6 uses; the sync-owned
     `is_customer_*_required` and `customer_group_id` are neither read nor written (a migrated
     change in New -- `CHG` number, ServiceNow flags set, our columns false, an unlabeled synced stage --
     is unaffected: `..._AMigratedShapedChangeInNewIsUnaffected`). No new column, table or
     migration.
   - **What is NOT judged.** Only Request Approval (New -> Assess) and the turning-on of a box
     (rule 4b). A change already beyond New is never re-judged: a legacy row seeded in a customer
     state keeps Cancel / Roll back exactly as before and every edit that turns no
     box on goes through; **Re-schedule is the one exception: it asks the customers again, so
     with nobody to ask it is refused** (`..._ALegacyDeadEndRowIsNotRejudged`). **Residual edge, documented and not built for:** every
     registered contact deactivated AFTER Request Approval. The change then reaches the gate with
     nobody asked, which is the dead end it always was (Cancel; Roll back from Customer
     Review; a Re-schedule is refused with nobody to ask; a contact who registers is asked when the stored `projectId` is
     restated) -- `..._ResidualEdgeContactsLeaveAfterRequestApproval`. Emergency changes are out of
     scope here (their boxes are forced off by their own rule); the refusal is type-blind and simply
     never has a box to judge on one.
   - Tests: `change_request_nobody_to_ask_integration_test.go` (the matrix box x situation x action,
     as the superuser, as `csm_app` and on a copy whose approval tables have the sync's enum
     columns), `TestNobodyToAskMsg` / `TestAnyContactToAsk` / `TestBoxesTurnedOnAfterNew` (pure),
     the service row in `change_request_service_lock_test.go`.
8. **Request Approval needs the deviation folded into the plan**. `{state: "assess"}` on a
   change still in New (a NULL state counts) is refused while the deviation from the implementation plan in effect -- the
   request's own `implementationDeviation` when it carries the field, else the stored one, both by `IsBlankRichText` (markup
   with no text is none) -- is not blank ->
   `approval cannot be requested until the deviation from the implementation plan carried over from the cloned change request
   has been folded into the implementation plan and cleared`, errorCode `change_request_deviation_not_incorporated`. A
   deviation in New can only have come from a create (the CSM webapp sends one only for a clone; a PATCH in New can only clear
   it), and the change has to go for approval (Assess, then CAB, for a Normal change; CAB for an Emergency change; Scheduled
   or Customer Approval for a Standard change) with it folded into its plan. Clearing it in the same PATCH as
   Request Approval (with the plan edited, or not) is accepted; a resend of `{state: "assess"}` on a change that already left
   New is not judged, as for rules 6 and 7. Every type. It runs AFTER rules 6 and 7, which keep their words and precedence,
   and after the deviation's own edit rule (`checkDeviationEditable`, under the gate), which refuses a request that sets or
   changes one in New with its own words, ahead of rules 6 and 7 too. Code: `checkRequestApprovalDeviationCleared`
   (`change_request_deviation.go`); tests: `TestChangeRequestDeviationIntegration_RequestApprovalNeedsItFoldedIn` (every
   type, NULL state, cleared in the same PATCH and before, the resend, after the project rule, a deviation set or changed
   with it refused by the edit rule first), `TestCheckRequestApprovalDeviationCleared_RequestValue`.

**The Re-schedule hole, closed (and the loop no longer reaches it).** A change that reached
Customer Approval necessarily has `customer_approval_required = true`. Re-schedule used to
send a Normal / Emergency change back to Authorize, and before the lock the box could be
unticked there (it was editable until the gate), so the CAB approval that followed
went straight to Scheduled and the customer was never asked about the new plan. The box
cannot be unticked in any state after New, the project cannot be swapped and the change
cannot be sent back to New, and Re-schedule no longer goes back through CAB at all (it keeps
the change in Customer Approval and asks the same contacts again in a fresh stage, the old
one kept as a record, writing no flag).
`TestChangeRequestLockIntegration_RescheduleCannotReopenTheCustomersApproval` proves it for
Normal and Standard (an Emergency change never reaches Customer Approval); `..._CustomerProposalCannotReopenTheApproval` for the
customer's own proposal and WSO2's Accept; `..._CustomerReviewCannotBeReopened` for the review
(a required review cannot be skipped by unticking it to close from Review). Corrections after
New are a **cancel and a clone** (Clone is a create); there is no administrator override.

**Concurrency.** Request Approval and a project edit must not both read "New". The PATCH
that carries a state, a project, a box or a deployment field first locks the `work_item`
row (`SELECT ... FOR NO KEY UPDATE`) and **only then** reads the `change_request` side (state,
model, both boxes, project) in a statement of its own, then locks the `change_request` row:
the order (work_item, then change_request) every other PATCH takes. The strength matters:
a decision locks `change_request` first and then INSERTs `approval_stage` /
`approval_stage_approver` rows whose foreign keys take `FOR KEY SHARE` on the same
`work_item` row, which `FOR UPDATE` refuses -- the PATCH would wait for the decision and the
decision for the PATCH (`deadlock detected`, SQLSTATE 40P01; the lock the old
`planChangeRequestLinks` took, `FOR UPDATE OF wi`, had that hazard for the PATCHes that
carried a project or deployments). `FOR NO KEY UPDATE` is what the PATCH's own UPDATE of
`work_item` takes, excludes another PATCH and lets the decision's INSERT through
(`TestChangeRequestLockIntegration_APatchAndADecisionDoNotDeadlock`, which fails with 40P01
against `FOR UPDATE`). Reading the state in
the same statement as the lock does not work: under READ COMMITTED a join read is answered
from the statement's own snapshot, which is older than the lock's grant (the old
`planChangeRequestLinks` did exactly that). `TestChangeRequestLockIntegration_RequestApprovalRacingAProjectEdit`
stands a transaction in for the Request Approval in progress (it holds the lock and has
moved the state to Assess, uncommitted), starts the project edit, waits until it is blocked
on the lock and only then commits the first one: the edit must be refused, and the test
**fails against the one-statement lock-and-read** (verified by mutation).

**Every write path of these fields** (re-grepped for `UPDATE work_item ... project_id`,
`customer_approval_required =`, `customer_review_required =` and the state writers):

| Writer | What the lock does |
|---|---|
| `PATCH /change-requests/{id}` (`patchChangeRequestTx`) | the only code that updates `work_item.project_id` / the two requirement columns of an existing change: all the rules above (1-7, including 4b) |
| `POST /change-requests` | create in New: free (a ticked box with no project, or on a project nobody can be asked on, is accepted; Request Approval is what refuses it). **Clone** is a create. |
| GitHub `CreateFromIssue` | creates in New with the project the issue maps to |
| GitHub `SetState` (`github_mutation_repo.go`) | writes `state` by SQL (it could write NEW); **no caller exists** in the repository; it refuses to move a change out of Customer Approval / Customer Review (a label or an issue event must not answer for the customer), and is otherwise not guarded and not a lock concern until a caller exists |
| `DecideChangeRequestApproval` / `applyCustomerStageOutcome` | write the `is_customer_*_required` **outcome stamps** (true only) and the state moves; never the requirement columns or the project |
| `scripts/csm-compose/seed-entity-service.sql` | the dev fixtures CHG-FIXED-005..008 are upserted (`ON CONFLICT DO UPDATE`) as a reset; every ticked fixture past New has a project (`..._CreatesAreFreeInNew` asserts it) |
| `seed-generator/generate_workitems.go` | random rows: writes only the outcome stamps |
| csm-sync-service (the ServiceNow sync) | see below: not an API caller |

**The outcome flags are the customer's alone, and stay one-way** (verified, no hole):
no staff request can write them any more (`refuseStaffCustomerOutcomeFlags` refuses
`isCustomerApproved` / `isCustomerReviewed` from anyone but the customer, true or
false), the customer's own answer refuses a rejection of a flag already true, and
`applyCustomerStageOutcome` only ever sets true. No create path writes them; the only
writers of `is_customer_(approval|review)_required` are `applyCustomerStageOutcome` (the
customer's answer) and the two dev seed scripts (fixtures and random rows, not a runtime
path).
`TestChangeRequestLockIntegration_OutcomeFlagsStayOneWay`,
`TestChangeRequestNoBypassIntegration_*`.

**The sync, and the decision.**

* *The read prints the fraction the write kept.* The planned window, `customerUpdatedOn` and the work window of the detail
  and the list are printed as RFC 3339 in UTC **with the fractional seconds the stored value has** (`fmtInstantPtr`, RFC 3339 with
  nanosecond digits trimmed: `2030-03-01T09:00:00.123456Z`; a whole second prints as always, so every value the previous
  system wrote and every migrated row reads as before). The write path keeps microseconds (a browser that computes "now plus an
  hour" sends milliseconds), and every answer that names the window it was shown (a customer's approval, Accept, a different
  time, a decline, a Re-schedule: `expectedScheduleConflict`) compares at that precision. Printing whole seconds only would make
  such a window unanswerable for ever: the client echoes `...:00Z`, the stored value is `...:00.123456Z`, and every attempt is
  a 409 `change_request_schedule_changed`, however often the page is read again. Truncating on write was not chosen: it would
  silently change what a client wrote, and the proposal read model (`customerProposal.startOn`) already printed the fraction.
  `TestChangeRequestTimestampEchoIntegration_*` echoes a microsecond window through every one of those answers, on a native and
  a migrated-shaped row.
* *csm-sync-service is a separate service* (its repository is not in this checkout; what is known
  is from the 0190 / 0205 migration headers and entity-service's own notes): it writes its tables
  with plain SQL as an internal caller (`app.is_internal = true`) and **never goes through
  `PatchChangeRequest`, `validateCustomerGateEdits` or any validator here**, so none of the
  refusals can break it. It can move `project_id` or `state` of a change after New (an edit made
  in ServiceNow); the lock does not and cannot stop that, and everything here that depends on the
  project reads the change's *current* one (the Customer Group is derived live; a stale
  designation fails closed). **Decision: the refusals bind API callers only, and no database
  trigger is added** (it would also fire for the sync, whose writes are the source of truth for
  migrated rows, and the user ruled out schema changes). Not verified here (the sync's source is
  not in the checkout): whether it overwrites `customer_approval_required` /
  `customer_review_required` (our 0189 columns, which it has no reason to know) and whether its
  `delete_sync` covers `approval_stage_approver`.
* *Existing rows* are not migrated: a change that is already past New keeps whatever its boxes and
  project are; the rule applies to the edits made from now on, by state. A legacy change that ticked
  a box with no project cannot be given one any more -- cancel and clone.

Tests: `change_request_customer_lock_test.go` (the truth table, rule order, case-insensitive
project resend, the Request Approval guard), `change_request_customer_lock_integration_test.go`
(everything above against Postgres, as the superuser and as `csm_app`),
`change_request_service_lock_test.go`. Old tests that encoded the
earlier rule were changed, not deleted: the two "editable until the gate" tests (an untick after New
is now a 400), `CloseFromReviewHonoursTheFlagInTheSamePatch` (unticking in the closing PATCH is
refused; the way on is Customer Review), `PatchEditWindow` (the project moves in New only),
`CustomerGroupFollowsTheProject` (rewritten: the stage follows the contacts of the frozen
project), and every test that ticked a box on a change with no project (`createGated` puts it on a
project with no registered contacts: nobody to ask, and nobody who may answer for the customer --
and Request Approval now refuses that, so a test that needs the dead end uses
`requestApprovalThenContactsLeave` (a stand-in contact that leaves right after Request Approval:
the residual edge) or `legacyInCustomerState` (a row written with SQL, as an older build left it);
the rest moved to a project with contacts, `createAnswerable`).

### An approved change request is read-only (only work notes and the deviation are added)

Once the change request has been approved (CAB approval, or Request Approval for a Standard change), every
field of the change request is read-only, the implementation plan included; only work notes can still be added,
and the deviation from the implementation plan, from Implement until the change is closed, canceled or rolled back
(see the next section). Code:
`change_request_approved_lock.go` (`checkApprovedContentLock`, called in `patchChangeRequestTx` right
after `validateCreationPhaseEdits`), `CodeChangeRequestApprovedReadOnly` (`change_request_approved_read_only`).

- **When:** the stored state is one of `customer_approval`, `scheduled`, `implement`, `review`,
  `customer_review`, `closed`, `rollback` (`changeRequestApprovedStates`). Those are reached only through
  an approval: the CAB approval for Normal and Emergency changes, and Request Approval for a Standard
  change, which is pre-approved and has no CAB stage (so for a Standard change the lock starts at
  Scheduled / Customer Approval). `canceled` is NOT in the set: a change can be cancelled before anybody
  approved it. A pure function of the state, like the customer requirements lock: no column, no marker.
- **What:** a PATCH that CHANGES any field -- title, description, justification, impactDescription
  (compared through `COALESCE(impact_description, risk_impact_analysis)`), implementationPlan,
  rollbackPlan (through `COALESCE(rollback_process, backout_plan)`), testPlan, serviceOutage,
  communicationPlan, affected services / components, rollback duration, impact, priority, category,
  the planned window, assignedTeamId, assignedEngineerId, requestedById, caseId, serviceId,
  serviceOfferingId, isPlanningVisibleToCustomers and the two customer boxes -- is a 400 naming every
  changed field ("description, implementationPlan can no longer be changed: the change request has been
  approved (current state: implement), so its fields are read-only; only work notes and the deviation from
  the implementation plan can be added"; that tail is said only where the deviation can be recorded, in implement, review
  and customer_review -- in customer_approval, scheduled, closed and rollback it is "only work notes can be added"),
  and nothing is written, not even the rest of the request. The comparison is one SQL statement
  (`approvedContentQuery`, `IS DISTINCT FROM` per field, ids and enum labels compared as text), so a
  field resent with its stored value is the accepted no-op it is everywhere in this PATCH. The project
  and the type keep their own (earlier, stricter) freezes; the deployments and deployment products are
  held by `changeRequestLinksLockedStates`, whose window now closes at the same point.
- **Still accepted:** `workNote` and `comment`, `implementationDeviation` (not one of `approvedLockFields`;
  recorded in implement / review / customer_review, final in closed / canceled / rollback: next section), `state` (the lifecycle), `onHold` / `onHoldReason`,
  `requestApproval`, a Re-schedule out of Customer Approval (`{state: "authorize"}` with a new window:
  the window is exempt for a staff time response, anything else it carries is judged), WSO2's answer to
  a time the customer proposed, and the customer's own answer / proposal (external callers return before
  this). Tags and attachments are other endpoints and are not touched.
- **Order:** after the pure customer-lock rules (a type that is frozen, a box that can never be unticked,
  the Emergency consent rule keep their own words) and before the rules that ask who could be asked
  (`checkTickedBoxCanBeAsked`, `checkRequestedByLeavesSomebodyToAsk`): past the approval no contact would
  make an edit possible, so their words would mislead. **This supersedes the earlier "a customer box is
  add-only until the gate it controls"** after the approval: the review box can no longer be ticked in
  Scheduled / Implement / Review.
- **Not enforced:** csm-sync-service's own SQL writes. The CSM webapp and microapp disable their
  Edit forms for these states (the webapp keeps a work-note field, and the deviation from Implement on); the backend is the
  authority.
- Tests: `change_request_approved_lock_test.go` (states, fields, query, message and its tail per state),
  `change_request_approved_lock_integration_test.go` (every approved state read-only with the tail of its state, resend accepted,
  work notes and on hold accepted, refused PATCH writes nothing; editable before approval, NULL and
  canceled), run as a superuser and as `csm_app`. Existing tests that edited an approved change now
  carry `onHoldReason` / a work note as "the rest of the request" (`holdReasonOf`).

### The deviation from the implementation plan (recorded from Implement on, final once closed)

What the implementation or the review actually did differently from the approved implementation plan is recorded
in a field of its own, "Deviation from the implementation plan", that is not under the approved-content lock, is
final once the change request reaches a final state (closed, canceled or rolled back), and is copied by a clone. The
deviation is only relevant during implementation, so it is recorded from Implement on, and a clone's carried-over
one has to be folded into the new change's plan and cleared before its Request Approval. Code:
`change_request_deviation.go`; migration `0352_change_request_implementation_deviation.sql`
(`change_request.implementation_deviation TEXT`, `ADD COLUMN IF NOT EXISTS`, safe to re-run). Apply it before deploying
the build, as usual: the detail read and both create inserts name the column, so the build fails every change request
read and create on a database without it (the older build never names it, so the migration first is safe).

- **The previous system has no such field.** So it is PostgreSQL-only: the dual-write PATCH mirror and the create
  that calls the previous system first strip it (a deviation-only PATCH mirrors nothing, so no write-back failure is
  recorded), and the data source that talks to the previous system directly refuses it with a 400 that names the
  field (on create only a non-blank one).
- **API.** `implementationDeviation` on the detail (and the PATCH receipt, the same read), on create, and on
  PATCH as a plain `*string`: nil leaves it, a blank value clears it to NULL, and an explicit `null` is read as
  omitted (it is not one of the pointer-to-pointer fields whose null clears, see "PATCH: what a null does"). Not
  on search rows. Create accepts it on every create path, in every case (a clone carries it),
  from staff (below).
- **Blank** is `IsBlankRichText` (`rich_text_blank.go`), which mirrors the CSM webapp's `isBlankHtml`: no text once the
  markup is removed (every tag stripped, the content DOMPurify drops with its element -- script, style, svg, ... --
  dropped, character references decoded, then JavaScript's trim, U+00A0 included). So `<p><br></p>` (an emptied editor),
  `<p>&nbsp;</p>` and markup that is only images (isBlankHtml strips img tags too) are blank. It is applied everywhere
  "is there a deviation" is decided -- what a create or a PATCH stores (NULL), whether a PATCH changes the stored value,
  whether one is stored, Request Approval, and the create refusal of the data source that talks to the previous system
  directly -- and to the stored value as well as the request's, so a blank one an earlier build stored as text counts
  as none. The webapp's `hasImplementationDeviation` is `isBlankHtml`, so the two sides agree. The value is parsed with
  the HTML5 parser (`golang.org/x/net/html`, scripting off as DOMParser has it) and only the body is read, so the
  browser's own rules decide where text lands (a title or noscript before any body content goes to the head and is not
  text, a table header's text, foreign content). On that tree it applies DOMPurify's default FORBID_CONTENTS (the
  elements dropped with their content) and its guard against markup smuggled through a comment: an element whose
  children are only text and comments, a comment among them, is dropped with its content when that text has a "<"
  followed by a letter, a digit, "_", "/" or "!" (`<p><!-- c -->&lt;b&gt;</p>` is blank). `TestIsBlankRichText`'s 185
  cases are isBlankHtml's own answers (run in jsdom with the DOMPurify the webapp pins); check a new case against
  isBlankHtml the same way. Checked against about 107,000 more (editor-like, tag soup and sanitised), it disagrees with
  isBlankHtml on 95, all tag soup and nearly all inside a `<select>` (where jsdom's parser and Go's follow different
  versions of the specification), and on none that is editor-like or that DOMPurify has sanitised. A value the parser
  refuses (elements nested more than 512 deep) is not blank: kept as written. It takes time linear in its input (it runs
  under the change request's row locks, on up to the 1 MiB body cap): `TestIsBlankRichText_LinearTime` parses 1 MiB of
  each of 17 adversarial shapes and fails any that takes over 2 s.
- **When it can change** (`checkDeviationEditable`, judged on the STORED state, before the PATCH is applied). It is
  deliberately **not** one of `approvedLockFields`, so the approved-content lock never judges it. Resending the stored
  value is the accepted no-op in every state, and a blank value is a change only when one (not blank) is stored. A change is:
  | Stored state | Set (none stored) | Change (one stored) | Clear (one stored) |
  |---|---|---|---|
  | New, NULL | 400 not yet | 400 carried over | ok |
  | Assess, Authorize, Customer Approval, Scheduled | 400 not yet | 400 not yet | 400 not yet |
  | Implement, Review, Customer Review | ok | ok | ok |
  | Closed, Canceled, Rollback | 400 final | 400 final | 400 final |

  "not yet" is `implementationDeviation cannot be changed yet: the deviation from the implementation plan can be recorded
  once implementation has started (current state: <state>)`, "carried over" is `implementationDeviation can only be cleared
  before implementation: fold the deviation from the implementation plan carried over from the cloned change request into
  the implementation plan, then clear it`, both errorCode `change_request_deviation_not_yet`; "final" is `implementationDeviation
  can no longer be changed: the change request is <closed | canceled | rolled back>, so its record is final`, errorCode
  `change_request_deviation_final`. A refused PATCH writes nothing (not even the rest of the request). The same table is
  `TestDeviationEditRefusal_PerState` (unit, row ids `<STATE>/<situation>`) and `TestChangeRequestDeviationIntegration_PerState`
  (one subtest per state); the CSM webapp keeps a Vitest table with one row per state, named by the same state ids
  (`changeRequests.test.ts`). `changeRequestPatchNeedsGate` includes
  the field, so a deviation-only PATCH takes the row locks and reads the stored state; `checkDeviationEditable` runs right
  after `checkApprovedContentLock` (a PATCH that also changes an approved field gets that lock's refusal first) and queries
  nothing in Implement, Review and Customer Review. Because the stored state is judged, the PATCH that closes the change
  (from Review) may record the deviation with it, and the one that moves it from Scheduled to Implement may not (record it
  once the change is in Implement).
- **Clone and Request Approval.** A clone is a create carrying the source's deviation, so a change in New can hold one.
  Request Approval is refused while it does (Customer requirements lock, rule 8: 400
  `change_request_deviation_not_incorporated`), unless the same PATCH clears it, so the change goes for approval with it
  folded into its implementation plan. The CSM webapp shows a carried-over one read-only with "Clear deviation", on the create form
  and in the Edit form in New.
- **Internal.** A restricted caller (a customer, or staff who also hold a customer record) reads it as null,
  on the same line as `Tags` (`crViewer`); a customer's PATCH carrying it is refused by `classifyExternalPatch`
  (403). `POST /change-requests` is internal-only at the route (`TestChangeRequestCreateIsInternalOnly`), and behind
  it a non-blank one from an external caller (`IsExternalCaller`) is refused with a 403 `change_request_forbidden`
  (`RefuseExternalCreateDeviation`): by the service's create that calls the previous system first, before that system is
  called (a refusal after it would leave a record there with no PostgreSQL row), and again by both repository create
  paths before anything is written to PostgreSQL (the one after the previous system judges the caller's own identity,
  before it takes the system one). The customer portal's backend-v2 drops it anyway (its typed detail has no field for it).
- **No side effect on a customer's proposed time.** A proposal only waits in Customer Approval (see "A customer's proposed
  time"), where the deviation cannot be recorded, and its proposer is recorded in columns of its own (migration 0249, "Who
  proposed it") that no ordinary staff edit writes: the only staff PATCH that writes them is a plain Re-schedule, which
  voids them, and only when no proposal waits (the 0249 trigger voids them too, on entering Customer Approval). So neither
  recording the deviation nor any other staff save can make a recorded proposal read "nobody is recorded". A legacy one
  (stored with no record, see "Legacy" there) is read by its last writer, and since migration 0250 a staff save records that
  writer as its proposer first (when they have a `"user"` row) instead of un-recording it.
- **Not built:** no activity entry (change requests have no activity feed; the outbox trigger records the
  column change like any other), no bulk edit.
- Tests: `rich_text_blank_test.go` (the blank rule against isBlankHtml's answers, and its linear time), `change_request_deviation_test.go`
  (normalisation, the stored-value comparison, the messages, the rule per state, only the states in which it cannot be
  recorded are judged, Request Approval on the request's own value, a customer's create refused before any database
  access), `change_request_deviation_integration_test.go` (per state: set, change, clear, resend and a blank one with none
  stored, a refused PATCH writes nothing, and in an approved state the plan stays locked with the lock's tail of that state;
  refused in closed / canceled / rollback with the code; the closing PATCH may record it and the move to Implement may not;
  Request Approval refused for every type while one is stored and accepted when the same PATCH clears it; both creates
  carry it; blank markup is none on create, on PATCH, stored, and for Request Approval; a customer's create carrying one is
  refused on both paths and writes nothing; a customer neither reads nor writes it), run as a superuser and as `csm_app`;
  `change_request_service_deviation_test.go` (alone is a patch, never mirrored, the create that calls the previous system
  first keeps it for PostgreSQL and refuses a customer's before that system is called); `sn_change_request_service_test.go`
  (the data source that talks to the previous system directly refuses it);
  `TestChangeRequestCreateIsInternalOnly` (server: the route is wrapped in `internalOnly`).

### Customer visibility and the cutover

**A customer sees a change request only when it was designated to them.** The rule
(`change_request_visibility.go`, the one place it is spelled) for every caller that is
not `Unrestricted` -- customers, and staff who also hold a customer record
(`HasInternalAccess` without `Unrestricted`) -- is: they are a **registered contact of
the change request's CURRENT project** AND either

1. **it was designated to them**: they hold, or ever held, an `approval_stage_approver`
   row (`REQUESTED`, `APPROVED`, `REJECTED` or `CANCELLED`; the sync's `NOT_REQUESTED` /
   `NOT_REQUIRED` / `NOT_ENTITLED` mean "not asked") on a **"Customer Approval" /
   "Customer Review"** stage of it. Designation is per person and permanent: it is made
   when the stage is provisioned (`provisionCustomerStage`), nothing in this codebase
   deletes an approver row (`reconcileStaleApprovers`, `cancelLiveCustomerStages`,
   migration 0193 only move `REQUESTED` to `CANCELLED`), so the change request stays
   visible in **every** later state -- Scheduled,
   Implement, Review, Customer Review, Closed, Rollback, Canceled (and Authorize, for an old-flow
   proposal still in flight) -- to the contact who
   answered *and* to the siblings whose row the answer Cancelled; a contact who
   registers **after** the stage was provisioned was never asked and does not see it;
   moving the change request to another project takes it from the old project's
   contacts (and gives it to nobody in the new one: nobody there was asked), moving it
   back gives it back; or
2. **it is legacy** (below): visible to the project's registered contacts in the states
   customers have always seen -- everything past Authorize (Scheduled, Customer
   Approval, Implement, Review, Customer Review, Rollback, Closed, Canceled), **never**
   New / Assess / Authorize or a NULL state.

Not visible means *absent* -- from the list, its total, the aggregate, the stat cards,
the calendar, the exports -- and **404 `change request not found`** on every by-id
read and write (detail, approvals, decision, PATCH of any field, comments, attachments),
the same answer for a change request that does not exist, so an id cannot be probed.
This supersedes the earlier interim state narrowing (backend-v2's
`restrictToCustomerVisibleStates`, the webapp's `EXCLUDED_ALLOWED`), where it must be removed with it -- left in, it would keep hiding a
designated change request in Authorize: with this rule a designated change request in
Authorize is shown and a non-designated one in Customer Approval is not.

**Where it is enforced: Go SQL, not a row-level-security policy.** The legacy test needs
the state, the creation time and a configured instant; a policy would need a new session
setting on every statement (`queueIdentity`, `setCallerIdentity`) and `CREATE POLICY`
takes `ACCESS EXCLUSIVE` on `work_item` (migration 0190's header records 0147 deadlocking
the running sync); and the integration suite connects as a superuser, so an RLS-only
guarantee could not be proven in the normal run. The fragment is **self-contained**: it
binds the viewer's email from the Go context identity (never the `app.viewer_email`
setting, which six mid-transaction `setCallerIdentity(Unrestricted)` calls blank) and
checks project membership itself, so it holds for a superuser connection and a restricted
role alike; RLS stays what it was, a second coarser line underneath. A restricted caller
with no email matches nothing (`FALSE`). `a, b` below are the `work_item` / `change_request`
aliases, `$e` the lower-cased email, `$c` the cutover instant (NULL when unset):

```sql
a.project_id IN (SELECT pc.project_id FROM project_contact pc
                  WHERE LOWER(pc.email) = LOWER($e) AND pc.state = 'REGISTERED')
AND (
  a.id IN (SELECT ast.work_item_id
             FROM approval_stage_approver asa JOIN approval_stage ast ON ast.id = asa.stage_id
            WHERE ast.checkpoint_label IN ('Customer Approval', 'Customer Review')
              AND asa.state IN ('REQUESTED', 'APPROVED', 'REJECTED', 'CANCELLED')
              AND asa.approver_user_id IN (SELECT u.id FROM "user" u WHERE LOWER(u.email) = LOWER($e)))
  OR (b.state::text IN ('SCHEDULED','CUSTOMER_APPROVAL','IMPLEMENT','REVIEW','CUSTOMER_REVIEW',
                        'ROLLBACK','CLOSED','CANCELED')
      AND ($c IS NULL OR a.created_on < $c))
)
```

Every subquery is uncorrelated, so Postgres evaluates each once (a hashed subplan);
`idx_user_email_lower` (migration 0192_user_email_lower_index) and
`idx_approval_stage_approver_approver_user_id` serve the designation lookup. The labels
and the state lists come from the Go constants and a test pins them
(`TestCRVisibility_*`).

**Per path, as implemented** (`TestChangeRequestVisibilityIntegration_*` asserts each, in
every state, for each persona):

| Path a customer can reach | Enforcement |
|---|---|
| `POST /change-requests/search` (list, total, calendar, CSV / PDF export, header search, stat-card filters) | the fragment in `SearchChangeRequests` (count and page) |
| `POST /change-requests/aggregate` (not routed by backend-v2) | the fragment in `AggregateChangeRequests` |
| `GET /change-requests/{id}`, and the PATCH receipt (the same read) | the fragment in `GetChangeRequestByID`'s single SELECT: 404 |
| `GET /change-requests/{id}/approvals` | `requireVisibleChangeRequest` first: 404 (it used to answer an empty 200, which confirmed the id existed) |
| `POST /change-requests/{id}/approvals/decision` | the guard is the first statement of `DecideChangeRequestApproval`'s transaction, before any lock |
| `PATCH /change-requests/{id}` (an answer, a proposed time, any other field) | the guard is the first statement of `PatchChangeRequest`'s transaction, **before** `classifyExternalPatch`: a hidden change request is a 404 even for a field no customer may set (it would otherwise be the 403 that confirms it exists) |
| `GET /projects/{id}/stats/change-requests`, `GET /projects/{id}/stats` (outstanding count) | the fragment in `ChangeRequestStateCounts`, `ChangeRequestResolvedBuckets` and the change request part of `OutstandingCounts`; the service counts Authorize as outstanding **for a customer only** (`crOutstandingStatesFor`), so the card matches their list |
| `/comments`, `/comments/search` with `referenceType: change_request`, and the by-comment-id operations (get, edit, delete, edit history) | `requireVisibleReference` (create, search); a `NOT EXISTS (hidden change request)` condition on the by-id statements |
| `POST /cases/{id}/comments` and the other case endpoints that act on **whatever work item an id names**: comments search, tags, watch list, `POST /attachments/search` with `referenceType: change_request`, `PATCH` parent | `rejectHiddenChangeRequest` / `requireVisibleChangeRequest` in `caseRepo` (customer portal's backend-v2 forwards `POST /cases/{id}/comments` for any id, so a change request's id could be passed); `UpdateCaseParent` is now restricted to case-like types |
| change request attachments | not reachable through the customer portal (`authorizeAttachmentAccess` forces `case` / `deployment`); the entity-level search is guarded as above |
| `POST /change-requests`, `/link-options` | `internalOnly` (route) |
| incidents, problems, SLAs | `internalOnly`; their joins only name a linked change request |
| global search, case activities | case-like types only |
| customer notice mail (approval requested, plan-date answer) | `CustomerNoticeEmails`: the **designated contacts** (registered, with a customer-stage approver row), not every contact of the project; a legacy change request nobody was asked about keeps the project audience |

`TestChangeRequestVisibilityLint_*` (an AST lint in the style of the row-level-security
bypass lint) fails the build when an exported repository function touching a change
request or its approvals neither applies the fragment / guard nor carries a
`// crvis:<reason>` comment, and when a method of the customer-facing interfaces is
unclassified.

**Legacy and `CR_STRICT_VISIBILITY_FROM`.** Change requests migrated or synced from
ServiceNow, and the ones raised before this rule, were never asked through our flow:
they carry no customer-stage rows (and `customer_approval_required` /
`customer_review_required` are false on migrated rows), so "designated" alone would hide
every one of them from the customers who see them today. No existing column says where a
row came from (`created_by` is an email on both, the only `sn_sys_id` column left is on
`work_item_tag`, number series and id shapes are unsafe) and no column may be added, so the
one deterministic marker is **time**: `work_item.created_on` against the instant in
**`CR_STRICT_VISIBILITY_FROM`** (RFC 3339 with a zone). Created **before** it = legacy;
at or after = strict. **Unset or empty = no cutover: every change request is legacy**
(today's visibility; the safe default and the rollback; a WARN is logged at startup,
because it is also how a deployment that means to be strict silently is not). The local
compose stack sets `2000-01-01T00:00:00Z`, so the seed and the specs are strict. An
unparsable value refuses to start (`Config.Validate`); `CRVisibilityFromConfig` fails
**closed** (strict from the epoch) should it ever be reached without `Validate`.

Release procedure: set it **once per environment** to that release's own instant, never
move it, and leave it unset to roll back. Known failure modes, deliberately accepted:

* A change request **raised directly in ServiceNow after the instant** counts as new but
  never passed our flow: it has no customer rows, so strict mode **hides it from
  customers** until it reaches a customer state *through us* (`provisionCustomerStage`
  designates it then). Decide per environment whether to leave the variable unset until
  ServiceNow raising stops.
* **Native change requests on dev older than the instant** count as legacy.
* **Each environment needs its own value**; **moving the instant flips existing rows
  retroactively** (earlier = more strict, later = more legacy).
* The sync rewrites `created_on` from ServiceNow: skew matters only for rows created
  within the sync's skew of the instant.
* A contact who is a **registered** contact of a legacy change request's project but was
  not asked sees it past Authorize (as before); in Authorize they do not, unless the
  customer-stage rows designate them.

**An in-flight legacy change request with no live customer stage** (the user's
`CS-PORTAL-000026 "Demo Test 1"` on Lumen Works Platform: in Customer Approval since an
older build) used to answer **409 "nobody asked"** to the customer's Approve. Now the
customer's first act -- an answer (`answerCustomerStageViaPatch`), a proposed time
(`proposeCustomerTime`) or a decision (`DecideChangeRequestApproval`) -- calls
`ensureCustomerStageForLegacy` in **its own transaction**, which provisions the stage
through the same `provisionCustomerStage` the normal path uses (every registered
`PORTAL_USER` contact of the project, one `REQUESTED` row each, the creator listed
`CANCELLED`), which also **designates** them: the change request stays visible after the
act (the answer's `SCHEDULED`; the proposal's change stays in `CUSTOMER_APPROVAL`, WSO2's
acceptance schedules it). It acts only when the caller is a customer (never
staff), the change request is legacy, it is in Customer Approval / Customer Review right
now, **no live stage** exists for that state (an existing live stage is never touched),
and the caller is a registered `PORTAL_USER` contact of its own project;
`provisionCustomerStage` re-checks under `FOR UPDATE OF cr`, so concurrent customers
provision exactly once (`..._LegacyInFlightGetsItsStage/two_customers_answering_at_once`),
never reopens a stage that was decided, and a refused act rolls its provisioning back with
it. `customerCanAnswer` is **true** for the contacts such a stage would ask, computed
read-only (`legacyStageWouldBeProvisioned`; `GET` never writes). Nothing is backfilled. **Unverified:** whether
csm-sync-service's `delete_sync` covers `approval_stage_approver` (its repository is not
in this checkout): if it removes our rows, the change request reverts to legacy / hidden
(fail closed) and the next customer act provisions the stage again. All registered
contacts of the project are designated at the first touch (accepted).

**The sync.** The visibility rule is a **read** filter: it adds
no write refusals, a 404 returns before any write, and csm-sync-service
(which writes SQL as `app.is_internal = true`, never through these validators) is not
touched. The fragment reads the change request's *current* `project_id`, so a project the
sync moves a change request to strands stale designations (fail closed).

**Cost** (`EXPLAIN (ANALYZE, BUFFERS)` as the non-superuser role on a synthetic copy of
the schema: 400,000 work items, 200,000 change requests, 3,000 projects, 60,000 users,
97,000 approver rows; the viewer a registered contact of 5 projects, project 0 holding
20,086 change requests of which 516 are visible to them). The dominant cost is the
row-level security that already ran per row; the fragment adds almost nothing and, being
selective, often cuts the work the policy does:

| Count query for project 0 | Execution | Buffers |
|---|---|---|
| before this change (RLS + the project hint) | 213 ms | 141,110 |
| strict (cutover long ago: 516 visible) | 90 ms | 16,564 |
| unset (every change request legacy: 14,530 visible) | 221 ms | 167,397 |
| strict, the page query (`ORDER BY created_on DESC LIMIT 25`) | 66 ms | 16,570 |
| the by-id guard | < 1 ms | 55 |

The designation lookup is one hashed subplan over the viewer's own approver rows
(`idx_approval_stage_approver_approver_user_id`, `idx_user_email_lower`). The membership
subquery scans `project_contact` once more per statement (`setViewerProjectIDsSQL` already
scans it once per request; 432 buffers at 25,000 contacts): there is no index on
`lower(project_contact.email)`, and none is added here (no migration).

**Deliberately not done / follow-ups.** No column, table, type or policy was added; if
database-level enforcement is wanted later it needs a policy-only migration numbered after
`git pull` (0206 or later; upstream and this branch use up to 0205), a new session setting
`app.cr_strict_from` on every statement, and the same predicate as a function. The detail
still returns `createdBy` (a staff email) to a customer. Mixed-identity staff on the
customer portal see designated change requests only. The unlabeled-stage classification
hardening for migrated approval stages and the diagnosable "nobody eligible" counts are
the change request lock / dates work's (`change_request_approval_flow.go`), not this
section's.

Tests: `TestChangeRequestVisibilityIntegration_*` (real Postgres,
`CHANGE_REQUEST_TEST_DSN`, run twice -- as a superuser and as the non-superuser
`csm_app`: designated stays visible through the whole lifecycle and in Rollback /
Canceled, per person and permanent, never required the customer, the legacy rule state by
state and instant by instant incl. the cutover boundary, a legacy change request a
customer acted on, an in-flight legacy change request gets its stage (once, concurrently),
internal / BFF / mixed / no-email callers, comments by id, the notice audience, the stats,
the case endpoints), `TestChangeRequestVisibilityLint_*`, `TestCRVisibility*`,
`TestConfig_CRStrictVisibilityFrom`, `TestCRVisibilityFromConfig`,
`TestProjectChangeRequestStats_AuthorizeIsOutstandingForCustomersOnly`.
