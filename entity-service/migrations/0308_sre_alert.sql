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

-- SRE alerts v2: the sre_alert table. The queue consumer stores every alert it receives here, one row per alert in a
-- message (or one error row for a message it could not read), and acknowledges the queue message only after the rows
-- commit and their alert.created is published. The row is also the outbox of alert.created (published_on) and carries the alert processor's outcome.
-- Its own name, sre_alert: an earlier pipeline's table called alert exists in some environments, and this file must
-- never touch it.
-- Safe to run again.
SET lock_timeout = '5s';

CREATE SEQUENCE IF NOT EXISTS sre_alert_seq AS BIGINT START 1;

CREATE TABLE IF NOT EXISTS sre_alert (
    id                 TEXT        PRIMARY KEY,
    -- The source route the gateway named (prometheus, azure, aws, ...); NULL only on an error row that named none.
    source             TEXT,
    -- The canonical alert (alert-core's model) and its fingerprint; NULL on an error row.
    alert              JSONB       CHECK (jsonb_typeof(alert) = 'object'),
    fingerprint        TEXT,
    -- 'high' (a priority queue) or 'default' (a standard queue).
    tier               TEXT        NOT NULL CHECK (tier IN ('high', 'default')),
    -- The queue message this row came from; one message can carry several alerts.
    message_id         TEXT        NOT NULL,
    message_index      INTEGER     NOT NULL CHECK (message_index >= 0),
    -- The message body exactly as the source sent it, kept on the message's first row only.
    raw_body           BYTEA,
    content_type       TEXT,
    -- Why the message could not be turned into alerts; set on an error row only.
    error_reason       TEXT,
    error              TEXT,
    received_on        TIMESTAMPTZ NOT NULL,
    created_on         TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- NEW waits for the processor; ERROR is a message that could not be read and is never processed; the rest are the
    -- processor's outcomes.
    status             TEXT        NOT NULL DEFAULT 'NEW',
    -- The consumer or the sweep took the alert to publish alert.created; cleared again when the publish or the decision fails.
    published_on       TIMESTAMPTZ,
    -- The processor's lease on the alert while it decides.
    claimed_by         TEXT,
    claim_expires_on   TIMESTAMPTZ,
    attempts           INTEGER     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error         TEXT,
    next_attempt_on    TIMESTAMPTZ,
    processed_on       TIMESTAMPTZ,
    incident_id        UUID        REFERENCES incident (id) ON DELETE SET NULL,
    -- What v2 did (CREATED, ATTACHED, RELATED, IGNORED); NULL until decided, and in hybrid.
    decision           TEXT,
    -- When a work note on the incident covered this alert: the creation note, or a rolled-up note of repeats.
    noted_on           TIMESTAMPTZ,
    shadow_decision    TEXT,
    shadow_incident_id UUID,
    CONSTRAINT sre_alert_message_key UNIQUE (message_id, message_index),
    CONSTRAINT sre_alert_raw_body_first_row CHECK ((message_index = 0) = (raw_body IS NOT NULL)),
    CONSTRAINT sre_alert_status_check CHECK (status IN ('NEW', 'ERROR', 'PROCESSED', 'SHADOWED', 'FAILED')),
    CONSTRAINT sre_alert_error_row_check CHECK ((status = 'ERROR') = (error_reason IS NOT NULL)),
    CONSTRAINT sre_alert_readable_row_check CHECK (error_reason IS NOT NULL OR (alert IS NOT NULL AND fingerprint IS NOT NULL))
);

-- The decision checks are replaced, not created inline, so a second run of this file leaves them as written here.
ALTER TABLE sre_alert DROP CONSTRAINT IF EXISTS sre_alert_shadow_decision_check;
ALTER TABLE sre_alert ADD CONSTRAINT sre_alert_shadow_decision_check
    CHECK (shadow_decision IN ('WOULD_CREATE', 'WOULD_ATTACH', 'WOULD_RELATE', 'WOULD_IGNORE'));
ALTER TABLE sre_alert DROP CONSTRAINT IF EXISTS sre_alert_decision_check;
ALTER TABLE sre_alert ADD CONSTRAINT sre_alert_decision_check CHECK (decision IN ('CREATED', 'ATTACHED', 'RELATED', 'IGNORED'));

-- What the sweep publishes next: waiting alerts not yet published, priority tier first, then oldest.
CREATE INDEX IF NOT EXISTS sre_alert_unpublished_idx ON sre_alert (tier DESC, id)
    WHERE processed_on IS NULL AND error_reason IS NULL AND published_on IS NULL;
-- Published and still undecided: the stale sweep.
CREATE INDEX IF NOT EXISTS sre_alert_in_flight_idx ON sre_alert (published_on)
    WHERE processed_on IS NULL AND error_reason IS NULL AND published_on IS NOT NULL;
-- An incident's alerts.
CREATE INDEX IF NOT EXISTS sre_alert_incident_id_idx ON sre_alert (incident_id) WHERE incident_id IS NOT NULL;
-- A fingerprint's alerts by arrival: is there a resolving alert received after this firing one?
CREATE INDEX IF NOT EXISTS sre_alert_fingerprint_received_idx ON sre_alert (fingerprint, received_on) WHERE error_reason IS NULL;
-- Attached alerts no work note covers yet, per incident: the next rolled-up note's alerts.
CREATE INDEX IF NOT EXISTS sre_alert_pending_note_idx ON sre_alert (incident_id) WHERE noted_on IS NULL AND decision = 'ATTACHED';
-- An incident's last work note from its alerts.
CREATE INDEX IF NOT EXISTS sre_alert_incident_noted_idx ON sre_alert (incident_id, noted_on) WHERE noted_on IS NOT NULL;
-- The newest messages that could not be read, for whoever looks into a source.
CREATE INDEX IF NOT EXISTS sre_alert_error_idx ON sre_alert (received_on DESC) WHERE error_reason IS NOT NULL;

-- The rows carry their own outcome and are written only by the consumer, the sweep and the processor, so the alert
-- table is left out of the field-level audit log (where that log is installed).
DO $$
BEGIN
    IF to_regprocedure('exclude_from_audit(text, text, text)') IS NOT NULL THEN
        PERFORM exclude_from_audit(current_schema(), 'sre_alert',
            'SRE alert queue table: written by the alert consumer, sweep and processor only; rows carry their own outcome');
    END IF;
END $$;

COMMENT ON TABLE sre_alert IS 'SRE alerts v2: every alert the queue consumer stored, the outbox of alert.created, and the alert processor''s outcome.';
COMMENT ON COLUMN sre_alert.status IS
    'NEW: waiting for the processor. ERROR: the message could not be read (error_reason, error); never processed. '
    'PROCESSED: linked to its incident (incident_id), or a resolving alert with no open incident. '
    'SHADOWED: hybrid mode recorded shadow_decision and raised nothing. FAILED: gave up after repeated errors (last_error).';
COMMENT ON COLUMN sre_alert.published_on IS
    'When the consumer or the sweep took this waiting alert to publish alert.created. NULL with processed_on NULL: still to publish '
    '(new, or a failed attempt waiting for next_attempt_on).';
COMMENT ON COLUMN sre_alert.decision IS
    'What v2 did: CREATED (a new incident), ATTACHED (joined the open incident), RELATED (a new incident linked to the '
    'one of the fingerprint resolved within ALERT_RELATED_INCIDENT_WINDOW), IGNORED (raised nothing). NULL until decided, and in hybrid.';
COMMENT ON COLUMN sre_alert.noted_on IS
    'When a work note on the incident covered this alert: the creation note, or the rolled-up note of repeats '
    '(at most one per ALERT_WORK_NOTE_ROLLUP_INTERVAL). NULL with decision ATTACHED: waiting for the next note.';
