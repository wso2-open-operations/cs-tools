# Attachments

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Attachment files (Azure Blob Storage, held here)

Work item, comment-image and deployment attachment files (`work_item_attachment`,
`comment_attachment`, `deployment_attachment`; `case_attachment` is an older table: nothing writes it and
nothing lists it any more, existing rows are only moved with their ticket) live in Azure Blob Storage, and
**this service is the only one that talks to it** (`libs/azblobstore`, `service.StoredAttachmentFileService`
in `stored_attachment_files.go`). The portal backends (`apps/customer-portal/backend`,
`apps/csm-portal/backend`) forward a browser's bytes to the routes below and stream the answer back, and
`integrations/csm-notification-service` reads an email's images the same way; none of them holds a storage
setting or a storage key. This service also keeps the access checks (the caller's own row-level security),
the three attachment tables, the size and type rules, and the storage key layout (`filestore.Key`, the same
layout the migrated files use).

**Storage settings** (all optional together; `Config.Validate` refuses a partial set): `AZURE_STORAGE_ACCOUNT`
and `AZURE_STORAGE_CONTAINER`, plus how to sign in: **an Entra app (recommended)** `AZURE_TENANT_ID` +
`AZURE_CLIENT_ID` + `AZURE_CLIENT_SECRET` with the role "Storage Blob Data Contributor" on the one container, or
`AZURE_STORAGE_KEY`, or `AZURE_STORAGE_CONNECTION_STRING` (Azurite). Optional `AZURE_STORAGE_ENDPOINT` (Azurite) and
`AZURE_STORAGE_CREATE_CONTAINER=true` (development only: creating a container needs account-level rights). Unset,
the file routes answer 503 and everything else works. An unreachable container at startup is **logged, not
fatal** (this service serves the whole platform; each transfer reports its own failure). The secret lives in the
secret store, never in the repo or a log. `ATTACHMENT_MAX_CONCURRENT_TRANSFERS` (default 32) bounds the chunks
and downloads in flight; one over the limit is refused with a 429 and retried by the portal, so a burst of
large uploads cannot take every connection from the rest of the API.

Routes, registered only when `db != nil` (otherwise 404): `POST /attachments/upload`,
`PUT /attachments/upload/{id}/chunks/{index}`, `GET /attachments/upload/{id}/chunks`,
`POST /attachments/upload/{id}/confirm`, `GET /attachments/download/{id}/content`,
`GET /attachments/inline/{id}/content`, `POST /attachments/delete`,
`POST /attachments/uploads/cleanup` and `POST /attachments/uploads/cleanup/acknowledge`. The ones that carry a
file have their own longer request limits (`attachmentRequestTimeout` in `internal/server`: a chunk 10 minutes, a
confirm 10 (it copies a staged file inside Azure), a download 30, an inline image 5; every other route keeps `REQUEST_TIMEOUT`), and the handler extends the server's
read and write deadlines for them too. Code:
`internal/filestore` (the key layout), `service.StoredAttachmentService` (`stored_attachment_service.go`,
`stored_attachment_backend.go`), `repository.StoredAttachmentRepository`, `handler.StoredAttachmentHandler`.

**Listing, and what no longer exists.** `POST /attachments/search` (always registered, PostgreSQL only)
lists metadata for a case, change request, incident, conversation or deployment (`deployment_attachment`);
it never lists a pending, failed or deleted row. Attachments have no data source switch: the
`ATTACHMENT_DATA_SOURCE` setting, the ServiceNow attachment dual-write, the legacy routes (`POST /attachments`,
`POST /attachments/{id}/confirm`, `GET /attachments/{id}`, `GET /attachments/{id}/content`,
`GET /attachments/{id}/case`, `PATCH /attachments/{id}`, `DELETE /attachments/{id}`) and the base64
`attachments` array of `POST /cases` were all removed. Every request decoder rejects an unknown field, so
a client that still sends `attachments` on create-case gets a 400; a case is created without files and
they are uploaded afterwards. A comment image is read through `GET /attachments/inline/{id}/content`, not
through the removed parent-case route. The routes that used to hand a backend a storage key (`authorize`,
`locate`, `inline/{id}/location`, `inline/{id}/relocated`) were removed when this service took over the files.

**The storage key never leaves this process.** No route returns one, so there is nothing for a backend to
strip. A file's response says nothing about where it is stored, and a storage error is logged here and answered
as a fixed message (`storeError`).

**Access is the caller's own.** The repository holds a `*Scoped`, so reads and the INSERT run
under the attachment tables' RLS (migration 100026): an external caller needs to be a
`REGISTERED` member of the parent's project, a parent with no project is internal-only, and an
attachment of a `WORK_NOTE` comment stays internal because `comment_attachment`'s policy goes
through `comment`'s. An external INSERT must be `PENDING` with no `storage_key`. UPDATE and DELETE
are internal-only, which is why confirm runs `MarkComplete`/`MarkFailed` under
`repository.WithSystemIdentity` after its own checks. There is deliberately no `AccessService`
in the upload, locate and delete paths. The three tables have no row-level id default except
`work_item_attachment` (migration 0179), so `InsertPending` generates the id.

**The flow.**

1. `POST /attachments/upload` checks the parent as the caller (a hidden parent is 404), refuses a
   **closed work item for every caller, internal ones included** (409), checks size and type, inserts a
   `PENDING` row (`created_by` = the caller's email) and returns `attachmentId`, `number`, `maxBytes`
   and `expiresAt`. `expiresAt` is when an unconfirmed upload may be cleaned up
   (`abandonedUploadAge`, 24h). Charged one unit of the per-caller allowance (60 per minute, in
   memory and per pod).
2. The browser sends the file to its portal backend in 8 MiB chunks, and the backend forwards **each chunk**
   to `PUT /attachments/upload/{id}/chunks/{index}?type=` (the body is the bytes, with a Content-Length).
   This service checks, as the caller, that the upload is theirs, still `PENDING` and its work item still
   open, that the index and size stay within the largest file allowed, then stages the block in Azure under
   the key it computed itself (`storageKeyFor`; no path ever comes from the browser). So access removed
   part-way stops the upload. A chunk may be sent again (a retry overwrites the same block), in any order,
   and a few at a time; `GET /attachments/upload/{id}/chunks` lists the stored ones so an interrupted upload
   resumes. Not charged against the per-caller allowance (a 100 MiB file is a handful of calls) but it does
   take one of the bounded transfer slots.
3. After the last chunk `POST /attachments/upload/{id}/confirm` with `{type, chunks}`. This service commits the
   blocks into the file, **reads the real size itself** and runs the final checks: the size must equal the
   declared size and not exceed the limit, and for a comment image the declared type (a PNG, JPEG or WebP) must
   hold. A refusal records the row `FAILED` **and this service removes the file** (`refusalIsFinal`: a
   validation, forbidden, not-found or gone refusal, or the work item having been closed). A failure that may
   pass (a concurrent confirm, a rate limit, a storage hiccup) keeps the file so the confirm can be retried.
   The row is marked `COMPLETE` with the key. A repeated confirm answers the same; a missing chunk is a 409.
4. Read: `GET /attachments/download/{id}/content?type=` checks the caller may see the attachment and streams
   it as an opaque download (`Content-Disposition: attachment`, `nosniff`, a sandboxing CSP, a single `Range`
   honoured; a range past the end is a 416 with the size). An attachment the caller cannot see is 404, a
   deleted one 410 `attachment_removed`. Charged one unit of the per-caller allowance.
   `GET /attachments/inline/{id}/content` is the same for a comment image (comment row first, then a
   migrated work-item image), shown only as PNG, JPEG, GIF or WebP and otherwise octet-stream; not charged.
   **A description image still in the project's drafts folder is moved on the first read after its case
   exists** (`relocateInlineImage`: copy, commit, check the size, record the new key through
   `InlineImageRelocated`, then remove the old file; any failure leaves the old file and the image is read
   from where it is). **`?workItemId=` is for internal callers with no access rules of their own** (the
   notification service building an email about one case): the image is returned only when it is linked to
   that record, never when it is another record's or a draft; otherwise it is a 404, and the file is not read.
5. Delete: `POST /attachments/delete` marks the row `DELETED` (soft delete; `deleted_on`/`deleted_by`,
   migration 0249). Only the person who uploaded it may delete (403 otherwise), **or a portal admin through
   the CSM portal backend**: the backend sets `asAdmin: true` in the body when the caller's token roles give
   `PermAdmin`, and this service honours it only when the caller's client id is `CSM_PORTAL_BACKEND_CLIENT_ID`
   (`WithStoredAttachmentAdminDelete`, like portal banners: the admin decision is made once, in the backend, not
   against a second `AUTH_ADMIN_ROLES` list here; from any other caller the flag is ignored and the 403 stands;
   the audit line carries `adminOverride`). Never once the work item
   is closed (409), even for an admin, an image embedded in a comment is not deleted on its own (400), and a repeated
   delete answers 204. It marks the row first, then **moves the file to `csm/archive/<number>_<name>`**
   (`filestore.ArchiveKey`, best effort: the copy needs an account key, and a file that cannot be copied stays
   where it is). **Nothing removes the archive yet**: add an Azure lifecycle rule on that prefix (delete 30 days
   after last modification, which is the delete time) or a scheduled job. A draft attachment can be deleted too
   (the parent is found with `parentOf`, like an upload). A `DELETED` attachment has no file to download, and the case
   attachment lists and the activity feed skip it (`listedStoredAttachmentSQL`, which also hides
   `FAILED` rows and uploads still in flight). Each delete writes an `attachment deleted` audit line.

**Attachment limits for the portals.** `GET /attachments/limits` (any authenticated caller, `Cache-Control: private, max-age=300`)
answers `{maxFileBytes, maxInlineImagesTotalBytes, directTransferThresholdBytes}`: the largest attachment (the direct-upload maximum while direct uploads are on and above
`ATTACHMENT_VIA_PORTAL_MAX_MB`, else that limit), the inline-image total, and the size above which a file goes direct (`ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB`, 0 while direct transfers are off; the webapps use it to pick the download path). The portal webapps read it through their backends instead of
keeping a copy in their own `window.config`; the checks at upload start and confirm stay the authority.

**Direct transfers (large files, off by default).** The settings are `ATTACHMENT_DIRECT_UPLOAD_ENABLED`, `ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB` and
`ATTACHMENT_DIRECT_UPLOAD_MAX_MB`; the older names (`ATTACHMENT_DIRECT_TRANSFERS_ENABLED`, `ATTACHMENT_DIRECT_MIN_MB`, `ATTACHMENT_DIRECT_MAX_MB`) still work
with a logged warning, and the new name wins when both are set. At startup a warning (`warnAttachmentSizeSettings`) names a
size gap (`ATTACHMENT_VIA_PORTAL_MAX_MB` below `ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB`: a file in between is refused) or an
`ATTACHMENT_DIRECT_UPLOAD_MAX_MB` that does not raise the limit (not above the portal limit). With `ATTACHMENT_DIRECT_UPLOAD_ENABLED=true` a file above
`ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB` (default 16) can go between the browser and Azure through short-lived signed links, so
its bytes pass through neither a portal backend nor this service (`WithDirectTransfers`, `LinkStore`,
`azblobstore.UploadLinks` / `DownloadLink`). Smaller files and every inline image keep the path above, where each
chunk and read is checked. Links are signed with the account key, or with a user delegation key when the store signs in as an Entra app (the
app then also needs "Storage Blob Delegator" on the storage account), so this needs `AZURE_STORAGE_KEY`, a connection
string with a key, or the Entra app. Without any of them it stays off and logs why (`directTransferOptions`). The storage account needs CORS for the portal origins.

- `POST /attachments/upload` answers `directUpload: true` when the declared size is above the threshold.
  `POST /attachments/{id}/upload-links?type=` then makes the checks of a chunk once (the caller's own `PENDING`
  upload, its work item open, the size within the largest file allowed) and returns one write-only link per chunk
  (`links[i]` for chunk `i`, `chunkBytes` long, the last shorter), valid for a time that grows with the size
  (`directLinkTTL`: 5 minutes up to 50 MiB, 7 up to 100, then 10, 15 and 20 up to 250, 500 and 1024 MiB). The browser
  PUTs each chunk to its link and calls the ordinary confirm, which commits the staged blocks and **reads the real
  size**: a link cannot cap how much is sent, so an oversize file is refused there and removed. Both paths stage the
  same block ids, so a browser that cannot reach Azure falls back to the chunk route for the same upload.
- **Staged is decided when the upload starts.** `InitiateUpload` sets `staged` on the upload row (migration 0283) for
  an ordinary file above `ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB` while links can be signed (`startsStaged`), answers
  `directUpload` from it, and every later step reads the row, never the current config. So the key and the size cap
  of an upload in progress stay the same if the flag is switched, rolled back or differs between replicas.
- **The links never write the file readers use.** A write link is for a whole blob and stays valid after the confirm, so
  a staged upload is put together under a staging key, `<key>.upload` (`uploadKey`): the links, `PutChunk` and
  `ListChunks` all use it. Confirm commits and checks the blocks there, `Copy`s the file to its own key inside Azure
  (`azblobstore.Copy`, pinned to the ETag of the file that was checked, so one replaced since is refused with a 400 and
  removed), checks the copy has the size that was checked, records it, and deletes the staging file; a refusal deletes
  both. A leftover link can then only write a file nothing reads. A smaller upload has no links and is put at its
  own key as before. The upload cleanup removes an abandoned upload's
  staging chunks and anything at its own key (`azblobstore.Discard`, which also drops chunks that were never committed:
  `Delete` cannot reach them) before it marks the row FAILED; if they cannot be removed the row stays PENDING and is
  tried again on a later run.
- **Pending staged uploads are limited.** A link cannot cap how much is sent, so each caller may have at most 10
  staged uploads started and not finished (`maxPendingStagedUploads`, counted over the last 6 hours,
  `pendingStagedUploadWindow`): the next one at the start is refused with a 429. Other uploads are not counted.
- `POST /attachments/{id}/download-links?type=` makes the checks of a download (`LocateAttachment`, charged one unit
  of the per-caller allowance) and returns a read-only link valid for the same size-based time (`directLinkTTL`), signed to answer
  as `attachment` of the file's name with `application/octet-stream`. A resumed download asks for a new link.
  With direct transfers off it answers 404 ("not available"), which the backends pass on without logging an error and
  the webapps answer by streaming the file.
- **Size limit.** A staged upload may be up to `ATTACHMENT_DIRECT_UPLOAD_MAX_MB` (default and at most 1024 MB) instead of
  `ATTACHMENT_VIA_PORTAL_MAX_MB` (`limitForUpload`); the confirm holds the file to it and the answer of the upload start reports
  it as `maxBytes`. **The chunk route stays at `ATTACHMENT_VIA_PORTAL_MAX_MB`** (`ChunkRouteMaxBytes`): a file above it is refused
  there with a message, so the portal backends and the gateway never carry more than they are built for. The browser's
  fallback to the chunk route therefore works for a file up to `ATTACHMENT_VIA_PORTAL_MAX_MB` only; a larger one must go direct.
- **Expiry.** A link that expires part-way is not a failure: `POST .../upload-links` can be called again for a PENDING
  upload and returns fresh links, and the browser carries on with the chunks it has not sent (the staged blocks stay).
- Links are credentials: the answers carry `Cache-Control: no-store` and nothing logs a link.
- **What is lost against the proxy:** access removed after the links are issued does not stop that upload or
  download, and the `nosniff` / CSP headers of the proxy are not sent by Azure (the signed `attachment` disposition
  and octet-stream type are what keep a download from being rendered).

**Inline comment images** are uploaded against the work item before the comment exists, so a new image
is a `comment_attachment` row with `comment_id` NULL and `work_item_id` set (migration 0150), visible
only to its uploader. The portals upload a pasted image when the comment is sent, and the comment's
HTML refers to it as `src="/<attachment id>"`. When a comment is created or edited
(`caseService.createCaseCommentAs`, `commentService.CreateComment`/`UpdateComment`, through
`InlineImageLinker.LinkFromContent`) entity-service reads those ids out of the content and links each
image (`comment_id` set), but only if the comment's author uploaded it, it is stored, and it belongs to
the comment's own work item. That is best effort: a failure is logged and the comment is saved anyway.
Content that embeds a base64 image is saved as written (this service stores no file), but a NEW comment or a
record's description typed by a user is held to the same limits (`ValidateEmbeddedImages`: at most 5 images and
the total size, decoded). A machine caller (no user) and an edit of an existing comment are not checked.

**Limits per comment or description.** One comment or description shows at most 5 images
(`MaxInlineImagesPerContent`) and at most `INLINE_IMAGES_TOTAL_MAX_MB` together (1 MB by default); one image is at most
that big too. Comment create (`commentService.CreateComment`,
`caseService.createCaseCommentAs`) and edit (`UpdateComment`) call `InlineImageLinker.ValidateCommentImages`
BEFORE saving and answer a 400 in words; only the author's own images on the comment's work item are counted
(the same rule `LinkFromContent` links by). The check costs nothing for content with no image reference
(`mayHaveInlineImages`, one regexp).
On an edit, images already linked to that comment are kept: they count toward the 5 but not toward the size limit,
which applies to the images the edit adds (so lowering `INLINE_IMAGES_TOTAL_MAX_MB` never blocks editing an older comment).

**A security report's file is uploaded before the case exists.** A `security_report_analysis` must never
exist without its report, and creating the case first and uploading afterwards left a case with no file
whenever the upload was cancelled or the tab refreshed. So the file goes first: `POST /attachments/upload`
with `type: "work_item"` and `projectId` (instead of `parentId`) records a **draft** `work_item_attachment`
(`work_item_id` NULL, `project_id` set; migration 0280, policies 100028) that only its uploader can see and
that no list shows (every list joins `work_item`). The chunks and the confirm are the ordinary calls. Then
`POST /cases` carries `attachmentIds`: `validateReportDrafts` checks them BEFORE anything is created (each a
COMPLETE draft of that project uploaded by the caller, not linked, at most `MaxCreateAttachments` = 10) and,
for a `security_report_analysis` created by a user, refuses a request with none (400, `reportRequiredMessage`);
the link is atomic: `createCaseTx` calls `linkReportDraftsTx` in the
create transaction (the service passes the email it validated as `ReportDraftOwnerEmail`): one guarded UPDATE
takes only rows that are still COMPLETE drafts of that project uploaded by that email, and unless it takes every
named file the create fails with a 400 and rolls back, so a case never exists without the files it was created
with. Two creates naming the same file cannot both succeed: the second UPDATE waits on the row, then finds it
taken (`TestCaseCreateMemberRLS_LinksReportDraftsAtomically` races two creates). The UPDATE is internal-only, so the
transaction is marked internal for that one statement, as `insertAsCheckedProjectMember` does for the insert.
A machine caller (no user token) is not held to the minimum.
A linked file keeps its `workitems/drafts/attachments/` storage key (the row holds the key, nothing moves).
**An abandoned draft is cleaned up.** A PENDING one is marked FAILED by the ordinary cleanup after 24 hours. A
COMPLETE one whose case was never created (`ListUnlinkedReportDrafts`, served by
`idx_work_item_attachment_unlinked_drafts`) is removed by `POST /attachments/uploads/cleanup` once it is 25 hours old:
**this service deletes the file from Azure itself and marks the row DELETED in the same run** (`removeFile`; the same
for an unlinked comment image). A file that cannot be removed now keeps its row COMPLETE and goes to the back of the
queue (`RecordCleanupAttempt`), so the next run tries it again; a file already gone counts as removed. Only with no
storage configured does the response hand such a file over in `orphans` (`type`, with its storage key) to be removed
and acknowledged by the caller, as before (`POST /attachments/uploads/cleanup/acknowledge`). The 1 hour past 24 is
deliberate: `POST /cases` refuses a draft older than 24 hours (`reportDraftUsableAge`, `ListReportDrafts` takes a
`notBefore`), so a draft is never linked to a case after its file was removed. A form left open more than a day gets a
400 and the file must be attached again. The route is internal-only and meant to be called on a schedule; **nothing
calls it yet** (a daily `csm-scheduled-tasks` task is all that is missing, and it needs no storage access).

**Description images (uploaded before the record exists).** A rich-text description can show inline images
before its case exists. `POST /attachments/upload` with `type: "comment"` takes `projectId` INSTEAD of
`parentId` (exactly one; both or neither is a 400): the row is a **draft** (`comment_attachment`:
`comment_id` and `work_item_id` NULL, `project_id` set, migration 0250). The caller must be a REGISTERED
member of the project (internal callers unrestricted, an unseen project is 404; `repo.GetProject`, since
`project` has no RLS); same PNG/JPEG/WebP rule and per-image limit. A draft's storage key is
`csm/projects/<project>/workitems/drafts/inline_attachments/<number>_<name>` (`storageKeyFor`, `draftFolder`);
it is stored at confirm. Once the image is linked to a record, the next time a portal backend reads it
`GET /attachments/inline/{id}/location` returns `relocateTo` (`csm/projects/<project>/workitems/<work item>/inline_attachments/<number>_<name>`,
the same folder as a comment's images; the number tells them apart); the backend copies the file there, removes the draft copy and
calls `POST /attachments/inline/{id}/relocated` with that key, which makes the row point at it (only the key this service computes is
accepted; `UpdateStorageKey` is guarded on the old key, so a repeat is harmless). Until then, and if the backend cannot move it,
the draft key stays valid. Authorize/confirm resolve the parent through
`parentOf` (the project for a draft). RLS (100027): a draft is visible only to its uploader while a project
member; a LINKED description image (`comment_id` NULL, `description_image` true, `work_item_id` set) is
visible to anyone who can see the work item's project, except a CHANGE REQUEST's (internal-only: the customer-visibility rule cannot be restated in RLS); an external INSERT of a draft must be PENDING, no
`storage_key`, `created_by` = their email, project member. UPDATE/DELETE stay internal-only.
Every create path with a rich-text description (`caseService.CreateCase`, so all of
case/service_request/engagement/security_report_analysis/announcement, and `changeRequestService.CreateChangeRequest`)
calls `validateDescriptionImages` BEFORE creating anything (`ValidateDescriptionImages`: at most 5 distinct
images, total within the limit, each a COMPLETE draft of that project uploaded by the caller and not linked
elsewhere, no `src="blob:`; a 400 in words otherwise; unreferenced drafts are ignored) and `linkDescriptionImages`
right after the record exists (`LinkDescriptionImages`, best effort: one guarded UPDATE as the system that sets
`work_item_id` and `description_image = true` only while the row is still a draft of that project by that
email). Both are free for a description without an image reference. `data:image` base64 images are NOT
refused (other callers still send them) but count against the same 5-image and total-size limits when a
user typed them (`ValidateEmbeddedImages`; a machine caller is not checked). Incidents and problems have no project on their create request, so
they take no draft images.
`LinkInlineImages` (comments) never takes a `description_image` row.

**Cleanup.** Nothing here deletes a blob, so cleanup is a two-step handoff to a caller that can both
delete blobs and call this service (internal callers only). `POST /attachments/uploads/cleanup` marks
uploads still `PENDING` after 24 hours `FAILED` (an upload that was never confirmed leaves nothing in
storage: uncommitted blocks expire by themselves) and returns the comment images that were never linked
to a comment or (for drafts) a record's description in `orphans` (`{id, storageKey}`) **without marking them `DELETED`**, so every run lists them again until
the caller removes the files and then calls `POST /attachments/uploads/cleanup/acknowledge` with their
ids (at most 200). Only then are they marked `DELETED`. A `DELETED` row is never listed again, so marking
first would lose the key if the response were lost; this way nothing is lost and a repeated call is safe.
Acknowledge only marks an id that is still an orphan (re-read from the unlinked list), so it cannot be
used to delete an arbitrary image; others are counted as `skipped`. An unlinked image with no file is
marked `DELETED` straight away. A draft description image (no work item, `project_id` set) is abandoned after 24 hours like an unlinked comment image; a LINKED one (`description_image = true`) is never listed (`ListUnlinkedImages` filters `description_image = false`).

**Retention.** `POST /attachments/retention/expire` (internal callers only, meant for a scheduled job) removes the
files of work item attachments whose work item has been closed for `closedForDays` (at least 30, so a typo cannot
remove recent files): it first claims the row (`ClaimExpired`: status `EXPIRED` with `expired_on`, migrations 0284 and 0285, only while the
work item is still closed since before the cutoff), and only then deletes the file from Azure, so a case reopened
after the list was read keeps its files (the row is skipped, neither expired nor failed). It handles at most `limit`
(default 100, max 500) per call, with a `dryRun` that only lists the numbers. A file that cannot be removed gives its
row back (`ReleaseExpired`: `COMPLETE` again, `updated_on` bumped); the list is ordered by `updated_on` first, so
such a row goes behind the others instead of heading every page. If the give-back itself fails, the row stays
`EXPIRED` with its file in the container and the log line names the storage key. "Closed" is the work item's own `state = 'CLOSED'` and
`closed_on` (`caseLikeOwnStateColumn`, `caseLikeOwnClosedOnColumn`), so it covers the five case-like types (case,
engagement, service request, security report analysis, announcement); other work item types are not covered yet.
An `EXPIRED` row is hidden from customers' lists like a deleted one, shown to internal callers with status `expired`,
and a download answers 410 `attachment_expired`. Comment images are not touched. This is the permanent removal; it is
separate from a person's delete, which moves the file to the archive folder.

**Audit.** Each upload start, link, delete and cleanup writes an `audit: true` line with the
`callerId` (the user's UUID, else the client id of a machine caller), the `correlationId`, the kind and
the attachment id. The email is not logged (personal data) and a storage key is never logged.

Verification: unit tests use in-memory fakes; the repository integration test needs
`STORED_ATTACHMENT_TEST_DSN` (a role that does not bypass RLS, all migrations applied).
