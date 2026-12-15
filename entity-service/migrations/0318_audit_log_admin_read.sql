-- Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
--
-- WSO2 LLC. licenses this file to you under the Apache License,
-- Version 2.0 (the "License"); you may not use this file except
-- in compliance with the License.
-- You may obtain a copy of the License at
--
-- http://www.apache.org/licenses/LICENSE-2.0
--
-- Unless required by applicable law or agreed to in writing,
-- software distributed under the License is distributed on an
-- "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
-- KIND, either express or implied. See the License for the
-- specific language governing permissions and limitations
-- under the License.

-- Read access to the audit log for the CSM portal's admin screen.
--
-- The application role has no privilege on csm_audit_log or audit_config (0295), so
-- the screen reads through these three SECURITY DEFINER functions instead of being
-- given SELECT on the tables. Each takes a few plain parameters, returns a bounded
-- page, and cannot be used to read anything else. Changing what is audited uses the
-- existing register_audit() and unregister_audit(), which already do the DDL.
--
-- Like 0295, run this in the schema that holds the audit objects: the functions are
-- created in current_schema() and the next two statements fill that schema into their
-- search path and table names (__SCHEMA__ / __SCHEMA_LIT__).

DO $guard$
BEGIN
    IF to_regprocedure(format('%I.register_audit(text, text, text[], text[], text[])', current_schema())) IS NULL THEN
        RAISE EXCEPTION 'audit: register_audit() is not in the current schema "%". Apply 0295 first, or SET search_path to the schema that holds it.', current_schema();
    END IF;
END $guard$;

-- One page of the log, newest first. The window (at most 366 days, 30 by default)
-- lets Postgres skip every partition outside it. The cursor is the last row of the
-- previous page, so a page never repeats or skips a row however many rows arrive
-- meanwhile, which an OFFSET would. Filters are exact matches; none is required.
DO $install$
BEGIN
    EXECUTE replace(replace($fn$
CREATE OR REPLACE FUNCTION audit_log_search(
    p_table_name       TEXT        DEFAULT NULL,
    p_record_id        TEXT        DEFAULT NULL,
    p_field_name       TEXT        DEFAULT NULL,
    p_action           TEXT        DEFAULT NULL,
    p_created_by       TEXT        DEFAULT NULL,
    p_from             TIMESTAMPTZ DEFAULT NULL,
    p_to               TIMESTAMPTZ DEFAULT NULL,
    p_after_created_on TIMESTAMPTZ DEFAULT NULL,
    p_after_id         UUID        DEFAULT NULL,
    p_limit            INT         DEFAULT 51
) RETURNS TABLE (
    id             UUID,
    created_on     TIMESTAMPTZ,
    schema_name    TEXT,
    table_name     TEXT,
    record_id      TEXT,
    field_name     TEXT,
    action         TEXT,
    old_value      JSONB,
    new_value      JSONB,
    created_by     TEXT,
    transaction_id BIGINT,
    request_id     TEXT
)
LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
#variable_conflict use_column
DECLARE
    window_end   TIMESTAMPTZ := COALESCE(p_to, now());
    window_start TIMESTAMPTZ;
    page_size    INT := LEAST(GREATEST(COALESCE(p_limit, 51), 1), 201);
BEGIN
    window_start := COALESCE(p_from, window_end - interval '30 days');
    IF window_start >= window_end THEN
        RAISE EXCEPTION 'audit: the start of the window must be before its end';
    END IF;
    IF window_end - window_start > interval '366 days' THEN
        RAISE EXCEPTION 'audit: the window may not be longer than 366 days';
    END IF;
    IF p_action IS NOT NULL AND p_action NOT IN ('UPDATE', 'DELETE') THEN
        RAISE EXCEPTION 'audit: action must be UPDATE or DELETE';
    END IF;
    IF (p_after_created_on IS NULL) <> (p_after_id IS NULL) THEN
        RAISE EXCEPTION 'audit: the cursor needs both its time and its id';
    END IF;

    RETURN QUERY
    SELECT l.id, l.created_on, l.schema_name, l.table_name, l.record_id, l.field_name, l.action,
           l.old_value, l.new_value, l.created_by, l.transaction_id, l.request_id
      FROM csm_audit_log l
     WHERE l.created_on >= window_start AND l.created_on < window_end
       AND (p_table_name IS NULL OR l.table_name = p_table_name)
       AND (p_record_id  IS NULL OR l.record_id  = p_record_id)
       AND (p_field_name IS NULL OR l.field_name = p_field_name)
       AND (p_action     IS NULL OR l.action     = p_action)
       AND (p_created_by IS NULL OR l.created_by = p_created_by)
       AND (p_after_created_on IS NULL OR (l.created_on, l.id) < (p_after_created_on, p_after_id))
     ORDER BY l.created_on DESC, l.id DESC
     LIMIT page_size;
END $$;
$fn$,
        '__SCHEMA__', quote_ident(current_schema())),
        '__SCHEMA_LIT__', quote_literal(current_schema()));
END $install$;

-- Every table of the schema with its audit state: AUDITED (registered and enabled),
-- NOT_AUDITED (registered but turned off, with the reason) or UNREGISTERED (never
-- registered). trigger_present is false for an AUDITED table whose trigger is missing
-- or disabled, which the weekly upkeep repairs. The audit log's own partitions are
-- left out.
DO $install$
BEGIN
    EXECUTE replace(replace($fn$
CREATE OR REPLACE FUNCTION audit_table_overview() RETURNS TABLE (
    schema_name      TEXT,
    table_name       TEXT,
    status           TEXT,
    key_columns      TEXT[],
    excluded_columns TEXT[],
    masked_columns   TEXT[],
    reason           TEXT,
    registered_on    TIMESTAMPTZ,
    trigger_present  BOOLEAN
)
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
    SELECT n.nspname::text, c.relname::text,
           CASE WHEN ac.enabled THEN 'AUDITED'
                WHEN ac.schema_name IS NOT NULL THEN 'NOT_AUDITED'
                ELSE 'UNREGISTERED' END,
           COALESCE(ac.key_columns, '{}'), COALESCE(ac.excluded_columns, '{}'), COALESCE(ac.masked_columns, '{}'),
           ac.reason, ac.registered_on,
           EXISTS (SELECT 1 FROM pg_trigger g
                    WHERE g.tgrelid = c.oid AND g.tgname = 'csm_audit_row_change' AND g.tgenabled = 'A')
      FROM pg_class c
      JOIN pg_namespace n ON n.oid = c.relnamespace
      LEFT JOIN audit_config ac ON ac.schema_name = n.nspname AND ac.table_name = c.relname
     WHERE n.nspname = __SCHEMA_LIT__
       AND c.relkind IN ('r', 'p')
       AND NOT c.relispartition
       AND c.relname NOT LIKE 'csm\_audit\_log%'
     ORDER BY c.relname
$$;
$fn$,
        '__SCHEMA__', quote_ident(current_schema())),
        '__SCHEMA_LIT__', quote_literal(current_schema()));
END $install$;

-- The columns of one table, so an admin can choose which to leave out or hide before
-- turning auditing on (a logged value cannot be taken back). Nothing for a table that
-- does not exist in the schema.
DO $install$
BEGIN
    EXECUTE replace(replace($fn$
CREATE OR REPLACE FUNCTION audit_table_columns(p_table TEXT) RETURNS TABLE (
    column_name TEXT,
    data_type   TEXT,
    is_key      BOOLEAN,
    is_binary   BOOLEAN
)
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
    SELECT a.attname::text,
           format_type(a.atttypid, a.atttypmod),
           COALESCE(a.attnum = ANY (pk.indkey::int2[]), false),
           a.atttypid = 'bytea'::regtype
      FROM pg_class c
      JOIN pg_namespace n ON n.oid = c.relnamespace
      JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
      LEFT JOIN pg_index pk ON pk.indrelid = c.oid AND pk.indisprimary
     WHERE n.nspname = __SCHEMA_LIT__
       AND c.relname = p_table
       AND c.relkind IN ('r', 'p')
     ORDER BY a.attnum
$$;
$fn$,
        '__SCHEMA__', quote_ident(current_schema())),
        '__SCHEMA_LIT__', quote_literal(current_schema()));
END $install$;

-- Only a role that was granted EXECUTE (the application role, by a DBA) may call them.
REVOKE ALL ON FUNCTION audit_log_search(TEXT, TEXT, TEXT, TEXT, TEXT, TIMESTAMPTZ, TIMESTAMPTZ, TIMESTAMPTZ, UUID, INT) FROM PUBLIC;
REVOKE ALL ON FUNCTION audit_table_overview() FROM PUBLIC;
REVOKE ALL ON FUNCTION audit_table_columns(TEXT) FROM PUBLIC;
