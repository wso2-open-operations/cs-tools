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

-- Hides an internal work item (work_item.is_internal, migration 0338) from
-- customers and from the customer portal.
--
-- 1. work_item_internal_hidden is RESTRICTIVE, like work_item_internal_only_types
--    (100030): it is ANDed with the permissive policies, for every command. An
--    internal row (is_internal IS TRUE; NULL is not internal) is visible only
--    to an internal session (app.is_internal) that did not come through the
--    customer portal's backend (app.via_customer_portal, set by the service
--    from SearchScope.ViaCustomerPortal). The portal shows
--    WSO2 staff the customer's view, so staff using it do not see the row either.
--    A session that never sets app.via_customer_portal (csm-sync-service, jobs,
--    migrations) is not a customer-portal one.
--
--    The children of work_item (comment, work_item_activity, case_attachment,
--    work_item_attachment, work_item_watcher, time_card, ...) find their project
--    through "SELECT project_id FROM work_item", which is filtered by this policy
--    too, so a customer sees none of an internal work item's rows.
--
-- 2. next_wso2_id (0290) checks a candidate id against every work item: it
--    marks the session internal for its two work_item reads, so a customer does
--    not miss ids it cannot see. A customer-portal session would still miss the
--    internal ones and could be handed an id already taken, so the function now
--    also clears app.via_customer_portal for those reads and puts both settings
--    back. Otherwise unchanged from 0290.
--
-- Deploy order: 0338 first. Applying this before the service that sets
-- app.via_customer_portal leaves internal rows visible to staff in the customer
-- portal until it is deployed; customers are hidden either way.
BEGIN;

SET LOCAL lock_timeout = '5s';

DROP POLICY IF EXISTS work_item_internal_hidden ON work_item;
CREATE POLICY work_item_internal_hidden ON work_item
  AS RESTRICTIVE
  FOR ALL
  USING (
    is_internal IS NOT TRUE
    OR ((SELECT current_setting('app.is_internal', true) = 'true')
        AND (SELECT COALESCE(current_setting('app.via_customer_portal', true), '') <> 'true'))
  )
  WITH CHECK (
    is_internal IS NOT TRUE
    OR ((SELECT current_setting('app.is_internal', true) = 'true')
        AND (SELECT COALESCE(current_setting('app.via_customer_portal', true), '') <> 'true'))
  );

CREATE OR REPLACE FUNCTION next_wso2_id(p_project_id UUID)
RETURNS TEXT AS $$
DECLARE
    -- Upper bound on candidates tried in one call: a bug must not spin
    -- forever. The first collision jumps the counter to the highest existing
    -- suffix, so a stale counter normally costs one extra probe, not one per
    -- existing id.
    c_max_attempts CONSTANT INTEGER := 100000;
    v_project_key  TEXT;
    v_start        INTEGER;
    v_counter      INTEGER;
    v_prefix       TEXT;
    v_highest      INTEGER;
    v_attempts     INTEGER := 0;
    v_jumped       BOOLEAN := FALSE;
    v_prev         TEXT;
    v_prev_portal  TEXT;
BEGIN
    UPDATE project
    SET wso2_id_counter = wso2_id_counter + 1
    WHERE id = p_project_id
    RETURNING key, wso2_id_counter INTO v_project_key, v_counter;

    IF v_project_key IS NULL THEN
        RAISE EXCEPTION 'next_wso2_id: no project with id %', p_project_id;
    END IF;

    v_start  := v_counter;
    v_prefix := v_project_key || '-';

    -- Elevate only for the work_item reads below; restored on every exit.
    v_prev        := current_setting('app.is_internal', true);
    v_prev_portal := current_setting('app.via_customer_portal', true);
    PERFORM set_config('app.is_internal', 'true', true);
    PERFORM set_config('app.via_customer_portal', '', true);

    WHILE EXISTS (SELECT 1 FROM work_item WHERE wso2_id = v_prefix || v_counter::TEXT) LOOP
        v_attempts := v_attempts + 1;
        IF v_attempts > c_max_attempts THEN
            PERFORM set_config('app.is_internal', COALESCE(v_prev, ''), true);
            PERFORM set_config('app.via_customer_portal', COALESCE(v_prev_portal, ''), true);
            RAISE EXCEPTION 'next_wso2_id: no free wso2_id for project % after % attempts (counter %, key %)',
                p_project_id, c_max_attempts, v_counter, v_project_key;
        END IF;

        IF NOT v_jumped THEN
            v_jumped := TRUE;
            -- Highest N among ids exactly "<key>-N": the key as a literal
            -- prefix (no pattern matching, so keys with dashes or other
            -- characters are safe), the rest 1-9 plain digits, compared as
            -- integers (10 beats 9). "<key>-PORTAL-3" and ids of a longer
            -- key never match. Nine digits always fit INTEGER. Never moves
            -- the counter down.
            SELECT max(substr(wso2_id, length(v_prefix) + 1)::INTEGER) INTO v_highest
            FROM work_item
            WHERE left(wso2_id, length(v_prefix)) = v_prefix
              AND substr(wso2_id, length(v_prefix) + 1) ~ '^[0-9]{1,9}$';
            v_counter := GREATEST(v_counter, COALESCE(v_highest, v_counter));
        END IF;

        v_counter := v_counter + 1;
    END LOOP;

    PERFORM set_config('app.is_internal', COALESCE(v_prev, ''), true);
    PERFORM set_config('app.via_customer_portal', COALESCE(v_prev_portal, ''), true);

    IF v_counter <> v_start THEN
        UPDATE project SET wso2_id_counter = v_counter WHERE id = p_project_id;
    END IF;

    RETURN v_prefix || v_counter::TEXT;
END;
$$ LANGUAGE plpgsql;

COMMIT;
