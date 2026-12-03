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

-- Takes the alert table back to the alert itself: its number, tier, fields, raw body, arrival, incident and the gateway's
-- delivery_id. The pipeline keeps no state on the row any more: a message that cannot be read is dead-lettered, a
-- redelivered message is recognised by its delivery_id, alert.created is published before the queue message is completed,
-- and the processor links the alert to its incident (incident_id) or leaves it unlinked. assignment_group goes too.
-- Stop the alert consumer and processor (ALERTING_VERSION=v1) before running this and start the new build after it.
-- The old build keeps work only on the row: an undecided alert waiting for its retry, or an attached alert waiting for
-- its rolled-up work note. This refuses to run while there is any; let the old build finish it first, or set
-- app.alert_trim_discard_pending to 'true' in the session to drop it knowingly. Safe to run again.
SET lock_timeout = '5s';

-- alert is FORCE ROW LEVEL SECURITY, so the statements below see its rows only as the internal identity.
SELECT set_config('app.is_internal', 'true', false);

-- The old build's unfinished work lives only in the columns dropped below: refuse to lose it unless told to. Columns are
-- looked up on the alert relation search_path resolves, the one every statement here changes.
DO $$
DECLARE
    pending bigint;
BEGIN
    IF coalesce(current_setting('app.alert_trim_discard_pending', true), '') = 'true' THEN
        RETURN;
    END IF;
    IF (SELECT count(*) FROM pg_attribute
        WHERE attrelid = to_regclass('alert') AND NOT attisdropped
          AND attname IN ('error_reason', 'processed_on', 'decision', 'noted_on')) = 4 THEN
        EXECUTE 'SELECT count(*) FROM alert WHERE error_reason IS NULL
                 AND (processed_on IS NULL OR (decision = ''ATTACHED'' AND noted_on IS NULL))' INTO pending;
        IF pending > 0 THEN
            RAISE EXCEPTION 'alert has % undecided alerts or alerts waiting for their work note; run the old build until they are done, or SET app.alert_trim_discard_pending = ''true'' to drop them', pending;
        END IF;
    END IF;
END $$;

-- Error rows are messages that could not be read, not alerts; the queue now dead-letters such messages instead.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_attribute
               WHERE attrelid = to_regclass('alert') AND attname = 'error_reason' AND NOT attisdropped) THEN
        DELETE FROM alert WHERE error_reason IS NOT NULL;
    END IF;
END $$;

-- A message's body used to be kept on its first row only; every alert now keeps the body it came in.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_attribute
               WHERE attrelid = to_regclass('alert') AND attname = 'message_index' AND NOT attisdropped) THEN
        UPDATE alert a SET raw_body = f.raw_body
        FROM alert f
        WHERE a.raw_body IS NULL AND f.message_id = a.message_id AND f.message_index = 0 AND f.raw_body IS NOT NULL;
    END IF;
END $$;

SELECT set_config('app.is_internal', '', false);

DROP INDEX IF EXISTS alert_unpublished_idx;
DROP INDEX IF EXISTS alert_in_flight_idx;
DROP INDEX IF EXISTS alert_fingerprint_received_idx;
DROP INDEX IF EXISTS alert_pending_note_idx;
DROP INDEX IF EXISTS alert_incident_noted_idx;
DROP INDEX IF EXISTS alert_error_idx;

ALTER TABLE alert
    DROP CONSTRAINT IF EXISTS alert_row_kind,
    DROP CONSTRAINT IF EXISTS alert_status_check,
    DROP CONSTRAINT IF EXISTS alert_error_row_check,
    DROP CONSTRAINT IF EXISTS alert_decision_check,
    DROP CONSTRAINT IF EXISTS alert_shadow_decision_check,
    DROP CONSTRAINT IF EXISTS alert_message_key,
    DROP COLUMN IF EXISTS fingerprint,
    DROP COLUMN IF EXISTS message_id,
    DROP COLUMN IF EXISTS message_index,
    DROP COLUMN IF EXISTS content_type,
    DROP COLUMN IF EXISTS error_reason,
    DROP COLUMN IF EXISTS error,
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS published_on,
    DROP COLUMN IF EXISTS claimed_by,
    DROP COLUMN IF EXISTS claim_expires_on,
    DROP COLUMN IF EXISTS attempts,
    DROP COLUMN IF EXISTS last_error,
    DROP COLUMN IF EXISTS next_attempt_on,
    DROP COLUMN IF EXISTS processed_on,
    DROP COLUMN IF EXISTS decision,
    DROP COLUMN IF EXISTS noted_on,
    DROP COLUMN IF EXISTS shadow_decision,
    DROP COLUMN IF EXISTS shadow_incident_id,
    DROP COLUMN IF EXISTS assignment_group,
    -- Every alert field is NULL when the source sent none, like severity and category.
    ALTER COLUMN source DROP NOT NULL,
    ALTER COLUMN service DROP NOT NULL,
    ALTER COLUMN metric_name DROP NOT NULL,
    ALTER COLUMN environment DROP NOT NULL,
    ALTER COLUMN unique_identifier DROP NOT NULL;

-- A redelivered message is found by its delivery_id, so its alerts are published again instead of stored twice.
CREATE INDEX IF NOT EXISTS alert_delivery_id_idx ON alert (delivery_id) WHERE delivery_id IS NOT NULL;
-- Is there a resolving alert of the same fingerprint received after this firing one? The fingerprint is its source,
-- service, metric name, environment and unique identifier, an empty one as NULL; the two most selective lead.
CREATE INDEX IF NOT EXISTS alert_identity_received_idx
    ON alert ((coalesce(unique_identifier, '')), (coalesce(metric_name, '')), received_on);

COMMENT ON TABLE alert IS
    'SRE alerts the queue consumer stored, one row per alert, linked to the incident the alert processor raised or joined.';
COMMENT ON COLUMN alert.raw_body IS
    'The request body exactly as the source sent it; every alert of a message keeps it.';
COMMENT ON COLUMN alert.delivery_id IS
    'The gateway''s id for the request the alert arrived in (the queue message''s delivery_id property, e.g. '
    'azure-apim:<request id>), else the queue''s own <queue>/<message id>; shared by the message''s alerts, and how a '
    'redelivered message is recognised.';
COMMENT ON COLUMN alert.incident_id IS
    'The incident the alert processor raised for this alert or joined it to; NULL when it raised nothing or has not decided yet.';
