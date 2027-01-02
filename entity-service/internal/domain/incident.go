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

// IncidentPriority represents the priority level of an incident.
type IncidentPriority string

const (
	IncidentPriorityCritical IncidentPriority = "CRITICAL"
	IncidentPriorityHigh     IncidentPriority = "HIGH"
	IncidentPriorityModerate IncidentPriority = "MODERATE"
	IncidentPriorityLow      IncidentPriority = "LOW"
	IncidentPriorityPlanning IncidentPriority = "PLANNING"
)

// IncidentState represents the workflow state of an incident.
type IncidentState string

const (
	IncidentStateNew        IncidentState = "NEW"
	IncidentStateInProgress IncidentState = "IN_PROGRESS"
	IncidentStateOnHold     IncidentState = "ON_HOLD"
	IncidentStateResolved   IncidentState = "RESOLVED"
	IncidentStateClosed     IncidentState = "CLOSED"
	IncidentStateCancelled  IncidentState = "CANCELLED"
)

// Ends reports whether an incident in this state is over (resolved, closed or
// cancelled): no outage may stay open under it.
func (s IncidentState) Ends() bool {
	return s == IncidentStateResolved || s == IncidentStateClosed || s == IncidentStateCancelled
}

// IncidentCategory represents the category of an incident.
type IncidentCategory string

const (
	IncidentCategoryInquiry             IncidentCategory = "INQUIRY"
	IncidentCategoryServiceInterruption IncidentCategory = "SERVICE_INTERRUPTION"
	IncidentCategorySecurity            IncidentCategory = "SECURITY"
)

// IncidentSubcategory represents the subcategory of an incident.
type IncidentSubcategory string

const (
	IncidentSubcategoryDHCP                  IncidentSubcategory = "DHCP"
	IncidentSubcategoryOracle                IncidentSubcategory = "ORACLE"
	IncidentSubcategoryCPU                   IncidentSubcategory = "CPU"
	IncidentSubcategoryKeyboard              IncidentSubcategory = "KEYBOARD"
	IncidentSubcategoryDOSDDOS               IncidentSubcategory = "DOS_DDOS"
	IncidentSubcategoryPrivilegeEscalations  IncidentSubcategory = "PRIVILEGE_ESCALATIONS"
	IncidentSubcategoryThreatIntelligence    IncidentSubcategory = "THREAT_INTELLIGENCE"
	IncidentSubcategoryScansAndProbes        IncidentSubcategory = "SCANS_AND_PROBES"
	IncidentSubcategoryApplicationSecurity   IncidentSubcategory = "APPLICATION_SECURITY"
	IncidentSubcategoryConfigChangeRequest   IncidentSubcategory = "CONFIG_CHANGE_REQUEST"
	IncidentSubcategoryIPAddress             IncidentSubcategory = "IP_ADDRESS"
	IncidentSubcategoryFullOutage            IncidentSubcategory = "FULL_OUTAGE"
	IncidentSubcategorySQLServer             IncidentSubcategory = "SQL_SERVER"
	IncidentSubcategorySlowness              IncidentSubcategory = "SLOWNESS"
	IncidentSubcategoryMemory                IncidentSubcategory = "MEMORY"
	IncidentSubcategoryMouse                 IncidentSubcategory = "MOUSE"
	IncidentSubcategoryPrivacy               IncidentSubcategory = "PRIVACY"
	IncidentSubcategoryDataBreach            IncidentSubcategory = "DATA_BREACH"
	IncidentSubcategorySystemCompromises     IncidentSubcategory = "SYSTEM_COMPROMISES"
	IncidentSubcategoryDNS                   IncidentSubcategory = "DNS"
	IncidentSubcategoryOS                    IncidentSubcategory = "OS"
	IncidentSubcategoryDisk                  IncidentSubcategory = "DISK"
	IncidentSubcategoryVPN                   IncidentSubcategory = "VPN"
	IncidentSubcategoryMalware               IncidentSubcategory = "MALWARE"
	IncidentSubcategoryVulnerability         IncidentSubcategory = "VULNERABILITY"
	IncidentSubcategoryUnauthorizedAccess    IncidentSubcategory = "UNAUTHORIZED_ACCESS"
	IncidentSubcategoryIdentityProtection    IncidentSubcategory = "IDENTITY_PROTECTION"
	IncidentSubcategoryPhishing              IncidentSubcategory = "PHISHING"
	IncidentSubcategoryImproperConfiguration IncidentSubcategory = "IMPROPER_CONFIGURATION"
	IncidentSubcategoryInformationRequest    IncidentSubcategory = "INFORMATION_REQUEST"
	IncidentSubcategoryDB2                   IncidentSubcategory = "DB2"
	IncidentSubcategoryPartialOutage         IncidentSubcategory = "PARTIAL_OUTAGE"
	IncidentSubcategoryEmail                 IncidentSubcategory = "EMAIL"
	IncidentSubcategoryMonitor               IncidentSubcategory = "MONITOR"
	IncidentSubcategoryWireless              IncidentSubcategory = "WIRELESS"
)

// IncidentContactType represents the contact type of an incident.
type IncidentContactType string

const (
	IncidentContactTypeSelfService   IncidentContactType = "SELF_SERVICE"
	IncidentContactTypeEmail         IncidentContactType = "EMAIL"
	IncidentContactTypeWalkIn        IncidentContactType = "WALK_IN"
	IncidentContactTypeAzure         IncidentContactType = "AZURE"
	IncidentContactTypeEmailInternal IncidentContactType = "EMAIL_INTERNAL"
	IncidentContactTypeSite247       IncidentContactType = "SITE_247"
	IncidentContactTypeDirect        IncidentContactType = "DIRECT"
	IncidentContactTypePhone         IncidentContactType = "PHONE"
	IncidentContactTypeSentinel      IncidentContactType = "SENTINEL"
	IncidentContactTypeVirtualAgent  IncidentContactType = "VIRTUAL_AGENT"
	IncidentContactTypeChat          IncidentContactType = "CHAT"
	IncidentContactTypeEmailExternal IncidentContactType = "EMAIL_EXTERNAL"
)

// IncidentImpact represents the impact level of an incident.
type IncidentImpact string

const (
	IncidentImpactHigh   IncidentImpact = "HIGH"
	IncidentImpactMedium IncidentImpact = "MEDIUM"
	IncidentImpactLow    IncidentImpact = "LOW"
)

// IncidentUrgency represents the urgency level of an incident.
type IncidentUrgency string

const (
	IncidentUrgencyHigh   IncidentUrgency = "HIGH"
	IncidentUrgencyMedium IncidentUrgency = "MEDIUM"
	IncidentUrgencyLow    IncidentUrgency = "LOW"
)

// IncidentResolutionCode represents the resolution code recorded when closing an incident.
// A friendly domain key, mapped to the data source's own close-code value via
// snIncidentResolutionCodeKeyMap before being sent downstream -- same convention as
// IncidentCategory/IncidentImpact/etc.
type IncidentResolutionCode string

const (
	IncidentResolutionCodeSolvedWorkaround         IncidentResolutionCode = "SOLVED_WORKAROUND"
	IncidentResolutionCodeSolvedPermanently        IncidentResolutionCode = "SOLVED_PERMANENTLY"
	IncidentResolutionCodeNotSolvedNotReproducible IncidentResolutionCode = "NOT_SOLVED_NOT_REPRODUCIBLE"
	IncidentResolutionCodeFalseAlarm               IncidentResolutionCode = "FALSE_ALARM"
	IncidentResolutionCodeDuplicate                IncidentResolutionCode = "DUPLICATE"
	IncidentResolutionCodeNotActionable            IncidentResolutionCode = "NOT_ACTIONABLE"
)

// CreateIncidentRequest is the input for POST /incidents.
type CreateIncidentRequest struct {
	CallerID            string               `json:"callerId"`
	Category            IncidentCategory     `json:"category"`
	Subcategory         *IncidentSubcategory `json:"subcategory,omitempty"`
	ServiceID           string               `json:"serviceId"`
	ServiceOfferingID   *string              `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string              `json:"configurationItemId,omitempty"`
	ContactType         *IncidentContactType `json:"contactType,omitempty"`
	Impact              IncidentImpact       `json:"impact"`
	Urgency             IncidentUrgency      `json:"urgency"`
	// AssignmentGroupID is optional. The incident service decides the group
	// once, before either create path runs (resolveAssignmentGroup), the same
	// way for every caller:
	//   - sent: used if it is an active group that is the support group of at
	//     least one service, else 400 (blank counts as not sent);
	//   - not sent: the service's support group;
	//   - the service has none: the support group of the default service
	//     (INCIDENT_DEFAULT_SERVICE_ID), logged as a warning;
	//   - no default group either: unassigned, logged as an error.
	// A creation work note records which of these chose the group.
	AssignmentGroupID  *string  `json:"assignmentGroupId,omitempty"`
	AssignedEngineerID *string  `json:"assignedEngineerId,omitempty"`
	Subject            string   `json:"subject"`
	WatchList          []string `json:"watchList,omitempty"`
	AdditionalComments *string  `json:"additionalComments,omitempty"`
	WorkNotes          *string  `json:"workNotes,omitempty"`
	ParentID           *string  `json:"parentId,omitempty"`
	ParentIncidentID   *string  `json:"parentIncidentId,omitempty"`
	ChangeRequestID    *string  `json:"changeRequestId,omitempty"`
	ProblemID          *string  `json:"problemId,omitempty"`
	CausedByID         *string  `json:"causedById,omitempty"`
	// CorrelationID is an optional caller-supplied external-system key, stored
	// on ServiceNow's stock `correlation_id` field. Lets a monitoring
	// integration find an incident it already created (SearchIncidentsFilters.
	// CorrelationID) without depending on free-text search over Subject or
	// WorkNotes, and without exposing an internal dedup tag in either of
	// those human-visible fields.
	CorrelationID *string `json:"correlationId,omitempty"`
	// Environment is an optional caller-supplied label (e.g. "Staging",
	// "Production") identifying the environment the source alert fired
	// against. Maps to ServiceNow's own custom incident.u_enviroment field
	// (max length 40; name kept as ServiceNow spells it, misspelling
	// included). Also persisted on this service's own Postgres incident row.
	Environment *string `json:"environment,omitempty"`
	// SuppressPaging marks incident.created so csm-notification-service places no call and starts no call ladder for
	// it. Set only in process, by the smart incident flow while ALERT_SMART_INCIDENT_BY_CALL is off: a smart incident
	// groups alerts whose own incidents already paged. Never read from a request body.
	SuppressPaging bool `json:"-"`
}

// IncidentCreateDefaults is the output for GET /incidents/create-defaults:
// what POST /incidents falls back to when the incident's service has no
// support group. DefaultServiceID is INCIDENT_DEFAULT_SERVICE_ID (null when
// unset); DefaultGroup is that service's support group (null when the
// variable is unset, the service does not exist or it has no support group).
type IncidentCreateDefaults struct {
	DefaultServiceID *string    `json:"defaultServiceId"`
	DefaultGroup     *EntityRef `json:"defaultGroup"`
}

// CreateIncidentResponse is the output for POST /incidents.
type CreateIncidentResponse struct {
	Message  string `json:"message"`
	Incident struct {
		ID        string `json:"id"`
		Number    string `json:"number"`
		CreatedOn string `json:"createdOn"`
		CreatedBy string `json:"createdBy"`
		// Priority is derived from impact x urgency (ServiceNow's priority lookup), e.g. CRITICAL.
		Priority string `json:"priority,omitempty"`
	} `json:"incident"`
}

// UpdateIncidentRequest is the input for PATCH /incidents/{id}. All fields are optional,
// but at least one must be provided.
type UpdateIncidentRequest struct {
	ID             string                  `json:"-"`
	Subject        *string                 `json:"subject,omitempty"`
	Priority       *IncidentPriority       `json:"priority,omitempty"`
	State          *IncidentState          `json:"state,omitempty"`
	Category       *IncidentCategory       `json:"category,omitempty"`
	Subcategory    *IncidentSubcategory    `json:"subcategory,omitempty"`
	ContactType    *IncidentContactType    `json:"contactType,omitempty"`
	Impact         *IncidentImpact         `json:"impact,omitempty"`
	Urgency        *IncidentUrgency        `json:"urgency,omitempty"`
	ResolutionCode *IncidentResolutionCode `json:"resolutionCode,omitempty"`
	ParentID       *string                 `json:"parentId,omitempty"`
	// ParentIncidentID: nil leaves the parent incident as it is, a non-nil
	// pointer holding nil (an explicit `null`) clears it, as Environment.
	// See UnmarshalJSON.
	ParentIncidentID    **string  `json:"parentIncidentId,omitempty"`
	AssignmentGroupID   *string   `json:"assignmentGroupId,omitempty"`
	AssignedEngineerID  *string   `json:"assignedEngineerId,omitempty"`
	ServiceID           *string   `json:"serviceId,omitempty"`
	ServiceOfferingID   *string   `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string   `json:"configurationItemId,omitempty"`
	ChangeRequestID     *string   `json:"changeRequestId,omitempty"`
	ProblemID           *string   `json:"problemId,omitempty"`
	CausedByID          *string   `json:"causedById,omitempty"`
	ResolvedByID        *string   `json:"resolvedById,omitempty"`
	ResolutionNotes     *string   `json:"resolutionNotes,omitempty"`
	IncidentReport      *string   `json:"incidentReport,omitempty"`
	AdditionalComments  *string   `json:"additionalComments,omitempty"`
	WorkNotes           *string   `json:"workNotes,omitempty"`
	WatchList           *[]string `json:"watchList,omitempty"`
	// AddWatchers and RemoveWatchers change the watch list by delta (platform
	// user UUIDs) instead of replacing it: they are applied in the update's own
	// transaction against the list stored at that moment, so a caller working
	// from a stale copy cannot drop a watcher someone else added since it
	// loaded the incident (WatchList can, as it replaces the whole list).
	// Adding someone already watching and removing someone not watching are
	// no-ops, and removing the last watcher is allowed. They may be sent
	// together, and with the record's other fields, but not with WatchList,
	// and a user may not be in both. PostgreSQL data source only.
	AddWatchers    []string `json:"addWatchers,omitempty"`
	RemoveWatchers []string `json:"removeWatchers,omitempty"`
	// CloseOutages names the open outages of this incident to close in the same
	// transaction as the state change, each at its own end time. Only valid
	// with a state of RESOLVED, CLOSED or CANCELLED. An incident cannot be
	// ended while one of its outages is still open, so every open outage has
	// to be listed here (or closed beforehand), or the update is refused with
	// a 409 naming the outage.
	CloseOutages []IncidentOutageClose `json:"closeOutages,omitempty"`
	// Environment: see CreateIncidentRequest.Environment doc comment. Double
	// pointer distinguishes "omitted" (nil) from an explicit `null` clear
	// (non-nil outer, nil inner) from a new value (non-nil, non-nil) -- a
	// single *string can't tell omitted apart from explicit null on decode,
	// same convention as ChangeRequest's CustomerGroupID. encoding/json alone
	// decodes a `null` as omitted; UnmarshalJSON is what makes it a clear.
	Environment **string `json:"environment"`
}

// IncidentOutageClose is one entry of UpdateIncidentRequest.CloseOutages.
// End is when service recovered (RFC3339 or "YYYY-MM-DD HH:mm:ss", like an
// outage's own begin and end); omitted means now.
type IncidentOutageClose struct {
	OutageID string  `json:"outageId"`
	End      *string `json:"end,omitempty"`
}

// UpdateIncidentResponse is the output for PATCH /incidents/{id}.
type UpdateIncidentResponse struct {
	Message  string       `json:"message"`
	Incident IncidentView `json:"incident"`
}

// IncidentWatchListItem represents a user on the incident watch list.
type IncidentWatchListItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// IncidentProjectRef is an incident's linked project: EntityRef's id/name plus
// the project's own `key` column and its derived SubscriptionType (see that
// type's own doc comment -- the same project_type.name -> SubscriptionType
// mapping ProjectView.SubscriptionType already uses, via the repository's own
// projectTypeNameToSubscriptionType). CaseView.ProjectDetails (a plain
// EntityRef) carries only id/name because nothing downstream of it needs
// either; this one does -- see IncidentView.Project's own doc comment.
//
// Name is a pointer because project.name is nullable in the schema (unlike
// project.key, which is NOT NULL UNIQUE): a linked project with no name
// serialises as `"name": null` rather than an empty string that looks like
// a real, blank name.
type IncidentProjectRef struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
	Key  string  `json:"key"`
	// SubscriptionType is nil (JSON null) when the project has no project
	// type recorded (project.project_type_id is nullable), so "no type" is
	// not collapsed into an empty string.
	SubscriptionType *SubscriptionType `json:"subscriptionType"`
}

// IncidentView is the full detail representation returned by GET /incidents/{id}.
type IncidentView struct {
	ID                *string    `json:"id"`
	Number            *string    `json:"number"`
	OpenedOn          *string    `json:"openedOn"`
	Subject           *string    `json:"subject"`
	Caller            *EntityRef `json:"caller"`
	Priority          *string    `json:"priority"`
	State             *string    `json:"state"`
	Category          *string    `json:"category"`
	Subcategory       *string    `json:"subcategory"`
	Parent            *EntityRef `json:"parent"`
	ParentIncident    *EntityRef `json:"parentIncident"`
	AssignmentGroup   *EntityRef `json:"assignmentGroup"`
	AssignedTo        *EntityRef `json:"assignedTo"`
	Service           *EntityRef `json:"service"`
	ServiceOffering   *EntityRef `json:"serviceOffering"`
	ConfigurationItem *EntityRef `json:"configurationItem"`
	// Project is the incident's linked project (id, name, key), resolved via
	// work_item.project_id -- the same column every other work_item type
	// already carries, incident included (incident.id = work_item.id). Nil
	// when the incident has no project linked, a valid pre-existing state
	// (same as CaseView.ProjectDetails). Added so apps/csm-portal/backend's
	// project-scoped incident-comment restriction can match an incident to
	// its project's key without a second lookup -- see that repo's own
	// CLAUDE.md for the consumer side.
	Project            *IncidentProjectRef     `json:"project"`
	ContactType        *string                 `json:"contactType"`
	Impact             *string                 `json:"impact"`
	Urgency            *string                 `json:"urgency"`
	Environment        *string                 `json:"environment"`
	ChangeRequest      *EntityRef              `json:"changeRequest"`
	Problem            *EntityRef              `json:"problem"`
	CausedBy           *EntityRef              `json:"causedBy"`
	AdditionalComments *string                 `json:"additionalComments"`
	WorkNotes          *string                 `json:"workNotes"`
	WatchList          []IncidentWatchListItem `json:"watchList"`
	// LinkedServiceRequests lists any service-request cases whose parent points to this
	// incident.
	LinkedServiceRequests []LinkedServiceRequestRef `json:"linkedServiceRequests"`
	CreatedOn             string                    `json:"createdOn"`
	CreatedBy             string                    `json:"createdBy"`
	UpdatedOn             string                    `json:"updatedOn"`
	UpdatedBy             string                    `json:"updatedBy"`
	// Resolution fields — populated only for resolved/closed ServiceNow incidents.
	ResolutionCode  *string `json:"resolutionCode"`
	ResolutionNotes *string `json:"resolutionNotes"`
	ResolvedBy      *string `json:"resolvedBy"`
	ResolvedOn      *string `json:"resolvedOn"`
	// ClosedOn / ClosedBy are when the incident entered Closed and who it is
	// attributed to (the closer's name), read from incident.closed_on /
	// closed_by_id (migration 0273) on the Postgres data sources. Null for an
	// incident closed before that migration, and when incidents are not read from
	// Postgres (DATA_SOURCE=servicenow).
	ClosedOn *string `json:"closedOn"`
	ClosedBy *string `json:"closedBy"`
	// ResolvedWithParent is true when the incident was resolved because its
	// parent incident was (ServiceNow's "Update Child Incidents" rule, ported
	// to UpdateIncidentLifecycle), and false once it is resolved on its own.
	// Always false on the ServiceNow data source.
	ResolvedWithParent bool    `json:"resolvedWithParent"`
	IncidentReport     *string `json:"incidentReport"`
	// Description is ServiceNow's incident.description field (separate from Subject, which
	// maps to the shorter short_description), read from work_item.description -- the same
	// column every other work_item type already uses for its own long-form description.
	Description *string `json:"description"`
	// SpecialistHandoff is the derived summary of a specialist-group handoff, null when the
	// incident has never been handed off. Nothing is persisted for it: the backing data
	// source recomputes it at read time, so a handoff performed through its own native UI
	// reads identically to one performed through HandOffIncidentToSpecialist.
	SpecialistHandoff *IncidentSpecialistHandoffSummary `json:"specialistHandoff"`
	// CanHandOffToSpecialist is whether the "Escalate to specialist team"
	// action applies right now -- ServiceNow's canEscalateToSpecialOps, which
	// decides when the form loads whether to show the button: the incident
	// is In Progress, its service has a default specialist route, and it is
	// not already with that route's group. Nil when the data source does not
	// say (ServiceNow), so a caller keeps offering the action.
	CanHandOffToSpecialist *bool `json:"canHandOffToSpecialist,omitempty"`
}

// IncidentSpecialistHandoffReasonCode is why an incident could not be resolved through the
// runbook, supplied on a specialist handoff request.
type IncidentSpecialistHandoffReasonCode string

const (
	IncidentSpecialistHandoffReasonNoRunbook         IncidentSpecialistHandoffReasonCode = "no-runbook"
	IncidentSpecialistHandoffReasonRunbookNotWorking IncidentSpecialistHandoffReasonCode = "runbook-not-working"
)

// IncidentSpecialistHandoffEscalationTeam is a specialist sub-team; only meaningful when the
// incident routes to the specialist group family that has sub-teams, ignored otherwise.
type IncidentSpecialistHandoffEscalationTeam string

const (
	IncidentSpecialistHandoffTeamChoreoRuntime IncidentSpecialistHandoffEscalationTeam = "choreo-runtime-team"
	IncidentSpecialistHandoffTeamChoreoAPIM    IncidentSpecialistHandoffEscalationTeam = "choreo-apim-team"
)

// HandOffIncidentToSpecialistRequest is the input for
// POST /incidents/{id}/specialist-handoffs: hands the incident off to its specialist group in
// one atomic call -- moves the incident to the specialist group for its business service,
// clears the assignee, opens a runbook-gap task, and (by default) files an internal issue for
// the receiving team.
type HandOffIncidentToSpecialistRequest struct {
	IncidentID string `json:"-"`
	// ReasonCode is required: why the incident could not be resolved through the runbook.
	ReasonCode IncidentSpecialistHandoffReasonCode `json:"reasonCode"`
	// EscalationTeam is optional and only meaningful for a Choreo-routed handoff.
	EscalationTeam *IncidentSpecialistHandoffEscalationTeam `json:"escalationTeam,omitempty"`
	// CreateGithubIssue defaults to true upstream when omitted; set false to suppress the
	// internal issue, e.g. on a re-handoff or when one already exists.
	CreateGithubIssue *bool `json:"createGithubIssue,omitempty"`
}

// SpecialistHandoffTeam is a sub-team a specialist handoff can name: Key is
// sent as HandOffIncidentToSpecialistRequest.EscalationTeam, Label is shown.
type SpecialistHandoffTeam struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// SpecialistHandoffTeamsResponse is the response for GET /specialist-handoff-teams.
type SpecialistHandoffTeamsResponse struct {
	Teams []SpecialistHandoffTeam `json:"teams"`
}

// IncidentSpecialistHandoffTask is the runbook-gap task opened for the specialist team as
// part of a handoff.
type IncidentSpecialistHandoffTask struct {
	ID      string `json:"id"`
	Number  string `json:"number"`
	Subject string `json:"subject"`
}

// IncidentSpecialistHandoffGithubIssue is the internal issue filed for the receiving
// specialist team, present only when creation was requested and succeeded.
type IncidentSpecialistHandoffGithubIssue struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	Repo   string `json:"repo"`
}

// IncidentSpecialistHandoffResult is the "handoff" object within
// HandOffIncidentToSpecialistResponse.
type IncidentSpecialistHandoffResult struct {
	AssignmentGroup         EntityRef                                `json:"assignmentGroup"`
	PreviousAssignmentGroup *EntityRef                               `json:"previousAssignmentGroup"`
	ReasonCode              IncidentSpecialistHandoffReasonCode      `json:"reasonCode"`
	ReasonDescription       string                                   `json:"reasonDescription"`
	EscalationTeam          *IncidentSpecialistHandoffEscalationTeam `json:"escalationTeam"`
	Task                    IncidentSpecialistHandoffTask            `json:"task"`
	GithubIssue             *IncidentSpecialistHandoffGithubIssue    `json:"githubIssue"`
	// GithubIssueError explains why the internal issue could not be created, when creation
	// was requested but failed. The handoff itself still succeeds -- callers must surface
	// this rather than report a clean success when it is non-nil.
	GithubIssueError *string      `json:"githubIssueError"`
	Incident         IncidentView `json:"incident"`
}

// HandOffIncidentToSpecialistResponse is the response for
// POST /incidents/{id}/specialist-handoffs.
type HandOffIncidentToSpecialistResponse struct {
	Message string                          `json:"message"`
	Handoff IncidentSpecialistHandoffResult `json:"handoff"`
}

// IncidentSpecialistHandoffSummaryTask is the linked runbook-gap task referenced from
// IncidentSpecialistHandoffSummary.
type IncidentSpecialistHandoffSummaryTask struct {
	Number     string  `json:"number"`
	Subject    string  `json:"subject"`
	State      *string `json:"state"`
	StateLabel *string `json:"stateLabel"`
}

// IncidentSpecialistHandoffSummary is the derived summary of a specialist handoff, surfaced
// on IncidentView.SpecialistHandoff. Nothing is persisted for it: it is recomputed at read
// time from the incident's own journal, assignment group, and linked runbook task, so a
// handoff performed through the backing data source's own native UI reads identically to one
// performed through HandOffIncidentToSpecialist.
type IncidentSpecialistHandoffSummary struct {
	ReasonCode        IncidentSpecialistHandoffReasonCode      `json:"reasonCode"`
	ReasonDescription string                                   `json:"reasonDescription"`
	EscalationTeam    *IncidentSpecialistHandoffEscalationTeam `json:"escalationTeam"`
	HandedOffAt       string                                   `json:"handedOffAt"`
	HandedOffBy       *string                                  `json:"handedOffBy"`
	AssignmentGroup   EntityRef                                `json:"assignmentGroup"`
	Task              IncidentSpecialistHandoffSummaryTask     `json:"task"`
	GithubIssueURL    *string                                  `json:"githubIssueUrl"`
	// GithubIssueExpected is whether the incident's product files a GitHub
	// issue on a handoff: true only for a product with a repository in
	// SPECIALIST_HANDOFF_CONFIG. Absent when the summary comes from
	// ServiceNow.
	GithubIssueExpected *bool `json:"githubIssueExpected,omitempty"`
}
