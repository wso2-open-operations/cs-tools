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
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// GitIssueCaseFacts is what the case.github_issue_opened event says about the case.
type GitIssueCaseFacts struct {
	Number   string
	WSO2ID   string
	Subject  string
	Severity string
}

// CaseGitIssueRecordRepository records the Git issues filed from cases (0312).
type CaseGitIssueRecordRepository interface {
	// GitIssueCaseFacts reads the case; NotFoundError when no case-like work item
	// has the id.
	GitIssueCaseFacts(ctx context.Context, caseID string) (GitIssueCaseFacts, error)
	// Record inserts the issue unless (repository, number) is recorded
	// already, in which case it returns the stored row with Created false.
	Record(ctx context.Context, actor, caseID string, req domain.RecordCaseGitIssueRequest) (domain.CaseGitIssueRecord, error)
}

type caseGitIssueRecordRepository struct{ db *Scoped }

// NewCaseGitIssueRecordRepository constructs the repository. It reads
// work_item and "case", which row-level security protects, so every
// statement runs under the caller's identity through Scoped.
func NewCaseGitIssueRecordRepository(db *Scoped) CaseGitIssueRecordRepository {
	return &caseGitIssueRecordRepository{db: db}
}

func (r *caseGitIssueRecordRepository) GitIssueCaseFacts(ctx context.Context, caseID string) (GitIssueCaseFacts, error) {
	var f GitIssueCaseFacts
	err := r.db.QueryRow(ctx, `
		SELECT wi.number, COALESCE(wi.wso2_id, ''), COALESCE(wi.subject, ''), COALESCE(c.severity::text, '')
		  FROM work_item wi
		  LEFT JOIN "case" c ON c.id = wi.id
		 WHERE wi.id = $1::uuid`, caseID).Scan(&f.Number, &f.WSO2ID, &f.Subject, &f.Severity)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, &apierror.NotFoundError{Msg: "case not found"}
	}
	if err != nil {
		return f, fmt.Errorf("read case for a Git issue record: %w", err)
	}
	return f, nil
}

const caseGitIssueRecordColumns = `id::text, case_id::text, repository, issue_number, issue_url,
	COALESCE(issue_type, ''), COALESCE(priority, ''), COALESCE(product_name, ''), opened_by, opened_on`

func scanCaseGitIssueRecord(row pgx.Row) (domain.CaseGitIssueRecord, error) {
	var g domain.CaseGitIssueRecord
	var on time.Time
	if err := row.Scan(&g.ID, &g.CaseID, &g.Repository, &g.IssueNumber, &g.IssueURL,
		&g.IssueType, &g.Priority, &g.ProductName, &g.OpenedBy, &on); err != nil {
		return g, err
	}
	g.OpenedOn = on.UTC().Format(time.RFC3339)
	return g, nil
}

func gitIssueNullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (r *caseGitIssueRecordRepository) Record(ctx context.Context, actor, caseID string, req domain.RecordCaseGitIssueRequest) (domain.CaseGitIssueRecord, error) {
	g, err := scanCaseGitIssueRecord(r.db.QueryRow(ctx, `
		INSERT INTO case_github_issue
		       (case_id, repository, issue_number, issue_url, issue_type, priority, product_name, opened_by, created_by)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $8)
		ON CONFLICT (lower(repository), issue_number) DO NOTHING
		RETURNING `+caseGitIssueRecordColumns,
		caseID, req.Repository, req.IssueNumber, req.IssueURL,
		gitIssueNullIfEmpty(req.IssueType), gitIssueNullIfEmpty(req.Priority), gitIssueNullIfEmpty(req.ProductName), actor))
	if err == nil {
		g.Created = true
		return g, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return g, fmt.Errorf("record case Git issue: %w", err)
	}
	g, err = scanCaseGitIssueRecord(r.db.QueryRow(ctx, `
		SELECT `+caseGitIssueRecordColumns+`
		  FROM case_github_issue
		 WHERE lower(repository) = lower($1) AND issue_number = $2`, req.Repository, req.IssueNumber))
	if err != nil {
		return g, fmt.Errorf("read recorded case Git issue: %w", err)
	}
	return g, nil
}
