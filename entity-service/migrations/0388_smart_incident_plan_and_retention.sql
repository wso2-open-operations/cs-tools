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

-- The smart incident worker's retries and upkeep (review of 0323). Safe to re-run.

-- A window's grouping, stored before any incident is created, so a retry creates the same groups under the same
-- correlation tags instead of asking the model again.
ALTER TABLE smart_incident_window ADD COLUMN IF NOT EXISTS plan JSONB;

-- FAILED: creating a smart incident kept failing until the window's last attempt.
ALTER TABLE smart_incident_window DROP CONSTRAINT IF EXISTS smart_incident_window_outcome_check;
ALTER TABLE smart_incident_window ADD CONSTRAINT smart_incident_window_outcome_check
    CHECK (outcome IN ('CREATED', 'NO_GROUP', 'AUTO_RESOLVED', 'SINGLE_ALERT', 'FAILED'));

-- Assignment looks back to the last assignment (max(created_on)), so a stop of the worker skips no alert.
CREATE INDEX IF NOT EXISTS idx_smart_incident_window_alert_created ON smart_incident_window_alert (created_on);

-- The retention purge reads closed windows by when they closed.
CREATE INDEX IF NOT EXISTS idx_smart_incident_window_closed ON smart_incident_window (closed_on) WHERE state = 'DONE';
