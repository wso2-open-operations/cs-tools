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

-- Claims on cloud status webhooks, so no event reaches the status page twice.
--
-- Two components now post these: csm-notification-service, the moment an
-- outage is written (outage.status_page_due), and csm-scheduled-tasks, which
-- retries. A duplicate on a public status page is not acceptable, so every
-- post is made under a claim that only one sender can hold:
--
--   claim_token        set when a row is reserved for, or attempted by, one
--                      sender. The reporter must present it (fencing).
--   claimed_until      how long that reservation or attempt is protected.
--   attempt_started_on set once a sender has won the right to post. From then
--                      on the row is NEVER claimed again: if no outcome is
--                      reported before claimed_until, nobody knows whether the
--                      dashboard got it, so it is left as "outcome unknown"
--                      and flagged rather than risk a second post.
--
-- A reservation that expires with no attempt started (the event was never
-- consumed) is safe to hand to the scheduled task: nothing was sent.
--
-- NULL on every existing row: they are pending exactly as before.
--
-- The enum, table and index are created first, with the exact definitions
-- from 000086_create_cloud_status_events.up.sql (since renamed
-- 0334_create_cloud_status_events.sql), all guarded (duplicate_object / IF NOT
-- EXISTS). make migrate applied every 4-digit file before the 6-digit ones,
-- and 0334 still runs after this file, so on a database built from empty
-- 000086 has not run yet when this file does, and the ALTERs below failed with `relation
-- "cloud_status_events" does not exist`. Where 000086 already ran, these
-- statements are no-ops; where it has not, 000086 finds everything in place
-- later and does nothing. A database that recorded this file never re-runs
-- it.
DO $$ BEGIN
    CREATE TYPE cloud_status_event_enum AS ENUM (
        'OUTAGE_BEGIN', 'OUTAGE_END'
    );
EXCEPTION WHEN duplicate_object THEN NULL; END $$;

CREATE TABLE IF NOT EXISTS cloud_status_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    outage_id UUID NOT NULL,
    event cloud_status_event_enum NOT NULL,
    cloud VARCHAR(40) NOT NULL,
    delivered      BOOLEAN NOT NULL DEFAULT FALSE,
    attempt_count  INTEGER NOT NULL DEFAULT 0,
    last_error     TEXT,
    last_attempt_on TIMESTAMPTZ,
    delivered_on   TIMESTAMPTZ,
    created_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (outage_id, event, cloud)
);

CREATE INDEX IF NOT EXISTS idx_cloud_status_events_undelivered
    ON cloud_status_events (created_on)
    WHERE delivered IS FALSE;

ALTER TABLE cloud_status_events ADD COLUMN IF NOT EXISTS claim_token UUID;
ALTER TABLE cloud_status_events ADD COLUMN IF NOT EXISTS claimed_until TIMESTAMPTZ;
ALTER TABLE cloud_status_events ADD COLUMN IF NOT EXISTS attempt_started_on TIMESTAMPTZ;
