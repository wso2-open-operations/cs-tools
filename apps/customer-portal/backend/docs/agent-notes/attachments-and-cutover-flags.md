# Stored attachments and data source cutover flags

Read when changing the stored attachment routes, a data source cutover flag, first-access registration after `GET /users/me`, or any project contact read or write (list, validate, add, update, remove), which carry the project admin check even when no flag changes.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Stored attachments (held by entity-service, in Azure Blob Storage)

Work item, comment-image and deployment attachments live in Azure Blob Storage, and **entity-service is the only
service that talks to it**: this backend holds no storage credential, imports no storage library and never sees a
storage key. A browser's chunk is forwarded to entity-service as it arrives and a download is streamed back from it;
entity-service keeps the access check (row-level security, with the caller's own token, which `entity.Client`
forwards as `x-user-id-token`), the size/type rules and the files. The handlers are
`internal/handler/stored_attachments.go` (start and delete, relayed) and `stored_attachments_blob.go` (the file routes, which forward bytes);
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
| `POST /attachments/upload` `{type, parentId \| projectId, name, contentType?, sizeBytes}` | create | relayed; only `attachmentId`, `maxBytes` and `directUpload` (true for a large file that may go straight to Azure through the signed links of `POST /attachments/{id}/upload-links`) come back. For `type: "comment"` exactly one of `parentId` (an existing work item) or `projectId` (a UUID; a draft description image uploaded before the case exists, linked at create) is required, else 400; a `work_item` upload may also carry `projectId` (a draft security report file, linked by `attachmentIds` on create; entity-service validates it); the body is forwarded untouched |
| `PUT /attachments/upload/{id}/chunks/{index}?type=` | create | checks the id, index, `type` and a declared length of at most 8 MiB, then forwards the bytes to entity-service (`PutStoredAttachmentChunk`); entity-service checks access again for every chunk |
| `GET /attachments/upload/{id}/chunks?type=` | create | the stored chunks, to resume (entity-service's answer, as it is) |
| `POST /attachments/upload/{id}/confirm` `{type, chunks}` | create | forwards only `type` and `chunks`: entity-service commits the blocks, reads the real size, runs the checks and removes a file it refuses |
| `GET /attachments/download/{id}/content?type=` | read | streams entity-service's response, single `Range` supported, always `attachment` + `application/octet-stream` |
| `GET /attachments/inline/{id}/content` | cases read | streams entity-service's response; only four image types are shown inline. Entity-service moves a description image from the project's drafts folder to its work item's on the first read after its case exists |
| `POST /attachments/delete` `{type, id}` | create (the module's delete is admin only; entity-service enforces uploader-only) | relayed: entity-service deletes the row (uploader only) and then the file |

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
- **The file client.** `entity.Client` has a second `http.Client` (`fileHTTP`) for these routes, with **no total
  timeout** (the ordinary 60 s one would cut off a large download or a slow chunk; `TestFileClientHasNoTotalTimeout`).
  Each file call is bounded by a deadline the handler puts on its context (`attachmentChunkDeadline` 10 min per
  chunk, `attachmentStreamWriteDeadline` 30 min per download), and the handler extends the server's read and write
  deadlines for the same calls. Only the file's own headers are passed on (`streamedHeaders`);
  `X-Content-Type-Options: nosniff` and a sandboxing CSP are always set here too. A 416 from entity-service becomes
  `entity.RangeNotSatisfiableError` so its `Content-Range` reaches the browser.

**Limits.** `GET /attachments/limits` relays entity-service's `{maxFileBytes, maxInlineImagesTotalBytes}` untouched, for any
signed-in caller (no module permission). Unlike the other answers it is sent with `Cache-Control: private, max-age=300`.

**Direct links for large files.** When entity-service has direct transfers on, the upload start answers
`directUpload: true` for a large file, and two more routes relay entity-service's signed links untouched:
`POST /attachments/{id}/upload-links?type=` (one write-only link per chunk) and
`POST /attachments/{id}/download-links?type=` (a read-only download link). The permission is the create action of the attachment type's module to get upload links, its read action for a download link; entity-service does the access
check. The links are credentials: the answers are never cached and neither the links nor the answers are logged
(a failed call logs only a summary of the error). The chunk route and the content route stay, as the fallback.

**Config.** None of this backend's own: `AZURE_STORAGE_*` belong to entity-service. The orphan-file cleanup
(`POST /attachments/uploads/cleanup`) is entity-service's too.

## ServiceNow-to-CSM cutover flags

Flags named `CSM_MIGRATION_*` are the switches for the cutover onto the CSM database. They are **on unless the environment value is `false`** (trimmed, any case), so an unset flag is on. Set `false` to go back to the pre-cutover path: the guarded block is then never entered, so no client is built and no request leaves the process.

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
- **Bulk change** (`POST /projects/{id}/memberships/bulk`, `contacts_bulk.go`): one action over up to 10 `membershipIds`, answered 200 with a per-contact `ok`/`failed`/`skipped`. It adds to the single routes and changes none of them. The caller is authorized once (`requireProjectAdmin`), then the ids go to entity-service's bulk route in batches of 5 (each batch stays well inside the entity client's timeout, and entity-service writes them one at a time), on a context detached from the request like the other writes. No new batch starts after 45s (the rest are `skipped`, safe to resend); a batch whose call timed out is reported failed with "result not known, refresh"; a refusal of the first batch is the answer itself. `update_roles` needs at least one role, so a bulk edit never strips every role. Needs entity-service's bulk route deployed first (until then a 404 from it is the answer).
- **Resend invitation** (`POST /projects/{id}/memberships/{membershipId}/resend-invitation`; the old `{email}` path form is deprecated) exists only on the new path, so with the flag off it answers `404` rather than pretending to have resent anything.
- **Roles change vocabulary at the boundary.** The portal's wire contract is four booleans; entity-service takes the raw Salesforce `Role__c` labels. `internal/dto/membership_roles.go` is the only place the two meet, and its labels must equal entity-service's own constants exactly, because Salesforce matches the picklist by literal string.
- **The contact list is read from the CSM database too.** `GET /projects/{id}/contacts` calls entity-service `POST /projects/{id}/contacts/search`, paging through its 50-row limit, instead of the onboarding service's live Salesforce query. The database row has no integration-user flag, no split first and last name and no account block, so `dto.MapEntityProjectContact` splits the name at its first space, reports `isCsIntegrationUser` as false and omits the partner badge.
