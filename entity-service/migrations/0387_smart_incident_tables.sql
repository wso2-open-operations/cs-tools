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

-- The smart incident flow (ALERT_SMART_INCIDENT_MODE): windows of alerts of one service and environment, and the
-- smart incidents made from their AI analysis. Nothing here has a foreign key to alert or incident, so the flow never
-- takes a lock the default alert pipeline waits on, and deleting an alert or incident is not blocked by it.

CREATE TABLE IF NOT EXISTS smart_incident_window (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- lower(btrim(service)) || '|' || lower(btrim(environment)).
    group_key          VARCHAR(520) NOT NULL,
    service            VARCHAR(255) NOT NULL,
    environment        VARCHAR(255) NOT NULL,
    opened_on          TIMESTAMPTZ NOT NULL,
    closes_on          TIMESTAMPTZ NOT NULL,
    state              VARCHAR(8) NOT NULL DEFAULT 'OPEN' CHECK (state IN ('OPEN', 'DONE')),
    outcome            VARCHAR(16) CHECK (outcome IN ('CREATED', 'NO_GROUP', 'AUTO_RESOLVED', 'SINGLE_ALERT')),
    analysis_status    VARCHAR(16) CHECK (analysis_status IN ('OK', 'FALLBACK', 'SKIPPED')),
    mode               VARCHAR(8) NOT NULL CHECK (mode IN ('shadow', 'on')),
    previous_window_id UUID REFERENCES smart_incident_window (id) ON DELETE SET NULL,
    claimed_until      TIMESTAMPTZ,
    attempts           INT NOT NULL DEFAULT 0,
    last_error         VARCHAR(1000),
    created_on         TIMESTAMPTZ NOT NULL DEFAULT now(),
    closed_on          TIMESTAMPTZ,
    CHECK (closes_on > opened_on)
);

-- The worker claims the oldest due open window.
CREATE INDEX IF NOT EXISTS idx_smart_incident_window_due ON smart_incident_window (closes_on) WHERE state = 'OPEN';
-- Assignment reads the recent windows.
CREATE INDEX IF NOT EXISTS idx_smart_incident_window_closes ON smart_incident_window (closes_on DESC);

-- An alert is in at most one window.
CREATE TABLE IF NOT EXISTS smart_incident_window_alert (
    alert_id    UUID PRIMARY KEY,
    window_id   UUID NOT NULL REFERENCES smart_incident_window (id) ON DELETE CASCADE,
    fingerprint VARCHAR(64) NOT NULL,
    created_on  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_smart_incident_window_alert_window ON smart_incident_window_alert (window_id);

-- One group of a window: a smart incident (incident_id), or in shadow the one that would have been made.
CREATE TABLE IF NOT EXISTS smart_incident (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    window_id    UUID NOT NULL REFERENCES smart_incident_window (id) ON DELETE CASCADE,
    group_index  INT NOT NULL,
    incident_id  UUID,
    title        VARCHAR(255) NOT NULL,
    summary      TEXT NOT NULL DEFAULT '',
    reasoning    TEXT NOT NULL DEFAULT '',
    ai_generated BOOLEAN NOT NULL,
    leftover     BOOLEAN NOT NULL DEFAULT FALSE,
    mode         VARCHAR(8) NOT NULL CHECK (mode IN ('shadow', 'on')),
    created_on   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (window_id, group_index)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_smart_incident_incident ON smart_incident (incident_id) WHERE incident_id IS NOT NULL;

-- A smart incident's root causes, ranked: 1 is the most likely.
CREATE TABLE IF NOT EXISTS smart_incident_root_cause (
    smart_incident_id  UUID NOT NULL REFERENCES smart_incident (id) ON DELETE CASCADE,
    rank               INT NOT NULL CHECK (rank >= 1),
    description        TEXT NOT NULL,
    confidence_score   INT NOT NULL CHECK (confidence_score BETWEEN 0 AND 100),
    evidence_alert_ids TEXT[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (smart_incident_id, rank)
);

-- A smart incident's alerts, and the default incident each was linked to when it was made.
CREATE TABLE IF NOT EXISTS smart_incident_member (
    smart_incident_id UUID NOT NULL REFERENCES smart_incident (id) ON DELETE CASCADE,
    alert_id          UUID NOT NULL,
    fingerprint       VARCHAR(64) NOT NULL,
    incident_id       UUID,
    PRIMARY KEY (smart_incident_id, alert_id)
);
CREATE INDEX IF NOT EXISTS idx_smart_incident_member_incident ON smart_incident_member (incident_id) WHERE incident_id IS NOT NULL;

-- Written by the smart incident worker only, so the tables are left out of the field-level audit log (where that log
-- is installed).
DO $$
DECLARE t TEXT;
BEGIN
    IF to_regprocedure('exclude_from_audit(text, text, text)') IS NOT NULL THEN
        FOREACH t IN ARRAY ARRAY['smart_incident_window', 'smart_incident_window_alert', 'smart_incident',
                                 'smart_incident_root_cause', 'smart_incident_member'] LOOP
            PERFORM exclude_from_audit(current_schema(), t, 'Smart incident flow: written by the smart incident worker only');
        END LOOP;
    END IF;
END $$;
