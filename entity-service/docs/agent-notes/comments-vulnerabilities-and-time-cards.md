# Comments, product vulnerabilities and time cards

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Comment, product vulnerability, and time-card Postgres support

_Time card billability (`recomputeTimeCardsBillable`, the LOW severity rule and the `"patch"` tag override) is described in [membership-registration.md](membership-registration.md), in the paragraph that begins "Separately from the Event Hub publishers below"._

`comment` (migration 0040), `product_vulnerability` (migration 0038),
and `time_card`/`time_card_approver` (migration 0041) had tables from the
start but no repository/service ever queried them — every route backed by
these entities (`/comments*`, `/products/vulnerabilities/*`, `/time-cards/*`,
`/cases/time-cards/search`) were first served by ServiceNow.
`comment_repo.go`/`comment_service.go`,
`product_vulnerability_repo.go`/`product_vulnerability_service.go`, and
`time_card_repo.go`/`time_card_service.go` are the Postgres-backed
implementation for each.

- **Comments**: `comment.work_item_id` is a foreign key into `work_item(id)`,
  so only reference types that are themselves work_item subtypes can be
  commented on through Postgres — see
  `repository.ReferenceTypeToWorkItemType`. **`"case"` maps to all five
  case-like work_item types** (`CASE`/`ENGAGEMENT`/`SERVICE_REQUEST`/
  `SECURITY_REPORT_ANALYSIS`/`ANNOUNCEMENT`), not just literal `CASE` — found
  live as a real bug via a HAR comparison against the ServiceNow-era response:
  a `CS`-numbered work_item whose real type was `SERVICE_REQUEST`
  returned zero comments through `POST /comments/search` (which
  `csm-portal-backend`'s case-scoped comment endpoint forwards to, injecting
  `referenceType:"case"`) even though it had real comment rows, because this
  map used to bind a single `"CASE"` value where `case_repo.go`'s own
  `GetCaseByID`/`SearchCases` have matched all five case-like types since
  "Case-like work_item types" landed — this file was simply never updated to
  match. `"deployment"` has no entry:
  `deployment` (migration 0018) is its own standalone table with its own
  primary key space, not a work_item subtype, so `CreateComment`/
  `SearchComments` reject it with a `ValidationError` before any query runs.
  `CreateComment` also refuses to write `CommentTypeActivity`
  (`comment_type_enum`'s `APPROVAL_HISTORY` label is reserved for
  ServiceNow's own audit trail, never a caller-authored comment) but still
  accepts it as a search filter, for reading rows an ETL
  might load. `comment.created_by` is a free-text `VARCHAR`, not a foreign
  key into `"user"` (it mirrors ServiceNow's `sys_journal_field` author
  string, which can be a non-user integration account) — the Postgres path
  writes the caller's resolved email into it, the same identity mechanism
  `caseService.CreateCaseComment` uses (`x-user-id-token` → `emailFromJWT` →
  `UserRepository.GetUserByEmail`). **`SearchComments` now also resolves a
  display name for that email**, via the same `LEFT JOIN "user" ON
  LOWER(email) = LOWER(created_by)` (wrapped in its own `DISTINCT ON`
  subquery — email has no unique constraint) that `SearchCaseActivities`'s
  own comment branch already used — found live as a real, visible bug: a
  case's comment bubbles showed the commenter's raw email while that same
  case's Lifecycle/Attachment entries, on the sibling `/activities/search`
  endpoint, already showed a resolved name for the identical author, because
  only that second endpoint ever did the join. `CommentRow.CreatedByName`
  (`comment_repo.go`) is `""` for an address with no matching `"user"` row
  (an integration/automation account like `github_pipeline` — a real,
  legitimate case, not an error) — `commentRowToDomain` passes it through as
  the `UserReference.Name`, and the webapp's own `authorDisplayName` already
  falls back to the email whenever `Name` is empty, so this needed no
  webapp change at all, only entity-service. `CreateComment`'s own
  echoed-back response (`CaseCommentDetail.CreatedBy`) is a plain email
  string with no name field on its wire contract at all — deliberately left
  as-is; the webapp only reads a comment's display name from `SearchComments`
  once the list is (re)fetched, never from the create response.
- **A comment author's `UserReference` also carries `isInternal`** — true when
  the same `userByEmailJoin` row has `user_type = INTERNAL` (the join exposes
  `u2.user_type` for this), set by `SearchCaseComments` (`case_repo.go`),
  `SearchComments` (`comment_repo.go`, via `CommentRow.CreatedByInternal`) and
  the case/incident activity feeds (`SearchCaseActivities`/
  `SearchIncidentActivities`, every UNION branch carries `created_by_internal`
  since they share `scanCaseActivity` — the customer portal reads its comments
  from that feed), `omitempty` so every other `UserReference` is unchanged. Added so a portal
  can mark a support engineer's comment avatar without a per-comment user
  lookup: the webapp's own `authorRole` is NOT that signal — its mapper
  defaults every non-bot, non-system case comment to `"wso2_engineer"`, so a
  badge keyed on it marked customers as staff too (reported live). An
  automation/system author resolves to no `"user"` row (or a `SYSTEM` type)
  and gets no flag. `GET /cases/{id}` carries the same flag on `createdBy` and on
  each `watchList[].user` (`fetchCaseWatchers` reads `user_type` for the persisted
  and the stakeholder rows alike), so a portal can badge the creator and sort or
  group watchers by staff/customer from the response alone.
- **Adding a comment to a case stamps its `updated_on`/`updated_by`.** A comment
  is activity on a case — ServiceNow advances `sys_updated_on` for any journal
  entry — and the lists' Updated column, the `updatedOn` search filter (relative
  dates such as `__daysAgo:2__` included) and the dashboard reminder widgets all
  read `work_item.updated_on`. The insert used to leave it alone, so a case nudged
  through "Request update" kept its old Updated date and stayed in "My
  Reminders". There are **two** comment-create paths and each does it in the
  **same statement** as the insert (an `UPDATE` CTE, so the two commit or fail
  together and cost no extra round trip): `caseRepo.CreateCaseComment`
  (`POST /cases/{id}/comments`, the route Request update and every case reply
  take; it takes the id of ANY work item, a customer BFF forwards whatever id it
  is given) and `commentRepo.CreateComment` (`POST /comments`; it also accepts
  `referenceType: case`, and serves change request, incident and
  conversation references). They are separate code and must be kept in step.
  Every comment type counts, work notes included.
  Limits, each on purpose:
  - **Case-like work items only** (`caseLikeWorkItemTypes`; for `CreateComment`
    the reference must be `case`). A change request's `updated_by` names who
    proposed a time stored before migration 0249 (the legacy rule, see "A customer's
    proposed time" below; since migration 0250 a write that replaces it records that
    proposer first); a conversation's `updated_on` is what its "resolved in the last
    30 days" count reads; an incident's `updated_by` is the last updater its events
    report. Comments on those keep exactly the behaviour they had.
  - **A live comment only.** A comment carrying its own past `createdOn` is
    the description written as a case's first comment (`addDescriptionAsFirstComment`),
    not something happening now, so it does not move `updated_on`.
- **A case starts with its description as the first comment.**
  ServiceNow's case-creation rules wrote the description as the case's first comment, so
  `caseService.addDescriptionAsFirstComment` does too right after the
  insert: a `COMMENT` holding the description HTML unchanged, by the creator, at the case's
  own `created_on`, through `CreateCaseCommentAsSystem` (no `case.comment_added`, no SLA
  response, no watcher, no `updated_on`). Skipped for an announcement (its description is
  shown already) and a blank description. Best
  effort: the insert has its own 5s deadline (so the SLA clocks and `case.created` after it
  keep their time), and a failure is logged by SQLSTATE or class only (`dbFailureReason`: a
  pgx connection error names the host, user and database) while the create still succeeds. Cases created before this have
  no such comment; nothing backfills them.
  - **Never backwards** (`updated_on <= NOW()`): `NOW()` is the transaction's
    start, so a comment that waited on the row lock behind a later-stamped write
    leaves that newer stamp, and its writer, alone.
  The extra `UPDATE` runs under the caller's own row-level security
  (`work_item_update` allows a project member, and `comment_write` admits no one
  `work_item_update` does not) and is skipped when the insert produced no row.
  Two other writers of a comment are deliberately not changed: the service
  request acknowledgement (`srNoticeRepo.Acknowledge`, one system comment written
  when the request is created, so its Updated time is already current) and the
  GitHub comment sync (`githubMutationRepository.AddComment`, change requests only).
  `comment_repo_updated_on_integration_test.go` (`CASE_STATS_TEST_DSN`, as a
  non-superuser) pins both paths, each limit, the refusals and concurrent comments.
- **Editing/deleting a comment, or viewing its edit history**
  (`UpdateComment`, `DeleteComment`, `GetCommentEditHistory`) performs **no
  author or role check of its own at all**. This service keeps no role table
  for this decision — it used to additionally allow its own Postgres
  `role.name = 'admin'` holders (the same mechanism "Time cards" above still
  uses for `TransitionTimeCardState`), and after that a short-lived design
  trusted a `csm-portal-backend`-asserted header, but both were dropped: the
  decision belongs entirely to `csm-portal-backend`, which already resolves
  the caller's real Asgardeo portal roles (`admin`, `comment_updater`) once
  per request and now also calls `GetComment` (see below) to learn a
  comment's author before deciding whether to proceed — a plain `cs_engineer`
  may only touch their own comment, `admin`/`comment_updater` may touch any,
  enforced entirely on that side. `resolveCommentActor` still runs on every
  one of these calls, but only to resolve the caller's email for attribution
  (`edited_by`/`deleted_by`), not for authorization. `commentAdminRoleName`'s
  own Postgres `admin`-role lookup still exists and is unchanged, but only
  backs `resolveCommentCallerVisibility` (`SearchComments`' soft-deleted-comment
  display logic) — a separate, read-time concern from this write/history
  path. **The route itself is `internalOnly`** (`routes_comments.go`), unlike
  `POST /comments`/`POST /comments/search` (open to any validated caller,
  since customers post and read comments on their own cases): with no
  check left inside the service, an external/customer caller could otherwise
  reach any of these three directly with nothing but a valid token and act on
  a comment they don't own, bypassing `csm-portal-backend` entirely —
  `customer-portal-backend` is confirmed to never call any of the three
  (only create/search), so this closes that gap for free.
- **`GET /comments/{id}`** returns a single comment by id, also with no
  author/role check and also `internalOnly` for the same reason — it exists
  purely so `csm-portal-backend` can look up a comment's author before
  deciding whether to allow an edit/delete (see above); nothing it returns
  isn't already visible to any internal caller who can see this comment at
  all via `POST /comments/search`.
- **Product vulnerabilities**: `SearchProductVulnerabilities`/
  `GetProductVulnerability`/`GetVulnerabilityMeta` are read-only queries
  against `product_vulnerability`, which mirrors ServiceNow's own
  vulnerability record 1:1 and is deliberately standalone (no FK into
  `product`/`product_version` — see that migration's own doc comment).
  `GetVulnerabilityMeta` reads `product_vulnerability_severity_enum`'s
  labels straight from Postgres's own enum catalog
  (`pg_enum`/`ListSeverities`) rather than hardcoding them, so it can never
  drift from the migration that defines the type.
  The sync is a full replace in ONE transaction under an advisory
  lock (the table has no `UNIQUE` index besides `id`): the item's `wso2Id` is
  matched to `business_key`, matches are updated, absent keys inserted, and
  every row whose key is not submitted (or has no key) is deleted. The service
  rejects an empty list, an empty or duplicate `wso2Id`, over-length fields and
  an unrecognised severity before touching the database. `scannerName` has no
  column and is not stored. Because it is destructive, the sync route accepts
  only callers whose client id is in `M2M_CLIENT_IDS` (403 for any other
  caller, user tokens included; 401 when unauthenticated); an empty list
  rejects everyone.
- **Time cards**: like comments, the Postgres path has no inbound-auth
  layer to forward a caller's identity through, so `CreateTimeCard`/
  `UpdateTimeCard`/`DeleteTimeCard` resolve the caller's user id from
  `x-user-id-token` the same way `caseService.CreateCaseComment` does,
  rather than trusting a submitter id in the request body. `UpdateTimeCard`
  enforces "only editable while `submitted`" and `DeleteTimeCard` enforces
  "only the submitter, only while `submitted`" itself, in the repository's
  `WHERE` clause (`state = 'submitted'` / `user_id = $2 AND state =
  'submitted'`).
  `TransitionTimeCardState` (approve/reject) similarly requires the actor to
  be an eligible approver (a `time_card_approver` row for this specific
  card) **or** a holder of the global `admin` role (`role.name = 'admin'`,
  the same role `recompute_user_type` — migration 0011 — already treats as
  a distinct global grant), and in either case not the card's own submitter,
  AND the card to currently be `submitted` — all checked under one
  `SELECT ... FOR UPDATE` so a concurrent approver-list/role edit or a
  second transition attempt can't slip through between the check and the
  write. The `admin` branch is a deliberate "approve by exception" escape
  hatch, added at explicit product request: unlike every other eligibility
  check in this file, it is not scoped to any particular card at all —
  holding `admin` lets a caller decide *any* submitted card, regardless of
  whether `time_card_approver` lists them for it. Self-approval is still
  blocked unconditionally, admin included. The CSM Portal webapp's own
  `useTimecardRole` hook mirrors this exactly (`isApprover || isAdmin`) for
  which cards it shows Approve/Reject controls on — see that repo's own
  `CLAUDE.md`. That guard only fires at decide-time, though — until now nothing
  stopped the same submitter/approver pairing from being written in the
  first place. `validateApproverIDsExcludeSubmitter` (`time_card_service.go`)
  closes that at create/edit time instead: `CreateTimeCard`/`UpdateTimeCard`
  both reject a request naming the submitting user among `ApproverIDs`,
  compared against `submitterID` directly rather than re-reading the card's
  own stored `user_id` (cheap and correct for both call sites — see that
  function's own doc comment). The webapp's own approver picker
  (`LogTimeCardDialog.tsx`) already filters itself out of both the live
  search and the "Recently selected" list for the same reason, but that was
  always a UI convenience only, never an enforced rule — a direct API call
  (or a stale client) could still persist it before this. `CreateTimeCard`
  validates a supplied `projectId` against the
  case's own `work_item.project_id` (`case.id` and `work_item.id` are the
  same value) rather than trusting an unrelated existing project id;
  omitting it leaves `customer_project_id` `NULL`, unchanged from before
  this check existed. Approvers (`time_card_approver`) are replaced
  wholesale, never diffed, whenever `ApproverIDs` is provided on an edit.
  `SearchCaseTimeCards`' rollup (`CaseTimeCardSummary`) is computed with
  `GROUP BY`/`SUM`/`COUNT FILTER` in one query per page, not aggregated in
  Go — its returned project comes from the case's own
  `work_item.project_id`, not any individual time card's
  `customer_project_id`, so one case can never fragment into multiple
  summary rows.
  `SearchTimeCards`/`SearchCaseTimeCards` require a valid `x-user-id-token`
  (the same minimum bar as every write here) but do not yet scope results
  to what the caller specifically owns, approves, or manages — there is no
  authorization model to build that against today. `callerEmail` is
  threaded to the repository layer for that future decision, unused for
  filtering, the same deliberate posture as `AccountContactRepository`/
  `ProjectContactRepository`'s own `callerEmail` parameter below.

## POST /time-cards/aggregate: time card counts and summed minutes for dashboard charts

Counts the time cards `POST /time-cards/search` matches for the same `filters`, and sums
the minutes logged on them, per `groupBy`: `state`, `user`, `project`, `day` or `team`. It reuses
`timeCardWhereClause` and `timeCardFromJoins`, and sums `timeCardMinutesExpr` (shared with
`project_stats_repo.go`), so the aggregate can never count a different set of cards from
the search, or a different total from the search's `totalTime`; keep it that way.
The search itself counts and picks its page's ids with `timeCardMatchFrom`, which leaves
out the joins that only add display columns; a new join that can drop a card belongs in both.

- **Response:** the shared `AggregateResponse`, plus `groups[].totalMinutes`,
  `othersMinutes` and `totalMinutes`. Those three are pointers with `omitempty`, set only
  here: every other aggregate leaves them nil and its JSON is unchanged
  (`aggregate_response_json_test.go` pins both shapes). A zero is sent as `0`, not dropped.
- **Ranking:** `measure` (`count`, the default, or `minutes`) decides which buckets survive
  `maxGroups` (default 10); the rest fold into `othersCount` / `othersMinutes`. The top 10
  users by cards and by hours are different people, so a widget showing hours must send
  `minutes`.
- **Keys and labels:** a `state` key is lower-cased (what the `states` filter accepts).
  `user` and `project` keys are ids. Their labels never come back empty or NULL: a user with
  no name falls back to their email, then their user name; a project with no name falls back
  to its key. A NULL `p.name` used to fail the scan. A card with no project has no
  `project` bucket: it is counted in `othersCount` / `othersMinutes`, so every grouping's
  totals match the search's.
- **`day`:** groups by `work_date` and needs both `startDate` and `endDate`, at most
  `MaxTimeCardAggregateDays` (31) days inclusive, checked in `validateTimeCardAggregate`.
  The query runs `generate_series` over the window, so every day comes back in date order,
  days without cards at 0. `maxGroups` and `measure` do not apply.
- **`teamIds` (search and aggregate):** the cards of the people on any of the teams **today**:
  `EXISTS` over `team_member` (the Team Schedule's roster, the list `GET /teams/{id}/members`
  shows; it can hold a person twice and includes engineers moved onto a team), so a card is
  matched once however many of the teams, or rows of one team, list its engineer. A team id is
  the Team Schedule's `team.id`, which is a CRE team's CRE group id or an SRE team's SRE group
  id. There is no membership
  history: someone who moved teams counts in the new one, for old cards too.
- **`team`:** needs `filters.teamIds` and returns one bucket per one of those teams (key the
  team id, label its name), a team without cards at 0 and an id with no team left out
  (`aggregateTimeCardsByTeam`). A card counts in every one of the teams its engineer is on, so
  unlike the other groupings the buckets may overlap: `totalRecords` and `totalMinutes` are the
  buckets' sums, not the search's total. `measure` and `maxGroups` apply as for `user`.
- **Access:** the route is not `internalOnly`, the same as the search. `time_card` RLS
  (migration 0144) scopes both. The CSM backend decides who may call it (see the backend's
  `CLAUDE.md`).

Tests: `time_card_aggregate_service_test.go` (validation, the default cap, the caller
check, `teamIds` and `team`), `time_card_aggregate_integration_test.go`
and `time_card_team_filter_integration_test.go` (both `CASE_STATS_TEST_DSN`; the latter seeds
teams with a duplicated member, a shared member and no members). The integration fixture is built so that ranking by count and
ranking by minutes disagree, it has a card with all five minute columns NULL, and the
search-parity test compares both counts and minutes with `SearchTimeCards`.

## time_card.state/issue_complexity became real enums; case_id now targets work_item

A later migration revision changed `time_card`: `state`/`issue_complexity`
went from plain `VARCHAR` to real enums (`time_card_state_enum`:
`PENDING`/`SUBMITTED`/`APPROVED`/`REJECTED`/`RECALLED`/`PROCESSED`/`UNKNOWN`;
`time_card_issue_complexity_enum`: `NOT_APPLICABLE`/`LOW`/`MEDIUM`/`HIGH`),
and `case_id`'s FK retargeted from `"case"(id)` to `work_item(id)` -- a time
card can now be logged against any case-like work_item type, not just
`CASE`. Both changes broke `time_card_repo.go` in the same ways this
codebase has hit repeatedly:

- Every write (`CreateTimeCard`'s `'submitted'` literal, `UpdateTimeCardFields`/
  `TransitionTimeCardState`/`DeleteTimeCard`'s `state = 'submitted'` checks,
  `issue_complexity` writes) used lowercase values against columns that are
  now `UPPER_SNAKE_CASE` enums -- fixed with `strings.ToUpper(...)` at every
  write site, plus `::text::time_card_issue_complexity_enum`/
  `::text::time_card_state_enum` casts on `$`-bound parameters (not literal
  SQL text, which resolves its own type from context and only needed the
  casing fix) to avoid the same pgx v5 codec issue this file's date fields
  already work around -- see `TransitionTimeCardState`'s own comment, which
  mirrors `case_repo.go`'s `updateCaseQuery` pattern exactly (one `::enum`-cast
  usage of a placeholder, one bare-text-comparison usage of the same
  placeholder, in the same statement).
- Every read (`scanTimeCardView`) needed a `::TEXT` cast plus
  `strings.ToLower(...)` back to the domain's lowercase convention, and a
  nullable-safe scan (`state`/`issue_complexity` have no `NOT NULL`
  constraint) -- both were previously scanned straight into `*string`
  response fields with no case-folding.
- `timeCardFromJoins`/`SearchCaseTimeCards`'s `JOIN "case" c ON c.id = tc.case_id`
  would now silently exclude any time card logged against a non-`CASE`
  work_item type (same "false exclusion via the wrong join" bug class as
  `GetCaseByID`'s project/deployment joins). Fixed by joining `work_item`
  directly on `tc.case_id` -- `"case"` was only ever needed for `wi.number`/
  `wi.subject`, both already on `work_item` itself, so this also simplifies
  the query.
