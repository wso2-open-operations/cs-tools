# Membership registration

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Membership registration (`POST /users/me/memberships/register`)

H-0 of the customer onboarding flow. A customer invited in the Customer Portal
gets a Salesforce Contact and a `Project_Contact__c` membership in state
INVITED; something has to mark that membership REGISTERED once the person
actually signs in. **ServiceNow owns that today** — its verification page
clears the contact's lockout flag on first sign-in. After cutover the Customer
Portal owns it, and the work lives here rather than in the portal, so the
portal never needs Salesforce write access of its own.

`POST /users/me/memberships/register` → **204, no body**, no request body either. The
caller is the Customer Portal acting on behalf of the signed-in user, so it
carries an end-user token and the caller is resolved exactly the way
`GET /users/me` resolves it: the `email` claim of the already-validated
`x-user-id-token` (`middleware.UserIDTokenFromContext` → `emailFromJWT`).
A missing header is a 401, an undecodable token a 400 — no new convention.

**Postgres-only and off by default.** `CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED` must
be exactly `"true"` (same parse as every other flag here); while it is off
`routes_users.go` does not register the route at all, so it 404s and nothing on this
path can reach Salesforce. It also needs what it depends on — a pool, the four
`SALES_ENTITY_*` vars, and `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED=true` for the
re-ingest — so with the ingest off this 404s too, rather than flipping
Salesforce with no matching database write.

**The no-op fast path is the point.** The portal calls this on *every* profile
load, and a membership is only ever INVITED once, so the overwhelmingly common
outcome is: one indexed read of `project_contact`, no rows, return. Nothing is
logged and Salesforce is never touched. Keep it that way — anything added to
this path runs on every profile load of every user.

`MembershipRegistrationRepository.InvitedMembershipsByEmail` (`membership_registration_repo.go`) is
that read: `project_contact` joined to `account_contact`, matched on
`LOWER(pc.email)` (the same join `access_repo.go`'s `RegisteredProjectIDs`
uses for the mirror-image state), state ∈ INVITED / RE-INVITED, returning
`project_contact.sf_id` (the membership) and `account_contact.sf_id` (the
Contact). A row missing either id is left out — it could not be flipped in
Salesforce anyway. Same `sf_id` schema prerequisite as the membership ingest
(csm-sync migration 0076).

**THE ORDER OF THE TWO SALESFORCE WRITES IS LOAD-BEARING — do not reorder
them.** Salesforce's `SN_T_Project_Contact` trigger recomputes every
membership's `State__c` from the Contact's "Locked Out [ Service Now ]" boolean
(`Contact.State__c`) on **every** save: locked out → INVITED, not locked out →
REGISTERED, unless the membership is DEACTIVATED. So per membership, in this
order:

1. `UpdateContactLockout(contactSfId, false)` — `PATCH /contacts/{id}`
   `{lockoutStatus: false}`, 200 with no body.
2. `UpdateProjectContactState(membershipSfId, "REGISTERED")` —
   `PATCH /project-contacts/{id}` `{state}`, 200 with the record
   sales-entity-service re-read from Salesforce (a failed re-read there is
   still a 200 with an **empty body**, which the client returns as a zero
   record and no error).

Doing it the other way round has the trigger overwrite REGISTERED back to
INVITED on the state write's own save — verified by hand. If step 1 fails,
step 2 is **skipped** for that membership: with the flag still set the state
write would be a no-op that looked like a success.

3. **Re-ingest**, so Postgres matches Salesforce before the request returns
   instead of whenever the ASB envelope for the same save arrives. This calls
   `SalesforceEventService.HandleEvent` — the very same entry point
   `POST /salesforce/events` is backed by — with the envelope Salesforce itself
   would have emitted (`{eventType: UPDATED, entity: "Project_Contact__c",
   referenceId: membershipSfId}`). That seam is deliberate: the mapping, the
   `ProjectMembershipRepository.Upsert`, the DATABASE step and the duplicate
   guard are then literally the same code, none of it reimplemented. The flip
   changed the record's `LastModifiedDate`, so the duplicate guard does not
   skip it. `routes.go` hands the membership-registration service the *same*
   membership-ingest-enabled `SalesforceEventService` value the Salesforce
   event handler holds.
4. **`REGISTRATION` = SUCCEEDED / FAILED** per membership via the existing
   `OnboardingStepRepository.Upsert`, actor `domain.SalesforceSyncActor`
   (`salesforce-sync`, the same actor the ingest records steps under),
   `eventType` UPDATED and `eventModifiedOn` = the persisted record's own
   `LastModifiedDate` when Salesforce returned one, else `now()`. The whole
   per-membership attempt is guarded as one unit: any of the three writes
   failing records FAILED with the (1000-rune-truncated) error, since the
   membership is only really registered once Salesforce is flipped *and*
   Postgres has caught up. The step write itself is best-effort and bounded by
   its own 3s timeout — the Salesforce side is already committed by then, so it
   is logged, never returned.

**Error posture**: one membership failing never stops the others; each failure
is logged with the membership and contact ids. An error is returned only when
**every** membership failed (the first one, so its own status mapping
survives) — a partial success is a 204, and the memberships that did not flip
are still INVITED, so the caller's next profile load retries them.

**PII**: no log line on this path carries the user's email address. Membership
and contact Salesforce ids identify the record. (The `onboarding_step` row does
store `email` — that column is part of the existing ledger and the ingest fills
it the same way; the rule is about logs.)

The two write methods live on the same `salesentity.Client` as the reads
(`UpdateContactLockout`/`UpdateProjectContactState`, `patch`/`patchWithRetry`
mirroring `search`/`searchWithRetry` — same token handling, same
refresh-once-on-401). One status mapping differs on purpose: a **404 on a
PATCH is a `NotFoundError`**, not the `ServiceUnavailableError` the read path
returns, because on a write against a record this service has already ingested
a 404 means the record is genuinely gone, not "Salesforce has not committed it
yet, retry". A 400 (Salesforce rejected the write) stays a `DownstreamError`.
`service.SalesEntityMembershipWriteClient` is a separate interface from
`SalesEntityMembershipClient` so the ingest cannot accidentally gain write
access to Salesforce; `*salesentity.Client` satisfies both.

Separately from the Event Hub publishers below, one Postgres-side effect is **not** an Event Hub
publish at all, and it lives entirely in `case_repo.go`, not the service layer:
`CaseRepository.UpdateCase`'s severity branch and `AddCaseTag`'s "patch"
branch both call `recomputeTimeCardsBillable`, which sets every time_card
row under a case to `isLow && !hasPatchTag` — entering LOW/S4 severity
(WSO2's own support-policy tier, same mapping `sla_policy.go` uses) makes a
case's time cards billable, leaving it makes them non-billable, *unless* the
case carries a `"patch"` tag (case/whitespace-insensitive), in which case
they stay non-billable regardless — WSO2 still covers a patch under support
even for an otherwise best-efforts S4 case.

This used to be designed as an `events.TypeCaseBillableStatusChanged`
publish for csm-notification-service to react to (committed that way,
commented out, for a while), but a same-database write entity-service
already has transactional access to has nothing to gain from an event-hub
round trip through a separate service with no database of its own — that
type and its consumer (`csm-notification-service`'s own
`internal/timecardengine`) have both been removed entirely. An intermediate
revision then called this directly from the **service** layer
(`caseService.detectBillableStatusChange`/`detectPatchTagBillableOverride`,
via a plain `CaseRepository.SetTimeCardsBillableForCase(ctx, caseID,
isBillable)`), which a CodeRabbit review on the PR caught two real bugs in:

1. **The patch override wasn't checked live.** `detectBillableStatusChange`
   computed `isBillable` from the severity transition alone, with no idea
   whether a `"patch"` tag already existed — so a case tagged `"patch"`
   *before* it ever crossed into LOW still got marked billable on that
   crossing, and leaving-then-re-entering LOW after an earlier override had
   the same effect. Fixed by `caseHasPatchTag` checking `work_item_tag`/`tag`
   fresh, every time a LOW-boundary crossing happens or a `"patch"` tag is
   added — never relying on a value computed at some earlier, possibly
   stale, point in time.
2. **No ordering guarantee between the severity write and the time-card
   write.** The service-layer version ran `SetTimeCardsBillableForCase` as
   a separate call *after* `UpdateCase`/`AddCaseTag` had already committed —
   two concurrent severity-changing requests on the same case could
   interleave such that the slower one's (now-stale) time-card write landed
   *after* the faster one's, leaving the final committed severity
   disagreeing with the final time-card billable state. Fixed by moving the
   recompute **inside** `UpdateCase`'s existing transaction (which already
   takes `SELECT severity::TEXT FROM "case" WHERE id = $1 FOR UPDATE` before
   writing — this reuses, not adds, that lock) and `AddCaseTag`'s own
   transaction (which now takes the identical lock on its `"patch"` branch
   before checking/writing) — the same case row's lock serializes two
   otherwise-racing writers against each other exactly like
   `AcknowledgeCase`'s own "first write wins" pattern already does, so
   whichever transaction commits last is also the one whose
   fresh-within-that-transaction read determines the final state. Both
   writes are still best-effort within their own transaction (a failure is
   logged, never allowed to roll back the severity/tag change that already
   succeeded) — the fix is ordering and freshness, not changing that
   posture.

`time_card` (migration 0041) already has a real `is_billable` column and
full Postgres CRUD (`time_card_repo.go`/`time_card_service.go`) — the
"Postgres has no time_cards table/repo/service" premise the original,
commented-out event design rested on was stale by the time any of this was
revisited.

Publishers (all best-effort and logged on failure, none fails the request):

- **`caseService.CreateCase`** publishes `case.created` via `publishCaseCreatedEvent`. The
  payload is built from a `GetCaseByID` re-read (reporter's display name, the project's name,
  each watcher's email). A case created with no recipients is a normal state, so publishing is
  silently skipped rather than sending a payload `csm-notification-service`'s `events.Validate`
  would reject.

  **`CaseCreatedPayload.EngagementType`** mirrors `CommentAddedPayload.EngagementType`
  (`cv.EngagementType`'s lowercase value, e.g. `"migration"`; `""` for every non-engagement
  case-like type), so `csm-notification-service`'s SLA engine can tell a migration engagement
  apart from any other (see that repo's `CLAUDE.md`, "SLA breach-alerting engine"). Deploy
  `csm-notification-service` before this field is sent, or its strict decode rejects every
  `case.created` event.

  **Only `type: "case"` requires a severity to publish.** `CaseCreatedPayload.Priority` has no
  `omitempty` and `""` is not a real priority, but severity is a `"case"`-only column, so the
  severity gate applies only when `req.Type == "case"`; the other four types
  (`engagement`/`service_request`/`security_report_analysis`/`announcement`) publish with
  `Priority` left `""` (`csm-notification-service` renders that gracefully).

  **`Recipients` depends on `req.Type`.** For `case`/`engagement`/`service_request`/
  `security_report_analysis` it is the case's own resolved watch-list emails, unioned with the
  account's default-watcher stakeholders resolved fresh via
  `CaseRepository.AccountDefaultWatcherEmails` (see "Case watch list" below). For `announcement`
  it is `resolveAnnouncementContacts` over `CaseService.ProjectContactEmailsByRole`: every
  `project_contact` holding `PORTAL_USER` for a general announcement; for a security announcement
  (`req.IsSecurityAnnouncement` on creation; on later events the database rule, type SECURITY or the
  "Security Announcement" tag, read by `CaseRepository.AnnouncementIsSecurity`, assumed security
  if that read fails) every contact holding `SECURITY_CONTACT`, or every `PORTAL_USER`
  contact when the project has no security contact by the database's own rule (`CaseRepository.ProjectHasSecurityContact`, which calls `project_has_security_contact`: any non-deactivated security contact counts, even one with no emailable state, and a failed check means no fallback; the lead-user role is not special-cased), bypassing the watch-list mechanism (a project contact often has no
  matching `"user"` row, and `work_item_watcher.user_id` is `NOT NULL`). An announcement has no
  watch list: `CreateCase` does not subscribe its author, and every later `case.*` event about it
  (comment added, status changed, severity changed, assigned) is addressed the same way, the role
  contacts resolved at send time plus the default watchers (`announcementAudience`, applied by
  `caseEventWatchList`). Watcher rows an announcement already has, or gets from a watch-list
  edit, are ignored. When no contact holds the role, only the default watchers are notified, and
  with none nothing is published.

  `csm-notification-service`'s `handleCaseCreated` mirrors this split on the Chat side: its Google
  Chat alert is skipped for these four non-`"case"` types; they notify by email only.
- **`incidentService.CreateIncident`** publishes `incident.created` via
  `publishIncidentCreatedEvent`, once the insert has committed. `Title`/`ShortDescription` come
  from `req.Subject`/`req.AdditionalComments` (the latter falling back to `Subject`), and
  `Number`/`ReportedAt` from the created row. The **escalation fields** need one best-effort
  `GetIncidentByID` read: the call-escalation ladder (`csm-notification-service`'s
  `internal/paging`) is keyed on the incident's *priority* and the assigned team's display name.
  If that read fails, the event goes out without them and the ladder does not start, which beats
  losing the page. `Account`/`ABTEligible` are declared on the payload but **never populated**
  (incidents have no account field and there is no product-to-BU mapping); `ABTEligible` is a
  `*bool` so an absent value stays absent (see that service's `CLAUDE.md` for the USA_WEEKEND
  routing rule). Work notes of an alert-born SRE incident (follow-up alerts from
  `sre-alert-core-service`) go through `PATCH /incidents/{id}` and are written in one
  transaction (`CreateIncidentNotes`: a work note and a comment commit together or not at all).
  The same update sends `incident.acknowledged`/`incident.assigned` when it moves the incident
  out of NEW or sets an assignee (`publishIncidentStopSignals`).
  `incident.created` has two reactions on the receiving side: a Twilio voice call and an
  "Incident Reported" Google Chat card in the assignment group's space (`INCIDENT_CHAT_SPACES`
  there), for which the event also carries `category`/`state`/`service`/`environment`;
  `incident.assigned` carries `number`/`team`/`updatedBy` for the threaded "Incident
  Acknowledged." reply. The consumer decodes strictly: deploy csm-notification-service first.
  The escalation ladder's own `chat` channel is unaffected. This service builds no
  `IncidentLink` (`csm-notification-service` builds it from the event's `EntityID`) and never
  sets `CallTo`; all notification-routing resolution belongs to `csm-notification-service`.
  `Product` is still accepted on the wire but no longer read. Consuming events and sending
  emails/Chat alerts/calls is never this service's job.
  `incidentService.createIncidentPortal` reproduces ServiceNow's `IncidentUtils.createIncident`:
  state New, priority from impact x urgency (`incidentPriorityFor`), the optional fields it sets
  (subcategory, assigned engineer, `cmdb_ci_id`, watch list), and `additionalComments` /
  `workNotes` as COMMENT / WORK_NOTE rows, all in one transaction.
- **`caseService.createCaseCommentAs`** publishes `case.comment_added` via
  `publishCommentAddedEvent`. It enriches via `GetCaseByID` for `ProjectID`/`CaseTitle`/
  `Recipients`. When `req.Type` is `domain.CommentTypeWorkNote` (an internal note), `Recipients`
  is filtered down to `wso2EmailDomain` (`@wso2.com`) addresses via `filterWso2Emails`, since a
  case's watch list can include customers and an internal note must never notify them.
  `wso2EmailDomain` mirrors `apps/csm-portal/backend`'s constant of the same name.
  `events.CommentAddedPayload.IsInternalNote` is `req.Type == domain.CommentTypeWorkNote` on every
  publish (`csm-notification-service` renders a distinct layout, `RenderInternalNoteEmail`).
  `CommentAddedPayload` also carries `AuthorEmail` (lets that service classify a comment as
  customer-authored before its frustration-detection step), `Product` (`caseProductName(cv)`),
  and `Team`/`IsEvaluationAccount`/`ProjectOnboardingStatus` (so a Chat alert routes through
  `chataudience.Resolve` team-first like an SLA breach alert). The latter two come from
  `CaseRepository.ProjectOnboardingInfo(ctx, projectID)` (a small on-demand
  `project`/`project_type` join); a lookup failure is logged and the fields are left at their
  zero value, never blocking the email reaction.
- **`incidentService.UpdateIncident`** publishes the two signals that start and stop a call
  escalation, via `publishEscalationSignals`: `incident.acknowledged` when the incident genuinely
  **leaves NEW**, and `incident.priority_elevated` when its priority **strictly increases in
  urgency**. A change to `Impact` or `Urgency` counts as a priority change (priority is derived
  from them). Both are guarded against a no-op re-PATCH like `publishSeverityChanged`, which needs
  the incident as it was *before* the update, so `UpdateIncident` fetches a baseline first, but
  only when the request touches `State`, `Priority` or `AssignedEngineerID`. A failed baseline
  fetch publishes nothing rather than guessing at a transition. The elevated payload carries the
  same optional escalation fields as `incident.created`, from the post-update view, plus
  `ElevatedAt`. Neither carries an actor. A third signal, **`incident.assigned`**
  (`publishIncidentAssigned`), goes out when `AssignedEngineerID` genuinely changes the assignee
  to someone (`incidentAssignment`: not on a re-send, not when cleared), carrying the assignee's
  id and display name. It is the SRE escalation ladder's stop signal; the CRE ladder ignores it.
- **The reference-generic comment service** publishes `incident.comment_added` via
  `publishIncidentCommentAdded` whenever a comment lands on an `incident`-type reference. This is
  the **only** stop signal an elevation-triggered ladder has (its acknowledgement gesture is a
  *public comment*, and an elevated incident has normally already left NEW). Work notes are
  published too, with `IsPublic: false`; the consumer decides that only a public comment
  acknowledges. The payload carries **no author**, a recorded known gap: incidents have no
  customer-portal surface today. The service takes an optional `publisher EventPublisherService`
  wired from `routes.go`'s `eventPublisher`.

`publishCaseCreatedEvent`, `publishCommentAddedEvent`, `publishStatusChangedEvent` and
`publishCaseAssigned` (every `case.*` publisher, not the incident ones) also set `CaseNumber`
(`cv.Number`/`before.Number`, the case's human-readable reference, e.g. `"CS0023001"`) and
`WSO2CaseID` (`cv.InternalID`/`before.InternalID`, the CSM portal's own case identifier, e.g.
`"WSO2-1000"`) alongside `CaseID` (the UUID); `csm-notification-service` displays
`WSO2CaseID`/`CaseNumber` in every subject line instead of the UUID. `CaseID` is unchanged for
anything link-related. `publishStatusChangedEvent`/`publishCaseAssigned` additionally set
`CaseTitle` (`before.Subject`), needed because every `case.*` email subject follows
`"[WSO2 Support] (<wso2 case id>/<case number>) <title>"` (see that service's `CLAUDE.md`,
`dispatch.subjectLine`). `publishStatusChangedEvent` also sets `PreviousStatus` (the display
label of `before.State`, empty when unknown) so a consumer can tell whether the change is
visible to a given audience: customers see Work In Progress and Waiting On WSO2 as one "In
Progress" state, so `csm-notification-service` skips the customer email for a move between the
two. Entity-service itself never merges the states.

- **`caseService.UpdateCase`** publishes `case.status_changed` only when the request's own
  `req.State` was set (`State`/`Severity`/`WorkState`/`WatchList`/`AssigneeEmail`/`ParentID`/
  `Acknowledge` are mutually exclusive per request, so one call is never both a status change and
  something else). `Recipients`/`ProjectID` come from a `GetCaseByID` call.
- **`caseService.UpdateCase`** also publishes `case.assigned` (`publishCaseAssigned`) only when
  `req.AssigneeEmail` was set. `AssigneeEmail` is `*req.AssigneeEmail` verbatim and `AssigneeName`
  is the resolved display name, falling back to the email. A pre-update `GetCaseByID` no-op guard
  means re-assigning the case's current assignee sends no false "case assigned" email.
- **`caseService.UpdateCase`** also publishes `case.acknowledged` (`publishCaseAcknowledged`) only
  when the acknowledge genuinely claimed the case for the first time (`alreadyAcknowledged`
  distinguishes a repeat call). Chat-only: `case.acknowledged` has no email reaction, so
  `events.CaseAcknowledgedPayload` has no `Recipients`. It re-fetches via `GetCaseByID` for
  `CaseNumber`/`WSO2CaseID`/`Severity`/`Product`, and sets `CaseType`
  (`strings.ToUpper(derefString(cv.Type))`) so `csm-notification-service` can render a
  security_report_analysis acknowledgement with its own no-severity card. **`CaseType` is new on
  this payload, and `csm-notification-service`'s event decoding rejects an unknown field: deploy
  that service's build that declares `CaseType` first**, or every `case.acknowledged` event fails
  validation, retries, dead-letters and drops.
- **`caseService.UpdateCase`** also publishes `case.severity_changed` (`publishSeverityChanged`)
  only when `req.Severity` was set AND differs from the prior severity (the same pre-update
  `GetCaseByID` no-op guard). It has both an email reaction (`Recipients`, the same watch-list
  audience as `case.status_changed`/`case.assigned`) and a Chat alert (`Product`, same
  `caseProductName(before)` reasoning); `csm-notification-service`'s `dispatch` fans this one
  payload out to both. `OldSeverity` is `before.Severity`, `NewSeverity` the new value. An empty
  `Recipients` list skips the whole publish, Chat alert included.

`caseProductName(cv)` (a small shared helper) resolves
`cv.DeployedProductDetails.Product.Name` (e.g. `"WSO2 API Manager"`, `""`
when the case has no deployed product) — used by `publishCaseCreated`,
`publishCaseAcknowledged`, and `publishSeverityChanged` to populate their
payloads' `Product` field, a purely-display value in
`csm-notification-service`'s Chat cards. `CaseCreatedPayload.Product` plays no role in Chat routing on the receiving side —
`csm-notification-service` removed its earlier per-product Chat-space
routing (`GoogleChatConfig.Spaces`, `DEFAULT_CHAT_PRODUCT`) once it became
clear this deployment has no real per-product Chat space need:
`case.created`/`case.acknowledged`/`case.severity_changed` now always route
to a single fixed Chat audience regardless of `Product` — see that
service's own `CLAUDE.md`.

`caseTeamName(cv)` (same shared-helper pattern) resolves
`cv.AccountDetails.CreTeam.Name` (e.g. `"Team Nova"`, `""` when the case
has no account or the account has no CRE team) — used by the same three
publishers to populate their payloads' `Team` field, also purely display in
`csm-notification-service`'s Chat cards for these three event types (SLA
breach alerts are the one place a case's team genuinely drives Chat
routing — see `csm-notification-service`'s own `CLAUDE.md`, "SLA
breach-alerting engine").

**`caseService.UpdateCase` supports
`Acknowledge`/`AssigneeEmail` too** — `caseService.acknowledgeCase`/
`updateCaseAssignee` (own branches in `UpdateCase`, alongside
`updateCaseWatchList`/`updateCaseParent`/`updateCaseFields`) write
`work_item.acknowledged_by_user_id`/`assigned_to_id` via
`CaseRepository.AcknowledgeCase`/`UpdateCaseAssignee`.
`CaseRepository.AcknowledgeCase` claims a case first-write-wins inside a
transaction that row-locks `work_item` (`SELECT ... FOR UPDATE`) before
reading whether it's already claimed, so two concurrent Acknowledge calls on
the same case can't both believe they were first; it returns
`alreadyAcknowledged` plus whoever now holds the claim, read back from the
same "user" join regardless of which branch actually ran. `UpdateCaseAssignee`
has no such guard at all — it unconditionally writes `assigned_to_id` every
call, no no-op detection in the repository layer.
- **Events on top of that**: `acknowledgeCase` and `updateCaseAssignee` publish
  `case.acknowledged`/`case.assigned` so `csm-notification-service` hears about them:
  - **`updateCaseAssignee`'s own no-op detection**, done at the service
    layer since the repository doesn't do it: a `GetCaseByID` fetch right
    before the write (gated on `s.publisher != nil`, so a deployment with no
    Event Hub configured pays nothing extra) compares
    `cv.AssignedEngineer.Email` against the requested `AssigneeEmail`
    case-insensitively.
  - **`publishCaseAcknowledged`/`publishCaseAssigned`**, using the shared helpers/payload shapes
    (`caseProductName`/`caseTeamName`/`watchListUserEmails`,
    `events.CaseAcknowledgedPayload`/`CaseAssignedPayload`).
    `publishCaseAcknowledged` only fires when `!alreadyAcknowledged` (a
    repeat `Acknowledge:true` against an already-claimed case changed
    nothing, so nothing to publish) and takes
    `acknowledgerName` straight from `AcknowledgeCase`'s own return value, no
    second lookup. `publishCaseAssigned` re-fetches the case via
    `GetCaseByID` *after* the write (the pre-write fetch above exists only
    to detect the no-op, not to reuse as a payload source) and guards
    `cv.ProjectDetails` as nilable (see `GetCaseByID`'s own
    comment on why project/deployment joins are `LEFT JOIN`s).
  - **`GetCaseByID`'s query now also joins `acknowledged_by_user_id`**
    (`LEFT JOIN "user" ack ON ack.id = wi.acknowledged_by_user_id`, same
    pattern as its pre-existing `assigned_to_id`/`ae` join) to populate
    `CaseView.AcknowledgedBy` .
- **No elevated-role check on `Acknowledge`** — `acknowledgeCase`'s own doc comment notes
  this is deliberate: no Postgres-side permission model exists yet, so it only requires a
  known authenticated caller, same as every other case mutation. `SearchCaseView` has no
  `AcknowledgedBy` field; only `GetCaseByID` does.

**`work_item_activity` (migration 0055) is written on case changes.** `SearchCaseActivities`' own `field_change` branch
already rendered any `field_name` generically (`caseActivityFieldChangeLabel`
title-cases it, e.g. `"assigned_to_id"` → `"Assigned To Id"`) — the table was
fully wired up on the read side, but **nothing in this codebase ever wrote to
it** originally. The practical symptom: a
state/severity/workState/assign/acknowledge/parent change
produced no entry in the case's own activity feed at all — a real, reported gap.
- **`CaseRepository.RecordCaseFieldChangeActivity(ctx, caseID, fieldName,
  oldValue, newValue, actorEmail)`** is the missing write half — a plain
  `INSERT INTO work_item_activity`. `caseService.recordFieldChangeActivity`
  wraps it best-effort (log and ignore on failure, same posture as every
  `publishXxx` helper in this file): the mutation itself has already
  succeeded by the time this runs, so a failure here must never undo it or
  report the request as failed. A blank `actorEmail` skips the write
  entirely (no anonymous rows) rather than inserting one with an empty
  `user_email`.
- **Old/new value convention**: `state`/`severity`/`work_state` store the raw lowercase domain
  enum value (e.g. `"work_in_progress"`), the same representation the JSON
  API already uses for these fields — no separate display-label map
  invented purely for this. `assigned_to_id`/`acknowledged_by_user_id`
  store a human display name instead (e.g. `"Jane Doe"`, or `"Unassigned"`
  for "no prior assignee") — a raw UUID would be useless to a human reading
  the activity feed, and `caseActivityFieldChangeLabel` already title-cases
  `field_name` itself to say *which* field, so the value only needs to say
  *who*. `parent_id` stores the parent case's own number (e.g.
  `"CS0001"`), fetched via an extra best-effort `GetCaseByID` before/after
  the write in `updateCaseParent` (rare operation, so the extra round trips
  are an acceptable cost) — an empty string if that lookup fails.
- **Call sites**: `updateCaseAssignee`/`acknowledgeCase`/`updateCaseParent`
  already resolve an `actor` for other reasons (first-write-wins claiming) and reuse `actor.Email` directly.
  The main `UpdateCase` body's state/severity/workState branch is the one
  exception — it has never required an authenticated caller before (no
  permission model exists for Postgres-side case mutations at all yet), so
  it resolves the actor **best-effort**: a missing/invalid `x-user-id-token`
  just means this update's activity entry is skipped, not a newly-rejected
  request. That branch's own `before` `*domain.CaseView` fetch (previously
  gated on `s.publisher != nil && req.State != nil`, only for
  `case.status_changed`'s sake) is now unconditional whenever `req.State` or
  `req.WorkState` is set, since the activity write needs the prior value
  regardless of whether Event Hub is configured at all.
- **Workaround, fix ETAs, update released**: `updateCaseFields` logs
  `workaround_provided_on` (set stores the new timestamp, recall stores the
  prior timestamp as old and an empty new; a recall of an unset workaround
  logs nothing). It reads the prior stamp via `GetCaseWorkaroundProvidedOn`
  (`GetCaseByID` does not populate `WorkaroundProvidedOn`) only when `WorkaroundProvided` is in the request; a failed read is
  logged and never fails the update. `updateCaseMarkFixIssued` logs `fix_issued_on` as
  "Update Released" only when `!alreadySet`. Timestamps are RFC 3339 UTC so
  the feed renders them as date-times. `best_case_eta`/`most_likely_eta`/
  `worst_case_eta` are logged only when a date actually changed (`YYYY-MM-DD`,
  old empty when previously unset), read from a best-effort `GetCaseByID`
  before-state taken only when an ETA date is in the request; a failed read
  skips the ETA entries, never the update. `CaseRepository.UpdateCaseFields`
  also stamps `work_item.eta_shared_on = NOW()` server-side in the same
  UPDATE whenever a written date differs from the stored one (no request
  field, so a pure M2M caller stamps it too); that stamp is logged as
  `eta_shared_on` (RFC 3339 UTC) and makes the fix-ETA SLA clocks complete
  via `CompleteFixEtaSharedClocks`. Both paths resolve the
  actor with `resolveActorOrM2M`, so a pure M2M caller is attributed to its
  client id (the same value already stamped on `work_item.updated_by`)
  instead of being dropped by the blank-email guard; such a row has no
  matching `"user"` record, so the feed shows the client id and no display
  name. The rest of the plain-field bundle (Subject/Description/
  DeploymentID/DeployedProductID/RelatedCaseID) writes no activity entry.

**Post-commit publishes and their payload preparation run on a detached
context.** A caller that disconnects cancels the request's context, so these use
`context.WithTimeout(context.WithoutCancel(ctx), ...)`: context values are kept
and each step has its own bound. Covered: the case, incident and service request
events, `kb.article_published`, the paging stop and test call requests, the alert
room test card and the first publish of a queued Git issue event, with the reads
and watch-list writes their payloads are built from. A new post-commit publisher
does the same, with a case in `post_commit_publish_test.go`.

Other work after a write is not covered and still uses the request's context:

- SLA clock registration, revision and state effects.
- The move to Waiting on WSO2 after a customer reply or attachment (and so its
  `case.status_changed` if the move fails).
- Activity feed entries.
- The description's first comment and inline image linking.

Every helper above runs **synchronously** (not detached/async the way
`apps/csm-portal/backend`'s own `internal/handler/cases.go` `publishAsync`
is), each bounded by its own 5s `context.WithTimeout`
(`publishCaseCreatedTimeout`/`publishIncidentCreatedTimeout`/
`publishCommentAddedTimeout`/`publishStatusChangedTimeout`/
`publishSeverityChangedTimeout`) so a slow
Event Hub round trip can't consume this service's own
request timeout — a deliberate simplicity trade-off over the async+
`WaitGroup`-drain pattern, made because this service (unlike that backend)
has no existing per-handler struct to hold a drain hook, and adding one
purely for this would be a larger change than the added latency (typically
well under a second) justifies. Revisit if that latency turns out to matter
in practice. Every helper's failure — enrichment or the publish call itself
— is logged (`slog.Error`/`slog.Warn`) and does **not** fail
`CreateCase`/`CreateCaseComment`/`UpdateCase`/`CreateIncident`'s own
response: the case/comment/incident already exists by that
point, so a notification-side hiccup must not be reported to the caller as a
failed
create.
