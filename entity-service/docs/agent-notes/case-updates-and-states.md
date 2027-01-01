# Case updates and states

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Who may de-escalate a case: team leads and the `case_deescalator` role

De-escalating is allowed for the leads of the case's own ABT team (`team_member` role `lead` on
`account.cre_team_id`, `teamLeads` on `GET /cases/{id}/escalations`) **and** for anyone an admin named: holders of
the stored role `case_deescalator` (no migration seeds it: the first admin grant creates the role row, by name), returned as `deescalators` (active internal users only) on the
same response, so the portal decides from one read. A CSM admin manages the list through
`GET /case-escalation-access/deescalators` and `PUT`/`DELETE /case-escalation-access/deescalators/{userId}`
(`CaseEscalationAccessService`): all three are gated on the caller's client id (`CSM_PORTAL_BACKEND_CLIENT_ID`) plus a
forwarded signed-in person, exactly as portal banners are (`requireCSMPortalBackendCaller`), not on `AUTH_ADMIN_ROLES` or the
stored `admin` role: csm-portal-backend's `PermAdmin` gate on these routes is the one admin check, so a second,
separately-configured role list here cannot disagree with it (it did: a real admin got a 403 from an unset copy). Any other
caller is refused. A grant needs an active internal user; both changes are idempotent and audited; a deactivated person
(`is_active = FALSE`) is refused even through the portal backend. A holder who stops being active internal staff is listed as `active: false` (so
it can be removed) and is left out of `deescalators`. Escalating is unchanged (any internal engineer).
entity-service does not enforce de-escalation itself, as before: csm-portal-backend decides from this response.

## Approval requests (banners and announcements)

Migration `0337` adds `approval_request` (generic: `entity_type` text, `entity_id`, status `pending` / `approved` / `rejected` / `cancelled`, `approved_by`, `rejected_by`, `decision_note`, a `content_hash` that is never returned). One pending row per entity (partial unique index). Requirements: `docs/requirements/approvals.md`. Code: `repository/approval_request_repo.go`, `service/approval_request_service.go`, `handler/approval_request_handler.go`, `events/approval.go`.

- **Who may approve is csm-portal-backend's check** (`PermApproveRequest`: the `approver` role or admin), exactly as banners and the de-escalators: every route accepts only that backend's client id plus a forwarded signed-in person (`requireCSMPortalBackendPerson`), never `AUTH_ADMIN_ROLES` here. **The second-person rule lives here**, in `decideApprovalTx`, on the row under its lock: the requester can neither approve nor reject their own request (403 `approval_self_decision`), only the requester cancels (403 `approval_requester_only`).
- **Banners are gated in `portalBannerRepo.Update`, in its transaction**: saving `published` needs an approved request whose `content_hash` equals `domain.BannerContentHash` of the content being saved (HTML after `StampBannerID`, both switches, start, end; never order or status), else 409 `approval_required`. A create as `published` is refused in the service (a new banner has no approval). A save that changes the content cancels the pending request. Approving re-reads the banner under its lock and refuses when it changed (409 `approval_content_changed`). `GET /portal-banners/manage` carries each banner's latest request as `approval` (`stale` is computed from the hash, never stored).
- **Announcements keep their own state machine**; the approval request follows it in the same transaction: submit opens the request, approve (`POST /announcement-requests/{id}/approve` or the generic route) approves both, a reject or cancel sends the announcement back to draft, an edit of a pending announcement cancels the request. The announcement's author and submitter can never approve it. An announcement submitted before `0337` has no request: approving it creates one and approves it.
- **Lock order is entity row first, then the request row** (banner save, announcement submit/edit and `decideApprovalTx` all follow it); reverse it and a decision and a save can deadlock.
- **Events** `approval.requested` (to the approvers in the submit/create body's `notifyEmails`, which csm-portal-backend resolves from the `approver` role; cleaned by `cleanApprovalRecipients`) and `approval.decided` (to the requester) go on the shared `EVENT_HUB_TOPIC` via `approvalNotifier`. A nil publisher or a failed publish never fails the call. Both events carry `createdBy` (the banner's or announcement's author, read through `approvalCreatorEmail`), which the email shows and copies. `approval.requested` also carries what the email links to and, for an announcement, `audience` (who it is sent to, shown as an "Audience" row; `DescribeAnnouncementAudience`) and, for specific projects, `projects`/`projectsMore` (key and id of each, linked in a "Projects" row): `sampleCaseId` and `sampleProjectId` (an announcement's dry-run case and its project, from `ApprovalAnnouncementPreview`; the project is read as the system because a case is behind row-level security, and left out when that fails) or `visibleInCustomerPortal`/`visibleInCsmPortal` (a banner), read through `approvalPreviewForEmail`; a failed read only leaves the links out. csm-notification-service decodes both strictly: keep `events/approval.go` identical to its copy, and deploy it first.

## Customer-reply state transition

`case_service.go`'s `createCaseCommentAs` (behind `CreateCaseComment`,
`CreateInternalCaseComment` and the M2M `CreateCaseCommentAs`, so every
client — customer webapp, microapp — gets it) calls its own
`applyCustomerReplyStateTransition` last, after every other side effect of
the comment. It is a port of ServiceNow's rule:

- only a customer-visible comment (`type: comment`); a work note never
  triggers it;
- only when the record is currently `Awaiting Info` or `Solution Proposed`
  — exactly those two; `Open`/`Work In Progress`/`Reopened` are left alone,
  `Waiting on WSO2` is a no-op, and `Closed` stays closed (reopening is the
  customer's explicit action);
- only when the comment's author is a customer. This service does not look
  the author up: the caller's resolved `AccessScope` already says so
  (`isCustomerCommentAuthor`). An **external caller** — the scope is neither
  `Unrestricted` nor `HasInternalAccess`, the same predicate as
  `repository.IsExternalCaller` and the exact complement of the "internal
  caller" `UpdateCase`'s resolution-fields requirement uses — is a registered
  portal contact posting through the customer portal, so a customer. WSO2
  staff, a mixed identity that still has internal access, the system
  identity and an M2M client never trigger it. No role list is
  consulted on this path, although the Postgres user
  record carries roles (`UserRepository.GetUserRoles`): a resolved identity
  leaves it nothing to decide, and when no identity can be resolved the move
  could not be made anyway (`GetCaseByID` and every `Scoped` repository
  write refuse to run without one), so a role fallback would be dead code —
  an unresolvable scope simply answers "not confirmed";
- the move is the service's own `UpdateCase` with `State: waiting_on_wso2`,
  called **in-process** on the customer's own request context after the
  comment is committed — so the `work_item_activity` lifecycle entry
  (`State: Awaiting Info -> Waiting on WSO2`, `user_email` = the customer),
  `case.status_changed` (after `case.comment_added`) and
  `SLAEngineService.ApplyCaseStateEffects`
  all happen exactly as for a manual `PATCH`, with no logic of the rule's own.
  A failed read or move is logged at ERROR with the case id and never fails
  the comment, which is already written.
- **One rule, no type-specific logic.** It never reads the record's type: a
  case and a service request go through the identical path, and
  `CaseRepository.UpdateCase` lands the write on the extension row that
  exists (`caseLikeRowTypeColumn`), so a work item whose `work_item.type`
  disagrees with its row moves too.

**KNOWN GAP**: the
rule's own `GetCaseByID` and `UpdateCase`'s write (its own `GetCaseByID`
only decides whether to publish/record the change; the `UPDATE` is
unconditional) are not atomic, so a record moved to another state in that
window is still set to `Waiting on WSO2`. Postgres could close it with a
conditional `UPDATE`, but that lives on the `UpdateCase` path this rule
deliberately reuses unchanged; flagged, not half-closed.

`UpdateCase` skips the state write's follow-ups when `before.State` already equals the
requested state (like its sibling activity-log and `case.status_changed` blocks), so two
near-simultaneous customer replies do not produce a self-transition.

Tests: `case_service_customer_reply_test.go` (the recording repository: a
CASE and a SERVICE_REQUEST in the same table, every state, work note, staff /
mixed / M2M callers, unresolved identity, a failed move logged with the
comment still succeeding, and the SLA effect) and
`case_service_customer_reply_integration_test.go` (the real service and
repositories over `ENTITY_TEST_DATABASE_URL`, run as the superuser and as
`csm_app`: both record types from both states move with the lifecycle entry,
a `work_item.type`/row mismatch moves, Open/Closed/already-waiting stay, a
staff comment and a customer's work note change nothing).

### A relayed GitHub comment moves an Awaiting Info case

A customer-visible comment whose text starts with the GitHub relay header
(`@user (GitHub Comment) https://github.com/...`, the link optionally in
brackets; `IsGithubRelayedComment`) moves its case from **Awaiting Info** to
**Waiting on WSO2**, whoever posted it. Only Awaiting Info: Solution Proposed
is left alone. It runs from two places: `createCaseCommentAs` (in place of the
customer check above) and `githubSyncService.handleComment`, which writes the
comment through the mutation repository and so never reaches the case
service (wired with `WithGithubCaseStates` in `routes.go`). Both call
`caseService.MoveAwaitingInfoToWaitingOnWSO2`, which reads and moves the case
under the system identity through the ordinary `UpdateCase`, so the
activity entry, `case.status_changed` and SLA effects
happen as for a manual move. With a user token the move is that user's;
without one (the webhook relay) the context carries `withSystemActor` ("System
user"), so the activity entry is still written. Unlike `withAutoclosureActor`
it grants no transition. When the move does not happen the customer-reply rule
still runs. Best effort: a failure is logged and never fails
the comment. A GitHub comment that reaches Postgres only through the
ServiceNow sync does not pass through here. Tests:
`github_comment_state_test.go`.

## Case state-transition legality (`case_state_transitions.go`)

Until this was added, `caseService.UpdateCase`'s only check on a requested `state` was
`validCaseState[*req.State]` -- is the value a real enum member -- never whether moving to it from
the case's current state was a legal move for the caller's own tier. A customer-facing BFF
forwarding a caller's own `stateKey` unchecked could move any case to any state (confirmed live:
`apps/customer-portal/backend` did exactly this before its own BFF-level fix landed first).
`caseStateTransitionsExternal`/`caseStateTransitionsInternal` port ServiceNow's
`ALLOWED_STATE_TRANSITIONS`/`SUPERUSER_STATE_TRANSITIONS` scoped-app tables directly.

- **Two tables, selected by caller tier** -- `isInternalCaller` (`scope.Unrestricted ||
  scope.HasInternalAccess`, the exact same two-flag test the resolutionCode/cause/closeNotes
  requirement just below already uses, resolved once and shared between both checks rather than
  calling `ResolveScope` twice per request): `caseStateTransitionsInternal` for WSO2 staff,
  `caseStateTransitionsExternal` for everyone else. A caller's own portal (CSM vs. customer) is
  irrelevant here -- entity-service decides by access scope, not by which BFF forwarded the
  request, which is also why `apps/customer-portal/backend`'s own transition guard has to carve
  staff out for itself (it applies the customer table unconditionally to every caller of its own
  endpoint, since it has no equivalent scope check) rather than relying on this being enforced
  twice consistently.
- **`reopened -> work_in_progress` (internal table) is this codebase's own addition, not in the
  legacy `SUPERUSER_STATE_TRANSITIONS` table at all** -- confirmed intentional rather than a
  porting gap: an agent treats a reopened case like a fresh open one and picks it back up into
  active work. `apps/csm-portal/backend`'s own `state.go` already carries this same addition.
- **A no-op re-PATCH (requested state equals the current one) is never treated as an illegal
  transition** -- neither table lists a state as its own legal next state, but setting a case to
  the state it's already in isn't a transition at all, just confirms the status quo; it's handled a
  few lines below as "no genuine change, don't publish or log it either."
- **A `before` fetch failure (or a case with no `State` of its own type) fails closed** -- "unable
  to verify the case's current state" rather than silently allowing an unverified transition
  through. This mirrors the conservative-on-failure posture the resolutionCode/cause/closeNotes
  requirement already established for the same kind of lookup failure.
- The refusal carries a machine-readable `case_invalid_state_transition` error code (the same
  `apierror.ValidationError.Code` convention change requests use -- see "Error types"), alongside a
  message naming both the current and requested state.

**Admin reopen of a closed case (`UpdateCaseRequest.AdminReopen`/`ReopenReason`)** is the one
caller-specific bypass of both tables above: neither table has an entry for `CaseStateClosed` (it
is otherwise terminal for every caller, same as a plain state value with no entry at all), so
`apps/csm-portal/backend`'s `CaseHandler.PatchCase` sets `AdminReopen: true` itself -- never
forwarded verbatim from a client's own request body, see `sanitizeAdminReopenAttrs` in that
component's `state.go` -- once its own `PermAdmin` check passes and the case's current state is
genuinely closed. `isValidCaseStateTransition`'s caller in `case_service.go` additionally requires
`isInternalCaller` AND that the caller's own client id is the configured CSM portal backend's
(`CaseService.csmPortalClientID`, the same identity `mayListDeletedAttachments` already trusts for
an equivalent admin-only override) -- `isInternalCaller` alone only separates WSO2 staff from an
external/customer caller, not an admin from any other internal caller, so without the client-id
check any internal user (direct M2M, or their own token resolved straight from `x-user-id-token`,
neither of which goes through the portal's `PermAdmin` gate at all) could set `AdminReopen`
themselves and reopen a closed case -- a real gap caught in review before merge. The same flag also skips
the SLA-engine (`ApplyCaseStateEffects`) and `case.status_changed` publish side effects a
reopen-from-closed must not trigger -- a closed case has no open clocks left to resume, and
watchers must not get an email for this. `ReopenReason` (optional free text, only meaningful
alongside `AdminReopen`) is persisted to `"case".reopen_reason` (migration 0292) but deliberately
never selected back by any read query -- write-only by design, not shown in any UI or API response.

## PATCH /cases/{id}: assignee, acknowledge, parent, and the combinable field bundle

`UpdateCase`'s field-combination contract: `work_item.assigned_to_id` (migration 0039) and
`work_item.acknowledged_by_user_id` (migration 0021) are real, direct columns, already read
elsewhere (`assignedUserId` search filter, `GetCaseByID`'s own `AssignedEngineer`), so "Assign to
me" and acknowledge are plain writes. The contract was ported from the old ServiceNow service's
`UpdateCase` (`exclusiveCount`/`combinableCount`):
- **Exclusive** (at most one per request, and none may be combined with
  anything else, including each other): `state`/`severity`/`workState` (one
  of the three), `watchList`, `assigneeEmail`, `parentId`, `acknowledge`.
  `parentId` joins this group for the first time here -- it was previously
  rejected outright; `work_item.parent_id` (migration 0039) is the same
  self-reference `GetCaseByID`'s own `ParentCase` already reads the other
  direction, so `updateCaseParent`/`CaseRepository.UpdateCaseParent` wire it
  up the same way `updateCaseAssignee` does.
- **Combinable** (any subset, freely combined with each other, never with
  the exclusive group): `subject`, `description`, `deploymentId`,
  `deployedProductId`, `bestCaseFixEta`/`mostLikelyFixEta`/`worstCaseFixEta`,
  `relatedCaseId`, `autocloseHoldUntil`, `workaroundProvided` -- all newly wired up via
  `updateCaseFields`/`CaseRepository.UpdateCaseFields`, one dynamic
  `UPDATE ... SET` per table (`work_item` for most of these,
  `"case"` for `relatedCaseId` alone) built from exactly the non-nil pointers
  `req` carries. `UpdatedCase` only has an echo slot for the fix-ETA trio
  (see each field's own doc comment, "Present only when the update set X");
  every other field in this bundle returns only `{id, updatedOn, updatedBy}` -- the caller
  re-reads via `GetCaseByID` to see the new value.
- **Closing a plain `case`** (state `closed` or `solution_proposed`) requires `resolutionCode`, `cause` and non-blank
  `closeNotes` from an internal caller and refuses any of them from an external caller, before anything is written
  (`case_service.go`; the auto-closure job sends all three). Other case-like types are not required to send them, and
  neither is a request for the state the case is already in.
- **Closing a plain `case`** (state `closed` or `solution_proposed`) requires `resolutionCode`, `cause` and non-blank
  `closeNotes` from an internal caller and refuses any of them from an external caller, before anything is written
  (`case_service.go`; the auto-closure job sends all three). Other case-like types are not required to send them, and
  neither is a request for the state the case is already in. **When closing (`closed` only), WSO2 staff who are a registered
  project contact of the case's project and call through the customer portal (`scope.ViaCustomerPortal`,
  `scope.ContactProjectIDs`) are treated as the customer:** the customer's transitions, none of the three fields. Staff
  who are not a contact of that project are refused a close with a 403 (they close from the CSM portal). Moving to
  `solution_proposed` follows the staff rules for everyone, a registered contact included, so the three fields are required.
- **`resolutionCode`/`cause`/`closeNotes` are deliberately NOT in either
  group above.** They are only allowed
  alongside a `state` transition, and only to `closed` or
  `solution_proposed`  -- so they ride inside the
  existing `state`/`severity`/`workState` branch's own `"case"` `UPDATE`
  (`updateCaseQuery`'s new `$5`/`$6`/`$7`), gated by the identical
  restriction, rather than living in the free-standing combinable bundle.
  `closeNotes` uses `COALESCE($7, close_notes)` rather than the other five
  columns' `''`-sentinel trick, since `""` is itself a meaningful value to
  write there (clearing existing notes), unlike an enum column where `''` is
  never valid anyway.
- **`issueType`/`engagementType`/`engagementPaymentType`/`catalogId`/
  `catalogItemId`/`variables` stay rejected**, because
  they are only accepted when `type` is also provided (a
  full type transfer): `"engagementType, engagementPaymentType, issueType,
  catalogId, catalogItemId, and variables are only allowed when type is also
  provided"`. Those companions ride only with a type transfer, which now has
  its own path (see "Case type transfer" below); sent without `type`, or to a
  build where that path is not wired, they are still refused. `addPublicComment`/`product`/
  `publicTicket` (the "Share Fix ETA" comment-posting side effect) remain
  rejected too. `autocloseHoldUntil` is **not** in this list: it was, on the
  belief that no column backed it, but every case-like extension table has
  `autoclosure_step`/`autoclosure_state_on` -- see "Auto-closure hold" below.

**A real pre-existing read-side bug found while building the write side**:
`GetCaseByID` cast `"case".resolution_code` straight into
`domain.CaseResolutionCode` with no translation at all
(`domain.CaseResolutionCode(*resolutionCode)`), but three of the sixteen
`case_resolution_code_enum` labels don't match their domain constant by
identity -- `CONSIDERED_FOR_ROADMAP_ALT`/`SOLVED_WORKAROUND_PROVIDED_ALT`
are ServiceNow's own duplicate picklist entries for a concept the Postgres
enum only has one canonical label for, and
`AbruptlyClosedDueToNonResponsiveness` is missing the enum's own
`_THROUGH_AUTO_CLOSURE` suffix. Every case resolved with that last code
rendered a `resolutionCode` value no `domain.CaseResolutionCode` constant
declares. `caseResolutionCodeToEnum`/`caseResolutionCodeFromEnum`
(`case_repo.go`, next to `caseSeverityToEnum`'s own identical-shaped fix)
hold the mapping both directions now, same "flag the mismatch explicitly
rather than guess" precedent as severity's own S0..S4 mapping.

**`resolutionCode`/`cause`/`closeNotes`'s state-gating check runs before
the branch dispatch, not after.** The same CodeRabbit review caught that
neither `exclusiveCount` nor `combinableCount` counts these three fields at
all, so a request like `{assigneeEmail, resolutionCode}` or `{subject,
closeNotes}` used to sail past the mutual-exclusion check, get dispatched
to `updateCaseAssignee`/`updateCaseFields`, and return 200 with the
resolution fields silently ignored -- never validated, never written. The
check now runs immediately after the `exclusiveCount`/`combinableCount`
validation and before any branch (`WatchList`/`AssigneeEmail`/`ParentID`/
`Acknowledge`/the combinable bundle) gets a chance to return early.

## Case type transfer (`PATCH /cases/{id}` with `type`)

The CSM portal's "Change case type" sends `{type, ...companions}`. Code:
`case_type_transfer_service.go` (`caseService.transferCaseType`, wired by
`service.WithCaseTypeTransfer` in `routes.go`) and
`repository/case_type_transfer_repo.go` (`TransferCaseType`). Without the wiring,
`caseService.UpdateCase` refuses any `type`.

- **Internal callers only** (`RequireInternalCaller`, 403 otherwise). There is no
  role layer here, and a customer's session must
  not be able to re-type a case through whatever PATCH the customer portal forwards.
- **One transaction.** The Postgres statements run in a single transaction; a failure (a
  missing row, a constraint) rolls all of it back. The state of the new row is carried from the old one.
- **A write picks its extension table from the row that exists, not from `work_item.type`.**
  `work_item.type` and the extension row disagree on some synced rows (a `CASE` work item whose
  only row is a service request's, and the reverse -- see the data caveats under the search
  notes). Every read COALESCEs the state across all five tables and shows such a ticket, while
  `UpdateCase` used to pick its `UPDATE` target from `work_item.type` alone, update zero rows of
  the wrong table and answer 404 "case not found" for a service request the same caller had
  just read (confirmed on pre-prod). `UpdateCase`, `setAutocloseHoldTx` and `TransferCaseType`
  now resolve the type through `readCaseLikeType` (`caseLikeRowTypeColumn`: `"case"`, then the
  `caseLikeJoins` tables in the order the COALESCE reads them, falling back to `work_item.type`
  when there is no row at all, so an id with no case-like row is still a 404). A disagreement
  is logged at WARN with the work item id and never corrected: `work_item.type` is the sync's.
  For the transfer this is what makes it carry the state and delete the old row of such a
  ticket instead of leaving two rows (or dying on `service_request`'s primary key when the
  target is the type its row already has -- that is now the ordinary "already of type"
  refusal). `case_update_dispatch_integration_test.go` seeds both shapes.
- **What a transfer does to the rows.** `work_item.type` moves; the extension row of the
  old type is deleted and one of the new type inserted with what every case-like row has in
  common (state, work state, close notes, cause, resolution code, closed by/on, resolved on,
  auto-closure step/time). The four state enums share one label set and the four cause enums
  another, so the copy goes through text. What is type-specific is dropped or supplied: the
  severity and issue type of a `"case"`, the type and payment type of an engagement. The
  number, id, project, deployment, watchers, tags, comments, attachments and time cards live
  on `work_item` and stay. **Only the ticket being converted changes**: tickets that name it as
  their related case, its child cases, its change requests and the ticket it relates to are not
  converted and not touched. The related-case link needed a migration for that to hold:
  `"case".related_case_id` was a foreign key into `"case"` with `ON DELETE SET NULL` and was read
  through a `"case"` join, so replacing the converted ticket's `"case"` row would have cleared the
  link on every other ticket pointing at it (about 2.5% of cases carry one on staging).
  `0211_case_related_case_references_work_item.sql` points it at `work_item(id)` (same
  `ON DELETE SET NULL`; found by what it references, `NOT VALID` then validated, idempotent), the
  two case reads (`GetCaseByID`, the list search) read the related ticket straight from
  `work_item` (so it shows as an engagement once converted), and `UpdateCaseFields` checks that a
  `relatedCaseId` is a case-like ticket (the key now accepts any work item). Until 0211 is applied
  the transfer notices the old key (`pg_constraint`) and refuses a ticket others relate to, with a
  409 naming them; with 0211 it goes through. The converted
  ticket's OWN outgoing related link is not carried (an engagement has no column for it, as a
  native one never has).
- **Incident (S0-S3) and Query (S4) are both a `"case"`.** Postgres has no separate type;
  severity decides which one it is. Both directions are tested for both. S4 has
  two consequences: time cards (the same LOW/S4 line `UpdateCase` applies on a severity
  change: moving an S4 case out of `"case"`, or any case into S4, re-marks them via
  `recomputeTimeCardsBillable`, in a savepoint inside the transfer) and SLA clocks (moving
  INTO `"case"` calls `ReviseCaseClocks` with the new severity, a Query only gets the
  response clock; moving OUT calls it with no severity, which cancels the CSM clocks).
- **Validation** (`validateCaseTypeTransfer`): type
  aliases resolved first; nothing else rides along but the transfer's own companions;
  `case` needs severity AND issue type, `engagement` needs both engagement fields,
  `service_request` needs a catalog, a catalog item and at least one answer (the answers are
  not stored on plain Postgres, as on create), `security_report_analysis` takes none.
  `announcement` and the `hosting_*` types are never a source or a target; the same type is
  refused.
- **Attachments needed a migration.** `case_attachment.case_id` referenced `"case"(id)` with
  no cascade (the constraint is `case_attachment_case_id_fkey` where created by 0106 and
  `case_attachments_case_id_fkey` where renamed from the plural table), so an attachment
  pinned its `"case"` row and a case with one could not be moved: replacing the row was
  refused. Moving to Security Report Analysis needs an attachment, so every such transfer was
  affected. `0210_case_attachment_references_work_item.sql` points it at `work_item(id)`
  (found by what it references, `NOT VALID` then validated, idempotent). Until it is applied
  a transfer of a case with attachments answers a 409 and changes nothing. **Deploy the
  entity-service build first and apply the migrations after it**: the build is safe without them
  (0210: a case with attachments gets a 409; 0211: a ticket others relate to gets a 409), but 0210
  without the build leaves a window with no owner-type check, and 0211 without the build leaves
  the old build reading the link through `"case"`. The old key was
  also the only thing keeping an attachment off every other kind of work item (the announcement
  tables' row-level security relies on an announcement never owning one). That insert rule
  went with the old insert paths, which are gone (see "Attachment files held by the portal
  backends"): nothing writes `case_attachment` any more, so the rows that remain are only moved
  with their ticket.
- **After the commit, best-effort, never undoing it:** an activity entry ("Type: Case ->
  Engagement") and the SLA clocks above. **`case.type_changed` (`publishCaseTypeChanged`) now
  also publishes here, but only when `"case"` is the previous or the new type** (`result.Type ==
  "case"` or `result.PreviousType == "case"`) — a transfer between two non-`"case"` types (e.g.
  `service_request` straight to `engagement`) still publishes nothing, so
  `csm-notification-service`'s own `Engine.ReviseClocks` never hears about those. This stayed
  undocumented here after it was added; see that repo's own `CLAUDE.md`, "SLA breach-alerting
  engine", for what it's actually for — keeping a clock's Redis-held `CaseType`/`EngagementType`
  current after a transfer (confirmed live, not hypothetical: entity-service's clock
  re-evaluation has no `case_type` gate at creation time's own `slaClockEligibleCreateTypes`
  does, so a case's clock can survive a transfer into an engagement and keep running under
  stale metadata without this). A GitHub-linked service request still gets the one "record
  created" notice its insert trigger always sends.
- **`GetCaseByID` now returns `engagementType` too** (fixed; previously a known gap, not caused
  by the transfer itself) — it used to select only the list search's own `eng.type` and leave
  the detail read's `CaseView.EngagementType` nil, so anything keyed on it from the detail read
  (the Migration reminder wording of "Request update") saw nothing for native and transferred
  Migration tickets alike, even though the stored type and payment type were always correct.
  `GetCaseByID` now joins `eng.type::TEXT` the same way `SearchCases` already did and lower-cases
  it into `CaseView.EngagementType` identically (`"migration"`, not the raw `MIGRATION` enum
  label) — `customer-portal`'s backend-v2 already maps that lowercase value through its own
  `caseEngagementTypeRef` into a human `{id: "1", label: "Migration"}`, so no change was needed
  on that side, only here.
- Tests: `case_type_transfer_service_test.go` (validation rules, internal-only, SLA per
  direction), `case_type_transfer_repo_integration_test.go` (real Postgres as a non-superuser,
  run with `CASE_STATS_TEST_DSN`; every source type to every target, Incident and Query, carried
  columns, billable flag, attachments, rollback) and
  `case_type_transfer_production_integration_test.go` (another ticket's related link, linked
  change requests / child cases / watchers / tags / comments untouched, a ticket with thousands
  of comments and time cards, a transferred Migration ticket through its normal life).

## case_escalation/case_escalation_notification_list back EscalationService's SearchEscalations

The same migration batch added `case_escalation`/
`case_escalation_notification_list`, finally giving `EscalationService`
(and the case-scoped `CaseEscalationService` wrapper over it) something to
read on Postgres.
`escalation_repo.go`/`escalation_service.go` implement `SearchEscalations`
only; `CreateEscalation` stays a `ServiceUnavailableError` on Postgres,
since neither an escalation-level-transition rule (does `ESCALATE` always
mean "current level + 1", capped at `EL5`? is there a per-case-type
override?) nor a notification-recipient rule (watchers? the assigned
engineer? an account's own escalation contacts?) exists anywhere in this
schema to derive from -- guessing either would be inventing business logic,
not reading it off a table. `domain.ChoiceListItem.Label` for an escalation
level is set to the same plain `"0".."5"` id as `ID` (`case_escalation_level_enum`'s
`EL` prefix stripped) rather than a fabricated display string there is no real source for.

**Not yet verifiable against real data**: `case_escalation`/
`case_escalation_notification_list`'s migration hasn't actually been
applied to the staging database this was checked against (same gap as
`case_attachment`/`alert_incident_mapping`/`work_item_tag` -- see the
"Fixing wso2_id" section's own note on checking directly against the
database rather than trusting a migration file's presence in this repo).
The code matches the migration's schema definition exactly; it just
couldn't be exercised against live rows yet.

## Component Log Request log collection (`POST` / `DELETE /cases/{id}/log-collection`)

The CSM portal backend calls `POST` right after a Component Log Request (a service request
from that catalog item) is created, and `DELETE` when one it started is closed.
`LogCollectionService` (`internal/service/log_collection_service.go`) sends a GitHub
repository dispatch to `LOG_COLLECTION_REPO`: `request_logs` with the form answers, or
`purge_case` with the case id. The workflows there collect the logs, post the result on the
case as a work note, and delete the logs a grace period after the close.

The caller chooses nothing but the case and the answers:

- **Repository and event type** come from config and the route. The router has no fallback
  token: only a `GITHUB_REPO_TOKENS` entry for `LOG_COLLECTION_REPO` (or its owner) may send
  them, and `Config.Validate` refuses to start without one.
- **Requester** (`requested_by`, shown on the SRE team's Chat alert) is the signed-in user
  from the token, never the body. The body refuses unknown fields.
- **Caller**: internal, the CSM portal backend's client id, and a signed-in person, as
  `PortalBannerService` checks. The catalog item is not stored on a service request, so the
  backend's check at creation is the only one; other callers would bypass it.
- **Case**: `POST` needs an open service request created in the last 10 minutes (the backend
  retries for up to 2); `DELETE` needs the `component-log-request` tag the backend adds once
  collection starts. Otherwise 409. A tag lookup that fails reads as no tag (see
  `CaseView.Tags`), so that close's logs go at the end of the pipeline's retention instead.

A failed dispatch is a 503, which the backend retries. Tests:
`log_collection_service_test.go`, `log_collection_handler_test.go`, and
`TestConfig_Validate_LogCollectionRepo`.
