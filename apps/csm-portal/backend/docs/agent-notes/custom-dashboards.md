# Custom dashboards

Read when changing `/dashboards/generate`, `/dashboards/custom/*` or `/dashboards/shared/*`.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Custom dashboards (`/dashboards/generate`, `/dashboards/custom/*`, `/dashboards/shared/*`)

A saved dashboard is the definition the user saved, stored by entity-service as opaque text
(`custom_dashboard.definition`). Every read checks it again with `dashboard.ParseGenerated`, the check
it passed when it was saved (`GetCustomDashboard`, `GetSharedDashboard` in
`internal/handler/custom_dashboards.go`).

**Known limitation: saved definitions are not migrated.** When a widget type, field or rule changes so
that a saved definition no longer passes, the owner's and every recipient's view answer 422 (the
message asks the owner to generate it again), and the only repair is regenerating it. Drawing it
anyway could run queries the current rules refuse. A change that would break saved dashboards needs
its own plan: keep accepting the old form, or migrate the stored rows.

**A save of a served dashboard must store it unchanged.** The webapp's "Edit with AI" Save and its
Rename both PUT `/dashboards/custom/{id}` with the dashboard as `GET /dashboards/custom/{id}` served it
(a rename changes only `displayName`); `SaveCustomDashboard` turns that back into the file format with
`draftToDefinition` (widget ids renamed back, the injected `type` filters stripped). Saved dashboards are
live in production, so that round trip is what keeps a rename from changing anything but the name:
`TestDraftToDefinition_RoundTrip` pins it. A new served field, or a change to `widgetViews` /
`widgetTemplates` / `StripImpliedTypeFilters`, must keep that test passing, or every rename and edit
would rewrite the stored definition.

**Who can reach what** (pinned by `cmd/server/custom_dashboard_routes_test.go`): generating, saving,
deleting and sharing (`/dashboards/generate`, `/dashboards/custom/*`) are `PermWrite`, CS engineers and
admins. Reading what was shared with you (`/dashboards/shared*`) is `PermView`, like the system
dashboards, because the share picker offers every internal user and a team share reaches every member:
with `PermWrite` a view-only recipient would be handed a dashboard that answers 403. Opening one grants
no data: each widget calls its own search route with the viewer's permissions (time cards, incidents
and change requests keep theirs), so a widget outside the viewer's role fails on its own.

**A closest dashboard's note.** When a request cannot be built exactly, the catalogue (section 1) has the
model build the closest dashboard it can and add a top-level `note`, one sentence on what differs from the
request; it declines only when nothing close answers it. `splitGeneratedNote`
(`internal/handler/dashboard_generator_service.go`) takes the note off each candidate before
`ParseGenerated` and starts the chat `reply` with it. The note is never part of the dashboard, so the
draft, a save and a share never carry one, and `ParseGenerated` stays strict: a saved definition with a
`note` is refused like any unknown field. A note that is not a string or is over
`generatedNoteMaxChars` (500) makes that candidate invalid.

**Cases that moved to a state.** A case-family widget may filter on `stateEntered` (`in`, case states)
and `stateEnteredOn` (`gte` / `lte`, one date): the cases whose logged state history has a change to one of
those states in that window ("moved to Waiting on WSO2 today"), whatever their state now (entity-service's
`CLAUDE.md` has the search side). Case queries are otherwise passed through unchecked, so
`checkGeneratedStateEntered` (`internal/dashboard/generated_state_entered.go`) checks just these two at
generation, where the model can retry, rather than leaving a tile to fail on load: `in` with case states,
`gte` / `lte` with one date, a window only with a `stateEntered` in the widget (a slice's window may lean on
the widget's own `stateEntered`, as the webapp merges slices by field), a window of two plain dates or
instants that does not end before it starts (read as entity-service reads it: the last bound wins, a
date-only `lte` covers its day; a relative date is not compared), and neither in an `anyOf` branch. A
widget without them is not touched, so no saved dashboard changes. The catalogue (sections 5, 8 and 9)
teaches the model these widgets, and `TestParseGenerated_TheCatalogueStateEnteredExamplesAreValid` runs
every section 5 example that uses them through `ParseGenerated`. Deploy entity-service (which must accept
the fields) before the catalogue that teaches them.

**Time card totals widgets.** A time card widget may group on the server (`groupBy.field` `state`,
`user`, `project` or `day`, through `POST /time-cards/aggregate`, see "Time card totals" above), and only
a time card widget grouped by a field may set `groupBy.measure`: `count` (the default) or `hours`. The
registry refuses a measure anywhere else, so no other widget's groupBy changes meaning. A `day` grouping
needs `query.startDate` and `query.endDate`, at most 31 days, both counted (`checkDayWindow` in
`internal/dashboard/generated_resources.go`). Because every read checks a saved dashboard again, a window
of two relative dates must hold on **every** day, not just the day it was saved: `checkDayWindow`
resolves the pair on each day of 2024-2027 (`relativeDate` mirrors the webapp's resolver). So
`__daysAgo:30__`..`__today__` and last month (`__startOfMonth:-1__`..`__endOfMonth:-1__`) pass, while
"this quarter so far" is refused: it is short at a quarter's start and too long by its end. (The
catalogue teaches "last N days" on any time card widget as `__daysAgo:<N-1>__`..`__today__`, exactly N
days, so `__daysAgo:30__` is only the validator's upper bound; cases keep `__daysAgo:N__`.) A plain date
paired with a relative one is refused outright, because that window grows by a day every day.
`TestDraftToDefinition_KeepsTimeCardMeasure` pins the measure through a rename. Time card widgets
could not group before this, so no saved dashboard changes. The AI integration service's catalogue
(section 5a) teaches the model these widgets, and
`TestParseGenerated_TheCatalogueTimeCardTotalsExamplesAreValid` runs every grouped time card example
there through `ParseGenerated`, so the catalogue cannot teach a widget the save would refuse.

**Time cards by team.** A generated time card widget may hold `query.teamIds`: 1 to 20 team keys or names
(`valuesTeamNames`), or `["__current_team__"]`, the cards of those teams' current members. `groupBy.field`
`team` (one bar per team) needs the widget's own `query.teamIds`. Right after generation `WithDashboardTeams`
(`resolveTimeCardTeams` in `internal/handler/dashboard_teams.go`) swaps each key or name for the team's
group id (a CRE team's CRE group id, an SRE team's SRE group id), which is the Team Schedule's team id
that entity-service's `teamIds` matches; a group id already there is kept and `__current_team__` is left
for the webapp. An unknown team, or a team with no group configured, is an `errDashboardTeam` (422 with
the reason), as for a case's team filter. Only the generator checks these keys, so no saved dashboard
changes.

**Projects by team and by onboarding owner.** A generated project widget may hold `query.onboardingOwnerTeamIds`
(team keys or names, resolved to group ids by `WithDashboardTeams` exactly like a time card's `teamIds`: entity-service
matches the owner through `team_member`) and may group on the server (`groupBy.field` `onboardingOwner`,
`onboardingStatus` or `region`, through `POST /projects/aggregate`). Unlike time cards, `__current_team__` is refused
there (`errDashboardTeam`): it resolves only on a team-based dashboard with a team picker, and on a personal
dashboard it would quietly count nothing, so the model is taught to name the team.

**Projects by licence download and usage.** A generated project widget may hold `licenseDownloaded` and
`usagePublished` (JSON booleans), `licenseDownloadedFrom` / `To` and `usagePublishedFrom` / `To` (a date or a
relative date, UTC days; "the last 30 days" is `__daysAgo:29__` to `__today__`, both ends count) and `usageSource`
(`API_CALL` or `FILE_UPLOAD`), and may group on the server by `licenseDownloaded` or `usagePublished` (up to two
groups, yes and no, on a pie or bar; a usage grouping's window and source define the groups, they do not narrow the
projects). They are forwarded as they are to `POST /projects/search` and `/projects/aggregate`, which answer them
for internal callers only (entity-service's `CLAUDE.md` has the semantics: usage is matched by the node's project
key, a window or source alone reads as "has usage there", `usagePublished` false as "none there").
`projectConsumptionConflict` (`internal/dashboard/generated_resources.go`) refuses, for generated widgets **and**
file-loaded definitions (`validateWidgets`), what entity-service answers 400 or would count differently from what
was asked: `"licenseDownloaded": false` beside a download window (the effective flag, a slice's winning over the
widget's, as the webapp merges them), and a grouping beside the filters it already splits the projects by
(`licenseDownloaded` takes no `licenseDownloaded` or download window, `usagePublished` no `usagePublished`; the
usage window and source stay). The widgets count **projects**, never usage amounts, so "how much usage" is not
expressible. Deploy entity-service (which must accept the fields) before this backend, and this backend before
the catalogue that teaches them. `generated_project_consumption_test.go` pins the rules, and the catalogue's
section 5c examples run through `ParseGenerated`.

**Line widgets: `series`.** A `line` widget may set `series` to `["opened"]` or `["closed"]` to draw only
that line ("new cases per day", "cases closed per day", or an Edit with AI request such as "remove the closed
line"); without it both lines are drawn. `validateLineSeries` (`internal/dashboard/registry.go`) refuses an
empty list (leave the field out for both), an unknown or repeated value, and `series` on any other shape.
Every line widget saved or served before the field has none, so none of them changes. The view and the draft
carry it (`widgetViews` / `widgetTemplates`), so a rename or an edit keeps it:
`TestDraftToDefinition_KeepsLineSeries`, and the round trip fixture has a line widget with `series`. The
catalogue (sections 4, 8 and 9) teaches the model when to set it. Deploy this backend before the AI service
whose catalogue teaches it: an older backend refuses `series` as an unknown field, so those prompts would fail.

**Line widgets: a fixed window.** Instead of `days` (the trailing window ending today), a `line` widget may
set `startDate` / `endDate` (both inclusive) and `bucket` (`day`, the default, `week` or `month`), so a past
period such as "cases per day in December 2025" or "per month in 2025" can be a line; the frontend passes
them to `POST /cases/volume-trend`, which this backend forwards as is (entity-service's `CLAUDE.md` has the
endpoint's side). `validateLineWindow` (`internal/dashboard/registry.go`) refuses them on any other shape,
`days` with them, one date without the other, a `bucket` without dates or unknown, and a window over the
bucket's limit (90 days / 54 weeks / 24 months, mirroring entity-service's; a whole year by week is 54
weeks in a leap year that starts on a Sunday, such as 2040). The dates are two plain `YYYY-MM-DD` dates or
two relative dates, never one of each (that window grows daily); two relative dates must stay within the
limit on every day, because a saved dashboard is checked again on every read (`__startOfYear:0__` to
`__today__` by day is refused, by month it passes). That is checked exactly, on every day of one 400-year
Gregorian cycle (the calendar, weekdays included, repeats every 400 years), once per window and kept
(`relativeLinePoints`): sampling a few years missed windows that are too long only in rare years. Every line widget saved before these fields has none, so none of them changes. The view
and the draft carry them: `TestDraftToDefinition_KeepsLineWindow`. Deploy order: entity-service (which
must accept the fields first), then this backend, then the webapp, then the AI service (its catalogue). An older
entity-service ignores `startDate` / `endDate` / `bucket` and answers its trailing 30 days without an
error, so `CaseHandler.VolumeTrend` refuses (502) a fixed window answered without its echo
(`windowEchoed`) rather than show it as the window. Rolling this backend back once dashboards with `series`
or a window are saved makes those dashboards fail to open (an older `ParseGenerated` refuses fields it does
not know, a 422 on every read) until it is deployed again.

**Line widgets: `chart`.** A `line` widget may set `chart: "bar"` to draw the same points as bars ("cases
opened per month this year as a bar chart"): the same `POST /cases/volume-trend` data, `days` or window and
`series`, one request, and a relative window keeps moving with the date (which month slices on a `bar`
widget could not do: no token names "January of this year"). `"line"` or no `chart` draws lines, so no line
widget saved before the field changes. The registry refuses an unknown value and `chart` on any other shape.
The view and the draft carry it (`widgetViews` / `widgetTemplates`): `TestDraftToDefinition_KeepsLineWindow`.
Deploy this backend before the catalogue that teaches it, as for `series`.

**PLG widgets.** A widget's `resourceType` may be `plg_organization` (`POST /plg/organizations/search`)
or `plg_registration` (`POST /plg/registrations/search`, one row per organisation and product). Both
take the PLG searches' flat filters, and a generated one only those a prompt can name
(`generatedResourceRules` in `internal/dashboard/generated_resources.go`): `productCodes`,
`lifecycleStages`, `subscriptionTiers` (exact-case values from `plg/domain` and the products seeded in
`plg_product`), `registeredFrom` / `registeredTo` (a date or a relative date token), `unowned` (a JSON
boolean), `ownerIds` **only** as `["__current_user__"]` ("my PLG organisations": the webapp resolves it to
the viewer's user id, which is what an owner is), `ownerEmails` (another person's organisations: 1 to 20
email addresses, each with text on both sides of an `@` and at most 254 characters, never with `unowned`,
in one query or a widget's and a slice's together; the catalogue uses only addresses the request gives
and declines a name without one, as for a case's `createdBy`), `countryNames` (1 to 20 names as written, each 1 to 100
characters) and `countryUnknown` (a JSON boolean, never with `countryNames`, in one query or a widget's
and a slice's together), the playbook answer filter `playbookTask` (one task code) with `playbookAnswers`
(1 to 20 option codes) or `playbookUnanswered` (a JSON boolean; each needs `playbookTask` in the query or
the slice's, and the two never come together) and, on registrations only, `unacknowledgedOnly`. Never
another owner id or free text. Shapes: `count`; `list` (an organisation list sorts by `name` or `registeredOn`, a registration
list has one order and takes no `sortBy`); `pie` / `bar` with `slices` (each slice's query held to the
same filters) or `groupBy` on the server, organisations by `owner` or `country`
(`POST /plg/organizations/aggregate`) and registrations by `country` or `playbookAnswer` (with
`playbookTask` in the widget's query; `POST /plg/registrations/aggregate`; a registration is counted in
each answer it holds, a checklist's every ticked option and every answer its runs of several playbooks
asking the same task gave, so the groups can add up to more than the registrations, while each group
still matches its own click-through), on a pie or bar only; and, on registrations only, `line` (`POST /plg/registrations/volume-trend`: one
line, "Registered", with the case line's `days` or fixed window and `chart`, never `series`; the
registry allows a line on `case` or `plg_registration`). The three routes are `PermUsePlg` passthroughs in
`internal/plg` that check the filters as the searches do and leave the grouping, `maxGroups` and the
window to entity-service, whose 400 message comes back as it is (`trend_aggregate_wiring_test.go`).
`generated_plg_test.go` pins the generator's rules. The playbook codes are checked against the live
playbooks, not by `ParseGenerated`: `handler.WithPlaybooks` (`dashboard_playbook_answers.go`) makes the
service generator read every PLG playbook on each message (`plg.NewPlaybookLister`, PLG's own
entity-service configuration, which `cmd/server/main.go` shares with `plg.Mount`), send the AI service
`playbookAnswers` (`playbookAnswerFields`: the active playbooks' active, non-bookend single choice and
checklist tasks with options, one per code, sorted, table characters cleaned, a name or label cut at 100
characters and a code over 100 left out, so an admin's wording cannot grow the prompt, at most the AI service's
200 codes of 100 answers each; left out when none), and
refuse a dashboard naming a task or an answer they do not have (`errDashboardPlaybook`: 422,
`generate_playbook`, the reason and the known codes). A slice is checked as the webapp runs it, merged
over its widget key by key: a slice that names its own `playbookTask` but no answers runs with the
widget's `playbookAnswers`, so those are checked against the slice's task (an answer of another task
would count nothing). When the playbooks cannot be read, none are sent
and any playbook answer filter is refused. **Deploy the AI integration service first**: it refuses a
request field it does not know. The AI integration service's catalogue (section 5e)
teaches the model these widgets, and `TestParseGenerated_TheCataloguePlgExamplesAreValid` runs its
examples through `ParseGenerated`. **Access:** the PLG routes need `PermUsePlg` (CS engineer and admin),
narrower than `PermView`. Every role that can generate or save a dashboard (`PermWrite`) also holds it
(`TestAccessGuard_DashboardWritersCanReadPlg`), so the author can always see what they built; a
recipient of a shared dashboard without PLG access gets a 403 on those widgets alone, and the webapp's
tile says so. PLG widgets are new resource types, so no saved dashboard changes.

**Sharing by link** (entity-service's `CLAUDE.md`, "Saved custom dashboards: sharing by link", has the
rules). The owner's routes `GET` / `PUT` / `DELETE /dashboards/custom/{id}/link` are `PermWrite` like
the other share routes; `POST /dashboards/shared/link` (`OpenDashboardLink`) is `PermView`, for the same
reason as the Shared list: anyone internal with the link may view. The link id is a bearer secret:
it comes in the body (`{linkId}`), never the path, is checked against `uuidRe` before any upstream call
(a 400 with `errMsgDashboardLinkInvalid`, "copied in full"), lower-cased and passed on, and is never
logged or quoted back. An upstream 404 (the link is off, unknown, or the caller is not internal staff:
entity-service does not tell them apart) gets its own readable message (`errMsgDashboardLinkNotFound`);
everything else goes through `mapUpstreamErrorGeneric`. `sharedViaLink` on both Shared responses says
the caller has the dashboard only through its link. The routes are in
`cmd/server/custom_dashboard_routes_test.go`'s must-exist list.

**Why a dashboard cannot be generated.** A 422 carries a reason the webapp shows under its lead line.
The model's own sentence (`{"error": ...}`, catalogue section 1: why, and what to ask instead) goes through
`declineMessage` (`dashboard_generate_errors.go`): control characters dropped, whitespace collapsed, cut at
`maxDeclineRunes` (300) on a word with "…", and `errMsgGenerateRefused` when nothing is left. The name
resolvers below give their own reasons.

**Names in a generated case filter become what the case search matches.** The model only knows what the
user wrote, so wrappers around the generator (`cmd/server/main.go`, in this order) resolve it once, right
after generation; from then on the dashboard holds what the search matches, so the reply, Save, a share
and every read need nothing more:

- `WithDashboardTeams`: a `creTeam` / `sreTeam` key or name becomes the team's group id.
- `WithDashboardProducts` (`dashboard_products.go`): each `product` value (`in` or `notIn`) becomes the
  product's catalog name ("API Manager" -> "WSO2 API Manager": the search matches it exactly), and a
  `productVersion` value becomes that product's recorded versions ("4.3" every 4.3.x, "4.x" every 4.*).
- `WithDashboardProjects` / `WithDashboardAccounts` (`dashboard_projects.go`, `dashboard_accounts.go`,
  one shared `namedResolver` in `dashboard_named_filters.go`): a `project` (key or name) or `account`
  (name or account number) filter becomes `projectId` / `accountId` with the same op, on the record's
  id, so a renamed project still matches. An exact key / number wins, then one exact name, then the only
  match of the caller's own search (`/projects/search`, `/accounts/search`, scoped to what they may see).
  The search is read page by page, up to `namedSearchPages` (10 pages of 50): a key is taken as soon as
  it is seen, but one exact name only once every page has been read, since another record of that name
  (or the key) may be on a later page; a name matching more than those pages hold is "matches several".
- `WithDashboardRegions` (`dashboard_regions.go`): a `region` filter stays `region` (entity-service
  matches it trimmed and lower-cased), but each value is checked against the regions of the caller's
  cases, read once per dashboard with `/cases/aggregate {groupBy: region}` and only when a region filter
  is present, and becomes that region's label ("apac" -> "APAC"), duplicates dropped. A region no case's
  account has is a 422 (`generate_region`) listing the regions there are; a failed read is a 502
  (`generate_region_lookup`).

A value that names nothing, or several, is a 422 (`generate_product`, `generate_project`,
`generate_account`) naming the candidates, e.g. `"quartz labs" matches several projects (Quartz Labs
(QRTZ-PROJ1), Quartz Labs (QRTZ-PROJ2)); name the one you mean.`; a search that fails is a 502 (`_lookup`).
The 422 is logged as which filter it was only, never its reason: that names what the user typed and the
records it matched, such as a customer's name. Never
dropped: a `notIn` that left out nothing would count every product or project under a title that says
otherwise. `ParseGenerated` checks the shapes first (`generated_product_version.go`,
`generated_project.go`): `product`, `project`, `account` and `region` are `in` or `notIn` with names,
the last three never in an `anyOf` branch; `productVersion` is `in`, never in an `anyOf` branch, and needs exactly one
product kept (`in`) in the same search (a slice's product filter of any op replaces its widget's, as the
webapp merges a slice by field); a grouping by `productVersion` needs it in the widget's own query.
`TestParseGenerated_TheCatalogue{Product,ProductVersion,Project,Region}ExamplesAreValid` run the catalogue's
section 7 examples through the same check. An edit sends the resolved ids back to the model; the
catalogue tells it to keep `projectId` / `accountId` filters as they are. Nothing saved before these
filters had them, so no saved dashboard changes. Deploy entity-service first (product `notIn`,
`productVersion`, `region`, grouping by `project`, `productVersion` and `region`), then this backend,
then the AI service.

**What one user can spend on model calls.** Every `POST /dashboards/generate` that passes the prompt
checks counts against the caller's `handler.GenerateRateLimiter` (keyed by the token's user id):
`DASHBOARD_GENERATE_LIMIT_PER_MINUTE` (default 10) in any minute and `DASHBOARD_GENERATE_LIMIT_PER_DAY`
(default 100) in any 24 hours, else 429 with `Retry-After` before the generator is asked. The counts are
in memory, so per backend instance and reset on restart: a cost guard, not an exact quota. The draft is
capped too: over `generateDraftMaxBytes` (64 KiB, the size entity-service allows a saved definition) as a
definition is a 413 before any call, and csm-ai-integration-service refuses the same with a 400, so one
call sends the model at most the catalogue, a 2,000-character prompt and a 64 KiB draft.
