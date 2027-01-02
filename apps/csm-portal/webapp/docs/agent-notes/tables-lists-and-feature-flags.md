# Tables, list bulk actions and export, runtime feature flags

Read when building or changing a table or list page, bulk actions or export on the Change requests and Incidents lists, or a `CSM_MIGRATION_*` runtime flag.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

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

**The projects list filters by product, product version, deployment type and project state in an always-visible row** (`ProjectDefaultFilters`, under the search box; none of the four is in the Advanced builder or has a chip, since its picker is already on screen; `ProjectFilters.productIds` / `productVersionIds` / `deploymentTypes`, sent as `productIds`, `productVersionIds`, `deploymentTypes`; entity-service matches all three on one deployment). The version row depends on the product row: `ProjectProductVersionMultiSelect` offers the versions of the chosen products (grouped by product name when there are several), is disabled with the label "Select a product first" until one is chosen, and drops a selected version whose product is no longer chosen once the versions have loaded; removing a product takes its versions with it. The three lists are capped at `MAX_PROJECT_DEPLOYMENT_FILTER_VALUES` (100, what the search accepts before answering 400): the pickers disable the unselected options at the cap and a URL is cut to it, and ids read from a URL are lower-cased (the API's spelling, which the version picker compares against exactly). The picker's reduced version options live under their own query key (`[PRODUCT_VERSIONS_SEARCH, productId, "filter-options"]`), never the bare `[PRODUCT_VERSIONS_SEARCH, productId]` that `useSearchProductVersions` fills with full records for the dialogs; the shared prefix keeps invalidation reaching both. The looked-up pickers share `ProjectFilterMultiSelect` (small Autocomplete, checkbox rows, one ellipsised line of text with the full list on hover). **Every value control in a builder row or the default filter row is `BUILDER_VALUE_CONTROL_HEIGHT` (38.7px) tall**, matching the Select-based Field / Operator boxes: a small Autocomplete's input is 35.7px and sat 3px short (measured in Chrome, not assumed from the sibling's code), so the Product, Product version, Region and Onboarding owner pickers are lifted to match, and the group headings are static because this theme's paper is translucent and a sticky heading lets scrolled options show through.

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
