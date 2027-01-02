# Deployments and products

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## POST /deployments/{id}/products/search dropped product.abbreviation on Postgres

`ProductRef.Abbreviation`'s own doc comment claimed "absent on the Postgres data source, whose
products table has no equivalent column" -- checked directly against real data and this is
wrong: `product.code` (migration 0015) holds exactly this value (`"wso2am"` for `"WSO2 API
Manager"`, `"wso2is"` for `"WSO2 Identity Server"`), the same vocabulary this field's own doc
comment already describes the product-updates catalogue keying on. `SearchDeployedProducts`
simply never selected it. Fixed by adding `p.code` to the query and scanning it straight into
`Product.Abbreviation` (already the correct `*string` type for a nullable column). Doc comment
corrected to match.

## SearchDeployedProducts 500'd on a row whose update_level_info isn't a JSON array

Found while verifying a downstream caller's filters end to end against a real, locally-run
instance of this service (not a hand-rolled fake) and real staging data: `POST
/deployed-products/search` (and anything that calls `SearchDeployedProducts` transitively,
which includes the customer-health `hasEolProduct` flag and its new `product` filter in
`apps/csm-portal/backend` -- see that repo's own `CLAUDE.md`) failed outright with a 500 for
any request whose result set included one specific real, synced shape: `deployed_product.update_level_info` is JSONB with no shape constraint at the
database level, and while the overwhelming majority of real rows are either `NULL` or a JSON
array (the only shape `json.Unmarshal(..., &[]domain.ProductUpdateEntry{})` can read), a real
minority on staging are a JSON object or a plain string. `SearchDeployedProducts`'s scan
returned that unmarshal error directly, failing the whole page -- not just the one malformed
row -- for any caller unlucky enough to have one of those rows land on their page. This broke
the customer-health summary endpoint **unfiltered**, for any account whose deployments happen
to include such a row, which is exactly the failure mode a live verification pass against
staging surfaced (a plain, no-filter request 500ing).

Fixed the same way this file's own `Updates` field is already documented elsewhere ("not
populated... deliberately left nil rather than guessed at" -- `product_version.update_level_info`
history): a row that can't be decoded into `[]domain.ProductUpdateEntry` is logged
(`slog.WarnContext`, the deployed product's id and the raw error) and left with `Updates`
unset, exactly like a row with nothing recorded at all, instead of failing the entire search.
`TestSearchDeployedProductsDescriptionAndUpdates` (the existing integration test for this
column) gained a third fixture row with an object-shaped `update_level_info` pinning this.

## SearchDeployments's permanent active-only filter missed real EOL product history

`SearchDeployments`'s SQL has always had a permanent, hardcoded
`d.is_active = TRUE` filter with no way to override it (see that query's own
long-standing doc comment) -- the right default for a general UI listing
(a deactivated deployment should simply stop appearing, permanently), but
wrong for a caller that needs to see every deployment's product history
regardless of its current active state. Found live: `apps/csm-portal/backend`'s
customer-health `hasEolProduct` risk flag was a false negative for a real
staging account whose only deployments carrying expired product versions
were all `is_active = false` -- confirmed directly against the database
(the account's two *active* deployments had zero deployed products at
all), not just inferred from the code.

`SearchDeploymentsRequest` gained `IncludeInactive bool
json:"includeInactive,omitempty"` -- additive, so every existing caller
(every general deployment listing, Usage Metrics included) that leaves it
unset/false gets byte-identical behavior; `deployment_repo.go`'s
`SearchDeployments` only applies the `is_active = TRUE` predicate when it's
false. `apps/csm-portal/backend`'s own `entityDeploymentsSearchRequest`
mirrors the field the same way, and only its customer-health
`projectHasEolProduct` sets it -- its project-detail view's own plain
"Deployments" list keeps a separate, `includeInactive: false` fetch, so
that list's unrelated active-only semantics are untouched. Verified both
with a real-Postgres RLS integration test
(`TestDeploymentRLSIntegration_IncludeInactive`: the flag surfaces an
inactive deployment without bypassing project-membership scoping) and
against the live staging account the bug was found on.

## Creating a deployed product on PostgreSQL (`POST /deployed-products`)

`deployedProductService.CreateDeployedProduct` writes it
(`DeployedProductRepository.CreateDeployedProduct`):

- **Number**: `next_series_number('IBITM')` (migration 0180), ServiceNow's own format. Synced deployed
  products already hold IBITM numbers and the sequence starts at 1 until the cutover seed has run, so
  before each create `ibitm_number_seq` is moved past the highest stored `IBITM` number, forwards only,
  as the system identity (under the caller's row-level security the maximum would be taken over what
  they can see). A number another writer took in between (a sync still running) fails the unique key;
  that one case is retried once, then answered 409.
- **Checks**: the four ids are UUIDs and the category valid, plus: the deployment belongs to `projectId` and the version to `productId`, both
  400. An internal caller skips row-level security, so these are checked in the repository, not left to
  the insert policy; a deployment the caller may not see reads as absent (400, so its existence is not
  revealed).
- **Who**: `created_by` is the caller's email from `x-user-id-token` (401 without it). A customer can
  create only in a project they are a registered contact of (`deployed_product_write`, migration
  100017). The insert policy's refusal is a 404; a 42501 that is not a row-level security refusal
  (the role lacks USAGE on `ibitm_number_seq`) is a 500, not "project not found"
  (`isRowSecurityRefusal`: the two share the SQLSTATE, only the message differs).

Tests: `TestDeployedProductService_CreateDeployedProduct_Postgres*`, `TestIsRowSecurityRefusal` and
`TestDeployedProductCreateIntegration` (`CASE_STATS_TEST_DSN`, a login that does not bypass row-level
security: numbering with an unseeded sequence, the refusals, a customer in and out of their project, and
the retry: a number committed by another connection between the advance and the insert is retried once
and succeeds, and taken before both attempts is a 409 that writes nothing; the test reaches in through
`SetBeforeDeployedProductInsert` in `export_test.go`, compiled into tests only).

## Air-gapped deployments (`deployment.air_gapped`)

Migration 0246 adds `deployment.air_gapped` (default false). An air-gapped deployment's products
cannot reach WSO2: the licence PCS issues for it ends its `secrets` string in the marker the
product reads as "do not publish online", and its usage arrives by uploaded report instead. This
replaces ServiceNow's hand-run licence script, which applied the marker only for one hard-coded
requester's email and recorded nothing.

- Set through `PUT /deployments/{id}/air-gapped` (`{"airGapped": true|false}`), **internal-only**,
  and the handler is not registered without a database. It has its own small
  repository/service/handler rather than going through `PATCH /deployments/{id}`, whose
  detail-vs-deactivate rules do not apply to it. `updated_by` is the x-user-id-token's email when present, else `internal-client`.
- Entity-service only knows internal vs customer callers; restricting it to a staff group is the
  portal backend's job. The CSM portal does this: its backend exposes the same
  `PUT /deployments/{id}/air-gapped` behind `PermWrite` (cs_engineer, admin), and the project's
  Deployments tab sets or clears it from a deployment's action menu.
- Read back as `airGapped` on `POST /deployments/search` results (`DeploymentView.AirGapped`), which is where PCS reads it from.

## SearchDeployments crashed on any page containing a NULL deployment.type

Reported live: `POST /deployments/search` failing with `cannot scan NULL into
*string`. `deployment.type` (migration 0018) has no `NOT NULL` constraint —
38 of 2859 rows are NULL on staging, checked live — but `DeploymentView.Type`
is a required (non-pointer) `DeploymentType` field on the wire, and
`deployment_repo.go`'s `SearchDeployments` scanned the column straight into
it. Fixed the same way as `CaseView.InternalID` (see that section above):
the wire contract stays a required string (every consumer already expects
that), only the scan side changes — `d.type::TEXT` now scans into a `*string`
local, and `stringOrEmpty(...)` (already used elsewhere in this file for the
identical class of fix) converts a NULL to `""` instead of crashing the whole
page. Verified directly against a real project with a NULL-type deployment on
staging: the search now returns all of that project's deployments, the
NULL-type ones as `"type": ""`.

**`/cases/{id}/tasks/search` (and every other `TaskService` method) is not a
bug — it's `unavailableTaskService`'s documented, deliberate 503** ("tasks
are not supported"). Checked directly
against staging: **no table matching `%task%` exists anywhere in the public
schema** — there is no Postgres-backed task storage at all to have a data bug
in. Implementing this would be a genuinely new feature (a migration + a real
`task_repo.go`), not a fix to something already wired up incorrectly — same
class of gap as `GlobalService.GlobalSearch`'s own "no Postgres
implementation" note elsewhere in this file.

## Product catalogue (products API)

The product and EOL data the wso2.com Support Matrix and Release Matrix publish (it used to come from the
retired wso2-product-service; csm-integration-service's CSM Product API (`integrations/csm-integration-service/internal/productapi`) serves that old read contract from here) is
part of the products API. `Product` and `ProductVersion` carry the catalogue fields, so
`POST /products/search` and `POST /products/{id}/versions/search` return them (existing fields and behaviour
unchanged: retired rows are still returned unless `excludeRetired`). The rest is `ProductCatalogService`
(`internal/service/product_catalog_service.go`) behind `ProductCatalogHandler`: `GET/PATCH /products/{id}`,
`POST /products`, `POST /products/{id}/versions`, `POST /product-versions/search`, `GET/PATCH
/product-versions/{id}`, `POST /product-versions/{id}/retire`, `/release-lines` (+ `/{id}`, `/{id}/retire`),
`GET /carbon-platform-history`, `GET /carbon-kernel-releases`. Tables: migrations 0270-0272
(`product_version` public/EOL columns, `product_version_carbon`, `release_line`, `carbon_platform_history`,
`carbon_kernel_release`). Registered only with a database
pool.

- **Who.** Reads: any internal caller (CSM staff tokens, allow-listed M2M clients). Writes: only csm-portal-backend
  (`id.ClientID == CSM_PORTAL_BACKEND_CLIENT_ID`) acting for a signed-in person (the email is the actor), the
  pattern "Portal banners" uses. csm-portal-backend's `PermManageProductCatalog` (`AUTH_PRODUCT_CATALOG_MANAGER_ROLES`)
  is the one catalogue-manager check; no second role list is kept here, so the two cannot disagree. Any other
  client, an M2M service forwarding a staff token included, is refused, and an unset `CSM_PORTAL_BACKEND_CLIENT_ID`
  refuses every write (the local compose stack leaves it unset, so catalogue writes are refused there, as banner
  writes are). The admin-gated siblings (rota, skills, schedule, case alert settings) still check `AUTH_ADMIN_ROLES`.
- **A write applies at once.** There are no drafts. A body carries only the keys being set (null clears).
  `prepareCatalogChange` validates it against a fixed field table (key → column, SQL cast, kind); the column
  names and casts come from that table, never the request. `ApplyChange` writes the rows in one transaction
  (`created_by` / `updated_by` / `retired_by` name the person); it returns the ids written and the service
  answers with the rows read back. There is no catalogue-specific audit: the platform's database-level audit
  covers these tables.
- **Wire formats.** Reads keep the existing conventions: dates are RFC 3339 timestamps, `currentSupportStatus`
  the uppercase enum text. Writes take `YYYY-MM-DD` and either case.
- **Public listings.** The feeds publish one row per version, but `product_version` has one row per
  deployment profile, so the profile rows of one listing share `public_id` (legacy ids kept; new listings take
  `product_version_public_id_seq`, from 1100). `POST /products/{id}/versions` creates every profile
  (`profiles`) of a new version in one transaction on one listing, under a row lock on the product, and refuses a
  profile the version already has (NULL profiles are distinct to the unique constraint, so it would not). A PATCH
  or retire of a live version row applies to all live rows of the version: its listing, or, without a
  `public_id`, the unpublished rows of the same product and version; on a retired row it touches only that row.
  `deploymentProfile` and `publicId` are row-only: `publicId` may only name a live listing of the same
  product and version, and a `deploymentProfile` the version already has (NULL included) is refused under the same
  product lock.
- **Error messages are in request terms.** The CSM portal shows a write's 400 reason to the user, so `changeError`
  maps each catalogue constraint to a field or rule (`catalogConstraintMessages`, `catalogColumnFields`) and never
  echoes `pgErr.Detail` or `pgErr.Message`.
- **Rules, checked in the write transaction on the rows as written** (`checkVersionRules`), so a body is always
  judged with the stored values it leaves alone: release <= earliest possible EOL <= EOL, announcement <= EOL, and
  a row on a public feed needs `public_abbreviation` or a product `code`, checked when a write publishes a row or
  sets its abbreviation (five legacy rows are published without one and stay editable); a product PATCH that
  clears the code is refused while it has published rows that rely on it. A listing's live rows must agree on the listing fields a write sets (all of
  them when a row joins a listing), so a listing split by the import on another field can still be edited.
- **Never delete a version.** Deployments, work items and change requests reference it (change requests by
  cascade). Retire sets `retired_on` on every live row of the listing; retired rows leave the feeds. A product
  cannot be retired.
- **csm-sync-service also writes `product_version`.** Every column added is nullable or defaulted, and the
  catalogue tables have no row-level security.

Tests: `product_catalog_service_test.go` (unit).
