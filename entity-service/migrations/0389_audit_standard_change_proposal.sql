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

-- Audit standard_change_proposal (a work item type, see 0297).
--
-- 0297 lists it, but the table is created by 0357_standard_change_template,
-- which runs after 0297 on a database built from these files, so
-- 0297 skipped it with a notice. This registers it once the table exists.
-- Same rule as 0297: only when the table has no audit_config row yet, so a
-- registration made by hand, or one an admin turned off, is left alone. A
-- database that already audits it (built when the table was created earlier)
-- is unchanged.
DO $$
BEGIN
    IF to_regclass(format('%I.standard_change_proposal', current_schema())) IS NULL THEN
        RAISE NOTICE 'audit: standard_change_proposal does not exist in schema %, not registered', current_schema();
    ELSIF NOT EXISTS (SELECT 1 FROM audit_config
                       WHERE schema_name = current_schema() AND table_name = 'standard_change_proposal') THEN
        PERFORM register_audit(current_schema(), 'standard_change_proposal', NULL, '{}', '{}');
    END IF;
END $$;
