// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

// HolidayAvailabilityRepository against a real Postgres with every migration
// applied (0283 included). Skipped without ENTITY_TEST_DATABASE_URL:
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/repository/ -run HolidayAvailability

package repository_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	phTeamID      = "0f000000-0000-4000-8000-0000000000a1"
	phTeamKey     = "phtest-abt"
	phLeadID      = "0f000000-0000-4000-8000-0000000000b1"
	phMemberID    = "0f000000-0000-4000-8000-0000000000b2"
	phOnLeaveID   = "0f000000-0000-4000-8000-0000000000b3"
	phCountry     = "Holidayland (test)"
	phActor       = "holiday-availability-test"
	phLeadEmail   = "ph-lead@example.com"
	phMemberEmail = "ph-member@example.com"
)

// phPool opens a pool on ENTITY_TEST_DATABASE_URL, skipping the test when it is not set.
func phPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// seedHolidayTeam writes a CRE ABT team with a lead, a member and a member on
// leave on day, all located in phCountry, which has a holiday on day; and a
// Morning turn for the member that day. Everything is removed afterwards.
func seedHolidayTeam(t *testing.T, pool *pgxpool.Pool, day string) {
	t.Helper()
	ctx := context.Background()
	users := []string{phLeadID, phMemberID, phOnLeaveID}
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM team_schedule_holiday_tag_placed WHERE user_id = ANY($1::uuid[])`,
			`DELETE FROM team_schedule_absence_activity WHERE user_id = ANY($1::uuid[])`,
			`DELETE FROM team_schedule_absence WHERE user_id = ANY($1::uuid[])`,
			`DELETE FROM team_schedule_assignment WHERE user_id = ANY($1::uuid[])`,
			`DELETE FROM team_schedule_rota_marker WHERE user_id = ANY($1::uuid[])`,
			`DELETE FROM team_schedule_person_location WHERE user_id = ANY($1::uuid[])`,
			`DELETE FROM team_member WHERE user_id = ANY($1::uuid[])`,
		} {
			if _, err := pool.Exec(ctx, q, users); err != nil {
				t.Fatalf("clean: %s: %v", q, err)
			}
		}
		for _, q := range []string{
			`DELETE FROM team_schedule_holiday_confirmation WHERE team_key = $1`,
			`DELETE FROM team_schedule_holiday_reminder_sent WHERE team_key = $1`,
			`DELETE FROM team WHERE key = $1`,
		} {
			if _, err := pool.Exec(ctx, q, phTeamKey); err != nil {
				t.Fatalf("clean: %s: %v", q, err)
			}
		}
		if _, err := pool.Exec(ctx, `DELETE FROM "user" WHERE id = ANY($1::uuid[])`, users); err != nil {
			t.Fatalf("clean users: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM team_schedule_public_holiday WHERE country = $1`, phCountry); err != nil {
			t.Fatalf("clean holiday: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	exec := func(q string, args ...any) {
		t.Helper()
		tag, err := pool.Exec(ctx, q, args...)
		if err != nil {
			t.Fatalf("seed: %s: %v", q, err)
		}
		if tag.RowsAffected() == 0 {
			t.Fatalf("seed wrote nothing: %s", q)
		}
	}
	now := time.Now()
	exec(`INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, type, key)
	      VALUES ($1, $2, $2, $3, $3, 'PH Test', 'CRE-ABT', $4)`, phTeamID, now, phActor, phTeamKey)
	for _, u := range []struct{ id, email, first, role string }{
		{phLeadID, phLeadEmail, "Lena", "lead"},
		{phMemberID, phMemberEmail, "Mo", "engineer"},
		{phOnLeaveID, "ph-leave@example.com", "Lia", "engineer"},
	} {
		exec(`INSERT INTO "user" (id, created_on, updated_on, user_name, email, first_name, last_name, is_active)
		      VALUES ($1, $2, $2, $3, $3, $4, 'Test', TRUE)`, u.id, now, u.email, u.first)
		// user_type is derived from roles by a trigger on insert.
		exec(`UPDATE "user" SET user_type = 'INTERNAL'::user_type_enum WHERE id = $1`, u.id)
		exec(`INSERT INTO team_member (created_on, updated_on, created_by, updated_by, team_id, user_id, role)
		      VALUES ($1, $1, $2, $2, $3, $4, $5)`, now, phActor, phTeamID, u.id, u.role)
		exec(`INSERT INTO team_schedule_person_location (user_id, location) VALUES ($1, $2)`, u.id, phCountry)
	}
	exec(`INSERT INTO team_schedule_rota_marker (created_by, updated_by, user_id, team_key) VALUES ($1, $1, $2, $3)`,
		phActor, phMemberID, phTeamKey)
	exec(`INSERT INTO team_schedule_public_holiday (country, holiday_date, title) VALUES ($1, $2::date, 'Test Day')`, phCountry, day)
	exec(`INSERT INTO team_schedule_absence (created_by, updated_by, user_id, team_key, kind_id, starts_on, ends_on)
	      SELECT $1, $1, $2, $3, id, $4::date, $4::date FROM team_schedule_absence_kind WHERE code = 'ANNUAL_LEAVE'`,
		phActor, phOnLeaveID, phTeamKey, day)
	exec(`INSERT INTO team_schedule_assignment (created_by, updated_by, user_id, team_id, team_key, shift_id, rota_date, starts_at, ends_at)
	      SELECT $1, $1, $2, $3, $4, s.id, $5::date, ($5::date + time '06:00') AT TIME ZONE 'Asia/Colombo',
	             ($5::date + time '09:00') AT TIME ZONE 'Asia/Colombo'
	        FROM team_schedule_shift s WHERE s.code = 'CRE_MORNING'`,
		phActor, phMemberID, phTeamID, phTeamKey, day)
}

// TestHolidayAvailabilityRepository_PlaceReadConfirmRemind walks the holiday
// availability repository against a live database: placing tags once, reading
// them and the turns, confirming and withdrawing, reminders, and cleanup after
// the holiday is cancelled.
func TestHolidayAvailabilityRepository_PlaceReadConfirmRemind(t *testing.T) {
	pool := phPool(t)
	ctx := context.Background()
	day := time.Now().AddDate(0, 0, 10)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, 1)
	}
	d := day.Format(time.DateOnly)
	seedHolidayTeam(t, pool, d)
	repo := repository.NewHolidayAvailabilityRepository(pool)

	members, err := repo.CREMembers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, m := range members {
		if m.Location == phCountry && len(m.TeamKeys) > 0 && m.TeamKeys[0] == phTeamKey {
			found++
		}
	}
	if found != 3 {
		t.Fatalf("CRE members of the test team: %d, want 3", found)
	}

	place := func(user string) bool {
		t.Helper()
		ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: user, TeamKey: phTeamKey, Date: d, Country: phCountry, Title: "Test Day"})
		if err != nil {
			t.Fatalf("place %s: %v", user, err)
		}
		return ok
	}
	if !place(phLeadID) || !place(phMemberID) {
		t.Fatal("a member with no tag that day was not tagged")
	}
	if place(phMemberID) {
		t.Error("the same day was tagged twice")
	}
	if place(phOnLeaveID) {
		t.Error("a member on leave was tagged (leave wins)")
	}

	read := func() domain.HolidayPlacedRow {
		t.Helper()
		rows, err := repo.PlacedBetween(ctx, d, d, []string{phTeamKey})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.UserID == phMemberID {
				return r
			}
		}
		t.Fatalf("no placement for the member: %+v", rows)
		return domain.HolidayPlacedRow{}
	}
	mo := read()
	if mo.AbsenceID == "" || mo.Title != "Test Day" || mo.TeamName != "PH Test" {
		t.Fatalf("placed row %+v", mo)
	}
	turns, err := repo.TurnsBetween(ctx, d, d, []string{phTeamKey})
	if err != nil || len(turns) != 1 || !turns[0].Away {
		t.Fatalf("the tagged member's Morning turn: %+v, %v (want one, away)", turns, err)
	}

	// The lead makes Mo available: the tag goes, the turn is covered, and the
	// placement stays so the tag is never placed again.
	if _, err := pool.Exec(ctx, `DELETE FROM team_schedule_absence WHERE id = $1::uuid`, mo.AbsenceID); err != nil {
		t.Fatal(err)
	}
	if read().AbsenceID != "" {
		t.Error("a removed tag still reads as standing")
	}
	if turns, _ = repo.TurnsBetween(ctx, d, d, []string{phTeamKey}); turns[0].Away {
		t.Error("an available member's turn still reads as uncovered")
	}
	if place(phMemberID) {
		t.Error("a tag the lead removed was placed again")
	}

	if _, err := repo.Confirm(ctx, phTeamKey, d, phLeadEmail); err != nil {
		t.Fatal(err)
	}
	cs, err := repo.ConfirmationsBetween(ctx, d, d, []string{phTeamKey})
	if err != nil || len(cs) != 1 || cs[0].ConfirmedBy != phLeadEmail {
		t.Fatalf("confirmations %+v, %v", cs, err)
	}
	if ok, err := repo.Withdraw(ctx, phTeamKey, d); err != nil || !ok {
		t.Fatalf("withdraw: %v %v", ok, err)
	}

	who, err := repo.ReminderRecipients(ctx, phTeamKey)
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{}
	for _, w := range who {
		roles[w.Email] = w.Role
	}
	if roles[phLeadEmail] != "lead" || roles[phMemberEmail] != "rota_manager" || len(roles) != 2 {
		t.Fatalf("recipients %+v, want the lead and the rota manager", who)
	}

	if err := repo.RecordReminder(ctx, phTeamKey, d, domain.HolidayReminderNotice); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordReminder(ctx, phTeamKey, d, domain.HolidayReminderNotice); err != nil {
		t.Fatalf("recording twice: %v", err)
	}
	sent, err := repo.SentStages(ctx, d, d)
	if err != nil || len(sent[repository.HolidayStageKey(phTeamKey, d)]) != 1 {
		t.Fatalf("sent %v, %v", sent, err)
	}

	// The calendar drops the holiday: the lead's untouched tag goes, and the
	// placements are forgotten.
	if _, err := pool.Exec(ctx, `DELETE FROM team_schedule_public_holiday WHERE country = $1`, phCountry); err != nil {
		t.Fatal(err)
	}
	removed, err := repo.RemoveCancelledHolidayTags(ctx, d)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, %v; want the lead's one tag", removed, err)
	}
	if rows, _ := repo.PlacedBetween(ctx, d, d, []string{phTeamKey}); len(rows) != 0 {
		t.Errorf("placements of a cancelled holiday kept: %+v", rows)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_schedule_absence a JOIN team_schedule_absence_kind k ON k.id = a.kind_id
		WHERE a.user_id = $1 AND k.code = 'PH'`, phLeadID).Scan(&left); err != nil || left != 0 {
		t.Errorf("the lead's PH tag still there: %d, %v", left, err)
	}
}

// TestHolidayAvailabilityRepository_RemovedHolidayRace covers a placement run
// that read its holidays before one was removed: it must not tag the removed
// day, and a tag committed while the cleanup runs must not lose its record
// (the next cleanup could then never find it, and the person would stay off
// the rota).
func TestHolidayAvailabilityRepository_RemovedHolidayRace(t *testing.T) {
	pool := phPool(t)
	ctx := context.Background()
	day := time.Now().AddDate(0, 0, 10)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, 1)
	}
	d := day.Format(time.DateOnly)
	seedHolidayTeam(t, pool, d)
	repo := repository.NewHolidayAvailabilityRepository(pool)

	place := func(user string) bool {
		t.Helper()
		ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: user, TeamKey: phTeamKey, Date: d, Country: phCountry, Title: "Test Day"})
		if err != nil {
			t.Fatalf("place %s: %v", user, err)
		}
		return ok
	}
	phTags := func(user string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_schedule_absence a JOIN team_schedule_absence_kind k ON k.id = a.kind_id
			WHERE a.user_id = $1 AND k.code = 'PH'`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	placedRecord := func(user string) bool {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_schedule_holiday_tag_placed
			WHERE user_id = $1::uuid AND holiday_date = $2::date)`, user, d).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	if !place(phLeadID) {
		t.Fatal("the lead was not tagged")
	}
	var leadTag string
	if err := pool.QueryRow(ctx, `SELECT absence_id::text FROM team_schedule_holiday_tag_placed
		WHERE user_id = $1::uuid AND holiday_date = $2::date`, phLeadID, d).Scan(&leadTag); err != nil {
		t.Fatal(err)
	}

	// The holiday is removed. A run that read it earlier now tries the member.
	if _, err := pool.Exec(ctx, `DELETE FROM team_schedule_public_holiday WHERE country = $1`, phCountry); err != nil {
		t.Fatal(err)
	}
	if place(phMemberID) || phTags(phMemberID) != 0 || placedRecord(phMemberID) {
		t.Fatal("a removed holiday was tagged")
	}

	// Hold the lead's tag so the cleanup waits on it (its read locks the tags
	// it will remove) after its snapshot was taken; commit a member tag in that
	// gap, as an older run that passed its checks before the removal would.
	hold, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM team_schedule_absence WHERE id = $1::uuid FOR UPDATE`, leadTag); err != nil {
		t.Fatal(err)
	}
	var holdPID int
	if err := hold.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holdPID); err != nil {
		t.Fatal(err)
	}
	type result struct {
		removed int
		err     error
	}
	done := make(chan result, 1)
	go func() {
		n, err := repo.RemoveCancelledHolidayTags(ctx, d)
		done <- result{n, err}
	}()
	// Wait until a session is blocked by the hold itself (the cleanup, the
	// only one that touches the held tag), not on any lock in the database.
	waiting := false
	for i := 0; i < 100 && !waiting; i++ {
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE $1::int = ANY(pg_blocking_pids(pid)))`, holdPID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if !waiting {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !waiting {
		t.Fatal("the cleanup never waited on the held tag")
	}
	if _, err := pool.Exec(ctx, `
		WITH tag AS (
		  INSERT INTO team_schedule_absence (created_by, updated_by, user_id, team_key, kind_id, starts_on, ends_on, note)
		  SELECT $1, $1, $2::uuid, $3, id, $4::date, $4::date, 'Test Day — public holiday in test'
		    FROM team_schedule_absence_kind WHERE code = $5
		  RETURNING id)
		INSERT INTO team_schedule_holiday_tag_placed (user_id, holiday_date, country, team_key, absence_id, title)
		SELECT $2::uuid, $4::date, $6, $3, id, 'Test Day' FROM tag`,
		domain.HolidayTagActor, phMemberID, phTeamKey, d, domain.HolidayTagKindCode, phCountry); err != nil {
		t.Fatal(err)
	}
	_ = hold.Rollback(ctx)
	first := <-done
	if first.err != nil || first.removed != 1 {
		t.Fatalf("first cleanup removed %d, %v; want the lead's tag", first.removed, first.err)
	}
	if phTags(phMemberID) != 1 || !placedRecord(phMemberID) {
		t.Fatal("the tag committed during the cleanup lost its record")
	}

	second, err := repo.RemoveCancelledHolidayTags(ctx, d)
	if err != nil || second != 1 {
		t.Fatalf("second cleanup removed %d, %v; want the member's tag", second, err)
	}
	if phTags(phMemberID) != 0 || placedRecord(phMemberID) || phTags(phLeadID) != 0 {
		t.Error("a removed holiday's tag or record is still there")
	}
}

// TestHolidayAvailabilityRepository_RemoveMisplacedHolidayTags covers tags
// placed for a country that is no longer the person's: the untouched ones go
// and every such placement is forgotten, so the person's own country can be
// placed; a tag somebody edited stays, and an empty member map removes nothing.
func TestHolidayAvailabilityRepository_RemoveMisplacedHolidayTags(t *testing.T) {
	pool := phPool(t)
	ctx := context.Background()
	day := time.Now().AddDate(0, 0, 12)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, 1)
	}
	d := day.Format(time.DateOnly)
	seedHolidayTeam(t, pool, d)
	repo := repository.NewHolidayAvailabilityRepository(pool)

	for _, user := range []string{phLeadID, phMemberID} {
		ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: user, TeamKey: phTeamKey, Date: d, Country: phCountry, Title: "Test Day"})
		if err != nil || !ok {
			t.Fatalf("place %s: %v, %v", user, ok, err)
		}
	}
	// The lead's tag was edited by somebody: it is theirs now.
	if _, err := pool.Exec(ctx, `UPDATE team_schedule_absence SET updated_by = $1
		WHERE user_id = $2 AND starts_on = $3::date`, phActor, phLeadID, d); err != nil {
		t.Fatal(err)
	}

	if n, err := repo.RemoveMisplacedHolidayTags(ctx, d, nil); err != nil || n != 0 {
		t.Fatalf("an empty member map removed %d, %v; want nothing", n, err)
	}
	// Everybody else keeps the country they were placed for, so the shared
	// database's other tags are left alone.
	countryByUser := map[string]string{}
	others, err := pool.Query(ctx, `SELECT DISTINCT ON (user_id) user_id::text, country
		FROM team_schedule_holiday_tag_placed WHERE NOT (user_id = ANY($1::uuid[]))`, []string{phLeadID, phMemberID, phOnLeaveID})
	if err != nil {
		t.Fatal(err)
	}
	for others.Next() {
		var id, c string
		if err := others.Scan(&id, &c); err != nil {
			t.Fatal(err)
		}
		countryByUser[id] = c
	}
	others.Close()
	if err := others.Err(); err != nil {
		t.Fatal(err)
	}
	elsewhere := "Elsewhere (test)"
	countryByUser[phLeadID] = elsewhere
	countryByUser[phMemberID] = elsewhere
	n, err := repo.RemoveMisplacedHolidayTags(ctx, d, countryByUser)
	if err != nil || n != 1 {
		t.Fatalf("removed %d, %v; want the member's one untouched tag", n, err)
	}
	tags := func(user string) int {
		t.Helper()
		var c int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_schedule_absence a JOIN team_schedule_absence_kind k ON k.id = a.kind_id
			WHERE a.user_id = $1 AND k.code = 'PH'`, user).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if tags(phMemberID) != 0 {
		t.Error("the member's misplaced tag is still there")
	}
	if tags(phLeadID) != 1 {
		t.Error("the lead's edited tag was removed")
	}
	rows, err := repo.PlacedBetween(ctx, d, d, []string{phTeamKey})
	if err != nil || len(rows) != 0 {
		t.Fatalf("placements %+v, %v; want both forgotten (the lead's edited tag is theirs now)", rows, err)
	}
	// Forgotten, so the member's own country is placed again.
	ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: phMemberID, TeamKey: phTeamKey, Date: d, Country: phCountry, Title: "Test Day"})
	if err != nil || !ok {
		t.Fatalf("placing again after the cleanup: %v, %v", ok, err)
	}
}

// TestHolidayAvailabilityRepository_DayChangesKind covers a public holiday
// changed to a year-end vacation day: the untouched PH tag is taken away as
// cancelled, the YE-VAC tag is placed instead, and the stored day names who
// changed it.
func TestHolidayAvailabilityRepository_DayChangesKind(t *testing.T) {
	pool := phPool(t)
	ctx := context.Background()
	day := time.Now().AddDate(0, 0, 14)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, 1)
	}
	d := day.Format(time.DateOnly)
	seedHolidayTeam(t, pool, d)
	repo := repository.NewHolidayAvailabilityRepository(pool)
	holidays := repository.NewPublicHolidayRepository(pool)
	tags := func(code string) int {
		t.Helper()
		var c int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_schedule_absence a JOIN team_schedule_absence_kind k ON k.id = a.kind_id
			WHERE a.user_id = $1 AND a.starts_on = $2::date AND k.code = $3`, phMemberID, d, code).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}

	if ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: phMemberID, TeamKey: phTeamKey, Date: d, Country: phCountry, Title: "Test Day"}); err != nil || !ok {
		t.Fatalf("place the public holiday: %v, %v", ok, err)
	}
	if tags(domain.HolidayTagKindCode) != 1 {
		t.Fatal("no PH tag on the public holiday")
	}

	if _, err := holidays.UpsertManualHolidays(ctx, phCountry, domain.PublicHolidayKindYearEndVacation,
		[]domain.PublicHolidayDay{{Country: phCountry, Date: d, Title: "Year-end vacation"}}, phLeadEmail, time.Now()); err != nil {
		t.Fatalf("change the day's kind: %v", err)
	}
	// Until the cleanup runs, the old PH placement reads as cancelled: the day
	// is no longer a public holiday, so no read (a reminder included) sees one.
	if rows, err := repo.PlacedBetween(ctx, d, d, []string{phTeamKey}); err != nil || len(rows) != 0 {
		t.Fatalf("placements right after the kind change %+v, %v; want none", rows, err)
	}
	// A run that read the day before the change still places nothing for it.
	if ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: phLeadID, TeamKey: phTeamKey, Date: d, Country: phCountry, Title: "Test Day"}); err != nil || ok {
		t.Fatalf("a PH tag for a day now year-end vacation: %v, %v; want not placed", ok, err)
	}
	if _, err := repo.RemoveCancelledHolidayTags(ctx, d); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if tags(domain.HolidayTagKindCode) != 0 {
		t.Fatal("the PH tag stayed after the day became year-end vacation")
	}
	ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: phMemberID, TeamKey: phTeamKey, Date: d, Country: phCountry,
		Title: "Year-end vacation", Kind: domain.PublicHolidayKindYearEndVacation})
	if err != nil || !ok {
		t.Fatalf("place the year-end vacation: %v, %v", ok, err)
	}
	if tags(domain.YearEndVacationTagKindCode) != 1 {
		t.Fatal("no YE-VAC tag on the year-end vacation day")
	}
	rows, err := repo.PlacedBetween(ctx, d, d, []string{phTeamKey})
	if err != nil || len(rows) != 1 || rows[0].Kind != domain.PublicHolidayKindYearEndVacation {
		t.Fatalf("placements %+v, %v; want the member's year-end vacation", rows, err)
	}

	stored, err := holidays.StoredHolidays(ctx, phCountry, day, day)
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	s := stored[0]
	if s.Kind != domain.PublicHolidayKindYearEndVacation || s.Source != domain.PublicHolidaySourceManual {
		t.Errorf("stored day = %+v, want a manual year-end vacation day", s)
	}
	if s.UpdatedByName == nil || *s.UpdatedByName != "Lena Test" {
		t.Errorf("updatedByName = %v, want the changer's name", s.UpdatedByName)
	}

	// A changer with no name on record is named by nobody, never by their
	// login, which can be an email.
	if _, err := pool.Exec(ctx, `UPDATE "user" SET name = '', first_name = '', last_name = '', user_name = email WHERE id = $1`, phLeadID); err != nil {
		t.Fatal(err)
	}
	stored, err = holidays.StoredHolidays(ctx, phCountry, day, day)
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	if stored[0].UpdatedByName != nil {
		t.Errorf("updatedByName = %q for a changer with no name, want none", *stored[0].UpdatedByName)
	}
}

// TestHolidayAvailabilityRepository_KindChangeKeepsALeadsRemoval covers a tag a
// lead removed (the person works that day) on a day whose kind then changes,
// there and back: the person is not tagged again, and reads as available under
// the day's new kind. A holiday that is gone still forgets it.
func TestHolidayAvailabilityRepository_KindChangeKeepsALeadsRemoval(t *testing.T) {
	pool := phPool(t)
	ctx := context.Background()
	day := time.Now().AddDate(0, 0, 14)
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, 1)
	}
	d := day.Format(time.DateOnly)
	seedHolidayTeam(t, pool, d)
	repo := repository.NewHolidayAvailabilityRepository(pool)
	holidays := repository.NewPublicHolidayRepository(pool)
	place := func(userID, kind string) bool {
		t.Helper()
		ok, err := repo.PlaceHolidayTag(ctx, domain.HolidayTagPlacement{UserID: userID, TeamKey: phTeamKey, Date: d,
			Country: phCountry, Title: "Test Day", Kind: kind})
		if err != nil {
			t.Fatalf("PlaceHolidayTag: %v", err)
		}
		return ok
	}
	if !place(phMemberID, domain.PublicHolidayKindPublicHoliday) || !place(phLeadID, domain.PublicHolidayKindPublicHoliday) {
		t.Fatal("the public holiday tags were not placed")
	}
	// The lead makes the member available.
	if _, err := pool.Exec(ctx, `DELETE FROM team_schedule_absence WHERE user_id = $1 AND starts_on = $2::date`, phMemberID, d); err != nil {
		t.Fatal(err)
	}

	for _, kind := range []string{domain.PublicHolidayKindYearEndVacation, domain.PublicHolidayKindPublicHoliday} {
		if _, err := holidays.UpsertManualHolidays(ctx, phCountry, kind,
			[]domain.PublicHolidayDay{{Country: phCountry, Date: d, Title: "As " + kind}}, phLeadEmail, time.Now()); err != nil {
			t.Fatalf("change the day to %s: %v", kind, err)
		}
		if n, err := repo.RemoveCancelledHolidayTags(ctx, d); err != nil || n != 1 {
			t.Fatalf("cleanup for %s = %d, %v; want the untouched tag only", kind, n, err)
		}
		if place(phMemberID, kind) {
			t.Errorf("%s: the member a lead made available was tagged again", kind)
		}
		if !place(phLeadID, kind) {
			t.Errorf("%s: the untouched tag was not replaced", kind)
		}
		rows, err := repo.PlacedBetween(ctx, d, d, []string{phTeamKey})
		if err != nil || len(rows) != 2 {
			t.Fatalf("%s: placements %+v, %v; want both people", kind, rows, err)
		}
		for _, r := range rows {
			if r.Kind != kind || (r.UserID == phMemberID) != (r.AbsenceID == "") {
				t.Errorf("%s: placement %+v; want the day's kind, a tag on the lead and none on the member", kind, r)
			}
			if r.UserID == phMemberID && r.Title != "As "+kind {
				t.Errorf("%s: the member's placement is titled %q", kind, r.Title)
			}
		}
	}

	if _, err := holidays.DeleteHoliday(ctx, phCountry, d, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RemoveCancelledHolidayTags(ctx, d); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_schedule_holiday_tag_placed WHERE user_id = $1`, phMemberID).Scan(&left); err != nil || left != 0 {
		t.Errorf("placements left after the holiday was removed = %d, %v; want 0", left, err)
	}
}
