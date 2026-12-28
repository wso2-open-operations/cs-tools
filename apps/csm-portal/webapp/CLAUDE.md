# CSM Portal Webapp

React + TypeScript + Vite frontend for the CSM portal, using the `@wso2/oxygen-ui` (MUI-based) design system, TanStack React Query for data fetching, and `react-router` v7 (the unified `react-router` package — **not** `react-router-dom`). See `README.md` for setup, `window.config` keys, and the `dev:local` local-gateway mode; this file covers code-organization and workflow conventions instead.

## Path aliases

Defined once in `vite.config.ts`, mirrored in `tsconfig.app.json`. Use them instead of relative imports beyond one level.

| Alias | Resolves to |
|---|---|
| `@` | `src` |
| `@api` | `src/api` |
| `@assets` | `src/assets` |
| `@components` | `src/components` |
| `@config` | `src/config` |
| `@constants` | `src/constants` |
| `@context` | `src/context` |
| `@features` | `src/features` |
| `@hooks` | `src/hooks` |
| `@layouts` | `src/layouts` |
| `@providers` | `src/providers` |
| `@utils` | `src/utils` |

A handful of narrower aliases (`@case-details*`, `@time-tracking`, `@deployments`, `@update-cards`) point at specific component subfolders inside individual features — a one-off pattern from a couple of features, not something to replicate for new ones.

## Frontend permission gating — an exception, not the norm

The standing project rule (see `src/App.tsx`'s own comment on the role/group/team member routes) is
to **show the action and let the backend reject it, never gate in the frontend** — `usePortalAccess()`
exists mainly so controls the caller definitely cannot use don't clutter the UI, not as the real
security boundary; the backend's `403` is that. The Dashboard Builder route (`DashboardBuilderRouteGuard`,
`dashboardBuilderAccess.ts`) was the one deliberate exception, reasoned there as "this feature has
no backend of its own to enforce it."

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

## Create forms: the watch list is shared

The case, service request, engagement and security report create pages all use `useCreateWatchList`
(`features/csm-cases/hooks`) and `CaseWatchListSection`: the list pre-fills from the project's registered
contacts, the engineer edits it, and `watchList` (emails) goes in the create body. Submit waits for the
contacts to load. Security reports pre-fill every registered security contact (`prefill: "security"`)
instead of the case form's role rule. Announcements have no watch list by design. Change requests post to
`/change-requests` and do not have one yet.

## Code organization

Feature-based: each `src/features/<name>/` folder owns its own `api/` (React Query hooks), `components/`, `pages/`, `types/`, `utils/`. Tests are colocated as `<File>.test.tsx` next to the file under test, not in a separate `__tests__` tree.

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

## Ending an incident closes its open outages

An open outage can't stay under an incident that is over, and entity-service refuses the move (409 naming the outage). On the incident detail page every way of ending one (the Resolved/Closed dialog, the Cancel confirmation, the Edit dialog's save) goes through `sendPatch`, which first reads the incident's open outages (`fetchOpenIncidentOutages`, with a `beginFrom` far back because the search otherwise looks back only six months) and, when there are any, opens `CloseIncidentOutagesDialog`: each outage with an unticked "Close this outage too" and an editable end time (default now); the move goes ahead only once all are ticked and sends them as `closeOutages` in the same PATCH. A failed lookup just sends the patch, since the backend is the authority. Bulk edit needs no dialog: it shows the 409's words per incident. The outage create form requires an end time when the linked incident is over (`isIncidentOver`), and the outage page shows the backend's refusal when reopening one.

## Problems list: Service filter and column

The Problems tab filters by service (`ProblemFilters.serviceIds`, URL param `probServices`, sent as a `serviceId`/`in` generic filter) with the same `useSearchItServices` picker the incidents filter uses, and shows a Service column. The backend matches a problem's own service, else its primary incident's (see entity-service's `CLAUDE.md`), so the column shows that same service.

The Service pickers (`useSearchItServices`, used by the incident, change-request and problem forms and filters) page the list: 20 services per `POST /services/search` page, and the next 20 load when the dropdown is scrolled to its end. A search hook opts a picker into this by returning `fetchNextPage` (with `hasNextPage`/`isFetchingNextPage`) beside `data`; `AsyncEntitySelect` and `AsyncEntityMultiSelect` then wire `useListboxLoadMore` (`components/listboxLoadMore.ts`) onto the listbox, which also fixes its height so the first page always scrolls and puts the scroll position back after a page is appended (Autocomplete resets an unhighlighted list to the top whenever the option count changes), unless the search term changed. Before this only the newest 20 were reachable without typing, so the long-standing services (Choreo, Asgardeo) were missing from an opened dropdown. A hook that returns no `fetchNextPage` keeps the old single-page listbox.

## A user's Asgardeo ID (Users > a user's profile)

The details card shows the user's Asgardeo UUID with a copy icon (`components/CopyableValue`: monospace value, icon turns into a tick after copying, "Couldn't copy" when the browser refuses, "Not available" and no icon when the profile carries no `asgardeoUserId`). The backend sends it for staff and for external contacts when the SCIM lookup found an account; it is absent otherwise, which is why the cell is always shown rather than hidden. The Users list search box also accepts a pasted Asgardeo ID or user ID (see the backend's "Searching users by Asgardeo ID"); the webapp sends it as the plain `searchQuery`, with no client-side UUID detection.

## Activating / deactivating a user (Users > a user's profile)

`ActiveToggle` (in `UserProfilePage.tsx`, keyed by `user.id` like the Asgardeo ID cell) puts a "Deactivate user" / "Activate user" button on the right of the header, opening `SetUserActiveDialog` (`PATCH /users/{id}` with `{active}` through `usePatchUser`, which also invalidates the users list). Admin only (`usePortalAccess().canSetUserActive`, same gate as the backend's `PermAdmin` check on that field), and not shown on the signed-in admin's own profile (`useSafeCurrentUserId`): the backend refuses self-deactivation, and hiding it avoids offering a button that can only fail. The button follows `user.active`; it is absent when the profile carries no `active` value.

## Routing (`src/App.tsx`)

- Route page components are statically imported (eager), not `React.lazy`-loaded — deliberate, to ship as one JS bundle instead of one chunk per route. Per-route `React.lazy()` caused a real UX bug: navigating to a route not yet visited that session fetched a fresh chunk on the critical path, freezing the UI mid-navigation. See `index.html`'s boot loader (shown until the single bundle finishes loading) for the tradeoff this enables. One dynamic `import()` remains outside routing — the click-triggered PDF export in the Updates feature — since it's not on any navigation path and inlining it would grow the main bundle for a rarely-used feature.
- Declared with `react-router` v7's JSX `<Routes>`/`<Route>` API, not a data router (`createBrowserRouter`).
- Everything except `/401`/`/403`/`/404` sits under `<Route element={<AuthGuard />}>` → `<Route element={<FeatureRouteGuard />}>` (a runtime feature-flag/WIP gate keyed by `CSM_PORTAL_FEATURE_OVERRIDES`).
  - **Exception**: `/cs-monitor-dashboard` sits under its own `<Route element={<AuthGuard bare />}>`, deliberately OUTSIDE `FeatureRouteGuard`. It's a standalone, full-screen kiosk/wallboard view with no nav entry of its own to be WIP-gated against — `FeatureRouteGuard`'s whole job is keeping a route's availability consistent with its nav entry's `CSM_PORTAL_FEATURE_OVERRIDES` state, which doesn't apply to a route that was never reachable from the nav in the first place. `AuthGuard`'s own `bare` prop still runs the exact same sign-in/redirect/token-refresh logic as every other route — it only skips rendering `AppLayout` (header/sidebar/banners) once authenticated, rendering a bare `<Outlet />` (in its own `Suspense` boundary, since `AppLayout` is otherwise the only place that provides one) instead.
- Legacy paths (e.g. `/accounts`, `/projects`) are kept as `<Navigate>` redirects for backward compatibility rather than removed outright.

## Tools (`features/csm-tools`, `/tools/:toolId?`)

Browser-only utilities (encoders, decoders, formatters, generators) with no backend, so no access gate: the nav node has no `requires`, and every internal role sees it. **Pasted text never leaves the page**: no network call, no `localStorage`/`sessionStorage`, no URL parameter, no logging. Only the open tool's id is in the path. A test (`tools/tools.test.tsx`) spies on `fetch`, XHR, `sendBeacon`, storage and `console` while the tools run; keep a new tool inside it.

- **A tool is one file plus one line.** `tools/<Name>Tool.tsx` (default export) and an entry in `toolRegistry.ts` (id, label, group, one-line `description`, an `icon` from `@wso2/oxygen-ui-icons-react`, `lazy()` component). A registry test fails a tool with no description or icon. The logic lives in a pure `utils/<name>.ts` with its own test; the component only holds state and renders. `IoTool` (live input/output) covers the simple converters.
- **Encode and decode share one tool.** Base64, URL, HTML and Base64URL are four tools (`base64`, `url`, `html`, `base64url`), each a thin file over `components/EncodeDecodeTool.tsx`, which takes the encode and decode functions plus their box labels. An Encode | Decode toggle (a labelled `ToggleButtonGroup`, `aria-pressed`) sits at the top, Encode by default. Switching moves the current output into the input, so encode then decode returns the original; an empty or failed output clears the input, but the input it replaced is stashed for one step: switching straight back restores it (so a half-typed `%` in Decode survives a peek at Encode), and any edit discards the stash. The mode is component state only. The old pair ids (`base64-encode`, `url-decode`, ...) are in `LEGACY_TOOL_REDIRECTS` (`toolRegistry.ts`): `CsmToolsPage` replace-redirects `/tools/<old id>` to the merged tool and passes the mode as router `location.state` (`{ mode }`), never in the URL. JWT and SAML stay separate decode-only tools.
- **Bare `/tools` is a tile home, not a tool.** `components/ToolsHome.tsx` shows every registry entry as a tile (icon, label, description; the whole tile is a link to `/tools/<id>`) under the four group headings, with a search box over label and description. The search text is component state only (not the URL, storage or logs), and no tool is auto-selected. Inside `/tools/<id>` the left list stays for switching tools and has an "All tools" link back to `/tools`; an unknown id redirects to `/tools`.
- **The tool components are `React.lazy`, unlike the route pages above**, so the tool code (and the `/tools` page's own weight) loads when a tool is first opened. `CsmToolsPage` itself is an eager route like the rest. It keys the tool by id so switching tools starts from empty boxes.
- **Pasted or derived content is rendered as React text nodes, never `dangerouslySetInnerHTML`.** Regex highlights and diff lines are `<mark>`/`<span>` elements. HTML decode escapes every `<` before handing the text to `DOMParser`, so it only ever yields text.
- **JWT and SAML only decode.** The JWT tool says "Not expired" or "Expired" from the `exp` claim and states that the signature is not verified; it never says "valid". Both show "Decoded locally in your browser".
- **The clock is state** (JWT, Timestamp): read when the input changes, because the React Compiler would keep a `new Date()` read during render.
- **Image Editor and Chart Designer are Utilities tools too**, with the same rules. The Image Editor edits on a canvas (redact, pixelate, box, arrow, pen, text, crop, resize, format convert, undo/redo, download, copy); pixel logic is in `utils/imageEdit.ts`, the component only holds refs and state. The file's temporary object URL is revoked as soon as the image has decoded (or failed), and an export URL right after the click. Drawing needs a pointer, so crop has number boxes and resize/convert/undo are keyboard-operable. The text tool uses a dialog, not `window.prompt`. The Chart Designer draws with the portal's own `recharts` (no Chart.js): `components/ChartView.tsx` takes literal hex colours (background and text default to the light or dark scheme until the user picks one), because the PNG export (`utils/chartExport.ts`) serialises the chart's SVG into a canvas and draws the title and legend itself (Recharts draws its legend as page elements, not SVG). Chart data is parsed by `utils/chartData.ts`; series are keyed by position (`s0`, `s1`), never by name, since a name with a dot would be read as a path. A chart takes at most 200 series or slices (`MAX_CHART_SERIES`): `parseChartData` rejects more with an input error before any colour is generated, and `distinctColors` (hue, saturation and lightness cycling, bounded search) always supplies that many different colours.

## Not-yet-entitled users (`AuthGuard.tsx`'s `AuthorizedAppShell`)

A signed-in caller whose `/users/me` call still comes back 401/403 after `useAuthApiClient`'s own retry/silent-refresh chain has had its chance (see that hook's own doc comments) is treated as "not entitled to this portal yet", not a transient auth hiccup. Unlike every other API call, `/users/me` (`useGetUsersMe.ts`) passes `skipSignInRedirect: true` — once the retry + silent-reauth + poll chain is exhausted with the 401/403 still standing, its own failure surfaces immediately instead of attempting the usual full-page sign-in redirect. That redirect assumes the browser is about to navigate away (which is why it's written to never resolve — nothing should render behind it mid-navigation), but that assumption breaks when `signIn()` has nothing left to fix and silently no-ops (the caller's IdP session is already fully valid — it's portal-level entitlement that's missing) — a real account in exactly this state was observed hanging forever behind that never-resolving promise, `/users/me` stuck "loading" indefinitely with no error and no redirect ever actually happening. `skipSignInRedirect` exists specifically so `/users/me`'s own gate always reaches a decisive answer.

While that check is still pending — not just once it comes back positive — `AuthorizedAppShell` suppresses the routed page entirely (`AppLayout`'s `children` vs. bare `<AppLayout />`, the same mechanic `AuthPendingShell` above already uses, and for the same reason: the routed page's own components fire their own API calls immediately on mount, e.g. a dashboard widget's config request, so mounting it before `/users/me` had settled meant a caller who was about to be found unauthorized could still see real response data — and use the sidebar to reach other real pages — during that window). A signed-in user only ever sees the routed page once we positively know they're allowed to; until then (and while genuinely not authorized) they see a loading state or `NoPortalAccessPage` respectively, both through `AppLayout` itself (not a bare `ErrorLayout`) via a new `minimalHeader` prop, so the real header/branding still shows — this is a signed-in user, just one without (confirmed or yet-to-be-confirmed) access, not someone who's left the portal. `minimalHeader` widens `Header`'s existing `hideProjectControls` flag to also hide `QuickNav`/`PinnedTabs`/pin-and-recent-views (nothing to search/pin/revisit without real pages) and, inside `UserProfile`'s own avatar menu, "Profile"/"Preferences" (nothing to view/configure without real portal access) — while still showing the theme toggle, the user's own identity (avatar/name/email, sourced from the ID token via `useIdTokenClaims`, not `/users/me`) and "Sign out". `Header.tsx` also adds a `flexGrow` spacer so `Actions` stays right-aligned once the middle elements it used to lean on are gone. The sidebar is suppressed by that same `minimalHeader` prop directly (`AppLayout`'s sidebar condition ANDs in `!minimalHeader` alongside its pre-existing `!isErrorPageDisplayed` context check) — deliberately not routed through `setIsErrorPageDisplayed` alone, since that context update only lands a render later via an effect, which let the sidebar flash on screen for one frame before disappearing (a CodeRabbit catch on the PR that introduced this). Any future full-page "nothing to navigate to" state on `AppLayout` should suppress its sidebar the same way — a prop threaded through the same render as the content, not a context flag updated afterward — for anything that needs to be correct on the very first paint. `NoPortalAccessPage.tsx` is the content shown in this state — deliberately not styled as an "error" (no illustration, no sign-out link): non-technical copy, a plain muted icon.

## In-page navigation via `#hash` anchors (tabs/topics within one route)

`HelpPage.tsx` switches between 13 topics on a single `/help` route by keeping the active topic id in state and the URL's own `#<topic>` hash in sync with it (bookmarkable, browser back/forward works) — the reference shape for any future "one route, many in-page sections linked by real `<a href="#…">` elements" feature (a docs-style sidebar, a Prev/Next pair, etc.):

- **`preventDefault()` every such anchor's click**, and drive the switch entirely through React state — never let the browser's own default fragment-navigation run. If a link's `href` reflects data that changes when the active section changes (e.g. a "Next" link, whose target is always "whatever comes after the *new* active section"), React re-renders that same `<a>` with its `href` already pointing one section further along **before** the browser reads `href` to perform its default action — since that read happens synchronously right after the click's event listeners finish, it follows the just-updated (one-section-too-far) value instead of the one actually clicked. This is invisible in jsdom/Vitest (it doesn't perform real anchor hash-navigation), so it has to be verified in a real browser — see `HelpPage.tsx`'s `navigateToTopic`.
- **Sync state → URL in a `useEffect` keyed on the active id, not inside the click handler.** Writing to `window.location.hash` directly inside a component-defined callback trips `eslint-plugin-react-hooks`'s `react-hooks/immutability` rule ("modifying a variable defined outside a component or hook"); an effect is both what the lint error itself suggests and the architecturally cleaner shape (state is the single source of truth, the URL just follows it). A second effect listening for `hashchange` handles the reverse direction (browser back/forward, a bookmarked/shared link) — guard both directions with an equality check so they don't fight each other in a loop.
- **AppLayout's main content area scrolls itself (`overflow: auto`, `mainContentRef.current`) — the window/document never does**, since the app shell is pinned to `100dvh` with `overflow: hidden`. Any per-page "scroll to top on switch" or "back to top" needs the real scrollable ancestor (walk up from a ref via computed `overflowY`, same approach as `findVerticalScrollAncestor` in `csm-cases/utils/permalinkScroll.ts`), not `window.scrollTo`/`window.scrollY` — the latter silently never fires in production even though it can look like it works under Vitest, which lets a test mock `window.scrollY` directly regardless of real layout.

## Page conventions: Back navigation

- **Position**: a page's own Back button is always the *first* child rendered, above the title/header — never below a tab strip or any other content. See `UserProfilePage.tsx` and `CsmProjectDetailPage.tsx`'s local `BackButton` components for the reference shape (`variant="text"`, `size="small"`, `startIcon={<ArrowLeft size={16} />}`, `sx={{ alignSelf: "flex-start" }}`).
- **Resolving the target**: prefer `location.state.from` (set by whatever list/detail page the caller came from) over a hardcoded fallback path, so Back returns to the exact originating view rather than skipping past it to a generic list — e.g. `const resolvedBackPath = (location.state as { from?: string } | undefined)?.from ?? "/some/hardcoded/default";`. This is the established convention across `CsmProjectDetailPage.tsx`, `CsmCaseDetailPage.tsx`, `ProductVulnerabilitiesTab.tsx`, and the 4 case-type create pages below.
  - **Exceptions** (fixed-destination Back links, deliberately not `state.from`-aware): `CsmDashboardBuilderEditorPage.tsx`'s "Back to dashboards" — only ever reached from `CsmDashboardBuilderListPage.tsx`. `DashboardWidgetPreviewPage.tsx` hardcodes Back to `/dashboard` for a different reason — it's deliberately fully URL-driven (bookmarkable/shareable), not state-based, per its own doc comment. Don't generalize `CsmProjectDetailPage.tsx`'s pattern onto either of these; a genuinely-fixed-destination or genuinely-URL-driven Back link is fine to leave as-is. If a future caller ever links directly into the first one (bypassing its current single list page), revisit whether it still qualifies as fixed-destination.
  - **`RegistrationDrilldownPage.tsx`** (PLG, `/plg/overview/registrations`) is URL-driven too: dimension, label, title, `days`, outcome and series are query params (`utils/drilldownRoute.ts`), so a reload or shared link works, and its Back goes to `/plg/overview?days=N`. The charts on the PLG Overview are clickable only when `canUsePlg` (the rows need `PermUsePlg`; the overview itself is counts-only).
  - **`CsmAdminLayout.tsx` used to be in this exception list** (a fixed "Back to User management" link for every `/admin/user-management/*` directory page, reasoned as "only ever reached via a tile on that grid"). That reasoning broke once `CsmUsersPage.tsx` gained a second entry point (a dashboard widget's `resourceType: "user"` click-through, which sets `state.from`) — reported live as a page whose Back always forced the tile grid regardless of where the user actually came from. `CsmAdminLayout.tsx` now reads `state.from` like every other page (falling back to the tile-grid index only when absent), and forwards `state.parentState` on Back so a multi-hop chain (dashboard → a directory page → a person's profile → Back → Back) still restores correctly. `CsmUsersPage.tsx` itself no longer renders its own Back button — the layout it's nested under (`CsmAdminLayout`) sees the exact same `location.state` and is the single Back button for every page it wraps, so a page nested under a layout that already renders Back should not also render its own. The takeaway: a "fixed-destination" Back is only safe while every caller is verified to reach that page the same single way — if a second entry point is ever added, the exception no longer holds and it needs to become `state.from`-aware like everything else.
  - **`DirectoryMemberPage.tsx` (backing `RoleMembersPage`/`GroupMembersPage`/`TeamMembersPage`) hit the exact same lesson a second time.** It used to hardcode Back to its own list (`/admin/roles`, `/admin/groups`, `/admin/teams`), reasoned as "only ever reached from the directory list" — true until `DirectoryEntityChip.tsx` (a clickable role/team/group chip, rendered on a case's meta band, an account's detail page, and a user's profile) started linking straight into these same pages too, none of which set any `from`. Reported live as "Back to Teams" from a case always landing on the plain Teams directory instead of back on the case. Fixed the same way: `DirectoryEntityChip.tsx` now passes `state: { name, from: \`${location.pathname}${location.search}${location.hash}\` }`; `DirectoryMemberPage.tsx` reads `state.from`, falling back to its own `listPath` only when absent (a direct/shared link, or the entity's own directory row — which still doesn't set `from`, since for that one caller `from` and `listPath` are the same place anyway); and the label changed from `Back to {listLabel}` to plain `Back` now that the destination is dynamic (the `listLabel` prop was removed entirely, since nothing else used it). `DirectoryMembersList.tsx`'s own row-to-profile links got the matching treatment (`state: { from: <this member list's own location> }`) for the same reason — `UserProfilePage.tsx` already preferred `state.from` over its `navigate(-1)` fallback, it just wasn't being supplied from here. Same takeaway as `CsmAdminLayout.tsx` above, and worth re-checking `CsmDashboardBuilderEditorPage.tsx`/`CsmAnnouncementCreatePage.tsx` (the latter not `state.from`-aware today, safe only because nothing links to `/announcements/new` except the top-level Announcements list) if either one ever gains a second entry point.
  - **A team's page URL carries its registry key in kebab case** (`/admin/teams/americas-cre-team` for `americas_cre_team`), and only teams do: roles and groups keep their id. `teamRoute.ts` has the one conversion (`teamKeyToSegment`, applied by `DirectoryEntityChip` and `DirectoryEntityTable` through `directoryPathSegment`; a UUID, which a case or account team chip links with, is left alone). The page cannot just swap hyphens back to underscores, because some keys already contain hyphens, so `useTeamKeyFromSegment` finds the registry team whose kebab form equals the segment and uses its real key for the member filter, `TeamMembersManageCard` and the team-schedule routes (`DirectoryMemberPage` takes it as `entityId`). A request with the snake-case key (an older link or bookmark) is redirected by `TeamMembersPage` to the kebab URL, keeping the query, hash and router state. The real key also travels in router state (`teamKey`, set by the chip, the Teams table and the redirect), so in-app navigation never guesses and a team that is in the registry but not in the team listing still opens; only a direct kebab link falls back to searching every page of the listing. `useTeamKeyFromSegment` reports `error`, `notFound` and `ambiguous` (two keys sharing a kebab form, no hint, even if one equals the segment) instead of inventing a key, and the page shows a message rather than a member list. Known limit: a pasted kebab link to a registry-only team (none in the listing) cannot be resolved.
  - **A text box whose value is also in the URL keeps its own text (`useUrlSyncedText`).** Bound straight to the URL value, an input moves the cursor to the end whenever a character is changed mid-text, because the router applies the URL update a render after the keystroke and the input is handed the old text back for that render. The URL-backed search boxes use the hook: Users, Cases, Incidents, Change requests and Problems. The rest (Outages, Conversations, Announcements, Skills, the `searchInput` pages) already keep their text in local state; a new URL-backed one must use it too.
- **A list row passes its own page's state on as `parentState`, and the record's Back hands it back.** A row's `{ from }` alone loses one level: the record's Back went to the list with no state, so a list that had been reached from a dashboard (and showed a Back button because of it) came back without one, and a widget's View more came back without its dashboard (its own Back then went to System Dashboards). A row that opens a record passes ``{ from: `${location.pathname}${location.search}`, parentState: location.state ?? null }``, and the record's Back is `navigate(from, { state: parentState ?? undefined })`, so each Back restores the state the page before it had. This is how the Users page and `ProductVulnerabilitiesTab.tsx` (with `UserProfilePage.tsx`, `ProductVulnerabilityDetailPage.tsx` and `CsmAdminLayout.tsx`) already worked; the same shape is now on `CasesList.tsx` with `CsmCaseDetailPage.tsx` (its 3 Back buttons and its redirect to a case's proper route), on View more's rows (`useDashboardReturnState` in `widgetListConfig.tsx`, and `GenericColumnList.tsx`), on the Incidents, Change Requests, Problems and Outages tabs with the incident, incident task, change request, problem and outage pages, and on the incident's Related tab task links (`IncidentTasksWidget.tsx`). A case, incident or change request opened in a case tab keeps the state too: `CaseTabIsolatedRouter` passes `options.state` to the real router on Back and to `openTab`. A tab switch keeps the page's state: `useQueryParamTabs` passes `location.state` on with the new `?tab=`, as the case-tab branch does with `routeOverride.state`, or the page's Back falls back to its default list after any switch. The Accounts and Projects lists and their pages still pass a plain `{ from }`, and an account page's Projects links (and a project page's Account link) pass no state, so dashboard → account → project → Back skips the account. A new list that opens records should follow the `parentState` shape.
- **`location.state` belongs to the route, not the component that reads it.** A component embedded as a sub-tab of a page (e.g. `CsmIssuesView` reused inside a project's `WorkItemsTab`) still sees whatever `from` the *outer* route was reached with, even though the embedding itself isn't a navigation. A page-level component with its own Back button needs an explicit opt-out prop (e.g. `hideBackButton`) before it can be safely embedded inside another page that already has its own Back button — otherwise both render, pointing at the same destination. Never reuse a standalone page's component as an embedded tab without checking for (and passing) this escape hatch. A parent *route layout* rendering the Back button for all of its child routes (`CsmAdminLayout.tsx`) is the same principle one level up: a child page nested under such a layout must not also render its own Back button.
- **Label the button "Back", not "Back to X"**, whenever its destination is resolved dynamically (i.e. can be `state.from` or a hardcoded fallback) — a fixed "Back to cases" label reads wrong once the button might actually be returning to a project instead. Reserve a destination-specific label for a button whose target is genuinely always the same place (see the `CsmDashboardBuilderEditorPage.tsx` exception above) — `CsmDashboardSharedConfigPage.tsx`'s Back-shaped control used to be labeled just `Dashboards` instead of `Back`/`Back to dashboards`, a cosmetic inconsistency fixed alongside the `DirectoryMemberPage.tsx` relabeling below even though its own destination genuinely is fixed.
- **Project → create-flow → new entity's Back must round-trip through the project, tab included.** `CsmProjectDetailPage.tsx`'s "Create case"/"Create service request"/"Create engagement"/"Create security report" menu items pass `state: { from: projectPath }` when navigating to `/cases/new`, etc., where `projectPath` is `` `${location.pathname}${location.search}` `` — not just the bare `/customers/projects/:id`. Each create page (`CsmCaseCreatePage.tsx`, `CreateServiceRequestPage.tsx`, `CsmEngagementCreatePage.tsx`, `CreateSecurityReportPage.tsx`) reads that same `from` for its own "Back"/"Cancel" buttons (`backTarget = backState?.from ?? "<its own default list>"`), **and** forwards it as `state: { from: backTarget }` on the `navigate(...)` call after a successful create — so the newly created case/engagement/report's own detail page (all backed by `CsmCaseDetailPage.tsx`, which already reads `location.state.from`) returns to the project instead of falling back to that entity type's generic top-level list. Any new "create X from a project" flow must follow this same three-hop chain (project → create page → new detail page), not just the first hop.
  - `CsmProjectDetailPage.tsx`'s own `activeTab` and `WorkItemsTab.tsx`'s own `subTab` are both kept in the URL (`?tab=`/`&subTab=`), not local `useState`, specifically so `projectPath` above captures them — a round trip through a create flow (or any other page navigated away to) restores the exact tab the engineer was on, not just the bare project page defaulting back to Overview. Any project-level tab strip that needs to survive a similar round trip should follow the same URL-backed pattern rather than local state.

## Theming: never branch on `palette.mode`

This app drives theming through MUI CssVars (`CssVarsProvider`/`useColorScheme`, via `ThemePreferenceProvider` → oxygen-ui's own theme provider), where **`theme.palette.mode` stays pinned to the default scheme regardless of which one is actually rendering** — a `mode === "dark"` check silently always takes the light branch. It fails at runtime, in one scheme only, with no type or lint error, which makes it expensive to spot: it shipped a case-tab strip whose active tab rendered white-on-white (invisible label) in dark mode, and the same trap had already been hit in `CaseMetaBand.tsx` and `PinThisPageButton.tsx`/`RecentViewsButton.tsx` before that.

Scope per-scheme styling with `theme.applyStyles("dark", { … })` instead, which emits a scheme-scoped selector: write the light/default values as the plain style object and spread the dark overrides over them. See `CaseTabStrip.tsx`'s `activeTabFillStyles`, `CaseMetaBand.tsx`, and `config/a11yThemeOverrides.ts`.

Two knock-on rules:
- **Reach for a per-scheme branch only when the two schemes genuinely need *different colors*, not a different token.** Most "make this stand out" styling should use the relative `action.*` overlay tokens (`action.hover`, `action.selected`), which MUI defines to always increase prominence against the ambient surface in *either* scheme. The absolute tokens (`background.default`, `background.paper`, `text.primary`, …) flip their real lightness between schemes and are the wrong tool for "the currently-emphasized one of several equal siblings" — using `background.default` for a selected item renders it as the *darkest* thing on screen under the dark theme.
- **A styling helper that needs the theme has to return an `sx` callback, not an object** — and every call site then passes it through directly (`sx={helper(x)}`) or uses `sx`'s array form (`sx={[helper(x), { … }]}`) to add its own styles. Spreading a callback into an object literal (`sx={{ ...helper(x), … }}`) type-checks fine and silently drops every style it contains.

## Charts: no two series or slices share a colour

Every chart gives each series, slice or bar its own colour; two that look the same can't be told apart (the dashboard's escalation-level donut showed Level 1 and 2 in one blue and Level 4 and 5 in one red). Config-driven pie and bar widgets get this from `distinctSliceColors` (`features/csm-dashboard/utils/`), which keeps each slice's configured colour unless an earlier slice already shows it, compares resolved colours (two theme roles can share one), and only repeats once every main, dark and light shade is used. A new chart uses it or a fixed map of distinct hues (`CaseCompositionCharts.tsx`), never a chip's semantic-role map (`escalationLevelColor`, `SEVERITY_COLOR`), which reuses one role for several keys on purpose.

## Table conventions

Every paginated data table backed by a real MUI `<Table>` (`ProductVulnerabilitiesTab.tsx`, `DirectoryEntityTable.tsx`, `ChangeRequestsTab.tsx`, `IncidentsTab.tsx`, `ProblemsTab.tsx`) should match this shape — a new one should too. (`ConversationsTab.tsx` used to be listed here too, but it's actually a hand-rolled CSS Grid like `CasesList.tsx` below, not a real `<Table>` — it just has no long-text column today, so the gotcha two paragraphs down doesn't currently apply to it.)

**A column picker lists every column, the default ones included.** `IncidentsTab.tsx`'s picker used to cover only the optional columns, so the seven it always showed (Number, Subject, Caller, State, Priority, Opened, Updated) could never be removed. All of them are now in `INCIDENT_COLUMNS` (`incidentListColumns.ts`), the original seven are the default visible set, and `useColumnPreferences` still keeps at least one on. Its saved choice is under its own view id (`INCIDENT_COLUMNS_VIEW_ID`) because the earlier one held only the optional ids, which read as the full list would put the defaults after them. A table that adds a picker should put every column in it, not just the extra ones. The CSV export follows the same chosen columns (`cellText`, mirroring `renderCell`), so a new column needs a case in both. The incident list's optional Service column reads `incident.service` from the search result, which entity-service returns for the list as well as the detail.

- **Wrapper**: `<Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>` around `<TableContainer>`, not `<Paper variant="outlined">` (the two render visually differently; `Box` is the established one). `TablePagination` (when present) is a sibling of `TableContainer`, inside that same `Box`. `TableContainer`'s own built-in `overflow-x: auto` is what makes a wide table scroll horizontally instead of squishing its columns — don't strip or override it.
- **`<Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>`**, with the header row as `<TableRow sx={{ bgcolor: "action.hover" }}>` — a plain `<TableRow>` header with no `sx` reads inconsistently against tables that do set it.
- **Loading skeleton row count must equal the current page size**, not a hardcoded number — `Array.from({ length: rowsPerPage })` (or a `skeletonCount` prop threaded through, per `CasesList.tsx`), so switching "rows per page" to 50 shows 50 skeleton rows, matching what's about to load. A hardcoded `Array.from({ length: 3 })` is the recurring mistake to avoid (it doesn't scale with the selected page size and reads as a different, lesser table). A table with no pagination at all (e.g. `ProjectContactsTab.tsx`, which loads every row up front) has no page-size state to tie to and a small fixed skeleton count is fine there.
- **`TablePagination`**: include `showFirstButton`/`showLastButton` alongside the usual `count`/`page`/`onPageChange`/`rowsPerPage`/`onRowsPerPageChange`/`rowsPerPageOptions`.
- **Status chips default to `variant="outlined"`** (`SemanticChip`/`Chip`), matching `deriveAccessStatus`/`deriveProjectAccessStatus`/registration chips — a filled chip reads as heavier/more alarming than intended for routine status values. `StateChip` (case lifecycle state specifically) is a deliberate, documented exception that renders filled/solid — don't generalize from it to other chips.

**`CasesList.tsx` is the one exception to "real `<Table>`"**: it's a hand-rolled CSS Grid (`display: "grid"` + `grid-template-columns: subgrid` per row), not `<Table>`/`<TableContainer>` — this doc used to (incorrectly) list it alongside the real-`<Table>` group above, which hid a real bug: a CSS grid container's automatic minimum width lets its tracks shrink below their own `minmax(...)` floor to fit whatever space is available, so without `TableContainer`'s built-in scroll behavior, a wide `CasesList` squished/clipped its column content instead of scrolling once several optional columns were on at once. Fixed by wrapping the grid in its own `overflowX: "auto"` layer and giving the grid itself `minWidth: "max-content"` (forces it to only ever overflow that scroll layer, never shrink its own tracks) — the general shape to reuse for any *other* CSS-grid-based table this app ever grows, since `TableContainer`'s convention above doesn't apply to it.

**Spare width on a wide screen goes between the columns, not into one track.** No `CasesList` track is flexible (the text columns are capped, the Preview/severity/type/escalation columns are content-sized `auto`), so a container wider than the columns need has free space to put somewhere. The last column (Updated) used to be `minmax(90px, 1fr)` and soaked all of it up, leaving a wide empty band at the right edge of the table (hundreds of px on a large monitor, reported live) because its cell is a short, left-aligned relative time. The grid now has `justifyContent: "space-between"` and Updated is `minmax(90px, max-content)` (a long "Nd from now" label widens it instead of being cut off): the tracks keep their caps, the header and every row (they span all tracks with `subgrid`, so their backgrounds still reach both edges) and the spare width becomes larger gaps between columns. Do not "fix" this by giving a track back an `fr` (see the max-content gotcha below) or by stretching the last track. The other hand-rolled grids (`CallRequestsTable`, `TimeCardsTable`, `CaseTimeCardsPanel`, `DashboardMiniTable`) use `fr` tracks and already fill their container, and the real `<Table>`s are `width: 100%`.

**That same `minWidth: "max-content"` fix has its own follow-on gotcha: it makes *any* free-text column — default or optional — able to force the whole grid to scroll far past what the column count alone would justify**, on the strength of a single unusually long value in just that one column. First reported for a long case Subject with zero optional columns on; then again for Security Reports' Product column (an *optional* column) — same mechanism, different column, because only Subject got the fix the first time. `noWrap`'s ellipsis (used throughout this file — Subject, product, customer, assignee, createdBy) only clips *paint*; it has no effect on a grid item's intrinsic max-content sizing, which is what `minWidth: "max-content"` on the container actually keys off. The fix is a real `maxWidth` (a fixed px value, not a percentage) on the cell's own wrapping `Box` — a grid item's specified max-width *does* clamp its max-content contribution to track sizing, unlike `overflow`/`text-overflow`. Every free-text column now has one: Subject's own `Box` gets `maxWidth: 360` (matching the same Subject column's own already-proven cap on `ChangeRequestsTab.tsx`/`IncidentsTab.tsx`); every optional column's shared wrapper (`effectiveOptionalColumns.map`) gets `maxWidth: 260` uniformly, whether that particular id renders free text (product, customer, assignee, createdBy) or something already-bounded (a `Chip`, a relative-time string) — capping the bounded ones costs nothing and closes the gap for any future optional column type without having to reason per-id about which ones are "safe." The design intent this preserves: adding *more* optional columns (each reasonably capped) needing more total width, and therefore scrolling, is fine and intended — it's *one column* growing disproportionately from a single outlier value, default or optional, that's the bug.

**Pick the cap small enough that the *sum* still fits a normal viewport, not just "bounded."** Subject's cap started at `480` — comfortably bounded against any one pathological value, but 480 (Subject) + 260 (one default-visible optional column, e.g. Security Reports' Product) + the other default columns' own floors still summed to more than a typical content-area width, so the *default* view scrolled horizontally even with everyday-length values, not just outliers — reported live right after the first fix shipped. A cap has to solve both problems at once: bound the worst case, *and* keep the realistic default-view total within a normal viewport. When in doubt, match a value already proven elsewhere in the app for the same semantic column (Subject's `360` here now matches the real-`<Table>` versions) rather than picking a new one that merely "seems reasonable."

**The same class of bug exists in every real `<Table>` too, via a different mechanism, and was found across most of them.** `TableContainer`'s `overflow-x: auto` (the convention above) makes the table scroll instead of squishing — but with the default `table-layout: auto`, a `<TableCell>` holding unbroken free text still has no upper bound on its own, so one long value (a name, a subject) forces that column — and the whole table, via the same scroll behavior — wider than intended, even with nothing else going on. `noWrap` alone (an ellipsis) doesn't fix this any more than it does for the CSS Grid case above: it only clips paint, and `table-layout: auto`'s column-width calculation isn't affected by it. A real `maxWidth` (fixed px, on the `TableCell` itself; a percentage `width` is not a reliable substitute — an unbroken token like a URL can still overflow it) is what actually caps it. Fixed in `ProductVulnerabilitiesTab.tsx` (Component/Product), `DirectoryEntityTable.tsx` (Name), `TasksWidget.tsx` (subject — found with *no* truncation treatment at all), `LinkedChangeRequestsWidget.tsx` (name), `CsmAccountsPage.tsx`/`CsmProjectsPage.tsx` (name), `CsmAnnouncementsPage.tsx` (subject — had a percentage width already, now also has a px cap), and the `UserRefLink` identity cell in `DirectoryMembersList.tsx`/`CsmUsersPage.tsx`/`ProjectContactsTab.tsx`/`CsmAccountDetailPage.tsx`. `ChangeRequestsTab.tsx`/`IncidentsTab.tsx`/`ProblemsTab.tsx` already had this right (`maxWidth: 360`/`480` on the Subject `TableCell`) — that's the reference shape for any new real-`<Table>` column holding freeform text.

**Per-table "Customise columns" control (`ColumnCustomizerButton` + `useColumnPreferences`) belongs next to the table it controls, not in a page header far away from it.** `CasesList.tsx` takes a `columnCustomizer?: ReactNode` prop and renders it in a small toolbar row directly above its own grid; the caller (`CsmIssuesView.tsx`, or a dashboard widget's own preview page) builds the actual `<ColumnCustomizerButton>` (it alone knows that view's `viewId`/available columns/defaults) and passes it through. This split — table renders the slot, caller owns the state — is what let `DashboardWidgetPreviewPage.tsx`'s case-family widget preview gain the exact same column customization the main Cases/Service requests/Security reports/Engagements tabs already have, just by wiring its own `useColumnPreferences` and passing the button into the same prop, without `CasesList` needing to know anything about dashboards. Follow this pattern (a `columnCustomizer`/similar slot prop on the reusable table, not a control baked into one specific page's header) for any other reusable table that gains per-view column customization.

**A list's CSV export follows the list's columns.** The cases list's "Export CSV" and "Export selected" build their header and cells from the same optional columns, in the same order, that `CasesList` shows (`caseCsvColumns.ts`; the user's saved layout when the view has the picker, else `defaultCaseOptionalColumns`, which `CasesList` uses too). Case ID, Subject and Project come first, State and Updated follow, and Created (unless it is a chosen column), Resolved and Closed are always appended. A new optional column needs its cell in `caseOptionalCsvCell` as well as in `CasesList`'s `renderOptionalCell`; an export with a fixed column set ignored what the user had chosen to show.

**`ColumnCustomizerButton`'s picker reorders columns by dragging a grip handle** (native HTML5 drag-and-drop — `draggable` + `onDragStart`/`onDragOver`/`onDrop`, no library), not the up/down chevron pair it used to have. The handle's focus + arrow-up/down keys still call `useColumnPreferences`'s `moveColumn` (one slot at a time) as the keyboard-accessible fallback, since native drag-and-drop has no keyboard path of its own — losing that would've been a real accessibility regression, not just a visual one. The drop itself calls a *different* hook method, `reorderColumn(id, targetIndex)`, not a repeated `moveColumn`: `moveColumn` is a `useCallback` closing over that render's `state`, so calling it more than once inside the same synchronous drop handler (which a multi-slot drag needs) would have every call act on the same stale `state.order` and net only a single-slot move no matter the actual drop target. `reorderColumn` computes the whole new order in one atomic update instead. Any future "reorder by dragging, multiple slots in one gesture" UI on a `useColumnPreferences`-backed list should reuse `reorderColumn`, not try to loop `moveColumn`.

**`CasesFilterBar.tsx`'s "Quick filters"/"Advanced" toggle stashes-and-restores instead of disabling.** The Quick filters grid can't represent every filter shape the Advanced builder can (an OR group, `tags`, certain operators) — clicking Quick filters used to just be `disabled` whenever the active filter had anything like that, with no way to even look at the Quick filters grid without first clearing it by hand. It's unconditionally clickable now: clicking it while not Simple-representable resets the active filter to `DEFAULT_CASES_FILTERS` (preserving `search`, which is shared by both modes and edited independently of this toggle) — Quick filters must never silently keep an Advanced-only criterion applied behind a grid that can't display it — but stashes the previous value in local state first, so an accidental click doesn't lose real filter criteria: clicking straight back to Advanced restores it. That stash is dropped the moment a real edit happens in Quick filters (routed through `handleSimpleFieldChange`, not `onChange` directly) — restoring stale Advanced criteria over a filter the user just deliberately changed would be its own kind of surprising data loss. Any other "switching view A to view B loses some of A's state" toggle in this app should follow the same shape: clear-with-a-stash-and-restore, not a disabled control with no path forward.

## Labels for tabs, sections and tiles are Title Case

A tab, section or tile whose label is two or more words capitalises each word: **User Management**, **Escalation Access**, **Audit Log**, **Internal Accounts**, **Product Catalogue**, **Release Lines**, **Pending Approval**. This covers Settings (`csmNavItems.ts`, `productsNavItems.ts`, the page headings and aria labels that repeat them) and the tabs and filter choices of a list page. Sentence case stays for buttons, field labels, helper text and chips ("Approval not requested"). A new nav node, tab or tile follows the rule, and a test that finds one by its name uses the capitalised name.

**Announcements** has two sections (tabs), and both filters are called **State**. **Announcements** lists what has been sent to customer projects: State is All, Open or Closed (Open is every live case state), beside the search and project filters. **Requests** is where announcements are created: State is All, Drafted, Pending Approval, Approved or Published (it opens on Pending Approval), and the table is the request list. Requests is shown only to someone who can create announcements (the `announcement_creator` role with write access, or an admin); everyone else sees no tabs and the page does not ask for the request list. Do not merge the two into one filter: Open and Closed describe a sent announcement, the others describe one still being made. **Banners** list tabs are Published, Draft, Pending Approval and Unpublished; a banner with a pending approval request is listed under Pending Approval, and one whose changes were requested stays under its status tab (Draft or Unpublished) with a "Changes requested" chip (the request status `rejected` is shown that way everywhere; there is no "reject" in the UI or the emails).

## Required fields: mark what the code requires, the same way everywhere

A field the code refuses to save without (a disabled Save, a validation message, a backend 400) carries the
standard asterisk, so the user can see it before they try. One convention, no hand-typed `*`:

- **MUI inputs**: the `required` prop (`TextField`, `FormControl`, `Autocomplete`'s `renderInput`, a DatePicker's
  `slotProps.textField.required`, the repo's `AsyncEntitySelect` / `AsyncEntityMultiSelect` / `AsyncUserIdSingleSelect`).
  It draws MUI's aria-hidden asterisk (`MuiFormLabel-asterisk`) and sets `aria-required`.
- **A caption the page draws itself** (a rich-text editor's label, a section title over a group): `<RequiredMark />`
  (`@components/RequiredMark`), the same aria-hidden asterisk, plus `ariaRequired` on the `Editor` /
  `EditorWithSourceToggle` or `required` on `ExpandableRichTextField`. A caption over a single control also names it:
  wrap an editor (it takes no `id`) in `role="group" aria-labelledby` the caption's id, or point a plain input's
  `aria-labelledby` at it. A placeholder is not a name.
- **Conditional** requirements are marked only while they apply (`required={isTransitioningToResolved}`), and any
  caption that explains them is shown under the same condition.
- **Never on a field the user can't fill** in the current state: one that is disabled, read-only or locked (a terminal
  incident's State, an announcement locked for a retry, a read-only catalog variable) or has nothing to pick (no
  knowledge base to add an article to). Mark it once it can be filled; where the user needs to know why it stays blank,
  say so in plain text instead (the bulk edit's Customer Project on a mixed selection). A field disabled only while its
  own form is saving keeps its mark.
- **Needed for a later step, not for saving** (a change request's Assignment group before Request Approval, an
  announcement's description before Submit / Publish): the asterisk plus helper text naming the step ("Required to request
  approval."); saving stays possible. The step itself is what is disabled or refused.
- **Inside a `<form>`**, the native `required` attribute is live: the browser blocks the submit with its own bubble
  before the page's `onSubmit` runs. So there, either use `required` with `noValidate` on the form (CaseAlertLadderSettings,
  CaseAlertSettings' room dialog, CaseAlertChatSpaces, PagingPhoneDialog, RotaReminderSettings), or `aria-required` alone
  (CaseAlertSettings' RouteForm, CellPicker's new-tag form). The MUI fields marked so far sit in no `<form>`, so their
  `required` triggers no browser validation. Either way the page's own checks and the backend stay the authority.
- Tests: `getByRole(..., { name })` ignores the aria-hidden asterisk, so names are unchanged; assert `toBeRequired()` (or
  `aria-required="true"` on an editor) and, for a caption, `.MuiFormLabel-asterisk`, and their absence in the states
  where the field is not marked. e2e page objects match labels with `/^X\s*\*?$/`.

## Runtime feature flags: `CSM_MIGRATION_*`

Alongside the per-page `CSM_PORTAL_FEATURE_OVERRIDES` map, customer-onboarding cutover features are gated by individual boolean `window.config` keys named `CSM_MIGRATION_<FEATURE>_ENABLED` — the **same name as the backend env var** that registers the route the feature calls, so a deployment flips one name on both sides. Each has a small reader in `src/config/<feature>Config.ts` (e.g. `onboardingStatusConfig.ts`'s `isOnboardingStatusEnabled()`) that returns true only for `true` or the string `"true"` (platform config injection often stringifies) and is read **at call time**, not module load like `apiConfig.ts`, so tests set `window.config` per case. Off is the default and must mean *no behaviour change*: the UI is not rendered **and** the data hook is disabled (`enabled: !!id && isXEnabled()`), so no request is ever made — a hook still has to be called unconditionally for stable hook order, hence gating inside it rather than around it. The key is declared on `Window["config"]` in `authConfig.ts`, listed in `public/config.js.example` and README's runtime-config table.

- `CSM_MIGRATION_ONBOARDING_STATUS_ENABLED` → the **Onboarding column** on `ProjectContactsTab.tsx`. `useGetProjectOnboardingSteps.ts` (`GET /projects/{id}/onboarding-steps`, already grouped per membership and paged through by the backend, so no client-side paging loop) is matched to contact rows **by lower-cased email** (`utils/onboardingStatus.ts`'s `indexOnboardingMembershipsByEmail`/`findOnboardingMembership`) because `BeProjectContact` carries no membership or `project_contact` id; a re-invited address keeps its most recently updated membership. `summarizeOnboarding` collapses a membership's steps to the worst status (FAILED > SKIPPED > SUCCEEDED > none → dash), naming the steps concerned in the chip (`Failed: EMAIL`, `Skipped: IDENTITY, EMAIL`); all-SUCCEEDED reads `Completed` once REGISTRATION is recorded and `In progress` before, since the ledger has no pending state (an unrecorded step is simply absent). `OnboardingStatusChip.tsx` puts every step, its attempt count and a FAILED step's `lastError` in a hover `Tooltip` — `lastError` is upstream error text and is rendered through React's normal text escaping, never `dangerouslySetInnerHTML`. Ledger loading/failure only affects that column (skeleton / "Unavailable" with the error on hover); the contacts query is untouched. A `truncated` response marks the header `(partial)`.

## Attachments (Azure Blob Storage through the portal backend)

Every attachment (case, incident, change request, deployment, comment image) is stored in PostgreSQL (the row) and Azure Blob Storage (the file) through entity-service's stored-attachment flow; there is no ServiceNow/base64 attachment path and no flag to switch one on. The portal backend's routes are `POST /attachments/upload|delete`, `POST /attachments/upload/{id}/confirm`, `PUT /attachments/upload/{id}/chunks/{index}`, `GET /attachments/download/{id}/content`, `GET /attachments/inline/{id}/content` and `POST /attachments/search` (the list); bodies use `type` (`work_item` for cases, incidents and change requests, `deployment`, `comment`). On the backend path (every upload and download not marked direct below) the backend holds the files, so the browser never talks to the storage and no link or storage address reaches it; the direct transfers described below are the one exception and use short-lived signed links. Plain functions in `features/csm-cases/api/entityAttachments.ts` (unit-testable over a `BackendApi`); the hooks in `useCsmCaseAttachments.ts`, `useResolvedInlineImageHtml.ts` and `features/csm-projects/api/*DeploymentAttachment*.ts` bind them to the session.

- **Upload**: `POST /attachments/upload` (exact `sizeBytes`) records the attachment and answers with its id and `maxBytes`; `uploadEntityAttachment` then cuts the file into 8 MiB chunks (`UPLOAD_CHUNK_BYTES`, must match the backend) and sends them three at a time with `PUT /attachments/upload/{id}/chunks/{index}?type=` (`BackendApi.putBinary`), each retried up to four times on a network error, 408, 429 or 5xx but never on a refusal; once a chunk fails for good the other workers take no new chunk (one in flight finishes) and the first failure is thrown; then confirm sends `{type, chunks}` (a 503 confirm is retried without re-sending the file; `EntityUploadConfirmError` carries the ids for a later `confirmEntityAttachment`). Progress maps chunk bytes to 10-90 %, confirm to 100 %. `cancelUpload` aborts the in-flight requests.
- **Download**: `downloadEntityAttachment` asks `GET /attachments/download/{id}/content?type=` (`BackendApi.getResponse`) for the first 8 MiB (`DOWNLOAD_RANGE_BYTES`) with a `Range` header, takes the file name and total size from that answer (`Content-Disposition`, `Content-Range`; when a cross-origin response hides them because it carries no `Access-Control-Expose-Headers`, the attachment's own `name` and `size` that every caller passes stand in, a first range is then accepted when its length is exactly `min(8 MiB, size)` and later ranges by their 206 and length, and without a size a first range is checked against its own Content-Length and, when full, the rest is read `downloadParallelism()` ranges at a time until one comes back short or is refused as past the end with a 416, a range cut short of its Content-Length being read again rather than taken for the end), then fetches the remaining 8 MiB ranges `downloadParallelism()` at a time (`CSM_PORTAL_DOWNLOAD_PARALLELISM`, default 4, 1 to 8). Each range is read in full, must be exactly the range asked for and is retried up to three times after a break; a 404 resolves `false`, any other status throws the backend's message at once and stops the other ranges. A 200 answer to the first request (a server that ignores `Range`) is read as the whole file. **Straight to disk** (`downloadToDisk.ts`, `CSM_PORTAL_DOWNLOAD_TO_DISK`, on by default): where `window.showSaveFilePicker` exists the save dialog opens BEFORE the first request (it needs the click, which expires after a few seconds) and every range is written at its own byte offset as it arrives, so memory stays near `downloadParallelism()` x 8 MiB; any failure aborts the writable so no half file is left. Closing the dialog is a quiet cancel. No API (Firefox, Safari), a refused dialog, a file of 16 MiB or less when the size is known (`SMALL_DOWNLOAD_BYTES`), or the switch off keeps the in-memory Blob + `saveBlob` path. `onSaved` says how a download ended: `saved` (written to the picked file) or `started` (handed to the browser as a Blob), and the banner reads "Downloaded <name>." or "Download of <name> started.". A preview (`fetchEntityAttachmentBlob`) reads the same route into a blob that the dialog revokes.
- **Direct download (large files)**: the server's `directTransferThresholdBytes` (from `useAttachmentLimits()`, 0 while loading, on error or when direct transfers are off; no client default) is passed by the hooks as `directTransferThresholdBytes` through `downloadWithProgress` to `downloadEntityAttachment`, which goes direct only when it is above 0 and the attachment's size is above it. The save dialog opens FIRST (inside the click), then, with a disk file, `POST /attachments/{id}/download-links` gives a signed link and the same 8 MiB ranged reader (3 attempts per range, `Content-Range` checks, `downloadParallelism()` at a time, progress, cancel) reads it with the plain `fetch`, never the Authorization header. A 401/403 (link expired) asks for a fresh link, at most 3 times per download. Any failure but a cancel falls back to the backend ranged download into the same file from offset 0; a cancel never falls back. With no disk file (Firefox, Safari) the link is probed with `linkWorks` and handed to the browser (`started`, no in-page progress), else the backend path. Uploads are unaffected: the server decides at start (`directUpload`).
- **Cancel**: every place that downloads shows a Cancel button (an X beside the percentage) while the file downloads: the activity feed and the Attachments widget (`AttachmentDownloadButton`) and a deployment's files (`AttachmentDownloadIconButton`), all in `AttachmentDownloadProgress.tsx`. Downloads go through `downloadWithProgress` (`trackedDownload.ts`), which puts an `AbortController` in the shared store beside the progress (`setAttachmentDownloadAbort`); `cancelAttachmentDownload(id)` aborts it. `downloadEntityAttachment` takes a `signal`: the requests in flight are aborted, a cancelled range is never retried, a half-written picked file is removed, and an AbortError (`isDownloadAbort`, `downloadAbort.ts`) is thrown, which `downloadWithProgress` swallows so a cancel shows no error and no `onSaved` banner. A new download place must use `downloadWithProgress` and one of those buttons.
- **Delete** is for the uploader or an admin (`isAdmin` from `usePortalAccess`), and hidden once the case is closed, an admin included (`canDeleteAttachment` in `utils/canDeleteAttachment.ts`, used by `canDeleteAttachmentRow` on the case page); the backend enforces it (an admin's delete is marked by the CSM backend for entity-service, never by the browser) (403/409 messages are shown as-is). A 429 is shown as "wait a minute". There is no rename: a stored attachment has no editable name or description.
- **Create forms never send files in the create request.** `AttachmentsField` only holds the chosen `File`s (`PendingAttachment`); once the case or service request exists, `uploadAttachmentsToCase` uploads them (concurrently, independently) and `failedUploadsMessage` tells the engineer the record was created and which files failed, so a failed upload never masks a successful create. **A security report is the exception: its files go FIRST.** `CreateSecurityReportPage` requires at least one chosen file, uploads them as drafts of the project (`useReportDraftUploads` / `reportDraftUploads.ts`: `uploadEntityAttachment` with `projectId` and `type: "work_item"`, one after another, with progress and a Cancel on the form through `EditorUploadProgress`) and only then sends the create request naming them in `attachmentIds`; entity-service links them to the case it creates and refuses a security report with none. So a cancel or a refresh during the upload creates no case. A file that finished is remembered per `File` and project, so Submit again after a failed create does not send it twice, and a cancel shows no error. A draft whose case is never created is left to the server's cleanup.
- **Deployment attachments** use the same flow with `type: "deployment"` (`DeploymentAttachmentsPanel`): upload, list (`POST /attachments/search`, `referenceType: "deployment"`), download and delete.
- **Comment images**: `useResolvedInlineImageHtml` reads `GET /attachments/inline/{id}/content` (a 410 shows the "removed" placeholder, a 404/400 leaves the image unresolved). A pasted image is kept in the editor as a local `blob:` preview and uploaded only when the comment is sent (`inlineImageUploads.ts`).
- **Attachment size limits come from the server, not `window.config`** (the old `CSM_PORTAL_ENTITY_ATTACHMENT_MAX_MB` / `CSM_PORTAL_INLINE_IMAGE_MAX_MB` keys are gone; entity-service is the single source of truth). `useGetAttachmentLimits` (`api/useGetAttachmentLimits.ts`) reads `GET /attachments/limits` (`{maxFileBytes, maxInlineImagesTotalBytes, directTransferThresholdBytes}`, cached 5 minutes) and `AuthorizedAppShell` starts it once the caller is allowed in. `useAttachmentLimits()` returns `{maxFileBytes, maxInlineImagesBytes, directTransferThresholdBytes}` and falls back to 16 MiB (entity-service's default) / 1 MiB (`DEFAULT_ENTITY_ATTACHMENT_MAX_MB`, `DEFAULT_INLINE_IMAGE_MAX_MB`) and 0 (always through the backend) while loading or if the request failed; the server still enforces the real limit, the fallback only affects the early check and the text shown. Components call the hook; plain functions (`inlineImageRefusal`, `imagePasteRefusalMessage`, `inlineImagesTotalMessage`) take the limit as an argument. A test provides the limits by mocking `useBackendApi().get` for `/attachments/limits` (or mocking `@api/useGetAttachmentLimits`).
- **Inline image limits (comments and descriptions)**: at most 5 images (`MAX_COMMENT_IMAGES`) and the server's `maxInlineImagesTotalBytes` in total (also the largest single image; see "Attachment size limits" above). `components/rich-text-editor/inlineImageLimits.ts` totals the sizes of the images already in the draft (`rememberInlineImageSize` is called when the editor hands a file to its uploader) plus the new one and refuses the one that goes over, on both paste and the toolbar button, before anything is uploaded; the refusal reasons are `size`, `type`, `count`, `total` and `disabled`. An editor with no `onImageUpload` shows no image button and refuses a pasted image (`disabled`); **nothing is ever embedded as base64 any more**. Without an `onPasteError` handler the editor says why in a line under itself.
- **Create forms upload description images before the record exists**: images stay local `blob:` previews while the person writes (`queueInlineImage`); on submit `usePreCreateInlineImages(projectId)` (`uploadImagesBeforeCreate` in `inlineImageUploads.ts`) first uploads them all in parallel as draft images of the project (`uploadEntityAttachment` with `projectId` in place of `parentId`, `type: "comment"`), rewrites each src to `/<attachment id>`, and only then is the single create request sent, followed by the separate attachments (`uploadAttachmentsToCase`). Entity-service links the referenced images to the new record and answers 400 with a message for a bad reference. If an image upload fails nothing is created, the message is shown and the form is kept; a retry re-sends only the images that failed (stored ones are remembered per blob URL and project). The hook returns `onImageUpload: undefined` until a project is chosen, which switches image insertion off. Wired on the case, security report and engagement create pages. Every other rich-text field (problem and change request forms, service request catalog variables, announcements, KB articles, time cards, edit dialogs such as `EditCaseDetailsDialog`, comment editing) has no project to scope to or no description-link support, so it passes no uploader and has image insertion disabled; turn one on by passing `usePreCreateInlineImages(projectId).onImageUpload` and calling `uploadImages` before the create call.

## Product discussion bodies render raw GitHub HTML: never regex over that HTML

`CsmCaseCommentBubble`'s `githubAssets` prop (passed only by `ProductDiscussionTimeline`) switches a body to
`markdownToHtmlGitHub` (markdown-it with `html: true`) and `sanitizeGitHubHtml` (its own DOMPurify instance), then
`useGitHubAssetHtml` loads GitHub images through `GET /product-work-items/{id}/github-assets` and turns file links
into chips (`utils/githubAssets.ts`). On that path the bubble does **not** run `linkifyBareUrls`, `replaceSnLinks`
or `replaceCallRequestLinks`: they match tags with `<[^>]*>` over the HTML string, so a `>` kept inside an
attribute value of raw HTML (`alt="a>https://x/onerror=..."`) is rewritten into live markup after sanitizing
(found in review; `CsmCaseCommentBubble.test.tsx` "never turns a '>' inside an attribute into markup"). Any
transform added after `sanitizeGitHubHtml` must work on the DOM, not on the string. Only GitHub asset images load
(through the proxy): `rewriteGitHubAssetHtml` turns any other http(s) `<img>` into an "Open image" link and removes
every `<source>`, so a body cannot make the viewer's browser fetch from another host. Without the prop (every case
comment and description) nothing here runs and the old pipeline is unchanged.

## The React Compiler memoises reads of the clock

`vite.config.ts` runs `babel-plugin-react-compiler`, which caches any call whose arguments never change. A
component that reads "today" or "now" in render (`new Date()` behind a helper) keeps the first value forever:
the product discussion dashboard's date window stayed on yesterday after midnight until "now" became state
(`ProductDiscussionDashboardPage.tsx`, refreshed on a timer and on Refresh). Keep the current time in state; an
`eslint-disable` comment above the code also makes the compiler skip the component, which hid the bug once.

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

## Data fetching

TanStack React Query is the only data-fetching layer — no other state-management library. Custom hook naming is verb-prefixed and consistent:

- `useGetX` — read a single resource (`useGetCsmCaseDetail`, `useGetAccount`, `useGetUsersMe`)
- `usePostX` / `usePatchX` — mutations (`usePostCsmCase`, `usePatchUsersMe`)
- `useSearchX` / `useXOptions` — typeahead/autocomplete queries
- Plain domain-named hooks for composed/derived state (`useCaseComposition`, `useIsTeamLead`)

**A `useQuery` hook backed by a paginated `POST /.../search` endpoint must page through every result, not just fetch page one.** `useGetCsmCaseComments`/`useGetCsmCaseActivities`/`useGetCsmIncidentComments`/`useGetCsmIncidentActivities`/`useGetCsmChangeRequestComments` used to each issue exactly one request with `pagination: { offset: 0, limit: BE_MAX_PAGE_LIMIT }` and never look at the response's own `hasMore`/`total` — silently dropping every comment/activity past the first `BE_MAX_PAGE_LIMIT` (50) on any heavily-discussed case/incident/change request, independent of and in addition to the print-CSS truncation below (reported live as "printing a case only shows a single page and drops most comments" — two separate bugs behind one symptom). Fixed with a bounded `for` loop that accumulates every page into one array before mapping, breaking on `rows.length < PAGE_LIMIT || !response.hasMore` (a `MAX_..._PAGES = 200` safety bound guards against a wrong/always-true `hasMore`) — see any of the five hooks above, or the pre-existing precedent this mirrors, `useFindMyOngoingCases.ts`'s own paged-loop. Apply the same shape to any future hook wrapping a `BeSearchResponseBase`-shaped (`{ total, limit, offset, hasMore }`) endpoint whose result set isn't guaranteed to fit in one page. `useCsmConversationMessages.ts`/`useCsmCaseAttachments.ts` deliberately keep the single-page shape — each has its own doc comment reasoning why that list is expected to stay short — so a hook backed by this same response shape isn't automatically wrong just for not paging; check whether it actually needs to.

**A dashboard tile's click-through list is cached separately from its count, so a refresh must clear both.** The Cases list (`useGetCsmCases`, which also backs the widget preview page) keeps its pages for the whole session (`gcTime: Infinity`, `refetchOnMount: false`), so refreshing a tile only updated its number and the list it opened still showed the rows fetched before. `invalidateWidgetQueries` (tile and section refresh) now also removes the unused `CSM_CASES` pages and refetches one on screen. A new cache that is deliberately kept for the session and is reached from a dashboard tile needs the same hook-up.

**A dashboard tile refetches on window focus once its count is stale.** The query client turns `refetchOnWindowFocus` off, so a tab left idle kept showing a count that was older than the tile's five-minute `staleTime` while a click-through list was fetched fresh (tile 6, list 5). The count/list, pie/bar and group-by tile hooks set `refetchOnWindowFocus: true` themselves; it only refetches a stale query, so a tab that comes back within five minutes makes no request. A tab that stays visible and focused the whole time gets no event and still shows the last count until it is refreshed.

## Filter-bar date ranges must cap at "today" — a picker's own `minDate`/`maxDate` is not enough

Every filter bar offering a from/to date range (`IncidentsFilterBar`'s "Created (UTC)", `ChangeRequestsFilterBar`'s "Closed", `CsmTimeCardsPage`'s `FilterBar` "Work date") caps both ends at the current date — none of these events (an incident being created, a case closing, time being logged) can happen in the future, and letting a picker offer those dates invites a filter that silently never matches anything. Each of the three implements this the same way:

- A local `today...DateOnly()` helper, recomputed **every render** (not `useMemo(..., [])`, which would freeze "today" at the component's mount time and stop matching once a session is left open past a day boundary) — `todayUTCDateOnly()` when the backend interprets the field as a UTC calendar day (Incidents' created dates, Change Requests' closed dates — both sent to the backend as `T00:00:00Z`/`T23:59:59Z`), or a plain local-midnight `todayDateOnly()` when the field has no UTC labeling (time cards' `workDate`, a plain calendar date).
- The "from" field's `maxDate` is `min(today, the "to" field's current value)` — not just `today` outright — so it still can't cross past whatever "to" is already set to.
- The "to" field's `maxDate` is `today` directly (plus its pre-existing `minDate` pinned to "from").
- **The same bound must also be enforced in the onChange handler itself, not just the picker's `maxDate` prop** — MUI's DatePicker still fires `onChange` for an out-of-range value typed directly into the text field, bypassing the calendar popup's own UI-level constraint entirely.

A new date-range filter should follow this exact shape rather than only setting `minDate`/`maxDate` and assuming that alone blocks a future date.

## Native print (Ctrl+P / Cmd+P) vs. "Export as PDF" — two distinct mechanisms

Reported live: native print truncated a case to one page/dropped most comments, AND (unlike ServiceNow) there was no dedicated export button. These are two separate fixes, not one:

- **`src/styles/print.css`'s `.csm-print-expand` class fixes native Ctrl+P/Cmd+P** by defeating `overflow`/fixed-height ancestor containers under `@media print` (a browser print engine clips an `overflow:auto`/`hidden` box to its on-screen height instead of paginating its content) — applied up the specific ancestor chain from `AppLayout` → `AppShellLayout` → the case-tabs content host → `CaseTabIsolatedRouter`'s per-tab scroll container. A real bug (reported live — printing a case truncated to one page) survived an earlier PR's own CSS fix because that PR's test never exercised the *real* component tree: `AppShellLayout.tsx`'s `main` `Box` pairs `flex: "1 1 0"` with a literal `width: 0` (a common "never grow past your allotted flex share" trick) — harmless on screen, but once `.csm-print-expand`'s `flex: none !important` takes that box out of flex layout under print, the same literal `width: 0` becomes a real block-level constraint instead of an inert flex-basis, collapsing that box (and every `width: 100%` descendant resolving against it) to zero. `.csm-print-expand` now also resets `width: auto !important; min-width: 0 !important` for exactly this reason. Any *new* container added to this print-expand chain needs the same width/min-width reset checked, not just `height`/`overflow`/`flex` — and needs verifying against the real component tree (jsdom can't validate `@media print` layout), not a synthetic isolated test. This mechanism is otherwise untouched/unrelated to the export button below — Ctrl+P still renders the on-screen UI, just correctly paginated now.
- **"Export as PDF" (`@components/ExportPdfButton`) is a *different* feature**, added to `CsmCaseDetailPage.tsx`/`CsmIncidentDetailPage.tsx`/`CsmChangeRequestDetailPage.tsx`'s Back-button row (wrapped in a `Box(display:"flex", justifyContent:"space-between")` so Back stays left-aligned; success-render path only). It does **not** call `window.print()` — it builds an actual standalone report document with `jsPDF` (already a dependency — see `features/updates/utils/updateReportPdf.ts`, the pre-existing PDF export this one's structure is modeled on: a manual `{ doc, y }` cursor, `writeWrapped`/`ensureSpace`/word-wrap via `splitTextToSize`, no HTML/DOM rendering). Shared drawing helpers live in `@utils/pdfReportKit`:
  - **`writeReportHeader`** — a colored band with the title/subtitle, the report's one "branding" touch.
  - **`writeDetailsTable`** — a real `jspdf-autotable` table for a case/incident/CR's compact key/value fields (a table works well here: short, bounded-length values). A row can carry a `colorRole` — `error`/`warning`/`success`/`info`/`default`, approximating this app's own chip-color roles — to render a state/severity/priority/impact value in status color.
  - **`writeActivityList`** — the full activity trail (comments, audit entries, attachments, feedback), rendered as a free-flowing list (a bold "When · Actor · Type" line, then a full-width paragraph), **not** a table. It *was* a `jspdf-autotable` table (`writeActivityTable`) originally, matching `writeDetailsTable`'s look — reverted after live feedback: a table cell has to accommodate the single longest wrapped entry in the whole report, and unlike the compact details fields, a comment can be arbitrarily long, so a handful of long comments ballooned the report's page count and squeezed the Details column into awkward narrow wrapping. `writeDetailsTable`'s table format was explicitly kept, since that concern doesn't apply to short key/value fields.
  - Plus the lower-level `writeWrapped`/`writeHeading`/`ensureSpace`/`writeBulletList`/`writeKeyValueLine`/`writeDivider`/`stampFooterPageNumbers`/`safeFileNamePart`/`condenseBlankLines`/`htmlToPdfPlainText` primitives underneath — so a third report generator doesn't have to re-derive the same page-break/list math.

  Each entity type has its own thin generator (`csm-cases/utils/caseReportPdf.ts`, `csm-operations/utils/{incidentReportPdf,changeRequestReportPdf}.ts`) building on that kit and pulling in most of that entity's own detail-endpoint fields (not just a curated handful), since case/incident/change-request each have a different field shape and there's no single generic "detail entity" type to render from.

  - **Rich-text HTML (case `description`, a CR's plan fields, a comment body) must go through `htmlToPdfPlainText` (`@utils/pdfReportKit`), never `@utils/sanitizeHtml`'s `stripHtmlTags`.** `stripHtmlTags` is built for "a subject line stored as plain text" (its own doc comment) and works by removing every tag via DOMPurify (`ALLOWED_TAGS: []`) before reading `textContent` — which has no concept of block boundaries, so `<p>Hi Team,</p><p>We need...</p>` collapses to "Hi Team,We need..." with nothing between them. Reported live: real multi-paragraph/bulleted rich-text content (an outage request with a paragraph intro and a bulleted "Request Details" list — normal, legitimate authoring) rendered in the PDF as a single run-on wall of text, while the identical content rendered correctly, properly spaced, on screen. `htmlToPdfPlainText` instead sanitizes with `sanitizeRichTextHtml` (the same pass used for on-screen `dangerouslySetInnerHTML` rendering, so it keeps block tags) and walks the resulting DOM itself: a block element (`p`/`div`/`li`/`ul`/`h1-h6`/etc.) gets a trailing newline once its children are done, `<li>` gets a leading "• ", and `<br>` becomes a newline — while a purely inline element (`<strong>`/`<em>`/`<a>`/`<span>`) contributes no break of its own, so `<strong>Short Description:</strong> Test outage...` still reads as one line, matching how it looks on screen. Always pipe the result through `condenseBlankLines` afterward (nested block structure can still produce more than one blank line between real paragraphs). Any future PDF report generator must use `htmlToPdfPlainText` for the same reason — `stripHtmlTags` silently drops structure it was never designed to preserve.
  - **The activity list must cover every lane `CaseActivitiesFeed.tsx` merges into its own on-screen feed, not just comments.** That component's "N entries" badge (`CsmCaseDetailPage.tsx`) counts across *four* lanes: `comments` (itself already including the pre-case chat transcript — `mergedComments` on that page), the separate `useGetCsmCaseActivities`/`useGetCsmIncidentActivities` audit-trail query, uploaded attachments, and CSAT feedback submissions. This was fixed in two passes, each reported live as still incomplete: the first pass added only the audit trail (reported as "not getting all the comments"/"all activity response should be there" persisting even after that fix); the second pass added attachments and feedback (case) and attachments (incident) once it was clear the export still didn't match the on-screen "N entries" count. `generateCaseReportPdf`/`generateIncidentReportPdf` now take the full set of parameters each page already has loaded for its own feed — `(detail, comments, activity, attachments, feedback?)` — no extra fetches, just wiring what's already on the page through to the export. Each page must pass the *same* values it passes to its own `CaseActivitiesFeed` (`mergedComments`/`comments`, `activityAudit`, `attachmentList`, `caseFeedback`), not a narrower query result, and `ExportPdfButton` must be `disabled` while any of those queries (comments/activity/attachments/feedback/chat) are still loading — otherwise the export can silently ship built from a partial feed. A field change becomes one plain-text line via `describeAuditEntry` (`@features/csm-cases/utils/caseActivityFeed` — "Label: old → new", multiple changes in one transaction joined with `;`, falling back to the entry's own `description` for an older/synthetic entry with no structured `changes`); an attachment becomes `"<filename> (<size>)"` via `@utils/formatBytes`; feedback becomes `"<ratingLabel>: <comment>"` (or just the rating label with no comment). All rows merge into one array and sort by raw ISO timestamp — never the already-formatted display string, which doesn't sort chronologically as plain text — before being handed to `writeActivityList`, whose heading reads `"Activity (N entries)"`, matching the on-screen badge's own wording exactly rather than a bespoke breakdown that has to be kept in sync by hand. Change requests have no audit-trail *or* attachments lane in their on-screen feed at all (`CsmChangeRequestDetailPage.tsx` itself passes `audit={[]}`/`attachments={[]}` to its own `CaseActivitiesFeed`), so `generateChangeRequestReportPdf` stays comments-only — genuinely everything the API/on-screen feed has for a change request, not an oversight. **Before trusting that a report generator is "complete," diff its parameter list against the exact props the same page passes to its own `CaseActivitiesFeed` — that's the authoritative list of lanes, not the generator's own doc comment.**
  - **`writeHeading`'s level-2 accent underline needs real clearance before the next content, not just its own tight `PDF_LINE_HEIGHT` gap.** The underline used to sit only ~5mm below the heading text's own baseline, then just 2mm before the next line of body text began — tight enough that a normal 10pt line's ascenders (~2.5mm above its own baseline) reached back up past the underline, rendering as a stray horizontal line struck through the first line of text under *every* level-2 heading in the report (reported live, visible under "Description" and, on inspection, every other section). Fixed by widening that specific post-underline gap to 4mm. Any future change to heading spacing needs to re-verify this specific overlap, not just "does the heading look fine on its own."
  - **`writeDivider` (the rule between `writeActivityList` entries) uses its own distinct, more prominent styling — `PDF_STRONG_DIVIDER_COLOR` ([165,171,181], a visibly darker gray) plus a heavier 0.4 line width — rather than reusing `PDF_DIVIDER_COLOR`.** That constant stays as originally tuned, for `writeDetailsTable`'s own subtle grid lines: a rule meant to be barely-there *inside* a bordered table reads as basically invisible when it's the only visual separator between two full activity entries in an otherwise plain list (reported live). `writeDivider` also leaves a real margin (5mm) *after* the rule, not just before it, so the next entry's own "When · Actor · Type" line doesn't feel like it's crowding the divider.
  - **A state/field-change description's "old → new" arrow must go through `toPdfSafeText`'s punctuation-fallback map, or it silently disappears.** `describeAuditEntry` (`@features/csm-cases/utils/caseActivityFeed`) builds its text with a real Unicode "→" — outside jsPDF's WinAnsi/Latin-1 range same as any other non-ASCII character — which the safe-text filter used to just drop with nothing in its place, rendering as "State: Open  Work In Progress" with a blank double-space gap where the arrow belonged (reported live). Fixed by adding `"→": "->"` (and `"←"`/`"⇒"`) to `PDF_PUNCTUATION_FALLBACK` in `@utils/pdfReportKit`, the same mechanism already used for curly quotes/em-dash/ellipsis. Any future report content built with a Unicode arrow (or similar decorative character) needs a fallback entry here too — `toPdfSafeText` has no "render unknown glyph as a placeholder" behavior, unmapped-and-out-of-range always means silently dropped, not visibly wrong.
  - **A comment's `bodyHtml` must go through `commentContent.ts`'s cleanup pipeline before `stripHtmlTags`, not straight through it** — all three report generators call `preprocessCommentBodyHtml` (unwraps `[code]` wrapper tags / renders bot Markdown, then strips the backend sync layer's own "Customer comment added" label) and filter the comment list through `hasDisplayableContent` first. Skipping this (as the PDF export originally did) reproduces a real, previously-fixed bug one level up: `CsmCaseCommentBubble.tsx` already runs every on-screen comment through this exact pipeline (and already hides a comment `hasDisplayableContent` says has nothing left to show) for the same reason — some backend-synced entries carry no real message at all, just that literal label — reported live as the PDF report showing whole rows of "Customer comment added" as if that were the actual comment text, instead of either the real message or (for a label-only sync entry) not being listed at all. `preprocessCommentBodyHtml` (`@features/csm-cases/utils/commentContent`) is the shared extraction of that bubble's own preprocessing memo, kept in one place so a future fix to the pipeline (a new label variant, a new `[code]`-wrapper quirk) only has to happen once and reaches every consumer — the bubble, and any current or future non-bubble renderer of comment content (PDF export today).
  - **Every string drawn into the PDF routes through `toPdfSafeText` first** (inside `writeWrapped`/`writeReportHeader`/the table helpers — no call site needs to remember this itself). jsPDF's standard "helvetica" font only supports the WinAnsi/Latin-1 character set; a display name (or any other free text) carrying an emoji, flag/regional-indicator sequence, or a zero-width/invisible character from its source system renders as visibly garbled, widely-spaced gibberish instead of failing loudly — reported live as a name ending in stray characters like "$æ". `toPdfSafeText` iterates by Unicode code point (`Array.from`, not raw UTF-16 indexing, so a surrogate-pair emoji is consumed as one unit rather than leaving an orphaned half behind), maps common "smart" punctuation (curly quotes, em/en dash, ellipsis, nbsp) to its plain-ASCII equivalent, and drops everything else outside 0x20-0xFF. Any new PDF report generator must draw text through this kit's helpers (not raw `doc.text`/an autoTable `body` built without it) to get this for free.
  - `jspdf`/`jspdf-autotable` are dynamically `import()`ed from each page's `handleExport*Pdf` callback (not statically imported), matching the Updates feature's own convention of keeping them out of the main bundle; unlike that existing precedent, this callback wraps the import in a try/catch and surfaces a failure via `showError` (`ExportPdfButton` itself just tracks the pending/disabled state — it doesn't swallow the error, the caller owns reporting it). The button is disabled while that page's own comments query is still loading, so an export can't ever be built from a partial comment list.

## Change request form: customer project, deployments, deployment products, customer group

The change request create page and edit dialog share `useChangeRequestScope` (`features/csm-operations/hooks`) and `ChangeRequestScopeFields` (`features/csm-operations/components`) for **Customer Project -> Deployments / Deployment products**, plus a read-only **Customer Group** (`ChangeRequestCustomerGroupField`, same file). The hook owns the cascade; its single data source is `useChangeRequestScopeLookups` (`POST /change-requests/link-options`), which returns the project's deployments (each with its `type` — a deployment already carries its environment role, so there is **no Environments field**), the project's `customerContacts` and, for the deployments chosen so far, the deployment products that follow.

- Changing or clearing the project clears the deployments below it and re-derives the Customer Group. Deployment products are never picked — they are derived (`productsReady` is false while the lookup for the current selection is in flight, and the products are then not sent).
- **Customer Group is read-only and derived.** It is the chosen project's registered contacts (the people asked at the customer gates, who answer in the customer portal), shown as name chips with a lock icon, helper "Derived from the customer project's registered contacts" ("Select a Customer Project first." / "—" until a project is chosen, "No registered contacts on this project…" when empty). It is not form state, not in drafts or clones, and **never sent**: the backend refuses `customerGroupId` (and `environmentIds`) with a 400. The detail page shows the same list from `customerContacts`; at a customer gate with an empty list the Approval tab explains that no customer approvers were assigned (`noCustomerContactsHelper`).
- **Refusals of the create are worded by the entity service and shown as written.** A person with no ServiceNow account (a user created in this database, which nothing in the web can tell apart in the picker) or an assignment group ServiceNow does not have is refused by the create itself with a 400 that says who or what cannot be used, why, and which field to change. The create form shows every 4xx message of the entity service as written in its error banner (`CreateChangeRequestPage` `onError`), so keep that wording on the entity-service side and do not replace it with a generic message here.
- Sent only when non-empty. The create page sends `projectId`, `deploymentIds`, `deploymentProductIds` (plus `category`, `comment`, `workNote`); the edit dialog sends the three scope fields **together** when any of them changed (the backend validates them as a unit), and not at all once the CR has been approved -- from Customer Approval / Scheduled on, i.e. editable only in New, Assess and Authorize (the dialog locks the deployments with the reason; the backend refuses from there on). The **Customer Project itself is editable only in New** (see the next section): after New the dialog shows it read-only and, when only the deployments changed, sends the stored project beside them, which the backend accepts as a no-op. A saved project can be swapped (in New) but not cleared (the patch cannot express "no project").
- Clone carries the project and category, but deliberately **not** deployments / products: they name the deployment the change targets, and a clone exists to promote the change to another one. A draft or clone from before this change may still hold `customerGroupId` / `environmentIds`; they are ignored (not read, not re-saved).
- The draft keeps display names next to the ids (`*Labels`), because the pickers only know ids; without them a restored form shows raw UUIDs.
- The detail response's `category` is the enum value (or an `{id, name|label}` ref on older responses) — always read it through `changeRequestCategoryValue` / `changeRequestCategoryLabel`.
- e2e: `tests/e2e/utils/fakeChangeRequestApi.ts` fakes the whole slice (projects, link-options with per-project contacts, create, PATCH, detail) with the backend's own validation (including the `customerGroupId` / `environmentIds` refusals), so the cascade, wire payload, 400 path and lifecycle are tested without creating records anywhere.

### Change request tags: the case page's widget, dialog and hooks, not a copy

`CsmChangeRequestDetailPage` shows a change request's `tags` (on
`BeChangeRequestDetail`, the same shape as a case's) in the case page's own
`TagsWidget` (`csm-cases/components/CaseDetailWidgets`), mounted under the
Overview card, and adds one through the case page's `AddTagDialog` (whose
type-ahead is `useSearchTags`, `POST /tags/search`). The writes are the case
hooks themselves: `useAddCaseTag` / `useRemoveCaseTag` (`csm-cases/api/useCaseTags`)
call `POST /cases/{id}/tags` / `DELETE /cases/{id}/tags/{tagId}`, which take a
work item id, so they are given the change request's id and -- their one
parameter added for this -- the detail query key to invalidate
(`[CHANGE_REQUEST_DETAILS, id]`; the case detail key stays the default), so the
chips follow a write. Do not fork the widget, the dialog or the hooks for
another work item type: pass the id and the detail key. The widget is read-only
without `canWrite` (no Tag button, no chip delete), and not rendered at all when
the backend carried no `tags` array (another data source). Tags are staff
bookkeeping -- the backend leaves them null on a customer's read -- and a change
request's tag is never mirrored to the previous system. e2e: the fake API holds
them (`seedTags`, `tags()`) behind the same case tag routes and `POST /tags/search`.

### The customer's part is fixed once approval is requested (Edit dialog, action bar)

Who the customer is (the **Customer Project**, from which the read-only Customer Group is derived) and whether they are asked (the **Customer Approval** / **Customer Review** tick boxes) are fully editable only in the creation phase, the state **New**. The rule, a pure function of `(state, the stored tick box, whether the change has a project)` and therefore computed client-side in `features/csm-operations/utils/changeRequests.ts` exactly as entity-service decides it (the backend stays the authority and answers 400; its message still shows in the dialog's `saveError`):

- **New:** the project and both boxes are editable (a box can be ticked and unticked; a project can be chosen or swapped).
- **After New** (Request Approval was pressed; a change request never returns to New) the Customer Project is **frozen for everyone**: the dialog shows it read-only with "Fixed when approval was requested. Cancel and clone to change it." (`customerProjectLockedReason`). A correction is Cancel + Clone; there is no override.
- **After New a tick box is add-only** (`customerApprovalLockedReason` / `customerReviewLockedReason`, each taking `(state, {stored, hasProject})`): a **ticked** box is read-only ("Once approval has been requested a customer requirement can be added but never removed."); an **unticked** one stays tickable until the gate it controls (Customer Approval: while the change is New / Assess / Authorize; Customer Review: until Customer Review), with the helper "Once saved this can't be removed." (`customerRequirementOnceSavedHelper`), is disabled past its gate with "Locked: the change request has already reached the customer approval|review step or later.", and is disabled when the change has **no project** ("Needs a Customer Project, which can no longer be set. Cancel and clone."). A ticked box can never be unticked, so nothing can untick the customer's part to skip it: a Re-schedule asks the same contacts again.
- **Request Approval needs somebody to ask** when a customer box is ticked. The backend refuses it (a 400 in words, `REQUEST_APPROVAL_NEEDS_PROJECT` / `REQUEST_APPROVAL_NEEDS_CONTACT` in the fake) when the change has no Customer Project, and when it has one but nobody on it can be asked (no registered portal-user contact other than the requester, none still active): such a change would reach Customer Approval / Customer Review with nobody to answer and, with no staff action that answers for the customer, could only be cancelled (or rolled back from Review). The action bar says so up front where the page knows: disabled with "Select a Customer Project before requesting approval" (`requestApprovalNeedsProjectReason`) or, when the change's own `customerContacts` is an EMPTY list, "Register a contact for the Customer Project before requesting approval" (`requestApprovalNeedsContactReason`); both are wired into `TARGET_BLOCKED_REASON.assess` after the team check, as a focusable labelled wrapper (`Request Approval: <reason>`). Neither reason is ever given for an Emergency change (both helpers return `null` for `isEmergencyChangeRequestType(cr.type)`): the backend ignores its two customer boxes, so a box still ticked on an older or synced row asks nobody and Request Approval stays enabled with no project and no registered contact. Where the page cannot tell (the requester is the project's only contact, or a contact cannot sign in yet: `customerContacts` lists them all) nothing is guessed and there is deliberately no second definition of who can be asked in the web: the request goes out and the backend's words show in the error banner (`showError`), the place every refused transition uses. Ticking a box on after New is refused the same way when nobody on the project can be asked; the Edit dialog does not pre-empt it (the box stays tickable) and shows the words in `saveError`, and the create form shows any refused create's message verbatim in the same banner (a create in New is never refused for this).
- Deployments and deployment products keep their own window (editable until the change request is approved: New, Assess, Authorize) and always within the frozen project.
- **One table, two modules.** `utils/__tests__/changeRequests.test.ts` writes the rule out one row per state under the ids `"<STATE>/<column>"` and outcome codes of the backend's Go truth table (`entity-service/internal/repository/change_request_customer_lock_test.go`); neither imports the other's file (the container tests copy only entity-service), so a rule change must change both and a drift shows as a failing row. `NO_CUSTOMER_CONTACTS_HELPER` no longer promises that changing the project routes the step (it cannot be changed any more).
- e2e: the fake API enforces the same freeze, add-only and Request Approval rules with the backend's own messages (`projectFrozenMessage`, `requirementCannotBeRemovedMessage`, `requirementNeedsProjectMessage`, `requirementGatePassedMessage`, `REQUEST_APPROVAL_NEEDS_PROJECT`, `CANNOT_RETURN_TO_NEW`, exported from `fakeChangeRequestApi.ts`). A spec whose change has a customer box ticked needs a Customer Project (`{ projectId }` as the fake's scope) with a registered contact other than the creator (Acme: Mia and Max) before Request Approval; Gamma has none, so `describe("Request Approval is refused when nobody can be asked")` uses it. The dead end that remains for OLDER changes (already at a gate with nobody asked) starts there instead: `api.startAtState("customer_approval" | "customer_review" | "review")` in the Playwright fake (`openOlderChangeAt` in the lifecycle spec) and `lcSeedAtGate` in the page test's fake backend; a real-stack row is CHG0039104 (below). Real stack, in "the customer requirements lock": the refusal test finds a project whose throwaway change reports no `customerContacts` (the generated projects hold no registered portal-user contact, so the backend's own answer picks it, not a second definition in the spec) and asserts the fake's exported words against the real API, the disabled button and the Edit dialog's `saveError`; it skips when every project of the database has a contact.

### Every create field is editable, and an approved change request is read-only

The edit form (`EditChangeRequestDialog`, inline on the detail page) offers every field the create form sets: Subject,
Type (New only: it decides the approval flow, `CHANGE_REQUEST_TYPE_FROZEN_REASON` after; choosing Emergency unticks both
customer boxes in the same request, which the backend requires), Impact, Priority (read through
`changeRequestPriorityValue`; `planning`, which only a change request migrated from the previous system carries, is not one
of the form's values, so the select starts empty and nothing is sent for it), Description, Justification and Risk and
impact analysis (sent as `impactDescription`), beside the fields it already had. Only what changed is sent. The detail's
`priority`, `changeRequestType` and `likelihood` are plain strings, shown under "SRE details" (and the priority in the
PDF) through `changeRequestChoiceLabel`: a lower-case value (the PostgreSQL data source's) in sentence case, a label of
the previous system as sent.

Once the change request has been approved (`changeRequestApprovedReadOnlyReason`: Customer Approval, Scheduled, Implement,
Review, Customer Review, Closed, Rollback -- CAB approval received, or a Standard change scheduled; not Canceled) every
field is disabled under one notice and the form's inputs are the internal **Work note**, sent as `workNote` with the
button "Add work note", and, in Implement, Review and Customer Review, the deviation from the implementation plan (next
section). This mirrors entity-service's approved-content lock (400 `change_request_approved_read_only`),
which is the authority; the deployments' window (`changeRequestScopeLockedReason`) closes at the same point, and the review
box can no longer be added after the approval. A work note can ride with any save before the approval too;
`usePatchChangeRequest` refreshes the comments query when one was sent. The CSM microapp disables its Edit button in the
same states. e2e: the fake API refuses the same edits in the backend's words (`approvedReadOnlyMessage`, `APPROVED_STATES`).

### The deviation from the implementation plan (recorded from Implement on, final once closed)

What the implementation or the review actually did differently from the approved implementation plan
(`implementationDeviation`, rich text; entity-service CLAUDE.md, "The deviation from the implementation plan", has the
backend rules). It is the one field the approved lock leaves open, and only while implementation is under way (the
deviation is only relevant during implementation):

- **When** (`implementationDeviationLockedReason(state, stored)`, mirroring the backend's `checkDeviationEditable`, which judges
  the stored state): editable in Implement, Review and Customer Review (`implementationDeviationRecordable`); before that it
  cannot be recorded (400 `change_request_deviation_not_yet`, reason `IMPLEMENTATION_DEVIATION_NOT_YET_REASON`), except that in
  New one a clone carried over can be cleared (`IMPLEMENTATION_DEVIATION_CARRIED_OVER_REASON`); final once the change is closed,
  canceled or rolled back (400 `change_request_deviation_final`).
- **Edit form** (`EditChangeRequestDialog`, `implementationDeviationOffered`): in Implement, Review and Customer Review it sits at
  the top beside the work note, under the notice `CHANGE_REQUEST_APPROVED_DEVIATION_OPEN_REASON` (`changeRequestApprovedNotice`;
  Customer Approval, Scheduled, Closed and Rollback get `CHANGE_REQUEST_APPROVED_READ_ONLY_REASON`, "Only work notes can be
  added"), and the button reads "Save" once it is edited ("Add work note" otherwise). Cleared with `""` like the plan fields
  (`useRichTextPlanField`). In every other state it is shown read-only with the reason when one is stored, and not shown when
  none is. In New a stored one (`implementationDeviationClearable`; "stored" as the backend judges it, `hasImplementationDeviation`:
  `isBlankHtml`, no text once the markup is removed, so `<p><br></p>`, `&nbsp;` and an image alone are none -- entity-service's
  `IsBlankRichText` mirrors `isBlankHtml`, stores such a value as NULL and reads a stored one the same way) is shown read-only under the implementation
  plan by `CarriedOverDeviationField`, with "Clear deviation": the choice is sent as `implementationDeviation: ""` with the
  save, so the engineer folds it into the plan and clears it in one save or in two ("Keep deviation" undoes it; the text stays on
  screen to copy from).
- **Request Approval** (`ChangeRequestActionBar`, `TARGET_BLOCKED_REASON.assess`): disabled with the focusable, labelled reason
  `REQUEST_APPROVAL_NEEDS_DEVIATION_CLEARED_REASON` while a change in New has a deviation stored
  (`requestApprovalNeedsDeviationClearedReason`, every type), after the team, project and contact reasons; the backend refuses it
  with 400 `change_request_deviation_not_incorporated`.
- **Plan tab** (`CsmChangeRequestDetailPage`): `ImplementationDeviationSection`, right under the Implementation plan section, a
  named region with a warning-coloured edge and icon (prominent without being an alert). The Plan tab is not the default one, so
  its label carries a small warning dot and the tab's accessible name becomes "Plan, has a deviation from the implementation plan"
  (an explicit `aria-label`: Chrome's computed name of the flex label put a space before the comma). The Plan card renders for
  a deviation alone. It shows what is stored, in every state.
- **Clone** copies it (`buildCloneChangeRequestNavState`, `CLONE_SOURCE_GAP_MESSAGE`); the create form shows it only when it
  opened with one (a clone or a draft of one), under the implementation plan, read-only with the same explanation and "Clear
  deviation" (`CarriedOverDeviationField`); left as it is, it is sent (non-blank only), and the new change then has to clear it
  before Request Approval. The draft keeps it (`ChangeRequestDraft.implementationDeviation`, optional; a cleared one is kept as
  blank, and the clone's text is still offered with "Keep deviation").
- **PDF export** writes it after the implementation plan. Not in the bulk edit. Not in the CSM microapp (its detail shows no plan
  at all).
- Internal: the backend never returns it to a customer, and the customer portal has no field for it.
- Tests: `EditChangeRequestDialog.test.tsx` ("deviation from the implementation plan"), `CsmChangeRequestDetailPage.test.tsx`
  (same), `CreateChangeRequestPage.test.tsx` (Clone prefill), `ChangeRequestActionBar.test.tsx` ("Request Approval needs the
  deviation a clone carried over cleared"), `changeRequests.test.ts` (one row per state, row ids as the backend's
  `TestDeviationEditRefusal_PerState`), `ImplementationDeviationSection.test.tsx`; e2e `change-request-lifecycle.spec.ts` ("the
  deviation from the implementation plan (mocked backend)"), whose fake API holds the plan and the deviation (`seedPlan`,
  `plan()`) and refuses in the backend's words (`deviationNotYetMessage`, `DEVIATION_CARRIED_OVER_MESSAGE`,
  `deviationFinalMessage`, `DEVIATION_NOT_INCORPORATED_MESSAGE`, `DEVIATION_RECORDABLE_STATES`).

### Customers never decide in the CSM portal

Customers do **not** sign in to the CSM portal: they answer a change request's Customer Approval / Customer Review in the **customer portal** (`apps/customer-portal`). So the Approvals tab only *displays* the customer stages (the Customer Group's rows, Requested) and, once the customer has answered, the outcome (the deciding contact's row Approved / Rejected, the others' Cancelled, the change Scheduled / Closed / Canceled / Rollback); an internal user who is not an approver gets no Approve / Reject there, and nobody on staff can answer for the customer (below). Consequences for tests:

- **Never sign a customer in to CSM** -- there are no `crCustomerContact*` session roles (only `crApprover` and `crInternalApprover`), and no spec drives Approve / Reject as a customer. A test that needs the customer's answer applies it **server-side** and then asserts what the CSM page shows to an internal user: on the real stack `tests/e2e/utils/customerPortalDecision.ts` (`decideAsCustomer`: a mock-oidc ID token for the contact, sent to entity-service's decision endpoint -- what the customer portal's backend forwards); against the fake API `api.customerDecides(contact, decision)` (the fake's decision route refuses a customer stage with the backend's 403 wording); in vitest `lcCustomerDecides` in `CsmChangeRequestDetailPage.test.tsx`.
- Customer sessions belong to the customer portal's own test setup, not to `tests/e2e/auth/README.md`.

**Staff never record a customer's approval or review.** While a change request is in Customer Approval or Customer Review it moves on only through the customer's own answer in the Customer Portal: an engineer answering for the customer would write a decision the customer never made into data that is audited, so there is no such action anywhere in the portal -- no button, no "Change state" entry, not even a disabled one -- whether the customer's request is pending or nobody was asked (no registered contacts). (There used to be "Bypass customer approval" / "Bypass customer review" entries; they were removed on purpose, so don't reintroduce them, enabled, disabled or "for when nobody is asked".) The backend refuses a manual `scheduled` out of `customer_approval` and `closed` out of `customer_review` from any caller; `ChangeRequestActionBar` is the second wall: `NEVER_OFFERED_TARGETS` (`scheduled`) and `isOfferedTarget` (`closed` out of `customer_review`) drop them whatever `legalNextStates` contains, with the compliance rule spelled out in the comment above them. The same `closed` out of Review (no customer review required) is an ordinary primary "Close". What staff keep, and see:

| State | Main / outlined button | "Change state" menu |
|---|---|---|
| Customer Approval | outlined **Re-schedule** (the customer is asked to approve the new time; the change stays in Customer Approval), or **Propose a different time** while a time the customer proposed waits for WSO2 (the banner carries **Accept proposed time**) | **Cancel change** |
| Customer Review | none | **Roll back** (disabled, with the reason, while the customer's review is pending), **Cancel change** |

At Customer Review the backend withholds **Roll back** while the customer's review is live (a failed review is the customer's rejection, given in the Customer Portal), so the bar lists a disabled Roll back with its reason ("Customer review is pending from <names>. A failed review is theirs to give in the Customer Portal, so the change can't be rolled back from here.") -- the one thing the pending-request plumbing is left for: the page derives it from the approval stages (`pendingCustomerReview`: an approver still `REQUESTED` on the Customer Review stage; it counts everyone asked, nameless ones and ones sharing a name included, so the reason says "A and 2 more" truthfully) and passes it as `pendingCustomerReview`; `customerGateWithheldTargets` names what is held back (only `rollback`, only at Customer Review). With nothing pending (or the approvals not loaded) Roll back is enabled exactly when the backend offers it. Nothing is shown for a pending Customer Approval beyond the header's "Awaiting Customer Approval" and the Approvals tab (who is asked). Request Approval is refused while a customer box is ticked and nobody can be asked (see "The customer's part is fixed once approval is requested"), so a change raised here no longer reaches a gate with nobody to answer; what the rest of this section covers is an OLDER change already at a gate (it got there before that rule, its contacts left the project afterwards, or it was migrated from the previous system with no request at all). When nobody is being asked at either gate the Approvals tab carries an info note (`noCustomerAskedHelper(state, customerContacts, approvals)`, one `Alert`, no new UI) saying so and what is left. The trigger is "no approver row is `REQUESTED`" (`anyApproverBeingAsked`, any stage, any label: a synced customer stage is labelled by its position, and a note that says nobody is asked must never be wrong about a change somebody IS asked about), so it covers a project with no registered contacts (the project-specific reason, `NO_CUSTOMER_CONTACTS_HELPER`, shown even before the approvals load), a project whose only contact is the requester or whose contacts are no longer active, and a legacy change that reached the gate with no stage at all (`NOBODY_ASKED_HELPER` names those causes, because the web cannot tell them apart). It is never claimed from approvals that are not known (still loading, or being refetched after a state change: the page passes `undefined` while `isFetching`, otherwise the old rows would read as nobody waiting for a moment), never when somebody still waits (an old request: only the approvers already asked may answer it), and never on a data source that sends no `customerContacts`. Its closing words are per gate (`NOBODY_ASKED_WAY_OUT`): with no registered contacts **Cancel change is the only way out of Customer Approval** (Re-schedule would ask the same empty group again, and is refused while nobody can be asked), and **Roll back or Cancel change out of Customer Review**. With registered contacts and no request waiting the web cannot tell whether anybody can be asked this time (the requester alone and deactivated contacts leave nobody; a legacy change that reached the gate with no request, on a project with eligible contacts, does get its question put by a Re-schedule, which asks them at once and writes no requirement flag), so `NOBODY_ASKED_WAY_OUT_RESCHEDULE_MAY_HELP` says what Re-schedule does (it asks them again at once and is refused when nobody can be asked) and that Cancel change is the only way out *if nobody can be asked*, instead of claiming it unconditionally. The help page (`operations.md`, "When nobody can be asked") says the same. The reason dialog (`ChangeRequestTransitionReasonDialog`) is only for Roll back and Cancel change, and its copy says what the action DOES, never why it is taken or what it "records" about a review: it opens from Review and from Customer Review, with the customer's answer given, pending or never asked, so "the review failed" would be false history in an audited record whenever no review was held (Roll back: the implemented change is being reversed; Cancel change: the approvals still waiting are withdrawn, the ones already given stay on the record, never "lost"). It focuses its Reason field when its open transition ends (`slotProps.transition.onEntered`, not `autoFocus`: the "Change state" menu closing in the same tick takes `autoFocus` away), is described by its body text, says the reason is an *internal note, not visible to the customer*, and dismisses with **"Go back"** (not "Close", which next to a confirm that closes the change reads as the action).

- e2e (`change-request-lifecycle.spec.ts`, fake API): "nobody answers for the customer" (at Customer Approval, request pending or nobody asked, the menu holds Cancel change only beside Re-schedule; at Customer Review it holds Roll back (disabled with its reason while the review is pending) and Cancel change; never a Close, never anything named Bypass; the API refuses `{ state: "scheduled" }` / `{ state: "closed" }` in words whether or not anybody was asked), "the customer's own answer is the only way on" (the customer approves in the customer portal, applied server-side with `api.customerDecides`: Scheduled / Closed, `Customer approved` / `Customer reviewed` read Yes, and nothing is sent from the CSM page; a stray manual PATCH changes no state, stamp or work note; Cancel change still records its reason first; a Roll back the page still thought possible, because a customer review request appeared behind the dialog, shows the backend's words and does not re-post the reason on retry). The fake mirrors entity-service's whole manual state change (`manualStateRefusal`, in the backend's order; a refusal is a 400 that writes nothing, not even the rest of its own request): a FINAL state (Canceled, Closed, Rollback) has no exit at all, a Re-schedule included (`finalStateMessage`, `ROLLBACK_IS_FINAL`); a target that is not a next state of the current one is a jump over a state and every approval gate on the way and is refused (`stateJumpMessage`: `{ state: "implement" }` from New, Assess or Authorize with the customer's approval ticked would skip Peer, CAB and the customer); and a Re-schedule out of Customer Approval never moves the state and opens no CAB stage: it re-asks the customer even for a row whose stored requirement is false (a migrated row defaults to false) without writing the flag, and is refused with the words of Request Approval when nobody can be asked (describe "change request approval flow — a customer's proposed time"). The fake refuses the manual answer exactly like entity-service (`customerAnswerRefusal`: always a 400 for `scheduled` out of Customer Approval / `closed` out of Customer Review; `customerStageManualRefusal("rollback")`: the Roll back refusal while the review is live), both exported so the real-stack describe asserts the same strings against the real API, and `api.syncCustomers()` makes a customer request appear behind an open page. Page-object helper: `answerForCustomerWording()` (exists only so a spec can assert the absence of "Bypass" / "Record customer approval" text, buttons and menu entries), `openChangeStateMenu()`.
- e2e, real stack ("no bypass, and the stepper, while the customer is asked"): CHG-FIXED-007 (Customer Approval) / -008 (Customer Review) with Dave and Erin still asked show Re-schedule + Cancel change only (Roll back disabled with their names at Customer Review), no Close, no Bypass, and the API refuses the manual `scheduled` / `closed` / `rollback` with the backend's text; the legacy CHG0039104 (Customer Approval, nobody asked) shows the same bar and the same refusal. Read-only: nobody answers and nothing changes. The migrated rows without a live stage carry the note too: CHG0039104 (project with contacts, no request ever made) shows `NOBODY_ASKED_HELPER` with "Cancel change is the only way out", CHG0039108 (Customer Review) shows it with "Roll back or Cancel change are the only ways out", Roll back enabled. Also real stack, in "the customer requirements lock": a canceled, a closed and a rolled-back change have no exit and no jump skips a state or a gate, each asserted with the fake's own exported wording (`finalStateMessage`, `stateJumpMessage`, `customerAnswerRefusal(target, pending, from)`) against the real API, so the fake and entity-service cannot drift unnoticed; and in the migrated-rows describe a Re-schedule on CHG0039104 (stored requirement false) leaves the change in Customer Approval, writes no requirement flag, opens one fresh customer stage and no CAB stage, and only the customer's own answer schedules it. Helpers that walk a change by raw PATCH (`walkTo` in `utils/realStackApi.ts`, `staffMoves` in the customer portal's `utils/localStack.ts`) must follow legal edges only: `walkTo` refuses up front a target a ticked customer box would stop short of.

## A time the customer proposed, and WSO2's answer (the banner, Accept, Propose a different time)

The previous system's own mechanism, which the schema already carries: a customer's proposal is written to `change_request.customer_updated_on` (a planned **start**; the planned length is kept) with WSO2's answer in `customer_updated_date_confirmation` (Agree / Disagree). The change **stays in Customer Approval** and the planned window stays what WSO2 planned until WSO2 answers; no stage, approver row or state is touched by the proposal. `{state: "authorize"}` is only the wire name of the Time Change loop (Re-schedule, counter, decline): it never moves the state and never opens a CAB stage (CAB approves once, before the first Customer Approval). The backend's side of this contract (the predicate, the PATCH shapes, every refusal text) is entity-service's `change_request_customer_proposal.go` and its CLAUDE.md / openapi.yaml; the fake API and the vitest fake mirror it.

- **Read model.** `BeChangeRequestDetail.customerProposal` (`BeChangeRequestCustomerProposal`: `startOn`, `endOn` while pending, `answer` = `pending` / `agreed` / `disagreed` / `unanswered`, `proposerRecorded`, `proposedByName` / `proposedByEmail` / `proposedOn`, `canAccept` / `acceptBlockedReason`) plus the raw `customerUpdatedOn` / `confirmCustomerUpdatedDate`. The page never infers a proposal from the raw columns: `pendingCustomerProposal(cr)` is the backend's verdict (`answer === "pending"`, an allowlist: a change in Authorize with a live CAB stage, one waiting on any other approval or an unknown approval group, a closed or scheduled one, a date equal to the plan, one with a standing answer never match) and only in `customer_approval`. Tests: `__tests__/changeRequests.test.ts` ("a time the customer proposed").
- **Banner** (`ChangeRequestProposedTimeBanner`, a `warning` `Alert`, `role="region"` named "The customer proposed a new time", under the stepper): "Planned now" beside "Proposed by the customer" (start to end, "Same length as the planned window (2 hours)"), who proposed it and when, and two answers. **Accept proposed time** (green, the one primary action) opens `ChangeRequestAcceptProposedTimeDialog` and sends `{confirmCustomerUpdatedDate: "agree", expectedCustomerUpdatedOn, expectedPlannedStartOn, expectedPlannedEndOn}` -- the proposal and the planned window the dialog showed, never a `state` (the no-Bypass rule is untouched: a manual `scheduled` stays refused, and Accept applies the customer's OWN proposal). **Propose a different time** (outlined) is the Re-schedule dialog in counter mode; the action bar's own outlined `authorize` button reads the same while a time is stored (`changeRequestTransitionLabel(target, from, pending)`), so Accept lives only in the banner. Accept is disabled with a focusable reason (`acceptProposedTimeBlockedReason`) when nobody is recorded as the proposer (first, see below), on hold, once the proposed time has passed, with no planned window to keep the length of, and when the backend says `canAccept: false` (among its reasons a date left far ahead, whose window would end after the year 2100, a window no other path may write; `customer_updated_on` is a column the previous system writes too); the backend stays the authority and its refusal shows in the dialog.
- **Nobody recorded as the proposer.** The previous system lets WSO2 users write `customer_updated_on` too, and a date left over from an old cycle looks the same, so the proposer is named only when the backend says it can (`proposerRecorded`, or a name / email came with it; `customerProposalProposer`). With nobody recorded the stored time is **not a proposal and nothing waits for WSO2's answer**, and no staff action stands in for the customer's own answer: the backend refuses an Accept with a 409 `change_request_proposer_not_recorded` and sends `canAccept: false` with that reason as `acceptBlockedReason`, so the page offers no way to accept it (the earlier "I have checked that the customer proposed this time" confirmation is gone, in the dialog and everywhere else). `customerProposalWording(customerProposalProposer(proposal))` (`utils/changeRequests.ts`) is the one place the banner, window, dialog and header wording comes from. Recorded: banner "The customer proposed a new time", window "Proposed by the customer", counter dialog "The customer proposed <window>.", header "Waiting for WSO2 to respond to the customer's proposed time" (`CUSTOMER_PROPOSAL_WAITING_REASON`). Nobody recorded: an **info** banner "A time is stored on this change request" that says "A time is stored (<window>) but nobody is recorded as having proposed it." (`storedTimeSentence`) and what that may be and what is still true (`STORED_TIME_ADVICE`: the customer is still being asked to approve the planned time), the window labelled "Stored time", **Accept disabled with the server's reason** (`PROPOSER_NOT_RECORDED_ACCEPT_REASON` is the page's own copy of those words for a backend that sends none) and **Propose a different time enabled**; the header stays at "Awaiting Customer Approval" (`changeRequestBlockingReason` only says "Waiting for WSO2..." for a recorded proposer). `openAccept` refuses to open for such a time too. **Who is recorded** is entity-service's call and nothing else: the customer's proposal records its proposer on the change request (entity-service migration 0249), and the backend names them while that record is about the stored time and the contact is still a registered contact of the project (no comment, audit or other log is read). A later write to the change by staff (a work note, an additional comment, the hold, a whole-form resend; in Customer Approval the backend refuses any field that would change) does not touch the record, so a customer's proposal stays recorded and Accept stays available. A time stored with no record (before 0249, or by another writer on a change that has had no proposal since it entered Customer Approval) is still judged by the change's last writer (and since entity-service migration 0250 a later write by anyone else first records that writer as its proposer when they are a registered contact of the project with a user record, so a customer's time stays recorded; one edited by someone else before 0250 was applied, or whose contact has no user record, reads "nobody is recorded"); entering Customer Approval voids the record, and so does a plain Re-schedule (a new round that does not move the state), so a time left over from an earlier round reads "nobody is recorded" too (the fakes clear their proposer on a plain Re-schedule the same way). The page says no more than the backend says. A date a WSO2 user wrote in the previous system is migrated history, not a daily event, because the previous system is not used in parallel after the cutover. Tests: `ChangeRequestProposedTimeBanner.test.tsx`, `ChangeRequestAcceptProposedTimeDialog.test.tsx`, the page test ("nobody is recorded as having proposed the stored time").
- **Re-schedule dialog** (`ChangeRequestRescheduleDialog`, `proposal` prop = counter mode when a customer is recorded as the proposer; **a plain Re-schedule that names the stored time when nobody is**). Re-schedule: "Set the new planned time. The customer is asked to approve it. No further internal approval is needed: the change itself has not changed.", at least one end must change, sends only the changed ends with `{state: "authorize"}` and no proposal version. Counter ("Propose a different time"): prefilled with the PLANNED window, "No CAB approval is needed", the submit is "Propose this time" for a different window and "Decline proposed time" when the window is left as it is (a decline: only the answer is written and the customer keeps their live request); the very window the customer proposed is refused up front (that is Accept). It sends `expectedCustomerUpdatedOn` and the planned window it was shown. With nobody recorded as the proposer the dialog is still titled "Propose a different time" and says "A time is stored (<window>) but nobody is recorded as having proposed it. There is no proposal to decline.", but it is a plain Re-schedule: there is no "Decline proposed time" (a request with no window is refused by the backend with a 400, never answered with a silent Disagree against a date nobody proposed), at least one end must change, the stored time itself may be the new window (nobody proposed it, so there is no "that is Accept's" note), and no answer is written on the stored time. It still sends the stored time and the planned window it was shown, so one that moved is refused in words. Both dialogs and the Accept dialog work from a **snapshot** of the change and proposal as they were when opened (`CsmChangeRequestDetailPage`): a proposal or window that moved behind them is refused by the backend in words, and the dialog keeps what the engineer was shown.
- **A refusal that means the change moved on.** The page reads the refusal's `errorCode` (`BackendApiError.payload.errorCode`, never its words). A 409 that names one of `ChangeRequestErrorCode` (`utils/changeRequests.ts`: schedule changed, not proposable, proposal not now, no planned window, on hold, proposer not recorded) means what the dialog showed is no longer what is stored and the same request would be refused again, so `closeAnswerDialogsAsStale` closes whichever dialog is open, shows the backend's words plus "The page now shows the current state." in a warning `Alert` on the page (`role="alert"`, dismissible; it takes focus once the dialog is gone, because the button that opened the dialog is often not there any more) and reads the change again (`refetch({ cancelRefetch: false })`: the patch hook already invalidates the detail and the approvals when it settles, and this joins that read). Anything else keeps the dialog open with the words: a 400 (even one carrying such a code), a server error, a 409 with another code or none. Where the backend names no code (the refusals "the proposed time changed" and "no longer waiting" have none today), the snapshot decides: after a refused attempt, if the page now holds another state, planned window or proposal than the dialog was opened on (`answerSnapshotMoved`), the dialog says so and holds submit back (`stale` prop on both dialogs) so there is no retry loop, and Close is the way on. Closing a dialog without answering, by Close or Escape, leaves focus where MUI puts it: back on the button that opened it. **The Re-schedule / counter reason is recorded after the change has been updated**, never before (the Roll back / Cancel dialog keeps its own reason-first order): a refused attempt leaves no note, so a retry, or a dialog closed and opened again, cannot post it twice (there is no "already recorded" lock any more); if the note then cannot be saved the dialog closes, the error banner says the change was updated but the reason was not recorded, and the reason can be added as a comment. Tests: `CsmChangeRequestDetailPage.test.tsx` ("a refusal that means the change moved on", "a refusal the dialog keeps", "focus"), the dialogs' own tests, `changeRequests.test.ts` ("the refusals that mean the change moved on", `answerSnapshotMoved`); e2e: "a window re-scheduled behind an open Accept confirmation" and "... behind an open counter" (`api.moveWindow`).
- **Header / stepper.** While a customer's proposal waits the header reads "Waiting for WSO2 to respond to the customer's proposed time" (`CUSTOMER_PROPOSAL_WAITING_REASON`) instead of "Awaiting Customer Approval" (which is what a stored time nobody proposed keeps); the stepper is unchanged (Customer Approval current; after Accept the change is Scheduled). Its `customerApproved` evidence stays `hasCustomerApproved` only: an Agree written in the previous system does not prove the customer's step was passed. "SRE details" adds "WSO2 answer to the customer's time" (Agree / Disagree).
- **"Proposed time accepted".** A change scheduled by Accept is never stamped as the customer's approval, so every reader of `hasCustomerApproved` that prints Yes / No reads `customerApprovedDisplay(cr)`: the Overview cell, the PDF row (`changeRequestReportPdf.ts`) and, with the same gate in its own model (`isProposedTimeAccepted` in `apps/csm-portal/microapp/src/types/changeRequest.model.ts`), the CSM microapp's Approval card. It reads "Proposed time accepted" only once the change has moved on from Customer Approval (Scheduled or later): the Agree (`customerProposal.answer === "agreed"` or the raw `agree`) stays on the row after it, and **nothing clears it when the customers are asked again**: entity-service writes `AGREE` only in Accept, a plain Re-schedule never touches it (a Re-schedule is only possible out of Customer Approval, so a standing Agree there comes from the previous system's data) and only a customer's own new proposal clears it. So a change that is (back) in Customer Approval with an Agree standing reads No: the customers are being asked, and "accepted" would say there is nothing left to answer. Out of scope here: the legacy Ballerina customer-portal backend mapping (`apps/customer-portal/backend/utils.bal`); the customer portal's own readers (webapp `isProposalAccepted`, microapp `isProposedTimeAccepted`) carry the same gate.
- **Not mirrored.** Proposals and WSO2's answers are PostgreSQL-only until the sync stops (the previous system's PATCH API has no field for them); Accept's mirror to the previous system is best effort (a failure is recorded in entity-service's table of failed write-backs) and while the sync runs it can rewrite `customer_updated_on`, the confirmation, `state`, `start_on` and `end_on`.
- **Tests.** vitest: `ChangeRequestProposedTimeBanner.test.tsx`, `ChangeRequestAcceptProposedTimeDialog.test.tsx`, `ChangeRequestRescheduleDialog.test.tsx` (counter, stored-time and plain modes), `ChangeRequestActionBar.test.tsx` (the label), `CsmChangeRequestDetailPage.test.tsx` ("lifecycle: Re-schedule" holds the stateful fake of the contract: pending allowlist, Accept, counter, decline, the nobody-to-ask refusal, version checks, `lcCustomerProposes`). e2e, fake API (`utils/fakeChangeRequestApi.ts`; `customerProposes`, `seedProposal`, `setOnHold`, `addInternalRequestedRow`; the refusal texts are exported and the real-stack describe asserts the same strings): describes "change request approval flow — Re-schedule" and "— a customer's proposed time (mocked backend)". e2e, real stack ("a customer's proposed time (real stack)"): a native proposal accepted from the page, a counter and a decline, and the rows the sync writes (a migrated change in Customer Approval with a customer date and no answer -- a stored time nobody is recorded as having proposed: Accept refused, a plain Re-schedule that writes no answer --, one in Authorize with an unlabeled approval, a date equal to the plan, a standing answer, a date left far ahead). The customer proposes there the way the customer portal does (`proposeAsCustomer`, `utils/customerPortalDecision.ts`).

## Approval requests for banners and announcements (`features/csm-approvals`, `/approvals`)

A banner or an announcement is published only after a second person approves it; the decision used to be taken offline by email.
The backend owns the rules (entity-service's `approval_request` table, `apps/csm-portal/backend`'s `PermApproveRequest`); the
webapp shows the state and offers only what would not be refused.

- **Who may decide.** `usePortalAccess().canApproveRequests` is `admin` or the `approver` role (`PORTAL_ROLE.approver`, the key
  `GET /users/me` returns). `approver` also grants portal entry on its own (it is in `ROLES_THAT_GRANT_ACCESS`), because the backend lets an approver who holds
  nothing else read the approval requests (`PermViewApprovals`); every other flag stays off for them. The requester never decides their own request: `ApprovalDecisionPanel` compares the token's
  email to `requestedBy` ignoring case (`sameEmail`) and shows Cancel request instead of Approve/Reject; entity-service refuses it
  too (403 `approval_self_decision`). Reject needs a note.
- **Pages.** `/approvals` (tabs Pending | All, a type filter; `GET /approval-requests?status=&entityType=&limit=&offset=`) and
  `/approvals/:id` (`GET /approval-requests/{id}`, which also returns a `banner` or `announcement` preview at the top level: the banner HTML, sanitised and drawn
  like the Banners preview, or the announcement subject and description). The nav entry has no `requires` (the list is a plain
  read), and the e-mail links open `/approvals/:id` for any signed-in staff user.
- **Banners** (`CsmBannersPage`). Each card carries an approval chip from `GET /portal-banners/manage`'s per-banner `approval`
  (`bannerApprovalChip`), a View approval link, and **Request approval** (`POST /approval-requests` `{entityType:"banner",
  entityId}`; the BFF works out who to e-mail) while none is pending or a still-valid approval exists (`canRequestBannerApproval`).
  In the edit form the **Published** status is disabled until the latest request is approved and not `stale`
  (`isBannerPublishable`): `stale` is the backend's verdict that the content changed after approval. A new banner is saved as a
  draft first. The backend still answers 409 `approval_required` for a publish without a matching approval, and its message
  shows in the dialog.
- **Announcements.** `AnnouncementRequestDialog`'s Approve (was "Mark as approved", gated by `canWrite`) needs
  `canApproveRequests` and a different person from the creator; the dialog says "Waiting for an approver" / "Someone else has to
  approve a request you created" instead of a dead button. Submit and the rest of the flow are unchanged.
- **Cache.** Every decision, cancel and banner request invalidates the approvals list and detail, the banners list and the
  announcement request queries (`refreshApprovals`).

## List bulk actions and export (Change requests, Incidents)

Both lists have a checkbox column (for `canWrite` only), a selection bar (`BulkSelectionBar`: "N selected", **Edit (n)**,
**Assign to me (n)**, Clear selection), a result banner (`BulkResultAlert`) and an **Export** menu (`FilteredExportMenu`).

- **Selection** is `useRowSelection(getId, canSelect, currentRows)` (`features/csm-operations/hooks`): kept by id across
  pages, a filter change clears it, a closed / cancelled incident and a closed / canceled / rolled-back change request are
  never added (`isIncidentTerminal`, `isChangeRequestTerminal`; the row shows a disabled box with a tooltip naming its
  state). `selected` gives a picked row as the current page shows it (`currentRows`), so a run plans from fresh data; a
  row that has become final since it was picked keeps an enabled, checked box ("Deselect …, now canceled") and can always
  be taken out. The checkbox cell stops the row's own click, so ticking never opens the record. The boxes are disabled
  while a run is in flight, and the page box while a page loads (the rows held are still the previous page's).
- **There is no bulk endpoint.** `runBulkUpdate` (`utils/bulkUpdate.ts`) sends one PATCH per record, four at a time, and
  never stops on a refusal: the banner lists each record that was not updated with the backend's own 4xx words
  (`bulkFailureMessage`; a 5xx is a generic line) and each record skipped before sending. The backend stays the authority
  for every rule; the dialogs only keep from offering what cannot work.
- **Both dialogs are wide** (`maxWidth="lg"`, 1200px) with grid columns of `minmax(0, 1fr)` from `md` up, so no field
  is squeezed, nothing scrolls sideways and a rich-text panel's toolbar fits whole (the e2e "Edit is wide enough"
  case checks all three). Their pickers pass `shrinkLabel` (`AsyncEntitySelect` / `AsyncEntityMultiSelect`, opt-in) so
  they read "No change" under a raised label, like the selects beside them.
- **Edit, incidents** (`BulkEditIncidentsDialog`): the whole incident form, laid out in ServiceNow's sections, with
  every field `PATCH /incidents/{id}` accepts: short description, state, channel, impact, urgency, environment,
  category, subcategory, service, service offering, configuration item, assignment group, assigned to, watch list,
  work note, additional comment (customer-visible), parent incident, change request, problem, caused by change,
  resolution code and notes, incident report. "No change" is the default of every field and only set fields are sent
  (`bulkIncidentPlan`, `utils/bulkIncidentEdit.ts`).
  - State offers what every selected incident can move to (`bulkIncidentTargetStates`, the Edit dialog's table), never
    narrowed by one closed since it was picked (it is skipped). Resolved / Closed need a resolution code and notes,
    applied to all; the two can also be set alone.
    Cancelled (terminal) confirms first with `CancelIncidentDialog`, as on the detail page (its action bar and Edit
    save); New can't move to Cancelled, here or in the backend's `incidentNextStates`.
  - Subcategory follows the category being set, or the category every selected incident shares (else it is disabled
    with the reason). A new category needs a subcategory (the single Edit dialog's rule): a PATCH can't clear one, so
    on the ServiceNow paths the old category's subcategory would stay. Service offering is disabled until a service is
    set, and narrows to it: nothing checks that an offering belongs to an incident's service.
  - Environment is capped at 40 characters (`incident.environment` is VARCHAR(40); a longer one fails every incident).
  - Incident report is disabled while the state is Resolved: resolving regenerates the report (entity-service's
    `IncidentReportService`) seconds later, over whatever was typed.
  - Watch list: add people to each incident's own list, remove them, or replace the list. The API only replaces, so
    adding or removing reads each incident's detail first, never from the cache (`fetchQuery` with `staleTime: 0`:
    the list sent back replaces the whole one); one whose list cannot be read is skipped, and a list that would not
    change is not sent. On the Postgres data sources the detail reads `work_item_watcher` (entity-service
    `incidentWatchers`; it used to return an empty list there, which made "add" a replace).
  - Parent incident sets `parentIncidentId` (the incident's parent incident, the link the child incidents list and
    the resolve cascade follow), like the single Edit dialog, never the generic `parentId`. It never offers a selected
    incident (`useSearchIncidentsExcludingIds`), and the plan refuses one as its own parent (entity-service also
    refuses a loop through the parent chain, in words). Caused by change is a change request picker (its column
    references `change_request`).
  - Not offered: priority (it follows from impact and urgency) and the generic `parentId`.
- **Edit, change requests** (`BulkEditChangeRequestsDialog`): every field `PATCH /change-requests/{id}` takes from the
  edit form, plus on hold and the two journals, in sections (Change request, On hold, Service, Assignment, Schedule,
  Customer, Planning, Notes): short description, state, type, category, impact, priority, originating service request,
  on hold and its reason, service and offering, assignment group, assigned to, requested by, planned start and end,
  rollback duration, Customer Project with its deployments, customer approval / review required, Implementation Plan
  visible to customers, the eight rich-text plans (`ExpandableRichTextField`), service outage, communication plan,
  work note and additional comment. Not offered: Request approval and the answers to a customer's proposed time (one
  change request's own conversation). Each record's request is `bulkChangeRequestPlan` (`utils/bulkChangeRequestEdit.ts`).
  - State offers the moves every selected change request can make, read from each one's own `legalNextStates` (fetched
    with `changeRequestDetailQuery`) through the action bar's filter (`bulkChangeRequestTargets`:
    `isOfferedChangeRequestTarget`, never `authorize`, never `scheduled`, never a Close out of Customer Review).
    Cancel change / Roll back need a reason, sent as `workNote` **in the same PATCH as the state** (a refused move then
    records no reason; the detail page posts its reason first because it handles one record).
  - An approved change request (Customer Approval and later) gets only the state, on hold and the two journals: an
    allow-list (`APPROVED_ALLOWED_FIELDS`), so a field added later is read-only once approved until it is listed (the
    backend's `approvedLockFields` refuses the rest, 400 `change_request_approved_read_only`).
  - Type and Customer Project are enabled only while every not-yet-approved selected change request is New (they are
    fixed once approval is requested). Past New the **deployments** still change until approval (the backend's
    `changeRequestLinksLockedStates`): when every not-yet-approved one shares a stored project, that project is shown
    fixed and the deployments are offered within it; with different projects neither is. The scope goes out only when
    it was changed in the dialog (`scopeTouched`; past New only with deployments picked), so the project shown is never
    sent on its own (it would clear the deployments). Project, deployments and deployment products go together (the
    backend validates them as a unit), and Apply waits for the products. The plan skips one asked for another type or
    project after New; resending its own is a no-op. Past New the edit carries `projectFixed` (plan-only, never sent):
    a record whose project is no longer the one shown, New included, is skipped rather than moved to it.
  - Customer approval / review offer "Required" and "Not required" only as far as every selected one can take them
    (`customerApprovalLockedReason` / `customerReviewLockedReason`: add-only after New, a Customer Project needed, never
    for an Emergency change). Choosing type Emergency disables both, and the plan turns a ticked one off in the same
    PATCH (the backend refuses re-typing into Emergency while a box stays ticked). A box already as asked is not sent,
    checked before the Emergency refusal (an older Emergency change still ticked is left alone, not skipped). A choice
    is used only while it is offered (`offered`), so one a type change took off the list is never sent unseen.
  - On hold: "Put on hold" on one already on hold sends only the reason (a second `onHold: true` would clear it), "Take
    off hold" on one that isn't is not sent, and one on hold is skipped when the edit changes its state without taking
    it off hold (the backend's gate). The dialog says how many of the selection are on hold.
  - A blank text is never sent (a bulk edit clears nothing). The planned window is judged as it will stand: nothing
    in the backend orders the two bounds, so one date set alone is checked against each record's own other date and
    a record it doesn't fit is skipped (`PLANNED_WINDOW_SKIPPED`). Both sides go through `parseBackendTimestamp`: the
    edit's zoneless UTC ("YYYY-MM-DD HH:mm:ss") would otherwise read as the browser's local time against the detail's
    RFC 3339 `Z` (the plan test pins `process.env.TZ` to show it). Rollback duration is capped at 255 characters
    (`CHANGE_REQUEST_ROLLBACK_DURATION_MAX`, `VARCHAR(255)`; the single edit form too). While the details are
    loading, or if one can't be loaded, the fields that depend on them say which.
- **Assign to me** sends `{assignedEngineerId: <me>}`; it skips a record already assigned to the user, and for change
  requests `assignChangeRequestToMePlan` also skips an approved one (its assignee is read-only).
- **Plan from the record as it is now.** A change request run reads each one's detail again just before planning
  (`queryClient.fetchQuery` of `changeRequestDetailQuery` with `staleTime: 0`, not the dialog's cached read) and plans from
  it, so one approved or put on hold since it was picked is planned as it now is instead of drawing a refused PATCH;
  one whose detail can't be read is skipped ("Couldn't read it just now…"), never sent blind. An incident run plans
  from the refreshed row and skips one closed since it was picked. The dialogs leave such a record out of the moves they
  offer and say how many will be skipped.
- **After a run** the dialog is closed with `flushSync` before anything is refreshed (its per-record detail queries would
  otherwise all refetch), then each record is refreshed exactly as a single edit refreshes it:
  `refreshChangeRequestRecord` (detail, approvals, comments when a work note or comment was sent) and
  `refreshIncidentRecords` (detail, tasks, activity and comments after every update, and again after the In
  Progress / Resolved flows), both exported from the single-record PATCH hooks so the two paths cannot drift. An
  incident run passes all its updates in one call: a move to Resolved also resolves child incidents whose ids the page
  does not know, so it refreshes every incident's detail, activity and comments (and the child lists after the flows),
  and doing that once per incident would refetch every cached incident page N times. Only the run's own ids leave the selection (`remove`).
- **Focus and announcements**: the result banner takes focus when it appears (the button that started the run has gone
  with the bar, and focus makes a screen reader read the outcome); Clear selection puts focus on the page's select-all
  box; `BulkSelectionBar` keeps one hidden `role="status"` region mounted even at 0, so the first count is announced.
- **Export** (`FilteredExportMenu` + `useFilteredListExport`) pages the current filtered **and sorted** search to the end
  or the safety cap (`fetchAllPages`, as the CSV button did) and builds CSV (`rowsToCsvText`, formula-guarded), Excel
  (`utils/xlsxWriter.ts`: a stored zip with inline strings, bold frozen header; no dependency; `_xHHHH_` in text is
  escaped, since Excel would read it as a character, and a cell is cut at Excel's 32,767 characters), JSON (one object per row
  keyed by the column header) or PDF (`utils/tableExportPdf.ts`, jsPDF + autotable, loaded on demand). A capped export is
  named `-partial`. `FilteredCsvExportButton` is still used by the other lists.
- Tests: the two tabs' tests ("bulk selection", "Assign to me", "bulk edit", "export"; the blocks that drive the whole
  dialog have a 20 s timeout), `BulkEditIncidentsDialog.test.tsx`, `BulkEditChangeRequestsDialog.test.tsx`,
  `utils/__tests__/bulk*.test.ts`, `useRowSelection.test.ts`, `FilteredExportMenu.test.tsx`, `xlsxWriter.test.ts`,
  `listExport.test.ts`, `tableExportPdf.test.ts`; e2e `tests/e2e/specs/operations/list-bulk-actions.spec.ts` (the list
  searches and PATCHes faked in memory, sign-in and pickers real; every export format downloaded and read back).

## Change request Approval tab: Approve / Reject follow the backend, never the state

`ChangeRequestApprovals` renders Approve / Reject on the signed-in user's own `REQUESTED` row, enabled
only when the row's `canDecide` is not `false`; it is never told the change request's state, so it cannot
enable anything from it. The backend keeps an approval actionable only while the change is in its stage's
state (entity service CLAUDE.md, "An approval is only actionable in its stage's state"): the rows of a stage
the change has left (Review's once it moves to Customer Review / Closed / Rollback / Canceled) arrive
`CANCELLED` (no controls, a dash), and a legacy `REQUESTED` one arrives with `canDecide: false` (the
controls render disabled with the existing "You aren't able to approve or reject this stage" tooltip). A
decision refused with a **409** (the change moved on while the page was open) shows the backend's message
(`ChangeRequestApprovals` shows any 4xx message) and `useDecideChangeRequestApproval` refreshes the approvals,
detail and list queries on it, so the stale row goes away.

- Tests: `ChangeRequestApprovals.test.tsx` ("a Review approver across the change request's lifecycle"),
  `CsmChangeRequestDetailPage.test.tsx` ("lifecycle: a Review approver's Approve / Reject follow the state", on its
  stateful fake backend, which provisions the Review stage on entering Review and cancels the rows of the stages
  the change has left after every step like the real one), `useDecideChangeRequestApproval.test.tsx` (the 409 refresh).
- e2e: `fakeChangeRequestApi.ts` does the same (the "Review" stage for Normal changes, a reconcile after every PATCH and
  decision, `canDecide` false and a 409 for a stale row -- `setState(...)` moves the CR without the sweep, which is how a test
  plants a legacy row); the cases are in `change-request-lifecycle.spec.ts` ("a Review approver's controls follow the change
  request's state", fake API) plus two against the real local stack in its "seeded fixtures" block (CHG-FIXED-002 walked through
  Review -> Customer Review -> Closed, the customer's answer applied server-side; a planted legacy row refused with the 409 and repaired by migration 0193).

### An Emergency change has one CAB approval and no customer steps (there is no ECAB)

The previous system has no Emergency CAB and acts on an Emergency change **without the customer's consent**. The portal follows it (entity-service `CLAUDE.md` has the backend half): **New -> Request Approval -> Authorize (one `CAB Approval` stage in the existing CAB group; no Peer stage, no Assess) -> Scheduled -> Implement -> Review -> Closed**; the flow ignores the change's two customer boxes, so it never reaches Customer Approval or Customer Review. The webapp's side:

- **Create form** (`CreateChangeRequestPage`): while the type is Emergency both boxes are **disabled and unticked** with one line, "Emergency changes proceed without customer approval or review." (`EMERGENCY_CUSTOMER_STEPS_HELPER`, referenced by each box's `aria-describedby`). Choosing Emergency clears them; choosing another type leaves them off for the user to tick again. A clone of an Emergency change and a restored draft open with them off whatever the source held, and the payload always carries `false` for both (the backend refuses a create that ticks one).
- **Edit dialog** (`EditChangeRequestDialog`): disabled for an Emergency change in every state, with the same line once under the pair. One still ticked in **New** (raised before the rule) opens unticked and saving clears it (`customerApprovalRequired: false`); one ticked **after New** is shown as stored, disabled, with the add-only reason (nothing can take it back; the backend ignores it). Nothing about the box lock changes for the other types.
- **Lifecycle line**: `buildChangeRequestLifecycle` / `ChangeRequestLifecycleStepper` take the change's `type`. For Emergency, **Assess reads `not-taken`** (the faint dashed marker the line already uses for the stages a change does not take; the line into it is dashed) in every state, rolled back and canceled included, except when the change really is in Assess. The two customer stages are not on an Emergency line unless the record shows the change went there (it is in that state, `hasCustomerApproved`, or a stage row of that gate exists): the flow never asks the customer, whatever the stored boxes hold.
- **Approval tab**: the four customer cells (required / approved, review required / reviewed) read **"Not applicable"** for an Emergency change (`isCustomerStepNotApplicable`) unless the same evidence says it went through that gate, in which case they read as stored.
- **ECAB is history only.** `approvalStageLabel` still reads "ECAB Approval" / "Emergency CAB" (and the stage-to-state map still decides "ECAB Approval" in Authorize), so an Emergency change raised before this keeps displaying its stage and the approvers it asked can still decide it (a decision needs the caller's own REQUESTED row). Nothing in the webapp creates, offers or describes ECAB any more.
- e2e: the fake API's Emergency Request Approval creates one `CAB Approval` stage (`FAKE_CAB_GROUP`), ignores the stored boxes (`effectiveGates`) and refuses a create / PATCH that turns a box on in the backend's words (`emergencyNoCustomerConsentMessage`); an OLDER Emergency change with a live ECAB stage is `api.startOlderEmergencyAtAuthorize()` (and `startAtState` still settles one for the customer-gate rows), with `FAKE_ECAB` / `FAKE_ECAB_GROUP` kept only for that. Retired: "Emergency with Customer Approval (ECAB -> Customer Approval -> Scheduled)" (vitest and Playwright), which is now "an Emergency change never reaches a customer state". A group may have no members: that is an operations matter (there is no admin UI and no schema change), so a new Emergency change where nobody maintains the CAB Approval group's membership is refused with the backend's readable "no members" message, which names the group.

## Standard changes: templates, proposals, and a change raised from one

A standard change is raised only from a CAB-approved template (entity-service `CLAUDE.md`, "Standard changes"; the BFF is a
thin proxy that keeps entity-service's 400 / 403 / 404 / 409 words and `errorCode`). Hooks: `api/useStandardChanges.ts` (every
write invalidates `STANDARD_CHANGES_KEY`, refused or not); pure rules mirroring `standard_change_template.go` (key shape,
declarations, values, `{{key}}` placeholders, completeness, the preview's rendering): `utils/standardChanges.ts`.

- **Inside Operations > Change requests, as one sub-view.** Standard changes are templated change requests, so the
  Change requests tab has a two-entry strip (`ChangeRequestsArea`): **Change requests** (no `view`: the list, exactly as
  before, with its own `cr*` URL filters) | **Standard changes** (`?view=standard`, `StandardChangesTab`). Standard
  changes opens on the catalogue (server-side search, state filter, "Review needed" chip, "Propose a standard change",
  `kind: "new"`); the proposals are a secondary view of the same tab, a **Templates | Proposals** toggle beside the
  search (`&show=proposals`), with their filters in the URL too (`&scope=mine|awaiting`; **all proposals when
  absent**, `DEFAULT_PROPOSAL_SCOPE`, so the plain proposals URL, the proposal page's "Proposals" crumb and its Back
  fallback, and an old `?view=proposals` link all open on every proposal; `&state=<proposal state>`). "Proposed by
  me" and "Awaiting my decision" are filters the user picks from the "Show" select (options: All proposals, Proposed
  by me, Awaiting my decision). The Templates | Proposals toggle is a group named "Templates or proposals", so it
  does not share the select's accessible name. All URL helpers are in `utils/standardChanges.ts`
  (`STANDARD_CHANGES_PATH`, `STANDARD_CHANGE_PROPOSALS_PATH`, `standardChangesPath`, `standardChangesSearch`).
  - **"Needs your attention"** (`AttentionLine`, above the catalogue only): "N proposals await your CAB decision · N
    draft(s) of yours", each part a link to the proposals filtered to it (`scope=awaiting`; `scope=mine&state=draft`),
    built from the current query so the list's `cr*` filters ride along.
    Counts come from `useCountStandardChangeProposals` (`POST /standard-change-proposals/search` with
    `{awaitingMyDecision:true}` / `{proposedByMe:true, states:["draft"]}`, limit 1, `total` read, no retry). Nothing is
    shown until both counts are in, a part with 0 is left out, nothing at all when both are 0, and a failed count is
    left out silently (no banner).
  - **The list's filters do not apply to Standard changes, but they are kept.** Entering it keeps the `cr*`
    parameters in the URL, unread (`standardChangesSearch` copies everything but Standard changes' own parameters),
    and going back to the list drops only `view`/`show`/`scope`/`state` (`changeRequestListSearch`), so clicking
    "Change requests" restores the list exactly as it was left. A pin / Recent entry of Standard changes ignores
    them: the Change requests nav node's `views.ignoreParamPrefix: "cr"` (equal to
    `CHANGE_REQUEST_LIST_PARAM_PREFIX`, a test checks; every `CR_FILTER_PARAM_KEYS` entry starts with it) makes
    `currentPageEntry` leave them out of the title and the href, so it reads "Standard changes", not "Standard
    changes: 2 filters". Because such a pin's href is shorter than the URL, `PinThisPageButton` finds the page's
    entry by the URL or, failing that, by the href `currentPageEntry` gives it; matching the URL alone showed "Pin"
    on a page that was pinned, and the next click unpinned it. Switching the strip pushes a history entry; a filter
    change replaces it.
  - **Old URLs.** `?view=catalogue` / `?view=proposals` (the two sub-views this replaced) are read
    (`changeRequestsView`, `standardChangesShow`) and rewritten in place to `?view=standard[&show=proposals]`
    (`canonicalStandardChangesSearch`, replace, no history entry; the list's `cr*` filters are kept). The older separate tab
    (`/operations?tab=standard_changes|standard-changes[&view=proposals]`, `/operations/standard-changes[?view=proposals]`)
    is redirected the same way (`OperationsLegacyRedirects`, `legacyStandardChangesHref`).
  - **Heading.** On Standard changes the page heading is "Standard changes" with "Pre-authorised change requests,
    raised from templates the CAB has approved." (`STANDARD_CHANGES_HEADING` in `OperationsPage`), for the catalogue
    and the proposals alike, never the Operations-wide "Service requests, change requests, incidents, problems, and
    runbooks" line, which every other Operations tab (the change request list included) keeps.
  - **Template and proposal pages.** The Change requests nav node owns `/operations/standard-changes` and
    `/operations/standard-change-proposals`, so it is the one highlighted there; the pages carry "Change requests ›
    Standard changes › <STD number>" and "Change requests › Standard changes › Proposals › <SCP number>"
    (`StandardChangeBreadcrumbs`, `show` prop), and Back falls back to Standard changes / all its proposals. Each records a
    Recent entry (`standardChangeRecentEntry`, kind `standard_change`, "STD0000003 · <name>", grouped as "Standard
    changes" in Recent), so "Pin this page" there names the record, not "Operations".
  - **Pins of the tab.** The Change requests nav node declares the places as `views` with a nested `within`
    (`CsmNavNode.views`, `navViewForSearch`): `view=standard` pins as "Standard changes",
    `view=standard&show=proposals` as "Standard change proposals" (its `scope`/`state` count as filters, `cr*` never
    does), and the old
    `catalogue` / `proposals` values are named the same way.
- **A standard change is one customer's** (entity-service `CLAUDE.md` has the rules; a customer is an account, and a change
  request's customer is its project's account). Every template and proposal carries `customer` {id, name} (null only on an
  older template whose customer could not be told, or a new draft that has not named one); `customerAccountPath` links it.
  What the webapp does with it:
  - **Catalogue**: a Customer column (a dash when none) and a Customer filter (`AsyncEntitySelect` over
    `useSearchStandardChangeCustomersForSelect`, `POST /accounts/search`) sent as the search's `accountId`. The proposals
    list shows each proposal's customer too; the attention line is unchanged.
  - **Template page**: "For <customer>: used only for this customer's projects." under the name and a Customer cell
    beside Owner. A template with `customer: null` shows "No customer recorded" (`STANDARD_CHANGE_ONE_CUSTOMER_RULE`)
    and Raise a change request is disabled (the backend answers it with 409 `standard_change_template_unavailable`).
  - **Proposal**: the header says "Customer: <link>" (or "not named yet"). In the editor a **new** proposal that did not
    start from a change request names it (`standardChangeProposalCustomerEditable`; required, never cleared once
    named, sent as `accountId` in the PATCH only there); one started from a change request and a modify / retire
    proposal show it read-only with `standardChangeProposalCustomerFixedReason`. A copy carries `copiedFrom` {id,
    number} and keeps the copied proposal's customer: read-only with "The customer of the proposal it was copied
    from (SCP...)"; only a copy of a proposal that had no customer names one, once (the backend accepts naming it
    while it has none and refuses changing it after). Naming another customer drops the
    evidence already cited, with an info notice (it was the other customer's; the backend would refuse the PATCH).
    The evidence picker is disabled until there is a customer and searches only that customer's closed change
    requests (`useSearchClosedChangeRequestsForSelect(query, enabled, accountId)`: the change request search has no
    account filter, so it pages the customer's project ids first, `useCustomerProjectIds`, `POST /projects/search`
    `{accountId}`, and searches with `projectIds`; no projects = no evidence, nothing searched). Submit is held back
    with "still needs ... a customer" (`standardChangeProposalGaps`, in the backend's order: after name and rationale).
  - **Create form, Standard**: the customer is the Customer Project's account (`useProjectCustomer`, `GET
    /projects/{id}`). The template picker is disabled with the reason until a project with a customer is chosen, and
    then lists only that customer's ACTIVE templates (`useSearchActiveStandardChangeTemplatesForSelect(query, enabled,
    accountId)`, `searchExtra`; it searches nothing without a customer). The Customer Project is required for
    Standard. A template chosen before any project (`?standardChangeTemplateId=`, a clone, a draft) narrows the
    project picker to its customer (`AsyncProjectSelect accountId`, a server-side `accountId` on `/projects/search`,
    through `ChangeRequestScopeFields projectAccountId`) with a helper, and Create waits with "Select a Customer
    Project of <customer> to continue."; once a project is chosen the picker is no longer narrowed. Choosing a project
    of another customer (or one with none) clears the template and its change specifics during render, with an info
    notice saying whose each is. A template with no customer is refused up front. A 400
    `standard_change_template_other_customer` (`isStandardChangeTemplateOtherCustomer`) is shown at the template in the
    backend's words (not the banner) and holds Create back until the template or the project changes.
  - **Detail / Edit**: the template banner adds "Customer: <name>. The template is used only for this customer's
    projects."; when the detail's `standardChange.customerMismatch` is true (the project sync moved the project to
    another account after the change was raised) the banner turns `warning` and says the project is no longer one of
    the customer's, approval cannot be requested, and to cancel and raise a new one
    (`standardChangeCustomerMismatchWarning`); the backend refuses Request Approval with the same 400 code; in New the Edit dialog narrows the Customer Project picker to the template's customer
    (`projectAccountId`) and says so in its template notice. The backend refuses a move to another customer's project
    in every state with the same code; its words show in `saveError`.
  - Tests: `utils/__tests__/standardChanges.test.ts` ("a standard change is one customer's"), `useStandardChanges.test.tsx`,
    `StandardChangesTab.test.tsx`, `StandardChangeTemplateDetailPage.test.tsx` ("its customer"),
    `StandardChangeProposalPage.test.tsx` ("its customer: ..."), `CreateChangeRequestPage.test.tsx` ("a template is one
    customer's: the Customer Project's"), `EditChangeRequestDialog.test.tsx`, `CsmChangeRequestDetailPage.test.tsx`,
    `AsyncProjectSelect.test.tsx` ("narrowed to one customer").
- **Template** `/operations/standard-changes/:id` (`StandardChangeTemplateDetailPage`): current version with placeholders
  highlighted, parameters, version history (an older version via the versions endpoint), usage, the review flag (link to the
  change request, Clear review), Suspend / Resume (who may is the server's call: the 403 words are shown), Propose a revision /
  retirement (disabled while one is open: `openProposal`), Raise a change request (`?standardChangeTemplateId=`).
- **Proposal** `/operations/standard-change-proposals/:id` (`StandardChangeProposalPage`): the proposer's editor while `canEdit`
  (parameters editor, "Insert {{…}}" per text field, live preview with sample values, closed change requests as evidence, Save =
  one PATCH of the whole draft, Submit saves first); read-only otherwise, with the CAB approvers and Approve / Reject on the
  viewer's own `canDecide` row (a rejection needs a comment). "Copy into a new proposal" only for a rejected / withdrawn
  **new** proposal: the API's `copyFromProposalId` starts new templates only.
- **Create form**: type Standard shows a template picker (active only, of the project's customer), "Change specifics" (one input per parameter type) and a
  read-only preview of what the template specifies; the payload is `type`, `standardChangeTemplateId`,
  `standardChangeTemplateVersionId` (the version shown), `standardChangeParameters`, `projectId` (required: a project of the
  template's customer) and only the fields the template does not specify. A 409 `standard_change_template_unavailable` is shown at the template with "Reload template", not in the banner. A
  clone of a templated change carries the template and its values, never the frozen fields (`buildCloneChangeRequestNavState`).
- **Detail / Edit / action bar**: `standardChange` shows a banner (template link, version, values); the Edit dialog disables
  every field the template specifies (400 `change_request_standard_template_field`) and keeps the type Standard; a Standard
  change with `customerApprovalRequired === false` labels Request Approval "Schedule" (`requestApprovalSchedulesDirectly`; still
  `{state: "assess"}`). A closed change request offers "Propose as standard change" (`sourceChangeRequestId`).

## Change request Approval tab: opening an Assignment group

In `ChangeRequestApprovals`, each row's **Assignment group** is a link-button (`Link component="button"`, `aria-haspopup="dialog"`, accessible name `View members of <group>`) that opens `ApprovalGroupDialog` (`features/csm-operations/components`): the group's name as the title, **Manager / Group email / Description** when it has them, and a **"Group Members (N)"** list (name, email, a "Lead" chip for `role: "lead"`), with loading, error (`QueryErrorState` + Try again), not-found and empty states. It closes with Esc, a click outside or the Close button, and focus returns to the link.

- **Internal stages** carry `assignmentGroup: {id, name}` in `GET /change-requests/{id}/approvals` (`BeChangeRequestApproval.assignmentGroup`). Opening one mounts `useGroupDetail(id)` (`GET /groups/{id}`, `ApiQueryKeys.GROUP_DETAILS`, `staleTime` 60 s, resolves to `null` on 404), so the tab makes **no group request until a link is clicked**. The id is a *group* id, not a team id.
- **Customer Approval / Customer Review** have no group (`assignmentGroup` is `null`): their Assignment group opens the same dialog titled **"Customer Group"** listing the project's registered contacts, from data already on the page (`customerContacts`, which `CsmChangeRequestDetailPage` passes down; else the stage's own approvers) -- **no request**.
- A stage with neither (ServiceNow data source, legacy rows) stays plain text.
- Test by role/name, not by position: the cell now holds a button, so a row's first `button` is no longer Approve (`within(row).getByRole("button", { name: "Approve" })`).
- e2e: `fakeChangeRequestApi.ts` serves `GET /groups/{id}` (`FAKE_PEER_GROUP` / `FAKE_CAB_GROUP`, and `FAKE_ECAB_GROUP` for an older Emergency change's stage), puts `assignmentGroup` on every internal stage (`null` on the customer ones) and has `failGroups(status)` for the error state; the cases live in `change-request-lifecycle.spec.ts` ("opening an Assignment group", fake API) plus two against the real local stack in its "seeded fixtures" block (CHG-FIXED-004's Example Corp ABT group lists Alice, Bob and Carol -- not Jane, who is only in the team, nor the customer John -- and CHG-FIXED-007's Customer Group lists Dave and Erin), which need the rebuilt BFF and entity-service.

## Change request lifecycle stepper

`ChangeRequestLifecycleStepper` (full width, under the detail page's header) plots the **customer portal's eleven-stage "Change Request Workflow"**, in its order and its wording -- New, Assess, Authorize, Customer Approval, Scheduled, Implement, Review, Customer Review, **Rollback**, Closed, **Canceled** -- as a *horizontal* line (the customer portal's is a vertical timeline). Everything it decides is the pure `buildChangeRequestLifecycle` (`features/csm-operations/utils/changeRequestStages.ts`, unit-tested for every state x checkbox combination); the component only draws it.

- **Statuses**: `done` / `current` / `pending` / `not-taken` / `unrecorded` / `rejected` (the customer rejected the change at that stage: an error-coloured ring with a cross, read as "rejected by the customer"). Rollback and Canceled are *exception* stages: while the change is on the path they are `not-taken` (faint, dashed outline, still labelled and iconed -- never `done`); they turn `current` (error colour, Undo2 / Ban icon, red connector into them) only when the change really is in that state.
- **Rollback** (`rollback` is only reachable from Review / Customer Review): everything through Review is `done`; Customer Review reads from its approval stage rows: a REJECTED one is `rejected` (the customer's rejection is what rolls the change back), any other row means it was entered (`done`), and with no row it is `not-taken` only when the project has registered customer contacts (`hasCustomerContacts`: the backend would have asked them on entering Customer Review), else `unrecorded` (a rollback from Customer Review in a project with nobody to ask leaves no row either). **Canceled** (reachable from anywhere, no history kept): a stage is `done` only when the evidence proves it was passed -- a stage row proves every state before its own; an APPROVED stage proves its own *except Review's* (approving Review does not move the change on); `hasCustomerApproved` (`customerApproved`) proves Customer Approval -- every other path stage is `unrecorded`, never `pending`, never skipped. The exception is a REJECTED Customer Approval stage: the backend answers it by canceling the change right there, so the stages before are `done`, Customer Approval is `rejected` and everything after is `not-taken`. The page passes the approvals it already fetches for the header note, `hasCustomerApproved` and whether `customerContacts` is non-empty.
- Customer Approval / Customer Review are left off the line when their checkbox is explicitly `false` and the change is not in that state; an unknown flag keeps them. An **Emergency** change is the exception (see "An Emergency change has one CAB approval and no customer steps"): its boxes are ignored and Assess reads `not-taken`. A **Standard** change reads Assess *and* Authorize `not-taken` (its template is pre-authorised: New goes straight to Scheduled, or to Customer Approval when that is required; `stagesNotTakenByType`), in every state but the skipped stage itself; its customer stages follow its boxes like a Normal change's; the e2e `expectStages` letters for it are e.g. `c n p p p p p p n p n` in New and `d n c p p p p p n p n` in Authorize (customer columns dropped by the flags). A state that is none of the eleven keeps the faint line and the "Current state" chip.
- Every stage says its status in words as well as colour (visually-hidden ", done" / ", current" / ", not taken" ... after the label) and carries the customer portal's caption as a tooltip and `aria-description` (the tooltip adds "(not taken)" / "(history not recorded)" / "(rejected by the customer)" for the stages whose faint or crossed marker needs it). Light-theme contrast is a design constraint, measured from screenshots: the current / rejected label uses the tone's *dark* shade on the light theme and its *light* shade on the dark theme (`toneText`; the main shade is 3.3:1 on the light page backdrop and about 4:1 for the error red on the dark one), muted labels are only dimmed to 0.85, and an upcoming stage's ring is `text.secondary` at 0.7 (a ring in the divider colour was 1.2:1) so it stays above 3:1 and clearer than a not-taken one (0.45, dashed). Captions are **not** shown inline: at the page's real content width (about 1110px at a 1440px viewport, 11 stages) adjacent two-line captions touch and the row doubles in height.
- Under 68px per stage the row scrolls **inside its own container** (centred on the current stage), never the page. Test helpers that read a stage's label must drop the hidden status suffix (`stepLabel` in `CsmChangeRequestDetailPage.test.tsx`; the e2e specs match `^<label>, `).
- e2e: `change-request-lifecycle.spec.ts` asserts the stepper through the page object's `stage(label)` and the spec's `expectStages(detail, columns, flags)`, which takes the eleven columns as one letter each (`d` done, `c` current, `p` upcoming, `n` not taken, `u` history not recorded, `r` rejected by the customer) and compares them with the words the stepper reads (", done", ", current", ", upcoming", ", not taken", ", history not recorded", ", rejected by the customer"), dropping Customer Approval / Customer Review when their checkbox is off. "the stepper and the action bar in every state" (fake API) walks a Normal change through every state with the customer checkboxes on and off, asserting all eleven stages *and* the action bar (primary button, Re-schedule, "Change state" entries in order) at each; the Rollback and Canceled screens (rolled back from Review with and without customer contacts, from the customer's rejection; canceled with no approvals, in Review after Peer / CAB, in Review after the Review stage was approved, at Customer Approval, after the customer's approval (their APPROVED stage and `hasCustomerApproved`), and by the customer's rejection) and the checkbox-off line are separate tests; the seeded-fixture describes assert CHG-FIXED-007 / -008 and the stage statuses after each customer answer.

## Comment bodies: laid-out HTML source vs. `white-space: pre-wrap`

`CsmCaseCommentBubble.tsx`'s body container is `white-space: pre-wrap` on purpose: comments authored in the rich-text editor no longer carry a per-run `pre-wrap` (see `stripWhitespaceStyleAndUnwrapSpans` in `richTextEditor.tsx`), and plain-text notes rely on it for their line breaks. The catch is HTML *source* that was laid out for reading — the shape ServiceNow stores and an engineer pastes, with a newline and indentation between every `<ul>`/`<li>`/`<p>`/`<br>` and hard wraps inside the text. `pre-wrap` prints every one of those newlines (reported live: blank gaps between bullets, ragged indented continuation lines), where a browser and ServiceNow treat them as a space.

The fix is not to change the container but to clean the body before it is rendered. `preprocessCommentBodyHtml` (`csm-cases/utils/commentContent.ts`, shared by the bubble and the PDF export) runs `collapseCommentSourceWhitespace` first: inside each `[code]…[/code]` block when the body has any (ServiceNow's marker for raw HTML), plus any laid-out HTML written around the blocks, which is cleaned in one pass with each block masked so its neighbours are judged in context; plain text between blocks keeps its newlines. A body with no `[code]` is cleaned as a whole. It is deliberately narrow:

- Only bodies with real block/`<br>` markup are touched; plain text is returned as is.
- Only whitespace that contains a newline is touched; spaces typed in the editor are kept.
- **`<pre>` and `<code>` content is never touched**, so a snippet keeps its line breaks and indentation — don't "simplify" this by switching the container to `normal`, which collapses a multi-line `<code>` snippet too.
- A newline inside text becomes a space only when the source also has a newline next to a block tag, so a note that mixes a stray `<br>` with intentional line breaks keeps them.
- Markdown bodies (Novera, GitHub-raised descriptions) never go through it.

`apps/customer-portal/webapp`'s comment cards (case Activity tab, service request comments, announcement comments) have the same helper in `features/support/utils/support.ts`, copied rather than shared because the two apps don't share a package; its card makes `<p>` `pre-wrap`, so a hand-wrapped paragraph printed its source line breaks there. Keep the two copies in step.

**Whitespace round trip (draft restore, HTML-source toggle):** the export keeps tabs and runs of spaces raw (no per-run `pre-wrap`), and HTML parsing would collapse them on the way back in. `InitialValuePlugin` therefore runs `preserveEditorWhitespace` on the `value` DOM before `$generateNodesFromDOM`: a text node with a tab, two spaces, or a space at a line edge (no newline in it) is wrapped in a `pre-wrap` span that exists only in that DOM, so export -> load -> export is lossless and the exported HTML is unchanged. `preserveTrailingLineBreaks` does the same for a `<br>` that ends a block (`<p>Hi<br></p>`, Enter at the end of a line), which Lexical's importer drops as a block's last `<br>`: it is followed by an empty text node in that DOM only, so a restored draft keeps its line breaks (`<p><br></p>` and blocks without a trailing `<br>` are untouched). Whitespace-only gaps next to or between block elements (minified or ServiceNow HTML such as `<li>\t<ul>`) are never wrapped, so they add no blank lines. A leading or trailing single space at a line edge may now be kept when an older comment is re-saved (accepted). Text with a newline still collapses, so laid-out HTML source is cleaned as before; pasted foreign HTML never goes through it.

**Nested lists:** Lexical exports a nested list as a wrapper `<li class="editor-list-item-nested"><ul>…</ul></li>` whose marker only the editor's CSS hid, so other renderers drew an empty bullet. `markNestedListItemsInHtml` (the `OnChangeHTMLPlugin` export) adds `style="list-style-type: none"` to it; `CsmCaseCommentBubble` also hides `li.editor-list-item-nested` for comments saved before, and `htmlToPdfPlainText` prints no bullet for the wrapper.

## Reply box: Enter is a line break, not a paragraph (`enterInsertsLineBreak`)

`CsmCaseCommentInput` passes `enterInsertsLineBreak` to the shared `Editor` (off by default; every other editor keeps Lexical's Enter, and the prop is ignored with `enterToSubmit`). Plain Enter then inserts a `<br>` in the current paragraph, like a newline in a GitHub comment: Enter twice is `<br><br>`, one blank line. Ctrl/Cmd+Enter still sends and Shift+Enter still inserts a `<br>`.

**Why `<br>` and not paragraphs:** a paragraph gap is renderer-specific (6px in the editor and CSM bubble via `p + p`, ~0.25em in the customer portal card, ~1em in other HTML renderers), so the same reply looked different everywhere; a `<br>` is a line in all of them, with no CSS change.

- `EnterLineBreakPlugin` (`Editor.tsx`, HIGH priority, independent of `onSubmit`) handles KEY_ENTER and INSERT_PARAGRAPH_COMMAND (a soft keyboard's Enter) only when the whole selection is in plain paragraphs (`$selectionInPlainParagraphs`). Lists (new item / exit on empty), headings, quotes, code and table cells keep Lexical's default (cells so its table-edge paragraph handling still works). The keydown path skips IME composition; on Safari/iOS Enter arrives as `beforeinput` and only the INSERT_PARAGRAPH_COMMAND handler runs.
- Toolbar (`enterInsertsLineBreak` on `Toolbar`): a list or heading conversion first splits the *selected* `<br>`-separated lines into paragraphs (`$splitSelectedLinesIntoParagraphs`), otherwise Lexical makes one item holding the `<br>`s. For a bullet/numbered list the selected blank lines are dropped, not made empty items (a line holding only an image is kept; if every selected line is blank, one empty item remains; an existing empty paragraph counts as a blank line too), in the same update so undo is one step. Lines outside the selection stay together. A quote or code block keeps its lines in one block.
- Plain-text paste (direct, and "Remove Formatting") uses `tokenizePlainTextPaste(text, { lineBreaks: true })` when the selection is in a plain paragraph (in a list item, heading or table cell the old paragraph tokens apply, so a pasted `a\nb\nc` in a bullet is three items): each newline is a break, a blank line stays one, 3+ newlines collapse to one blank line.
- Indent / Outdent and alignment in the reply box apply to the selected lines only, like list/heading conversion: the same `$splitSelectedLinesIntoParagraphs` runs first (blank lines kept), in the same update, so undo is one step. The normal editor indents/aligns the whole block as before.
- **A blank line typed before a converted line is kept as an empty paragraph.** `a<br><br>b` with `b` made a heading gives `<p>a</p><p><br></p><h2>b</h2>`, not `<p>a<br></p><h2>b</h2>`: the editor shows a trailing `<br>` as a blank line but a browser does not, so the sent reply would lose it. Each trailing `<br>` of the paragraph before becomes one empty paragraph (`$trailingBreaksToParagraphs`).
- **Images are inline-block in the reply box** (`Editor` records the editor in `ImageNode`'s `WeakSet` (`markInlineImageEditor`) when `enterInsertsLineBreak` is on; `ImageNode` reads it for the editor DOM, the export style and `ImagesPlugin`; there is no theme key), so a `<br>` after an image ends its line like after text: one Enter after an image starts the next line directly, two is one blank line. (`display:block` plus a `<br>` showed and exported an extra blank line.) An image inserted after text on its line gets a `<br>` before it so it still starts its own line. Other editors keep `display:block` images. Lexical hands every one of those the editor (`createDOM(config, editor)`, `exportDOM(editor)`, `decorate(editor, config)`) but its `_config` is private, so the set is the single source of truth. It is marked once at creation and never unmarked: `enterInsertsLineBreak` must not change after mount (remount with a `key`).
- Inserting an image into an empty editor (any editor, `ImagesPlugin`) reuses the existing empty paragraph, so there is no trailing `<p><br></p>`.
- Toolbar block conversions (heading, quote, normal, code block) first move a caret that sits on the root (a truly empty editor) into a paragraph (`$caretOnRootIntoBlock`), and re-read the selection after `$setBlocksType` before patching the font size (the stale one threw over 2+ blocks and dropped the whole update). In the normal editor `EnterEmptyRootPlugin` does the same for Enter (skipped when that Enter is a submit, so nothing changes before `onSubmit`), so Enter then typing on an empty editor writes on the 2nd line.
- **Tab** (both editors, `ListTabPlugin`) never traps keyboard focus: in a list item Tab nests and Shift+Tab un-nests it (the Indent/Outdent commands), but Tab on the first item of a list (it cannot nest) and Shift+Tab on a top-level item pass through, so repeated Tab nests once and then moves focus. **Escape is an escape hatch**: the next Tab or Shift+Tab after it is never handled; any other key or a click re-arms it. Outside a list, and with Ctrl/Alt/Cmd, Tab keeps the browser default; a code block keeps its own handling. (The toolbar has no keyboard-hint text for this, so it is documented here only.)
- A reply of only Enters is empty (`<p><br><br></p>` has no text), and `CsmCaseCommentInput` drops trailing `<br>`s from the HTML it sends (`trimTrailingLineBreaks`).

### Paste as Markdown (`markdownPaste`, opt-in, also the reply box only)

`CsmCaseCommentInput` also passes `markdownPaste` to `Editor`. When the clipboard's `text/plain` passes `looksLikeMarkdown` (`looksLikeMarkdown.ts`) **and the clipboard has no HTML or only flat HTML** (`isFlatClipboardHtml`: no `li/ol/ul/table/h1-h6/a[href]/strong/b/em/i/blockquote/img`, no Word list markup `MsoList*` / `mso-` styles; what VS Code and code views send), the paste is held and `PasteFormatDialog` shows its `"markdown"` variant ("Remove Formatting" / "Paste as Markdown"). Rendered HTML (Word, Gmail, a web page, a chat's rendered answer) keeps the normal Keep/Remove Formatting prompt, because its `text/plain` is rendered text that can look like Markdown ("1. a\n2. b" from a real list). Never prompted when the selection is in a code block; every other paste is as before. "Remove Formatting" is the existing plain-text path (symbols stay literal, with the line-break rules above); Escape or the backdrop cancels.

- **The detector is conservative on purpose** (a false positive interrupts a paste, a miss pastes plain text): a fenced block, an ATX heading, 2+ *consecutive* list lines (blank lines allowed between items, prose breaks the run), 2+ consecutive `>` lines or one `>` line beside a list line (a lone `> app@1.0.0 build` / `>30 days` does not count), a GFM table, `**bold**` (not glued to a word or a slash, so `2**3**4`, `**/node_modules/**` and `src/**/test/**` are out) / `__bold text__`, a link to http(s), `mailto:`, `./`, `../`, `/` or `#anchor`, or `~~strike~~`. A lone `*italic*`, a backtick span, `#123`, one "1. step", Windows paths, `__init__`, `foo[0](x/y)`, e-mail, URLs, stack traces and logs do not count. A `# comment` line in pasted shell/Python does count as a heading (accepted). It judges only the first 20,000 characters, cuts lines at 1,000 and bounds every quantifier (an unbounded one took 17 s on 200k `[`): keep new rules linear.
- **Conversion** (`markdownPaste.ts`): `markdownToHtml` (breaks, no raw HTML, linkify) -> `sanitizeEditorHtml` (DOMPurify's default policy, also used for HTML the editor is about to store; rendered bodies use the comment allowlist in `sanitizeRichTextHtml`) -> DOM fixes -> `$generateNodesFromDOM` inserted with PASTE_TAG (one undo step). Fixes: the table wrapper is unwrapped, `<hr>` is dropped (no node for it), `<li><p>` and `<blockquote><p>` are unwrapped to inline content, a fenced block's trailing newline is removed, and **every image becomes a link** (alt or address as text; the app never hot-links or embeds a pasted image), except one already inside a link (a README badge), which becomes its alt text so there is one link, not a nested one. Task-list syntax stays literal `[ ]`. Keep Formatting of HTML applies the same image rule (`imagesToLinks`, every editor); when the clipboard also carries the picture file (stored by `ClipboardImagePlugin`) its `<img>`s are dropped, not linked. Images of this app stay images (`isAppImageSrc`): a `blob:` preview of THIS page's origin (another origin is a foreign image), a stored `/<uuid>`, or a raster `data:image/(png|jpeg|gif|webp);base64,` image of an older draft whose exact `src` is in the clipboard's `application/x-lexical-editor` JSON (`appClipboardImageSrcs`; the type's mere presence proves nothing, any page can set it; svg and other types are never kept). They count against the inline image limits (`data:` ones sized from their base64, also when already in the draft); over the limit: alt text and `onImageRefused`. With no `onImageUpload` a `data:` image is its alt text and reports `disabled`. A clipboard with only `application/x-lexical-editor` (no html/text; a real copy always has both) is dropped, never left to Lexical's native paste, which inserts the payload's nodes unsanitised. Our PASTE_COMMAND handler runs before Lexical's own `x-lexical-editor` paste, so in-app copies also get the Keep/Remove prompt.
- **Paragraph merge:** with `enterInsertsLineBreak` and a plain-paragraph selection, adjacent top-level `<p>`s are merged into one `<p>` joined by `<br><br>`, so a pasted blank line is the same markup as a typed one; lists, headings, code, quotes and tables stay separate blocks. Keep Formatting of HTML does the same (`mergeAdjacentParagraphs`), but only for non-empty `<p>`s with no `style`, `class` or `align` and only when just whitespace or comments lie between them (`<p>A</p>middle<p>B</p>` keeps its order) (aligned, indented and Word `Mso*` paragraphs stay blocks); the normal editor keeps separate paragraphs.
- **Inserting blocks into an existing block** (`$insertPastedNodes`, `insertPastedNodes.ts`, used by Keep Formatting and Paste as Markdown): Lexical's `insertNodes` merges a pasted list/quote into a heading or list item and puts the text after the caret into the innermost last block, so content with block nodes is placed itself. A leading paragraph/heading continues the line when text precedes the caret (`hello` + `# One` is `helloOne`); the other blocks go between the two halves of the caret's block (a heading, quote or list item is split, a list split into two lists), never inside it; text after the caret joins a trailing pasted paragraph, otherwise stays in its own block after the pasted content; an empty half is dropped (no `<p></p>`, no stray `<p><br></p>`); of the head paragraph's trailing `<br>`s one is the caret line and goes, any more are typed blank lines and become empty paragraphs (`$trailingBreaksToParagraphs`), so `x` Enter Enter + a pasted list is `<p>x</p><p><br></p><ul>`. In a table cell a pasted table becomes one paragraph per row, cells joined by ` | `, each cell's `<br>`/blocks as spaces (`flattenTablesToParagraphs`), never a nested table. A single list pasted into a list item (`$insertListItemsInPlace`; the caret may be inside a link, which is split and kept on both halves) becomes siblings of that item at ITS depth (after the item's own sub-list; `two` stays after), with the text after the caret as an item after them. Inline-only content, the root caret and code blocks keep Lexical's own insertion.
- **The held paste lands where the caret was:** the selection is cloned when the paste is held and restored inside the update that applies the dialog's choice (all three choices), because the dialog takes focus and the editor re-resolved its caret to the end of the line in Chrome; if those nodes are gone the end of the document is used.
- **Paste rules for rendered HTML (every editor, `Editor.tsx` `PasteNormalizationPlugin`).** *A picture beside table/text HTML is a rendering of it:* Excel and LibreOffice Calc put an `image/png` of the copied range next to the table HTML, which used to give the image AND the table. When `text/html` has a `<table>` or real text and **no `<img>` of its own**, `ClipboardImagePlugin` skips the picture (nothing uploaded, no refusal reported) and the HTML goes through the Keep/Remove prompt (`clipboardImageRendersHtml`). A picture alone, and a picture beside HTML that has an `<img>` (a copied web picture, a chat message with a screenshot), are stored as before. The rule's known cost: a clipboard of text HTML WITHOUT an `<img>` plus a screenshot (a few chat apps) loses the screenshot; paste the picture on its own. *HTML with no body content* (only a `<meta>`, comments, blank blocks: `hasMeaningfulHtmlContent`) opens no prompt and pastes `text/plain` through the plain path (line-break mode and Markdown detection apply). *Into a code block* every paste (HTML, plain, meta-only, Markdown-looking) inserts the text (`text/plain`, else the HTML's text) as code lines (`insertRawText`: blank lines and indentation kept), with no prompt, never as `<p>` inside the `<pre>`. *Word lists:* `convertWordListsToHtmlLists` (Keep Formatting only; Remove keeps plain text) turns `MsoListParagraph*` / `mso-list:lN levelN` paragraphs into real `<ul>`/`<ol>`, nested by `levelN`, with the glyph (`mso-list:Ignore` span or `<!--[if !supportLists]-->`) removed; the glyph decides the kind (a number/letter/roman numeral plus `.` or `)`, or a dotted outline such as `1.1.` / `2.3.1` / `A.1.`, is ordered; `·` `o` `§` `•` `-` unordered; an ambiguous or lost glyph follows its list/parent, so it stays ordered under an ordered parent; a first number above 1 sets `start`), and a different list id or kind at the same level starts a new list. The `MsoListParagraph` class alone is not a list item (Word applies it to plain text): it counts only with a glyph (an `Ignore` span, the `supportLists` comment, or a literal leading marker, which is stripped: a bullet symbol or 1-3 digit numbering such as `1.` / `1.1.)` with any spacing; a letter, a valid roman numeral, `A.1.` or `o` only with a tab or 2+ spaces after it, so `Yes. We agree`, `Dr. Smith`, `Hello) there` stay text; residual: `A.  Smith` with two spaces). A selection of empty Excel cells pastes an empty table (accepted). *Remove Formatting with no `text/plain`* uses `htmlToPastePlainText` (a newline between blocks and for `<br>`, one item/row per line, cells tab-separated by their place in the row, so empty edge cells keep their tab), not `textContent`. *Google Docs' bare `<br>`* between two blocks is dropped with the empty paragraphs (`collapseEmptyParagraphElements`). The root caret is moved into a paragraph before a plain-text paste in both editors.

## Generate chat: what can I ask about

Under the greeting, `GenerateChatPanel`'s "What can I ask about?" opens a short list of what the chat can
build (`ASK_ABOUT`: the data types and, in plain words, what each can be filtered or grouped by), for a new
dashboard and for "Edit with AI". It is in the chat rather than a link to the Help page, which is not
enabled on every server. The list is written by hand from the AI integration service's `catalogue.md`:
a data type or filter added to the catalogue is added to the list in the same change.

## Generate chat: a failed message

A failed `POST /dashboards/generate` turn keeps the draft and answers in the chat with
`generateErrorMessage` (`features/csm-custom-dashboards/utils`), which says what actually went wrong and
never that the user's input did not work when the failure was elsewhere:

- **A 422 is the request itself not working** (the model declining it, a refusal, or a team, product,
  project or account it cannot filter by): "The dashboard cannot be generated from the input." ("This
  dashboard cannot be modified with your input." with a draft on screen), then, on the next line, the
  backend's reason when the body's `errorCode` starts with `generate_` and it has a `message` (the
  model's own sentence, e.g. "Revenue isn't part of the case data. Try open cases by account instead.",
  or the backend's, e.g. `"Quartz" matches several projects (...); name the one you mean.`). The chat
  bubble is `pre-wrap`, so the line break shows. Without one, the lead line alone.
- **The backend's own message** (its JSON body's `message`, `BackendApiError.payload.message`), only
  when the body's `errorCode` starts with `generate_` (the backend puts one on every generate failure it
  words; a proxy or gateway can answer JSON with a `message` of its own, which is never shown), for 400
  (the prompt or draft), 413 (the draft too large), 429 (the user's own per-minute / per-day limit), 502 (an
  unusable or cut-off reply, or the AI assistant unreachable), 503 (generation unavailable, or the AI
  side's usage limit: the model gateway's 429, which the backend sends as 503 so 429 always means the
  user's own limit) and 504 (too slow).
- **No backend message** (none, or no `generate_` code), worded by where it failed: a proxy's own 504
  "took too long", its own 502 / 503 "can't be reached right now", its own 429 "Too many requests right
  now", its own 413 the backend's draft-too-large words; no answer at all (fetch threw: offline, or the connection was
  dropped, which a proxy does when its timeout is shorter than the model call's 45 s; the local
  `gateway-shim`'s 30 s write timeout did exactly that) "The portal didn't get an answer"; a 500 or
  anything else "Something went wrong while creating the dashboard" ("changing" with a draft on screen).
  A proxy's status text ("Bad Gateway") is never shown.

## My Dashboards: the name on Save, and Rename

A saved dashboard's name is its definition's `displayName` (entity-service keeps it as the row's `name`:
unique per owner ignoring case, at most 255 characters). The user sets it in one dialog,
`DashboardNameDialog` (`features/csm-custom-dashboards/components`), used in three places:

- **Save on the generate page**, for a new dashboard and for "Edit with AI" alike
  (`GenerateDashboardPage.tsx`): the dialog opens with the draft's name (the one the model gave it, or
  the edited dashboard's own), so keeping it is one click, and the draft is PUT under the name
  confirmed. An edit is still saved in place, under the same id.
- **Rename in My Dashboards** (`MyDashboardsPage.tsx`, the pencil icon beside each switcher entry's
  delete icon): `useRenameCustomDashboard` reads the dashboard (`GET /dashboards/custom/{id}`), sets
  only `displayName` and PUTs it back under the same id. The row is updated in place, so its widgets,
  shares (people and teams) and creation time stay. Rename stays off until the name actually changes.
- A refusal shows **in the dialog, under the field**, never in a banner, and the dialog stays open:
  a name the user already has (409, `saveErrorMessage` / `renameErrorMessage`, one wording), another
  4xx in the backend's words (the 50-dashboard limit, a dashboard that is gone, one saved under rules
  that have since changed: its read is a 422 and it is never saved again). The name is trimmed;
  empty and over-length names never reach the backend.

Phase 1 of this feature is in production, so a change here must leave users' saved dashboards as they
are. Rename and an edit's Save send the served form back, and only the backend's round trip
(`draftToDefinition`, see `apps/csm-portal/backend`'s own `CLAUDE.md`, "Custom dashboards") turns it
into the stored definition unchanged: do not build a saved dashboard's PUT from anything other than
what `GET /dashboards/custom/{id}` returned.

## Sharing a dashboard by link (the Share dialog's Anyone tab, and the link page)

The owner shares a saved dashboard with people, teams or anyone internal who has its link, from
`ShareCustomDashboardDialog` (`features/csm-custom-dashboards/components`), whose toggle reads
**People / Teams / Anyone**. The rules are entity-service's (its `CLAUDE.md`, "Saved custom dashboards:
sharing by link"); the webapp only shows them.

- **Anyone tab**: `DashboardLinkSection` in place of the search. The switch "Anyone with CSM Portal Viewer
  access and the link can view" turns the link on (`usePutCustomDashboardLink`) or off
  (`useDeleteCustomDashboardLink`), both answering into the cached link (`useGetCustomDashboardLink`,
  key `CSM_CUSTOM_DASHBOARD_LINK`). While it is on: the link (`dashboardLinkUrl`,
  `utils/dashboardLinkUrl.ts`, `/dashboard/shared/link/<linkId>` on this origin) with a Copy button, and
  "Opened by N people" (never who). Turning it off takes the dashboard from everyone who had it only
  through the link; turning it on again makes a new link.
- **"Shared with"**, under every tab, starts with an "Anyone with CSM Portal Viewer access" row while the
  link is on. The dialog reads the same link query, so the switch changes the row at once. "Not shared
  with anyone yet." shows only when no person, no team and the link is known to be off: a link still
  loading waits, and one that could not be read says so instead.
- **The link page** (`pages/OpenDashboardLinkPage.tsx`, route `dashboard/shared/link/:linkId` in
  `App.tsx`, under the Dashboards tab strip): opens the link once (`useOpenDashboardLink`, the id in the
  POST body, never a URL the backend logs) and replaces itself with `/dashboard/my/<id>` when the caller
  owns it, else `/dashboard/shared/<id>`. A 4xx shows the backend's words ("Couldn't open the link", with
  a way to Shared Dashboards); anything else is generic; the link id is never shown. **The answer is kept
  in the page's own state from `mutateAsync`, not read from the mutation**: `main.tsx` renders under
  `StrictMode`, whose remount detaches `useMutation`'s observer, so `isSuccess` never arrived and the page
  hung on "Opening the dashboard…" (a test runs it under `StrictMode`). A ref keeps the call to one per
  link id.
- **Shared Dashboards** names one the user has only through its link "Opened from a link shared by
  <owner>" (`sharedViaLink`); a team share's wording wins when both are set. A dashboard whose owner was
  deleted names them "a former user"; it stays while somebody can still see it, its link included.

## WSO2 Cloud tab: what is real and what is not

What to do when something here goes wrong (each error, what it means, who to ask) is in
`apps/csm-portal/docs/wso2-cloud-runbook.md`; add a row there when a new refusal or failure reaches the page.

`features/csm-wso2-cloud`. The backend half is in `apps/csm-portal/backend/CLAUDE.md`, "WSO2 Cloud requests".

- **Organizations and users are real.** The Organizations page finds one org by its exact handle
  (`POST /wso2-cloud/organizations/lookup`) or its id (`GET /wso2-cloud/organizations/{id}`), from WSO2 Cloud's
  Directory API: there is no partial, name or email search, so `utils/orgSearch.ts` refuses those before any call,
  and a submitted search that finds the org opens it. The org page shows what the API gives (id, handle, name,
  region) and the org's plans from its region's billing API; owner, created and the limits the Ops portal showed
  read "Not available from WSO2 Cloud yet" (asked for on purpose, until an API gives them). The Users page finds one
  user by their id only (`GET /wso2-cloud/users/{id}`, `getCloudUser`): the Directory API has no email, name or partial
  search, so `utils/userSearch.ts` refuses those before any call and nothing is listed before a search. The user page
  shows what the API gives (id, email, organisation, region); username, created, locked, disabled and sign-in details
  read "Not available from WSO2 Cloud yet". Because their status is not known, all five actions (lock, unlock,
  disable, enable, delete) are offered. The email is read live each time, never stored.
- **A search stays out of the URL.** A handle is personal data, and a URL reaches the browser history and anything that
  logs page URLs, so both search pages keep the query in the history entry's state (`utils/searchState.ts`), never
  `?search=`. A page opened from a result carries `{ from, fromState }` and its Back button restores both
  (`backTarget`); a page opened from there (the upgrade page, a user's organization, a request's target) is given the
  opening page's own state as its `fromState`, so Back works through both. A found org opens from a
  link on its handle (keyboard reachable), as a user opens from their email. Test fixtures use obviously fake ids
  (`00000000-0000-4000-8000-…`), never ids read from a real environment.
- **Nothing that changes WSO2 Cloud is one click.** Approve (list and request page) opens `ApproveRequestDialog`, which
  restates the change; "Upgrade now" (a customer upgrade raised by someone with `canApproveWso2CloudRequests`: the
  `wso2_cloud_approver` role or admin, applied at once) opens a dialog restating the account, project, plan, region and
  contract end. Anyone else's customer upgrade says "Submit for approval" and waits for an approver, as an internal one
  does; the backend decides, so a 201 that is still pending just opens its request page. Every approve and reject shares one in-flight state
  (`useCloudDecisionPending`, a mutation key), so an approve and a reject cannot run at once from two places. The list's
  row buttons carry `aria-label`s with the request number. The upgrade page lists an org's pending upgrade with a link
  (one raised earlier, or a customer upgrade left pending when it could not be applied) and does not let another be
  raised until it is decided. The org, user and upgrade pages ask for their own target's pending requests
  (`useGetPendingCloudRequests`), never the whole list.
- **A request write refreshes only what it changed** (`api/refreshAfterWrite.ts`): the requests, and after an applied
  upgrade or raise its subscriptions and Salesforce records or its AI credit reads. Never invalidate the whole
  `WSO2_CLOUD_QUERY_KEY`: Directory lookups are rate-limited and every billing read writes a WSO2 Cloud audit row.
- **Monthly active users are real**, counted from Moesif once a day by csm-scheduled-tasks' `wso2_cloud_mau` and read
  through `GET /wso2-cloud/organizations/{id}/monthly-active-users` (`useGetCloudOrganizationMau`). The org page shows
  this month so far and last month in the Subscription card and the last 12 computed months in a table; a computed
  month with no activity is 0, and no computed month reads "No MAU recorded yet." `utils/mau.ts` works in UTC months.
  Under the counts, "Updated <date>" is the newest `computedAt`; older than two days (`MAU_STALE_AFTER_HOURS`, the
  nightly job has missed a run) it turns warning-coloured and says how many days ago (`mauFreshness`), so a stopped
  job does not pass old numbers off as current. The fake backend's `mau` (org id to months, newest first) and `mauFailure` drive the tests.
- **Requests are real** (`api/cloudRequestsApi.ts`, stored by entity-service), but only an Enterprise upgrade
  and an AI credit raise (`raise_ai_credit_limit`) are carried out, each through the billing API of the org's region. Lock, unlock, disable, enable and delete
  have nothing to carry them out yet: the backend refuses their approval (the request stays pending), and
  in `dry_run` it records the approval and changes nothing, so the user stays as they were. The request
  page says so (`NOT_CARRIED_OUT_PENDING` / `NOT_CARRIED_OUT_APPROVED`). Drop those lines once a type gets
  an API. The fake backend's `applyMode` (`dry_run` by default, or `billing_api`) picks which of the two a test sees.
- **The Requests page never drops a pending request.** It reads the newest 2,000 requests; when there are more,
  `listAllCloudRequests` also reads the pending ones on their own, and the notice above the table says only older
  resolved ones may be missing.
- **Requests keep only the target's id.** WSO2 Cloud's Directory API terms say not to store names, handles or
  emails, so nothing sends `targetLabel` any more: lists, dialogs and summaries show the id, and the request page
  reads the org's handle or the user's email live (`useGetCloudTargetName`, `GET /wso2-cloud/organizations/{id}` /
  `GET /wso2-cloud/users/{id}`, not retried or refetched on focus), showing the id with "not available" when WSO2
  Cloud cannot say. The fake backend keeps its directory in `directory` (ids to a handle or email) and its
  organisations in `organizations` (`ORGS`, with `directoryDown`, `ambiguousHandles` and `handleLookups`).
- **The upgrade's region is prefilled, not locked.** It comes first on the upgrade page, from the org's Salesforce
  record when that has one in this environment. It stays changeable on purpose: WSO2 Cloud has no region API, so
  Salesforce's region was picked by hand once and can be wrong; a wrong region cannot do harm (the org is not found
  there, so no subscriptions load and nothing can be raised); and only a successful upgrade updates Salesforce. Changed
  away from Salesforce's value, a warning under the field says what Salesforce had and what happens.
- **The org page's Upgrade button checks the subscription** (there is no separate check step).
  `useCheckUpgradeKind` reads the org's Salesforce record afresh: under an account with an active subscription it is a
  customer upgrade, anything else (no record, no account, lapsed, Salesforce down) an internal one. The kind rides to
  the upgrade page as `upgradeKind` in the navigation state and is used until the page has read the record itself;
  from then on Salesforce decides. An org under an account with an active subscription is a customer upgrade with no
  choice (read-only, no account to type in). When its own account has none (an org is created
  under a default account, while the account manager may have used another), `SalesforceUpgradeSection` asks for the
  kind, as the original form did: **Customer** shows the account ID field and Check (`useGetSalesforceAccount`; the
  account needs an active subscription, and editing the ID drops the check), **Internal** needs nothing. Customer is
  disabled when Salesforce is not connected. When the upgrade is applied, entity-service moves the org's record to
  the checked account if the account it is under has no active subscription; under one that has, the link fails
  (`ORG_OTHER_ACCOUNT`) until a person moves it in Salesforce. An optional **Note** (a ticket or Salesforce
  reference; its hint asks for no personal data) is sent as the request's `reason` and reaches WSO2 Cloud in the plan
  change's notes; there is no billing period (always monthly) or customer email to set. Every free-text field of the
  tab (the note, a raise's reason, a request's reason, a reject reason) says to leave out personal data: entity-service
  masks `reason` and `remark` in the audit log (migration 0325), and the note also goes to WSO2 Cloud's billing.
- **Contract end** (required on the form, sent as `contractEnd`): the last day of the customer's contract, which WSO2
  Cloud keeps the Enterprise plan until. `utils/contractEnd.ts` starts it at the latest end date of the customer's
  active opportunities that it would accept (a customer upgrade), else one year from today, and refuses a date not
  after today or more than 10 years ahead (entity-service refuses the same). "Today" is the UTC date, as the backend
  counts it, and is taken again on submit. The request page shows it, "Not recorded" on older upgrades.
- **The subscriptions list is read once per page** (`useGetCloudSubscriptions`: no refetch on window focus, 5-minute
  stale time): every WSO2 Cloud billing call, reads included, writes an audit row there.
- **A customer upgrade names a Salesforce project.** `SalesforceUpgradeSection` lists the account's projects
  (`projects` on the account) and sends the chosen one as `salesforceProjectId`; on approval the org is linked to it in
  Salesforce. `utils/salesforceProjects.ts` (`pickUpgradeProject`) decides the value: the project
  the org's Salesforce record already has (fixed), else the choice, else the only project not linked to another org.
  When the record has a project that cannot be offered (not among the account's projects read here, which stop at
  100, or linked to another org) no other project is picked and the section says why: Sales Entity refuses a second
  project for a record. A project linked to another org is listed but disabled; with no eligible project (one not
  linked to another org, the org's own included) the upgrade cannot be raised as a customer one. Salesforce Ids are
  compared as Salesforce does (`sameSalesforceId`): a 15-character Id exactly, an 18-character one by the 15
  characters its last 3 restore the case of, so it still matches after its case has changed. Until the page's own read of the
  record settles, an internal upgrade cannot be submitted (the read can make it a customer one); a second Check of
  the same account ID after a failed read retries it.
- **AI credits** (`pages/CloudAICreditsPage.tsx`, nav "AI credits"; only the nav entry needs `canWrite`, the route has no guard of its own and
  the backend decides who may read or raise): the console agent's
  per-org AI credit usage from WSO2 Cloud's billing (`console_agent_ai_credits`, 1 credit = USD 0.001, resets monthly
  in UTC), per region and for this or last month. Four tiles from the stats read and a table of orgs (25 a page).
  Each read is audited by billing, so nothing refetches on focus (5-minute stale time; Refresh invalidates the list
  and the stats) and an org's overrides are read only when its Raise dialog opens. The Override column appears only
  if billing returns one with the list. A 503 says WSO2 Cloud is not connected, a 429 that this person has loaded a lot of
  billing data (`WSO2_CLOUD_BILLING_READ_LIMIT_PER_MINUTE` on the backend); a 404 says the region has no AI credit usage yet.
- **Handle column** (`HandleCell` in `CloudAICreditsPage.tsx`): a **Show** button per row, not a filled column. Handles
  may not be stored and are read from the Directory API one at a time; filling all 25 rows on every page would spend
  most of a user's lookup limit (the backend's `WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE`, default 30) and the Directory
  API's shared 600 a minute. One click reads that org in the page's region (`useGetCloudOrganization(id, region)`),
  kept by the query's 5-minute cache; "Not found", or "Too many lookups" / "Not available" with the backend's words on
  hover and a Retry. If billing ever returns the handle with the usage list, show it directly and drop the button.
- **Raise** (`components/RaiseCreditLimitDialog.tsx`, this month only) raises a `raise_ai_credit_limit` request: the
  new allowance (starts at twice the current one, at most 10 times the plan's, `utils/aiCredits.ts`), until (default
  end of month UTC, at most a year), a ticket link (https with a real host name) and a reason, joined into `reason`.
  Someone else approves it; the backend then creates a "replace" override in billing. The request page shows the
  allowance before and after. Raise is hidden on rows kept from the previous region or period while the new ones load,
  and the dialog cannot be closed (backdrop, Escape, Cancel) while the request is being sent.

## Product discussion page: GitHub Markdown in and out

The description and comments are a separate query (`GET /product-work-items/{id}/content`, `useProductWorkItemContent`) that is enabled only for an ACTIVE link and has `retry: false`: a dead link (inaccessible, transferred, deleted) or a `link_not_active` / `github_issue_not_found` answer shows a neutral notice with Open on GitHub and no Retry, and only `github_unavailable` (or anything else) offers Retry; nothing refetches it automatically, and a caller must not `refetch()` it while the link is dead. `Retry-After` is not honoured: `BackendApiError` carries no response headers.

The product discussion page (`ProductDiscussionDetailPage.tsx`) reads and writes GitHub-flavoured Markdown. Comments
are not stored by the portal: the body and the comments are read live from GitHub through `/content` and comments are
sent to GitHub as Markdown. Bodies and comments render through `CsmCaseCommentBubble` with the `githubAssets` prop
(`markdownToHtmlGitHub`: markdown-it with `html: true`, `linkify: true`, `breaks: true`, then `sanitizeGitHubHtml`; see
the section "Product discussion bodies render raw GitHub HTML" above), not through `markdownToHtml` / `html: false`. The
composer (`MarkdownCommentInput`) uses `Editor` with `format="markdown"`: `value`/`onChange` are Markdown (converted
with `@lexical/markdown`, transformers in `markdownTransformers.ts`; tables export as GFM tables), the toolbar hides
what Markdown cannot express, and the initial value is imported once per mount, so give the editor a new `key` to
load a different value (re-importing while typing moved the caret to the start). Switching back from "Markdown
source" remounts it with `keepImportedMarkdown`, so the import (which escapes raw HTML and flattens what it does not
model) does not replace the source until the user edits. The default `format="html"` is unchanged for every other editor.

A closed discussion takes no comments (server 409 `discussion_closed`; the composer shows the blocked box with "Open
follow-up discussion"). The write-back state lives in `ProductDiscussionActionsProvider`, so the menu and the box share
it; the case tab's single-discussion card (`CaseProductDiscussionCard`) uses the same provider and hooks.
"Waiting for GitHub" judges only the newest command of a kind (commands are newest first, SET_STATE carries
`targetState`): judging every command let an older delivered close keep the page waiting after a newer confirmed
state change.
The Git issue dialog is mounted only through `RaiseProductDiscussionDialog` (case page and follow-ups), never inline.

The page's data comes from two queries. `useProductWorkItem` is the detail (database only, polled while a command is
pending); `useProductWorkItemContent` is what lives on GitHub (description, issue facts, comments), read live, never
polled, `staleTime` 30 s with `refetchOnMount: true`, and enabled only once the detail of that id has loaded. Polling or
invalidating the detail must never fetch the content, and two things guarantee it: the content key has its own root
(`CSM_PRODUCT_WORK_ITEM_CONTENT`, not under the detail's key) so no prefix invalidation of the detail reaches it, and
the only code that invalidates the content from the detail side is the one check in the detail's `queryFn`
(`commandDeliveredBetween`, skipped while a content read that is at least as new is already in flight). Do not add
another invalidation or an `onSuccess` refetch. `pendingComments` (portal comments GitHub does not have yet:
PENDING, FAILED or CANCELLED) come from the detail, not the content; `useDiscussionComments` merges them after the
content's comments and keeps a just-delivered one until the content carries its command id.

## Smart incidents (incident page and Incidents list)

entity-service raises a smart incident for a group of alerts with one root cause (`docs/specs/smart-incident-creator.md` there; naming: `smart-incidents.md`).
`useGetIncidentSmartIncident` (`api/useSmartIncidents.ts`, `GET /incidents/{id}/smart-incident`) is read by `CsmIncidentDetailPage` for two things:

- **Alerts tab:** `SmartIncidentPanel` shows a smart incident's AI analysis (summary, reasoning, root causes
  ranked with confidence and evidence alerts, an "AI generated" chip and notice) and its grouped alerts with the
  incidents they raised; for another incident, a banner naming the smart incidents its alerts were grouped into.
  Nothing otherwise.
- **The resolve warning:** resolving a smart incident resolves every open incident its alerts raised (entity-service's
  child cascade). `openSmartLinkedIncidents` (`utils/smartIncidents.ts`) lists them and `SmartIncidentCascadeWarning`
  names them in both places that can resolve: `IncidentResolutionDialog` and `EditIncidentDialog` (only when the
  target is Resolved; Closed does not cascade). A resolve invalidates the smart incident query
  (`refreshIncidentRecords`).

The Incidents list shows a "Smart" chip on `smart` rows and has a "Smart incidents only" filter (`smartOnly`, URL
`incSmartOnly=1`, sent as the flat `filters.smartOnly` only when on; the ServiceNow data source refuses it).

## Audit log (Settings > Audit log, admin only)

`features/csm-admin/audit-log/`: `CsmAuditLogPage` has two parts. **Log** (`AuditLogViewer`) is the audit log newest first with filters (table, record id,
field, action, changed by exactly as logged, a UTC day range that opens on the last 7 days and may not exceed 366). Typed filters apply on Search, not per keystroke; choosing an Action from the list searches at once. The log's **Copy link** searches the filters in the form first, so the link and the results agree. Picking a table the schema has lists its columns (and `__row__`) as the Field suggestions. The searched filters are also in the address (`table`, `record`, `field`, `action`, `by`, `from`, `to`), so the page can be shared; an unusable value falls back to the opening filter. An entry's **Copy link** adds `entry=<id>` over a one-day window of its table, record and field, so the search does not depend on the opener's filters. A record changed many times that day on one field can still push it past the first page, and then the screen says it is not in these results; a lookup by id would close that gap.
Paging is by cursor, through `TablePagination` with `count={-1}` (the log is large and growing, so there is no total): previous, next and first buttons and rows per page, no last button, the range counts only the rows on the page (`nextCursor` from the server; the page keeps
the stack of cursors it came through). A delete is one `__row__` entry holding the whole old row, or, in older rows, one DELETE entry per column; the screen shows both. A masked column's value arrives as the string `"[hidden]"`.
**Audited tables** (`AuditedTablesPanel`) lists every table of the schema as Audited, Stopped or Not audited. Nothing is changed from it directly: **Request to start / Request edit / Request stop / Request to turn on** each send `POST /audit-log/requests` (`START`, `EDIT`, `STOP`, `RESUME`) and the screen says another admin has to approve it. A table with a request waiting shows "Waiting for approval" and its buttons are off (the server allows one open request per table). The tab filters and pages in the browser instead: the server returns every table at once (a few hundred), so it uses `TablePagination` (25, 50 or 100 a page), going back to page 1 when the search, status or sort changes. The sort is newest set up first by default (`registeredOn`, the first time a table was registered), or oldest first, or by name; a table never set up has no date and comes last.
**Requests** (`AuditRequestsPanel`, the tab label carries the number waiting) lists the requests, waiting ones by default, with a status filter and the same `TablePagination`. On a request somebody else made: **Approve** (the dialog says what will happen first, then makes the change at once) and **Reject** (a note is required); on your own: **Cancel request** only (compared with `useCurrentUser().user.email`, ignoring case). That is a convenience: the server refuses the asker approving or rejecting, and anyone but the asker cancelling, and the dialog shows its reason. A request nobody decides expires after 7 days. The list is 200 at most; when older ones were left out (`truncated`) the tab says so and the status filter narrows it. If the check for waiting requests fails, the Audited tables tab says so instead of showing none waiting.

- **Choose the columns before the first request** (`AuditTableSettingsDialog`): a value that has been logged cannot be taken back. A column is left out (nothing
  recorded) or hidden (recorded as changed, value not kept), never both; a key column can be neither, and a binary column is never logged.
- Admin only in three places: the tab filter in `CsmAdminLayout`, `CsmAuditLogRouteGuard`, and `PermAdmin` on every backend route. The rows hold old and new values
  of everything audited, so nothing from them is stored in the browser or logged.
- Entity-service serves it only with `CSM_AUDIT_LOG_ENABLED=true`; without it the page shows "not available" on the tables call and an error on the log.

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

## Testing

- Runner: Vitest (`jsdom` environment), configured inline in `vite.config.ts` — no separate `vitest.config.ts`.
- On Node 25+ run Vitest with `NODE_OPTIONS=--no-experimental-webstorage`: Node's own `localStorage` global
  shadows jsdom's and every test that uses storage fails with "Cannot read properties of undefined".
- **`@api/backend/client` and `@config/apiConfig` read `window.config` at module load time**, which doesn't exist under Vitest. Any test that transitively imports the real client/config (even through an unrelated import chain — e.g. a dashboard list-widget renderer pulling in a mapper that imports `@config/apiConfig`) must mock it first:
  ```ts
  vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ post: postMock }) }));
  vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
  ```
- Mock the low-level client when testing a component wired directly to a data hook; mock the hook module itself when testing a component that just *consumes* an already-built hook.
- React Query tests wrap `render`/`renderHook` in `QueryClientProvider` with a fresh `new QueryClient({ defaultOptions: { queries: { retry: false } } })` per test.
- Components needing router context render inside `<MemoryRouter>` (from `react-router`). To assert on where a click actually navigated (not just that a handler fired), wrap in `<Routes>` with a destination route rendering a probe component that reads `useLocation()`, rather than mocking `useNavigate` — see `DashboardWidgetPreviewPage.test.tsx` / `DashboardWidgetTile.test.tsx` for the pattern.
- Charting components (`@wso2/oxygen-ui-charts-react`, a `recharts` wrapper) don't render meaningfully under `jsdom` (`ResponsiveContainer` measures a real layout size, always `0` in `jsdom`) — mock the package to a plain list of clickable stand-ins exposing the data/handlers under test, not the real chart. See `DashboardWidgetTile.test.tsx`'s mock of `Pie`/`Bar`/`PieChart`/`BarChart`.

## Commands

```bash
pnpm run dev       # Vite dev server
pnpm run build     # tsc -b && vite build
pnpm run test      # vitest
pnpm run test:e2e  # playwright test
pnpm run lint      # eslint .
```

## Security

- **Sign-in/sign-out redirect URLs are optional.** `CSM_PORTAL_AUTH_SIGN_IN_REDIRECT_URL` / `CSM_PORTAL_AUTH_SIGN_OUT_REDIRECT_URL` are not required in `public/config.js`; `authConfig.ts` passes `undefined` (blank counts as unset) and `AsgardeoProvider` then defaults both to `window.location.origin`, so the app signs in on whatever host and port it is served from. The origin must still be a registered redirect URI on the IdP application. Set a key only to override it (e.g. a proxy whose public origin differs from the browser's).
- **Never commit secrets or runtime config** — `public/config.js` (the real, per-deployment file copied from `public/config.js.example`) is git-ignored on purpose. It only ever holds *public* runtime values (IdP base URL, OAuth **client id** — not a secret, this is a PKCE/SPA flow with no client secret — backend base URL, theme, log level, feature flags); if a value you're adding isn't safe to ship to a browser, it doesn't belong in `window.config` at all.
- **Auth is Asgardeo's job, not ours** — `AsgardeoProvider` (`AppWithConfig.tsx`) and `useAsgardeo()`/`AuthGuard.tsx` own the whole auth lifecycle; the app **never reads or writes auth tokens itself** (no token in `localStorage`/`sessionStorage` anywhere in this codebase — the SDK manages that internally). Don't add code that pulls a token out of storage or a hook return value to attach it manually; use the existing API client wiring instead. The `sessionStorage` keys outside the SDK are `POST_LOGIN_REDIRECT_KEY` (a post-login redirect **path**) and `csm.sidebar.lastSection` (`CsmSideBar.tsx` — the last-resolved nav section id, so a reload on a route with no owning section, e.g. `/people/:id`, re-highlights it instead of resetting to Dashboard) — neither ever holds a token.
- **Sanitize before `dangerouslySetInnerHTML`, always** — every current use (case-comment rendering, rich-text description/plan fields, product-update content, the admin-configured top banner/announcement HTML) goes through `DOMPurify.sanitize` first (`src/utils/sanitizeHtml.ts` for the shared cases). Rendered comment, knowledge-base and similar rich text goes through `sanitizeRichTextHtml`, a fixed formatting allowlist (`sanitizeRichTextHtmlWithoutImages` where no attachment resolver runs afterwards). Content that is not a comment keeps DOMPurify's default policy through `sanitizeStyledPreviewHtml` (announcement HTML source preview) or `sanitizeEditorHtml` (editor HTML about to be stored: the change request fields on save, bulk edit and clone). `sanitizeHtml.ts` also force-hardens every sanitized `target="_blank"` link with `rel="noopener noreferrer"` against reverse tabnabbing — match that when adding any other `target="_blank"` link by hand. Never add a new `dangerouslySetInnerHTML` call that skips sanitization, even for content that looks like it's "our own" (e.g. admin-authored) — an admin-configured field is still attacker-controlled if that admin account is ever compromised.
- **`useLogger()`/`Logger` (`src/hooks/useLogger.ts`, `src/hooks/logger.ts`) is a plain console wrapper with no redaction** — it does not scrub or block sensitive fields before printing. The discipline has to live at the call site: log `error.message`/a short summary, not a whole caught `Error` object, request/response body, or user/profile object, since any of those can carry tokens, PII, or internal ids straight into the browser console (and potentially a session-replay/log-shipping tool downstream).
- **Don't let the client-facing UI surface backend internals** — render whatever (already-generic) message the backend sends; don't append stack traces, raw error objects, or your own extra technical detail on top of it. See the dashboard widget-preview page's URL design below for the same principle applied to URLs, not just error text: prefer a `@me`-style sentinel over embedding a raw internal id in anything bookmarkable/shareable/loggable.
- **No `eval`, `new Function`, or dynamic `<script>` injection** anywhere in `src/` — keep it that way; there's no legitimate use case for it in this app.
- **Never carry data from a user-shared screenshot into a test file, doc comment, or any other committed content** — not the real names, case numbers, company/product names, or example text visible in it. A screenshot is shared to show a bug, not as source material to copy from; even a name or sentence that looks harmless can be a real customer's data. Write test fixtures and examples with clearly generic, made-up content instead (e.g. "Jane Doe", "Acme Corp", "First paragraph."/"Second paragraph.").
- **Never reference an issue tracker, ticket number, or repo name in code, comments, or this file** — a doc comment or `CLAUDE.md` entry should stand on its own ("reported live: ...", "fixed because ..."), not point at an external, mutable system that this codebase has no lasting connection to. Explain the *why* directly in the comment instead of citing where it was reported.
- **A raw base64-embedded `<img>` in comment/description HTML is now redacted server-side too, not just hidden on screen.** `useResolvedInlineImageHtml`'s attachment-referenced images (`.iix` or bare-id srcs) were already correctly permission-gated (the browser never even requests one without `canDownloadAttachment`), but content authored before images were stored as attachments never got extracted into a real attachment at all — the image stays as `data:image/...;base64,...` directly inside the comment `content`/case `description` (found live: a `viewer`/`escalator` role, neither of which holds `canDownloadAttachment`, could see a pasted screenshot in a comment). `replaceInlineImageSrcs`'s `denyRawBase64` parameter (`inlineImages.ts`) still hides these behind the same "no permission" placeholder as a denied attachment reference — but the actual confidentiality fix is in `apps/csm-portal/backend` (`internal/handler/inline_image_redact.go`, see that repo's own `CLAUDE.md`): `redactRawBase64Images` strips the base64 payload out of the raw JSON response itself for a caller lacking `PermDownloadAttachment`, before it ever reaches this frontend, so `denyRawBase64` is now a display-consistency measure (the redacted placeholder src still starts with `data:image/`, so this hook still recognizes and hides it) rather than the only thing standing between a denied caller and the real bytes.

---

## The config-driven dashboard widget system

`AgentsLandingPagePilot` (rendered from `CsmDashboardPage.tsx`, alongside the older `AbtDashboardHeader` dashboard/team switcher) is a **fully backend-config-driven** widget grid — there is no frontend-side widget registry. The backend's `DASHBOARDS_CONFIG` env var (a JSON array, parsed into Go's `dashboard.Dashboard`/`dashboard.WidgetTemplate` — see `apps/csm-portal/backend/internal/dashboard/widgets.go`) is the single source of truth for which dashboards exist, which widgets each one has, and how each widget is filtered. The frontend never hardcodes a widget list; it only knows how to *render* whatever shape/resourceType combination the backend sends.

Other components in this same folder (`CaseCompositionCharts`, `CompositionDonut`, `CaseCountsMatrix`, `CustomerSummarySection`, `RecentActivitySection`, `MyAssignedCases`) are a separate, older composition-chart system that isn't currently wired into `CsmDashboardPage.tsx` — don't confuse them with the widget system below.

### The wire shape (`src/api/backend/types.ts`)

`GET /dashboards` returns `BeDashboardListItem[]` (id/displayName/isDefault/isTeamBased — enough for the dashboard switcher). `GET /dashboards/{id}` returns the full `BeDashboard`, whose `widgets: BeDashboardWidget[]` is the actual per-widget config:

```ts
interface BeDashboardWidget {
  widgetId: string;
  displayName: string;
  description?: string;        // subtitle shown under displayName; not shape-specific by design
  resourceType: BeWidgetResourceType;  // "case" | "incident" | "change_request" | "account" | "project"
                                        // | "user" | "time_card" | "problem" | "product_vulnerability"
  shape: BeWidgetShape;         // "count" | "list" | "pie" | "bar" | "line"
  gridWidth: number;            // 1-12, CSS grid columns this widget occupies
  filters: Record<string, unknown>;  // opaque; passed verbatim as the filters of that
                                      // resourceType's own POST /{resourceType}s/search
  groupBy?: string;             // present on the wire; unused today — `slices` (below) is what
                                 // actually drives pie/bar grouping
  listLimit?: number;           // shape "list" only: how many rows to show
  slices?: BeDashboardPieSlice[]; // shapes "pie"/"bar" only: see below
  section?: string;            // groups widgets under a titled sub-heading — see below
  days?: number;                // shape "line" only: size of the trailing day window; see below
  series?: BeLineSeries[];      // shape "line" only: ["opened"] or ["closed"] draws one line; absent draws both
  startDate?: string;           // shape "line" only: a fixed window's first day, instead of days; see below
  endDate?: string;             // shape "line" only: its last day (inclusive)
  bucket?: BeLineBucket;        // shape "line" only, with startDate/endDate: "day" (default), "week" or "month"
}

interface BeDashboardPieSlice {
  label: string;
  color?: BeWidgetPaletteColor;  // "primary" | "secondary" | "success" | "error" | "info" | "warning"
  filters: Record<string, unknown>;  // this slice's own criteria only — merge under the widget's
                                      // own base `filters` (slice keys win) to resolve its total
}
```

Every field beyond `widgetId`/`displayName`/`resourceType`/`shape`/`gridWidth`/`filters` is optional and `omitempty` on the wire — a widget/dashboard that doesn't set them behaves exactly as if the field didn't exist.

### How each `shape` resolves its data

Four of the five shapes do the same thing — issue that `resourceType`'s own `POST /{resourceType}s/search` and read the response — they just differ in *how many* searches and what they do with the result(s). The fifth, `"line"`, is its own fixed resolution path against a dedicated endpoint instead:

- **`count`** (`useWidgetData`, shape `"count"`): one search, `pagination.limit: 1`, reads `total`. Renders a big number, the whole tile is a link to that resource's own tab (`WIDGET_RESOURCE_CONFIG[resourceType].buildHref(filters)`).
- **`list`** (`useWidgetData`, shape `"list"`): one search, `pagination.limit: listLimit ?? 4`, reads the item array. Renders through `WIDGET_LIST_RENDERERS[resourceType]` (`widgetListConfig.tsx`) — reuses each resource's **own real tab component** where one exists (e.g. `case` renders through the identical `CasesList` the Cases tab uses, via the same `mapCaseSearchViewToRow` mapper), falling back to the generic `DashboardMiniTable` otherwise. A "View more" link (shown only once `total > (listLimit ?? 4)`) goes to a dedicated, real, bookmarkable preview route (`DashboardWidgetPreviewPage`, `/dashboard/:previewSlug`) with pagination and search — not directly to the resource's own tab.
- **`pie`** / **`bar`** (`useWidgetPieData` for a hand-authored `slices` config, `useWidgetGroupByData` for a server-side `groupBy`): one search **per `slices` entry** (or one `POST /{resourceType}/aggregate` call for `groupBy`), each with `pagination.limit: 1`, merging that slice's own `filters` under the widget's base `filters` (slice keys win). Both hooks are shape-agnostic — they just resolve N labeled totals; `DashboardPieChart`/`DashboardBarChart` (both under `components/`) render the same resolved data as wedges or bars respectively. Each wedge/bar/legend row navigates to that slice's own filtered destination the same way a `count` tile does — **unless** `groupBy.linkResourceType` is set, in which case a named bucket's click-through goes instead to that OTHER `resourceType`'s own `detailHref`, keyed by the bucket's raw `key` (e.g. `groupBy: {field: "account", linkResourceType: "account"}` on a `case`-resourceType widget sends each bar to that account's own detail page — `/customers/accounts/{id}` — rather than the Cases list filtered to it). This only applies to a named `groupBy` bucket (never a hand-authored `slices` entry, and never the synthetic "Others" bucket, which carries no id of its own); backend-enforced at config-load time to only ever accompany `groupBy.field`, never `groupBy.bucket`. A total of `0` across every slice renders an empty state (inbox icon + "Nothing to show here right now"), not an all-grey chart.
- **`line`** (`useCaseVolumeTrendData`, `resourceType: "case"`; a `plg_registration` line is under "PLG widgets" below — backend-enforced at config-load time, see `registry.go`'s own validation): one call to `POST /cases/volume-trend`, a dedicated case-volume-trend endpoint, **not** `/cases/search` — the widget's `filters` is forwarded verbatim as that request's own `filters`, alongside `days` (defaults to 30 when the widget omits it; the endpoint itself caps it at 90). The response is always exactly two named series ("Opened"/"Closed"), one point per day; the hook zips them by date into one `{date, opened, closed}` array for `DashboardLineChart` (`components/`, built on `@wso2/oxygen-ui-charts-react`'s own `LineChart`) to render as two lines, colored by this app's own semantic palette (`info` for Opened, `success` for Closed) rather than a chart-library hue rotation. A point is one day and one line, so it is a filter after all: with `linePointClickThrough` (a `DashboardWidgetGrid` prop that My Dashboards and Shared Dashboards set; system dashboards, the dashboard builder and the generate / Edit with AI preview leave it off, so a click there would not leave unsaved work) a click on a point opens that day's cases the way a pie slice opens its own: `linePointQuery` (`utils/linePointQuery.ts`) gives `createdOn` (Opened) or `closedOn` (Closed) `gte` and `lte` that `YYYY-MM-DD`, and `linePointFilters` merges them over the widget's filters, intersected with the widget's own bounds on that field (the later `gte`, the earlier `lte`; the tighter one keeps its own value, a placeholder staying a placeholder), because the trend counted the point with both and entity-service keeps only one `gte` and one `lte` per field; then the same `buildHref` and Back state. Date-only values are read by the case search as that whole UTC day, the trend's own bucket, on the same `created_on` / `closed_on` columns, so the list matches the point; it can differ when a case changed after the trend cached that day (a past day is cached for 120 days, today until UTC midnight). The point is clicked with the mouse only (the hovered dot is drawn by a function `activeDot`, the only form that knows both the row and the line). The `Card` itself stays plain, non-link chrome: the chart as a whole is not one selector. An all-zero trend (every point 0 across both series) renders the same empty state `pie`/`bar` do. A widget's `series` (`["opened"]` or `["closed"]`) draws only that line and its legend entry, and the empty state then counts only the drawn line; without `series` both lines are drawn, which is what every line widget saved before the field shows. Both lines keep the order Opened, Closed whatever the order `series` lists them in. The endpoint still returns both series either way. A widget's `startDate` / `endDate` / `bucket` replace `days` with a fixed window (a past period such as "December 2025", or "this year by month"): `DashboardWidgetGrid` passes them to the tile, and `useCaseVolumeTrendData` (its last argument) sends them instead of `days`, a relative date placeholder resolved first to a UTC calendar day (`resolveRelativeDatePlaceholderToUtcDate`: the endpoint counts by UTC day, so "this week" starts on the same Monday for every viewer and "today" is never a day the service has not reached yet, unlike a time card's bounds, which are the viewer's local days) and a plain date as it is. A week or month point carries `endDate`, its last day in the window, so `DashboardLineChart` labels it by the days it covers ("Dec 1-7", "Dec 29-Jan 4") or by month and year ("Dec 2025"), and a click passes that last day on, making `linePointQuery`'s `lte` the point's last day instead of its first. A line widget without these fields sends `days` exactly as before. A widget's `chart: "bar"` (`DashboardWidgetGrid` -> the tile -> `DashboardLineChart`) draws the same points as bars with the library's `BarChart` (`bars`, one per drawn series, Opened and Closed side by side, the lines' colors, labels, legend and empty state; an `XAxis` child thins the labels as the lines' `interval: "preserveStartEnd"` does): the same single request, so a relative window such as "this year by month" keeps moving with the date, which month slices on a `bar` widget could not. With `linePointClickThrough` a click on a bar opens its cases exactly as a click on a line's point does (the same `onPointClick`, `linePointFilters` and Back state). `"line"` or no `chart` draws lines.

`DashboardWidgetTile.tsx` is the per-widget dispatcher: it reads `shape` and picks which of the above to render, plus the shared per-widget loading/error states.

**`count`/`pie`/`bar` only ever read `total` off these searches, never the rows — so for the case-family `resourceType`s they're sent with `countOnly: true` instead of plain `api.post`.** `postCountingOnly` (`api/backend/postCountingOnly.ts`, the mirror of the pre-existing `postSkippingTotal.ts`) sets the flag, retries without it on a 400, and latches it off for the rest of the session once that happens — so a portal built against an entity service that predates the field doesn't strand every count/pie widget. Reported live, with a real load test and a perf-database replay, as a meaningful chunk of the dashboard's own database time: the backend was always running a full page query (`ORDER BY ... LIMIT n`, then discarding the one row) purely so this hook could read `total` off the same response — see entity-service's own `CLAUDE.md` for the `countOnly` field and its database-side savings. Gated on `config.searchEndpoint === "/cases/search" && !config.buildSearchRequestBody` in both `useWidgetData`'s `shape !== "list"` branch and every slice query in `useWidgetPieData` — `countOnly` is a case-search-only field, and a `resourceType` with its own diverging request shape (`case_feedback`) was never designed against it. A `shape: "list"` widget still reads real rows, so it never sends the flag.

### `section` grouping

`AgentsLandingPagePilot.tsx`'s `groupWidgetsBySection` groups a dashboard's widgets by their `section` value, preserving the order each distinct value (including the untitled default, for widgets with no `section`) first appears among the widgets array. Widgets sharing a `section` render together under one bold heading, separate from the rest — e.g. a handful of SLA-violation `count` widgets can all set `"section": "SLA Violation"` to appear grouped under that heading without needing a separate dashboard. No `section` set anywhere (the common case) renders exactly as before this field existed: one untitled group, with `pie`/`bar` widgets still visually separated from `count`/`list` ones within that group.

### Per-resourceType config (`config/widgetResourceConfig.ts`, `config/widgetListConfig.tsx`)

`WIDGET_RESOURCE_CONFIG` is the one place that knows, per `resourceType`: its search endpoint, response items key, list-row label extractors, tile icon/color, `buildHref` (translates a widget's opaque filters into that resource's **own** tab's URL filter scheme — e.g. the dashboard's lowercase `catastrophic`/`critical`/... severity values get translated to the Cases tab's own `S0`/`S1`/... codes), and `previewSlug` (the URL segment for that resourceType's `/dashboard/:previewSlug` preview page). Adding a new `resourceType` the backend can send means adding an entry here and to `WIDGET_LIST_RENDERERS` — everything else (tile rendering, preview page, pagination) is generic over any entry in these two config objects.

**A tile and the list it opens must show the same records.** The tile counts with the widget's own filters; the list is rebuilt from the URL `buildHref` writes, and a filter the URL scheme or the list has no place for used to vanish without a trace, so the list held more than the tile counted (reported live: an "SLA violations" tile reading 739 opened a list of 836). The rule now is lossless-or-preview:

- Case-family widgets: `translateCaseDashboardFiltersChecked(filters)` returns the `CasesFilters` it could build and `lossless`. `lossless` is false when any entry of the widget's `filters.filters` was not taken (a field with no `CasesFilters` home such as `accountEscalationActive` or `stateEntered` / `stateEnteredOn`, a second `in` entry on one field, a bound given twice, an unknown severity, any `projectOnboardingStatus notIn`: the backend keeps a case whose project has no onboarding status under `notIn` but drops it under `in`, so "in every other value" would list fewer cases than the tile counted), when another top-level key (an `anyOf` OR group, a flat legacy key) holds a value, or when the filters do not come back unchanged from `readCasesFiltersFromUrl(writeCasesFiltersToUrl(...))` (a state the list's URL reader does not know, a work state without the single in-progress state it needs). `caseFamilyBuildHref` then opens the generic preview page (`/dashboard/preview/...`), which sends the widget's own filters to the search endpoint verbatim, and `DashboardWidgetPreviewPage` skips the editable `CasesFilterBar` for the same widget. Never add a translation that quietly drops a predicate: add the field to the translator AND to the list (`CasesFilters`, or a row in `advancedFilters.ts`'s catalogue, which is what `slaBreached` and `resolvedOn` do) or leave it untranslated so the click goes to the preview page.
- Several `notIn` entries on one field are one exclusion (`tag notIn [patch]` plus `tag notIn [s_dip]` means neither); the translator and `buildWidgetPreviewHref` merge them. Repeated `in` entries are an intersection and cannot be merged, hence the fallback.
- A case-family `groupBy` bar opens its bucket by the field the case search takes for it: an `account` or `project` bucket's key is an id, so `bucketQuery` (`useWidgetGroupByData.ts`, `CASE_GROUP_BY_FILTER_FIELD`) filters `accountId` / `projectId`, not the groupBy field (the search has no `account` filter: such a bar used to open a list that failed to load). The translator takes `projectId in` into the list's Projects filter, so a project bar or a generated project tile opens the cases list; `projectId notIn`, `accountId` and `product notIn` have no list home and open the preview page. An announcement tile is the exception: `/announcements` holds no filters, so its `projectId` tile opens the preview page too. A `region` bucket's key is the region itself, so its bar filters `region in [key]`; the cases list has no region filter, so a region bar or tile opens the preview page, whose chips show the filter as written (`region: APAC`, `region not in EMEA`).
- `incident`, `change_request` and `problem` lists read only a few named filters from their URL (`INCIDENT_LIST_FILTER_KEYS`, `CHANGE_REQUEST_LIST_FILTER_KEYS`, none for problems); any other filter value sends the click to the preview page via `hasFiltersBeyond`. `buildHref`'s `ctx` (widget id and name) is what the preview link needs, so every caller passes it; without one the link gets a generic title instead of a dead end.
- `reopened` is a real case state (cases carried over from the previous system hold it and the tiles count them), so it is in `PRIMARY_STATES` and the URL reader, not only a `nextStates` marker.
- `widgetResourceConfig.clickThrough.test.ts` holds one fixture per widget shape of a real overview dashboard and asserts, for each, that the list sends the widget's own request or the click opens the preview page with every filter intact. Add a fixture there when a dashboard grows a new filter shape.

**`project`'s own `buildHref` used to ignore `filters` entirely and always return the bare `/customers/projects` path** — a real, reported bug, not a deliberate "no filter support" choice (unlike `problem`/`task`/`call_request`'s own entries, each of which documents why they have none): clicking a dashboard tile like "Active Onboarding" (`query: {onboardingStatus: ["In-Progress"]}`) landed on the plain, unfiltered Projects page with no way to tell which status it meant, and no URL-driven filtering existed on that page to apply one even if `buildHref` had sent it. Fixed on both ends: `project.buildHref` now encodes `filters.onboardingStatus` as a comma-joined `?onboardingStatus=` query param (the same array-as-comma-list encoding the preview page's own URL round-trip already uses), and `CsmProjectsPage.tsx` reads that param on mount into its own `onboardingStatus` filter state, keeps it synced to the URL via `useSearchParams` as the filter control changes, and sends it through to `POST /projects/search` (a field that endpoint already accepted — see `WIDGET_RESOURCE_CONFIG.project.buildSearchRequestBody`'s own comment on that request's flat shape — but `SearchProjectsRequest`/this page never had a way to set it before). Any other `resourceType` whose `buildHref` returns a bare, filter-ignoring path should be treated as a similar bug unless its own comment says otherwise. `onboardingStatus` is also the only key `PROJECT_LIST_FILTER_KEYS` lists as representable on that URL — a widget filtering by anything else `/projects/search` accepts (`accountId`, `subRegion`, ...) goes through `hasFiltersBeyond`/`widgetPreviewFallbackHref` to the preview page instead, the same lossless-or-preview shape `incident`/`change_request`/`problem` already use, rather than silently landing on a broader list than the tile counted.

Separately, `CsmProjectsPage.tsx`'s `onboardingStatus` used to be seeded from the URL **only in a `useState` initializer**, which only ever runs once on mount — so a URL change that doesn't remount the page (the route stays `/customers/projects`, only the query string differs: browser back/forward across two different dashboard-tile click-throughs, or any other same-route navigation) left the filter control and the search request showing the first click's status instead of the URL's current one. Fixed by dropping the separate state entirely: `onboardingStatus` is now derived straight from `searchParams.get("onboardingStatus")` on every render (`useMemo`, keyed on that string so the array reference stays stable across unrelated re-renders), and `handleOnboardingStatusChange` writes directly to the URL instead of to local state — one source of truth, nothing to go stale. Pagination still needs resetting whenever the param changes, including from an external navigation `handleOnboardingStatusChange` didn't cause (and so didn't already reset itself for) — a small `useEffect` keyed on the param handles that one piece, with the same `eslint-disable-next-line react-hooks/set-state-in-effect` escape hatch (and the same justification: syncing state to an external source) `QuickNav.tsx`'s own initial-`q`/`goto`-param sync already uses.

**`project` widgets by licence download and usage.** `licenseDownloaded` / `usagePublished` (JSON booleans),
`licenseDownloadedFrom` / `To`, `usagePublishedFrom` / `To` and `usageSource`. `projectSearchFilters` unwraps the
single-valued ones and turns the two flags back into booleans after the preview page's URL round trip (a flag that
reads as neither true nor false is dropped), for the search and the aggregate alike. The four date keys are flat
date keys (`FLAT_DATE_FILTER_KEYS`) resolved against the **UTC** date (`UTC_DATE_FILTER_KEYS`), since the usage rows
and the download time are kept by UTC day: "last 30 days" is `__daysAgo:29__` to `__today__` (both ends count, so 30 days) in any local timezone.
The projects list has no control for them, so a tile that sets one (`false` counts as set) opens the preview page,
which `buildHref` does through `hasFiltersBeyond`; do not add them to `PROJECT_LIST_FILTER_KEYS` without a control.
A `licenseDownloaded` / `usagePublished` bucket opens `{licenseDownloaded|usagePublished: key === "true"}`, merged
with the widget's own window and source, which the bucket's count used.

**A `project` list that is filtered by published usage has a "Usage" column** (`ProjectWidgetList`): a bar-chart
button per row that opens that project's Usage Metrics page (`/usage-metrics?projectId=&projectName=`,
`buildUsageMetricsHref`). It shows only for a role that may open that page (`canViewUsageMetrics`) and only when the
widget's filters list projects *with* usage (`projectFiltersAskForUsage`: `usagePublished` true, or a usage window or
source on its own; `usagePublished: false` has no metrics to open). The renderer learns the filters from the optional
`filters` prop of `WidgetListRendererProps`, which the tile, the drill-down panel and the preview page pass; a caller
that omits it gets the default columns. `UsageMetricsPage` reads the link once and again when it changes
(`readUsageMetricsProject`; a non-UUID id is ignored, as it goes into a search request) and keeps a hidden menu item
for the selected project until the project list loads. That page loads a project's data through its deployments and
deployed products, so a project whose nodes match no deployment shows nothing there. It has a Back button
when it was opened from a list (`readBackTarget`: the list passes `{ from, parentState }` as router state, and Back
restores `parentState`; only an in-app path counts, so a crafted state cannot send the user elsewhere).

**A `project` list filtered by license download has a "License downloaded" column** (`projectFiltersAskForLicense`:
`licenseDownloaded` true, or a download window on its own; `false` has no date): `licenseDownloadedOn` from the search
row (an internal caller's only), date and time, a dash when absent.

**PLG widgets (`plg_organization`, `plg_registration`).** Count, list, pie and bar, and a registration
line. A list row shows the company id and a masked email (`CompanyName`, `MaskedEmail`), as the PLG
pages do; the organisation page reveals them. Both searches take the same `filters` (`OrganizationSearchFilters`), so `plgSearchFilters` cleans
them in one place: the single-valued keys (`playbookTask` among them), `unowned`, `countryUnknown` and `playbookUnanswered` are unwrapped after the preview
page's URL round trip (which decodes every value as an array), View more's `searchQuery` is sent as
`query`, and a plain `registeredFrom` / `registeredTo` date is sent as `T00:00:00Z` / `T23:59:59.999999Z` of that
day, so both bounds include all of it (the searches take timestamps, entity-service compares `registeredTo`
with `<=`, and Postgres keeps microseconds). Relative tokens in those two keys are
resolved first, like any flat date key (`FLAT_DATE_FILTER_KEYS` in `resolveRelativeDateFilters.ts`), but
against the UTC date (`UTC_DATE_FILTER_KEYS`), as the registration trend's window is (`windowDate`): the
bounds are UTC days, so a local "today" east of UTC would be a day ahead of the trend before UTC midnight. And
`ownerIds: ["__current_user__"]` ("my PLG organisations") is resolved to the viewer's user id like any
flat key, the hook waiting for the user first. `ownerEmails` (named owners) is a list key and needs no
cleaning: it stays a list through the round trip, and an owner bar's click adds `ownerIds` beside it. The organisation search sorts by `sortBy: "name"` or, by
default, the registration date, with `sortOrder` beside it. The registration search takes a widget's
`unacknowledgedOnly` **beside** `filters`, not in it, and refuses an unknown field, so
`plgRegistrationSearchBody` moves it out and sends no `sortBy`. A pie or bar uses `slices` (one search
each) or `groupBy` on the server through `useWidgetGroupByData`: `groupByEndpoint` is
`/plg/organizations/aggregate` (by `owner` or `country`) or `/plg/registrations/aggregate` (by
`country`, or `playbookAnswer`: the answers to the widget's `playbookTask`), and `buildGroupByBody` sends the search's own body apart from the page (registrations:
`unacknowledgedOnly` beside `filters`, as `plgRegistrationTrendFilters` builds it for the trend).
`bucketQuery` turns a bucket into its click's filter: an owner's id into `ownerIds: [id]` and "unowned"
into `unowned: true`; a country into `countryNames: [key]` and "unknown" into `countryUnknown: true`; an
answer into `playbookAnswers: [code]` and "unanswered" into `playbookUnanswered: true` (the widget's
`playbookTask` comes with the merge). A
country with a comma in its name ("Korea, Republic of") stays one country in the preview URL: a list
param is its values joined by ",", with a comma inside a value written `\,` and a backslash `\\`
(`joinParamValues` / `splitParamValues` in `widgetPreviewUrl.ts`, for every resource type and for a
single string value too), so a URL written before, with nothing escaped, reads as it did. A registration `line` is `usePlgRegistrationTrendData` (`POST /plg/registrations/volume-trend`, the
case line's `days` or fixed window and `chart`): one series drawn as "Registered", never `series`; with
`linePointClickThrough`, a point opens that period's registrations (`plgLinePointFilters` in
`utils/plgLinePointQuery.ts` sets `registeredFrom` / `registeredTo`, keeping a tighter plain-date bound
the widget already has). A tile's click: the PLG pages read no filters from their URL, so an unfiltered
organisation tile opens `/plg/organizations`, a registration tile counting exactly the unacknowledged ones
opens `/plg/new-registrations`, and any other opens the preview page (lossless-or-preview, above). A list
row opens the organisation's PLG page (a registration row, that product's tab) with the dashboard's
return state, so its Back goes back to the dashboard. **No access:** the PLG routes are CS engineers and
admins only; a PLG count, list, grouped chart or registration line whose fetch answers 403 says "You
don't have access to PLG data." (`noAccessMessage` in `DashboardWidgetTile.tsx`; for the line,
`usePlgRegistrationTrendData`'s `isForbidden`) instead of "Could not load this widget.", and its count
links nowhere.

### Current-user placeholder

The backend resolves a `"__current_user__"` filter placeholder into the caller's real platform user id **before** it reaches the frontend (see the backend's `ResolveFilters`/`ResolveSliceFilters`) — the frontend never sees or handles that placeholder for a widget's own data-fetching. Separately, the "View more" preview page's own **URL** masks the current user's id to a `@me` sentinel (`widgetPreviewUrl.ts`'s `buildWidgetPreviewHref`/`resolveCurrentUserSentinels`) purely so a bookmarked/shared link doesn't carry a bare internal user id — that's a frontend-only, URL-display concern, unrelated to the backend's own placeholder resolution.

### `groupBy`-based bar/pie widgets (`useWidgetGroupByData`) and `DashboardBarChart`'s axis labels

A `shape: "bar"`/`"pie"` widget configured with `groupBy.field` (e.g. "Top customers by open cases",
grouped on `account`) resolves its per-bucket totals via a single server-side `POST
{resourceType}/aggregate` call (`useWidgetGroupByData`), not the per-slice `useWidgetPieData` path —
see that hook's own doc comment for the full mechanism (one call, `maxGroups` caps the named buckets,
everything past the cap rolls into a response `othersCount`).

- **`groupBy.hideOthers`** (`BeDashboardGroupByConfig`, additive, defaults to `false`): drops the
  synthetic "Others" bucket entirely instead of rendering it as an extra, non-navigable bar/wedge —
  for a widget where the long tail beyond `maxGroups` isn't itself meaningful (an "Others" column
  mixing together every account past the top N adds noise, not information). `useWidgetGroupByData`'s
  own `total` is derived from the slices it actually returns, so hiding Others also drops it from the
  widget's displayed total, not just from the chart. A widget's own JSON config sets this directly —
  there's no frontend toggle for it. **`shape: "bar"` ignores this config and always hides Others
  anyway** — `DashboardWidgetTile` forces `hideOthers: true` onto the `groupBy` it passes to
  `useWidgetGroupByData` whenever `shape === "bar"`, regardless of what a widget's own JSON config
  says (reported live on "Top customers by open cases," which had `hideOthers` unset). A bar chart's
  whole point is comparing named, labeled categories side by side; an unlabeled "everything else"
  catch-all bar sitting among them reads as confusing rather than informative, unlike a pie chart,
  where an "Others" wedge is a legitimate completeness signal — so this is a deliberate, bar-specific
  override, not something a widget's config can opt back into. `shape: "pie"` is unaffected and still
  honors `groupBy.hideOthers` as configured.
- **Time card totals (`groupBy.measure`, `time_card` only).** A `time_card` widget groups through
  `POST /time-cards/aggregate` (its `groupByEndpoint`) by `state`, `user`, `project`, `day` or `team`. With
  `groupBy.measure: "hours"`, `useWidgetGroupByData` sends `measure: "minutes"` and each slice's
  `value` is the bucket's `totalMinutes / 60`, with Others from `othersMinutes`. With `"count"` it sends
  `measure: "count"`, and with no measure it sends none; both show card counts. Every other widget's
  request carries no `measure` key at all (the backend refuses one anywhere else), so their requests
  are unchanged. A `day` grouping comes back as one bucket per day in date order, empty days at 0,
  and the slices keep that order, labelled as short local dates ("Oct 30", `formatDayLabel` in
  `utils/timeCardTotals.ts`; never `new Date("YYYY-MM-DD")`, which is UTC midnight and shows the previous
  day west of UTC). With hours, `DashboardWidgetTile` passes `formatHours` ("12.5 h", one decimal) as
  `formatValue` to `DashboardBarChart` (bar labels and tooltip) and `DashboardPieChart` (outer labels,
  legend, centre total, and the legend's accessible name in place of "N cases"), and uses it for the
  title's total badge. Without a `formatValue` both charts render exactly as before. A bucket's
  click-through (`bucketQuery`) opens the time card preview list filtered the way the time card search
  takes it: `states`, `userIds`, `projectIds` or `teamIds` as one-item lists, and a day as `startDate` =
  `endDate` = that day (it wins over the widget's own window when merged). A user bar keeps the widget's
  own `teamIds`, so it opens that engineer's cards within the teams. **Teams:** a time card widget's flat
  `teamIds` (Team Schedule team ids: a CRE team's CRE group id, an SRE team's SRE group id) is sent as
  it is; its `__current_team__` is resolved by `resolveTeamPlaceholder`
  (`resolveTimeCardTeamIdsPlaceholder`) from `selectedTeamCreGroupId`, or `selectedTeamSreGroupId` when
  that is empty (an SRE dashboard). Unlike the other team filters, "All ABTs" expands it to every team of the
  family (a `team` grouping then shows one bar per ABT) instead of dropping it; with no team at all it becomes
  `NO_TEAM_ID` (a nil UUID no team has), so the tile is empty rather than showing every engineer's
  cards as the team's (and a `team` grouping gets no bars rather than a 400). The route is CS engineer and admin
  only (`PermViewTimeCardTotals`), so for any other role (time card approver and viewer included) the
  backend answers 403, `useWidgetGroupByData` reports it as `isForbidden`, and the tile says "You don't
  have access to time card totals." in place of the chart, not the error. Any other failure is still
  the normal error.
- **`DashboardBarChart`'s x-axis category labels (account/bucket names) always render horizontally,
  word-wrapped onto up to two lines — never rotated.** Found live: recharts' own default `<XAxis>`
  tick silently drops a label it decides doesn't fit at the tile's rendered width — with several real,
  reasonably long account names on one "Top customers" bar chart, this meant *no* label rendered under
  *any* bar, not even on hover (the chart's own `tooltip` still showed the name, but only on hover,
  which was the actual reported complaint). Fixed by suppressing the library wrapper's own `<XAxis>`
  (`xAxis={{ show: false }}` on `<BarChart>`) and rendering a custom one as a plain child instead,
  with `interval={0}` (forces every tick to render, instead of recharts deciding some don't fit) and a
  custom `tick` render function (`renderAxisTick`) that calls `wrapAxisLabel` to word-wrap the label
  onto at most `MAX_X_AXIS_LABEL_LINES` (2) lines of at most `MAX_X_AXIS_LABEL_LINE_CHARS` (11)
  characters each, rendered as stacked `<tspan>`s under a centered (`textAnchor="middle"`), unrotated
  `<text>`. A first version of this rotated the label -35° instead — reported live as hard to read at
  a glance, replaced with this horizontal two-line wrap. Whatever still doesn't fit after two lines is
  dropped with an ellipsis on the second line; the chart's own hover tooltip still shows the
  untruncated name either way, so nothing is actually lost, just not all shown under every bar at
  once. This is shared by every `shape: "bar"` widget (`DashboardBarChart` has no per-widget config),
  not just "Top customers" — there's no mechanism to special-case one widget's axis rendering today.
- **Test-mocking note**: `DashboardWidgetTile.test.tsx`'s `vi.mock("@wso2/oxygen-ui-charts-react", ...)`
  must export a (no-op) `XAxis` alongside its existing `Pie`/`Bar`/`PieChart`/`BarChart`/`Cell` stand-ins
  now that `DashboardBarChart` renders one — omitting it fails every test that renders a `shape: "bar"`
  widget with an uncaught "`XAxis` export is not defined on the mock" error, not a normal assertion
  failure, so it's easy to miss if a future edit to this component imports a new named export from that
  package without checking this mock first.
