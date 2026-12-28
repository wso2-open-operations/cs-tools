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

-- Case Alerts: the call chains the portal's Call alerts tab shows.
--
-- A case's or an incident's call chain runs in csm-notification-service and
-- lives only in its Redis. That service reports every change to a chain here
-- (PUT /call-alert-chains/{chainId}) as a full snapshot: which level it is
-- at, who each level calls and how each call went, by name, never by email.
-- One row per chain; a new chain for the same record and ladder (a severity
-- change) is a new row, and a row still running under it becomes 'replaced'.

CREATE TABLE IF NOT EXISTS call_alert_chain (
    -- <ladder>:<target type>:<target id>:<chain start, Unix seconds>
    chain_id     VARCHAR(120) PRIMARY KEY,
    target_type  VARCHAR(20)  NOT NULL,
    target_id    UUID         NOT NULL,
    ladder       VARCHAR(10)  NOT NULL,
    status       VARCHAR(20)  NOT NULL,
    end_reason   TEXT,
    started_on   TIMESTAMPTZ  NOT NULL,
    ended_on     TIMESTAMPTZ,
    -- When the notification service made the snapshot: an older one never
    -- replaces a newer one.
    reported_on  TIMESTAMPTZ  NOT NULL,
    snapshot     JSONB        NOT NULL,
    created_on   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    created_by   VARCHAR(255) NOT NULL DEFAULT 'csm-notification-service',
    updated_on   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_by   VARCHAR(255) NOT NULL DEFAULT 'csm-notification-service',
    CONSTRAINT call_alert_chain_target_type_check CHECK (target_type IN ('case', 'incident')),
    CONSTRAINT call_alert_chain_ladder_check CHECK (ladder IN ('CRE', 'SRE')),
    CONSTRAINT call_alert_chain_status_check
        CHECK (status IN ('running', 'acknowledged', 'stopped', 'ended', 'finished', 'replaced'))
);

CREATE INDEX IF NOT EXISTS idx_call_alert_chain_target
    ON call_alert_chain (target_type, target_id, started_on DESC);

-- Audited for its status and end only: the snapshot changes on every call
-- and is the chain's own record, so logging it would only repeat it.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'call_alert_chain') THEN
        PERFORM register_audit(current_schema(), 'call_alert_chain', NULL, '{snapshot,reported_on}', '{}');
    END IF;
END $$;
