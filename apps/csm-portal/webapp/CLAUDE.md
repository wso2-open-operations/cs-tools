# CSM Portal Webapp

React + TypeScript + Vite frontend for the CSM portal, using the `@wso2/oxygen-ui` (MUI-based) design system, TanStack React Query for data fetching, and `react-router` v7 (the unified `react-router` package — **not** `react-router-dom`). See `README.md` for setup, `window.config` keys, and the `dev:local` local-gateway mode; this file covers code-organization and workflow conventions instead.

## How this file is organised

This file holds only what applies to every change in the webapp. Feature notes live in topic files under `docs/agent-notes/` and are listed in the index at the end. Load a topic file before you touch the area it covers; do not load them all.

## Rules for every change

1. Show the action and let the backend reject it. Do not add a frontend permission gate; the few deliberate exceptions are recorded in `docs/agent-notes/permissions-and-role-views.md`.
2. Use the path aliases, not relative imports beyond one level.
3. A feature owns its own `api/`, `components/`, `pages/`, `types/` and `utils/` under `src/features/<name>/`, with tests beside the file under test.
4. TanStack React Query is the only data-fetching layer. Follow the hook naming below. A hook that needs the whole result set of a paginated search endpoint pages through every result; a server-paginated list that requests one page at a time (such as `useGetCsmCases`) and the documented single-page hooks stay as they are (see "Data fetching" below).
5. Never branch on `palette.mode`; use `theme.applyStyles("dark", ...)`.
6. Route pages are imported eagerly, not with `React.lazy`.
7. Sanitize before `dangerouslySetInnerHTML`, never touch auth tokens yourself, and keep secrets, real customer data and issue tracker references out of code, tests, comments and these notes (see "Security" below).
8. A test that imports the real API client or config must mock them first (see "Testing" below).
9. Before opening a pull request run `pnpm run lint`, `pnpm run test` and `pnpm run build`.
10. When a change makes a note in a topic file wrong, correct that topic file in the same pull request. Add new feature notes to a topic file, not to this file.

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

## Code organization

Feature-based: each `src/features/<name>/` folder owns its own `api/` (React Query hooks), `components/`, `pages/`, `types/`, `utils/`. Tests are colocated as `<File>.test.tsx` next to the file under test, not in a separate `__tests__` tree.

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

## Theming: never branch on `palette.mode`

This app drives theming through MUI CssVars (`CssVarsProvider`/`useColorScheme`, via `ThemePreferenceProvider` → oxygen-ui's own theme provider), where **`theme.palette.mode` stays pinned to the default scheme regardless of which one is actually rendering** — a `mode === "dark"` check silently always takes the light branch. It fails at runtime, in one scheme only, with no type or lint error, which makes it expensive to spot: it shipped a case-tab strip whose active tab rendered white-on-white (invisible label) in dark mode, and the same trap had already been hit in `CaseMetaBand.tsx` and `PinThisPageButton.tsx`/`RecentViewsButton.tsx` before that.

Scope per-scheme styling with `theme.applyStyles("dark", { … })` instead, which emits a scheme-scoped selector: write the light/default values as the plain style object and spread the dark overrides over them. See `CaseTabStrip.tsx`'s `activeTabFillStyles`, `CaseMetaBand.tsx`, and `config/a11yThemeOverrides.ts`.

Two knock-on rules:
- **Reach for a per-scheme branch only when the two schemes genuinely need *different colors*, not a different token.** Most "make this stand out" styling should use the relative `action.*` overlay tokens (`action.hover`, `action.selected`), which MUI defines to always increase prominence against the ambient surface in *either* scheme. The absolute tokens (`background.default`, `background.paper`, `text.primary`, …) flip their real lightness between schemes and are the wrong tool for "the currently-emphasized one of several equal siblings" — using `background.default` for a selected item renders it as the *darkest* thing on screen under the dark theme.
- **A styling helper that needs the theme has to return an `sx` callback, not an object** — and every call site then passes it through directly (`sx={helper(x)}`) or uses `sx`'s array form (`sx={[helper(x), { … }]}`) to add its own styles. Spreading a callback into an object literal (`sx={{ ...helper(x), … }}`) type-checks fine and silently drops every style it contains.

## Charts: no two series or slices share a colour

Every chart gives each series, slice or bar its own colour; two that look the same can't be told apart (the dashboard's escalation-level donut showed Level 1 and 2 in one blue and Level 4 and 5 in one red). Config-driven pie and bar widgets get this from `distinctSliceColors` (`features/csm-dashboard/utils/`), which keeps each slice's configured colour unless an earlier slice already shows it, compares resolved colours (two theme roles can share one), and only repeats once every main, dark and light shade is used. A new chart uses it or a fixed map of distinct hues (`CaseCompositionCharts.tsx`), never a chip's semantic-role map (`escalationLevelColor`, `SEVERITY_COLOR`), which reuses one role for several keys on purpose.

## Data fetching

TanStack React Query is the only data-fetching layer — no other state-management library. Custom hook naming is verb-prefixed and consistent:

- `useGetX` — read a single resource (`useGetCsmCaseDetail`, `useGetAccount`, `useGetUsersMe`)
- `usePostX` / `usePatchX` — mutations (`usePostCsmCase`, `usePatchUsersMe`)
- `useSearchX` / `useXOptions` — typeahead/autocomplete queries
- Plain domain-named hooks for composed/derived state (`useCaseComposition`, `useIsTeamLead`)

**A `useQuery` hook backed by a paginated `POST /.../search` endpoint must page through every result, not just fetch page one.** This is for a hook whose caller needs the whole result set. A server-paginated list that requests only the selected page and returns the response's pagination metadata (`useGetCsmCases`) is correct as it is. `useGetCsmCaseComments`/`useGetCsmCaseActivities`/`useGetCsmIncidentComments`/`useGetCsmIncidentActivities`/`useGetCsmChangeRequestComments` used to each issue exactly one request with `pagination: { offset: 0, limit: BE_MAX_PAGE_LIMIT }` and never look at the response's own `hasMore`/`total` — silently dropping every comment/activity past the first `BE_MAX_PAGE_LIMIT` (50) on any heavily-discussed case/incident/change request, independent of and in addition to the print-CSS truncation described in [`docs/agent-notes/navigation-print-and-page-conventions.md`](docs/agent-notes/navigation-print-and-page-conventions.md) (reported live as "printing a case only shows a single page and drops most comments" — two separate bugs behind one symptom). Fixed with a bounded `for` loop that accumulates every page into one array before mapping, breaking on `rows.length < PAGE_LIMIT || !response.hasMore` (a `MAX_..._PAGES = 200` safety bound guards against a wrong/always-true `hasMore`) — see any of the five hooks above, or the pre-existing precedent this mirrors, `useFindMyOngoingCases.ts`'s own paged-loop. Apply the same shape to any future hook wrapping a `BeSearchResponseBase`-shaped (`{ total, limit, offset, hasMore }`) endpoint whose result set isn't guaranteed to fit in one page. `useCsmConversationMessages.ts`/`useCsmCaseAttachments.ts` deliberately keep the single-page shape — each has its own doc comment reasoning why that list is expected to stay short — so a hook backed by this same response shape isn't automatically wrong just for not paging; check whether it actually needs to.

**A dashboard tile's click-through list is cached separately from its count, so a refresh must clear both.** The Cases list (`useGetCsmCases`, which also backs the widget preview page) keeps its pages for the whole session (`gcTime: Infinity`, `refetchOnMount: false`), so refreshing a tile only updated its number and the list it opened still showed the rows fetched before. `invalidateWidgetQueries` (tile and section refresh) now also removes the unused `CSM_CASES` pages and refetches one on screen. A new cache that is deliberately kept for the session and is reached from a dashboard tile needs the same hook-up.

**A dashboard tile refetches on window focus once its count is stale.** The query client turns `refetchOnWindowFocus` off, so a tab left idle kept showing a count that was older than the tile's five-minute `staleTime` while a click-through list was fetched fresh (tile 6, list 5). The count/list, pie/bar and group-by tile hooks set `refetchOnWindowFocus: true` themselves; it only refetches a stale query, so a tab that comes back within five minutes makes no request. A tab that stays visible and focused the whole time gets no event and still shows the last count until it is refreshed.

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
- **Don't let the client-facing UI surface backend internals** — render whatever (already-generic) message the backend sends; don't append stack traces, raw error objects, or your own extra technical detail on top of it. See the dashboard widget-preview page's URL design in [`docs/agent-notes/dashboards.md`](docs/agent-notes/dashboards.md) for the same principle applied to URLs, not just error text: prefer a `@me`-style sentinel over embedding a raw internal id in anything bookmarkable/shareable/loggable.
- **No `eval`, `new Function`, or dynamic `<script>` injection** anywhere in `src/` — keep it that way; there's no legitimate use case for it in this app.
- **Never carry data from a user-shared screenshot into a test file, doc comment, or any other committed content** — not the real names, case numbers, company/product names, or example text visible in it. A screenshot is shared to show a bug, not as source material to copy from; even a name or sentence that looks harmless can be a real customer's data. Write test fixtures and examples with clearly generic, made-up content instead (e.g. "Jane Doe", "Acme Corp", "First paragraph."/"Second paragraph.").
- **Never reference an issue tracker, ticket number, or repo name in code, comments, or this file** — a doc comment or `CLAUDE.md` entry should stand on its own ("reported live: ...", "fixed because ..."), not point at an external, mutable system that this codebase has no lasting connection to. Explain the *why* directly in the comment instead of citing where it was reported.
- **A raw base64-embedded `<img>` in comment/description HTML is now redacted server-side too, not just hidden on screen.** `useResolvedInlineImageHtml`'s attachment-referenced images (`.iix` or bare-id srcs) were already correctly permission-gated (the browser never even requests one without `canDownloadAttachment`), but content authored before images were stored as attachments never got extracted into a real attachment at all — the image stays as `data:image/...;base64,...` directly inside the comment `content`/case `description` (found live: a `viewer`/`escalator` role, neither of which holds `canDownloadAttachment`, could see a pasted screenshot in a comment). `replaceInlineImageSrcs`'s `denyRawBase64` parameter (`inlineImages.ts`) still hides these behind the same "no permission" placeholder as a denied attachment reference — but the actual confidentiality fix is in `apps/csm-portal/backend` (`internal/handler/inline_image_redact.go`, see that repo's own `CLAUDE.md`): `redactRawBase64Images` strips the base64 payload out of the raw JSON response itself for a caller lacking `PermDownloadAttachment`, before it ever reaches this frontend, so `denyRawBase64` is now a display-consistency measure (the redacted placeholder src still starts with `data:image/`, so this hook still recognizes and hides it) rather than the only thing standing between a denied caller and the real bytes.

---

## Topic index

- [`docs/agent-notes/permissions-and-role-views.md`](docs/agent-notes/permissions-and-role-views.md): read when adding or changing anything keyed on `usePortalAccess()`, a role (`viewer`, `product_team`, and others), `visibleCaseTypes`, `useRouteTabs`, Feature Preview, the not-yet-entitled shell, or the product catalogue (`features/csm-products`: who may edit, how edits are sent, and the wire formats), even when no permission changes.
- [`docs/agent-notes/navigation-print-and-page-conventions.md`](docs/agent-notes/navigation-print-and-page-conventions.md): read when changing in-page `#hash` navigation, a page's Back behaviour, a filter-bar date range, or native print and "Export as PDF".
- [`docs/agent-notes/tables-lists-and-feature-flags.md`](docs/agent-notes/tables-lists-and-feature-flags.md): read when building or changing a table or list page, bulk actions or export on the Change requests and Incidents lists, or a `CSM_MIGRATION_*` runtime flag.
- [`docs/agent-notes/change-requests.md`](docs/agent-notes/change-requests.md): read when changing the change request form, tags, edit rules, customer decisions, proposed times, the Approval tab, or the lifecycle stepper.
- [`docs/agent-notes/cases-incidents-comments-attachments.md`](docs/agent-notes/cases-incidents-comments-attachments.md): read when changing create-form watch lists, ending an incident, the Problems list, attachments, comment body rendering, or the Generate chat.
- [`docs/agent-notes/admin-settings.md`](docs/agent-notes/admin-settings.md): read when changing a user profile (identity id, activate and deactivate), Rota Settings and Alert Settings for SME teams, Internal accounts, the Audit log, or Add deployed product.
- [`docs/agent-notes/dashboards.md`](docs/agent-notes/dashboards.md): read when changing My Dashboards (save, rename, share by link) or anything in `features/csm-dashboard` (widget wire shape, per-resourceType config, group-by charts).
