# Portal-driven membership writes

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Portal-driven membership writes

`CSM_MIGRATION_PORTAL_WRITES_ENABLED` (on unless `"false"`; also needs the `SALES_ENTITY_*` set)
registers four write endpoints under the existing `/projects/{id}/contacts`
namespace. They are how **both** portals change who is a contact on a project:
the Customer Portal when a customer admin manages their own users, and the CSM
Portal when an account manager does it for them. Same endpoints, same
semantics, one implementation — `service.ProjectMembershipWriteService`
(`project_membership_write_service.go`), `handler.ProjectMembershipHandler`.

The CSM database is the source of truth. Salesforce is kept in step, not read
from as an authority. The Service Bus subscriber still feeds
Salesforce-originated changes into the ingest above, so a portal write and a
Salesforce edit converge on the same rows.

### The write ordering, and why the database commits last

Every one of the four follows the same shape:

1. Open the Postgres transaction. **Take a transaction-scoped advisory lock
   on the (project, address) pair**, then read the project and its account,
   and the membership that may already be there.
2. Write **Salesforce inside that transaction**, searching before every create.
3. Write the rows through the existing membership `Upsert`.
4. Commit.

The property this buys, agreed explicitly: **the database and Salesforce are
updated together or neither is, and the caller gets an error.** The reasoning
is one asymmetry — Salesforce has no transaction, so once its write returns it
is final; PostgreSQL does, and rolling it back costs nothing. So the only
participant that can be undone goes **last**. Anything that fails before the
commit leaves both systems exactly as they were.

`repository.ProjectMembershipRepository.UpsertWithin` is what holds the
transaction open across the Salesforce half: it takes a
`MembershipWritePlan`, a callback given the resolved
`MembershipWriteContext{Target, Existing}` and returning the
`SalesforceMembershipUpsert` to write. This deliberately **reuses
`upsertMembershipTx`**, the same seven-step resolve-and-write the Salesforce
ingest uses — there is exactly one writer of customer memberships into
Postgres, and it did not get a second copy.

Two details worth knowing:

- **The Salesforce half runs before the row write, not after**, even though
  the design reads "write the rows, then Salesforce". The rows need the
  Salesforce ids: `project_contact.sf_id`, `account_contact.sf_id` and
  `"user".sf_id` are stamped from the records this step creates or finds.
  What matters for correctness is unchanged — the commit is still last, and
  it is still the only thing that can be rolled back.
- **Every Salesforce create is preceded by a search.** The Sales Entity
  create endpoints are deliberately not idempotent, so searching first is
  what makes a retry, a hand edit made directly in Salesforce, and an
  orphaned record from a previous failure all get *adopted* rather than
  duplicated.
- **A contact the membership already links to is read by ID, not by
  address.** `project_contact.email` (the address the person was invited
  under) and the Salesforce Contact's own `Email` are different fields and do
  drift apart — `domain.UserContactAccess` compares them for exactly that
  reason. Resolving a known membership by address could therefore miss its
  Contact, and the search-first rule would then do the wrong thing very
  confidently: create a second Contact, create a second `Project_Contact__c`,
  and leave the real membership untouched while the role change or
  deactivation reported success. `writeSalesforce` calls `GetContact` with
  `MembershipWriteContext.Existing.ContactSfID` whenever it has one, and only
  falls back to the address search when that id does not resolve (so every
  self-healing path still works).
- **Concurrent writes for the same (project, address) are serialized**, by
  `pg_advisory_xact_lock(hashtextextended(projectId || '|' || email, 0))`
  taken as the transaction's first statement. Under READ COMMITTED the reads
  in step 1 see nothing of an uncommitted sibling, and those reads are what
  decide between "invite" and "change" — so a double-submitted invitation, or
  two admins inviting the same person at once, would both find no membership,
  both search Salesforce (both searches finishing before either create), and
  both create. Two Contacts, two `Project_Contact__c` records, two e-mails.
  The lock holds for the whole write *including* the Salesforce calls, which
  is the point: that is exactly the window. It is keyed per (project,
  address), so unrelated writes never queue behind each other — and the same
  address being invited to two different projects at once is still two
  Salesforce contact searches, which the search-first rule handles only if
  the first has committed. That narrow case is unchanged.

**The one residue.** A commit that fails *after* Salesforce succeeded leaves a
Salesforce record with no row behind it. The search-first rule makes that
self-healing — the next write for the same person adopts it — but it is also
recorded, so it can be retried rather than lost:
`repository.ErrMembershipCommitFailed` marks that specific case, and
`recordSalesforceOrphan` writes it to **`event_publish_failures`** with
`eventType = "salesforce.membership_write"`, the membership Salesforce id as
`entityId`, and a JSON payload of what should have happened (operation,
project, email, the ids, state, roles, whether the contact/membership was
created). That table was reused rather than a new one added: its shape already
fits exactly (a type, the id it is about, the JSON, the error, a `resolved_on`),
and it already has a repository, a service, a search endpoint and a resolve
endpoint — so the backlog is visible the day this ships instead of needing its
own API first. A dedicated `salesforce_write_failures` table would have been
the same five columns with a second copy of all of that around them. **Nothing
drains it automatically**; recording it is the whole of the commitment here.
The caller gets a 503 ("the change could not be saved; please try again"),
which is accurate: retrying is both safe and the right thing to do.

### The four endpoints

Authorized by `authorizeMembershipWrite`: trusted callers pass; a customer must be
REGISTERED on the project (else 404) and hold `customer_admin`/`partner_admin` (else 403), and their
own email replaces `inviterEmail`. No `M2MClientIDs` entry is needed for the portal.

`{id}` is the CSM project UUID, so these sit beside the search and get already
in that namespace. `{email}` keys the membership — the way the Customer Portal
addresses a contact today, and the only identifier a caller has before the
person exists in either system. `created_by`/`updated_by` is
`portal-membership-write` (`domain.PortalMembershipWriteActor`), distinct from
the ingest's `salesforce-sync`, and the DATABASE onboarding step records
`eventType = PORTAL_WRITE` stamped with the Salesforce record's own
`LastModifiedDate` so the echo of that very write is recognised as not newer
by the ingest's duplicate guard.

| Endpoint | Body | Success | Errors |
|---|---|---|---|
| `POST /projects/{id}/contacts` | `{email, firstName?, lastName?, roles: []}` | **201** + `ProjectMembership` | 400 bad address / unknown role / no roles, 403, 404 unknown project, 409 already an active contact or a missing Salesforce id, 503 |
| `POST /projects/{id}/contacts/validate` | `{email, inviterEmail?}` | **200** + `ProjectMembershipValidation` (`valid:false` + `reason` CONFLICT/FORBIDDEN/INVALID + `message` for a refusal; INVALID with the generic support message when a Salesforce id is missing) | 400 bad address, 403 not internal, 404, 503 |
| `PATCH /projects/{id}/memberships/{projectContactId}` | `{roles: []}` | **200** + `ProjectMembership` | 400 not a UUID / bad role, 403, 404 unknown id or an id of another project, 409 missing Salesforce id, 503. Keyed by `project_contact.id`: no address in the URL |
| `DELETE /projects/{id}/memberships/{projectContactId}` | — | **204** | 400 not a UUID, 403, 404 unknown id or an id of another project, 409 missing Salesforce id, 503 |
| `PATCH /projects/{id}/contacts/{email}` (**deprecated**) | `{roles: []}` | **200** + `ProjectMembership` | 400, 403, 404, 409 missing Salesforce id, 503. Same code as the id route; the address in the URL reaches access logs |
| `DELETE /projects/{id}/contacts/{email}` (**deprecated**) | — | **204** | 400, 403, 404, 409 missing Salesforce id, 503 |
| `POST /projects/{id}/internal-contacts` | same body as the invite | **201** + `ProjectMembership` | 400 not an internal project / domain not allowed / deactivated user, 403, 404, 409. Internal projects only; **not** behind `CSM_MIGRATION_PORTAL_WRITES_ENABLED` or the Sales Entity settings |
| `POST /projects/{id}/internal-contacts/remove` | `{email}` | **204** | 400 not an internal project, 403, 404. Email in the body, not the URL; same ungated registration |
| `POST /projects/{id}/internal-contacts/roles` | `{email, roles}` (at least one role) | **200** + `ProjectMembership` | 400 not an internal project / unknown, no or not-allowed roles (only Portal user and Admin), 403, 404. Email in the body; same ungated registration (the `PATCH .../contacts/{email}` route is behind the Salesforce-write flag) |
| `POST /projects/{id}/memberships/{projectContactId}/resend-invitation` | — | **204** | 400 not a UUID, 403, 404 unknown id or an id of another project, 409 not INVITED or missing Salesforce id, **429** inside the cooldown, 503 |
| `POST /projects/{id}/memberships/bulk` | `{action: update_roles\|deactivate\|resend_invitation, projectContactIds: [] (1-10), roles?: []}` | **200** + `{results:[{projectContactId, status ok\|failed\|skipped, code?, message?}], succeeded, failed, skipped}` | 400 for a bad body only (nothing written); every per-membership refusal is in its item, with the status the single write gives. One action over several memberships, same registration flag |
| `POST /projects/{id}/contacts/{email}/resend-invitation` (**deprecated**) | — | **204** | 400, 403, 404, 409 not INVITED or missing Salesforce id, **429** inside the cooldown, 503 |

**Membership writes by row id.** The three change routes exist twice: keyed by
`project_contact.id` under `/projects/{id}/memberships/{projectContactId}`
(preferred) and keyed by `{email}` under `/contacts` (deprecated, kept while
clients move over). Both resolve to one membership row and then run the same
service code (`updateRoles`, `deactivate`, `resend`). The row id is unique,
exists for a contact with no linked user, and removes the "which of the rows of
this address" ambiguity (`membershipByEmail` picks the oldest; the id form
hands the plan exactly the named row, `UpsertWithinRow`). It is read from
`projectContactId` on each row of `POST /projects/{id}/contacts/search` and on
the invite and role-change responses; `id` on a contact row is still the user
id. The id is looked up inside the project in the path: a row of another
project is a 404, like an unknown id, and a value that is not a UUID is a 400.
Role update and deactivation by id take the same `(project, address)` advisory
lock as the address form (and then the row locks), so the two never race on one
person. Resend takes no lock in either form: it reads the membership once,
checks the state and the cooldown, and publishes the invitation event, writing
no membership row. The route lives under `/memberships/`, not
`/contacts/`, because `GET /projects/{id}/contacts/{contactId}` (a user id)
already owns that wildcard position and `ServeMux` refuses a second wildcard
name there. On an internal project the id form calls the internal repository's
own id-keyed methods (`SetInternalMemberGroupsByID`,
`DeactivateInternalMemberByID`), which lock under the row's `(project, address)`
key and then read and update exactly that row (`membershipByID`), so two rows of
one address in an internal project are told apart too.

**Bulk (`BulkProjectMemberships`, `handler/project_membership_bulk.go`).** The id-keyed single writes in a loop, one membership at a time in request order, so each keeps its own lock, Salesforce steps and all-or-nothing commit and the batch is deliberately not atomic. Every id must be a UUID (checked before any write, so a bad one never leaves earlier ones committed), deduplicated (case-insensitively), at most 10 distinct (`maxBulkMemberships`; the OpenAPI array has no `maxItems` for that reason), `update_roles` needs at least one non-blank role after trimming (an empty list would strip everyone's roles at once), and `roles` on another action is a 400. The request lives under `REQUEST_TIMEOUT`: each write runs under its own `bulkItemTimeout` (20s) context, and a membership is started only while more than that plus `bulkResponseMargin` (5s, kept for sending the results) is left, so the answer always goes out inside the request's deadline; the rest are `skipped` (safe to send again), never half done. An item's failure carries the single write's status and message for the refusals whose text is safe (400, 403, 404, 409, 429, 503, 408); anything else is a generic 500 so no driver or Salesforce detail leaks. Authorization is the single write's, checked per membership.

**An id-keyed Salesforce write fails closed.** The address form self-heals: a
linked Contact that cannot be read by id falls back to an address search, and a
membership that is missing is created. The id form does neither
(`salesforceWriteIntent.ExactRow`): it reads the row's own `ContactSfID`, finds
the membership for (project, that contact) and requires it to be the row's own
`MembershipSfID`, else a 409 before anything is PATCHed; an unreadable linked
Contact is returned as the error. After the plan, `UpsertWithinRow` also rolls
back if the row the upsert touched is not the one named (`checkTouchedRow`).

**Logs carry no address.** `middleware.RedactPath` replaces the address
segment of the deprecated routes with `{email}` in the access log and in every
`writeServiceError` line (`handler.logPath`), including requests nothing is
registered for. `GET .../contacts/{contactId}` (a user id) and the static
`search`/`validate` segments are left readable. The path is matched both as
given and cleaned (`path.Clean`), case-insensitively, with `.` matching a
newline, so an encoded CR/LF, `//`, a trailing slash or a dot segment cannot
dodge it; any non-GET `/projects/{id}/contacts/{segment}[/resend-invitation]`
is redacted unless it is POST `search`/`validate`.

- **Invite** resolves the project and its account, finds the Salesforce
  contact by address and creates it only if absent, finds the membership for
  (project, contact) and creates it only if absent (otherwise PATCHes its
  state and roles), writes the rows, commits, then publishes
  `project_contact.invited`. State is `INVITED`, or `RE-INVITED` when a
  previously DEACTIVATED membership is being brought back. An address that is
  already an **active** contact on the project is a 409 ("change their roles
  instead") — the adopt-don't-duplicate rule is about the *Salesforce* record,
  not about re-inviting somebody who is already there. At least one role is
  required: an invitation granting nothing would provision an identity that
  sees an empty portal.
- **Validate** is Invite's dry run: the same caller gate, the same "already
  an active contact" rule and the same `InvitationValidator`, run against the
  project and membership read outside any transaction
  (`ResolveWriteContext`, no advisory lock). Nothing is written and nothing
  is published. A refusal is a 200 with `valid:false` so the caller can tell
  it apart from a failed check; a valid answer carries the Salesforce contact
  the invitation would adopt, if any. The Customer Portal calls it before
  showing the invite form.
- **Change roles** replaces the portal-managed labels of the Salesforce
  `Role__c` picklist (Portal user, Security Contact, Lead, Admin) and, with
  them, the membership's project groups. `Role__c` is PATCHed as a whole list,
  so `mergePortalManagedRoles` keeps every other label already on the fetched
  Salesforce membership (Business Contact, the six D2 labels, anything
  unknown) after the requested ones; the groups are derived from that merged
  list, so a Business Contact keeps `Business Contact  Group`. When the fetched
  membership carries neither `roles` nor `role`, the write fails (503) rather
  than overwrite blind. A re-invitation PATCHes roles the same way. The state is
  untouched (the PATCH sends only `role`). An empty list is accepted and removes
  every portal-managed role.
- **Deactivate** sets `DEACTIVATED` in both systems. Never a delete:
  DEACTIVATED is a real value of both the Salesforce picklist and
  `project_contact_state_enum`, and it is what the portal does today. The
  roles are left exactly as they are — the derived admin role ignores
  deactivated memberships, so nothing has to be erased to drop it.
- **Resend invitation** writes nothing at all. It re-publishes
  `project_contact.invited` with `resend: true`, which is the one thing that
  makes csm-notification-service bypass its own already-sent guard (that guard
  is what stops a duplicate Salesforce event turning into a duplicate email,
  so a deliberate resend has to say so). Valid only while an invitation is
  outstanding — `INVITED` or `RE-INVITED`. REGISTERED means they already
  accepted and DEACTIVATED means they should not get one; RE-INVITED is not
  the product of a resend but the state **Invite** writes when it brings a
  deactivated contact back, so a person left in it by a failed notification
  has the same right to a retry as an `INVITED` one. A
  **five-minute cooldown per membership** is enforced from the EMAIL step's
  `updatedOn` in the onboarding ledger (the record of when an invitation was
  actually sent, written by csm-notification-service itself rather than
  guessed at here); inside it the call is a 429. No EMAIL step yet means none
  has been sent, so there is nothing to wait for. With no publisher
  configured this is a 503 rather than a silent success: unlike an
  invitation, whose database and Salesforce writes are the substance of the
  call, a resend **is** the event.

**A missing Salesforce id fails the write cleanly.** Every write needs the
project's `sf_id` and its account's `sf_id`; a write on a membership that is
already there (role change, deactivate, re-invite, resend) also needs that
membership's `project_contact.sf_id` and its contact's Salesforce id. If any
is NULL or blank, `requireSalesforceLinks` (resend: an inline check) refuses
the call with a **409** carrying a generic, per-operation message ("This
contact can't be updated right now. Please contact Choreo Labs support.") **before any
Salesforce call**, and logs the operation, the project and membership ids and
which ids were missing. The alternative was worse on every path: a NULL
`project.sf_id` failed the target read with a raw driver error (bare 500); a
blank one reached Salesforce and was refused there with an internal
validation message, sometimes after a Contact had been created; and a
membership with no `sf_id` was looked up by (project, contact) and, on a miss,
a second `Project_Contact__c` was created — for a deactivation, a new
DEACTIVATED record beside the real one. 409 rather than 400/404/503: the
request is well-formed, the rows exist, and retrying will not help until the
data is fixed; what blocks it is the rows' current state, and a
`ConflictError` message reaches the caller verbatim.

`apierror.TooManyRequestsError` was added for the cooldown (429 in
`writeServiceError`) — the first rate-limit this service applies, and a
deliberate caller-pacing decision rather than a downstream limit passed
through, so its message is returned to the caller.

`roles` on the wire are the raw Salesforce `Role__c` labels
(`Portal user` / `Security Contact` / `Lead` / `Admin`), matched
case-insensitively and normalised to Salesforce's own spelling before being
sent. A label Salesforce would reject is a **400 naming it**, not an
`ignoredRoles` log line: the ingest is right to tolerate an unknown role on a
record Salesforce already holds (refusing would strip a real membership over a
vocabulary gap), and wrong to tolerate one a caller is asking us to write.

### Deferred Salesforce writes (`project_membership_deferred_write.go`)

The ordering above makes every invitation fail with 503 while
sales/sales-entity-service (or Salesforce behind it) is down, and a customer
admin can do nothing about that. With `SALESFORCE_DEFERRED_WRITES_ENABLED=true`
a **first invitation** survives the outage; everything else keeps failing fast.
The Salesforce half then runs in **sales-entity-service** (its
`membershipwrite` package), the service that owns the Salesforce connection;
this service keeps the decision, the ledger and both CSM transactions.

1. `Invite` tries Salesforce synchronously as always. Only when the validator
   or the write fails with `ServiceUnavailableError` (connection error,
   timeout, 5xx, an answer with no id) **and** the project has no membership
   for the address yet does it fall through. A validation refusal, a conflict,
   or a re-invitation of a DEACTIVATED row (which already has Salesforce ids
   and would be an UPDATE there) is never deferred.
2. The rows commit with NULL `sf_id` columns (`"user"`, `account_contact`,
   `project_contact`; the repository never matches or stamps a blank id, and
   records **no** DATABASE onboarding step, because the ledger is keyed by
   the membership id) plus a `salesforce_write_request` row (migration 0249:
   the admin's request as JSON `intent`, status PENDING) in the same
   transaction. Then `salesforce.membership_write.requested` is published to
   `SALESFORCE_WRITE_EVENT_HUB_TOPIC`, keyed by the request id, **carrying the
   whole intent and the project's and account's Salesforce ids** (Sales Entity
   cannot read this database), and `published_on` is stamped. The caller gets
   **201** with `salesforceSync: "PENDING"` and empty ids.
3. sales-entity-service consumes the command on two tiers (its own
   `SALESFORCE_WRITES_*RETRY*` policies: short fixed, then a dead-letter topic
   with exponential backoff), performs the write **search-first** (contact by
   address, membership by project and contact; create on a miss, PATCH state
   and roles otherwise) so a redelivery adopts rather than duplicates, and
   publishes `salesforce.membership_write.completed` (both ids, the stored
   state and roles) or `.failed` (`terminal: true` for a Salesforce refusal,
   `false` when its retries ran out) to `SALESFORCE_WRITE_RESULTS_TOPIC`.
   Before writing it runs the invitation checks the validator could not run
   during the outage, from the command's `allowedAccountSfIds` (the project's
   account and its partners, read here at deferral time) and `inviterEmail`:
   at most one contact per address, the inviter on an allowed account, no
   take-over of another account's live membership, the address's domain in
   the base account's or a partner's domain list, and adoption of an existing
   contact only from an allowed account. A refusal is a terminal `.failed`.
4. `startSalesforceWriteResultConsumers` (`internal/server/salesforce_write_consumer.go`)
   consumes the results. `CompleteDeferredSalesforceWrite` re-reads the
   request (settled → acknowledge; this is what makes a duplicate result
   harmless), reads the records back through Sales Entity's REST API
   (`GetProjectContact`, `GetContact`) and maps them with the ingest's
   `buildMembershipUpsert`, then in **one transaction** upserts the rows with
   the ids, records the DATABASE step and marks the request SUCCEEDED, and
   only then publishes `project_contact.invited`. The invitation email and the
   identity provisioning therefore wait for the Salesforce id; nothing else
   publishes that event for a deferred row (the Salesforce echo stays silent
   because the row is already INVITED). `FailDeferredSalesforceWrite` marks
   the request **FAILED** with Sales Entity's reason.
5. A result whose handling cannot finish (Sales Entity REST or the database
   unavailable) is retried per the results policies; on the dead-letter
   tier's last call the request is marked FAILED naming the Salesforce ids it
   could not stamp, so it never sits PENDING with nothing behind it. A
   terminal problem (the row is gone, the records do not add up) is FAILED at
   once.
6. While a request is PENDING, `UpdateRoles`, `Deactivate` and
   `ResendInvitation` answer **409** with code `salesforce_sync_pending`
   ("still being synced to Salesforce"). Once it is FAILED, or was never
   published, `UpdateRoles` and `ResendInvitation` answer **409**
   `salesforce_sync_failed` and `Deactivate` runs **locally** (no Salesforce
   half to undo), closing the request as CANCELLED so nothing picks it up. A
   row with no id and no request keeps the generic missing-id refusal.
   `salesforce_write_request.retryable` tells a FAILED row's two causes apart
   (retries exhausted vs. refused). A PENDING request that was never
   published (the command publish failed) reads as FAILED everywhere -- the
   contact lists, the refusals and the local removal -- since nothing will
   consume it without a re-publish. The contact reads
   (`POST /projects/{id}/contacts/search`, `GET …/{contactId}`) carry
   `salesforceSync: PENDING | FAILED` from the latest request row, read
   best-effort through `WithProjectContactSalesforceSync`.

What the event path does **not** cover: a command or result that is never
delivered (the row stays PENDING, `published_on` says whether the command
left at all), and an outage that outlives Sales Entity's retries (the row
says FAILED). Both need a re-publish — a sweep or a manual retry — which is
deliberately not part of this change. `membership_registration_service.go`
already skips rows with a blank `sf_id`, so a person who signs in before the
sync lands is registered on a later login. The local stack exercises the
whole loop with `scripts/csm-compose/sf-deferred-e2e.sh` and a mock
sales-entity-service that plays the consumer.

### The Sales Entity write client (`internal/salesentity/membership_writes.go`)

`SearchContactByEmail` (`POST /contacts/search {email}`), `CreateContact`
(`POST /contacts`, 201), `SearchProjectContact`
(`POST /project-contacts/search {projectId, contactId}`),
`CreateProjectContact` (`POST /project-contacts`, 201),
`UpdateProjectContact`/`UpdateProjectContactState`/`UpdateProjectContactRoles`
(`PATCH /project-contacts/{id}` with `state` and/or `role`), and
`UpdateContactLockout` (`PATCH /contacts/{id}` `{lockoutStatus}`).

Two contract details that are easy to get wrong:

- **Absence is an answer, not an error.** The by-Id `GetContact`/
  `GetProjectContact` above map an empty result to a 503 (the Salesforce event
  can arrive before the record is visible). The two *search* methods here do
  the opposite and return `found = false` with no error — "no such contact" is
  exactly what tells the caller to create one. A row that comes back not
  actually carrying the address asked for is also `found = false`: a duplicate
  contact is recoverable, a membership written for the wrong person is not.
- **`PATCH /project-contacts/{id}` answers 200 with an EMPTY body** when its
  own re-read fails, even though the write itself succeeded. That is decoded
  as a zero `ProjectContact` and **no error** — treating it as a parse failure
  would roll back a transaction over a write that actually landed. The caller
  keeps the id it already held.

**Dependency**: the two create endpoints are being added to
`sales-entity-service` in a parallel change (branch
`sales-entity-contact-create`) to exactly this contract. Until they are
deployed, `CSM_MIGRATION_PORTAL_WRITES_ENABLED` must be set to `false`: the
routes are then not registered at all, so a portal
built against them fails loudly with a 404 instead of writing one system and
not the other.

### Admin is a project role now, and the account-level role is derived

**The bug this fixes.** Salesforce's `Admin` role used to map straight to the
**global** `customer_admin`/`partner_admin` role on the user, with nothing
recorded per project — and `syncGlobalRoles` computed its revoke list as
`managedAdminRoles - wanted` from *the single membership being processed*. So
processing any one non-admin membership **revoked that user's admin
everywhere**. A customer admin on project A who was also an ordinary portal
user on project B lost their admin the moment B's membership was re-ingested.

**The agreed model.** Admin is stored per project, and the account-level role
is derived from it: admin on any project under an account means admin on every
project under that account, and nothing outside it.

- `project_role_enum` **already carried `ADMIN`** (migration 0028 declared
  all five values up front), so there was no enum to widen — the task brief
  expected one, and the schema had already done it. What was missing is the
  vocabulary a membership can attach to: a membership reaches its roles
  through `project_contact_group → project_group → project_group_role →
  project_role`, never `project_role` directly. **Migration 000084** seeds the
  `ADMIN` `project_role` row, an `Admin` `project_group`, and the link between
  them, idempotently (those rows are normally seeded by the ServiceNow sync,
  so this has to be safe against a database that already has them).
  `mapProjectGroups` maps Salesforce `Admin` → that group, alongside the
  existing PORTAL_USER / LEAD_USER / SECURITY_CONTACT mappings.
- `mapGlobalRoles` no longer decides admin at all. It returns `external` plus
  `customer`/`partner` (from the contact's account classification, decision
  D1), and separately reports **which** of the two admin roles this contact
  would hold (`SalesforceMembershipUpsert.AdminRoleName`: `partner_admin` for
  a Partner-classified account, else `customer_admin`) — never whether they
  hold it.
- `syncDerivedAdminRole` (step 8 of the upsert, after the project groups are
  written; also the Contact writer, and the membership DELETED path) decides
  that, as **one query over the user's memberships**:

  ```sql
  SELECT EXISTS (
    SELECT 1
    FROM "user" u
    JOIN account_contact ac ON LOWER(ac.user_name) = LOWER(u.user_name)
    JOIN project_contact pc ON pc.account_contact_id = ac.id
    JOIN project_contact_group pcg ON pcg.project_contact_id = pc.id
    JOIN project_group_role pgr ON pgr.project_group_id = pcg.project_group_id
    JOIN project_role pr ON pr.id = pgr.project_role_id
    WHERE u.id = $1
      AND pr.role = 'ADMIN'::project_role_enum
      AND (pc.state IS NULL OR pc.state <> 'DEACTIVATED'::project_contact_state_enum))
  ```

  It binds only the user id — nothing about the membership in hand — which is
  precisely what makes the old failure impossible. Running it *after* step 7
  is what makes the membership being written count. A failed derivation aborts
  the write rather than quietly deciding "not an admin", which would revoke a
  real admin's role on a transient error.

  **Which role is the contact's, not the membership's.** The admin role (like
  `customer`/`partner`) follows the contact's account classification, so it
  no longer matters which membership is in hand: every writer passes the same
  `AdminRoleName` for the same contact, the user holds that one role when
  they are an admin, and the other is revoked. An earlier version split the
  answer by `ac.account_id <> p.account_id` per membership, which disagreed
  with ServiceNow for a partner's employee on the partner's own project and
  gave `partner_admin` to a related contact on another account's project;
  before that, a single "admin anywhere" answer combined with the role of the
  membership in hand let a non-admin partner membership trade one role for
  the other. The contact's own Salesforce `isCsAdmin` is an additional grant,
  never a revocation condition.

A deactivated membership's `ADMIN` role does not count, which is how
deactivating someone's last admin project drops their account-level role
without erasing anything. A membership DELETED in Salesforce re-derives the
role in the same transaction as the deactivation.

### Account roles on the contacts search

`POST /projects/{id}/contacts/search` lists only live memberships: DEACTIVATED
rows (the ingest's soft delete; ServiceNow hard-deleted them, so no portal ever
listed one) are left out of both the page and `total`. The change-request notice
recipients (`cr_notice_repo.go` `ProjectContactEmails`) and the SLA-status
customer-admin check (`project_stats_repo.go` `hasCustomerAdminContactExists`)
leave them out the same way. It returns each contact's
**`accountRoles`** alongside their project `roles` — a separate list, never
merged: `roles` is what they may do on *this* project, `accountRoles` what they
are across the account. It is read from `user_role`/`role` (where
`syncDerivedAdminRole` materialises the derived admin role) restricted to the
five names this write path owns — `external`, `customer`/`partner`,
`customer_admin`/`partner_admin` — so an internal role a staff account happens
to hold can never leak into a customer-facing contact list. Empty for a row
with no linked `"user"`. The point of it is the admin entry: both
portals can render an Admin badge on a contact list without a second call per
row.
