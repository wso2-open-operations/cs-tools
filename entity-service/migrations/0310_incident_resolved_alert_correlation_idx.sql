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

-- Recently resolved alert-born incidents by correlation tag, so the alert processor finds the incident of a fingerprint
-- resolved within ALERT_RELATED_INCIDENT_WINDOW and links a re-fire's new incident to it (parent_incident_id). The
-- open-incident index (0309) does not cover them. Partial: only resolved or closed incidents raised from an alert.
--
-- IF NOT EXISTS: safe to run again, and an index already there is left as it is, an INVALID one included. A build that
-- is cancelled or fails partway leaves an INVALID index of this name, which the next run skips. Before running this
-- file again, check with
--   SELECT indexrelid::regclass FROM pg_index
--    WHERE indexrelid = to_regclass('idx_incident_resolved_alert_correlation') AND NOT indisvalid;
-- and drop any index it returns with
--   DROP INDEX CONCURRENTLY idx_incident_resolved_alert_correlation;
--
-- CREATE INDEX CONCURRENTLY cannot run inside a transaction block, so this is the only statement in its own file, run
-- without BEGIN/COMMIT. The query in alert_processor_repo.go repeats this predicate word for word so the planner uses it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_incident_resolved_alert_correlation
    ON incident (correlation_id text_pattern_ops, resolved_on)
    WHERE correlation_id LIKE '[fp:%' AND state IN ('RESOLVED', 'CLOSED') AND resolved_on IS NOT NULL;
