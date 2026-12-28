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

-- An account made in the CSM portal has no Salesforce record. is_internal says so
-- directly, so its sf_id (and that of its projects) can stay NULL instead of
-- carrying a CSM_INTERNAL- marker. A project is internal when its account is.
-- One transaction, so a failure cannot leave rows cleared but not flagged.
BEGIN;

ALTER TABLE account ADD COLUMN IF NOT EXISTS is_internal BOOLEAN NOT NULL DEFAULT FALSE;

-- Rows created before this column: flag them by the old marker, then clear it.
UPDATE account SET is_internal = TRUE WHERE starts_with(COALESCE(sf_id, ''), 'CSM_INTERNAL-');
UPDATE project SET sf_id = NULL WHERE starts_with(COALESCE(sf_id, ''), 'CSM_INTERNAL-');
UPDATE account SET sf_id = NULL WHERE is_internal AND starts_with(COALESCE(sf_id, ''), 'CSM_INTERNAL-');

-- Internal account names are unique (ignoring case and surrounding spaces);
-- Salesforce accounts are left alone.
CREATE UNIQUE INDEX IF NOT EXISTS account_internal_name_uq
    ON account (lower(btrim(name))) WHERE is_internal AND deleted_on IS NULL;

COMMIT;
