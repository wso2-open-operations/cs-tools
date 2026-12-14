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

-- "Component Log Request" (migration 0312) can search by the Choreo component
-- ID and environment ID on a CRE case, so staff no longer have to look up a
-- pod first.
--
--   - "Component" becomes "Component ID", a UUID. The log pipeline matches it
--     against the pods' component_id label; a component name cannot be
--     searched.
--   - A new "Environment ID" question, a UUID, right after it.
--   - "Pod Name" and "Choreo Environment" are no longer mandatory. At least
--     one of Pod Name, Component ID or Namespace is still needed; the form
--     cannot express that, so the CSM portal backend checks it and leaves a
--     work note when none is given.
--
-- max_length is above 36 because the portal checks the length before trimming
-- and the pattern after, so a pasted ID with a stray space still passes.
--
-- Fixed ids, so the CSM portal backend knows the questions in every
-- environment. Safe to re-run.

UPDATE catalog_variable
SET is_mandatory = FALSE, updated_on = now(), updated_by = 'system'
WHERE id IN ('b7dcd5d4-2d62-4406-8dbd-1c7b4cd3bd78',  -- Pod Name
             '81f21d11-4ecd-43cb-ad44-256532137748')  -- Choreo Environment
  AND is_mandatory IS DISTINCT FROM FALSE;

UPDATE catalog_variable
SET name = 'component_id', question_text = 'Component ID', max_length = 64,
    validation_name = 'uuid',
    validation_regex = '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$',
    validation_message = 'A UUID, as on the CRE case',
    updated_on = now(), updated_by = 'system'
WHERE id = 'f8f732aa-42d6-4da6-8872-2f3bc5bd0217'
  AND name IS DISTINCT FROM 'component_id';

INSERT INTO catalog_variable (id, created_on, updated_on, created_by, updated_by, catalog_item_id,
                              name, question_text, type, "order", is_mandatory, is_active,
                              read_only, hidden, max_length,
                              validation_name, validation_regex, validation_message)
SELECT 'e16acd28-427e-4e4c-ac04-d4b6321a1767', now(), now(), 'system', 'system', '9d48f18f-0ae3-466b-b0ab-fdd14038864b',
       'environment_id', 'Environment ID', 'Single Line Text', 850, FALSE, TRUE,
       FALSE, FALSE, 64,
       'uuid', '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$', 'A UUID, as on the CRE case'
WHERE EXISTS (SELECT 1 FROM catalog_item WHERE id = '9d48f18f-0ae3-466b-b0ab-fdd14038864b')
ON CONFLICT (id) DO NOTHING;
