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

-- The project type given to every project an admin creates in the CSM portal
-- (POST /accounts/{id}/projects). Added by name, like the other types, so an
-- environment that already has it is left as it is. Only deployments are
-- switched on: the other features stay off until they are wanted for these
-- projects. S-values are the usual set so a case can still be raised.
INSERT INTO project_type (id, created_on, updated_on, created_by, updated_by, name, description, is_active,
                          has_deployment_write_access, has_deployment_read_access, accepted_severity_values)
VALUES (gen_random_uuid(), now(), now(), 'migration', 'migration', 'Internal App Support',
        'Support for an internal application; has no Salesforce record', TRUE,
        TRUE, TRUE, ARRAY['S1', 'S2', 'S3', 'S4', 'S0']::case_severity_enum[])
ON CONFLICT (name) DO NOTHING;
