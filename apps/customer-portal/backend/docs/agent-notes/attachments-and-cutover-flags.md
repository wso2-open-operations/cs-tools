# Stored attachments and data source cutover flags

Read when changing the stored attachment routes, a data source cutover flag, first-access registration after `GET /users/me`, or any project contact read or write (list, validate, add, update, remove), which carry the project admin check even when no flag changes.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Stored attachments (Azure Blob Storage, authorized by entity-service)

Work item, comment-image and deployment attachments are stored in Azure Blob Storage. This service holds the
Azure credentials and moves the bytes (`internal/handler/stored_attachments_blob.go`, `libs/azblobstore`);
entity-service never touches a file. It keeps the access check (row-level security), the size/type rules and the
storage key, and hands the key to this service on calls the browser cannot make
(`/attachments/upload/{id}/authorize`, `/attachments/locate`, `/attachments/inline/{id}/location`). **The key is
for this process only: it is never put in a response, a header or a log.** The handlers are
`internal/handler/stored_attachments.go` (start and delete, relayed) and `stored_attachments_blob.go` (bytes);
the entity-service calls are in `internal/entity/stored_attachments.go`.
They are the only attachment routes besides the two listings (`GET /cases/{id}/attachments`,
`GET /deployments/{deploymentId}/attachments`, which read entity-service's `POST /attachments/search`). There is no
base64 or ServiceNow attachment path: files go to Azure in chunks, for cases, deployments and comment images alike, and
a security report's files are uploaded FIRST, as drafts of the project (`POST /attachments/upload` with `type: "work_item"`
and `projectId`), and `POST /cases` names them in `attachmentIds` (entity-service checks and links them, and refuses a
security report with none); every other case is created first and its files are uploaded afterwards. `cmd/server/stored_attachment_routes_test.go` registers the routes on one mux, since Go's mux panics at
startup on an ambiguous pair.

| Route | Module / action | Does |
|---|---|---|
| `POST /attachments/upload` `{type, parentId \| projectId, name, contentType?, sizeBytes}` | create | relayed; only `attachmentId` and `maxBytes` come back. For `type: "comment"` exactly one of `parentId` (an existing work item) or `projectId` (a UUID; a draft description image uploaded before the case exists, linked at create) is required, else 400; a `work_item` upload may also carry `projectId` (a draft security report file, linked by `attachmentIds` on create; entity-service validates it); the body is forwarded untouched |
| `PUT /attachments/upload/{id}/chunks/{index}?type=` | create | authorize, then Put Block (<= 8 MiB, index within the size limit) |
| `GET /attachments/upload/{id}/chunks?type=` | create | the stored chunks, to resume |
| `POST /attachments/upload/{id}/confirm` `{type, chunks}` | create | authorize, commit, read the stored size, ask entity-service to confirm; a refusal (4xx but 401, 408, 409, 429) deletes the file |
| `GET /attachments/download/{id}/content?type=` | read | locate, then stream, single `Range` supported, always `attachment` + `application/octet-stream` |
| `GET /attachments/inline/{id}/content` | cases read | locate, then stream; only four image types are shown inline A description image still in the project's drafts folder comes back with `relocateTo`: the first read after its case exists copies the file to the work item's `inline_attachments` folder, calls entity-service `POST /attachments/inline/{id}/relocated`, then removes the draft copy (`relocateInlineImage`); on any failure the draft file is read instead and nothing is lost. |
| `POST /attachments/delete` `{type, id}` | create (the module's delete is admin only; entity-service enforces uploader-only) | locate, entity-service deletes the row (uploader only), then the file is removed best effort |

- **Entity-service decides who may see an attachment** (Postgres row-level security), so these handlers add no
  `authorizeAttachmentAccess`-style lookups. The only check here is the portal's module permission, which depends
  on the body's `type` (cases for `work_item`/`comment`, deployments for `deployment`), so it is made in the
  handler through `middleware.CheckPermission` (the body-aware twin of `RequirePermission`) instead of at
  registration. An unknown `type` is a 400 before anything is called.
- **Bodies are relayed as raw JSON** and entity-service validates them; the field is `type`, not `kind`.
- **Errors keep their status** (400/401/403/404/409/503 through `mapUpstreamError`); 429, which entity-service
  returns when a caller makes too many requests, is passed through by `mapStoredAttachmentError`.
- **Inline images are streamed, never buffered**, with one of the four image types or
  `application/octet-stream`, `nosniff`, a sandboxing `Content-Security-Policy`, `Content-Disposition: inline`
  and `Cache-Control: private, max-age=300`. The webapp uses the route as the `<img src>`: the session
  authenticates it and entity-service checks access on every load.

Config (all required at startup; the service exits if the container cannot be reached): `AZURE_STORAGE_ACCOUNT` and
`AZURE_STORAGE_CONTAINER`, plus how to sign in: **an Entra app (recommended)**,
`AZURE_TENANT_ID` + `AZURE_CLIENT_ID` + `AZURE_CLIENT_SECRET`, with the role "Storage Blob Data Contributor" on the
container only; or `AZURE_STORAGE_KEY` (the account's shared key, full control of the account); or
`AZURE_STORAGE_CONNECTION_STRING` (Azurite). Optional `AZURE_STORAGE_ENDPOINT` for Azurite. The secret and the key live in
the secret store, never in the repo or a log. With a container-scoped role the container must already exist: the backend only checks it is reachable at startup, and creates it only when `AZURE_STORAGE_CREATE_CONTAINER=true` (Azurite, development).
`libs/azblobstore` is a separate Go module, required by version (`libs/azblobstore/v0.1.0`). Not done yet: the job
that deletes orphan files (`POST /attachments/uploads/cleanup`, then `.../acknowledge`).

**Releasing `libs/azblobstore`:** a change to the library reaches this backend only through a version tag. Merge the
library change to `main`, tag a commit on `main` as `libs/azblobstore/vX.Y.Z` and push the tag, then run
`go get github.com/wso2-open-operations/cs-tools/libs/azblobstore@vX.Y.Z` and `go mod tidy` here and commit `go.mod`
and `go.sum`. `apps/csm-portal/backend` and `apps/customer-portal/backend` must move to the same version together. The
full steps are in `libs/azblobstore/README.md`, "Releasing a new version". Never move or delete a published tag.

## ServiceNow-to-CSM cutover flags

Flags named `CSM_MIGRATION_*` belong to the migration off ServiceNow onto the CSM database. They are **opt-in** — on only when the environment value is exactly `"true"` — and off in every environment until cutover day, which is a config change rather than a release. "Off" is stronger than "does nothing": the guarded block is never entered, so no client is built and no request leaves the process, and the portal's behaviour is bit-for-bit what it is today. Don't add one that defaults on, and don't fold one into an existing `!= "false"` killswitch, whose default is the opposite.

`CSM_MIGRATION_FIRST_ACCESS_ENABLED` (`UserHandler`) — after `GET /users/me` has written its response, calls entity-service `POST /users/me/memberships/register`, which completes onboarding for any membership of the caller still in state `INVITED`: it clears the contact's Salesforce "Locked Out" flag, sets the membership to `REGISTERED` and refreshes the CSM database. Three deliberate properties, all of them load-bearing:

- **It runs after the response.** `GetMe` writes the profile first and only then starts the call, on `context.WithoutCancel(r.Context())` with its own timeout, so it can neither delay the profile nor be killed when the request ends.
- **Its failure is a log line.** entity-service being down — or not registering the route at all, which is the normal state before cutover — must be invisible. The Salesforce event that follows an invitation reaches entity-service by its own path anyway, so nothing is lost.
- **It is a no-op for almost every call.** The profile is loaded on every page, but entity-service answers immediately for a caller with nothing `INVITED`, which is every caller after their first sign-in.

The portal deliberately does **not** write to Salesforce itself for this. entity-service already holds the Sales Entity client and the ingest, so the logic lives there and the portal stays free of Salesforce write credentials.

`CSM_MIGRATION_PORTAL_CONTACTS_ENABLED` (`ContactHandler`) — moves project contacts off the pre-cutover onboarding service: the contact list and the admin check read the CSM database, and the writes go to entity-service, which updates Postgres and Salesforce in one transaction. It is one flag on purpose: the admin check behind every write reads the same list, so the list and the writes must never point at different sources. The invite pre-check (`POST /projects/{id}/contacts/validate`) follows it too: on, it calls entity-service's dry run `POST /projects/{id}/contacts/validate` (same `InvitationValidator` as the invite, no writes) after `requireProjectAdmin`, and maps the verdict onto the unchanged webapp contract (200 + `isContactValid`, 409 with the fixed conflict message, 403/400 with entity-service's user-facing message; a failed check gets a generic message via `mapUpstreamError`).

- **Invite, role change and remove** each have both paths. Off, they take the pre-cutover path unchanged, so the rollback is this flag. The flag is ANDed with the entity client being non-nil, so a misconfiguration cannot select a path with no client behind it.
- **An INTERNAL-type user's own Admin contact has the customer-admin privileges on that project, whatever their global role; external users are unchanged.** `PATCH /projects/{id}` (AI and verification settings; `PatchProject`) and the registry-token admin powers (`RegistryHandler.isAdminFor`: service tokens, other users' tokens, all-token search/delete/regenerate) accept a global `customer_admin` (registry: also `partner_admin`) or, only when `GET /users/me` says `userType` is INTERNAL, the caller's own non-deactivated `ADMIN` contact row on that project (which also ties them to it). An external user without the global role is refused there, as before. A read-only account owner is an admin only through that Admin contact, never through a global role. Contact writes (`requireProjectAdmin`) are unchanged. The `PATCH` route uses `middleware.RequirePermissionOrDefer`: a caller holding `projects:update` is let through with the granted action recorded (`GrantedActionFromContext`), any other caller is let through unrecorded and `PatchProject` then requires the project Admin contact, so a route that defers must keep its handler check unconditional. On an Internal App Support project the global role never counts: only the project's own `ADMIN` does (the configured WSO2 `adminRole` still counts for the registry). If the project-contact read fails, `isAdminFor` falls back to non-admin (logged) so an owner can still list, delete or regenerate their own token; it never grants admin on an unknown answer.
- **Adding a user to an Internal App Support project takes the name from SCIM, not the form.** With portal contacts on, `POST /projects/{id}/contacts/validate` and `POST /projects/{id}/contacts` read the project's `subscriptionType` (one `GetProject`) after `requireProjectAdmin`, and only for `internal_app_support` call SCIM `SearchUserWithName` for the email. Validate answers `contactDetails` with the SCIM first and last name, so the webapp shows them read-only; create overwrites the body's names with the SCIM ones (never trusts the browser). No SCIM user, a missing first or last name (the webapp needs both), or a SCIM failure is a 400 with a fixed message, as in the CSM portal's Add User. entity-service then adds the person as REGISTERED at once, creating the user only if missing and keeping an existing user's stored name, and sends the same "added to the project" email as the CSM portal. Other project types are untouched and never call SCIM; if the project read fails it is logged and the add takes that same flow, so this check never blocks an add. `ContactHandler.WithIdentityLookup` wires it; unset, nothing changes. Only `SearchUserWithName` requests the SCIM `name` attribute; the plain `SearchUser` (profile and phone) is unchanged.
- **The portal authorizes every write itself.** entity-service only checks that the caller is an allow-listed internal client, so `requireProjectAdmin` refuses with `403` unless the caller is an admin by either signal and also has an active membership on the project being changed. The signals are the global account admin role (`customer_admin` or `partner_admin`, from `GET /users/me`) or the project-level `ADMIN` role on the caller's own, non-deactivated contact row in that project's list. On an Internal App Support project the global role does not count (one `GetProject` read of `subscriptionType`, made only when the caller holds it): only the project's own `ADMIN` does. The membership check is required in every case and is what ties an admin to a project, since `user_role` has no project column. The contact list keeps two separate flags: `isCsAdmin` is the project `ADMIN` role only and is the editable one (the webapp sends it back on edit), while `isAccountAdmin` is read-only and true when the contact row's `accountRoles` has an account admin role; it is never read on the write path. The Admin badge, `isCsAdmin || isAccountAdmin`, is for the UI to compose. Never add a write on this path without it. When this path is on, the route middleware for the five contact write routes (`middleware.RequireRolesOrDefer`, chosen in `registerContactRoutes` from `ContactHandler.PortalContactsEnabled()`) defers to that check, so a project-only admin reaches the handler; the internal-write-role gate still applies first. On the legacy path the routes keep `middleware.RequireRoles` and still require the account-level role.
- **Writes outlive the request.** Each entity-service write runs on `entityWriteContext`: the request's values without its cancellation, bounded by `entityWriteTimeout`. A closed tab or dropped connection must not abandon a write that has already reached Salesforce. When the invite outlasts the entity client's 25-second timeout, `CreateProjectContact` answers `202` with `status: PROCESSING` instead of an error, because entity-service keeps going and commits; the webapp keeps the row pending and refreshes the list. Role change, remove and resend still report a timeout as an error.
- **Resend invitation** (`POST /projects/{id}/contacts/{email}/resend-invitation`) exists only on the new path, so with the flag off it answers `404` rather than pretending to have resent anything.
- **Roles change vocabulary at the boundary.** The portal's wire contract is four booleans; entity-service takes the raw Salesforce `Role__c` labels. `internal/dto/membership_roles.go` is the only place the two meet, and its labels must equal entity-service's own constants exactly, because Salesforce matches the picklist by literal string.
- **The contact list is read from the CSM database too.** `GET /projects/{id}/contacts` calls entity-service `POST /projects/{id}/contacts/search`, paging through its 50-row limit, instead of the onboarding service's live Salesforce query. The database row has no integration-user flag, no split first and last name and no account block, so `dto.MapEntityProjectContact` splits the name at its first space, reports `isCsIntegrationUser` as false and omits the partner badge.
