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
-- KIND, either express or implied.  See the License for the
-- specific language governing permissions and limitations
-- under the License.

-- SRE alerts v2: the alert table is named alerts, not sre_alert (0308 created it as sre_alert, 0313 added delivery_id).
-- This renames the table, its id sequence, its constraints and its indexes wherever sre_alert still exists; a database
-- that already has the new names is left alone. It stops, changing nothing, if both sre_alert and alerts exist, so this
-- table is never mixed with another alerts table (the v1 sre-alert services create one in their own database).
-- The row-level security policy keeps its old name here; 100030 puts it on alerts under its new name. 100029 acts only
-- where sre_alert still exists, so on a database built from scratch it does nothing after this file.
-- A rename changes only the catalog, so its exclusive lock is brief; lock_timeout keeps it from queueing behind a long
-- transaction. A running entity-service built before this file fails its alert queries until it is replaced: deploy the
-- code that reads alerts together with this file. Safe to run again.
SET lock_timeout = '5s';

DO $$
DECLARE
    r record;
BEGIN
    IF to_regclass('public.sre_alert') IS NULL THEN
        RETURN;
    END IF;
    IF to_regclass('public.alerts') IS NOT NULL THEN
        RAISE EXCEPTION 'both sre_alert and alerts exist: refusing to rename sre_alert to alerts';
    END IF;
    ALTER TABLE sre_alert RENAME TO alerts;
    IF to_regclass('public.sre_alert_seq') IS NOT NULL AND to_regclass('public.alerts_seq') IS NULL THEN
        ALTER SEQUENCE sre_alert_seq RENAME TO alerts_seq;
    END IF;
    -- Constraints first: renaming one backed by an index (the primary key, sre_alert_message_key) renames its index too.
    FOR r IN SELECT conname FROM pg_constraint WHERE conrelid = 'public.alerts'::regclass AND conname LIKE 'sre\_alert\_%' LOOP
        EXECUTE format('ALTER TABLE alerts RENAME CONSTRAINT %I TO %I', r.conname, 'alerts_' || substr(r.conname, 11));
    END LOOP;
    FOR r IN SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
             WHERE i.indrelid = 'public.alerts'::regclass AND c.relname LIKE 'sre\_alert\_%' LOOP
        EXECUTE format('ALTER INDEX %I RENAME TO %I', r.relname, 'alerts_' || substr(r.relname, 11));
    END LOOP;
END $$;

-- 0308 left the table out of the field-level audit log by its name (audit_config is keyed by schema and table name), so
-- the exclusion is made again under the new name. Where the audit log is not installed this does nothing.
DO $$
BEGIN
    IF to_regclass('public.alerts') IS NOT NULL AND to_regprocedure('exclude_from_audit(text, text, text)') IS NOT NULL THEN
        PERFORM exclude_from_audit(current_schema(), 'alerts',
            'SRE alert queue table: written by the alert consumer, sweep and processor only; rows carry their own outcome');
    END IF;
END $$;
