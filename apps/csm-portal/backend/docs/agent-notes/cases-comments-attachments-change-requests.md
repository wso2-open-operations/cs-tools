# Attachments, inline images, comments and change requests

Read when changing stored attachments, inline image redaction, comment passthrough, change request tags, change request create and patch validation, or the approval stage assignment group route.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Stored attachments (`internal/handler/stored_attachments.go`, `stored_attachments_blob.go`)

Attachment files live in Azure Blob Storage, and **entity-service is the only service that talks to it**: this backend holds no storage credential, imports no storage library, and never sees a storage key. The routes below forward to entity-service's stored-attachment API (the request field is `type`: `work_item`, `comment` or `deployment`), next to `POST /attachments/search`, which lists a case's attachments. There is no base64 or ServiceNow attachment route: the older `POST /attachments`, `GET`/`PATCH`/`DELETE /attachments/{id}` and `GET /attachments/{id}/content` are removed, and a create-case body carries no file bytes (a security report's files are uploaded first as drafts of the project, `type: "work_item"` with `projectId`, and `POST /cases` names them in `attachmentIds`; entity-service refuses a security report with none, and this service forwards the create body untouched, so the ids reach it as sent). A browser's chunk is forwarded to entity-service as it arrives and a download is streamed back from it (`stored_attachments_blob.go`); entity-service keeps the access check (row-level security, with the caller's own token, which `entity.CustomerEntityClient` forwards as `x-user-id-token`), the size/type rules and the files. The module permission is the route's own (`PermWrite` to upload and delete, `PermDownloadAttachment` to read), so the handler only checks `type`.

| Route | Permission | Does |
|---|---|---|
| `POST /attachments/upload` `{type, parentId \| projectId, name, contentType?, sizeBytes}` | `PermUploadAttachment` | relayed untouched; no storage address comes back, only `attachmentId`, `maxBytes` and `directUpload` (true for a large file that may go straight to Azure through the signed links of `POST /attachments/{id}/upload-links`). For `type: "comment"` exactly one of `parentId` (an existing work item) or `projectId` (a UUID; a draft description image uploaded before the case exists, linked at create) is required, else 400; a `work_item` upload may also carry `projectId` (a draft security report file, linked by `attachmentIds` on create; entity-service validates it) |
| `PUT /attachments/upload/{id}/chunks/{index}?type=` | `PermUploadAttachment` | checks the id, index, `type` and a declared length of at most 8 MiB, then forwards the bytes to entity-service (`PutStoredAttachmentChunk`); entity-service checks access again for every chunk |
| `GET /attachments/upload/{id}/chunks?type=` | `PermUploadAttachment` | the stored chunks, to resume (entity-service's answer, as it is) |
| `POST /attachments/upload/{id}/confirm` `{type, chunks}` | `PermUploadAttachment` | forwards only `type` and `chunks`: entity-service commits the blocks, reads the real size, runs the checks and removes a file it refuses |
| `GET /attachments/download/{id}/content?type=` | `PermDownloadAttachment` | streams entity-service's response, a single `Range` supported; always `attachment` + `application/octet-stream` |
| `GET /attachments/inline/{id}/content` | `PermDownloadAttachment` | streams entity-service's response; only four image types are shown inline. Entity-service moves a description image from the project's drafts folder to its work item's on the first read after its case exists |
| `GET /attachments/limits` | `PermView` | entity-service's `{maxFileBytes, maxInlineImagesTotalBytes}`, relayed untouched with `Cache-Control: private, max-age=300` (the webapps read their upload limits here instead of configuring them); `PermView` because every role that can upload holds it |
| `POST /attachments/delete` | `PermWrite` | entity-service deletes the row (the uploader, or a portal admin) and then the file. The backend rebuilds the body for entity-service (`withAdminDelete`): it drops any `asAdmin` key the browser sent, under any spelling, and sets `asAdmin: true` only when the caller's token roles give `PermAdmin` (`AccessGuard.Permits`). Entity-service honours the flag only from this backend's client id, so a forged flag does nothing |

**The file client.** `entity.CustomerEntityClient` has a second `http.Client` (`fileHTTP`) for these routes, with **no total timeout** (the ordinary 60 s one would cut off a large download or a slow chunk; the OAuth2 helper copies the token fetch's own 10 s timeout onto the client it returns, so it is cleared explicitly, `TestFileClientHasNoTotalTimeout`). Each file call is bounded by a deadline the handler puts on its context (`attachmentChunkDeadline` 10 min per chunk, `attachmentStreamWriteDeadline` 30 min per download), and the handler extends the server's read and write deadlines for the same calls. Only the file's own headers are passed on (`streamedHeaders`); `X-Content-Type-Options: nosniff` and a sandboxing CSP are always set here too. A 416 from entity-service becomes `entity.RangeNotSatisfiableError` so its `Content-Range` reaches the browser. Entity-service answers refusals in words written for the person ("This case is closed...", "Only the person who uploaded an attachment can delete it", "too many file transfers are in progress"); `mapStoredAttachmentError` passes the 400, 403, 409 and 429 messages on (read only from its JSON envelope, never a raw body), maps 404, 401 as usual, 410 to `attachment_removed`, 502/503/504 to 503 and anything else to a fixed fallback.

**Direct links for large files.** When entity-service has direct transfers on, the upload start answers
`directUpload: true` for a large file, and two more routes relay entity-service's signed links untouched:
`POST /attachments/{id}/upload-links?type=` (one write-only link per chunk) and
`POST /attachments/{id}/download-links?type=` (a read-only download link). The permission is PermUploadAttachment to get upload links, PermDownloadAttachment for a download link; entity-service does the access
check. The links are credentials: the answers are never cached and neither the links nor the answers are logged
(a failed call logs only a summary of the error). The chunk route and the content route stay, as the fallback.

**Config.** None of this backend's own: `AZURE_STORAGE_*` belong to entity-service. The orphan-file cleanup (`POST /attachments/uploads/cleanup`) is entity-service's too.

## Redacting raw base64 inline images (`internal/handler/inline_image_redact.go`)

A pasted screenshot in a comment or case/incident/change-request description is stored as a real,
`PermDownloadAttachment`-gated attachment and referenced by id. Content authored before that
— never went through that extraction: the image stays as a raw `data:image/...;base64,...` `<img>`
src embedded directly in the comment/description HTML itself, which every read response already
returns to *any* caller holding `PermView` — there is no separate attachment resource for
`PermDownloadAttachment` to gate. Found live: a `viewer`/`escalator` role, neither of which holds
`canDownloadAttachment`, could see a pasted screenshot in a case comment although referenced attachments
were correctly gated.

`redactRawBase64Images` strips the base64 payload out of raw response bytes (a compiled regex over
`data:image/...;base64,<payload>`, replaced with a short inert placeholder that still starts with
`data:image/` — the frontend's own `useResolvedInlineImageHtml` still recognizes and hides it, see
`apps/csm-portal/webapp`'s own `CLAUDE.md`) for a caller who fails `shouldRedactInlineImages` (no
`PermDownloadAttachment`, or `access == nil`, which fails closed the same way `CaseHandler`'s own
Security Center check does). It operates on the raw `[]byte` response — comment/description HTML
appears under different field names across endpoints (`content`, `bodyHtml`, `description`, ...) and
this backend already treats these responses as raw passthrough (see "Response shape" below); a
byte-level substitution keeps that convention and can't miss a field by name the way a typed reshape
could.

**Wired into every read response that can carry comment/description HTML**: `CaseHandler.SearchCases`/
`SearchCaseComments`/`SearchCaseActivities`/`GetCase`, `IncidentHandler.SearchIncidents`/`GetIncident`/
`SearchIncidentComments`/`SearchIncidentActivities`, `ChangeRequestHandler.SearchChangeRequests`/
`GetChangeRequest`/`SearchChangeRequestComments` — each calls `WithAccessGuard` at construction (same
pattern as `CaseHandler`'s own Security Center wiring) and checks `shouldRedactInlineImages(h.access,
user.Roles)` immediately before its final `writeJSON`. A *create* endpoint (`CreateCaseComment` and
its incident/change-request equivalents) is deliberately **not** redacted: the caller is the one who
just submitted that exact content, so echoing it back leaks nothing new to them.

This is the server-side half of a two-part fix — `apps/csm-portal/webapp`'s own `denyRawBase64`
mitigation (added first, still in place) only ever hid the image *after* the bytes had already
reached the browser; this is what stops them being sent at all to a caller who shouldn't see them.

## Standard changes (`internal/handler/standard_changes.go`)

Operations > Change requests > Standard changes: the CAB-approved standard change templates and the proposals that
create, revise or retire them (entity-service CLAUDE.md, "Standard changes"). The thirteen routes
are a thin proxy (`CustomerEntityClient.StandardChangeCall`, the path built from validated UUIDs
only): reads are `PermViewOperations`, every write `PermWrite`. Who may act on a given template or
proposal (the proposer edits and submits, a CAB member other than the proposer decides, the owner
or a CAB member suspends) is entity-service's decision, so a 400 / 403 / 404 / 409 keeps its
message and `errorCode` (a 403 here is a reason the page shows, unlike `mapUpstreamError`'s generic
one); a 5xx is the generic fallback. Suspend's body `{reason}` is optional (`optionalBody`: empty
is forwarded as none, otherwise a JSON object under the 1 MiB cap). A change request raised from a template is an ordinary
`POST /change-requests` carrying `standardChangeTemplateId`, `standardChangeTemplateVersionId` and
`standardChangeParameters`, forwarded like every other create field. A template is one customer's
(entity-service migration 0254): templates and proposals carry `customer` {id, name}, the search
bodies' `accountId` filter and a proposal's `accountId` pass through raw, and raising a change request
from a template for another customer's project (or none), or a PATCH moving it there, is entity-service's
400 `standard_change_template_other_customer`, echoed with its message and code by `mapUpstreamError`
(`standard_change_customer_test.go`).

## A comment author's `isInternal` passes through untouched

`POST /cases/{id}/comments/search` (and the incident / change-request comment
searches) are raw `[]byte` passthroughs, so the `createdBy.isInternal` flag
entity-service now sets on a comment author (true when the author's email
resolves to an INTERNAL-type user; see that repo's own `CLAUDE.md`) reaches the
webapp with no code change here — only `openapi.yaml`'s `UserReference` schema
documents it. The webapp's comment bubble badges a staff author from it; it is
deliberately not derived in this backend from the token or an extra user
lookup.

## Change request tags go through the case tag routes

`GET /change-requests/{id}` is a raw pass-through, so the `tags` array the
entity service now puts on a change request's detail (the same shape as a
case's `tags`; null when it did not load them) reaches the webapp untouched
(`TestGetChangeRequest_PassesTagsThrough`). There is deliberately **no**
`/change-requests/{id}/tags` route: the entity service's `POST /cases/{id}/tags`,
`DELETE /cases/{id}/tags/{tagId}` and `POST /tags/search` take a work item id
and accept a change request's, and this BFF already routes them at `PermWrite`
/ `PermView` -- the same permissions a change request write / read needs
(`PATCH /change-requests/{id}` is `PermWrite` too), so the change request
detail page calls those three as they are (`CaseHandler.AddCaseTag` /
`RemoveCaseTag` / `SearchTags`, unchanged). Tags are staff bookkeeping: the
entity service leaves them null for a customer, and they are never mirrored to
the previous system (see entity-service's `CLAUDE.md`, "Change requests: Tags").

## Change request create/patch validation (`internal/handler/change_requests.go`)

`POST /change-requests` and `PATCH /change-requests/{id}` forward their JSON body
to the entity service as-is (no field allow-list), with two checks on top:

* `POST` requires `type` of `standard`, `normal` or `emergency` (`validateChangeRequestCreateType`).
* **An Emergency change takes no customer step** (the previous system has no Emergency CAB and acts on an Emergency
  change without the customer's consent): a `POST` with `type: emergency` and either box true, a `PATCH` that
  turns a box on of an Emergency change, and a `PATCH {type: emergency}` that leaves a box ticked are refused by
  the entity service with a 400 ("Emergency changes proceed without customer consent, so customer approval and
  customer review cannot be required ..."), which reaches the form verbatim -- the BFF does not repeat the rule
  (`TestCreateChangeRequest_CustomerGateFlags`, `TestPatchChangeRequest_CustomerGateFlags`). An Emergency
  change's approvals are one `CAB Approval` stage (an in-flight one from an earlier build may read `ECAB Approval`).
* **Every body guard of the change request handlers reads keys the way the entity service's decoder
  does -- without regard to case.** The entity service decodes with `encoding/json`, which matches a
  key to a field case-insensitively, so `ISCUSTOMERAPPROVED`, `iscustomerreviewed` and
  `{"isCustomerApproved": null, "ISCUSTOMERAPPROVED": true}` are the flag there (a body that names a
  field twice is read as the last spelling reached, `null` included). A guard that looked up one
  exact key let them through. All
  the guards below (the two customer flags, the two requirement boxes, `type`, `projectId`,
  `deploymentIds`, `deploymentProductIds`, `customerGroupId`, `environmentIds`, `category`,
  `comment`, `workNote`) look a field up through `payloadValues`, which returns the value under
  **every** spelling of the key and judges all of them: the customer flags are refused when any
  spelling carries a value that is not `null` (the null/true pair in either order too).
  `TestPatchChangeRequestRefusesTheCustomersAnswer` and
  `TestChangeRequestBodyGuardsIgnoreTheCaseOfKeys`.
* **Compliance rule: nobody here records the customer's approval or review on the customer's
  behalf.** `PATCH` refuses (400, no upstream call) a body that carries `isCustomerApproved` or
  `isCustomerReviewed` with any value but `null` -- `true` or `false`, alone or with a state
  (`validateChangeRequestCustomerOutcomeFlags`): `isCustomerApproved cannot be set on the
  customer's behalf: the customer's approval can only be given by the customer in the Customer
  Portal` (likewise `isCustomerReviewed` / "review"). The customer gives it in the Customer
  Portal (`apps/customer-portal`); the answer is the customer's decision and the change request's record
  of it is audited. The state half -- no manual `{state: "scheduled"}` out of Customer Approval,
  no `{state: "closed"}` out of Customer Review -- needs the change request's state, so it is the
  entity service's refusal, echoed verbatim (below). There is no "Bypass customer approval" /
  "Bypass customer review".
* **A customer's proposed time is answered through the same `PATCH`.** The customer proposes a start in
  the Customer Portal; the change request stays in `customer_approval` and its detail carries
  `customerProposal` (`answer: "pending"`, the proposed `startOn` / `endOn`, `proposerRecorded` and the
  proposer when it is knowable, `canAccept` / `acceptBlockedReason`), passed through untouched. WSO2
  answers with `{confirmCustomerUpdatedDate: "agree", expectedCustomerUpdatedOn, expectedPlannedStartOn,
  expectedPlannedEndOn}` ("Accept proposed time": the change request is Scheduled with the proposal as
  its start, no CAB, no second ask) or `{state: "authorize", plannedStartOn?, plannedEndOn?,
  expectedCustomerUpdatedOn, ...}` ("Propose a different time" / a decline: DISAGREE, the customers
  asked again). The BFF forwards both unchanged and checks only that `confirmCustomerUpdatedDate`,
  `expectedCustomerUpdatedOn`, `expectedPlannedStartOn` and `expectedPlannedEndOn` are strings, in any
  spelling of the key (`validateChangeRequestTimeAnswerFields`: `<field> must be a string`, no upstream
  call); the route is `PermWrite` like every other PATCH, so there is no new permission. The entity
  service's refusals (409 stale proposal / window, 400 on hold, 409 the proposed start has passed, ...)
  are echoed verbatim; the compliance guard above is untouched (an Accept that also carries
  `isCustomerApproved` is refused as the customer's answer). `TestPatchChangeRequest_TimeAnswerFields`.
* Both accept the creation form's two checkboxes, **`customerApprovalRequired`**
  and **`customerReviewRequired`**, and refuse (400, "… must be a boolean (true
  or false)") any value that is not a JSON boolean, `null` included
  (`validateChangeRequestCustomerGateFlags`). Which transitions they enable, and
  until when they are editable, is the entity service's call — see its CLAUDE.md,
  "Customer Approval / Customer Review checkboxes". `PATCH` and `POST` echo the entity service's 400 message (`mapUpstreamError`), so its
  refusals ("customerApprovalRequired can no longer be changed …", "customer
  review is required …") reach the form verbatim (`POST` does the same, see below). Among them,
  the **customer requirements lock's nobody-to-ask refusal**: Request Approval (`{state:
  "assess"}`) on a change that has a customer box set and a Customer Project with nobody who can
  be asked (no registered portal-user contact other than the requester), and turning a box on
  after it, are a 400 `customer approval is required but nobody on this project can be asked (no
  registered contact other than the requester): register a contact for the project first`
  (`customer review is …` / `customer approval and customer review are …`); a change with no
  Customer Project at all keeps `approval cannot be requested: … no Customer Project is set …`.
  The BFF neither decides nor pre-checks any of it (it has no contact data; the entity service's
  `customerGroupCanBeAsked` is the one test, the same the customer stage's provisioning
  applies), so `TestPatchChangeRequest_CustomerGateFlags/surfaces_the_entity_service's_refusal_messages`
  pins that these words come through unchanged.
* Both shape-check the customer-scope and journal fields
  (`validateChangeRequestScopeFields`): `projectId` a UUID string; `deploymentIds`,
  `deploymentProductIds` arrays of UUID strings (at most 100, `null` is not an
  array); `category`, `comment`, `workNote` strings; on PATCH `comment`/`workNote`
  not blank. **`customerGroupId` and `environmentIds` are no longer accepted** —
  any value, `null` included, is refused at the BFF (no upstream call) with the
  entity service's own 400 text: `customerGroupId is no longer accepted: the
  customer group is derived from the customer project's registered contacts` /
  `environmentIds is no longer supported: deployments carry the environment`.
  Whether the deployments belong to the project, the deployment products match
  (they are read-only/derived) and the edit window (only before the change reaches
  `implement`) are the entity service's call — see its CLAUDE.md, "Customer
  project, deployments and deployment products".
* **`POST` now echoes the entity service's 400/409 message too** (`mapUpstreamError`,
  like `PATCH`): the form has to show "deploymentIds contains a deployment that does
  not belong to the selected project: …". 5xx and unmapped statuses still map to the
  generic "Failed to create change request." — upstream internals are never echoed.
* `POST /change-requests/link-options` (`PermViewOperations`) is the form's lookup:
  `{projectId, deploymentIds?}` → `{deployments:[{id,name,type}],
  deploymentProducts, customerContacts:[{id,name,email?}]}`. `projectId` is required
  (400 "projectId is required"). Project search for the picker is the existing
  `POST /projects/search`; the Customer Group is not searched or picked — it is the
  project's registered contacts, returned here as `customerContacts` (read-only).
  The body and the entity response are passed through untouched.
* The detail response carries `customerApprovalRequired`/`customerReviewRequired`
  and `legalNextStates` untouched; the webapp renders `legalNextStates` as-is. It also
  carries `project`, `deployments`, `deploymentProducts`, `customerContacts` (the
  derived, read-only Customer Group) and `category`.
* **Customer Group approvals (not decided here).** The change's customer group (the
  project's registered contacts) answers Customer Approval / Customer Review **in the
  customer portal**, not through this BFF: customers do not sign in to the CSM portal, and
  the decision route (`POST /change-requests/{id}/approvals/decision`) is `PermWrite`
  (cs_engineer / admin) for internal approvers. The stages "Customer Approval" / "Customer
  Review" still appear in `GET .../approvals` (see the entity service's CLAUDE.md,
  "Customer Group") so the Approvals tab can show who was asked and the outcome. While such a
  stage is live `legalNextStates` for Customer Review is just `["canceled"]` (Customer Approval
  keeps Re-schedule / Propose a different time: `["authorize", "canceled"]` -- the state does not move; Assess and Authorize offer `["canceled"]` only --
  the peer / CAB approval moves them on -- and the entity service accepts exactly the states
  `legalNextStates` offers, see its CLAUDE.md, "The transition graph of `PATCH {state}`": a change
  that is closed, canceled or rolled back cannot be moved by any request, and no request skips a
  step), and a manual `{state: "scheduled"}` /
  `{state: "closed"}` PATCH is a 400 -- live stage or not, whatever the project (see the entity
  service's CLAUDE.md, "There is no "Schedule" action") -- whose message is echoed
  verbatim (`state "scheduled" cannot be set manually from customer_approval: the customer's
  approval can only be given by the customer in the Customer Portal; cancel the change or
  re-schedule it instead`); a CSM user's decision on it is a 403 whose reason is shown
  (`mapApprovalDecisionError` already surfaces any 403 reason: `only members of the customer
  group (the registered contacts of this change request's project) can approve or reject …`).
  A rejected Customer Approval cancels the change, a rejected Customer Review moves it to
  `rollback`. `TestCustomerGroupApprovalMessages` pins both refusal messages as they are echoed,
  `TestPatchChangeRequestRefusesTheCustomersAnswer` the BFF's own refusal of the two flags.
* **A stale approval is a 409.** A decision on a stage whose state the change has left
  (a Review approver once the change is in Customer Review / Closed -- the entity
  service cancels such rows when the change moves on, and refuses a decision on one it
  missed; see its CLAUDE.md, "An approval is only actionable in its stage's state") comes
  back as a **409** `this approval is no longer pending: the change request is in
  Closed, but the Review stage can only be decided while it is in Review`.
  `mapApprovalDecisionError` passes the entity service's message through for a **409
  as well as a 403** on the decision endpoint (a 409 with no readable `message`
  envelope stays the generic 409); every other endpoint keeps the generic mapping.
  `TestDecideChangeRequestApproval` pins both ("a 409 carrying the entity service's
  reason shows it", "... without a readable reason stays generic"). `canDecide` is
  `false` on such a row, so the portal does not offer the buttons in the first place.

**The refusals' machine-readable `errorCode`.** entity-service names the refusals a client has
to tell apart with a stable `errorCode` string in its error body (`change_request_approval_not_pending`
for the 409 above, `change_request_not_asked` / `change_request_forbidden` for its 403s,
`change_request_on_hold`, `change_request_schedule_changed`, `change_request_not_proposable`,
`change_request_proposal_not_now`, `change_request_no_planned_window`, and for staff
`change_request_proposer_not_recorded` (Accept proposed time on a stored time nobody is recorded as having
proposed), and the 400s of the deviation from the implementation plan (`implementationDeviation`, forwarded
untouched on PATCH and on create): `change_request_deviation_not_yet`, `change_request_deviation_final` and
`change_request_deviation_not_incorporated`; the table is in its CLAUDE.md, "Error types"). The BFF passes it through, beside the message, with the status it
gives it: `mapUpstreamError` (the PATCH handlers) on the 400, 403, 409 and 422, and
`mapApprovalDecisionError` on the decision route's 403 and 409 (`errorBody.ErrorCode`, `writeErrorCode`,
`upstreamErrorCode`). The code is read from the upstream envelope (`apierror.Error.Body` holds it whole,
`maxEntityErrBody`) and kept only when it is a plain lower-case snake_case name of at most 64
characters, so nothing else reaches a client through it; a refusal with none (an older entity
service) adds no key, and `mapUpstreamErrorGeneric` (every other endpoint) never echoes it, as it never
echoes the message. The CSM webapp does not branch on it today (it keys on the 409 status); it is
there for the next client that has to. Pinned by `TestUpstreamErrorCodesPassThrough`.

## Opening an approval stage's assignment group (`GET /groups/{id}`)

`GET /change-requests/{id}/approvals` now carries `assignmentGroup: {id, name}` on
each stage (`null` for Customer Approval / Customer Review, whose approvers are the
project's registered contacts rather than a group); the response is still passed
through untouched. `GET /groups/{id}` (`GroupHandler.GetGroup`, `PermView` -- the same
level as `POST /groups/search` and `POST /users/search`, which already expose staff
names and emails) forwards to the entity service's `GET /groups/{id}` and returns its
`{id, name, description, email, manager, members: [{id, name, email, userType, role}],
total}` untouched.

* `id` is a **group** id (the `assignmentGroup.id` from the approvals response), not a
  team id -- `POST /groups/search` lists the same group ids, while `GET /teams/{id}/members` is the team registry.
  It must be a UUID (400 `ErrMsgInvalidUUID` otherwise, no upstream call).
* **Internal staff only.** The BFF does not widen it: entity-service refuses an
  external caller with 403 and the BFF returns that as 403 (`mapUpstreamErrorGeneric`);
  an unknown group is 404, and a group with no members is a 200 with `members: []`.
* PostgreSQL data source only (entity-service does not register the route otherwise).
* Declared in `openapi.yaml` (`/groups/{id}`, `GroupDetail`, and
  `ChangeRequestApprovalGroup` on `ChangeRequestApproval`), so
  `TestEveryRegisteredRouteIsInOpenAPI` does not list it. Tests: `TestGetGroup`,
  `TestGetChangeRequestApprovals_PassesAssignmentGroupThrough` (`groups_test.go`) and
  `TestGetGroupSendsGetToGroupsID` (`internal/entity/customer_client_test.go`).
