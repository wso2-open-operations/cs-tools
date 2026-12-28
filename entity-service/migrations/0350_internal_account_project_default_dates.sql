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

-- A new internal account is activated, and its project started, on the day it is
-- created. Give the ones made before that the same dates. Safe to re-run: only
-- empty dates are filled.
BEGIN;

UPDATE account SET activation_date = created_on::date
WHERE is_internal AND activation_date IS NULL;

UPDATE project p SET start_date = p.created_on::date
FROM account a
WHERE a.id = p.account_id AND a.is_internal AND p.start_date IS NULL;

COMMIT;
