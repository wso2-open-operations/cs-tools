# Case tags, watch list, contacts and user roles

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Case tags, case watch list, account/project contacts, and user roles

A second round of Postgres-backed routes; no route path, request, or response shape
changed.

- _Pointer for the next item: the time card billable design it calls "Event Hub publishing" (`recomputeTimeCardsBillable`) now sits in [membership-registration.md](membership-registration.md), in the paragraph that begins "Separately from the Event Hub publishers below"._
- **Case tags** (`tag`/`work_item_tag`, migration 0026): `CaseService.
  AddCaseTag`/`RemoveCaseTag`/`SearchTags` in `case_service.go` were a
  detection-only stub that always returned 503 — now actually persist.
  `AddCaseTag` finds-or-creates a tag by name (case-insensitively;
  `tag.name` has no `UNIQUE` constraint, so a race between two first-uses
  of the same never-before-seen label can produce a cosmetic duplicate row,
  not a correctness bug) and attaches it to the case's underlying
  `work_item`, idempotently. A `"patch"` label on a case currently at
  LOW/S4 severity also flips the case's time cards non-billable, inside the
  same transaction as the attach — see "Event Hub publishing" above
  (`recomputeTimeCardsBillable`) for the full design and the race it fixes.
- **Watch list by delta** (`AddWatchers` / `RemoveWatchers` on `PATCH /cases/{id}`,
  `updateCaseWatchDelta`, `CaseRepository.ChangeCaseWatchers`): `WatchList` replaces the
  whole list (`SetCaseWatchList` deletes every row, then inserts), so a caller holding a stale
  copy silently drops a watcher added meanwhile. The delta fields run in one transaction against
  what is stored then: `DELETE ... user_id = ANY(...)`, then `INSERT ... ON CONFLICT DO NOTHING`
  (re-adding and removing a non-watcher are no-ops). One exclusive field, so not combinable with
  `watchList` or anything else; the same user in both lists, or a non-UUID, is a 400. Only
  newly added users get the project-contact check, as in the replace branch. Both portals use
  these for add/remove; `watchList` stays for create-time and bulk replace.
  **Incidents have the same fields** on `PATCH /incidents/{id}` (`UpdateIncidentRequest.AddWatchers` /
  `RemoveWatchers`, `changeIncidentWatchers`): there they are record fields of the update's own
  transaction, so they combine with the other fields and with each other but not with `watchList`.
  The add side checks every id is a user (400 otherwise) and inserts with `ON CONFLICT DO NOTHING`;
  the remove side is a `DELETE ... user_id = ANY(...)`.
- **Case watch list** (`work_item_watcher`, migration 0042):
  `UpdateCase`'s `WatchList` field has its own branch (`updateCaseWatchList`) — split out
  with an early return specifically so it can't disturb the pre-existing
  `state`/`severity`/`workState` branch (including its billable-status side
  effect). Mutually exclusive with `State`/`Severity`/`WorkState` per
  request, and with every other `UpdateCaseRequest` field that's
  rejected regardless of `WatchList` (`AssigneeEmail`, `EngagementPaymentType`, `IssueType`, `ResolutionCode`,
  `Cause`, `CloseNotes`, `AddPublicComment`, `Product`, `PublicTicket`,
  `Acknowledge`, `WorkaroundProvided`, and the rest of the existing
  unconditional rejection list) — a caller can no longer combine, say,
  `resolutionCode` with a Postgres `UpdateCase` call and have it silently
  ignored. `GetCaseByID` also now populates `WatchList` via the same
  `fetchCaseWatchers` helper `SetCaseWatchList` uses to read back its own
  result; both build each `WatchListUser.User` with an empty id
  (`domain.NewUserReference("", ...)`), never the watcher's own resolved id
  — `WatchListUser.User`'s own doc comment requires that field to stay null.

  **A new case's requested watchers are persisted on create.** `addRequestedWatchers` runs
  right after the insert and before `publishCaseCreatedEvent`: it persists `req.WatchList`
  (whatever the caller explicitly asked for) via `CaseRepository.SetCaseWatchList`, nothing more,
  so a freshly created case reads back its watchers and `publishCaseCreatedEvent`'s `Recipients`
  (built from a `GetCaseByID` call) are not empty.

  **The case's own creator is always added as a watcher on create, for
  every case-like type** (`subscribeCreatorToWatchList`, called from `CreateCase`
  right alongside `addRequestedWatchers`) — via
  `CaseRepository.AddCaseWatcherByEmailIfAbsent`, a single insert statement
  that matches `"user"` by EITHER id (as text) or email, whichever
  `c.CreatedBy` turns out to hold. It can't be assumed to already be a
  resolved platform id the way `subscribeCommenterToWatchList`'s own
  `AddCaseWatcherIfAbsent` call can (that one always has a real id, from its
  own `userRepo.GetUserByEmail` call): `c.CreatedBy`
  is normally `req.CreatedBy` resolved from the caller's token, but a real
  staging case showed the same column holding an email — this
  isn't reliably one shape. Matching
  either way in one statement means an identity that resolves to no platform
  user simply inserts nothing rather than guessing or failing on a type
  mismatch against the real UUID `user_id` column (caught on review, then
  found live too, before this shipped as one robust
  method rather than two shape-specific ones). Unconditional either way: the
  creator is added whether or not they named themselves (or anyone else) in
  `watchList`, and regardless of whether they are internal or external —
  that distinction has no bearing on whether they're a watcher at all (it
  only changes which portal link csm-notification-service embeds in the
  email it already sends every watcher, not the email's content or whether
  it's sent). Because this writes a real `work_item_watcher` row, it flows
  through `fetchCaseWatchers` below like any other watcher — including that
  CTE's own `EXTERNAL`-watcher caveat:
  an external creator shows up on the case's "Watchers" list only while
  they are still a live, non-`DEACTIVATED` `project_contact` of that
  project (true at creation time, since they just acted on it, but not
  guaranteed to stay true forever).

  **The account's four named stakeholders are never persisted into
  `work_item_watcher` at all, on either the create or the update path —
  they're resolved fresh, straight from the account row, every time a
  `case.*` event is about to be emailed.** An earlier version of this
  auto-added `account.technical_owner_id`/`secondary_technical_owner_id`/
  `account_manager_id`/`renewal_account_manager_id` (migration 0012,
  `customer_success_manager_id` deliberately excluded — unlike the other
  four, the CSM is not meant to receive these default case notifications)
  as real watch-list rows on every create and merged them back in,
  unremovable, on every update (`addAccountDefaultWatchers`/
  `updateCaseWatchList`'s own "mandatory stakeholder floor"). Replaced at
  explicit product request: a stakeholder reassignment on the account (the
  account's own `technical_owner_id` etc. changing) had no effect on a
  case's already-persisted watch list, so every case created before the
  reassignment kept emailing the OLD stakeholder indefinitely — and a
  case's "Watchers" list in both portals showed four people who were never
  really watching *that* case specifically, just standing in for "whoever
  holds this account role right now." `resolveCaseDefaultWatcherEmails`
  (`sn_case_service.go`, shared by every `case.*` publisher — see
  "Recipients depends on req.Type" above) calls
  `CaseRepository.AccountDefaultWatcherEmails` (a `project JOIN account`
  straight to `"user".email`, no id-to-email round trip) and unions the
  result into that event's `Recipients`, fresh, every single send — so a
  reassignment is reflected on the very next notification with no case
  edit required, and a departed stakeholder stops being emailed the moment
  the account itself is updated. `addRequestedWatchers` (create) and
  `updateCaseWatchList` (update) now persist only what the caller
  explicitly asked for — no merge, no floor, no exemption from
  `validateWatchListProjectMembership` for a submitted id (nothing exempt
  to submit any more).

  **`customer_success_manager_id` and the project's `onboarding_owner_id`
  were later added to `AccountDefaultWatcherEmails`, by explicit product
  request, reversing the original exclusion above.** The CSM is now unioned
  into a `case.*` email's `Recipients` the same way the other four
  stakeholders are. The project's own onboarding owner (`project.
  onboarding_owner_id`, migration 0104) is unioned in too, but only while
  `project.onboarding_status` is `IN_PROGRESS` — an onboarding owner is a
  default recipient during the onboarding window itself, not before it
  starts or after it finishes, so the query gates that one column on the
  other (`CASE WHEN p.onboarding_status = 'IN_PROGRESS' THEN oo.email END`)
  rather than always including it. Resolved fresh at publish time like every
  other stakeholder here, so a project moving into or out of onboarding (or
  the CSM/onboarding owner being reassigned) is reflected on the very next
  notification, not stuck on whoever held the role earlier.

  **Superseded below: `fetchCaseWatchers` now also synthesizes the
  account's named stakeholders directly into every read, not just into the
  email audience.** The paragraph above (and `AccountDefaultWatcherEmails`)
  is still exactly how `Recipients` is resolved for a `case.*` email — that
  hasn't changed. What changed, by later explicit product request, is the
  *display* side: a case's "Watchers" list
  in both portals previously showed only real `work_item_watcher` rows, so
  the stakeholders being emailed by default were invisible on that list
  entirely — a customer or engineer looking at "who's watching this case"
  had no way to see them. `fetchCaseWatchers` (`case_repo.go`) now builds
  its result as a `WITH` CTE rather than a single `SELECT` off
  `work_item_watcher`:

  - `persisted` reads real `work_item_watcher` rows as before, but an
    `EXTERNAL` (customer) one is only included when they are currently a
    live (non-`DEACTIVATED`) `project_contact` on the case's own project —
    a customer who has since left the project stops showing up as a
    watcher. An `INTERNAL`/`SYSTEM`/`NOT_AVAILABLE` watcher is never
    subject to that check at all, which is also what keeps an engineer's
    own Follow/Unfollow self-subscribe working regardless of
    `project_contact` membership.
  - `stakeholders` resolves **five** account roles — the same five
    `AccountDefaultWatcherEmails` resolves (technical owner, secondary
    technical owner, account manager, renewal account manager, customer
    success manager) — and synthesizes one row per resolved stakeholder,
    every time, with `locked = true`. `AccountDefaultWatcherEmails` also
    unions in the project's own onboarding owner, conditionally, which is
    a project-level role rather than one of the account's named
    stakeholders and so is not one of this display's five. None of these
    five are auto-persisted into `work_item_watcher` (see above) and still
    aren't; this is a read-time join, not a write.
  - A user who is both a real persisted watcher and one of the five
    stakeholders appears exactly once, as the locked (stakeholder) copy —
    `DISTINCT ON (id)` ordered `locked DESC` after `UNION ALL`-ing the two
    CTEs together, then re-sorted by `user_name` for a stable response.

  `domain.WatchListUser.Locked` therefore does carry a real enforcement
  meaning again, just not the old "mandatory floor" one: `SetCaseWatchList`
  has no way for a caller to submit one of these five as an explicit
  watcher (there's no `work_item_watcher` row to add or remove), so a
  Locked entry can only ever come or go via the account's own stakeholder
  columns changing, never via an add/remove request. See that field's own
  doc comment in `case_write.go`.

  **A case's watch list now also gains whoever comments on it, scoped to
  that one case.** `caseService.createCaseCommentAs` (the Postgres comment
  path) calls
  `subscribeCommenterToWatchList` right after the comment itself is
  successfully written: it resolves the commenter's own `"user"` row via
  `userRepo.GetUserByEmail` and, if that resolves, calls the new
  `CaseRepository.AddCaseWatcherIfAbsent(ctx, caseID, userID)` — a single
  `INSERT ... WHERE NOT EXISTS`, not `SetCaseWatchList`'s destructive
  delete-and-replace, so it can run on every comment without disturbing
  whatever else is already on the list. Best-effort and silent on failure,
  same posture as every other comment-creation side effect in this file
  (`completeResponseSLAOnComment`, `publishCommentAddedEvent`) — the
  comment has already been written by the time this runs, so a lookup or
  write failure here must never undo that. An `actorEmail` that doesn't
  resolve to a real user (the M2M `CreateCaseCommentAs` path deliberately
  has none — see that method's own doc comment) is skipped the same way
  `isSupportEngineerAuthor` already treats it: can't confirm, not an error.
  This needed no new eligibility check of its own:
  `validateWatchListProjectMembership`/`caseEventWatchList` already
  apply to whatever ends up in `work_item_watcher` regardless of how it got
  there, so a commenter who later leaves the project is dropped from future
  emails by that existing mechanism exactly like any other persisted
  watcher.

  **Duplicates across all of the above are impossible by construction, not
  by a separate filter.** `work_item_watcher`'s own `UNIQUE (work_item_id,
  user_id)` makes `AddCaseWatcherIfAbsent` a no-op for an existing
  watcher; `fetchCaseWatchers`' `DISTINCT ON (id)` is what collapses a user
  who is simultaneously a persisted watcher and a synthesized stakeholder
  into the one locked entry described above.

  **A persisted (explicitly-added) watcher is re-checked for live project
  membership immediately before each `case.*` email goes out, for
  everything except case creation.** `validateWatchListProjectMembership`
  only ever ran once, when a watcher was first added — someone who later
  left the project (deactivated) kept being emailed indefinitely, since
  nothing re-checked. `caseEventWatchList`/
  `isActiveProjectWatcher` (`case_service.go`) re-run a two-part check
  (INTERNAL staff, or a REGISTERED, INVITED or RE-INVITED `project_contact`
  on the case's project: an invited contact keeps getting the emails, while
  adding a watcher still needs a REGISTERED one) against `cv.WatchList`/`before.WatchList` right before each of
  `publishCommentAddedEvent`/`publishStatusChangedEvent`/
  `publishSeverityChangedEvent`/`publishCaseAssigned`'s own Postgres-path
  call sites, silently dropping (logged at INFO, not an error) anyone no
  longer eligible. Deliberately NOT applied to case creation — a watcher
  requested in the same `CreateCase` call couldn't possibly have gone stale
  within that same request. A repository error while checking a
  given watcher keeps that watcher rather than risk silently dropping a
  real recipient over a transient failure. A rejected new watcher's 400
  (`watcherRejectionMessage`) mentions "(and internal users)" except for a
  customer-portal caller (`scope.ViaCustomerPortal`) or an unresolvable scope,
  who are told only that registered contacts can be added. A customer-portal
  caller (`scope.ViaCustomerPortal`) also cannot remove a watcher who is not a
  live contact of the case's project (`guardCustomerWatcherRemoval`, on both the
  replace and the add/remove path): a 400 "Support engineers cannot be removed
  from the watch list." The customer portal editor applies the same rule.
- **Account contacts** (`account_contact`, migration 0026) and **project
  contacts** (`project_contact` + `project_contact_group`/`project_group`/
  `project_group_role`/`project_role`, migrations 000022-000025): new
  `AccountContactService`/`ProjectContactService` Postgres implementations.
  Neither table has its own name/email column — `account_contact.user_name`
  and, for project contacts, `account_contact` joined through
  `project_contact.account_contact_id` are matched against `"user".user_name`
  (case-insensitively) to resolve a display name/email; a row with no
  matching `"user"` row falls back to the raw `user_name` (account contacts)
  or the invited `email` (project contacts, matching
  `domain.ProjectContact.Email`'s own documented fallback). A project
  contact's `Roles` is the union of `project_role.role` across every
  `project_group` it belongs to via `project_contact_group` — which now
  includes `ADMIN`, since admin is a project role (see "Portal-driven
  membership writes" above); `AccountRoles` is the separate account-level list
  described in that same section.
  `NotificationsEnabled` has no backing column anywhere in this schema and
  is hardcoded `true` (see `projectContactRowToDomain`'s own comment) —
  flagged as a known gap, not fabricated data pretending to be real.
- _Superseded for `GetMe` in the next item: `GetMe` now returns the caller's roles. See [Case-like work_item types, GetMe roles/groups, and groups](case-creation-and-detail.md#case-like-work_item-types-getme-rolesgroups-and-groups)._
- **User roles** (`role`/`user_role`, migrations 0008/0010):
  `SearchUsersFilters.RoleIDs` (holds role **names**, e.g. `"admin"`,
  despite the field's name — see `domain.UserRole`'s own doc comment) was
  previously rejected outright on Postgres; `user_repo.go`'s `SearchUsers`
  now joins through `user_role`/`role` with OR semantics (matches if the
  user holds *any* of the given roles). `GetMe`'s `Roles` is still always
  empty — nothing has asked for it on that path, this only wires up the
  search filter.
- _Superseded for field changes in the next item: with `IncludeFieldChanges` the feed also reads `work_item_activity`. See [change_request.change_model and work_item_activity (migrations 0056/0055)](change-requests-overview.md#change_requestchange_model-and-work_item_activity-migrations-00560055)._
- **Case activities** (`CaseRepository.SearchCaseActivities`): merges
  `comment` and `work_item_attachment` rows into one newest-first feed
  via a `UNION ALL` CTE — was previously an unconditional
  `ServiceUnavailableError` stub. There is no field-change audit table in
  this schema, so `req.IncludeFieldChanges` has no effect on this data
  source; an absent field-change history is a valid state per
  `SearchCaseActivitiesRequest`'s own doc comment, not an error.
  `CaseActivity.DownloadURL` is left empty for attachment entries — this
  service builds no portal links or absolute URLs to itself (same posture
  as the Event Hub section above); a caller resolves the actual bytes via
  `GET /attachments/{id}/content`. The comment branch's `"user"` join is by
  email (`comment.created_by` is a free-text VARCHAR, not a FK), and
  `"user".email` has no unique constraint (migration 0002 only makes
  `user_name` UNIQUE) — so that join is wrapped in its own `DISTINCT ON
  (cm.id)` subquery to guarantee one activity row per comment even if two
  user rows share an address. Without it, a shared address would fan one
  comment out into multiple feed rows while the sibling `COUNT` query (which
  never joins `"user"`) still counted it once, so the page and its `total`
  would disagree.

**Pre-existing bug fixed as a side effect, not scope creep**: `user_repo.go`
queried a `users` table with `created_at`/`updated_at`/`phone`/`timezone`
columns that do not exist anywhere in `migrations/` — the real table is
`"user"` (migration 0002) with `created_on`/`updated_on` and no
`phone`/`timezone` column at all. Every identity-resolution call this
service makes (`GetUserByEmail`, used by `CreateCaseComment`, `AddCaseTag`/
`RemoveCaseTag`/`SearchTags`, `SetCaseWatchList`, `CreateTimeCard`/
`UpdateTimeCard`/`DeleteTimeCard`/`TransitionTimeCardState`, `resolveActor`)
depended on this, so it had to be fixed here rather than deferred — see
"Fixing the plural/singular table-name mismatch" below for the five sibling
repos that had the same problem and are now fixed too.

**Threading the caller's identity to the repository layer**: several of the
methods above (`SearchAccountContacts`, `SearchProjectContacts`,
`GetProjectContact`) accept a `callerEmail string` parameter that reaches
the repository layer but is **not yet used to restrict any query** — added
at explicit request, so a future authorization decision (e.g. restricting
an `EXTERNAL` `user_type` caller to only the accounts/projects they are
themselves a contact on) has the caller's identity already available at the
SQL-query-writing layer without needing to re-plumb it through every layer
again. `resolveCallerEmail` (`account_contact_service.go`) is the shared
helper: decodes `x-user-id-token`'s `email` claim without a `"user"` table
lookup, since nothing on these paths needs the caller's platform id today,
only their claimed email.
