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

package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// ScheduleRepository reads the Team Schedule tables. Every method is a plain
// data operation; what a day view does with the rows belongs one layer up.
type ScheduleRepository interface {
	Catalogue(ctx context.Context) (domain.ScheduleCatalogue, error)
	SearchAssignments(ctx context.Context, req domain.SearchScheduleAssignmentsRequest) ([]domain.ScheduleAssignment, error)
	SearchAbsences(ctx context.Context, req domain.SearchScheduleAbsencesRequest) ([]domain.ScheduleAbsence, error)
	// SearchEngagementAllocations is the confirmed customer-engagement
	// allocations of the given people overlapping the window.
	SearchEngagementAllocations(ctx context.Context, req domain.SearchScheduleEngagementAllocationsRequest) ([]domain.ScheduleEngagementAllocation, error)
	// EngagementAllocationOnRoster reads one confirmed allocation by id.
	EngagementAllocationOnRoster(ctx context.Context, id string) (domain.EngagementAllocationOnRoster, error)
	// DismissEngagementAllocation takes an allocation off a person's roster
	// over a span of weekdays, or puts it back, and records who did it.
	DismissEngagementAllocation(ctx context.Context, al domain.EngagementAllocationOnRoster,
		req domain.DismissScheduleEngagementAllocationRequest, actorEmail string) (int, error)
	// OnDutyAt is who is on duty at the instant, leaving out anyone on leave;
	// with includeOnLeave they are returned too, marked OnLeave.
	OnDutyAt(ctx context.Context, at time.Time, includeOnLeave bool) ([]domain.ScheduleAssignment, error)

	// AssignmentByID is what the service checks before it lets a lead touch a
	// row: which team the slot belongs to, so the lead's own team can be
	// compared against it.
	AssignmentByID(ctx context.Context, id string) (domain.ScheduleAssignment, error)

	// LeadsTeam reports whether this user leads this team. The whole of the
	// edit permission rests on it.
	LeadsTeam(ctx context.Context, userEmail, teamKey string) (bool, error)

	// UserInTeam reports whether this user is on this team at all, by id
	// rather than by email. Leading a team says what a lead may change; this
	// says whose rota is theirs to change it on.
	UserInTeam(ctx context.Context, userID, teamKey string) (bool, error)
	// MovedToTeamOver reports whether the person spends all of [from, to] on a
	// span filed under teamKey by a kind that moves people to it, and their
	// home team if so.
	MovedToTeamOver(ctx context.Context, userID, teamKey, from, to string) (homeTeamKey string, ok bool, err error)
	// TeamsShareRota reports whether two teams work the same rota: both of a
	// type a rota is run for (Apollo and the SaaS Night cover, both SaaS).
	TeamsShareRota(ctx context.Context, a, b string) (bool, error)

	// The three writes. Each records its own activity row inside the same
	// transaction as the change -- an activity row without its change, or a
	// change without its row, is worse than either alone.
	CreateAssignment(ctx context.Context, req domain.CreateScheduleAssignmentRequest, actorEmail string) (domain.ScheduleAssignment, error)
	UpdateAssignment(ctx context.Context, id string, req domain.UpdateScheduleAssignmentRequest, actorEmail string) (domain.ScheduleAssignment, error)
	DeleteAssignment(ctx context.Context, id, actorEmail string, note *string) error

	// ActivityForTeam is "what changed on my team this week".
	ActivityForTeam(ctx context.Context, teamKey, from, to string) ([]domain.ScheduleAssignmentActivity, error)

	// LeadTeamsFor is every team this caller leads. The UI needs it to know
	// which rows to offer an edit control on; without it the page would have
	// to show the control to everyone and let the 403 explain.
	LeadTeamsFor(ctx context.Context, userEmail string) ([]string, error)
	// LeadFamiliesFor is the families (CRE, SRE, SME) of the rota teams the
	// caller leads: where a lead's new tag belongs.
	LeadFamiliesFor(ctx context.Context, userEmail string) ([]string, error)

	// AbsenceByID reads one absence, so the service can check who may remove
	// it before anything is touched.
	AbsenceByID(ctx context.Context, id string) (domain.ScheduleAbsence, error)
	// DeleteAbsence removes one absence outright, open-ended ones included,
	// recording it in the absence history inside the same transaction.
	DeleteAbsence(ctx context.Context, id, actorEmail string, note *string) error
	// DeleteAbsenceKind removes a kind a lead added. The catalogue's own kinds
	// are refused, and so is one still in use. With allowedFamilies, only a
	// kind of one of those families may go, plus a shared kind (no family)
	// when allowShared; another family's is refused. Nil allowedFamilies
	// allows any custom kind.
	DeleteAbsenceKind(ctx context.Context, code, actorEmail string, allowedFamilies []string, allowShared bool) error
	// CreateAbsenceKind adds a kind to the catalogue under the given code: for
	// one family when family is set, else shared by all. A code already taken
	// is a ConflictError.
	CreateAbsenceKind(ctx context.Context, code string, req domain.CreateScheduleAbsenceKindRequest, family *string, actorEmail string) (domain.ScheduleAbsenceKind, error)
	// RotaAdminTeamsFor is every team this caller may edit by virtue of
	// holding a rota admin role, rather than by leading the team.
	RotaAdminTeamsFor(ctx context.Context, userEmail string) ([]string, error)
	// RotaAdminFamilies is the families of the rota admin roles the caller
	// holds: CRE, SRE and/or SME. Empty for anyone who holds none.
	RotaAdminFamilies(ctx context.Context, userEmail string) ([]string, error)
	// IsPortalAdmin is whether the caller holds the database admin role as
	// internal staff -- the portal admin the token's roles may not name.
	IsPortalAdmin(ctx context.Context, userEmail string) (bool, error)
	// RotaMarkerTeamsFor is every team this caller may mark as its rota
	// marker (migration 0225): granted, still a member, and internal.
	RotaMarkerTeamsFor(ctx context.Context, userEmail string) ([]string, error)

	// ApplyRange sets one engineer to one window across a span of days, which
	// is how the roster's picker edits.
	ApplyRange(ctx context.Context, req domain.ApplyScheduleRangeRequest, actorEmail string) (domain.ApplyScheduleRangeResponse, error)
	// EditMarkers is which cells in a window a person has changed, for the
	// roster to mark. One row per cell, not the changes themselves.
	EditMarkers(ctx context.Context, from, to string) ([]domain.ScheduleEditMarker, error)

	// ApplyAbsence marks one engineer away across a span, or clears it.
	ApplyAbsence(ctx context.Context, req domain.ApplyScheduleAbsenceRequest, actorEmail string) (domain.ApplyScheduleAbsenceResponse, error)
	// ImportRota writes a whole rota import in one transaction, through ApplyRange's and ApplyAbsence's own rules.
	ImportRota(ctx context.Context, w RotaImportWrite, actorEmail string) (RotaImportResult, error)
}

type scheduleRepository struct{ db *pgxpool.Pool }

// nameTheActor tells the database who is making this change, for the audit
// triggers (migration 0155) to record.
//
// The triggers can usually read it off the row's own updated_by, but not on a
// DELETE: there the row can only offer whoever last wrote it, which is not the
// person removing it. Set for the transaction, so it covers every statement in
// the change and is gone again afterwards.
func nameTheActor(ctx context.Context, tx pgx.Tx, actorEmail string) error {
	if actorEmail == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.actor', $1, true)`, actorEmail); err != nil {
		return fmt.Errorf("name the actor for the audit trail: %w", err)
	}
	return nil
}

// NewScheduleRepository constructs a ScheduleRepository over the given pool.
func NewScheduleRepository(db *pgxpool.Pool) ScheduleRepository {
	return &scheduleRepository{db: db}
}

// The engineer's name is the portal's usual display rule: the display name,
// else first + last, else the user name. Reading "user".name alone showed the
// rota sheet's nickname ("JaneD") for someone whose record has a real first
// and last name, and nothing at all for a synced row whose name is NULL.
const engineerName = `COALESCE(NULLIF(u.name, ''), NULLIF(TRIM(CONCAT_WS(' ', u.first_name, u.last_name)), ''), u.user_name, '')`

// assignmentColumns is shared by every assignment read so the row scan below
// stays in one place -- three queries returning differently-shaped rows for
// the same struct is how scan bugs get in.
const assignmentColumns = `
    a.id, u.id, ` + engineerName + `, COALESCE(u.email, ''),
    -- Lead-ness is looked up rather than joined, because team_schedule_assignment.team_id
    -- is nullable and routinely absent for a registry-only team. A LEFT JOIN on it
    -- silently returned FALSE for a real lead -- no error, just a missing badge.
    -- With no team on the row, any lead membership the engineer holds counts;
    -- with one, only that team's. bool_or keeps it a single row either way.
    COALESCE((SELECT bool_or(tm2.role IN ('lead', 'americas_team_lead')) FROM team_member tm2
               WHERE tm2.user_id = a.user_id
                 AND (a.team_id IS NULL OR tm2.team_id = a.team_id)), FALSE),
    a.team_key, s.code, z.code, a.tier::text, a.rota_date,
    a.starts_at, a.ends_at, a.is_on_call, a.source::text, a.note`

const assignmentFrom = `
  FROM team_schedule_assignment a
  JOIN "user" u          ON u.id = a.user_id
  JOIN team_schedule_shift s  ON s.id = a.shift_id
  LEFT JOIN team_schedule_zone z ON z.id = a.zone_id`

func scanAssignments(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]domain.ScheduleAssignment, error) {
	out := []domain.ScheduleAssignment{}
	for rows.Next() {
		var a domain.ScheduleAssignment
		var rotaDate time.Time
		if err := rows.Scan(
			&a.ID, &a.Engineer.UserID, &a.Engineer.Name, &a.Engineer.Email, &a.Engineer.IsLead,
			&a.TeamKey, &a.ShiftCode, &a.ZoneCode, &a.Tier, &rotaDate,
			&a.StartsAt, &a.EndsAt, &a.IsOnCall, &a.Source, &a.Note,
		); err != nil {
			return nil, fmt.Errorf("scan schedule assignment: %w", err)
		}
		a.RotaDate = rotaDate.Format("2006-01-02")
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schedule assignments: %w", err)
	}
	return out, nil
}

// Which teams the rota is run for, and which family each belongs to, both
// derived from team.type -- the registry spells it CRE-ABT / SRE-ABT / CRE, so
// the leading word is the group and an ABT is a team within it.
//
// Constants because two queries need them: the catalogue the roster colours
// itself by, and the rota admin lookup that decides whose rota somebody may
// edit. A second, drifted copy of the family test is precisely how an SRE
// admin would quietly gain a CRE team, and it would not look like a bug in
// either query on its own.
const (
	teamFamilyExpr = `CASE WHEN lower(t.type) LIKE 'sre%' THEN 'SRE' WHEN lower(t.type) LIKE 'sme%' THEN 'SME' ELSE 'CRE' END`
	// A leadership team (CRE Leadership) is management above the rota teams,
	// not a team that works one, so it is no team of the schedule's.
	//
	// And only a team that works a rota. A CRE-typed team is not one by its
	// type alone: the directory sync also brings in the change-request
	// approval boards (CAB, Devops approval and review) as teams, and once the
	// roster listed every member of every team, their members turned up on it
	// under those boards. A team counts when it is an ABT, its type has a rota
	// (the SRE and SME rotas), it holds rota history, a tag moves people to it
	// (Migration), or it has an ordinary-weekday window (Americas) -- the last
	// being how a new team is put on the rota before its first entry.
	rosteredTeamWhere = `t.type IS NOT NULL AND lower(t.type) LIKE ANY (ARRAY['cre%', 'sre%', 'sme%'])
		AND lower(t.type) NOT LIKE '%leadership%' AND lower(COALESCE(t.name, '')) NOT LIKE '%leadership%'
		AND (lower(t.type) LIKE '%-abt'
		     OR EXISTS (SELECT 1 FROM team_schedule_rota rr WHERE lower(rr.team_type) = lower(t.type) AND rr.is_active)
		     OR EXISTS (SELECT 1 FROM team_schedule_team_default_shift dd WHERE dd.team_key = t.key)
		     OR EXISTS (SELECT 1 FROM team_schedule_absence_kind kk WHERE lower(kk.moves_to_team_key) = lower(t.key))
		     OR EXISTS (SELECT 1 FROM team_schedule_assignment aa WHERE aa.team_key = t.key)
		     OR EXISTS (SELECT 1 FROM team_schedule_absence bb WHERE bb.team_key = t.key))`

	// notManagement leaves out anyone holding a management role -- the
	// Americas team's lead, the CRE and CS heads. They sit above the teams
	// rather than working a rota on one, so a team's view of its rota does not
	// list them. Applied to team reads only: somebody reading their own rota
	// by id or email still sees all of it, and the ladder's on-duty read is
	// not filtered at all.
	notManagement = `NOT EXISTS (SELECT 1 FROM team_member mgr
		WHERE mgr.user_id = %s AND mgr.role IN ('americas_team_lead', 'cre_head', 'cs_head'))`
	teamDisplayOrder = `(lower(t.type) LIKE '%abt') DESC, t.name`

	// movedWithinRota is whether absence ab, of kind k, moved its person onto
	// the team assignment a is filed under, or onto another team of the same
	// rota. Either way the span is not time away for a: somebody on the
	// Brazil rotation works the Americas team's shifts, and somebody on the
	// SaaS Night cover is still on the SaaS rota, whichever of its teams a
	// turn of theirs is filed under. The second matters on the edges of a
	// span: a TZ3 night starts the day before the move does and runs into it.
	movedWithinRota = `(k.moves_to_team_key IS NOT NULL
		AND (lower(k.moves_to_team_key) = lower(a.team_key)
		     OR EXISTS (SELECT 1 FROM team mt
		                  JOIN team ta ON lower(ta.key) = lower(a.team_key)
		                  JOIN team_schedule_rota mr ON lower(mr.team_type) = lower(mt.type) AND mr.is_active
		                 WHERE lower(mt.key) = lower(k.moves_to_team_key)
		                   AND lower(ta.type) = lower(mt.type))))`
)

// Catalogue returns the zones, windows and absence kinds in one read. The UI
// needs all three to draw a single day, so serving them separately would only
// cost round trips.
func (r *scheduleRepository) Catalogue(ctx context.Context) (domain.ScheduleCatalogue, error) {
	cat := domain.ScheduleCatalogue{
		Zones:        []domain.ScheduleZone{},
		Shifts:       []domain.ScheduleShift{},
		AbsenceKinds: []domain.ScheduleAbsenceKind{},
		Teams:        []domain.ScheduleTeam{},
		Rotas:        []domain.ScheduleRota{},
	}

	// The teams the rota is run for. type carries the family the registry
	// spells CRE-ABT / SRE-ABT / CRE, so the leading word is the group and an
	// ABT is a team within it.
	//
	// The ABTs come first, then the teams that hold no ABT rotation. Ordering
	// by name alone put Americas above Atlas and Migration in among the ABTs,
	// which is backwards for a reader scanning the roster for their own team:
	// the ABTs are the rota, and the others are the exceptions to it. Name
	// still orders within each group, so the position stays stable enough for
	// a client to colour by -- the same window function and ORDER BY, so a
	// team's sortOrder always matches where it actually appears.
	teamRows, err := r.db.Query(ctx, `
		SELECT t.key, t.name,
		       (SELECT d.shift_code FROM team_schedule_team_default_shift d WHERE d.team_key = t.key),
		       `+teamFamilyExpr+`,
		       (row_number() OVER (ORDER BY `+teamDisplayOrder+`))::int,
		       ro.code,
		       COALESCE(lower(t.type) LIKE '%abt', FALSE)
		  FROM team t
		  LEFT JOIN team_schedule_rota ro ON lower(ro.team_type) = lower(t.type) AND ro.is_active
		 WHERE `+rosteredTeamWhere+`
		 ORDER BY `+teamDisplayOrder)
	if err != nil {
		return cat, fmt.Errorf("query schedule teams: %w", err)
	}
	defer teamRows.Close()
	for teamRows.Next() {
		var t domain.ScheduleTeam
		var key *string
		if err := teamRows.Scan(&key, &t.Name, &t.DefaultShiftCode, &t.Family, &t.SortOrder, &t.RotaCode, &t.IsABT); err != nil {
			return cat, fmt.Errorf("scan schedule team: %w", err)
		}
		t.Key = stringOrEmpty(key)
		cat.Teams = append(cat.Teams, t)
	}
	if err := teamRows.Err(); err != nil {
		return cat, fmt.Errorf("query schedule teams: %w", err)
	}
	teamRows.Close()

	// Each team's members, with their role and whether they are active.
	// Reads team_member.role and "user".is_active and nothing newer, which
	// every deployed schema has, so a database without the later team_member
	// columns still serves the catalogue.
	byKey := make(map[string]int, len(cat.Teams))
	for i := range cat.Teams {
		cat.Teams[i].Members = []domain.ScheduleTeamMember{}
		cat.Teams[i].Leads = []domain.ScheduleTeamMember{}
		byKey[cat.Teams[i].Key] = i
	}
	//
	// An SME Git issue team keeps its people in sme_git_issue_member, not
	// team_member (worklogs, CR approvals and profiles read team_member and
	// must not see them), so they are read from there: a lead in
	// sme_git_issue_lead is a lead here. Only active internal users: the
	// rows stay when someone leaves or becomes external (so one who comes
	// back is a member again), but such a person is never put on the roster.
	memberRows, err := r.db.Query(ctx, `
		SELECT t.key, u.id::text, `+engineerName+` AS name, COALESCE(u.email, ''), tm.role, COALESCE(u.is_active, TRUE)
		  FROM team_member tm
		  JOIN team t ON t.id = tm.team_id
		  JOIN "user" u ON u.id = tm.user_id
		 WHERE t.key IS NOT NULL
		   AND `+fmt.Sprintf(notManagement, "tm.user_id")+`
		UNION ALL
		SELECT t.key, u.id::text, `+engineerName+`, COALESCE(u.email, ''),
		       CASE WHEN EXISTS (SELECT 1 FROM sme_git_issue_lead gl
		                          WHERE gl.team_id = gm.team_id AND gl.user_id = gm.user_id)
		            THEN 'lead' ELSE 'engineer' END,
		       COALESCE(u.is_active, TRUE)
		  FROM sme_git_issue_member gm
		  JOIN team t ON t.id = gm.team_id
		  JOIN "user" u ON u.id = gm.user_id
		 WHERE t.key IS NOT NULL
		   AND u.is_active AND u.user_type = 'INTERNAL'::user_type_enum
		 ORDER BY 1, 3`)
	if err != nil {
		return cat, fmt.Errorf("query schedule team members: %w", err)
	}
	defer memberRows.Close()
	for memberRows.Next() {
		var key string
		var m domain.ScheduleTeamMember
		if err := memberRows.Scan(&key, &m.UserID, &m.Name, &m.Email, &m.Role, &m.IsActive); err != nil {
			return cat, fmt.Errorf("scan schedule team member: %w", err)
		}
		m.IsLead = m.Role == "lead" || m.Role == "americas_team_lead"
		if i, ok := byKey[key]; ok {
			cat.Teams[i].Members = append(cat.Teams[i].Members, m)
		}
	}
	if err := memberRows.Err(); err != nil {
		return cat, fmt.Errorf("query schedule team members: %w", err)
	}

	// Each team's heads: the americas_team_lead holders notManagement leaves
	// out of Members above. Read only to name them; nothing about the rota
	// changes. team_member can repeat a person on a team, hence DISTINCT ON.
	headRows, err := r.db.Query(ctx, `
		SELECT DISTINCT ON (t.key, u.id) t.key, u.id::text, `+engineerName+`, COALESCE(u.email, ''), tm.role, COALESCE(u.is_active, TRUE)
		  FROM team_member tm
		  JOIN team t ON t.id = tm.team_id
		  JOIN "user" u ON u.id = tm.user_id
		 WHERE t.key IS NOT NULL
		   AND tm.role = 'americas_team_lead'
		 ORDER BY t.key, u.id`)
	if err != nil {
		return cat, fmt.Errorf("query schedule team heads: %w", err)
	}
	defer headRows.Close()
	for headRows.Next() {
		var key string
		var m domain.ScheduleTeamMember
		if err := headRows.Scan(&key, &m.UserID, &m.Name, &m.Email, &m.Role, &m.IsActive); err != nil {
			return cat, fmt.Errorf("scan schedule team head: %w", err)
		}
		m.IsLead = true
		if i, ok := byKey[key]; ok {
			cat.Teams[i].Heads = append(cat.Teams[i].Heads, m)
		}
	}
	if err := headRows.Err(); err != nil {
		return cat, fmt.Errorf("query schedule team heads: %w", err)
	}
	headRows.Close()

	// Each team's leads: every lead and americas_team_lead holder, with no
	// notManagement filter. Somebody who leads this team and heads another
	// is in neither its Members nor its Heads; a reader that writes to a
	// team's leads (the rota-not-complete warning) reads them here. One row
	// a person, preferring lead, ordered by name.
	leadRows, err := r.db.Query(ctx, `
		SELECT key, id, name, email, role, active FROM (
			SELECT DISTINCT ON (t.key, u.id) t.key, u.id::text AS id, `+engineerName+` AS name,
			       COALESCE(u.email, '') AS email, tm.role, COALESCE(u.is_active, TRUE) AS active
			  FROM team_member tm
			  JOIN team t ON t.id = tm.team_id
			  JOIN "user" u ON u.id = tm.user_id
			 WHERE t.key IS NOT NULL
			   AND tm.role IN ('lead', 'americas_team_lead')
			 ORDER BY t.key, u.id, tm.role DESC) l
		 ORDER BY key, name, id`)
	if err != nil {
		return cat, fmt.Errorf("query schedule team leads: %w", err)
	}
	defer leadRows.Close()
	for leadRows.Next() {
		var key string
		var m domain.ScheduleTeamMember
		if err := leadRows.Scan(&key, &m.UserID, &m.Name, &m.Email, &m.Role, &m.IsActive); err != nil {
			return cat, fmt.Errorf("scan schedule team lead: %w", err)
		}
		m.IsLead = true
		if i, ok := byKey[key]; ok {
			cat.Teams[i].Leads = append(cat.Teams[i].Leads, m)
		}
	}
	if err := leadRows.Err(); err != nil {
		return cat, fmt.Errorf("query schedule team leads: %w", err)
	}

	zoneRows, err := r.db.Query(ctx, `
		SELECT z.id, z.code, z.label, w.code, z.sort_order, ro.code
		FROM team_schedule_zone z
		LEFT JOIN team_schedule_zone w ON w.id = z.weekend_zone_id
		LEFT JOIN team_schedule_rota ro ON ro.id = z.rota_id
		WHERE z.is_active ORDER BY z.sort_order`)
	if err != nil {
		return cat, fmt.Errorf("query schedule zones: %w", err)
	}
	defer zoneRows.Close()
	for zoneRows.Next() {
		var z domain.ScheduleZone
		if err := zoneRows.Scan(&z.ID, &z.Code, &z.Label, &z.WeekendZoneCode, &z.SortOrder, &z.RotaCode); err != nil {
			return cat, fmt.Errorf("scan schedule zone: %w", err)
		}
		cat.Zones = append(cat.Zones, z)
	}
	if err := zoneRows.Err(); err != nil {
		return cat, fmt.Errorf("iterate schedule zones: %w", err)
	}

	shiftRows, err := r.db.Query(ctx, `
		SELECT s.id, s.code, s.short_code, s.label, s.family::text, z.code, s.tier::text,
		       s.day_scope::text, s.start_minute, s.end_minute, s.authoring_time_zone,
		       s.is_on_call, s.is_escalation, s.is_rotation, s.crosses_midnight, s.colour_token, s.sort_order,
		       s.shared_across_teams
		FROM team_schedule_shift s
		LEFT JOIN team_schedule_zone z ON z.id = s.zone_id
		WHERE s.is_active ORDER BY s.family, s.sort_order`)
	if err != nil {
		return cat, fmt.Errorf("query schedule shifts: %w", err)
	}
	defer shiftRows.Close()
	for shiftRows.Next() {
		var s domain.ScheduleShift
		if err := shiftRows.Scan(&s.ID, &s.Code, &s.ShortCode, &s.Label, &s.Family, &s.ZoneCode, &s.Tier,
			&s.DayScope, &s.StartMinute, &s.EndMinute, &s.AuthoringTimeZone,
			&s.IsOnCall, &s.IsEscalation, &s.IsRotation, &s.CrossesMidnight, &s.ColourToken, &s.SortOrder,
			&s.SharedAcrossTeams); err != nil {
			return cat, fmt.Errorf("scan schedule shift: %w", err)
		}
		cat.Shifts = append(cat.Shifts, s)
	}
	if err := shiftRows.Err(); err != nil {
		return cat, fmt.Errorf("iterate schedule shifts: %w", err)
	}

	// The named rotations inside each family (SRE's SaaS and IaaS, SME's
	// products), with the rules their sheets state.
	rotaRows, err := r.db.Query(ctx, `
		SELECT code, label, family::text, rotates, escalation_minutes, source_sheet, sort_order,
		       to_char(special_starts_on, 'YYYY-MM-DD'), to_char(special_ends_on, 'YYYY-MM-DD')
		FROM team_schedule_rota WHERE is_active ORDER BY family, sort_order, code`)
	if err != nil {
		return cat, fmt.Errorf("query schedule rotas: %w", err)
	}
	defer rotaRows.Close()
	for rotaRows.Next() {
		var ro domain.ScheduleRota
		if err := rotaRows.Scan(&ro.Code, &ro.Label, &ro.Family, &ro.Rotates, &ro.EscalationMinutes, &ro.SourceSheet, &ro.SortOrder,
			&ro.SpecialStartsOn, &ro.SpecialEndsOn); err != nil {
			return cat, fmt.Errorf("scan schedule rota: %w", err)
		}
		cat.Rotas = append(cat.Rotas, ro)
	}
	if err := rotaRows.Err(); err != nil {
		return cat, fmt.Errorf("iterate schedule rotas: %w", err)
	}

	kindRows, err := r.db.Query(ctx, `
		SELECT id, code, short_code, label, bucket, colour_token, sort_order,
		       created_by IS DISTINCT FROM 'migration', family::text, NOT is_active,
		       moves_to_team_key, works_rota_there, shows_as_shift_code,
		       excludes_from_timesheet, description
		FROM team_schedule_absence_kind ORDER BY sort_order`)
	if err != nil {
		return cat, fmt.Errorf("query schedule absence kinds: %w", err)
	}
	defer kindRows.Close()
	for kindRows.Next() {
		var k domain.ScheduleAbsenceKind
		if err := kindRows.Scan(&k.ID, &k.Code, &k.ShortCode, &k.Label, &k.Bucket, &k.ColourToken, &k.SortOrder, &k.Custom, &k.Family, &k.Retired, &k.MovesToTeamKey, &k.WorksRotaThere, &k.ShowsAsShiftCode, &k.ExcludesFromTimesheet, &k.Description); err != nil {
			return cat, fmt.Errorf("scan schedule absence kind: %w", err)
		}
		cat.AbsenceKinds = append(cat.AbsenceKinds, k)
	}
	if err := kindRows.Err(); err != nil {
		return cat, fmt.Errorf("iterate schedule absence kinds: %w", err)
	}

	return cat, nil
}

// SearchAssignments returns the rota over a date window.
//
// With IncludeOvernight, a block whose rota_date falls before From but which
// is still running into it is included too: that is the night crew a day view
// shows at the top, rostered for yesterday but working this morning. It is
// matched on the resolved instants rather than on rota_date, which is exactly
// what the window index is for.
func (r *scheduleRepository) SearchAssignments(ctx context.Context, req domain.SearchScheduleAssignmentsRequest) ([]domain.ScheduleAssignment, error) {
	args := []any{req.From, req.To}
	where := `WHERE a.rota_date BETWEEN $1::date AND $2::date`
	if req.IncludeOvernight {
		// The boundary is midnight in the shift's own office, not in the
		// database session's zone. `$1::date::timestamptz` resolves against
		// the session -- UTC in every deployment of this service -- so a
		// Colombo-authored block ending 00:30 IST (19:00Z the day before) was
		// not > the UTC midnight of the day it plainly runs into, and dropped
		// out of that day's view. Every other date boundary in this feature
		// already goes through authoring_time_zone; this one did not.
		//
		// Only the day before can run into $1: a window starts before
		// midnight of its own rota day and lasts at most 24 hours
		// (team_schedule_shift_end_minute_check), and every assignment's
		// instants are resolved from its shift, which cannot change once used.
		// Naming that one day, rather than every earlier one, keeps this on
		// the rota_date index instead of scanning the whole history.
		where = `WHERE (a.rota_date BETWEEN $1::date AND $2::date
		          OR (a.rota_date = $1::date - 1
		              AND a.ends_at > ($1::date::timestamp AT TIME ZONE s.authoring_time_zone)))`
	}
	if len(req.TeamKeys) > 0 {
		args = append(args, req.TeamKeys)
		where += fmt.Sprintf(" AND a.team_key = ANY($%d)", len(args))
	}
	if req.UserID == "" && req.UserEmail == "" {
		where += " AND " + fmt.Sprintf(notManagement, "a.user_id")
	}
	if req.Family != "" {
		args = append(args, req.Family)
		where += fmt.Sprintf(" AND s.family = $%d::team_schedule_shift_family_enum", len(args))
	}
	if req.UserID != "" {
		args = append(args, req.UserID)
		where += fmt.Sprintf(" AND a.user_id = $%d", len(args))
	}
	if req.UserEmail != "" {
		args = append(args, req.UserEmail)
		where += fmt.Sprintf(" AND LOWER(u.email) = LOWER($%d)", len(args))
	}
	if req.ExcludeAbsent {
		// Asked of the rota day rather than an instant: a whole shift is about
		// to be announced, and the day it is rostered for is the day leave is
		// granted against.
		where += " AND " + reminderAbsenceOn("a.rota_date")
	}

	rows, err := r.db.Query(ctx, `SELECT `+assignmentColumns+assignmentFrom+" "+where+
		" ORDER BY a.rota_date, a.starts_at, s.sort_order, u.name", args...)
	if err != nil {
		return nil, fmt.Errorf("query schedule assignments: %w", err)
	}
	defer rows.Close()
	return scanAssignments(rows)
}

// OnDutyAt answers "who is responsible at this instant" -- the question an
// alert escalation asks. Matched against the resolved window as a range, so
// it is an index scan rather than a comparison over every row.
func (r *scheduleRepository) OnDutyAt(ctx context.Context, at time.Time, includeOnLeave bool) ([]domain.ScheduleAssignment, error) {
	// Somebody on leave is not on duty, whatever their assignment row says.
	//
	// The two facts are stored independently -- a rotation is generated weeks
	// ahead, leave is granted against it afterwards -- so the assignment
	// survives the absence and this query has to reconcile them. Without the
	// exclusion, "who do I page right now" answers with someone on annual
	// leave, which is the one thing it must never do.
	//
	// Every kind counts, not just leave. The catalogue's three buckets are
	// LEAVE, ALLOCATION and EXCLUDED, and none of them describes somebody who
	// is available: an allocation is work they are doing instead, and
	// "excluded from rota" is the plainest case of all. Filtering by bucket
	// would only reintroduce the bug for whichever bucket was left out.
	//
	// The span is closed at both ends because a leave day is a whole day, and
	// it is compared against the date in the shift's own authoring zone: leave
	// is granted as a calendar day by someone in that office, not as an
	// instant.
	//
	// includeOnLeave is for a caller that decides for itself what to do with
	// somebody on leave (Case Paging's onLeave: call): the excluded rows come
	// back too, after the available ones, marked OnLeave.
	onDuty, err := r.onDutyRows(ctx, at, "NOT EXISTS")
	if err != nil || !includeOnLeave {
		return onDuty, err
	}
	away, err := r.onDutyRows(ctx, at, "EXISTS")
	if err != nil {
		return nil, err
	}
	for i := range away {
		away[i].OnLeave = true
	}
	return append(onDuty, away...), nil
}

// onDutyRows is the assignments live at the instant whose engineer is (exists
// "EXISTS") or is not ("NOT EXISTS") away that day.
func (r *scheduleRepository) onDutyRows(ctx context.Context, at time.Time, exists string) ([]domain.ScheduleAssignment, error) {
	rows, err := r.db.Query(ctx, `SELECT `+assignmentColumns+assignmentFrom+`
		WHERE tstzrange(a.starts_at, a.ends_at, '[)') @> $1::timestamptz
		  AND `+absenceOn(exists, "($1::timestamptz AT TIME ZONE s.authoring_time_zone)::date")+`
		ORDER BY a.tier NULLS LAST, s.sort_order, u.name`, at)
	if err != nil {
		return nil, fmt.Errorf("query on-duty assignments: %w", err)
	}
	defer rows.Close()
	return scanAssignments(rows)
}

// absenceOn is the on-duty rule for "this assignment's person is away on
// day": exists is "EXISTS" (they are away) or "NOT EXISTS" (they are not). The
// on-duty lookup and its include-on-leave mode read it. Every absence kind
// counts, allocations included. Both arguments are always constants from this
// file, never caller input: day is a SQL date expression over the assignment
// (a) and its shift (s).
func absenceOn(exists, day string) string {
	return awayOn(exists, day, "")
}

// reminderAbsenceOn is the rota search's excludeAbsent rule (the rota
// reminders): absenceOn, except that an allocation that moves nobody (Allo-INT,
// Allo-EXT, ENG, ...) does not count. An allocation does not hide a turn on
// the same day, so a person with one still works that turn and must get its
// reminder. Leave and "excluded from rota" still count, and so does an
// allocation that moves its person to another team (Brazil rotation,
// Migration), with absenceOn's same exception for the team it moved them to.
// So do the holiday tags, Public holiday (PH, migration 0283) and Year-end
// vacation (YE-VAC, 0390): they take their person off the rota that day, so
// they must not be reminded of a turn on it.
// A moving tag whose destination is not set (no team matched when 0202 set
// it, or the team was deleted: ON DELETE SET NULL) still counts as away: it is
// told apart by works_rota_there, shows_as_shift_code or its built-in code,
// never by a NULL moves_to_team_key alone.
// The on-duty lookup keeps absenceOn for now, so the two differ for a person
// with such an allocation on a turn day.
func reminderAbsenceOn(day string) string {
	return awayOn("NOT EXISTS", day,
		`AND NOT (k.bucket = 'ALLOCATION'
		          AND k.moves_to_team_key IS NULL
		          AND NOT k.works_rota_there
		          AND k.shows_as_shift_code IS NULL
		          AND k.code NOT IN ('ALLO_BR', 'MIGRATION', 'PH', 'YE-VAC'))`)
}

// awayOn is the shared body of absenceOn and reminderAbsenceOn; also is a
// further constant condition on the absence (ab) and its kind (k), or "".
func awayOn(exists, day, also string) string {
	return exists + ` (
		        SELECT 1 FROM team_schedule_absence ab
		        JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
		        WHERE ab.user_id = a.user_id
		          AND daterange(ab.starts_on, ab.ends_on, '[]') @> ` + day + `
		          -- Away from every team but the one the span moved them to,
		          -- and that team's rota: someone on the Brazil rotation is
		          -- working the Americas rota, and is on duty for its shifts.
		          AND NOT ` + movedWithinRota + `
		          ` + also + `
		      )`
}

// SearchAbsences returns every absence overlapping the window. An absence
// with no end date is open-ended and overlaps any window that starts after it.
func (r *scheduleRepository) SearchAbsences(ctx context.Context, req domain.SearchScheduleAbsencesRequest) ([]domain.ScheduleAbsence, error) {
	args := []any{req.From, req.To}
	where := `WHERE daterange(ab.starts_on, ab.ends_on, '[]') && daterange($1::date, $2::date, '[]')`
	if len(req.TeamKeys) > 0 {
		args = append(args, req.TeamKeys)
		// A span a kind moved somebody away on is read with their own team's
		// too: a lead looking at their team should still find the engineer
		// who is on the Brazil rotation, under the team they went to.
		where += fmt.Sprintf(" AND (ab.team_key = ANY($%d) OR ab.home_team_key = ANY($%d))", len(args), len(args))
	}
	if req.UserID == "" && req.UserEmail == "" {
		where += " AND " + fmt.Sprintf(notManagement, "ab.user_id")
	}
	if req.UserID != "" {
		args = append(args, req.UserID)
		where += fmt.Sprintf(" AND ab.user_id = $%d", len(args))
	}
	if req.UserEmail != "" {
		args = append(args, req.UserEmail)
		where += fmt.Sprintf(" AND LOWER(u.email) = LOWER($%d)", len(args))
	}

	rows, err := r.db.Query(ctx, `
		SELECT ab.id, u.id, `+engineerName+`, COALESCE(u.email, ''), FALSE,
		       ab.team_key, k.code, ab.starts_on, ab.ends_on, ab.note, ab.allocated_to, ab.home_team_key
		FROM team_schedule_absence ab
		JOIN "user" u ON u.id = ab.user_id
		JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
		`+where+` ORDER BY ab.starts_on, u.name`, args...)
	if err != nil {
		return nil, fmt.Errorf("query schedule absences: %w", err)
	}
	defer rows.Close()

	out := []domain.ScheduleAbsence{}
	for rows.Next() {
		var ab domain.ScheduleAbsence
		var startsOn time.Time
		var endsOn *time.Time
		if err := rows.Scan(&ab.ID, &ab.Engineer.UserID, &ab.Engineer.Name, &ab.Engineer.Email,
			&ab.Engineer.IsLead, &ab.TeamKey, &ab.KindCode, &startsOn, &endsOn, &ab.Note, &ab.AllocatedTo, &ab.HomeTeamKey); err != nil {
			return nil, fmt.Errorf("scan schedule absence: %w", err)
		}
		ab.StartsOn = startsOn.Format("2006-01-02")
		if endsOn != nil {
			s := endsOn.Format("2006-01-02")
			ab.EndsOn = &s
		}
		out = append(out, ab)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schedule absences: %w", err)
	}
	return out, nil
}

// ── lead edit ───────────────────────────────────────────────────────────────

// AssignmentByID returns one assignment, or a NotFoundError.
func (r *scheduleRepository) AssignmentByID(ctx context.Context, id string) (domain.ScheduleAssignment, error) {
	rows, err := r.db.Query(ctx, `SELECT `+assignmentColumns+assignmentFrom+`
		WHERE a.id = $1::uuid`, id)
	if err != nil {
		return domain.ScheduleAssignment{}, fmt.Errorf("query assignment by id: %w", err)
	}
	defer rows.Close()
	out, err := scanAssignments(rows)
	if err != nil {
		return domain.ScheduleAssignment{}, err
	}
	if len(out) == 0 {
		return domain.ScheduleAssignment{}, &apierror.NotFoundError{Msg: "no such assignment"}
	}
	return out[0], nil
}

// LeadsTeam reports whether the caller leads the given team. A Product SME
// team's leads are in sme_git_issue_lead (active internal users only), not
// team_member.
//
// Matched on email rather than id because that is what a verified identity
// carries, and lowercased on both sides: an identity provider is free to return
// a different case from the one stored, and an exact compare would silently
// deny a real lead.
func (r *scheduleRepository) LeadsTeam(ctx context.Context, userEmail, teamKey string) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1
		    FROM team_member tm
		    JOIN "user" u ON u.id = tm.user_id
		    JOIN team t    ON t.id = tm.team_id
		   WHERE lower(u.email) = lower($1)
		     AND tm.role IN ('lead', 'americas_team_lead')
		     AND t.key = lower($2)
		) OR EXISTS (
		  SELECT 1
		    FROM sme_git_issue_lead gl
		    JOIN "user" u ON u.id = gl.user_id
		    JOIN team t    ON t.id = gl.team_id
		   WHERE lower(u.email) = lower($1)
		     AND `+smeGitIssueActiveInternal+`
		     AND t.key = lower($2)
		)`, userEmail, teamKey).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check team lead: %w", err)
	}
	return ok, nil
}

// smeGitIssueActiveInternal is who counts among a Product SME team's people
// (sme_git_issue_member / _lead, user u): an active internal user. The rows
// stay when someone leaves, so one who comes back counts again.
const smeGitIssueActiveInternal = `u.is_active AND u.user_type = 'INTERNAL'::user_type_enum`

// UserInTeam implements ScheduleRepository. An SME Git issue team's people
// are in sme_git_issue_member, so membership there counts too, for an active
// internal user only.
func (r *scheduleRepository) UserInTeam(ctx context.Context, userID, teamKey string) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			  FROM team_member tm
			  JOIN team t ON t.id = tm.team_id
			 WHERE tm.user_id = $1::uuid
			   AND t.key = lower($2))
		    OR EXISTS (
			SELECT 1
			  FROM sme_git_issue_member gm
			  JOIN team t ON t.id = gm.team_id
			  JOIN "user" u ON u.id = gm.user_id
			 WHERE gm.user_id = $1::uuid
			   AND `+smeGitIssueActiveInternal+`
			   AND t.key = lower($2))`, userID, teamKey).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check team membership: %w", err)
	}
	return ok, nil
}

// slotConflict turns the database refusing a second window for one person
// into a ConflictError the lead can act on, or returns nil for any other error.
//
// A person cannot be on two overlapping windows, whatever team each is for
// (team_schedule_assignment_no_overlap / _no_overlap_regular), nor twice on one
// window on one day (team_schedule_assignment_unique_slot). Replacing a day
// clears only the lead's own team's rows, so a window this person already
// holds on another team's rota is still there, and the insert collides with
// it. Unhandled, that surfaced as a 500 and the picker could only say that
// nothing had saved.
func slotConflict(err error, isoDate string) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return nil
	}
	if pgErr.Code != "23P01" && !(pgErr.Code == "23505" && pgErr.ConstraintName == "team_schedule_assignment_unique_slot") {
		return nil
	}
	on := ""
	if isoDate != "" {
		on = " on " + isoDate
	}
	return &apierror.ConflictError{
		Msg: "this person already has a window that overlaps this one" + on +
			", possibly on another team's rota; clear that one first",
	}
}

// lockPersonDay serialises the writes to one person's rota day. Under READ
// COMMITTED two writes for the same person and day -- IST from one lead, PDT
// from another -- would each read the other's row as absent and both commit,
// leaving two sets of regular hours that regularHoursConflict exists to stop.
// Taken before the day's rows are displaced or checked and held to the commit,
// so the second write waits and then reads what the first left. A span locks
// its days in date order and holds one person, so two spans never wait on each
// other in a cycle; a rota import locks each assignment's days in turn.
func lockPersonDay(ctx context.Context, tx pgx.Tx, userID, isoDate string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0::bigint))`,
		"team-schedule-person-day:"+userID+":"+isoDate); err != nil {
		return fmt.Errorf("lock the rota day %s: %w", isoDate, err)
	}
	return nil
}

// lockSMEGitIssueMember holds a Product SME team member's row (KEY SHARE) for
// a write that gives them a turn on that team, and refuses the write when they
// are no longer an active internal member. DeleteMember deletes that row and
// then takes the person's upcoming turns off in one transaction, so the two
// wait on each other: a turn written first is taken off by the removal, and a
// turn written after it finds no member. The service's earlier membership
// check alone left a window between the two. Any other team needs nothing.
// Taken before lockPersonDay, the order every write uses.
func lockSMEGitIssueMember(ctx context.Context, tx pgx.Tx, userID, teamKey string) error {
	var sme bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM sme_git_issue_team g JOIN team t ON t.id = g.team_id
		                WHERE t.key = lower($1))`, teamKey).Scan(&sme); err != nil {
		return fmt.Errorf("check SME team: %w", err)
	}
	if !sme {
		return nil
	}
	var id string
	err := tx.QueryRow(ctx, `
		SELECT gm.id::text
		  FROM sme_git_issue_member gm
		  JOIN team t   ON t.id = gm.team_id
		  JOIN "user" u ON u.id = gm.user_id
		 WHERE t.key = lower($1) AND gm.user_id = $2::uuid
		   AND `+smeGitIssueActiveInternal+`
		   FOR KEY SHARE OF gm`, teamKey, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.ConflictError{Msg: "this person is no longer a member of the SME team", Code: "sme_team_not_member"}
	}
	if err != nil {
		return fmt.Errorf("lock SME team member: %w", err)
	}
	return nil
}

// regularHoursConflict refuses a second set of regular hours for one person on
// one day. The caller holds lockPersonDay for that day.
//
// Regular hours (a window that is neither a rotation turn nor an escalation
// window: Regular hours IST, Americas regular hours PDT, AEST, an SRE zone's
// regular hours) say where somebody works that day, so a person has one set.
// The no-overlap constraint does not catch two that do not overlap in time --
// IST 09:00-18:00 and PDT 21:00-06:00 IST -- and replacing a day clears only
// the lead's own team's rows, so a lead of the Americas team could put PDT on
// an ABT engineer who already worked IST on their own team, and the roster
// then showed both chips every day.
//
// Called before the insert, after the day's own rows were displaced, so what
// is left is on another team (or, from CreateAssignment, anywhere). A turn or
// an escalation window is never refused here: those go on top of regular
// hours.
//
// From the roster (ApplyRange) the new regular hours replace the old ones
// when the caller may change the team that holds them (mayReplaceOn): each
// row taken off is recorded in that team's history, as a lead's own change
// would be, with a note saying what replaced it. Where the caller may not,
// they are told whose rota it is. A span's own shifts (source MOVE, the
// Brazil rotation) are never replaced: they follow the span, so the span has
// to end first. A nil mayReplaceOn (CreateAssignment, a rota import) refuses.
func regularHoursConflict(ctx context.Context, tx pgx.Tx, userID, shiftCode, teamKey, isoDate string,
	mayReplaceOn func(string) bool, actorEmail string) error {
	rows, err := tx.Query(ctx, `SELECT `+assignmentColumns+assignmentFrom+`
		  JOIN team_schedule_shift n ON n.code = $2
		 WHERE a.user_id = $1::uuid AND a.rota_date = $3::date
		   AND NOT n.is_rotation AND NOT n.is_escalation
		   AND NOT s.is_rotation AND NOT s.is_escalation
		 ORDER BY a.created_on, a.id`,
		userID, shiftCode, isoDate)
	if err != nil {
		return fmt.Errorf("read the regular hours held on %s: %w", isoDate, err)
	}
	held, err := scanAssignments(rows)
	rows.Close()
	if err != nil {
		return err
	}
	if len(held) == 0 {
		return nil
	}
	var newCode string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(short_code, code) FROM team_schedule_shift WHERE code = $1`,
		shiftCode).Scan(&newCode); err != nil {
		return fmt.Errorf("read the window being set: %w", err)
	}
	ids := make([]string, 0, len(held))
	for _, a := range held {
		heldCode, team := a.ShiftCode, a.TeamKey
		_ = tx.QueryRow(ctx, `SELECT COALESCE(s.short_code, s.code), COALESCE(t.name, $2)
			  FROM team_schedule_shift s LEFT JOIN team t ON lower(t.key) = lower($2)
			 WHERE s.code = $1`, a.ShiftCode, a.TeamKey).Scan(&heldCode, &team)
		switch {
		case a.Source == "MOVE":
			return &apierror.ConflictError{Msg: fmt.Sprintf(
				"this person works %s regular hours on %s (%s) because of a span that moves them there; end or shorten the span first",
				heldCode, isoDate, team)}
		case mayReplaceOn == nil:
			return &apierror.ConflictError{Msg: fmt.Sprintf(
				"this person already works %s regular hours on %s (%s); one person works one set of regular hours a day, so clear that one first",
				heldCode, isoDate, team)}
		case !mayReplaceOn(a.TeamKey):
			return &apierror.ConflictError{Msg: fmt.Sprintf(
				"this person already works %s regular hours on %s (%s), and that is %s's rota; ask its lead or a rota admin to take them off it first",
				heldCode, isoDate, team, team)}
		}
		note := fmt.Sprintf("replaced by %s on %s", newCode, teamKey)
		if err := recordActivity(ctx, tx, a, "DELETED", actorEmail, nil, nil, nil, &note); err != nil {
			return err
		}
		ids = append(ids, a.ID)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM team_schedule_assignment WHERE id = ANY($1::uuid[])`, ids); err != nil {
		return fmt.Errorf("replace the regular hours held on %s: %w", isoDate, err)
	}
	return nil
}

// tierHolderConflict refuses a turn whose tier somebody else already holds.
//
// A rung of the SRE pager's ladder is one person. ApplyRange used to put the
// new person on beside the old one -- its displacement only ever clears the
// person being edited -- so a second "Apollo TZ1 L1" left the pager to choose
// between them. The lead is told who holds the slot instead, and has to take
// them off first; nothing is replaced behind their back.
//
// A slot is a zone's tier on one rota day. On most windows that is per team:
// Apollo and Artemis each have their own TZ1 L1. On a window shared across
// teams (team_schedule_shift.shared_across_teams, migration 0223 -- SaaS's
// SRE_TZ3) it is one slot for the whole rota, because the zone belongs to one
// rota and the night crew pages for all of its teams. Either way the person
// being edited is never a conflict with themselves: moving them from L1 to L2
// is the displacement's job.
//
// Holding the slot is about the zone and tier, not the window: SRE_TZ1_L1 and
// SRE_TZ1 at L1 are the same rung. A row with no tier of its own holds its
// window's, as the pager reads it -- CreateAssignment stores the tier it is
// given, which can be none on a fixed-tier window.
//
// The advisory lock serialises two leads setting the same slot at once, which
// a read-then-insert would otherwise let both through. It is keyed without the
// team, so the per-team and the shared case take the same lock.
func tierHolderConflict(ctx context.Context, tx pgx.Tx,
	zoneID, zoneCode, tier, isoDate, userID, teamKey string, sharedAcrossTeams bool) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0::bigint))`,
		"team-schedule-tier-slot:"+zoneID+":"+tier+":"+isoDate); err != nil {
		return fmt.Errorf("lock the %s %s slot on %s: %w", zoneCode, tier, isoDate, err)
	}
	var holder, team string
	err := tx.QueryRow(ctx, `
		SELECT `+engineerName+`, COALESCE(t.name, a.team_key)
		  FROM team_schedule_assignment a
		  JOIN team_schedule_shift s ON s.id = a.shift_id
		  JOIN "user" u    ON u.id = a.user_id
		  LEFT JOIN team t ON lower(t.key) = lower(a.team_key)
		 WHERE a.zone_id = $1::uuid
		   AND COALESCE(a.tier, s.tier) = $2::team_schedule_tier_enum
		   AND a.rota_date = $3::date
		   AND a.user_id <> $4::uuid
		   AND ($6 OR lower(a.team_key) = lower($5))
		 ORDER BY a.created_on, a.id
		 LIMIT 1`,
		zoneID, tier, isoDate, userID, teamKey, sharedAcrossTeams).Scan(&holder, &team)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the %s %s holder on %s: %w", zoneCode, tier, isoDate, err)
	}
	if sharedAcrossTeams {
		return &apierror.ConflictError{Msg: fmt.Sprintf(
			"%s (%s) already holds %s %s on %s, and %s is one crew for the whole rota; take them off it first",
			holder, team, zoneCode, tier, isoDate, zoneCode)}
	}
	return &apierror.ConflictError{Msg: fmt.Sprintf(
		"%s already holds %s %s on %s; take them off it first", holder, zoneCode, tier, isoDate)}
}

// syncMoveShifts keeps a person's MOVE shifts in step with their spans over
// [from, to]: the shifts a span of a moving tag writes -- the Brazil rotation
// is worked as Americas cover, so each weekday of the span holds a real
// Americas cover shift on the Americas team. Those rows are what the day and
// week views and the escalation ladder read; a span that only drew them on the
// roster left the person missing from all three.
//
// Called inside the transaction that changed the spans, over the dates it
// touched. A MOVE shift no span covers any more (cut short, removed, or
// replaced by leave) is deleted; a day a span covers that has none is given
// one. A day already holding an overlapping shift is left alone -- ON CONFLICT
// DO NOTHING covers the no-overlap exclusion -- and shifts a lead placed by
// hand are never touched: only source MOVE is.
//
// A move between two teams of one rota (the SaaS Night cover) is a move: the
// person is on that team for those days and nowhere else. What they held on
// their own team over the move goes (clearHomeTeamOver), and what is left of
// theirs on those days is filed under the team they are on
// (fileTurnsWhereTheyAre) -- so nobody is listed on two teams at once.
func syncMoveShifts(ctx context.Context, tx pgx.Tx, userID, from, to, actorEmail string) error {
	if err := clearHomeTeamOver(ctx, tx, userID, from, to, actorEmail); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM team_schedule_assignment a
		 WHERE a.user_id = $1::uuid
		   AND a.source = 'MOVE'
		   AND a.rota_date BETWEEN $2::date AND $3::date
		   AND NOT EXISTS (
		         SELECT 1 FROM team_schedule_absence ab
		           JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
		           JOIN team_schedule_shift s ON s.code = k.shows_as_shift_code
		          WHERE ab.user_id = a.user_id
		            AND k.works_rota_there
		            AND lower(ab.team_key) = lower(a.team_key)
		            AND s.id = a.shift_id
		            AND daterange(ab.starts_on, ab.ends_on, '[]') @> a.rota_date
		            -- The insert's own rule, so a day that stopped being worked
		            -- (a special rotation day for a weekday window) loses its row.
		            AND team_schedule_shift_works_on(s.id, a.rota_date))`,
		userID, from, to); err != nil {
		return fmt.Errorf("remove move shifts: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO team_schedule_assignment
		  (id, created_on, updated_on, created_by, updated_by, user_id, team_id, team_key,
		   shift_id, zone_id, tier, rota_date, starts_at, ends_at, is_on_call, source, note)
		SELECT gen_random_uuid(), now(), now(), $4, $4, ab.user_id,
		       (SELECT t.id FROM team t WHERE t.key = lower(ab.team_key)), ab.team_key,
		       s.id, s.zone_id, s.tier, d::date,
		       (d::date::timestamp + make_interval(mins => s.start_minute)) AT TIME ZONE s.authoring_time_zone,
		       (d::date::timestamp + make_interval(mins => s.end_minute))   AT TIME ZONE s.authoring_time_zone,
		       s.is_on_call, 'MOVE', NULL
		  FROM team_schedule_absence ab
		  JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
		  JOIN team_schedule_shift s ON s.code = k.shows_as_shift_code
		 CROSS JOIN LATERAL generate_series(
		        GREATEST(ab.starts_on, $2::date)::timestamp,
		        LEAST(COALESCE(ab.ends_on, $3::date), $3::date)::timestamp,
		        INTERVAL '1 day') AS d
		 WHERE ab.user_id = $1::uuid
		   AND k.works_rota_there
		   AND k.moves_to_team_key IS NOT NULL
		   AND lower(ab.team_key) = lower(k.moves_to_team_key)
		   AND team_schedule_shift_works_on(s.id, d::date)
		ON CONFLICT DO NOTHING`,
		userID, from, to, actorEmail); err != nil {
		return fmt.Errorf("write move shifts: %w", err)
	}
	return fileTurnsWhereTheyAre(ctx, tx, &userID, from, to, actorEmail)
}

// movedWithinRotaOn is whether a span of person a.user_id covering
// a.rota_date moves them onto a team of the same rota as team ht (the SaaS
// Night cover for an Apollo engineer): worked there, between two teams of one
// type that a rota is run for. Brazil rotation and Migration moves are
// between teams of different types, or of a type with no rota, and are not.
const movedWithinRotaOn = `EXISTS (
	SELECT 1 FROM team_schedule_absence ab
	  JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
	  JOIN team mt ON lower(mt.key) = lower(k.moves_to_team_key)
	 WHERE ab.user_id = a.user_id
	   AND k.works_rota_there
	   AND lower(ab.team_key) = lower(k.moves_to_team_key)
	   AND daterange(ab.starts_on, ab.ends_on, '[]') @> a.rota_date
	   AND lower(mt.type) = lower(ht.type)
	   AND lower(mt.key) <> lower(ht.key)
	   AND EXISTS (SELECT 1 FROM team_schedule_rota ro WHERE lower(ro.team_type) = lower(mt.type) AND ro.is_active))`

// clearHomeTeamOver removes what a person holds on their own team on days a
// move puts them on another team of the same rota (the SaaS Night cover):
// day turns and regular hours, whoever set them, each recorded in the history
// as a lead's change would be. Their nights on a window the whole rota shares
// (TZ3) are not removed -- they go with them (fileTurnsWhereTheyAre). Over
// [from, to], for one person.
func clearHomeTeamOver(ctx context.Context, tx pgx.Tx, userID, from, to, actorEmail string) error {
	rows, err := tx.Query(ctx, `SELECT `+assignmentColumns+assignmentFrom+`
		  JOIN team ht ON lower(ht.key) = lower(a.team_key)
		 WHERE a.user_id = $1::uuid
		   AND a.rota_date BETWEEN LEAST($2::date, $3::date) AND GREATEST($2::date, $3::date)
		   AND NOT s.shared_across_teams
		   AND a.source <> 'MOVE'
		   AND `+movedWithinRotaOn, userID, from, to)
	if err != nil {
		return fmt.Errorf("read what a move replaces: %w", err)
	}
	gone, err := scanAssignments(rows)
	rows.Close()
	if err != nil {
		return err
	}
	if len(gone) == 0 {
		return nil
	}
	note := "moved to another team for these days"
	ids := make([]string, 0, len(gone))
	for _, a := range gone {
		if err := recordActivity(ctx, tx, a, "DELETED", actorEmail, nil, nil, nil, &note); err != nil {
			return err
		}
		ids = append(ids, a.ID)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM team_schedule_assignment WHERE id = ANY($1::uuid[])`, ids); err != nil {
		return fmt.Errorf("remove what a move replaces: %w", err)
	}
	return nil
}

// fileTurnsWhereTheyAre files a person's rows under the team they are on
// that day: the team a span moved them to, when it is one of the same rota
// (the SaaS Night cover), and their own team otherwise. Their TZ3 nights go
// with them that way, and a turn set from their own team's row on a day of
// the move lands on the Night cover's -- so the roster draws, and clears,
// everything of theirs on the one row they are on, and no view lists them on
// two teams. When the move is cut short, what is left on the days it no
// longer covers comes back to their own team.
//
// Over [from, to], for one person, or for everybody when userID is nil (a
// generated month). MOVE rows are never refiled: they belong to their span.
func fileTurnsWhereTheyAre(ctx context.Context, tx pgx.Tx, userID *string, from, to, actorEmail string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE team_schedule_assignment a
		   SET team_key = mt.key, team_id = mt.id, updated_on = now(), updated_by = $4
		  FROM team_schedule_absence ab, team_schedule_absence_kind k, team mt, team ht
		 WHERE ($1::uuid IS NULL OR a.user_id = $1::uuid)
		   AND a.rota_date BETWEEN LEAST($2::date, $3::date) AND GREATEST($2::date, $3::date)
		   AND a.source <> 'MOVE'
		   AND ab.user_id = a.user_id AND k.id = ab.kind_id
		   AND k.works_rota_there AND k.moves_to_team_key IS NOT NULL
		   AND lower(ab.team_key) = lower(k.moves_to_team_key)
		   AND daterange(ab.starts_on, ab.ends_on, '[]') @> a.rota_date
		   AND lower(mt.key) = lower(k.moves_to_team_key)
		   AND lower(ht.key) = lower(a.team_key)
		   AND lower(ht.type) = lower(mt.type)
		   AND lower(a.team_key) <> lower(mt.key)
		   AND EXISTS (SELECT 1 FROM team_schedule_rota ro WHERE lower(ro.team_type) = lower(mt.type) AND ro.is_active)`,
		userID, from, to, actorEmail); err != nil {
		return fmt.Errorf("file turns under the team moved to: %w", err)
	}
	// Back home: a row filed under a team people are moved to (the Night
	// cover) that the person is no member of, with no span moving them there
	// that day, goes to the team of the same rota they are a member of.
	if _, err := tx.Exec(ctx, `
		UPDATE team_schedule_assignment a
		   SET (team_key, team_id) = (
		         SELECT t.key, t.id
		           FROM team_member m
		           JOIN team t  ON t.id = m.team_id
		           JOIN team ht ON lower(ht.key) = lower(a.team_key)
		          WHERE m.user_id = a.user_id AND lower(t.type) = lower(ht.type)
		          ORDER BY t.key LIMIT 1),
		       updated_on = now(), updated_by = $4
		  FROM team ft
		 WHERE ($1::uuid IS NULL OR a.user_id = $1::uuid)
		   AND a.rota_date BETWEEN LEAST($2::date, $3::date) AND GREATEST($2::date, $3::date)
		   AND a.source <> 'MOVE'
		   AND lower(ft.key) = lower(a.team_key)
		   AND EXISTS (SELECT 1 FROM team_schedule_absence_kind mk
		                WHERE lower(mk.moves_to_team_key) = lower(ft.key) AND mk.works_rota_there)
		   AND EXISTS (SELECT 1 FROM team_schedule_rota ro WHERE lower(ro.team_type) = lower(ft.type) AND ro.is_active)
		   AND EXISTS (SELECT 1 FROM team_member m JOIN team t ON t.id = m.team_id
		                WHERE m.user_id = a.user_id AND lower(t.type) = lower(ft.type))
		   AND NOT EXISTS (SELECT 1 FROM team_member m WHERE m.user_id = a.user_id AND m.team_id = ft.id)
		   AND NOT EXISTS (
		         SELECT 1 FROM team_schedule_absence ab
		           JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
		          WHERE ab.user_id = a.user_id
		            AND lower(k.moves_to_team_key) = lower(a.team_key)
		            AND daterange(ab.starts_on, ab.ends_on, '[]') @> a.rota_date)`,
		userID, from, to, actorEmail); err != nil {
		return fmt.Errorf("file turns back home: %w", err)
	}
	return nil
}

// MovedToTeamOver reports whether the person spends the whole of [from, to]
// on a span that moved them to teamKey -- the Brazil rotation, filed under the
// Americas team -- and if so which team they belong to. That is what lets the
// Americas lead roster somebody who is not an Americas member, and the home
// team's lead keep charge of the span itself.
func (r *scheduleRepository) MovedToTeamOver(ctx context.Context, userID, teamKey, from, to string) (string, bool, error) {
	var home *string
	err := r.db.QueryRow(ctx, `
		SELECT ab.home_team_key
		  FROM team_schedule_absence ab
		  JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
		 WHERE ab.user_id = $1::uuid
		   AND lower(ab.team_key) = lower($2)
		   AND k.moves_to_team_key IS NOT NULL
		   AND lower(k.moves_to_team_key) = lower($2)
		   AND daterange(ab.starts_on, ab.ends_on, '[]') @> daterange(LEAST($3::date, $4::date), GREATEST($3::date, $4::date), '[]')
		 LIMIT 1`, userID, teamKey, from, to).Scan(&home)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("check moved to team: %w", err)
	}
	return stringOrEmpty(home), true, nil
}

// TeamsShareRota implements ScheduleRepository.
func (r *scheduleRepository) TeamsShareRota(ctx context.Context, a, b string) (bool, error) {
	var ok bool
	if err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1 FROM team ta
		    JOIN team tb ON lower(tb.type) = lower(ta.type)
		    JOIN team_schedule_rota ro ON lower(ro.team_type) = lower(ta.type) AND ro.is_active
		   WHERE lower(ta.key) = lower($1) AND lower(tb.key) = lower($2))`, a, b).Scan(&ok); err != nil {
		return false, fmt.Errorf("check teams share a rota: %w", err)
	}
	return ok, nil
}

// recordActivity writes one row of history. Always called on the same tx as the
// change it describes.
func recordActivity(ctx context.Context, tx pgx.Tx, a domain.ScheduleAssignment,
	action, actorEmail string, field, oldV, newV, note *string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO team_schedule_assignment_activity
		  (id, created_on, created_by, assignment_id, user_id, team_key, rota_date,
		   shift_code, action, field_name, old_value, new_value, actor_email, note)
		VALUES (gen_random_uuid(), now(), $1, $2::uuid, $3::uuid, $4, $5::date, $6, $7, $8, $9, $10, $1, $11)`,
		actorEmail, a.ID, a.Engineer.UserID, a.TeamKey, a.RotaDate, a.ShiftCode,
		action, field, oldV, newV, note)
	if err != nil {
		return fmt.Errorf("record schedule activity: %w", err)
	}
	return nil
}

// CreateAssignment puts somebody on a window.
//
// The instants come from the shift, never from the caller: a hand-placed cover
// that claimed its own start and end could drift from the window it is supposed
// to be, and nothing downstream would notice.
func (r *scheduleRepository) CreateAssignment(ctx context.Context, req domain.CreateScheduleAssignmentRequest, actorEmail string) (domain.ScheduleAssignment, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return domain.ScheduleAssignment{}, fmt.Errorf("begin create assignment: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return domain.ScheduleAssignment{}, err
	}

	if err := lockSMEGitIssueMember(ctx, tx, req.UserID, req.TeamKey); err != nil {
		return domain.ScheduleAssignment{}, err
	}
	if err := lockPersonDay(ctx, tx, req.UserID, req.RotaDate); err != nil {
		return domain.ScheduleAssignment{}, err
	}
	if err := regularHoursConflict(ctx, tx, req.UserID, req.ShiftCode, req.TeamKey, req.RotaDate, nil, actorEmail); err != nil {
		return domain.ScheduleAssignment{}, err
	}

	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO team_schedule_assignment
		  (id, created_on, updated_on, created_by, updated_by, user_id, team_id, team_key,
		   shift_id, zone_id, tier, rota_date, starts_at, ends_at, is_on_call, source, note)
		SELECT gen_random_uuid(), now(), now(), $1, $1, $2::uuid,
		       (SELECT t.id FROM team t WHERE t.key = lower($3)), $3,
		       s.id, s.zone_id, $4::team_schedule_tier_enum, $5::date,
		       ($5::date::timestamp + make_interval(mins => s.start_minute)) AT TIME ZONE s.authoring_time_zone,
		       ($5::date::timestamp + make_interval(mins => s.end_minute))   AT TIME ZONE s.authoring_time_zone,
		       COALESCE($6, s.is_on_call), 'MANUAL', $7
		  FROM team_schedule_shift s
		 WHERE s.code = $8
		RETURNING id`,
		actorEmail, req.UserID, req.TeamKey, req.Tier, req.RotaDate, req.IsOnCall, req.Note, req.ShiftCode).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// The INSERT selects from team_schedule_shift, so a code that is not in the
		// catalogue returns no rows rather than failing. Reported as the bad
		// request it is instead of a 500.
		return domain.ScheduleAssignment{}, &apierror.ValidationError{
			Msg: fmt.Sprintf("no such shift %q", req.ShiftCode),
		}
	}
	if err != nil {
		if c := slotConflict(err, req.RotaDate); c != nil {
			return domain.ScheduleAssignment{}, c
		}
		return domain.ScheduleAssignment{}, fmt.Errorf("insert assignment: %w", err)
	}

	created, err := assignmentByIDTx(ctx, tx, id)
	if err != nil {
		return domain.ScheduleAssignment{}, err
	}
	if err := recordActivity(ctx, tx, created, "CREATED", actorEmail, nil, nil, nil, req.Note); err != nil {
		return domain.ScheduleAssignment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ScheduleAssignment{}, fmt.Errorf("commit create assignment: %w", err)
	}
	return created, nil
}

// assignmentByIDTx is AssignmentByID against an open transaction, so a write can
// read back what it just wrote without leaving the transaction.
func assignmentByIDTx(ctx context.Context, tx pgx.Tx, id string) (domain.ScheduleAssignment, error) {
	rows, err := tx.Query(ctx, `SELECT `+assignmentColumns+assignmentFrom+`
		WHERE a.id = $1::uuid`, id)
	if err != nil {
		return domain.ScheduleAssignment{}, fmt.Errorf("query assignment in tx: %w", err)
	}
	defer rows.Close()
	out, err := scanAssignments(rows)
	if err != nil {
		return domain.ScheduleAssignment{}, err
	}
	if len(out) == 0 {
		return domain.ScheduleAssignment{}, &apierror.NotFoundError{Msg: "no such assignment"}
	}
	return out[0], nil
}

// UpdateAssignment changes who holds a slot, or its detail.
//
// One activity row per field changed, rather than one per call: "moved from
// Alice to Bob" and "marked on-call" are two different things to have done, and
// a reader of the history wants them separately.
func (r *scheduleRepository) UpdateAssignment(ctx context.Context, id string, req domain.UpdateScheduleAssignmentRequest, actorEmail string) (domain.ScheduleAssignment, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return domain.ScheduleAssignment{}, fmt.Errorf("begin update assignment: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return domain.ScheduleAssignment{}, err
	}

	before, err := assignmentByIDTx(ctx, tx, id)
	if err != nil {
		return domain.ScheduleAssignment{}, err
	}

	// SWAP rather than MANUAL when the person changed: that is what the enum
	// distinguishes, and it is the case anyone auditing the rota looks for.
	source := "MANUAL"
	if req.UserID != nil && *req.UserID != before.Engineer.UserID {
		source = "SWAP"
		if err := lockSMEGitIssueMember(ctx, tx, *req.UserID, before.TeamKey); err != nil {
			return domain.ScheduleAssignment{}, err
		}
	}

	_, err = tx.Exec(ctx, `
		UPDATE team_schedule_assignment
		   SET user_id    = COALESCE($2::uuid, user_id),
		       tier       = COALESCE($3::team_schedule_tier_enum, tier),
		       is_on_call = COALESCE($4, is_on_call),
		       note       = COALESCE($5, note),
		       source     = $6::team_schedule_source_enum,
		       updated_on = now(),
		       updated_by = $7
		 WHERE id = $1::uuid`,
		id, req.UserID, req.Tier, req.IsOnCall, req.Note, source, actorEmail)
	if err != nil {
		if c := slotConflict(err, ""); c != nil {
			return domain.ScheduleAssignment{}, c
		}
		return domain.ScheduleAssignment{}, fmt.Errorf("update assignment: %w", err)
	}

	after, err := assignmentByIDTx(ctx, tx, id)
	if err != nil {
		return domain.ScheduleAssignment{}, err
	}

	// Each change is detected on the value that identifies it and recorded as
	// the value a reader wants to see. For the engineer those are not the
	// same thing: two people on one rota can share a display name, and
	// comparing names let a slot move between them with nothing written down
	// -- the row changed, the history did not, and the history is the only
	// reason this table exists.
	for _, ch := range []struct{ field, was, now, old, new string }{
		{"user", before.Engineer.UserID, after.Engineer.UserID, before.Engineer.Name, after.Engineer.Name},
		{"tier", deref(before.Tier), deref(after.Tier), deref(before.Tier), deref(after.Tier)},
		{"isOnCall", boolText(before.IsOnCall), boolText(after.IsOnCall), boolText(before.IsOnCall), boolText(after.IsOnCall)},
		{"note", deref(before.Note), deref(after.Note), deref(before.Note), deref(after.Note)},
	} {
		if ch.was == ch.now {
			continue
		}
		f, o, n := ch.field, ch.old, ch.new
		if err := recordActivity(ctx, tx, after, "UPDATED", actorEmail, &f, &o, &n, nil); err != nil {
			return domain.ScheduleAssignment{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.ScheduleAssignment{}, fmt.Errorf("commit update assignment: %w", err)
	}
	return after, nil
}

// DeleteAssignment takes somebody off a slot.
//
// The activity row is written first, while the assignment still exists to be
// described. That is also why team_schedule_assignment_activity has no foreign key
// to it: a cascade would erase exactly this record.
func (r *scheduleRepository) DeleteAssignment(ctx context.Context, id, actorEmail string, note *string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete assignment: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return err
	}

	before, err := assignmentByIDTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := recordActivity(ctx, tx, before, "DELETED", actorEmail, nil, nil, nil, note); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM team_schedule_assignment WHERE id = $1::uuid`, id); err != nil {
		return fmt.Errorf("delete assignment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete assignment: %w", err)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// ActivityForTeam is "what changed on my team this week", newest first.
func (r *scheduleRepository) ActivityForTeam(ctx context.Context, teamKey, from, to string) ([]domain.ScheduleAssignmentActivity, error) {
	// Leave marked from the roster is a change a lead made too, so its history
	// is read alongside the rota's -- a "recent changes" list without it would
	// miss half of what a lead does. A span is in the window when it overlaps
	// it at all.
	rows, err := r.db.Query(ctx, `
		SELECT id, assignment_id, user_id, team_key, rota_date, NULL::date AS ends_on,
		       'rota' AS subject, shift_code,
		       action, field_name, old_value, new_value, actor_email, note, created_on
		  FROM team_schedule_assignment_activity
		 WHERE team_key = $1
		   AND rota_date BETWEEN $2::date AND $3::date
		UNION ALL
		SELECT id, absence_id, user_id, team_key, starts_on, ends_on,
		       'leave', kind_code,
		       action, field_name, old_value, new_value, actor_email, note, created_on
		  FROM team_schedule_absence_activity
		 WHERE team_key = $1
		   AND starts_on <= $3::date
		   AND COALESCE(ends_on, 'infinity'::date) >= $2::date
		 ORDER BY created_on DESC`, teamKey, from, to)
	if err != nil {
		return nil, fmt.Errorf("query schedule activity: %w", err)
	}
	defer rows.Close()

	out := []domain.ScheduleAssignmentActivity{}
	for rows.Next() {
		var a domain.ScheduleAssignmentActivity
		var rota time.Time
		var endsOn *time.Time
		if err := rows.Scan(&a.ID, &a.AssignmentID, &a.UserID, &a.TeamKey, &rota, &endsOn, &a.Subject, &a.ShiftCode,
			&a.Action, &a.FieldName, &a.OldValue, &a.NewValue, &a.ActorEmail, &a.Note, &a.CreatedOn); err != nil {
			return nil, fmt.Errorf("scan schedule activity: %w", err)
		}
		a.RotaDate = rota.Format("2006-01-02")
		if endsOn != nil {
			s := endsOn.Format("2006-01-02")
			a.EndsOn = &s
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LeadFamiliesFor implements ScheduleRepository. A Product SME team's
// leads (sme_git_issue_lead) count, as in LeadsTeam.
func (r *scheduleRepository) LeadFamiliesFor(ctx context.Context, userEmail string) ([]string, error) {
	return r.distinctStrings(ctx, `
		SELECT DISTINCT `+teamFamilyExpr+`
		  FROM team_member tm
		  JOIN "user" u ON u.id = tm.user_id
		  JOIN team t    ON t.id = tm.team_id
		 WHERE lower(u.email) = lower($1)
		   AND tm.role IN ('lead', 'americas_team_lead')
		   AND `+rosteredTeamWhere+`
		UNION
		SELECT DISTINCT `+teamFamilyExpr+`
		  FROM sme_git_issue_lead gl
		  JOIN "user" u ON u.id = gl.user_id
		  JOIN team t    ON t.id = gl.team_id
		 WHERE lower(u.email) = lower($1)
		   AND `+smeGitIssueActiveInternal+`
		   AND `+rosteredTeamWhere, userEmail)
}

// LeadTeamsFor returns the registry keys of every team this caller leads,
// Product SME teams (sme_git_issue_lead) included, as in LeadsTeam.
//
// team.name is the display name the registry maps a key onto, so it is
// lowercased here to give the frontend the same key it filters by everywhere
// else.
func (r *scheduleRepository) LeadTeamsFor(ctx context.Context, userEmail string) ([]string, error) {
	rows, err := r.db.Query(ctx, `
		SELECT DISTINCT t.key
		  FROM team_member tm
		  JOIN "user" u ON u.id = tm.user_id
		  JOIN team t    ON t.id = tm.team_id
		 WHERE lower(u.email) = lower($1)
		   AND tm.role IN ('lead', 'americas_team_lead')
		UNION
		SELECT t.key
		  FROM sme_git_issue_lead gl
		  JOIN "user" u ON u.id = gl.user_id
		  JOIN team t    ON t.id = gl.team_id
		 WHERE lower(u.email) = lower($1)
		   AND `+smeGitIssueActiveInternal+`
		 ORDER BY 1`, userEmail)
	if err != nil {
		return nil, fmt.Errorf("query lead teams: %w", err)
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var k *string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan lead team: %w", err)
		}
		if k != nil {
			out = append(out, *k)
		}
	}
	return out, rows.Err()
}

// RotaAdminTeamsFor returns every team key the caller may edit because they
// hold a rota admin role: every rostered team in that role's own family.
//
// Deliberately not folded into LeadTeamsFor, and deliberately not an OR inside
// LeadsTeam. Leading a team and administering a family are two different
// facts, and combining them into one permission is the service's job -- this
// file's contract is plain data operations, and a permission expressed as a
// join is a permission nobody reviewing the policy will ever read.
//
// A rota admin is not a member of the teams they may edit, so there is no
// team_member row to go through; the grant is the role itself. Matched on
// email and lowercased on both sides for the same reason LeadsTeam is -- an
// identity provider is free to return a different case from the one stored.
//
// Only an INTERNAL holder counts. The role is a schedule permission for staff
// who are already internal; it never makes anyone internal (user_type is
// derived from the admin/internal roles alone), and a holder who is not
// internal -- a customer granted it by mistake -- is simply no rota admin.
// The service refuses a non-internal caller before it asks this at all; this
// holds the same line here so the answer can never be used without it.
//
// The CRE head and the CS head count as CRE rota admins (see headsCRE). A
// portal admin -- the global admin role, on an internal holder -- counts for
// every rostered team of every family: whoever administers the portal can
// correct any rota. A CSM admin (the admin role on the sign-in token, which
// is not stored here) is the service's to add.
func (r *scheduleRepository) RotaAdminTeamsFor(ctx context.Context, userEmail string) ([]string, error) {
	rows, err := r.db.Query(ctx, `
		SELECT t.key
		  FROM "user" u
		  JOIN user_role ur ON ur.user_id = u.id
		  JOIN role ro      ON ro.id = ur.role_id
		  JOIN team t       ON `+rosteredTeamWhere+`
		                   AND `+teamFamilyExpr+` =
		                       CASE ro.name WHEN 'sre_rota_admin' THEN 'SRE' WHEN 'sme_rota_admin' THEN 'SME' ELSE 'CRE' END
		 WHERE lower(u.email) = lower($1)
		   AND u.user_type = 'INTERNAL'::user_type_enum
		   AND ro.name IN ('cre_rota_admin', 'sre_rota_admin', 'sme_rota_admin')
		UNION
		SELECT t.key
		  FROM "user" u
		  JOIN team t ON `+rosteredTeamWhere+` AND `+teamFamilyExpr+` = 'CRE'
		 WHERE lower(u.email) = lower($1)
		   AND u.user_type = 'INTERNAL'::user_type_enum
		   AND `+headsCRE+`
		UNION
		SELECT t.key
		  FROM "user" u
		  JOIN user_role ur ON ur.user_id = u.id
		  JOIN role ro      ON ro.id = ur.role_id
		  JOIN team t       ON `+rosteredTeamWhere+`
		 WHERE lower(u.email) = lower($1)
		   AND u.user_type = 'INTERNAL'::user_type_enum
		   AND ro.name = 'admin'
		 ORDER BY 1`, userEmail)
	if err != nil {
		return nil, fmt.Errorf("query rota admin teams: %w", err)
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		// team.key is nullable (0169_team_key_nullable) -- same NULL-scan
		// panic risk this file's own LeadTeamsFor/SearchScheduleCatalogue
		// already fix for the identical `SELECT DISTINCT t.key` shape, missed
		// here. A keyless team is dropped from the result entirely rather
		// than included as "", the same choice LeadTeamsFor already made:
		// an empty string isn't a real registry key a caller could filter by.
		var k *string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan rota admin team: %w", err)
		}
		if k != nil {
			out = append(out, *k)
		}
	}
	return out, rows.Err()
}

// headsCRE is whether user u holds the team position cre_head or cs_head, on
// any team. The CRE head and the CS head run CRE's rota from above the teams,
// so they get everything a CRE rota admin does -- every CRE team's rota, the
// CRE tags, CRE's rota markers -- without being granted the role as well. A
// position rather than a role: it is the ServiceNow sync that says who the
// heads are, and holding it should be enough. CRE only; the CS head runs no
// SRE or SME rota by being CS head.
const headsCRE = `EXISTS (SELECT 1 FROM team_member hm
		WHERE hm.user_id = u.id AND hm.role IN ('cre_head', 'cs_head'))`

// rotaAdminFamilyOfRole is which family each rota admin role runs.
const rotaAdminFamilyOfRole = `CASE ro.name WHEN 'sre_rota_admin' THEN 'SRE' WHEN 'sme_rota_admin' THEN 'SME' ELSE 'CRE' END`

// RotaAdminFamilies implements ScheduleRepository. Only an INTERNAL holder's
// roles count, as in RotaAdminTeamsFor, and the CRE and CS heads count for
// CRE (headsCRE).
func (r *scheduleRepository) RotaAdminFamilies(ctx context.Context, userEmail string) ([]string, error) {
	return r.distinctStrings(ctx, `
		SELECT `+rotaAdminFamilyOfRole+`
		  FROM "user" u
		  JOIN user_role ur ON ur.user_id = u.id
		  JOIN role ro      ON ro.id = ur.role_id
		 WHERE lower(u.email) = lower($1)
		   AND u.user_type = 'INTERNAL'::user_type_enum
		   AND ro.name IN ('cre_rota_admin', 'sre_rota_admin', 'sme_rota_admin')
		UNION
		SELECT 'CRE'
		  FROM "user" u
		 WHERE lower(u.email) = lower($1)
		   AND u.user_type = 'INTERNAL'::user_type_enum
		   AND `+headsCRE, userEmail)
}

// IsPortalAdmin implements ScheduleRepository. Only an internal holder counts,
// as for the rota admin roles (RotaAdminTeamsFor admits the same people).
func (r *scheduleRepository) IsPortalAdmin(ctx context.Context, userEmail string) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1
		    FROM "user" u
		    JOIN user_role ur ON ur.user_id = u.id
		    JOIN role ro      ON ro.id = ur.role_id
		   WHERE lower(u.email) = lower($1)
		     AND u.user_type = 'INTERNAL'::user_type_enum
		     AND ro.name = 'admin')`, userEmail).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("portal admin: %w", err)
	}
	return ok, nil
}

// RotaMarkerTeamsFor implements ScheduleRepository.
//
// A grant counts only while its holder is still a member of the team and
// internal staff. Both are asked here rather than enforced by removing the
// grant: the ServiceNow sync moves people between teams without knowing a
// grant exists, and a leaver's grant should stop working the moment they
// leave, not when somebody notices it on the Rota access tab. A Product SME
// team's members are in sme_git_issue_member.
func (r *scheduleRepository) RotaMarkerTeamsFor(ctx context.Context, userEmail string) ([]string, error) {
	out, err := r.distinctStrings(ctx, `
		SELECT DISTINCT m.team_key
		  FROM team_schedule_rota_marker m
		  JOIN "user" u ON u.id = m.user_id
		  JOIN team t    ON t.key = m.team_key
		 WHERE lower(u.email) = lower($1)
		   AND u.user_type = 'INTERNAL'::user_type_enum
		   AND (EXISTS (SELECT 1 FROM team_member tm
		                 WHERE tm.team_id = t.id AND tm.user_id = u.id)
		        OR (u.is_active AND EXISTS (SELECT 1 FROM sme_git_issue_member gm
		                                     WHERE gm.team_id = t.id AND gm.user_id = u.id)))
		 ORDER BY 1`, userEmail)
	if err != nil {
		return nil, fmt.Errorf("rota marker teams: %w", err)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// hasFold is a case-insensitive membership test.
func hasFold(list []string, want string) bool {
	for _, v := range list {
		if strings.EqualFold(v, want) {
			return true
		}
	}
	return false
}

// distinctStrings runs a one-column query and returns its values.
func (r *scheduleRepository) distinctStrings(ctx context.Context, sql string, args ...any) ([]string, error) {
	rows, err := r.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ApplyRange sets one engineer to one window across a span of days.
//
// One transaction for the whole span: a picker that says "Mon to Fri" and
// leaves Wednesday half-done because the fourth insert failed is worse than
// one that fails outright.
//
// A day the window is not worked on is skipped, not refused. Picking a weekday
// rotation across a week containing a Saturday should set the five weekdays --
// day_scope already knows which days each window runs, so this asks it rather
// than deciding again here.
//
// Each day replaces whatever that engineer held: the roster is one slot per
// person per day, and "put them on the evening shift" means instead of, not as
// well as, their regular hours.
//
// It replaces only that engineer's own rows, never a colleague's: an SRE tier
// somebody else already holds on a day is refused as a conflict naming them
// (tierHolderConflict), and the whole span is left unchanged.
func (r *scheduleRepository) ApplyRange(ctx context.Context, req domain.ApplyScheduleRangeRequest, actorEmail string) (domain.ApplyScheduleRangeResponse, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return domain.ApplyScheduleRangeResponse{}, fmt.Errorf("begin apply range: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return domain.ApplyScheduleRangeResponse{}, err
	}
	out, err := applyRangeTx(ctx, tx, req, actorEmail)
	if err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, fmt.Errorf("commit apply range: %w", err)
	}
	return out, nil
}

// specialSpan is a rota's special rotation days; on is false when it is off.
type specialSpan struct {
	on       bool
	from, to time.Time // to is zero when open-ended
}

func (s specialSpan) covers(d time.Time) bool {
	return s.on && !d.Before(s.from) && (s.to.IsZero() || !d.After(s.to))
}

// rotaSpecialSpan reads the special rotation of the zone's rota.
func rotaSpecialSpan(ctx context.Context, tx pgx.Tx, zoneID *string) (specialSpan, error) {
	if zoneID == nil {
		return specialSpan{}, nil
	}
	var from, to *time.Time
	err := tx.QueryRow(ctx, `
		SELECT ro.special_starts_on, ro.special_ends_on
		  FROM team_schedule_zone z
		  JOIN team_schedule_rota ro ON ro.id = z.rota_id
		 WHERE z.id = $1::uuid`, *zoneID).Scan(&from, &to)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && from == nil) {
		return specialSpan{}, nil
	}
	if err != nil {
		return specialSpan{}, fmt.Errorf("read special rotation: %w", err)
	}
	sp := specialSpan{on: true, from: *from}
	if to != nil {
		sp.to = *to
	}
	return sp, nil
}

// applyRangeTx is ApplyRange inside the caller's transaction.
func applyRangeTx(ctx context.Context, tx pgx.Tx, req domain.ApplyScheduleRangeRequest, actorEmail string) (domain.ApplyScheduleRangeResponse, error) {
	out := domain.ApplyScheduleRangeResponse{SkippedDates: []string{}}

	from, err := time.Parse("2006-01-02", req.From)
	if err != nil {
		return out, &apierror.ValidationError{Msg: "from must be YYYY-MM-DD"}
	}
	to, err := time.Parse("2006-01-02", req.To)
	if err != nil {
		return out, &apierror.ValidationError{Msg: "to must be YYYY-MM-DD"}
	}
	if to.Before(from) {
		from, to = to, from
	}
	if to.Sub(from) > 366*24*time.Hour {
		return out, &apierror.ValidationError{Msg: "a range longer than a year is almost certainly a mistake"}
	}

	// No shift code means "take them off over this span" -- the picker's own
	// clear option. There is no window to check a day against, so no day is
	// skipped: every day in the range is cleared.
	clearing := req.ShiftCode == ""
	if !clearing {
		if err := lockSMEGitIssueMember(ctx, tx, req.UserID, req.TeamKey); err != nil {
			return out, err
		}
	}

	// The window's own day scope decides which days it can be worked.
	var scope string
	// What a write takes off the day before it lands:
	//   day      -- everything the person holds that day on this team (a CRE
	//               window, any window with no zone, or a clear of the day);
	//   turn     -- an escalation turn: only turns in the same zone or that
	//               overlap it in time. A zone's regular hours stay -- an
	//               engineer can be on TZ1's regular hours and TZ1 L1, or TZ1
	//               L1 in the morning and TZ2 L2 in the afternoon;
	//   standing -- a zone's regular hours: only the regular hours they held
	//               that day, so their turns stay;
	//   zone     -- a clear of one zone's turns, leaving the rest of the day.
	displace := "day"
	var zoneID *string
	var isEscalation bool
	// The tier slot the new turn takes, when it takes one -- see
	// tierHolderConflict. holdsTier stays false for a clear, a window with no
	// tier, and every window outside SRE.
	var holdsTier, sharedAcrossTeams bool
	var slotTier, slotZoneCode string
	if clearing && req.ZoneCode != nil {
		var id string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM team_schedule_zone WHERE code = $1`, *req.ZoneCode).Scan(&id); err != nil {
			return out, &apierror.ValidationError{Msg: fmt.Sprintf("no such zone %q", *req.ZoneCode)}
		}
		zoneID, displace = &id, "zone"
	}
	if !clearing {
		var fixedTier, zoneCode *string
		var isRotation bool
		var family string
		if err := tx.QueryRow(ctx, `
			SELECT s.day_scope::text, s.is_escalation, s.tier::text, s.zone_id::text, s.is_rotation,
			       s.family::text, s.shared_across_teams, z.code
			  FROM team_schedule_shift s
			  LEFT JOIN team_schedule_zone z ON z.id = s.zone_id
			 WHERE s.code = $1`,
			req.ShiftCode).Scan(&scope, &isEscalation, &fixedTier, &zoneID, &isRotation,
			&family, &sharedAcrossTeams, &zoneCode); err != nil {
			return out, &apierror.ValidationError{Msg: fmt.Sprintf("no such shift %q", req.ShiftCode)}
		}
		// Somebody moved to a team that works no rota -- Migration -- is not on
		// the rota for those days, so no rotation turn can be put on them. The
		// span has to end first, which moves them back to their own team.
		if isRotation {
			var kindLabel, until string
			err := tx.QueryRow(ctx, `
				SELECT k.label, COALESCE(ab.ends_on::text, 'further notice')
				  FROM team_schedule_absence ab
				  JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
				 WHERE ab.user_id = $1::uuid
				   AND k.moves_to_team_key IS NOT NULL
				   AND NOT k.works_rota_there
				   AND daterange(ab.starts_on, ab.ends_on, '[]') && daterange($2::date, $3::date, '[]')
				 ORDER BY ab.starts_on LIMIT 1`,
				req.UserID, from.Format("2006-01-02"), to.Format("2006-01-02")).Scan(&kindLabel, &until)
			if err == nil {
				return out, &apierror.ConflictError{Msg: fmt.Sprintf(
					"this person is on %s until %s, which is not rota work, so they cannot take a rotation; move them back to their team first",
					kindLabel, until)}
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return out, fmt.Errorf("check for a span off the rota: %w", err)
			}
		}
		if isEscalation && zoneID != nil {
			displace = "turn"
		} else if zoneID != nil {
			displace = "standing"
		}
		// Said here rather than left to the trigger, whose message names ids
		// rather than the choice the lead actually made.
		// An escalation window that leaves the tier to the person needs one:
		// without it the turn says nothing about the ladder, and it reads as
		// the zone's regular hours, which have a window of their own.
		if req.Tier == nil && isEscalation && fixedTier == nil {
			return out, &apierror.ValidationError{Msg: fmt.Sprintf("%s needs a tier: choose L1, L2 or L3, or the zone's regular hours", req.ShiftCode)}
		}
		if req.Tier != nil {
			if !isEscalation {
				return out, &apierror.ValidationError{Msg: fmt.Sprintf("%s is not an escalation window, so it holds no tier", req.ShiftCode)}
			}
			if fixedTier != nil && *fixedTier != *req.Tier {
				return out, &apierror.ValidationError{Msg: fmt.Sprintf("%s is an %s window; it cannot hold %s", req.ShiftCode, *fixedTier, *req.Tier)}
			}
		}
		// An SRE turn is one rung of the pager's ladder, and a rung is one
		// person: two people on "Apollo TZ1 L1" leaves the pager to pick one
		// of them arbitrarily. CRE has no tiers, and SME's rotations are left
		// as they were.
		if family == "SRE" && isEscalation && zoneID != nil && zoneCode != nil {
			switch {
			case req.Tier != nil:
				holdsTier, slotTier = true, *req.Tier
			case fixedTier != nil:
				holdsTier, slotTier = true, *fixedTier
			}
			slotZoneCode = *zoneCode
		}
	}

	special, err := rotaSpecialSpan(ctx, tx, zoneID)
	if err != nil {
		return out, err
	}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		weekend := d.Weekday() == time.Saturday || d.Weekday() == time.Sunday || special.covers(d)
		// A day the window is not worked on is skipped -- or, for the
		// roster's Clear (EmptyOtherDays), emptied like a clear of the day
		// when it is a special rotation day. A plain weekend is still
		// skipped, so a Clear never takes a weekend turn off.
		dayDisplace, dayClearing := displace, clearing
		if (scope == "WEEKDAY" && weekend) || (scope == "WEEKEND" && !weekend) {
			if !req.EmptyOtherDays || !special.covers(d) {
				out.Skipped++
				out.SkippedDates = append(out.SkippedDates, d.Format("2006-01-02"))
				continue
			}
			dayDisplace, dayClearing = "day", true
		}
		iso := d.Format("2006-01-02")

		// The person's day is locked before anything of it is read, displaced
		// or checked, so a concurrent write for the same day sees this one.
		if err := lockPersonDay(ctx, tx, req.UserID, iso); err != nil {
			return out, err
		}

		// Refused before anything of the day is touched, though the rollback
		// would undo it anyway: the whole span is one transaction, so a clash
		// on its last day leaves its first days as they were too.
		if holdsTier && !dayClearing {
			if err := tierHolderConflict(ctx, tx, *zoneID, slotZoneCode, slotTier, iso,
				req.UserID, req.TeamKey, sharedAcrossTeams); err != nil {
				return out, err
			}
		}

		// Record what is being displaced before it goes, so the history is not
		// a row appearing from nowhere.
		// Scoped to the team the caller leads, not just to the person. The
		// service has already checked the engineer is on that team, but an
		// engineer can be on two: without this, a lead of one could clear
		// the row the other team put them on that day, which is not theirs
		// to touch.
		//
		// Which of that day goes is decided by `displace` above. For a turn,
		// the new window's own instants are resolved here the same way the
		// insert below resolves them, so "overlaps" means what the no-overlap
		// constraint will mean a moment later.
		// The person's own rows on this team -- or on another team of the
		// same rota (the SaaS Night cover), where a move files them: they are
		// still this person's day to change, from either row.
		rows, err := tx.Query(ctx, `SELECT `+assignmentColumns+assignmentFrom+`
			WHERE a.user_id = $1::uuid AND a.rota_date = $2::date
			  AND (lower(a.team_key) = lower($3)
			       OR EXISTS (
			             SELECT 1 FROM team ft JOIN team rt ON lower(rt.type) = lower(ft.type)
			              WHERE lower(ft.key) = lower(a.team_key) AND lower(rt.key) = lower($3)
			                AND EXISTS (SELECT 1 FROM team_schedule_rota ro
			                             WHERE lower(ro.team_type) = lower(ft.type) AND ro.is_active)))
			  AND (   $4::text = 'day'
			       OR ($4 = 'zone' AND a.zone_id = $5::uuid AND a.is_rotation)
			       OR ($4 = 'standing' AND NOT a.is_rotation)
			       OR ($4 = 'turn' AND a.is_rotation AND (a.zone_id = $5::uuid OR EXISTS (
			              SELECT 1 FROM team_schedule_shift n
			               WHERE n.code = $6
			                 AND tstzrange(a.starts_at, a.ends_at, '[)') && tstzrange(
			                     ($2::date::timestamp + make_interval(mins => n.start_minute)) AT TIME ZONE n.authoring_time_zone,
			                     ($2::date::timestamp + make_interval(mins => n.end_minute))   AT TIME ZONE n.authoring_time_zone,
			                     '[)')))))`,
			req.UserID, iso, req.TeamKey, dayDisplace, zoneID, req.ShiftCode)
		if err != nil {
			return out, fmt.Errorf("read displaced assignments: %w", err)
		}
		displaced, err := scanAssignments(rows)
		rows.Close()
		if err != nil {
			return out, err
		}
		ids := make([]string, 0, len(displaced))
		for _, old := range displaced {
			if err := recordActivity(ctx, tx, old, "DELETED", actorEmail, nil, nil, nil, req.Note); err != nil {
				return out, err
			}
			ids = append(ids, old.ID)
		}
		if len(ids) > 0 {
			if _, err := tx.Exec(ctx,
				`DELETE FROM team_schedule_assignment WHERE id = ANY($1::uuid[])`, ids); err != nil {
				return out, fmt.Errorf("clear the day: %w", err)
			}
		}

		if dayClearing {
			// A day that held nothing is not a day that was changed, so it
			// does not count towards what the caller is told was applied.
			out.Applied += len(displaced)
			continue
		}

		if err := regularHoursConflict(ctx, tx, req.UserID, req.ShiftCode, req.TeamKey, iso, req.MayReplaceOn, actorEmail); err != nil {
			return out, err
		}

		var id string
		err = tx.QueryRow(ctx, `
			INSERT INTO team_schedule_assignment
			  (id, created_on, updated_on, created_by, updated_by, user_id, team_id, team_key,
			   shift_id, zone_id, tier, rota_date, starts_at, ends_at, is_on_call, source, note)
			SELECT gen_random_uuid(), now(), now(), $1, $1, $2::uuid,
			       (SELECT t.id FROM team t WHERE t.key = lower($3)), $3,
			       s.id, s.zone_id, COALESCE($7::team_schedule_tier_enum, s.tier), $4::date,
			       ($4::date::timestamp + make_interval(mins => s.start_minute)) AT TIME ZONE s.authoring_time_zone,
			       ($4::date::timestamp + make_interval(mins => s.end_minute))   AT TIME ZONE s.authoring_time_zone,
			       s.is_on_call, 'MANUAL', $5
			  FROM team_schedule_shift s
			 WHERE s.code = $6
			RETURNING id`,
			actorEmail, req.UserID, req.TeamKey, iso, req.Note, req.ShiftCode, req.Tier).Scan(&id)
		if err != nil {
			if c := slotConflict(err, iso); c != nil {
				return out, c
			}
			return out, fmt.Errorf("insert assignment for %s: %w", iso, err)
		}

		created, err := assignmentByIDTx(ctx, tx, id)
		if err != nil {
			return out, err
		}
		if err := recordActivity(ctx, tx, created, "CREATED", actorEmail, nil, nil, nil, req.Note); err != nil {
			return out, err
		}
		out.Applied++
	}

	// A turn set from the person's own team's row on a day a move has them on
	// the Night cover is the Night cover's.
	if err := fileTurnsWhereTheyAre(ctx, tx, &req.UserID, from.Format("2006-01-02"), to.Format("2006-01-02"), actorEmail); err != nil {
		return out, err
	}
	return out, nil
}

// recordAbsenceActivity writes one row of absence history inside the caller's
// transaction, for the reason migration 0153 gives on that table.
func recordAbsenceActivity(ctx context.Context, tx pgx.Tx,
	id, userID, teamKey, kindCode, startsOn string, endsOn *string,
	action, actorEmail string, field, oldV, newV, note *string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO team_schedule_absence_activity
		  (id, created_on, created_by, absence_id, user_id, team_key, kind_code,
		   starts_on, ends_on, action, field_name, old_value, new_value, actor_email, note)
		VALUES (gen_random_uuid(), now(), $1, $2::uuid, $3::uuid, $4, $5, $6::date, $7::date,
		        $8, $9, $10, $11, $1, $12)`,
		actorEmail, id, userID, teamKey, kindCode, startsOn, endsOn,
		action, field, oldV, newV, note)
	if err != nil {
		return fmt.Errorf("record absence activity: %w", err)
	}
	return nil
}

// overlappingAbsence is one existing absence the span runs into, read before
// anything is changed so the history can say what it was.
type overlappingAbsence struct {
	id       string
	kindCode string
	startsOn time.Time
	endsOn   *time.Time
	teamKey  string
}

// How a span cut an earlier absence.
const (
	AbsenceRemoved   = "removed"
	AbsenceShortened = "shortened"
	AbsenceSplit     = "split"
)

// AbsenceCut is one earlier absence a span cut, as it was before, and the days taken out of it.
type AbsenceCut struct {
	TeamKey  string
	KindCode string
	StartsOn string
	EndsOn   *string
	CutFrom  string
	CutTo    string
	Action   string
}

// cut describes h as the span from..to cut it.
func (h overlappingAbsence) cut(from, to time.Time, action string) AbsenceCut {
	c := AbsenceCut{TeamKey: h.teamKey, KindCode: h.kindCode, StartsOn: h.startsOn.Format(time.DateOnly), Action: action}
	if h.endsOn != nil {
		e := h.endsOn.Format(time.DateOnly)
		c.EndsOn = &e
	}
	c.CutFrom, c.CutTo = from.Format(time.DateOnly), to.Format(time.DateOnly)
	if h.startsOn.After(from) {
		c.CutFrom = c.StartsOn
	}
	if h.endsOn != nil && h.endsOn.Before(to) {
		c.CutTo = *c.EndsOn
	}
	return c
}

// ApplyAbsence implements ScheduleRepository.
//
// The hard part is not the insert, it is what the span does to the absences
// already there. A lead clearing three days out of a fortnight of leave means
// exactly that -- not that the fortnight is cancelled -- so an absence that
// overlaps one end of the span is shortened, one that straddles both ends is
// split in two, and only one that falls entirely inside it is removed.
func (r *scheduleRepository) ApplyAbsence(ctx context.Context, req domain.ApplyScheduleAbsenceRequest, actorEmail string) (domain.ApplyScheduleAbsenceResponse, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return domain.ApplyScheduleAbsenceResponse{}, fmt.Errorf("begin apply absence: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return domain.ApplyScheduleAbsenceResponse{}, err
	}
	out, err := applyAbsenceTx(ctx, tx, req, actorEmail)
	if err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, fmt.Errorf("commit apply absence: %w", err)
	}
	return out, nil
}

// applyAbsenceTx is ApplyAbsence inside the caller's transaction.
func applyAbsenceTx(ctx context.Context, tx pgx.Tx, req domain.ApplyScheduleAbsenceRequest, actorEmail string) (domain.ApplyScheduleAbsenceResponse, error) {
	out := domain.ApplyScheduleAbsenceResponse{}

	const iso = "2006-01-02"
	from, err := time.Parse(iso, req.From)
	if err != nil {
		return out, &apierror.ValidationError{Msg: "from must be YYYY-MM-DD"}
	}
	to, err := time.Parse(iso, req.To)
	if err != nil {
		return out, &apierror.ValidationError{Msg: "to must be YYYY-MM-DD"}
	}
	if to.Before(from) {
		from, to = to, from
	}
	if to.Sub(from) > 366*24*time.Hour {
		return out, &apierror.ValidationError{Msg: "a range longer than a year is almost certainly a mistake"}
	}
	var kindID, bucket string
	var movesTo *string
	if req.KindCode != "" {
		// Active kinds only: a retired kind is kept so older absences stay
		// readable, not so new ones can be marked against it.
		if err := tx.QueryRow(ctx,
			`SELECT id::text, bucket::text, moves_to_team_key FROM team_schedule_absence_kind WHERE code = $1 AND is_active`,
			req.KindCode).Scan(&kindID, &bucket, &movesTo); err != nil {
			return out, &apierror.ValidationError{Msg: fmt.Sprintf("no such absence kind %q", req.KindCode)}
		}
	}
	// A kind that moves people to another team (the Brazil rotation, to the
	// Americas team) is filed under that team for its dates, with the team
	// the person belongs to beside it. Every other span is filed where it
	// was marked, and carries no home team.
	fileUnder, homeTeam := req.TeamKey, (*string)(nil)
	if movesTo != nil && *movesTo != "" {
		fileUnder = *movesTo
	}
	// Any span filed away from the person's own team keeps that team beside
	// it -- leave marked on someone while they are on the Brazil rotation as
	// much as the rotation itself -- so its lead can still see and change it.
	if h := req.HomeTeamKey; h != "" && !strings.EqualFold(h, fileUnder) {
		homeTeam = &h
	}
	// Who the time is for means something only for an allocation. Leave is
	// not "for" anybody, so a value sent with a leave kind is not stored.
	allocatedTo := req.AllocatedTo
	if bucket != "ALLOCATION" {
		allocatedTo = nil
	}

	cuts, err := cutAbsencesTx(ctx, tx, req.UserID, req.TeamKey, from, to, actorEmail, req.Note, nil)
	if err != nil {
		return out, err
	}
	for _, c := range cuts {
		if c.Action == AbsenceRemoved {
			out.Removed++
		} else {
			out.Trimmed++
		}
	}

	if req.KindCode != "" {
		var id string
		if err := tx.QueryRow(ctx, `
			INSERT INTO team_schedule_absence
			  (id, created_on, updated_on, created_by, updated_by, user_id, team_key,
			   kind_id, starts_on, ends_on, note, allocated_to, home_team_key)
			VALUES (gen_random_uuid(), now(), now(), $1, $1, $2::uuid, $3, $4::uuid, $5::date, $6::date, $7, $8, $9)
			RETURNING id::text`,
			actorEmail, req.UserID, fileUnder, kindID, from.Format(iso), to.Format(iso), req.Note, allocatedTo, homeTeam).Scan(&id); err != nil {
			return out, fmt.Errorf("insert absence: %w", err)
		}
		toIso := to.Format(iso)
		if err := recordAbsenceActivity(ctx, tx, id, req.UserID, req.TeamKey, req.KindCode,
			from.Format(iso), &toIso, "CREATED", actorEmail, nil, nil, nil, req.Note); err != nil {
			return out, err
		}
		out.Created = 1
	}

	if err := syncMoveShifts(ctx, tx, req.UserID, from.Format(iso), to.Format(iso), actorEmail); err != nil {
		return out, err
	}
	return out, nil
}

// cutAbsencesTx takes the days from..to out of every absence of the person that overlaps them: one inside is removed, one over an end is shortened, one over both is split.
// With writeOver set (a rota import's replace), only absences filed on those teams are cut, and never a move.
func cutAbsencesTx(ctx context.Context, tx pgx.Tx, userID, teamKey string, from, to time.Time,
	actorEmail string, note *string, writeOver []string) (cuts []AbsenceCut, err error) {
	const iso = "2006-01-02"
	dayBefore := from.AddDate(0, 0, -1).Format(iso)
	dayAfter := to.AddDate(0, 0, 1).Format(iso)

	// Everything of this engineer's that the span touches. An open-ended
	// absence (ends_on null) runs forever, so it overlaps anything at or after
	// its start -- which daterange's own unbounded upper end already means.
	rows, err := tx.Query(ctx, `
		SELECT a.id::text, k.code, a.starts_on, a.ends_on, a.team_key
		  FROM team_schedule_absence a
		  JOIN team_schedule_absence_kind k ON k.id = a.kind_id
		 WHERE a.user_id = $1::uuid
		   AND daterange(a.starts_on, a.ends_on, '[]') && daterange($2::date, $3::date, '[]')
		   AND (NOT $4::bool OR (
		         COALESCE(k.moves_to_team_key, '') = ''
		     AND (lower(a.team_key) = ANY($5::text[]) OR lower(a.home_team_key) = ANY($5::text[]))))`,
		userID, from.Format(iso), to.Format(iso), writeOver != nil, lowerKeys(writeOver))
	if err != nil {
		return cuts, fmt.Errorf("read overlapping absences: %w", err)
	}
	var hits []overlappingAbsence
	for rows.Next() {
		var h overlappingAbsence
		if err := rows.Scan(&h.id, &h.kindCode, &h.startsOn, &h.endsOn, &h.teamKey); err != nil {
			rows.Close()
			return cuts, fmt.Errorf("scan overlapping absence: %w", err)
		}
		hits = append(hits, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return cuts, fmt.Errorf("read overlapping absences: %w", err)
	}

	for _, h := range hits {
		startsBefore := h.startsOn.Before(from)
		endsAfter := h.endsOn == nil || h.endsOn.After(to)

		switch {
		case startsBefore && endsAfter:
			// The span is a hole in the middle. Shorten this one to the part
			// before it and add a second row for the part after, so the two
			// stretches that still stand are both kept.
			if _, err := tx.Exec(ctx,
				`UPDATE team_schedule_absence SET ends_on = $2::date, updated_on = now(), updated_by = $3 WHERE id = $1::uuid`,
				h.id, dayBefore, actorEmail); err != nil {
				return cuts, fmt.Errorf("trim absence: %w", err)
			}
			var tailEnds *string
			if h.endsOn != nil {
				e := h.endsOn.Format(iso)
				tailEnds = &e
			}
			var tailID string
			if err := tx.QueryRow(ctx, `
				INSERT INTO team_schedule_absence
				  (id, created_on, updated_on, created_by, updated_by, user_id, team_key,
				   kind_id, starts_on, ends_on, note, allocated_to, home_team_key)
				SELECT gen_random_uuid(), now(), now(), $1, $1, a.user_id, a.team_key,
				       a.kind_id, $2::date, $3::date, a.note, a.allocated_to, a.home_team_key
				  FROM team_schedule_absence a WHERE a.id = $4::uuid
				RETURNING id::text`,
				actorEmail, dayAfter, tailEnds, h.id).Scan(&tailID); err != nil {
				return cuts, fmt.Errorf("split absence: %w", err)
			}
			if err := recordAbsenceActivity(ctx, tx, h.id, userID, teamKey, h.kindCode,
				h.startsOn.Format(iso), &dayBefore, "TRIMMED", actorEmail, nil, nil, nil, note); err != nil {
				return cuts, err
			}
			if err := recordAbsenceActivity(ctx, tx, tailID, userID, teamKey, h.kindCode,
				dayAfter, tailEnds, "CREATED", actorEmail, nil, nil, nil, note); err != nil {
				return cuts, err
			}
			cuts = append(cuts, h.cut(from, to, AbsenceSplit))

		case startsBefore:
			if _, err := tx.Exec(ctx,
				`UPDATE team_schedule_absence SET ends_on = $2::date, updated_on = now(), updated_by = $3 WHERE id = $1::uuid`,
				h.id, dayBefore, actorEmail); err != nil {
				return cuts, fmt.Errorf("trim absence: %w", err)
			}
			if err := recordAbsenceActivity(ctx, tx, h.id, userID, teamKey, h.kindCode,
				h.startsOn.Format(iso), &dayBefore, "TRIMMED", actorEmail, nil, nil, nil, note); err != nil {
				return cuts, err
			}
			cuts = append(cuts, h.cut(from, to, AbsenceShortened))

		case endsAfter:
			if _, err := tx.Exec(ctx,
				`UPDATE team_schedule_absence SET starts_on = $2::date, updated_on = now(), updated_by = $3 WHERE id = $1::uuid`,
				h.id, dayAfter, actorEmail); err != nil {
				return cuts, fmt.Errorf("trim absence: %w", err)
			}
			var ends *string
			if h.endsOn != nil {
				e := h.endsOn.Format(iso)
				ends = &e
			}
			if err := recordAbsenceActivity(ctx, tx, h.id, userID, teamKey, h.kindCode,
				dayAfter, ends, "TRIMMED", actorEmail, nil, nil, nil, note); err != nil {
				return cuts, err
			}
			cuts = append(cuts, h.cut(from, to, AbsenceShortened))

		default:
			// Entirely inside the span, so there is nothing of it left to keep.
			var ends *string
			if h.endsOn != nil {
				e := h.endsOn.Format(iso)
				ends = &e
			}
			if err := recordAbsenceActivity(ctx, tx, h.id, userID, teamKey, h.kindCode,
				h.startsOn.Format(iso), ends, "DELETED", actorEmail, nil, nil, nil, note); err != nil {
				return cuts, err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM team_schedule_absence WHERE id = $1::uuid`, h.id); err != nil {
				return cuts, fmt.Errorf("remove absence: %w", err)
			}
			cuts = append(cuts, h.cut(from, to, AbsenceRemoved))
		}
	}
	return cuts, nil
}

// lowerKeys is the team keys lower-cased, never nil.
func lowerKeys(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = strings.ToLower(k)
	}
	return out
}

// AbsenceByID implements ScheduleRepository.
func (r *scheduleRepository) AbsenceByID(ctx context.Context, id string) (domain.ScheduleAbsence, error) {
	var a domain.ScheduleAbsence
	var starts time.Time
	var ends *time.Time
	err := r.db.QueryRow(ctx, `
		SELECT a.id::text, a.user_id::text, a.team_key, k.code, a.starts_on, a.ends_on, a.home_team_key
		  FROM team_schedule_absence a
		  JOIN team_schedule_absence_kind k ON k.id = a.kind_id
		 WHERE a.id = $1::uuid`, id).Scan(&a.ID, &a.Engineer.UserID, &a.TeamKey, &a.KindCode, &starts, &ends, &a.HomeTeamKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, &apierror.NotFoundError{Msg: "no such absence"}
	}
	if err != nil {
		return a, fmt.Errorf("read absence: %w", err)
	}
	a.StartsOn = starts.Format("2006-01-02")
	if ends != nil {
		e := ends.Format("2006-01-02")
		a.EndsOn = &e
	}
	return a, nil
}

// DeleteAbsence implements ScheduleRepository.
//
// The history row is written first, while the absence still exists to be
// described -- the same order, and the same reason, as DeleteAssignment.
func (r *scheduleRepository) DeleteAbsence(ctx context.Context, id, actorEmail string, note *string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete absence: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return err
	}

	var userID, teamKey, kindCode string
	var starts time.Time
	var ends *time.Time
	err = tx.QueryRow(ctx, `
		SELECT a.user_id::text, a.team_key, k.code, a.starts_on, a.ends_on
		  FROM team_schedule_absence a
		  JOIN team_schedule_absence_kind k ON k.id = a.kind_id
		 WHERE a.id = $1::uuid
		   FOR UPDATE OF a`, id).Scan(&userID, &teamKey, &kindCode, &starts, &ends)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.NotFoundError{Msg: "no such absence"}
	}
	if err != nil {
		return fmt.Errorf("read absence for delete: %w", err)
	}
	var endsOn *string
	if ends != nil {
		e := ends.Format("2006-01-02")
		endsOn = &e
	}
	if err := recordAbsenceActivity(ctx, tx, id, userID, teamKey, kindCode,
		starts.Format("2006-01-02"), endsOn, "DELETED", actorEmail, nil, nil, nil, note); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM team_schedule_absence WHERE id = $1::uuid`, id); err != nil {
		return fmt.Errorf("delete absence: %w", err)
	}
	// A removed span takes the shifts it wrote with it. An open-ended one has
	// no end to stop at, and its shifts were written to different horizons
	// (a year from when it was marked, or from when 0205 ran), so the bound
	// is the person's last MOVE shift: nothing it wrote can lie past that.
	until := starts
	if ends != nil {
		until = *ends
	} else {
		var last *time.Time
		if err := tx.QueryRow(ctx,
			`SELECT max(rota_date) FROM team_schedule_assignment WHERE user_id = $1::uuid AND source = 'MOVE'`,
			userID).Scan(&last); err != nil {
			return fmt.Errorf("read last move shift: %w", err)
		}
		if last != nil && last.After(until) {
			until = *last
		}
	}
	if err := syncMoveShifts(ctx, tx, userID, starts.Format("2006-01-02"), until.Format("2006-01-02"), actorEmail); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete absence: %w", err)
	}
	return nil
}

// DeleteAbsenceKind implements ScheduleRepository.
//
// Only a kind nothing points at goes. One still in use is refused with how
// many absences use it, rather than retired quietly: a retired kind drops out
// of the catalogue, and the absences marked with it would lose their label
// and colour on every page that draws them.
func (r *scheduleRepository) DeleteAbsenceKind(ctx context.Context, code, actorEmail string, allowedFamilies []string, allowShared bool) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete absence kind: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return err
	}

	var id string
	var builtIn bool
	var family *string
	err = tx.QueryRow(ctx, `
		SELECT id::text, created_by IS NOT DISTINCT FROM 'migration', family::text
		  FROM team_schedule_absence_kind WHERE code = $1 FOR UPDATE`, code).Scan(&id, &builtIn, &family)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.NotFoundError{Msg: "no such tag"}
	}
	if err != nil {
		return fmt.Errorf("read absence kind: %w", err)
	}
	if builtIn {
		return &apierror.ForbiddenError{Msg: "a built-in tag cannot be deleted; only tags added from the portal can"}
	}
	if allowedFamilies != nil {
		switch {
		case family == nil && !allowShared:
			return &apierror.ForbiddenError{Msg: "this tag is shared by every family; only a rota admin or a portal admin can delete it"}
		case family != nil && !hasFold(allowedFamilies, *family):
			return &apierror.ForbiddenError{Msg: fmt.Sprintf("this tag is %s's; you can only delete your own family's tags", *family)}
		}
	}
	var inUse int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM team_schedule_absence WHERE kind_id = $1::uuid`, id).Scan(&inUse); err != nil {
		return fmt.Errorf("count absences of kind: %w", err)
	}
	if inUse > 0 {
		return &apierror.ConflictError{
			Msg: fmt.Sprintf("the tag is still used by %d leave or allocation entries; remove those first", inUse),
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM team_schedule_absence_kind WHERE id = $1::uuid`, id); err != nil {
		return fmt.Errorf("delete absence kind: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete absence kind: %w", err)
	}
	return nil
}

// CreateAbsenceKind implements ScheduleRepository.
//
// A new kind sorts after the existing kinds in its own bucket, so it lands at
// the end of the right group in the picker and the legend rather than in the
// middle of another.
func (r *scheduleRepository) CreateAbsenceKind(ctx context.Context, code string, req domain.CreateScheduleAbsenceKindRequest, family *string, actorEmail string) (domain.ScheduleAbsenceKind, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return domain.ScheduleAbsenceKind{}, fmt.Errorf("begin create absence kind: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return domain.ScheduleAbsenceKind{}, err
	}

	// A short code is what a roster cell draws, so two active kinds sharing
	// one would be indistinguishable on the grid.
	var clash bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM team_schedule_absence_kind WHERE is_active AND lower(short_code) = lower($1))`,
		req.ShortCode).Scan(&clash); err != nil {
		return domain.ScheduleAbsenceKind{}, fmt.Errorf("check short code: %w", err)
	}
	if clash {
		return domain.ScheduleAbsenceKind{}, &apierror.ConflictError{
			Msg: fmt.Sprintf("a tag with the short code %q already exists", req.ShortCode),
		}
	}

	var description *string
	if req.Description != "" {
		description = &req.Description
	}
	k := domain.ScheduleAbsenceKind{Code: code, ShortCode: req.ShortCode, Label: req.Label, Bucket: req.Bucket, ColourToken: req.ColourToken, Custom: true, Family: family,
		ExcludesFromTimesheet: req.ExcludesFromTimesheet, Description: description}
	err = tx.QueryRow(ctx, `
		INSERT INTO team_schedule_absence_kind
		  (code, short_code, label, bucket, colour_token, family, sort_order, created_by, updated_by,
		   excludes_from_timesheet, description)
		SELECT $1, $2, $3, $4::team_schedule_absence_bucket_enum, $5, $7::team_schedule_shift_family_enum,
		       COALESCE(MAX(sort_order), 0) + 1, $6, $6, $8, $9
		  FROM team_schedule_absence_kind
		 WHERE bucket = $4::team_schedule_absence_bucket_enum
		ON CONFLICT (code) DO NOTHING
		RETURNING id::text, sort_order`,
		code, req.ShortCode, req.Label, req.Bucket, req.ColourToken, actorEmail, family,
		req.ExcludesFromTimesheet, description).Scan(&k.ID, &k.SortOrder)
	if errors.Is(err, pgx.ErrNoRows) {
		// The clash is on code, which is derived from the label (normalised
		// and cut to length), so two different labels can land on one code.
		// Name the tag that actually holds it: quoting the caller's own label
		// back would claim a tag by that name exists when it may not.
		return domain.ScheduleAbsenceKind{}, r.absenceKindCodeTaken(ctx, tx, code, req.Label)
	}
	if err != nil {
		return domain.ScheduleAbsenceKind{}, fmt.Errorf("insert absence kind: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ScheduleAbsenceKind{}, fmt.Errorf("commit create absence kind: %w", err)
	}
	return k, nil
}

// absenceKindCodeTaken explains a create refused because its derived code is
// already in use, naming the kind that holds it.
func (r *scheduleRepository) absenceKindCodeTaken(ctx context.Context, tx pgx.Tx, code, label string) error {
	var existing string
	var active bool
	err := tx.QueryRow(ctx,
		`SELECT label, is_active FROM team_schedule_absence_kind WHERE code = $1`, code).Scan(&existing, &active)
	if err != nil {
		// Gone between the insert and this read, or unreadable: say what is
		// known without guessing at a name.
		return &apierror.ConflictError{Msg: fmt.Sprintf("a tag like %q already exists; choose a more distinct name", label)}
	}
	retired := ""
	if !active {
		retired = " (retired)"
	}
	if strings.EqualFold(strings.TrimSpace(existing), strings.TrimSpace(label)) {
		return &apierror.ConflictError{Msg: fmt.Sprintf("a tag called %q already exists%s", existing, retired)}
	}
	return &apierror.ConflictError{
		Msg: fmt.Sprintf("%q is too close to the existing tag %q%s; choose a more distinct name", label, existing, retired),
	}
}

// EditMarkers implements ScheduleRepository.
//
// Reads the typed activity table rather than the audit trail. Both record the
// same edits, but this one is indexed by date and holds only what the service
// did -- which is exactly the set worth marking. The audit trail also carries
// every row the seed and the importer wrote, and marking twelve thousand
// generated cells as "changed" would say nothing at all.
//
// DISTINCT ON keeps the latest change per cell: the page marks a cell once and
// names whoever touched it last, not everyone who ever has.
func (r *scheduleRepository) EditMarkers(ctx context.Context, from, to string) ([]domain.ScheduleEditMarker, error) {
	rows, err := r.db.Query(ctx, `
		SELECT DISTINCT ON (user_id, rota_date)
		       user_id::text, rota_date::text, actor_email, created_on, action
		  FROM team_schedule_assignment_activity
		 WHERE rota_date BETWEEN $1::date AND $2::date
		   -- People, not the seed or the importer: those wrote the rota, they
		   -- did not change somebody's day.
		   AND actor_email LIKE '%@%'
		 ORDER BY user_id, rota_date, created_on DESC`, from, to)
	if err != nil {
		return nil, fmt.Errorf("read edit markers: %w", err)
	}
	defer rows.Close()

	out := []domain.ScheduleEditMarker{}
	for rows.Next() {
		var m domain.ScheduleEditMarker
		if err := rows.Scan(&m.UserID, &m.RotaDate, &m.Actor, &m.ChangedAt, &m.Action); err != nil {
			return nil, fmt.Errorf("scan edit marker: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read edit markers: %w", err)
	}
	return out, nil
}
