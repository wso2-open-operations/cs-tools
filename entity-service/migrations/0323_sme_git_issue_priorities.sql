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

-- Which Git issue priorities call the SME roster (0311's settings row). P0
-- always does; P1, P2 and P3 only when switched on in the Alert Settings SME
-- tab. The default, '{P0}', keeps every existing deployment calling P0 only.
-- The column holds the switched-on set itself, so the check keeps it to P0
-- to P3 and always with P0. Safe to re-run.

BEGIN;
SET LOCAL lock_timeout = '5s';

ALTER TABLE sme_git_issue_setting
    ADD COLUMN IF NOT EXISTS priorities TEXT[] NOT NULL DEFAULT '{P0}';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conname = 'sme_git_issue_setting_priorities'
           AND conrelid = 'sme_git_issue_setting'::regclass
    ) THEN
        ALTER TABLE sme_git_issue_setting
            ADD CONSTRAINT sme_git_issue_setting_priorities
            CHECK (priorities <@ ARRAY['P0', 'P1', 'P2', 'P3']::TEXT[] AND 'P0' = ANY (priorities));
    END IF;
END $$;

COMMIT;
