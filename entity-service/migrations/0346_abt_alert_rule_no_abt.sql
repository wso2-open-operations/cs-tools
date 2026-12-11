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

-- "No ABT assigned" ABT case alert spaces: a space with no_abt gets the cases
-- whose account has no ABT team, which no other space gets (an every-ABT space,
-- team_key NULL and no_abt false, does not). A no-ABT space has no team.
--
-- abt_alert_rule is audited (0343, register_audit): audit_config keeps only its
-- key, excluded and masked columns, and the trigger logs every other column, so
-- no_abt is logged from now on with no re-registration. Saved spaces keep
-- no_abt false. Safe to re-run.

BEGIN;
SET LOCAL lock_timeout = '5s';

ALTER TABLE abt_alert_rule ADD COLUMN IF NOT EXISTS no_abt BOOLEAN NOT NULL DEFAULT false;
COMMENT ON COLUMN abt_alert_rule.no_abt IS
    'The space gets the cases whose account has no ABT team; team_key is then NULL.';

ALTER TABLE abt_alert_rule DROP CONSTRAINT IF EXISTS abt_alert_rule_no_abt_check;
ALTER TABLE abt_alert_rule
    ADD CONSTRAINT abt_alert_rule_no_abt_check CHECK (NOT no_abt OR team_key IS NULL);

COMMIT;
