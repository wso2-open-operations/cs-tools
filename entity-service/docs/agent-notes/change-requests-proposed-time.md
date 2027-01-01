# Change requests: a customer's proposed time

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Change requests: proposed time (parent section starts in [change-requests-overview.md](change-requests-overview.md))

### A customer's proposed time (a mechanism the previous system already had)

The previous system already models the conversation and the synced schema carries it; the one thing it
cannot say, who proposed the time, is recorded in three columns of our own (migration 0249, see **Who
proposed it** below). No table, type or state is added:

* `change_request.customer_updated_on` (migration 0043) = the customer's
  proposed plan **START**;
* `change_request.customer_updated_date_confirmation` (`change_request_confirmation_enum`)
  = **WSO2's answer** (the confirmation of the proposed date), `AGREE` | `DISAGREE`;
* the existing triggers `change_request_reset_confirmation` (0052: a moved proposal clears the
  standing answer) and `change_request_plan_date_comment` (0053: a proposal made while the change is in
  Customer Approval writes ONE customer-visible COMMENT on the change's parent record, and, when the
  parent has a linked GitHub issue, its queue row -- the previous system's own flow, accepted by the user knowingly;
  the proposal runs its write as the system once the customer's access is proven, so the comment passes
  row-level security whatever project the parent is in, `..._TriggerCommentUnderRLS`).

**Open questions, not settled by code** (the safe defaults are what is built; none of them needs a schema
change either way): (1) whether `customer_updated_on` on rows the previous system wrote is a proposed START and whether
its own Agree moves `start_on` to it (the user is checking this against the migrated data; the code
treats it as a start, and the predicate cannot read a finished conversation as a waiting one whichever way the
answer goes, because a waiting proposal needs the change to be in Customer Approval with no answer); (2) whether
the previous system's change request API accepted a manual Scheduled out of Customer Approval (no longer relevant: nothing is mirrored).

Code: `change_request_customer_proposal.go`. The user's rule: *WSO2 accepts the customer's rescheduled
time from WSO2's end; it must not go through CAB again as there is no change to the CR; accepted, the CR
goes straight to Scheduled.*

**When does a proposal "wait"?** One allowlist predicate, `pendingProposalSQL`, evaluated in SQL under the row
lock by every act and by the detail read (one definition: they cannot drift): the change is in
`CUSTOMER_APPROVAL`; `customer_updated_on` is set, finite and **differs from the planned start**; the
confirmation is NULL; and **no approval but the customer's own is still being asked** -- the only
`REQUESTED` approver rows are on a customer stage (label "Customer Approval", or the stage's group is the
change's `customer_group_id`, the previous system's own record of who the customer is); ANY other `REQUESTED` row (Peer,
CAB, Review -- and a historic "ECAB Approval" --, a stage in a group this service has no name for) blocks it. The whole predicate is
`COALESCE`d, so a NULL state reads false. It never matches a change waiting on a live CAB stage (it is in
Authorize), a closed / scheduled / cancelled one, a date equal to the plan, an answered one, a NULL state. It
does not say WHO wrote the date (the previous system lets WSO2 users write `customer_updated_on` too, and an old one looks
the same): every act that answers a waiting time asks who proposed it (**Who proposed it**, below), and the read model
says so. `TestChangeRequestProposalIntegration_PredicateMatrix` pins native and
migrated-shaped rows, history, a WSO2-written date, a stale date, every kind of blocking approval, a NULL state and
an infinite date.

**The acts** (each one transaction; lock order work_item then change_request, as every PATCH):

| act | who / wire | writes |
|---|---|---|
| customer proposes | external `PATCH {plannedStartOn, plannedEndOn?}` | `customer_updated_on = start`, answer cleared, and in the same UPDATE the record of who proposed it (`customer_proposed_by_user_id` = the caller's user, `customer_proposed_for` = start, `customer_proposed_on` = now). **Nothing else**: the change stays in Customer Approval, the planned window, the customers' request, every stage / approver row untouched. A proposal is a START: the planned LENGTH is kept; an end that rides with it must be start + length |
| Accept proposed time | staff `PATCH {confirmCustomerUpdatedDate: "agree", expectedCustomerUpdatedOn, expectedPlannedStartOn, expectedPlannedEndOn}` and nothing else, **only for a time a registered contact of the project is recorded as having proposed** (else 409 `change_request_proposer_not_recorded`) | ONE UPDATE: `start_on = proposal`, `end_on = proposal + planned length`, `AGREE`, state `SCHEDULED`; the customers' still-requested rows are closed by `reconcileStaleApprovers`. No CAB, no second ask. **Not written**: `is_customer_approval_required` (no staff action records the customer's approval; the proposal is the customer's own consent), `customer_approval_required`, any stage. `{state: "scheduled"}` stays refused for every staff caller: Accept is another door whose only precondition is the customer's own recorded proposal |
| Propose a different time | staff `PATCH {state: "authorize", plannedStartOn?, plannedEndOn?, expectedCustomerUpdatedOn, expectedPlannedStartOn?, expectedPlannedEndOn?}` while a proposal waits (one a registered contact is recorded as having made) | the window as sent, `DISAGREE`; the customers' request is replaced by a fresh one (`cancelLiveCustomerStages` + `provisionCustomerStage`); the state does not move; no CAB |
| decline | the same with no window (or the planned window restated) | `DISAGREE` only: no state, no stage, no approver row; the customers keep their live request; nobody has to be found to ask |
| Re-schedule | the same with no proposal waiting -- **including a stored time nobody is recorded as having proposed**: it is not answered, so no `DISAGREE` is written against it | the window, the same re-ask, no CAB, no flag (above); the record of who proposed the stored time is voided (a new round, see **Who proposed it**) |

A staff `{state: "authorize"}` that finds a proposal waiting must name it (`expectedCustomerUpdatedOn`): an old or
racing client never answers a proposal it did not see (409). One sent when none waits is a 409 too. **A stored time
nobody is recorded as having proposed is not a proposal waiting**: a Re-schedule over it needs no
`expectedCustomerUpdatedOn` (a page that showed the stored time may name it; it must then be the stored one, else 409
"the time stored on this change request changed after you opened it"), writes no answer and is refused (400) when it
carries no window ("no customer is recorded as having proposed the time stored on this change request, so there is no
proposal to decline: send the new planned window to re-schedule it") instead of declining a date nobody proposed.
The stored time stays as it was: the Re-schedule changes the planned window, and voids the record of who proposed the
stored time (see **Who proposed it**), so it can never count as a proposal of the new round.

**The contract's refusals** (status and exact text; the first failing check wins and nothing is written):

* Accept: 403 for an external caller (the field is outside the customer's four-field whitelist); 400
  `confirmCustomerUpdatedDate must be "agree": to decline a proposal, propose a different time (state "authorize" with
  the new planned window)`; 400 `confirmCustomerUpdatedDate cannot be combined with other fields; only
  expectedCustomerUpdatedOn, expectedPlannedStartOn and expectedPlannedEndOn go with it`; 400
  `expectedCustomerUpdatedOn is required with confirmCustomerUpdatedDate: it names the proposed time you are
  accepting`; 400 `expectedPlannedStartOn and expectedPlannedEndOn are required with confirmCustomerUpdatedDate: they
  name the planned time the proposal replaces`; 409 `a proposed time can only be accepted while the change request is in
  Customer Approval, but it is in <State>`; 409 `no new time proposed by the customer is waiting for a response on this
  change request`; 409 `the customer's proposed time changed after you opened this change request (it is now <RFC 3339>);
  read it again before responding`; 409 `the planned implementation time of this change request changed after you opened
  it (it is now <start> to <end>); read it again before responding`; 409 `nobody is recorded as having proposed this time
  (it may have been written by someone at Choreo Labs or left over from an earlier cycle), so it cannot be accepted: use "Propose
  a different time" to ask the customer to approve a time` (**`errorCode: change_request_proposer_not_recorded`**: no
  staff action stands in for the customer's consent, so a time that no registered contact of the project is recorded as
  having proposed is never accepted; see **Who proposed it**); 400 `change request is on hold; take it off hold
  (onHold: false) before changing its state`; 409 `the time the customer proposed (<RFC 3339>) has already passed, so it
  cannot be accepted: use "Propose a different time" to ask the customer to approve another time`; 409 `the planned window
  has no length, so the customer's proposed start cannot be applied to it: use "Propose a different time"`; 409 `the time
  the customer proposed (<RFC 3339>) is too far ahead to be accepted: the window would end after the year 2100 (<end>),
  so use "Propose a different time" to ask the customer to approve another time` (`customer_updated_on` is a column
  the previous system writes too; a customer's own proposal never gets there, `proposeCustomerTime` refuses it, but Accept
  writes the window it gives, which is held to the range every planned window is:
  `TestChangeRequestProposalIntegration_AnAcceptStaysInsideTheRangeOfEveryWindow`).
* Propose a different time / Re-schedule: the existing refusals plus 400 `customer approval is required but nobody on this
  project can be asked (...)` (a changed window only); 409 `the customer proposed a new time (<RFC 3339>) after you opened
  this change request; read it again to accept it or propose a different time`; 409 `the customer's proposed time is no
  longer waiting for a response; read the change request again`; 400 `the time you are proposing is the one the customer
  proposed: use "Accept proposed time" instead`; and, only over a stored time nobody is recorded as having proposed (not
  a proposal waiting): 409 `the time stored on this change request changed after you opened it (it is now <RFC 3339>);
  read it again before responding` and 400 `no customer is recorded as having proposed the time stored on this change
  request, so there is no proposal to decline: send the new planned window to re-schedule it`. While a proposal waits
  "Time Change = Yes" becomes "differs from the proposal" (the window may equal the plan: "keep our time" is a decline).
* The customer's proposal: see "Propose new implementation time" below. A customer who proposes exactly the time that is
  stored when nobody is recorded as having proposed it gets 400 `that time is already stored on this change request,
  although nobody is recorded as having proposed it: propose a different start` (not "already proposed and waiting for
  WSO2's response": it is not a proposal, and writing the same value again could not make them its proposer).
* A staff `expectedPlannedStartOn` / `expectedPlannedEndOn` / `expectedCustomerUpdatedOn` may only accompany Accept or a
  staff `{state: "authorize"}` (400 otherwise).

**The read model** (`domain.ChangeRequestCustomerProposal`, `customerProposal` on the detail and the PATCH receipt;
omitted when `customer_updated_on` is NULL or infinite): `startOn` (RFC 3339, with fractional
seconds only when there are some, so it goes back as `expectedCustomerUpdatedOn` unchanged), `answer` (`pending` |
`agreed` | `disagreed` | `unanswered`), and while pending: `endOn` (start + the planned length), `proposerRecorded`,
and, for a staff reader, `proposedByName` / `proposedByEmail` / `proposedOn` (only when `proposerRecorded`), `canAccept`
and `acceptBlockedReason` (on hold / the proposed start has passed / no length to keep / the window would end beyond the range every window is held to, in the words of the refusal); for
an external reader `proposedByViewer` and no names. **A stored time that nobody is recorded as having proposed** (a date a
WSO2 user wrote in the previous system, an old one, one whose contact has left the project -- see **Who proposed it**)
reads, for staff, `answer: pending` with `proposerRecorded: false`, `canAccept: false` and `acceptBlockedReason` the
refusal's own words ("nobody is recorded as having proposed this time ..."), and the pages say the proposer is not
recorded; **for a customer it reads `answer: "unanswered"` (history) with nothing that says a time waits** -- no customer
is told WSO2 is deciding on a time they did not propose. The planned window of a pending proposal is still what WSO2
planned: nothing shows an unaccepted time as the plan. The proposal facts are read under the system identity: the caller was already shown the change by the visibility-gated
read, and what comes out is a handful of derived facts, never a row. `legalNextStates` is unchanged for every state.

**Who proposed it** (`resolveProposer` for the acts, `readProposer` for the read;
`TestChangeRequestProposalIntegration_AcceptNeedsARecordedProposer`, `..._AStoredTimeNobodyProposedIsNoProposalToAnswer`,
`..._AStoredTimeNobodyProposedInEveryShape`, `..._AGenuineProposalStaysRecordedAfterAnyStaffWrite`,
`..._TheProposerIsTheRecordNotTheLastWriter`, `..._TheRecordNamesTheProposerOfTheStoredTimeOnly`,
`..._ALegacyProposalIsReadByItsLastWriter`, `..._AWriteKeepsALegacyProposer`, `..._APlainRescheduleVoidsTheRecord`,
`..._ACustomerCannotClaimAStoredTimeByWritingItAgain`, `..._NoStatementReadsACommentToNameAProposer`,
`..._ProposerMigrationIsSafeToRunAgain`, `..._KeepLegacyProposerMigrationIsSafeToRunAgain`,
`..._TheRecordedUserIsAForeignKeyClearedOnDelete`, the predicate matrix rows
M1a-M10e, and the database-free
`change_request_proposer_test.go`). The predicate says a time is stored and unanswered; it
cannot say who wrote it, and the previous system lets WSO2 users write the same column. **The proposal records its proposer**
(migration `0353_change_request_customer_proposer.sql`): three columns on `change_request`, written by `proposeCustomerTime` in
the same UPDATE that writes `customer_updated_on`:

* `customer_proposed_by_user_id` -- the proposing contact's `"user"` id (`REFERENCES "user"(id) ON DELETE SET NULL`, pinned
  from the catalog by `..._TheRecordedUserIsAForeignKeyClearedOnDelete`);
* `customer_proposed_for` -- the proposed start the record is about;
* `customer_proposed_on` -- when it was proposed (`now()` of the proposal's transaction).

A waiting time is a customer's **proposal** -- answerable by WSO2 -- only when the record names a contact, is **about the stored
time itself** (`customer_proposed_for = customer_updated_on`, the same instant) and that contact is **now a registered
PORTAL_USER contact of the change's current project** (the test of the customer's own answer, `callerIsRegisteredPortalContact`,
by the contact's `"user".email`; a contact who has since left the project is not one). No other staff act writes the record
(a work note, an additional comment, the hold on and off, a whole-form resend -- in Customer Approval the approved-content
lock refuses any field that would change, an assignee included; an Accept or a `DISAGREE` leaves it as history), except the
two that start a new round, which **void** it: they clear who and when and set `customer_proposed_for` to the stored time, so a time left over from an
earlier round reads "not recorded" rather than as the old proposer's, and is not read by the legacy rule either.

* **Entering Customer Approval**: the 0249 trigger `change_request_void_customer_proposer` (`BEFORE UPDATE OF state`, fires when
  `state` becomes `CUSTOMER_APPROVAL` from anything else). A change re-enters Customer Approval when an old-flow Re-schedule still
  in flight finishes through the CAB (`TestChangeRequestFlowIntegration_StaleApprovals_OldFlowRescheduleStillFinishesThroughTheCAB`),
  or through another writer (a manual fix, an import); the trigger covers both.
* **A plain Re-schedule** (`{state: "authorize"}` with a new window while no proposal waits, so nothing is answered): it asks the
  customers again without the state moving, so the trigger does not fire, and `patchChangeRequestTx` voids the record in its own
  UPDATE of `change_request` (`..._APlainRescheduleVoidsTheRecord`). Without it a record that did not count at the Re-schedule
  (its contact had left the project, or another approval was being asked) would count again later, and Accept would apply the
  earlier round's time over the window the customers were asked about. A counter-proposal or a decline keeps the record.

A stored time that another writer moved off its record names nobody: the 0249 trigger (`BEFORE UPDATE OF state, customer_updated_on`)
voids the record the same way when `customer_updated_on` changes to anything but the time the same UPDATE records, so the time
moving back later does not name the contact again (a proposal writes the record for the time it stores and is left alone; a row
with no record keeps the legacy rule). A record whose user is gone names nobody too. **No comment, audit, outbox or other log row is read** by the acts or the read model to name a
proposer (the notice drainer's only input is the outbox row, whose snapshot carries the 0249 record itself; see Notices below), because those rows
record what the system did and are no reference for a business rule such as whether Accept is allowed. The comment that trigger
0053 writes on a parent record for each proposal is still written (above) and is never read;
`TestProposalFile_NoSQLReadsTheCommentTable` (every SQL literal of the proposal file) and the statement-tracing integration test
fail if a query of the proposer path reads the comment table. The tracing test runs a record that counts, the same after a staff
work note, a legacy row, and a record whose contact has left the project under a parent record whose comment names that contact
(the record path naming nobody); the re-entry and contact-left cases are also run under such a parent record and read "not
recorded".

**Legacy: a time stored before 0249** (`customer_proposed_for` NULL -- a proposal made before the deploy and still waiting, or a
date the previous system wrote; and also a time another writer, such as a manual fix or an import, stores later on a change that
has had no proposal since it entered Customer Approval: entering it with no time stored leaves the column NULL, and so does a plain
Re-schedule that voids an empty one) has no record, and for it alone the rule that held until 0249 still holds: the proposer is **the
last writer of the change** (`work_item.updated_by`, read before the act's own write) when that writer is a registered PORTAL_USER
contact of the project. So a migrated date reads "not recorded" exactly as before (its last writer is the sync's stamp or a WSO2
user), and a pre-0249 proposal stays acceptable whoever writes to the change after it: **migration 0250** records it in the
write that would have replaced its proposer (`..._ALegacyProposalIsReadByItsLastWriter`, `..._AWriteKeepsALegacyProposer`).
Its trigger, `work_item_keep_legacy_customer_proposer` (`AFTER UPDATE OF updated_by ON work_item`, change requests only, when the
writer changes), writes the record the proposal would have written -- the replaced writer's `"user"` (earliest by `created_on`,
then `id`, as `readProposer` names them), the stored time, and `OLD.updated_on` (the time the read model already showed) -- when
the change is in Customer Approval with an unanswered, finite stored time that differs from the planned start and has no record,
and the replaced writer is a registered PORTAL_USER contact of the project with a `"user"` row (`callerIsRegisteredPortalContact`'s
join, in SQL).

It records nothing where the rule names nobody, and it freezes whatever the rule names at that moment, a wrong name included. Every
writer in this service stamps `work_item.updated_by` before it writes the stored time, so the rule's name is the proposer's. A
writer that changes `customer_updated_on` directly while a contact is the last writer (the sync, a manual fix, an import) can make
the rule name that contact for a time they did not propose; the old rule showed that until the next save, and the trigger keeps it.
Such writers must stamp `work_item.updated_by` first, and must update `work_item` before `change_request` in one transaction: a
writer that locks `change_request` first can deadlock with a staff save that the trigger turns into a `change_request` write (one
side is aborted, 40P01). It covers every writer from the moment it is applied (this build, GitHub, the sync, an older build still
running), which is why it is a trigger and not a one-time update. One gap while an older build runs: once a staff save has recorded
a waiting proposal, a later proposal the older build stores on the same change carries no record, is not about the recorded time,
and reads "nobody is recorded" (staff can propose a different time). Its write touches only the three record columns: the outbox
row it leaves is no turn for the notices (`TestPlanDate_KeepingALegacyProposerSendsNothing`) and the GitHub queue ignores it. It
runs as the writer, so a role that writes `work_item` rows of change requests needs SELECT on `"user"`, `project_contact`,
`project_contact_group`, `project_group_role` and `project_role`, and UPDATE on `change_request`: without them that role's writes
of a change request fail. Still lost: a legacy proposal whose writer was replaced before 0250 was applied, and one whose contact
has no `"user"` row (nothing to record them by). Deduplicating users can clear a record: deleting the earliest copy of a `"user"`
row sets the record's user to NULL (`ON DELETE SET NULL`), and the proposal then reads "nobody is recorded". The next proposal on
that change records itself. Apply migrations 0249 and 0250 before deploying the build that records proposers, and deploy it
straight after (the gap above): its detail read and the proposal name 0249's columns (the older build never does), and 0250 needs
0249 and refuses to run without it. Both set `lock_timeout` (5s, as 0207 does), so their waits for the locks on `change_request`
and `work_item` are bounded, and both are safe to run again (`CREATE OR REPLACE TRIGGER`, which takes no ACCESS EXCLUSIVE lock).
Migration 0263 builds the index on `customer_proposed_by_user_id` concurrently, in a file of its own.

**The trigger is temporary**: once the build that records proposers is deployed and nothing writes `customer_updated_on` directly
(the sync can, while it runs), nothing stores a time without a record, so the set it protects only shrinks. Drop it in a new
migration (`DROP TRIGGER IF EXISTS work_item_keep_legacy_customer_proposer ON work_item; DROP FUNCTION IF EXISTS
trg_work_item_keep_legacy_customer_proposer();`) once this reads 0 on every environment. Run it as a superuser, or after
`SELECT set_config('app.is_internal', 'true', false)`: `change_request` is FORCE ROW LEVEL SECURITY and otherwise reads 0. It
counts the rows the trigger would act on:

```sql
SELECT count(*)
  FROM change_request cr
  JOIN work_item wi ON wi.id = cr.id
 WHERE cr.state::text = 'CUSTOMER_APPROVAL'
   AND cr.customer_proposed_for IS NULL
   AND cr.customer_updated_on IS NOT NULL
   AND isfinite(cr.customer_updated_on)
   AND cr.customer_updated_date_confirmation IS NULL
   AND cr.customer_updated_on IS DISTINCT FROM cr.start_on
   AND EXISTS (SELECT 1 FROM "user" u
                WHERE LOWER(u.email) = LOWER(btrim(wi.updated_by, E' \t\n\r\f' || chr(11))))
   AND EXISTS (SELECT 1
                 FROM project_contact pc
                 JOIN project_contact_group pcg ON pcg.project_contact_id = pc.id
                 JOIN project_group_role pgr ON pgr.project_group_id = pcg.project_group_id
                 JOIN project_role pr ON pr.id = pgr.project_role_id
                WHERE pc.project_id = wi.project_id
                  AND LOWER(pc.email) = LOWER(btrim(wi.updated_by, E' \t\n\r\f' || chr(11)))
                  AND pc.state = 'REGISTERED'::project_contact_state_enum
                  AND pr.role = 'PORTAL_USER'::project_role_enum);
```

Until then it holds a second copy, in SQL, of the registered-contact test (`callerIsRegisteredPortalContact`): change the two
together. Its cost is a filter on the work item row for every other type, one primary-key lookup per change request whose last
writer changes and, when its time waits, a `"user"` lookup by email and the contact check.
*Which writes replace `work_item.updated_by`:*
`patchChangeRequestTx` stamps the caller on it unconditionally, so **every PATCH** does (a work note, an additional comment, the
hold, an assignee, a title; and a customer's answer or proposal, through `lockWorkItemKeepingWriter`, which is also Accept's first
statement), and so does whatever else writes the work item row directly (the sync loader, whose own stamp names nobody, as a blank
value does not). The approval decision route does not touch it, and **neither does a comment**: `CreateComment` / `CreateCaseComment` stamp `updated_by` only on case-like work items (see "Adding a comment to a case stamps its `updated_on`/`updated_by`"), never on a change request (`TestCommentUpdatedOnIntegration_OnlyCaseLikeWorkItemsAreStamped`). The acts that ANSWER a waiting time
stamp the staff member before they look, so for a legacy row they read the last writer **before their own write**:
`lockWorkItemKeepingWriter` (Accept, a customer's proposal) and `lockChangeRequestForPatch` (a staff `{state: "authorize"}`,
`changeRequestGateSnapshot.priorWriter`) hand it back as a `lastWriter` (whose `read` flag tells "the column held nobody" from
"it was never looked at": the latter is a refusal of the caller's bug, never a quiet "nobody", and `resolveProposer` refuses it
before any statement whatever the row turns out to be). That stamp is itself a write that replaces the last writer, so migration
0250's trigger records them first when the rule names them, and the act then reads the record; the kept writer decides only when
nothing was recorded (the stamp did not change the writer, the rule names nobody, or the contact has no `"user"` row). That
plumbing exists for the legacy rule only.

**What "not recorded" costs now.** A customer's own proposal is no longer lost to a staff save: after a work note, the hold on
and off, a whole-form resend, or a write to the work item by another writer (an assignee set by an integration, say) it
still reads `proposerRecorded: true` and `canAccept: true`, the read model names the contact and when, and Accept applies it (`..._AGenuineProposalStaysRecordedAfterAnyStaffWrite`). "Not
recorded" is left for a time that no current contact of the project is recorded as having proposed in this round: one someone at
WSO2 wrote in the previous system, one left over
from an earlier cycle (voided on re-entry or by a plain Re-schedule), one whose contact has left the project, one another writer moved off its record, the
sync's own writes, and a legacy proposal whose proposer a later write replaced before migration 0250 was applied (or whose
contact has no user record). For those, Accept is refused (409
`change_request_proposer_not_recorded`, `canAccept: false`: no staff action stands in for the customer's consent), a customer is
never told it waits for WSO2 (`answer: unanswered`), a Re-schedule over it is a plain Re-schedule that never writes `DISAGREE`
against it, a request with no window is a 400 ("there is no proposal to decline"), and **Propose a different time** asks the
customers again, who then approve that time. The customer can also propose a different start, which records them afresh (the
stored time itself is refused to them: "that time is already stored ... although nobody is recorded as having proposed it").

**Writes.** Proposals and WSO2's answers are PostgreSQL-only. While the sync runs it can rewrite `customer_updated_on`, the confirmation, `state`, `start_on` and `end_on` on its next pass. Notices (`CR_NOTICES_ENABLED`, off by
default): the existing `planDateNotice` turns apply unchanged and no notice kind or table was added -- a proposal tells
the "Devops Approval" team (a team nobody belongs to in this database has no recipient: the banner and the Awaiting chip are
the signal). That notice's actor -- the name it carries, and the test that suppresses it for a wso2.com address -- is
**the contact the proposal recorded**, read from the proposal's own outbox row:
when its snapshot carries a non-empty `customer_proposed_by_user_id` whose `customer_proposed_for` is `customer_updated_on`
itself (compared as instants), `crPlanDateActor` names that user with `CRNoticeRepository.UserActor`, by the rule `Details` names
a last writer by (last name first; WSO2 when their email, else user name, is a wso2.com address). What it reads there is the
0249 record itself, as the proposal's UPDATE wrote it: the outbox is the drainer's only input, and the acts and the read model
still never read the outbox (**Who proposed it**). So a staff save between a
proposal and the drain neither suppresses the notice nor names the staff member (`TestPlanDate_TheRecordedProposerIsTheActorWhoeverWroteLast`,
`TestChangeRequestProposalIntegration_TheProposalNoticeNamesTheRecordedProposer`). Only a row with no such record -- a date
written before 0249, a date another writer moved off its record, a record the 0249 trigger voided -- still takes its actor from
`work_item.updated_by` read when the outbox is drained, the KNOWN GAP `crPlanDateActor` keeps for those
(`TestPlanDate_AStaleRecordFallsBackToTheLastWriter`, `TestPlanDate_NoRecordFallsBackToTheLastWriter`). Accept tells the designated customers "accepted the plan start date"; **a different time and a Decline are the
same turn**: both write `customer_updated_date_confirmation = DISAGREE`, which is the previous system's own Disagree, so both send the
designated customers the one Disagree notice ("Reject the proposed plan start date" / "WSO2 Team request to change the plan
start date"). That mail carries no time of the conversation at all: the new window of a different time is NOT in it (the
customer reads it on the change request) and a Decline's mail does not say that the plan stands (it reads as the
original's "request to change", exactly as the previous system's does); the customer finds out which on the change request, where
`customerProposal.answer` is `disagreed` and the planned window shows what it is. A plain Re-schedule (no proposal waiting,
so no answer written) sends none. Pinned by `TestPlanDate_ADeclineSendsTheSameNoticeAsADifferentTime` (the two row changes
send byte-identical notices, none carrying a date) and, on real outbox rows, by
`TestChangeRequestProposalIntegration_OutboxRowsCarryTheTurnsOfTheNotices` (its decline leg).

**No additional entries.** The only rows the feature writes are the ones above: `TestChangeRequestProposalIntegration_NoExtraRows`
counts EVERY table around each act -- a proposal adds the `event_outbox` row of any change_request update, the 0053 comment under
a parent (and its GitHub queue row when linked); Accept the outbox row (+ the queue row when linked); a different time / a
Re-schedule the outbox row and the one customer stage with one row per contact; a decline the outbox row; a refused act nothing.
On a legacy row (no record, the proposing contact as the last writer) the first write by anybody else also leaves the
`event_outbox` row of migration 0250's record (the three record columns only, no notice; `..._AWriteKeepsALegacyProposer`).
On a migrated change in Customer Approval whose customer stage the previous system wrote (unlabeled, the customer group), the customer's
first act still gives it the one labelled stage plus one `REQUESTED` row per registered contact (the existing behaviour of
every customer act on such a row, `change_request_synced_stages_integration_test.go`); Accept then leaves the previous system's
`REQUESTED` rows alone (an unlabeled stage is of unknown kind and never cancelled by a guess).

**After Accept the flag stays false, and every reader says so.** A change scheduled by Accept carries
`hasCustomerApproved: false` (no staff action records the customer's approval), `confirmCustomerUpdatedDate: "agree"`
and `customerProposal.answer: "agreed"`. No gate reads the flag after Customer Approval, but every page that PRINTS it
would have shown a misleading plain "No", so each reads "Proposed time accepted" when the answer is agreed and the flag
false: the CSM webapp (Overview cell, PDF row), the CSM microapp (Approval card), the customer webapp (stepper, window
card) and the customer microapp (`ChangeDetailPage`, `ProgressTimeline`). NOT changed, on purpose: the legacy Ballerina
customer-portal backend's mapping (`apps/customer-portal/backend/utils.bal`, `hasCustomerApproved:
response.hasCustomerApproved`), which passes the flag through as the previous system keeps it and has no `customerProposal` to
read; backend-v2 is the backend this work targets.

**Decisions** (the user's, recorded): the mechanism is the previous system's own (not Authorize); the 0053 comment per customer
proposal is accepted; a proposal is a START with the planned length kept; Decline is offered; a plain Re-schedule sends no
notice and keeps the wire name `authorize`; a Re-schedule or a counter-proposal is refused when nobody can be asked; the dead CAB-
after-Re-schedule code is deleted but the cascade stays for old-flow proposals in flight; a state-less edit of the planned window
in Customer Approval stays as it is (not refused). Tests: `change_request_proposal_integration_test.go` (matrix, Accept, counter,
decline, repeated cycles, NoExtraRows, races, RLS comment, migrated shape, refusals), `change_request_service_proposal_test.go`.
