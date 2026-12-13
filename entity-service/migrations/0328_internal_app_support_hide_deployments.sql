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

-- Internal App Support projects are not shown deployments in the Customer Portal.
-- The flags are returned to the Customer Portal as project features, which hides
-- the screens; nothing on the write side checks them, so this is not access control.
UPDATE project_type
SET has_deployment_write_access = FALSE,
    has_deployment_read_access = FALSE
WHERE name = 'Internal App Support';
