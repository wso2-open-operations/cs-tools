# Change requests: approval stages and customer approval

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Change requests: approval stages (parent section starts in [change-requests-overview.md](change-requests-overview.md))

### Approval stages mirrored from the previous system (no `checkpoint_label`), and "nobody is eligible"

A stage this service provisions always has its `checkpoint_label`. A stage with **none** is
one csm-sync-service mirrored from ServiceNow (`sysapproval_group` / `sysapproval_approver`),
i.e. migrated data: no label, an approver whose `"user"` row may be missing, an
`assignment_group_id` that is the CAB's, some other group, or NULL (an unsynced ServiceNow
group also yields NULL, so NULL is **not** a marker of anything). `checkpoint_label` is left
exactly as it is (keeping or dropping it is decided once the ServiceNow table is reconciled);
this section is about how such a stage is *read* at runtime, using only existing columns.

It used to be read by its zero-based position alone (`classifyApprovalStage`: 0 = Peer, 1 =
CAB, anything else unknown). A position is only a guess, and a wrong guess acted on data
nobody could explain: an Emergency change in Authorize whose single synced stage sits at
position 0 had a **Peer** stage in Authorize, so its approver's decision was refused as stale
(409) and `canDecide` was false; a stale position-0 stage of a Normal change that had moved
on was **cancelled** by the next state change.

`runtimeApprovalStageKind(label, position, groupName, model, state)` is the runtime reading,
used by `reconcileStaleApprovers`, `approvalStageInfo` (so also `callerPendingApprovalStage`
and the decision itself) and `markCanDecide`. A stage with a label is read by it, as before.
A stage with none is read as the first of these that applies, **and the result counts only in
the state it is decided in** (`approvalStageDecidableState`: Peer in Assess, CAB in
Authorize), otherwise it is `stageKindOther`:

1. its own assignment group: the group named `CAB Approval` -> CAB (a migrated
   Emergency change's one stage reads this way: no label, in the CAB group, at position 0);
2. an Emergency change in Authorize has no peer stage -> CAB;
3. the positional guess (0 Peer, 1 CAB).

`stageKindOther` is not tied to any state: it is **never cancelled** by a state move
(`reconcileStaleApprovers`; a finished change -- Closed / Canceled / Rollback -- still cancels
every requested row, unchanged), **never refused as out of state**, shown decidable to its
REQUESTED approver (the creator rule still applies, and so does the internal-only rule for the
kinds that need it: nothing is loosened) and a decision on it is recorded with no state
cascade. **Customer kinds are never inferred for an unlabeled stage** (fail closed): the
customer's answer is only ever accepted on a stage this service wrote with its label, a synced
stage that names a project contact stays an ordinary stage, `customerCanAnswer` stays false for
it, and the customer portal's approvals read cuts *every* unlabeled stage down to its label and
status (`redactInternalApprovalStages` recognises the customer's stages by label alone).

Deviation from the design note this was built from, on purpose and stricter in the safe
direction: the note read the group-name rule (1) as unconditional; here it also requires the
state to match, so a CAB-group row on a change that has already been scheduled is not
cancelled by the move on. In Authorize the two readings are identical.

*Display is unchanged except for one case* (the approvals read still labels an unlabeled stage
positionally -- "Assess", "Authorize", then "Customer Approval" / `DYNAMIC_CONTACT` -- which is
how a synced Review stage at position 2 reads to staff; `changeRequestApprovalStagePosition` is
the display fallback and is not the runtime reading). The exception: an unlabeled stage in the
`CAB Approval` group on an **Emergency** change is shown as **"CAB Approval"**
(`changeRequestApprovalStageLabel`): an Emergency change has no peer stage, so "Assess" for its
one stage -- a Peer stage to the portal -- would be wrong, and the group says what it is. Every
other unlabeled stage keeps its positional name.

**Diagnosable "nobody eligible".** Approver pools stay INTERNAL-only (an active user whose
`user_type` is `INTERNAL`; `internalApproverIDs` is untouched). What changed is the refusal's
message: when Request Approval is refused because the peer pool, the CAB group or the
assigned team of the Review stage yields nobody, it now ends with counts of that group's
members and why none counted -- by `user_type` (`NOT_AVAILABLE`, `EXTERNAL`, `SYSTEM`, none),
inactive, no user record, the creator -- never names
(`describeExcludedMembers`/`noInternalMembersError`), e.g. `the "CAB Approval" group has no
active internal (Choreo Labs) members to provision as CAB Approval approvers: external/customer users
and inactive users cannot approve an internal stage (the "CAB Approval" group: 14 members, none
eligible: 9 user_type NOT_AVAILABLE, 3 inactive, 1 external, 1 creator)`. The peer pool lists
each group it tried (the assigned group, then `Devops Approval`).

**Audit (read-only, no migration).** Run against a synced environment to see what the reading
above changes there: stages with no label, by the change's type and state, the position guess,
what they are read as now, how many have a REQUESTED approver, how many the position-only reading
would have refused and cancelled (`was_guarded_before`), and how many have an approver with no user:

```sql
WITH staged AS (
  SELECT ast.id, ast.work_item_id, g.name AS group_name,
         (SELECT COUNT(*) FROM approval_stage earlier
           WHERE earlier.work_item_id = ast.work_item_id
             AND (earlier.created_on, earlier.id) < (ast.created_on, ast.id)) AS pos,
         COALESCE(cr.change_model::text, '') AS model, COALESCE(cr.state::text, '') AS state,
         EXISTS (SELECT 1 FROM approval_stage_approver a WHERE a.stage_id = ast.id AND a.state = 'REQUESTED') AS has_requested,
         EXISTS (SELECT 1 FROM approval_stage_approver a WHERE a.stage_id = ast.id AND a.approver_user_id IS NULL) AS has_userless
  FROM approval_stage ast
  JOIN change_request cr ON cr.id = ast.work_item_id
  LEFT JOIN "group" g ON g.id = ast.assignment_group_id
  WHERE COALESCE(ast.checkpoint_label, '') = ''
), classified AS (
  SELECT s.*,
         CASE s.pos WHEN 0 THEN 'PEER' WHEN 1 THEN 'CAB' ELSE 'OTHER' END AS positional,
         CASE WHEN s.group_name = 'CAB Approval' THEN 'CAB'
              WHEN s.model = 'EMERGENCY' AND s.state = 'AUTHORIZE' THEN 'CAB'
              WHEN s.pos = 0 THEN 'PEER' WHEN s.pos = 1 THEN 'CAB' ELSE 'OTHER' END AS candidate
  FROM staged s
)
SELECT c.model, c.state, c.positional,
       CASE WHEN (c.candidate = 'PEER' AND c.state = 'ASSESS')
              OR (c.candidate = 'CAB' AND c.state = 'AUTHORIZE') THEN c.candidate
            ELSE 'OTHER' END AS kind_now,
       COUNT(*) AS stages, COUNT(DISTINCT c.work_item_id) AS changes,
       COUNT(*) FILTER (WHERE c.has_requested) AS with_requested_approver,
       COUNT(*) FILTER (WHERE c.has_requested AND c.positional <> 'OTHER'
                          AND NOT ((c.positional = 'PEER' AND c.state = 'ASSESS') OR (c.positional = 'CAB' AND c.state = 'AUTHORIZE'))
                          AND c.state NOT IN ('CLOSED', 'CANCELED', 'ROLLBACK', '')) AS was_guarded_before,
       COUNT(*) FILTER (WHERE c.has_userless) AS with_userless_approver,
       COUNT(*) FILTER (WHERE c.group_name IS NULL) AS no_group
FROM classified c
GROUP BY 1, 2, 3, 4
ORDER BY 1, 2, 3, 4;
```

On the local stack's database it returns no rows (nothing there is synced); it has not been run
against a synced environment from here.

Tests: `TestRuntimeApprovalStageKind` / `_NeverOutOfState` (the table, and that an unlabeled stage
can never read as out of state or as a customer stage), `TestExcludedMembersSummary`, and against
Postgres `TestChangeRequestSyncedStagesIntegration_*` and `TestChangeRequestEmergencyIntegration_*`
with migrated-shape rows (an Emergency change in Authorize with one stage at position 0, with and without
the CAB group; a CAB-group stage with no label after two others; a stale
position-0 stage on a change that moved on; a position-2 stage naming the customer's contact; an
approver with no user; the counts). Two older tests asserted the position-only reading and were
adapted: `TestChangeRequestIntegration_DecideApprovalDoesNotCascadeOutsideAssess` (the decision is
now recorded with no cascade instead of a 409) and the "unlabelled stage past the first two
positions" case of `StaleApprovals_UnknownStagesAreNotGuarded`.

### Opening an approval stage's assignment group (`GET /groups/{id}`)

The Approval tab's *Assignment group* is a link: it opens the group the stage was
provisioned from and lists who is in it, like ServiceNow's group form and its
"Group Members" tab. Code: `group_detail_repo.go` (`GetGroupDetail`),
`service/group_detail_service.go`, `handler/group_detail_handler.go`; route in
`routes_users.go`. The route is not registered without a
pool, like `GET /teams/{id}/members`.

* **`GET /change-requests/{id}/approvals` gained `assignmentGroup`** on each stage:
  `{id, name}` of `approval_stage.assignment_group_id`, **`null` for the Customer
  Approval / Customer Review stages** (recorded against no group: their approvers are
  the project's registered contacts) and for any stage with no group. Additive:
  `approverName` is unchanged.
* **`GET /groups/{id}`** (`id` is a `"group"` id -- the same id space `POST
  /groups/search` lists, since both read the `"group"` table; not a `team` id) returns `{id, name, description, email,
  manager: {id, name}|null, members: [{id, name, email, userType, role}], total}`;
  absent parts are `null`, `members` is `[]` for a group nobody is in, `total` =
  `len(members)`. Unknown id is a 404, a malformed one a 400.
* **Who is listed is the group's `group_member` rows (migration 0140) plus who the
  approval pools provision from.** The `group_member` rows are always included for the
  group's own id, so the page can list members who are not approvers and the stage
  does not provision them. The `team_member` shapes below still apply on top (apart
  from per-change exclusions such as the creator, who is provisioned cancelled but is
  still *in* the group). There are two shapes of pool and the page follows each: an **assigned group** (the Peer and Review stages) is
  `team_member.group_id = <the group's id>` and nothing else (`groupMemberIDs`) -- a
  `team` that merely shares the group's name adds nobody, because its members are not in
  the peer pool either (the seed's Jane Doe sits in the *team* "Example Corp ABT" and in no
  approval group); the **CAB Approval / Devops Approval** groups
  (`namedPoolGroups`; the unused ECAB group is not one) are resolved by name (`namedGroup`): any `team_member` whose
  `group_id` is a `"group"` of that name or whose `team_id` is a `team` of that name. A
  group row with no name matches on its own `group_id` only. **Only active INTERNAL users
  are listed** (`"user".user_type = 'INTERNAL'` and `is_active` not false, NULL counting as
  active) -- the very rule every pool applies (`internalApproverIDs`), so a customer who
  sits in a staff group, a deactivated user or a user with no derivable type is neither
  provisioned nor shown. (The group's own membership is untouched; the page just does not
  promise an approver the stage cannot have.) One row per user (the `lead` role of any of
  their rows wins), name order (case-insensitive; the name falls back to first + last
  name, then the email, so nobody is listed blank). If the pools change -- a new named pool,
  or a different eligibility rule -- change `namedPoolGroups` / `groupDetailMembersSQL`
  with them: the integration tests hold the page against `namedGroup` / `groupMemberIDs`
  narrowed by `onlyInternalApprovers`.
* **Internal callers only** (`RequireInternalCaller`, checked before the id is parsed):
  an external (customer) caller gets 403, so a customer's contacts are never
  enumerable here. The route is not RLS-scoped because `group`, `team_member` and
  `user` carry no row-level security.
* Tests: `group_detail_repo_integration_test.go` (real Postgres, `CHANGE_REQUEST_TEST_DSN`:
  members, order, inactive / customer / typeless users left out, duplicates, same-name
  team/group, unknown id, empty group, and the list held against `namedGroup` /
  `groupMemberIDs` narrowed by `onlyInternalApprovers`),
  `change_request_approvals_group_integration_test.go` (approvals carry the group;
  customer stage `null`; the CAB group page equals the stage's approvers; a customer in
  the assigned group is neither a peer approver nor on its page),
  `TestBuildChangeRequestApprovals_AssignmentGroup`, the service and handler tests.

### Customer Approval / Customer Review checkboxes

Real ServiceNow's change request form has two checkboxes on creation, **Customer
Approval** and **Customer Review**. They are implemented as
`change_request.customer_approval_required` / `customer_review_required`
(migration `0189_change_request_customer_gates.sql`, `BOOLEAN NOT NULL DEFAULT
false`, idempotent) and the API fields **`customerApprovalRequired`** /
**`customerReviewRequired`** — accepted on `POST /change-requests` and
`PATCH /change-requests/{id}`, returned on the detail response (and the PATCH
receipt).

* **They are NOT `is_customer_approval_required` / `is_customer_review_required`.** Those two
  record the customer's *outcome* ("the customer has confirmed"): stamped only by
  the customer's own answer (`applyCustomerStageOutcome`, true only: never by staff,
  see "The customer's outcome flags are the customer's alone" below). The new columns are the
  *requirement*. No code or comment in this repo ties the form's checkboxes to
  the existing columns (the older note that two records with both booleans
  `false` offered different branches points the other way), so they got columns
  of their own.
* **Approval gate.** Wherever the flow moves a change to Scheduled — CAB
  approval in `DecideChangeRequestApproval` (`approvalGateTarget`), or Request
  Approval on a Standard change (`requestApprovalDestination`; Standard has no
  internal approval to put the gate after, so the gate sits right after Request
  Approval — an assumption) — a change with `customerApprovalRequired` goes to
  **`customer_approval`** instead (never an Emergency change, whatever its box says:
  `effectiveCustomerGates`). There `legalNextStates` is `[authorize,
  canceled]`: only the **customer's own approval** (Customer Portal) schedules the
  change and stamps `is_customer_approval_required = true`; the human PATCH
  `{state: "scheduled"}` is refused (400, from every state, with or without
  `isCustomerApproved`, with or without anybody asked). Cancel is staff's side of
  the customer declining; the customer's own rejection also cancels. The
  `isCustomerApproved: false → Cancelled` behaviour is the customer's own answer.
* _Historical where the next item says no other transition is graph-checked: `PATCH {state}` now checks every staff transition against a graph. The current rule is "The transition graph of `PATCH {state}`" in [Approval flow by change type (current behaviour)](change-requests-approval-flow.md#approval-flow-by-change-type-current-behaviour)._
* **Review gate.** `review` offers `[customer_review, rollback, canceled]` when
  `customerReviewRequired`, else `[closed, rollback, canceled]` (**a behaviour change for
  rows that predate the checkbox: they default to false and Review now offers
  Closed directly instead of both**). A manual `{state: "customer_review"}` is
  refused when not required ("customer review is not required …"), and
  `{state: "closed"}` from `review` is refused when required ("customer review
  is required …; move it to customer_review first"). `customer_review` offers
  `[rollback, canceled]` (`[canceled]` while the contacts are being asked): only the
  customer's own review closes the change and stamps
  `is_customer_review_required = true`; a manual `{state: "closed"}` out of it is a 400.
  No other transition is graph-checked — as before, the PATCH does not enforce a full
  transition graph -- except out of the two customer states (see "There is no
  "Schedule" action" above).
* **Free in New, add-only afterwards** (`validateCustomerGateEdits`, checked under the
  row locks; the whole rule, with its table, is "Customer requirements lock" below). In
  New either box can be ticked and unticked. From Request Approval on a ticked box
  can never be unticked (400 `customerApprovalRequired can no longer be turned off: ...`),
  and an unticked one can still be ticked until the gate it controls has been passed --
  `customerApprovalRequired` while the state is New / Assess / Authorize,
  `customerReviewRequired` up to and including Review -- and only on a change that has
  a Customer Project **with somebody who can be asked** (below: 400 `customer approval is
  required but nobody on this project can be asked ...`). Past the gate a tick is the old 400 (`customerApprovalRequired
  can no longer be changed: the change request has already passed the approval stage
  (current state: X)` / `customerReviewRequired can no longer be changed: the change
  request has already left the review stage (current state: X)`); resending the stored
  value is always accepted. The flag in the same PATCH wins over the stored one for the
  state routing (`{state: "assess", customerApprovalRequired: true}` on a Standard
  change lands in `customer_approval`; closing a required Review in the same PATCH that
  unticks it is no longer possible: the way on is Customer Review).
* **Customer Group: who gives the customer's answer.** See the next section.
* Tests: `TestChangeRequestFlowIntegration_*CustomerGate*` /
  `*CustomerApproval*` / `*CustomerReview*` / `ManualScheduledOnlyFromCustomerApproval`
  (real Postgres, `CHANGE_REQUEST_TEST_DSN`), `TestLegalChangeRequestNextStates`,
  `TestCustomerGateHelpers`, the service tests
  `TestChangeRequestService_*CustomerGate*`, and the csm-portal BFF handler tests.

### Customer Group: approving / rejecting Customer Approval and Customer Review

A change request's **Customer Group** is **not a group you pick**: it is
derived, live and read-only, from the change request's **Customer Project** — the
project's **registered contacts** (`customerContacts` on the detail response and on
`POST /change-requests/link-options`; the UI label stays "Customer Group"). It is
never stored, so it can never point at another customer's people: a contact belongs
to exactly the project it was registered on. When the change reaches
`customer_approval` / `customer_review`, **those contacts are asked**: a "Customer
Approval" / "Customer Review" stage with one `REQUESTED` row per contact appears in the
change request's approvals, and they answer it **in the customer portal** (customers do
not sign in to the CSM portal, whose Approvals tab only *shows* the stage and its
outcome). Code: `change_request_links.go`
(`customerContactsSQL`, `loadProjectCustomerContacts`, `customerContactRefs`),
`change_request_approval_flow.go` (`provisionCustomerStage`,
`applyCustomerStageOutcome`, `customerStageSpec*`).

* **Who is a customer contact.** A `project_contact` of the change request's
  `work_item.project_id` in state **`REGISTERED`** holding the **`PORTAL_USER`**
  project role (through `project_contact_group` → `project_group_role` →
  `project_role` — the very chain `callerIsRegisteredPortalContact` uses
  for "a registered contact with role X on project Y"), whose `"user"` is active.
  The name/email/user come from `account_contact.user_name` matched
  case-insensitively to `"user".user_name`, as in `ProjectContactRepository`
  (a contact with no `"user"` row is listed with its contact email but cannot
  hold an approval). `INVITED` / `RE-INVITED` / `DEACTIVATED` contacts, contacts
  holding only `SECURITY_CONTACT`, and deactivated users are not in the group.
  Empty (`[]`, never null) when the change request has no project or the project
  has no such contact. `change_request.customer_group_id` (migration 0075) is no
  longer written or read; a stored legacy value is ignored (also for approvals).
* **API.** `customerGroupId` is **no longer accepted** on create or PATCH (any
  value, `null` included): 400 `customerGroupId is no longer accepted: the customer
  group is derived from the customer project's registered contacts`
  (`RejectRemovedCreateFields` / `RejectRemovedPatchFields`: in the service before
  anything else — and again in the repository).
  The detail response drops `customerGroup` for `customerContacts:
  [{id (project_contact.id), name, email?}]` (name order).
* **Eligible approvers** = the contacts' active users minus the CR's creator (listed
  `CANCELLED` like on every other stage; they can never decide). The
  INTERNAL-only rule does **not** apply to customer stages (the contacts are
  external).
* **Stages.** Entering `customer_approval` writes an `approval_stage`
  `checkpoint_label = "Customer Approval"`, **`assignment_group_id` NULL** (the
  group is not a `"group"` row), one `REQUESTED` `approval_stage_approver` per
  eligible contact; entering `customer_review` the same with `"Customer Review"`.
  Entry points (all call `provisionCustomerStage`): CAB approval cascade (Normal),
  Request Approval on a Standard change, the `{state: "customer_review"}` PATCH,
  and any PATCH that carries `state` **or `projectId`** (after New an equal `projectId`
  is the accepted no-op write that still re-derives the contacts, see below). The stage kind rides on
  `checkpoint_label` (`stageKindCustomerApproval` / `stageKindCustomerReview` in
  `classifyApprovalStage`) — **no migration**. The approvals read response shows
  them under those labels, `approverName` = `"Customer Group"` (the fixed
  `customerGroupDisplayName`), `approverType` `STATIC_GROUP`. The Customer stages
  are excluded from the internal checkpoint ordinal count in
  `provisionApprovalStage`, so the Review stage of a Normal change is still
  created after a Customer Approval stage exists.
* **Decisions** go through `DecideChangeRequestApproval` (first responder wins,
  siblings cancelled, `canDecide` true only on a member's own `REQUESTED` row).
  Outcomes, applied in the same transaction:

  | Stage | Approved | Rejected |
  |---|---|---|
  | Customer Approval | `scheduled`, `is_customer_approval_required = true` | `canceled` |
  | Customer Review | `closed`, `is_customer_review_required = true` | `rollback` |

  Rejected review -> `rollback` (which also cancels the change's still-requested
  approver rows): the same state a human reaches with the manual Roll back
  action from `review` / `customer_review` (see "Roll back" above), and
  `canceled` for a declined approval matches the ServiceNow `isCustomerApproved:
  false` semantics. **`rollback` is terminal** (`legalNextStates` none). The decision comes from the approval, so the flag is stamped by the outcome itself
  (`applyCustomerStageOutcome`; the decider is a project contact).
* **A non-contact** (or anyone without a `REQUESTED` row) deciding on a change
  waiting on its live customer stage gets a **403** `only members of the
  customer group (the registered contacts of this change request's project) can
  approve or reject the customer's approval|review of this change request` (the
  creator keeps "the creator of a change request cannot approve it"); elsewhere
  the old 404 "no pending approval found" stays. **Customer A's contacts can
  neither be asked about, nor decide, customer B's change request.**
* **Who answers: the customer, in the customer portal — never in the CSM portal.**
  `DecideChangeRequestApproval` decides as the caller's own `"user"` (resolved from the
  `x-user-id-token` email) and only on their own `REQUESTED` row, so a registered
  contact's token is accepted by the entity service. Customers do **not** sign in to the
  CSM portal (`apps/csm-portal`; its BFF routes `POST /change-requests/{id}/approvals/decision`
  as `PermWrite`, the `cs_engineer` / `admin` roles, for internal approvers), so a CSM user
  is never an approver of a customer stage and the CSM Approvals tab only displays the
  stage's rows and the outcome. The customer answers from the customer portal
  (`apps/customer-portal`: its change request page's Approve / Reject, and its backend-v2,
  which routes the same `GET /change-requests/{id}/approvals` and `POST .../approvals/decision`
  and forwards the customer's `x-user-id-token`). Do not write a test that signs a customer
  in to the CSM portal. The CSM Playwright specs apply a customer's answer server-side
  instead (`apps/csm-portal/webapp/tests/e2e/utils/customerPortalDecision.ts`: a mock-oidc
  ID token for the contact, sent to this endpoint; or `customerDecides` on the fake API) and
  assert what the CSM page then shows — the deciding contact's row Approved / Rejected, the
  others' Cancelled, the change Scheduled / Closed / Canceled / Rollback. With a live stage
  `legalNextStates` offers `authorize` (Re-schedule / Propose a different time, `customer_approval`
  only; the state does not move) and `canceled` (the manual `scheduled` / `closed` is refused, with
  or without a live stage).
* **The customer's two ways to answer are one decision.** The customer portal's
  backend-v2 reaches entity-service with the customer's own `x-user-id-token` through
  either `POST /change-requests/{id}/approvals/decision` or `PATCH
  /change-requests/{id}` (`{isCustomerApproved}` / `{isCustomerReviewed}`: the portal's
  Approve / Reject buttons -- the contract it was built against ServiceNow with). Both
  end in the same code and leave the same state, flags and rows; see "Customer answers
  through PATCH" below. backend-v2 lets customer-side roles reach both routes through a
  narrow `decide` permission (`apps/customer-portal/backend/CLAUDE.md`); who may
  answer *which* change is decided here, not there.
* **Nobody to ask: no stage, and no way for staff to answer for the customer.** A project with no
  eligible contact (a ticked box needs a project since the lock: Request Approval is refused without
  one, and **refused when the project has nobody who can be asked** since "Refuse Request Approval"
  -- rule 7 of the lock; a change with no project can still be met on rows that predate the lock; a
  project whose only contact is the creator; a legacy change with contacts but no stage yet; every
  contact deactivated after Request Approval, the residual edge): **no stage**.
  `customer_approval` is `[authorize, canceled]` and `customer_review`
  `[rollback, canceled]`, and a manual `{state: "scheduled"}` / `{state: "closed"}` is a **400**
  exactly as with a live stage (see "There is no "Schedule" action"): the customer's approval /
  review can only be given by the customer in the Customer Portal. Such a change waits: staff can
  Cancel it, Roll it back (`customer_review`, nobody is being asked), or have a contact
  registered (a Re-schedule is refused with nobody to ask) and restate the stored `projectId` in a PATCH, which asks
  them (`TestChangeRequestLockIntegration_NoContactsReachedTheStage`,
  `TestChangeRequestNoBypassIntegration_ANobodyToAskChangeIsAskedOnceAContactRegisters`). A legacy
  change that already waits in the state with contacts but no stage gets its stage from the
  customer's own first act ("An in-flight legacy change request" below). **Decided: Request Approval
  refuses a change whose project has no eligible contact (and so does turning a box on after it), so
  a change created through the portal cannot reach this dead end except by the residual edge or as a
  legacy row.** With a live
  stage, `legalNextStates` is `[authorize, canceled]` at `customer_approval` and `[canceled]` at
  `customer_review` (the manual `rollback` is withdrawn: `state "rollback" cannot be set manually:
  the customer's review has been requested from the customer group (the registered contacts of the
  change request's project) and is given by one of them approving or rejecting it in the change
  request's approvals (POST /change-requests/{id}/approvals/decision)`). Cancel stays available and
  cancels the pending rows.
* **Contacts changed later** (`provisionCustomerStage`, idempotent, under the
  `change_request` row lock; the stage is compared with the project's *current*
  eligible contact set). The Customer Project itself can no longer change after New
  (the lock), so what follows is about the contacts of the frozen project: a PATCH
  that carries `state` or `projectId` -- after New an equal `projectId` is an
  accepted no-op write that still re-derives the group, the way to tell a change in
  Customer Approval / Customer Review about a contact who registered or left since
  -- re-reads them. A contact registered / deregistered while a stage is live ->
  the old stage's `REQUESTED` rows are `CANCELLED` and a new stage is provisioned for
  who is registered now (never two live stages; the old stage stays as a record);
  nobody eligible -> pending rows cancelled, nobody asked; resent / unrelated
  PATCH -> nothing. A stage already approved/rejected is never re-provisioned.
  (`TestChangeRequestFlowIntegration_CustomerGroupFollowsTheProject`; it used to move
  the project around while a stage was live, which the lock refuses.)
* Seed: `scripts/csm-compose/seed-entity-service.sql` seeds two customers — Example
  Corp (project 401, registered contacts dave.mendis and erin.jayawardena) and Other Corp
  (project 402, registered contact sam.other) with the `PORTAL_USER` role /
  "General Access" project group they hold — and CHG-FIXED-007
  (`customer_approval`) / CHG-FIXED-008 (`customer_review`) on project 401 with
  their stages (no assignment group). See "Local seed personas" below.
* Tests: `TestChangeRequestFlowIntegration_CustomerGroup*`,
  `_StoredCustomerGroupIsNoLongerUsedForApprovals`, `_SeedCustomerGroupFixtures`,
  `TestChangeRequestScopeIntegration_CustomerContactsAreDerivedFromTheProject`,
  `_CreateRefusesRemovedFields`, `_PatchRefusesRemovedFields`,
  `_LinkOptions` (real Postgres), `TestRejectRemovedChangeRequestFields`,
  `TestCustomerStageSpecs`, `TestWithoutStaffRollbackWhileCustomerReviewPending`,
  `TestCustomerStageManualRefusal`, `TestRefuseStaffCustomerOutcomeFlags`,
  `TestRefuseStaffExitFromCustomerState`, `TestClassifyApprovalStage`,
  `TestChangeRequestNoBypassIntegration_*` (every situation that used to allow the
  bypass, the exact `legalNextStates` table, the exits that stay).
