# Salesforce ingest

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Salesforce Account ingest

`POST /salesforce/events` accepts the ASB envelope `{eventType, entity, referenceId}`
from `sales-apex-trigger-subscriber`, which forwards every envelope to this endpoint (and, while it still ran, to ServiceNow).
Wired in `internal/server/routes.go` only when a pool is available and all four `SALES_ENTITY_*`
vars are set — the same optional all-or-nothing style as Event Hub.
`Config.Validate` rejects a partial REST sales-entity-service set at startup.

`internal/salesentity` uses stdlib `net/http` and an OAuth2 `client_credentials`
grant, then REST `POST /customer-search` with `{ids, isRealTime: true, limit: 1}`
against Choreo id `sales/sales-entity-service` (not GraphQL
`sales/entity-graphql-service`). Token is refreshed on 401. An empty
search result on CREATED/UPDATED/RESTORED is a 503 so the caller can retry
(the event can arrive before Salesforce commits). This service does not call
Salesforce REST; the REST sales entity-service does.
Non-Account entities return 204 and are ignored (do not 400 — ASB would
retry forever).

**What the Account branch writes** (`upsertAccount` + `mapSalesEntityCustomer` in
`salesforce_event_service.go`, `UpsertFromSalesforce` in `account_repo.go`). The
UPDATE lists only Salesforce-owned columns; `account_repo_salesforce_test.go` pins
the list.

- Plain assignment (a value cleared in Salesforce clears here): `name`, `sf_id`,
  `industry`, `region`, `global_pod`, `phone` (a value over 64 characters keeps the
  stored phone), `sales_region`, `sub_region`, `life_cycle` (`status`),
  `naics_industry`, `sub_industry`, `classification`, `technical_owner_id`, the
  billing address (`street`, `city`, `state_province`, `postal_code`, `country`),
  `account_manager_id` (`owner.email`), `activation_date`, `lost_date`, `lost_reason`,
  `primary_partner_sf_id` (`primaryPartnerAccountId`, migration 0291).
  Also plain assignment: `customer_success_manager_id` (`csmEmail`),
  `secondary_technical_owner_id`, `renewal_account_manager_id`
  (`renewalManager.email`), `account_vertical`, `lost_reason_category`,
  `deactivation_date`. Also `arr_today` (`arrTodayInUsd`, Account.ARR_TODAY__c
  converted to USD by Salesforce, migration 0310): written by its own `UPDATE ... WHERE sf_id = $1` after the upsert
  (`writeAccountArrQuery`), so the shared column lists stay as they are. Only
  `arrTodayInUsd` is read, never the record-currency `arrToday` (the org is
  multi-currency) nor `arrNow`. It is realtime-only
  in Sales Entity (`GetCustomer` always asks for realtime). If it is a formula or
  roll-up it fires no event and the duplicate guard skips an unmoved
  `lastModifiedDate`: refresh with `POST /salesforce/accounts/{sfId}/refresh`. Migration 0321 cleared the values stored before the USD switch (they were `ARR_Now__c` in the record's currency); each account fills in again on its next event or refresh.
  It is returned as `arrToday` (a decimal string) on `GET /accounts/{id}` only, never on a project
  (`AccountService.callerMaySeeCommercialData`: internal staff on an internal portal; machine-to-machine clients are excluded).
  A NULL cleared in Salesforce clears the column. For the
  three person columns only, an empty email clears but an email CSM cannot resolve
  to a user (no match, provisioning off or failed) keeps the stored value
  (`Keep*` flags on `SalesforceAccountUpsert`, `$33`-`$35`); the event still succeeds.
- Never written: `number` on an existing row (a new row gets the Salesforce Id,
  decision D9), `cre_team_id`, `sre_team_id`, `support_tier`, `support_timezone`,
  `suspension_process_state`, the AI flags (`ai_gen_response_enabled`, `smart_knowledge_base_suggestions_enabled`, `ai_tool_use_enabled`), `drive_location`.
- Person references resolve by email against `"user"` (`LookupUserIDByEmail`); an
  email with no user logs a WARN with the role and email, and writes NULL
  (`account_manager_id`, `technical_owner_id`) or keeps the stored value (the three
  person columns above).
- A value longer than its VARCHAR column (`accountColumnLimits`) or a date that does
  not parse (`2006-01-02`) is written as NULL with a WARN, so one bad field cannot
  fail the event.
- A customer with no name is acknowledged (204, no retry, no dead letter), logged,
  and recorded FAILED in `salesforce_ingest_state`.

**Duplicate guard and ledger.** CREATED/UPDATED/RESTORED run `shouldSkipIngest`
with entity `account` and the customer's `lastModifiedDate`, then write the account
row and a SUCCEEDED ledger row in one transaction; a failed write records FAILED
(best effort) and returns the error so Service Bus redelivers. `EnsureAccount`
writes without the guard (the row is known to be missing).

**DELETED** sets `account.deleted_on` (migration 0171, decision D7) and writes a
DELETED ledger row in one transaction, stamped with the current time or the recorded
version when that is later (Salesforce's clock can run ahead of ours), so the row
really becomes DELETED and the RESTORED that follows is not skipped. No Sales Entity
read. `deactivation_date` is not touched: it is Salesforce's contract end date. Any
later CREATED/UPDATED/RESTORED clears `deleted_on`. Never `DELETE FROM account`
(project → account is `ON DELETE CASCADE`). `SearchAccounts` excludes
`deleted_on IS NOT NULL`; `GetAccountByID`, `LookupAccountIDBySfID` (so
`EnsureAccount`), the partner lookup and the joins from projects/cases/global search
still see the row.

**Primary partner and life cycle on the account reads.** `hasPrimaryPartner` on
`GET /accounts/{id}` and `POST /accounts/search` is `primary_partner_sf_id IS NOT NULL`;
it used to be "any partner link in `account_relationship`", which has no primary
marker and overstated it for an account with a non-primary partner. The column fills
only when the Account ingest writes the account, and until then `hasPrimaryPartner`
reads false. Its only reader is ACP's CSM-only mode (`ACP_SALES_ENTITY_READS=off` in
csm-scheduled-tasks), where it moves an invoice suspend date. Both reads also return
`lifeCycle` (`account.life_cycle`), and the opportunity and project-opportunity link
reads return `sfId` (`sf_opportunity.sf_id`, `sf_opportunity_link.link_sf_id`), all
`null` when not set.

**Backfill after 0291: `POST /salesforce/accounts/{sfId}/refresh`, not replayed events.**
A replayed `UPDATED` event for an account the ledger already holds at that version is
skipped by the duplicate guard, so it never writes the new column. `RefreshAccount`
(`salesforce_account_refresh.go`) writes the account from its current Salesforce record
with the guard off; incoming events keep it. Internal callers only, registered only
with the Account ingest on; it does not refresh partner links. Call it once per account
(`SELECT sf_id FROM account WHERE sf_id IS NOT NULL AND deleted_on IS NULL`). Every
refresh stamps the account's ledger row (`updated_on`, and `status` FAILED when the
write failed), so before turning on ACP's CSM-only mode this must return 0, or only
accounts that are known to be broken (`<start>` = when the backfill began):

```sql
SELECT COUNT(*) FROM account a
LEFT JOIN salesforce_ingest_state s ON s.entity = 'account' AND s.sf_id = a.sf_id
WHERE a.sf_id IS NOT NULL AND a.deleted_on IS NULL
  AND (s.updated_on IS NULL OR s.updated_on < '<start>' OR s.status <> 'SUCCEEDED');
```

### Matching a Salesforce Id

`salesforceIDEqual` (`internal/salesentity/client.go`, exported as `SalesforceIDEqual`) checks that a Sales Entity
result is the record asked for. A 15-character Id is case-sensitive (`...ab` and `...AB` are different records); an
18-character Id is those 15 characters plus 3 that record which of their letters are upper case, so it still names its
record when its case has been changed. Both are reduced to the record's 15 characters in their real case
(`canonicalSalesforceID`) and compared exactly; anything else is compared as it is. It used to ignore case throughout.
A test Id needs a real suffix: `...001AAA` with a letter in its first 15 is not a valid 18-character Id.

### One row per sf_id

`sf_id` is not unique, so every ingest write and parent lookup updates ONE row by `id`;
the tie-break lives in `internal/repository/sf_id_resolve.go`. Deletes still hit every copy.

## Salesforce membership ingest and onboarding steps

The same `POST /salesforce/events` endpoint also ingests customer **memberships**
— Salesforce `Project_Contact__c` (a Contact's membership of a project) and
`Contact` — unless `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED=false` (on by default).
Off, `routes.go` constructs the service with `NewSalesforceEventService`, which
acknowledges those entities with 204 and ignores them (the behaviour before this
branch existed). On, it uses `NewSalesforceEventServiceWithMembershipIngest`
with a `service.MembershipIngest` (membership repo, onboarding-step repo, the
same `salesentity.Client`, the Contact writer's `SalesforceContactRepository`,
and the optional `eventPublisher`). This is the
**only** writer of customer memberships into Postgres: the customer portal and
the hourly reconcile job never write these tables themselves, they replay the
envelope (`{eventType, entity: "Project_Contact__c", referenceId}`) to this
endpoint and let the ingest re-read Salesforce.

**Entity dispatch** (`salesforce_event_service.go` → `salesforce_membership_ingest.go`;
entity names are matched case-insensitively, `Project_Contact` is accepted as
an alias of `Project_Contact__c`, and the raw value is logged):

| Entity | Event | Action |
|---|---|---|
| `Project_Contact__c` | CREATED / UPDATED / RESTORED | `GetProjectContact` (REST `POST /project-contacts/search`) then `GetContact` (`POST /contacts/search`) → `ProjectMembershipRepository.Upsert` in one transaction → DATABASE step → publish `project_contact.invited` if the state is INVITED / RE-INVITED. It is published to **`PROJECT_EVENT_HUB_TOPIC`** (default `project-events`), not the shared `EVENT_HUB_TOPIC`: onboarding gets its own topic so a case-event backlog cannot delay an invitation, and its dead-letter queue can be watched on its own. Same broker and credentials, same failure recording — only the topic differs, and csm-notification-service consumes it with its own consumer group. |
| `Project_Contact__c` | DELETED | `project_contact.state = DEACTIVATED` for that `sf_id`, and in the same transaction the user's account-level admin role is re-derived (`syncDerivedAdminRole`; the contact is read for its classification and `isCsAdmin`, and an unreadable contact leaves the roles alone); unknown id is a no-op (still 204). Never `DELETE FROM` |
| `Contact` | CREATED / UPDATED / RESTORED | The Contact writer (below): `GetContact` once, write `"user"` / `account_contact` / contact-derived roles + ledger, then the CREATED/UPDATED path above for each of its `memberships` **with the fetched contact** (no second read); every membership is attempted, the first error is returned |
| `Contact` | DELETED | No fetch: `account_contact.is_active` and `"user".is_active` = FALSE by `sf_id`, ledger stamped DELETED. Never a hard delete |
| anything else | any | 204, ignored |

An empty sales-entity-service result is a 503 (the ASB event can arrive before
Salesforce commits), the same posture as the Account branch.

**Duplicate-event guard.** Salesforce emits several UPDATED events per save and
the portal replays the envelope after its own write, so the same version
arrives more than once. `ingestMembership` parses the record's
`lastModifiedDate` (`2026-09-18T06:37:07.000+0000`, `parseSalesforceLastModified`)
and skips the upsert (204) when the membership's DATABASE step is `SUCCEEDED`
with an `eventModifiedOn` that is not older. A `FAILED` step never blocks a
retry. An unparseable date logs a warning and just runs the (idempotent)
upsert with `now()`.

**The upsert** (`repository/project_membership_repo.go`, actor
`domain.SalesforceSyncActor` = `salesforce-sync`) resolves every row by natural
key first and stamps `sf_id` on the way, so the same envelope can be replayed
any number of times and old rows that pre-date the flow get their `sf_id`
back-filled instead of duplicated:

1. `project` by `key` (the Salesforce subscription key), then by `sf_id` → 404.
2. `account` by `sf_id = contact.customerId`; a non-PARTNER membership falls
   back to the project's own account → 404. (The Contact writer, which runs
   first on a Contact event, ensures the contact's account with
   `EnsureAccount`; this step does not.)
3. `"user"` by `sf_id`, else by `LOWER(email)` — exactly one (`"user".email` is
   not unique; two matches are a 409 rather than a guess) — else inserted with
   `user_name = lower(email)`, `is_active = true`, `is_system_user =
   isCsIntegrationUser`. An existing row gets name / email / `is_system_user`
   refreshed, **never `user_name`** (it is the join key to `account_contact`).
4. Global roles (`user_role`, `mapGlobalRoles`): always `external`, plus
   `partner` when the **contact's account classification** is `Partner`
   (case-insensitive) and `customer` otherwise — decision D1, the ServiceNow
   script's basis; it used to follow the membership type (`PARTNER CONTACT`).
   `{customer, partner}` is a managed pair (`ManagedGlobalRoles`): the other
   half is revoked, so a reclassified account flips the role. When the
   classification is unknown (a portal write that has just created the
   contact) the contact is a customer and nothing is revoked. An integration
   user gets no global roles at all and nothing is revoked. A role name
   missing from the `role` table is a 503 naming it — the ServiceNow sync
   seeds those rows. The admin role is **not** decided at this step — see
   step 8.
5. `account_contact` by (`sf_id`, account), else (account, `LOWER(user_name)`),
   else inserted (`is_active = true`). `is_primary_contact` is Salesforce's
   `isPrimaryContact` on insert and update; when Sales Entity sends none it is
   FALSE on insert and left alone on update (the portal writes send none).
6. `project_contact` by `sf_id`, else (project, account_contact), else
   inserted; `email` and `state` (`INVITED` / `REGISTERED` / `RE-INVITED` /
   `DEACTIVATED`, `normalizeMembershipState`; anything else is a 400) updated.
7. Project groups (`project_contact_group`, `mapProjectGroups`, §6.4 of the
   onboarding design): `Portal user` + `Security Contact` → `Full Access`;
   `Portal user` → `General Access`; `Security Contact` → `Security Only`;
   `Lead` additionally → `Lead User Group`; `Admin` additionally → `Admin`
   (the group carrying the `ADMIN` project role, migration 0128 — `Admin`
   used to be global-only and recorded nothing per project); `Business
   Contact` additionally → `Business Contact  Group` (**two spaces**, the name
   ServiceNow gave it and the one stored in `project_group`, matched exactly;
   it carries the `BUSINESS_CONTACT` project role), so a contact can be, say,
   Portal user + Business Contact. The six labels with no CSM group (Business
   Owner / Promoter / Detractor, Technical Owner / Champion / Detractor) are
   ignored by decision D2; they and any unknown label are logged once per
   membership (`ignoredRoles` at info level, `unknownRoles` as a warning) and
   never fail the ingest. The row set is replaced. A missing `project_group`
   row is a 503. `salesforceRolesForGroups` maps the group back to `Business
   Contact`, so a portal deactivation that writes the stored roles back to
   Salesforce keeps it; the portal writes do not accept it as input.
8. The derived account-level admin role (`syncDerivedAdminRole`), run
   **after** step 7 so the membership just written counts: the user is an
   admin when any of their live memberships carries the ADMIN project role or
   the contact's `isCsAdmin` is set; the role is `partner_admin` for a
   Partner-classified account and `customer_admin` otherwise (the same basis
   as step 4), and the other one is always revoked. See "Admin is a project
   role" below for the bugs this replaced.

The DATABASE `onboarding_step` is written **inside the same transaction**
(`upsertOnboardingStep` takes a `querier`, satisfied by both the pool and a
`pgx.Tx`), so it can never disagree with the rows. On failure the ingest writes
`DATABASE = FAILED` with `lastError` best-effort and returns the original error.
`project_contact.invited` (`events.ProjectContactInvitedPayload`: membership /
contact Salesforce ids, email, given / family name, project name and key, the
raw Salesforce roles, `isIntegrationUser`, `type`, `eventModifiedOn` = the
membership's Salesforce LastModifiedDate, and an optional `resend` marker) is
published only after the transaction committed, only for INVITED / RE-INVITED,
**and only when this event actually moved the membership into that state** —
the ingest created the `project_contact` row
(`SalesforceMembershipUpsertResult.CreatedProjectContact`), or the row's
stored state before the upsert
(`SalesforceMembershipUpsertResult.PreviousState`) was something else; a nil publisher
skips it, a publish failure is logged (and recorded by
`EventPublisherService`), never returned. csm-notification-service consumes it,
provisions the Asgardeo user via the SCIM service and sends the invitation,
then records IDENTITY and EMAIL through the endpoints below (SKIPPED for an
integration user).

**Echo suppression — the STATE TRANSITION is the signal, not the row insert.**
Every portal membership write (below) also writes Salesforce, and every
Salesforce write comes back here through the Service Bus subscriber as an
ordinary CREATED/UPDATED envelope. By the time that echo lands the row already
exists **and already carries the new state**, because the portal write wrote
both first — so `PreviousState` equals the state the echo carries and nothing
is published. Publishing for it would have csm-notification-service send a
**second invitation e-mail for the one invitation the customer admin sent** —
one click, two mails. An echo updates the row silently instead. A genuinely
Salesforce-originated invitation (someone invited in Salesforce itself, or the
historical backfill) still creates the row here and still publishes.

This used to gate on `CreatedProjectContact` alone, which silently dropped
**re-invitations made in Salesforce**: those move an existing DEACTIVATED row
to RE-INVITED, so no row is created and the person was never told. Comparing
the previous state catches that case (DEACTIVATED → RE-INVITED differs, so it
publishes) while still suppressing the portal's own echo (RE-INVITED →
RE-INVITED is unchanged, so it does not). Do not put the insert-only condition
back.

**Contact who already signed in:** Salesforce saves their new membership as REGISTERED. It still gets `project_contact.invited` (existing-account email) when the row is new (created < 24 h ago in Salesforce) or comes back from DEACTIVATED, but not on RESTORED. The portal invite stores the REGISTERED state Salesforce returns and publishes.

`project_contact.registered` (`events.ProjectContactRegisteredPayload`) is published the same way, only on an
existing row moving INVITED / RE-INVITED → REGISTERED; csm-notification-service sends the Welcome email (step `WELCOME_EMAIL`).

**Schema prerequisite**: the `sf_id` columns on `"user"`, `account_contact`
and `project_contact` come from the csm-sync migration 0076, which is not in
this repo's `migrations/`; the ingest fails at the first `SELECT ... sf_id`
without it. `role` must contain `external`, `customer`, `partner`,
`customer_admin`, `partner_admin`; `project_group` must contain the groups
above (`Business Contact  Group` included, for a membership carrying that
label).

### The Contact writer

Before it, a Contact event only refreshed the contact's existing memberships,
so a contact with no membership (how a commercial or billing contact is
onboarded) wrote nothing to CSM. The Contact writer
(`internal/service/salesforce_contact_ingest.go`,
`repository.SalesforceContactRepository`) owns a contact's `"user"` and
`account_contact` rows and the contact-derived part of `user_role`, under the
same `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED` flag; the membership
upsert stays the only writer of `project_contact`.

CREATED / UPDATED / RESTORED (`ingestContact`):

1. `GetContact` once. Sales Entity fields read beyond the membership path's:
   `isPrimaryContact`, `accountId` (else `account.id`), `account.classification`.
   `userActive` is decoded ahead of the Sales Entity release that exposes it
   and is not written yet.
2. Duplicate guard: `shouldSkipIngest` on the ledger (entity
   `domain.SalesforceIngestEntityContact` = `contact`) with the contact's
   `lastModifiedDate`. A duplicate skips the contact write but **not** the
   membership fan-out, so a membership that failed on the first delivery is
   retried by the redelivery (each membership has its own guard).
3. No account on the contact: logged, nothing written (account_contact needs
   one), fan-out still runs. Otherwise `EnsureAccount` on the contact's
   account; a failure (`NotFoundError` when the account is not in CSM and the
   Account ingest is off) records the ledger FAILED and fails the event, so
   Service Bus redelivers it, and the delayed-retry job re-runs it through
   `RetryContactIngest` once the account lands. A contact with no email (400)
   or a failed write also fails the event (not retried by the job).
4. One transaction, under a transaction-scoped advisory lock on the contact
   `sf_id`: `"user"` via `upsertMembershipUser` (by `sf_id`, then unique email;
   `user_name` never renamed; a user this writer soft-deleted — ledger
   DELETED — is reactivated, nobody else's `is_active` is touched); global
   roles via `syncGlobalRoles` with the managed `{customer, partner}` pair;
   `account_contact` via `upsertAccountContact` with `is_primary_contact`;
   the account move — the contact's active `account_contact` rows on other
   accounts go `is_active = FALSE`, **unless** the contact still holds a live
   (non-DEACTIVATED) membership on a project of that account (a partner
   contact legitimately keeps a row there); `syncDerivedAdminRole`; the ledger
   row SUCCEEDED.
5. Fan out to `contact.memberships` through `ingestMembership`, passing the
   fetched contact (re-read only if it is not the membership's own contact).
   The fan-out re-points each membership at the new account's
   `account_contact`.

Integration users keep the ingest's behaviour: a `"user"` with
`is_system_user = TRUE` and an `account_contact`, no global roles, no admin
decision.

DELETED (`deactivateContact`): no fetch (Salesforce hides deleted records).
`account_contact.is_active` and `"user".is_active` go FALSE by `sf_id`, and the
ledger row is stamped DELETED, keeping its recorded version (or now, for a
contact never ingested), so a later RESTORED is not skipped as a duplicate.
Nothing is hard-deleted: `project_contact` and `onboarding_step` reference these
rows. Roles are left alone (Salesforce deletes the memberships with their own
events).

**Onboarding steps API** (`onboarding_step`, migration 0118; Postgres-only,
404 without a pool, like `scheduled_task_run`): one row per
(`membershipSfId`, `step`), `step` ∈ IDENTITY / DATABASE / EMAIL /
REGISTRATION, `status` ∈ SUCCEEDED / FAILED / SKIPPED, `attemptCount`
incremented on every rewrite, `eventModifiedOn` = the Salesforce version the
write was based on.

- `PUT /onboarding-steps/{membershipSfId}/{step}` — body `{status, lastError?,
  eventType, eventModifiedOn, email, contactSfId?, projectId?,
  projectContactId?}` → 200 with the row. `lastError` is dropped unless
  `status` is FAILED (a stale error must not outlive a success) and truncated
  to 1000 characters (runes). Every method requires an internal caller
  (`AccessScope.Unrestricted`, i.e. `M2MClientIDs`); anyone else
  gets 403. `created_by`/`updated_by` is `onboarding-step-api` —
  callers are internal services, no identity is derived from the request.
- `GET /onboarding-steps/{membershipSfId}` → `{steps: [...]}` in step order; an
  unknown membership is an empty list, not a 404.
- `POST /onboarding-steps/search` — `{filters: {projectId?, membershipSfIds?,
  statuses?}, pagination}` → `{steps, total, limit, offset}`, newest first,
  `normalizePagination` (limit 20, max 50).

## Salesforce ingest ledger and the delayed-retry job

`salesforce_ingest_state` (migration 0170) is the per-record ledger of the
Salesforce ingest for every object that is not a membership (memberships keep
using `onboarding_step`). One row per (`entity`, `sf_id`), where `entity` is the
CSM table the record lands in (`domain.SalesforceIngestEntityAccount` = `account`,
`domain.SalesforceIngestEntityContact` = `contact` for the Contact writer, which
writes two tables; more to come per family); `status` ∈ SUCCEEDED / FAILED (CHECK constraint),
`event_modified_on` = the Salesforce `LastModifiedDate` the last write was based on,
`attempt_count` = consecutive failures (up while the row stays FAILED, back to 1 on
a success or on the first failure after one, so a record Salesforce saves often
never reaches the retry cap by succeeding). `repository.SalesforceIngestStateRepository`
(`Get`, `Upsert`, `ListMissingParentFailures`, `RecordRetryAttempt`) is generic over `entity`; a repository that writes
its own rows in a transaction records the ledger in that same transaction through
`upsertSalesforceIngestState(ctx, q querier, ...)`, like `upsertOnboardingStep`. The
upsert only moves the outcome columns when the incoming version is at least as new,
or the recorded row was stamped DELETED.

`shouldSkipIngest` (`internal/service/salesforce_ingest_guard.go`) is the duplicate
guard on that ledger, with `ingestMembership`'s three rules: skip when a SUCCEEDED
row's `event_modified_on` is not before the incoming version; a missing or
unparseable `LastModifiedDate` skips the guard (warning logged) and uses
`time.Now().UTC()`; a row last written by DELETED never blocks. FAILED rows never block.

`EnsureAccount(ctx, sfID)` on the Salesforce event service returns a parent
account's CSM id for a child ingest: it reads `account.id` by `sf_id`
(`SalesforceIngestSupport.Accounts`, wired regardless of flags); when absent and the
Account ingest is on it runs the ordinary `upsertAccount` and reads again; when
absent and the Account ingest is off it returns `NotFoundError`
`account not found for sfId "<sfId>"` — the prefix `repository.IsMissingParentError`
matches, so every child family's FAILED row is picked up by the delayed-retry job.

**The delayed-retry job** (`SalesforceIngestRetryWorker`,
`internal/service/salesforce_ingest_retry_worker.go`). Service Bus redelivers a
failed envelope five times within seconds, but a new project reaches CSM through
the ServiceNow sync up to five minutes later, so a membership on a brand-new project
dead-letters before its project exists. Started from `routes.go` (it needs the
membership-ingest-enabled service, publisher included) only when
`CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED` is not `false` and
`SALESFORCE_INGEST_RETRY_INTERVAL` > 0; stopped by the `closePublishers` func
`cmd/api/main.go` calls on shutdown, before the producers close. Every tick (the
first one after one interval) it reads DATABASE steps with status FAILED, a
`last_error` starting "project not found" / "account not found", `updated_on`
older than the interval and `retry_count` < 12
(`OnboardingStepRepository.ListMissingParentFailures`), and re-runs
`ingestMembership` for each as UPDATED (`RetryMembershipIngest`), 30s timeout each,
at most 100 per tick. Each failed re-run counts one retry (`RecordRetryAttempt`:
`retry_count` + 1, `updated_on = now()`, `last_error` kept, while still FAILED);
redeliveries and new events never add to `retry_count` (migration 0174), and a
successful project/account ingest resets it on the rows whose error names that parent
(`RequeueMissingParentFailures`). So a parent that never arrives stops being retried after about an
hour at the default. FAILED ledger rows are read the same way
(`SalesforceIngestStateRepository.ListMissingParentFailures`, which applies the
registered-retrier, missing-parent and attempt-cap filters in SQL before the batch
limit, so a backlog of rows the job would skip cannot starve eligible ones) and handed to
`EntityRetriers[entity]`; `opportunity`, `linked_opportunity`, `invoice` and `opportunity_line_item` register one each
(`RetryOpportunityIngest`, `RetryLinkedOpportunityIngest`, `RetryInvoiceIngest`, `RetryOpportunityLineItemIngest`) unless `CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED=false`, `project` one
(`RetryProjectIngest`) unless `CSM_MIGRATION_SALESFORCE_PROJECT_INGEST_ENABLED=false`, and `contact` always
registers one (`RetryContactIngest`: the whole Contact writer as UPDATED, fan-out
included; it runs under the membership flag the job already requires), and
`account_partners` registers one (`RetryPartnerRefresh`) when
`CSM_MIGRATION_SALESFORCE_PARTNER_INGEST_ENABLED` is not `false`. Other
entities are only counted (the Account ingest records FAILED rows but has no parent to wait for, so it
registers none).

## Salesforce Opportunity ingest

`POST /salesforce/events` acts on `Opportunity` envelopes when
`CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED` is not `false` (on by default; off, they
are acknowledged and ignored). Code: `internal/service/salesforce_opportunity_ingest.go`
(attached to the event service with `WithOpportunityIngest` in `routes.go`),
`internal/repository/sf_opportunity_repo.go`, `GetOpportunity` in
`internal/salesentity/opportunity.go`. Plan: `docs/customer-onboarding/SALESFORCE_SYNC_PLAN.md` §7.

- **CREATED / UPDATED / RESTORED:** `POST /opportunities/search {id, limit: 1}` on the
  REST Sales Entity (empty result = `ServiceUnavailableError`, so Service Bus
  retries), then `shouldSkipIngest` on the ledger with entity `opportunity`, then
  `EnsureAccount(customerId)`, then one transaction that writes `sf_opportunity`, its
  line items and the SUCCEEDED ledger row.
- **`sf_opportunity`** by `sf_id` (not unique): advisory lock `"sf-opportunity:"+sfId`,
  update every row with the `sf_id`, else insert with `gen_random_uuid()`;
  `created_by`/`updated_by` = `salesforce-sync`, `sync_time_stamp = now()`. Written:
  `name`, `account_id`, `stage`, `is_won`, `close_date` (= `supportAccountEndDateRollUp`,
  not Salesforce `CloseDate`: what the ServiceNow script stored, decision D6),
  `eula_version`, `eula_version_decimal` (first `\d+\.\d+` in the version; `3.4` when
  the version is empty; NULL when it has no decimal). When Sales Entity does not send
  the `eulaVersion` key at all (a build without the field) both EULA columns are kept.
  **Never written:** `type`, `owner`, `engagement_code`, `query_hour_state`
  (ServiceNow-derived; `TestSfOpportunitySQL_NeverTouchesServiceNowColumns` pins the
  column lists). Values longer than their VARCHAR (migration 0080) are truncated and logged.
  Migration 0254 widened the line-item columns to fit the upstream field lengths:
  `name` is VARCHAR(376); `eng_product_code`, `product_name` and `product_code` are VARCHAR(255) (`eng_product_code`
  is a comma-separated list of product abbreviations and runs past 200 characters) and
  `product_description` is TEXT, never truncated. `product_unit`, `classification` and
  `environment` stay VARCHAR(40).
- **Line items (derived path):** the embedded `subscriptionLineItems` replace the
  opportunity's `sf_opportunity_product` rows as a set, in the same transaction:
  update by `line_item_sf_id` (else insert), then delete the rows under this
  `opportunity_id` the list does not mention. Written: `name`, `product_name`,
  `quantity`, `service_start_date`, `service_end_date`, `product_code`,
  `product_description`, `product_family`, `product_unit`, `eng_product_code`,
  `product_sf_id`, `classification`, `environment`, `total_price` (USD: Sales Entity
  converts it with `convertCurrency`). **Never written:**
  `development_support_hours`, `engagement_code`. With duplicate `sf_opportunity` rows
  for one `sf_id`, the row "One row per sf_id" picks owns the line items. Standalone `OpportunityLineItem`
  events are handled too (see "Standalone OpportunityLineItem" below).
- **DELETED:** hard delete `sf_opportunity WHERE sf_id = $1` (FKs cascade line items
  and project links, null invoices) plus a DELETED ledger row, in one transaction;
  a never-ingested opportunity is acknowledged and logged.
- **Failures:** an error after the fetch writes a FAILED ledger row (best effort,
  outside the rolled-back transaction). A missing account (Account ingest off) fails
  with `NotFoundError` "account not found for sfId ..." so the delayed-retry job
  re-runs it; with the Account ingest on, `EnsureAccount` ingests the account first.
  The retry job itself only runs while the membership ingest is on.
- **Duplicate guard:** the REST Sales Entity does not return `lastModifiedDate` for
  opportunities yet, so today the guard is skipped with a warning and the idempotent
  upsert runs on every event; it starts working once Sales Entity sends the field.
- **`Linked_Opportunity__c`** (also `Linked_Opportunity`), same flag:
  `internal/service/salesforce_linked_opportunity_ingest.go` (`WithLinkedOpportunityIngest`),
  `internal/repository/sf_opportunity_link_repo.go`, `GetLinkedOpportunity` on
  `POST /linked-opportunities/search`. CREATED/UPDATED/RESTORED: guard with entity
  `linked_opportunity`, resolve the opportunity through the shared `ensureOpportunity`
  (see "Invoice__c" below; the script's `_initOpportunity`), the project through
  `EnsureProject` (missing project with inserts off = `NotFoundError`, re-run by the retry
  job, which registers `RetryLinkedOpportunityIngest`), then upsert `sf_opportunity_link` by
  `link_sf_id` under lock `"sf-opportunity-link:"+id`: `number` (= Name), `opportunity_id`,
  `project_id`, `sync_time_stamp`. A link without a project or opportunity id is recorded
  FAILED and acknowledged. DELETED: hard delete by the 18-character `link_sf_id` plus a
  DELETED ledger row; a never-ingested link is acknowledged.

## Salesforce Project ingest

`POST /salesforce/events` acts on `Project__c` envelopes when
`CSM_MIGRATION_SALESFORCE_PROJECT_INGEST_ENABLED` is not `false` (on by default; off,
acknowledged and ignored). Code: `internal/service/salesforce_project_ingest.go` (`WithProjectIngest` in
`routes.go`), `internal/repository/salesforce_project_repo.go`, `GetProject` in
`internal/salesentity/project.go`. Plan: `docs/customer-onboarding/SALESFORCE_SYNC_PLAN.md` §6.

- **CREATED / UPDATED / RESTORED:** `POST /projects/search {id, limit: 1}` (empty result =
  `ServiceUnavailableError`), `shouldSkipIngest` with entity `project` (Sales Entity sends
  `lastModifiedDate`, so the guard works), `EnsureAccount(customerId)`, `project_type_id` by
  exact `project_type.name` (unknown label = NULL + warning; types are never created), then
  one transaction: advisory lock `"project-sf:"+sfId`, resolve the row by `sf_id`, else by
  `key` (the `sf_id` is stamped on a key match), update, ledger row.
- **Written (only):** `sf_id`, `key`, `name`, `account_id` (kept when Salesforce names no
  account), `start_date`, `end_date`, `description`, `project_type_id`,
  `compliance_violation_date`, `onboarding_go_live_date` (`Go_Live_Date__c`: CSM owns it and
  writes it to Salesforce, decision D4, so this mirrors it back), plus `updated_on`/`updated_by`.
  Closure states, `wso2_closure_state`, hour counters, onboarding fields, credentials,
  `number`, `is_active` are never in the UPDATE (`TestSalesforceProjectSQL_ColumnList`).
- **Update-only mode:** with `CSM_MIGRATION_SALESFORCE_PROJECT_INSERT_ENABLED=false` a
  project CSM does not have is `NotFoundError` "project not found for sfId ..." plus a FAILED
  ledger row, which the delayed-retry job re-runs. On, it is inserted with
  `is_active = TRUE` and an id chosen as in the next bullet.
- **Insert id:** a project that has to be INSERTED gets `gen_random_uuid()` (no lookup).
- **Empty `Project_Key__c` (decision D5):** refused: FAILED ledger row with the reason,
  event acknowledged (no retry can fix it).
- **DELETED:** `is_active = FALSE` on every row with the (18-character) `sf_id` plus a DELETED
  ledger row. RESTORED, or any upsert whose previous ledger row is a successful DELETED (or a
  failed RESTORED), sets `is_active = TRUE` again, in a separate statement touching only
  rows where it is FALSE.
- **`EnsureProject(sfId)`:** lookup by `sf_id` (`SalesforceIngestSupport.Projects`,
  flag-independent); when missing and the project flag and insert switch are both on, the
  project is fetched and upserted first. Otherwise `NotFoundError`. The membership ingest
  calls it when its upsert fails with "project not found" and retries the membership once;
  with inserts off it keeps the original error for the retry job.

### Invoice__c (same flag)

`Invoice__c` (also accepted as `Invoice`) envelopes are handled under
`CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED` too. Code:
`internal/service/salesforce_invoice_ingest.go` (`WithInvoiceIngest`),
`internal/repository/sf_invoice_repo.go`, `GetInvoice` in `internal/salesentity/invoice.go`,
and `ensureOpportunity` in `internal/service/salesforce_opportunity_ensure.go` (shared by
the linked-opportunity, invoice and line-item families).

- **CREATED / UPDATED / RESTORED:** `POST /invoices/search {id, limit: 1}` (empty =
  retryable), guard on entity `invoice` (Sales Entity sends `lastModifiedDate`), then
  `ensureOpportunity(opportunityId)` — look up `sf_opportunity` by `sf_id`, and when
  missing run the Opportunity branch inline (which ensures the account) **without the
  duplicate guard**, as `EnsureAccount` and `EnsureProject` do: a missing row means the
  ledger's "already written" is stale (a cascade or an out-of-band delete), so the
  opportunity is re-ingested at its current version — then one
  transaction under `"sf-invoice:"+sfId`: update every `sf_invoice` row with the `sf_id`,
  else insert, plus the SUCCEEDED ledger row. Every data column is written (`name`,
  `description`, `classification` — VARCHAR(80), VARCHAR(255) and VARCHAR(40) since
  migration 0254, truncated with a warning —
  `opportunity_id`, `invoiced_amount`, `invoice_date`, `invoiced_due_date`,
  `original_invoice_due_date` = `originalInvoiceDueDate ?? dueDate`, `invoiced_paid_date`,
  `service_start_date`, `service_end_date`, `sync_time_stamp`). An invoice with no
  `opportunityId` is written with a NULL `opportunity_id` and a warning. Auto-created
  invoices are included (the standalone search does not filter them).
- **DELETED:** hard delete by `sf_id` (widened to 18 characters) plus a DELETED ledger
  row; a never-ingested invoice is acknowledged.
- **Never from the Opportunity event:** the invoices embedded in an Opportunity lack the
  invoice date, the parent id and the original due date, and leave out auto-created
  invoices, so they are ignored (plan §7).
- **Retry:** `invoice` registers `RetryInvoiceIngest` with the delayed-retry job when the
  flag is on; a missing account under the inline Opportunity ingest fails with the
  "account not found ..." prefix it matches.

### Standalone OpportunityLineItem (same flag)

`OpportunityLineItem` envelopes are handled under
`CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED` too. Code:
`internal/service/salesforce_opportunity_line_item_ingest.go` (`WithOpportunityLineItemIngest`),
`internal/repository/sf_opportunity_line_item_repo.go`, `GetOpportunityLineItem` in
`internal/salesentity/opportunity_line_item.go`.

- **CREATED / UPDATED / RESTORED:** `POST /opportunity-line-items/search {id, limit: 1}`
  (empty = retryable; no `opportunityId` = retryable), guard on entity
  `opportunity_line_item`, `ensureOpportunity(opportunityId)`, then one transaction under
  the **parent opportunity's** lock `"sf-opportunity:"+opportunitySfId` (the lock the
  derived set replace holds, so the two paths cannot both insert one line item) that runs
  the derived path's own UPDATE-by-`line_item_sf_id`-else-INSERT with the same mapping
  (`mapSalesEntityLineItem`) plus the ledger row. `development_support_hours` and
  `engagement_code` are never written.
- **DELETED:** hard delete by `line_item_sf_id` (18 characters), under the owning
  opportunity's lock when the row is stored; a never-ingested line item is acknowledged.
- **Retry:** `opportunity_line_item` registers `RetryOpportunityLineItemIngest` when the
  flag is on.

## Salesforce partner relationships

The partner links in `account_relationship` ("partner **Is Partner Of** customer",
read by the invitation validator through `AccountPartnerRepository`) are refreshed
from Salesforce when `CSM_MIGRATION_SALESFORCE_PARTNER_INGEST_ENABLED` is not `false` (on by
default). Code: `RefreshPartners` in `internal/service/salesforce_partner_ingest.go`
(attached with `WithPartnerIngest` in `routes.go`),
`internal/repository/account_partner_write_repo.go`, `GetCustomerPartners` in
`internal/salesentity/partners.go`. Plan: `docs/customer-onboarding/SALESFORCE_SYNC_PLAN.md`
§4 and decision D8 (store a copy).

- **Read:** `POST /customer-search {ids: [id], isRealTime: true, includePartners: true}`.
  A response without the `partners` key (or with `null`) is a `ServiceUnavailableError`,
  never "no partners": an older Sales Entity build must not wipe the stored links.
- **Write:** `EnsureAccount` for the customer and every partner first (a missing one is
  ingested when the Account ingest is on, else the refresh fails with "account not
  found ..." before writing anything), then one transaction under the advisory lock
  `"account-partners:"+customerSfId`: insert each missing forward row (`from` = partner,
  `to` = customer, `Is Partner Of` / `Is Customer Of`, `is_reverse_relationship = false`)
  and its mirror (`from` = customer, `to` = partner, labels swapped, `true`), delete the
  forward and reverse partner rows whose partner left the set, and record a SUCCEEDED
  ledger row with entity `account_partners` (sf_id = the customer). Rows of any other
  label are never touched; `relationship_type_id` stays NULL (the reader matches labels).
- **Callers, all behind the one flag:** every Account CREATED/UPDATED/RESTORED after the
  upsert, including a replay the duplicate guard skipped (a partner change does not move
  the account's `LastModifiedDate`; a failure fails the event so Service Bus redelivers
  it); every membership event whose contact's account differs from the project's account
  (best effort: logged and recorded FAILED, never failing the membership); the internal
  route `POST /salesforce/accounts/{sfId}/refresh-partners` (internal callers only,
  registered only with the flag on; answers the stored set); and the delayed-retry job
  (`RetryPartnerRefresh` under `account_partners`).
- **Not built yet:** the nightly sweep over every account (TODO in `RefreshPartners`); it
  is the only way to catch a partner added in Salesforce with no related save.
