# Audit log

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Audit log maintenance

Migration `0295_audit_log_foundation.sql` adds the field-level audit log: `csm_audit_log` (one row per changed field, one partition per UTC month) and `audit_config` (the tables that are audited). A table is audited only after `register_audit()` is called for it, normally in the migration that creates it.

### What is logged

- **Updates and deletes only.** Every audit trigger is `AFTER UPDATE OR DELETE`, `audit_config` included. An update logs each changed field (old and new value). A delete logs one row per record (migration `0307`): `field_name` is `__row__` and `old_value` holds the whole old row as a JSON object, so the record can still be read after it is gone. NULL, excluded and `updated_on` / `updated_by` columns are left out of it, a masked column reads `[hidden]`, and a value over 8192 bytes reads `[value too large]`, each column on its own so one large field does not hide the rest.
- **`updated_on` and `updated_by` are never logged**, on any table. `audit_log_row_change` always leaves them out: each log row already has the actor and the time, and jobs that rewrite them on every run (the Salesforce ingest) would only add noise. An update that changes only those two logs nothing.
- **Who added or changed a row is the row's own columns** (`created_by`, `created_on`, `updated_by`, `updated_on`), not the log. An audited table must carry them or an equivalent: `work_item`'s cover the 14 type tables that share its id, `case_attachment` has `uploaded_by`, `plg_note_revision` has `edited_by` / `edited_on`.
- **Adding the columns to a table that lacks them** goes in a migration of its own, as `0304` did: nullable, `created_on DEFAULT now()`, `created_by DEFAULT audit_actor()`, and a `BEFORE UPDATE` trigger `csm_stamp_update` (`audit_stamp_update()`) that sets `updated_on` / `updated_by`. It is an ordinary trigger, so it does not fire under `session_replication_role = replica`; the audit trigger does.
- **`created_by` is mandatory on `role`, `team`, `team_member`, `"user"` and `user_role`** (`0305`): `NOT NULL` with `DEFAULT audit_actor()`, so an insert that leaves it out is stamped instead of failing. A table that still holds a NULL stops the migration, naming the table and the row count.
- **Staff on the customer portal.** For an INTERNAL-only user, `ResolveScope` (customer portal backend client id only) has two outcomes, and no tab or flag is involved. (1) The backend sends `x-scope-to-memberships: true` for a user outside its write groups: `ProjectIDs` from `RegisteredProjectIDs`, `HasInternalAccess` false, so they are a customer on their contact projects and see nothing else. (2) Otherwise they are staff (`Unrestricted`) with `ContactProjectIDs` filled in, and on a case whose project is in that list they are treated as the customer: the customer state table, no resolution fields (`UpdateCase`) and the customer-reply move to Waiting on WSO2. Everywhere else they keep their staff rules, except that closing a case outside their contact projects is refused (403). Every other caller, client id or user type ignores the header, and it can only narrow. (3) An **account owner** outside the write groups: the backend sends `x-view-all-read-only: true` (`auth.Identity.ViewAllReadOnly`) instead; `scopeForUser` (`internalViewOwnerReadOnly`) asks `OwnedProjectIDs` (projects whose account has the user in any of `customer_success_manager_id`, `technical_owner_id`, `secondary_technical_owner_id`, `account_manager_id`, `renewal_account_manager_id` of a non-deleted account, fixed text, no setting) and returns `ReadOnly` with `ProjectIDs` = the active projects of the accounts they own plus their contact projects (`OwnedProjectIDs`, leaving out the closure states the portal excludes): only those projects for a read (read-only transaction, `viewerProjectIDsStatement`), never every project; `ContactProjectIDs` stays the real contact projects. A write is different: `callerIdentityMiddleware` drops the header and sets `ScopeToMemberships`, so the owner is a customer on their contact projects (writable there, refused elsewhere). A non-owner falls back to (1); `x-scope-to-memberships` wins when both headers are sent, so the My projects filter still narrows. `GET /users/me` reports `ownsAccounts` for an INTERNAL user, and for an owner `ownedProjects` (the same active projects, per owner column: `customerSuccessManager`, `technicalOwner`, `secondaryTechnicalOwner`, `accountManager`, `renewalAccountManager`; `OwnedProjectsByRole`, with no closure-state filter). See `docs/specs/internal-users-in-customer-portal.md`.
- **Who is the actor.** The trigger reads `app.audit_actor`, then `app.viewer_email`, then the database role. `repository.WithSystemIdentity` clears the viewer, so it keeps the person in `SearchScope.AuditActor`, and `queueIdentity` / `setCallerIdentity` set `app.audit_actor` with `app.viewer_email`. `ResolveScope` fills `AuditActor` for staff on any portal and for an `M2M_CLIENT_IDS` service that forwards a user token. A job with no request has no person, so its rows name the database role.
- **A failing log insert does not fail the business write** (migration `0306`, which replaces the function `0295` installed; `0295` is not edited because prod had already applied it). `audit_log_row_change` runs its work in a block with an `EXCEPTION WHEN OTHERS` handler (a subtransaction per audited row change), so an error while logging (disk full, a damaged log table, a fault in the function) becomes one WARNING per row change, `audit: could not log UPDATE on public.user record <record id> columns [first_name, last_name]: <error> (SQLSTATE <code>)`, and the update or delete goes through. It names the table, the record (the audit key) and every column that was to be logged, never a value; it carries no actor, as an email is personal data. If working those out fails too, they read `(unknown)`. That change's log rows are all skipped, never half written. The cost is silent gaps in the history, so alert on that WARNING in the database log, on disk space and on `audit_partition_health()`. Measured on 10,000 audited updates, the handler adds no visible time. A transaction that logs more than 64 row changes holds more than 64 subtransaction ids; PostgreSQL then slows other sessions' snapshots until it ends (not measured here), so keep bulk jobs to short transactions. A missed month is not such an error: its rows go to the catch-all partition.
- The `INSERT` branch in `audit_log_row_change` and `'INSERT'` in the action check are unused but kept: a database with older INSERT triggers keeps working while it is converted.

### Tables that are audited

| Migration | Tables |
|---|---|
| `0296`, `0297` | `work_item` and its 14 types, every column |
| `0298` | `account`, `account_contact`, `project`, `project_contact`, `project_contact_group`, `user`, `role`, `user_role`; `account.sync_time_stamp` left out |
| `0299` | `case_attachment`, `case_escalation`, `comment`, `comment_attachment`, `customer_call`, `sla`, `time_card`, `work_item_attachment`, `work_item_feedback`, `work_item_watcher` |
| `0300` | `deployed_product`, `deployment`, `deployment_attachment`, `product`, `product_version`, `product_vulnerability`, `project_group`, `project_group_role`, `project_role`, `project_type` |
| `0301`, `0302` | `case_escalation_notification_list`; `team`, `team_member` |
| `0303` | `sf_invoice`, `sf_opportunity`, `sf_opportunity_link`, `sf_opportunity_product` (`sync_time_stamp` and `updated_on` left out), `sla_policy`, `plg_note_revision` |

Other tables are added in their own migration when wanted. The Salesforce ingest writes the `sf_*` tables, so a bulk run pays the audit cost per row, and its rows name the ingest's database role. A column added to an audited table later is recorded with no change. Exclusions, masks and the binary-column rule are fixed by column name at registration: a `bytea` column added later is recorded, and renaming an excluded or masked column starts recording it, so call `register_audit` again after either.

### The weekly upkeep

`POST /audit-log/maintenance` (`serviceOnly`; `service.AuditLogMaintenanceService`) is called by `operations/csm-scheduled-tasks`, weekly (Mondays) by default, (its `audit_log_maintenance` sub-cron, which retries a failed run and mails the failure). This service has no scheduler for it, and one must not be added.

- **Off unless `CSM_AUDIT_LOG_ENABLED=true`** (default false): the route is not registered and answers 404. Turning it on does not audit any table.
- **Steps, in order:** create the coming partitions (`CSM_AUDIT_LOG_MONTHS_AHEAD`, default 3), reconcile triggers, delete expired partitions, delete expired catch-all rows, check health. Every step runs even if an earlier one fails. The SQL functions take an advisory lock, so a repeated or concurrent call is harmless.
- **200 means the request was handled, not that all is well.** The body lists `partitionsDeleted`, `defaultRowsDeleted`, `healthProblems`, `repairedTriggers` (were missing, disabled or different from their registration, so the history had a gap), `unresolvedTriggers` (need a person) and `stepErrors` (a step that could not run, with no database detail; the full error is in this service's log). The scheduled task turns any problem into a failure and mails it. A 500 means only that the request was cancelled.
- **Reconcile runs twice**, with repair on and then off. What the second call still lists is unresolved. A table that cannot be repaired logs a WARNING and does not stop the others.
- **Locks are bounded.** The partition functions and a repairing `audit_reconcile` set a 2s `lock_timeout` first, so it covers the wait for the advisory lock too. A timeout is a step error, and the next weekly run tries again.
- **Health** (`audit_partition_health(p_months_ahead)`) reports rows in the catch-all partition, and the current month and any of the next `CSM_AUDIT_LOG_MONTHS_AHEAD` months with no monthly partition, checked month by month, so a missed month is reported on the next run. Data past retention is not reported: a failed deletion is already a step error, and a second alert would cost more than the storage it protects. `SELECT count(*) FROM audit_partition_health()` (2 months ahead) works for a monitoring role even if the scheduled task is down.

### The admin screen (CSM portal)

Migration `0318` adds three `SECURITY DEFINER` readers (`0320` adds the change-request functions below), so the application role reads the log without any privilege on the tables: `audit_log_search` (one page, newest first, keyset cursor, a window of at most 366 days, 30 by default, so Postgres skips the partitions outside it), `audit_table_overview` (every table of the schema as `AUDITED`, `NOT_AUDITED` or `UNREGISTERED`) and `audit_table_columns`. Code: `service/audit_log_admin_service.go`, `repository/audit_log_admin_repo.go`, `handler/audit_log_admin_handler.go`; routes behind `CSM_AUDIT_LOG_ENABLED`.

- **`audit_table_columns` marks only the primary key's key columns** (`0319`), not columns that ride along in its `INCLUDE` list, the same as `register_audit` chooses its default key.
- **Only csm-portal-backend, for a signed-in internal person**, as for the de-escalators: whether they are an admin is that backend's own check, not a role list here. Responses carry `Cache-Control: no-store` because rows hold old and new values.
- `POST /audit-log/search` (filters are exact matches: table, record id, field, action, actor, window), `GET /audit-log/tables`, `GET /audit-log/tables/{table}/columns`, and the change requests below.
- **Changing what is audited needs a second admin** (migration `0320`, table `audit_change_request`). There is no route that registers or stops a table directly. An admin asks with `POST /audit-log/requests` `{tableName, action}`: `START` a table never audited, `EDIT` or `STOP` an audited one (a reason is required), `RESUME` a stopped one (it comes back with the settings it has when approved). START and EDIT carry the excluded and masked columns, checked now against the table (they must exist, a key cannot be excluded, masked or binary, a column is not both). Another admin then calls `POST /audit-log/requests/{id}/approve`; `reject` needs a note; only the asker can `cancel`. The asker approving or rejecting their own request is a 403 (compared by email, ignoring case): this rule is here, not only in the screen, because it is the whole point. A table has one open request (a second is a 409, from a unique index) and an open request expires after 7 days (`audit_change_request_expire`, run by every list, create and take, so there is no job to schedule). `GET /audit-log/requests?status=` lists them, newest first, 200 at most; `truncated: true` says older ones were left out and the status filter narrows the list. Resuming checks the stored settings against the table again at approval, like a start or edit (a dropped column is a 409). `audit_change_request_lock` reads the clock again once the row is locked and closes a request that ran out while it waited as expired, so an expired request is never applied.
- **An approval is one transaction**: the request row is locked (`audit_change_request_lock`, `FOR UPDATE`, so two admins deciding at once cannot both win), the rules run on it as it is now, the table is checked again (a change in its state or columns since the request is a 409 and nothing happens), `register_audit` / `unregister_audit` run with a 2 s `lock_timeout` (a busy table is a 503 and the request stays open, try again), and `audit_change_request_decide` closes it. The change to `audit_config` and to the request are logged under the approver; the asker is in `requested_by`. **A logged value cannot be taken back**, so the screen asks for exclusions before the first request.
- The call runs with the person as the audit actor, so the change to `audit_config` is itself logged under them.

### Retention: 18 months, set in configuration

`CSM_AUDIT_LOG_RETENTION_MONTHS` (default 18, from 12 to 120) is the only place the period is set. The SQL functions take it as an argument. Nothing is archived, and nothing is deleted row by row.

- **Old partitions:** `audit_delete_expired_partitions` detaches and drops each monthly partition that ended at least that many months ago, in one transaction, so a failed drop puts it back. A partition that ended exactly 18 months ago goes; one that ended 17 months ago stays.
- **Catch-all rows:** `audit_delete_expired_default_rows` handles the default partition, which is not a range. The log is append-only, so a DELETE is refused. It swaps the partition instead, in one transaction: detach it, create a fresh one with its TRUNCATE guard, copy the younger rows back with one `INSERT ... SELECT`, check that kept plus expired equals the total (else roll back), and drop the old table. With no expired row, the usual case, it takes no table lock. It takes the advisory lock first, so the check and the swap are one decision.
- **Shared rules:** `audit_retention_cutoff` refuses a retention below 1 month, which would delete everything. Younger rows stay in the catch-all and keep raising a health problem, so a missed month is still alerted.
- **Cost:** a detach briefly blocks audit writes, so each deletion gives up after the lock timeout and retries the next day. Tables an admin detached by hand earlier are not tracked: drop them yourself.

### Operating it

- **Grants.** The application role needs `EXECUTE` on `audit_create_partitions(int)`, `audit_partition_health(int)`, `audit_reconcile(boolean)`, `audit_delete_expired_partitions(int, text)` and `audit_delete_expired_default_rows(int, text)`, and nothing on the audit tables. The admin screen (below) also needs `EXECUTE` on `register_audit(text, text, text[], text[], text[])`, `unregister_audit(text, text, text)`, `audit_change_request_submit(text, text, text[], text[], text[], text, text, int)`, `audit_change_request_list(text, int)`, `audit_change_request_lock(uuid)`, `audit_change_request_decide(uuid, text, text, text)`, `audit_change_request_expire()`, `audit_log_search(text, text, text, text, text, timestamptz, timestamptz, timestamptz, uuid, int)`, `audit_table_overview()` and `audit_table_columns(text)`. The functions are `SECURITY DEFINER` and revoked from `PUBLIC`, as is the trigger function `audit_log_row_change()` (a trigger needs no grant to run). The role must not own the audit tables, or it could drop the trigger or insert rows. Without the five maintenance grants the weekly run fails and mails. The admin screen's grants are not exercised by that run (it never calls them), so no mail confirms them: after granting them, open the screen and check that the log, the table list and a request all load. Re-running `0295` drops a function whose name or signature changed, and its grant goes with it.
- **Who may read the log.** It holds old and new field values, so `0295` revokes everything on `csm_audit_log` and `audit_config` from `PUBLIC` and grants `SELECT` on `csm_audit_log` only to the login-less role `csm_audit_reader`. It creates that role only when the migration role has `CREATEROLE`; otherwise it prints a notice and nobody but the owner can read. In prod a DBA runs this, adding only named people, never the application role or `PUBLIC`:

  ```sql
  CREATE ROLE csm_audit_reader NOLOGIN;  -- skip if it exists
  GRANT SELECT ON csm_audit_log TO csm_audit_reader;
  GRANT csm_audit_reader TO <person_role>, <person_role>;
  ```

  Members read through `csm_audit_log` (new partitions are covered; a query on a partition itself is refused), cannot read `audit_config` and cannot change anything. To review access:

  ```sql
  SELECT DISTINCT grantee FROM information_schema.role_table_grants
   WHERE table_name = 'csm_audit_log' AND privilege_type = 'SELECT';
  SELECT member::regrole FROM pg_auth_members WHERE roleid = 'csm_audit_reader'::regrole;
  ```

- **A database that applied an older `0295`** keeps the old functions and INSERT-firing triggers, because an applied migration does not re-run. To convert it: re-run the edited `0295` (safe to repeat), apply `0306` (the fail-open trigger) and then `0307` (a delete as one row), in the schema that holds the audit log (`make migrate` runs both for a database that is behind and skips one already recorded in `csm_migration_applied_migration`; a database that ran the dist script by hand may not have them recorded), rebuild the other tables' triggers, then redo the grants above. Read the registry into an array first: a loop still reading `audit_config` fails on its own row ("being used by active queries").

  ```sql
  DO $$
  DECLARE cfgs audit_config[]; c audit_config;
  BEGIN
      SELECT array_agg(a) INTO cfgs FROM audit_config a WHERE a.enabled;
      FOREACH c IN ARRAY cfgs LOOP
          PERFORM register_audit(c.schema_name, c.table_name, c.key_columns, c.excluded_columns, c.masked_columns);
      END LOOP;
  END $$;
  ```

- **Rows in the catch-all block their month.** Creating a monthly partition fails while rows for that month sit in `csm_audit_log_default`, so `audit_create_partitions` skips that month with a WARNING and `healthProblems` reports the rows. An admin moves them in one transaction (rename first: the old table must not keep the name `csm_audit_log_default`):

  ```sql
  BEGIN;
  SET LOCAL lock_timeout = '5s';
  -- Block audit writes first, so the count below stays true until COMMIT.
  LOCK TABLE csm_audit_log IN SHARE MODE;
  CREATE TEMP TABLE audit_rows_before ON COMMIT DROP AS SELECT count(*) AS n FROM csm_audit_log;
  ALTER TABLE csm_audit_log DETACH PARTITION csm_audit_log_default;
  ALTER TABLE csm_audit_log_default RENAME TO csm_audit_log_default_old;
  CREATE TABLE csm_audit_log_default PARTITION OF csm_audit_log DEFAULT;
  CREATE TRIGGER csm_audit_log_no_truncate BEFORE TRUNCATE ON csm_audit_log_default
      FOR EACH STATEMENT EXECUTE FUNCTION audit_log_reject_change();
  SELECT audit_create_partitions(<months>);   -- current and coming months only
  -- Past months: one partition each, explicit UTC bounds, with the TRUNCATE guard.
  CREATE TABLE csm_audit_log_2026_09 PARTITION OF csm_audit_log
      FOR VALUES FROM ('2026-09-01 00:00:00+00') TO ('2026-10-01 00:00:00+00');
  CREATE TRIGGER csm_audit_log_no_truncate BEFORE TRUNCATE ON csm_audit_log_2026_09
      FOR EACH STATEMENT EXECUTE FUNCTION audit_log_reject_change();
  INSERT INTO csm_audit_log SELECT * FROM csm_audit_log_default_old;
  -- Verify: this must return true, else ROLLBACK (everything above is undone).
  SELECT count(*) = (SELECT n FROM audit_rows_before) AS all_rows_moved FROM csm_audit_log;
  DROP TABLE csm_audit_log_default_old;
  COMMIT;
  ```

  The lock holds audit writes (and the business writes behind them) until `COMMIT`, which is why the lock timeout is short; if it times out, run it again. `audit_create_partitions` covers only the current and coming months, so a past month with rows in the catch-all needs its own `CREATE TABLE … PARTITION OF` as above. Rows whose month still has no partition land in the new catch-all.

### Rules for new code

- `register_audit` refuses a key column that is also excluded or masked, or that is binary (`bytea`, which is left out of the fields but would still go into the record id): the record id is built from the key columns and stored in clear. It also refuses a column name with a comma, which the trigger's comma-separated lists would split. A key is the primary key's key columns only, not its `INCLUDE` columns. A one-column key is the plain value (`42`); a composite key is a JSON array (`["acme","prod"]`), so two keys never share an id.
- `exclude_from_audit` on a registered table also drops its trigger, as `unregister_audit` does.
- Every partition carries its own `csm_audit_log_no_truncate` guard, because a statement trigger on the parent does not reach them. `audit_create_partitions` adds it to each new month.
- Everything lives in the schema the migration runs in (`current_schema()`), so the audit log works in `public` or in a `DB_SCHEMA`. The `SECURITY DEFINER` functions are installed through `DO` blocks that fill the schema into their search path and table names (`__SCHEMA__` / `__SCHEMA_LIT__`). A new function that touches the audit tables must be added the same way, never with `public` written in. Inside `format()` pass the schema as an argument (`%I`), never inside the format string. Their search path ends with `pg_temp`, so a caller's temp table cannot stand in for `audit_config`.
- A migration that replaces an audit function (`0306`, `0307`) must run in the schema that holds the audit log: from a session whose `search_path` points elsewhere (`public` when the log is in `DB_SCHEMA`) it would install a second, unused copy, or fail with "permission denied for schema public". `0307` checks first and stops with a message naming the schema; run `SET search_path TO <schema>;` before it.
- The new-table warning (an event trigger, needs superuser) watches that schema only.

### Tests

`audit_log_maintenance_service_test.go` (service, fake repository). Real Postgres with the migration applied, skipped without `ENTITY_TEST_DATABASE_URL`: `audit_log_migration_integration_test.go` (triggers and registration), `audit_log_retention_integration_test.go` (deletion, health, lock timeouts), `audit_log_columns_integration_test.go` (created and updated columns, the actor), and `audit_log_repo_integration_test.go`.

## Audit log maintenance

Migration `0295_audit_log_foundation.sql` adds the field-level audit log: `csm_audit_log` (one row per changed field, one partition per UTC month) and `audit_config` (the tables that are audited). A table is audited only after `register_audit()` is called for it, normally in the migration that creates it.

### What is logged

- **Updates and deletes only.** Every audit trigger is `AFTER UPDATE OR DELETE`, `audit_config` included. An update logs each changed field (old and new value). A delete logs one row per record (migration `0307`): `field_name` is `__row__` and `old_value` holds the whole old row as a JSON object, so the record can still be read after it is gone. NULL, excluded and `updated_on` / `updated_by` columns are left out of it, a masked column reads `[hidden]`, and a value over 8192 bytes reads `[value too large]`, each column on its own so one large field does not hide the rest.
- **`updated_on` and `updated_by` are never logged**, on any table. `audit_log_row_change` always leaves them out: each log row already has the actor and the time, and jobs that rewrite them on every run (the Salesforce ingest) would only add noise. An update that changes only those two logs nothing.
- **Who added or changed a row is the row's own columns** (`created_by`, `created_on`, `updated_by`, `updated_on`), not the log. An audited table must carry them or an equivalent: `work_item`'s cover the 14 type tables that share its id, `case_attachment` has `uploaded_by`, `plg_note_revision` has `edited_by` / `edited_on`.
- **Adding the columns to a table that lacks them** goes in a migration of its own, as `0304` did: nullable, `created_on DEFAULT now()`, `created_by DEFAULT audit_actor()`, and a `BEFORE UPDATE` trigger `csm_stamp_update` (`audit_stamp_update()`) that sets `updated_on` / `updated_by`. It is an ordinary trigger, so it does not fire under `session_replication_role = replica`; the audit trigger does.
- **`created_by` is mandatory on `role`, `team`, `team_member`, `"user"` and `user_role`** (`0305`): `NOT NULL` with `DEFAULT audit_actor()`, so an insert that leaves it out is stamped instead of failing. A table that still holds a NULL stops the migration, naming the table and the row count.
- **Who is the actor.** The trigger reads `app.audit_actor`, then `app.viewer_email`, then the database role. `repository.WithSystemIdentity` clears the viewer, so it keeps the person in `SearchScope.AuditActor`, and `queueIdentity` / `setCallerIdentity` set `app.audit_actor` with `app.viewer_email`. `ResolveScope` fills `AuditActor` for staff on any portal and for an `M2M_CLIENT_IDS` service that forwards a user token. A job with no request has no person, so its rows name the database role.
- **A failing log insert does not fail the business write** (migration `0306`, which replaces the function `0295` installed; `0295` is not edited because prod had already applied it). `audit_log_row_change` runs its work in a block with an `EXCEPTION WHEN OTHERS` handler (a subtransaction per audited row change), so an error while logging (disk full, a damaged log table, a fault in the function) becomes one WARNING per row change, `audit: could not log UPDATE on public.user record <record id> columns [first_name, last_name]: <error> (SQLSTATE <code>)`, and the update or delete goes through. It names the table, the record (the audit key) and every column that was to be logged, never a value; it carries no actor, as an email is personal data. If working those out fails too, they read `(unknown)`. That change's log rows are all skipped, never half written. The cost is silent gaps in the history, so alert on that WARNING in the database log, on disk space and on `audit_partition_health()`. Measured on 10,000 audited updates, the handler adds no visible time. A transaction that logs more than 64 row changes holds more than 64 subtransaction ids; PostgreSQL then slows other sessions' snapshots until it ends (not measured here), so keep bulk jobs to short transactions. A missed month is not such an error: its rows go to the catch-all partition.
- The `INSERT` branch in `audit_log_row_change` and `'INSERT'` in the action check are unused but kept: a database with older INSERT triggers keeps working while it is converted.

### Tables that are audited

| Migration | Tables |
|---|---|

| `0296`, `0297` | `work_item` and its 14 types, every column |
| `0298` | `account`, `account_contact`, `project`, `project_contact`, `project_contact_group`, `user`, `role`, `user_role`; `account.sync_time_stamp` left out |
| `0299` | `case_attachment`, `case_escalation`, `comment`, `comment_attachment`, `customer_call`, `sla`, `time_card`, `work_item_attachment`, `work_item_feedback`, `work_item_watcher` |
| `0300` | `deployed_product`, `deployment`, `deployment_attachment`, `product`, `product_version`, `product_vulnerability`, `project_group`, `project_group_role`, `project_role`, `project_type` |
| `0301`, `0302` | `case_escalation_notification_list`; `team`, `team_member` |
| `0303` | `sf_invoice`, `sf_opportunity`, `sf_opportunity_link`, `sf_opportunity_product` (`sync_time_stamp` and `updated_on` left out), `sla_policy`, `plg_note_revision` |
| `0325` | `wso2_cloud_request` (`apply_claimed_by` and `apply_claimed_until` left out: they only guard a double approval and are set and cleared on every attempt; `reason`, `remark`, `customer_consent` and `sf_link_error` masked: free text that can hold personal data, which the log cannot erase; the staff emails `requested_by`/`resolved_by` are kept; a skip says so with a NOTICE, or a WARNING when `audit_config` exists without `register_audit`). Its writes go through a plain pool, so the service names the person with `repository.WithAuditActor` and the repository sets `app.audit_actor` in each write's transaction (`writeAsActor`) |
| `0390` | `abt_alert_rule`, `abt_alert_rule_option` (`abt_alert_rule_webhook` is excluded: it holds the webhook URL; 0392 stores `webhook_url` as an excluded column so turning it on still leaves the URL out; 0394's trigger on `audit_config` refuses any setting that would log it) |

Other tables are added in their own migration when wanted. The Salesforce ingest writes the `sf_*` tables, so a bulk run pays the audit cost per row, and its rows name the ingest's database role. A column added to an audited table later is recorded with no change. Exclusions, masks and the binary-column rule are fixed by column name at registration: a `bytea` column added later is recorded, and renaming an excluded or masked column starts recording it, so call `register_audit` again after either.

### The weekly upkeep

`POST /audit-log/maintenance` (`serviceOnly`; `service.AuditLogMaintenanceService`) is called by `operations/csm-scheduled-tasks`, weekly (Mondays) by default, (its `audit_log_maintenance` sub-cron, which retries a failed run and mails the failure). This service has no scheduler for it, and one must not be added.

- **Off unless `CSM_AUDIT_LOG_ENABLED=true`** (default false): the route is not registered and answers 404. Turning it on does not audit any table.
- **Steps, in order:** create the coming partitions (`CSM_AUDIT_LOG_MONTHS_AHEAD`, default 3), reconcile triggers, delete expired partitions, delete expired catch-all rows, check health. Every step runs even if an earlier one fails. The SQL functions take an advisory lock, so a repeated or concurrent call is harmless.
- **200 means the request was handled, not that all is well.** The body lists `partitionsDeleted`, `defaultRowsDeleted`, `healthProblems`, `repairedTriggers` (were missing, disabled or different from their registration, so the history had a gap), `unresolvedTriggers` (need a person) and `stepErrors` (a step that could not run, with no database detail; the full error is in this service's log). The scheduled task turns any problem into a failure and mails it. A 500 means only that the request was cancelled.
- **Reconcile runs twice**, with repair on and then off. What the second call still lists is unresolved. A table that cannot be repaired logs a WARNING and does not stop the others.
- **Locks are bounded.** The partition functions and a repairing `audit_reconcile` set a 2s `lock_timeout` first, so it covers the wait for the advisory lock too. A timeout is a step error, and the next weekly run tries again.
- **Health** (`audit_partition_health(p_months_ahead)`) reports rows in the catch-all partition, and the current month and any of the next `CSM_AUDIT_LOG_MONTHS_AHEAD` months with no monthly partition, checked month by month, so a missed month is reported on the next run. Data past retention is not reported: a failed deletion is already a step error, and a second alert would cost more than the storage it protects. `SELECT count(*) FROM audit_partition_health()` (2 months ahead) works for a monitoring role even if the scheduled task is down.

### The admin screen (CSM portal)

Migration `0318` adds three `SECURITY DEFINER` readers (`0320` adds the change-request functions below), so the application role reads the log without any privilege on the tables: `audit_log_search` (one page, newest first, keyset cursor, a window of at most 366 days, 30 by default, so Postgres skips the partitions outside it), `audit_table_overview` (every table of the schema as `AUDITED`, `NOT_AUDITED` or `UNREGISTERED`) and `audit_table_columns`. Code: `service/audit_log_admin_service.go`, `repository/audit_log_admin_repo.go`, `handler/audit_log_admin_handler.go`; routes behind `CSM_AUDIT_LOG_ENABLED`.

- **`audit_table_columns` marks only the primary key's key columns** (`0319`), not columns that ride along in its `INCLUDE` list, the same as `register_audit` chooses its default key.
- **Only csm-portal-backend, for a signed-in internal person**, as for the de-escalators: whether they are an admin is that backend's own check, not a role list here. Responses carry `Cache-Control: no-store` because rows hold old and new values.
- `POST /audit-log/search` (filters are exact matches: table, record id, field, action, actor, window), `GET /audit-log/tables`, `GET /audit-log/tables/{table}/columns`, and the change requests below.
- **Changing what is audited needs a second admin** (migration `0320`, table `audit_change_request`). There is no route that registers or stops a table directly. An admin asks with `POST /audit-log/requests` `{tableName, action}`: `START` a table never audited, `EDIT` or `STOP` an audited one (a reason is required), `RESUME` a stopped one (it comes back with the settings it has when approved). START and EDIT carry the excluded and masked columns, checked now against the table (they must exist, a key cannot be excluded, masked or binary, a column is not both). Another admin then calls `POST /audit-log/requests/{id}/approve`; `reject` needs a note; only the asker can `cancel`. The asker approving or rejecting their own request is a 403 (compared by email, ignoring case): this rule is here, not only in the screen, because it is the whole point. A table has one open request (a second is a 409, from a unique index) and an open request expires after 7 days (`audit_request_expire`, run by every list, create and take, so there is no job to schedule). `GET /audit-log/requests?status=` lists them, newest first, 200 at most; `truncated: true` says older ones were left out and the status filter narrows the list. Resuming checks the stored settings against the table again at approval, like a start or edit (a dropped column is a 409). `audit_request_take` reads the clock again once the row is locked and closes a request that ran out while it waited as expired, so an expired request is never applied.
- **An approval is one transaction**: the request row is locked (`audit_request_take`, `FOR UPDATE`, so two admins deciding at once cannot both win), the rules run on it as it is now, the table is checked again (a change in its state or columns since the request is a 409 and nothing happens), `register_audit` / `unregister_audit` run with a 2 s `lock_timeout` (a busy table is a 503 and the request stays open, try again), and `audit_request_finish` closes it. The change to `audit_config` and to the request are logged under the approver; the asker is in `requested_by`. **A logged value cannot be taken back**, so the screen asks for exclusions before the first request.
- The call runs with the person as the audit actor, so the change to `audit_config` is itself logged under them.

### Retention: 18 months, set in configuration

`CSM_AUDIT_LOG_RETENTION_MONTHS` (default 18, from 12 to 120) is the only place the period is set. The SQL functions take it as an argument. Nothing is archived, and nothing is deleted row by row.

- **Old partitions:** `audit_delete_expired_partitions` detaches and drops each monthly partition that ended at least that many months ago, in one transaction, so a failed drop puts it back. A partition that ended exactly 18 months ago goes; one that ended 17 months ago stays.
- **Catch-all rows:** `audit_delete_expired_default_rows` handles the default partition, which is not a range. The log is append-only, so a DELETE is refused. It swaps the partition instead, in one transaction: detach it, create a fresh one with its TRUNCATE guard, copy the younger rows back with one `INSERT ... SELECT`, check that kept plus expired equals the total (else roll back), and drop the old table. With no expired row, the usual case, it takes no table lock. It takes the advisory lock first, so the check and the swap are one decision.
- **Shared rules:** `audit_retention_cutoff` refuses a retention below 1 month, which would delete everything. Younger rows stay in the catch-all and keep raising a health problem, so a missed month is still alerted.
- **Cost:** a detach briefly blocks audit writes, so each deletion gives up after the lock timeout and retries the next day. Tables an admin detached by hand earlier are not tracked: drop them yourself.

### Operating it

- **Grants.** The application role needs `EXECUTE` on `audit_create_partitions(int)`, `audit_partition_health(int)`, `audit_reconcile(boolean)`, `audit_delete_expired_partitions(int, text)` and `audit_delete_expired_default_rows(int, text)`, and nothing on the audit tables. The admin screen (below) also needs `EXECUTE` on `register_audit(text, text, text[], text[], text[])`, `unregister_audit(text, text, text)`, `audit_request_create(text, text, text[], text[], text[], text, text, int)`, `audit_request_list(text, int)`, `audit_request_take(uuid)`, `audit_request_finish(uuid, text, text, text)`, `audit_request_expire()`, `audit_log_search(text, text, text, text, text, timestamptz, timestamptz, timestamptz, uuid, int)`, `audit_table_overview()` and `audit_table_columns(text)`. The functions are `SECURITY DEFINER` and revoked from `PUBLIC`, as is the trigger function `audit_log_row_change()` (a trigger needs no grant to run). The role must not own the audit tables, or it could drop the trigger or insert rows. Without the grants the daily run fails and mails every day. Re-running `0295` drops a function whose name or signature changed, and its grant goes with it.
- **Who may read the log.** It holds old and new field values, so `0295` revokes everything on `csm_audit_log` and `audit_config` from `PUBLIC` and grants `SELECT` on `csm_audit_log` only to the login-less role `csm_audit_reader`. It creates that role only when the migration role has `CREATEROLE`; otherwise it prints a notice and nobody but the owner can read. In prod a DBA runs this, adding only named people, never the application role or `PUBLIC`:

  ```sql
  CREATE ROLE csm_audit_reader NOLOGIN;  -- skip if it exists
  GRANT SELECT ON csm_audit_log TO csm_audit_reader;
  GRANT csm_audit_reader TO <person_role>, <person_role>;
  ```

  Members read through `csm_audit_log` (new partitions are covered; a query on a partition itself is refused), cannot read `audit_config` and cannot change anything. To review access:

  ```sql
  SELECT DISTINCT grantee FROM information_schema.role_table_grants
   WHERE table_name = 'csm_audit_log' AND privilege_type = 'SELECT';
  SELECT member::regrole FROM pg_auth_members WHERE roleid = 'csm_audit_reader'::regrole;
  ```
- **A database that applied an older `0295`** keeps the old functions and INSERT-firing triggers, because an applied migration does not re-run. To convert it: re-run the edited `0295` (safe to repeat), apply `0306` (the fail-open trigger) and then `0307` (a delete as one row), in the schema that holds the audit log (`make migrate` runs both for a database that is behind and skips one already recorded in `csm_migration_applied_migration`; a database that ran the dist script by hand may not have them recorded), rebuild the other tables' triggers, then redo the grants above. Read the registry into an array first: a loop still reading `audit_config` fails on its own row ("being used by active queries").

  ```sql
  DO $$
  DECLARE cfgs audit_config[]; c audit_config;
  BEGIN
      SELECT array_agg(a) INTO cfgs FROM audit_config a WHERE a.enabled;
      FOREACH c IN ARRAY cfgs LOOP
          PERFORM register_audit(c.schema_name, c.table_name, c.key_columns, c.excluded_columns, c.masked_columns);
      END LOOP;
  END $$;
  ```
- **Rows in the catch-all block their month.** Creating a monthly partition fails while rows for that month sit in `csm_audit_log_default`, so `audit_create_partitions` skips that month with a WARNING and `healthProblems` reports the rows. An admin moves them in one transaction (rename first: the old table must not keep the name `csm_audit_log_default`):

  ```sql
  BEGIN;
  SET LOCAL lock_timeout = '5s';
  -- Block audit writes first, so the count below stays true until COMMIT.
  LOCK TABLE csm_audit_log IN SHARE MODE;
  CREATE TEMP TABLE audit_rows_before ON COMMIT DROP AS SELECT count(*) AS n FROM csm_audit_log;
  ALTER TABLE csm_audit_log DETACH PARTITION csm_audit_log_default;
  ALTER TABLE csm_audit_log_default RENAME TO csm_audit_log_default_old;
  CREATE TABLE csm_audit_log_default PARTITION OF csm_audit_log DEFAULT;
  CREATE TRIGGER csm_audit_log_no_truncate BEFORE TRUNCATE ON csm_audit_log_default
      FOR EACH STATEMENT EXECUTE FUNCTION audit_log_reject_change();
  SELECT audit_create_partitions(<months>);   -- current and coming months only
  -- Past months: one partition each, explicit UTC bounds, with the TRUNCATE guard.
  CREATE TABLE csm_audit_log_2026_09 PARTITION OF csm_audit_log
      FOR VALUES FROM ('2026-09-01 00:00:00+00') TO ('2026-10-01 00:00:00+00');
  CREATE TRIGGER csm_audit_log_no_truncate BEFORE TRUNCATE ON csm_audit_log_2026_09
      FOR EACH STATEMENT EXECUTE FUNCTION audit_log_reject_change();
  INSERT INTO csm_audit_log SELECT * FROM csm_audit_log_default_old;
  -- Verify: this must return true, else ROLLBACK (everything above is undone).
  SELECT count(*) = (SELECT n FROM audit_rows_before) AS all_rows_moved FROM csm_audit_log;
  DROP TABLE csm_audit_log_default_old;
  COMMIT;
  ```

  The lock holds audit writes (and the business writes behind them) until `COMMIT`, which is why the lock timeout is short; if it times out, run it again. `audit_create_partitions` covers only the current and coming months, so a past month with rows in the catch-all needs its own `CREATE TABLE … PARTITION OF` as above. Rows whose month still has no partition land in the new catch-all.

### Rules for new code

- `register_audit` refuses a key column that is also excluded or masked, or that is binary (`bytea`, which is left out of the fields but would still go into the record id): the record id is built from the key columns and stored in clear. It also refuses a column name with a comma, which the trigger's comma-separated lists would split. A key is the primary key's key columns only, not its `INCLUDE` columns. A one-column key is the plain value (`42`); a composite key is a JSON array (`["acme","prod"]`), so two keys never share an id.
- `exclude_from_audit` on a registered table also drops its trigger, as `unregister_audit` does.
- Every partition carries its own `csm_audit_log_no_truncate` guard, because a statement trigger on the parent does not reach them. `audit_create_partitions` adds it to each new month.
- Everything lives in the schema the migration runs in (`current_schema()`), so the audit log works in `public` or in a `DB_SCHEMA`. The `SECURITY DEFINER` functions are installed through `DO` blocks that fill the schema into their search path and table names (`__SCHEMA__` / `__SCHEMA_LIT__`). A new function that touches the audit tables must be added the same way, never with `public` written in. Inside `format()` pass the schema as an argument (`%I`), never inside the format string. Their search path ends with `pg_temp`, so a caller's temp table cannot stand in for `audit_config`.
- A migration that replaces an audit function (`0306`, `0307`) must run in the schema that holds the audit log: from a session whose `search_path` points elsewhere (`public` when the log is in `DB_SCHEMA`) it would install a second, unused copy, or fail with "permission denied for schema public". `0307` checks first and stops with a message naming the schema; run `SET search_path TO <schema>;` before it.
- The new-table warning (an event trigger, needs superuser) watches that schema only.

### Tests

`audit_log_maintenance_service_test.go` (service, fake repository). Real Postgres with the migration applied, skipped without `ENTITY_TEST_DATABASE_URL`: `audit_log_migration_integration_test.go` (triggers and registration), `audit_log_retention_integration_test.go` (deletion, health, lock timeouts), `audit_log_columns_integration_test.go` (created and updated columns, the actor), and `audit_log_repo_integration_test.go`.
