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

-- Hides the cases whose issue type is security or compliance from a CSM portal
-- user who may not see them, unless they own the case's account.
--
-- The CSM portal backend sends x-hide-security-cases for such a user, and the
-- service turns it into app.hide_security_cases (SearchScope.HideSecurityCases).
-- Only that session setting hides anything: every other caller, the customer
-- portal, the jobs and the ServiceNow sync included, never sets it and sees what
-- it saw before.
--
-- A hidden user who is named in an owner column of the case's account (customer
-- success manager, technical owner, secondary technical owner, account manager,
-- renewal account manager; an active INTERNAL user matched by email) still sees
-- that account's security and compliance cases (viewer_owns_project below).
--
-- 1. work_item.is_security_compliance copies "case".issue_type = SECURITY_OR_COMPLIANCE
--    onto the work item, so work_item's policy needs no lookup into "case" (which
--    has a policy of its own, and would hide the very row being looked up). Only
--    TRUE means security or compliance; read it with IS TRUE / IS NOT TRUE. The
--    column is nullable with no default, a catalog-only change. A trigger on "case"
--    keeps it true to issue_type (insert, and any change of issue type); the
--    backfill below covers the existing rows.
--
-- 2. work_item_security_compliance_hidden and case_security_compliance_hidden are
--    RESTRICTIVE: ANDed with the permissive policies, for every command. Each lets
--    the row through for an owner of its project.
--
-- 3. The tables that hang off a work item get a restrictive policy of their own
--    (the list in the DO block below). Their permissive policies let an internal
--    session through before they ever look at work_item, so without this a hidden
--    caller would still read a hidden case's comments, attachments and activity.
--    The row is visible only when its work item is: the lookup in work_item goes
--    through the policy in 2, so a hidden case's work item is not found. Tables
--    with no row-level security of their own (sla, work_item_feedback, ...) are
--    left alone; they are reached through the case, which is hidden.
--
-- work_item is audited (0296), so setting the flag writes an audit row for each
-- security or compliance case: one from the backfill, and one beside the create
-- or issue type change that the trigger follows.
--
-- A hidden caller who does not own the project cannot create a security or
-- compliance case, or change a case's issue type to it: the trigger's update is
-- refused by the policy.
--
-- Safe to re-run.
BEGIN;

SET LOCAL lock_timeout = '5s';

ALTER TABLE work_item ADD COLUMN IF NOT EXISTS is_security_compliance BOOLEAN;

CREATE OR REPLACE FUNCTION trg_work_item_security_compliance()
RETURNS TRIGGER AS $$
DECLARE
    v_hidden BOOLEAN := NEW.issue_type = 'SECURITY_OR_COMPLIANCE';
BEGIN
    -- The flag is only ever true or unset, so a case that is not security or
    -- compliance has nothing to write on insert.
    IF TG_OP = 'INSERT' AND v_hidden IS NOT TRUE THEN
        RETURN NULL;
    END IF;
    UPDATE work_item
    SET is_security_compliance = v_hidden IS TRUE
    WHERE id = NEW.id
      AND (is_security_compliance IS TRUE) <> (v_hidden IS TRUE);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS case_security_compliance_flag ON "case";
CREATE TRIGGER case_security_compliance_flag
    AFTER INSERT OR UPDATE OF issue_type ON "case"
    FOR EACH ROW EXECUTE FUNCTION trg_work_item_security_compliance();

-- Backfill. work_item and "case" are row-level-secured with FORCE: a migrating
-- role that owns them without BYPASSRLS would see no rows, so the session is
-- flagged internal for the update and cleared again afterwards, as 0376 does.
-- (Session-level, not LOCAL, as there.)
SELECT set_config('app.is_internal', 'true', false);

UPDATE work_item wi
SET is_security_compliance = TRUE
FROM "case" c
WHERE c.id = wi.id
  AND c.issue_type = 'SECURITY_OR_COMPLIANCE'
  AND wi.is_security_compliance IS NOT TRUE;

SELECT set_config('app.is_internal', '', false);

-- True when the session's viewer (app.viewer_email) is an account owner of the
-- project. Read through the session's own row-level security, which an internal
-- CSM portal session passes on these tables.
CREATE OR REPLACE FUNCTION viewer_owns_project(p_project_id UUID)
RETURNS BOOLEAN AS $$
    SELECT EXISTS (
        SELECT 1
        FROM project p
        JOIN account a ON a.id = p.account_id
        JOIN "user" u ON u.id IN (a.customer_success_manager_id, a.technical_owner_id,
                                  a.secondary_technical_owner_id, a.account_manager_id,
                                  a.renewal_account_manager_id)
        WHERE p.id = p_project_id
          AND p.is_active IS DISTINCT FROM FALSE
          AND a.deleted_on IS NULL
          AND u.user_type::TEXT = 'INTERNAL'
          AND u.is_active IS DISTINCT FROM FALSE
          AND LOWER(u.email) = LOWER(NULLIF(current_setting('app.viewer_email', true), ''))
    );
$$ LANGUAGE sql STABLE;

DROP POLICY IF EXISTS work_item_security_compliance_hidden ON work_item;
CREATE POLICY work_item_security_compliance_hidden ON work_item
  AS RESTRICTIVE
  FOR ALL
  USING (
    is_security_compliance IS NOT TRUE
    OR (SELECT COALESCE(current_setting('app.hide_security_cases', true), '') <> 'true')
    OR viewer_owns_project(project_id)
  )
  WITH CHECK (
    is_security_compliance IS NOT TRUE
    OR (SELECT COALESCE(current_setting('app.hide_security_cases', true), '') <> 'true')
    OR viewer_owns_project(project_id)
  );

DROP POLICY IF EXISTS case_security_compliance_hidden ON "case";
CREATE POLICY case_security_compliance_hidden ON "case"
  AS RESTRICTIVE
  FOR ALL
  USING (
    issue_type IS DISTINCT FROM 'SECURITY_OR_COMPLIANCE'
    OR (SELECT COALESCE(current_setting('app.hide_security_cases', true), '') <> 'true')
    OR viewer_owns_project((SELECT wi.project_id FROM work_item wi WHERE wi.id = "case".id))
  )
  WITH CHECK (
    issue_type IS DISTINCT FROM 'SECURITY_OR_COMPLIANCE'
    OR (SELECT COALESCE(current_setting('app.hide_security_cases', true), '') <> 'true')
    OR viewer_owns_project((SELECT wi.project_id FROM work_item wi WHERE wi.id = "case".id))
  );

-- Tables that hold a work item id and already have row-level security:
-- (table, column, parent table). The row is also kept when the column is NULL
-- (time_card.case_id is optional). Skipped where the table does not exist.
DO $$
DECLARE
    r RECORD;
BEGIN
    FOR r IN SELECT * FROM (VALUES
        ('case_attachment',        'case_id',      'work_item'),
        ('case_escalation',        'work_item_id', 'work_item'),
        ('comment',                'work_item_id', 'work_item'),
        ('comment_attachment',     'work_item_id', 'work_item'),
        ('comment_edit_history',   'comment_id',   'comment'),
        ('customer_call',          'work_item_id', 'work_item'),
        ('github_command',         'work_item_id', 'work_item'),
        ('github_issue_link',      'work_item_id', 'work_item'),
        ('pending_verification',   'work_item_id', 'work_item'),
        ('time_card',              'case_id',      'work_item'),
        ('work_item_activity',     'work_item_id', 'work_item'),
        ('work_item_attachment',   'work_item_id', 'work_item'),
        ('work_item_link',         'from_id',      'work_item'),
        ('work_item_link',         'to_id',        'work_item'),
        ('work_item_status_event', 'work_item_id', 'work_item'),
        ('work_item_tag',          'work_item_id', 'work_item'),
        ('work_item_watcher',      'work_item_id', 'work_item')
    ) AS t(tbl, col, parent)
    LOOP
        CONTINUE WHEN to_regclass(r.tbl) IS NULL;
        EXECUTE format('DROP POLICY IF EXISTS %I ON %I', r.tbl || '_' || r.col || '_security_compliance_hidden', r.tbl);
        EXECUTE format(
            'CREATE POLICY %I ON %I AS RESTRICTIVE FOR ALL USING ('
            '(SELECT COALESCE(current_setting(''app.hide_security_cases'', true), '''') <> ''true'') '
            'OR %I.%I IS NULL '
            'OR EXISTS (SELECT 1 FROM %I p WHERE p.id = %I.%I))',
            r.tbl || '_' || r.col || '_security_compliance_hidden', r.tbl, r.tbl, r.col, r.parent, r.tbl, r.col);
    END LOOP;
END $$;

COMMIT;
