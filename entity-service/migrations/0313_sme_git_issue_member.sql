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

-- The members of the product SME teams of the P0 Git issue calls (0311): the
-- people who may be made a team's SME lead. A lead is always a member, and
-- the database holds that: a lead row references its member row, so a lead
-- without a member can't be written, and a member who is a lead can't be
-- removed, even when the two writes race.
--
-- A table of its own, not team_member: that table is read for rotas,
-- timesheets, change approvals, escalations and profiles, and none of those
-- should see a product SME put on one of these teams.
--
-- Re-runnable: the table and its index are created only once, every existing
-- lead is made a member of their team when not one yet (so 0311's leads stay
-- valid) before the lead-to-member key is added (once), and the audit
-- registration is added only when missing. One transaction with a short lock
-- timeout.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS sme_git_issue_member (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id     UUID NOT NULL REFERENCES team(id) ON DELETE CASCADE,
    user_id     UUID NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    created_on  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by  VARCHAR(255) NOT NULL,
    updated_on  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by  VARCHAR(255) NOT NULL,
    CONSTRAINT uq_sme_git_issue_member_team_user UNIQUE (team_id, user_id)
);

INSERT INTO sme_git_issue_member (team_id, user_id, created_by, updated_by)
SELECT l.team_id, l.user_id, 'migration', 'migration'
FROM sme_git_issue_lead l
WHERE NOT EXISTS (SELECT 1 FROM sme_git_issue_member m WHERE m.team_id = l.team_id AND m.user_id = l.user_id);

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_sme_git_issue_lead_member') THEN
        ALTER TABLE sme_git_issue_lead
            ADD CONSTRAINT fk_sme_git_issue_lead_member FOREIGN KEY (team_id, user_id)
            REFERENCES sme_git_issue_member (team_id, user_id);
    END IF;
END $$;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'sme_git_issue_member') THEN
        PERFORM register_audit(current_schema(), 'sme_git_issue_member', NULL, '{}', '{}');
    END IF;
END $$;

COMMIT;
