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

-- approval_request: one row per request to approve a piece of content before it
-- goes out (a portal banner, a customer announcement). entity_type names what is
-- approved and entity_id is that row's id, so a new kind needs no new table; the
-- service decides which entity_type values it accepts.
--
-- A request is pending until an approver approves or rejects it, or its requester
-- cancels it. Only one request per entity may be pending at a time. For a banner,
-- content_hash is a fingerprint of what the approver was shown (HTML, audience
-- flags, start and end); a banner is published only while an approved request's
-- hash still matches it, so an edit after approval needs a new approval.
--
-- Who may approve (the approver role or admin) is decided by csm-portal-backend;
-- this table only records the decision. The requester never decides their own
-- request.
--
-- Entity-service owns this table. This table has no row-level security.

BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS approval_request (
    id                 UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    entity_type        TEXT        NOT NULL CHECK (char_length(entity_type) BETWEEN 1 AND 40),
    entity_id          UUID        NOT NULL,
    title              TEXT        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    summary            TEXT        NULL CHECK (char_length(summary) <= 2000),
    status             TEXT        NOT NULL DEFAULT 'pending'
                                   CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
    content_hash       TEXT        NULL,
    requested_by       TEXT        NOT NULL,
    requested_by_name  TEXT        NULL,
    requested_on       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    approved_by        TEXT        NULL,
    approved_on        TIMESTAMPTZ NULL,
    rejected_by        TEXT        NULL,
    rejected_on        TIMESTAMPTZ NULL,
    decision_note      TEXT        NULL CHECK (char_length(decision_note) <= 2000),
    cancelled_on       TIMESTAMPTZ NULL,
    created_on         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_by         TEXT        NOT NULL,
    updated_on         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by         TEXT        NOT NULL,
    CONSTRAINT approval_request_approved_has_approver
        CHECK (status <> 'approved' OR (approved_by IS NOT NULL AND approved_on IS NOT NULL)),
    CONSTRAINT approval_request_rejected_has_rejecter
        CHECK (status <> 'rejected' OR (rejected_by IS NOT NULL AND rejected_on IS NOT NULL AND decision_note IS NOT NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS approval_request_one_pending
    ON approval_request (entity_type, entity_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS approval_request_status_requested
    ON approval_request (status, requested_on DESC);
CREATE INDEX IF NOT EXISTS approval_request_entity
    ON approval_request (entity_type, entity_id, requested_on DESC);

COMMENT ON TABLE approval_request IS
    'Requests to approve content before it goes out (banner, announcement). One pending row per entity. A banner publishes only while an approved row''s content_hash matches it.';

COMMIT;
