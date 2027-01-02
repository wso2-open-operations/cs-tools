# Permission gating exceptions and role-specific views

Read when adding or changing anything keyed on `usePortalAccess()`, a role (`viewer`, `product_team`, and others), `visibleCaseTypes`, `useRouteTabs`, Feature Preview, the not-yet-entitled shell, or the product catalogue (`features/csm-products`: who may edit, how edits are sent, and the wire formats), even when no permission changes.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Deliberate frontend gating exceptions (continues the "Frontend permission gating" section kept in `CLAUDE.md`)

**Add User** (`CsmUsersPage.tsx`'s "Add user" button, `AddUserDialog.tsx`) is a second deliberate
exception, gated on `usePortalAccess().canCreateUser` (`portalAccess.ts`) — `admin` only, unlike
every other flag on `PortalAccess`, which `cs_engineer` also holds. Here the backend genuinely
does enforce it (`POST /users` requires `PermAdmin` — see `apps/csm-portal/backend`'s own `CLAUDE.md`),
so this isn't the same "no backend to fall back on" situation Dashboard Builder was — it's client-side
gating on top of a real server-side gate, by explicit choice rather than by the show-and-let-it-reject
default. If a future admin-only action is added, default to the show-and-reject norm unless there's a
specific reason (as here) to also hide it.

**The Product discussions lead dashboard** (`/dashboard/product-discussions`, `ProductDiscussionDashboardPage.tsx`, nav node
`dashboard.product-discussions`) is another such exception: hidden (nav tab and route, via the node's
`requires: "canViewProductDiscussionDashboard"`) unless the caller holds `cs_lead` or `admin`. The backend
enforces the same (`PermViewProductDiscussionDashboard`, 403 otherwise), so this is client-side hiding on top
of a real server-side gate. `cs_lead` is deliberately not in `ROLES_THAT_GRANT_ACCESS`: it opens only
this page and grants no view access of its own.

**Editing a project's closure state** (`CsmProjectDetailPage.tsx`'s pencil icon next to the "State"
chip, `EditProjectClosureStateDialog.tsx`) is a third such exception, gated on
`usePortalAccess().canUpdateProjectClosureState` — `admin` or the `project_state_manager` role (which
grants nothing else and no read access, so it is left out of the roles that let someone into the
portal), and so is the "Exclude this project from automatic closure" switch (`canUpdateProjectSuspensionOverride`, same two roles). The backend genuinely enforces both too: `PATCH /projects/{id}` narrows its `closureState` and `suspensionProcessOverridden` fields to
`PermManageProjectClosureState` in-handler while every other field on the same route stays at the ordinary write
permission (see `apps/csm-portal/backend`'s own `CLAUDE.md`, "PATCH /projects/{id}: closureState
requires PermManageProjectClosureState") — hiding the pencil icon for a `cs_engineer` just avoids offering an action that
would 403 for them.

**Escalation access** (Settings > User management > Escalation access, `CsmEscalationAccessPage`) is admin only,
gated on `usePortalAccess().isAdmin` (the nav node's `requires: "isAdmin"` hides the tile, the page also renders the
403 page): an admin adds or removes the people who may de-escalate any case besides each case's ABT team leads. The
backend enforces the same (`PermAdmin`). `CsmCaseDetailPage` shows De-escalate to a named person (`deescalators`) whatever their roles, and to a team lead
(`teamLeads`) only with an escalation role (`canEscalate`), matching the backend (`useGetCsmCaseEscalations`), and the mutation hook refreshes those histories.

**Skills** (`features/csm-skills`, `/skills`) hides two tabs by explicit product decision, on top of a real backend
gate: **Skill Directory** and **Administration** (Requests / Skills / Categories sub-tabs) render only for the
matching capability from `GET /skills/me/capabilities` (`useSkillCapabilities`: `canViewDirectory`,
`canReviewRequests`, `canManageCatalogue`; entity-service resolves each from the admin roles plus its own configured
role list, so who does which task is configuration, not code). There is no 403 probe and no `isAdmin` check any more;
an old `?tab=manager` link lands on the directory. **All Skills** (`SkillCatalogueBrowser`) is a category tree
(`SkillTree`, built by `utils/skillTree.ts`; the whole active catalogue is read page by page with the search sent to the
backend) beside the selected skill (`SkillDetailPanel`, kept in the URL as `?skill=`): what it covers, its levels, "On
your profile" or "Add to my skills", and, **only with `canViewDirectory`**, the people who hold it (the directory search
with that one skill as its criterion; a person opens `PersonSkillsDrawer`). Without it the panel says the people list
needs directory access and nothing is asked for. Administration › Skills (`AllSkillsTab`) is the catalogue managers'
list: create, edit, (de)activate, inactive skills, holder counts. The backend sends inactive skills/categories and
holder counts only to a catalogue manager, so the tree never has them to hide. A skill the
catalogue lacks is requested (`RequestSkillDialog`, with a live duplicate check) and reviewed in
`ReviewSkillRequestDialog`; approving adds it to the requester's profile at the requested level. Filtering and paging
for the catalogue, the directory and the request queue are always sent to the backend, never done in the browser.

**Product catalogue** (`features/csm-products`, Settings ▸ Product catalogue at `/admin/product-catalog`, tabs Products and Release lines; the old top-level `/products` links redirect there; the tab, its pages (`ProductCatalogRouteGuard`) and its help topic are shown only to `canManageProductCatalog`) is another deliberate exception, on top of a real backend
gate: every edit control (Add product, Add product version and each product's Add version action, the Edit pencil,
New release line, and the Retire action inside each edit dialog) renders only for `usePortalAccess().canManageProductCatalog` (`product_catalog_manager` or `admin`). The
backend's `PermManageProductCatalog` refuses the catalogue write routes of the products API (`POST /products`,
`POST /products/{id}/versions`, `PATCH`/`retire` on `/product-versions/{id}`, `/release-lines`) to anyone else, so for a
reader each control would only ever 403. A save applies at once (there is no draft step): a PATCH carries only the
changed keys (`utils/catalogChange.ts`), and the backend applies a version's listing-wide fields to every live
deployment-profile row of the version (the rows sharing its `publicId`, or for an unpublished version the live rows
with the same product and version), in one transaction, which the edit dialog spells out before saving. The edit
dialog sends one PATCH with only the fields it changed (`buildVersionEditPayload`: support status and EOL dates up front, release date and publishing settings under a collapsed "Advanced"), and one retire call
for the whole version; Add version creates every profile in one call. The API sends dates as RFC 3339 timestamps
and the support status upper case; `utils/catalogWire.ts` turns them into the `YYYY-MM-DD` / lower-case shapes
the feature works with, in the read hooks only. The Catalogue never lists cloud (SaaS)
products or end-of-life products (every version retired or discontinued), nor retired or discontinued versions or
retired release lines, so there is no Restore (`isListedProduct`, `listedVersions`, `utils/catalogProducts.ts`). Adding a version pre-fills
its publishing settings from the product's latest live version (`listingFormFrom`), shown openly under "Publishing" (on a release-date tie the "All In One" row, then the lowest `publicId`, so a profile that
is its own listing is not copied), and creates one row per deployment profile in a single
`POST /products/{id}/versions` (`useAddCatalogVersion`); if the product's versions fail to load, the dialog warns
instead of prefilling. A refusal's message is shown inside the
dialog; a success closes it and goes to `useSuccessBanner`.

**Product catalogue** (`features/csm-products`, Settings ▸ Product catalogue at `/admin/product-catalog`, tabs Products, Services, Apps and Release lines; Add product and Add product version sit above the tabs in `ProductsLayout` (Add product opens on the open tab's class), and Services and Apps (`CatalogProductNamesPage`) list only the names of the catalogue products of class `service` and `internal_app`; the old top-level `/products` links redirect there; the tab, its pages (`ProductCatalogRouteGuard`) and its help topic are shown only to `canManageProductCatalog`) is another deliberate exception, on top of a real backend
gate: every edit control (Add product, Add product version and each product's Add version action, the Edit pencil,
New release line, and the Retire action inside each edit dialog) renders only for `usePortalAccess().canManageProductCatalog` (`product_catalog_manager` or `admin`). The
backend's `PermManageProductCatalog` refuses the catalogue write routes of the products API (`POST /products`,
`POST /products/{id}/versions`, `PATCH`/`retire` on `/product-versions/{id}`, `/release-lines`) to anyone else, so for a
reader each control would only ever 403. A save applies at once (there is no draft step): a PATCH carries only the
changed keys (`utils/catalogChange.ts`), and the backend applies a version's listing-wide fields to every live
deployment-profile row of the version (the rows sharing its `publicId`, or for an unpublished version the live rows
with the same product and version), in one transaction, which the edit dialog spells out before saving. The edit
dialog sends one PATCH with only the fields it changed (`buildVersionEditPayload`: support status and EOL dates up front, release date and publishing settings under a collapsed "Advanced"), and one retire call
for the whole version; Add version creates every profile in one call. The API sends dates as RFC 3339 timestamps
and the support status upper case; `utils/catalogWire.ts` turns them into the `YYYY-MM-DD` / lower-case shapes
the feature works with, in the read hooks only. The Catalogue never lists cloud (SaaS)
products, retired versions or retired release lines, so there is no Restore (`catalogListings`, `utils/catalogProducts.ts`).
Discontinued versions are listed and filterable (many are on the Support Matrix), including products whose versions are
all discontinued; only Add version leaves out end-of-life products (`isListedProduct`). Adding a version pre-fills
its publishing settings from the product's latest live version (`listingFormFrom`), shown openly under "Publishing" (on a release-date tie the "All In One" row, then the lowest `publicId`, so a profile that
is its own listing is not copied), and creates one row per deployment profile in a single
`POST /products/{id}/versions` (`useAddCatalogVersion`); if the product's versions fail to load, the dialog warns
instead of prefilling. A refusal's message is shown inside the
dialog; a success closes it and goes to `useSuccessBanner`.

**`AddUserDialog.tsx` only collects an email — there are no first/last name fields.** The backend
(`apps/csm-portal/backend`'s own `CLAUDE.md`, "Creating a user") looks that email up in SCIM and fills
`firstName`/`lastName`/phone from that record; a 400 from SCIM having no matching user (or a match with
no name on file) surfaces in the form's error banner like any other create failure. This is a different
mechanism from the token-sourced `cs_engineer` auto-provisioning on `GET /users/me` (same backend
doc) — that path has the-caller's-own token to read from, this one doesn't (the admin is creating a
row for someone else's email), so it has no choice but to ask SCIM.

`AddUserDialog.tsx` has two independent role-shaped controls that must not be confused with each
other. One narrower, required control: **"User type" (Internal/External)**, defaulting to **Internal**
(`EMPTY_FORM.userType`). entity-service's `user_type` has no plain settable
column — it's derived by a DB trigger from role membership (`recompute_user_type`, migration 0011) —
so this selector works by sending exactly one of `roles: ["internal"]`/`["external"]` on submit, not a
`type` field on the wire; `external` (not `customer`/`partner`/...) is the role every
externally-onboarded contact actually holds, so that's the one this form sends for "External" rather
than a finer-grained refinement it has no way to know at creation time. This was added because the
form previously sent no `roles` at all, so every user it created resolved to `user_type =
NOT_AVAILABLE` (entity-service's trigger fallback) — a real, silent data-quality gap, not a
hypothetical one.

**Selecting "Internal" requires a `@wso2.com` email** — the form blocks submission and shows the
constraint inline (`internalEmailViolation` in `AddUserDialog.tsx`) rather than letting the request
round-trip to find out. This is a display-consistency check only, the same relationship the inline-image
redaction section below describes for its own frontend mitigation: entity-service's `userService.CreateUser`
enforces the identical rule server-side (see that repo's own `CLAUDE.md`), and is what actually
protects the database regardless of what this form does or doesn't check.

**"External" is temporarily disabled** (`USER_TYPE_OPTIONS`'s own `disabled: true`, rendered via
`MenuItem`'s `disabled` prop with "— currently unavailable" appended to the label) — both
entity-service and `apps/csm-portal/backend` reject creating an external-type user regardless of what
this form sends, so there is currently only one real, selectable choice in this dropdown. This is
meant to come out once external-type creation is ready; see entity-service's own `CLAUDE.md` for the
full reasoning.

The second, independent control is **"Portal roles"** — a checkbox per role `GET /roles/grantable`
reports, rendered only when that list is non-empty (`useGetGrantableRoles`, fetched only while the
dialog is open). Selected keys go out as `grantRoles` on submit, a completely separate field from
`roles` above: `roles` only ever shapes entity-service's `user_type`, `grantRoles` only ever grants
Asgardeo-backed portal permissions (`cs_engineer`, `escalator`, ...) via SCIM, once the user already
exists — see `apps/csm-portal/backend`'s own `CLAUDE.md`, "Granting portal roles on user creation", for
the full backend mechanism. This frontend never learns the real identity-provider role name/id behind
a key; `grantableRoleLabels.ts` maps each key to its own display label (falling back to a title-cased
version of the raw key for one this map hasn't been updated for yet, rather than hiding it). Protected
the same way the rest of this dialog already is: **admin-only on both ends** — `GET /roles/grantable`
and `POST /users` share the identical `PermAdmin` gate on the backend, and on this frontend the section
only ever renders inside `AddUserDialog`, which `CsmUsersPage.tsx`'s own `canCreateUser` check already
keeps out of a non-admin's reach entirely (see the "Add User" exception at the top of this section) —
no second, redundant permission check was added inside the dialog itself.

**Editing an existing user's portal roles** (`UserProfilePage.tsx`'s pencil icon button next to "CSM
Platform roles" — a plain `aria-label="Edit roles"` icon button, `<Pencil size={14} />` —
`EditUserRolesDialog.tsx`) reuses `AddUserDialog.tsx`'s own "Portal roles" machinery
(`useGetGrantableRoles`, `grantableRoleLabel`) against `PATCH /users/{id}/roles`
(`usePatchUserRoles.ts`) instead of duplicating it — the backend's own `GrantableRole`/SCIM mechanism
(see `apps/csm-portal/backend`'s `CLAUDE.md`) is shared between the two. The boxes start ticked for the
roles the user holds (`user.csmPlatformRoles`) and stay editable: ticking an unheld role grants it,
unticking a held one revokes it, and one Save sends both. **Only what changed is sent** — newly ticked keys
as `add`, newly unticked as `remove` — so a held role the dialog can't list (not in `GET /roles/grantable`)
is never touched. The dialog keeps only the boxes the admin toggled (`desired`) and reads every other box
from the profile query, so it follows the refresh a save triggers. Unlike `AddUserDialog`, this icon is
**shown unconditionally** rather than gated behind `usePortalAccess()` — the default "show the action,
let the backend reject" norm from the top of this section, not a deliberate hide-it exception: there's
no reported reason yet to hide it from a non-admin the way `canCreateUser`/
`canUpdateProjectClosureState` are. The backend reports per-role success (`added`/`removed`/`failed`,
HTTP 200 or 207 — both resolve as an ordinary success response, the dialog reads the body to tell a
partial failure from a full one), so a partial failure drops only the changes that went through and
leaves the failed box(es) toggled for a quick retry rather than clearing the whole form. This section
only ever renders for a wso2.com-email target (`showCsmPlatformRoles`) — same gating as "CSM Platform
roles" itself, since a non-wso2.com account can't hold an Asgardeo-backed portal role in the first place.

**Making an existing user internal** (`UserProfilePage.tsx`'s pencil icon button next to "Customer
Portal roles"/"Platform roles", `aria-label="Make user internal"`, `MakeUserInternalDialog.tsx`) is a
fourth deliberate hide-it exception, gated on `usePortalAccess().canMakeUserInternal` — `admin` only,
same shape and same reasoning as `canCreateUser`/`canUpdateProjectClosureState`: the backend genuinely
enforces it too (`makeInternal` on `PATCH /users/{id}` is narrowed to `PermAdmin` in-handler — see
`apps/csm-portal/backend`'s own `CLAUDE.md`). Shown only for a `@wso2.com` target (`isWso2Email(user.email)`)
that isn't already internal — there's nothing to do once a user already is, and a non-wso2.com address
can never become internal regardless of who asks (entity-service's own enforcement, not this frontend's).
The dialog is a plain confirm/cancel (no fields to fill): confirming calls `usePatchUser` (`PATCH
/users/{id}` with `{makeInternal: true}` — the same hook/route the team-lead phone-number update
already uses; a dedicated `POST /users/{id}/internalize` was the first design, folded into this existing
endpoint once it was clear it could serve the same request), which grants the "internal" role and revokes
the external-side role set (external/customer/partner/customer_admin/partner_admin) on the backend — the
only way to actually change `userType`, which entity-service derives from role membership rather than a
plain settable column (same `recompute_user_type` trigger `AddUserDialog.tsx`'s own "User type" selector
already has to work around, see above). On success, invalidates the profile query so the "Customer
Portal roles" chips refresh (Internal, External/Customer/Partner gone) without a manual reload.

**`PermissionsCard` (the component that owns `makeInternalDialogOpen` and renders both
`MakeUserInternalDialog`/`EditUserRolesDialog`) is keyed by `user.id`** in `UserProfilePage.tsx` —
found on review: the `people/:id` route doesn't remount on a param change alone, so without the key,
navigating from one user's profile straight to another's (the cached-data case, no loading state in
between) kept the previous user's dialog-open flag and mutation result. A success message could then
read "`<other user's email>` is now internal" for a confirmation that only ever applied to the
original user. Keying the component that owns the open state (not just the dialog itself) is what
resets both together — keying only the dialog would leave the open flag set and have it reopen for
the new user with no action taken.

**ABT case alert spaces** (`ABTCaseAlertSpaces.tsx`, `useABTAlertRules`): a section of Alert Settings → CRE →
Settings, after "When each step is called". An ABT's Team lead or an America/Americas lead, who has no CRE Settings
view, gets it on the CRE tab instead (`CasePagingTab`, `standalone`), with its own "Submit ABT changes". The tab
renders it only once the alert settings have loaded and give no CRE settings view, and `standalone` renders nothing
until the list has loaded with `canView` (nothing on an error either), so other readers never see it.

- **Who.** entity-service decides. A CRE manager, the America lead or an Americas Team lead manages every space; an
  ABT's Team lead only their ABTs' (`abtTeams` lists only those, `canManageEveryAbt` false, so the picker has no
  "All ABT teams" or "No ABT assigned"; other spaces have `canEdit` false and show "View only"). Anyone
  else gets `canView` false and empty lists (or a 403 from an older build), which the hook turns into `null`, so the
  section renders nothing (a 404, before entity-service has the route, too). Tests that render CRE settings mock
  `../api/useABTAlertRules`.
- **Webhook URL.** A create or change carries it, so the space mutations use `gcTime: 0`: React Query drops them,
  URL included, once nothing shows them, not after the default five minutes.
- **Pending changes.** Add, change and remove are drafts (`abtSpace`, `deleteABTSpace` in `caseAlertDrafts.ts`) saved
  by Submit; `draftKey` tells apart two new spaces for one ABT. A removal carries any pending edit (`restores`), and
  `drop` in `CaseAlertDraftsProvider` brings it back from any list. Removing a space already removed counts as done,
  and once the list shows it gone, no Submit bar or summary lists or counts it (`isGoneABTRemoval`).
  CRE's Submit saves ABT changes after every other change (`submitOrder`), so a refused one (a 409) never keeps a
  room, redirect or value change from saving; with no ABT change the order is the order they were made in.
  Saving the dialog unchanged adds no change. A change holds only the fields that differ from the space as opened
  (`changedFields`), so it never undoes another lead's change to the rest; `shown` keeps the whole space for display.
  Options go whole, so each change also sends `expectedUpdatedOn` (the space's `updatedOn` when the edit began; a
  change made on top of a pending one keeps that one's). If the space changed since, entity-service answers 409 and
  saves nothing; Submit shows its message and keeps the change. Such a stale change reads "Changed by someone else
  since", and Edit opens the space as it is now (`asSaved`), with a note, replacing the stale change.
  A successful write updates the cached list before Submit clears the change, unless the cached space is newer (a
  late answer never puts back an older space); the list is read again after every write, failed ones too. Row Undo
  is off while Submit runs. Send test is immediate.
- **Dialog.** A new space starts on "Choose an ABT…" (`CHOOSE_ABT`): every ABT is a choice, never the default.
  If a list read drops the ABT a new space had chosen, the picker goes back to `CHOOSE_ABT`, so what it shows is
  always what would be saved.
  One grid (`.abt-matrix`): a switch per alert and a column per severity; an off row keeps its cells, disabled. Under
  each SLA alert, `SLACheckpoints` holds 1–3 levels (`MAX_SLA_LEVELS`, any 5% from 10 to 100), added by a select plus
  an Add button (arrow keys add nothing), starting at 50/75/100. A team a sync stopped being an ABT is kept and shown
  as "<name> (no longer an ABT)"; never let a missing team fall back to "All ABT teams", which would widen the space.
- **No ABT assigned.** A space for cases with no ABT team (`noAbt`, team null), offered after "All ABT teams"
  (`NO_ABT_VALUE` in the picker) to whoever may pick every ABT, and sorted right after every ABT's spaces. Its scope
  goes as `noAbt: true` alone, never with a `teamKey`; moving it back sends any `teamKey` ("" included), and
  `changedFields` never sends `noAbt: false`. Sentences use `theSpace`/`spaceFor` ("the space for cases with no ABT").
- **Table.** `optionGroups` gives a space's alerts, one line per group (cases, security reports, escalations); each row shows its last test; the summary counts changes not
  submitted; a pending edit of a space removed elsewhere shows as such, with only Undo. A row's Undo moves focus to
  its Edit (else Remove, else Add when the row is gone). Send test's name starts with its text ("Send test to …").
- **Playwright:** `tests/e2e/specs/team-schedule/abt-case-alerts.spec.ts` (needs `E2E_POSTGRES_CONTAINER`). Its
  locators are the dialog's accessible names: rename one, update it.

## `visibleCaseTypes`'s eligibility flag must mirror the exact backend permission, not a related-but-narrower one

`CsmIssuesView.tsx`/`useQuickCaseSearch.ts` build an unlocked, multi-type search's "every type" fallback from
`visibleCaseTypes(canViewSecurityReportCases)` (`caseType.ts`) — `entity-service`'s `/cases/search` 403s the
WHOLE request, not just the one type, when the type filter names `security_report_analysis` and the caller
lacks the backend's `PermViewSecurityReportCases`. **Reported live**: a plain `viewer` searching a project's
Work items tab by a security report's own case number got no results at all — the fallback used
`canUseSecurityCenter || canUpdateDeleteAnyComment` (mirroring the backend's narrower `PermViewSecurityCenter`,
which `viewer` does not hold), while the backend's *actual* gate for this search,
`PermViewSecurityReportCases`, deliberately also grants `viewer` (per that permission's own doc comment in
`apps/csm-portal/backend/internal/handler/access.go`: "Viewer needed read access to these cases ... without
also gaining `/products/vulnerabilities` access"). So a `viewer`'s *explicit* `type=security_report_analysis`
filter already worked (the backend allowed it); only the *default*, unfiltered "every type" fallback silently
excluded it, since that one frontend check was never updated when the backend permission was split off —
noted at the time as "an API-only change, no webapp/nav change alongside it." Fixed by adding a dedicated
`PortalAccess.canViewSecurityReportCases` flag that mirrors `PermViewSecurityReportCases` exactly (`viewer ||
cs_engineer || admin || comment_updater || security_team`), used in place of the narrower pairing everywhere
`visibleCaseTypes` is called. The lesson generalizes: when a frontend eligibility flag exists specifically to
keep a multi-type/unfiltered search from being rejected, it must mirror the *exact* backend permission that
search actually checks — not a nearby, semantically-similar one that happens to cover most of the same roles.

**The same mismatch recurred one layer up, in the route guard.** The fix above made a `viewer` able to see a
security report row in a project's Work Items list, but clicking it still bounced to the Dashboard — reported
live. `caseTypeDetailBasePath` (`caseType.ts`) routes a `security_report_analysis` case's detail page to
`/security-center/security-reports/:caseId`, and `csmNavItems.ts`'s `security-center.reports` node (the
Security Reports tab) is what's supposed to own that path, but its `routes` array only listed
`/security-center/reports` (its own create route) — a different literal segment, not a typo of it; nothing
matched the detail path except the parent `security-center` node, gated by the section's own
`canUseSecurityCenter`. Fixed by adding the missing route prefix *and* giving this node its own
`requires: "canViewSecurityReportCases"` (the same broader flag the search fix above already established) —
`FeatureRouteGuard` resolves a path's gate from the single most-specific matching node, not an AND of the
whole ancestor chain, so this only widens the detail-page deep link; the section's own landing page and tab
strip are reached through the bare `/security-center` pathname, which this child contributes no route prefix
for, and stay gated by `canUseSecurityCenter` as before. The create route (`/security-center/reports/new`)
shares the same node and is incidentally widened too, but stays correctly blocked by its own, separate
`RequireWriteAccess` wrapper. The lesson generalizes once more: a frontend permission mismatch of this shape
rarely lives in just one place — the list visibility, the route guard, and any other gate the same page passes
through each need their own check against the *exact* backend permission, not an assumption that fixing one
fixes the page.

## `useRouteTabs`: must read `PortalAccess`/Feature Preview itself, not rely on its caller to

`useSectionTabs.ts`'s shared `tabsFor` helper used to call `visibleNavChildren(section)`/`featureState(node.id)`
with **no `access` and no Feature Preview overrides at all** — not even for `useRouteTabs`, the flavour behind
every route-backed tab strip (Customers, Settings, Dashboards, Knowledge). A `requires`-gated tab (e.g.
`dashboard.my`, `requires: "canWrite"`) was therefore dropped from `allTabs.tabs` purely on the deployment's
`CSM_PORTAL_FEATURE_OVERRIDES` state, before any capability check or admin preview promotion ever ran — so
marking a tab `"hidden"` to preview it later (the intended Feature Preview workflow) silently never worked:
an admin who switched it on in their own Feature Preview dialog still couldn't see it, because the tab was
excluded one layer up, inside `tabsFor` itself, before `CsmDashboardsLayout`'s own (separate, and in practice
redundant) capability filter ever ran. Reported live as "I enabled it in Feature Preview but still can't see
it". Fixed by having `useRouteTabs` read `usePortalAccess()`/`useFeaturePreviewOverrides(useSafeCurrentUserId())`
itself (mirroring how `CsmSideBar.tsx`/`QuickNav.tsx` already do it) and thread both into `tabsFor`, which now
also exposes `isPreviewedOnly` (`featureFlags.ts`) so each resolved `SectionTab` carries `previewedOnly: boolean`.
`CsmDashboardsLayout.tsx` was simplified in the same change — its own post-filter re-deriving `activeKey` is
now redundant, since `useRouteTabs` already returns the fully-resolved, capability-and-preview-aware list.

**`usePathSectionTabs` (Operations, Security Center) now reads access/preview the same way, and so do its two
plain helpers `firstEnabledPathTab`/`enabledPathTabKeys` (both take optional `access`/`previewOverrides`,
which `LegacyQueryTabRedirect` in `SectionTabs.tsx` supplies from `usePortalAccess()`).** This was originally
scoped to `useRouteTabs` alone because Operations/Security Center had no `requires`-gated child tabs — that
stopped being true once the `product_team` role gave Operations tabs their own `canUseOperations` `requires`
(see "`canViewIncidents`" below): without it, the bare `/operations` and a legacy `/operations?tab=service_requests`
link both resolved the first tab in nav order for a product_team-only caller, who the route guard then bounced
straight off it. Only `useQueryTabs` still resolves from `CSM_PORTAL_FEATURE_OVERRIDES` alone — nothing it
backs has a `requires`-gated child tab, so widening it too remains a separate, deliberate change.

**A tab visible only via an admin's own Feature Preview toggle now gets a distinct, filled "Preview" chip**
(`SectionTabs.tsx`, `tab.previewedOnly`) — solid, in the theme's own primary (button) colour
(`color="primary" variant="filled"`), deliberately different from the WIP tab's outlined `color="warning"`
chip, so an admin previewing a still-restricted feature is never left thinking "I can see this" means "this
shipped for everyone." The tab itself stays fully enabled and clickable (unlike a WIP tab, which is
`disabled`) — only the chip marks it as preview-only. `isPreviewedOnly` (`featureFlags.ts`) compares `id`'s
resolved state WITH the real preview overrides against its state with none, rather than checking
`previewOverrides[id]` directly — a parent node can be promoted purely because one of its own DESCENDANTS was
previewed (`featureState`'s own `hasPreviewedDescendant` promotion), with no override on the parent itself,
and the direct check misses that case entirely (found by a CodeRabbit review on the PR that introduced this).

**The sidebar carries the identical badge** (`CsmSideBar.tsx`, `Sidebar.ItemBadge color="primary"`) on a
top-level item, a submenu parent (the same descendant-promotion case), and a submenu child — the same
`isPreviewedOnly` call, same three render paths `featureState(..., "wip")` already has its own WIP badge/dim
treatment in. A sibling descendant that is not itself previewed, under a still-hidden ancestor, is not
rendered at all (not a bug — it inherits "hidden" the same as it always did); only the admin's own previewed
node(s) get resurrected.

**Stop call alerts** (`features/csm-operations`: `useCallAlertStops.ts`, `StopCallAlertsDialog`, `StopCallAlertsPage`) is one more hide-it exception on top of a real backend gate. There is no header button any more: on the case and incident pages the only way is **Stop calls** inside the **Call alerts** tab. The tab (`CallAlertsTab`, `useCallAlertChains.ts`, `utils/callAlertChains.ts`) renders only when `useCallAlertStopPermission(targetType)` (`GET /call-alert-stops/permission?targetType=case|incident`) answers `canStop: true` (a 401/403 reads as false, and so does a 404, which means the backend or entity-service has no stop endpoint yet, as while a deploy is still going out; any other failure throws, so the query retries once and is never cached as a "no"; when it still errors the tab shows anyway with "We couldn't check whether you may see call alerts." and Try again, and a `?tab=call-alerts` link is kept). The backend decides per kind: the portal admin and the CRE and CS heads on both, a CRE rota admin or the Americas Team Lead on a case, an SRE rota admin on an incident, so the page asks with its own type and never the bare question. Never on an announcement, and a `?tab=call-alerts` link falls back to Activities once the answer is a definite no (while it loads the strip selects nothing). The tab is keyed by the record id so an open stop dialog never survives a move to another record, and the dialog closes (and stays closed) when its kept-alive case tab goes into the background (`useIsCaseTabVisible`, adjusted during render). The dialog posts `POST /call-alert-stops` (`targetType` case/incident/git_issue/mail_alert, `targetId`, `reason` 3-500 Unicode code points after the service's normalisation: control-character runs become one space, then trimmed; the counter uses the same count), starts with the reason "False alarm" (`DEFAULT_CALL_ALERT_STOP_REASON`, editable) and shows the backend's message inline on a refusal until the reason (or any field on the page) is edited. A 202 means the request was sent, so the success wording is "Stop request sent." The page `/operations/call-alerts/stop?type=&id=` is the landing of the Google Chat "stop calls" links (reads `type`/`id`, so a git issue id arrives URL-encoded), asks the permission for the type chosen on it (a denial or a failed check shows above the form, which stays so the type can be switched; Stop calls stays disabled), starts with the same reason, confirms with "Stop request sent." (no time promise) and is in no menu. The tab reads `GET /call-alert-chains` (every 15 s while a chain is running): the level being called, each level's people, times and outcomes, Stop calls while any chain is running, earlier chains folded below. With no chain running (or none listed) a quieter text button, **Stop calls anyway**, stays under the latest chain and in the empty state: a chain can ring with no snapshot here (its report can be dropped), and a stop acts on the record. On a log-only chain a "called" or "posted" step reads "Logged only (nobody contacted)" (`callOutcomeLabel(call, chain.channel)`).

## There is one app, not two — `viewer` uses the same pages as everyone else

This app used to ship a second, separately-routed app-in-an-app (`features/sales-sa`, mounted at
`/spl/*`, its own nav/shell/auth-gate) that a `viewer`-role caller landed on instead of the shared
`csm-*` pages admin/cs_engineer use — same backend data, different frontend, different look. That
split is gone: `features/sales-sa` has been deleted entirely (no "spl"/"sales-sa" naming survives
anywhere in this codebase) and every caller, `viewer` included, now lands on the same nav, the same
`/dashboard`, `/customers/accounts`, `/customers/projects` pages, and the same `CsmIssuesView`-backed
Cases list. A `viewer`'s lack of write access already renders correctly on these shared pages via the
existing `canWrite`-gated controls — no parallel read-only clone was needed.

A handful of features from that old app have no equivalent on the shared side and were relocated
(not rewritten) into their own properly-named `csm-*` feature folders, restyled to this app's table/
page conventions, but still calling the exact same backend routes they always did (`/customer-health/*`,
`/usage-metrics/*`, the Time-log report endpoint — all still gated backend-side by
`PermViewCustomerHealth`/`PermViewerAccess`/`PermUsageMetricsViewer`, see `apps/csm-portal/backend`'s
own `CLAUDE.md`): `csm-customer-health`, `csm-usage-metrics`, `csm-reports`. Four gating flags on
`usePortalAccess()` (`portalAccess.ts`) control who sees what in this merged app, and are NOT
interchangeable:

- **`isSplAudience`** — true for anyone holding the `viewer` role, regardless of what else they hold.
  Gates the Escalations and Artifacts-Repository sections added to `CsmAccountDetailPage.tsx` — invisible
  to a caller who has never held `viewer`. The SLA, Time and CS report buttons on `CsmProjectDetailPage.tsx` are not
  gated by it: anyone who can open the project sees them (their routes are `PermView` on the backend).
- **`canViewCustomerHealth`** — the Customer Health dashboard: `viewer` as well as `cs_engineer`/`admin`
  (mirrors the backend's `PermViewCustomerHealth`). Wider than `isSplAudience` on purpose, so a
  `cs_engineer` or `admin` who does not also hold `viewer` still sees it. Customer Health and Usage Metrics
  sit together at the end of the sidebar, just above Settings and Help — except for a `viewer` who is not
  also a `cs_engineer`/`admin` (`showCustomerHealthUnderCustomers`): for them Customers opens as a dropdown
  (Accounts, Projects, Customer Health) and the top-level Customer Health entry is dropped. That dropdown entry
  is a nav *shortcut* (`CsmNavNode.shortcutTo`): it owns no routes and is never a Customers page tab, so the
  route guard, Recent and Pin keep resolving `/customer-health` to the top-level node for every role. A
  shortcut does not inherit a WIP section's state and does not promote one; it is only offered while its
  section is `enabled` for the user, otherwise the owner keeps its own top-level entry (so a deployment that
  marks Customers WIP does not take Customer Health away from viewers). Feature Preview: a shortcut has no
  toggle of its own (`listPreviewableFeatures` leaves it out, `featureState` ignores a stored value for it, and
  it never counts toward its section's preview promotion); only the owner's preview reaches it. Admins never
  hold the placement flag, so an admin's preview never shows the shortcut or changes what a viewer sees.
- **`canViewUsageMetrics`** — the other deliberate exception: `cs_engineer`/`admin`/`usage_metrics_viewer`.
  A plain `viewer` with none of those does NOT get this (reported live, correcting an earlier pass that
  granted it to every `viewer`) — don't conflate it with `isSplAudience`.
- **`canViewStaffSections`** — false only when a caller's role set is *exactly* `{viewer}` (no other
  role at all). Gates Team Schedule, Knowledge, Settings, and the Chats sub-tab inside a project's Work
  Items tab (which itself relabels to "Cases" for such a caller, since there's only one sub-tab left).
  A `viewer` who also holds any other role is unaffected by this flag — it targets the narrower
  "viewer-only, nothing else" audience, not "holds viewer" in general.

Every new section/control these flags gate must default to visible for anyone who isn't newly excluded
— the standing constraint on this whole consolidation is that admin/cs_engineer's existing pages stay
byte-identical to before it.

## `canViewIncidents`: a narrower sibling of `canUseOperations`, for the `product_team` role

A dedicated role (`PORTAL_ROLE.productTeam`, `portalAccess.ts`) for internal product-team members
who need to see the Incidents tab and comment on incidents, but nothing else under Operations (change
requests, problems, outages, service requests, runbooks) — mirrors the backend's `PermViewIncidents`/
`PermCreateIncidentComment` (see `apps/csm-portal/backend`'s own `CLAUDE.md`).

- **`canViewIncidents`** is the identical set `canUseOperations` grants (full-access roles,
  `security_team`), plus `product_team`. The Operations section's own `requires` was widened from
  `canUseOperations` to this broader flag (`csmNavItems.ts`) so the section becomes reachable for an
  `product_team`-only caller — but every other child under it (`operations.service-requests`,
  `operations.change-requests`, `operations.problems`, `operations.outages`, `operations.runbooks`) now
  names its own, narrower `requires: "canUseOperations"` explicitly, so none of them inherit the wider
  section-level gate. `operations.incidents` has no override of its own and inherits the section's
  `canViewIncidents` directly. A `cs_engineer`/`admin`/`security_team` caller is unaffected either way —
  they already hold `canUseOperations`, which is narrower than (and therefore satisfies) nothing new being
  required of them.
- **Every gated child must also declare its `routes`, or its `requires` never reaches the route guard.**
  `FeatureRouteGuard` resolves a path's gate from the single most-specific matching node; a child with no
  `routes` contributes no path prefix, so its page falls through to the section's own wider gate.
  `operations.runbooks` was exactly that (found on review): `/operations/runbooks` matched only the
  section, whose `canViewIncidents` let a product_team-only caller onto a tab the node's own
  `canUseOperations` denies. It now lists `routes: ["/operations/runbooks"]` like its siblings;
  `featureFlags.access.test.ts` pins the product_team/cs_engineer split for it.
- **The section's own landing redirect and tab strip honour the caller's access too** — see
  "`useRouteTabs`: must read `PortalAccess`/Feature Preview itself" above for why `usePathSectionTabs` and
  `LegacyQueryTabRedirect` had to be widened once this role gave Operations `requires`-gated tabs.
- **A `product_team`-only user (no `canWrite`) sees none of the incident write controls**: no Create incident button or `/operations/incidents/new` (route-guarded), no specialist escalation, Create menu or Edit on the detail page, and no bulk Edit. They keep comments, attachment upload, the list's bulk "Assign to me" (`canAssignIncidentToSelf`) and, on the detail page, the same action bar (Change state, In Progress) a CS engineer has, shown only on an incident that is theirs: unassigned (In Progress claims it in the same patch) or assigned to them. The backend allows only those patches (see its `CLAUDE.md`).
- **Known gap: the incident detail page's own `/operations/incident-tasks` route and any inline
  incident-task widget stay on the backend's `PermViewOperations` (unchanged)**, not the narrower
  `PermViewIncidents` this role grants — widening incident tasks too was out of scope for this role's
  first cut (incident tasks are a separate handler/route group on the backend). A `product_team`
  caller viewing an incident whose detail page surfaces its own tasks inline may see that one widget
  403 even though the rest of the page loads. Revisit if this role's audience turns out to need that too.

## Team Schedule for `product_team`: its own SME teams, read-only (`isSmeScheduleOnly`)

`product_team` without `cs_engineer`, `admin` or `comment_updater` (`viewer` and the other read roles beside it do not lift it, since they never offer Team Schedule themselves; `isSmeScheduleOnly` in `portalAccess.ts`, which mirrors the backend's `smeLimited` exactly) opens Team Schedule on the SME family only, with My week, Today, This week and the Roster, and nothing to edit. The backend narrows what it sends (the catalogue holds only their SME teams, the rota searches only those teams; see `apps/csm-portal/backend`'s `CLAUDE.md`), so the page only has to stop asking for what is refused: `useMyLeadTeams`, `useMarkerOnlyTeams`, `useRotaAccess`, `useCaseAlertSettings` and the paging probe take an `enabled` flag and `CsmTeamSchedulePage` passes `!smeOnly`. With them off the reader leads nothing, so there is no edit toggle, Case Paging or Rota Settings, the family is fixed to SME (the switch is never offered, even for a reader on no SME team, who would otherwise get the CRE | SRE fallback), and the page opens on Today. The tab itself also needs membership: for a `product_team` caller `canViewTeamSchedule` is false once the narrowed catalogue shows no SME team (`getPortalAccess(roles, smeMembership)`; `CurrentUserProvider` asks only that caller, through the same `useScheduleCatalogue` query the page uses), so a `product_team` user on no SME team gets no tab and a direct link bounces. It stays on while the catalogue loads or fails, so a member's reload of `/team-schedule` is not bounced; the backend refuses the reads either way. `admin`, `cs_engineer` and `comment_updater` keep the tab and the page exactly as before, whatever the membership and even beside `product_team`. The rota picker lists only the SME rotas the reader has a team on (the backend sends no others). A new read added to this page must be checked against the six backend routes `product_team` reaches (`team_schedule_routes_test.go`); any other one is refused for them and needs the same switch.

## Not-yet-entitled users (`AuthGuard.tsx`'s `AuthorizedAppShell`)

A signed-in caller whose `/users/me` call still comes back 401/403 after `useAuthApiClient`'s own retry/silent-refresh chain has had its chance (see that hook's own doc comments) is treated as "not entitled to this portal yet", not a transient auth hiccup. Unlike every other API call, `/users/me` (`useGetUsersMe.ts`) passes `skipSignInRedirect: true` — once the retry + silent-reauth + poll chain is exhausted with the 401/403 still standing, its own failure surfaces immediately instead of attempting the usual full-page sign-in redirect. That redirect assumes the browser is about to navigate away (which is why it's written to never resolve — nothing should render behind it mid-navigation), but that assumption breaks when `signIn()` has nothing left to fix and silently no-ops (the caller's IdP session is already fully valid — it's portal-level entitlement that's missing) — a real account in exactly this state was observed hanging forever behind that never-resolving promise, `/users/me` stuck "loading" indefinitely with no error and no redirect ever actually happening. `skipSignInRedirect` exists specifically so `/users/me`'s own gate always reaches a decisive answer.

While that check is still pending — not just once it comes back positive — `AuthorizedAppShell` suppresses the routed page entirely (`AppLayout`'s `children` vs. bare `<AppLayout />`, the same mechanic `AuthPendingShell` above already uses, and for the same reason: the routed page's own components fire their own API calls immediately on mount, e.g. a dashboard widget's config request, so mounting it before `/users/me` had settled meant a caller who was about to be found unauthorized could still see real response data — and use the sidebar to reach other real pages — during that window). A signed-in user only ever sees the routed page once we positively know they're allowed to; until then (and while genuinely not authorized) they see a loading state or `NoPortalAccessPage` respectively, both through `AppLayout` itself (not a bare `ErrorLayout`) via a new `minimalHeader` prop, so the real header/branding still shows — this is a signed-in user, just one without (confirmed or yet-to-be-confirmed) access, not someone who's left the portal. `minimalHeader` widens `Header`'s existing `hideProjectControls` flag to also hide `QuickNav`/`PinnedTabs`/pin-and-recent-views (nothing to search/pin/revisit without real pages) and, inside `UserProfile`'s own avatar menu, "Profile"/"Preferences" (nothing to view/configure without real portal access) — while still showing the theme toggle, the user's own identity (avatar/name/email, sourced from the ID token via `useIdTokenClaims`, not `/users/me`) and "Sign out". `Header.tsx` also adds a `flexGrow` spacer so `Actions` stays right-aligned once the middle elements it used to lean on are gone. The sidebar is suppressed by that same `minimalHeader` prop directly (`AppLayout`'s sidebar condition ANDs in `!minimalHeader` alongside its pre-existing `!isErrorPageDisplayed` context check) — deliberately not routed through `setIsErrorPageDisplayed` alone, since that context update only lands a render later via an effect, which let the sidebar flash on screen for one frame before disappearing (a CodeRabbit catch on the PR that introduced this). Any future full-page "nothing to navigate to" state on `AppLayout` should suppress its sidebar the same way — a prop threaded through the same render as the content, not a context flag updated afterward — for anything that needs to be correct on the very first paint. `NoPortalAccessPage.tsx` is the content shown in this state — deliberately not styled as an "error" (no illustration, no sign-out link): non-technical copy, a plain muted icon.
