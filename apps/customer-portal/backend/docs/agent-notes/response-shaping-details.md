# Response shaping details: instances, project metadata and stats, DTO cases

Read when adding or changing a DTO mapper, request translation in the DTO layer, the instances fan-out, or project metadata and stats.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Instances — fan-out, not passed through

`POST /projects/{id}/instances/*`, `/deployments/{id}/instances/*`, and
`/deployments/products/{id}/instances/*` (15 routes total) all read from just 5 entity-service
endpoints (`SearchInstances`, `SearchInstanceMetrics`, `SearchInstanceUsage`,
`SearchInstanceMetricsStats`, `SearchInstanceUsageStats`). Each is fanned out into three
differently-scoped views (project/deployment/deployed-product) rather than exposed as one generic
filterable endpoint, and `internal/handler/instances.go` implements that fan-out. Each of the 5
unexported `search*` methods on `InstanceHandler` takes an `instanceIDFilters` struct (exactly one
of `projectIDs`/`deploymentIDs`/`deployedProductIDs` non-empty by construction — never
client-controlled, always derived from which of the 3 public wrapper methods was called) and the
3 exported wrapper methods per metric type just supply that struct plus the path param. When adding
a 6th instance metric type from a future entity-service endpoint, follow this same shape rather
than inventing a new fan-out mechanism.

**The project-scoped routes check project access; the other two scopes do not.** `projectScope`
alone sets `instanceIDFilters.accessProjectID`, and every shared `search*` method calls
`h.requireProjectAccess` (one `entity.GetProject`, result discarded — the license route's pattern)
right after the UUID check; a refusal from entity-service is mapped straight through as 403/404. The
deployment-/deployed-product-scoped routes leave `accessProjectID` empty and are scoped by
entity-service itself. When adding a 6th metric type, keep the check in the new shared method.
(Covered by `instances_authz_test.go`.)

**One deliberate asymmetry, by design, not "fixed":** `InstanceMetricsStatsRequest`'s `DataSource`
field is never forwarded to entity-service in `searchInstanceMetricsStats` (all 3 scopes), even
though the request type carries it, while the sibling `.../instances/stats/usages/search` family
(`searchInstanceUsageStats`) does forward it. This asymmetry is intentional, not a bug — see the
doc comment above `searchInstanceMetricsStats` before "fixing" it.

## Project metadata and stats — reshaped, not passed through

`GET /projects/{id}/filters`, `/features`, `/stats`, `/stats/cases`, `/stats/conversations`,
`/stats/support`, `/stats/time-cards`, and `/stats/change-requests` all read from seven
entity-service endpoints (`GetProjectMetadata`, `GetProjectCaseStats`,
`GetProjectConversationStats`, `GetProjectDeploymentStats`, `GetProjectStats`,
`GetProjectTimeCardStats`, and `GetProjectChangeRequestStats`). A handful of raw entity-service
responses are fanned out into eight differently-shaped, purpose-built views rather than exposed
1:1, and `internal/dto/project_stats.go` implements that fan-out:

- **`/filters` and `/features` both call `GetProjectMetadata`** — there is no `GET /projects/{id}/metadata`
  passthrough endpoint in this backend at all; the metadata response is only ever exposed split into
  these two narrower views. `ChoiceListItem`/`ReferenceTableItem` (entity-service's two "list of
  valid options" shapes) both collapse into one `dto.ReferenceItem{id, label, count?}` for the
  frontend. `/filters`' `changeRequestStates` additionally drops the three internal ServiceNow workflow
  state IDs (`dto.restrictedChangeRequestStateIDs`: New `-5`, Assess `-4`, Authorize `-3`) that
  were never meant to be a customer-facing filter option -- by their ServiceNow numeric id, so
  only where the data source is ServiceNow. On Postgres the same states arrive as raw enum
  labels, where only New and Assess are dropped and Authorize is kept (a designated change
  request waits there after the customer proposed a new time).
- **`/stats` and `/stats/support` are composite, graceful-degradation endpoints** — each combines
  multiple independent entity-service calls (`/stats` combines case/conversation/deployment/activity
  stats; `/stats/support` combines case/conversation stats) and returns `200` even if every one of
  them fails, simply omitting that source's fields from the response (`dto.BuildProjectDashboardStats`/
  `dto.BuildProjectSupportStats` take `*entity.XxxResponse`, nil meaning "this source failed to
  load"). It logs each failure and moves on rather than failing the whole request. `/stats/cases`,
  `/stats/conversations`, `/stats/time-cards`, and `/stats/change-requests`, by contrast, are **not**
  graceful — each is a single entity-service call and a failure there is a hard failure
  (`mapUpstreamError`), verified individually per endpoint rather than assumed from the composite
  endpoints' pattern.
- **State-ID-based derived counts are hardcoded, not configurable.** `dto.caseStateIDOpen` and the
  `conversationStateID*` constants pick specific counts out of a state-count breakdown (e.g. "how
  many cases are in the *open* state") using this deployment's default ServiceNow state IDs. If
  cs-tools' ServiceNow instance uses different state IDs for these, these constants need to become
  configurable here too — they are not currently.
  The breakdown a lookup reads is normalised to those ids first: on the Postgres data source
  entity-service sends the raw enum label as the id (`{"id":"ACTIVE"}`), so `MapConversationStats`
  runs `normalizeConversationStateChoices` before `countForState`, as `MapProjectCaseStats` does for
  case states. Without it Support's Active Chats / Resolved via Chat cards were absent (0) while the
  lists behind them, which filter on the same numeric state keys, held hundreds of conversations
  (digiops-cs#3390). Active Chats is the Active state alone (ServiceNow's meaning, and what its list
  shows), not entity-service's `activeCount` (Open + Active), which `GET /projects/{id}/stats` still passes through.
  Resolved via Chat (Last 30d) is entity-service's `resolvedPastThirtyDays` (Resolved and updated in the past 30
  days; a pointer, so an older entity-service or the ServiceNow data source, which send none, fall back to the
  Resolved entry of the breakdown). Its list sends `filters.startUpdatedDate` (RFC 3339; anything else is a 400,
  `ErrInvalidConversationDate`) on `POST /projects/{id}/conversations/search`, forwarded to entity-service.

## Further DTO rules and worked cases (continues the "Response shaping" section kept in `CLAUDE.md`)

**Shape normalization is a second job of the DTO layer.** Unlike projects and cases,
entity-service's account endpoints (`GET /accounts/{id}`, `POST /accounts/search`) have structs
that carry both the PostgreSQL shape and the earlier ServiceNow-era one — see
`internal/entity/types.go`'s `AccountDetail`/`AccountSummary` comments for how the two shapes are
unioned into one Go struct (their JSON keys never collide) and `internal/dto/account.go` for how
the DTO mapper picks whichever fields entity-service populated (e.g. `Tier` prefers entity-service's
`tier`, falling back to `classification`) to produce one consistent contract for the frontend. This is
a genuine advantage of the DTO-mapping convention over raw passthrough — `apps/csm-portal/backend`
has to model this as an OpenAPI `oneOf` in its spec and pass the ambiguity on to the frontend;
here, it's resolved once in the mapper. Also deliberately excluded from account DTOs: `ArrToday`
(annual recurring revenue — WSO2-internal financial data, never expose to the customer) and `Pod`
(WSO2-internal account routing). `POST /products/search` and `POST /products/{id}/versions/search`
(`internal/entity/types.go`'s `ProductView`/`ProductVersionView`) use the exact same superset-struct
technique — e.g. `ProductVersionView.ReleaseDate` is typed `*string` even though the Postgres shape
is `time.Time` and the ServiceNow shape is a plain string, because a Go `*string` field decodes a
JSON string value regardless of which the source type actually was.

**When the frontend's contract expects a thinner shape than entity-service's own struct, match the
frontend's contract, not entity-service.** `POST /projects/{id}/time-cards/search`'s `dto.TimeCardSummary`
excludes entity-service's per-category time breakdowns (`timeAnalyzing`, `timeSettingUp`, etc.),
`issueComplexity`, `workLogComment`, `rejectionReason`, and the eligible-approvers list — not
because any of them are individually dangerous, but because the frontend's existing contract never
exposed them either. When porting an endpoint, read the frontend's existing response shape for the
equivalent feature, not just the request/response pair on `cs-tools/entity-service` — that shape is
itself a design decision about what a customer should see, and entity-service's superset shouldn't
leak through it by default.

**The DTO layer's job isn't only response trimming — it also absorbs entity-service's own request
contract changes, so the frontend never has to know they happened.**
`POST /projects/{id}/cases/search` is the example: entity-service redesigned its case-search
filters from named fields into a generic predicate array (`filters: [{field, op, values}]`,
`internal/entity/types.go`'s `CaseFieldFilter`) and now rejects any request using the old shape
outright (`decodeRequest`'s `DisallowUnknownFields`). The frontend was never updated — it still
sends the *old Ballerina backend's* named-field shape (`statusIds`, `severityIds`, `issueIds`,
`caseTypes`, `engagementTypeKeys`, date-range fields — see `CaseSearchFilters` in
`apps/customer-portal/webapp/src/features/support/types/cases.ts`, the one shared type every
case-search call site imports), not entity-service's own vocabulary — so
`dto.CaseSearchRequest`/`CaseSearchFilters` mirror *that* shape as this backend's own stable
contract, frozen at whatever the frontend already sends, and `dto.BuildEntitySearchCasesRequest` is
the only place that builds an `entity.CaseFieldFilter` array, translating each portal filter field
into the "field in/eq/gte/lte values" entry entity-service's `case_filters.go` expects (see that
file for the authoritative field/op table if entity-service adds a new filter). `CreatedByMe`
becomes a `createdBy`+`eq` filter carrying the literal string `"__current_user_email__"` — this must
match entity-service's own `currentUserFilterPlaceholder` constant exactly, not just be "some
sentinel". If entity-service ever changes another request contract this way, the fix is the same
shape: keep the portal-facing dto type frozen at whatever the frontend already sends, and write a
`BuildEntityXRequest` translator rather than pushing the new shape onto the frontend or, worse,
decoding the incoming request directly into an `internal/entity` type (which is how this bug
happened in the first place — there was no dto/entity separation on the request side for this one
endpoint, unlike every response, which already goes through `dto.Map*`).

**Some fields need a second translation layer on top of the dto/entity split: ServiceNow/Choreo
numeric choice-list ids ⇄ entity-service's string enums.** The frontend was built against the old
Ballerina backend, which forwarded these raw numeric choice-list keys (case status/severity/
issue-type/engagement-type, call-request state, change-request state/impact, conversation state,
deployment type, product-vulnerability severity) directly — it still sends and expects those exact
numbers today, even though `cs-tools/entity-service`'s own contract is plain lowercase-snake-case
string enums (or, for conversation state, an upper-snake-case one). Six files hold this backend's
own copies of the numeric-id↔enum tables, one pair of directions each:
`internal/dto/case_enum_mapping.go` (mirrors `snStateIDMap`/`snSeverityIDMap`/`snIssueTypeIDMap`/
`snEngagementTypeIDMap` in `internal/service/sn_case_service.go`),
`internal/dto/call_request_enum_mapping.go` (mirrors `callRequestKeyToState` in
`sn_call_request_service.go`), `internal/dto/change_request_enum_mapping.go` (mirrors
`snCRStateIDMap`/`snCRImpactIDMap` in `sn_change_request_service.go`),
`internal/dto/conversation_enum_mapping.go` (mirrors `snConversationStateKeyMap` in
`sn_conversation_service.go`), `internal/dto/deployment_enum_mapping.go` (mirrors
`deploymentTypeToKey` in `sn_deployment_service.go`), and
`internal/dto/product_vulnerability_enum_mapping.go` (mirrors `vulnerabilityPriorityToSeverityID`
in `sn_product_vulnerability_service.go`). These ids are each service's own stable upstream
configuration, not something entity-service computes, so duplicating them is safe, but if
entity-service's copies ever change, update the matching file here too. Two directions:
- **Request → entity-service**: the frontend's numeric filter ids (`statusIds`, `severityIds`,
  `issueIds`, `engagementTypeKeys`, `stateKeys`) translate via an id→enum map
  (`caseIDsToEnums`/`callRequestStateKeyToEnum`) before reaching `BuildEntityXRequest`; an
  unrecognized id is silently dropped (search) or produces an empty enum that entity-service's own
  validation then rejects with 400 (update) — never forwarded to entity-service as a raw number,
  which would always 400 anyway (entity-service only accepts its own enum vocabulary).
- **Response → frontend**: entity-service's plain-string enum-valued fields (case search's `state`/
  `severity`/`issueType`/`engagementType`, already ServiceNow's raw display *label* text for the
  ServiceNow-backed search path, not a normalized enum — see `SearchCaseView`'s doc comment) become
  `{id, label}` (`IDLabelRef`) via a label-parsing helper per field (`caseStatusRef`,
  `caseSeverityRef`, etc.) that mirrors entity-service's own label-parsing functions
  (`snCaseStateMap`, `snSeverityLabelMap`, `snIssueTypeToEnum`) closely enough to resolve the same
  id, falling back to a label-only ref (empty id) for a label neither table recognizes rather than
  dropping the field.

If a future endpoint has this same problem (frontend still expects a legacy numeric id/label pair
entity-service no longer speaks), follow this same two-file, two-direction pattern rather than
inventing a new one per endpoint.

**Work In Progress and Waiting On WSO2 are one state to customers, "In Progress".** Customers act on
Awaiting Info; the split between the other two only says the case is with the support team. The
merge is display-only and lives in this backend (`isInProgressFamily` and friends in
`case_enum_mapping.go`): entity-service, the database and every internal view keep the real states.
What it covers, so a new endpoint that surfaces a case state should go through the same helpers:
`caseStatusRef` (id `10`, label `In Progress`), `normalizeCaseStateChoices` (filter lists and
`stateCount`, counts added), `expandInProgressStateIDs` (a filter on `10` also matches
`waiting_on_wso2` cases, otherwise they would vanish from results) and the activity feed
(`MapSearchCaseActivities` rewrites state changes to the merged label and drops a move between the
two, which shows the customer nothing), and global search (`globalSearchCaseState` in `global.go`:
`POST /search` feeds the Project Hub's case lists, search and export, and passed the state through
as entity-service sent it until it was added here). `PATCH /cases/{id}` still accepts `1003`, because the
"Wait on WSO2" and "Reject Solution" actions send it directly now that it is not in the state list.
Not covered: emails to customers still carry the real status text.

**Project scoping via a `{id}` path parameter is the source of truth — never a client-settable body
field, even when entity-service's own request struct has one.**
`POST /projects/{id}/cases/search` and `POST /projects/{id}/deployments/search` both scope every
search to the one project in the URL: `dto.CaseSearchFilters` has no `projectIds` field at all (the
frontend has never sent one), and `dto.BuildEntitySearchCasesRequest(projectID, req)` always adds a
`projectId`+`in` filter carrying that path value. `entity.SearchDeploymentsRequest` does still have
a `ProjectIDs` field (it mirrors entity-service's own struct 1:1, per the no-DTO-layer exception for
this endpoint — see "Response shaping" below), but the handler forcibly overwrites it with the path
value right after decoding, the same way `AIChatHandler.SearchConversations` already does for
`entity.SearchConversationsRequest.Filters.ProjectIDs`. Letting the body set project scope
independently of the path would both be a needless IDOR surface and risk the same
unsatisfiable-AND-filter bug `CreatedBy`/`CreatedByMe` had if the two values ever disagreed.

**`json.RawMessage` on a request field usually means "preserve three states," not "skip validation."**
`entity.UpdateDeployedProductRequest.Description` is `json.RawMessage` specifically so entity-service
can distinguish "field absent" (omit), `"description": null` (clear the value), and
`"description": "value"` (set it) — a plain `*string` can't represent "absent vs. explicitly null."
When a portal request decodes straight into a struct with such a field (no restricted DTO needed
here, since Cores/TPS/Description/Active are all customer-appropriate), the raw bytes the client
sent pass through unchanged and this three-state semantic is preserved automatically — don't
"simplify" the field to `*string` when porting a similar endpoint.

Request bodies are usually the exception: incoming search/filter/create payloads are decoded
directly into the entity package's request structs (e.g. `entity.SearchProjectsRequest`,
`entity.CreateCaseRequest`) with no separate DTO layer, since those shapes are already what the
frontend needs to send and every field is customer-appropriate — there is nothing to hide.

**But when entity-service's request contract mixes customer-safe fields with internal-only ones,
build a restricted portal request DTO too.** `entity.UpdateCaseRequest` (`PATCH /cases/{id}`) is
the example: it has 18 optional fields, but `workState`, `assigneeEmail`, `parentId`/
`relatedCaseId`/`deploymentId`/`deployedProductId` (case relinking), `autocloseHoldUntil`, and the
`fixEta`/`bestCaseFixEta`/`mostLikelyFixEta`/`worstCaseFixEta` quartet are internal WSO2 support
operations, not things a customer should be able to set on their own case. `dto.UpdateCaseRequest`
(`internal/dto/case.go`) exposes only the customer-safe subset (state, severity, subject,
description, watchList, resolutionCode, cause, closeNotes), and
`dto.BuildEntityUpdateCaseRequest(id, req)` builds the full entity-service request from it, leaving
every excluded field zero/nil — so even if a client sends `{"workState": "ongoing"}`, it's silently
dropped (the portal struct has no such field) rather than forwarded.

**`PATCH /cases/{id}` edits the watch list by delta (`addWatchers` / `removeWatchers`, emails), not by replacing it.**
`watchList` replaces the whole stored list, so a page loaded before a colleague added a watcher
overwrote it on save, and it can never be empty (so the last watcher could not be removed).
`PatchCase` resolves each delta list's emails to user ids the same way as `watchList`
(`resolveWatchListUserIDs`), forwards only the resolved delta, and entity-service applies it against
the list stored at that moment. One of the three primary fields (`stateKey`, `watchList`, the delta
pair) per request; a delta whose emails all fail to resolve is a 400, a remove-only request is valid,
and unresolved emails are dropped with a count in the log, never the address. The webapp sends only
what the user changed (`diffWatchList`). Postgres data source only upstream.

**`PATCH /cases/{id}`'s `stateKey` carries no transition-legality check in this backend, on
purpose.** An earlier version of this handler carried its own copy of the legacy ServiceNow
scoped-app's `ALLOWED_STATE_TRANSITIONS` table (which from→to state moves a customer may make), the
same way `apps/csm-portal/backend`'s own `state.go` ports the agent-facing
`SUPERUSER_STATE_TRANSITIONS` table. That copy was removed once entity-service grew its own,
authoritative enforcement of both legacy tables (see entity-service's own CLAUDE.md, "Case
state-transition legality") — entity-service now rejects an illegal move with 400 regardless of
which BFF forwarded the request, so duplicating the table here would only risk drifting out of sync
with the real rule. `PatchCase` just forwards `stateKey` (translated to entity-service's domain enum
via `dto.BuildEntityUpdateCaseRequest`) and relays whatever response entity-service gives back,
including its refusal. If a future endpoint here needs to know a case's own legal next states ahead
of calling entity-service (e.g. to render which actions a customer may take), read entity-service's
own `case_state_transitions.go` rather than reintroducing a local copy.

The same pattern applies to `POST /cases/{id}/comments`: entity-service accepts `type: work_note|comment|activity`, but
`dto.BuildEntityCreateCaseCommentRequest` always forces `type: comment`, regardless of what the
client sends — a customer should never be able to create an internal work-note or system-activity
entry. When you add a write endpoint, check the entity-service request struct for fields that read
as "internal support operation" rather than "customer self-service action" before deciding whether
to pass it through directly or build a restricted DTO.

Two more examples, both in this same "restrict, don't mirror" category:
- `PATCH /change-requests/{id}` (`dto.ChangeRequestUpdateRequest`) excludes case/project/deployment
  relinking and `assignedEngineerId`/`assignedTeamId` (support assignment) for the same reasons as
  case updates, plus `state` specifically — state transitions go through the dedicated
  `isCustomerApproved`/`isCustomerReviewed`/`requestApproval` fields (which *are* exposed, since
  they're literally the customer's own approval actions) rather than letting the customer set an
  arbitrary ServiceNow workflow state directly.
- `PATCH /cases/{caseId}/call-requests/{id}` (`dto.CallRequestUpdateRequest`) excludes `meetingDate`/`assignee`/
  `notes`/`plan`/`attendees`/`actionItems`/`actualDurationMin` — entity-service's own doc comment
  labels these "agent-side fields, set when an engineer schedules or concludes the call." They're
  still exposed on the *read* side (`dto.CallRequestSummary`) since the customer should be able to
  see the outcome of their own call, just not set it themselves.
- `POST /comments` / `POST /comments/search` (generic comments — distinct from `POST /cases/{id}/comments`,
  these attach to any reference entity: case, conversation, change_request, deployment, incident)
  restrict in *both* directions: `dto.BuildEntityCreateCommentRequest` forces `type: comment` on
  write for the same reason as case comments, and `dto.BuildEntitySearchCommentsRequest` forces
  `filters.type: comment` on **read** too — entity-service's search endpoint returns `work_note`
  entries verbatim unless the caller filters them out, and those are internal WSO2 annotations that
  must never reach the customer regardless of which reference entity they're attached to.
- `POST /cases/{id}/activities/search` (`CaseHandler.SearchCaseActivities`) forces
  `ExcludeWorkNotes: true` onto every request it forwards, regardless of what the client sends —
  the same restrict-don't-mirror shape as the generic comments endpoints above, for the case
  activity feed specifically. Found live: entity-service's own `total` counted a
  `WORK_NOTE`-type comment the same as a public one, while this handler's `dto.MapSearchCaseActivities`
  already filtered work notes out of the *array* — so a case with one internal note showed
  `totalRecords: 2` against one visible activity. Forcing the new flag server-side (entity-service's
  own `SearchCaseActivitiesRequest.ExcludeWorkNotes`, nil/false everywhere else — see that repo's own
  CLAUDE.md) makes `totalRecords` agree with what's actually rendered, instead of recomputing a count
  client-side after the fact (which would only ever be correct for a single page, not across pages).
  The same response carries `createdByIsInternal` per activity, mapped from entity-service's
  `createdBy.isInternal` (true when the author's email resolves to an INTERNAL-type user) — the
  webapp's `CommentBubble` badges a support engineer's avatar from it. It is a plain boolean, never
  the author's user id or type, and never derived here from a name marker or an extra user lookup;
  entity-service is the one place that decides it. A system/automation author gets no flag.
  `GET /cases/{id}` carries the same signal as `createdByIsInternal` on the case and `isInternal` on
  each `watchList` entry (from entity-service's `createdBy.isInternal` / `watchList[].user.isInternal`),
  so the details panel can badge the creator and show customers and support engineers as two groups.

**Not every field worth restricting is a security decision — some are just an entity-service scoping
convenience, and the path (not the body) is the more reliable source for it.**
`PATCH /deployments/{deploymentId}/products/{id}`'s `deploymentId` field is an IDOR-style scope
guard entity-service documents (verify the deployed product belongs to this deployment before
mutating it), not a way to relink the resource — but the frontend's own `PatchDeploymentProductRequest`
body never actually carries a `deploymentId` field, so trusting the body would leave the guard
permanently unset. `dto.BuildEntityUpdateDeployedProductRequest` always injects it from the URL's
`{deploymentId}` path segment instead, the same way project/deployment scoping is forced from the
path everywhere else in this backend (see "Project scoping via a `{id}` path parameter" below). Read
the entity-service doc comment on a field like this before deciding whether path-injection or
body-passthrough is the right source — don't pattern-match on field name alone (e.g. "any ID field"
or "any assignee-shaped field").

**"Exactly one" vs. "at least one" is per-entity, read entity-service's own doc comment.**
`PATCH /cases/{id}` requires *exactly one* of its primary fields (entity-service's doc comment says
so explicitly); `PATCH /change-requests/{id}` requires *at least one* (its doc comment says "at
least one must be provided"). Don't assume one pattern generalizes to the other — copying the wrong
validation produces a portal that's stricter or looser than the upstream contract, and CodeRabbit
caught exactly this mismatch once already (see the case-update fix in this backend's PR history).

Where entity-service defines many enum-like fields (change request category/priority/impact/type/
state/risk, call request state, etc.) as named Go string types with const blocks, this file's
convention is to flatten them to plain `string` in the mirrored struct (matching how `CaseView`
already treats `Severity`/`State` as plain strings) — skip re-declaring the const blocks unless a
specific value needs to be checked in Go code (e.g. `ChangeRequestApprovalDecisionRequest.Decision`
validation in the handler compares against literal `"approved"`/`"rejected"` strings, not enum
constants).

**All pagination responses use `totalRecords`. Do not introduce `total` on a paginated envelope.** The frontend's shared
`PaginationResponse` type (`apps/customer-portal/webapp/src/types/common.ts`) is
`{offset, limit, totalRecords}`, and the large majority of this backend's paginated responses were
renamed to match it during a full request/response type-alignment pass against the old Ballerina
backend and the live frontend (see git history for `fix/customer-portal-v2-align-response-types`).
The last three stragglers (`internal/dto/account.go`, `attachment.go`, `escalation.go`) were
renamed from `total` to `totalRecords` after the legacy key silently broke the case-detail
Attachments tab: `useGetCaseAttachments` destructures `totalRecords` with **no** array-length
fallback (unlike the calls and escalations panels, which fall back to `data.length` and so masked
the same drift), so `attachmentCount` stayed `undefined` and the tab rendered "Attachments (0)"
against a perfectly good 200 response.

`internal/dto/project_stats.go`'s `ResolvedCountBreakdown.total` is **not** part of this drift and
must keep its name — it is a stats breakdown (`{total, currentMonth, pastThirtyDays}`), not a
pagination envelope, and the frontend reads `total` there (`features/dashboard/types/charts.ts`).
Renaming it would break the dashboard charts.

New endpoints should default to `totalRecords`; verify against the specific frontend hook's decoded
field name before assuming (check `apps/customer-portal/webapp/src/api/` and
`src/features/*/api/`), and prefer a key-name assertion test (`internal/dto/case_display_labels_test.go`)
over trusting the struct tag by eye.

**Some routes nest a resource's own ID in the path purely for RESTful shape, not because the
handler needs it.** `PATCH /cases/{caseId}/call-requests/{id}` is the example: entity-service's
`UpdateCallRequest` is keyed on the call request's own `id` alone, so `caseId` is read from the URL
only to make the path match the frontend's nesting (`/cases/{caseId}/call-requests/{id}`) — the
handler never looks at it. Don't add a spurious "does this call request belong to this case" check
just because the path implies one; that authorization already happens for `POST` and `POST .../search`
on the same nested resource (`CaseID` is forced from the path there because entity-service's request
struct actually carries it), and a stray extra check on `PATCH` would just be dead weight.
