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

-- The ABT case alert test card's two-minute wait per webhook URL, beside the
-- one per space (abt_alert_rule.last_test_at): several spaces saved with one
-- URL, or a space removed and added again, could otherwise send one Chat space
-- a test card every two minutes each. Keyed by the URL's SHA-256, never the
-- URL (a credential). Rows older than a day are removed as tests are sent.
-- Not audited: it holds no setting, only when a test was last sent. Safe to
-- re-run.

BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS abt_alert_test_cooldown (
    webhook_hash BYTEA       PRIMARY KEY,
    last_test_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT abt_alert_test_cooldown_hash_check CHECK (length(webhook_hash) = 32)
);
COMMENT ON TABLE abt_alert_test_cooldown IS
    'When a test card last went to each ABT case alert webhook URL, by the URL''s SHA-256; never the URL.';

DO $$
BEGIN
    IF to_regprocedure('exclude_from_audit(text, text, text)') IS NULL THEN
        RETURN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'abt_alert_test_cooldown') THEN
        PERFORM exclude_from_audit(current_schema(), 'abt_alert_test_cooldown',
            'when a test card last went to a webhook URL, by its hash; no setting');
    END IF;
END $$;

COMMIT;
