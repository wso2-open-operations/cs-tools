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
-- Ids may differ between environments, so the item is found by its name
-- (staff-only) and its questions by their names, which the CSM portal backend
-- also matches answers by. If there is not exactly one such item, nothing is
-- changed and a NOTICE says so.
--
-- max_length is above 36 because the portal checks the length before trimming
-- and the pattern after, so a pasted ID with a stray space still passes.
--
-- Safe to re-run.

DO $$
DECLARE
    item_ids UUID[];
    item_id UUID;
    uuid_pattern CONSTANT TEXT := '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$';
BEGIN
    SELECT array_agg(id) INTO item_ids
    FROM catalog_item
    WHERE name = 'Component Log Request' AND csm_only;

    IF coalesce(array_length(item_ids, 1), 0) <> 1 THEN
        RAISE NOTICE 'Expected one staff-only "Component Log Request" catalog item, found %; its form is not changed',
            coalesce(array_length(item_ids, 1), 0);
        RETURN;
    END IF;
    item_id := item_ids[1];

    UPDATE catalog_variable
    SET is_mandatory = FALSE, updated_on = now(), updated_by = 'system'
    WHERE catalog_item_id = item_id
      AND name IN ('pod_name', 'choreo_environment')
      AND is_mandatory IS DISTINCT FROM FALSE;

    UPDATE catalog_variable
    SET name = 'component_id', question_text = 'Component ID', max_length = 64,
        validation_name = 'uuid', validation_regex = uuid_pattern,
        validation_message = 'A UUID, as on the CRE case',
        updated_on = now(), updated_by = 'system'
    WHERE catalog_item_id = item_id
      AND name = 'component';

    INSERT INTO catalog_variable (created_on, updated_on, created_by, updated_by, catalog_item_id,
                                  name, question_text, type, "order", is_mandatory, is_active,
                                  read_only, hidden, max_length,
                                  validation_name, validation_regex, validation_message)
    SELECT now(), now(), 'system', 'system', item_id,
           'environment_id', 'Environment ID', 'Single Line Text', 850, FALSE, TRUE,
           FALSE, FALSE, 64,
           'uuid', uuid_pattern, 'A UUID, as on the CRE case'
    WHERE NOT EXISTS (SELECT 1 FROM catalog_variable
                      WHERE catalog_item_id = item_id AND name = 'environment_id');
END $$;
