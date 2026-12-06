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

-- abt_alert_rule_webhook stays out of the audit log (0343), but the audit admin
-- screen lists an excluded table as stopped and offers to turn it back on, and
-- turning a table on reuses the settings it has stored. 0343 stored none, so an
-- approved request would log webhook_url, a credential. This stores
-- webhook_url as an excluded column first: the table is still not audited, and
-- if it is ever turned on the URL is left out.
--
-- Only while webhook_url is not yet stored as excluded, so a re-run changes
-- nothing. A table that is off (or has no row) is registered and excluded again,
-- as below. One someone already turned on through the screen stays on with its
-- key and masked columns; only webhook_url is added to its excluded columns (and
-- taken out of its key and masked ones), which rebuilds its trigger without the
-- URL. 0347 then keeps it that way.

BEGIN;
SET LOCAL lock_timeout = '5s';

DO $$
DECLARE
    cfg audit_config%ROWTYPE;
BEGIN
    IF to_regclass(format('%I.%I', current_schema(), 'abt_alert_rule_webhook')) IS NULL
       OR to_regprocedure('register_audit(text, text, text[], text[], text[])') IS NULL
       OR to_regprocedure('exclude_from_audit(text, text, text)') IS NULL THEN
        RETURN;
    END IF;
    SELECT * INTO cfg FROM audit_config
     WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook';
    IF FOUND AND 'webhook_url' = ANY (cfg.excluded_columns) THEN
        RETURN;
    END IF;
    IF FOUND AND cfg.enabled THEN
        PERFORM register_audit(current_schema(), 'abt_alert_rule_webhook',
            NULLIF(array_remove(cfg.key_columns, 'webhook_url'), '{}'),  -- NULL: the primary key
            cfg.excluded_columns || ARRAY['webhook_url'],
            array_remove(cfg.masked_columns, 'webhook_url'));
        RETURN;
    END IF;
    -- register_audit stores the columns (and adds a trigger); exclude_from_audit
    -- then turns it off again and drops the trigger, keeping the columns. No row
    -- is written in between.
    PERFORM register_audit(current_schema(), 'abt_alert_rule_webhook', NULL, ARRAY['webhook_url'], '{}');
    PERFORM exclude_from_audit(current_schema(), 'abt_alert_rule_webhook',
        'holds a Google Chat webhook URL, a credential; webhook_set_at/by on abt_alert_rule record each change');
END $$;

COMMIT;
