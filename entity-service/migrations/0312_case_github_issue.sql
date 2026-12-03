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

-- The Git issues filed from a case (the case page's "Create GitHub issue"),
-- recorded by the CSM portal backend once the issue exists, so a P0 one can
-- call the SME leads of the team that owns its repository (0311). One row per
-- issue; recording the same issue again changes nothing.
--
-- Additive and re-runnable. One transaction with a short lock timeout.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS case_github_issue (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    case_id       UUID NOT NULL REFERENCES work_item(id) ON DELETE CASCADE,
    repository    VARCHAR(255) NOT NULL,
    issue_number  INTEGER      NOT NULL,
    issue_url     TEXT         NOT NULL,
    -- The dialog's type label (Type/Patch, Type/Feature, ...), and the
    -- priority as P0-P3; either may be absent.
    issue_type    VARCHAR(64),
    priority      VARCHAR(8),
    product_name  VARCHAR(255),
    opened_by     VARCHAR(255) NOT NULL,
    opened_on     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_on    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by    VARCHAR(255) NOT NULL,
    CONSTRAINT case_github_issue_repository_format CHECK (repository ~ '^[^/\s]+/[^/\s]+$'),
    CONSTRAINT case_github_issue_number_positive CHECK (issue_number > 0),
    CONSTRAINT case_github_issue_priority CHECK (priority IS NULL OR priority IN ('P0', 'P1', 'P2', 'P3'))
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_case_github_issue_repo_number
    ON case_github_issue (lower(repository), issue_number);
CREATE INDEX IF NOT EXISTS idx_case_github_issue_case_id
    ON case_github_issue (case_id);

-- Audited like the 0311 tables (updates and deletes).
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'case_github_issue') THEN
        PERFORM register_audit(current_schema(), 'case_github_issue', NULL, '{}', '{}');
    END IF;
END $$;

COMMIT;
