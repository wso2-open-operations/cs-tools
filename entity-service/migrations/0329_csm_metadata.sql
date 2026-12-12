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

-- Small named settings that an admin can change without a deploy, kept in the
-- database rather than in environment variables.
CREATE TABLE IF NOT EXISTS csm_metadata (
    key        VARCHAR(100) PRIMARY KEY,
    value      TEXT NOT NULL,
    created_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_by VARCHAR(255) NOT NULL DEFAULT 'migration',
    updated_by VARCHAR(255) NOT NULL DEFAULT 'migration'
);

-- Email domains whose people can be invited to an Internal App Support project
-- (comma-separated, lower case).
INSERT INTO csm_metadata (key, value)
VALUES ('internal_invitation_allowed_domains', 'wso2.com,choreolabs.com')
ON CONFLICT (key) DO NOTHING;

-- Audited like the other tables an admin can change (updates and deletes).
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'csm_metadata') THEN
        PERFORM register_audit(current_schema(), 'csm_metadata', NULL, '{}', '{}');
    END IF;
END $$;
