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

-- Custom SLA levels for ABT case alert spaces: an SLA alert picks one to
-- three checkpoints, any multiple of 5 from 10 to 100, not only 50, 75 and
-- 100. csm-notification-service's SLA engine posts 50, 75 and 100; it posts
-- any other level from entity-service's live elapsed percentage. Only the
-- CHECK constraint changes; saved rows already fit it. Safe to re-run.

BEGIN;
SET LOCAL lock_timeout = '5s';

ALTER TABLE abt_alert_rule_option
    DROP CONSTRAINT IF EXISTS abt_alert_rule_option_sla_levels_check;
ALTER TABLE abt_alert_rule_option
    ADD CONSTRAINT abt_alert_rule_option_sla_levels_check CHECK (
        sla_levels <@ ARRAY[10, 15, 20, 25, 30, 35, 40, 45, 50, 55, 60, 65, 70, 75, 80, 85, 90, 95, 100]
        AND cardinality(sla_levels) <= 3
        AND (kind LIKE '%\_sla') = (cardinality(sla_levels) > 0));

COMMENT ON COLUMN abt_alert_rule_option.sla_levels IS
    'Up to three percents of an SLA clock an SLA alert posts at, multiples of 5 from 10 to 100.';

COMMIT;
