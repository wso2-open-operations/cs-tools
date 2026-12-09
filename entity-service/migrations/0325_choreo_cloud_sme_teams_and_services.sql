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

-- The Choreo Cloud SME teams and the alert-integration services whose
-- incidents escalate to them.
--
-- Five SME teams, each with the kind of rota 0217 gave U2 and B-Central (a rota, a Day
-- and a Night zone, a Day and a Night escalation window), and five services
-- named after the `service` label Choreo Cloud's alerts carry. Each service's
-- support group is Artemis, so a new incident on it is assigned to Artemis;
-- "Escalate to specialist team" then moves it to the service's own SME team
-- through SPECIALIST_HANDOFF_CONFIG (one product entry per service, one team,
-- no groupId: the team's key is the handoff team and smeTeam). That config and
-- the Chat space are deployment settings, not part of this script.
--
--   team key (type sme-<key>)       service
--   choreo-cloud-core               choreocloud-cloudcore-alert-integration
--   choreo-cloud-agent-manager      choreocloud-agentmanager-alert-integration
--   choreo-cloud-integration        choreocloud-integration-alert-integration
--   choreo-cloud-api-management     choreocloud-apimanagement-alert-integration
--   choreo-cloud-identity           choreocloud-identity-alert-integration
--
-- Nothing existing is touched: every row is new, keyed by a team key, a rota,
-- zone or window code, or a service name that nothing holds today, and a row
-- whose key or name is already taken is left alone. A team type that already
-- has a rota (one rota per type) keeps it and gets no rota, zones or windows
-- from here, and a NOTICE names it. A zone or window code held by another row
-- is left as it is, and no existing zone is updated. The existing WSO2 Cloud
-- SME teams (cloud-core, cloud-agent), the Choreo Runtime team and the Choreo
-- V1 routes are not changed. The teams have no members yet, so each rota has
-- nobody on duty until members, leads and rota assignments are added.
--
-- The rotas are the Choreo Runtime and WSO2 Cloud SME rotations': weekly, a 5 minute step between
-- tiers, L1, L2 and L3 held on the assignment, and Day 06:00-18:00 and Night
-- 18:00-06:00 in LK time (minutes from midnight; an end past 1440 runs into the
-- next day), the same every day.
--
-- The services need the Artemis group. A database without it (a local one)
-- gets the teams and rotas and no services, and a NOTICE says so; the group is
-- found by its exact name and refused when two active groups share it.
--
-- Data only: no table, column, type or constraint is created or changed.
-- Re-runnable. One transaction with a short lock timeout, as the other
-- schedule migrations.
BEGIN;
SET LOCAL lock_timeout = '5s';

-- ── The teams ─────────────────────────────────────────────────────────────
INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
SELECT gen_random_uuid(), NOW(), NOW(), 'migration', 'migration', v.name, v.key, v.type
FROM (VALUES
    ('Choreo Cloud - Core',                    'choreo-cloud-core',           'sme-choreo-cloud-core'),
    ('Choreo Cloud - Agent Manager Platform',  'choreo-cloud-agent-manager',  'sme-choreo-cloud-agent-manager'),
    ('Choreo Cloud - Integration Platform',    'choreo-cloud-integration',    'sme-choreo-cloud-integration'),
    ('Choreo Cloud - API Management Platform', 'choreo-cloud-api-management', 'sme-choreo-cloud-api-management'),
    ('Choreo Cloud - Identity Platform',       'choreo-cloud-identity',       'sme-choreo-cloud-identity')
) AS v(name, key, type)
WHERE NOT EXISTS (SELECT 1 FROM team t WHERE lower(t.key) = v.key);

-- ── Their rotas ───────────────────────────────────────────────────────────
-- One rota per team type (a unique index on the lower-cased type): a team that
-- was already given a rota, for instance through the SME team endpoint, keeps
-- it, and gets no rota, zones or windows from here.
INSERT INTO team_schedule_rota
    (code, label, family, team_type, rotates, escalation_minutes, source_sheet, sort_order, created_by, updated_by)
SELECT v.code, v.label, 'SME', v.team_type, 'WEEKLY', 5, NULL, v.sort_order, 'migration', 'migration'
FROM (VALUES
    ('SME_CC_CORE',  'Choreo Cloud - Core',                    'sme-choreo-cloud-core',           200),
    ('SME_CC_AGENT', 'Choreo Cloud - Agent Manager Platform',  'sme-choreo-cloud-agent-manager',  210),
    ('SME_CC_INTEG', 'Choreo Cloud - Integration Platform',    'sme-choreo-cloud-integration',    220),
    ('SME_CC_APIM',  'Choreo Cloud - API Management Platform', 'sme-choreo-cloud-api-management', 230),
    ('SME_CC_IDP',   'Choreo Cloud - Identity Platform',       'sme-choreo-cloud-identity',       240)
) AS v(code, label, team_type, sort_order)
WHERE NOT EXISTS (SELECT 1 FROM team_schedule_rota r WHERE lower(r.team_type) = lower(v.team_type))
ON CONFLICT (code) DO NOTHING;

DO $$
DECLARE
    held RECORD;
BEGIN
    FOR held IN
        SELECT v.team_type, r.code AS rota_code
        FROM (VALUES
            ('SME_CC_CORE',  'sme-choreo-cloud-core'),
            ('SME_CC_AGENT', 'sme-choreo-cloud-agent-manager'),
            ('SME_CC_INTEG', 'sme-choreo-cloud-integration'),
            ('SME_CC_APIM',  'sme-choreo-cloud-api-management'),
            ('SME_CC_IDP',   'sme-choreo-cloud-identity')
        ) AS v(code, team_type)
        JOIN team_schedule_rota r ON lower(r.team_type) = lower(v.team_type)
        WHERE r.code <> v.code
    LOOP
        RAISE NOTICE 'team type % already has rota %: its Choreo Cloud rota, zones and windows were not created',
            held.team_type, held.rota_code;
    END LOOP;
END
$$;

-- ── Their zones: a Day and a Night one each, each its own weekend zone ────
-- The id is chosen here so a new zone can name itself as its weekend zone in
-- the same insert; a zone that already holds one of these codes is left as it is.
INSERT INTO team_schedule_zone (id, code, label, sort_order, rota_id, weekend_zone_id, created_by, updated_by)
SELECT n.zone_id, n.code, n.label, n.sort_order, r.id, n.zone_id, 'migration', 'migration'
FROM (SELECT v.code, v.label, v.sort_order, v.rota_code, gen_random_uuid() AS zone_id
      FROM (VALUES
    ('CCC_D',  'Choreo Cloud Core · Day',                      2001, 'SME_CC_CORE'),
    ('CCC_N',  'Choreo Cloud Core · Night',                    2002, 'SME_CC_CORE'),
    ('CCAM_D', 'Choreo Cloud Agent Manager · Day',             2011, 'SME_CC_AGENT'),
    ('CCAM_N', 'Choreo Cloud Agent Manager · Night',           2012, 'SME_CC_AGENT'),
    ('CCIN_D', 'Choreo Cloud Integration · Day',               2021, 'SME_CC_INTEG'),
    ('CCIN_N', 'Choreo Cloud Integration · Night',             2022, 'SME_CC_INTEG'),
    ('CCAP_D', 'Choreo Cloud API Management · Day',            2031, 'SME_CC_APIM'),
    ('CCAP_N', 'Choreo Cloud API Management · Night',          2032, 'SME_CC_APIM'),
    ('CCID_D', 'Choreo Cloud Identity · Day',                  2041, 'SME_CC_IDP'),
    ('CCID_N', 'Choreo Cloud Identity · Night',                2042, 'SME_CC_IDP')
) AS v(code, label, sort_order, rota_code)) AS n
JOIN team_schedule_rota r ON r.code = n.rota_code
ON CONFLICT (code) DO NOTHING;

-- ── Their windows: one escalation window per zone, every day ──────────────
-- As 0217's: tier left to the assignment, on the rotation, active at once.
INSERT INTO team_schedule_shift
    (code, label, family, zone_id, tier, day_scope, start_minute, end_minute,
     is_on_call, is_escalation, is_rotation, required_headcount,
     short_code, colour_token, sort_order, is_active, created_by, updated_by)
SELECT v.code, v.label, 'SME'::team_schedule_shift_family_enum, z.id,
       NULL, 'ANY'::team_schedule_day_scope_enum, v.start_minute, v.end_minute,
       FALSE, TRUE, TRUE, NULL,
       v.short_code, v.colour_token, v.sort_order, TRUE,
       'migration', 'migration'
FROM (VALUES
    ('SME_CCC_DAY',    'Choreo Cloud Core day escalation',              'CCC_D',   360, 1080, 'Day',   'TZ1', 1201, 'SME_CC_CORE'),
    ('SME_CCC_NIGHT',  'Choreo Cloud Core night escalation',            'CCC_N',  1080, 1800, 'Night', 'TZ3', 1202, 'SME_CC_CORE'),
    ('SME_CCAM_DAY',   'Choreo Cloud Agent Manager day escalation',     'CCAM_D',  360, 1080, 'Day',   'TZ1', 1211, 'SME_CC_AGENT'),
    ('SME_CCAM_NIGHT', 'Choreo Cloud Agent Manager night escalation',   'CCAM_N', 1080, 1800, 'Night', 'TZ3', 1212, 'SME_CC_AGENT'),
    ('SME_CCIN_DAY',   'Choreo Cloud Integration day escalation',       'CCIN_D',  360, 1080, 'Day',   'TZ1', 1221, 'SME_CC_INTEG'),
    ('SME_CCIN_NIGHT', 'Choreo Cloud Integration night escalation',     'CCIN_N', 1080, 1800, 'Night', 'TZ3', 1222, 'SME_CC_INTEG'),
    ('SME_CCAP_DAY',   'Choreo Cloud API Management day escalation',    'CCAP_D',  360, 1080, 'Day',   'TZ1', 1231, 'SME_CC_APIM'),
    ('SME_CCAP_NIGHT', 'Choreo Cloud API Management night escalation',  'CCAP_N', 1080, 1800, 'Night', 'TZ3', 1232, 'SME_CC_APIM'),
    ('SME_CCID_DAY',   'Choreo Cloud Identity day escalation',          'CCID_D',  360, 1080, 'Day',   'TZ1', 1241, 'SME_CC_IDP'),
    ('SME_CCID_NIGHT', 'Choreo Cloud Identity night escalation',        'CCID_N', 1080, 1800, 'Night', 'TZ3', 1242, 'SME_CC_IDP')
) AS v(code, label, zone_code, start_minute, end_minute, short_code, colour_token, sort_order, rota_code)
JOIN team_schedule_zone z ON z.code = v.zone_code
JOIN team_schedule_rota r ON r.id = z.rota_id AND r.code = v.rota_code
ON CONFLICT (code) DO NOTHING;

-- ── The services, supported by Artemis ────────────────────────────────────
-- The ids are fixed so SPECIALIST_HANDOFF_CONFIG can name them. A service is
-- added only when none has its name (compared without case); a name already
-- held by another row is left alone and named in a NOTICE, since that row's id
-- would not be the one the config names.
DO $$
DECLARE
    artemis_count INT;
    artemis_id    UUID;
    held          RECORD;
BEGIN
    SELECT count(*), min(id::text)::uuid INTO artemis_count, artemis_id
      FROM "group" WHERE name = 'Artemis' AND is_active IS NOT FALSE;

    IF artemis_count = 0 THEN
        RAISE NOTICE 'no active group named Artemis: the five Choreo Cloud services were not created';
        RETURN;
    ELSIF artemis_count > 1 THEN
        RAISE EXCEPTION '% active groups are named Artemis: cannot pick the support group of the Choreo Cloud services',
            artemis_count;
    END IF;

    INSERT INTO service
        (id, created_on, updated_on, created_by, updated_by, name, status, number,
         business_criticality, consumer_type, subcategory, category, support_group_id)
    SELECT v.id::uuid, NOW(), NOW(), 'migration', 'migration', v.name,
           'REQUIREMENTS'::service_status_enum, v.number,
           'SOMEWHAT_CRITICAL'::service_business_criticality_enum,
           'INTERNAL'::service_consumer_type_enum, 'Service', 'Business Service', artemis_id
    FROM (VALUES
        ('73bd8d4e-cf5d-40a0-8764-d22ee7a8d608', 'choreocloud-cloudcore-alert-integration',      'BSN9990011'),
        ('2bc466dd-7d55-4b29-ae3c-0d8c03449235', 'choreocloud-agentmanager-alert-integration',   'BSN9990012'),
        ('ae1d3615-43f2-4dbd-bc41-781ab30bb0d8', 'choreocloud-integration-alert-integration',    'BSN9990013'),
        ('8d3634a2-60b8-48e1-8a71-cbfc4e2b6ad7', 'choreocloud-apimanagement-alert-integration',  'BSN9990014'),
        ('f20a3681-97ef-458c-956b-714308f45642', 'choreocloud-identity-alert-integration',       'BSN9990015')
    ) AS v(id, name, number)
    WHERE NOT EXISTS (SELECT 1 FROM service s WHERE lower(s.name) = v.name OR s.id = v.id::uuid);

    FOR held IN
        SELECT s.name, s.id
          FROM service s
         WHERE lower(s.name) IN ('choreocloud-cloudcore-alert-integration',
                                 'choreocloud-agentmanager-alert-integration',
                                 'choreocloud-integration-alert-integration',
                                 'choreocloud-apimanagement-alert-integration',
                                 'choreocloud-identity-alert-integration')
           AND s.id::text NOT IN ('73bd8d4e-cf5d-40a0-8764-d22ee7a8d608',
                                  '2bc466dd-7d55-4b29-ae3c-0d8c03449235',
                                  'ae1d3615-43f2-4dbd-bc41-781ab30bb0d8',
                                  '8d3634a2-60b8-48e1-8a71-cbfc4e2b6ad7',
                                  'f20a3681-97ef-458c-956b-714308f45642')
    LOOP
        RAISE NOTICE 'service % already exists as %, not with the id the handoff config names: check it by hand',
            held.name, held.id;
    END LOOP;
END
$$;

COMMIT;
