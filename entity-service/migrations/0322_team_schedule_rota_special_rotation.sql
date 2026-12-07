-- Special rotation: while on, a rota runs every day like a weekend (SaaS: Day
-- SRE_WE_TZ1 06:00-21:00 and Night SRE_TZ3) instead of TZ1, TZ2 and TZ3.
-- A NULL end keeps it on until it is switched off.
ALTER TABLE team_schedule_rota
    ADD COLUMN IF NOT EXISTS special_starts_on DATE NULL,
    ADD COLUMN IF NOT EXISTS special_ends_on   DATE NULL;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'team_schedule_rota_special_span') THEN
        ALTER TABLE team_schedule_rota ADD CONSTRAINT team_schedule_rota_special_span CHECK (
            (special_starts_on IS NULL AND special_ends_on IS NULL)
            OR (special_starts_on IS NOT NULL AND (special_ends_on IS NULL OR special_ends_on >= special_starts_on)));
    END IF;
END $$;

-- Whether the shift is worked on the day, with a special day of its rota
-- counted as a weekend.
CREATE OR REPLACE FUNCTION team_schedule_shift_works_on(p_shift_id UUID, p_day DATE)
RETURNS BOOLEAN LANGUAGE sql STABLE AS $$
    SELECT CASE s.day_scope
             WHEN 'ANY' THEN TRUE
             WHEN 'WEEKEND' THEN extract(isodow FROM p_day) >= 6 OR COALESCE(sp.on_day, FALSE)
             ELSE extract(isodow FROM p_day) < 6 AND NOT COALESCE(sp.on_day, FALSE)
           END
      FROM team_schedule_shift s
      LEFT JOIN LATERAL (
            SELECT TRUE AS on_day
              FROM team_schedule_zone z
              JOIN team_schedule_rota ro ON ro.id = z.rota_id
             WHERE z.id = s.zone_id
               AND ro.special_starts_on IS NOT NULL
               AND p_day >= ro.special_starts_on
               AND (ro.special_ends_on IS NULL OR p_day <= ro.special_ends_on)
      ) sp ON TRUE
     WHERE s.id = p_shift_id
$$;
