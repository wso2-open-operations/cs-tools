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

-- Case Alerts: a call alert stopped by hand.
--
-- An admin or lead presses "Stop call alerts" on a case or incident (or on
-- the portal page a Chat card's "Stop calls" link opens) when the calls are
-- going out by mistake. POST /call-alert-stops records the request here and
-- publishes paging.stop_requested; csm-notification-service stops the chain
-- that is running. Only the running chain stops: a later event starts a new
-- one as usual. The row is the audit record: who stopped what, when and why,
-- and whether the request reached the event bus (published_on).

CREATE TABLE IF NOT EXISTS call_alert_stop (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- case: a case id; incident: an incident id; git_issue: owner/repo#n,
    -- lower case; mail_alert: the alert-email rule name.
    target_type  VARCHAR(20)  NOT NULL,
    target_id    VARCHAR(300) NOT NULL,
    reason       TEXT         NOT NULL,
    requested_by VARCHAR(255) NOT NULL,
    requested_on TIMESTAMPTZ  NOT NULL DEFAULT now(),
    published_on TIMESTAMPTZ,
    CONSTRAINT call_alert_stop_target_type_check
        CHECK (target_type IN ('case', 'incident', 'git_issue', 'mail_alert'))
);

CREATE INDEX IF NOT EXISTS idx_call_alert_stop_target
    ON call_alert_stop (target_type, target_id, requested_on DESC);

-- Audited like every new table (only an update or a delete is logged; the row's
-- own requested_by / requested_on say who asked and when).
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'call_alert_stop') THEN
        PERFORM register_audit(current_schema(), 'call_alert_stop', NULL, '{}', '{}');
    END IF;
END $$;
