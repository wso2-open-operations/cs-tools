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
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// SMEGitIssueAlertRepository reads and writes the SME teams, leads and
// settings of migration 0311.
type SMEGitIssueAlertRepository interface {
	// ListTeams returns every mapped team with its products and leads, by name.
	ListTeams(ctx context.Context) ([]domain.SMEGitIssueTeam, error)
	// GetTeam returns one mapped team by key; NotFoundError when none.
	GetTeam(ctx context.Context, teamKey string) (domain.SMEGitIssueTeam, error)
	// UpsertLead makes the user a lead of the team with these products.
	// NotFoundError when the team is not mapped or the user is not an active
	// internal user on it; ConflictError (sme_team_repository_changed) when
	// the team's current repository lacks one of the products.
	UpsertLead(ctx context.Context, actor, teamKey, userID string, products []string) error
	// DeleteLead removes the lead; false when they were not one.
	DeleteLead(ctx context.Context, teamKey, userID string) (bool, error)
	// CreateTeam adds a team of type "sme-<key>" owning the repository.
	// ConflictError when a team holds the key or one owns the repository
	// (either compared without case).
	CreateTeam(ctx context.Context, actor string, req domain.CreateSMEGitIssueTeamRequest) error
	// UpdateTeam renames the team, re-points its repository, or both.
	// NotFoundError for an unknown team; ConflictError when another team owns
	// the repository.
	UpdateTeam(ctx context.Context, actor, teamKey string, name, repository *string) error
	// UpsertMember puts the user on the team (a repeat changes nothing).
	// NotFoundError when the team is not mapped or the user is not an active
	// internal user.
	UpsertMember(ctx context.Context, actor, teamKey, userID string) error
	// DeleteMember takes the user off the team, with their upcoming turns on
	// its SME roster (recorded in the roster's history as actor's). removed is
	// false when they were not on it; isLead is true, and nothing changes,
	// when they are one of its leads.
	DeleteMember(ctx context.Context, actor, teamKey, userID string) (removed, isLead bool, err error)
	GetSettings(ctx context.Context) (domain.SMEGitIssueSettings, error)
	// UpdateSettings writes the settings; with expected set, only while the
	// stored updated_on is still that instant, else it returns the stored row
	// and stale true. A nil s.Priorities keeps the stored priorities.
	UpdateSettings(ctx context.Context, actor string, s domain.SMEGitIssueSettings, expected *time.Time) (domain.SMEGitIssueSettings, bool, error)
}

type smeGitIssueAlertRepository struct{ db *pgxpool.Pool }

// NewSMEGitIssueAlertRepository constructs the repository over the pool.
func NewSMEGitIssueAlertRepository(db *pgxpool.Pool) SMEGitIssueAlertRepository {
	return &smeGitIssueAlertRepository{db: db}
}

// smeTeamColumns: the team, its repository and the products filed there.
// product_repo_mapping stores owner and repository apart.
const smeTeamSelect = `
	SELECT t.id::text, COALESCE(t.key, ''), COALESCE(t.name, ''), m.repository,
	       COALESCE((SELECT array_agg(p.product_name ORDER BY lower(p.product_name))
	                   FROM product_repo_mapping p
	                  WHERE p.is_active
	                    AND lower(p.owner || '/' || p.repository) = lower(m.repository)), '{}')
	  FROM sme_git_issue_team m
	  JOIN team t ON t.id = m.team_id`

const smeMemberSelect = `
	SELECT m.team_id::text, u.id::text, ` + engineerName + `, COALESCE(u.email, ''),
	       (COALESCE(btrim(u.phone), '') <> '' OR EXISTS (SELECT 1 FROM paging_contact pc WHERE pc.user_id = u.id))
	  FROM sme_git_issue_member m
	  -- As for leads: only an active internal user is listed as a member (and
	  -- so offered as a lead); the row is kept for their return.
	  JOIN "user" u ON u.id = m.user_id AND u.is_active AND u.user_type = 'INTERNAL'::user_type_enum`

const smeLeadSelect = `
	SELECT l.team_id::text, u.id::text, ` + engineerName + `, COALESCE(u.email, ''), l.products,
	       (COALESCE(btrim(u.phone), '') <> '' OR EXISTS (SELECT 1 FROM paging_contact pc WHERE pc.user_id = u.id))
	  FROM sme_git_issue_lead l
	  -- Only an active internal user counts as a lead: one who leaves or
	  -- becomes external drops off the list, and so is never called (the
	  -- pager reads this list); their row is kept, so a return restores them.
	  JOIN "user" u ON u.id = l.user_id AND u.is_active AND u.user_type = 'INTERNAL'::user_type_enum`

func (r *smeGitIssueAlertRepository) ListTeams(ctx context.Context) ([]domain.SMEGitIssueTeam, error) {
	return r.teams(ctx, "")
}

func (r *smeGitIssueAlertRepository) GetTeam(ctx context.Context, teamKey string) (domain.SMEGitIssueTeam, error) {
	teams, err := r.teams(ctx, teamKey)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if len(teams) == 0 {
		return domain.SMEGitIssueTeam{}, &apierror.NotFoundError{Msg: fmt.Sprintf("no SME team %q for Git issue alerts", teamKey)}
	}
	return teams[0], nil
}

func (r *smeGitIssueAlertRepository) teams(ctx context.Context, teamKey string) ([]domain.SMEGitIssueTeam, error) {
	q := smeTeamSelect
	args := []any{}
	if teamKey != "" {
		q += ` WHERE lower(t.key) = lower($1)`
		args = append(args, teamKey)
	}
	q += ` ORDER BY lower(t.name)`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query SME Git issue teams: %w", err)
	}
	var out []domain.SMEGitIssueTeam
	byID := map[string]int{}
	for rows.Next() {
		var id string
		var t domain.SMEGitIssueTeam
		if err := rows.Scan(&id, &t.Key, &t.Name, &t.Repository, &t.Products); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan SME Git issue team: %w", err)
		}
		t.Leads = []domain.SMEGitIssueLead{}
		t.Members = []domain.SMEGitIssueMember{}
		byID[id] = len(out)
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read SME Git issue teams: %w", err)
	}
	if len(out) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	lrows, err := r.db.Query(ctx, smeLeadSelect+` WHERE l.team_id = ANY($1::uuid[]) ORDER BY 3, 4`, ids)
	if err != nil {
		return nil, fmt.Errorf("query SME Git issue leads: %w", err)
	}
	defer lrows.Close()
	for lrows.Next() {
		var teamID string
		var l domain.SMEGitIssueLead
		if err := lrows.Scan(&teamID, &l.UserID, &l.Name, &l.Email, &l.Products, &l.HasPhone); err != nil {
			return nil, fmt.Errorf("scan SME Git issue lead: %w", err)
		}
		if l.Products == nil {
			l.Products = []string{}
		}
		sort.Slice(l.Products, func(i, j int) bool { return strings.ToLower(l.Products[i]) < strings.ToLower(l.Products[j]) })
		i := byID[teamID]
		out[i].Leads = append(out[i].Leads, l)
	}
	if err := lrows.Err(); err != nil {
		return nil, fmt.Errorf("read SME Git issue leads: %w", err)
	}
	mrows, err := r.db.Query(ctx, smeMemberSelect+` WHERE m.team_id = ANY($1::uuid[]) ORDER BY 3, 4`, ids)
	if err != nil {
		return nil, fmt.Errorf("query SME Git issue members: %w", err)
	}
	defer mrows.Close()
	for mrows.Next() {
		var teamID string
		var m domain.SMEGitIssueMember
		if err := mrows.Scan(&teamID, &m.UserID, &m.Name, &m.Email, &m.HasPhone); err != nil {
			return nil, fmt.Errorf("scan SME Git issue member: %w", err)
		}
		i := byID[teamID]
		out[i].Members = append(out[i].Members, m)
	}
	if err := mrows.Err(); err != nil {
		return nil, fmt.Errorf("read SME Git issue members: %w", err)
	}
	return out, nil
}

func (r *smeGitIssueAlertRepository) UpsertLead(ctx context.Context, actor, teamKey, userID string, products []string) error {
	if products == nil {
		products = []string{}
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("upsert SME Git issue lead: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The products were checked against the team as the service read it. Lock
	// the team row as UpdateTeam does, so its repository cannot change under
	// this write, and check them again against the repository it has now: a
	// lead must not be saved for products the team's repository lacks, or
	// those products would call nobody.
	var teamID string
	var missing []string
	err = tx.QueryRow(ctx, `
		SELECT m.team_id::text,
		       COALESCE((SELECT array_agg(p ORDER BY lower(p)) FROM unnest($2::text[]) p
		                  WHERE NOT EXISTS (SELECT 1 FROM product_repo_mapping pm
		                                     WHERE pm.is_active
		                                       AND lower(pm.owner || '/' || pm.repository) = lower(m.repository)
		                                       AND lower(pm.product_name) = lower(p))), '{}')
		  FROM sme_git_issue_team m
		  JOIN team t ON t.id = m.team_id
		 WHERE lower(t.key) = lower($1) FOR UPDATE OF m`, teamKey, products).Scan(&teamID, &missing)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.NotFoundError{Msg: "no such SME team, or the person is not an active internal user on it"}
	}
	if err != nil {
		return fmt.Errorf("upsert SME Git issue lead: read team: %w", err)
	}
	if len(missing) > 0 {
		return &apierror.ConflictError{Code: "sme_team_repository_changed", Msg: fmt.Sprintf(
			"The team's repository no longer has %s. Reload the team and pick its products again.", strings.Join(missing, ", "))}
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO sme_git_issue_lead (team_id, user_id, products, created_by, updated_by)
		SELECT $1::uuid, u.id, $3, $4, $4
		  FROM "user" u
		  JOIN sme_git_issue_member mm ON mm.team_id = $1::uuid AND mm.user_id = u.id
		 WHERE u.id = $2::uuid AND u.user_type = 'INTERNAL'::user_type_enum AND u.is_active
		ON CONFLICT (team_id, user_id)
		DO UPDATE SET products = EXCLUDED.products, updated_by = EXCLUDED.updated_by, updated_on = NOW()`,
		teamID, userID, products, actor)
	if isForeignKeyViolation(err) {
		// The member row went between the join and the insert: the lead's key
		// to it refuses the write, as if they were never a member.
		return &apierror.NotFoundError{Msg: "no such SME team, or the person is not an active internal user on it"}
	}
	if err != nil {
		return fmt.Errorf("upsert SME Git issue lead: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return &apierror.NotFoundError{Msg: "no such SME team, or the person is not an active internal user on it"}
	}
	if err := tx.Commit(ctx); err != nil {
		if isForeignKeyViolation(err) {
			return &apierror.NotFoundError{Msg: "no such SME team, or the person is not an active internal user on it"}
		}
		return fmt.Errorf("upsert SME Git issue lead: commit: %w", err)
	}
	return nil
}

// smeTeamTaken is the 409 for a key or repository another team holds.
func smeTeamTaken(what, value string) error {
	return &apierror.ConflictError{Code: "sme_team_taken", Msg: fmt.Sprintf("%s %s is already used by another team", what, value)}
}

// smeUniqueViolation maps a unique violation the checks raced past to the
// same 409 the checks give: the team key, or the repository.
func smeUniqueViolation(err error, key, repository string) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return err
	}
	if strings.Contains(pgErr.ConstraintName, "repository") {
		return smeTeamTaken("The repository", repository)
	}
	return smeTeamTaken("The team key", key)
}

func (r *smeGitIssueAlertRepository) CreateTeam(ctx context.Context, actor string, req domain.CreateSMEGitIssueTeamRequest) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("create SME team: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The team's type is 'sme-' || key, and its roster finds its rota by
	// that type (0321), so a type another team or rota already has would
	// share that rota: a key "apim" next to the team typed sme-apim.
	var keyTaken, typeTaken, repoTaken bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM team WHERE lower(key) = lower($1)),
		       EXISTS (SELECT 1 FROM team WHERE lower(type) = lower('sme-' || $1))
		         OR EXISTS (SELECT 1 FROM team_schedule_rota WHERE lower(team_type) = lower('sme-' || $1)),
		       EXISTS (SELECT 1 FROM sme_git_issue_team WHERE lower(repository) = lower($2))`,
		req.Key, req.Repository).Scan(&keyTaken, &typeTaken, &repoTaken); err != nil {
		return fmt.Errorf("create SME team: check: %w", err)
	}
	switch {
	case keyTaken:
		return smeTeamTaken("The team key", req.Key)
	case typeTaken:
		return smeTeamTaken("The team type", "sme-"+strings.ToLower(req.Key))
	case repoTaken:
		return smeTeamTaken("The repository", req.Repository)
	}
	var teamID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO team (created_on, updated_on, created_by, updated_by, name, key, type)
		VALUES (NOW(), NOW(), $1::text, $1::text, $2::text, $3::text, 'sme-' || $3::text)
		RETURNING id::text`, actor, req.Name, req.Key).Scan(&teamID); err != nil {
		return smeUniqueViolation(fmt.Errorf("create SME team: %w", err), req.Key, req.Repository)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO sme_git_issue_team (team_id, repository, created_by, updated_by)
		VALUES ($1::uuid, $2, $3, $3)`, teamID, req.Repository, actor); err != nil {
		return smeUniqueViolation(fmt.Errorf("map SME team repository: %w", err), req.Key, req.Repository)
	}
	// The team's SME roster: its rota with a Day and a Night window
	// (migration 0321), so it shows on the Roster at once.
	if _, err := tx.Exec(ctx, `SELECT team_schedule_ensure_sme_git_issue_rota($1::uuid, $2::text)`, teamID, actor); err != nil {
		return fmt.Errorf("create SME team: roster: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return smeUniqueViolation(fmt.Errorf("create SME team: commit: %w", err), req.Key, req.Repository)
	}
	return nil
}

func (r *smeGitIssueAlertRepository) UpdateTeam(ctx context.Context, actor, teamKey string, name, repository *string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("update SME team: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var teamID string
	err = tx.QueryRow(ctx, `
		SELECT t.id::text FROM sme_git_issue_team m JOIN team t ON t.id = m.team_id
		 WHERE lower(t.key) = lower($1) FOR UPDATE OF m`, teamKey).Scan(&teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.NotFoundError{Msg: "no such SME team"}
	}
	if err != nil {
		return fmt.Errorf("update SME team: read: %w", err)
	}
	if repository != nil {
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sme_git_issue_team
			WHERE lower(repository) = lower($1) AND team_id <> $2::uuid)`, *repository, teamID).Scan(&taken); err != nil {
			return fmt.Errorf("update SME team: check: %w", err)
		}
		if taken {
			return smeTeamTaken("The repository", *repository)
		}
		// A lead called for named products keeps those names; if the new
		// repository has not got one of them, that lead would cover nothing
		// there and the product would call nobody. Refused, naming them, so
		// the editor re-scopes them first.
		var stranded string
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(string_agg(DISTINCT `+engineerName+`, ', '), '')
			  FROM sme_git_issue_lead l
			  JOIN "user" u ON u.id = l.user_id
			 WHERE l.team_id = $1::uuid AND cardinality(l.products) > 0
			   AND EXISTS (SELECT 1 FROM unnest(l.products) p
			                WHERE NOT EXISTS (SELECT 1 FROM product_repo_mapping pm
			                                   WHERE pm.is_active
			                                     AND lower(pm.owner || '/' || pm.repository) = lower($2)
			                                     AND lower(pm.product_name) = lower(p)))`,
			teamID, *repository).Scan(&stranded); err != nil {
			return fmt.Errorf("update SME team: check lead products: %w", err)
		}
		if stranded != "" {
			return &apierror.ConflictError{Code: "sme_team_scoped_leads", Msg: fmt.Sprintf(
				"%s is called for products %s does not have. Set them to All products or to its products, or remove them as leads, first.",
				stranded, *repository)}
		}
		if _, err := tx.Exec(ctx, `UPDATE sme_git_issue_team SET repository = $2, updated_by = $3, updated_on = NOW()
			WHERE team_id = $1::uuid`, teamID, *repository, actor); err != nil {
			return smeUniqueViolation(fmt.Errorf("update SME team repository: %w", err), teamKey, *repository)
		}
	}
	if name != nil {
		if _, err := tx.Exec(ctx, `UPDATE team SET name = $2, updated_by = $3, updated_on = NOW() WHERE id = $1::uuid`,
			teamID, *name, actor); err != nil {
			return fmt.Errorf("rename SME team: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("update SME team: commit: %w", err)
	}
	return nil
}

func (r *smeGitIssueAlertRepository) UpsertMember(ctx context.Context, actor, teamKey, userID string) error {
	tag, err := r.db.Exec(ctx, `
		INSERT INTO sme_git_issue_member (team_id, user_id, created_by, updated_by)
		SELECT m.team_id, u.id, $3, $3
		  FROM sme_git_issue_team m
		  JOIN team t ON t.id = m.team_id AND lower(t.key) = lower($1)
		  JOIN "user" u ON u.id = $2::uuid
		 WHERE u.user_type = 'INTERNAL'::user_type_enum AND u.is_active
		ON CONFLICT (team_id, user_id) DO NOTHING`, teamKey, userID, actor)
	if err != nil {
		return fmt.Errorf("add SME team member: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	// Nothing inserted: already a member (a repeat), or no such team or user.
	var member bool
	if err := r.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM sme_git_issue_member mm JOIN team t ON t.id = mm.team_id
		                WHERE lower(t.key) = lower($1) AND mm.user_id = $2::uuid)`, teamKey, userID).Scan(&member); err != nil {
		return fmt.Errorf("add SME team member: check: %w", err)
	}
	if !member {
		return &apierror.NotFoundError{Msg: "no such SME team, or the person is not an active internal user"}
	}
	return nil
}

func (r *smeGitIssueAlertRepository) DeleteMember(ctx context.Context, actor, teamKey, userID string) (bool, bool, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, false, fmt.Errorf("remove SME team member: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The member goes only while they are not a lead. A lead written at the
	// same moment is held off by its key to the member row (0313): this
	// delete then fails on that key and answers "is a lead".
	var removed, isLead bool
	var key string
	err = tx.QueryRow(ctx, `
		WITH target AS (
			SELECT mm.id, mm.team_id, t.key FROM sme_git_issue_member mm JOIN team t ON t.id = mm.team_id
			 WHERE lower(t.key) = lower($1) AND mm.user_id = $2::uuid
		), lead AS (
			SELECT 1 FROM sme_git_issue_lead l JOIN target ON l.team_id = target.team_id WHERE l.user_id = $2::uuid
		), gone AS (
			DELETE FROM sme_git_issue_member mm USING target
			 WHERE mm.id = target.id AND NOT EXISTS (SELECT 1 FROM lead)
			RETURNING mm.id
		)
		SELECT EXISTS (SELECT 1 FROM gone), EXISTS (SELECT 1 FROM lead), COALESCE((SELECT key FROM target), '')`,
		teamKey, userID).Scan(&removed, &isLead, &key)
	if isForeignKeyViolation(err) {
		return false, true, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("remove SME team member: %w", err)
	}
	if !removed {
		return false, isLead, nil
	}
	// Their upcoming turns on the team's SME roster go with them: a turn left
	// behind would keep them on the P0 calls (csm-notification-service reads
	// the roster's holders).
	if _, err := removeUpcomingTurns(ctx, tx, userID, key, actor, "Taken off the SME Git issue team"); err != nil {
		return false, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, false, fmt.Errorf("remove SME team member: %w", err)
	}
	return true, false, nil
}

func (r *smeGitIssueAlertRepository) DeleteLead(ctx context.Context, teamKey, userID string) (bool, error) {
	tag, err := r.db.Exec(ctx, `
		DELETE FROM sme_git_issue_lead l
		 USING team t
		 WHERE t.id = l.team_id AND lower(t.key) = lower($1) AND l.user_id = $2::uuid`, teamKey, userID)
	if err != nil {
		return false, fmt.Errorf("delete SME Git issue lead: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

const smeSettingsColumns = `enabled, channel, initial_wait_minutes, interval_minutes, rounds, updated_on, updated_by, priorities`

func scanSMESettings(row pgx.Row) (domain.SMEGitIssueSettings, error) {
	var s domain.SMEGitIssueSettings
	var on time.Time
	if err := row.Scan(&s.Enabled, &s.Channel, &s.InitialWaitMinutes, &s.IntervalMinutes, &s.Rounds, &on, &s.UpdatedBy, &s.Priorities); err != nil {
		return s, err
	}
	// Full precision: a client sends it back as expectedUpdatedOn, and the
	// stale-save check compares it with the stored value exactly.
	s.UpdatedOn = on.UTC().Format(time.RFC3339Nano)
	return s, nil
}

func (r *smeGitIssueAlertRepository) GetSettings(ctx context.Context) (domain.SMEGitIssueSettings, error) {
	s, err := scanSMESettings(r.db.QueryRow(ctx, `SELECT `+smeSettingsColumns+` FROM sme_git_issue_setting WHERE id = 1`))
	if errors.Is(err, pgx.ErrNoRows) {
		// The migration inserts the row; a database without it reads the
		// defaults the row would have had.
		return domain.SMEGitIssueSettings{Channel: "log", InitialWaitMinutes: 10, IntervalMinutes: 10, Rounds: 3, Priorities: []string{"P0"}}, nil
	}
	if err != nil {
		return s, fmt.Errorf("read SME Git issue settings: %w", err)
	}
	return s, nil
}

// UpdateSettings writes the settings. With expected set, the row is written
// only while its updated_on is still that instant (one statement, so two
// saves cannot both pass); otherwise it returns the stored row and stale true.
func (r *smeGitIssueAlertRepository) UpdateSettings(ctx context.Context, actor string, in domain.SMEGitIssueSettings, expected *time.Time) (domain.SMEGitIssueSettings, bool, error) {
	s, err := scanSMESettings(r.db.QueryRow(ctx, `
		INSERT INTO sme_git_issue_setting (id, enabled, channel, initial_wait_minutes, interval_minutes, rounds, updated_by, priorities)
		VALUES (1, $1, $2, $3, $4, $5, $6, COALESCE($8::text[], '{P0}'))
		ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, channel = EXCLUDED.channel,
		       initial_wait_minutes = EXCLUDED.initial_wait_minutes, interval_minutes = EXCLUDED.interval_minutes,
		       rounds = EXCLUDED.rounds, updated_by = EXCLUDED.updated_by, updated_on = NOW(),
		       -- No priorities sent (nil) keeps the stored ones.
		       priorities = COALESCE($8::text[], sme_git_issue_setting.priorities)
		 WHERE $7::timestamptz IS NULL OR sme_git_issue_setting.updated_on = $7::timestamptz
		RETURNING `+smeSettingsColumns,
		in.Enabled, in.Channel, in.InitialWaitMinutes, in.IntervalMinutes, in.Rounds, actor, expected, in.Priorities))
	if errors.Is(err, pgx.ErrNoRows) && expected != nil {
		current, gerr := r.GetSettings(ctx)
		if gerr != nil {
			return current, false, gerr
		}
		return current, true, nil
	}
	if err != nil {
		return s, false, fmt.Errorf("update SME Git issue settings: %w", err)
	}
	return s, false, nil
}
