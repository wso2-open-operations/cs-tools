# Token validation and caller-scoped access

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Token validation and caller-scoped access

_Also read, for staff who use the customer portal: the `x-scope-to-memberships` and `x-view-all-read-only` scope rules are in the "Staff on the customer portal" item of [What is logged](audit-log.md#what-is-logged)._

entity-service used to read `x-user-id-token` without verifying it and had no
notion of "what may this caller see" -- in Phase 1 ServiceNow applied that via
the forwarded token, so moving to Postgres removed the only enforcement. This
adds it back, in entity-service (next to the data), not in each caller.

**Token validation (`internal/auth`)** mirrors `apps/csm-portal/backend`'s
validator (`golang-jwt/jwt/v5` + `keyfunc/v3`, same versions), against
**Asgardeo** (not Choreo). Two tokens can arrive on the same request:
- `x-user-id-token`: the user token a portal backend forwards (the end user's ID
  token, or the gateway-minted assertion during the gateway transition). Checked
  for signature, expiry, its issuer (one entry of `AUTH_ISSUERS`, else the single
  `AUTH_ISSUER`; each verified only against its own JWKS), a binding to
  `AUTH_USER_TOKEN_AUDIENCES` (an `aud` among them; a token with no `aud` only
  from an issuer entry with `bindByClientId` true, and only when its
  `client_id`/`azp` is one of them), and an `email` claim.
- `x-jwt-assertion`: the calling application's client-credentials assertion
  (every backend, including csm-integration-service, sends one -- it's the
  only token a pure machine-to-machine caller ever sends). **Decoded only,
  never signature/issuer/expiry-verified** (`Validator.ExtractClientID`) --
  its `client_id` (else `azp`) claim is trusted at face value as the client
  id. This mirrors `apps/csm-portal/backend`'s own `x-jwt-assertion` handling,
  which runs with signature verification off in every Choreo deployment, not
  just locally: this token is minted by the gateway in front of the service
  after it already authenticated the caller by its own means, over a path
  this service already trusts. Re-verifying it against Asgardeo's JWKS was
  tried first and caused a real outage -- a JWKS refresh rate-limit/lookup
  failure rejected every internal caller -- and added no real security either,
  since the client id is only ever checked against the deployment-controlled
  deployment-controlled `M2MClientIDs`/`CSMPortalBackendClientID`/
  `CustomerPortalBackendClientID` configs, never used as a capability grant
  derived from an unproven claim. No audience check either way.

**Always on -- there is no config flag to disable it.**
`AUTH_USER_TOKEN_AUDIENCES` is required, and so is at least one trusted issuer:
either the single `AUTH_ISSUER`/`AUTH_JWKS_URL` pair or the `AUTH_ISSUERS` list
(when `AUTH_ISSUERS` is set the single pair is not required). `config.Validate`
rejects startup otherwise, and these settings govern `x-user-id-token`
validation; they play no part in reading `x-jwt-assertion`, which is never
checked against them. Only asymmetric algorithms are accepted for `x-user-id-token` (an
HS256 token "signed" with the public key is rejected -- there is a test). A
`x-user-id-token` that is **present but invalid is always a 401 on every
route**, never downgraded to "no token": that would turn a forged user token
into an anonymous request. `x-jwt-assertion` is rejected only when it can't
even be decoded, or carries neither a `client_id` nor an `azp` claim. A
request with no tokens at all passes through the middleware; whether that's
acceptable is decided per endpoint (see below).

Two things learned the hard way, both mirrored from/corrected against the CSM
backend: Asgardeo publishes JWKS `x5c` certs Go 1.23+ refuses to parse, so the
JWKS transport strips `x5c` (`x5c_transport.go`); and `keyfunc` does **not**
fail when the JWKS URL is unreachable at construction -- it logs and retries in
the background, which would leave a misconfigured deployment up rejecting every
token. `NewValidator` therefore fails unless at least one key actually loaded,
and `NewRouter` panics on that error at startup.

**Who may see what (`AccessService.ResolveScope`)**. The decision comes from
the *validated* identity, never from a list the caller sends, and applies the
same way everywhere it's wired (see "Where this is actually enforced" below):

| Request carries | Result |
|---|---|
| no verified identity (only possible if the auth middleware was left out of the chain -- a bug) | 503 -- never scope from an unverified token |
| `x-jwt-assertion` client id is `CustomerPortalBackendClientID` | **always** resolved from `x-user-id-token` (row below) -- checked first, never unconditionally trusted, no matter what else this id is also (mis)configured into |
| `x-jwt-assertion` client id is `CSMPortalBackendClientID` AND `x-user-id-token`'s email ends in `CSMPortalUserDomain` | **everything, unconditionally** |
| `x-jwt-assertion` client id is `CSMPortalBackendClientID` but the email does NOT match the domain (or there's no user token at all) | 403 -- refused outright, not resolved some other way |
| `x-jwt-assertion` client id is in `M2MClientIDs` | **everything, unconditionally** -- regardless of any `x-user-id-token` the same request also carries |
| none of the above, user token, `user_type` INTERNAL (all active rows for the email) | everything |
| none of the above, user token, EXTERNAL (customer) | only projects where their email is a `REGISTERED` `project_contact`, and the cases in them; none registered = an empty result, never "no filter" |
| none of the above, user token, inactive / SYSTEM / NOT_AVAILABLE / unknown email | 403 |
| none of the above, no user token | 401 -- no legitimate caller to resolve |

**`M2MClientIDs`/`CSMPortalBackendClientID` win outright once matched -- there
is no comparison with the user token's own scope.** A user token an M2M
caller forwards (if any) is used only for attribution elsewhere
(`created_by`/`updated_by`), never for scoping -- not even to widen or
narrow anything; `CSMPortalBackendClientID`'s path does carry the forwarded
email into `AccessScope.ViewerEmail` for the same attribution purpose, since
that path always has one (the domain check requires it). This is simpler
than an earlier revision of this design (a "rescue" that only kicked in for
an *unknown* forwarded email, deferring to the user's own scope otherwise):
once real deployments settled on which callers are genuinely internal, there
was no longer a case where an internal client legitimately forwards a real
customer's token, so the extra nuance was removed. `AccessRepository` is
never even queried on the `M2MClientIDs`/`CSMPortalBackendClientID` paths
(there is a test asserting zero DB calls).

`user.email` is **not unique** (staging shares emails across rows), so on the
non-internal-client path rows are combined conservatively: internal access
needs every active row to be INTERNAL; an email that is also an EXTERNAL
customer is scoped as a customer. `user.is_active` NULL counts as active.
`project_contact` states other than `REGISTERED` (INVITED, RE-INVITED,
DEACTIVATED) grant nothing -- **staging data caveat**: at the time of writing
only 97 REGISTERED contact rows covered 68 of ~1956 projects (260 INVITED), so
customer results are limited by how much has been synced; flip the state in
`access_repo.go` if INVITED contacts should count.

**A related, separate gap surfaced while building this, not yet fixed**:
`recompute_user_type()`'s trigger (migration 0011) classifies only the
`admin` and `internal` Asgardeo/SN roles as `user_type = INTERNAL` -- a person
whose only role is `agent` ends up `NOT_AVAILABLE` and is denied here even
though they *do* have a `user` row. Whether `agent` should count as internal
is a product decision, not something to guess at here.

**Three separate configs classify a client-credentials caller**, deliberately
not one shared allow-list -- see `AccessClientConfig`'s own doc comment:

- **`M2MClientIDs`** (`M2M_CLIENT_IDS`, config.go's `ParseInternalClientIDs`)
  is a plain comma-separated set of client ids for pure machine-to-machine
  callers -- no human in the loop at all (the GitHub webhook
  delivery/service-request handlers, the Salesforce partner ingest, and
  similar). No `clientId=role` grammar, no "delegate" role: those existed in
  an earlier revision, when a caller that always forwards a user token
  needed a role distinct from one that sometimes doesn't -- superseded by
  the two singular configs below once it became clear those callers
  (apps/csm-portal/backend, apps/customer-portal/backend) needed
  fundamentally different treatment, not just a different list entry. Which
  real client ids belong in `M2MClientIDs` is a deployment decision this
  file doesn't prescribe.
- **`CSMPortalBackendClientID` + `CSMPortalUserDomain`** (`CSM_PORTAL_BACKEND_CLIENT_ID` /
  `CSM_PORTAL_USER_DOMAIN`, singular): `apps/csm-portal/backend`'s client id,
  unrestricted only with a matching-domain forwarded user email -- see the
  decision table above. Must be set together or not at all
  (`config.Validate`).
- **`CustomerPortalBackendClientID`** (`CUSTOMER_PORTAL_BACKEND_CLIENT_ID`,
  singular): `apps/customer-portal/backend`'s client id, checked FIRST and
  always resolved from the forwarded user token -- this is the structural fix
  for the deployment mistake the three-config split exists to prevent: a
  customer-facing BFF's client id ending up with unconditional,
  RLS-bypassing access to every project and case for every customer. Because
  `CustomerPortalBackendClientID` is checked before `M2MClientIDs` or
  `CSMPortalBackendClientID`, even pasting this same id into `M2MClientIDs`
  by mistake has no effect -- there is no shared list it could land in that
  grants it anything. `config.Load` logs a `slog.Warn` if it finds this id
  (or `CSMPortalBackendClientID`) also present in `M2MClientIDs` anyway, as a
  hygiene signal, and `config.Validate` rejects `CSMPortalBackendClientID ==
  CustomerPortalBackendClientID` outright at startup (an unambiguous
  copy-paste mistake no ordering can resolve).

**Suspended and restricted projects (`x-exclude-suspended-projects`).** Like `x-scope-to-memberships`, the customer portal backend's client id alone
can send `x-exclude-suspended-projects: true`, and it only narrows. `AccessService.ResolveScope` then lists a customer's (or an internal user's contact)
projects through `RegisteredProjectIDsExcluding`, leaving out those whose `project.wso2_closure_state` is `SUSPENDED`, and records the states in
`SearchScope.ExcludedClosureStates`, which makes `viewerProjectIDsStatement` use `setViewerProjectIDsExcludingSQL` so row level security leaves the
projects' rows out as well (the states are a bound `text[]` parameter, `excludedClosureStatesPredicate`). Every read or write behind `scope.ProjectIDs` or
`app.viewer_project_ids` (cases, comments, attachments, deployments, deployed products, conversations, change requests, time cards) then leaves that
project out. A by-id read or a write (`GET /projects/{id}`, `GET /cases/{id}`, a `PATCH`) answers 404 for it; a search (`POST /cases/search`,
`POST /projects/search`, global search) answers 200 with that project's rows left out, so a client must not read an empty search result as "not found". **A restricted project can be read but not changed:** `callerIdentityMiddleware` sets `Identity.ExcludeRestrictedProjects` for any
request that is not a plain read (`isReadRequest`: GET, HEAD, OPTIONS, and a POST to a search-style route; anything else is a write, so a new write route
is covered by default) and that carried the header, and `RESTRICTED` is then left out of the scope too. A read keeps a restricted project. An unrestricted
scope (staff, M2M, the CSM portal backend) ignores both. The portal backend omits the header only on the few reads that must show a project is suspended
(the profile, the project and its filters and features, the project list). A new place that lists a caller's projects must use
`excludedClosureStatesPredicate` when the scope asks for an exclusion.

**Security and compliance cases (`x-hide-security-cases`).** The CSM portal backend's client id alone can send `x-hide-security-cases: true`, and it only
narrows. `ResolveScope` sets `SearchScope.HideSecurityCases` for that client, `setCallerIdentity` and `queueIdentity` put it in `app.hide_security_cases`, and
migration `100039` reads it: `work_item.is_security_compliance` (kept true to `case.issue_type = SECURITY_OR_COMPLIANCE` by a trigger on `case`) and
`case.issue_type` are hidden by RESTRICTIVE policies, and so is every table that hangs off a work item (`comment`, `work_item_activity`, `case_attachment`,
`work_item_watcher`, ...), because their permissive policies let an internal session through without looking at `work_item`. A new table that holds a work
item id and has row level security must be added to the list in that migration. `WithSystemIdentity` keeps the flag, so escalating inside a request does not
widen it. The backend decides who may see these cases (`PermViewSecurityComplianceCases`), so the roles are not configured here. An account owner is let through for their own accounts' cases:
`viewer_owns_project` (same migration) matches `app.viewer_email` to the five owner columns of the project's account (active INTERNAL user, account not deleted, project active), and both
hiding policies call it. A hidden caller who is not the owner cannot make a case
security or compliance (the trigger's update is refused). Tables without row level security (`sla`, `work_item_feedback`, ...) are not covered; they are reached through the case.

### Row level security and code without a request

The same scoping is enforced a second time by row level security (`migrations/1NNNNN_*.sql`). The policies read `app.is_internal` and `app.viewer_email`, which
`repository.Scoped` sets in the same transaction as the statement. With neither set, a policy matches nothing: a `Scoped` call returns `ErrNoCallerIdentity`,
but SQL sent on the raw pool reads zero rows from a protected table without any error. A background job or startup task must use
`repository.WithSystemIdentity(ctx)`. Verify access behaviour as a `NOSUPERUSER NOBYPASSRLS` role (as `.github/scripts/entity-service/test-db-setup.sh` creates),
because a superuser skips every policy.

### Where this is actually enforced

`AccessService` is wired into, and enforced by:
- `POST /search` (global search) -- projects match name/key, cases match
  number/subject/WSO2 id/description (case-insensitive, LIKE metacharacters
  escaped so `%` and `_` are literal); results are limited to `project`/
  case-like work items; `sortBy` accepts `name`/`createdOn`/`updatedOn` only
  (mapped to fixed columns, never interpolated). Case `state`/`severity` use
  the raw enum labels as id and label (same vocabulary as project metadata).
  `activeChatsCount`/`actionRequiredCount`/`outstandingCount` on each project
  are the figures the project's own dashboard shows, computed for the page of
  projects returned (see "Project list counts on `POST /search`" below). They
  used to be hard-coded 0 on Postgres, so the customer portal's project list
  showed 0 in all three columns.
- `GET /projects/{id}` / `GET /cases/{id}` -- a project or case outside scope
  is a 404, indistinguishable from one that doesn't exist at all (never a 403
  that would reveal it exists). The scope filter is folded straight into the
  `WHERE` clause (`ProjectRepository.GetProjectByID`/`CaseRepository.
  GetCaseByID`'s new `scope SearchScope` parameter) rather than fetched-then-
  checked, so this is one query either way.
- `POST /projects/search` / `POST /cases/search` -- the scope's project list
  is ANDed into the query **independently** of whatever project filter the
  request itself carries (`SearchCasesRequest.Filters.Filters`'
  `projectId`/`in`, if present): a scoped caller explicitly asking for a
  project outside their own scope gets zero rows, never someone else's data,
  and gets the same narrowing even with no project filter of their own.

**Deploy prerequisite: machine-to-machine callers.** Any service that calls a
scoped endpoint directly with only a client-credentials token (no
`x-user-id-token`) gets a 401 unless its client id is in `M2MClientIDs`.
Before rolling this out, list every direct
service-to-service caller of `GET /projects/{id}`, `GET /cases/{id}`,
`POST /projects/search`, `POST /cases/search` and `POST /search` and add the
ones that should have unconditional access. A caller that reaches entity-service
*through* another service is identified by that other service's client id, not
its own.

The product-consumption provisioning routes (`GET`/`POST
/projects/{id}/consumption/status`, `PATCH`/`POST /projects/{id}/consumption`) are
**internal callers only** (`internalOnly`), not project-scoped: the status carries the
project's client secret and HMAC secret keys and the update replaces them, so even a
member of the project must not read or change them. Their one caller is the
subscription service (`choreo-subscription-on-project-create`), whose client id must
be in `M2M_CLIENT_IDS`; customers reach provisioning only through it (customer
portal backend → subscription service).

**Not yet wired**: every other project/case-adjacent read (comments,
time cards, attachments, conversations, change requests,
call requests, catalogs, instances, etc.) still does no per-caller scoping --
the auth middleware validates tokens on every route, but only the operations
above actually call `AccessService`. Extending it further is follow-up work,
not done in this pass.

**Exception, added later**: `POST /escalations` / `POST /cases/{id}/escalations`
(`EscalationService.CreateEscalation`) DOES call
`AccessService.ResolveScope` and authorizes `caseId` through
`CaseRepository.GetCaseByID` before mutating anything -- an out-of-scope
case is a `NotFoundError`, same convention as the by-id reads above. This was
wired in specifically because CreateEscalation MUTATES a case (escalate/
de-escalate) and returns its details, unlike the read endpoints still listed
above as not-yet-wired. Every OTHER case mutation (`UpdateCase`, `AddCaseTag`,
`AcknowledgeCase`, `CreateCaseComment`, ...) remains unscoped -- this is a
narrow, deliberately inconsistent fix for one endpoint under active review,
not a decision that case mutations are scoped now.
