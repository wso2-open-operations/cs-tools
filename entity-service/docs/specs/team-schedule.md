# Team Schedule — data model and deployment

The CRE and SRE rota behind the CSM portal's Team Schedule: who is working,
when, in which escalation tier, and who is away. Portal-native data with no
ServiceNow equivalent, so these tables are the system of record, not a mirror.

**Status:** code merged (#2032). Schema ships as migrations **0152–0156**.
Nothing else needs configuring: the routes are registered whenever
entity-service has a database.

## 1. The model at a glance

```mermaid
erDiagram
    team ||--o{ team_schedule_assignment : "team_key (+ team_id)"
    team ||--o{ team_schedule_absence : "team_key"
    user ||--o{ team_schedule_assignment : "user_id"
    user ||--o{ team_schedule_absence : "user_id"
    team_schedule_zone ||--o{ team_schedule_shift : "zone_id"
    team_schedule_zone ||--o{ team_schedule_assignment : "zone_id"
    team_schedule_zone ||--o| team_schedule_zone : "weekend_zone_id"
    team_schedule_shift ||--o{ team_schedule_assignment : "shift_id"
    team_schedule_absence_kind ||--o{ team_schedule_absence : "kind_id"
```

Three layers, one prefix. Every table is `team_schedule_*`. That keeps them
apart from `schedule`, `user_schedule` and `schedule_span` (0050), which mirror
ServiceNow's `cmn_schedule` tables and are unrelated to this.

| Layer | Table | One row is | Written by |
|---|---|---|---|
| Catalogue | `team_schedule_zone` | an SRE time zone (TZ1–TZ3) | migration 0154 |
| | `team_schedule_shift` | a named window of the day, e.g. "Evening 6-9pm", "TZ2 escalation" | migration 0154 |
| | `team_schedule_absence_kind` | a kind of time away, e.g. annual leave, Allo-EXT; `family` says which rota offers it | migration 0154 |
| Facts | `team_schedule_assignment` | one engineer, one rota day, one window | leads, via the portal; importers |
| | `team_schedule_absence` | a span of days an engineer is away | leads, via the portal; importers |
| History | `team_schedule_assignment_activity`, `team_schedule_absence_activity` | one change a lead made, as the portal's "Recent changes" shows it | entity-service |
| | `team_schedule_audit` | one row-level change to any state table, from triggers | Postgres |

Plus one column on a shared table: **`team.key`** (0152). This is the only change outside the prefix.

### Time: authored in one clock, read in any

A shift stores `start_minute`/`end_minute`, counted from midnight in its
`authoring_time_zone` (`Asia/Colombo`). An end past 1440 runs into the next
day, so 21:00–06:00 is one row, `1260 → 1800`. An assignment stores the
**resolved instants** `starts_at`/`ends_at`, computed when it is written. So
"who is on duty at 03:14 UTC" is one indexed range query, and it stays
correct across DST.

`rota_date` is the day the **crew** is rostered for. A Monday 21:00–06:00
block is Monday's, even though six of its hours fall on Tuesday.

### The rules the database enforces

| Rule | How |
|---|---|
| Nobody holds two turns at once | `team_schedule_assignment_no_overlap`: GiST exclusion on `(user_id, [starts_at, ends_at))` for turns only (`WHERE is_rotation`, copied from the window by trigger). Half-open, so 18:00 end and 18:00 start is a handover. A zone's regular hours may sit under a turn. |
| Nobody is away twice for two reasons | `team_schedule_absence_no_overlap`: exclusion on `(user_id, [starts_on, ends_on])`, closed at both ends |
| Same person, day and window only once | `team_schedule_assignment_unique_slot (user_id, rota_date, shift_id)` |
| An assignment cannot contradict its window | trigger `team_schedule_assignment_matches_shift`: where the shift fixes a zone or tier, the assignment must match it |
| A window carries at most one midnight | `end_minute <= start_minute + 1440` |
| Only SRE windows have a zone; escalation windows must | two CHECKs on `team_schedule_shift` |
| An assignment's `team_id` and `team_key` agree | composite FK to `team (id, key)` |
| A kind in use cannot be deleted | `kind_id … ON DELETE RESTRICT`. Retire a kind with `is_active = FALSE`. |
| Nobody works two sets of regular hours at once | `team_schedule_assignment_no_overlap_regular`: the same exclusion for regular hours (`WHERE NOT is_rotation`). TZ1's and TZ2's regular hours overlap, and CRE's regular and India-region windows are the same hours, so holding two would put one engineer in two places. A turn over regular hours is still allowed. |
| Deleting a user does not erase their rota | `user_id … ON DELETE RESTRICT` on assignments and absences. Users are deactivated, not deleted; a delete of someone with rota history is refused. |
| A used window's meaning cannot change under its rows | trigger `team_schedule_shift_guard_used`: while any assignment uses a shift, its hours, zone, tier, family and turn/regular flag are frozen (label, short code, colour, sort order, day scope and `is_active` stay editable). A correction is a new shift code, and the old one is retired. A migration that recomputes the rows itself may `SET LOCAL team_schedule.allow_shift_rewrite = 'on'`, as 0154 does. |

## 2. The catalogue (0154)

**SRE day**, as the leads run it:

| Zone | L1, L2 and L3 | Regular hours (SUP) | Weekend crew |
|---|---|---|---|
| TZ1 | 06:00–13:30 | 06:00–15:00 | TZ1+2, 06:00–21:00 |
| TZ2 | 13:30–21:00 | 12:00–21:00 | TZ1+2 |
| TZ3 | 21:00–06:00 | 21:00–06:00 | TZ3, 21:00–06:00 |

At the weekend TZ1 and TZ2 are one crew (`SRE_WE_TZ1`, drawn **TZ1+2**) and TZ3
runs as on a weekday: `SRE_TZ3` is `day_scope = 'ANY'`, and TZ3 is its own
weekend zone. An older database's weekend TZ2 window (`SRE_WE_TZ2`, standing in
for TZ3) is folded into `SRE_TZ3` by 0154, turns included.

**Weekend Day/Night (0306, then a switch-on migration).** SaaS SRE's weekends
move to two shifts: **Day**, 06:00–18:00 (`SRE_WE_DAY`, zone TZ1, per team) and
**Night**, 18:00–06:00 (`SRE_WE_NIGHT`, zone TZ3, `shared_across_teams`, one
crew for the rota). Weekdays keep TZ1, TZ2 and TZ3; Friday's TZ3 still runs to
06:00 Saturday, and Sunday's Night ends at 06:00 Monday. The windows stay in the
zones the weekend already used, so roster columns and lanes and the pager's
shared night crew (zone TZ3) are unchanged. The crews are the same people the
TZ1+2 / TZ3 weekend had; only their hours move.

- **0306** seeds both windows `is_active = FALSE`. Nothing offers, generates or
  pages them, and "Generate month" keeps writing TZ1+2 / TZ3 weekends.
- **The switch-on** is a separate migration added in the week before the first
  Day/Night weekend (after Monday 06:00, before Saturday 06:00 IST). One
  transaction, `lock_timeout = '5s'`, re-runnable: `SRE_WE_DAY` and
  `SRE_WE_NIGHT` `is_active = TRUE`, `SRE_WE_TZ1` `is_active = FALSE`, and
  `SRE_TZ3.day_scope = 'WEEKDAY'`. The used-shift guard allows all of it (no
  hours, zone or tier change).
- **The generator follows the catalogue** (`saasShiftWindows`): weekends are
  Day/Night once both new windows are served, else TZ1+2 / TZ3. There is no
  cutover date in code; the switch-on migration is the switch. Its replace list
  keeps `SRE_WE_TZ1` and `SRE_TZ3`, so the leads' regeneration of every month
  from the cutover Saturday on clears the generator's old weekend turns.
  Hand-placed turns (MANUAL, SWAP, MOVE) are never touched; move them by hand.
  The week before, list them read-only for the leads (`<cutover>` = the first
  Day/Night Saturday). An old weekend `SRE_TZ3` left in place is still paged
  21:00–06:00 beside the Night crew; an old `SRE_WE_TZ1` is not (retired):

  ```sql
  SELECT a.rota_date, a.team_key, u.email, s.code, a.tier, a.source
    FROM team_schedule_assignment a
    JOIN team_schedule_shift s ON s.id = a.shift_id
    JOIN "user" u ON u.id = a.user_id
   WHERE a.rota_date >= '<cutover>'
     AND extract(isodow FROM a.rota_date) >= 6
     AND s.code IN ('SRE_WE_TZ1', 'SRE_TZ3')
     AND a.created_by IS DISTINCT FROM 'rota-generator:SRE_SAAS'
   ORDER BY a.rota_date, a.team_key, s.code, a.tier;
  ```

  The switch-on migration's body (tested against a local database: the
  used-shift guard lets it through with turns on both old windows, and a
  second run changes nothing):

  ```sql
  BEGIN;
  SET LOCAL lock_timeout = '5s';
  UPDATE team_schedule_shift SET is_active = TRUE, updated_on = NOW(), updated_by = 'migration'
   WHERE code IN ('SRE_WE_DAY', 'SRE_WE_NIGHT') AND NOT is_active;
  UPDATE team_schedule_shift SET is_active = FALSE, updated_on = NOW(), updated_by = 'migration'
   WHERE code = 'SRE_WE_TZ1' AND is_active;
  UPDATE team_schedule_shift SET day_scope = 'WEEKDAY', updated_on = NOW(), updated_by = 'migration'
   WHERE code = 'SRE_TZ3' AND day_scope <> 'WEEKDAY';
  COMMIT;
  ```
- **History.** Past weekend turns keep their windows and zones (TZ1, TZ3), so
  the views still draw them; the weekend lanes take the Day / Night names. Once
  `SRE_TZ3` is weekday-only, an old weekend `SRE_TZ3` row is no longer weekend
  crew to the worklog's weekend report (`day_scope IN ('WEEKEND','ANY')`).

**TZ3 is the SaaS night cover, one crew for every team.** Each night has one
TZ3 L1, L2 and L3 for the whole `SRE_SAAS` rota, whichever of Apollo or Artemis
each person is on. The pager calls the incident's own team's holder of a tier
when there is one and anyone on the rota otherwise, so with one holder per tier
an Apollo and an Artemis incident at night both reach the same L1 → L2 → L3.
"Generate month" builds the night that way, weekends included; TZ1, TZ2 and the
weekend TZ1+2 stay per team. The people who work the nights for months at a time
are moved onto the **SaaS Night cover** team (see below).

**CRE windows:** 6–9am (and its on-call), regular hours LK and IND, 6–9pm,
Americas cover, weekend rotation 06:00–21:00, and Americas weekend (and its
on-call).

Any tier, L1, L2 or L3, can be rostered in any zone. It goes on the zone's
window that fixes that tier where there is one (TZ1's and TZ2's own L1 windows),
otherwise on the zone's escalation window, which leaves the tier to the person.
Regular hours are drawn **SUP** (support in normal hours).

**Kinds of time away**, grouped by bucket:

| Bucket | Kinds |
|---|---|
| `LEAVE` | Annual (AL), Lieu (LL), Maternity (ML), Paternity (PL), Sick (SL) |
| `ALLOCATION` | Allo-INT, Allo-EXT, Brazil rotation (BR) on both rotas; RnD and SaaS Night cover (NC) on SRE only; Migration (Mig) on CRE only |
| `EXCLUDED` | Excluded from rota |

`team_schedule_absence_kind.family` is the rota a kind is offered on, and NULL
for both, which is every kind of leave. A lead's picker offers only the kinds
for the rota they are editing.

An allocation is a kind plus **`allocated_to`**, which says who the time is for
(the customer, or the product team for RnD). A new customer is a value, not a new
kind. Retired kinds stay in the table as `is_active = FALSE`: Customer on site,
Customer off site, Customer (unspecified), Onboarding and CRIS. The catalogue
still serves them, marked `retired`, so days already marked with one keep
their label; nothing offers them. On an older database 0154 moves customer
allocations to Allo-EXT, keeping `allocated_to`.

A weekday with nothing marked is a working day. The roster draws it as **LK**
(the CRE regular-hours code) without storing anything, and it gives way as
soon as leave, an allocation or a turn is marked. Weekends stay blank.

Re-running 0154 never overwrites a row a lead has since edited
(`ON CONFLICT DO NOTHING`).

### What a lead can do from the roster

A lead edits their own team's rows in the Month roster's cell picker:

- **Mark leave or an allocation over a span.** They choose a start and end
  date (both editable; the start defaults to the clicked day), then a kind.
  For an allocation there is an optional **For** field, which is stored as
  `allocated_to`. It is never stored with leave. The write is
  `POST /team-schedule/absences/apply`.
- **Roster L1, L2 or L3 in any zone.** For SRE the picker shows an
  escalation grid: every zone worked that day, with L1, L2 and L3 in each,
  not just the zone column that was clicked. The write is
  `POST /team-schedule/assignments/apply` with a `tier`.
- **Turns in more than one zone, and a turn on regular hours.** One engineer
  can be TZ1 L1 in the morning and TZ2 L2 in the afternoon, or on TZ1's
  regular hours (SUP) and TZ1 L1 the same day. Each kind of write replaces
  only its own kind:
  - a new escalation turn displaces only the turns in its own zone or that
    overlap it in time;
  - a zone's regular hours replace only the regular hours held that day;
  - a CRE window, or any window with no zone, still replaces the whole day.

  The roster stacks a turn over whatever it sits on (SUP or an allocation).
  Clearing a turn's cell, when the person holds anything else that day, takes
  off that zone's turn only (`zoneCode` on apply).
- **A tier is required on a zone's shared escalation window** (SRE_TZ1,
  SRE_TZ3, ...). A turn there with no tier is the zone's regular hours, which
  have their own window, and the views read any older tier-less turn that
  way.
- **Two tags in one day.** An allocation (RnD, customer) does not hide a
  rotation turn on the same day. The roster shows both: in the turn's own
  zone column on an SRE day, and stacked in the cell otherwise. Leave still
  takes the whole day, because someone on leave is not on the rota. In a cell
  holding both, **Clear** clears the turn, and the allocation has its own
  **Remove**. The daily CS Worklogs report follows the same rule: a
  remove-from-timesheet allocation takes a person off the daily, except on a
  day they hold a rotation turn (`is_rotation`), so time logged on the turn
  shows. An exclusion from the rota still takes them off.
- **Remove a whole span in one click.** Clicking any day of a leave or
  allocation shows the whole span with a **Remove** button, which deletes
  every day of it, including a span with no end date. The write is
  `DELETE /team-schedule/absences/{id}`. Clearing just a few days out of a
  span is still done with the date range and **Clear**.
- **Add a tag.** "+ New tag" adds a leave or allocation kind to the shared
  catalogue: a short code, a name, and a colour from the chip colours the rota
  already draws. The code is derived from the name. A name that is already
  used, or a short code another active kind already uses, is refused. Only
  team leads and rota admins may add a tag, and every team sees it once added. The write is
  `POST /team-schedule/absence-kinds`.
- **Delete a tag a lead added.** A custom tag carries a delete control, and
  deleting takes two clicks because the tag is shared by every team. A
  built-in tag cannot be deleted. A tag still used by any leave or allocation
  is refused, with how many entries use it, rather than retired quietly, which
  would leave those entries with no label or colour. Who may delete which tag
  is under "Absence kinds" below; the portal shows the refusal's own words. The
  write is `DELETE /team-schedule/absence-kinds/{code}`.

Every write above is gated on the caller leading the team, or being a rota
admin for its group (for a removal, the team recorded on the absence row), and
each is recorded in the absence history and the audit table.

## 3. `team.key` — the one shared-table change (0152)

The rota lists every `team` whose `type` starts with `CRE` or `SRE`. It refers
to each of them by `team.key`, a lower-case handle: `apollo`, `castor`, and so on.

`team` is written by the ServiceNow sync, which knows nothing about `key`. So
0152 adds a **`BEFORE INSERT` trigger that fills `key` from the name** when a
writer leaves it out. Without that trigger the `NOT NULL` would reject every
sync insert that omits the column. That includes an `INSERT … ON CONFLICT DO
UPDATE` of a team that already exists, because Postgres checks the proposed row
before it resolves the conflict (tested). Once a row has a key, the key is never
rewritten, so renaming a team in ServiceNow does not move its rota history.

## 4. Deploying to a server

### Prerequisites

- **PostgreSQL 18 or later** (the service's migrations use `uuidv7()`).
- **`btree_gist` available.** 0153 runs `CREATE EXTENSION IF NOT EXISTS btree_gist`.
  It ships with Postgres, but a managed server may need it allow-listed first
  (Azure Database for PostgreSQL: add it to the `azure.extensions` server
  parameter). The migrating role needs permission to create extensions.
- **Team names unique ignoring case.** If they are not, 0152 stops before
  changing anything and names the clashing teams.
  ```sql
  SELECT lower(name), count(*) FROM team GROUP BY 1 HAVING count(*) > 1;   -- expect no rows
  ```

### Apply

The files are forward-only and safe to re-run. Apply them in order with
`make migrate` from `entity-service/`, which applies and records every file not
yet in `csm_migration_applied_migration`:

```bash
make migrate
```

Each file is its own transaction (`BEGIN` … `COMMIT`, like 0106 and 0114), so a
failure part-way leaves nothing behind, and sets `lock_timeout = '5s'`, so a
table another writer holds makes it fail fast instead of queuing that writer's
next statements behind it. 0152 matters most here: `team` is written by the
ServiceNow sync while it runs. After a lock timeout, re-run the file when the
table is quiet; it is safe to re-run.

Or apply them by hand, one `psql -f` per file (never `psql -1`, since each
file opens its own transaction), and record each one so a later
`make migrate` skips it:

```bash
psql "$DATABASE_URL" -c "CREATE TABLE IF NOT EXISTS csm_migration_applied_migration (filename TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())"
for f in 0152_team_add_key.sql 0153_team_schedule_tables.sql \
         0154_team_schedule_catalogue.sql 0155_team_schedule_audit.sql \
         0156_team_schedule_rota_admin_roles.sql; do
  psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f "migrations/$f" &&
  psql "$DATABASE_URL" -c "INSERT INTO csm_migration_applied_migration (filename) VALUES ('$f') ON CONFLICT DO NOTHING"
done
```

| File | Creates / changes | Touches shared tables |
|---|---|---|
| `0152_team_add_key.sql` | `team.key` + fill trigger + two unique constraints | **yes**: `team` |
| `0153_team_schedule_tables.sql` | `btree_gist`, 5 enums, 7 tables, indexes, constraints, the matches-shift and used-shift triggers | reads `team`, `"user"` (FKs only) |
| `0154_team_schedule_catalogue.sql` | 3 zones, 18 windows, 16 kinds | no |
| `0155_team_schedule_audit.sql` | `team_schedule_audit`, its trigger on 5 tables, one BASELINE row per existing row | no |
| `0156_team_schedule_rota_admin_roles.sql` | the `cre_rota_admin` / `sre_rota_admin` roles | **yes**: `role` (seeded by name, `ON CONFLICT (name)`) |

### Rota admins (0156)

A lead edits their own team's rota only. A **rota admin** may edit every team
of one group, so a rota can still be fixed while its lead is away. It is a
role, `cre_rota_admin` or `sre_rota_admin`, one per group; someone who runs
both is granted both. The write check is "a lead of this team, or a rota admin
for its group" (`requireRotaWriter`), and a row still belongs to the team it
is filed under.

**A rota admin is internal staff first.** The role is a schedule permission,
not a way to become internal: `recompute_user_type()` is untouched, so it
still derives `user_type = INTERNAL` from the `admin` and `internal` roles
alone. The schedule refuses any caller who is not INTERNAL, and counts the
rota admin role only on an INTERNAL holder, so granting it to anyone else
(a customer, by mistake) does nothing at all. It never widens what they can
reach elsewhere on the platform.

In the portal a rota admin reads their own group's views as an engineer does,
and the other group's Today only. The page learns the group from the teams
they may edit, since the sign-in token does not carry these roles.

**Granting is a deployment step, not a migration**: who runs each rota differs
per environment. A CSM admin grants and removes it on the Team Schedule's
**Rota Settings** tab (0225, see "Rota access" below). Without the portal, a
grant is a row in `user_role`, given to someone who already holds `internal`
or `admin`:

```sql
INSERT INTO user_role (id, created_on, updated_on, created_by, updated_by, user_id, role_id)
SELECT gen_random_uuid(), now(), now(), 'admin', 'admin', u.id, r.id
  FROM "user" u, role r
 WHERE lower(u.email) = lower('jane.doe@example.com') AND r.name = 'cre_rota_admin';
```

### A server that ran the old file names

Before this schema was renumbered it shipped as `000088`–`000104`, in the old
`.up.sql`/`.down.sql` format. `make migrate` picks up both halves of those
files, and they sort ahead of `0001`. On a server that ran it in that window,
the first two old files applied and the third failed, leaving
`schedule_zone`/`_shift`/`_assignment`/`_absence` under their pre-rename names.
0153 detects that state and drops those four tables, which can only hold
catalogue rows, before building the real ones. If any assignment or absence rows
exist, it refuses and changes nothing. The four old filenames left in
`csm_migration_applied_migration` are harmless.

### Check it worked

```sql
-- 18 windows, 16 kinds (11 active), 3 zones; both rota admin roles present
SELECT (SELECT count(*) FROM team_schedule_shift)                         AS shifts,
       (SELECT count(*) FROM team_schedule_absence_kind WHERE is_active)  AS active_kinds,
       (SELECT count(*) FROM team_schedule_zone)                          AS zones;

-- The teams the rota will show. Empty means nobody will see a rota:
-- the ABT teams need a type beginning CRE or SRE (e.g. CRE-ABT, SRE-ABT).
SELECT key, name, type FROM team
 WHERE lower(type) LIKE ANY (ARRAY['cre%', 'sre%']) ORDER BY type, name;
```

Then open Team Schedule in the portal. The day view renders its bands from
the catalogue whether or not anyone is rostered yet.

### Rollback

There is no down migration. To remove the feature's schema entirely (this
destroys every rota row):

```sql
DROP TABLE IF EXISTS team_schedule_audit, team_schedule_assignment_activity,
  team_schedule_absence_activity, team_schedule_assignment, team_schedule_absence,
  team_schedule_shift, team_schedule_absence_kind, team_schedule_zone CASCADE;
DROP TYPE IF EXISTS team_schedule_shift_family_enum, team_schedule_tier_enum,
  team_schedule_day_scope_enum, team_schedule_source_enum, team_schedule_absence_bucket_enum;
DROP FUNCTION IF EXISTS team_schedule_assignment_matches_shift(), team_schedule_shift_guard_used(),
  team_schedule_audit_row();
-- team.key is shared; leave it unless nothing else has started using it.
```

## Rotas: IaaS SRE and the SME rotations (0199–0200)

A **rota** is a named rotation inside a family. SRE runs SaaS (Apollo & Artemis)
and IaaS. **SME**, a third family added in 0199, runs one rota per product:
Asgardeo, Choreo Runtime, Bijira, Devant, WSO2 Cloud · Agent platform,
WSO2 Cloud · Core and Moesif, plus U2 and B-Central (0217). The source is the "CSM SRE + SME on call" doc.
PaaS SRE is N/A there, so it has no rota until it has a schedule.

| Rota | Family | Team type | Zones (LK time) | Duty rotates | Escalation |
|---|---|---|---|---|---|
| `SRE_SAAS` | SRE | `sre-abt` | TZ1, TZ2, TZ3 (unchanged) | irregular | 5 min |
| `SRE_IAAS` | SRE | `sre-iaas` | `IAAS_D` 08:00–20:00 · `IAAS_N` 20:00–08:00 | daily | 5 min |
| `SME_ASGARDEO` | SME | `sme-asgardeo` | `ASG_D` 09:30–18:30 · `ASG_N` 18:30–09:30 | daily | 5 min |
| `SME_CHOREO` | SME | `sme-choreo-runtime` | `CRT_D` 06:00–18:00 · `CRT_N` 18:00–06:00 | weekly | — |
| `SME_BIJIRA` | SME | `sme-bijira` | `BIJ_D` / `BIJ_N`, as Choreo Runtime | weekly | — |
| `SME_DEVANT` | SME | `sme-devant` | `DVT_D` / `DVT_N`, as Choreo Runtime | weekly | — |
| `SME_CLOUD_AGENT` | SME | `sme-cloud-agent` | `WCA_D` 06:00–18:00 · `WCA_N` 18:00–06:00 | weekly | 5 min |
| `SME_CLOUD_CORE` | SME | `sme-cloud-core` | `WCC_D` / `WCC_N`, as Agent platform | weekly | 5 min |
| `SME_MOESIF` | SME | `sme-moesif` | `MOE_D` 10:00–22:00 · `MOE_N` 22:00–10:00 | weekly | 30 min |
| `SME_U2` | SME | `sme-u2` | `U2_D` 06:00–18:00 · `U2_N` 18:00–06:00 (0236) | weekly | 5 min |
| `SME_B_CENTRAL` | SME | `sme-b-central` | `BCN_D` / `BCN_N`, as U2 | weekly | 5 min |

U2 and B-Central were added by migration 0217, data only, with the windows their rota sheet gives. Unlike the other SME rotations it also inserts their two team rows (keys `u2`, `b-central`), only when no team has that key, so every environment gets them from one script.

Migration 0236 corrected both to Day 06:00–18:00 and Night 18:00–06:00 (from 0217's 10:00–22:00 / 22:00–10:00), for all time: those were never their hours. It changes the four windows in place (same codes, zones, labels and colours) and resolves every turn on them again, past turns included, in the same transaction -- the one case the used-shift guard (0153) allows a used window's hours to change, as 0154 did. The turns are first parked a minute apart far ahead, because the same engineers hold day and night and the row-by-row no-overlap check would otherwise trip mid-update. A turn whose new hours overlap the same engineer's turn on another rota keeps its old instants and is named in a NOTICE.

Migration 0235 does the same for the other seven SME rotations' teams (keys `asgardeo`, `choreo-runtime`, `bijira`, `devant`, `cloud-agent`, `cloud-core`, `moesif`, with the names and types the local seed uses). They never arrive from the ServiceNow sync, so without them a deployed SME rota has nobody to roster and an escalation to Special Ops pages nobody (the SME page finds no team for SPECIALIST_HANDOFF_CONFIG's `smeTeam`). It also adds IaaS's team (key `iaas`, type `sre-iaas`, as production has it), which a database that did not get it from production lacks, leaving the IaaS rota with no team. A key already held by a team of another type is left alone and named in a NOTICE.

Migration 0325 adds five Choreo Cloud SME teams (keys `choreo-cloud-core`, `choreo-cloud-agent-manager`, `choreo-cloud-integration`, `choreo-cloud-api-management`, `choreo-cloud-identity`, type `sme-<key>`), each with a weekly rota (`SME_CC_CORE`, `SME_CC_AGENT`, `SME_CC_INTEG`, `SME_CC_APIM`, `SME_CC_IDP`), a Day 06:00–18:00 and a Night 18:00–06:00 zone and window (LK time, 5 min between tiers), and five alert-integration services (`choreocloud-*-alert-integration`) whose support group is Artemis. The services have fixed ids so `SPECIALIST_HANDOFF_CONFIG` can name them, one product entry per service with its one team keyed by the team key (no `groupId`), which is also its `smeTeam`. Where no active group is named Artemis the services are skipped with a NOTICE. The teams start with no members, so each rota has nobody on duty until the roster is filled.

**How it hangs together:**
- **Teams join a rota by type.** A team is on the rota whose `team_type` matches
  `team.type`, read the same way the family always has been
  (`sme…` → SME, `sre…` → SRE). No column is added to `team`: to put a team on a
  rota, give it the rota's type. The ServiceNow sync writes the team rows it
  knows; the SME rotations' teams, which it does not, come from migrations
  0217 and 0235 (which also adds IaaS's, where it is missing). On a local stack, `scripts/csm-compose/seed-team-schedule-rotas.sql`
  adds one team per new rota.
- **Zones belong to rotas.** `team_schedule_zone.rota_id` (nullable) ties each
  zone to its rota. TZ1–TZ3 are backfilled to `SRE_SAAS`; a zone without a rota
  still works as before.
- **Windows.** Each new zone has one escalation window, worked every day
  (`ANY`), with the tier (L1, L2 or L3) on the assignment, as `SRE_TZ3` does.
  The weekend is the same as the weekdays.
- **Who may edit.** `sme_rota_admin` does for SME what `cre_rota_admin` and
  `sre_rota_admin` do for their families. Granting it stays a deployment step.
- **The catalogue** gains `rotas[]`, `zone.rotaCode` and `team.rotaCode`. All are
  additive; a client that ignores them sees what it saw before. The webapp
  scopes every view to one rota and offers a rota picker only where a family
  has more than one rota with teams, so CRE and SaaS-only SRE read as before.

**IaaS windows started inactive; `0231` switches them on.** The portal before
this change read every zoned SRE window as part of SaaS's day, week and
roster. `0200` therefore seeded `SRE_IAAS_DAY` and `SRE_IAAS_NIGHT` with
`is_active = FALSE`, so an older webapp still running during the deploy never
saw them, and left switching them on as a manual step. That step was never
run: the catalogue serves only active windows, so an IaaS lead's roster cell
offered leave and allocations and nothing on the Rota side. `0231` now
switches them on, and the local seed no longer does it on its own.

SME's windows ship active: the older portal knows only CRE and SRE and passes
them by.

**Not changed, on purpose:**
- **`rota.escalation_minutes` is informational.** The escalation ladder
  (csm-notification-service) keeps its own timing.
- **The notification service only runs the CRE ladder.** Its rota rungs are
  scoped by team type and key, so the new teams never reach it. An SRE or SME
  ladder is separate work.

## The SaaS Night cover (0232)

The SaaS night (TZ3, 21:00–06:00 LK) is worked by a few Apollo and Artemis
engineers who go onto it for three to six months and then come back. 0232 makes
that a team, the way the Americas team is one for CRE:

- **The team**, `saas-night-cover` ("SaaS Night cover"), typed `sre-abt`, so it
  is on the `SRE_SAAS` rota beside Apollo and Artemis. Nobody is a member: the
  people on it stay members of their own team.
- **The tag**, `SRE_NIGHT_COVER` "SaaS Night cover", SRE only, which moves
  somebody onto the team for a span (`moves_to_team_key`, worked there). It
  has no hours of its own (`shows_as_shift_code` is NULL): being on the team
  is the whole of it, and L1, L2 and L3 stay turns on `SRE_TZ3`, still one
  crew for the whole rota, and only those page. A lead marks it from the
  person's own row (**Move to SaaS Night cover**, with 3 / 6 month shortcuts
  for the end date) and ends it with **Back to Apollo**; the roster lists the
  person under the Night cover while the move lasts, with only their turns on
  the days, and under their own team after it.

What a move does, beyond what a Brazil rotation does (both rotas' rules are in
the schedule repository). A move between two teams of one rota is a move: the
person is on the Night cover for those days and nowhere else.

- **What they held on their own team over the move goes** -- day turns and
  regular hours, whoever set them -- each removal recorded in the history
  (`clearHomeTeamOver`). The slots it frees are left empty for a lead, and
  Case Paging readiness lists them.
- **Their TZ3 nights go with them**: a TZ3 turn on a night the move covers is
  filed under the Night cover, and so is any turn set for them on those days
  later, even from their own team's row (`fileTurnsWhereTheyAre`). If the move
  is cut short, what is left on the days it no longer covers goes back to their
  own team. Who is paged does not change -- the TZ3 crew is the rota's -- but
  everything of theirs is drawn, and cleared, on the one row they are on, and
  no view lists them on two teams.
- **It is not time away from the rota.** The pager's on-duty read and Case
  Paging's readiness treat a move to a team of the same rota as no absence at
  all, so a TZ3 night that starts the evening before the move and runs into
  it still pages them.
- **Their own team's lead keeps rostering them** (the Night cover has no lead):
  `TeamsShareRota` lets the home lead set turns on the Night cover's row, as
  well as end the move. Another team's lead cannot. Remove on the move, or on
  leave marked inside it, is the home lead's too (this also fixes Remove for
  the Brazil rotation).

**Generate month** takes the month's TZ3 crew from the Night cover when nobody
is chosen: everybody a move covers on a day of the month, working TZ3 only
while it lasts (a day of the month it does not cover is left for a lead). Their
nights are filed under the Night cover, and they get no regular hours on those
days. Lieu leave earned on the Night cover cuts the move for those days, as
leave a lead marks does, and regenerating without that lieu joins the move up
again. The portal's Generate month dialog no longer picks TZ3 people: it lists
who is on the Night cover that month.

## Special rotation (0322)

A lead (or the SRE rota admin) can switch `SRE_SAAS` to a special rotation for a
span of days: every day then runs like a weekend, on whichever weekend shape
the catalogue serves: **Day** (`SRE_WE_DAY`, 06:00–18:00) and **Night**
(`SRE_WE_NIGHT`, 18:00–06:00) once the Day/Night weekend is switched on, else
TZ1+2 (`SRE_WE_TZ1`, 06:00–21:00) and TZ3 (`SRE_TZ3`) -- instead of TZ1, TZ2 and
TZ3. The portal's Special rotation dialog names them and their hours from the
catalogue.

- **Stored on the rota**, no new table: `team_schedule_rota.special_starts_on` /
  `special_ends_on` (a NULL end runs until switched off). Served on the
  catalogue as `specialStartsOn` / `specialEndsOn`; set with
  `PUT /team-schedule/rotas/{code}/special-rotation {startsOn, endsOn}` (null
  `startsOn` switches it off).
- **Days already over are not re-read.** A new `startsOn` before today is
  refused (a running span keeps its stored start), as is an `endsOn` moved
  before yesterday; ending a running span yesterday is allowed. A span that
  ended before yesterday cannot be extended under its own start, which would
  make the ordinary days since its end special after the fact. Dates must be
  between 2000 and 2100. Switching the span off is always allowed: it is how a
  span is stopped, and the turns already set on its past days stay as stored.
- **A special day is a weekend for the rota's zoned windows**: `ApplyRange`
  skips a WEEKDAY window on it and accepts a WEEKEND one, the move
  materialisation uses `team_schedule_shift_works_on(shift, day)`, and paging
  readiness reads it the same way.
- **Generate month** gives a special weekday each team's Day L1/L2 on the
  weekend's day window (`SRE_WE_DAY`, or `SRE_WE_TZ1`), the shared night crew on
  its night window (`SRE_WE_NIGHT`, or `SRE_TZ3`) and the L3s; no TZ1/TZ2 turns, no regular
  hours and no lieu leave. A TZ1 or TZ2 turn set by hand on a special weekday
  is kept, like every hand-set turn, and fills its team's Day slot for its tier
  (`saasClashesWithHand`), so nobody is generated on top of it. Not on a
  weekend, special or not: the weekend crew and the lieu its on-call earns are
  generated as usual.
- **Paging is unchanged**: it reads who holds a tier at the instant, so turns on
  the Day and Night windows are paged as they are at a weekend.
- Switching does not change turns already set: regenerate every coming month
  the old span or the new one touches (moving a December-January span to
  February needs all three; switching it off needs the months it covered).
- **Generate month plans against the span it read.** The write carries that
  span and is refused (409, "generate it again") if the stored span differs
  once it holds the rota's lock, as an import is.
- **Everything that asks "is this window worked today" agrees**: the rota
  import's overlap check (`worksOn`) and its leave cutting
  (`cutLeaveUnderAssignment`) read a special day as a weekend too, so an import
  never cuts leave for a turn `ApplyRange` then skips. A move's rows are
  removed from a day its window stops being worked.
- **The span cannot move under an import.** Switching it takes the rota's
  generator lock (`RotaGeneratorOwner`), which an import and Generate month
  hold for their whole write; an import also carries the span its file was
  checked against and is refused (409) if the stored one differs once it holds
  the lock. A switch does the same: it carries the span its checks read and is
  refused (409) if another switch replaced it first.
- **The portal names a special day's zones as at a weekend**, by the weekend
  crew the catalogue serves: "Day" / "Night" once the Day/Night weekend is on
  (`SRE_WE_DAY` / `SRE_WE_NIGHT`), "TZ1+2" / "TZ3" before it (`zoneLabelOn`,
  `saasWeekendCrews`). Only the special rota's own zones change: IaaS's zones
  (`IAAS_D`, `IAAS_N`), shown on the same SRE roster, keep their weekday, as
  on the server, where a day is special only for a zone of the rota that has
  the span.
  This Week edits a special day the same way: the weekend crew's tiers get
  rows (kept in an empty week while editing) and nobody is added to a weekday
  zone there, though a weekday turn set before the span can still be taken
  off. Taking someone off sends `emptyOtherDays`, as the roster's Clear does,
  so a special day is emptied instead of skipped.
- **Clear in the roster is decided per day**: over a span, a day its standing
  window is worked on goes back to it and a special day for a zoned window is
  emptied. It is one `ApplyRange` with the standing window and
  `emptyOtherDays`, which empties the special days the window is not worked
  instead of skipping them, so the server writes the whole span in one
  transaction, all or nothing. A plain weekend is still skipped, so a Clear
  over Mon-Sun leaves the weekend turns as `main` did, and a span that starts
  on a weekend is still emptied with `""`.
- **The daily worklog report is not changed**: it narrows to the weekend crew
  on Saturday and Sunday only, not on a special weekday. The special rotation
  is one rota's shape (`SRE_SAAS`), while the daily covers every team, and on a
  weekday it lists the whole roster anyway, so the SaaS crew is in it.
- **Deploy**: migration 0322 must run before this entity-service is deployed.
  The catalogue query reads `special_starts_on` / `special_ends_on`, and without
  them the Team Schedule page, Generate month, import and paging fail.

## Who may read and change each family

There are three rota admins, one per family: `cre_rota_admin`, `sre_rota_admin`
and `sme_rota_admin`. No schema change: the family of a team is read from
`team.type`, as everywhere else.

| Role (in CRE, SRE or SME) | Reads | Writes, updates, deletes |
|---|---|---|
| Engineer | every family | nothing |
| Rota Manager | every family | their own team's rotations, leave and allocations |
| Team lead | every family | their own team |
| Rota admin | every family | their own family's teams |
| CRE head, CS head | every family | every CRE team, as a CRE rota admin |

- **The CRE head and the CS head** (team position `cre_head` / `cs_head` on
  any team, internal staff) count as CRE rota admins without holding the role:
  every CRE team's rota, the CRE tags, CRE's rota managers on Rota Settings, and
  on Case Paging the responders and Team leads of every CRE team. Who holds a
  position -- the America lead, Americas Team leads, the CRE and CS heads --
  keeps its own rules (a CRE rota admin or the portal admin), so a head cannot
  appoint the head above them. Neither runs an SRE or SME rota by being a head.
- **Reads are not limited by family**, for anyone: the catalogue, turns, leave,
  on-duty, edit markers and every Case Paging chain.
  The one exception is in the CSM portal backend, not here: a caller holding only
  `product_team` reads the catalogue, turns, leave, allocations, public holidays
  and edit markers of the SME teams they belong to, and nothing else.
- **Writes** go through `requireRotaWriter`: a lead edits their own team, a rota
  admin the teams of their family, a rota manager their own team.
- **A rota manager is not a lead.** The tags, Generate month, Case Paging and
  paging numbers keep their own rules, which do not include a rota manager.
- **Absence kinds** (`schedule_tag_family.go`): a kind is stored for its
  creator's family (`team_schedule_absence_kind.family`): a rota admin's, or the
  family of the rota teams a lead leads. A portal admin may add one for any
  family or shared (no family). Kinds added before families were, and not
  backfilled by migration 0282, stay shared. Deleting (`tagDeleteScope`), only a
  custom kind nothing uses:
  - a portal admin: any kind, even one who is also a rota admin or a lead;
  - a rota admin: their own family's kinds and the shared ones;
  - a lead who is neither: their teams' families' kinds, never a shared one;
  - a lead of a team that works no rota: none (`errNoTagFamily`).

## Rota access (0225)

The Team Schedule's **Rota Settings** tab (called Rota access until the SME teams, reminders and holidays moved in), next to Alert Settings, is where rota
admins and rota managers are granted and taken back.

- **Rota admin** (`cre_rota_admin`, `sre_rota_admin`, `sme_rota_admin`, stored
  in `user_role`): edits every team in one family. Granted and removed by a
  **CSM admin** only.
- **Rota Manager** (`team_schedule_rota_marker`, one row per person and team):
  marks one team's rotations, leave and allocations, and nothing else. Granted
  and removed by a CSM admin for any team, or by a family's rota admin for that
  family's teams. Only a member of the team can be named, and the grant stops
  counting the moment they leave the team or stop being internal staff; the tab
  then lists it as inactive so it can be removed. The grant was first called
  "rota marker", and only the name people read changed: the table, the API
  paths (`/team-schedule/rota-access/markers/...`) and the code still say
  marker.
- **Team members** (`PUT`/`DELETE /team-schedule/teams/{teamKey}/members/{userId}`):
  added and removed by a CSM admin for any team, by a family's rota admin for
  that family's teams, and by the **lead or a Rota Manager (marker) of an SME
  team** for their own team. A CRE or SRE lead or Rota Manager may not
  (`memberLeadFamilies`); a Rota Manager who leads nothing gets the tab with
  Team members only. Only an engineer is added; a
  lead or a Case Alerts responder is not removed by a lead (nor by a rota
  admin). `GET /team-schedule/rota-access` says which in `memberFamilies` and,
  for a lead or Rota Manager, `memberTeams` (the SME teams they lead or mark).
- **A CSM admin is the CSM Portal admin**: a caller whose token's `roles` claim
  holds one of `AUTH_ADMIN_ROLES`, matched exactly. It is the same variable,
  with the same value, that csm-portal-backend reads; entity-service reads it
  too, so set it on both. Nothing about how the portal uses it changes, and the
  portal still gates the rota admin routes with `PermAdmin`.
- **Only active internal staff** can be granted either, as before for rota
  admins: a grant to anyone else is refused rather than stored.
- **Audited.** Every grant and removal is in `team_schedule_audit`, with the
  caller as actor: the marker table through the usual trigger, and `user_role`
  through a trigger that records only the three rota admin roles.
- `GET /team-schedule/my-lead-teams` also returns `markerOnlyTeamKeys`, the
  teams held only as marker, so the page offers Generate month, the tags and
  Case Paging only where the reader leads the team or runs its family.

## Responders on a rotation (0391)

A Brazil rotation (`ALLO_BR`, or any kind whose `moves_to_team_key` names a CRE
team on the chain) moves someone onto Americas for a span without making them a
member. Case Paging still offers them as an Americas L0 responder:

- **Listed** under Americas on their own membership (`homeTeamKey`/`homeTeamName`
  on the row; `rotationMembers`): an engineer or sub lead of a CRE team with a
  current or coming span onto it (not a member of it), or holding its slot
  already (so a slot stays visible and clearable after the span ends or after
  they are made a member). Never one of its leads. Picking checks the home team
  is a CRE ABT or CRE team too.
- **Picked** with `PATCH .../members/{id}` `{responderRank, teamKey}`: the slot
  is held on the home row, `team_member.alert_tier` with `alert_tier_team_id` =
  that team. The unique index is on `COALESCE(alert_tier_team_id, team_id)`, so
  the home team's own slot of the same rank is a different one. Who may pick is
  that team's rule (`canSetResponders`).
- **Paged** as that team's: the team-members read reports the slot under that
  team when tiers are asked for (as csm-notification-service asks), and the
  readiness check counts it there. A plain member list (Rota Settings) is
  unchanged.
- **One slot per person**: their own team's or the rotation team's, never both
  (409 naming the other), across all their memberships: a lent slot needs every
  other membership free, an own slot (Case Paging or Rota Settings) needs none
  holding a lent one. Both writes lock all the person's memberships first, in
  id order (`oneSlotWithALentOne`), so two at once cannot both pass. Two
  people's slots swapped at once can still deadlock; the write is retried
  (3 tries, then a 409). Being made a lead or head of the team (Case Paging's
  role change or the team's assign lead) clears the lent slot for it; assign
  lead also clears the promoted row's own slots (a lead holds none) and is
  retried on a deadlock like the paging writes. A lend checks again, under the
  person's lock, that they are not a member of the team. Own slots on two
  teams are left as before. A promotion clears it; Rota Settings keeps it on a
  role change. Memberships, rotas and the worklog are untouched.

## Case Alerts settings (0233)

The chat rooms, the ServiceNow group routes and the rest of the paging
ladders' settings can be kept here and changed on the Alert Settings tab, instead
of a Choreo secret and csm-notification-service's YAML file mount. Only what
decides whether paging runs and what it may cost -- the switches, the channel,
the safety caps, `phones.source`, test calls and the SME page -- stays in the
file (`scripts/csm-compose/paging-alert.minimal.yaml` is that small file).
**Each family's settings are its own** (0237, 0238): CRE's chat room,
redirects and ladder values; SRE's team rooms, redirects and ladder values;
SME's team rooms and ladder values (timing, teams, on leave, closing message).
With `PAGING_CONFIG_SOURCE` unset csm-notification-service uses everything
saved, over the file's, at its next start; what is not saved keeps the file's,
so nothing changes until somebody saves. `off` uses none of it. No setting is
needed on either service. A saved SME room is used even when the file lists no
SME rooms (`sme.teamChats`); every SME team without one keeps `sme.chat`.

- **Rooms** (`paging_chat_room`), shown as *Team routing*: the CRE and SRE
  shared rooms, an SRE team's own row (Apollo, Artemis, IaaS) and, since 0237,
  an SME team's (no shared SME room, teamless or channel). A team row
  may be marked *teamless* (it also gets the cards of an incident with no SRE
  team), and may set how that team's alerts go out: chat, call, both or log.
  A team never does more than its ladder -- the ladder's channel stays in the
  alert service's file and is the ceiling -- and a row can hold a channel
  without a URL of its own.
- **Webhook URLs** (`paging_chat_secret.webhook_url`) are write-only and, since
  0237, stored as saved: no key is needed. People see a hint (space id and the
  token's last characters); the URL never reaches a browser, a log or the audit
  history -- that table has no audit trigger. Anyone who can read the database
  or a copy of it can read the URLs and post into those spaces; accepted, the
  database being internal. A URL sealed before 0237 opens only where
  `CASE_ALERTS_SECRET_KEY` is set, and saving it again stores it plainly.
- **Routes** (`paging_group_route`): a ServiceNow group to a team, or (SRE) a
  default group to a rota such as `SRE_SAAS`.
- **Ladder values** (`paging_ladder_value`): one row per other key of the file's
  `cre:` or `sre:` section -- the teams (`teams.abts`, `teams.americas`, ...),
  the heads (name and email; the phone comes from their profile), which
  incidents start a ladder (`trigger.*`), how it climbs (`alertDuty.*`,
  `onLeave`, ...) and the SRE clock (`timing.*`), as JSON in the file's shape.
  Each key has its limits (for example `timing.interval` 1m to 30m), checked on
  save; a set of values is saved together or not at all. The list is
  `caseAlertValueSpecs` in `internal/service/case_alert_ladder_values.go`, and
  csm-notification-service's `caseAlertKeys` must match it.
- **What is in use:** in shadow or db mode the alert service reports each
  ladder value it runs with and whether it came from the file or from here. The
  tab shows it next to what is saved, and *Copy what's in use* saves the file's
  values here in one go -- the first step of moving to the small file. What
  only the file sets (on/off, channel, safety caps, where numbers come from) is
  reported too and shown read-only; allowed numbers as a count only.
- **Who:** seeing a family's settings and changing them go together, and
  another family's are never sent. CRE: the CRE rota admin and the CRE and CS
  heads. SRE (SaaS and IaaS): the SRE rota admin. SME: the SME rota admin. A CSM
  admin (`AUTH_ADMIN_ROLES`) or portal admin, or anybody with all three rota
  admin roles: all three. Team leads see who gets alerts, not the settings.
- **Test card:** entity-service posts a short card to the saved URL and records
  delivered or failed; one per room every two minutes. entity-service needs to
  reach `chat.googleapis.com` for this.
- **csm-notification-service** reads `GET /team-schedule/case-alerts/settings/runtime`
  (any internal service client; `CASE_ALERTS_RUNTIME_CLIENT_IDS`, when set,
  narrows it; a person's token is refused) at start-up only, and reports what
  it loaded on `PUT .../applied`.
  `paging_config_revision` tells "saved" from "running".
- **Audited:** room, route and ladder value changes go to `team_schedule_audit`
  with the caller as actor.

Settings on entity-service, all optional: `CASE_ALERTS_ENVIRONMENT` (a label
such as `staging`), `CASE_ALERTS_RUNTIME_CLIENT_IDS` (narrows who may read the
URLs), and `CASE_ALERTS_SECRET_KEY` / `_KEY_ID` (only to open a URL sealed
before 0237).

## SME leads for CRE case Git issues (0311)

The Alert Settings SME tab: who is called when a CRE engineer opens a **P0** Git
issue from a case (or a P1-P3 one, when switched on). Separate from the SRE -> SME incident page (which pages the
SME rotas through `paging_ladder_value` / `SPECIALIST_HANDOFF_CONFIG`).

- **Teams.** Integration, API Management and Identity & Access Management, keys
  `integration`, `api-management`, `iam`, typed `sme-integration`, `sme-apim`,
  `sme-iam`. They are CRE-flow teams: the Alert Settings route and room options
  leave out every team in `sme_git_issue_team`.
- **The SME roster (0321).** Each of these teams has its own SME rota
  (`SMEG_<hash>`, family SME, one per team type) with two windows worked every
  day, Day 09:30-18:30 and Night 18:30-09:30 Sri Lanka time, both escalation
  windows with no fixed tier: a turn holds L1, L2 or L3. The rota makes the
  team a rostered team, so it shows on the Roster; its people there are its
  `sme_git_issue_member` rows of active internal users (a `sme_git_issue_lead`
  is marked lead), and they count as on the team for the rota checks
  (`UserInTeam`). Its leads lead it on the Team Schedule (`LeadsTeam`,
  `LeadTeamsFor`, `LeadFamiliesFor`), and a member's Rota Manager grant is
  active (`RotaMarkerTeamsFor`, `ListRotaMarkers`). The ordinary team member
  writes (`PUT` / `POST .../teams/{teamKey}/members/...`) refuse these teams
  (409, `sme_git_issue_team`): their people stay out of `team_member`. A turn
  write (create, range, swap) holds the person's member row and is refused
  (409, `sme_team_not_member`) when they are no longer an active member, so a
  turn written while they are being removed is either refused or taken off by
  the removal. The paging readiness
  check reads the team like any SME rota team (a missing L1 is an error, a
  missing L2 or L3 a warning). The worklog report leaves out every turn on these
  teams (rostered, weekend crew and rotation turns), so an SME is never a
  worklog person through this rota. `team_schedule_ensure_sme_git_issue_rota
  (team, actor)` adds whatever of a team's rota, zones and windows is missing;
  0321 runs it for the existing teams and `POST .../teams` for a new one, in the
  same transaction. Codes are derived from the team id, and one held by another
  rota's row stops it with an error. The zones are `G<5 hex>_D` / `_N` (8
  characters at most): the Roster puts any zone ending `_D` / `_N` in its shared
  Day and Night columns, so another suffix would get a column of its own per
  team, headed by the code. csm-notification-service calls whoever holds
  each level at that level's call time (L1 at the first wait, L2 and L3 an
  interval apart) and falls back to the team's leads when nobody is rostered or
  nobody holds L3. It calls only people the catalogue lists as the team's
  members: a turn kept past a removal, or held by someone who left or became
  external, is left out of selection as if the level were empty. So an empty
  L1 or L2 is skipped as usual; the leads are called only under the fallback
  rules above (nobody rostered, nobody holding L3, or the roster unreadable).
- **Team by repository.** `sme_git_issue_team` maps each team to the one
  repository it owns (`owner/repo`, unique ignoring case); its products are the
  `product_repo_mapping` rows filed in that repository.
- **Adding a team.** `POST .../teams` (`name`, `key`, `repository`) adds a team
  of type `sme-<key>` and maps the repository; a key held by any team, a type
  `sme-<key>` another team or rota already has (it would share that rota: key
  `apim` next to the team typed `sme-apim`), or a repository another team owns
  (all ignoring case), is a 409 (`sme_team_taken`). `PATCH .../teams/{teamKey}` renames it or re-points its
  repository; the key never changes. Re-pointing is refused (409,
  `sme_team_scoped_leads`, naming them) while a lead is called for a product
  the new repository has not got. There is no delete yet.
- **Members (0313).** `sme_git_issue_member` (team, user): the people who may be
  made the team's lead. A table of its own, not `team_member`, which rotas,
  timesheets, approvals, escalations and profiles read. `PUT` / `DELETE
  .../teams/{teamKey}/members/{userId}`: only an active internal user; a repeat
  add changes nothing; a lead is not taken off (409, `sme_member_is_lead`) until
  removed as a lead. A removal also takes the member's upcoming turns on the
  team's SME roster (`removeUpcomingTurns`, a DELETED activity row each).
  0313 made every existing lead a member, then made each
  lead row reference its member row, so the rule holds even when the two
  writes race.
- **Leads.** `sme_git_issue_lead` (team, user, `products`): empty `products` is
  all of the team's products. Only a member of the team can be a lead (409,
  `sme_lead_not_member`, otherwise), and only while they stay an active
  internal user: the list (and so the calls) leaves out a lead who is no longer
  active or internal, keeping the row for their return. A product must be one
  of the team's; the write locks the team row (as a repository change does)
  and checks the products again against the current repository (409,
  `sme_team_repository_changed`). For an issue's product, the leads named for
  it are called, else the all-products leads, else nobody.
- **Settings.** One row, `sme_git_issue_setting`: `enabled` (default off),
  `channel` (`call` / `both` / `log`; `both` also posts a Chat card at each
  level in the team's own space, `team.chat_webhook_url`),
  `initial_wait_minutes` (0-60, default 10),
  `interval_minutes` (1-30, default 10), `rounds` (always 3: the roster's L1,
  L2, L3; a value sent is ignored), `priorities` (0323, default `{P0}`: the Git
  issue priorities that call; P0 always, P1-P3 when switched on on the Alert
  Settings SME tab, with the same timing, roster and stop rule; a save without
  it keeps the stored set). Kept out of
  `paging_ladder_value` on purpose: csm-notification-service decodes those
  values strictly, and an unknown key there would make it refuse every saved
  setting. That P0 always calls, and what stops the calls, are rules, not
  settings. Besides the issue's own state (below), a linked case that is
  closed or has a solution proposed stops them: csm-notification-service reads
  the case's `state` from `GET /cases/{id}`.
- **API.** `GET /team-schedule/sme-git-issue-alerts` (internal staff: teams,
  leads with `hasPhone`, settings, `canEdit`); `PUT .../settings` (every field
  but `rounds` and `priorities` required); `PUT` / `DELETE .../teams/{teamKey}/leads/{userId}`. Changes are
  for a portal admin (an admin role on the token is enough, as elsewhere), an
  SME rota admin or the CS head, with a user token. A blank `teamKey` is a 400.
  The settings `PUT` may carry `expectedUpdatedOn`, the `updatedOn` the edit was
  based on: if someone saved since, nothing is written and the answer is a 409
  (`sme_settings_changed`) naming who, so one admin's save never silently
  overwrites another's. The portal sends it; without it the save always writes.
  The four tables are audited.
- **The Git issues (0312).** The CSM portal backend records each issue it
  files from a case (a case-like work item; any other id is a 404) with
  `POST /cases/{caseId}/github-issue-records` (the
  engineer's own token; `case_github_issue`, one row per repository and number,
  a repeat answers 200 and changes nothing). A new record is published as
  `case.github_issue_opened` on the operations topic (`SRE_EVENT_HUB_TOPIC`).
  The event is queued in `event_outbox` (entity type `case_github_issue_opened`,
  keyed by the case, the payload as the snapshot) in the same transaction as the
  record, then published at once; the engineer's answer never waits on a retry.
  A failed publish stays queued: `CaseGitIssueOpenedDrainer` tries it again
  every 30 seconds with the outbox backoff, and a repeat record of the issue
  tries it at once, until it is published or parked after 10 tries (about two
  hours, past which the call would come too late). Without the operations topic
  nothing is queued. The consumer drops a repeat, so publishing twice is safe.
  csm-notification-service reads the GET above and calls for a P0, or for a
  P1-P3 switched on in the settings (its `flows/sme.flow.yaml` and `priorityOn`).
- **Issues seen on GitHub.** An issue also calls when it was not filed
  from a case: the GitHub webhook (`operations/csm-webhooks/github` ->
  `POST /github/deliveries`) shows an issue opened with a priority label
  (`Priority/Immediate(P0)` to `Priority/Low(P3)`; the highest of several), or
  given one later, in a repository an SME team
  owns, and the same event is queued, carrying the case if the portal recorded
  the issue and none otherwise (`caseId` empty, `openedBy` `github:<login>`,
  keyed by `md5("github-issue:<repo>#<n>")`). The calls are timed from when the
  webhook came. Other labels, closed issues and comments start nothing. The
  consumer calls each issue once, so an issue filed from a case (its record and
  its webhooks) is called once; when the case's event comes after the GitHub
  one, the calls adopt the case for their notes. With no case, the calls are
  recorded in csm-notification-service's logs only. Each SME repository needs
  the webhook (Issues events) set up, and entity-service the GitHub integration. Only the backend's engineering-service path
  records issues; this service's own `POST /cases/{id}/github-issues` (customer
  repository sync) does not.
- **What stops the calls, from the webhook (0315).** The calls stop when the
  issue is closed, or assigned and "In Progress" on a project board. Two
  webhooks feed it, recorded by `WithSMEGitIssueStateRecorder` in front of the
  P0 trigger: each SME repository's `issues` (and `issue_comment`) deliveries
  give the issue's node id, state, author and assignees in
  `sme_git_issue_state` (replaced by a delivery with a newer `updated_at`, so a
  late one never puts back an old state; GitHub's timestamps are whole
  seconds, so for an equal one only what both say is kept: the assignees both
  name, and closed only when both say closed; a tie never adds a reason to
  stop); the GitHub
  organization webhook's `projects_v2_item` deliveries (GitHub sends board
  events to no repository webhook) give the issue's items on project boards in
  `sme_git_issue_board_item` (still on the board or not: deleted / archived
  mark it removed, restored / created / converted put it back) and the
  **Status** field's option name in `sme_git_issue_board_value` (the field
  named "Status", ignoring case and leading or trailing spaces, so `Sta tus`
  is another field; another field's edit records that field's name, so a
  Status field renamed away stops counting at its next edit, and its value in
  `updated_at` order: for a recorded issue it is stored like a Status edit, so
  an older "In Progress" delivered after it cannot come back once the field is
  named Status again; for an issue not recorded yet it only updates a value
  already held, so the organization's other boards hold nothing new; an
  edit with no field name is logged at WARN, ids only). A field's name is kept
  per field in `sme_git_issue_board_field` (0324), ordered by `updated_at`: an
  older delivery never renames it back, a Status edit older than a rename never
  restores the name, and at one second it stays Status only when both say
  Status, in either arrival order. A **draft** item's Status edits are held
  under the item (`draft:<item id>`) and move to the issue when the draft is
  `converted`, so a draft set In Progress keeps it as an issue; they expire
  like other held rows. The conversion is kept for 3 days in
  `sme_git_issue_board_conversion` (0324), so a draft edit delivered after the
  conversion goes to the issue. A board
  item names its issue by node id. An event for an issue not yet in
  `sme_git_issue_state` is held in `sme_git_issue_board_pending` (0322) and
  applied, in arrival order, when the issue's first delivery is recorded
  (GitHub does not deliver in order); the organization's other boards are only
  held, and a held row older than 3 days (GitHub's redelivery window) is
  deleted, and never applied when its issue arrives later. Each is ordered by
  the item's `updated_at`, and an edit never puts back a removed item. Two
  events at the same second cannot be ordered, so the result does not depend
  on their arrival order: the item stays removed if either says removed, and a
  value stays only if both agree (else it is cleared, so not In Progress). A board edit with no value in `changes.field_value.to`
  is logged at WARN (ids only) and records nothing. A failed write fails the
  delivery before anything else runs, so GitHub shows it failed and a
  redelivery records it. `GET /sme-git-issues/status?repository=&number=`
  (service credential only) answers `{found, closed, inProgress, taken,
  takenBy, assignees, updatedOn}`: `inProgress` = an item still on its board
  with its Status field set to "In Progress" (any board, ignoring case and spaces),
  `taken` = that and an assignee, `takenBy` = the first assignee.
  csm-notification-service's stop check reads it. An issue with no delivery
  is `found: false` and the calls go on.
- **Why 0152–0156.** 0141–0150 are claimed by the open RLS work in #2094, and
  upstream's 0151 already sits after that range, so these follow it. The
  numbers have not been checked against `operations/csm-sync-service`, which
  owns `team` and `role`; confirm 0152 and 0156 are free there before
  production.
- **The sync must never need to change `team.key`.** It cannot today, because
  it does not know the column exists. If it ever writes `key`, that value wins
  over the trigger.
- **`team_schedule_audit.changed_at`** breaks the `_on` suffix convention.
  entity-service reads the column by that name, so renaming it is a code
  change as well as a migration.

## Rota import (SRE and SME)

A whole SRE or SME rota for a period, written from one JSON file:
`POST /team-schedule/rotas/{code}/import` (and the same path on the CSM portal
backend, `PermWrite`). `?dryRun=true` runs the import and rolls it back, so the
answer is exactly what it would do. No schema change: every entry goes through
the picker's own rules (`applyRangeTx` / `applyAbsenceTx`, the transaction-taking
cores of `ApplyRange` / `ApplyAbsence`), all inside one transaction, so the file
lands whole or not at all.

In the CSM portal, the roster of an SRE or SME rota offers **Import rota** (next to
Generate month) to anyone who may edit one of its teams: choose the file, Preview
(a dry run), then Import. The dialog checks the file is for the rota on screen and
offers a template as a download, built from the catalogue for that rota: next month
in `merge`, every window of the rota's zones (each tier separately where the window
leaves it open) on the rota's own teams (never a team a move sends people to), no two
entries on one tier of a zone on a day, and every kind of time away offered on its
family. The emails are placeholders to replace with team members'. It lists exactly
the codes the database it came from accepts, custom tags included.

The standard structure, schema version 1:

```json
{
  "schemaVersion": 1,
  "family": "SRE",
  "rotaCode": "SRE_SAAS",
  "period": { "from": "2026-11-01", "to": "2026-11-30" },
  "mode": "replace",
  "assignments": [
    { "email": "user1@example.com", "teamKey": "apollo",  "shiftCode": "SRE_TZ1_L1", "from": "2026-11-02", "to": "2026-11-06" },
    { "email": "user2@example.com", "teamKey": "apollo",  "shiftCode": "SRE_TZ1", "tier": "L2", "from": "2026-11-02", "to": "2026-11-06" },
    { "email": "user3@example.com", "teamKey": "artemis", "shiftCode": "SRE_TZ2_L1", "from": "2026-11-02", "to": "2026-11-06" },
    { "email": "user4@example.com", "teamKey": "artemis", "shiftCode": "SRE_TZ2", "tier": "L3", "from": "2026-11-02", "to": "2026-11-06" },
    { "email": "user5@example.com", "teamKey": "apollo",  "shiftCode": "SRE_TZ3", "tier": "L1", "from": "2026-11-02", "to": "2026-11-08" },
    { "email": "user6@example.com", "teamKey": "apollo",  "shiftCode": "SRE_WE_TZ1", "tier": "L1", "from": "2026-11-07", "to": "2026-11-08" },
    { "email": "user7@example.com", "teamKey": "artemis", "shiftCode": "SRE_TZ1_REGULAR", "from": "2026-11-02", "to": "2026-11-27" }
  ],
  "absences": [
    { "email": "user2@example.com", "teamKey": "apollo",  "kindCode": "ANNUAL_LEAVE", "from": "2026-11-16", "to": "2026-11-20" },
    { "email": "user5@example.com", "teamKey": "apollo",  "kindCode": "SRE_NIGHT_COVER", "from": "2026-11-01", "to": "2027-01-31" },
    { "email": "user8@example.com", "teamKey": "artemis", "kindCode": "ALLO_EXT", "allocatedTo": "Example Customer", "from": "2026-11-09", "to": "2026-11-13" }
  ]
}
```

| Field | Rule |
|---|---|
| `schemaVersion` | `1` |
| `family`, `rotaCode` | `SRE` or `SME` and a rota of that family (`SRE_SAAS`, `SRE_IAAS`; `SME_ASGARDEO`, `SME_CHOREO`, `SME_BIJIRA`, `SME_DEVANT`, `SME_CLOUD_AGENT`, `SME_CLOUD_CORE`, `SME_MOESIF`, `SME_U2`, `SME_B_CENTRAL`); `rotaCode` must equal the path's `{code}`. CRE has no importable rota |
| `period` | `YYYY-MM-DD`, both ends inclusive, at most a year |
| `mode` | `replace`: first remove every assignment of the rota's teams dated inside the period, except the shifts a move derives (`source` MOVE, e.g. the SaaS Night cover), and cut the time away of each person in the file on the days their entries are worked (`leaveWrittenOver`); a move is never cut. `merge`: keep them; each entry replaces only what the picker would |
| `email` | resolved against the team schedule's members (case-insensitive); unknown, or shared by two users, is refused |
| `teamKey` | a team on that rota (`apollo`, `artemis`, `saas-night-cover`; `iaas`; each SME rota's own team, e.g. `moesif`) |
| `shiftCode` | a window of one of the rota's zones; `SRE_WE_TZ2` is retired and refused |
| `tier` | on an escalation window that does not fix one (`SRE_TZ1`, `SRE_TZ2`, `SRE_TZ3`, the weekend `SRE_WE_TZ1`, `SRE_IAAS_DAY`, `SRE_IAAS_NIGHT`, and each SME rota's Day and Night, e.g. `SME_MOE_DAY` / `SME_MOE_NIGHT`), required; none on regular hours; `SRE_TZ1_L1` / `SRE_TZ2_L1` take only L1. TZ3 is one crew for the whole SaaS rota |
| assignment `from`..`to` | inside the period; days the window is not worked are skipped and reported |
| `kindCode` | a kind offered on the family (leave, `ALLO_INT`, `ALLO_EXT`, `ALLO_BR`, `RND`, `SRE_NIGHT_COVER`, `EXCLUDED`); retired kinds refused |
| absence `from`..`to` | must overlap the period; may run past it (a Night cover move of three months) |

**Who may.** Internal staff with a user token. Every entry needs a writer of its
team (`requireRotaWriterOverSpan`, the picker's own rule, Night cover moves
included), and a `replace` also needs a writer of every team of the rota, since it
clears them all: an Apollo lead can merge Apollo's rows, only an SRE rota admin (or
a lead of both teams) can replace the SaaS rota. The rule is asked once per team and
once per person and team, not once per entry. It is checked before the transaction,
as the picker checks it before its own: a lead changed in between is not seen.

**Refusals.** The file's own problems are checked first and listed together (up to
25), each named by its entry: `the rota file has problems: assignments[0]: nobody on
the team schedule has the email ...; absences[2]: ...`. That includes two entries
that would replace one another, by the picker's own rule: two turns for one person
and team on a day both are worked, in the same zone or at overlapping hours, or
regular hours twice (`assignments[3] overlaps assignments[1]: the same person on
SRE_TZ1_L1 and SRE_TZ1 on 2026-11-04 ...`), and two absences for one person over the
same days. Time away inside a move is allowed when the move comes first, which is how
the roster cuts a move around leave. A rule only the database can check (a tier
somebody else holds, a turn on another team at the same time) is not in that list:
it refuses the whole file at the first entry that breaks it (`assignments[4]: ...`),
status as the picker would give it, so a dry run can still be refused for one entry
after another.

**Concurrency and size.** The import takes the same advisory lock as "Generate
month" (`RotaGeneratorOwner(rota)`), so the two never interleave on one rota. The
lock is held for at most the request's own deadline (`REQUEST_TIMEOUT`, 60s by
default): a cancelled request rolls the transaction back and releases it. A file is
at most 1000 entries and 1 MiB (both entity-service and the CSM portal backend cap
the body). Imported rows are ordinary picker rows (source as `ApplyRange` writes
them, activity and audit recorded), so a later "Generate month" treats them as set by
hand. Each assignment a replace clears leaves a `DELETED` activity row, noted
"Cleared by a rota import (replace)", as a delete on the roster does.

**Time away under a replace.** After clearing the period, a replace takes the days
an assignment's window is worked out of that person's earlier time away filed on the
rota's teams (removed, shortened or split as the picker would, one call per run of
consecutive worked days), so a person the file puts on the rota is not also on leave.
A move (the Night cover) is never cut; it is where they work, not time off. The file's
own absences go in after every assignment, so none of them is cut, and they do not
take turns off the days they cover (as marking leave on the roster does not). Each cut
leaves a `TRIMMED` or `DELETED` absence activity row with the same note. A merge cuts
nothing. The response lists every cut in `leaveCuts` (the `assignments[]` entry, the
person, team, kind, the absence as it was, the days taken out and whether it was
removed, shortened or split), and the dialog shows all of it under the preview, so a
lead sees whose leave goes, and who is therefore on the rota on those days, before
pressing Import.

**Codes the roster legend shows** (SaaS; the catalogue of the database decides, so
download the template from the environment you import into):

| Legend | In the file |
|---|---|
| L1 | `SRE_TZ1_L1` / `SRE_TZ2_L1` (no tier), or `SRE_TZ1` / `SRE_TZ2` / `SRE_TZ3` with `"tier": "L1"` |
| L2, L3 | `SRE_TZ1` / `SRE_TZ2` / `SRE_TZ3` with `"tier": "L2"` / `"L3"` |
| TZ1 Weekend TZ1 | `SRE_WE_TZ1` with a tier (the weekend TZ1+2 crew), until the Day/Night switch |
| Weekend Day / Weekend Night | `SRE_WE_DAY` / `SRE_WE_NIGHT` with a tier, once switched on (Night is one crew for the rota) |
| TZ3 escalation | `SRE_TZ3` with a tier |
| SUP regular hours | `SRE_TZ1_REGULAR`, `SRE_TZ2_REGULAR`, `SRE_TZ3_REGULAR` (no tier) |
| AL, HD-AM, HD-PM, LL, SAB | `ANNUAL_LEAVE`, `HALF_DAY_LEAVE_MORNING`, `HALF_DAY_LEAVE_EVENING`, `LIEU_LEAVE`, `SABBATICAL_LEAVE` |
| RnD, ENG, NC | `RND`, `ENG`, `SRE_NIGHT_COVER` |
| CUS-ON, CUS-OFF, Mig | `CUSTOMER_ONSITE`, `CUSTOMER_OFFSITE`, `MIGRATION` where a database has them active on SRE; the migrations retire the first two and offer the third on CRE only, and a tag added in the portal takes a code made from its label, so read them off that environment's template |

## 5. Known gaps

- **Why 0152–0156.** 0141–0150 are claimed by the open RLS work in #2094, and
  upstream's 0151 already sits after that range, so these follow it. The
  numbers have not been checked against `operations/csm-sync-service`, which
  owns `team` and `role`; confirm 0152 and 0156 are free there before
  production.
- **The sync must never need to change `team.key`.** It cannot today, because
  it does not know the column exists. If it ever writes `key`, that value wins
  over the trigger.
- **`team_schedule_audit.changed_at`** breaks the `_on` suffix convention.
  entity-service reads the column by that name, so renaming it is a code
  change as well as a migration.

## Change log

- **0391 Responders on a rotation.** `team_member.alert_tier_team_id` (nullable,
  references `team`), a check that it is never the row's own team and needs a
  tier, and `team_member_alert_tier_unique` rebuilt on
  `(COALESCE(alert_tier_team_id, team_id), alert_tier)`. Re-runnable; no row
  changes. See "Responders on a rotation".

- **Catalogue says who is active (no migration).** Each catalogue `members` and
  `heads` entry carries `isActive` (`"user".is_active`; no recorded state counts
  as active). Nobody is dropped, so the roster still shows somebody who left;
  csm-scheduled-tasks leaves inactive leads off the rota-not-complete emails.
  Each team also carries `leads`: every `lead` and `americas_team_lead` holder,
  with no management filter, because somebody who leads one team and holds a
  management role on another is in neither its `members` nor its `heads`.
- **Product SME roster: access and board ties (no migration).** Product SME
  leads lead their team and members' Rota Manager grants work; only active
  internal members are on the roster or called; turn writes hold the member
  row against a removal; a new team's type may not be taken; the team member
  writes refuse these teams. Board events at the same second fail toward the
  calls going on, held events past 3 days are not applied, a renamed Status
  field stops counting, and a draft's Status carries over on conversion.
- **0322 SME Git issue board events held.** `sme_git_issue_board_pending` (one
  row per board event whose issue is not recorded yet; deleted when applied or
  after 3 days), written only by GitHub's webhooks, so not audited. Additive
  and re-runnable; see "What stops the calls, from the webhook".
- **0321 SME Git issue team rotas.** The function
  `team_schedule_ensure_sme_git_issue_rota` and, for every team in
  `sme_git_issue_team`, a rota with a Day and a Night window. Additive and
  re-runnable; see "The SME roster" under "SME leads for CRE case Git issues".
- **0315 SME Git issue state from the webhook.** `sme_git_issue_state` (one row
  per lower-case repository and issue number, with its node id),
  `sme_git_issue_board_item` (one row per board item of such an issue) and
  `sme_git_issue_board_value` (one row per item and single-select field),
  written only by GitHub's webhooks, so not audited. Additive and re-runnable; see "What stops the calls,
  from the webhook".
- **0313 SME team members.** `sme_git_issue_member` (team, user, unique
  together, audited), with every existing lead added as a member. Additive and
  re-runnable.
- **0312 Git issues filed from a case.** `case_github_issue` (one row per
  repository and number, audited), recorded by the CSM portal backend; a new
  row publishes `case.github_issue_opened` on the operations topic, queued in
  `event_outbox` so a failed publish is retried. Additive and re-runnable.
- **0311 SME leads for CRE case Git issues.** Adds the three `sme-*` product teams (`sme-integration`, `sme-apim`, `sme-iam`)
  (only when no team holds the key), `sme_git_issue_team` (seeded with the three
  repositories), `sme_git_issue_lead` and the one-row `sme_git_issue_setting`,
  all audited. Re-runnable; see "SME leads for CRE case Git issues".
- **Rota import: replace cuts leave, template from the catalogue (no migration).** A `replace` also cuts the time away of each person in the file on the days their entries are worked (never a move); the response counts it as `leaveWrittenOver` and lists each cut in `leaveCuts`. `merge` is unchanged. The downloadable template is built from the catalogue for the rota on screen. `cutAbsencesTx` is the absence-cutting core `ApplyAbsence` and the import share.
- **Rota import (no migration).** `POST /team-schedule/rotas/{code}/import` writes a whole SRE rota for a period from one JSON file (schema version 1, people by email), all or nothing, `?dryRun=true` to preview; see "Rota import (SRE)". `ApplyRange` / `ApplyAbsence` were split into a transaction-taking core and a begin/commit wrapper so the import reuses their rules unchanged.
- **0238 Case Alerts: SME ladder values.** `paging_ladder_value` takes ladder
  `SME`. Additive and re-runnable; no row changes.
- **0237 Case Alerts: SME team rooms, plain URLs.** `paging_chat_room` takes
  ladder `SME` (team rooms only); `paging_chat_secret` gains `webhook_url`, and
  its sealed columns become optional. Additive and re-runnable; no row changes.

- **0233 Case Alerts settings.** New tables `paging_chat_room`,
  `paging_chat_secret`, `paging_group_route`, `paging_ladder_value` and
  `paging_config_revision` (one row), audit triggers on the room, route and
  value tables, and a trigger that moves the revision on any change. Additive: nothing existing is changed or
  removed, and csm-notification-service ignores them until
  `PAGING_CONFIG_SOURCE` is set.
- **0232 SaaS Night cover.** Data only: the team `saas-night-cover` (type
  `sre-abt`) and the tag `SRE_NIGHT_COVER` that moves somebody onto it. Nobody is moved by the migration; leads move their night
  people from the roster, and the TZ3 nights already set inside a move go with
  it. Re-runnable.
- **0225 rota access.** New table `team_schedule_rota_marker` (with an index on
  `team_key`) and its audit trigger; a second audit trigger on `user_role` that
  records only the rota admin roles. Additive: nothing existing is changed or
  removed. entity-service now also reads `AUTH_ADMIN_ROLES` (same value as
  csm-portal-backend's).
- **Rota reminder bookkeeping (0242).** `team_schedule_reminder_sent` records what csm-scheduled-tasks last sent for one rota period (family, reminder kind, the period's first day): when, how often, and the calendar invites with their attendees. A run reads it to tell "already sent" from "not yet" (the weekend notice re-checks every evening until the rota is complete) and to cancel an invite for somebody taken off the rota since. `GET` / `PUT /team-schedule/reminders/{family}/{kind}/{periodStart}` and `GET /team-schedule/rota-admins/{family}` (the active rota admins to email when a rota is not complete) are for the scheduled tasks' service credential only: a user token is a 403. Additive: one new table, created only if missing, nothing else touched; safe to re-run.
- **Rota reminder settings (0242).** `team_schedule_reminder_setting` holds one row per family for the rota reminders: weekday and weekend on/off, calendar invites on/off, how many people each weekend shift needs per day (`weekend_required`, JSONB by shift code), a rotation's hours on its own clock (`windows`, e.g. the Americas Weekend and Americas On-call at 08:00-18:00 America/Los_Angeles), and addresses copied on every reminder. Saved on the Rota Settings tab and read by csm-scheduled-tasks at every run; a family with no row keeps the task's own configuration. `GET /team-schedule/reminder-settings/{family}` (any internal caller, 404 when none saved) and `PUT` (a CSM admin or the family's rota admin, with a user token; recorded in `team_schedule_audit`, which is why the table has an `id`). Additive: one new table, created only if missing; safe to re-run.
- **Rota reminder invitation Cc (0284).** `team_schedule_reminder_setting.invite_copy_to` (TEXT[], default empty; `inviteCopyTo` on the wire) is copied (Cc) on the emails that carry a calendar invitation or its cancellation, and on no other, never as a guest. `copy_to` ("Cc on reminder emails") now covers the weekday reminders and the weekend summary only, without the invitation: a weekday reminder that carries one goes to its people with the invitation, and its `copy_to` addresses get a separate copy without it. `weekend_copy_to` is unchanged. A card that does not send `inviteCopyTo` keeps what is stored. Additive: one column, added only if missing; safe to re-run.
- **Rota-mark warning Cc (0310).** `team_schedule_reminder_setting.mark_check_copy_to` (TEXT[], default empty; `markCheckCopyTo` on the wire, "Cc on rota-mark warnings only" on the Rota Settings tab) is copied (Cc) on the "weekday rota is not complete" email to the rota admins (csm-scheduled-tasks' `rota_weekday_mark_check`), and on no other email. `copy_to` is still copied on that email too. A card that does not send `markCheckCopyTo` keeps what is stored. Additive: one column, added only if missing; safe to re-run.
- **One migration for the rota reminders, renamed before release.** All three reminder tables are in `0242_team_schedule_rota_reminders.sql`. They were written as separate files (0240, then 0241 and 0242/0243) and combined when `dev-app-csm-portal` took 0240 (`0240_team_chat_webhook_url`) and 0241 (`0241_runbook`); `first_sent_at` / `last_sent_at` became `first_sent_on` / `last_sent_on` (and `firstSentOn` / `lastSentOn` on the wire) to follow the `_on` convention. None had been released. A local database that applied an earlier name runs the combined file again harmlessly (every statement creates only what is missing); one that applied the `_at` text needs `DROP TABLE team_schedule_reminder_sent` first.
- **Rota reminder "Send now" (0242).** `team_schedule_reminder_request` queues rota reminders asked for by hand on the Rota Settings tab, for csm-scheduled-tasks (which has no address to call): `POST /team-schedule/reminder-requests/{family}` `{kind: morning|evening|weekend|weekday}` (`morning` / `evening` since 0270; `weekday`, both together, is what the card sent before) (a CSM admin or the family's rota admin; 409 while one that sends any of the same emails is waiting, 429 within 10 minutes of the last that did not fail -- `weekday` overlaps `morning` and `evening` since 0270; checked and written under one advisory lock), `GET` the latest 5 for the card, and, for the task's service credential only, `POST .../claim` (the oldest QUEUED, or a SENDING one not reported within 2 hours) and `PUT .../{id}/result` (`SENT` / `FAILED` with a short result). `test: true` ("Send a test to me") is a request sent only to the person asking: its own queue per person, 2 minutes apart, never held up by a real request. The card's "Who gets it" preview reads the rota with `excludeAbsent`, and for the weekend also the SRE family's weekend turns (`SRE_WE_TZ1` / `SRE_WE_DAY` as "SRE Weekend", `SRE_TZ3` / `SRE_WE_NIGHT` as "SRE Night"), since the weekend summary goes to them too. Audited through `team_schedule_audit` (hence the `id`). Additive: one new table and index, created only if missing; safe to re-run. 
- **`excludeAbsent` on the rota search.** `POST /team-schedule/assignments/search` takes `excludeAbsent: true` to leave out anyone away on the assignment's rota day: leave, excluded from the rota, or an allocation that moves them to another team (a span that moves somebody to another team does not count against that team's shifts). An allocation that moves nobody (Allo-INT, Allo-EXT, ENG, ...) does not count, since it does not hide a turn on the same day (`reminderAbsenceOn` in `schedule_repo.go`). `/team-schedule/on-duty` (both its modes) still counts every allocation (`absenceOn`), so for a person with such an allocation on a turn day the reminder and the pager differ until the on-duty rule is changed too. Off by default: the rota views draw leave over the rota. No schema change. Its caller is csm-scheduled-tasks' rota reminders (`rota_weekday_reminder`, `rota_weekend_notice`); an entity-service without the field refuses it (unknown field, 400), so deploy entity-service first.

- **0199–0200 rotas.** The SME family; `team_schedule_rota`; `zone.rota_id` (TZ1–TZ3 on `SRE_SAAS`); the zone-family check widened from SRE to SRE or SME; IaaS and seven SME rotas, each with a Day and a Night zone and window; the `sme_rota_admin` role. Nothing is removed, renamed or re-typed, but existing objects do change: 0199 adds a value to `team_schedule_shift_family_enum`; 0200 adds the nullable column `team_schedule_zone.rota_id` and sets it on the existing TZ1–TZ3 rows, and replaces the zone-family CHECK with a wider one (every existing row satisfies it). IaaS's two windows are seeded inactive until the new webapp is deployed.
- **0306 weekend Day/Night.** `SRE_WE_DAY` and `SRE_WE_NIGHT` (`shared_across_teams`), inserted inactive; see §2. Data only, re-runnable.
- **0223 shared windows.** `team_schedule_shift.shared_across_teams` (BOOLEAN, default FALSE), TRUE for `SRE_TZ3` only (and `SRE_WE_NIGHT` since 0306): its tiers are one crew for the whole SaaS rota. `POST /team-schedule/assignments/apply` refuses (409, naming the holder) an SRE tier somebody else already holds on that zone and day -- per team, or across the rota on a shared window. Additive only; no constraint is added, since data written before it may already hold two people on one tier.
- **0152–0155** replace `000088`–`000107`, which were written in the old
  up/down format. They reproduce the schema and catalogue that chain ended in
  exactly (compared with `pg_dump` against a server built from the old chain).
  They also add the `team.key` fill trigger. The old files are gone; nothing
  should apply them.
- **Weekend and kinds, same PR.** The SRE weekend is TZ1+2 by day and TZ3 by
  night (was weekend TZ1 and a weekend TZ2 for the night). Absence kinds gained
  `family`; Allo-INT and Allo-EXT are offered again, and the customer
  allocations and Onboarding are retired. 0153 and 0154 bring an older
  database to both, and re-running them changes nothing.
- **Review of #2109.** The rota admin role no longer makes anyone INTERNAL: the
  migration that added it to `recompute_user_type()` is gone, and only an
  INTERNAL holder counts. Each file is one transaction with a 5s lock timeout.
  Rota history survives a user delete (`RESTRICT`), regular hours cannot
  overlap, and a used shift's meaning is frozen. The day view's overnight
  lookup reads only the day before, on the `rota_date` index.
