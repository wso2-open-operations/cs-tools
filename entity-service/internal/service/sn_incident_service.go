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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	integrationservice "github.com/wso2-open-operations/cs-tools/entity-service/internal/servicenow-integration-service"
)

// publishIncidentCreatedTimeout bounds publishIncidentCreated's publish call
// — see that function's doc comment for why this runs synchronously rather
// than detached.
const publishIncidentCreatedTimeout = 5 * time.Second

// publishIncidentEscalationSignalTimeout bounds the publish calls that start
// and stop the incident call-escalation ladder. Same reasoning and value as
// publishIncidentCreatedTimeout: the incident is already updated in
// ServiceNow by the time either runs, so neither may fail the update.
const publishIncidentEscalationSignalTimeout = 5 * time.Second

// snIncidentsResponse mirrors the Choreo POST /incidents/search response.
type snIncidentsResponse struct {
	Incidents    []snIncident `json:"incidents"`
	TotalRecords int          `json:"totalRecords"`
	Offset       int          `json:"offset"`
	Limit        int          `json:"limit"`
}

type snIncident struct {
	ID              *string              `json:"id"`
	Number          *string              `json:"number"`
	OpenedOn        *string              `json:"openedOn"`
	Subject         *string              `json:"subject"`
	Caller          *snIncidentEntityRef `json:"caller"`
	Priority        *snIncidentIntLabel  `json:"priority"`
	State           *snIncidentIntLabel  `json:"state"`
	Category        *snIncidentStrLabel  `json:"category"`
	Parent          *snIncidentEntityRef `json:"parent"`
	ParentIncident  *snIncidentEntityRef `json:"parentIncident"`
	AssignmentGroup *snIncidentEntityRef `json:"assignmentGroup"`
	AssignedTo      *snIncidentEntityRef `json:"assignedTo"`
	CreatedOn       string               `json:"createdOn"`
	CreatedBy       string               `json:"createdBy"`
	UpdatedOn       string               `json:"updatedOn"`
	UpdatedBy       string               `json:"updatedBy"`
}

type snIncidentEntityRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type snIncidentIntLabel struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

type snIncidentStrLabel struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// snIncidentSearchPayload is the Choreo POST /incidents/search request body.
type snIncidentSearchPayload struct {
	Filters    snIncidentFilters   `json:"filters,omitempty"`
	SortBy     *snIncidentSort     `json:"sortBy,omitempty"`
	Pagination snProjectPagination `json:"pagination"`
}

type snIncidentSort struct {
	Field string `json:"field"`
	Order string `json:"order"`
}

type snIncidentFilters struct {
	SearchQuery  string   `json:"searchQuery,omitempty"`
	PriorityKeys []int    `json:"priorityKeys,omitempty"` // SN expects int keys
	ParentIDs    []string `json:"parentIds,omitempty"`
	// Number: see domain.SearchIncidentsFilters.Number doc comment. Exact
	// match against ServiceNow's `number` column -- not part of the
	// free-text SearchQuery scan.
	Number string `json:"number,omitempty"`
	// CorrelationID: see domain.SearchIncidentsFilters.CorrelationID doc
	// comment. Exact match against ServiceNow's `correlation_id` column --
	// not part of the free-text SearchQuery scan.
	CorrelationID string `json:"correlationId,omitempty"`
	// StateKeys: see domain.SearchIncidentsFilters.StateKeys doc comment.
	StateKeys []int `json:"stateKeys,omitempty"`
	// IncidentStateKeys: see domain.SearchIncidentsFilters Filters
	// "incidentStateKeys" doc comment. nil/empty (omitted) means the filter
	// was not supplied. Deliberately kept separate from StateKeys above --
	// this filters ServiceNow's raw `incident_state` field, a distinct field
	// that exists independently of the OOB `state` field on the same
	// incident row; carried through only for exact parity with SN's native
	// incident dashboards.
	IncidentStateKeys []int `json:"incidentStateKeys,omitempty"`
	// AssignmentGroupIDs: sys_user_group sys_ids (converted from UUIDs).
	AssignmentGroupIDs []string `json:"assignmentGroupIds,omitempty"`
	// BusinessServiceIDs: business_service sys_ids (converted from UUIDs).
	BusinessServiceIDs []string `json:"businessServiceIds,omitempty"`
	// StartCreatedDate/EndCreatedDate: see domain.SearchIncidentsFilters
	// Filters "createdOn" doc comment. Wire keys match case search's own
	// startCreatedDate/endCreatedDate exactly (same UtcDateTimeString
	// contract on the Ballerina/SN side).
	StartCreatedDate string `json:"startCreatedDate,omitempty"`
	EndCreatedDate   string `json:"endCreatedDate,omitempty"`
	// SlaViolated: see domain.SearchIncidentsFilters Filters "slaViolated" doc
	// comment. nil (omitted) means the filter was not supplied.
	SlaViolated *bool `json:"slaViolated,omitempty"`
	// MadeSla: see domain.SearchIncidentsFilters Filters "madeSla" doc
	// comment. nil (omitted) means the filter was not supplied. Deliberately
	// kept separate from SlaViolated above -- this is ServiceNow's own raw,
	// less-reliable `made_sla` field, carried through only for exact parity
	// with SN's native incident dashboards; prefer SlaViolated otherwise.
	MadeSla *bool `json:"madeSla,omitempty"`
	// ProductNames: see domain.SearchIncidentsFilters Filters "productName"
	// doc comment. Matched as a union against the incident's backing
	// business_service name.
	ProductNames []string `json:"productNames,omitempty"`
	// AssignedUserIDs: sys_user sys_ids (converted from UUIDs). Wire key is
	// plural "assignedUserIds" to match Ballerina/SN's contract, even though
	// the domain-facing filter field is singular "assignedUserId".
	AssignedUserIDs []string `json:"assignedUserIds,omitempty"`
}

// snIncidentPriorityKeyMap maps domain IncidentPriority enums to SN numeric priority keys.
var snIncidentPriorityKeyMap = map[domain.IncidentPriority]int{
	domain.IncidentPriorityCritical: 1,
	domain.IncidentPriorityHigh:     2,
	domain.IncidentPriorityModerate: 3,
	domain.IncidentPriorityLow:      4,
	domain.IncidentPriorityPlanning: 5,
}

// snIncidentPriorityLabelMap maps SN numeric priority keys to domain enum strings.
var snIncidentPriorityLabelMap = map[int]string{
	1: "CRITICAL",
	2: "HIGH",
	3: "MODERATE",
	4: "LOW",
	5: "PLANNING",
}

var validIncidentPriority = map[domain.IncidentPriority]bool{
	domain.IncidentPriorityCritical: true,
	domain.IncidentPriorityHigh:     true,
	domain.IncidentPriorityModerate: true,
	domain.IncidentPriorityLow:      true,
	domain.IncidentPriorityPlanning: true,
}

var snIncidentStateLabelMap = map[int]string{
	1: "NEW",
	2: "IN_PROGRESS",
	3: "ON_HOLD",
	6: "RESOLVED",
	7: "CLOSED",
	8: "CANCELLED",
}

// snIncidentStateKeyMap maps domain IncidentState enums to SN numeric state keys.
var snIncidentStateKeyMap = map[domain.IncidentState]int{
	domain.IncidentStateNew:        1,
	domain.IncidentStateInProgress: 2,
	domain.IncidentStateOnHold:     3,
	domain.IncidentStateResolved:   6,
	domain.IncidentStateClosed:     7,
	domain.IncidentStateCancelled:  8,
}

var validIncidentState = map[domain.IncidentState]bool{
	domain.IncidentStateNew:        true,
	domain.IncidentStateInProgress: true,
	domain.IncidentStateOnHold:     true,
	domain.IncidentStateResolved:   true,
	domain.IncidentStateClosed:     true,
	domain.IncidentStateCancelled:  true,
}

var snIncidentCategoryLabelMap = map[string]string{
	"inquiry":              "INQUIRY",
	"service_interruption": "SERVICE_INTERRUPTION",
	"security":             "SECURITY",
}

var validIncidentSpecialistHandoffReasonCode = map[domain.IncidentSpecialistHandoffReasonCode]bool{
	domain.IncidentSpecialistHandoffReasonNoRunbook:         true,
	domain.IncidentSpecialistHandoffReasonRunbookNotWorking: true,
}

var validIncidentSpecialistHandoffEscalationTeam = map[domain.IncidentSpecialistHandoffEscalationTeam]bool{
	domain.IncidentSpecialistHandoffTeamChoreoRuntime: true,
	domain.IncidentSpecialistHandoffTeamChoreoAPIM:    true,
}

// validateHandOffRequest checks a handoff request's shape; both data
// sources apply it before doing anything.
func validateHandOffRequest(req domain.HandOffIncidentToSpecialistRequest) error {
	if err := validateUUIDs("id", []string{req.IncidentID}); err != nil {
		return err
	}
	if req.ReasonCode == "" {
		return &apierror.ValidationError{Msg: "reasonCode is required"}
	}
	if !validIncidentSpecialistHandoffReasonCode[req.ReasonCode] {
		return &apierror.ValidationError{Msg: "invalid reasonCode: " + string(req.ReasonCode)}
	}
	return nil
}

// ServiceNow's handoff routing (IncidentHandoffUtils' IHU_SERVICE_ROUTING)
// as the dialog lists it: Choreo's default Special Ops group plus its two
// sub-teams, and Asgardeo's one group. The "-special-ops" keys stand for the
// default group, which ServiceNow's API reaches by naming no team.
const (
	snChoreoServiceID   = "b9c999f8-1b86-a010-00ae-86acdd4bcb61"
	snAsgardeoServiceID = "97ed1b8b-1ba2-6c10-00ae-86acdd4bcbd3"

	snChoreoSpecialOpsTeam   domain.IncidentSpecialistHandoffEscalationTeam = "choreo-special-ops"
	snAsgardeoSpecialOpsTeam domain.IncidentSpecialistHandoffEscalationTeam = "asgardeo-special-ops"
)

var snSpecialistHandoffTeams = map[string][]domain.SpecialistHandoffTeam{
	snChoreoServiceID: {
		{Key: string(snChoreoSpecialOpsTeam), Label: "Choreo Special Ops"},
		{Key: string(domain.IncidentSpecialistHandoffTeamChoreoRuntime), Label: "Choreo Runtime Team"},
		{Key: string(domain.IncidentSpecialistHandoffTeamChoreoAPIM), Label: "Choreo APIM Team"},
	},
	snAsgardeoServiceID: {
		{Key: string(snAsgardeoSpecialOpsTeam), Label: "Asgardeo Special Ops"},
	},
}

// ListSpecialistHandoffTeams implements IncidentService for ServiceNow,
// whose routing is code, not data: the teams above for Choreo and
// Asgardeo, none for any other service, and all of them for no service.
func (s *snIncidentService) ListSpecialistHandoffTeams(_ context.Context, serviceID string) (domain.SpecialistHandoffTeamsResponse, error) {
	if serviceID == "" {
		all := append(append([]domain.SpecialistHandoffTeam{}, snSpecialistHandoffTeams[snChoreoServiceID]...), snSpecialistHandoffTeams[snAsgardeoServiceID]...)
		return domain.SpecialistHandoffTeamsResponse{Teams: all}, nil
	}
	teams := snSpecialistHandoffTeams[strings.ToLower(serviceID)]
	if teams == nil {
		teams = []domain.SpecialistHandoffTeam{}
	}
	return domain.SpecialistHandoffTeamsResponse{Teams: teams}, nil
}

var validIncidentSortField = map[domain.IncidentSortField]bool{
	domain.IncidentSortFieldCreatedOn: true,
	domain.IncidentSortFieldUpdatedOn: true,
	domain.IncidentSortFieldOpenedOn:  true,
}

var validIncidentSortOrder = map[domain.IncidentSortOrder]bool{
	domain.IncidentSortOrderAsc:  true,
	domain.IncidentSortOrderDesc: true,
}

type snIncidentService struct {
	client *integrationservice.Client
	// publisher is nil when Event Hub is not configured — every call site
	// must check before using it. See publishIncidentCreated.
	publisher EventPublisherService
	// groupFromService is true for DATA_SOURCE=servicenow, where this is the
	// whole incident service and so the only place left to decide an
	// incident's assignment group (resolveAssignmentGroup, from ServiceNow's
	// own services). As the dual-write mirror it is false: incidentService has
	// already decided the group from Postgres, and deciding it again from
	// ServiceNow could give the two sides different groups.
	groupFromService bool
	// defaultServiceID is INCIDENT_DEFAULT_SERVICE_ID (see
	// incidentService.defaultServiceID). Set with WithIncidentDefaultService.
	defaultServiceID string
	// extraGroupIDs is INCIDENT_EXTRA_ASSIGNMENT_GROUP_IDS: group ids (UUIDs)
	// accepted as an explicit assignmentGroupId although they support no
	// service. Set with WithIncidentExtraAssignmentGroups. Only the create
	// check reads it here: the group picker on this data source lists
	// ServiceNow's service support groups and does not yet add these (see
	// snGroupService.searchSupportGroups).
	extraGroupIDs []string
	// slaEngine registers this engine's own source='CSM' SLA clocks for an
	// incident created through CreateIncident -- see
	// SLAEngineService.RegisterIncidentClocks' own doc comment. nil-safe to
	// omit; set via WithIncidentSLAEngine, never a constructor parameter
	// (see that function's own doc comment for why). Deliberately NOT set
	// on the mirror instance NewServiceNowIncidentMirrorService constructs
	// for DataSourcePostgresServiceNowDualWrite -- that instance's
	// CreateIncident runs before incidentService's own Postgres insert
	// exists, and "sla".work_item_id has a hard foreign key against it;
	// incidentService registers the clocks itself, once that insert has
	// actually succeeded (createIncidentSNFirst), mirroring
	// snCaseMirrorSvc's identical nil slaEngine for the same reason.
	slaEngine SLAEngineService
}

// NewServiceNowIncidentService constructs an IncidentService backed by the
// Choreo API. publisher may be nil (see snIncidentService.publisher's doc
// comment).
func NewServiceNowIncidentService(client *integrationservice.Client, publisher EventPublisherService) IncidentService {
	return &snIncidentService{client: client, publisher: publisher, groupFromService: true}
}

// NewServiceNowIncidentMirrorService is the ServiceNow side of
// DATA_SOURCE=postgres-servicenow-dual-write. It sends the assignment group
// incidentService chose and never chooses one itself, and it publishes
// nothing (see routes.go for why the mirror's publisher is nil).
func NewServiceNowIncidentMirrorService(client *integrationservice.Client) IncidentService {
	return &snIncidentService{client: client}
}

// rejectUnsupportedIncidentSLAFilters refuses the SLA filters the incident
// search/aggregate endpoint cannot express. Breach (slaViolated, which
// slaBreached is folded into) is supported; a business-elapsed-percent range is
// not -- the endpoint's filter object has no such field and silently ignores
// or rejects unknown keys, so forwarding it would return an unfiltered result.
func rejectUnsupportedIncidentSLAFilters(p parsedIncidentFilters) error {
	if p.TaskSLA != nil {
		return &apierror.ValidationError{Msg: "filters: field \"" + slaFilterFieldPercent + "\" is not supported for incidents by the incident backing service"}
	}
	return nil
}

func (s *snIncidentService) SearchIncidents(ctx context.Context, req domain.SearchIncidentsRequest) (domain.SearchIncidentsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchIncidentsResponse{}, err
	}
	if err := validateSearchQuery(req.Filters.SearchQuery); err != nil {
		return domain.SearchIncidentsResponse{}, err
	}
	if len(req.Filters.AnyOf) > 0 {
		return domain.SearchIncidentsResponse{}, &apierror.ValidationError{Msg: "filters.anyOf is not supported by this data source"}
	}
	if err := validateExactNumber("number", req.Filters.Number); err != nil {
		return domain.SearchIncidentsResponse{}, err
	}
	if err := validateExactNumber("correlationId", req.Filters.CorrelationID); err != nil {
		return domain.SearchIncidentsResponse{}, err
	}
	if req.SortBy.Field != "" && !validIncidentSortField[req.SortBy.Field] {
		return domain.SearchIncidentsResponse{}, &apierror.ValidationError{Msg: "sortBy.field contains invalid value: " + string(req.SortBy.Field)}
	}
	if req.SortBy.Order != "" && !validIncidentSortOrder[req.SortBy.Order] {
		return domain.SearchIncidentsResponse{}, &apierror.ValidationError{Msg: "sortBy.order contains invalid value: " + string(req.SortBy.Order)}
	}
	for _, p := range req.Filters.Priorities {
		if !validIncidentPriority[p] {
			return domain.SearchIncidentsResponse{}, &apierror.ValidationError{Msg: "priorities contains invalid value: " + string(p)}
		}
	}
	if err := validateUUIDs("parentIds", req.Filters.ParentIDs); err != nil {
		return domain.SearchIncidentsResponse{}, err
	}
	if len(req.Filters.ParentIncidentIDs) > 0 {
		// The ServiceNow integration has no parent_incident filter to map it onto.
		return domain.SearchIncidentsResponse{}, &apierror.ValidationError{Msg: "filters.parentIncidentIds is not supported by this data source"}
	}
	if req.Filters.SmartOnly {
		return domain.SearchIncidentsResponse{}, &apierror.ValidationError{Msg: "filters.smartOnly is not supported by this data source"}
	}
	parsedFilters, err := ParseIncidentFieldFilters(req.Filters.Filters, time.Now().UTC())
	if err != nil {
		return domain.SearchIncidentsResponse{}, err
	}
	if err := rejectUnsupportedIncidentSLAFilters(parsedFilters); err != nil {
		return domain.SearchIncidentsResponse{}, err
	}
	if parsedFilters.EndCreatedDate != nil && parsedFilters.StartCreatedDate != nil &&
		parsedFilters.EndCreatedDate.Before(*parsedFilters.StartCreatedDate) {
		return domain.SearchIncidentsResponse{}, &apierror.ValidationError{Msg: "createdOn: lte value must not be before gte value"}
	}

	token := middleware.UserIDTokenFromContext(ctx)

	var snSortBy *snIncidentSort
	if req.SortBy.Field != "" {
		order := string(req.SortBy.Order)
		if order == "" {
			order = "desc"
		}
		snSortBy = &snIncidentSort{Field: string(req.SortBy.Field), Order: order}
	}

	priorityKeys := make([]int, 0, len(req.Filters.Priorities))
	for _, p := range req.Filters.Priorities {
		priorityKeys = append(priorityKeys, snIncidentPriorityKeyMap[p])
	}

	payload := snIncidentSearchPayload{
		Filters: snIncidentFilters{
			SearchQuery:        req.Filters.SearchQuery,
			PriorityKeys:       priorityKeys,
			ParentIDs:          uuidsToSysids(req.Filters.ParentIDs),
			Number:             stringPtrValue(req.Filters.Number),
			CorrelationID:      stringPtrValue(req.Filters.CorrelationID),
			StateKeys:          parsedFilters.StateKeys,
			IncidentStateKeys:  snIncidentStateKeysFromStrings(parsedFilters.IncidentStateKeys),
			AssignmentGroupIDs: uuidsToSysids(parsedFilters.AssignmentGroupIDs),
			BusinessServiceIDs: uuidsToSysids(parsedFilters.BusinessServiceIDs),
			StartCreatedDate:   formatSNDateTimeUTC(parsedFilters.StartCreatedDate),
			EndCreatedDate:     formatSNDateTimeUTC(parsedFilters.EndCreatedDate),
			SlaViolated:        parsedFilters.SlaViolated,
			MadeSla:            parsedFilters.MadeSla,
			ProductNames:       parsedFilters.ProductNames,
			AssignedUserIDs:    uuidsToSysids(parsedFilters.AssignedUserIDs),
		},
		SortBy:     snSortBy,
		Pagination: snProjectPagination{Limit: req.Pagination.Limit, Offset: req.Pagination.Offset},
	}

	raw, err := s.client.Post(ctx, "/incidents/search", token, payload)
	if err != nil {
		return domain.SearchIncidentsResponse{}, err
	}

	var snResp snIncidentsResponse
	if err := json.Unmarshal(raw, &snResp); err != nil {
		return domain.SearchIncidentsResponse{}, fmt.Errorf("sn incidents: parse response: %w", err)
	}

	views := make([]domain.SearchIncidentView, 0, len(snResp.Incidents))
	for _, inc := range snResp.Incidents {
		view := domain.SearchIncidentView{
			OpenedOn:  inc.OpenedOn,
			Subject:   inc.Subject,
			CreatedOn: inc.CreatedOn,
			CreatedBy: inc.CreatedBy,
			UpdatedOn: inc.UpdatedOn,
			UpdatedBy: inc.UpdatedBy,
		}
		if inc.ID != nil && *inc.ID != "" {
			id := sysidToUUID(*inc.ID)
			view.ID = &id
		}
		if inc.Number != nil {
			view.Number = inc.Number
		}
		if inc.Caller != nil {
			view.Caller = &domain.EntityRef{ID: sysidToUUID(inc.Caller.ID), Name: inc.Caller.Name}
		}
		if inc.Priority != nil {
			if label, ok := snIncidentPriorityLabelMap[inc.Priority.ID]; ok {
				view.Priority = &label
			}
		}
		if inc.State != nil {
			if label, ok := snIncidentStateLabelMap[inc.State.ID]; ok {
				view.State = &label
			}
		}
		if inc.Category != nil {
			if label, ok := snIncidentCategoryLabelMap[inc.Category.ID]; ok {
				view.Category = &label
			}
		}
		if inc.Parent != nil {
			view.Parent = &domain.EntityRef{ID: sysidToUUID(inc.Parent.ID), Name: inc.Parent.Name}
		}
		if inc.ParentIncident != nil {
			view.ParentIncident = &domain.EntityRef{ID: sysidToUUID(inc.ParentIncident.ID), Name: inc.ParentIncident.Name}
		}
		if inc.AssignmentGroup != nil {
			view.AssignmentGroup = &domain.EntityRef{ID: sysidToUUID(inc.AssignmentGroup.ID), Name: inc.AssignmentGroup.Name}
		}
		if inc.AssignedTo != nil {
			view.AssignedTo = &domain.EntityRef{ID: sysidToUUID(inc.AssignedTo.ID), Name: inc.AssignedTo.Name}
		}
		views = append(views, view)
	}

	return domain.SearchIncidentsResponse{
		Incidents: views,
		Total:     snResp.TotalRecords,
		Limit:     req.Pagination.Limit,
		Offset:    req.Pagination.Offset,
	}, nil
}

// snIncidentAggregatePayload is the Choreo POST /incidents/aggregate request body.
type snIncidentAggregatePayload struct {
	Filters   snIncidentFilters `json:"filters,omitempty"`
	GroupBy   string            `json:"groupBy"`
	MaxGroups int               `json:"maxGroups,omitempty"`
}

// validIncidentAggregateField is the allow-list for
// AggregateIncidentsRequest.GroupBy, matching openapi.yaml's
// AggregateIncidentsRequest.groupBy enum exactly.
var validIncidentAggregateField = map[string]bool{
	"state":           true,
	"assignmentGroup": true,
	"businessService": true,
}

// AggregateIncidents implements IncidentService by calling the Choreo POST
// /incidents/aggregate endpoint: a single server-side aggregation over the
// requested field, capped to the top MaxGroups buckets with the remainder
// folded into AggregateResponse.OthersCount. Filter parsing and validation
// mirror SearchIncidents.
func (s *snIncidentService) AggregateIncidents(ctx context.Context, req domain.AggregateIncidentsRequest) (domain.AggregateResponse, error) {
	if req.GroupBy == "" {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy is required"}
	}
	if !validIncidentAggregateField[req.GroupBy] {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy contains invalid value: " + req.GroupBy}
	}
	if err := validateSearchQuery(req.Filters.SearchQuery); err != nil {
		return domain.AggregateResponse{}, err
	}
	if len(req.Filters.AnyOf) > 0 {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "filters.anyOf is not supported by this data source"}
	}
	if err := validateExactNumber("number", req.Filters.Number); err != nil {
		return domain.AggregateResponse{}, err
	}
	for _, p := range req.Filters.Priorities {
		if !validIncidentPriority[p] {
			return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "priorities contains invalid value: " + string(p)}
		}
	}
	if err := validateUUIDs("parentIds", req.Filters.ParentIDs); err != nil {
		return domain.AggregateResponse{}, err
	}
	if len(req.Filters.ParentIncidentIDs) > 0 {
		// The ServiceNow integration has no parent_incident filter to map it onto.
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "filters.parentIncidentIds is not supported by this data source"}
	}
	if req.Filters.SmartOnly {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "filters.smartOnly is not supported by this data source"}
	}
	parsedFilters, err := ParseIncidentFieldFilters(req.Filters.Filters, time.Now().UTC())
	if err != nil {
		return domain.AggregateResponse{}, err
	}
	if err := rejectUnsupportedIncidentSLAFilters(parsedFilters); err != nil {
		return domain.AggregateResponse{}, err
	}
	if parsedFilters.EndCreatedDate != nil && parsedFilters.StartCreatedDate != nil &&
		parsedFilters.EndCreatedDate.Before(*parsedFilters.StartCreatedDate) {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "createdOn: lte value must not be before gte value"}
	}

	token := middleware.UserIDTokenFromContext(ctx)

	priorityKeys := make([]int, 0, len(req.Filters.Priorities))
	for _, p := range req.Filters.Priorities {
		priorityKeys = append(priorityKeys, snIncidentPriorityKeyMap[p])
	}

	payload := snIncidentAggregatePayload{
		Filters: snIncidentFilters{
			SearchQuery:        req.Filters.SearchQuery,
			PriorityKeys:       priorityKeys,
			ParentIDs:          uuidsToSysids(req.Filters.ParentIDs),
			Number:             stringPtrValue(req.Filters.Number),
			StateKeys:          parsedFilters.StateKeys,
			IncidentStateKeys:  snIncidentStateKeysFromStrings(parsedFilters.IncidentStateKeys),
			AssignmentGroupIDs: uuidsToSysids(parsedFilters.AssignmentGroupIDs),
			BusinessServiceIDs: uuidsToSysids(parsedFilters.BusinessServiceIDs),
			StartCreatedDate:   formatSNDateTimeUTC(parsedFilters.StartCreatedDate),
			EndCreatedDate:     formatSNDateTimeUTC(parsedFilters.EndCreatedDate),
			SlaViolated:        parsedFilters.SlaViolated,
			MadeSla:            parsedFilters.MadeSla,
			ProductNames:       parsedFilters.ProductNames,
			AssignedUserIDs:    uuidsToSysids(parsedFilters.AssignedUserIDs),
		},
		GroupBy:   req.GroupBy,
		MaxGroups: req.MaxGroups,
	}

	raw, err := s.client.Post(ctx, "/incidents/aggregate", token, payload)
	if err != nil {
		return domain.AggregateResponse{}, err
	}

	var resp domain.AggregateResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return domain.AggregateResponse{}, fmt.Errorf("sn incidents: parse aggregate response: %w", err)
	}
	// "assignmentGroup" and "businessService" are ID-valued fields in
	// validIncidentAggregateField; SN returns their bucket keys as raw
	// sys_ids, so convert them to this platform's UUIDs before returning.
	if req.GroupBy == "assignmentGroup" || req.GroupBy == "businessService" {
		for i := range resp.Groups {
			resp.Groups[i].Key = sysidToUUID(resp.Groups[i].Key)
		}
	}
	// "state" is a plain enum, but SN's own groupBy implementation returns
	// its raw numeric state value (as a string) as the bucket key, not this
	// platform's domain enum string. Parse it back to the numeric SN state
	// ID and look it up in snIncidentStateLabelMap (SN numeric ID -> domain
	// label string), the same map used elsewhere in this file to build
	// Incident.State from sn.State.ID.
	if req.GroupBy == "state" {
		for i := range resp.Groups {
			id, err := strconv.Atoi(resp.Groups[i].Key)
			if err != nil {
				// Leave the key as-is if it isn't the numeric string we expect.
				continue
			}
			if label, ok := snIncidentStateLabelMap[id]; ok {
				resp.Groups[i].Key = label
			}
			// else: leave the key as-is, mirroring this file's own
			// defensive fallback for an unrecognized state ID.
		}
	}
	return resp, nil
}

// snIncidentCategoryKeyMap maps domain IncidentCategory enums to SN category string values.
var snIncidentCategoryKeyMap = map[domain.IncidentCategory]string{
	domain.IncidentCategoryInquiry:             "inquiry",
	domain.IncidentCategoryServiceInterruption: "service_interruption",
	domain.IncidentCategorySecurity:            "security",
}

// snIncidentSubcategoryKeyMap maps domain IncidentSubcategory enums to SN subcategory string values.
var snIncidentSubcategoryKeyMap = map[domain.IncidentSubcategory]string{
	domain.IncidentSubcategoryDHCP:                  "dhcp",
	domain.IncidentSubcategoryOracle:                "oracle",
	domain.IncidentSubcategoryCPU:                   "cpu",
	domain.IncidentSubcategoryKeyboard:              "keyboard",
	domain.IncidentSubcategoryDOSDDOS:               "DOS/ DDOS",
	domain.IncidentSubcategoryPrivilegeEscalations:  "Privilege escalations",
	domain.IncidentSubcategoryThreatIntelligence:    "Threat intelligence",
	domain.IncidentSubcategoryScansAndProbes:        "Scans and Probes",
	domain.IncidentSubcategoryApplicationSecurity:   "Application Security",
	domain.IncidentSubcategoryConfigChangeRequest:   "Config Change Request",
	domain.IncidentSubcategoryIPAddress:             "ip address",
	domain.IncidentSubcategoryFullOutage:            "Full Outage",
	domain.IncidentSubcategorySQLServer:             "sql server",
	domain.IncidentSubcategorySlowness:              "Slowness",
	domain.IncidentSubcategoryMemory:                "memory",
	domain.IncidentSubcategoryMouse:                 "mouse",
	domain.IncidentSubcategoryPrivacy:               "Privacy",
	domain.IncidentSubcategoryDataBreach:            "Data Breach",
	domain.IncidentSubcategorySystemCompromises:     "System Compromises",
	domain.IncidentSubcategoryDNS:                   "dns",
	domain.IncidentSubcategoryOS:                    "os",
	domain.IncidentSubcategoryDisk:                  "disk",
	domain.IncidentSubcategoryVPN:                   "vpn",
	domain.IncidentSubcategoryMalware:               "Malware",
	domain.IncidentSubcategoryVulnerability:         "Vulnerability",
	domain.IncidentSubcategoryUnauthorizedAccess:    "Unauthorized Access",
	domain.IncidentSubcategoryIdentityProtection:    "Identity Protection",
	domain.IncidentSubcategoryPhishing:              "Phishing",
	domain.IncidentSubcategoryImproperConfiguration: "Improper configuration",
	domain.IncidentSubcategoryInformationRequest:    "Information Request",
	domain.IncidentSubcategoryDB2:                   "db2",
	domain.IncidentSubcategoryPartialOutage:         "Partial Outage",
	domain.IncidentSubcategoryEmail:                 "email",
	domain.IncidentSubcategoryMonitor:               "monitor",
	domain.IncidentSubcategoryWireless:              "wireless",
}

// snIncidentContactTypeKeyMap maps domain IncidentContactType enums to SN contact_type string values.
var snIncidentContactTypeKeyMap = map[domain.IncidentContactType]string{
	domain.IncidentContactTypeSelfService:   "self-service",
	domain.IncidentContactTypeEmail:         "email",
	domain.IncidentContactTypeWalkIn:        "walk-in",
	domain.IncidentContactTypeAzure:         "1",
	domain.IncidentContactTypeEmailInternal: "email internal",
	domain.IncidentContactTypeSite247:       "2",
	domain.IncidentContactTypeDirect:        "direct",
	domain.IncidentContactTypePhone:         "phone",
	domain.IncidentContactTypeSentinel:      "sentinel",
	domain.IncidentContactTypeVirtualAgent:  "virtual_agent",
	domain.IncidentContactTypeChat:          "chat",
	domain.IncidentContactTypeEmailExternal: "email external",
}

// snIncidentImpactKeyMap maps domain IncidentImpact enums to SN numeric impact keys.
var snIncidentImpactKeyMap = map[domain.IncidentImpact]int{
	domain.IncidentImpactHigh:   1,
	domain.IncidentImpactMedium: 2,
	domain.IncidentImpactLow:    3,
}

// snIncidentUrgencyKeyMap maps domain IncidentUrgency enums to SN numeric urgency keys.
var snIncidentUrgencyKeyMap = map[domain.IncidentUrgency]int{
	domain.IncidentUrgencyHigh:   1,
	domain.IncidentUrgencyMedium: 2,
	domain.IncidentUrgencyLow:    3,
}

var validIncidentCategory = map[domain.IncidentCategory]bool{
	domain.IncidentCategoryInquiry:             true,
	domain.IncidentCategoryServiceInterruption: true,
	domain.IncidentCategorySecurity:            true,
}

var validIncidentSubcategory = map[domain.IncidentSubcategory]bool{
	domain.IncidentSubcategoryDHCP:                  true,
	domain.IncidentSubcategoryOracle:                true,
	domain.IncidentSubcategoryCPU:                   true,
	domain.IncidentSubcategoryKeyboard:              true,
	domain.IncidentSubcategoryDOSDDOS:               true,
	domain.IncidentSubcategoryPrivilegeEscalations:  true,
	domain.IncidentSubcategoryThreatIntelligence:    true,
	domain.IncidentSubcategoryScansAndProbes:        true,
	domain.IncidentSubcategoryApplicationSecurity:   true,
	domain.IncidentSubcategoryConfigChangeRequest:   true,
	domain.IncidentSubcategoryIPAddress:             true,
	domain.IncidentSubcategoryFullOutage:            true,
	domain.IncidentSubcategorySQLServer:             true,
	domain.IncidentSubcategorySlowness:              true,
	domain.IncidentSubcategoryMemory:                true,
	domain.IncidentSubcategoryMouse:                 true,
	domain.IncidentSubcategoryPrivacy:               true,
	domain.IncidentSubcategoryDataBreach:            true,
	domain.IncidentSubcategorySystemCompromises:     true,
	domain.IncidentSubcategoryDNS:                   true,
	domain.IncidentSubcategoryOS:                    true,
	domain.IncidentSubcategoryDisk:                  true,
	domain.IncidentSubcategoryVPN:                   true,
	domain.IncidentSubcategoryMalware:               true,
	domain.IncidentSubcategoryVulnerability:         true,
	domain.IncidentSubcategoryUnauthorizedAccess:    true,
	domain.IncidentSubcategoryIdentityProtection:    true,
	domain.IncidentSubcategoryPhishing:              true,
	domain.IncidentSubcategoryImproperConfiguration: true,
	domain.IncidentSubcategoryInformationRequest:    true,
	domain.IncidentSubcategoryDB2:                   true,
	domain.IncidentSubcategoryPartialOutage:         true,
	domain.IncidentSubcategoryEmail:                 true,
	domain.IncidentSubcategoryMonitor:               true,
	domain.IncidentSubcategoryWireless:              true,
}

var validIncidentContactType = map[domain.IncidentContactType]bool{
	domain.IncidentContactTypeSelfService:   true,
	domain.IncidentContactTypeEmail:         true,
	domain.IncidentContactTypeWalkIn:        true,
	domain.IncidentContactTypeAzure:         true,
	domain.IncidentContactTypeEmailInternal: true,
	domain.IncidentContactTypeSite247:       true,
	domain.IncidentContactTypeDirect:        true,
	domain.IncidentContactTypePhone:         true,
	domain.IncidentContactTypeSentinel:      true,
	domain.IncidentContactTypeVirtualAgent:  true,
	domain.IncidentContactTypeChat:          true,
	domain.IncidentContactTypeEmailExternal: true,
}

var validIncidentImpact = map[domain.IncidentImpact]bool{
	domain.IncidentImpactHigh:   true,
	domain.IncidentImpactMedium: true,
	domain.IncidentImpactLow:    true,
}

var validIncidentUrgency = map[domain.IncidentUrgency]bool{
	domain.IncidentUrgencyHigh:   true,
	domain.IncidentUrgencyMedium: true,
	domain.IncidentUrgencyLow:    true,
}

// snIncidentResolutionCodeKeyMap maps domain IncidentResolutionCode enums to SN close_code
// string values -- same convention as snIncidentCategoryKeyMap.
var snIncidentResolutionCodeKeyMap = map[domain.IncidentResolutionCode]string{
	domain.IncidentResolutionCodeSolvedWorkaround:         "Solved (Work Around)",
	domain.IncidentResolutionCodeSolvedPermanently:        "Solved (Permanently)",
	domain.IncidentResolutionCodeNotSolvedNotReproducible: "Not Solved (Not Reproducible)",
	domain.IncidentResolutionCodeFalseAlarm:               "False Alarm",
	domain.IncidentResolutionCodeDuplicate:                "Duplicate",
	domain.IncidentResolutionCodeNotActionable:            "Not Actionable Alert",
}

// snCreateIncidentPayload is the Choreo POST /incidents request body.
type snCreateIncidentPayload struct {
	CallerID            string   `json:"callerId"`
	CategoryKey         string   `json:"categoryKey"`
	SubcategoryKey      *string  `json:"subcategoryKey,omitempty"`
	ServiceID           string   `json:"serviceId"`
	ServiceOfferingID   *string  `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string  `json:"configurationItemId,omitempty"`
	ContactTypeKey      *string  `json:"contactTypeKey,omitempty"`
	ImpactKey           int      `json:"impactKey"`
	UrgencyKey          int      `json:"urgencyKey"`
	AssignmentGroupID   *string  `json:"assignmentGroupId,omitempty"`
	AssignedEngineerID  *string  `json:"assignedEngineerId,omitempty"`
	Subject             string   `json:"subject"`
	WatchList           []string `json:"watchList,omitempty"`
	AdditionalComments  *string  `json:"additionalComments,omitempty"`
	WorkNotes           *string  `json:"workNotes,omitempty"`
	ParentID            *string  `json:"parentId,omitempty"`
	ParentIncidentID    *string  `json:"parentIncidentId,omitempty"`
	ChangeRequestID     *string  `json:"changeRequestId,omitempty"`
	ProblemID           *string  `json:"problemId,omitempty"`
	CausedByID          *string  `json:"causedById,omitempty"`
	// CorrelationID: see domain.CreateIncidentRequest.CorrelationID doc
	// comment. Maps to ServiceNow's stock `correlation_id` field.
	CorrelationID *string `json:"correlationId,omitempty"`
	// Environment: see domain.CreateIncidentRequest.Environment doc comment.
	// Maps to ServiceNow's own custom incident.u_enviroment field -- the
	// JSON key here is that field's exact name (misspelling included), not
	// a rewritten "environment", since this is what the Choreo connector's
	// own contract exposes for a custom field.
	Environment *string `json:"u_enviroment,omitempty"`
}

// snCreateIncidentResponse mirrors the Choreo POST /incidents response.
type snCreateIncidentResponse struct {
	Message  string `json:"message"`
	Incident struct {
		ID        string `json:"id"`
		Number    string `json:"number"`
		CreatedOn string `json:"createdOn"`
		CreatedBy string `json:"createdBy"`
	} `json:"incident"`
}

// validateCreateIncidentRequest is the request validation both incident
// create paths share: the ServiceNow one (before its POST) and the plain
// Postgres one (before its insert), so the same input is rejected the same
// way whichever data source is behind the endpoint.
func validateCreateIncidentRequest(req domain.CreateIncidentRequest) error {
	// Reject before the ServiceNow call, not after: createIncidentSNFirst
	// creates the ServiceNow incident first and has no compensating delete,
	// so a value too long for either ServiceNow's u_enviroment (max 40) or
	// this service's own environment column (VARCHAR(40)) must fail fast
	// here rather than leave an orphaned ServiceNow incident behind.
	if req.Environment != nil && len([]rune(*req.Environment)) > 40 {
		return &apierror.ValidationError{
			Msg: "environment must not exceed 40 characters",
		}
	}
	if req.Subject == "" {
		return &apierror.ValidationError{Msg: "subject is required"}
	}
	if req.CallerID == "" {
		return &apierror.ValidationError{Msg: "callerId is required"}
	}
	if req.Category == "" {
		return &apierror.ValidationError{Msg: "category is required"}
	}
	if req.ServiceID == "" {
		return &apierror.ValidationError{Msg: "serviceId is required"}
	}
	if req.Impact == "" {
		return &apierror.ValidationError{Msg: "impact is required"}
	}
	if req.Urgency == "" {
		return &apierror.ValidationError{Msg: "urgency is required"}
	}
	if !validIncidentCategory[req.Category] {
		return &apierror.ValidationError{Msg: "invalid category: " + string(req.Category)}
	}
	if req.Subcategory != nil && !validIncidentSubcategory[*req.Subcategory] {
		return &apierror.ValidationError{Msg: "invalid subcategory: " + string(*req.Subcategory)}
	}
	if req.ContactType != nil && !validIncidentContactType[*req.ContactType] {
		return &apierror.ValidationError{Msg: "invalid contactType: " + string(*req.ContactType)}
	}
	if !validIncidentImpact[req.Impact] {
		return &apierror.ValidationError{Msg: "invalid impact: " + string(req.Impact)}
	}
	if !validIncidentUrgency[req.Urgency] {
		return &apierror.ValidationError{Msg: "invalid urgency: " + string(req.Urgency)}
	}

	uuidFields := map[string]string{
		"callerId":  req.CallerID,
		"serviceId": req.ServiceID,
	}
	for field, val := range uuidFields {
		if err := validateUUIDs(field, []string{val}); err != nil {
			return err
		}
	}
	optionalUUIDs := map[string]*string{
		"serviceOfferingId":   req.ServiceOfferingID,
		"configurationItemId": req.ConfigurationItemID,
		// assignmentGroupId is not here: resolveAssignmentGroup validates it
		// (a blank value counts as not sent) and replaces it with its decision.
		"assignedEngineerId": req.AssignedEngineerID,
		"parentId":           req.ParentID,
		"parentIncidentId":   req.ParentIncidentID,
		"changeRequestId":    req.ChangeRequestID,
		"problemId":          req.ProblemID,
		"causedById":         req.CausedByID,
	}
	for field, val := range optionalUUIDs {
		if val != nil {
			if err := validateUUIDs(field, []string{*val}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *snIncidentService) CreateIncident(ctx context.Context, req domain.CreateIncidentRequest) (domain.CreateIncidentResponse, error) {
	if err := validateCreateIncidentRequest(req); err != nil {
		return domain.CreateIncidentResponse{}, err
	}
	token := middleware.UserIDTokenFromContext(ctx)

	// The backing service's incident-create payload declares the watch list as
	// email addresses. Incoming emails are forwarded as-is; platform UUIDs are
	// resolved to emails first.
	watchList, err := watchListEmails(ctx, s.client, token, "watchList", req.WatchList)
	if err != nil {
		return domain.CreateIncidentResponse{}, err
	}

	if s.groupFromService {
		decision, err := resolveAssignmentGroup(ctx, req, s.defaultServiceID, s.assignmentGroupLookups(token))
		if err != nil {
			return domain.CreateIncidentResponse{}, err
		}
		req = withAssignmentGroup(req, decision)
	}

	payload := snCreateIncidentPayload{
		CallerID:           uuidToSysid(req.CallerID),
		CategoryKey:        snIncidentCategoryKeyMap[req.Category],
		ServiceID:          uuidToSysid(req.ServiceID),
		ImpactKey:          snIncidentImpactKeyMap[req.Impact],
		UrgencyKey:         snIncidentUrgencyKeyMap[req.Urgency],
		Subject:            req.Subject,
		WatchList:          watchList,
		AdditionalComments: req.AdditionalComments,
		WorkNotes:          req.WorkNotes,
		CorrelationID:      req.CorrelationID,
		Environment:        req.Environment,
	}
	if req.Subcategory != nil {
		v := snIncidentSubcategoryKeyMap[*req.Subcategory]
		payload.SubcategoryKey = &v
	}
	if req.ContactType != nil {
		v := snIncidentContactTypeKeyMap[*req.ContactType]
		payload.ContactTypeKey = &v
	}
	if req.ServiceOfferingID != nil {
		v := uuidToSysid(*req.ServiceOfferingID)
		payload.ServiceOfferingID = &v
	}
	if req.ConfigurationItemID != nil {
		v := uuidToSysid(*req.ConfigurationItemID)
		payload.ConfigurationItemID = &v
	}
	if req.AssignmentGroupID != nil {
		v := uuidToSysid(*req.AssignmentGroupID)
		payload.AssignmentGroupID = &v
	}
	if req.AssignedEngineerID != nil {
		v := uuidToSysid(*req.AssignedEngineerID)
		payload.AssignedEngineerID = &v
	}
	if req.ParentID != nil {
		v := uuidToSysid(*req.ParentID)
		payload.ParentID = &v
	}
	if req.ParentIncidentID != nil {
		v := uuidToSysid(*req.ParentIncidentID)
		payload.ParentIncidentID = &v
	}
	if req.ChangeRequestID != nil {
		v := uuidToSysid(*req.ChangeRequestID)
		payload.ChangeRequestID = &v
	}
	if req.ProblemID != nil {
		v := uuidToSysid(*req.ProblemID)
		payload.ProblemID = &v
	}
	if req.CausedByID != nil {
		v := uuidToSysid(*req.CausedByID)
		payload.CausedByID = &v
	}

	raw, err := s.client.Post(ctx, "/incidents", token, payload)
	if err != nil {
		return domain.CreateIncidentResponse{}, err
	}

	var snResp snCreateIncidentResponse
	if err := json.Unmarshal(raw, &snResp); err != nil {
		return domain.CreateIncidentResponse{}, fmt.Errorf("sn create incident: parse response: %w", err)
	}

	resp := domain.CreateIncidentResponse{Message: snResp.Message}
	resp.Incident.ID = sysidToUUID(snResp.Incident.ID)
	resp.Incident.Number = snResp.Incident.Number
	resp.Incident.CreatedOn = snResp.Incident.CreatedOn
	resp.Incident.CreatedBy = snResp.Incident.CreatedBy
	resp.Incident.Priority = incidentPriorityFor(req.Impact, req.Urgency)
	registerIncidentSLAClocksEvent(ctx, s.slaEngine, resp.Incident.ID, resp.Incident.Priority)
	s.publishIncidentCreated(ctx, req, resp.Incident.ID, resp.Incident.Number, resp.Incident.CreatedOn)
	return resp, nil
}

// registerIncidentSLAClocksEvent is RegisterCaseClocks' incident call-site
// helper (registerCaseSLAClocksEvent, sn_case_service.go) -- best-effort,
// nil-safe, bounded by the same applyCaseStateSLATimeout. Unlike
// registerCaseSLAClocksEvent, this needs no GetIncidentByID re-fetch: every
// call site here already computed the incident's own just-created priority
// directly (incidentPriorityFor), so there's nothing a fresh read would add.
// priority is the DB enum label text (e.g. "CRITICAL") -- domain.IncidentPriority's
// own string values already match it verbatim, so this is a plain cast, not
// a translation.
func registerIncidentSLAClocksEvent(ctx context.Context, slaEngine SLAEngineService, incidentID, priority string) {
	if slaEngine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, applyCaseStateSLATimeout)
	defer cancel()
	p := domain.IncidentPriority(priority)
	slaEngine.RegisterIncidentClocks(ctx, incidentID, &p)
}

// publishIncidentCreated best-effort publishes an incident.created event for
// a newly created incident. Title/ShortDescription come directly from req,
// and Number/ReportedAt from the create response, so neither needs a read.
//
// The escalation fields do need one. The call-escalation ladder is keyed on
// the incident's PRIORITY, which ServiceNow derives from impact and urgency
// and which neither req nor the create response carries — and on the assigned
// team's display name, where req has only a sys_id. So this makes one
// best-effort GetIncidentByID call to resolve them.
//
// That read is deliberately not fatal and not even required: if it fails, the
// event is published with exactly the fields it carried before the ladder
// existed, and the consumer's ladder simply does not start (see
// events.IncidentCreatedPayload). Losing the Chat alert and the direct call —
// which is what returning early would do — would be a strictly worse outcome
// than losing the ladder.
//
// ShortDescription falls back to req.Subject when req.AdditionalComments is
// absent — a freshly created incident often has no additional comments yet,
// and events.Validate on the receiving side requires ShortDescription
// non-empty.
//
// Product/CallTo/IncidentLink are all left unset — this service only
// publishes the fact that an incident was created; it has no
// product→Chat-space mapping or on-call number of its own (Product/CallTo),
// and doesn't know csm-notification-service's own portal URL configuration
// either (IncidentLink, unlike an earlier version of this payload, isn't a
// field at all — that service builds its own portal link from EntityID, the
// same way it already does for case.created). csm-notification-service
// substitutes its own configured Product/CallTo defaults when they're
// absent — see events.IncidentCreatedPayload's doc comment.
//
// Runs synchronously, bounded by publishIncidentCreatedTimeout — see
// publishCaseCreated's doc comment for why (same reasoning applies here).
// Any failure is logged and does not fail CreateIncident itself: the
// incident already exists in ServiceNow by this point.
func (s *snIncidentService) publishIncidentCreated(ctx context.Context, req domain.CreateIncidentRequest, incidentID, number, createdOn string) {
	publishIncidentCreatedEvent(ctx, s.publisher, req, incidentID, number, createdOn, s.GetIncidentByID)
}

// incidentViewFetcher reads the incident back for the escalation fields
// neither the create request nor its response carries: ServiceNow derives
// priority from impact and urgency, and the assigned team arrives as a sys_id.
// Both data sources have one to give. nil is allowed and is not an error --
// the event then goes out with exactly the fields it carried before the
// ladder existed, the same outcome the fetch's own failure path produces.
type incidentViewFetcher func(ctx context.Context, id string) (domain.IncidentView, error)

// fetchIncidentView applies fetch when there is one. A nil fetcher is reported
// as an error so the caller's existing "publish without escalation fields"
// branch handles both cases identically.
func fetchIncidentView(ctx context.Context, fetch incidentViewFetcher, id string) (domain.IncidentView, error) {
	if fetch == nil {
		return domain.IncidentView{}, fmt.Errorf("no incident view fetcher configured")
	}
	return fetch(ctx, id)
}

// publishIncidentCreatedEvent is publishIncidentCreated's actual body,
// factored out to a package-level function so
// incidentService.createIncidentSNFirst (DATA_SOURCE=postgres-servicenow-dual-write)
// can call it too, AFTER its own Postgres insert succeeds, rather than
// relying on snIncidentService's own automatic publish -- which fires right
// after the ServiceNow POST returns, before that Postgres insert has even
// been attempted. A consumer could otherwise receive incident.created for an
// incident the Postgres-backed read API (the only one live in this mode)
// cannot yet, or ever, return -- CodeRabbit correctly flagged this on PR
// #1922. publisher may be nil (e.g. the dual-write mirror instance is
// constructed with publisher=nil specifically so its own CreateIncident
// never double-publishes -- see routes.go's incident DataSource wiring).
func publishIncidentCreatedEvent(ctx context.Context, publisher EventPublisherService, req domain.CreateIncidentRequest, incidentID, number, createdOn string, fetch incidentViewFetcher) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishIncidentCreatedTimeout)
	defer cancel()

	shortDescription := req.Subject
	if req.AdditionalComments != nil && *req.AdditionalComments != "" {
		shortDescription = *req.AdditionalComments
	}

	event := events.IncidentCreatedPayload{
		Title:            req.Subject,
		ShortDescription: shortDescription,
		Number:           number,
		ReportedAt:       snTimeToRFC3339(ctx, "sn create incident", "createdOn", createdOn),
		SuppressPaging:   req.SuppressPaging,
	}
	// How it was raised, from the request until the view below says otherwise:
	// it decides whether a monitoring-raised incident climbs the SRE ladder.
	if req.ContactType != nil {
		event.ContactType = string(*req.ContactType)
	}
	if view, verr := fetchIncidentView(ctx, fetch, incidentID); verr == nil {
		if view.ContactType != nil && *view.ContactType != "" {
			event.ContactType = *view.ContactType
		}
		if view.Priority != nil {
			event.Priority = *view.Priority
		}
		if view.AssignmentGroup != nil {
			event.Team = view.AssignmentGroup.Name
		}
		event.Category = derefString(view.Category)
		event.State = derefString(view.State)
		event.Environment = derefString(view.Environment)
		if view.Service != nil {
			event.Service = view.Service.Name
		}
		// openedOn is the incident's own "when the customer reported this",
		// which is what the ladder should measure from; createdOn above is
		// only the fallback for when the read fails.
		if view.OpenedOn != nil {
			if opened := snTimeToRFC3339(ctx, "sn create incident", "openedOn", *view.OpenedOn); opened != "" {
				event.ReportedAt = opened
			}
		}
	} else {
		slog.WarnContext(ctx, "sn create incident: escalation enrichment fetch failed; publishing without escalation fields",
			"incidentId", incidentID)
	}

	payload, err := json.Marshal(event)
	if err != nil {
		slog.ErrorContext(ctx, "sn create incident: encode incident.created payload failed", "incidentId", incidentID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeIncidentCreated, incidentID, payload); err != nil {
		// Not logging err itself: it can carry a raw Event Hub client error
		// (potentially including connection/broker details), and this
		// service's own convention is to log only ids and sanitised
		// summaries (see CLAUDE.md's Security section). The full error is
		// already durably recorded in event_publish_failures by Publish
		// itself (see EventPublisherService's doc comment) for anyone who
		// needs to debug this specific failure.
		slog.ErrorContext(ctx, "sn create incident: publish incident.created failed", "incidentId", incidentID)
	}
}

// snTimeToRFC3339 converts a ServiceNow datetime string to RFC3339, returning
// "" when it is absent or unparsable. Uses parseSNDateTime so it tolerates
// both formats ServiceNow is known to return (see that function's own doc
// comment); an empty result makes the consumer fall back to consume time
// rather than to a zero timestamp, which would place the whole ladder in 1970.
func snTimeToRFC3339(ctx context.Context, callSite, field, value string) string {
	if value == "" {
		return ""
	}
	t, err := parseSNDateTime(ctx, callSite, field, value)
	if err != nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// snIncidentSubcategoryLabelMap maps SN subcategory string values to domain enum strings.
var snIncidentSubcategoryLabelMap = map[string]string{
	"dhcp":                   "DHCP",
	"oracle":                 "ORACLE",
	"cpu":                    "CPU",
	"keyboard":               "KEYBOARD",
	"DOS/ DDOS":              "DOS_DDOS",
	"Privilege escalations":  "PRIVILEGE_ESCALATIONS",
	"Threat intelligence":    "THREAT_INTELLIGENCE",
	"Scans and Probes":       "SCANS_AND_PROBES",
	"Application Security":   "APPLICATION_SECURITY",
	"Config Change Request":  "CONFIG_CHANGE_REQUEST",
	"ip address":             "IP_ADDRESS",
	"Full Outage":            "FULL_OUTAGE",
	"sql server":             "SQL_SERVER",
	"Slowness":               "SLOWNESS",
	"memory":                 "MEMORY",
	"mouse":                  "MOUSE",
	"Privacy":                "PRIVACY",
	"Data Breach":            "DATA_BREACH",
	"System Compromises":     "SYSTEM_COMPROMISES",
	"dns":                    "DNS",
	"os":                     "OS",
	"disk":                   "DISK",
	"vpn":                    "VPN",
	"Malware":                "MALWARE",
	"Vulnerability":          "VULNERABILITY",
	"Unauthorized Access":    "UNAUTHORIZED_ACCESS",
	"Identity Protection":    "IDENTITY_PROTECTION",
	"Phishing":               "PHISHING",
	"Improper configuration": "IMPROPER_CONFIGURATION",
	"Information Request":    "INFORMATION_REQUEST",
	"db2":                    "DB2",
	"Partial Outage":         "PARTIAL_OUTAGE",
	"email":                  "EMAIL",
	"monitor":                "MONITOR",
	"wireless":               "WIRELESS",
}

// snIncidentContactTypeLabelMap maps SN contact_type values to domain enum strings.
var snIncidentContactTypeLabelMap = map[string]string{
	"self-service":   "SELF_SERVICE",
	"email":          "EMAIL",
	"walk-in":        "WALK_IN",
	"1":              "AZURE",
	"email internal": "EMAIL_INTERNAL",
	"2":              "SITE_247",
	"direct":         "DIRECT",
	"phone":          "PHONE",
	"sentinel":       "SENTINEL",
	"virtual_agent":  "VIRTUAL_AGENT",
	"chat":           "CHAT",
	"email external": "EMAIL_EXTERNAL",
}

// snIncidentImpactLabelMap maps SN numeric impact IDs to domain enum strings.
var snIncidentImpactLabelMap = map[int]string{
	1: "HIGH",
	2: "MEDIUM",
	3: "LOW",
}

// snIncidentUrgencyLabelMap maps SN numeric urgency IDs to domain enum strings.
var snIncidentUrgencyLabelMap = map[int]string{
	1: "HIGH",
	2: "MEDIUM",
	3: "LOW",
}

// snGetIncidentResponse mirrors the Choreo GET /incidents/{id} response.
type snGetIncidentResponse struct {
	ID                *string              `json:"id"`
	Number            *string              `json:"number"`
	OpenedOn          *string              `json:"openedOn"`
	Subject           *string              `json:"subject"`
	Caller            *snIncidentEntityRef `json:"caller"`
	Priority          *snIncidentIntLabel  `json:"priority"`
	State             *snIncidentIntLabel  `json:"state"`
	Category          *snIncidentStrLabel  `json:"category"`
	Subcategory       *snIncidentStrLabel  `json:"subcategory"`
	Parent            *snIncidentEntityRef `json:"parent"`
	ParentIncident    *snIncidentEntityRef `json:"parentIncident"`
	AssignmentGroup   *snIncidentEntityRef `json:"assignmentGroup"`
	AssignedTo        *snIncidentEntityRef `json:"assignedTo"`
	Service           *snIncidentEntityRef `json:"service"`
	ServiceOffering   *snIncidentEntityRef `json:"serviceOffering"`
	ConfigurationItem *snIncidentEntityRef `json:"configurationItem"`
	ContactType       *snIncidentStrLabel  `json:"contactType"`
	Impact            *snIncidentIntLabel  `json:"impact"`
	Urgency           *snIncidentIntLabel  `json:"urgency"`
	// Environment: see snCreateIncidentPayload.Environment doc comment. Maps
	// to ServiceNow's own custom incident.u_enviroment field.
	Environment           *string                     `json:"u_enviroment"`
	ChangeRequest         *snIncidentEntityRef        `json:"changeRequest"`
	Problem               *snIncidentEntityRef        `json:"problem"`
	CausedBy              *snIncidentEntityRef        `json:"causedBy"`
	AdditionalComments    *string                     `json:"additionalComments"`
	WorkNotes             *string                     `json:"workNotes"`
	WatchList             []snIncidentWatchListItem   `json:"watchList"`
	CreatedOn             string                      `json:"createdOn"`
	CreatedBy             string                      `json:"createdBy"`
	UpdatedOn             string                      `json:"updatedOn"`
	UpdatedBy             string                      `json:"updatedBy"`
	ResolutionCode        *snIncidentStrLabel         `json:"resolutionCode"`
	ResolutionNotes       *string                     `json:"resolutionNotes"`
	ResolvedBy            *string                     `json:"resolvedBy"`
	ResolvedOn            *string                     `json:"resolved"`
	IncidentReport        *string                     `json:"incidentReport"`
	LinkedServiceRequests []snLinkedServiceRequestRef `json:"linkedServiceRequests"`
	// SpecialistHandoff: see domain.IncidentSpecialistHandoffSummary doc comment. Null when
	// the incident has never been handed off to its specialist group.
	SpecialistHandoff *snIncidentSpecialistHandoffSummary `json:"specialistHandoff"`
}

// snIncidentSpecialistHandoffSummary mirrors the Choreo incident detail response's
// "specialistHandoff" block.
type snIncidentSpecialistHandoffSummary struct {
	ReasonCode        string                                 `json:"reasonCode"`
	ReasonDescription string                                 `json:"reasonDescription"`
	EscalationTeam    *string                                `json:"escalationTeam"`
	HandedOffAt       string                                 `json:"handedOffAt"`
	HandedOffBy       *string                                `json:"handedOffBy"`
	AssignmentGroup   snIncidentEntityRef                    `json:"assignmentGroup"`
	Task              snIncidentSpecialistHandoffSummaryTask `json:"task"`
	GithubIssueURL    *string                                `json:"githubIssueUrl"`
}

type snIncidentSpecialistHandoffSummaryTask struct {
	Number     string  `json:"number"`
	Subject    string  `json:"subject"`
	State      *string `json:"state"`
	StateLabel *string `json:"stateLabel"`
}

type snIncidentWatchListItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (s *snIncidentService) GetIncidentByID(ctx context.Context, id string) (domain.IncidentView, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.IncidentView{}, err
	}

	token := middleware.UserIDTokenFromContext(ctx)

	raw, err := s.client.Get(ctx, "/incidents/"+uuidToSysid(id), token)
	if err != nil {
		return domain.IncidentView{}, err
	}

	var sn snGetIncidentResponse
	if err := json.Unmarshal(raw, &sn); err != nil {
		return domain.IncidentView{}, fmt.Errorf("sn get incident: parse response: %w", err)
	}

	return mapSNIncidentToView(sn), nil
}

// mapSNIncidentToView maps a Choreo incident payload to the domain IncidentView representation.
// Shared by GetIncidentByID and UpdateIncident since both endpoints return the full incident detail.
func mapSNIncidentToView(sn snGetIncidentResponse) domain.IncidentView {
	view := domain.IncidentView{
		OpenedOn:           sn.OpenedOn,
		Subject:            sn.Subject,
		AdditionalComments: sn.AdditionalComments,
		WorkNotes:          sn.WorkNotes,
		CreatedOn:          sn.CreatedOn,
		CreatedBy:          sn.CreatedBy,
		UpdatedOn:          sn.UpdatedOn,
		UpdatedBy:          sn.UpdatedBy,
		ResolutionNotes:    sn.ResolutionNotes,
		ResolvedBy:         sn.ResolvedBy,
		ResolvedOn:         sn.ResolvedOn,
		IncidentReport:     sn.IncidentReport,
		Environment:        sn.Environment,
	}
	if sn.ResolutionCode != nil {
		view.ResolutionCode = &sn.ResolutionCode.Label
	}
	if sn.ID != nil && *sn.ID != "" {
		v := sysidToUUID(*sn.ID)
		view.ID = &v
	}
	if sn.Number != nil {
		view.Number = sn.Number
	}
	if sn.Caller != nil {
		view.Caller = &domain.EntityRef{ID: sysidToUUID(sn.Caller.ID), Name: sn.Caller.Name}
	}
	if sn.Priority != nil {
		if label, ok := snIncidentPriorityLabelMap[sn.Priority.ID]; ok {
			view.Priority = &label
		}
	}
	if sn.State != nil {
		if label, ok := snIncidentStateLabelMap[sn.State.ID]; ok {
			view.State = &label
		}
	}
	if sn.Category != nil {
		if label, ok := snIncidentCategoryLabelMap[sn.Category.ID]; ok {
			view.Category = &label
		}
	}
	if sn.Subcategory != nil {
		if label, ok := snIncidentSubcategoryLabelMap[sn.Subcategory.ID]; ok {
			view.Subcategory = &label
		}
	}
	if sn.Parent != nil {
		view.Parent = &domain.EntityRef{ID: sysidToUUID(sn.Parent.ID), Name: sn.Parent.Name}
	}
	if sn.ParentIncident != nil {
		view.ParentIncident = &domain.EntityRef{ID: sysidToUUID(sn.ParentIncident.ID), Name: sn.ParentIncident.Name}
	}
	if sn.AssignmentGroup != nil {
		view.AssignmentGroup = &domain.EntityRef{ID: sysidToUUID(sn.AssignmentGroup.ID), Name: sn.AssignmentGroup.Name}
	}
	if sn.AssignedTo != nil {
		view.AssignedTo = &domain.EntityRef{ID: sysidToUUID(sn.AssignedTo.ID), Name: sn.AssignedTo.Name}
	}
	if sn.Service != nil {
		view.Service = &domain.EntityRef{ID: sysidToUUID(sn.Service.ID), Name: sn.Service.Name}
	}
	if sn.ServiceOffering != nil {
		view.ServiceOffering = &domain.EntityRef{ID: sysidToUUID(sn.ServiceOffering.ID), Name: sn.ServiceOffering.Name}
	}
	if sn.ConfigurationItem != nil {
		view.ConfigurationItem = &domain.EntityRef{ID: sysidToUUID(sn.ConfigurationItem.ID), Name: sn.ConfigurationItem.Name}
	}
	if sn.ContactType != nil {
		if label, ok := snIncidentContactTypeLabelMap[sn.ContactType.ID]; ok {
			view.ContactType = &label
		}
	}
	if sn.Impact != nil {
		if label, ok := snIncidentImpactLabelMap[sn.Impact.ID]; ok {
			view.Impact = &label
		}
	}
	if sn.Urgency != nil {
		if label, ok := snIncidentUrgencyLabelMap[sn.Urgency.ID]; ok {
			view.Urgency = &label
		}
	}
	if sn.ChangeRequest != nil {
		view.ChangeRequest = &domain.EntityRef{ID: sysidToUUID(sn.ChangeRequest.ID), Name: sn.ChangeRequest.Name}
	}
	if sn.Problem != nil {
		view.Problem = &domain.EntityRef{ID: sysidToUUID(sn.Problem.ID), Name: sn.Problem.Name}
	}
	if sn.CausedBy != nil {
		view.CausedBy = &domain.EntityRef{ID: sysidToUUID(sn.CausedBy.ID), Name: sn.CausedBy.Name}
	}

	watchList := make([]domain.IncidentWatchListItem, 0, len(sn.WatchList))
	for _, w := range sn.WatchList {
		watchList = append(watchList, domain.IncidentWatchListItem{
			ID:    sysidToUUID(w.ID),
			Name:  w.Name,
			Email: w.Email,
		})
	}
	view.WatchList = watchList

	if len(sn.LinkedServiceRequests) > 0 {
		lsr := make([]domain.LinkedServiceRequestRef, 0, len(sn.LinkedServiceRequests))
		for _, r := range sn.LinkedServiceRequests {
			lsr = append(lsr, domain.LinkedServiceRequestRef{ID: sysidToUUID(r.ID), Number: r.Number, Name: r.Name})
		}
		view.LinkedServiceRequests = lsr
	}

	if sn.SpecialistHandoff != nil {
		view.SpecialistHandoff = mapSNIncidentSpecialistHandoffSummary(*sn.SpecialistHandoff)
	}

	return view
}

// mapSNIncidentSpecialistHandoffSummary maps a Choreo incident detail's "specialistHandoff"
// block to the domain representation.
func mapSNIncidentSpecialistHandoffSummary(sn snIncidentSpecialistHandoffSummary) *domain.IncidentSpecialistHandoffSummary {
	summary := &domain.IncidentSpecialistHandoffSummary{
		ReasonCode:        domain.IncidentSpecialistHandoffReasonCode(sn.ReasonCode),
		ReasonDescription: sn.ReasonDescription,
		HandedOffAt:       sn.HandedOffAt,
		HandedOffBy:       sn.HandedOffBy,
		AssignmentGroup:   domain.EntityRef{ID: sysidToUUID(sn.AssignmentGroup.ID), Name: sn.AssignmentGroup.Name},
		Task: domain.IncidentSpecialistHandoffSummaryTask{
			Number:     sn.Task.Number,
			Subject:    sn.Task.Subject,
			State:      sn.Task.State,
			StateLabel: sn.Task.StateLabel,
		},
		GithubIssueURL: sn.GithubIssueURL,
	}
	if sn.EscalationTeam != nil {
		v := domain.IncidentSpecialistHandoffEscalationTeam(*sn.EscalationTeam)
		summary.EscalationTeam = &v
	}
	return summary
}

// snUpdateIncidentPayload is the Choreo PATCH /incidents/{id} request body.
type snUpdateIncidentPayload struct {
	Subject           *string `json:"subject,omitempty"`
	PriorityKey       *int    `json:"priorityKey,omitempty"`
	StateKey          *int    `json:"stateKey,omitempty"`
	CategoryKey       *string `json:"categoryKey,omitempty"`
	SubcategoryKey    *string `json:"subcategoryKey,omitempty"`
	ContactTypeKey    *string `json:"contactTypeKey,omitempty"`
	ImpactKey         *int    `json:"impactKey,omitempty"`
	UrgencyKey        *int    `json:"urgencyKey,omitempty"`
	ResolutionCodeKey *string `json:"resolutionCodeKey,omitempty"`
	ParentID          *string `json:"parentId,omitempty"`
	// ParentIncidentID is json.RawMessage, as Environment is, so a clear
	// reaches ServiceNow as a real `null` rather than being left out.
	ParentIncidentID    json.RawMessage `json:"parentIncidentId,omitempty"`
	AssignmentGroupID   *string         `json:"assignmentGroupId,omitempty"`
	AssignedEngineerID  *string         `json:"assignedEngineerId,omitempty"`
	ServiceID           *string         `json:"serviceId,omitempty"`
	ServiceOfferingID   *string         `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string         `json:"configurationItemId,omitempty"`
	ChangeRequestID     *string         `json:"changeRequestId,omitempty"`
	ProblemID           *string         `json:"problemId,omitempty"`
	CausedByID          *string         `json:"causedById,omitempty"`
	ResolvedByID        *string         `json:"resolvedById,omitempty"`
	ResolutionNotes     *string         `json:"resolutionNotes,omitempty"`
	IncidentReport      *string         `json:"incidentReport,omitempty"`
	AdditionalComments  *string         `json:"additionalComments,omitempty"`
	WorkNotes           *string         `json:"workNotes,omitempty"`
	WatchList           *[]string       `json:"watchList,omitempty"`
	// Environment: see snCreateIncidentPayload.Environment doc comment.
	// json.RawMessage (not *string) so an explicit clear can be forwarded to
	// ServiceNow as a real `null`, not just omitted -- same pattern as
	// sn_change_request_service.go's CustomerGroupID.
	Environment json.RawMessage `json:"u_enviroment,omitempty"`
}

// snUpdateIncidentResponse mirrors the Choreo PATCH /incidents/{id} response.
type snUpdateIncidentResponse struct {
	Message  string                `json:"message"`
	Incident snGetIncidentResponse `json:"incident"`
}

func (s *snIncidentService) UpdateIncident(ctx context.Context, req domain.UpdateIncidentRequest) (domain.UpdateIncidentResponse, error) {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return domain.UpdateIncidentResponse{}, err
	}

	hasUpdate := req.Subject != nil || req.Priority != nil || req.State != nil || req.Category != nil ||
		req.Subcategory != nil || req.ContactType != nil || req.Impact != nil || req.Urgency != nil ||
		req.ResolutionCode != nil || req.ParentID != nil || req.ParentIncidentID != nil ||
		req.AssignmentGroupID != nil || req.AssignedEngineerID != nil || req.ServiceID != nil ||
		req.ServiceOfferingID != nil || req.ConfigurationItemID != nil || req.ChangeRequestID != nil ||
		req.ProblemID != nil || req.CausedByID != nil || req.ResolvedByID != nil ||
		req.ResolutionNotes != nil || req.IncidentReport != nil || req.AdditionalComments != nil ||
		req.WorkNotes != nil || req.WatchList != nil || req.Environment != nil
	if !hasUpdate {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "at least one field must be provided"}
	}

	// Reject before the ServiceNow call, same as CreateIncident: a value too
	// long for ServiceNow's u_enviroment (max 40) must fail fast here. Skipped
	// for an explicit clear (*req.Environment == nil) -- there's no length to
	// check when the new value is null.
	if req.Environment != nil && *req.Environment != nil && len([]rune(**req.Environment)) > 40 {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "environment must not exceed 40 characters"}
	}

	if req.Priority != nil && !validIncidentPriority[*req.Priority] {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid priority: " + string(*req.Priority)}
	}
	if req.State != nil && !validIncidentState[*req.State] {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid state: " + string(*req.State)}
	}
	if req.Category != nil && !validIncidentCategory[*req.Category] {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid category: " + string(*req.Category)}
	}
	if req.Subcategory != nil && !validIncidentSubcategory[*req.Subcategory] {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid subcategory: " + string(*req.Subcategory)}
	}
	if req.ContactType != nil && !validIncidentContactType[*req.ContactType] {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid contactType: " + string(*req.ContactType)}
	}
	if req.Impact != nil && !validIncidentImpact[*req.Impact] {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid impact: " + string(*req.Impact)}
	}
	if req.Urgency != nil && !validIncidentUrgency[*req.Urgency] {
		return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid urgency: " + string(*req.Urgency)}
	}
	if req.ResolutionCode != nil {
		if _, ok := snIncidentResolutionCodeKeyMap[*req.ResolutionCode]; !ok {
			return domain.UpdateIncidentResponse{}, &apierror.ValidationError{Msg: "invalid resolutionCode: " + string(*req.ResolutionCode)}
		}
	}

	optionalUUIDs := map[string]*string{
		"parentId":            req.ParentID,
		"parentIncidentId":    setValueOf(req.ParentIncidentID),
		"assignmentGroupId":   req.AssignmentGroupID,
		"assignedEngineerId":  req.AssignedEngineerID,
		"serviceId":           req.ServiceID,
		"serviceOfferingId":   req.ServiceOfferingID,
		"configurationItemId": req.ConfigurationItemID,
		"changeRequestId":     req.ChangeRequestID,
		"problemId":           req.ProblemID,
		"causedById":          req.CausedByID,
		"resolvedById":        req.ResolvedByID,
	}
	for field, val := range optionalUUIDs {
		if val != nil {
			if err := validateUUIDs(field, []string{*val}); err != nil {
				return domain.UpdateIncidentResponse{}, err
			}
		}
	}
	if req.WatchList != nil {
		if err := validateUUIDs("watchList", *req.WatchList); err != nil {
			return domain.UpdateIncidentResponse{}, err
		}
	}

	token := middleware.UserIDTokenFromContext(ctx)

	payload := snUpdateIncidentPayload{
		Subject:            req.Subject,
		ResolutionNotes:    req.ResolutionNotes,
		IncidentReport:     req.IncidentReport,
		AdditionalComments: req.AdditionalComments,
		WorkNotes:          req.WorkNotes,
	}
	if req.Environment != nil {
		var v any
		if *req.Environment != nil {
			v = **req.Environment
		}
		raw, err := rawJSONOrNull(v)
		if err != nil {
			return domain.UpdateIncidentResponse{}, fmt.Errorf("sn update incident: marshal environment: %w", err)
		}
		payload.Environment = raw
	}
	if req.WatchList != nil {
		// The backing service's incident-update payload declares the watch list as
		// usernames -- not emails as its create counterpart does, and not ids --
		// and it replaces the whole list, so an explicitly empty list must still be
		// sent to clear it rather than be skipped.
		userNames, err := watchListUserNames(ctx, s.client, token, "watchList", *req.WatchList)
		if err != nil {
			return domain.UpdateIncidentResponse{}, err
		}
		payload.WatchList = &userNames
	}
	if req.Priority != nil {
		v := snIncidentPriorityKeyMap[*req.Priority]
		payload.PriorityKey = &v
	}
	if req.State != nil {
		v := snIncidentStateKeyMap[*req.State]
		payload.StateKey = &v
	}
	if req.Category != nil {
		v := snIncidentCategoryKeyMap[*req.Category]
		payload.CategoryKey = &v
	}
	if req.Subcategory != nil {
		v := snIncidentSubcategoryKeyMap[*req.Subcategory]
		payload.SubcategoryKey = &v
	}
	if req.ContactType != nil {
		v := snIncidentContactTypeKeyMap[*req.ContactType]
		payload.ContactTypeKey = &v
	}
	if req.Impact != nil {
		v := snIncidentImpactKeyMap[*req.Impact]
		payload.ImpactKey = &v
	}
	if req.Urgency != nil {
		v := snIncidentUrgencyKeyMap[*req.Urgency]
		payload.UrgencyKey = &v
	}
	if req.ResolutionCode != nil {
		v := snIncidentResolutionCodeKeyMap[*req.ResolutionCode]
		payload.ResolutionCodeKey = &v
	}
	if req.ParentID != nil {
		v := uuidToSysid(*req.ParentID)
		payload.ParentID = &v
	}
	if req.ParentIncidentID != nil {
		var v any
		if *req.ParentIncidentID != nil {
			v = uuidToSysid(**req.ParentIncidentID)
		}
		raw, err := rawJSONOrNull(v)
		if err != nil {
			return domain.UpdateIncidentResponse{}, fmt.Errorf("sn update incident: marshal parentIncidentId: %w", err)
		}
		payload.ParentIncidentID = raw
	}
	if req.AssignmentGroupID != nil {
		v := uuidToSysid(*req.AssignmentGroupID)
		payload.AssignmentGroupID = &v
	}
	if req.AssignedEngineerID != nil {
		v := uuidToSysid(*req.AssignedEngineerID)
		payload.AssignedEngineerID = &v
	}
	if req.ServiceID != nil {
		v := uuidToSysid(*req.ServiceID)
		payload.ServiceID = &v
	}
	if req.ServiceOfferingID != nil {
		v := uuidToSysid(*req.ServiceOfferingID)
		payload.ServiceOfferingID = &v
	}
	if req.ConfigurationItemID != nil {
		v := uuidToSysid(*req.ConfigurationItemID)
		payload.ConfigurationItemID = &v
	}
	if req.ChangeRequestID != nil {
		v := uuidToSysid(*req.ChangeRequestID)
		payload.ChangeRequestID = &v
	}
	if req.ProblemID != nil {
		v := uuidToSysid(*req.ProblemID)
		payload.ProblemID = &v
	}
	if req.CausedByID != nil {
		v := uuidToSysid(*req.CausedByID)
		payload.CausedByID = &v
	}
	if req.ResolvedByID != nil {
		v := uuidToSysid(*req.ResolvedByID)
		payload.ResolvedByID = &v
	}

	// Baseline for the escalation signals below. Fetched only when this update
	// could actually start or stop a call escalation, so every other PATCH
	// pays no extra round trip. A failed fetch is not fatal: it leaves
	// `before` zero-valued, which publishEscalationSignals treats as "no
	// baseline, publish nothing" rather than guessing.
	//
	// Impact and urgency count as priority changes here, because in
	// ServiceNow they ARE the priority: CreateIncident requires both and
	// accepts no priority at all — the platform derives it. A PATCH raising
	// urgency therefore raises the priority just as surely as one naming it,
	// and gating on req.Priority alone meant that update published nothing
	// and no ladder ever started.
	// Two independent reasons to pay for this fetch: s.publisher only ever
	// needs it for escalation-relevant fields (incidentUpdateTouchesEscalation);
	// s.slaEngine needs it for a wider set -- incidentUpdateTouchesResolutionFacts
	// also covers ServiceID/Category, which the real "Cloud Incident - High
	// Priority" policy's own start_condition matches on (business_service/
	// category) but which never start or stop a call escalation on their
	// own. Without the OR here, a ServiceID- or Category-only PATCH would
	// never fetch a baseline at all, leaving ReviseIncidentClocks unable to
	// tell whether the policy newly applies or newly stopped applying -- a
	// real gap a review caught.
	var before domain.IncidentView
	if (s.publisher != nil && incidentUpdateTouchesEscalation(req)) ||
		(s.slaEngine != nil && incidentUpdateTouchesResolutionFacts(req)) {
		if fetched, ferr := s.GetIncidentByID(ctx, req.ID); ferr == nil {
			before = fetched
		} else {
			slog.WarnContext(ctx, "sn update incident: pre-PATCH baseline fetch failed; skipping escalation signals and SLA revision",
				"incidentId", req.ID)
		}
	}

	raw, err := s.client.Patch(ctx, "/incidents/"+uuidToSysid(req.ID), token, payload)
	if err != nil {
		return domain.UpdateIncidentResponse{}, err
	}

	var snResp snUpdateIncidentResponse
	if err := json.Unmarshal(raw, &snResp); err != nil {
		return domain.UpdateIncidentResponse{}, fmt.Errorf("sn update incident: parse response: %w", err)
	}

	view := mapSNIncidentToView(snResp.Incident)

	// Deliberately independent of s.publisher -- see
	// incidentService.UpdateIncident's own identically-reasoned call site
	// for why, and why it runs before publishEscalationSignals below rather
	// than after. before is zero-valued when the pre-PATCH fetch above was
	// skipped (neither s.publisher's nor s.slaEngine's own trigger applied)
	// or failed -- requiring before.ID != nil (the same "no baseline"
	// convention publishEscalationSignals' own guard just below uses) AND
	// incidentUpdateTouchesResolutionFacts(req) (not priority alone -- the
	// real "Cloud Incident - High Priority" policy's own start_condition
	// also matches on business_service/category, a gap a review caught; see
	// that function's own doc comment) is what keeps a notes-only update, or
	// one whose baseline fetch simply failed, from reading a zero-valued
	// before against view's real values as "changed" and spuriously
	// cancelling/restarting a live RESOLUTION clock.
	if s.slaEngine != nil {
		if req.State != nil {
			s.slaEngine.ApplyIncidentStateEffects(ctx, req.ID, *req.State)
		}
		if before.ID != nil && incidentUpdateTouchesResolutionFacts(req) &&
			incidentResolutionFactsChanged(before, view) && view.Priority != nil {
			p := domain.IncidentPriority(*view.Priority)
			s.slaEngine.ReviseIncidentClocks(ctx, req.ID, &p)
		}
	}

	s.publishEscalationSignals(ctx, req, before, view)

	return domain.UpdateIncidentResponse{
		Message:  snResp.Message,
		Incident: view,
	}, nil
}

// publishEscalationSignals emits the two events that drive the incident call
// escalation ladder, comparing the incident as it was before the PATCH
// against the PATCH response.
//
// Both are best-effort and never fail UpdateIncident: the incident is already
// updated in ServiceNow by the time this runs, exactly as publishIncidentCreated
// reasons about creation. Both are guarded against a no-op re-PATCH the same
// way publishSeverityChanged is — a caller re-sending the state it already has
// must not cancel a live escalation, and re-sending the same priority must not
// start a second one.
//
// before is zero-valued when the pre-PATCH fetch was skipped or failed; with
// no baseline to compare against, nothing is published rather than guessing at
// a transition that may not have happened.
func (s *snIncidentService) publishEscalationSignals(
	ctx context.Context, req domain.UpdateIncidentRequest, before, after domain.IncidentView,
) {
	if s.publisher == nil || before.ID == nil {
		return
	}

	if req.State != nil {
		if prev, next, ok := incidentStateTransition(before, after); ok {
			s.publishIncidentAcknowledged(ctx, req.ID, prev, next)
		}
	}
	if incidentUpdateTouchesPriority(req) {
		if oldP, newP, ok := incidentPriorityElevation(before, after); ok {
			s.publishIncidentPriorityElevated(ctx, req.ID, oldP, newP, after)
		}
	}
	if req.AssignedEngineerID != nil {
		if assignee, ok := incidentAssignment(before, after); ok {
			s.publishIncidentAssigned(ctx, req.ID, assignee, after)
		}
	}
}

// incidentAssignment reports a genuine change of assignee to someone. Clearing
// the assignee, or re-sending the one already set, acknowledges nothing.
func incidentAssignment(before, after domain.IncidentView) (domain.EntityRef, bool) {
	if after.AssignedTo == nil || after.AssignedTo.ID == "" {
		return domain.EntityRef{}, false
	}
	if before.AssignedTo != nil && before.AssignedTo.ID == after.AssignedTo.ID {
		return domain.EntityRef{}, false
	}
	return *after.AssignedTo, true
}

// publishIncidentAssigned emits the SRE escalation ladder's stop signal: an
// engineer has taken the incident.
func (s *snIncidentService) publishIncidentAssigned(ctx context.Context, incidentID string, assignee domain.EntityRef, after domain.IncidentView) {
	publishIncidentAssignedEvent(ctx, s.publisher, incidentID, assignee, after)
}

// publishIncidentAssignedEvent is publishIncidentAssigned for any data source, so the Postgres
// incident update sends the same event. A nil publisher publishes nothing.
func publishIncidentAssignedEvent(ctx context.Context, publisher EventPublisherService, incidentID string, assignee domain.EntityRef, after domain.IncidentView) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishIncidentEscalationSignalTimeout)
	defer cancel()

	event := events.IncidentAssignedPayload{AssigneeID: assignee.ID, AssigneeName: assignee.Name,
		AssignedOn: time.Now().UTC().Format(time.RFC3339), Number: derefString(after.Number), UpdatedBy: after.UpdatedBy}
	if after.AssignmentGroup != nil {
		event.Team = after.AssignmentGroup.Name
	}
	payload, err := json.Marshal(event)
	if err != nil {
		slog.ErrorContext(ctx, "update incident: encode incident.assigned payload failed", "incidentId", incidentID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeIncidentAssigned, incidentID, payload); err != nil {
		// Not logging err itself, same reasoning as publishIncidentCreated.
		slog.ErrorContext(ctx, "update incident: publish incident.assigned failed", "incidentId", incidentID)
	}
}

// incidentUpdateTouchesPriority reports whether an update could change the
// incident's priority — directly, or through the impact and urgency
// ServiceNow derives it from.
//
// The comparison itself is still made against the real before/after
// priorities (see incidentPriorityElevation), so a change to impact or
// urgency that leaves the derived priority alone publishes nothing. This only
// decides whether it is worth looking.
func incidentUpdateTouchesPriority(req domain.UpdateIncidentRequest) bool {
	return req.Priority != nil || req.Impact != nil || req.Urgency != nil
}

// incidentUpdateTouchesEscalation reports whether an update could start or
// stop a call escalation, and so whether the pre-PATCH baseline is worth
// fetching.
func incidentUpdateTouchesEscalation(req domain.UpdateIncidentRequest) bool {
	return req.State != nil || incidentUpdateTouchesPriority(req) || req.AssignedEngineerID != nil
}

// incidentStateTransition reports a genuine move out of NEW. Leaving NEW is
// what the escalation specification means by acknowledgement ("update the
// ticket status to Work In Progress to stop further notifications"); every
// other transition, including NEW -> NEW, leaves a running ladder alone.
func incidentStateTransition(before, after domain.IncidentView) (prev, next string, ok bool) {
	if before.State == nil || after.State == nil {
		return "", "", false
	}
	prev, next = *before.State, *after.State
	if prev == next || prev != string(domain.IncidentStateNew) {
		return "", "", false
	}
	return prev, next, true
}

// incidentPriorityElevation reports a genuine increase in urgency. A downgrade
// or an unchanged priority starts nothing: the ladder exists to react to an
// incident becoming more urgent, not less.
//
// Urgency ordering comes from snIncidentPriorityKeyMap, the map this service
// already uses to talk to ServiceNow (CRITICAL=1 … PLANNING=5), rather than a
// second hand-maintained table that could drift from it. An elevation is
// therefore a strictly decreasing key. A value outside that map is not treated
// as an elevation at all: an unrecognised priority is not evidence of anything.
func incidentPriorityElevation(before, after domain.IncidentView) (oldP, newP string, ok bool) {
	if before.Priority == nil || after.Priority == nil {
		return "", "", false
	}
	oldP, newP = *before.Priority, *after.Priority
	if oldP == newP {
		return "", "", false
	}
	oldKey, oldOK := snIncidentPriorityKeyMap[domain.IncidentPriority(oldP)]
	newKey, newOK := snIncidentPriorityKeyMap[domain.IncidentPriority(newP)]
	if !oldOK || !newOK || newKey >= oldKey {
		return "", "", false
	}
	return oldP, newP, true
}

// publishIncidentAcknowledged emits the signal that cancels a running call
// escalation for this incident.
func (s *snIncidentService) publishIncidentAcknowledged(ctx context.Context, incidentID, prev, next string) {
	publishIncidentAcknowledgedEvent(ctx, s.publisher, incidentID, prev, next)
}

// publishIncidentAcknowledgedEvent is publishIncidentAcknowledged for any data source. A nil
// publisher publishes nothing.
func publishIncidentAcknowledgedEvent(ctx context.Context, publisher EventPublisherService, incidentID, prev, next string) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishIncidentEscalationSignalTimeout)
	defer cancel()

	payload, err := json.Marshal(events.IncidentAcknowledgedPayload{
		PreviousState: prev,
		NewState:      next,
	})
	if err != nil {
		slog.ErrorContext(ctx, "update incident: encode incident.acknowledged payload failed", "incidentId", incidentID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeIncidentAcknowledged, incidentID, payload); err != nil {
		// Not logging err itself, same reasoning as publishIncidentCreated:
		// it can carry raw Event Hub client detail.
		slog.ErrorContext(ctx, "update incident: publish incident.acknowledged failed", "incidentId", incidentID)
	}
}

// publishIncidentStopSignals sends the two events that stop a running call escalation,
// incident.acknowledged (it left NEW) and incident.assigned (an engineer took it), from the
// incident before and after an update -- the Postgres counterpart of publishEscalationSignals'
// stop half. Without them an incident created in Postgres (an alert-born SRE incident) pages
// every rung even after somebody has it. before without an ID means no baseline: nothing is sent.
func publishIncidentStopSignals(ctx context.Context, publisher EventPublisherService, req domain.UpdateIncidentRequest, before, after domain.IncidentView) {
	if publisher == nil || before.ID == nil {
		return
	}
	if req.State != nil {
		if prev, next, ok := incidentStateTransition(before, after); ok {
			publishIncidentAcknowledgedEvent(ctx, publisher, req.ID, prev, next)
		}
	}
	if req.AssignedEngineerID != nil {
		if assignee, ok := incidentAssignment(before, after); ok {
			publishIncidentAssignedEvent(ctx, publisher, req.ID, assignee, after)
		}
	}
}

// publishIncidentPriorityElevated emits the second trigger that starts a call
// escalation, keyed by the NEW priority — the escalation timings are defined
// per priority, so the consumer schedules against what the incident is now.
func (s *snIncidentService) publishIncidentPriorityElevated(
	ctx context.Context, incidentID, oldP, newP string, after domain.IncidentView,
) {
	ctx, cancel := context.WithTimeout(ctx, publishIncidentEscalationSignalTimeout)
	defer cancel()

	title := ""
	if after.Subject != nil {
		title = *after.Subject
	}
	event := events.IncidentPriorityElevatedPayload{
		OldPriority: oldP,
		NewPriority: newP,
		Title:       title,
		// ElevatedAt is "now" rather than a field off the incident: the PATCH
		// that caused this elevation has just been applied, and this is the
		// instant the ladder's own offsets should run from. updatedOn would
		// be the same moment but rendered in ServiceNow's own format, and
		// depends on the response carrying it.
		ElevatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if after.Number != nil {
		event.Number = *after.Number
	}
	if after.AssignmentGroup != nil {
		event.Team = after.AssignmentGroup.Name
	}
	payload, err := json.Marshal(event)
	if err != nil {
		slog.ErrorContext(ctx, "sn update incident: encode incident.priority_elevated payload failed", "incidentId", incidentID, "error", err)
		return
	}
	if err := s.publisher.Publish(ctx, events.TypeIncidentPriorityElevated, incidentID, payload); err != nil {
		slog.ErrorContext(ctx, "sn update incident: publish incident.priority_elevated failed", "incidentId", incidentID)
	}
}

// SearchIncidentActivities returns the activity feed for an incident. Confirmed by the
// team as a real, distinct endpoint from the case one (both are built on the same
// underlying activity-search mechanism), though this exact request/response shape has
// not been exercised against a live response.
func (s *snIncidentService) SearchIncidentActivities(ctx context.Context, req domain.SearchIncidentActivitiesRequest) (domain.SearchIncidentActivitiesResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchIncidentActivitiesResponse{}, err
	}
	if err := validateUUIDs("id", []string{req.IncidentID}); err != nil {
		return domain.SearchIncidentActivitiesResponse{}, err
	}

	token := middleware.UserIDTokenFromContext(ctx)

	payload := snSearchActivitiesPayload{
		Pagination:          snProjectPagination{Limit: req.Pagination.Limit, Offset: req.Pagination.Offset},
		IncludeFieldChanges: req.IncludeFieldChanges,
	}

	raw, err := s.client.Post(ctx, "/incidents/"+uuidToSysid(req.IncidentID)+"/activities/search", token, payload)
	if err != nil {
		return domain.SearchIncidentActivitiesResponse{}, err
	}

	var snResp snSearchActivitiesResponse
	if err := json.Unmarshal(raw, &snResp); err != nil {
		return domain.SearchIncidentActivitiesResponse{}, fmt.Errorf("sn search incident activities: parse response: %w", err)
	}

	activities, err := mapSNActivitiesToDomain(snResp.Activity)
	if err != nil {
		return domain.SearchIncidentActivitiesResponse{}, fmt.Errorf("sn search incident activities: %w", err)
	}

	total := snResp.TotalRecords
	return domain.SearchIncidentActivitiesResponse{
		Activity: activities,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
		HasMore:  req.Pagination.Offset+len(activities) < total,
	}, nil
}

// snHandOffIncidentPayload is the Choreo POST /incidents/{id}/specialist-handoffs request body.
type snHandOffIncidentPayload struct {
	ReasonCode        string  `json:"reasonCode"`
	EscalationTeam    *string `json:"escalationTeam,omitempty"`
	CreateGithubIssue *bool   `json:"createGithubIssue,omitempty"`
}

// snIncidentSpecialistHandoffTask mirrors the Choreo handoff response's "handoff.task" object.
type snIncidentSpecialistHandoffTask struct {
	ID      string `json:"id"`
	Number  string `json:"number"`
	Subject string `json:"subject"`
}

// snIncidentSpecialistHandoffGithubIssue mirrors the Choreo handoff response's
// "handoff.githubIssue" object, present only when creation was requested and succeeded.
type snIncidentSpecialistHandoffGithubIssue struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	Repo   string `json:"repo"`
}

// snHandOffIncidentResponse mirrors the Choreo POST /incidents/{id}/specialist-handoffs response.
type snHandOffIncidentResponse struct {
	Message string `json:"message"`
	Handoff struct {
		AssignmentGroup         snIncidentEntityRef                     `json:"assignmentGroup"`
		PreviousAssignmentGroup *snIncidentEntityRef                    `json:"previousAssignmentGroup"`
		ReasonCode              string                                  `json:"reasonCode"`
		ReasonDescription       string                                  `json:"reasonDescription"`
		EscalationTeam          *string                                 `json:"escalationTeam"`
		Task                    snIncidentSpecialistHandoffTask         `json:"task"`
		GithubIssue             *snIncidentSpecialistHandoffGithubIssue `json:"githubIssue"`
		GithubIssueError        *string                                 `json:"githubIssueError"`
		Incident                snGetIncidentResponse                   `json:"incident"`
	} `json:"handoff"`
}

// HandOffIncidentToSpecialist implements IncidentService by calling the Choreo
// POST /incidents/{id}/specialist-handoffs operation. Deliberately not routed through any
// case-escalation code path: this is a distinct contract sharing no vocabulary with it.
func (s *snIncidentService) HandOffIncidentToSpecialist(ctx context.Context, req domain.HandOffIncidentToSpecialistRequest) (domain.HandOffIncidentToSpecialistResponse, error) {
	if err := validateHandOffRequest(req); err != nil {
		return domain.HandOffIncidentToSpecialistResponse{}, err
	}
	// The default groups' keys are ServiceNow's "no team".
	if req.EscalationTeam != nil && (*req.EscalationTeam == snChoreoSpecialOpsTeam || *req.EscalationTeam == snAsgardeoSpecialOpsTeam) {
		req.EscalationTeam = nil
	}
	if req.EscalationTeam != nil && !validIncidentSpecialistHandoffEscalationTeam[*req.EscalationTeam] {
		return domain.HandOffIncidentToSpecialistResponse{}, &apierror.ValidationError{Msg: "invalid escalationTeam: " + string(*req.EscalationTeam)}
	}

	token := middleware.UserIDTokenFromContext(ctx)

	payload := snHandOffIncidentPayload{
		ReasonCode:        string(req.ReasonCode),
		CreateGithubIssue: req.CreateGithubIssue,
	}
	if req.EscalationTeam != nil {
		v := string(*req.EscalationTeam)
		payload.EscalationTeam = &v
	}

	raw, err := s.client.Post(ctx, "/incidents/"+uuidToSysid(req.IncidentID)+"/specialist-handoffs", token, payload)
	if err != nil {
		return domain.HandOffIncidentToSpecialistResponse{}, err
	}

	var snResp snHandOffIncidentResponse
	if err := json.Unmarshal(raw, &snResp); err != nil {
		return domain.HandOffIncidentToSpecialistResponse{}, fmt.Errorf("sn hand off incident to specialist: parse response: %w", err)
	}

	result := domain.IncidentSpecialistHandoffResult{
		AssignmentGroup: domain.EntityRef{
			ID: sysidToUUID(snResp.Handoff.AssignmentGroup.ID), Name: snResp.Handoff.AssignmentGroup.Name,
		},
		ReasonCode:        domain.IncidentSpecialistHandoffReasonCode(snResp.Handoff.ReasonCode),
		ReasonDescription: snResp.Handoff.ReasonDescription,
		Task: domain.IncidentSpecialistHandoffTask{
			ID:      sysidToUUID(snResp.Handoff.Task.ID),
			Number:  snResp.Handoff.Task.Number,
			Subject: snResp.Handoff.Task.Subject,
		},
		GithubIssueError: snResp.Handoff.GithubIssueError,
		Incident:         mapSNIncidentToView(snResp.Handoff.Incident),
	}
	if snResp.Handoff.PreviousAssignmentGroup != nil {
		result.PreviousAssignmentGroup = &domain.EntityRef{
			ID: sysidToUUID(snResp.Handoff.PreviousAssignmentGroup.ID), Name: snResp.Handoff.PreviousAssignmentGroup.Name,
		}
	}
	if snResp.Handoff.EscalationTeam != nil {
		v := domain.IncidentSpecialistHandoffEscalationTeam(*snResp.Handoff.EscalationTeam)
		result.EscalationTeam = &v
	}
	if snResp.Handoff.GithubIssue != nil {
		result.GithubIssue = &domain.IncidentSpecialistHandoffGithubIssue{
			URL: snResp.Handoff.GithubIssue.URL, Number: snResp.Handoff.GithubIssue.Number, Repo: snResp.Handoff.GithubIssue.Repo,
		}
	}

	return domain.HandOffIncidentToSpecialistResponse{Message: snResp.Message, Handoff: result}, nil
}

// snServiceScanMaxPages bounds scanSNServices at 40 pages of maxLimit (2,000
// services).
const snServiceScanMaxPages = 40

// scanSNServices pages through ServiceNow's services, calling visit on each
// until it returns true; stopped reports whether it did.
//
// *** IT SCANS, BECAUSE IT HAS TO. *** ServiceNow's POST /services/search
// filters on `name CONTAINS searchQuery` only -- there is no lookup by sys_id
// and no filter by support group -- so a service, or the services a group
// supports, are found by paging through cmdb_ci_service.
//
// *** ONLY A COMPLETE SCAN MAY CONCLUDE "NOT THERE". *** A short page means
// ServiceNow has no more services, so stopped=false then is an answer.
// Running out of pages proves nothing -- what is looked for may simply be
// further on -- so that is an error, never a silent "not found": an incident
// created unassigned, or refused a group it may have, would be wrong.
// what names the lookup in that error.
func scanSNServices(ctx context.Context, client *integrationservice.Client, token, what string, visit func(snITService) bool) (bool, error) {
	for page := 0; page < snServiceScanMaxPages; page++ {
		payload := snITServiceSearchPayload{Pagination: snProjectPagination{Limit: maxLimit, Offset: page * maxLimit}}
		raw, err := client.Post(ctx, "/services/search", token, payload)
		if err != nil {
			return false, fmt.Errorf("%s: %w", what, err)
		}
		var resp snITServicesResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return false, fmt.Errorf("sn services: parse response: %w", err)
		}
		for _, svc := range resp.Services {
			if visit(svc) {
				return true, nil
			}
		}
		if len(resp.Services) < maxLimit {
			return false, nil
		}
	}
	return false, fmt.Errorf("%s: inconclusive after the first %d ServiceNow services; raise snServiceScanMaxPages",
		what, snServiceScanMaxPages*maxLimit)
}

// assignmentGroupLookups reads ServiceNow's own services for
// resolveAssignmentGroup (DATA_SOURCE=servicenow), with the caller's token.
//
// The support-group set here is the support groups seen across ServiceNow's
// services: the service list carries no group's active flag, so unlike
// Postgres it cannot leave out an inactive group (ServiceNow itself refuses
// an inactive group on the create, if it does).
func (s *snIncidentService) assignmentGroupLookups(token string) assignmentGroupLookups {
	return assignmentGroupLookups{
		supportGroupOf: func(ctx context.Context, serviceID string) (repository.ServiceSupportGroup, error) {
			return snSupportGroupOfService(ctx, s.client, token, serviceID)
		},
		isSupportGroup: func(ctx context.Context, groupID string) (bool, error) {
			want := uuidToSysid(groupID)
			for _, extra := range s.extraGroupIDs {
				if strings.EqualFold(uuidToSysid(extra), want) {
					return true, nil
				}
			}
			return scanSNServices(ctx, s.client, token, "checking whether group "+groupID+" supports a service",
				func(svc snITService) bool {
					return svc.SupportGroup != nil && strings.EqualFold(svc.SupportGroup.ID, want)
				})
		},
	}
}

// snSupportGroupOfService finds a service in ServiceNow's list and returns its
// name and support group; Found is false when a complete scan did not see it.
func snSupportGroupOfService(ctx context.Context, client *integrationservice.Client, token, serviceID string) (repository.ServiceSupportGroup, error) {
	want := uuidToSysid(strings.TrimSpace(serviceID))
	var out repository.ServiceSupportGroup
	_, err := scanSNServices(ctx, client, token, "looking up the support group of service "+serviceID,
		func(svc snITService) bool {
			if !strings.EqualFold(svc.ID, want) {
				return false
			}
			out.Found = true
			if svc.Name != nil {
				out.ServiceName = *svc.Name
			}
			if svc.SupportGroup != nil && svc.SupportGroup.ID != "" {
				out.GroupID = sysidToUUID(svc.SupportGroup.ID)
				out.GroupName = svc.SupportGroup.Label
			}
			return true
		})
	if err != nil {
		return repository.ServiceSupportGroup{}, err
	}
	return out, nil
}

// GetIncidentCreateDefaults implements IncidentService for ServiceNow: the
// default service and its support group, read from ServiceNow's services.
func (s *snIncidentService) GetIncidentCreateDefaults(ctx context.Context) (domain.IncidentCreateDefaults, error) {
	return incidentCreateDefaults(ctx, s.defaultServiceID, s.assignmentGroupLookups(middleware.UserIDTokenFromContext(ctx)))
}
