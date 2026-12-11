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

-- webhook_url (a Google Chat webhook, a credential) must never reach the audit
-- log. 0345 stores it as an excluded column, but an approved audit settings
-- request calls register_audit with the columns it names, so it could turn
-- abt_alert_rule_webhook on without webhook_url excluded, after which every URL
-- change is logged. This guard on audit_config, for that table's row only:
--
--   * refuses webhook_url as a key or masked column;
--   * refuses turning auditing on (enabled) without webhook_url excluded:
--     register_audit builds the table's trigger from its own arguments, not
--     from this row, so adding the column here would leave the trigger logging
--     the URL while audit_config said otherwise;
--   * adds webhook_url to the excluded columns of a row that is off
--     (exclude_from_audit, or a direct UPDATE), so a later turn-on that reuses
--     the stored columns still leaves it out.
--
-- Both refusals name the constraint abt_alert_rule_webhook_audit_guard, which
-- entity-service turns into a plain message for the audit admin screen.
--
-- register_audit, unregister_audit and exclude_from_audit (0295), and the audit
-- admin screen through them, all write audit_config, so the guard sees every
-- change. Shared audit functions are unchanged. The existing row is brought
-- in line: an enabled one is re-registered with webhook_url excluded, which
-- rebuilds its trigger; one that is off is rewritten through the guard. Safe
-- to re-run.

BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE OR REPLACE FUNCTION abt_alert_rule_webhook_audit_guard() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    -- audit_config lives in the schema of the tables it configures.
    IF NEW.schema_name IS DISTINCT FROM TG_TABLE_SCHEMA
       OR NEW.table_name IS DISTINCT FROM 'abt_alert_rule_webhook' THEN
        RETURN NEW;
    END IF;
    IF 'webhook_url' = ANY (NEW.key_columns) OR 'webhook_url' = ANY (NEW.masked_columns) THEN
        RAISE EXCEPTION 'audit: webhook_url of abt_alert_rule_webhook holds a credential; it can only be excluded'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'abt_alert_rule_webhook_audit_guard';
    END IF;
    IF NOT ('webhook_url' = ANY (NEW.excluded_columns)) THEN
        IF NEW.enabled THEN
            RAISE EXCEPTION 'audit: abt_alert_rule_webhook can only be audited with webhook_url excluded'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'abt_alert_rule_webhook_audit_guard';
        END IF;
        NEW.excluded_columns := NEW.excluded_columns || ARRAY['webhook_url'];
    END IF;
    RETURN NEW;
END $$;

COMMENT ON FUNCTION abt_alert_rule_webhook_audit_guard() IS
    'Keeps webhook_url of abt_alert_rule_webhook excluded from the audit log (0347).';

DROP TRIGGER IF EXISTS abt_alert_rule_webhook_audit_guard ON audit_config;
CREATE TRIGGER abt_alert_rule_webhook_audit_guard BEFORE INSERT OR UPDATE ON audit_config
    FOR EACH ROW EXECUTE FUNCTION abt_alert_rule_webhook_audit_guard();

-- The row as it is now. The trigger is in place, so both paths go through it.
DO $$
DECLARE
    cfg  audit_config%ROWTYPE;
    keys TEXT[];
BEGIN
    SELECT * INTO cfg FROM audit_config
     WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook';
    IF NOT FOUND OR to_regclass(format('%I.%I', current_schema(), 'abt_alert_rule_webhook')) IS NULL THEN
        RETURN;
    END IF;
    IF cfg.enabled THEN
        IF 'webhook_url' = ANY (cfg.excluded_columns)
           AND NOT ('webhook_url' = ANY (cfg.key_columns || cfg.masked_columns)) THEN
            RETURN;  -- already as the guard wants it; keep the trigger
        END IF;
        keys := NULLIF(array_remove(cfg.key_columns, 'webhook_url'), '{}');  -- NULL: the primary key
        PERFORM register_audit(current_schema(), 'abt_alert_rule_webhook', keys,
            array_remove(cfg.excluded_columns, 'webhook_url') || ARRAY['webhook_url'],
            array_remove(cfg.masked_columns, 'webhook_url'));
    ELSE
        UPDATE audit_config
           SET key_columns = array_remove(key_columns, 'webhook_url'),
               masked_columns = array_remove(masked_columns, 'webhook_url')
         WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook';
    END IF;
END $$;

COMMIT;
