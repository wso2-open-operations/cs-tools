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

-- Year-end vacation on the Team Schedule.
--
-- The company's year-end break (the last two weeks of December) is not a
-- public holiday, so it gets its own kind of stored day and its own tag.
-- team_schedule_public_holiday.kind says which a stored day is:
-- PUBLIC_HOLIDAY (every row stored before this migration, and every row the
-- calendar refresh writes) or YEAR_END_VACATION (added by hand in the portal).
-- A CRE member gets the PH tag on a public holiday of their country and the
-- YE-VAC tag on a year-end vacation day of it, placed the same way (weekdays
-- only, once, removable to make the person available).
--
-- team_schedule_holiday_tag_placed.kind records which kind a tag was placed
-- for, so a day changed from one kind to the other counts as cancelled for the
-- old placement: its untouched tag is taken away and the new kind's is placed.
--
-- Additive and safe to re-run: existing rows become PUBLIC_HOLIDAY.

BEGIN;

ALTER TABLE team_schedule_public_holiday
    ADD COLUMN IF NOT EXISTS kind VARCHAR(32) NOT NULL DEFAULT 'PUBLIC_HOLIDAY';

ALTER TABLE team_schedule_holiday_tag_placed
    ADD COLUMN IF NOT EXISTS kind VARCHAR(32) NOT NULL DEFAULT 'PUBLIC_HOLIDAY';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conname = 'team_schedule_public_holiday_kind_check'
           AND conrelid = 'team_schedule_public_holiday'::regclass
    ) THEN
        ALTER TABLE team_schedule_public_holiday
            ADD CONSTRAINT team_schedule_public_holiday_kind_check
            CHECK (kind IN ('PUBLIC_HOLIDAY', 'YEAR_END_VACATION'));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conname = 'team_schedule_holiday_tag_placed_kind_check'
           AND conrelid = 'team_schedule_holiday_tag_placed'::regclass
    ) THEN
        ALTER TABLE team_schedule_holiday_tag_placed
            ADD CONSTRAINT team_schedule_holiday_tag_placed_kind_check
            CHECK (kind IN ('PUBLIC_HOLIDAY', 'YEAR_END_VACATION'));
    END IF;
END $$;

INSERT INTO team_schedule_absence_kind
    (code, short_code, label, bucket, colour_token, sort_order, is_active, family,
     excludes_from_timesheet, description, created_by, updated_by)
VALUES
    ('YE-VAC', 'YE-VAC', 'Year-end vacation', 'ALLOCATION', 'EXC', 76, TRUE, 'CRE', TRUE,
     'The company''s year-end vacation, placed by the Team Schedule. Remove it to make the member available that day.',
     'migration', 'migration')
ON CONFLICT (code) DO NOTHING;

COMMIT;
