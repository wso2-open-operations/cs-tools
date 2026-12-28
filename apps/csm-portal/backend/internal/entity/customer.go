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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

// CreateCase calls POST /cases on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateCase(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases", body)
}

// SearchCases calls POST /cases/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchCases(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases/search", body)
}

// SearchAnnouncementRegistryCases calls POST /announcements/registry/cases on
// the entity service: every announcement case matching the filters in one
// response (the registry groups the whole set, so paging /cases/search 50 rows
// at a time cost about 100 slow requests). Entity services that predate the
// route answer 404; callers fall back to paging /cases/search.
func (c *CustomerEntityClient) SearchAnnouncementRegistryCases(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/announcements/registry/cases", body)
}

// SearchAnnouncementRegistryRows calls POST /announcements/registry/rows on the
// entity service: the announcement registry already grouped (published request
// batches plus ungrouped cases), ordered and paginated by the database. The
// body is the /cases/search shape (filters plus pagination over the grouped
// rows). Entity services that predate the route answer 404; callers fall back
// to grouping in the BFF.
func (c *CustomerEntityClient) SearchAnnouncementRegistryRows(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/announcements/registry/rows", body)
}

// AggregateCases calls POST /cases/aggregate on the entity service: a
// server-side aggregation of cases by a single field (e.g. account, state),
// capped to the top maxGroups buckets with the remainder folded into
// othersCount. Response is returned as raw JSON; typed response structs are
// deferred.
func (c *CustomerEntityClient) AggregateCases(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases/aggregate", body)
}

// VolumeTrend calls POST /cases/volume-trend on the entity service: a
// day-bucketed case-volume trend (opened vs. closed, one point per day over
// a trailing window), for the Case Summary dashboard's trend chart. Response
// is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) VolumeTrend(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases/volume-trend", body)
}

// SearchFeedback calls POST /cases/feedback/search on the entity service:
// search of case-feedback (satisfaction rating) records across cases,
// filterable by case, accounts, and submission date range. Response is
// returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchFeedback(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases/feedback/search", body)
}

// AggregateFeedback calls POST /cases/feedback/aggregate on the entity
// service: date-bucketed rating aggregation of case-feedback records across
// cases. Response is returned as raw JSON; typed response structs are
// deferred.
func (c *CustomerEntityClient) AggregateFeedback(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases/feedback/aggregate", body)
}

// GetCase calls GET /cases/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetCase(ctx context.Context, caseID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/cases/%s", url.PathEscape(caseID)), nil)
}

// GetProductRepoMapping calls GET /products/github-repo?name= on the entity service.
func (c *CustomerEntityClient) GetProductRepoMapping(ctx context.Context, name string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/products/github-repo?name="+url.QueryEscape(name), nil)
}

// PatchCase calls PATCH /cases/{id} on the entity service to update case state.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PatchCase(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/cases/%s", url.PathEscape(caseID)), body)
}

// CreatePendingVerification calls POST /pending-verifications on the entity
// service to add a case to the Pending Verification list.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreatePendingVerification(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/pending-verifications", body)
}

// CreateCaseComment calls POST /cases/{id}/comments on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateCaseComment(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/comments", url.PathEscape(caseID)), body)
}

// SearchCaseComments calls POST /cases/{id}/comments/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchCaseComments(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/comments/search", url.PathEscape(caseID)), body)
}

// SearchCaseEscalations calls GET /cases/{id}/escalations on the entity service to fetch
// a case's escalation history. Response is returned as raw JSON; typed response structs
// are deferred.
func (c *CustomerEntityClient) SearchCaseEscalations(ctx context.Context, caseID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/cases/%s/escalations", url.PathEscape(caseID)), nil)
}

// CreateCaseEscalation calls POST /cases/{id}/escalations on the entity service to
// escalate or de-escalate a case. The body is forwarded verbatim. Response is returned
// as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateCaseEscalation(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/escalations", url.PathEscape(caseID)), body)
}

// SearchEscalations calls POST /escalations/search on the entity service --
// unlike SearchCaseEscalations above (one case's own history), this is the
// cross-case search, filtered by an explicit list of case ids. The body is
// forwarded verbatim and the response is returned as raw JSON.
func (c *CustomerEntityClient) SearchEscalations(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/escalations/search", body)
}

// GetTeamMembers calls GET /teams/{id}/members on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetTeamMembers(ctx context.Context, teamID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/teams/%s/members", url.PathEscape(teamID)), nil)
}

// SearchTeams calls POST /teams/search on the entity service, which lists the
// `team` table. The body is forwarded verbatim and the response is returned as
// raw JSON.
func (c *CustomerEntityClient) SearchTeams(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/teams/search", body)
}

// GetTeam calls GET /teams/{id} on the entity service -- the team's own
// id/name/type plus its configured Chat webhook URL. Response is returned
// as raw JSON.
func (c *CustomerEntityClient) GetTeam(ctx context.Context, teamID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/teams/%s", url.PathEscape(teamID)), nil)
}

// UpdateTeam calls PATCH /teams/{id} on the entity service. The body is
// forwarded verbatim and the response is returned as raw JSON.
func (c *CustomerEntityClient) UpdateTeam(ctx context.Context, teamID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/teams/%s", url.PathEscape(teamID)), body)
}

// AssignTeamLead calls POST /teams/{id}/lead on the entity service. The body
// is forwarded verbatim; entity service returns 204 No Content on success, so
// the []byte result is always empty -- callers care only about the error.
func (c *CustomerEntityClient) AssignTeamLead(ctx context.Context, teamID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/teams/%s/lead", url.PathEscape(teamID)), body)
}

// SearchCaseActivities calls POST /cases/{id}/activities/search on the entity service.
// The path-scoped body is forwarded verbatim and the response is returned as raw JSON;
// typed response structs are deferred.
func (c *CustomerEntityClient) SearchCaseActivities(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases/"+url.PathEscape(caseID)+"/activities/search", body)
}

// SearchTasks calls POST /tasks/search on the entity service (standalone task
// search, not scoped to a parent case). Response is returned as raw JSON;
// typed response structs are deferred.
func (c *CustomerEntityClient) SearchTasks(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/tasks/search", body)
}

// GetUserMe calls GET /users/me on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetUserMe(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/users/me", nil)
}

// PatchUserMe calls PATCH /users/me on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) PatchUserMe(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/users/me", body)
}

// ListSavedFilterViews calls GET /users/me/saved-filter-views on the entity service.
func (c *CustomerEntityClient) ListSavedFilterViews(ctx context.Context, listKey string) ([]byte, error) {
	q := url.Values{}
	q.Set("listKey", listKey)
	return c.do(ctx, http.MethodGet, "/users/me/saved-filter-views?"+q.Encode(), nil)
}

// SaveSavedFilterView calls PATCH /users/me/saved-filter-views on the entity service.
func (c *CustomerEntityClient) SaveSavedFilterView(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/users/me/saved-filter-views", body)
}

// DeleteSavedFilterView calls DELETE /users/me/saved-filter-views on the entity service.
func (c *CustomerEntityClient) DeleteSavedFilterView(ctx context.Context, listKey, name string) ([]byte, error) {
	q := url.Values{}
	q.Set("listKey", listKey)
	q.Set("name", name)
	return c.do(ctx, http.MethodDelete, "/users/me/saved-filter-views?"+q.Encode(), nil)
}

// ReorderSavedFilterView calls POST /users/me/saved-filter-views/reorder on the entity service.
func (c *CustomerEntityClient) ReorderSavedFilterView(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/users/me/saved-filter-views/reorder", body)
}

// SearchUsers calls POST /users/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchUsers(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/users/search", body)
}

// CreateUser calls POST /users on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateUser(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/users", body)
}

// GetProjectContact calls GET /projects/{id}/contacts/{contactId} on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetProjectContact(ctx context.Context, projectID, contactID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/contacts/%s",
		url.PathEscape(projectID), url.PathEscape(contactID)), nil)
}

// ResendProjectContactInvitation calls
// POST /projects/{id}/contacts/{email}/resend-invitation on the entity
// service, sending a fresh invitation email to a project contact. No
// request body; entity service returns 204 No Content on success, so the
// []byte result is always empty -- callers care only about the error.
func (c *CustomerEntityClient) ResendProjectContactInvitation(ctx context.Context, projectID, email string) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/contacts/%s/resend-invitation",
		url.PathEscape(projectID), url.PathEscape(email)), nil)
}

// GetUser calls GET /users/{id} on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetUser(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/users/%s", url.PathEscape(id)), nil)
}

// UpdateUser calls PATCH /users/{id} on the entity service -- the
// admin-targeted counterpart to PatchUserMe, for updating someone else's
// profile by id. The body is forwarded verbatim and the response is
// returned as raw JSON.
func (c *CustomerEntityClient) UpdateUser(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/users/%s", url.PathEscape(id)), body)
}

// GetAccount calls GET /accounts/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetAccount(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/accounts/%s", url.PathEscape(id)), nil)
}

// SearchAccounts calls POST /accounts/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchAccounts(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/accounts/search", body)
}

// SearchAccountContacts calls POST /accounts/{id}/contacts/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchAccountContacts(ctx context.Context, accountID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/accounts/%s/contacts/search", url.PathEscape(accountID)), body)
}

// UpdateAccountTeams calls PATCH /accounts/{id} on the entity service to update an
// account's CRE team and/or SRE team assignment, or its AI tool setting.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) UpdateAccountTeams(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/accounts/%s", url.PathEscape(id)), body)
}

// GetProject calls GET /projects/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetProject(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/projects/%s", url.PathEscape(id)), nil)
}

// GetProjectSLAReport calls GET /projects/{id}/slas/report on the entity service.
// from and to are YYYY-MM-DD dates; the response is returned as raw JSON.
func (c *CustomerEntityClient) GetProjectSLAReport(ctx context.Context, id, from, to string) ([]byte, error) {
	q := url.Values{}
	q.Set("from", from)
	q.Set("to", to)
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/slas/report?%s", url.PathEscape(id), q.Encode()), nil)
}

// GetProjectMetadata calls GET /projects/{id}/metadata on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetProjectMetadata(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/metadata", url.PathEscape(id)), nil)
}

// SearchProjects calls POST /projects/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchProjects(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/projects/search", body)
}

// AggregateProjects calls POST /projects/aggregate on the entity service:
// project counts per onboarding owner, onboarding status or region.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) AggregateProjects(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/projects/aggregate", body)
}

// SearchProjectContacts calls POST /projects/{id}/contacts/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchProjectContacts(ctx context.Context, projectID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/contacts/search", url.PathEscape(projectID)), body)
}

// UpdateProject calls PATCH /projects/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/projects/%s", url.PathEscape(id)), body)
}

// SearchProducts calls POST /products/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchProducts(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/products/search", body)
}

// SearchProductVersions calls POST /products/{id}/versions/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchProductVersions(ctx context.Context, productID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/products/%s/versions/search", url.PathEscape(productID)), body)
}

// SearchIncidents calls POST /incidents/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchIncidents(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/incidents/search", body)
}

// AggregateIncidents calls POST /incidents/aggregate on the entity service: a
// server-side aggregation of incidents by a single field (e.g. state,
// assignmentGroup, businessService), capped to the top maxGroups buckets
// with the remainder folded into othersCount. Response is returned as raw
// JSON; typed response structs are deferred.
func (c *CustomerEntityClient) AggregateIncidents(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/incidents/aggregate", body)
}

// CreateIncident calls POST /incidents on the entity service to create a new incident.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateIncident(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/incidents", body)
}

// GetIncident calls GET /incidents/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetIncident(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/incidents/%s", url.PathEscape(id)), nil)
}

// PatchIncident calls PATCH /incidents/{id} on the entity service to partially update an incident.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PatchIncident(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/incidents/%s", url.PathEscape(id)), body)
}

// SearchIncidentActivities calls POST /incidents/{id}/activities/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchIncidentActivities(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/incidents/%s/activities/search", url.PathEscape(id)), body)
}

// ListSpecialistHandoffTeams calls GET /specialist-handoff-teams on the entity service:
// the Special Ops teams the incident handoff dialog offers for serviceID (every team when
// empty). Raw JSON.
func (c *CustomerEntityClient) ListSpecialistHandoffTeams(ctx context.Context, serviceID string) ([]byte, error) {
	path := "/specialist-handoff-teams"
	if serviceID != "" {
		path += "?" + url.Values{"serviceId": {serviceID}}.Encode()
	}
	return c.do(ctx, http.MethodGet, path, nil)
}

// GetIncidentCreateDefaults calls GET /incidents/create-defaults on the entity
// service: the default service and its support group. Raw JSON.
func (c *CustomerEntityClient) GetIncidentCreateDefaults(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/incidents/create-defaults", nil)
}

// HandOffIncidentToSpecialist calls POST /incidents/{id}/specialist-handoffs on the entity
// service: hands the incident off to its specialist group in one atomic call. Response is
// returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) HandOffIncidentToSpecialist(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/incidents/%s/specialist-handoffs", url.PathEscape(id)), body)
}

// SearchProblems calls POST /problems/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchProblems(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/problems/search", body)
}

// AggregateProblems calls POST /problems/aggregate on the entity service: a
// server-side aggregation of problems by a single field (e.g. state,
// assignmentGroup), capped to the top maxGroups buckets with the remainder
// folded into othersCount. Response is returned as raw JSON; typed response
// structs are deferred.
func (c *CustomerEntityClient) AggregateProblems(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/problems/aggregate", body)
}

// CreateProblem calls POST /problems on the entity service to create a new problem.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateProblem(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/problems", body)
}

// GetProblem calls GET /problems/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetProblem(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/problems/%s", url.PathEscape(id)), nil)
}

// UpdateProblem calls PATCH /problems/{id} on the entity service to partially update a problem.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) UpdateProblem(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/problems/%s", url.PathEscape(id)), body)
}

// SearchIncidentTasks calls POST /incident-tasks/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchIncidentTasks(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/incident-tasks/search", body)
}

// AggregateIncidentTasks calls POST /incident-tasks/aggregate on the entity
// service: a server-side aggregation of incident tasks by a single field
// (e.g. state, assignmentGroup), capped to the top maxGroups buckets with
// the remainder folded into othersCount. Response is returned as raw JSON;
// typed response structs are deferred.
func (c *CustomerEntityClient) AggregateIncidentTasks(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/incident-tasks/aggregate", body)
}

// GetIncidentTask calls GET /incident-tasks/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetIncidentTask(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/incident-tasks/%s", url.PathEscape(id)), nil)
}

// UpdateIncidentTask calls PATCH /incident-tasks/{id} on the entity service
// to change a task's state and/or close notes.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) UpdateIncidentTask(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/incident-tasks/%s", url.PathEscape(id)), body)
}

// CreateAccount calls POST /accounts on the entity service to create an account with no Salesforce record.
func (c *CustomerEntityClient) CreateAccount(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/accounts", body)
}

// CreateAccountProject calls POST /accounts/{id}/projects on the entity service to create an
// Internal App Support project under an account made by CreateAccount.
func (c *CustomerEntityClient) CreateAccountProject(ctx context.Context, accountID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/accounts/%s/projects", url.PathEscape(accountID)), body)
}

// InviteProjectContact calls POST /projects/{id}/internal-contacts on the entity service,
// which adds a person to an internal project only.
func (c *CustomerEntityClient) InviteProjectContact(ctx context.Context, projectID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/internal-contacts", url.PathEscape(projectID)), body)
}

// ProjectIsInternal reports whether the project's account is internal (no Salesforce
// record): it reads the project for its account id, then the account's isInternal flag.
func (c *CustomerEntityClient) ProjectIsInternal(ctx context.Context, projectID string) (bool, error) {
	raw, err := c.GetProject(ctx, projectID)
	if err != nil {
		return false, err
	}
	var project struct {
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	if err := json.Unmarshal(raw, &project); err != nil {
		return false, fmt.Errorf("decode project: %w", err)
	}
	if project.Account.ID == "" {
		return false, nil
	}
	raw, err = c.GetAccount(ctx, project.Account.ID)
	if err != nil {
		return false, err
	}
	var account struct {
		IsInternal bool `json:"isInternal"`
	}
	if err := json.Unmarshal(raw, &account); err != nil {
		return false, fmt.Errorf("decode account: %w", err)
	}
	return account.IsInternal, nil
}

// RemoveProjectContact calls POST /projects/{id}/internal-contacts/remove on the entity service,
// which deactivates the person. The email goes in the body so it stays out of URLs
// and access logs. Returns 204 No Content on success.
func (c *CustomerEntityClient) RemoveProjectContact(ctx context.Context, projectID, email string) error {
	body, err := json.Marshal(map[string]string{"email": email})
	if err != nil {
		return fmt.Errorf("encode remove contact request: %w", err)
	}
	_, err = c.do(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/internal-contacts/remove", url.PathEscape(projectID)), body)
	return err
}

// UpdateProjectContactRoles calls POST /projects/{id}/internal-contacts/roles on the entity
// service, which replaces the roles of a contact of an internal project in its own database
// only. The email goes in the body so it stays out of URLs and access logs. The returned
// membership is not needed here.
func (c *CustomerEntityClient) UpdateProjectContactRoles(ctx context.Context, projectID, email string, roles []string) error {
	body, err := json.Marshal(map[string]any{"email": email, "roles": roles})
	if err != nil {
		return fmt.Errorf("encode update contact roles request: %w", err)
	}
	_, err = c.do(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/internal-contacts/roles", url.PathEscape(projectID)), body)
	return err
}

// PostDeployment calls POST /deployments on the entity service to create a new deployment.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PostDeployment(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/deployments", body)
}

// PatchDeployment calls PATCH /deployments/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PatchDeployment(ctx context.Context, deploymentID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/deployments/%s", url.PathEscape(deploymentID)), body)
}

// SetDeploymentAirGapped calls PUT /deployments/{id}/air-gapped on the entity service.
// The route is internal-only there; a 404 means an unknown deployment.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SetDeploymentAirGapped(ctx context.Context, deploymentID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/deployments/%s/air-gapped", url.PathEscape(deploymentID)), body)
}

// SearchDeployments calls POST /deployments/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchDeployments(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/deployments/search", body)
}

// SearchDeployedProducts calls POST /deployed-products/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchDeployedProducts(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/deployed-products/search", body)
}

// SearchProjectsByProductVersion calls POST /deployed-products/projects/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchProjectsByProductVersion(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/deployed-products/projects/search", body)
}

// PostDeployedProduct calls POST /deployed-products on the entity service to create a new deployed product.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PostDeployedProduct(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/deployed-products", body)
}

// PatchDeployedProduct calls PATCH /deployed-products/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PatchDeployedProduct(ctx context.Context, deployedProductID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/deployed-products/%s", url.PathEscape(deployedProductID)), body)
}

// SearchDeployedProductMetrics calls POST /deployed-products/{id}/metrics/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchDeployedProductMetrics(ctx context.Context, deployedProductID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/deployed-products/%s/metrics/search", url.PathEscape(deployedProductID)), body)
}

// SearchDeployedProductUsageCounts calls POST /deployed-products/{id}/metrics/usage-counts/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchDeployedProductUsageCounts(ctx context.Context, deployedProductID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/deployed-products/%s/metrics/usage-counts/search", url.PathEscape(deployedProductID)), body)
}

// SearchInstances calls POST /instances/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchInstances(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/instances/search", body)
}

// SearchInstanceMetrics calls POST /instances/metrics/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchInstanceMetrics(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/instances/metrics/search", body)
}

// SearchInstanceMetricsStats calls POST /instances/metrics/stats/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchInstanceMetricsStats(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/instances/metrics/stats/search", body)
}

// SearchInstanceUsage calls POST /instances/usages/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchInstanceUsage(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/instances/usages/search", body)
}

// SearchInstanceUsageStats calls POST /instances/usages/stats/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchInstanceUsageStats(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/instances/usages/stats/search", body)
}

// SearchChangeRequests calls POST /change-requests/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchChangeRequests(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/change-requests/search", body)
}

// AggregateChangeRequests calls POST /change-requests/aggregate on the entity
// service: a server-side aggregation of change requests by a single field
// (e.g. state, assignmentGroup), capped to the top maxGroups buckets with
// the remainder folded into othersCount. Response is returned as raw JSON;
// typed response structs are deferred.
func (c *CustomerEntityClient) AggregateChangeRequests(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/change-requests/aggregate", body)
}

// GetChangeRequest calls GET /change-requests/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetChangeRequest(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/change-requests/%s", url.PathEscape(id)), nil)
}

// PatchChangeRequest calls PATCH /change-requests/{id} on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) PatchChangeRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/change-requests/%s", url.PathEscape(id)), body)
}

// GetChangeRequestLinkOptions calls POST /change-requests/link-options on the
// entity service: the project's deployments, the deployment products that
// follow from the deployments chosen so far, and the project's registered
// customer contacts (the read-only Customer Group).
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetChangeRequestLinkOptions(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/change-requests/link-options", body)
}

// GetChangeRequestApprovals calls GET /change-requests/{id}/approvals on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetChangeRequestApprovals(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/change-requests/%s/approvals", url.PathEscape(id)), nil)
}

// DecideChangeRequestApproval calls POST /change-requests/{id}/approvals/decision on the
// entity service to submit the caller's decision on their own pending approval.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) DecideChangeRequestApproval(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/change-requests/%s/approvals/decision", url.PathEscape(id)), body)
}

// SearchTimeCards calls POST /time-cards/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchTimeCards(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/time-cards/search", body)
}

// AggregateTimeCards calls POST /time-cards/aggregate on the entity service:
// the cards POST /time-cards/search matches, counted and their logged minutes
// summed per state, user, project or day. Response is returned as raw JSON.
func (c *CustomerEntityClient) AggregateTimeCards(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/time-cards/aggregate", body)
}

// CreateTimeCard calls POST /time-cards on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) CreateTimeCard(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/time-cards", body)
}

// UpdateTimeCard calls PATCH /time-cards/{id} on the entity service. The body may
// carry editable fields, or a state transition ({"state":"approved"} or
// {"state":"rejected","leadComment":"..."}). Response is returned as raw JSON.
func (c *CustomerEntityClient) UpdateTimeCard(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/time-cards/%s", url.PathEscape(id)), body)
}

// DeleteTimeCard calls DELETE /time-cards/{id} on the entity service.
func (c *CustomerEntityClient) DeleteTimeCard(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/time-cards/%s", url.PathEscape(id)), nil)
}

// SearchCaseAttachments calls POST /attachments/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchCaseAttachments(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/attachments/search", body)
}

// SearchCatalogs calls POST /catalogs/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchCatalogs(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/catalogs/search", body)
}

// GetCatalogItemVariables calls GET /catalogs/{catalogId}/items/{catalogItemId}/variables
// on the entity service. Response is returned as raw JSON.
func (c *CustomerEntityClient) GetCatalogItemVariables(ctx context.Context, catalogID, catalogItemID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/catalogs/%s/items/%s/variables", url.PathEscape(catalogID), url.PathEscape(catalogItemID)), nil)
}

// SearchProductVulnerabilities calls POST /products/vulnerabilities/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchProductVulnerabilities(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/products/vulnerabilities/search", body)
}

// GetProductVulnerability calls GET /products/vulnerabilities/{id} on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetProductVulnerability(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/products/vulnerabilities/%s", url.PathEscape(id)), nil)
}

// GetVulnerabilityMeta calls GET /products/vulnerabilities/meta on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetVulnerabilityMeta(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/products/vulnerabilities/meta", nil)
}

// CreateCallRequest calls POST /call-requests on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) CreateCallRequest(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/call-requests", body)
}

// SearchCallRequests calls POST /call-requests/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchCallRequests(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/call-requests/search", body)
}

// SearchAllCallRequests calls POST /call-requests/search-all on the entity service
// (standalone call request search, not scoped to a parent case). Response is
// returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchAllCallRequests(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/call-requests/search-all", body)
}

// PatchCallRequest calls PATCH /call-requests/{id} on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) PatchCallRequest(ctx context.Context, callRequestID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/call-requests/%s", url.PathEscape(callRequestID)), body)
}

// CreateChangeRequest calls POST /change-requests on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) CreateChangeRequest(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/change-requests", body)
}

// SearchITServices calls POST /services/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchITServices(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/services/search", body)
}

// SearchServiceOfferings calls POST /service-offerings/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchServiceOfferings(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/service-offerings/search", body)
}

// SearchGroups calls POST /groups/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchGroups(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/groups/search", body)
}

// GetGroup calls GET /groups/{id} on the entity service: one group (name,
// description, email, manager) and its active members, opened from a change
// request approval stage's assignment group. Internal callers only, enforced by
// entity-service. Response is returned as raw JSON.
func (c *CustomerEntityClient) GetGroup(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/groups/%s", url.PathEscape(id)), nil)
}

// GetMTTRReport calls GET /reports/mttr on the entity service: MTTR by
// severity band over a trailing window: months ("1", "3", "6" or "12") or
// days ("7"), exactly one of them set; creTeamIDs (CRE "group" ids), when non-empty, restricts to those teams.
// Internal callers only, enforced by entity-service. Response is returned as
// raw JSON.
func (c *CustomerEntityClient) GetMTTRReport(ctx context.Context, months, days string, creTeamIDs []string) ([]byte, error) {
	q := url.Values{}
	if months != "" {
		q.Set("months", months)
	}
	if days != "" {
		q.Set("days", days)
	}
	for _, id := range creTeamIDs {
		q.Add("creTeamId", id)
	}
	return c.do(ctx, http.MethodGet, "/reports/mttr?"+q.Encode(), nil)
}

// GetScheduleCatalogue calls GET /team-schedule/catalogue on the entity service.
// The Team Schedule zones, windows and absence kinds, in one payload: a client
// needs all three to draw a single day. Response is returned as raw JSON.
func (c *CustomerEntityClient) GetScheduleCatalogue(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/catalogue", nil)
}

// SearchScheduleAssignments calls POST /team-schedule/assignments/search on the
// entity service. Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchScheduleAssignments(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/assignments/search", body)
}

// SearchScheduleAbsences calls POST /team-schedule/absences/search on the entity
// service. Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchScheduleAbsences(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/absences/search", body)
}

// SearchScheduleEngagementAllocations calls
// POST /team-schedule/engagement-allocations/search on the entity service: the
// confirmed customer engagement allocations of the given users over a date
// window. Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchScheduleEngagementAllocations(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/engagement-allocations/search", body)
}

// SearchSchedulePublicHolidays calls POST /team-schedule/public-holidays/search
// on the entity service: the given users' public holidays over a date window.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchSchedulePublicHolidays(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/public-holidays/search", body)
}

// ListPublicHolidays calls GET /team-schedule/public-holidays on the entity
// service: the stored days in a window (of one country when country is not
// empty), with their source, the countries in use and whether the caller may
// edit. Response is returned as raw JSON.
func (c *CustomerEntityClient) ListPublicHolidays(ctx context.Context, from, to, country string) ([]byte, error) {
	q := url.Values{"from": {from}, "to": {to}}
	if country != "" {
		q.Set("country", country)
	}
	return c.do(ctx, http.MethodGet, "/team-schedule/public-holidays?"+q.Encode(), nil)
}

// AddPublicHolidays calls POST /team-schedule/public-holidays: one country's
// days stored as manual rows. Response is returned as raw JSON.
func (c *CustomerEntityClient) AddPublicHolidays(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/public-holidays", body)
}

// DeletePublicHoliday calls DELETE /team-schedule/public-holidays/{country}/{date},
// both segments path-escaped (a country holds a space). kind, when not empty,
// goes as ?kind=: only a day still stored as that kind is removed.
func (c *CustomerEntityClient) DeletePublicHoliday(ctx context.Context, country, date, kind string) ([]byte, error) {
	path := "/team-schedule/public-holidays/" + url.PathEscape(country) + "/" + url.PathEscape(date)
	if kind != "" {
		path += "?" + url.Values{"kind": {kind}}.Encode()
	}
	return c.do(ctx, http.MethodDelete, path, nil)
}

// SearchHolidayAvailability calls POST /team-schedule/holiday-availability/search
// on the entity service: each CRE team's availability on each public holiday
// in a window. Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchHolidayAvailability(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/holiday-availability/search", body)
}

// ConfirmHolidayAvailability calls
// PUT /team-schedule/holiday-availability/{teamKey}/{date}/confirmation.
func (c *CustomerEntityClient) ConfirmHolidayAvailability(ctx context.Context, teamKey, date string) ([]byte, error) {
	return c.do(ctx, http.MethodPut, holidayConfirmationPath(teamKey, date), nil)
}

// WithdrawHolidayAvailability calls
// DELETE /team-schedule/holiday-availability/{teamKey}/{date}/confirmation.
func (c *CustomerEntityClient) WithdrawHolidayAvailability(ctx context.Context, teamKey, date string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, holidayConfirmationPath(teamKey, date), nil)
}

// holidayConfirmationPath returns the entity-service path of a team's holiday
// availability confirmation for one day, with both segments path-escaped.
func holidayConfirmationPath(teamKey, date string) string {
	return "/team-schedule/holiday-availability/" + url.PathEscape(teamKey) + "/" + url.PathEscape(date) + "/confirmation"
}

// DismissScheduleEngagementAllocation calls
// POST /team-schedule/engagement-allocations/dismiss on the entity service:
// take a synced allocation off a person's roster for some days, or put them
// back. Response is returned as raw JSON.
func (c *CustomerEntityClient) DismissScheduleEngagementAllocation(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/engagement-allocations/dismiss", body)
}

// GetScheduleOnDuty calls GET /team-schedule/on-duty on the entity service, passing
// the optional `at` instant through unchanged. Response is raw JSON.
func (c *CustomerEntityClient) GetScheduleOnDuty(ctx context.Context, at string) ([]byte, error) {
	path := "/team-schedule/on-duty"
	if at != "" {
		path += "?at=" + url.QueryEscape(at)
	}
	return c.do(ctx, http.MethodGet, path, nil)
}

// SearchConfigurationItems calls POST /configuration-items/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchConfigurationItems(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/configuration-items/search", body)
}

// CreateCaseGithubIssue calls POST /cases/{id}/github-issues on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) CreateCaseGithubIssue(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/github-issues", url.PathEscape(caseID)), body)
}

// CreateCaseProductWorkItem calls POST /cases/{id}/product-work-items on the
// entity service (registered there only when its GIT_INTERNALS_ENABLED is on).
// It files the case's GitHub issue and registers the internal work item.
// Response is returned as raw JSON; the 201 and the 200 replay both succeed.
func (c *CustomerEntityClient) CreateCaseProductWorkItem(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/product-work-items", url.PathEscape(caseID)), body)
}

// ListCaseProductWorkItems calls GET /cases/{id}/product-work-items on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) ListCaseProductWorkItems(ctx context.Context, caseID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/cases/%s/product-work-items", url.PathEscape(caseID)), nil)
}

// GetProductWorkItem calls GET /product-work-items/{id} on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetProductWorkItem(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/product-work-items/%s", url.PathEscape(id)), nil)
}

// GetProductWorkItemContent calls GET /product-work-items/{id}/content on the
// entity service: the GitHub issue body and conversation, read live from GitHub.
// Response is returned as raw JSON; a non-2xx status is an *apierror.Error that
// carries the upstream Retry-After header when there was one.
func (c *CustomerEntityClient) GetProductWorkItemContent(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/product-work-items/%s/content", url.PathEscape(id)), nil)
}

// StreamedAsset is a streamed upstream response body. The caller must close Body.
type StreamedAsset struct {
	Body          io.ReadCloser
	ContentType   string
	ContentLength int64  // -1 if unknown
	Filename      string // from the upstream Content-Disposition filename; may be ""
}

// GetProductWorkItemGitHubAsset calls GET /product-work-items/{id}/github-assets
// on the entity service and returns the body unread. It uses the client without
// a Timeout, so the caller's context deadline bounds the call and the copy. On a
// non-2xx status it returns an *apierror.Error. assetURL is never logged here.
func (c *CustomerEntityClient) GetProductWorkItemGitHubAsset(ctx context.Context, id, assetURL string) (StreamedAsset, error) {
	path := fmt.Sprintf("/product-work-items/%s/github-assets", url.PathEscape(id)) + "?" + url.Values{"url": {assetURL}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return StreamedAsset{}, fmt.Errorf("entity: build github asset request: %w", err)
	}
	if token := UserIDTokenFromContext(ctx); token != "" {
		req.Header.Set("x-user-id-token", token)
	}
	if cid := correlationIDFromContext(ctx); cid != "" {
		req.Header.Set("X-CSM-Correlation-ID", cid)
	}

	resp, err := c.streamHTTP.Do(req)
	if err != nil {
		// The error text of a *url.Error embeds the request URL, which carries the
		// asset URL; report only the cause.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return StreamedAsset{}, fmt.Errorf("entity: GET product work item github asset: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		excerpt, _ := io.ReadAll(io.LimitReader(resp.Body, maxEntityErrBody))
		_ = resp.Body.Close()
		return StreamedAsset{}, &apierror.Error{StatusCode: resp.StatusCode, Body: string(excerpt)}
	}

	asset := StreamedAsset{
		Body:          resp.Body,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentLength: resp.ContentLength,
	}
	if _, params, perr := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); perr == nil {
		asset.Filename = params["filename"]
	}
	return asset, nil
}

// SearchProductWorkItems calls POST /product-work-items/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchProductWorkItems(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/product-work-items/search", body)
}

// GetProductDiscussionDashboard calls GET /product-work-items/dashboard on the
// entity service (registered there only when its GIT_INTERNALS_ENABLED is on).
// query holds the already-validated-by-name parameters (from, to, bucket,
// products); a nil or empty one sends none. Response is returned as raw JSON.
func (c *CustomerEntityClient) GetProductDiscussionDashboard(ctx context.Context, query url.Values) ([]byte, error) {
	path := "/product-work-items/dashboard"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return c.do(ctx, http.MethodGet, path, nil)
}

// LinkCaseProductWorkItem calls POST /cases/{id}/product-work-items/links on the
// entity service. It returns the upstream success status (201 when a link was
// created, 200 when the case was already linked) with the raw JSON body.
func (c *CustomerEntityClient) LinkCaseProductWorkItem(ctx context.Context, caseID string, body []byte) (int, []byte, error) {
	return c.doStatus(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/product-work-items/links", url.PathEscape(caseID)), body, "")
}

// UnlinkCaseProductWorkItem calls DELETE /cases/{id}/product-work-items/{workItemId}/link
// on the entity service. The success response (204) has no body.
func (c *CustomerEntityClient) UnlinkCaseProductWorkItem(ctx context.Context, caseID, workItemID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/cases/%s/product-work-items/%s/link", url.PathEscape(caseID), url.PathEscape(workItemID)), nil)
}

// postProductWorkItemAction posts a write-back action to the entity service and
// returns its success status (202 for a new command, 200 for an Idempotency-Key
// replay) with the raw JSON body. idempotencyKey is sent as the Idempotency-Key
// header when non-empty.
func (c *CustomerEntityClient) postProductWorkItemAction(ctx context.Context, path string, body []byte, idempotencyKey string) (int, []byte, error) {
	return c.doStatus(ctx, http.MethodPost, path, body, idempotencyKey)
}

// CommentProductWorkItem calls POST /product-work-items/{id}/comments on the
// entity service (registered there only when its GIT_INTERNALS_ENABLED is on).
func (c *CustomerEntityClient) CommentProductWorkItem(ctx context.Context, id string, body []byte, idempotencyKey string) (int, []byte, error) {
	return c.postProductWorkItemAction(ctx, fmt.Sprintf("/product-work-items/%s/comments", url.PathEscape(id)), body, idempotencyKey)
}

// SetProductWorkItemBoardStatus calls POST /product-work-items/{id}/board-status.
func (c *CustomerEntityClient) SetProductWorkItemBoardStatus(ctx context.Context, id string, body []byte, idempotencyKey string) (int, []byte, error) {
	return c.postProductWorkItemAction(ctx, fmt.Sprintf("/product-work-items/%s/board-status", url.PathEscape(id)), body, idempotencyKey)
}

// CloseProductWorkItem calls POST /product-work-items/{id}/close.
func (c *CustomerEntityClient) CloseProductWorkItem(ctx context.Context, id string, body []byte, idempotencyKey string) (int, []byte, error) {
	return c.postProductWorkItemAction(ctx, fmt.Sprintf("/product-work-items/%s/close", url.PathEscape(id)), body, idempotencyKey)
}

// RetryProductWorkItemCommand calls POST /product-work-items/{id}/commands/{commandId}/retry.
func (c *CustomerEntityClient) RetryProductWorkItemCommand(ctx context.Context, id, commandID string, body []byte, idempotencyKey string) (int, []byte, error) {
	return c.postProductWorkItemAction(ctx, fmt.Sprintf("/product-work-items/%s/commands/%s/retry", url.PathEscape(id), url.PathEscape(commandID)), body, idempotencyKey)
}

// SearchComments calls POST /comments/search on the entity service.
// The body must be a JSON-encoded SearchCommentsRequest (referenceId, referenceType, pagination).
func (c *CustomerEntityClient) SearchComments(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/comments/search", body)
}

// CreateComment calls POST /comments on the entity service — the reference-generic
// comment-create path used for reference types other than case (e.g. change request,
// incident), which have no dedicated create-comment route of their own.
// The body must be a JSON-encoded CreateCommentRequest (referenceId, referenceType, type, content).
func (c *CustomerEntityClient) CreateComment(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/comments", body)
}

// GetComment calls GET /comments/{id} on the entity service -- performs no
// author/role check itself (see entity-service's own comment_service.go,
// GetComment's doc comment). CommentHandler calls this before UpdateComment/
// DeleteComment purely to learn the comment's author, since this backend is
// the one that decides whether this caller may act on it.
func (c *CustomerEntityClient) GetComment(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/comments/%s", url.PathEscape(id)), nil)
}

// UpdateComment calls PATCH /comments/{id} on the entity service — the generic
// edit path for any comment regardless of the aggregate (case, change request,
// incident, ...) it belongs to. Not gated upstream at all: CommentHandler
// decides whether this caller may edit this comment (via GetComment, above)
// before ever calling this.
func (c *CustomerEntityClient) UpdateComment(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/comments/%s", url.PathEscape(id)), body)
}

// DeleteComment calls DELETE /comments/{id} on the entity service — a soft
// delete, same "not gated upstream, CommentHandler decides" posture as
// UpdateComment. The entity service returns 204 No Content on success, so the
// returned byte slice is always empty; the caller only needs the error.
func (c *CustomerEntityClient) DeleteComment(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/comments/%s", url.PathEscape(id)), nil)
}

// SearchConversations calls POST /conversations/search on the entity service.
// Response is returned as raw JSON; field filtering to the portal shape is deferred.
func (c *CustomerEntityClient) SearchConversations(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/conversations/search", body)
}

// SearchTaskSlas calls POST /slas/search on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchTaskSlas(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/slas/search", body)
}

// GetTaskSla calls GET /slas/{id} on the entity service.
// Response is returned as raw JSON.
func (c *CustomerEntityClient) GetTaskSla(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/slas/%s", url.PathEscape(id)), nil)
}

// SearchCaseTasks calls POST /cases/{caseId}/tasks/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchCaseTasks(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/tasks/search", url.PathEscape(caseID)), body)
}

// GetTask calls GET /tasks/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetTask(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/tasks/%s", url.PathEscape(id)), nil)
}

// CreateCaseTask calls POST /cases/{id}/tasks on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateCaseTask(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/tasks", url.PathEscape(caseID)), body)
}

// UpdateTask calls PATCH /tasks/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) UpdateTask(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/tasks/%s", url.PathEscape(id)), body)
}

// AddCaseTag calls POST /cases/{id}/tags on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) AddCaseTag(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/tags", url.PathEscape(caseID)), body)
}

// RemoveCaseTag calls DELETE /cases/{id}/tags/{tagId} on the entity service.
// Response is returned as raw JSON (typically empty for a 204 No Content).
func (c *CustomerEntityClient) RemoveCaseTag(ctx context.Context, caseID, tagID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/cases/%s/tags/%s", url.PathEscape(caseID), url.PathEscape(tagID)), nil)
}

// StartLogCollection calls POST /cases/{id}/log-collection on the entity
// service, which starts the log collection pipeline for a Component Log
// Request. It does not retry: after a timeout the pipeline may already have
// started, so retrying is the caller's decision.
func (c *CustomerEntityClient) StartLogCollection(ctx context.Context, caseID string, body []byte) error {
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/cases/%s/log-collection", url.PathEscape(caseID)), body)
	return err
}

// PurgeLogCollection calls DELETE /cases/{id}/log-collection on the entity
// service, which asks the log collection pipeline to delete a closed
// Component Log Request's logs after its grace period.
func (c *CustomerEntityClient) PurgeLogCollection(ctx context.Context, caseID string) error {
	_, err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/cases/%s/log-collection", url.PathEscape(caseID)), nil)
	return err
}

// SearchTags calls POST /tags/search on the entity service.
// The request body is forwarded verbatim; the response is returned as raw JSON.
func (c *CustomerEntityClient) SearchTags(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/tags/search", body)
}

// CreateKBArticle calls POST /kb-articles on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateKBArticle(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/kb-articles", body)
}

// GetKBArticle calls GET /kb-articles/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetKBArticle(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/kb-articles/%s", url.PathEscape(id)), nil)
}

// SearchKBArticles calls POST /kb-articles/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchKBArticles(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/kb-articles/search", body)
}

// PatchKBArticleState calls PATCH /kb-articles/{id}/state on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PatchKBArticleState(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/kb-articles/%s/state", url.PathEscape(id)), body)
}

// SearchKBManagerUsers calls POST /kb-manager-users/search on the entity service.
func (c *CustomerEntityClient) SearchKBManagerUsers(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/kb-manager-users/search", body)
}

// SearchKBManagerGroups calls POST /kb-manager-groups/search on the entity service.
func (c *CustomerEntityClient) SearchKBManagerGroups(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/kb-manager-groups/search", body)
}

// PatchKBArticleContent calls PATCH /kb-articles/{id} on the entity service.
func (c *CustomerEntityClient) PatchKBArticleContent(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/kb-articles/%s", url.PathEscape(id)), body)
}

// ListKnowledgeBases calls GET /knowledge-bases on the entity service.
func (c *CustomerEntityClient) ListKnowledgeBases(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/knowledge-bases", nil)
}

// DeleteKBArticle calls DELETE /kb-articles/{id} on the entity service.
func (c *CustomerEntityClient) DeleteKBArticle(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/kb-articles/%s", url.PathEscape(id)), nil)
	return err
}

// ListKBArticleHistory calls GET /kb-articles/{id}/history on the entity service.
func (c *CustomerEntityClient) ListKBArticleHistory(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/kb-articles/%s/history", url.PathEscape(id)), nil)
}

// GetUsersByIDs calls POST /users/by-ids on the entity service.
func (c *CustomerEntityClient) GetUsersByIDs(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/users/by-ids", body)
}

// CreateKnowledgeBase calls POST /knowledge-bases on the entity service.
func (c *CustomerEntityClient) CreateKnowledgeBase(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/knowledge-bases", body)
}

// UpdateKnowledgeBaseName calls PATCH /knowledge-bases/{id} on the entity service.
func (c *CustomerEntityClient) UpdateKnowledgeBaseName(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/knowledge-bases/%s", url.PathEscape(id)), body)
}

// SetKnowledgeBaseActive calls PATCH /knowledge-bases/{id}/active on the entity service.
func (c *CustomerEntityClient) SetKnowledgeBaseActive(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/knowledge-bases/%s/active", url.PathEscape(id)), body)
}

// CreateKBManagerUser calls POST /kb-manager-users on the entity service.
func (c *CustomerEntityClient) CreateKBManagerUser(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/kb-manager-users", body)
}

// DeleteKBManagerUser calls DELETE /kb-manager-users on the entity service.
func (c *CustomerEntityClient) DeleteKBManagerUser(ctx context.Context, body []byte) error {
	_, err := c.do(ctx, http.MethodDelete, "/kb-manager-users", body)
	return err
}

// CreateKBManagerGroup calls POST /kb-manager-groups on the entity service.
func (c *CustomerEntityClient) CreateKBManagerGroup(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/kb-manager-groups", body)
}

// DeleteKBManagerGroup calls DELETE /kb-manager-groups on the entity service.
func (c *CustomerEntityClient) DeleteKBManagerGroup(ctx context.Context, body []byte) error {
	_, err := c.do(ctx, http.MethodDelete, "/kb-manager-groups", body)
	return err
}

// GetAlert calls GET /alerts/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetAlert(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/alerts/%s", url.PathEscape(id)), nil)
}

// GetSmartAlert calls GET /smart-alerts/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetSmartAlert(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/smart-alerts/%s", url.PathEscape(id)), nil)
}

// SearchSreAlerts calls POST /sre-alerts/search on the entity service: the SRE
// alerts stored in entity-service's own alert table (not the ServiceNow
// incident_alert behind GetAlert). Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchSreAlerts(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/sre-alerts/search", body)
}

// GetSreAlert calls GET /sre-alerts/{id} on the entity service, where id is the
// alert's UUID or its ALT number. Response is returned as raw JSON.
func (c *CustomerEntityClient) GetSreAlert(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/sre-alerts/%s", url.PathEscape(id)), nil)
}

// GetSreAlertFacets calls GET /sre-alerts/facets on the entity service: the
// distinct environments, services, severities and sources of recent SRE alerts,
// for the list's filter bar. Response is returned as raw JSON.
func (c *CustomerEntityClient) GetSreAlertFacets(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/sre-alerts/facets", nil)
}

// GetIncidentDeploymentAlerts calls GET /incidents/{id}/deployment-alerts on the
// entity service: the incident page's deployment panel. Response is returned as
// raw JSON.
func (c *CustomerEntityClient) GetIncidentDeploymentAlerts(ctx context.Context, incidentID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/incidents/%s/deployment-alerts", url.PathEscape(incidentID)), nil)
}

// GetIncidentSmartIncident calls GET /incidents/{id}/smart-incident on the
// entity service: the incident's smart incident and the smart incidents that
// grouped its alerts. Response is returned as raw JSON.
func (c *CustomerEntityClient) GetIncidentSmartIncident(ctx context.Context, incidentID string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/incidents/%s/smart-incident", url.PathEscape(incidentID)), nil)
}

// CreateOutage calls POST /outages on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateOutage(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/outages", body)
}

// SearchOutages calls POST /outages/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchOutages(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/outages/search", body)
}

// GetOutage calls GET /outages/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetOutage(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/outages/%s", url.PathEscape(id)), nil)
}

// PatchOutage calls PATCH /outages/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PatchOutage(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/outages/%s", url.PathEscape(id)), body)
}

// AddOutageCommunication calls POST /outages/{id}/communications on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) AddOutageCommunication(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/outages/%s/communications", url.PathEscape(id)), body)
}

// SearchOutageCommunications calls POST /outages/{id}/communications/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchOutageCommunications(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/outages/%s/communications/search", url.PathEscape(id)), body)
}

// GetOutageMetadata calls GET /outages/metadata on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetOutageMetadata(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/outages/metadata", nil)
}

// CreateAnnouncementRequest calls POST /announcement-requests on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateAnnouncementRequest(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/announcement-requests", body)
}

// GetAnnouncementRequest calls GET /announcement-requests/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) GetAnnouncementRequest(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/announcement-requests/%s", url.PathEscape(id)), nil)
}

// SearchAnnouncementRequests calls POST /announcement-requests/search on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SearchAnnouncementRequests(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/announcement-requests/search", body)
}

// UpdateAnnouncementRequest calls PATCH /announcement-requests/{id} on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) UpdateAnnouncementRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/announcement-requests/%s", url.PathEscape(id)), body)
}

// RecordAnnouncementRequestDryRun calls POST /announcement-requests/{id}/dry-run on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) RecordAnnouncementRequestDryRun(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/announcement-requests/%s/dry-run", url.PathEscape(id)), body)
}

// SubmitAnnouncementRequest calls POST /announcement-requests/{id}/submit on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) SubmitAnnouncementRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/announcement-requests/%s/submit", url.PathEscape(id)), body)
}

// ApproveAnnouncementRequest calls POST /announcement-requests/{id}/approve on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) ApproveAnnouncementRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/announcement-requests/%s/approve", url.PathEscape(id)), body)
}

// ScheduleAnnouncementRequest calls POST /announcement-requests/{id}/schedule on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) ScheduleAnnouncementRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/announcement-requests/%s/schedule", url.PathEscape(id)), body)
}

// PublishAnnouncementRequest calls POST /announcement-requests/{id}/publish on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) PublishAnnouncementRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/announcement-requests/%s/publish", url.PathEscape(id)), body)
}

// CreateAnnouncementRequestUpdate calls POST /announcement-requests/{id}/updates on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) CreateAnnouncementRequestUpdate(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/announcement-requests/%s/updates", url.PathEscape(id)), body)
}

// ListAnnouncementRequestUpdates calls GET /announcement-requests/{id}/updates on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) ListAnnouncementRequestUpdates(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/announcement-requests/%s/updates", url.PathEscape(id)), nil)
}

// RecordAnnouncementRequestDeliveries calls POST /announcement-requests/{id}/deliveries on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) RecordAnnouncementRequestDeliveries(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/announcement-requests/%s/deliveries", url.PathEscape(id)), body)
}

// ListAnnouncementRequestDeliveries calls GET /announcement-requests/{id}/deliveries on the entity service.
// Response is returned as raw JSON; typed response structs are deferred.
func (c *CustomerEntityClient) ListAnnouncementRequestDeliveries(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/announcement-requests/%s/deliveries", url.PathEscape(id)), nil)
}

// CreateScheduleAssignment calls POST /team-schedule/assignments on the entity
// service. Lead edit; the entity service enforces that the caller leads the team.
func (c *CustomerEntityClient) CreateScheduleAssignment(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/assignments", body)
}

// UpdateScheduleAssignment calls PATCH /team-schedule/assignments/{id}.
func (c *CustomerEntityClient) UpdateScheduleAssignment(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/team-schedule/assignments/"+url.PathEscape(id), body)
}

// DeleteScheduleAssignment calls DELETE /team-schedule/assignments/{id}, passing
// the optional note through unchanged.
func (c *CustomerEntityClient) DeleteScheduleAssignment(ctx context.Context, id, note string) ([]byte, error) {
	path := "/team-schedule/assignments/" + url.PathEscape(id)
	if note != "" {
		path += "?note=" + url.QueryEscape(note)
	}
	return c.do(ctx, http.MethodDelete, path, nil)
}

// GetScheduleActivity calls GET /team-schedule/activity for one team and window.
func (c *CustomerEntityClient) GetScheduleActivity(ctx context.Context, teamKey, from, to string) ([]byte, error) {
	q := url.Values{}
	q.Set("teamKey", teamKey)
	q.Set("from", from)
	q.Set("to", to)
	return c.do(ctx, http.MethodGet, "/team-schedule/activity?"+q.Encode(), nil)
}

// GetPagingChain calls GET /team-schedule/paging-chain: who is on each tier of
// a family's Case Paging chain, and what the caller may change.
func (c *CustomerEntityClient) GetPagingChain(ctx context.Context, family string) ([]byte, error) {
	path := "/team-schedule/paging-chain"
	if family != "" {
		path += "?family=" + url.QueryEscape(family)
	}
	return c.do(ctx, http.MethodGet, path, nil)
}

// UpdatePagingMember calls PATCH /team-schedule/paging-chain/members/{id}.
func (c *CustomerEntityClient) UpdatePagingMember(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/team-schedule/paging-chain/members/"+url.PathEscape(id), body)
}

// RecordCaseGitIssue calls POST /cases/{caseId}/github-issue-records: records
// a Git issue just filed from the case, with the engineer's token.
func (c *CustomerEntityClient) RecordCaseGitIssue(ctx context.Context, caseID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/cases/"+url.PathEscape(caseID)+"/github-issue-records", body)
}

// GetSMEGitIssueAlerts calls GET /team-schedule/sme-git-issue-alerts: the
// product SME teams a P0 Git issue from a CRE case calls, their leads, the
// settings, and whether the caller may change them.
func (c *CustomerEntityClient) GetSMEGitIssueAlerts(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/sme-git-issue-alerts", nil)
}

// PutSMEGitIssueLead calls PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}.
func (c *CustomerEntityClient) PutSMEGitIssueLead(ctx context.Context, teamKey, userID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/sme-git-issue-alerts/teams/"+url.PathEscape(teamKey)+"/leads/"+url.PathEscape(userID), body)
}

// DeleteSMEGitIssueLead calls DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}.
func (c *CustomerEntityClient) DeleteSMEGitIssueLead(ctx context.Context, teamKey, userID string) error {
	_, err := c.do(ctx, http.MethodDelete, "/team-schedule/sme-git-issue-alerts/teams/"+url.PathEscape(teamKey)+"/leads/"+url.PathEscape(userID), nil)
	return err
}

// CreateSMEGitIssueTeam calls POST /team-schedule/sme-git-issue-alerts/teams.
func (c *CustomerEntityClient) CreateSMEGitIssueTeam(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/sme-git-issue-alerts/teams", body)
}

// PatchSMEGitIssueTeam calls PATCH /team-schedule/sme-git-issue-alerts/teams/{teamKey}.
func (c *CustomerEntityClient) PatchSMEGitIssueTeam(ctx context.Context, teamKey string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/team-schedule/sme-git-issue-alerts/teams/"+url.PathEscape(teamKey), body)
}

// PutSMEGitIssueMember calls PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}.
func (c *CustomerEntityClient) PutSMEGitIssueMember(ctx context.Context, teamKey, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/sme-git-issue-alerts/teams/"+url.PathEscape(teamKey)+"/members/"+url.PathEscape(userID), nil)
}

// DeleteSMEGitIssueMember calls DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}.
func (c *CustomerEntityClient) DeleteSMEGitIssueMember(ctx context.Context, teamKey, userID string) error {
	_, err := c.do(ctx, http.MethodDelete, "/team-schedule/sme-git-issue-alerts/teams/"+url.PathEscape(teamKey)+"/members/"+url.PathEscape(userID), nil)
	return err
}

// PutSMEGitIssueSettings calls PUT /team-schedule/sme-git-issue-alerts/settings.
func (c *CustomerEntityClient) PutSMEGitIssueSettings(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/sme-git-issue-alerts/settings", body)
}

// PutPagingContact calls PUT /team-schedule/paging-contacts/{userId}: set the
// paging-only phone number entity-service keeps for a person.
func (c *CustomerEntityClient) PutPagingContact(ctx context.Context, userID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/paging-contacts/"+url.PathEscape(userID), body)
}

// DeletePagingContact calls DELETE /team-schedule/paging-contacts/{userId}.
func (c *CustomerEntityClient) DeletePagingContact(ctx context.Context, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/paging-contacts/"+url.PathEscape(userID), nil)
}

// TestPagingContact calls POST /team-schedule/paging-contacts/{userId}/test:
// a test call to the person's paging number.
func (c *CustomerEntityClient) TestPagingContact(ctx context.Context, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/paging-contacts/"+url.PathEscape(userID)+"/test", nil)
}

// GetCallAlertStopPermission calls GET /call-alert-stops/permission: whether
// the caller may stop a running call chain of targetType by hand (any, when
// empty).
func (c *CustomerEntityClient) GetCallAlertStopPermission(ctx context.Context, targetType string) ([]byte, error) {
	path := "/call-alert-stops/permission"
	if targetType != "" {
		path += "?targetType=" + url.QueryEscape(targetType)
	}
	return c.do(ctx, http.MethodGet, path, nil)
}

// StopCallAlerts calls POST /call-alert-stops: stop one running call chain.
func (c *CustomerEntityClient) StopCallAlerts(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/call-alert-stops", body)
}

// ListCallAlertChains calls GET /call-alert-chains: a case's or an
// incident's call chains, newest first.
func (c *CustomerEntityClient) ListCallAlertChains(ctx context.Context, targetType, targetID string) ([]byte, error) {
	q := url.Values{}
	q.Set("targetType", targetType)
	q.Set("targetId", targetID)
	return c.do(ctx, http.MethodGet, "/call-alert-chains?"+q.Encode(), nil)
}

// GetPagingReadiness calls GET /team-schedule/paging-readiness: whether each
// Case Paging chain has someone to page on every day of the next `days`.
func (c *CustomerEntityClient) GetPagingReadiness(ctx context.Context, days int) ([]byte, error) {
	q := url.Values{}
	q.Set("days", strconv.Itoa(days))
	return c.do(ctx, http.MethodGet, "/team-schedule/paging-readiness?"+q.Encode(), nil)
}

// GetRotaAccess calls GET /team-schedule/rota-access: who holds a rota admin
// role or marks a team's rota, and what the caller may change.
func (c *CustomerEntityClient) GetRotaAccess(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/rota-access", nil)
}

// ListCaseDeescalators calls GET /case-escalation-access/deescalators on the
// entity service: the people an admin named as allowed to de-escalate any
// case. entity-service requires a CSM admin's user token. Response is returned
// as raw JSON.
func (c *CustomerEntityClient) ListCaseDeescalators(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/case-escalation-access/deescalators", nil)
}

// PutCaseDeescalator calls PUT /case-escalation-access/deescalators/{userId}.
func (c *CustomerEntityClient) PutCaseDeescalator(ctx context.Context, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/case-escalation-access/deescalators/"+url.PathEscape(userID), nil)
}

// DeleteCaseDeescalator calls DELETE /case-escalation-access/deescalators/{userId}.
func (c *CustomerEntityClient) DeleteCaseDeescalator(ctx context.Context, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/case-escalation-access/deescalators/"+url.PathEscape(userID), nil)
}

// SearchAuditLog calls POST /audit-log/search on the entity service: one page of the
// audit log. The body (filters and cursor) is forwarded as is.
func (c *CustomerEntityClient) SearchAuditLog(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/audit-log/search", body)
}

// ListAuditTables calls GET /audit-log/tables: every table with its audit state.
func (c *CustomerEntityClient) ListAuditTables(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/audit-log/tables", nil)
}

// ListAuditTableColumns calls GET /audit-log/tables/{table}/columns.
func (c *CustomerEntityClient) ListAuditTableColumns(ctx context.Context, table string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/audit-log/tables/"+url.PathEscape(table)+"/columns", nil)
}

// CreateAuditChangeRequest calls POST /audit-log/requests: ask for a change to what is
// audited. Nothing changes until another admin approves it.
func (c *CustomerEntityClient) CreateAuditChangeRequest(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/audit-log/requests", body)
}

// ListAuditChangeRequests calls GET /audit-log/requests; an empty status is every state.
func (c *CustomerEntityClient) ListAuditChangeRequests(ctx context.Context, status string) ([]byte, error) {
	path := "/audit-log/requests"
	if status != "" {
		path += "?status=" + url.QueryEscape(status)
	}
	return c.do(ctx, http.MethodGet, path, nil)
}

// DecideAuditChangeRequest calls POST /audit-log/requests/{id}/{decision}, where decision
// is approve, reject or cancel.
func (c *CustomerEntityClient) DecideAuditChangeRequest(ctx context.Context, id, decision string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/audit-log/requests/"+url.PathEscape(id)+"/"+url.PathEscape(decision), body)
}

// PutRotaAdmin calls PUT /team-schedule/rota-access/admins/{family}/{userId}.
func (c *CustomerEntityClient) PutRotaAdmin(ctx context.Context, family, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/rota-access/admins/"+url.PathEscape(family)+"/"+url.PathEscape(userID), nil)
}

// DeleteRotaAdmin calls DELETE /team-schedule/rota-access/admins/{family}/{userId}.
func (c *CustomerEntityClient) DeleteRotaAdmin(ctx context.Context, family, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/rota-access/admins/"+url.PathEscape(family)+"/"+url.PathEscape(userID), nil)
}

// PutRotaMarker calls PUT /team-schedule/rota-access/markers/{teamKey}/{userId}.
func (c *CustomerEntityClient) PutRotaMarker(ctx context.Context, teamKey, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/rota-access/markers/"+url.PathEscape(teamKey)+"/"+url.PathEscape(userID), nil)
}

// DeleteRotaMarker calls DELETE /team-schedule/rota-access/markers/{teamKey}/{userId}.
func (c *CustomerEntityClient) DeleteRotaMarker(ctx context.Context, teamKey, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/rota-access/markers/"+url.PathEscape(teamKey)+"/"+url.PathEscape(userID), nil)
}

// PutTeamMember calls PUT /team-schedule/teams/{teamKey}/members/{userId}.
func (c *CustomerEntityClient) PutTeamMember(ctx context.Context, teamKey, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/teams/"+url.PathEscape(teamKey)+"/members/"+url.PathEscape(userID), nil)
}

// DeleteTeamMember calls DELETE /team-schedule/teams/{teamKey}/members/{userId}.
func (c *CustomerEntityClient) DeleteTeamMember(ctx context.Context, teamKey, userID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/teams/"+url.PathEscape(teamKey)+"/members/"+url.PathEscape(userID), nil)
}

// PatchTeamMember calls PATCH /team-schedule/teams/{teamKey}/members/{userId}:
// a member's role and Case Alerts tier.
func (c *CustomerEntityClient) PatchTeamMember(ctx context.Context, teamKey, userID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/team-schedule/teams/"+url.PathEscape(teamKey)+"/members/"+url.PathEscape(userID), body)
}

// MoveTeamMember calls POST /team-schedule/teams/{teamKey}/members/{userId}/move:
// takes the person off the source team and puts them on the target in the body.
func (c *CustomerEntityClient) MoveTeamMember(ctx context.Context, teamKey, userID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/teams/"+url.PathEscape(teamKey)+"/members/"+url.PathEscape(userID)+"/move", body)
}

// GetRotaReminderSettings calls GET /team-schedule/reminder-settings/{family}:
// 404 when nothing was saved for the family.
func (c *CustomerEntityClient) GetRotaReminderSettings(ctx context.Context, family string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/reminder-settings/"+url.PathEscape(family), nil)
}

// PutRotaReminderSettings calls PUT /team-schedule/reminder-settings/{family}.
func (c *CustomerEntityClient) PutRotaReminderSettings(ctx context.Context, family string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/reminder-settings/"+url.PathEscape(family), body)
}

// ListRotaReminderRequests calls GET /team-schedule/reminder-requests/{family}.
func (c *CustomerEntityClient) ListRotaReminderRequests(ctx context.Context, family string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/reminder-requests/"+url.PathEscape(family), nil)
}

// CreateRotaReminderRequest calls POST /team-schedule/reminder-requests/{family}.
func (c *CustomerEntityClient) CreateRotaReminderRequest(ctx context.Context, family string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/reminder-requests/"+url.PathEscape(family), body)
}

// GetCaseAlertSettings calls GET /team-schedule/case-alerts/settings: the
// chat rooms, group routes and ladder values the paging ladders use, what the
// alert service last reported running, and what the caller may change.
func (c *CustomerEntityClient) GetCaseAlertSettings(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/case-alerts/settings", nil)
}

// PutCaseAlertRoom calls PUT /team-schedule/case-alerts/settings/rooms.
func (c *CustomerEntityClient) PutCaseAlertRoom(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/case-alerts/settings/rooms", body)
}

// PutCaseAlertWebhook calls PUT /team-schedule/case-alerts/settings/rooms/{roomId}/webhook.
// body carries the webhook URL; entity-service seals it and never returns it.
func (c *CustomerEntityClient) PutCaseAlertWebhook(ctx context.Context, roomID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/case-alerts/settings/rooms/"+url.PathEscape(roomID)+"/webhook", body)
}

// DeleteCaseAlertRoom calls DELETE /team-schedule/case-alerts/settings/rooms/{roomId}.
func (c *CustomerEntityClient) DeleteCaseAlertRoom(ctx context.Context, roomID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/case-alerts/settings/rooms/"+url.PathEscape(roomID), nil)
}

// TestCaseAlertRoom calls POST /team-schedule/case-alerts/settings/rooms/{roomId}/test.
func (c *CustomerEntityClient) TestCaseAlertRoom(ctx context.Context, roomID string) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/case-alerts/settings/rooms/"+url.PathEscape(roomID)+"/test", nil)
}

// PutCaseAlertRoute calls PUT /team-schedule/case-alerts/settings/routes.
func (c *CustomerEntityClient) PutCaseAlertRoute(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/case-alerts/settings/routes", body)
}

// DeleteCaseAlertRoute calls DELETE /team-schedule/case-alerts/settings/routes/{routeId}.
func (c *CustomerEntityClient) DeleteCaseAlertRoute(ctx context.Context, routeID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/case-alerts/settings/routes/"+url.PathEscape(routeID), nil)
}

// PutCaseAlertValues calls PUT /team-schedule/case-alerts/settings/values.
func (c *CustomerEntityClient) PutCaseAlertValues(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/team-schedule/case-alerts/settings/values", body)
}

// ListABTAlertRules calls GET /team-schedule/abt-alerts/rules: every ABT case
// alert space and the CRE ABTs a space may be for.
func (c *CustomerEntityClient) ListABTAlertRules(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/abt-alerts/rules", nil)
}

// CreateABTAlertRule calls POST /team-schedule/abt-alerts/rules. body carries
// the webhook URL; entity-service stores it and never returns it.
func (c *CustomerEntityClient) CreateABTAlertRule(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/abt-alerts/rules", body)
}

// UpdateABTAlertRule calls PATCH /team-schedule/abt-alerts/rules/{ruleId}.
func (c *CustomerEntityClient) UpdateABTAlertRule(ctx context.Context, ruleID string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/team-schedule/abt-alerts/rules/"+url.PathEscape(ruleID), body)
}

// DeleteABTAlertRule calls DELETE /team-schedule/abt-alerts/rules/{ruleId}.
func (c *CustomerEntityClient) DeleteABTAlertRule(ctx context.Context, ruleID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/abt-alerts/rules/"+url.PathEscape(ruleID), nil)
}

// TestABTAlertRule calls POST /team-schedule/abt-alerts/rules/{ruleId}/test.
func (c *CustomerEntityClient) TestABTAlertRule(ctx context.Context, ruleID string) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/abt-alerts/rules/"+url.PathEscape(ruleID)+"/test", nil)
}

// DeleteCaseAlertValue calls DELETE /team-schedule/case-alerts/settings/values/{valueId}.
func (c *CustomerEntityClient) DeleteCaseAlertValue(ctx context.Context, valueID string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/case-alerts/settings/values/"+url.PathEscape(valueID), nil)
}

// StandardChangeCall calls one of entity-service's standard change catalogue routes
// (/standard-change-templates/..., /standard-change-proposals/...) with the
// caller's identity. path is built by the handler from validated ids only.
func (c *CustomerEntityClient) StandardChangeCall(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	return c.do(ctx, method, path, body)
}

// Wso2CloudRequestCall calls one of entity-service's WSO2 Cloud request routes
// (/wso2-cloud-requests/...) with the caller's identity. path is built by the
// handler from validated ids only.
func (c *CustomerEntityClient) Wso2CloudRequestCall(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	return c.do(ctx, method, path, body)
}

// ListRunbooks calls GET /runbooks: the alert-name to runbook catalog.
func (c *CustomerEntityClient) ListRunbooks(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/runbooks", nil)
}

// CreateRunbook calls POST /runbooks.
func (c *CustomerEntityClient) CreateRunbook(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/runbooks", body)
}

// UpdateRunbook calls PUT /runbooks/{id}.
func (c *CustomerEntityClient) UpdateRunbook(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/runbooks/"+url.PathEscape(id), body)
}

// DeleteRunbook calls DELETE /runbooks/{id}.
func (c *CustomerEntityClient) DeleteRunbook(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/runbooks/"+url.PathEscape(id), nil)
}

// ImportRunbooks calls POST /runbooks/import.
func (c *CustomerEntityClient) ImportRunbooks(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/runbooks/import", body)
}

// GetMyLeadTeams calls GET /team-schedule/my-lead-teams on the entity service.
func (c *CustomerEntityClient) GetMyLeadTeams(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/team-schedule/my-lead-teams", nil)
}

// ApplyScheduleRange calls POST /team-schedule/assignments/apply on the entity
// service -- how the roster's picker edits a span of days in one call.
func (c *CustomerEntityClient) ApplyScheduleRange(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/assignments/apply", body)
}

// ApplyScheduleAbsence calls POST /team-schedule/absences/apply on the entity
// service -- the picker marking somebody away, or bringing them back.
func (c *CustomerEntityClient) ApplyScheduleAbsence(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/absences/apply", body)
}

// DeleteScheduleAbsence calls DELETE /team-schedule/absences/{id} on the
// entity service -- one absence removed whole, open-ended ones included.
func (c *CustomerEntityClient) DeleteScheduleAbsence(ctx context.Context, id, note string) ([]byte, error) {
	path := "/team-schedule/absences/" + url.PathEscape(id)
	if note != "" {
		path += "?note=" + url.QueryEscape(note)
	}
	return c.do(ctx, http.MethodDelete, path, nil)
}

// CreateScheduleAbsenceKind calls POST /team-schedule/absence-kinds on the
// entity service -- a lead adding a shared leave or allocation tag.
func (c *CustomerEntityClient) CreateScheduleAbsenceKind(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/team-schedule/absence-kinds", body)
}

// DeleteScheduleAbsenceKind calls DELETE /team-schedule/absence-kinds/{code}
// on the entity service -- a lead deleting a tag a lead added.
func (c *CustomerEntityClient) DeleteScheduleAbsenceKind(ctx context.Context, code string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/team-schedule/absence-kinds/"+url.PathEscape(code), nil)
}

// GetScheduleEditMarkers calls GET /team-schedule/edit-markers on the entity
// service -- which roster cells a person has changed, in a window.
func (c *CustomerEntityClient) GetScheduleEditMarkers(ctx context.Context, from, to string) ([]byte, error) {
	return c.do(ctx, http.MethodGet,
		fmt.Sprintf("/team-schedule/edit-markers?from=%s&to=%s",
			url.QueryEscape(from), url.QueryEscape(to)), nil)
}

// SearchEngagementAllocations calls POST /customer-engagements/allocations/search
// on the entity service: one page of customer engagement allocations, filtered
// and sorted. Response is returned as raw JSON.
func (c *CustomerEntityClient) SearchEngagementAllocations(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/customer-engagements/allocations/search", body)
}

// GetEngagementAllocation calls GET /customer-engagements/allocations/{id}.
func (c *CustomerEntityClient) GetEngagementAllocation(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/customer-engagements/allocations/"+url.PathEscape(id), nil)
}

// ListEngagementAllocationUpdates calls GET /customer-engagements/allocations/{id}/updates,
// passing the optional paging parameters through unchanged.
func (c *CustomerEntityClient) ListEngagementAllocationUpdates(ctx context.Context, id, limit, offset string) ([]byte, error) {
	q := url.Values{}
	if limit != "" {
		q.Set("limit", limit)
	}
	if offset != "" {
		q.Set("offset", offset)
	}
	path := "/customer-engagements/allocations/" + url.PathEscape(id) + "/updates"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return c.do(ctx, http.MethodGet, path, nil)
}

// CreateEngagementAllocationUpdate calls POST /customer-engagements/allocations/{id}/updates.
// The entity service decides whether the caller may post; the user token is
// forwarded so it can tell who is asking.
func (c *CustomerEntityClient) CreateEngagementAllocationUpdate(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/customer-engagements/allocations/"+url.PathEscape(id)+"/updates", body)
}
