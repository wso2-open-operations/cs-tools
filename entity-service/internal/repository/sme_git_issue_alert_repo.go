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
	// internal user.
	UpsertLead(ctx context.Context, actor, teamKey, userID string, products []string) error
	// DeleteLead removes the lead; false when they were not one.
	DeleteLead(ctx context.Context, teamKey, userID string) (bool, error)
	GetSettings(ctx context.Context) (domain.SMEGitIssueSettings, error)
	// UpdateSettings writes the settings; with expected set, only while the
	// stored updated_on is still that instant, else it returns the stored row
	// and stale true.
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
	return out, nil
}

func (r *smeGitIssueAlertRepository) UpsertLead(ctx context.Context, actor, teamKey, userID string, products []string) error {
	if products == nil {
		products = []string{}
	}
	tag, err := r.db.Exec(ctx, `
		INSERT INTO sme_git_issue_lead (team_id, user_id, products, created_by, updated_by)
		SELECT m.team_id, u.id, $3, $4, $4
		  FROM sme_git_issue_team m
		  JOIN team t ON t.id = m.team_id AND lower(t.key) = lower($1)
		  JOIN "user" u ON u.id = $2::uuid
		 WHERE u.user_type = 'INTERNAL'::user_type_enum AND u.is_active
		ON CONFLICT (team_id, user_id)
		DO UPDATE SET products = EXCLUDED.products, updated_by = EXCLUDED.updated_by, updated_on = NOW()`,
		teamKey, userID, products, actor)
	if err != nil {
		return fmt.Errorf("upsert SME Git issue lead: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return &apierror.NotFoundError{Msg: "no such SME team, or the person is not an active internal user"}
	}
	return nil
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

const smeSettingsColumns = `enabled, channel, initial_wait_minutes, interval_minutes, rounds, updated_on, updated_by`

func scanSMESettings(row pgx.Row) (domain.SMEGitIssueSettings, error) {
	var s domain.SMEGitIssueSettings
	var on time.Time
	if err := row.Scan(&s.Enabled, &s.Channel, &s.InitialWaitMinutes, &s.IntervalMinutes, &s.Rounds, &on, &s.UpdatedBy); err != nil {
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
		return domain.SMEGitIssueSettings{Channel: "log", InitialWaitMinutes: 10, IntervalMinutes: 10, Rounds: 3}, nil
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
		INSERT INTO sme_git_issue_setting (id, enabled, channel, initial_wait_minutes, interval_minutes, rounds, updated_by)
		VALUES (1, $1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, channel = EXCLUDED.channel,
		       initial_wait_minutes = EXCLUDED.initial_wait_minutes, interval_minutes = EXCLUDED.interval_minutes,
		       rounds = EXCLUDED.rounds, updated_by = EXCLUDED.updated_by, updated_on = NOW()
		 WHERE $7::timestamptz IS NULL OR sme_git_issue_setting.updated_on = $7::timestamptz
		RETURNING `+smeSettingsColumns,
		in.Enabled, in.Channel, in.InitialWaitMinutes, in.IntervalMinutes, in.Rounds, actor, expected))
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
