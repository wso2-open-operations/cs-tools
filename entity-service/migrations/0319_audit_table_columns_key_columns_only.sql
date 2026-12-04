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

-- audit_table_columns marks a column as a key when it is one of the primary key's key
-- columns, the way register_audit now chooses its default key. 0318 compared every column
-- of the index, so a column that only rides along in the primary key's INCLUDE list was
-- shown as a key too, and the screen would have refused to leave it out or hide it while
-- register_audit would have accepted that. 0318 is not edited because it is already
-- applied; this replaces just that function, in the schema that holds it.

DO $guard$
BEGIN
    IF to_regprocedure(format('%I.audit_table_columns(text)', current_schema())) IS NULL THEN
        RAISE EXCEPTION 'audit: audit_table_columns() is not in the current schema "%". Apply 0318 first, or SET search_path to the schema that holds it.', current_schema();
    END IF;
END $guard$;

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
           EXISTS (SELECT 1
                     FROM pg_index pk
                     CROSS JOIN LATERAL unnest(pk.indkey) WITH ORDINALITY AS k(attnum, ord)
                    WHERE pk.indrelid = c.oid AND pk.indisprimary
                      AND k.attnum = a.attnum
                      AND k.ord <= pk.indnkeyatts),  -- key columns only, not INCLUDE columns
           a.atttypid = 'bytea'::regtype
      FROM pg_class c
      JOIN pg_namespace n ON n.oid = c.relnamespace
      JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
     WHERE n.nspname = __SCHEMA_LIT__
       AND c.relname = p_table
       AND c.relkind IN ('r', 'p')
     ORDER BY a.attnum
$$;
$fn$,
        '__SCHEMA__', quote_ident(current_schema())),
        '__SCHEMA_LIT__', quote_literal(current_schema()));
END $install$;

-- CREATE OR REPLACE keeps the function's privileges; nothing to grant or revoke.
