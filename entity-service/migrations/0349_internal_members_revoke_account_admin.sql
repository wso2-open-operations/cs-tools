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

-- Admin on an internal project is that project's Admin group only. Adding an
-- admin to one used to grant the account-level customer_admin role, which has no
-- project column and so made the person an admin of every project. Take it back
-- from people with a membership on an internal project and no other basis for the
-- role: no live ADMIN membership on a Salesforce-backed project, and no contact
-- linked to Salesforce (its isCsAdmin flag is not stored here, so any such contact
-- may carry it and is left alone). Safe to re-run.
DELETE FROM user_role ur
USING role r
WHERE ur.role_id = r.id
  AND r.name IN ('customer_admin', 'partner_admin')
  AND EXISTS (
    SELECT 1
    FROM account_contact ac
    JOIN project_contact pc ON pc.account_contact_id = ac.id
    JOIN project p ON p.id = pc.project_id
    JOIN account a ON a.id = p.account_id
    WHERE ac.user_id = ur.user_id
      AND a.is_internal
      AND NULLIF(BTRIM(p.sf_id), '') IS NULL
      AND NULLIF(BTRIM(a.sf_id), '') IS NULL)
  AND NOT EXISTS (
    SELECT 1
    FROM account_contact ac
    WHERE ac.user_id = ur.user_id
      AND NULLIF(BTRIM(ac.sf_id), '') IS NOT NULL)
  AND NOT EXISTS (
    SELECT 1
    FROM account_contact ac
    JOIN project_contact pc ON pc.account_contact_id = ac.id
    JOIN project_contact_group pcg ON pcg.project_contact_id = pc.id
    JOIN project_group_role pgr ON pgr.project_group_id = pcg.project_group_id
    JOIN project_role pr ON pr.id = pgr.project_role_id
    JOIN project p ON p.id = pc.project_id
    LEFT JOIN account a ON a.id = p.account_id
    WHERE ac.user_id = ur.user_id
      AND pr.role = 'ADMIN'::project_role_enum
      AND (pc.state IS NULL OR pc.state <> 'DEACTIVATED'::project_contact_state_enum)
      AND NOT (COALESCE(a.is_internal, FALSE)
               AND NULLIF(BTRIM(p.sf_id), '') IS NULL
               AND NULLIF(BTRIM(a.sf_id), '') IS NULL));
