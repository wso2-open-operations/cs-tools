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
-- from people whose every membership is on an internal project (so no Salesforce
-- membership can be the source of the role). Safe to re-run.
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
    JOIN project_contact pc ON pc.account_contact_id = ac.id
    JOIN project p ON p.id = pc.project_id
    JOIN account a ON a.id = p.account_id
    WHERE ac.user_id = ur.user_id
      AND NOT (a.is_internal
               AND NULLIF(BTRIM(p.sf_id), '') IS NULL
               AND NULLIF(BTRIM(a.sf_id), '') IS NULL));
