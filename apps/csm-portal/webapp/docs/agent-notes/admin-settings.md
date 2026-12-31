# Admin and settings pages

Read when changing a user profile (identity id, activate and deactivate), Rota Settings and Alert Settings for SME teams, Internal accounts, the Audit log, or Add deployed product.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## A user's Asgardeo ID (Users > a user's profile)

The details card shows the user's Asgardeo UUID with a copy icon (`components/CopyableValue`: monospace value, icon turns into a tick after copying, "Couldn't copy" when the browser refuses, "Not available" and no icon when the profile carries no `asgardeoUserId`). The backend sends it for staff and for external contacts when the SCIM lookup found an account; it is absent otherwise, which is why the cell is always shown rather than hidden. The Users list search box also accepts a pasted Asgardeo ID or user ID (see the backend's "Searching users by Asgardeo ID"); the webapp sends it as the plain `searchQuery`, with no client-side UUID detection.

## Activating / deactivating a user (Users > a user's profile)

`ActiveToggle` (in `UserProfilePage.tsx`, keyed by `user.id` like the Asgardeo ID cell) puts a "Deactivate user" / "Activate user" button on the right of the header, opening `SetUserActiveDialog` (`PATCH /users/{id}` with `{active}` through `usePatchUser`, which also invalidates the users list). Admin only (`usePortalAccess().canSetUserActive`, same gate as the backend's `PermAdmin` check on that field), and not shown on the signed-in admin's own profile (`useSafeCurrentUserId`): the backend refuses self-deactivation, and hiding it avoids offering a button that can only fail. The button follows `user.active`; it is absent when the profile carries no `active` value.

## SME Git issue teams live in Rota Settings, their call settings in Alert Settings

The SME Git issue teams (the teams a P0 Git issue in their repository calls: `sme_git_issue_team`) have
an SME roster (L1-L3, Day and Night windows), rostered on the Roster tab like any team. Their people
are kept apart from team members everywhere else, so:

- **On screen they are "Product SMEs" (hint "CRE cases")**; SME's other teams, the product cloud
  teams SRE escalates incidents to, are "Cloud SMEs" (hint "SRE incidents"). Under SME, Rota Settings
  shows the two apart in both lists (`SME_KINDS`, `SmeKindGroup`): Rota Managers as two tables, Team
  members as a Cloud SMEs group (`MemberTable`, these teams left out) then the Product SMEs
  (`SmeTeamsView`: members, leads, a new team, a team's repository). The Product SMEs show under SME
  only, for whoever may change them (`canEdit` from `GET /team-schedule/sme-git-issue-alerts`) and for
  a reader of the SME group.
- A lead is called for the whole team: "Make lead" and "Also make them a lead" send `products: []`.
  There is no per-product scope in the UI any more; the endpoint still takes one.
- **Alert Settings > SME** (`SmeGitIssueAlertsPanel.tsx`) holds only the settings: on/off (first, with
  a status line that reads the channel too: On with Log only says nobody is called), channel (Call, Call and Chat card (`both`: a card at each level in the team's Chat space, the link set on the team's admin page), or Log only),
  first wait and interval, and which priorities call. The fixed rules (who is called, what stops the
  calls, the case note) sit in a closed "How the calls work" disclosure. The Roster legend names SME
  tiers "L1 level" to "L3 level" and always lists all three; the rota picker groups SME rotas into
  Cloud SMEs and Product SMEs (`SMEG_` codes) and is left off the SME Roster and This week views. In
  Rota Settings, an SME editor (`canEdit` of the SME alert endpoint) gets the SME choice without SME
  marking rights, SME teams stay out of the ordinary member table until the Product SME teams have
  loaded (SME's Team members shows "Loading SME teams…", or that they could not be loaded with Try
  again, never "No teams in this group"), and team and member writes also refresh the schedule catalogue. There are always three levels, so `rounds` is
  neither shown nor sent. P0 always calls (shown fixed); P1, P2 and P3 are switches, off by default,
  saved as `priorities` (always with P0, `smePriorities`), and called like P0. The note names the
  priorities still off (`offPrioritiesText`). An entity service that sends no `priorities` reads as
  P0 only.

## Internal accounts (Settings > Internal accounts, admin only)

`features/csm-admin/internal-accounts/`: three screens, each leading to the next. `/admin/internal-accounts` lists only the internal accounts (`POST /accounts/search` with `filters.internalOnly`) and has Create account (a dialog; entity-service refuses a name another internal account already has, 409). `/admin/internal-accounts/:accountId` shows the account's projects (the shared `useAccountProjects`) and Add project (`POST /accounts/{id}/projects`, an Internal App Support project). `/admin/internal-accounts/:accountId/projects/:projectId` lists the project's people (the shared `useSearchProjectContacts`) and Add user (`POST /projects/{id}/contacts`, roles Portal user, plus Admin when ticked). A create moves on to the new account or project. The three write routes are `PermAdmin` on the backend; the route guard and tab filter are only the same check for the UI. The backend and entity service decide what is refused (a repeated name or key, an address outside the allowed domains) and the dialogs show their message as is.

## Audit log (Settings > Audit log, admin only)

`features/csm-admin/audit-log/`: `CsmAuditLogPage` has two parts. **Log** (`AuditLogViewer`) is the audit log newest first with filters (table, record id,
field, action, changed by exactly as logged, a UTC day range that opens on the last 7 days and may not exceed 366). Typed filters apply on Search, not per keystroke; choosing an Action from the list searches at once. The log's **Copy link** searches the filters in the form first, so the link and the results agree. Picking a table the schema has lists its columns (and `__row__`) as the Field suggestions. The searched filters are also in the address (`table`, `record`, `field`, `action`, `by`, `from`, `to`), so the page can be shared; an unusable value falls back to the opening filter. An entry's **Copy link** adds `entry=<id>` over a one-day window of its table, record and field, so the search does not depend on the opener's filters. A record changed many times that day on one field can still push it past the first page, and then the screen says it is not in these results; a lookup by id would close that gap.
Paging is by cursor, through `TablePagination` with `count={-1}` (the log is large and growing, so there is no total): previous, next and first buttons and rows per page, no last button, the range counts only the rows on the page (`nextCursor` from the server; the page keeps
the stack of cursors it came through). A delete is one `__row__` entry holding the whole old row, or, in older rows, one DELETE entry per column; the screen shows both. A masked column's value arrives as the string `"[hidden]"`.
**Audit settings** (`AuditedTablesPanel`; the tab was called "Audited tables" until it was clear it lists every table) lists every table of the schema as Audited, Stopped or Not audited. Nothing is changed from it directly: **Request to start / Request edit / Request stop / Request to turn on** each send `POST /audit-log/requests` (`START`, `EDIT`, `STOP`, `RESUME`) and the screen says another admin has to approve it. A table with a request waiting shows "Waiting for approval" and its buttons are off (the server allows one open request per table). The tab filters and pages in the browser instead: the server returns every table at once (a few hundred), so it uses `TablePagination` (25, 50 or 100 a page), going back to page 1 when the search, status or sort changes. The sort is newest set up first by default (`registeredOn`, the first time a table was registered), or oldest first, or by name; a table never set up has no date and comes last.
**Requests** (`AuditRequestsPanel`, the tab label carries the number waiting) lists the requests, waiting ones by default, with a status filter and the same `TablePagination`. On a request somebody else made: **Approve** (the dialog says what will happen first, then makes the change at once) and **Reject** (a note is required); on your own: **Cancel request** only (compared with `useCurrentUser().user.email`, ignoring case). That is a convenience: the server refuses the asker approving or rejecting, and anyone but the asker cancelling, and the dialog shows its reason. A request nobody decides expires after 7 days. The list is 200 at most; when older ones were left out (`truncated`) the tab says so and the status filter narrows it. If the check for waiting requests fails, the Audited tables tab says so instead of showing none waiting. **Copy link** on each request row copies `<page>?view=requests&request=<id>` for another admin (`auditShareUrl`, `useCopyLink`): the page reads `view` for its first tab and `request` for the row to mark. A linked request opens the list on All (it may be decided or expired), goes to the page that holds it and marks it (`aria-current`); one not in the newest 200 gets a note saying so. Nothing new is allowed by the link: the page and the backend stay admin-only and the asker still cannot approve their own request.

- **Choose the columns before the first request** (`AuditTableSettingsDialog`): a value that has been logged cannot be taken back. A column is left out (nothing
  recorded) or hidden (recorded as changed, value not kept), never both; a key column can be neither, and a binary column is never logged.
- Admin only in three places: the tab filter in `CsmAdminLayout`, `CsmAuditLogRouteGuard`, and `PermAdmin` on every backend route. The rows hold old and new values
  of everything audited, so nothing from them is stored in the browser or logged.
- Entity-service serves it only with `CSM_AUDIT_LOG_ENABLED=true`; without it the page shows "not available" on the tables call and an error on the log.

## Add deployed product: what the project's type decides

`CreateDeployedProductDialog` (Deployments, a deployment's products) reads the project type's name from the project metadata (`deployedProductProjectKind` in `csm-projects/utils/deployments.ts`, exact match on the name) and offers by class: Internal App Support takes `internal_app` products only, with no version; Cloud Support and Cloud Evaluation Support take `service` (cloud) products only, with no version (the payload has no `versionId`; cores, TPS and category stay); every other type takes `software` products only, with a required version. While the type is unknown every product is listed and the entity service is the guard. The picker narrows what is offered; the entity service decides what is accepted, and it still accepts a version for a cloud product and a cloud product elsewhere when sent with one, so do not read the picker as the rule.
