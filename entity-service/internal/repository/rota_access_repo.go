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
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// RotaAccessRepository stores who may change the rotas beyond the team leads:
// the rota admin roles (one per family, in user_role -- migrations 0156 and
// 0200) and the rota markers (one person, one team -- migration 0225).
//
// Plain data operations. Who may grant what is the service's decision.
type RotaAccessRepository interface {
	// ListRotaAdmins is every holder of a rota admin role.
	ListRotaAdmins(ctx context.Context) ([]domain.RotaAdminGrant, error)
	// ListRotaMarkers is every rota marker grant of a team in one of the given
	// families or one of the given teams (keys matched ignoring case). Both
	// empty is no grants.
	ListRotaMarkers(ctx context.Context, families, teamKeys []string) ([]domain.RotaMarkerGrant, error)
	// IsPortalAdmin is whether the user holds the global admin role and is
	// internal staff.
	IsPortalAdmin(ctx context.Context, userEmail string) (bool, error)

	// GrantRotaAdmin gives the user the named rota admin role, reporting
	// whether it was new. RevokeRotaAdmin removes it, reporting whether
	// there was one.
	GrantRotaAdmin(ctx context.Context, userID, roleName, actorEmail string) (bool, error)
	RevokeRotaAdmin(ctx context.Context, userID, roleName, actorEmail string) (bool, error)
	// GrantRotaMarker and RevokeRotaMarker are the same for one team.
	GrantRotaMarker(ctx context.Context, userID, teamKey, actorEmail string) (bool, error)
	RevokeRotaMarker(ctx context.Context, userID, teamKey, actorEmail string) (bool, error)

	// AddTeamMember puts the user on the team as an engineer, reporting
	// whether they were not on it already.
	AddTeamMember(ctx context.Context, userID, teamKey, actorEmail string) (bool, error)
	// RemoveTeamMember takes the user off the team, and their rota marker
	// grant for it with them, unless something keeps them on it: a lead
	// role (when allowLead is false), a Case Alerts responder tier, or turns
	// on the team that have not ended. Nothing is written when one does;
	// the result says which.
	RemoveTeamMember(ctx context.Context, userID, teamKey, actorEmail string, allowLead bool) (domain.TeamMemberRemoval, error)

	// UpdateTeamMember changes the person's role (engineer or sub_lead) and/or
	// Case Alerts tier on the team. Nothing is written when they are not on
	// the team, hold a lead-type role, or the tier is another member's; the
	// result says which.
	UpdateTeamMember(ctx context.Context, userID, teamKey, actorEmail string, patch domain.TeamMemberPatch) (domain.TeamMemberUpdate, error)
	// MoveTeamMember takes the person off fromTeamKey and puts them on
	// toTeamKey, in one transaction, under the same refusals as
	// RemoveTeamMember (and never a lead). Nothing is written when one
	// applies; the result says which.
	MoveTeamMember(ctx context.Context, userID, fromTeamKey, toTeamKey, actorEmail string) (domain.TeamMemberMove, error)

	// UserIsInternal is whether the user exists and is internal staff.
	UserIsInternal(ctx context.Context, userID string) (bool, error)
	// RosteredTeamFamily is the family of a team on the schedule, and false
	// for a team that is not on it (or does not exist).
	RosteredTeamFamily(ctx context.Context, teamKey string) (string, bool, error)
	// IsSMEGitIssueTeam is whether the team is a Product SME team, whose
	// people are kept apart from team_member and so are not edited here.
	IsSMEGitIssueTeam(ctx context.Context, teamKey string) (bool, error)
}

type rotaAccessRepository struct{ db *pgxpool.Pool }

// NewRotaAccessRepository constructs a RotaAccessRepository over the pool.
func NewRotaAccessRepository(db *pgxpool.Pool) RotaAccessRepository {
	return &rotaAccessRepository{db: db}
}

// ListRotaAdmins implements RotaAccessRepository.
//
// user_role has no unique (user_id, role_id) and duplicates exist, so one row
// per person and role, the earliest grant first.
func (r *rotaAccessRepository) ListRotaAdmins(ctx context.Context) ([]domain.RotaAdminGrant, error) {
	rows, err := r.db.Query(ctx, `
		SELECT DISTINCT ON (u.id, ro.name)
		       `+rotaAdminFamilyOfRole+`, u.id::text, COALESCE(u.name, ''), COALESCE(u.email, ''),
		       COALESCE(ur.created_by, ''), ur.created_on,
		       u.user_type = 'INTERNAL'::user_type_enum
		  FROM user_role ur
		  JOIN role ro   ON ro.id = ur.role_id
		  JOIN "user" u  ON u.id = ur.user_id
		 WHERE ro.name IN ('cre_rota_admin', 'sre_rota_admin', 'sme_rota_admin')
		 ORDER BY u.id, ro.name, ur.created_on`)
	if err != nil {
		return nil, fmt.Errorf("list rota admins: %w", err)
	}
	defer rows.Close()
	out := []domain.RotaAdminGrant{}
	for rows.Next() {
		var g domain.RotaAdminGrant
		if err := rows.Scan(&g.Family, &g.UserID, &g.Name, &g.Email, &g.GrantedBy, &g.GrantedOn, &g.Active); err != nil {
			return nil, fmt.Errorf("scan rota admin: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListRotaMarkers implements RotaAccessRepository. A grant is active while its
// holder is internal and a member of the team: team_member, or for a Product
// SME team sme_git_issue_member (an active user), as RotaMarkerTeamsFor. An
// unset (NULL) flag reads as inactive, never as a row the scan cannot take.
func (r *rotaAccessRepository) ListRotaMarkers(ctx context.Context, families, teamKeys []string) ([]domain.RotaMarkerGrant, error) {
	rows, err := r.db.Query(ctx, `
		SELECT m.team_key, `+teamFamilyExpr+`, u.id::text, COALESCE(u.name, ''), COALESCE(u.email, ''),
		       m.created_by, m.created_on,
		       (u.user_type = 'INTERNAL'::user_type_enum
		         AND (EXISTS (SELECT 1 FROM team_member tm WHERE tm.team_id = t.id AND tm.user_id = u.id)
		              OR (u.is_active IS TRUE AND EXISTS (SELECT 1 FROM sme_git_issue_member gm
		                                                   WHERE gm.team_id = t.id AND gm.user_id = u.id)))) IS TRUE
		  FROM team_schedule_rota_marker m
		  JOIN team t   ON t.key = m.team_key
		  JOIN "user" u ON u.id = m.user_id
		 WHERE `+teamFamilyExpr+` = ANY($1::text[])
		    OR lower(m.team_key) IN (SELECT lower(k) FROM unnest($2::text[]) k)
		 ORDER BY m.team_key, lower(COALESCE(u.name, '')), u.id`, families, teamKeys)
	if err != nil {
		return nil, fmt.Errorf("list rota markers: %w", err)
	}
	defer rows.Close()
	out := []domain.RotaMarkerGrant{}
	for rows.Next() {
		var g domain.RotaMarkerGrant
		if err := rows.Scan(&g.TeamKey, &g.Family, &g.UserID, &g.Name, &g.Email, &g.GrantedBy, &g.GrantedOn, &g.Active); err != nil {
			return nil, fmt.Errorf("scan rota marker: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// IsPortalAdmin implements RotaAccessRepository. Only an internal holder
// counts, as for the rota admin roles (RotaAdminTeamsFor).
func (r *rotaAccessRepository) IsPortalAdmin(ctx context.Context, userEmail string) (bool, error) {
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

// inTx runs fn in a transaction that names the actor for the audit trail.
func (r *rotaAccessRepository) inTx(ctx context.Context, actorEmail string, fn func(pgx.Tx) error) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := nameTheActor(ctx, tx, actorEmail); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GrantRotaAdmin implements RotaAccessRepository.
//
// "Not already held" is asked in the insert itself, since user_role has no
// unique key to conflict on. The role row is looked up by name, as the
// migrations that seed it do: the ServiceNow sync may have created it under
// another id.
func (r *rotaAccessRepository) GrantRotaAdmin(ctx context.Context, userID, roleName, actorEmail string) (bool, error) {
	var added bool
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		var roleID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM role WHERE name = $1`, roleName).Scan(&roleID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("role %s is not seeded", roleName)
			}
			return fmt.Errorf("look up role %s: %w", roleName, err)
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO user_role (id, created_on, updated_on, created_by, updated_by, user_id, role_id)
			SELECT gen_random_uuid(), now(), now(), $3, $3, $1::uuid, $2::uuid
			 WHERE NOT EXISTS (SELECT 1 FROM user_role WHERE user_id = $1::uuid AND role_id = $2::uuid)`,
			userID, roleID, actorEmail)
		if err != nil {
			return fmt.Errorf("grant %s: %w", roleName, err)
		}
		added = tag.RowsAffected() > 0
		return nil
	})
	return added, err
}

// RevokeRotaAdmin implements RotaAccessRepository. Every copy goes, since
// duplicates exist and any one left behind would keep the role.
func (r *rotaAccessRepository) RevokeRotaAdmin(ctx context.Context, userID, roleName, actorEmail string) (bool, error) {
	var removed bool
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM user_role ur USING role ro
			 WHERE ur.role_id = ro.id AND ur.user_id = $1::uuid AND ro.name = $2`, userID, roleName)
		if err != nil {
			return fmt.Errorf("revoke %s: %w", roleName, err)
		}
		removed = tag.RowsAffected() > 0
		return nil
	})
	return removed, err
}

// GrantRotaMarker implements RotaAccessRepository.
func (r *rotaAccessRepository) GrantRotaMarker(ctx context.Context, userID, teamKey, actorEmail string) (bool, error) {
	var added bool
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO team_schedule_rota_marker (created_by, updated_by, user_id, team_key)
			VALUES ($3, $3, $1::uuid, lower($2))
			ON CONFLICT (user_id, team_key) DO NOTHING`, userID, teamKey, actorEmail)
		if err != nil {
			return fmt.Errorf("grant rota marker: %w", err)
		}
		added = tag.RowsAffected() > 0
		return nil
	})
	return added, err
}

// RevokeRotaMarker implements RotaAccessRepository.
func (r *rotaAccessRepository) RevokeRotaMarker(ctx context.Context, userID, teamKey, actorEmail string) (bool, error) {
	var removed bool
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM team_schedule_rota_marker
			 WHERE user_id = $1::uuid AND team_key = lower($2)`, userID, teamKey)
		if err != nil {
			return fmt.Errorf("revoke rota marker: %w", err)
		}
		removed = tag.RowsAffected() > 0
		return nil
	})
	return removed, err
}

// refuseSMEGitIssueTeams refuses a team_member write to a Product SME team:
// its people live in sme_git_issue_member (0313), which worklogs, CR
// approvals and profiles do not read, and are managed on the SME Git issue
// endpoints.
func refuseSMEGitIssueTeams(ctx context.Context, tx pgx.Tx, teamKeys ...string) error {
	var key string
	err := tx.QueryRow(ctx, `
		SELECT t.key FROM sme_git_issue_team g JOIN team t ON t.id = g.team_id
		 WHERE t.key = ANY(SELECT lower(k) FROM unnest($1::text[]) k) LIMIT 1`, teamKeys).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check SME Git issue team: %w", err)
	}
	return &apierror.ConflictError{Code: "sme_git_issue_team",
		Msg: fmt.Sprintf("%s is a Product SME team; its members are managed on the Product SMEs tab", key)}
}

// AddTeamMember implements RotaAccessRepository.
//
// team_member has no unique key on (team, user), so "not already on it" is
// asked in the insert itself, under a lock on the team row so two adds of
// the same person cannot both see "not there". The id is given, not left
// to the column default, which not every database has (migration 0179).
func (r *rotaAccessRepository) AddTeamMember(ctx context.Context, userID, teamKey, actorEmail string) (bool, error) {
	var added bool
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		var teamID string
		err := tx.QueryRow(ctx, `SELECT id::text FROM team WHERE key = lower($1) FOR UPDATE`, teamKey).Scan(&teamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return &apierror.NotFoundError{Msg: fmt.Sprintf("%s is not a team on the schedule", teamKey)}
		}
		if err != nil {
			return fmt.Errorf("lock team: %w", err)
		}
		if err := refuseSMEGitIssueTeams(ctx, tx, teamKey); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role)
			SELECT gen_random_uuid(), NOW(), NOW(), $3, $3, $2::uuid, $1::uuid, 'engineer'
			 WHERE NOT EXISTS (SELECT 1 FROM team_member m WHERE m.team_id = $2::uuid AND m.user_id = $1::uuid)`,
			userID, teamID, actorEmail)
		if err != nil {
			return fmt.Errorf("add team member: %w", err)
		}
		added = tag.RowsAffected() > 0
		return nil
	})
	return added, err
}

// leadRoles are the membership roles a rota admin may not take off a team:
// each one is a rung of the Case Alerts ladders, so removing it changes who
// is called.
var leadRoles = []string{"lead", "sub_lead", "americas_team_lead", "cre_head", "cs_head"}

// RemoveTeamMember implements RotaAccessRepository.
//
// The person's membership rows are locked first, then what keeps them on the
// team (a lead role, a Case Alerts tier) is read under that lock, and the rows
// are deleted only when nothing does -- so a tier added at the same moment
// cannot slip past the check. Their upcoming turns on the team are removed
// with the membership (removeUpcomingTurns).
func (r *rotaAccessRepository) RemoveTeamMember(ctx context.Context, userID, teamKey, actorEmail string, allowLead bool) (domain.TeamMemberRemoval, error) {
	var out domain.TeamMemberRemoval
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT m.role, COALESCE(m.alert_tier, ''), COALESCE(lt.key, '')
			  FROM team_member m JOIN team t ON t.id = m.team_id
			  LEFT JOIN team lt ON lt.id = m.alert_tier_team_id
			 WHERE t.key = lower($2) AND m.user_id = $1::uuid
			 ORDER BY m.id
			   FOR UPDATE OF m`, userID, teamKey)
		if err != nil {
			return fmt.Errorf("lock team membership: %w", err)
		}
		var lead bool
		for rows.Next() {
			var role, tier, tierTeam string
			if err := rows.Scan(&role, &tier, &tierTeam); err != nil {
				rows.Close()
				return fmt.Errorf("scan team membership: %w", err)
			}
			out.Member = true
			if out.Role == "" || slices.Contains(leadRoles, role) {
				out.Role = role
			}
			if slices.Contains(leadRoles, role) {
				lead = true
			}
			if tier != "" {
				out.AlertTier, out.AlertTierTeam = tier, tierTeam
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read team membership: %w", err)
		}
		if !out.Member {
			return nil
		}
		if (lead && !allowLead) || out.AlertTier != "" {
			return nil
		}
		removed, err := removeUpcomingTurns(ctx, tx, userID, teamKey, actorEmail, "taken off the team")
		if err != nil {
			return err
		}
		out.RemovedTurns = removed
		if _, err := tx.Exec(ctx, `
			DELETE FROM team_member m USING team t
			 WHERE t.id = m.team_id AND t.key = lower($2) AND m.user_id = $1::uuid`, userID, teamKey); err != nil {
			return fmt.Errorf("remove team member: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM team_schedule_rota_marker WHERE user_id = $1::uuid AND team_key = lower($2)`,
			userID, teamKey); err != nil {
			return fmt.Errorf("remove the rota marker of a team member: %w", err)
		}
		out.Removed = true
		return nil
	})
	return out, err
}

// leadTypeRoles are the roles that make someone a lead of a team: each is a
// rung the Case Alerts ladders call, and none carries a responder tier
// (team_member_alert_tier_not_lead). They are never given or taken here.
// sub_lead is not one: it is a rank an engineer is moved to and from.
var leadTypeRoles = []string{"lead", "americas_team_lead", "cre_head", "cs_head"}

// UpdateTeamMember implements RotaAccessRepository.
//
// The team row is locked first (the same first lock as AddTeamMember and
// MoveTeamMember, so two writers always meet there), then the person's
// membership rows. A tier has one holder per team (unique index
// team_member_alert_tier_unique), which is checked under the lock so the
// refusal names the holder instead of surfacing as a constraint error. The
// tier lives on one row only, should duplicate membership rows exist.
func (r *rotaAccessRepository) UpdateTeamMember(ctx context.Context, userID, teamKey, actorEmail string, patch domain.TeamMemberPatch) (domain.TeamMemberUpdate, error) {
	var out domain.TeamMemberUpdate
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		var teamID, key string
		err := tx.QueryRow(ctx, `SELECT id::text, key FROM team WHERE key = lower($1) FOR UPDATE`, teamKey).Scan(&teamID, &key)
		if errors.Is(err, pgx.ErrNoRows) {
			return &apierror.NotFoundError{Msg: fmt.Sprintf("%s is not a team on the schedule", teamKey)}
		}
		if err != nil {
			return fmt.Errorf("lock team: %w", err)
		}
		// All the person's memberships, in id order, before any one of them: the
		// Case Paging write locks them the same way (oneSlotWithALentOne), so
		// the two cannot deadlock on a person with memberships on two teams.
		if _, err := tx.Exec(ctx, `SELECT id FROM team_member WHERE user_id = $1::uuid ORDER BY id FOR UPDATE`, userID); err != nil {
			return fmt.Errorf("lock the person's memberships: %w", err)
		}
		rows, err := tx.Query(ctx, `
			SELECT id::text, role, COALESCE(CASE WHEN alert_tier_team_id IS NULL THEN alert_tier END, ''),
			       alert_tier_team_id IS NOT NULL
			  FROM team_member
			 WHERE team_id = $1::uuid AND user_id = $2::uuid
			 ORDER BY id
			   FOR UPDATE`, teamID, userID)
		if err != nil {
			return fmt.Errorf("lock team membership: %w", err)
		}
		var firstID, role, tier string
		changed, lent := false, false
		for rows.Next() {
			var id, rRole, rTier string
			var rLent bool
			if err := rows.Scan(&id, &rRole, &rTier, &rLent); err != nil {
				rows.Close()
				return fmt.Errorf("scan team membership: %w", err)
			}
			if slices.Contains(leadTypeRoles, rRole) {
				out.Lead = true
			}
			if !out.Member {
				firstID, role = id, rRole
			} else if rRole != role {
				changed = true // duplicate rows that disagree are brought into line
			}
			out.Member = true
			lent = lent || rLent
			if rTier != "" {
				if tier != "" && rTier != tier {
					changed = true
				}
				tier = rTier
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read team membership: %w", err)
		}
		if !out.Member || out.Lead {
			return nil
		}
		if patch.Role != nil && *patch.Role != role {
			role, changed = *patch.Role, true
		}
		if patch.AlertTierSet {
			want := ""
			if patch.AlertTier != nil {
				want = *patch.AlertTier
			}
			if want != tier {
				tier, changed = want, true
			}
		}
		// A person holds one responder slot: one held for another team on a
		// rotation (migration 0391, the Case Paging tab) must be cleared first.
		if tier != "" && lent {
			return &apierror.ConflictError{Msg: "they are a responder for another team on a rotation; clear that on the Case Paging tab first"}
		}
		// Nor one held from their membership of another team, when this sets a tier.
		if patch.AlertTierSet && tier != "" {
			if err := oneSlotWithALentOne(ctx, tx, firstID, ""); err != nil {
				return err
			}
		}
		if tier != "" {
			err := tx.QueryRow(ctx, `
				SELECT user_id::text FROM team_member
				 WHERE COALESCE(alert_tier_team_id, team_id) = $1::uuid AND alert_tier = $2 AND user_id <> $3::uuid
				 LIMIT 1`, teamID, tier, userID).Scan(&out.TierHolder)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("find the holder of the tier: %w", err)
			}
			if out.TierHolder != "" {
				return nil
			}
		}
		if changed {
			if _, err := tx.Exec(ctx, `
				UPDATE team_member
				   SET role = $3,
				       alert_tier = CASE WHEN alert_tier_team_id IS NOT NULL THEN alert_tier
				                         WHEN id = $4::uuid THEN NULLIF($5, '') ELSE NULL END,
				       updated_on = NOW(), updated_by = $6
				 WHERE team_id = $1::uuid AND user_id = $2::uuid`,
				teamID, userID, role, firstID, tier, actorEmail); err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == "23505" { // another writer took the tier first
					return &apierror.ConflictError{Msg: fmt.Sprintf("tier %s of %s was just given to someone else", tier, key)}
				}
				return fmt.Errorf("update team member: %w", err)
			}
			out.Updated = true
		}
		out.Membership = domain.TeamMembership{TeamKey: key, UserID: userID, Role: role, AlertTier: nilIfEmpty(tier)}
		return nil
	})
	return out, err
}

// MoveTeamMember implements RotaAccessRepository.
//
// Both team rows are locked in id order, so two moves in opposite directions
// cannot deadlock, then the person's rows on both teams. Everything that
// keeps them on the source team is read under those locks, and the insert on
// the target and the delete on the source happen in the one transaction: a
// failure of either leaves neither written. The membership arrives as the
// same non-lead role, with no tier (a tier is one team's). When the target
// has a group row of its own id, the new row points at it, as a group-backed
// team's members do.
func (r *rotaAccessRepository) MoveTeamMember(ctx context.Context, userID, fromTeamKey, toTeamKey, actorEmail string) (domain.TeamMemberMove, error) {
	var out domain.TeamMemberMove
	err := r.inTx(ctx, actorEmail, func(tx pgx.Tx) error {
		if err := refuseSMEGitIssueTeams(ctx, tx, fromTeamKey, toTeamKey); err != nil {
			return err
		}
		trows, err := tx.Query(ctx, `
			SELECT id::text, key FROM team WHERE key = ANY(ARRAY[lower($1), lower($2)])
			 ORDER BY id FOR UPDATE`, fromTeamKey, toTeamKey)
		if err != nil {
			return fmt.Errorf("lock teams: %w", err)
		}
		ids := map[string]string{}
		keys := map[string]string{}
		for trows.Next() {
			var id, key string
			if err := trows.Scan(&id, &key); err != nil {
				trows.Close()
				return fmt.Errorf("scan team: %w", err)
			}
			ids[key], keys[id] = id, key
		}
		trows.Close()
		if err := trows.Err(); err != nil {
			return fmt.Errorf("read teams: %w", err)
		}
		fromKey, toKey := strings.ToLower(fromTeamKey), strings.ToLower(toTeamKey)
		for _, k := range []string{fromKey, toKey} {
			if ids[k] == "" {
				return &apierror.NotFoundError{Msg: fmt.Sprintf("%s is not a team on the schedule", k)}
			}
		}
		fromID, toID := ids[fromKey], ids[toKey]

		mrows, err := tx.Query(ctx, `
			SELECT m.team_id::text, m.role, COALESCE(m.alert_tier, ''), COALESCE(lt.key, '')
			  FROM team_member m
			  LEFT JOIN team lt ON lt.id = m.alert_tier_team_id
			 WHERE m.user_id = $1::uuid AND m.team_id IN ($2::uuid, $3::uuid)
			 ORDER BY m.team_id, m.id
			   FOR UPDATE OF m`, userID, fromID, toID)
		if err != nil {
			return fmt.Errorf("lock team memberships: %w", err)
		}
		var toRole, toTier string
		subLead := false
		for mrows.Next() {
			// lentTo is set when the tier is another team's slot (migration 0391).
			var teamID, role, tier, lentTo string
			if err := mrows.Scan(&teamID, &role, &tier, &lentTo); err != nil {
				mrows.Close()
				return fmt.Errorf("scan team membership: %w", err)
			}
			if teamID == toID {
				if !out.OnTarget {
					toRole = role
				}
				out.OnTarget = true
				if tier != "" && lentTo == "" {
					toTier = tier
				}
				continue
			}
			out.OnSource = true
			if out.Role == "" || slices.Contains(leadTypeRoles, role) {
				out.Role = role
			}
			if slices.Contains(leadTypeRoles, role) {
				out.Lead = true
			}
			if role == "sub_lead" {
				subLead = true
			}
			if tier != "" {
				out.AlertTier, out.AlertTierTeam = tier, lentTo
			}
		}
		mrows.Close()
		if err := mrows.Err(); err != nil {
			return fmt.Errorf("read team memberships: %w", err)
		}
		if out.OnTarget {
			out.Membership = domain.TeamMembership{TeamKey: toKey, UserID: userID, Role: toRole, AlertTier: nilIfEmpty(toTier)}
		}
		if !out.OnSource || out.OnTarget {
			return nil // nothing to move, or already there (or both: the service refuses)
		}
		// A move span already puts them on the target for its days, and their
		// membership stays with their own team (the span's end is the move
		// back). Moving the membership too left their own team's rows with
		// nobody to change them. CRE's moves only (Americas, Migration, the
		// India team): SRE and SME teams keep the move as it was.
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(MAX(CASE WHEN ab.ends_on IS NULL THEN 'open' ELSE ab.ends_on::text END), '')
			  FROM team_schedule_absence ab
			  JOIN team_schedule_absence_kind k ON k.id = ab.kind_id
			  JOIN team t ON t.key = $2
			 WHERE ab.user_id = $1::uuid
			   AND lower(k.moves_to_team_key) = $2
			   AND lower(ab.team_key) = $2
			   AND `+teamFamilyExpr+` = 'CRE'
			   AND (ab.ends_on IS NULL OR ab.ends_on >= CURRENT_DATE)`,
			userID, toKey).Scan(&out.SpanUntil); err != nil {
			return fmt.Errorf("read move spans onto the target team: %w", err)
		}
		if out.Lead || out.AlertTier != "" || out.SpanUntil != "" {
			return nil
		}
		removed, err := removeUpcomingTurns(ctx, tx, userID, fromKey, actorEmail, "moved to "+toKey)
		if err != nil {
			return err
		}
		out.RemovedTurns = removed
		newRole := "engineer"
		if subLead {
			newRole = "sub_lead"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role, group_id)
			VALUES (gen_random_uuid(), NOW(), NOW(), $4, $4, $2::uuid, $1::uuid, $3,
			        (SELECT g.id FROM "group" g WHERE g.id = $2::uuid))`,
			userID, toID, newRole, actorEmail); err != nil {
			return fmt.Errorf("add team member to the target team: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM team_member WHERE team_id = $2::uuid AND user_id = $1::uuid`, userID, fromID); err != nil {
			return fmt.Errorf("remove team member from the source team: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM team_schedule_rota_marker WHERE user_id = $1::uuid AND team_key = $2`,
			userID, fromKey); err != nil {
			return fmt.Errorf("remove the rota marker of a moved team member: %w", err)
		}
		out.Moved = true
		out.Membership = domain.TeamMembership{TeamKey: toKey, UserID: userID, Role: newRole}
		return nil
	})
	return out, err
}

// removeUpcomingTurns deletes the person's turns on teamKey that have not
// ended yet (by ends_at, so one under way goes too, and past turns stay as
// history), and records each in the roster's history with the caller and
// why. Somebody leaving a team, taken off it or moved to another, no longer
// works its rota, and a turn left behind kept them on its Case Alerts chain
// and in its rota reminders. Runs in the caller's transaction, after the
// membership rows are locked, so a turn added at the same moment either
// lands before (and goes) or waits for the lock.
func removeUpcomingTurns(ctx context.Context, tx pgx.Tx, userID, teamKey, actorEmail, note string) (int, error) {
	tag, err := tx.Exec(ctx, `
		WITH gone AS (
		  DELETE FROM team_schedule_assignment a
		   WHERE a.user_id = $1::uuid AND a.team_key = lower($2) AND a.ends_at > NOW()
		  RETURNING a.id, a.user_id, a.team_key, a.rota_date, a.shift_id)
		INSERT INTO team_schedule_assignment_activity
		  (id, created_on, created_by, assignment_id, user_id, team_key, rota_date,
		   shift_code, action, actor_email, note)
		SELECT gen_random_uuid(), now(), $3, g.id, g.user_id, g.team_key, g.rota_date,
		       COALESCE(s.code, ''), 'DELETED', $3, $4
		  FROM gone g LEFT JOIN team_schedule_shift s ON s.id = g.shift_id`,
		userID, teamKey, actorEmail, note)
	if err != nil {
		return 0, fmt.Errorf("remove upcoming turns: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// UserIsInternal implements RotaAccessRepository.
func (r *rotaAccessRepository) UserIsInternal(ctx context.Context, userID string) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM "user"
		                WHERE id = $1::uuid
		                  AND user_type = 'INTERNAL'::user_type_enum
		                  AND COALESCE(is_active, TRUE))`, userID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check internal user: %w", err)
	}
	return ok, nil
}

// IsSMEGitIssueTeam implements RotaAccessRepository.
func (r *rotaAccessRepository) IsSMEGitIssueTeam(ctx context.Context, teamKey string) (bool, error) {
	var is bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM sme_git_issue_team g JOIN team t ON t.id = g.team_id
		                WHERE t.key = lower($1))`, teamKey).Scan(&is)
	if err != nil {
		return false, fmt.Errorf("check SME Git issue team: %w", err)
	}
	return is, nil
}

// RosteredTeamFamily implements RotaAccessRepository.
func (r *rotaAccessRepository) RosteredTeamFamily(ctx context.Context, teamKey string) (string, bool, error) {
	var family string
	err := r.db.QueryRow(ctx, `
		SELECT `+teamFamilyExpr+`
		  FROM team t
		 WHERE t.key = lower($1) AND `+rosteredTeamWhere, teamKey).Scan(&family)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("team family: %w", err)
	}
	return family, true, nil
}
