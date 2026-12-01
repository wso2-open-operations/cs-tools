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

-- The INTERNAL rota family (enum value added by 0311): one rota, one team and
-- a Day / Night escalation window pair per GitHub repository that a case's
-- issue can be filed in (the repositories of product_repo_mapping). The team
-- is seeded with no members: a CSM admin or the internal rota admin adds
-- them on the Team Schedule's Rota Access tab, and marks L1 / L2 / L3 on the
-- roster once the team rosters. Until then the page falls back to the
-- member list.
--
-- THE TEAM KEY IS THE REPOSITORY'S NAME. csm-notification-service routes a
-- filed issue's call by "owner/repo" -> the team whose key is "repo", with
-- nothing to configure, so a key here must match the repository exactly
-- (lower case). A product filed in a repository with no team here pages
-- nobody and says so on the case.
--
-- Same shape as 0200 / 0217 / 0235 for the SME rotas; re-running is a no-op
-- (every insert is ON CONFLICT DO NOTHING or guarded).
BEGIN;
SET LOCAL lock_timeout = '5s';

-- ── Who may edit any internal rota ────────────────────────────────────────
INSERT INTO role (id, created_on, updated_on, created_by, updated_by, name, description)
VALUES (gen_random_uuid(), now(), now(), 'migration', 'migration',
        'internal_rota_admin', 'May edit the rota of any product-internal team, not only their own')
ON CONFLICT (name) DO NOTHING;

-- The rota-admin grant audit (0225) filters on the role names: include the new one.
CREATE OR REPLACE FUNCTION team_schedule_audit_rota_admin_role() RETURNS TRIGGER AS $$
DECLARE
    v_row user_role;
BEGIN
    IF TG_OP = 'DELETE' THEN
        v_row := OLD;
    ELSE
        v_row := NEW;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM role r
                    WHERE r.id = v_row.role_id
                      AND r.name IN ('cre_rota_admin', 'sre_rota_admin', 'sme_rota_admin', 'internal_rota_admin')) THEN
        RETURN NULL;
    END IF;

    INSERT INTO team_schedule_audit (table_name, row_id, action, actor, old_row, new_row)
    VALUES (
        TG_TABLE_NAME,
        v_row.id,
        TG_OP,
        COALESCE(NULLIF(current_setting('app.actor', true), ''), v_row.updated_by, v_row.created_by),
        CASE WHEN TG_OP = 'DELETE' THEN to_jsonb(OLD) END,
        CASE WHEN TG_OP = 'INSERT' THEN to_jsonb(NEW) END);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

-- ── A zoned window may now be INTERNAL too ────────────────────────────────
DO $$
DECLARE c record;
BEGIN
    FOR c IN SELECT conname FROM pg_constraint
              WHERE conrelid = 'team_schedule_shift'::regclass AND contype = 'c'
                AND pg_get_constraintdef(oid) LIKE '%zone_id IS NULL%'
                AND pg_get_constraintdef(oid) LIKE '%family%'
    LOOP
        EXECUTE format('ALTER TABLE team_schedule_shift DROP CONSTRAINT %I', c.conname);
    END LOOP;
END $$;
ALTER TABLE team_schedule_shift
    ADD CONSTRAINT team_schedule_shift_zone_family_check
    CHECK (zone_id IS NULL OR family IN ('SRE', 'SME', 'INTERNAL'));

-- ── Rotas ─────────────────────────────────────────────────────────────────
INSERT INTO team_schedule_rota (code, label, family, team_type, rotates, escalation_minutes, source_sheet, sort_order, created_by, updated_by)
VALUES
    ('INT_APIM',     'API Manager (internal)',             'INTERNAL', 'internal-apim',          'DAILY', 5, NULL, 110, 'migration', 'migration'),
    ('INT_IAM',      'Identity (internal)',                'INTERNAL', 'internal-iam',           'DAILY', 5, NULL, 120, 'migration', 'migration'),
    ('INT_INTEG',    'Integration (internal)',             'INTERNAL', 'internal-integration',   'DAILY', 5, NULL, 130, 'migration', 'migration'),
    ('INT_CHOREO',   'Choreo (internal)',                  'INTERNAL', 'internal-choreo',        'DAILY', 5, NULL, 140, 'migration', 'migration'),
    ('INT_SOLN',     'Solutions (internal)',               'INTERNAL', 'internal-solutions',     'DAILY', 5, NULL, 150, 'migration', 'migration'),
    ('INT_AGENTMGR', 'Agent Manager (internal)',           'INTERNAL', 'internal-agent-manager', 'DAILY', 5, NULL, 160, 'migration', 'migration'),
    ('INT_CSP',      'Customer Service Portal (internal)', 'INTERNAL', 'internal-csp',           'DAILY', 5, NULL, 170, 'migration', 'migration')
ON CONFLICT (code) DO NOTHING;

-- ── Zones: a Day and a Night per rota, each its own weekend zone ──────────
INSERT INTO team_schedule_zone (code, label, sort_order, rota_id, created_by, updated_by)
SELECT v.code, v.label, v.sort_order, r.id, 'migration', 'migration'
FROM (VALUES
    ('APIM_D', 'API Manager (internal) · Day',             111, 'INT_APIM'),
    ('APIM_N', 'API Manager (internal) · Night',           112, 'INT_APIM'),
    ('IAM_D',  'Identity (internal) · Day',                121, 'INT_IAM'),
    ('IAM_N',  'Identity (internal) · Night',              122, 'INT_IAM'),
    ('INTG_D', 'Integration (internal) · Day',             131, 'INT_INTEG'),
    ('INTG_N', 'Integration (internal) · Night',           132, 'INT_INTEG'),
    ('CHO_D',  'Choreo (internal) · Day',                  141, 'INT_CHOREO'),
    ('CHO_N',  'Choreo (internal) · Night',                142, 'INT_CHOREO'),
    ('SOLN_D', 'Solutions (internal) · Day',               151, 'INT_SOLN'),
    ('SOLN_N', 'Solutions (internal) · Night',             152, 'INT_SOLN'),
    ('AGM_D',  'Agent Manager (internal) · Day',           161, 'INT_AGENTMGR'),
    ('AGM_N',  'Agent Manager (internal) · Night',         162, 'INT_AGENTMGR'),
    ('CSP_D',  'Customer Service Portal (internal) · Day',   171, 'INT_CSP'),
    ('CSP_N',  'Customer Service Portal (internal) · Night', 172, 'INT_CSP')
) AS v(code, label, sort_order, rota_code)
JOIN team_schedule_rota r ON r.code = v.rota_code
ON CONFLICT (code) DO NOTHING;

UPDATE team_schedule_zone SET weekend_zone_id = id, updated_on = NOW()
 WHERE code IN ('APIM_D','APIM_N','IAM_D','IAM_N','INTG_D','INTG_N','CHO_D','CHO_N','SOLN_D','SOLN_N','AGM_D','AGM_N','CSP_D','CSP_N')
   AND weekend_zone_id IS NULL;

-- ── Escalation windows: Day 06:00-18:00, Night 18:00-06:00 (Asia/Colombo) ─
INSERT INTO team_schedule_shift (code, label, family, zone_id, tier, day_scope, start_minute, end_minute,
     is_on_call, is_escalation, is_rotation, required_headcount, short_code, colour_token, sort_order, is_active, created_by, updated_by)
SELECT v.code, v.label, 'INTERNAL'::team_schedule_shift_family_enum, z.id, NULL, 'ANY'::team_schedule_day_scope_enum,
       v.start_minute, v.end_minute, FALSE, TRUE, TRUE, NULL, v.short_code, v.colour_token, v.sort_order, TRUE, 'migration', 'migration'
FROM (VALUES
    ('INT_APIM_DAY',       'API Manager (internal) day escalation',               'APIM_D',  360, 1080, 'Day',   'TZ1', 610),
    ('INT_APIM_NIGHT',     'API Manager (internal) night escalation',             'APIM_N', 1080, 1800, 'Night', 'TZ3', 620),
    ('INT_IAM_DAY',        'Identity (internal) day escalation',                  'IAM_D',   360, 1080, 'Day',   'TZ1', 630),
    ('INT_IAM_NIGHT',      'Identity (internal) night escalation',                'IAM_N',  1080, 1800, 'Night', 'TZ3', 640),
    ('INT_INTEG_DAY',      'Integration (internal) day escalation',               'INTG_D',  360, 1080, 'Day',   'TZ1', 650),
    ('INT_INTEG_NIGHT',    'Integration (internal) night escalation',             'INTG_N', 1080, 1800, 'Night', 'TZ3', 660),
    ('INT_CHOREO_DAY',     'Choreo (internal) day escalation',                    'CHO_D',   360, 1080, 'Day',   'TZ1', 670),
    ('INT_CHOREO_NIGHT',   'Choreo (internal) night escalation',                  'CHO_N',  1080, 1800, 'Night', 'TZ3', 680),
    ('INT_SOLN_DAY',       'Solutions (internal) day escalation',                 'SOLN_D',  360, 1080, 'Day',   'TZ1', 690),
    ('INT_SOLN_NIGHT',     'Solutions (internal) night escalation',               'SOLN_N', 1080, 1800, 'Night', 'TZ3', 700),
    ('INT_AGENTMGR_DAY',   'Agent Manager (internal) day escalation',             'AGM_D',   360, 1080, 'Day',   'TZ1', 710),
    ('INT_AGENTMGR_NIGHT', 'Agent Manager (internal) night escalation',           'AGM_N',  1080, 1800, 'Night', 'TZ3', 720),
    ('INT_CSP_DAY',        'Customer Service Portal (internal) day escalation',   'CSP_D',   360, 1080, 'Day',   'TZ1', 730),
    ('INT_CSP_NIGHT',      'Customer Service Portal (internal) night escalation', 'CSP_N',  1080, 1800, 'Night', 'TZ3', 740)
) AS v(code, label, zone_code, start_minute, end_minute, short_code, colour_token, sort_order)
JOIN team_schedule_zone z ON z.code = v.zone_code
ON CONFLICT (code) DO NOTHING;

-- ── Teams: key = repository name, so the page routes with no configuration ─
INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
SELECT gen_random_uuid(), NOW(), NOW(), 'migration', 'migration', v.name, v.key, v.type
FROM (VALUES
    ('API Manager (internal)',             'wso2-apim-internal',        'internal-apim'),
    ('Identity (internal)',                'wso2-iam-internal',         'internal-iam'),
    ('Integration (internal)',             'wso2-integration-internal', 'internal-integration'),
    ('Choreo (internal)',                  'choreo',                    'internal-choreo'),
    ('Solutions (internal)',               'wso2-solutions-internal',   'internal-solutions'),
    ('Agent Manager (internal)',           'agent-manager-internal',    'internal-agent-manager'),
    ('Customer Service Portal (internal)', 'digiops-cs',                'internal-csp')
) AS v(name, key, type)
WHERE NOT EXISTS (SELECT 1 FROM team t WHERE lower(t.key) = v.key);

DO $$
DECLARE
    clash RECORD;
BEGIN
    FOR clash IN
        SELECT t.key, t.type, v.type AS wanted
        FROM team t
        JOIN (VALUES
            ('wso2-apim-internal',        'internal-apim'),
            ('wso2-iam-internal',         'internal-iam'),
            ('wso2-integration-internal', 'internal-integration'),
            ('choreo',                    'internal-choreo'),
            ('wso2-solutions-internal',   'internal-solutions'),
            ('agent-manager-internal',    'internal-agent-manager'),
            ('digiops-cs',                'internal-csp')
        ) AS v(key, type) ON lower(t.key) = v.key
        WHERE t.type IS DISTINCT FROM v.type
    LOOP
        RAISE NOTICE 'team % already exists with type %, not %: that repository pages nobody until this is resolved by hand',
            clash.key, clash.type, clash.wanted;
    END LOOP;
END
$$;

COMMIT;
