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

-- Names the alert table's columns for what they hold, and drops one it no longer uses: unique_identifier becomes
-- alert_identifier (the source's own id for the alert, shared by its repeats, so not unique), received_on becomes
-- gateway_received_on, and description goes (the pipeline never writes it; raw_body keeps what the source sent).
-- Indexes on the renamed columns follow them; the one named after received_on is renamed too.
-- Stop the alert pipeline (ALERTING_VERSION=v1) before running this and start the new build after it.
-- Safe to run again.
SET lock_timeout = '5s';

-- Columns are looked up on the alert relation search_path resolves, the one these statements change.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = to_regclass('alert') AND attname = 'unique_identifier' AND NOT attisdropped)
       AND NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = to_regclass('alert') AND attname = 'alert_identifier' AND NOT attisdropped) THEN
        ALTER TABLE alert RENAME COLUMN unique_identifier TO alert_identifier;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = to_regclass('alert') AND attname = 'received_on' AND NOT attisdropped)
       AND NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = to_regclass('alert') AND attname = 'gateway_received_on' AND NOT attisdropped) THEN
        ALTER TABLE alert RENAME COLUMN received_on TO gateway_received_on;
    END IF;
END $$;

ALTER TABLE alert DROP COLUMN IF EXISTS description;

ALTER INDEX IF EXISTS alert_received_on_idx RENAME TO alert_gateway_received_on_idx;

COMMENT ON COLUMN alert.alert_identifier IS
    'The source''s own id for the alert (an alarm, a monitor, a Prometheus fingerprint), shared by its repeats; part of '
    'the fingerprint. NULL when the source sent none.';
COMMENT ON COLUMN alert.gateway_received_on IS
    'When the gateway accepted the request the alert arrived in (the queue message''s received_at property); else when '
    'the queue accepted the message, else when the consumer received it. Kept across redeliveries.';
