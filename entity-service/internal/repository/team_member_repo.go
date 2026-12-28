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
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// TeamMemberRepository reads team membership by rank.
//
// Its own file and its own interface rather than another method on
// ScheduleRepository: that one is about the rota - who is on which window -
// and this is about the org chart behind it, which does not change by the day.
// They share the team table and nothing else.
type TeamMemberRepository interface {
	// MembersByTeamKeys returns every membership of the named teams, newest
	// role first is not a thing, so ordered by team then role then email for a
	// stable response.
	//
	// roles filters when non-empty; an empty slice means every role.
	MembersByTeamKeys(ctx context.Context, teamKeys, roles, alertTiers, teamTypes []string) ([]domain.TeamMemberEntry, error)
}

type teamMemberRepository struct{ db *pgxpool.Pool }

func NewTeamMemberRepository(db *pgxpool.Pool) TeamMemberRepository {
	return &teamMemberRepository{db: db}
}

// The join is on team.key rather than team.id because every caller names teams
// the way the rota does - "vega", "cre-leadership" - and has no reason to know
// a uuid. team.key is UNIQUE (migration 000101), so this cannot fan out.
//
// name and email are COALESCEd: both are nullable on "user", and a membership
// whose user row is half filled should still resolve a rung rather than fail
// the whole lookup. An empty email is the caller's problem to notice, not a
// reason to return nothing.
//
// The team type is compared lower-cased on both sides, as the Team Schedule
// itself compares it: the ServiceNow sync can spell an ABT "CRE-ABT", and the
// Case Alerts lead pool asked for "cre-abt", matched no team and called nobody
// below the CRE head. Both sides are lowered here, so a caller that passes the
// types as given still matches.
//
// A responder slot held for another team (migration 0391: alert_tier_team_id,
// a person a rotation moves onto that team, picked on the Case Paging tab) is
// reported under that team, not the person's own: the pager reads the slots of
// the team it pages, and that person is its responder. Those rows come only
// when the caller asks for slots ($3 not empty), so a plain member list (Rota
// Settings) still shows the team's own members only. The person's own team
// does not see the slot at all.
const teamMemberQuery = `
SELECT * FROM (
SELECT t.key, COALESCE(t.type, '') AS type, m.role, COALESCE(CASE WHEN m.alert_tier_team_id IS NULL THEN m.alert_tier END, '') AS tier,
       u.id::text, COALESCE(u.name, ''), COALESCE(u.email, '') AS email
  FROM team_member m
  JOIN team t ON t.id = m.team_id
  JOIN "user" u ON u.id = m.user_id
 WHERE (cardinality($1::text[]) = 0 OR t.key = ANY($1))
   AND (cardinality($2::text[]) = 0 OR m.role = ANY($2))
   AND (cardinality($3::text[]) = 0 OR (m.alert_tier_team_id IS NULL AND m.alert_tier = ANY($3)))
   AND (cardinality($4::text[]) = 0 OR lower(t.type) = ANY(SELECT lower(x) FROM unnest($4::text[]) AS x))
   AND (cardinality($1::text[]) > 0 OR cardinality($4::text[]) > 0)
UNION ALL
SELECT lt.key, COALESCE(lt.type, ''), m.role, m.alert_tier,
       u.id::text, COALESCE(u.name, ''), COALESCE(u.email, '')
  FROM team_member m
  JOIN team lt ON lt.id = m.alert_tier_team_id
  JOIN "user" u ON u.id = m.user_id
 WHERE cardinality($3::text[]) > 0
   AND m.alert_tier = ANY($3)
   AND (cardinality($1::text[]) = 0 OR lt.key = ANY($1))
   AND (cardinality($2::text[]) = 0 OR m.role = ANY($2))
   AND (cardinality($4::text[]) = 0 OR lower(lt.type) = ANY(SELECT lower(x) FROM unnest($4::text[]) AS x))
   AND (cardinality($1::text[]) > 0 OR cardinality($4::text[]) > 0)
) r
 ORDER BY 1, 3, 4, 7`

func (r *teamMemberRepository) MembersByTeamKeys(ctx context.Context, teamKeys, roles, alertTiers, teamTypes []string) ([]domain.TeamMemberEntry, error) {
	// One of the two selectors must be present: an unfiltered read would be
	// every membership in the organisation.
	if len(teamKeys) == 0 && len(teamTypes) == 0 {
		return nil, nil
	}
	if roles == nil {
		roles = []string{}
	}
	if alertTiers == nil {
		alertTiers = []string{}
	}
	if teamTypes == nil {
		teamTypes = []string{}
	}
	rows, err := r.db.Query(ctx, teamMemberQuery, teamKeys, roles, alertTiers, teamTypes)
	if err != nil {
		return nil, fmt.Errorf("query team members: %w", err)
	}
	defer rows.Close()

	var out []domain.TeamMemberEntry
	for rows.Next() {
		var e domain.TeamMemberEntry
		if err := rows.Scan(&e.TeamKey, &e.TeamType, &e.Role, &e.AlertTier, &e.UserID, &e.Name, &e.Email); err != nil {
			return nil, fmt.Errorf("scan team member: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team members: %w", err)
	}
	return out, nil
}
