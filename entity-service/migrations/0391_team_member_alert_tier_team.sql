-- A responder slot held for another team.
--
-- The Brazil rotation (absence kind ALLO_BR) moves people from their own ABT
-- onto the Americas team for a span; their membership stays with their ABT
-- (0202, 0274). The Americas lead must still be able to pick them as an
-- Americas responder (Case Paging tab). Their slot is kept on their own
-- membership row and names the team it is for here: NULL is the row's own
-- team, as every slot was until now.
--
-- One slot per team per tier still holds: the unique index now keys on the
-- team the slot is for, so a person holding Americas' T1 from their ABT row and
-- an Americas member holding T1 cannot both exist. A person has one slot at
-- most (one alert_tier per row), so they cannot answer for their ABT and
-- Americas at once.
--
-- Safe to re-run: every step is guarded. One transaction, so the unique index
-- is never left dropped.

BEGIN;

ALTER TABLE team_member ADD COLUMN IF NOT EXISTS alert_tier_team_id UUID REFERENCES team(id);

ALTER TABLE team_member DROP CONSTRAINT IF EXISTS team_member_alert_tier_team_check;
ALTER TABLE team_member ADD CONSTRAINT team_member_alert_tier_team_check
    CHECK (alert_tier_team_id IS NULL OR (alert_tier IS NOT NULL AND alert_tier_team_id <> team_id));

DROP INDEX IF EXISTS team_member_alert_tier_unique;
CREATE UNIQUE INDEX team_member_alert_tier_unique
    ON team_member (COALESCE(alert_tier_team_id, team_id), alert_tier) WHERE alert_tier IS NOT NULL;

COMMIT;
