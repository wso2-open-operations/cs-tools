# Change requests: overview

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Change requests

Tests: `entity-service/docs/specs/change-request-tests.md` maps change request scenarios to Go and Playwright tests, lists Vitest coverage, and says how to list and run them.

`change_request` (migration 0043) is a shared-PK extension of `work_item`,
same pattern as `"case"` (`change_request.id` IS `work_item.id`). `SearchChangeRequests`,
`AggregateChangeRequests`, `GetChangeRequest`, and `PatchChangeRequest` are
wired up to it (`change_request_repo.go`/`change_request_service.go`).
`changeRequestService.SearchChangeRequests` validates `req.SortBy` against
the `validChangeRequestSortField`/`validChangeRequestSortOrder` maps, so an
unrecognized `sortBy` value is a 400 instead of silently falling back to
`created_on DESC`.

### Tags

A change request's tags are the case's tags, on its own work item: the same
`work_item_tag` / `tag` rows (migration 0026; `work_item_tag.sn_sys_id` from
0135), read by the same helper and written by the same functions. Nothing
change-request-specific was added beyond the field on the read model:

- **Read**: `GetChangeRequestByID` fills `ChangeRequest.Tags` through
  `fetchCaseTags` (case_repo.go, the case detail's own `work_item_tag JOIN tag
  ... ORDER BY t.name`), so the detail and the PATCH receipt carry `tags`:
  an array (empty when none) for an Unrestricted (staff) caller, best-effort
  like the case read (a lookup failure is logged and leaves it null). **For a
  restricted caller -- a customer, or staff who also hold a customer record --
  it is null**: tags are internal bookkeeping and never reach a customer. The
  line is `crViewer`'s, the same the visibility rule draws, so it holds on the
  entity read itself, not only in the customer portal's BFF (whose typed DTO
  drops the key anyway: `TestMapChangeRequestDetails_ExposesOnlyTheCustomerFields`
  pins that a `tags` key from this service never reaches the customer). The
- **Write**: `CaseRepository.AddCaseTag` / `RemoveCaseTag` / `SearchTags`
  (`POST /cases/{id}/tags`, `DELETE /cases/{id}/tags/{tagId}`, `POST
  /tags/search`) take a work item id and accept a change request's -- they
  always did (`AddCaseTag` inserts for whatever `work_item` the id names; the
  `"patch"` severity side effect reads `"case"` and finds no row). The CSM
  portal tags a change request through exactly these routes, under the BFF's
  existing `PermWrite` / `PermView`. `rejectHiddenChangeRequest` still guards
  both writes: a customer who may not see the change request gets 404.
- **Migrated rows.** The sync writes `tag` / `work_item_tag` rows with
  sys_id-derived ids, `created_by` `sn-sync` / `system` and nothing else
  (`sn_sys_id` set or NULL); nothing here reads anything only a portal-written
  row has. `TestChangeRequestTagsIntegration_*` (CHANGE_REQUEST_TEST_DSN, run
  as a superuser and as `csm_app`) seed exactly that shape on a CHG-numbered
  change request with an unlabeled stage and UPPER_SNAKE approver states, and
  assert the detail returns those tags, a native add lands beside them, a
  migrated tag (with and without `sn_sys_id`) is removed, and customers never
  see or reach them. Note for the sync's owner: its `label_entry.yaml` mapping
  filters `table=sn_customerservice_case`, so change request labels of the
  previous system are not migrated today; widening that filter (and the
  `work_item_id` resolution) to `change_request` is what it would take.

### PATCH: what a null does, a service-only request, priority, and what is mirrored

- **An explicit null clears** `implementationPlan`, `priority`, `category`,
  `requestedById`, `affectedServicesText`, `affectedComponentsText` and
  `rollbackDurationText`, and counts as a field on its own
  (`{"implementationPlan": null}` alone is a PATCH).
  `PatchChangeRequestRequest.UnmarshalJSON` (`domain/change_request_patch_json.go`,
  the approach `PatchOutageRequest` takes) turns such a null into a non-nil outer
  pointer holding nil, which the repository writes as NULL and the data source
  that talks to the previous system directly forwards as null (`encoding/json`
  alone reads a null as an omitted field). A null `durationInput` takes the same
  shape: that data source forwards it, and the PostgreSQL data sources refuse it
  like any `durationInput`. `customerGroupId: null` and `environmentIds: null` are
  refused like any other value of those fields. On every other field a null is
  read as omitted: it changes nothing and does not count as a field (a list is
  cleared with an empty array, `deploymentIds: []`). The decoder keeps
  `DisallowUnknownFields` itself (a custom `UnmarshalJSON` does not inherit the
  outer decoder's setting) and refuses a body that names one of the ten fields
  above twice with different capitalisation. The tags carry `omitempty`, so the
  marshalled request in a write-back failure record leaves omitted fields out and
  keeps an explicit null as null.
- **`serviceId` / `serviceOfferingId` count as fields**: a PATCH that only sets
  the service is a PATCH.
- **`priority`** must be critical, high, moderate or low, on PATCH and on create
  (`validateChangeRequestPriority` in `change_request_service.go`, before the
  repository is called): anything else is a 400 "priority must be one of
  critical, high, moderate or low". `planning` is refused too, although
  `change_request_priority_enum` holds it (migration 0100) and a migrated change
  request reads it back as "planning". Create checks `impact` and `risk` the same
  way (`validateCreateChangeRequestLevels`: "impact must be one of high, medium or
  low", "risk must be one of high, moderate or low"), on both create paths, before
  anything is written and before the previous system is called.
- **Not mirrored**: `onHold`, `onHoldReason`, `serviceId`, `serviceOfferingId`.
  The previous system's PATCH has no field for them, so the dual-write service
  strips them from the mirror, as it strips `implementationDeviation`, and a PATCH
  that carries nothing else is not dispatched (no write-back failure is
  recorded). The data source that talks to the previous system directly
  (`DATA_SOURCE=servicenow`) refuses a PATCH that carries any of them with a 400
  naming them, whatever else it carries (`snUnforwardedChangeRequestPatchFields`).
- Tests: `domain/change_request_patch_json_test.go`;
  `handler/change_request_patch_decode_test.go` and
  `handler/change_request_create_decode_test.go` (real JSON through the handler
  and the service, both create paths); `handler/change_request_patch_integration_test.go`
  (`CHANGE_REQUEST_TEST_DSN`: PATCH and both creates against PostgreSQL);
  `service/change_request_service_mirror_test.go` (the real previous-system
  adapter as the mirror); `service/sn_change_request_service_test.go` (the
  refusal of the data source that talks to the previous system directly). A test
  that a PATCH is not mirrored sends a mirrored sentinel PATCH after it and waits
  for that: the write-back dispatcher runs one change request's writes one at a
  time, in dispatch order.

### The approval tables are the sync layer's (state, not status)

`approval_stage` and `approval_stage_approver` mirror ServiceNow's
`sysapproval_group` / `sysapproval_approver` and are defined by csm-sync-service
(migrations 0089 and 0138, mirrored into this folder). **This service adds nothing
further to them and renames nothing.** The one column it did add to the sync-owned
`approval_stage` (`checkpoint_label`, migration 0179: the stage's name, NULL on a
synced stage, which then falls back to the stage's position) predates this rule; it
is kept as it stands until the ServiceNow table that defines approval stages /
checkpoints is reconciled with it, and nothing further is added. The approver's
standing is the column **`approval_stage_approver.state`** (renamed from `status`
by 0138), stored UPPER_SNAKE_CASE: `REQUESTED`, `APPROVED`, `REJECTED`, `NOT_REQUESTED`,
`NOT_REQUIRED`, `CANCELLED`, `NOT_ENTITLED`. Every statement below that says an
approver row is "requested" / "approved" / "rejected" / "cancelled" means that value
of `state` (the request-level decision a client sends stays lowercase,
`"approved"` / `"rejected"`; the repository writes it uppercased). The read model
(`normalizeChangeRequestApprovalStatus`) passes the stored value through and only
upper-cases a lowercase raw ServiceNow value, so it never double-converts; the BFFs
and webapps compare it case-insensitively against the same UPPER_SNAKE set.
`approval_stage.raw_status` is the raw ServiceNow `approval` passthrough and stays
lowercase.

### Customer project, deployments and deployment products

The change request form's **Customer Project**, **Deployments** (multi-select) and
**Deployment products** (read-only), plus **Category**, the read-only **Customer
Group** (see the next section), **Additional comments** (customer visible) and
**Work notes**. Code: `change_request_links.go` (all rules), `change_request_repo.go`
(create / `patchChangeRequestTx` / `GetChangeRequestByID`); migrations
`0191_change_request_project_links.sql` and
`0192_change_request_drop_environments.sql`.

**There is no Environments field.** A deployment already *is* an environment
instance of a project (its role, Primary production / Staging / QA …, is
`deployment.type`, still returned as `type` by the lookup), so a separate
Environments selection only repeated the Deployments one. Migration 0191 first
added an `environment` catalogue and a `change_request_environment` join table
for it; migration **0192 drops both** (`DROP TABLE IF EXISTS`, idempotent) and
0191 itself is untouched (it may already be applied somewhere). `environmentIds`
is refused on every write path (create, PATCH, both services) with the 400
`environmentIds is no longer supported: deployments carry the environment`, and
`environments` is gone from the detail response and the lookup.

*Data model.*

| Field | Storage |
| --- | --- |
| Customer Project | `work_item.project_id` (already existed; create now writes it) |
| Deployments | `change_request_deployment (change_request_id, deployment_id)` |
| Deployment products | `change_request_deployed_product (change_request_id, deployed_product_id)` (the same rows the case form's Product picker lists), stored as a snapshot |
| Category | `change_request.category`; the enum gained `REGULAR_RELEASE_CLOUD`, `HOTFIX_RELEASE_CLOUD`, `DEVOPS`, `CLOUD_COMPUTING` so all 13 API values persist |
| Customer Group | **not stored**: derived live from the project's registered contacts (next section). `change_request.customer_group_id` (migration 0075) is kept but no longer written or read |
| Additional comments / Work notes | `comment` rows of type `COMMENT` / `WORK_NOTE`, `created_by` = the caller's email |

The join tables have FKs with `ON DELETE CASCADE`, a lookup index each and `FORCE ROW
LEVEL SECURITY` (project membership through `work_item.project_id`, like
`work_item_tag`; listed in `rlsProtectedTables`). Neither carried an UPDATE policy
(entity-service only deletes and re-inserts), but `change_request_deployment` is
also csm-sync-service's own junction (its migration 0136, the surrogate-id shape),
and the sync writes it with `INSERT … ON CONFLICT … DO UPDATE`, whose conflict
branch an RLS table with no UPDATE policy refuses for everyone. Migration
**0205** adds the internal-only UPDATE policy on it (the 0190 shape: no
project-member branch, so a customer session is refused as before; no column,
table or type changes). `change_request_deployed_product` is ours alone and stays
without one: `rlsCommandsDeniedOnPurpose` records why. The first deployment (name order)
and its first deployed product are mirrored into `work_item.deployment_id` /
`deployed_product_id` so list views keep working; `deploymentId`/`deployedProductId`
on PATCH cannot be combined with `deploymentIds`.

*Rules (identical on create, PATCH and the lookup).* Violations are 400
`ValidationError`s naming the field and id:

1. `projectId` must exist. `deploymentIds` require `projectId`; each deployment must
   exist, be active and belong to the project.
2. **Deployment products are read-only and derived**: always the active
   (`active IS NULL OR TRUE`) deployed products of the chosen deployments. A caller
   may state `deploymentProductIds`, but only as exactly that set (on PATCH also
   exactly the stored snapshot, so a re-sent value never fails because the
   deployment gained a product since); anything else is "deploymentProductIds is
   read-only: …". Without `deploymentIds` they are refused.
3. Each list holds at most 100 ids; duplicates are collapsed.
4. `customerGroupId` and `environmentIds` are refused (see above and below).

*PATCH.* Arrays replace. `deploymentIds` changed → deployments and products
(re-derived) are rewritten; `[]` clears them. Changing `projectId` while deployments
are stored requires `deploymentIds` in the same request. **Edit window:** deployments and
deployment products can change only until the change is approved (states new, assess,
authorize); from customer_approval/scheduled/implement/review/customer_review/rollback/closed/canceled a
*change* is a 400 ("<field> can no longer be changed: the change request is in state
…") while re-sending the stored value is accepted. They are resolved against the change's
project, which after New is the **frozen** stored one (the single-valued
`deploymentId` / `deployedProductId`, which skip the list rules, are held to the same
window and the same project: `checkSingularDeploymentFields`). **The Customer Project
itself moves in New only**: see "Customer requirements lock" below. Category and the
journal entries are not windowed. A refused
PATCH writes nothing (all in the PATCH transaction). `comment` / `workNote` append a
row each; blank is refused on PATCH and ignored on create. `durationInput` is still
unsupported.

*Create* runs validation, the insert, the two join tables and the two journal rows in
one transaction (all-or-nothing).

*Lookup.* `POST /change-requests/link-options {projectId, deploymentIds?}` →
`{deployments:[{id,name,type}], deploymentProducts:[{id,name,deployment}], customerContacts:[{id,name,email?}]}`
(`GetChangeRequestLinkOptions`): the project's active deployments, for the chosen ones
the products that follow — computed by the same derivation the writes validate against,
so what it offers is exactly what create accepts — and the project's registered
contacts (the read-only Customer Group, name order, `[]` when none). The route is **internal callers only**
(`internalOnly`, pinned by `TestChangeRequestLinkOptionsIsInternalOnly`): it takes a
project id and returns that project's deployments and customer contacts, so an
external caller must not be able to enumerate other projects through it.

### Assignment group on create

`POST /change-requests` checks the chosen group (`groupId`) with the rest of the links
(`resolveChangeRequestLinks`, `ChangeRequestLinkSelection.AssignmentGroupID`) ahead of the
write: it must be a row of `"group"` (a stale form or a direct API call can still send a
`team` registry id with no `"group"` row, e.g. an approval team added by hand), else a 400 worded
for the person on the form (`unusableAssignmentGroupMessage`, whose text still says the group "is
not an assignment group in ServiceNow"; the wording is kept as is). Before this the create
surfaced the foreign key's own message, which quotes the table. `PATCH` `assignedTeamId` with a
group that has no `"group"` row is refused by the foreign key as
`assignedTeamId does not refer to an existing record`. The incident and problem create and edit
forms use the same group picker and are not changed here.
Tests: `change_request_links_group_test.go` and, against real Postgres (`CHANGE_REQUEST_TEST_DSN`),
`TestChangeRequestCreateIntegration_AGroupThatIsNotAServiceNowGroupIsRefusedInWords`.

## change_request.change_model and work_item_activity (migrations 0056/0055)

Two small, unrelated migrations, both unverified against real data (neither
table/column exists on the staging database this was developed against
yet -- same recurring gap as several other recently-added tables in this
codebase).

**`change_model`** turned out to be `domain.ChangeRequestType`'s real
backing column -- previously undiscovered because the *other*
change-request-type-shaped column, `change_request.change_request_type`
(INFRA/GENERAL), is a completely different, unrelated classification (see
this file's own "Fixing the plural/singular table-name mismatch" section).
`change_model`'s real enum labels (`AZURE`/`CHANGE_REGISTRATION`/
`CLOUD_INFRASTRUCTURE`/`EMERGENCY`/`INFRA`/`NORMAL`/`STANDARD`/
`UNAUTHORIZED_CHANGE`) only partially overlap `domain.ChangeRequestType`'s
existing values (`standard`/`normal`/`emergency`/`azure` case-fold
directly; `model`/`site_reliability_ops` have no equivalent on this data
source, rejected with a `ValidationError` on `PatchChangeRequest` rather
than silently dropped) -- the four with no existing domain constant
(`change_registration`/`cloud_infrastructure`/`infra`/`unauthorized_change`)
were added as new values rather than dropped, since they're genuine
ServiceNow change-model choices, not noise.
`changeRequestChangeModelToType`/`changeRequestTypeToChangeModel`
(`change_request_repo.go`) hold the mapping both directions; `Type` is now
read on `SearchChangeRequestView` and writable via `PatchChangeRequestRequest.Type`.

**`work_item_activity`** is the field-change audit table this schema
previously had none of (`CaseRepository.SearchCaseActivities`'s own doc
comment used to say exactly that). `SearchCaseActivities` now adds a third
`UNION ALL` branch over it, gated on `req.IncludeFieldChanges`, following
the same service interface -- no route/request/response shape changed. Each `work_item_activity` row
is one single field mutation with no confirmed grouping key (e.g. a shared
timestamp) to bundle several simultaneous changes into one activity entry
the way a ServiceNow journal entry might, so each row becomes its own
`CaseActivity` with a single-element `Changes` slice rather than guessing
at a bundling rule. `FieldChange.FieldLabel` is a humanized rendering of
the raw `field_name` column (`caseActivityFieldChangeLabel`, the same
space-separated-title-case convention `taskSlaStageDisplay` already uses
for a raw enum label) -- there's no field-name-to-display-label mapping
anywhere else in this schema to defer to instead.
