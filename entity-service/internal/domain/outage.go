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

// ---------------------------------------------------------------------------
// Outages
// ---------------------------------------------------------------------------

// OutageType classifies an outage record. The backing data source keeps its
// list of choices live (configurable independently of this platform), but
// only these three are documented and supported today; an unrecognized
// value returned by the backing service is passed through as a plain label
// rather than mapped to one of these constants.
type OutageType string

const (
	OutageTypeOutage      OutageType = "outage"
	OutageTypeDegradation OutageType = "degradation"
	OutageTypePlanned     OutageType = "planned"
)

// OutageStatus is derived by the backing data source from whether an outage
// has an end time -- it is never stored or accepted as input.
type OutageStatus string

const (
	OutageStatusInProgress OutageStatus = "in_progress"
	OutageStatusResolved   OutageStatus = "resolved"
)

// OutageCommunicationChannel is the audience for a single outage communication
// entry. "external" is the only publishing channel: when the outage's
// configuration item resolves to a monitored cloud, an external communication
// is echoed verbatim on the public status page.
type OutageCommunicationChannel string

const (
	OutageCommunicationChannelExternal   OutageCommunicationChannel = "external"
	OutageCommunicationChannelInternal   OutageCommunicationChannel = "internal"
	OutageCommunicationChannelAdditional OutageCommunicationChannel = "additional"
)

// OutageSortField enumerates the columns available for sorting outage search results.
type OutageSortField string

const (
	OutageSortFieldBegin     OutageSortField = "begin"
	OutageSortFieldEnd       OutageSortField = "end"
	OutageSortFieldNumber    OutageSortField = "number"
	OutageSortFieldCreatedOn OutageSortField = "createdOn"
	OutageSortFieldUpdatedOn OutageSortField = "updatedOn"
)

// OutageSortOrder controls the sort direction for an outage search.
type OutageSortOrder string

const (
	OutageSortOrderAsc  OutageSortOrder = "asc"
	OutageSortOrderDesc OutageSortOrder = "desc"
)

// OutageSort specifies the sort field and direction for outage search results.
type OutageSort struct {
	Field OutageSortField `json:"field"`
	Order OutageSortOrder `json:"order"`
}

// OutageConfigurationItemRef is a compact reference to a configuration item as
// seen from an outage: it carries ClassName in addition to id/name because the
// publication-safety logic (see Outage.PublishesToStatusPage) depends on the
// CI's class, and callers benefit from seeing it without a second lookup.
type OutageConfigurationItemRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ClassName string `json:"className"`
}

// OutageIncidentRef is a compact reference to the incident an outage is linked to.
type OutageIncidentRef struct {
	ID               string  `json:"id"`
	Number           string  `json:"number"`
	ShortDescription string  `json:"shortDescription"`
	State            *string `json:"state"`
}

// Outage is the full outage representation returned on create, update, and
// search. PublishesToStatusPage and StatusPageCloud are computed by the
// backing data source, never stored, and must be surfaced exactly as
// received -- they are the only signal that an outage is publicly visible.
type Outage struct {
	ID                         string                       `json:"id"`
	Number                     string                       `json:"number"`
	Type                       *string                      `json:"type"`
	Status                     *string                      `json:"status"`
	Begin                      string                       `json:"begin"`
	End                        *string                      `json:"end"`
	Duration                   *string                      `json:"duration"`
	ShortDescription           string                       `json:"shortDescription"`
	ConfigurationItem          *OutageConfigurationItemRef  `json:"configurationItem"`
	Incident                   *OutageIncidentRef           `json:"incident"`
	AffectedConfigurationItems []OutageConfigurationItemRef `json:"affectedConfigurationItems"`
	PublishesToStatusPage      bool                         `json:"publishesToStatusPage"`
	StatusPageCloud            *string                      `json:"statusPageCloud"`
	// The two notification opt-ins and the two values the outage-communication
	// email prints. See CreateOutageRequest.NotifyInternalStakeholders.
	NotifyInternalStakeholders bool    `json:"notifyInternalStakeholders"`
	OutageCommunication        bool    `json:"outageCommunication"`
	Impact                     *string `json:"impact"`
	State                      *string `json:"state"`
	CreatedOn                  string  `json:"createdOn"`
	CreatedBy                  string  `json:"createdBy"`
	UpdatedOn                  string  `json:"updatedOn"`
	UpdatedBy                  string  `json:"updatedBy"`
}

// OutageCommunicationCounts summarizes the number of communication entries on
// an outage per channel. Only present on the single-outage detail view.
type OutageCommunicationCounts struct {
	External   int `json:"external"`
	Internal   int `json:"internal"`
	Additional int `json:"additional"`
}

// OutageDetail is the response for GET /outages/{id}: the full outage shape
// plus per-channel communication counts.
type OutageDetail struct {
	Outage
	CommunicationCounts OutageCommunicationCounts `json:"communicationCounts"`
}

// CreateOutageRequest is the input for POST /outages. Type, Begin, and
// ShortDescription are required. AcknowledgePublicPublication is required
// only when ConfigurationItemID resolves to a monitored cloud; the backing
// data source enforces that, not this layer.
type CreateOutageRequest struct {
	Type                         OutageType `json:"type"`
	Begin                        string     `json:"begin"`
	End                          *string    `json:"end,omitempty"`
	ShortDescription             string     `json:"shortDescription"`
	ConfigurationItemID          *string    `json:"configurationItemId,omitempty"`
	IncidentID                   *string    `json:"incidentId,omitempty"`
	ExternalCommunication        *string    `json:"externalCommunication,omitempty"`
	InternalCommunication        *string    `json:"internalCommunication,omitempty"`
	AcknowledgePublicPublication *bool      `json:"acknowledgePublicPublication,omitempty"`
	// *** THE TWO OPT-INS THE OUTAGE EMAILS ARE GATED ON. *** ServiceNow's
	// outage form has a checkbox for each, and its flows mail only for outages
	// someone ticked: NotifyInternalStakeholders drives the internal-stakeholder
	// notification (Declared/Update/Resolved), OutageCommunication drives the
	// SRE declaration/resolution pair. Omitted means false, as an unticked box.
	NotifyInternalStakeholders *bool `json:"notifyInternalStakeholders,omitempty"`
	OutageCommunication        *bool `json:"outageCommunication,omitempty"`
	// Impact and State are the "Impact:" and "Current Status:" lines of the
	// outage-communication email. Free text (40 characters, the column width):
	// ServiceNow's choice lists for them have not been captured.
	Impact *string `json:"impact,omitempty"`
	State  *string `json:"state,omitempty"`
	// AffectedConfigurationItemIDs are the service offerings this outage also
	// affects (ServiceNow's Affected CIs, cmdb_outage_ci_mtom). They drive the
	// status-page monitors and availability for each. Adding one that is on
	// the status page needs acknowledgePublicPublication, as the main CI does.
	AffectedConfigurationItemIDs []string `json:"affectedConfigurationItemIds,omitempty"`
}

// CreateOutageResponse is the response for POST /outages.
type CreateOutageResponse struct {
	Message string `json:"message"`
	Outage  Outage `json:"outage"`
}

// PatchOutageRequest is the input for PATCH /outages/{id}. At least one field
// must be provided. End uses a pointer-to-pointer to distinguish three states:
//   - nil outer pointer: field omitted -- leave end unchanged
//   - non-nil outer, nil inner (*End == nil): explicit null -- reopen the outage
//   - non-nil outer, non-nil inner: close (or move) the end time
//
// Closing an outage is done by setting End; there is no separate state field
// or close verb.
type PatchOutageRequest struct {
	ID                           string      `json:"-"`
	Type                         *OutageType `json:"type,omitempty"`
	Begin                        *string     `json:"begin,omitempty"`
	End                          **string    `json:"end"`
	ShortDescription             *string     `json:"shortDescription,omitempty"`
	ConfigurationItemID          *string     `json:"configurationItemId,omitempty"`
	IncidentID                   *string     `json:"incidentId,omitempty"`
	AcknowledgePublicPublication *bool       `json:"acknowledgePublicPublication,omitempty"`
	// See CreateOutageRequest. Omitted leaves a field alone; for Impact and
	// State an empty string clears it.
	NotifyInternalStakeholders *bool   `json:"notifyInternalStakeholders,omitempty"`
	OutageCommunication        *bool   `json:"outageCommunication,omitempty"`
	Impact                     *string `json:"impact,omitempty"`
	State                      *string `json:"state,omitempty"`
	// AffectedConfigurationItemIDs replaces the whole set when present ([]
	// clears it); omitted leaves it alone. Only newly added offerings that
	// publish need acknowledgePublicPublication.
	AffectedConfigurationItemIDs *[]string `json:"affectedConfigurationItemIds,omitempty"`
}

// PatchOutageResponse is the response for PATCH /outages/{id}.
type PatchOutageResponse struct {
	Message string `json:"message"`
	Outage  Outage `json:"outage"`
}

// SearchOutagesFilters holds the optional filter criteria for an outage search.
type SearchOutagesFilters struct {
	Types                []OutageType   `json:"types,omitempty"`
	Statuses             []OutageStatus `json:"statuses,omitempty"`
	ConfigurationItemIDs []string       `json:"configurationItemIds,omitempty"`
	IncidentIDs          []string       `json:"incidentIds,omitempty"`
	// BeginFrom/BeginTo bound the search window. When BeginFrom is omitted, the
	// backing data source defaults it to six months back and reports the
	// applied bound on SearchOutagesResponse -- the table is otherwise
	// dominated by a historical bulk load.
	BeginFrom     *string `json:"beginFrom,omitempty"`
	BeginTo       *string `json:"beginTo,omitempty"`
	PublishedOnly *bool   `json:"publishedOnly,omitempty"`
	SearchTerm    string  `json:"searchTerm,omitempty"`
}

// SearchOutagesRequest is the input for POST /outages/search.
type SearchOutagesRequest struct {
	Filters    SearchOutagesFilters `json:"filters"`
	SortBy     OutageSort           `json:"sortBy"`
	Pagination Pagination           `json:"pagination"`
}

// SearchOutagesResponse is the paginated result of an outage search.
// AppliedBeginFrom and BeginFromDefaulted report what begin-date bound was
// actually used, so a caller never has to guess whether an implicit default
// was applied.
type SearchOutagesResponse struct {
	Outages            []Outage `json:"outages"`
	Total              int      `json:"total"`
	Limit              int      `json:"limit"`
	Offset             int      `json:"offset"`
	AppliedBeginFrom   string   `json:"appliedBeginFrom"`
	BeginFromDefaulted bool     `json:"beginFromDefaulted"`
}

// AddOutageCommunicationRequest is the input for POST /outages/{id}/communications.
// AcknowledgePublicPublication mirrors the same gate CreateOutageRequest uses:
// it is required only when Channel is external and the outage is publicly
// visible; the backing data source enforces that, not this layer.
type AddOutageCommunicationRequest struct {
	OutageID                     string                     `json:"-"`
	Channel                      OutageCommunicationChannel `json:"channel"`
	Body                         string                     `json:"body"`
	AcknowledgePublicPublication *bool                      `json:"acknowledgePublicPublication,omitempty"`
}

// OutageCommunication is a single communication journal entry on an outage.
// IsPublic is true only for the external channel, whose entries are echoed
// verbatim on the public status page when the outage publishes.
type OutageCommunication struct {
	ID        string                     `json:"id"`
	Channel   OutageCommunicationChannel `json:"channel"`
	Body      string                     `json:"body"`
	IsPublic  bool                       `json:"isPublic"`
	CreatedOn string                     `json:"createdOn"`
	CreatedBy string                     `json:"createdBy"`
}

// AddOutageCommunicationResponse is the response for POST /outages/{id}/communications.
type AddOutageCommunicationResponse struct {
	Message       string              `json:"message"`
	Communication OutageCommunication `json:"communication"`
}

// SearchOutageCommunicationsRequest is the input for POST /outages/{id}/communications/search.
type SearchOutageCommunicationsRequest struct {
	OutageID   string                       `json:"-"`
	Channels   []OutageCommunicationChannel `json:"channels,omitempty"`
	Pagination Pagination                   `json:"pagination"`
}

// SearchOutageCommunicationsResponse is the paginated result of an outage
// communication search.
type SearchOutageCommunicationsResponse struct {
	Communications []OutageCommunication `json:"communications"`
	Total          int                   `json:"total"`
	Limit          int                   `json:"limit"`
	Offset         int                   `json:"offset"`
}

// OutageChoice is a single selectable value in outage metadata, e.g. a type or
// status choice.
type OutageChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// OutageCommunicationChannelMeta describes one communication channel and
// whether entries written to it are publicly visible. Value carries the same
// wire value as OutageCommunicationChannel (external/internal/additional).
type OutageCommunicationChannelMeta struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	IsPublic bool   `json:"isPublic"`
}

// OutageMetadataResponse is the response for GET /outages/metadata: the live
// choice lists a caller needs to render an outage create/edit form, including
// the monitored-cloud list so the caller can warn about public visibility
// before a save rather than after a 409.
type OutageMetadataResponse struct {
	Types                 []OutageChoice                   `json:"types"`
	Statuses              []OutageChoice                   `json:"statuses"`
	CommunicationChannels []OutageCommunicationChannelMeta `json:"communicationChannels"`
	StatusPageClouds      []string                         `json:"statusPageClouds"`
}
