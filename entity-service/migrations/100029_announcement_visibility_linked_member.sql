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

-- Announcement visibility: a customer sees an announcement only through a
-- membership they legitimately hold.
--
-- The policy (100019) matched project_contact.email to the viewer's address
-- directly, at any membership state. An address is not an identity: it can be
-- reused after the contact it belonged to changed it, or be carried by a
-- membership of someone else. So a person holding an address could see the
-- announcements of every project an earlier holder had a row in, whether or not
-- that row was still registered or linked to them.
--
-- The membership now has to be the one the other visibility paths accept (the
-- application builds app.viewer_project_ids from the same rule):
--   * the project is in app.viewer_project_ids (is_project_member), and
--   * the membership row is REGISTERED and carries the viewer's address, and
--   * its account_contact is linked (user_id) to an active user, a person
--     (EXTERNAL, or INTERNAL for staff scoped to their own memberships), whose
--     own email is the viewer's.
-- A membership with no linked user fails closed. Everything else is exactly as
-- 100019 stated it: staff (app.is_internal) see everything; security contacts
-- see general and security announcements; portal and lead users see general
-- ones, and security ones only in a project with no security contact; nobody
-- else sees any. No other policy is touched, and announcement_is_security() and
-- project_has_security_contact() are unchanged.
--
-- account_contact, "user" and project_contact have no row-level security, so
-- the policy can read them directly.
--
-- ALTER POLICY replaces the expression in place, so the table never has a
-- moment without a policy (which, under FORCE ROW LEVEL SECURITY, would hide
-- every row), and the file is safe to re-run. This is an RLS-only file: it runs
-- in the RLS phase, after the schema files (0339-0342 add account_contact.user_id).
ALTER POLICY announcement_visibility ON announcement
  USING (
    (SELECT current_setting('app.is_internal', true) = 'true')
    OR EXISTS (
      SELECT 1
      FROM work_item wi
      JOIN project_contact pc ON pc.project_id = wi.project_id
      JOIN project_contact_group pcg ON pcg.project_contact_id = pc.id
      JOIN project_group_role pgr ON pgr.project_group_id = pcg.project_group_id
      JOIN project_role pr ON pr.id = pgr.project_role_id
      WHERE wi.id = announcement.id
        AND is_project_member(wi.project_id)
        AND pc.state = 'REGISTERED'::project_contact_state_enum
        AND LOWER(pc.email) = LOWER(NULLIF(current_setting('app.viewer_email', true), ''))
        AND EXISTS (
          SELECT 1
          FROM account_contact lac
          JOIN "user" lu ON lu.id = lac.user_id
          WHERE lac.id = pc.account_contact_id
            AND lu.is_active IS NOT FALSE
            AND lu.user_type IN ('EXTERNAL'::user_type_enum, 'INTERNAL'::user_type_enum)
            AND LOWER(lu.email) = LOWER(NULLIF(current_setting('app.viewer_email', true), ''))
        )
        AND (
          pr.role = 'SECURITY_CONTACT'
          OR (
            pr.role IN ('PORTAL_USER', 'LEAD_USER')
            AND (
              NOT announcement_is_security(announcement.id, announcement.announcement_type)
              OR NOT project_has_security_contact(wi.project_id)
            )
          )
        )
    )
  );
