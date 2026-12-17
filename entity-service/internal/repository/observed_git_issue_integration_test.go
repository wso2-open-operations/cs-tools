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

// QueueObservedGitIssue against a live PostgreSQL: a P0 issue seen on GitHub
// is queued only for a repository an SME team owns, with its case when the
// CSM portal recorded one, keyed by md5 of the issue otherwise. Skipped unless
// ENTITY_TEST_DATABASE_URL is set. It touches only its own fixtures.

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	observedTeamID = "0f000000-0000-4000-8000-0000000005e3"
	observedRepo   = "example-org/observed-git-issue-it"
)

func TestQueueObservedGitIssue(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := WithCallerIdentity(context.Background(), SearchScope{Unrestricted: true, ViewerEmail: "fixture@example.com"})
	var caseID string
	err := pool.QueryRow(ctx, `SELECT id::text FROM work_item WHERE type = 'CASE' LIMIT 1`).Scan(&caseID)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Skip("no case in the database to record against")
	}
	if err != nil {
		t.Fatalf("find a case: %v", err)
	}
	cleanup := func() {
		mustExec(t, pool, `DELETE FROM event_outbox WHERE entity_type = $1 AND lower(snapshot->>'repository') = $2`,
			CaseGitIssueOpenedOutboxEntityType, observedRepo)
		mustExec(t, pool, `DELETE FROM case_github_issue WHERE lower(repository) = $1`, observedRepo)
		mustExec(t, pool, `DELETE FROM sme_git_issue_team WHERE team_id = $1`, observedTeamID)
		mustExec(t, pool, `DELETE FROM team WHERE id = $1`, observedTeamID)
	}
	cleanup()
	t.Cleanup(cleanup)
	mustExec(t, pool, `
		INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', 'Observed IT', 'observed-it', 'sme-observed-it')`, observedTeamID)
	mustExec(t, pool, `
		INSERT INTO sme_git_issue_team (team_id, repository, created_by, updated_by)
		VALUES ($1, 'Example-Org/Observed-Git-Issue-IT', 'fixture', 'fixture')`, observedTeamID)

	repo := NewCaseGitIssueRecordRepository(NewScoped(pool))
	var seen LinkedGitIssue
	event := func(l LinkedGitIssue) (json.RawMessage, error) {
		seen = l
		return json.Marshal(map[string]any{"repository": observedRepo, "issueNumber": 9})
	}

	// Scenario: a repository no SME team owns queues nothing.
	if id, owned, err := repo.QueueObservedGitIssue(ctx, ObservedGitIssue{Repository: "example-org/nobody-owns-it", Number: 9}, event); err != nil || owned || id != 0 {
		t.Fatalf("unowned: id %d, owned %v, %v", id, owned, err)
	}
	// Scenario: an owned repository (any letter case), no case recorded:
	// queued with no case, keyed by md5 of the issue.
	id, owned, err := repo.QueueObservedGitIssue(ctx, ObservedGitIssue{Repository: observedRepo, Number: 9}, event)
	if err != nil || !owned || id == 0 || seen.Record != nil {
		t.Fatalf("case-less: id %d, owned %v, linked %+v, %v", id, owned, seen, err)
	}
	var keyed bool
	if err := pool.QueryRow(ctx, `SELECT entity_id = md5('github-issue:' || $2 || '#9')::uuid FROM event_outbox WHERE id = $1`,
		id, observedRepo).Scan(&keyed); err != nil || !keyed {
		t.Fatalf("case-less key: %v, %v", keyed, err)
	}
	// Scenario: an issue the CSM portal recorded from a case carries the case.
	if _, _, err := repo.Record(ctx, "engineer@example.com", caseID, domain.RecordCaseGitIssueRequest{
		Repository: observedRepo, IssueNumber: 10, IssueURL: "https://github.com/" + observedRepo + "/issues/10", Priority: "P0"}, nil); err != nil {
		t.Fatalf("record: %v", err)
	}
	id, owned, err = repo.QueueObservedGitIssue(ctx, ObservedGitIssue{Repository: observedRepo, Number: 10}, event)
	if err != nil || !owned || seen.Record == nil || seen.Record.CaseID != caseID || seen.Facts.Number == "" {
		t.Fatalf("linked: owned %v, linked %+v, %v", owned, seen, err)
	}
	var key string
	if err := pool.QueryRow(ctx, `SELECT entity_id::text FROM event_outbox WHERE id = $1`, id).Scan(&key); err != nil || key != caseID {
		t.Fatalf("linked key %q, want the case %q: %v", key, caseID, err)
	}
}
