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

package domain

// --- opportunities, invoices, project-opportunity links ---
//
// Sourced from ServiceNow's Salesforce-sync tables (u_sf_opportunity, u_sf_invoice,
// u_sf_link_opportunity), or on Postgres from sf_opportunity, sf_invoice and
// sf_opportunity_link. Read-only: no write path is exposed for any of them.

// Opportunity is a sales opportunity, optionally linked to an account.
// Every field but ID is nilable: ServiceNow can omit any of them entirely for a
// sparsely-populated row.
type Opportunity struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
	// Account is the opportunity's linked account, nil when absent.
	Account            *EntityRef `json:"account"`
	EulaVersion        *string    `json:"eulaVersion"`
	EulaVersionDecimal *string    `json:"eulaVersionDecimal"`
	// Stage is the opportunity's sales stage (e.g. "50 - Closed Won"), nil when absent.
	Stage *string `json:"stage"`
	// SfID is the Salesforce Opportunity Id (sf_opportunity.sf_id), nil when not
	// linked.
	SfID *string `json:"sfId"`
}

// SearchOpportunitiesRequest is the input for searching opportunities.
type SearchOpportunitiesRequest struct {
	Pagination Pagination `json:"pagination"`
	// AccountID filters to opportunities linked to this account. Platform UUID, converted to
	// the backing data source's internal id before dispatch.
	AccountID string `json:"accountId"`
}

// SearchOpportunitiesResponse is the paginated result of an opportunity search.
type SearchOpportunitiesResponse struct {
	Opportunities []Opportunity `json:"opportunities"`
	Total         int           `json:"total"`
	Limit         int           `json:"limit"`
	Offset        int           `json:"offset"`
	HasMore       bool          `json:"hasMore"`
}

// Invoice is a billing invoice, optionally linked to an opportunity.
// Every field but ID is nilable: ServiceNow can omit any of them entirely for a
// sparsely-populated row.
type Invoice struct {
	ID             string  `json:"id"`
	Name           *string `json:"name"`
	InvoicedAmount *string `json:"invoicedAmount"`
	// InvoiceDate is a date-only value (YYYY-MM-DD), matching openapi.yaml's `format: date`.
	InvoiceDate *string `json:"invoiceDate"`
	// InvoicedPaidDate is the date the invoice was paid, nil if unpaid or not tracked.
	InvoicedPaidDate *string `json:"invoicedPaidDate"`
	InvoicedDueDate  *string `json:"invoicedDueDate"`
	// InvoiceOriginalDueDate is the invoice's original due date before any extension
	// (ServiceNow `u_original_invoice_due_date`).
	InvoiceOriginalDueDate *string `json:"invoiceOriginalDueDate"`
	// Opportunity is the invoice's linked opportunity, nil when absent.
	Opportunity *EntityRef `json:"opportunity"`
	// Classification is a short code (e.g. "CL"), nil when not set.
	Classification *string `json:"classification"`
	// SfID is the Salesforce record id for this invoice, nil when not linked.
	SfID *string `json:"sfId"`
}

// SearchInvoicesRequest is the input for searching invoices.
type SearchInvoicesRequest struct {
	Pagination Pagination `json:"pagination"`
	// OpportunityID filters to invoices linked to this opportunity. Platform UUID, converted
	// to the backing data source's internal id before dispatch.
	OpportunityID string `json:"opportunityId"`
}

// SearchInvoicesResponse is the paginated result of an invoice search.
type SearchInvoicesResponse struct {
	Invoices []Invoice `json:"invoices"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
	HasMore  bool      `json:"hasMore"`
}

// ProjectOpportunityLink links a project to an opportunity. A
// project may have more than one linked opportunity -- one row per link. Every field but ID
// is nilable: ServiceNow can omit either reference entirely for a sparsely-populated row.
type ProjectOpportunityLink struct {
	ID          string     `json:"id"`
	Project     *EntityRef `json:"project"`
	Opportunity *EntityRef `json:"opportunity"`
	// SfID is the Salesforce Linked_Opportunity__c Id (sf_opportunity_link.link_sf_id),
	// nil when not linked.
	SfID *string `json:"sfId"`
}

// SearchProjectOpportunityLinksRequest is the input for searching project-opportunity links.
// At least one of ProjectID/OpportunityID should be supplied by
// the caller; an entirely unfiltered search is allowed but returns every link row.
type SearchProjectOpportunityLinksRequest struct {
	Pagination Pagination `json:"pagination"`
	// ProjectID filters to links for this project. Platform UUID, converted to the backing
	// data source's internal id before dispatch.
	ProjectID string `json:"projectId"`
	// OpportunityID filters to links for this opportunity. Platform UUID, converted to the
	// backing data source's internal id before dispatch.
	OpportunityID string `json:"opportunityId"`
}

// SearchProjectOpportunityLinksResponse is the paginated result of a project-opportunity
// link search.
type SearchProjectOpportunityLinksResponse struct {
	Links   []ProjectOpportunityLink `json:"links"`
	Total   int                      `json:"total"`
	Limit   int                      `json:"limit"`
	Offset  int                      `json:"offset"`
	HasMore bool                     `json:"hasMore"`
}
