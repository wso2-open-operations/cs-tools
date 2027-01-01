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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// ACPProjectRepository reads the account closure process's bulk view. None of
// its tables is row-level secured: the service admits internal callers only.
type ACPProjectRepository interface {
	// ListOpenProjects returns up to limit projects whose closure state is
	// open and whose id is greater than afterID (all ids when empty), ordered
	// by id, with their accounts, linked opportunities that have an unpaid
	// invoice, and those invoices. It runs at most three statements.
	ListOpenProjects(ctx context.Context, afterID string, limit int) ([]domain.ACPProject, error)
}

type acpProjectRepo struct {
	db *pgxpool.Pool
}

// NewACPProjectRepository constructs an ACPProjectRepository backed by the given pool.
func NewACPProjectRepository(db *pgxpool.Pool) ACPProjectRepository {
	return &acpProjectRepo{db: db}
}

// acpPersonColumns selects a "user" alias as accountSelectColumns does.
func acpPersonColumns(alias string) string {
	return fmt.Sprintf(`%[1]s.id, COALESCE(%[1]s.name, NULLIF(TRIM(CONCAT_WS(' ', %[1]s.first_name, %[1]s.last_name)), '')), %[1]s.email`, alias)
}

var acpProjectsSelect = `SELECT p.id, p.name, p.key, p.sf_id, pt.name, p.start_date, p.end_date,
	` + projectClosureColumns + `, p.suspension_process_overridden,
	a.id, a.name, ` + accountIsPartnerColumn + `, a.primary_partner_sf_id IS NOT NULL, a.life_cycle,
	` + acpPersonColumns("mgr") + `,
	` + acpPersonColumns("ram") + `,
	` + acpPersonColumns("tow") + `
	FROM project p
	LEFT JOIN project_type pt ON pt.id = p.project_type_id
	LEFT JOIN account a ON a.id = p.account_id
	LEFT JOIN "user" mgr ON mgr.id = a.account_manager_id
	LEFT JOIN "user" ram ON ram.id = a.renewal_account_manager_id
	LEFT JOIN "user" tow ON tow.id = a.technical_owner_id
	WHERE p.wso2_closure_state = 'OPEN'`

// acpOpportunitiesQuery keeps each project/opportunity pair once, at its newest
// link, in the order POST /project-opportunity-links/search lists links.
const acpOpportunitiesQuery = `SELECT l.project_id::text, ` + sfOpportunityColumns + `
	FROM (
		SELECT DISTINCT ON (project_id, opportunity_id) project_id, opportunity_id, created_on, id
		FROM sf_opportunity_link
		WHERE project_id = ANY($1::uuid[])
		ORDER BY project_id, opportunity_id, created_on DESC, id
	) l
	JOIN sf_opportunity o ON o.id = l.opportunity_id
	LEFT JOIN account a ON a.id = o.account_id
	WHERE EXISTS (SELECT 1 FROM sf_invoice u WHERE u.opportunity_id = o.id AND u.invoiced_paid_date IS NULL)
	ORDER BY l.project_id, l.created_on DESC, l.id`

// acpInvoicesQuery lists in the order of POST /invoices/search.
const acpInvoicesQuery = sfInvoiceSelect + `
	WHERE i.opportunity_id = ANY($1::uuid[]) AND i.invoiced_paid_date IS NULL
	ORDER BY i.opportunity_id, i.created_on DESC, i.id`

// ListOpenProjects implements ACPProjectRepository.
func (r *acpProjectRepo) ListOpenProjects(ctx context.Context, afterID string, limit int) ([]domain.ACPProject, error) {
	query, args := acpProjectsSelect, []any{limit}
	if afterID != "" {
		query += " AND p.id > $2::uuid"
		args = append(args, afterID)
	}
	rows, err := r.db.Query(ctx, query+" ORDER BY p.id LIMIT $1", args...)
	if err != nil {
		return nil, fmt.Errorf("list open projects: %w", err)
	}
	projects, err := pgx.CollectRows(rows, scanACPProject)
	if err != nil {
		return nil, fmt.Errorf("list open projects: %w", err)
	}
	if len(projects) == 0 {
		return projects, nil
	}
	if err := r.attachOpportunities(ctx, projects); err != nil {
		return nil, err
	}
	return projects, nil
}

func scanACPProject(row pgx.CollectableRow) (domain.ACPProject, error) {
	var p domain.ACPProject
	var name, sfID, typeName, accountID, accountName, lifeCycle *string
	var isPartner, hasPrimaryPartner *bool
	var mgrID, mgrName, mgrEmail, ramID, ramName, ramEmail, towID, towName, towEmail *string
	if err := row.Scan(&p.ID, &name, &p.Key, &sfID, &typeName, &p.StartDate, &p.EndDate,
		&p.ClosureState, &p.EndDateClosureState, &p.InvoiceDueDateClosureState,
		&p.ComplianceViolationClosureState, &p.ComplianceViolationDate, &p.SuspensionProcessState,
		&p.SuspensionProcessOverridden,
		&accountID, &accountName, &isPartner, &hasPrimaryPartner, &lifeCycle,
		&mgrID, &mgrName, &mgrEmail,
		&ramID, &ramName, &ramEmail,
		&towID, &towName, &towEmail,
	); err != nil {
		return domain.ACPProject{}, fmt.Errorf("scan project: %w", err)
	}
	p.Name = stringOrEmpty(name)
	if sfID != nil && *sfID != "" {
		p.SfID = sfID
	}
	if typeName != nil {
		p.SubscriptionType = projectTypeNameToSubscriptionType(*typeName)
	}
	if accountID != nil {
		p.Account = &domain.ACPAccount{
			ID:                    *accountID,
			Name:                  stringOrEmpty(accountName),
			IsPartner:             isPartner,
			HasPrimaryPartner:     hasPrimaryPartner,
			LifeCycle:             lifeCycle,
			AccountManager:        onboardingOwnerRef(mgrID, mgrName, mgrEmail),
			RenewalAccountManager: onboardingOwnerRef(ramID, ramName, ramEmail),
			TechnicalOwner:        onboardingOwnerRef(towID, towName, towEmail),
		}
	}
	p.Opportunities = []domain.ACPOpportunity{}
	return p, nil
}

// prefixedRow scans a leading column ahead of the ones a shared scanner reads.
type prefixedRow struct {
	row   pgx.Row
	first any
}

func (r prefixedRow) Scan(dest ...any) error {
	return r.row.Scan(append([]any{r.first}, dest...)...)
}

// attachOpportunities fills in each project's opportunities and their unpaid
// invoices with one statement each.
func (r *acpProjectRepo) attachOpportunities(ctx context.Context, projects []domain.ACPProject) error {
	index := make(map[string]int, len(projects))
	projectIDs := make([]string, len(projects))
	for i, p := range projects {
		index[p.ID], projectIDs[i] = i, p.ID
	}

	rows, err := r.db.Query(ctx, acpOpportunitiesQuery, projectIDs)
	if err != nil {
		return fmt.Errorf("list project opportunities: %w", err)
	}
	defer rows.Close()
	var opportunityIDs []string
	seen := map[string]bool{}
	for rows.Next() {
		var projectID string
		o, err := scanOpportunity(prefixedRow{row: rows, first: &projectID})
		if err != nil {
			return fmt.Errorf("scan project opportunity: %w", err)
		}
		p := &projects[index[projectID]]
		p.Opportunities = append(p.Opportunities, domain.ACPOpportunity{Opportunity: o, Invoices: []domain.Invoice{}})
		if !seen[o.ID] {
			seen[o.ID] = true
			opportunityIDs = append(opportunityIDs, o.ID)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate project opportunities: %w", err)
	}
	if len(opportunityIDs) == 0 {
		return nil
	}

	invoiceRows, err := r.db.Query(ctx, acpInvoicesQuery, opportunityIDs)
	if err != nil {
		return fmt.Errorf("list unpaid invoices: %w", err)
	}
	invoices, err := pgx.CollectRows(invoiceRows, func(row pgx.CollectableRow) (domain.Invoice, error) {
		return scanInvoice(row)
	})
	if err != nil {
		return fmt.Errorf("list unpaid invoices: %w", err)
	}
	byOpportunity := map[string][]domain.Invoice{}
	for _, i := range invoices {
		byOpportunity[i.Opportunity.ID] = append(byOpportunity[i.Opportunity.ID], i)
	}
	for i := range projects {
		for j := range projects[i].Opportunities {
			o := &projects[i].Opportunities[j]
			if found := byOpportunity[o.ID]; found != nil {
				o.Invoices = found
			}
		}
	}
	return nil
}
