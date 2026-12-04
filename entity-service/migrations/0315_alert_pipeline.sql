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

-- The alert pipeline (ALERTING_VERSION hybrid or v2) moves onto the alert table: the queue consumer stores every alert
-- here, the table is the outbox of alert.created, and the alert processor records its outcome here. alert gains the
-- columns the pipeline needs; the alert fields stay in their own columns and the ALT number stays the alert's number.
-- Rows already in alert were stored before the pipeline and are recorded as processed, so nothing publishes them.
-- Where an earlier build created sre_alert, its rows are moved into alert and sre_alert is dropped.
-- Stop the alert consumer and processor (ALERTING_VERSION=v1) before running this and start the new build after it.
-- Safe to run again.
SET lock_timeout = '5s';

-- alert is FORCE ROW LEVEL SECURITY, so the statements below see its rows only as the internal identity.
SELECT set_config('app.is_internal', 'true', false);

-- status is added with PROCESSED as its default, which every existing row takes, and then defaults to NEW for the consumer's rows.
ALTER TABLE alert
    ADD COLUMN IF NOT EXISTS fingerprint        TEXT,
    ADD COLUMN IF NOT EXISTS message_id         TEXT,
    ADD COLUMN IF NOT EXISTS message_index      INTEGER CHECK (message_index >= 0),
    ADD COLUMN IF NOT EXISTS delivery_id        TEXT,
    ADD COLUMN IF NOT EXISTS content_type       TEXT,
    ADD COLUMN IF NOT EXISTS error_reason       TEXT,
    ADD COLUMN IF NOT EXISTS error              TEXT,
    ADD COLUMN IF NOT EXISTS status             TEXT NOT NULL DEFAULT 'PROCESSED',
    ADD COLUMN IF NOT EXISTS published_on       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS claimed_by         TEXT,
    ADD COLUMN IF NOT EXISTS claim_expires_on   TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS attempts           INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    ADD COLUMN IF NOT EXISTS last_error         TEXT,
    ADD COLUMN IF NOT EXISTS next_attempt_on    TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS processed_on       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS decision           TEXT,
    ADD COLUMN IF NOT EXISTS noted_on           TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS shadow_decision    TEXT,
    ADD COLUMN IF NOT EXISTS shadow_incident_id UUID;
ALTER TABLE alert ALTER COLUMN status SET DEFAULT 'NEW';

-- Rows stored before the pipeline have no queue message: they are recorded as published and processed when they were
-- stored, and get the fingerprint the consumer would compute from their fields.
UPDATE alert SET
    processed_on = created_on,
    published_on = created_on,
    fingerprint  = encode(sha256(convert_to(concat_ws('|', source, service, metric_name, environment, unique_identifier), 'UTF8')), 'hex')
WHERE message_id IS NULL AND processed_on IS NULL AND status = 'PROCESSED';

-- An error row (a message that could not be read) has none of the alert fields, so they may be NULL on it; an alert row
-- has every field of its fingerprint. The checks are replaced, not created inline, so a second run leaves them as written here.
ALTER TABLE alert
    ALTER COLUMN source DROP NOT NULL,
    ALTER COLUMN service DROP NOT NULL,
    ALTER COLUMN metric_name DROP NOT NULL,
    ALTER COLUMN environment DROP NOT NULL,
    ALTER COLUMN unique_identifier DROP NOT NULL,
    DROP CONSTRAINT IF EXISTS alert_row_kind,
    ADD CONSTRAINT alert_row_kind CHECK (
        (error_reason IS NULL AND source IS NOT NULL AND service IS NOT NULL AND metric_name IS NOT NULL
            AND environment IS NOT NULL AND unique_identifier IS NOT NULL AND fingerprint IS NOT NULL)
        OR (error_reason IS NOT NULL AND btrim(error_reason) <> '' AND incident_id IS NULL)
    ),
    DROP CONSTRAINT IF EXISTS alert_status_check,
    ADD CONSTRAINT alert_status_check CHECK (status IN ('NEW', 'ERROR', 'PROCESSED', 'SHADOWED', 'FAILED')),
    DROP CONSTRAINT IF EXISTS alert_error_row_check,
    ADD CONSTRAINT alert_error_row_check CHECK ((status = 'ERROR') = (error_reason IS NOT NULL)),
    DROP CONSTRAINT IF EXISTS alert_decision_check,
    ADD CONSTRAINT alert_decision_check CHECK (decision IN ('CREATED', 'ATTACHED', 'RELATED', 'IGNORED')),
    DROP CONSTRAINT IF EXISTS alert_shadow_decision_check,
    ADD CONSTRAINT alert_shadow_decision_check CHECK (shadow_decision IN ('WOULD_CREATE', 'WOULD_ATTACH', 'WOULD_RELATE', 'WOULD_IGNORE'));

-- A queue message's alerts are stored once: a redelivered message stores nothing new. Rows from before the pipeline have no message.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'alert'::regclass AND conname = 'alert_message_key') THEN
        ALTER TABLE alert ADD CONSTRAINT alert_message_key UNIQUE (message_id, message_index);
    END IF;
END $$;

-- Moves the rows of sre_alert, where an earlier build created it, and drops it. The alert numbers continue after the
-- highest of both tables; a moved alert keeps its ALT id as its number unless alert already has that number, when it
-- takes the next one. A row already moved is skipped by its queue message, so a second run moves nothing.
DO $$
BEGIN
    IF to_regclass('sre_alert') IS NULL THEN
        RETURN;
    END IF;
    PERFORM setval('alert_seq', greatest(
        (SELECT last_value FROM alert_seq),
        (SELECT last_value FROM sre_alert_seq),
        coalesce((SELECT max(substr(number, 4)::bigint) FROM alert WHERE number ~ '^ALT[0-9]+$'), 1)));
    INSERT INTO alert (number, tier, source, service, environment, metric_name, severity, category, unique_identifier,
                       description, assignment_group, raw_body, received_on, created_on, incident_id, fingerprint,
                       message_id, message_index, delivery_id, content_type, error_reason, error, status, published_on,
                       claimed_by, claim_expires_on, attempts, last_error, next_attempt_on, processed_on, decision,
                       noted_on, shadow_decision, shadow_incident_id)
    -- An alert row's fingerprint fields are '' when its alert has none, as the consumer writes them; an error row has none.
    SELECT CASE WHEN EXISTS (SELECT 1 FROM alert a WHERE a.number = s.id)
                THEN 'ALT' || lpad(nextval('alert_seq')::text, 9, '0') ELSE s.id END,
           CASE s.tier WHEN 'high' THEN 'priority' ELSE 'standard' END,
           CASE WHEN s.alert IS NULL THEN left(s.source, 255) ELSE left(coalesce(s.alert->>'source', ''), 255) END,
           left(coalesce(s.alert->>'service', CASE WHEN s.alert IS NOT NULL THEN '' END), 255),
           left(coalesce(s.alert->>'environment', CASE WHEN s.alert IS NOT NULL THEN '' END), 100),
           left(coalesce(s.alert->>'metric_name', CASE WHEN s.alert IS NOT NULL THEN '' END), 255),
           left(nullif(s.alert->>'severity', ''), 50),
           left(nullif(s.alert->>'category', ''), 100),
           left(coalesce(s.alert->>'unique_identifier', CASE WHEN s.alert IS NOT NULL THEN '' END), 255),
           nullif(s.alert->>'description', ''),
           left(nullif(s.alert->>'assignment_group', ''), 255),
           s.raw_body, s.received_on, s.created_on, s.incident_id, s.fingerprint,
           s.message_id, s.message_index, s.delivery_id, s.content_type, s.error_reason, s.error, s.status, s.published_on,
           s.claimed_by, s.claim_expires_on, s.attempts, s.last_error, s.next_attempt_on, s.processed_on, s.decision,
           s.noted_on, s.shadow_decision, s.shadow_incident_id
    FROM sre_alert s
    ORDER BY s.id
    ON CONFLICT (message_id, message_index) DO NOTHING;
    DROP TABLE sre_alert;
    DROP SEQUENCE IF EXISTS sre_alert_seq;
END $$;

SELECT set_config('app.is_internal', '', false);

-- What the sweep publishes next: waiting alerts not yet published, priority tier first, then oldest.
CREATE INDEX IF NOT EXISTS alert_unpublished_idx ON alert ((tier = 'priority') DESC, number)
    WHERE processed_on IS NULL AND error_reason IS NULL AND published_on IS NULL;
-- Published and still undecided: the stale sweep.
CREATE INDEX IF NOT EXISTS alert_in_flight_idx ON alert (published_on)
    WHERE processed_on IS NULL AND error_reason IS NULL AND published_on IS NOT NULL;
-- A fingerprint's alerts by arrival: is there a resolving alert received after this firing one?
CREATE INDEX IF NOT EXISTS alert_fingerprint_received_idx ON alert (fingerprint, received_on) WHERE error_reason IS NULL;
-- Attached alerts no work note covers yet, per incident: the next rolled-up note's alerts.
CREATE INDEX IF NOT EXISTS alert_pending_note_idx ON alert (incident_id) WHERE noted_on IS NULL AND decision = 'ATTACHED';
-- An incident's last work note from its alerts.
CREATE INDEX IF NOT EXISTS alert_incident_noted_idx ON alert (incident_id, noted_on) WHERE noted_on IS NOT NULL;
-- The newest messages that could not be read, for whoever looks into a source.
CREATE INDEX IF NOT EXISTS alert_error_idx ON alert (received_on DESC) WHERE error_reason IS NOT NULL;

-- The rows carry their own outcome and are written only by the consumer, the sweep and the processor, so alert is left
-- out of the field-level audit log (where that log is installed).
DO $$
BEGIN
    IF to_regprocedure('exclude_from_audit(text, text, text)') IS NOT NULL THEN
        PERFORM exclude_from_audit(current_schema(), 'alert',
            'SRE alert table: written by the alert consumer, sweep and processor only; rows carry their own outcome');
    END IF;
END $$;

COMMENT ON TABLE alert IS
    'SRE alerts: every alert the queue consumer stored (or one error row for a message it could not read), the outbox of alert.created, and the alert processor''s outcome.';
COMMENT ON COLUMN alert.delivery_id IS
    'The gateway''s id for the request the alert arrived in (the queue message''s delivery_id property, e.g. '
    'azure-apim:<request id>); shared by the request''s alerts and kept across redeliveries. NULL when the gateway set none.';
COMMENT ON COLUMN alert.status IS
    'NEW: waiting for the processor. ERROR: the message could not be read (error_reason, error); never processed. '
    'PROCESSED: linked to its incident (incident_id), or a resolving alert with no open incident. '
    'SHADOWED: hybrid mode recorded shadow_decision and raised nothing. FAILED: gave up after repeated errors (last_error).';
COMMENT ON COLUMN alert.published_on IS
    'When the consumer or the sweep took this waiting alert to publish alert.created. NULL with processed_on NULL: still to publish '
    '(new, or a failed attempt waiting for next_attempt_on).';
COMMENT ON COLUMN alert.decision IS
    'What v2 did: CREATED (a new incident), ATTACHED (joined the open incident), RELATED (a new incident linked to the '
    'one of the fingerprint resolved within ALERT_RELATED_INCIDENT_WINDOW), IGNORED (raised nothing). NULL until decided, and in hybrid.';
COMMENT ON COLUMN alert.noted_on IS
    'When a work note on the incident covered this alert: the creation note, or the rolled-up note of repeats '
    '(at most one per ALERT_WORK_NOTE_ROLLUP_INTERVAL). NULL with decision ATTACHED: waiting for the next note.';
