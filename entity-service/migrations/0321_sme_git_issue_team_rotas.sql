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

-- The SME teams of the P0 Git issue calls (0311) get an SME roster: one rota
-- per team, with a Day (09:30-18:30) and a Night (18:30-09:30) window in LK
-- time, worked every day, each rostered by tier L1, L2 or L3. The calls ring
-- L1 at the first wait, L2 one interval later, L3 one more, and fall back to
-- the team's SME leads (csm-notification-service, internal/smegitissue).
--
-- team_schedule_ensure_sme_git_issue_rota(team, actor) creates whatever of a
-- team's rota, zones and windows is missing, and changes nothing that is
-- there; the SME team create endpoint calls it for every new team, and this
-- migration for the teams that exist. A team is found again by its type (one
-- rota per team.type) and its zones and windows by codes derived from its id,
-- so a second run finds them. A code held by another team's row (an md5
-- prefix clash) stops it with an error rather than sharing a window.
--
-- Additive only: new function, new rows. The rota makes the team a rostered
-- team (rosteredTeamWhere), so it shows on the roster and the catalogue.
-- Re-runnable; one transaction with a short lock timeout.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE OR REPLACE FUNCTION team_schedule_ensure_sme_git_issue_rota(p_team_id UUID, p_actor TEXT)
RETURNS UUID
LANGUAGE plpgsql
AS $$
DECLARE
    v_team      RECORD;
    v_hash      TEXT;
    v_rota_id   UUID;
    v_zone_id   UUID;
    v_zone_rota UUID;
    v_shift_zone UUID;
    v_sort      INT;
    v_part      RECORD;
BEGIN
    SELECT id, COALESCE(name, key) AS name, type INTO v_team FROM team WHERE id = p_team_id;
    IF NOT FOUND OR v_team.type IS NULL OR lower(v_team.type) NOT LIKE 'sme-%' THEN
        RETURN NULL;
    END IF;
    v_hash := upper(substr(md5(p_team_id::text), 1, 10));

    SELECT id INTO v_rota_id FROM team_schedule_rota WHERE lower(team_type) = lower(v_team.type);
    IF v_rota_id IS NULL THEN
        SELECT COALESCE(max(sort_order), 0) + 10 INTO v_sort FROM team_schedule_rota WHERE family = 'SME';
        INSERT INTO team_schedule_rota
            (code, label, family, team_type, rotates, escalation_minutes, source_sheet, sort_order, created_by, updated_by)
        VALUES ('SMEG_' || v_hash, left(v_team.name, 100), 'SME', lower(v_team.type), 'IRREGULAR', NULL,
                'SME Git issue calls', LEAST(v_sort, 32000), p_actor, p_actor)
        RETURNING id INTO v_rota_id;
    END IF;

    FOR v_part IN
        SELECT * FROM (VALUES
            ('D', 'Day',   'DAY',   'day',   570, 1110, 'TZ1', 1),
            ('N', 'Night', 'NIGHT', 'night', 1110, 2010, 'TZ3', 2)
        ) AS p(suffix, part, code_part, word, start_minute, end_minute, colour_token, ord)
    LOOP
        -- The zone: 'G' + 5 hex + _D / _N (zone codes are at most 8 characters; the
        -- roster puts a zone ending _D or _N in its shared Day and Night columns).
        SELECT id, rota_id INTO v_zone_id, v_zone_rota
          FROM team_schedule_zone WHERE code = 'G' || substr(v_hash, 1, 5) || '_' || v_part.suffix;
        IF v_zone_id IS NULL THEN
            SELECT COALESCE(max(sort_order), 0) + 1 INTO v_sort FROM team_schedule_zone;
            INSERT INTO team_schedule_zone (code, label, sort_order, rota_id, created_by, updated_by)
            VALUES ('G' || substr(v_hash, 1, 5) || '_' || v_part.suffix,
                    left(v_team.name, 40) || ' · ' || v_part.part, LEAST(v_sort, 32000), v_rota_id, p_actor, p_actor)
            RETURNING id INTO v_zone_id;
            UPDATE team_schedule_zone SET weekend_zone_id = id WHERE id = v_zone_id;
        ELSIF v_zone_rota IS DISTINCT FROM v_rota_id THEN
            RAISE EXCEPTION 'zone code % belongs to another rota; team % gets no SME roster',
                'G' || substr(v_hash, 1, 5) || '_' || v_part.suffix, p_team_id;
        END IF;

        SELECT zone_id INTO v_shift_zone FROM team_schedule_shift
         WHERE code = 'SMEG_' || v_hash || '_' || v_part.code_part;
        IF NOT FOUND THEN
            SELECT COALESCE(max(sort_order), 0) + 1 INTO v_sort FROM team_schedule_shift;
            INSERT INTO team_schedule_shift
                (code, label, family, zone_id, tier, day_scope, start_minute, end_minute,
                 is_on_call, is_escalation, is_rotation, required_headcount,
                 short_code, colour_token, sort_order, is_active, created_by, updated_by)
            VALUES ('SMEG_' || v_hash || '_' || v_part.code_part,
                    left(v_team.name, 80) || ' ' || v_part.word || ' escalation',
                    'SME', v_zone_id, NULL, 'ANY', v_part.start_minute, v_part.end_minute,
                    FALSE, TRUE, TRUE, NULL,
                    v_part.part, v_part.colour_token, LEAST(v_sort, 32000), TRUE, p_actor, p_actor);
        ELSIF v_shift_zone IS DISTINCT FROM v_zone_id THEN
            RAISE EXCEPTION 'window code % belongs to another zone; team % gets no SME roster',
                'SMEG_' || v_hash || '_' || v_part.code_part, p_team_id;
        END IF;
        v_zone_id := NULL;
        v_zone_rota := NULL;
    END LOOP;
    RETURN v_rota_id;
END
$$;

SELECT team_schedule_ensure_sme_git_issue_rota(g.team_id, 'migration')
  FROM sme_git_issue_team g
  JOIN team t ON t.id = g.team_id
 ORDER BY t.key;

COMMIT;
