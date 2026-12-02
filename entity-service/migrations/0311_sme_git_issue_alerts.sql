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

-- SME call alerts for P0 Git issues opened from CRE cases: the three product
-- SME teams, the internal repository each one owns, the SME leads who are
-- called (each for all of the team's products or only some), and the one row
-- of settings (on/off, channel, timing).
--
-- The teams are typed sme-integration, sme-apim and sme-iam. They belong to
-- the CRE case flow, not to the SRE -> SME incident page: they have no rota
-- and are not paged from one. The reads that list SME teams by `type LIKE
-- 'sme%'` without needing a rota (the Alert Settings route and room options,
-- the paging readiness check) leave out every team that has a row in
-- sme_git_issue_team, so these never show there or count as readiness gaps.
-- The roster and catalogue need a rota or turns, so they never list them.
--
-- Re-runnable, as 0235: a team is added only when no team holds its key
-- (compared without case); a key already held by a team of another type is
-- left alone and named in a NOTICE, and that team is not mapped to a
-- repository. One transaction with a short lock timeout.
BEGIN;
SET LOCAL lock_timeout = '5s';

INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
SELECT gen_random_uuid(), NOW(), NOW(), 'migration', 'migration', v.name, v.key, v.type
FROM (VALUES
    ('Integration',                  'integration',    'sme-integration'),
    ('API Management',               'api-management', 'sme-apim'),
    ('Identity & Access Management', 'iam',            'sme-iam')
) AS v(name, key, type)
WHERE NOT EXISTS (SELECT 1 FROM team t WHERE lower(t.key) = v.key);

DO $$
DECLARE
    clash RECORD;
BEGIN
    FOR clash IN
        SELECT t.key, t.type
        FROM team t
        WHERE lower(t.key) IN ('integration', 'api-management', 'iam')
          AND lower(COALESCE(t.type, '')) NOT IN ('sme-integration', 'sme-apim', 'sme-iam')
    LOOP
        RAISE NOTICE 'team key % is held by a team of type %; it is not used for SME Git issue alerts', clash.key, clash.type;
    END LOOP;
END $$;

-- The repository a team owns: a P0 Git issue filed in it calls that team's
-- SME leads. One team per repository.
CREATE TABLE IF NOT EXISTS sme_git_issue_team (
    team_id     UUID PRIMARY KEY REFERENCES team(id) ON DELETE CASCADE,
    repository  VARCHAR(255) NOT NULL,
    created_on  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by  VARCHAR(255) NOT NULL,
    updated_on  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by  VARCHAR(255) NOT NULL,
    CONSTRAINT sme_git_issue_team_repository_format CHECK (repository ~ '^[^/\s]+/[^/\s]+$')
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sme_git_issue_team_repository
    ON sme_git_issue_team (lower(repository));

INSERT INTO sme_git_issue_team (team_id, repository, created_by, updated_by)
SELECT t.id, v.repository, 'migration', 'migration'
FROM (VALUES
    ('integration',    'sme-integration', 'wso2-enterprise/wso2-integration-internal'),
    ('api-management', 'sme-apim',        'wso2-enterprise/wso2-apim-internal'),
    ('iam',            'sme-iam',         'wso2-enterprise/wso2-iam-internal')
) AS v(key, type, repository)
JOIN team t ON lower(t.key) = v.key AND lower(t.type) = v.type
WHERE NOT EXISTS (SELECT 1 FROM sme_git_issue_team m WHERE m.team_id = t.id)
  AND NOT EXISTS (SELECT 1 FROM sme_git_issue_team m WHERE lower(m.repository) = lower(v.repository));

-- An SME lead of a team. products empty = all of the team's products; else
-- the product names (product_repo_mapping.product_name) they are called for.
CREATE TABLE IF NOT EXISTS sme_git_issue_lead (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id     UUID NOT NULL REFERENCES team(id) ON DELETE CASCADE,
    user_id     UUID NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    products    TEXT[] NOT NULL DEFAULT '{}',
    created_on  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by  VARCHAR(255) NOT NULL,
    updated_on  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by  VARCHAR(255) NOT NULL,
    CONSTRAINT uq_sme_git_issue_lead_team_user UNIQUE (team_id, user_id)
);

-- One row: whether these calls are made, how, and when. The rule that only
-- P0 issues call, and what stops the calls, are not settings.
CREATE TABLE IF NOT EXISTS sme_git_issue_setting (
    id                    SMALLINT PRIMARY KEY DEFAULT 1,
    enabled               BOOLEAN      NOT NULL DEFAULT FALSE,
    channel               VARCHAR(8)   NOT NULL DEFAULT 'log',
    initial_wait_minutes  INTEGER      NOT NULL DEFAULT 10,
    interval_minutes      INTEGER      NOT NULL DEFAULT 10,
    rounds                INTEGER      NOT NULL DEFAULT 3,
    updated_on            TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by            VARCHAR(255) NOT NULL,
    CONSTRAINT sme_git_issue_setting_one_row CHECK (id = 1),
    CONSTRAINT sme_git_issue_setting_channel CHECK (channel IN ('call', 'both', 'log')),
    CONSTRAINT sme_git_issue_setting_initial_wait CHECK (initial_wait_minutes BETWEEN 0 AND 60),
    CONSTRAINT sme_git_issue_setting_interval CHECK (interval_minutes BETWEEN 1 AND 30),
    CONSTRAINT sme_git_issue_setting_rounds CHECK (rounds BETWEEN 1 AND 10)
);
INSERT INTO sme_git_issue_setting (id, updated_by) VALUES (1, 'migration')
ON CONFLICT (id) DO NOTHING;

-- Who is called and how is worth a history: audit the three tables (updates
-- and deletes, as 0302 does for team). Registered only when not registered
-- yet, so a registration changed by hand is kept.
DO $$
DECLARE
    t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY['sme_git_issue_team', 'sme_git_issue_lead', 'sme_git_issue_setting'] LOOP
        IF NOT EXISTS (SELECT 1 FROM audit_config
                        WHERE schema_name = current_schema() AND table_name = t) THEN
            PERFORM register_audit(current_schema(), t, NULL, '{}', '{}');
        END IF;
    END LOOP;
END $$;

COMMIT;
