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
-- KIND, either express or implied. See the License for the
-- specific language governing permissions and limitations
-- under the License.
-- Changes to what is audited need a second admin. An admin asks for a change (start,
-- edit, stop or turn back on) and a different admin approves it; only then does
-- register_audit / unregister_audit run. This holds the requests and the SECURITY
-- DEFINER functions the application role calls, so it needs no privilege on the table.
--
-- Run this in the schema that holds the audit objects (see 0318): the functions are
-- created in current_schema() and the statement below fills that schema into their
-- search path (__SCHEMA__).

DO $guard$
BEGIN
    IF to_regprocedure(format('%I.register_audit(text, text, text[], text[], text[])', current_schema())) IS NULL THEN
        RAISE EXCEPTION 'audit: register_audit() is not in the current schema "%". Apply 0295 first, or SET search_path to the schema that holds it.', current_schema();
    END IF;
END $guard$;

CREATE TABLE IF NOT EXISTS audit_change_request (
    id               UUID        NOT NULL DEFAULT uuidv7() PRIMARY KEY,
    table_name       TEXT        NOT NULL,
    action           TEXT        NOT NULL CHECK (action IN ('START', 'EDIT', 'STOP', 'RESUME')),
    key_columns      TEXT[]      NOT NULL DEFAULT '{}',
    excluded_columns TEXT[]      NOT NULL DEFAULT '{}',
    masked_columns   TEXT[]      NOT NULL DEFAULT '{}',
    reason           TEXT,                                  -- why auditing is stopped
    requested_by     TEXT        NOT NULL,
    requested_on     TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_on       TIMESTAMPTZ NOT NULL,
    status           TEXT        NOT NULL DEFAULT 'PENDING'
                     CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED', 'CANCELLED', 'EXPIRED')),
    decided_by       TEXT,
    decided_on       TIMESTAMPTZ,
    decision_note    TEXT,
    CHECK (action <> 'STOP' OR NULLIF(btrim(reason), '') IS NOT NULL)
);

-- One open request per table, so two admins cannot ask for opposite things at once.
CREATE UNIQUE INDEX IF NOT EXISTS audit_change_request_one_pending
    ON audit_change_request (table_name) WHERE status = 'PENDING';
CREATE INDEX IF NOT EXISTS idx_audit_change_request_requested_on
    ON audit_change_request (requested_on DESC);

REVOKE ALL ON audit_change_request FROM PUBLIC;

DO $install$
BEGIN
    EXECUTE replace($fn$
-- A request that nobody decided in time stops being open, so the table can be asked for again.
CREATE OR REPLACE FUNCTION audit_change_request_expire() RETURNS void
LANGUAGE sql SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
    UPDATE audit_change_request SET status = 'EXPIRED', decided_on = expires_on
     WHERE status = 'PENDING' AND expires_on <= now()
$$;

CREATE OR REPLACE FUNCTION audit_change_request_submit(
    p_table      TEXT,
    p_action     TEXT,
    p_keys       TEXT[],
    p_excluded   TEXT[],
    p_masked     TEXT[],
    p_reason     TEXT,
    p_by         TEXT,
    p_expiry_days INT DEFAULT 7
) RETURNS UUID
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
DECLARE
    new_id UUID;
BEGIN
    PERFORM audit_change_request_expire();
    INSERT INTO audit_change_request
        (table_name, action, key_columns, excluded_columns, masked_columns, reason, requested_by, expires_on)
    VALUES
        (p_table, p_action, COALESCE(p_keys, '{}'), COALESCE(p_excluded, '{}'), COALESCE(p_masked, '{}'),
         NULLIF(btrim(p_reason), ''), p_by, now() + make_interval(days => LEAST(GREATEST(COALESCE(p_expiry_days, 7), 1), 30)))
    RETURNING id INTO new_id;
    RETURN new_id;
END $$;

-- Newest first. p_status NULL is every state.
CREATE OR REPLACE FUNCTION audit_change_request_list(p_status TEXT DEFAULT NULL, p_limit INT DEFAULT 200) RETURNS TABLE (
    id               UUID,
    table_name       TEXT,
    action           TEXT,
    key_columns      TEXT[],
    excluded_columns TEXT[],
    masked_columns   TEXT[],
    reason           TEXT,
    requested_by     TEXT,
    requested_on     TIMESTAMPTZ,
    expires_on       TIMESTAMPTZ,
    status           TEXT,
    decided_by       TEXT,
    decided_on       TIMESTAMPTZ,
    decision_note    TEXT
)
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
#variable_conflict use_column
BEGIN
    PERFORM audit_change_request_expire();
    RETURN QUERY
    SELECT r.id, r.table_name, r.action, r.key_columns, r.excluded_columns, r.masked_columns, r.reason,
           r.requested_by, r.requested_on, r.expires_on, r.status, r.decided_by, r.decided_on, r.decision_note
      FROM audit_change_request r
     WHERE p_status IS NULL OR r.status = p_status
     ORDER BY r.requested_on DESC, r.id DESC
     LIMIT LEAST(GREATEST(COALESCE(p_limit, 200), 1), 500);
END $$;

-- One request, locked for the rest of the transaction so two admins deciding it at the
-- same moment cannot both win. No row when there is none.
CREATE OR REPLACE FUNCTION audit_change_request_lock(p_id UUID) RETURNS TABLE (
    id               UUID,
    table_name       TEXT,
    action           TEXT,
    key_columns      TEXT[],
    excluded_columns TEXT[],
    masked_columns   TEXT[],
    reason           TEXT,
    requested_by     TEXT,
    requested_on     TIMESTAMPTZ,
    expires_on       TIMESTAMPTZ,
    status           TEXT,
    decided_by       TEXT,
    decided_on       TIMESTAMPTZ,
    decision_note    TEXT
)
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
#variable_conflict use_column
BEGIN
    PERFORM audit_change_request_expire();
    -- Wait for the lock first, then look at the clock again: the wait can outlast the
    -- deadline, and now() is the start of the transaction, before the wait. A request
    -- that ran out meanwhile is closed as expired, so it is never applied.
    PERFORM 1 FROM audit_change_request r WHERE r.id = p_id FOR UPDATE;
    UPDATE audit_change_request r SET status = 'EXPIRED', decided_on = r.expires_on
     WHERE r.id = p_id AND r.status = 'PENDING' AND r.expires_on <= clock_timestamp();
    RETURN QUERY
    SELECT r.id, r.table_name, r.action, r.key_columns, r.excluded_columns, r.masked_columns, r.reason,
           r.requested_by, r.requested_on, r.expires_on, r.status, r.decided_by, r.decided_on, r.decision_note
      FROM audit_change_request r
     WHERE r.id = p_id;
END $$;

-- Closes an open request. Nothing happens to one that is already decided.
CREATE OR REPLACE FUNCTION audit_change_request_decide(p_id UUID, p_status TEXT, p_by TEXT, p_note TEXT) RETURNS BOOLEAN
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, __SCHEMA__, pg_temp AS $$
BEGIN
    IF p_status NOT IN ('APPROVED', 'REJECTED', 'CANCELLED') THEN
        RAISE EXCEPTION 'audit: a request is finished as APPROVED, REJECTED or CANCELLED, not %', p_status;
    END IF;
    UPDATE audit_change_request
       SET status = p_status, decided_by = p_by, decided_on = now(), decision_note = NULLIF(btrim(p_note), '')
     WHERE id = p_id AND status = 'PENDING';
    RETURN FOUND;
END $$;
$fn$, '__SCHEMA__', quote_ident(current_schema()));
END $install$;

REVOKE ALL ON FUNCTION audit_change_request_expire() FROM PUBLIC;
REVOKE ALL ON FUNCTION audit_change_request_submit(TEXT, TEXT, TEXT[], TEXT[], TEXT[], TEXT, TEXT, INT) FROM PUBLIC;
REVOKE ALL ON FUNCTION audit_change_request_list(TEXT, INT) FROM PUBLIC;
REVOKE ALL ON FUNCTION audit_change_request_lock(UUID) FROM PUBLIC;
REVOKE ALL ON FUNCTION audit_change_request_decide(UUID, TEXT, TEXT, TEXT) FROM PUBLIC;

-- The requests are audited like the registry: who asked, who decided, and when.
SELECT register_audit(current_schema(), 'audit_change_request');
