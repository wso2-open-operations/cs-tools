# Attachments

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Attachment files held by the portal backends (Azure Blob Storage)

Work item, comment-image and deployment attachment files (`work_item_attachment`,
`comment_attachment`, `deployment_attachment`; `case_attachment` is an older table: nothing writes it and
nothing lists it any more, existing rows are only moved with their ticket) are read and written by the portal backends (`apps/customer-portal/backend`,
`apps/csm-portal/backend`) in Azure Blob Storage, through `libs/azblobstore`. **This service never
touches a file**: it has no file store and needs no storage setting. It keeps the access checks (the
caller's own row-level security), the three attachment tables, the size and type rules, and the
storage key layout (`filestore.Key`, the same layout the migrated files use).

Routes, registered only when `db != nil` (otherwise 404): `POST /attachments/upload`,
`POST /attachments/upload/{id}/authorize`, `POST /attachments/upload/{id}/confirm`,
`POST /attachments/locate`, `GET /attachments/inline/{id}/location`, `POST /attachments/delete`,
`POST /attachments/uploads/cleanup` and `POST /attachments/uploads/cleanup/acknowledge`. Code:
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
they are uploaded afterwards. A comment image is authorized through `GET /attachments/inline/{id}/location`,
not through the removed parent-case route.

**The storage key is internal.** `authorize`, `locate` and `inline/{id}/location` return a
`storageKey`. It is for the portal backend that asked and **must never be sent to a browser**: a
backend must strip it from anything it forwards. Every response is `Cache-Control: no-store`.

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
2. The backend receives the file from the browser in chunks and, **for every chunk**, calls
   `POST /attachments/upload/{id}/authorize` (`{type}`). It checks, as the caller, that the upload is
   theirs, still `PENDING` and its work item still open, and returns `storageKey`, the declared
   `sizeBytes`/`contentType`, `maxBytes` and `name`. So access removed part-way stops the upload, and
   the backend never takes a path from the browser. Not charged against the allowance (a 100 MiB file
   is a handful of calls).
3. After the last chunk the backend commits the file, then calls
   `POST /attachments/upload/{id}/confirm` with `{type, sizeBytes, contentType?}`. This service cannot
   look at the file, so it trusts what the (internal) backend reports but **checks it against the
   declaration and the limits**: `sizeBytes` is required (400 without it, and that does not fail the
   upload), must equal the declared size and not exceed the limit, and for a comment image
   `contentType` (the type the backend found by reading the bytes) must be PNG, JPEG or WebP. A refusal
   records the row `FAILED` and **the backend must then delete the file it committed**. The row is
   marked `COMPLETE` with the key from `storageKeyFor`. A repeated confirm answers the same.
4. Read: `POST /attachments/locate` (`{type, id}`) checks the caller may see the attachment and returns
   its `storageKey`, or `available: false` with a reason (`NOT_STORED`, `FAILED`, `DELETED`); an
   attachment the caller cannot see is 404. Charged one unit of the per-caller allowance.
   `GET /attachments/inline/{id}/location` is the same for an inline image (comment row first, then a
   migrated work-item image; `410 attachment_removed`). Not charged.
5. Delete: `POST /attachments/delete` marks the row `DELETED` (soft delete; `deleted_on`/`deleted_by`,
   migration 0249). Only the person who uploaded it may delete (403 otherwise), **or a portal admin through
   the CSM portal backend**: the backend sets `asAdmin: true` in the body when the caller's token roles give
   `PermAdmin`, and this service honours it only when the caller's client id is `CSM_PORTAL_BACKEND_CLIENT_ID`
   (`WithStoredAttachmentAdminDelete`, like portal banners: the admin decision is made once, in the backend, not
   against a second `AUTH_ADMIN_ROLES` list here; from any other caller the flag is ignored and the 403 stands;
   the audit line carries `adminOverride`). Never once the work item
   is closed (409), even for an admin, an image embedded in a comment is not deleted on its own (400), and a repeated
   delete answers 204. It **does not remove the file**: the backend removes it afterwards, so it
   should `locate` first to get the key. A `DELETED` attachment has no file to download, and the case
   attachment lists and the activity feed skip it (`listedStoredAttachmentSQL`, which also hides
   `FAILED` rows and uploads still in flight). Each delete writes an `attachment deleted` audit line.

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
COMPLETE one whose case was never created is handed over by `POST /attachments/uploads/cleanup` in `orphans`
(`type: "work_item"`, with its storage key; `ListUnlinkedReportDrafts`, served by
`idx_work_item_attachment_unlinked_drafts`) once it is 25 hours old, and marked DELETED only when the caller
acknowledges it, exactly like a comment image. The 1 hour past 24 is deliberate: `POST /cases` refuses a draft
older than 24 hours (`reportDraftUsableAge`, `ListReportDrafts` takes a `notBefore`), so a draft is never linked to a
case after its file was handed over for deletion. A form left open more than a day gets a 400 and the file must be
attached again. Still not built: the job in the portal backends that deletes the files and acknowledges them (it is
missing for comment images too).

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

**Audit.** Each upload start, link, delete and cleanup writes an `audit: true` line with the
`callerId` (the user's UUID, else the client id of a machine caller), the `correlationId`, the kind and
the attachment id. The email is not logged (personal data) and a storage key is never logged.

Verification: unit tests use in-memory fakes; the repository integration test needs
`STORED_ATTACHMENT_TEST_DSN` (a role that does not bypass RLS, all migrations applied).
