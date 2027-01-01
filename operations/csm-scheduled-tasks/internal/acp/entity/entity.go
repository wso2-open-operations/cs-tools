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

package entity

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// GetAccount calls GET /accounts/{id}. Response is returned as raw JSON;
// typed response structs are deferred to the caller.
func (c *Client) GetAccount(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/accounts/%s", url.PathEscape(id)), nil)
}

// GetProject calls GET /projects/{id}. Used to scope a run to a single
// project (e.g. ACP_TEST_PROJECT_ID) instead of the broad /projects/search
// sweep. Returns the same Project shape as each item in SearchProjects's
// response — csm-integration-service's openapi.yaml references the same
// Project schema for both. Response is returned as raw JSON; typed response
// structs are deferred to the caller.
func (c *Client) GetProject(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/projects/%s", url.PathEscape(id)), nil)
}

// SearchProjects calls POST /projects/search. Response is returned as raw
// JSON; typed response structs are deferred to the caller.
//
// closureStatus/endDateFrom/endDateTo/sortBy/sortOrder are undocumented in
// csm-integration-service's openapi.yaml (which only lists
// pagination/searchQuery) but are confirmed working via direct Postman
// testing against staging — the handler forwards the request body verbatim
// to entity-service, which does honor them. The response body includes
// closureState, endDateClosureState, and endDate even though those fields
// are similarly undocumented — also confirmed via Postman.
//
// If body sets an explicit empty-string searchQuery, expect a 400 — omit
// the field entirely instead (confirmed quirk, same as calling
// entity-service directly: an empty JSON object is accepted, an explicit
// empty searchQuery is not).
func (c *Client) SearchProjects(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/projects/search", body)
}

// SearchAccountContacts calls POST /accounts/{id}/contacts/search. Response
// is returned as raw JSON; typed response structs are deferred to the caller.
// See SearchProjects's doc comment for the empty-searchQuery quirk.
func (c *Client) SearchAccountContacts(ctx context.Context, accountID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/accounts/%s/contacts/search", url.PathEscape(accountID)), body)
}

// SearchProjectContacts calls POST /projects/{id}/contacts/search. Response
// is returned as raw JSON; typed response structs are deferred to the caller.
// See SearchProjects's doc comment for the empty-searchQuery quirk.
func (c *Client) SearchProjectContacts(ctx context.Context, projectID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/contacts/search", url.PathEscape(projectID)), body)
}

// UpdateProject calls PATCH /projects/{id}. This is a
// legacy-data-source-only operation. M2M-only auth (no forwarded
// x-user-id-token) is confirmed sufficient for this call — verified via a
// real write against the dedicated test project
// (00000000-0000-4000-8000-000000000001), not inferred. Response is returned
// as raw JSON; typed response structs are deferred to the caller.
func (c *Client) UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/projects/%s", url.PathEscape(id)), body)
}

// SearchOpportunities calls POST /opportunities/search — Phase 2
// (invoice-based closure). Confirmed read-only, no forwarded end-user
// identity required, so this M2M-only client can call it directly (unlike
// e.g. UpdateProject on the entity-service side; csm-integration-service's
// own CLAUDE.md documents this distinction). Response is returned as raw
// JSON; typed response structs are deferred to the caller.
func (c *Client) SearchOpportunities(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/opportunities/search", body)
}

// GetOpportunity calls GET /opportunities/{id}. Response is returned as raw
// JSON; typed response structs are deferred to the caller.
func (c *Client) GetOpportunity(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/opportunities/%s", url.PathEscape(id)), nil)
}

// SearchInvoices calls POST /invoices/search. Response is returned as raw
// JSON; typed response structs are deferred to the caller.
func (c *Client) SearchInvoices(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/invoices/search", body)
}

// GetInvoice calls GET /invoices/{id}. Response is returned as raw JSON;
// typed response structs are deferred to the caller.
func (c *Client) GetInvoice(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/invoices/%s", url.PathEscape(id)), nil)
}

// SearchACPProjects calls POST /acp/projects/search, one keyset page of the
// open projects with their accounts, opportunities and unpaid invoices.
// Response is returned as raw JSON.
func (c *Client) SearchACPProjects(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/acp/projects/search", body)
}

// ReopenCheck calls POST /acp/reopen-check, one page of entity-service's
// daily ACP reopen check. Response is returned as raw JSON.
func (c *Client) ReopenCheck(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/acp/reopen-check", body)
}

// ProductDiscussionReconcile calls POST /product-work-items/reconcile, one call of
// entity-service's hourly reconciliation of linked product discussions with GitHub.
// Response is returned as raw JSON.
func (c *Client) ProductDiscussionReconcile(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/product-work-items/reconcile", body)
}

// ProductDiscussionWebhookRedeliveries calls POST /product-work-items/webhook-redeliveries
// (no request body): entity-service redelivers the GitHub webhook deliveries that failed.
// Response is returned as raw JSON.
func (c *Client) ProductDiscussionWebhookRedeliveries(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/product-work-items/webhook-redeliveries", nil)
}

// ProductDiscussionSLASnapshots calls POST /product-work-items/sla-snapshots?date=YYYY-MM-DD
// (no request body): entity-service stores that day's SLA snapshot of open product
// discussions. date is a YYYY-MM-DD calendar date. Response is returned as raw JSON.
func (c *Client) ProductDiscussionSLASnapshots(ctx context.Context, date string) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/product-work-items/sla-snapshots?date="+url.QueryEscape(date), nil)
}

// SearchProjectOpportunityLinks calls POST /project-opportunity-links/search.
// No by-id fetch exists for this resource — a project can link to more than
// one opportunity, so the underlying data has no single-record shape.
// Response is returned as raw JSON; typed response structs are deferred to
// the caller.
func (c *Client) SearchProjectOpportunityLinks(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/project-opportunity-links/search", body)
}

// PostSalesforceEvent calls POST /salesforce/events, entity-service's
// existing Salesforce change-event ingest, with a synthetic envelope
// {eventType, entity, referenceId}: the ingest re-fetches the record from the
// Salesforce service and upserts it (with its stale-version guard). The
// answer is 204 with no body.
func (c *Client) PostSalesforceEvent(ctx context.Context, body []byte) error {
	_, err := c.do(ctx, http.MethodPost, "/salesforce/events", body)
	return err
}

// SearchAccounts calls POST /accounts/search. Response is returned as raw
// JSON. ACP uses its lifeCycle filter to learn which accounts are Customers
// when it runs without sales-entity-service reads: the account reads do not
// return the life cycle itself.
func (c *Client) SearchAccounts(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/accounts/search", body)
}
