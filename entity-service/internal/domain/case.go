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

import "time"

// CaseIssueType classifies the nature of a support case.
type CaseIssueType string

const (
	CaseIssueTypeError                  CaseIssueType = "error"
	CaseIssueTypePartialOutage          CaseIssueType = "partial_outage"
	CaseIssueTypePerformanceDegradation CaseIssueType = "performance_degradation"
	CaseIssueTypeQuestion               CaseIssueType = "question"
	CaseIssueTypeSecurityOrCompliance   CaseIssueType = "security_or_compliance"
	CaseIssueTypeTotalOutage            CaseIssueType = "total_outage"
)

// CaseSeverity represents the urgency level of a support case.
type CaseSeverity string

const (
	CaseSeverityCatastrophic CaseSeverity = "catastrophic"
	CaseSeverityCritical     CaseSeverity = "critical"
	CaseSeverityHigh         CaseSeverity = "high"
	CaseSeverityMedium       CaseSeverity = "medium"
	CaseSeverityLow          CaseSeverity = "low"
)

// CaseState represents the current workflow state of a support case.
type CaseState string

const (
	CaseStateOpen             CaseState = "open"
	CaseStateWorkInProgress   CaseState = "work_in_progress"
	CaseStateWaitingOnWSO2    CaseState = "waiting_on_wso2"
	CaseStateAwaitingInfo     CaseState = "awaiting_info"
	CaseStateReopened         CaseState = "reopened"
	CaseStateSolutionProposed CaseState = "solution_proposed"
	CaseStateClosed           CaseState = "closed"
)

// CaseWorkState represents the work sub-state of a work_in_progress case.
type CaseWorkState string

const (
	CaseWorkStateOngoing CaseWorkState = "ongoing"
	CaseWorkStatePaused  CaseWorkState = "paused"
)

// CaseResolutionCode enumerates the resolution codes for a resolved case.
type CaseResolutionCode string

const (
	CaseResolutionCodeSolvedFixedBySupportGuidanceProvided CaseResolutionCode = "SOLVED_FIXED_BY_SUPPORT_GUIDANCE_PROVIDED"
	CaseResolutionCodeSolvedFixedByClosingRelatedIncident  CaseResolutionCode = "SOLVED_FIXED_BY_CLOSING_RELATED_INCIDENT"
	CaseResolutionCodeSolvedFixedByClosingRelatedRDTicket  CaseResolutionCode = "SOLVED_FIXED_BY_CLOSING_RELATED_RD_TICKET"
	CaseResolutionCodeSolvedWorkaroundProvided             CaseResolutionCode = "SOLVED_WORKAROUND_PROVIDED"
	CaseResolutionCodeSolvedByCustomer                     CaseResolutionCode = "SOLVED_BY_CUSTOMER"
	CaseResolutionCodeConsideredForRoadmap                 CaseResolutionCode = "CONSIDERED_FOR_ROADMAP"
	CaseResolutionCodeInconclusiveOutOfScope               CaseResolutionCode = "INCONCLUSIVE_OUT_OF_SCOPE"
	CaseResolutionCodeInconclusiveCannotReproduce          CaseResolutionCode = "INCONCLUSIVE_CANNOT_REPRODUCE"
	CaseResolutionCodeInconclusiveNoWorkaround             CaseResolutionCode = "INCONCLUSIVE_NO_WORKAROUND"
	CaseResolutionCodeDuplicateIssue                       CaseResolutionCode = "DUPLICATE_ISSUE"
	CaseResolutionCodeVoidedCanceled                       CaseResolutionCode = "VOIDED_CANCELED"
	CaseResolutionCodeOnHold                               CaseResolutionCode = "ON_HOLD"
	CaseResolutionCodeConsideredForRoadmapAlt              CaseResolutionCode = "CONSIDERED_FOR_ROADMAP_ALT"
	CaseResolutionCodeSolvedFixedTheIssue                  CaseResolutionCode = "SOLVED_FIXED_THE_ISSUE"
	CaseResolutionCodeSolvedWorkaroundProvidedAlt          CaseResolutionCode = "SOLVED_WORKAROUND_PROVIDED_ALT"
	CaseResolutionCodeSolvedByContributor                  CaseResolutionCode = "SOLVED_BY_CONTRIBUTOR"
	CaseResolutionCodeSolvedByNovera                       CaseResolutionCode = "SOLVED_BY_NOVERA"
	CaseResolutionCodeAbruptlyClosedDueToNonResponsiveness CaseResolutionCode = "ABRUPTLY_CLOSED_DUE_TO_NON_RESPONSIVENESS"
)

// CaseCause enumerates the root-cause categories for a resolved case, one per
// entry in the backing data source's real "cause" choice list (verified
// against the live picklist; the previous 16-value set was a fabricated
// taxonomy that didn't correspond to any real choice in that list).
type CaseCause string

const (
	CaseCauseSolutionArchitecture          CaseCause = "SOLUTION_ARCHITECTURE"
	CaseCauseDeploymentArchitecture        CaseCause = "DEPLOYMENT_ARCHITECTURE"
	CaseCauseUserErrorConfiguration        CaseCause = "USER_ERROR_CONFIGURATION"
	CaseCauseUserErrorProductConcept       CaseCause = "USER_ERROR_PRODUCT_CONCEPT"
	CaseCauseUserErrorRuntime              CaseCause = "USER_ERROR_RUNTIME"
	CaseCauseUserErrorRecommendation       CaseCause = "USER_ERROR_RECOMMENDATION_BEST_PRACTICES"
	CaseCauseCustomizationLimitation       CaseCause = "CUSTOMIZATION_LIMITATION"
	CaseCauseCustomizationBug              CaseCause = "CUSTOMIZATION_BUG"
	CaseCauseDocumentationGap              CaseCause = "DOCUMENTATION_GAP"
	CaseCauseDocumentationError            CaseCause = "DOCUMENTATION_ERROR"
	CaseCauseProductLimitation             CaseCause = "PRODUCT_LIMITATION"
	CaseCauseProductBug                    CaseCause = "PRODUCT_BUG"
	CaseCauseProductRegression             CaseCause = "PRODUCT_REGRESSION"
	CaseCauseProductMigration              CaseCause = "PRODUCT_MIGRATION"
	CaseCauseInfrastructureDatabase        CaseCause = "INFRASTRUCTURE_DATABASE"
	CaseCauseInfrastructureOS              CaseCause = "INFRASTRUCTURE_OS"
	CaseCauseInfrastructureNetwork         CaseCause = "INFRASTRUCTURE_NETWORK"
	CaseCauseInfrastructureJDK             CaseCause = "INFRASTRUCTURE_JDK"
	CaseCauseInfrastructureLDAP            CaseCause = "INFRASTRUCTURE_LDAP"
	CaseCauseInfrastructureLoadBalancer    CaseCause = "INFRASTRUCTURE_LOAD_BALANCER"
	CaseCauseInfrastructureIAAS            CaseCause = "INFRASTRUCTURE_IAAS"
	CaseCauseInfrastructureExternalProduct CaseCause = "INFRASTRUCTURE_EXTERNAL_PRODUCT"
	CaseCauseInfrastructureProxy           CaseCause = "INFRASTRUCTURE_PROXY"
	CaseCauseInfrastructureOther           CaseCause = "INFRASTRUCTURE_OTHER"
	CaseCauseUnknown                       CaseCause = "UNKNOWN"
	// CaseCauseUserMistake (case_cause_enum, migration 0108) has no ServiceNow
	// numeric choice-value counterpart in snCauseKey (see causeChoices).
	CaseCauseUserMistake CaseCause = "USER_MISTAKE"
)

// EngagementType classifies the type of an engagement case.
type EngagementType string

const (
	EngagementTypeMigration             EngagementType = "migration"
	EngagementTypeConsultancy           EngagementType = "consultancy"
	EngagementTypeNewFeatureImprovement EngagementType = "new_feature_improvement"
	EngagementTypeFollowUp              EngagementType = "follow_up"
	EngagementTypeOnboarding            EngagementType = "onboarding"
)

// EngagementPaymentType classifies whether an engagement case is paid or
// covered free of charge.
type EngagementPaymentType string

const (
	EngagementPaymentTypePaid EngagementPaymentType = "paid"
	EngagementPaymentTypeFOC  EngagementPaymentType = "foc"
)

// CaseSortField enumerates the columns available for sorting case search results.
type CaseSortField string

const (
	CaseSortFieldCreatedOn CaseSortField = "createdOn"
	CaseSortFieldUpdatedOn CaseSortField = "updatedOn"
	CaseSortFieldSeverity  CaseSortField = "severity"
	CaseSortFieldState     CaseSortField = "state"
	CaseSortFieldAssignee  CaseSortField = "assignee"
)

// CaseSortOrder controls the sort direction.
type CaseSortOrder string

const (
	CaseSortOrderAsc  CaseSortOrder = "asc"
	CaseSortOrderDesc CaseSortOrder = "desc"
)

// CaseSort specifies the sort field and direction for case search results.
type CaseSort struct {
	Field CaseSortField `json:"field"`
	Order CaseSortOrder `json:"order"`
}

// Case represents a customer support case as stored in the database.
// ClosedOn and WorkState are the only nullable fields; all others are required.
// Used as the response for write operations (create/update).
type Case struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	// InternalID (work_item.wso2_id) stays a required, non-nullable string
	// ("" when the column is NULL/blank) -- entity-service's own OpenAPI
	// spec, the customer-portal Ballerina client, and backend-v2 all
	// declare it non-nullable, so this can't become *string without a
	// coordinated cross-repo contract change. See case_repo.go's own
	// comment on this for the scan-side fix that avoids a NULL-scan panic
	// without changing this wire type.
	InternalID        string `json:"internalId"`
	CreatedBy         string `json:"createdBy"`
	ProjectID         string `json:"projectId"`
	DeploymentID      string `json:"deploymentId"`
	DeployedProductID string `json:"deployedProductId"`
	Subject           string `json:"subject"`
	Description       string `json:"description"`
	// Severity/IssueType are null in practice for most real cases (confirmed
	// against production data: ~86%/~99% of cases have no severity/issue
	// type set on "case") -- not an edge case, the common case.
	Severity  *CaseSeverity  `json:"severity"`
	IssueType *CaseIssueType `json:"issueType"`
	// State is null only for a handful of real cases, but "case".state is
	// nullable and observed null in practice, so this stays consistent with
	// Severity/IssueType rather than assuming it never happens.
	State     *CaseState     `json:"state"`
	WorkState *CaseWorkState `json:"workState"`
	CreatedOn time.Time      `json:"createdOn"`
	UpdatedOn time.Time      `json:"updatedOn"`
	ClosedOn  *time.Time     `json:"closedOn"`
	// ResolvedOn is set only by the update queries, which read it back after
	// the write; the create queries leave it nil.
	ResolvedOn *time.Time `json:"resolvedOn,omitempty"`
}

// AssignedEngineerRef is a compact reference to an assigned support engineer.
type AssignedEngineerRef struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
}

// CaseNumberRef is a compact reference to a case carrying its human-readable number.
type CaseNumberRef struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	// Type discriminates what kind of record this reference points at
	// ("case", "incident", "change_request", "problem") -- a parent reference can
	// point at any of these, not just another case. Nil means the backing data
	// source could not resolve the referenced record's kind, so a consumer must
	// NOT fall back to treating it as a case: it may well be one of the other
	// kinds, and linking to a case detail page for it would 404.
	Type *string `json:"type"`
}

// LinkedServiceRequestRef is a compact reference to a service-request case linked to
// another case or incident as its parent (the reverse of ParentID: a case or incident
// pointed to as parent by one or more service-request cases).
type LinkedServiceRequestRef struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	Name   string `json:"name"`
}

// LinkedChangeRequestRef is a compact reference to a change request raised from a
// service-request case (the reverse of PatchChangeRequestRequest.CaseID).
//
// This is a one-to-many relationship, not a single field: promoting the same change
// through each environment produces one change request per environment, all pointing
// at the same originating service request.
// Name is the change request's subject. It is a pointer because the subject can
// genuinely be absent upstream, and an absent value must be null rather than ""
// — otherwise "no subject recorded" is indistinguishable from a subject
// deliberately set to the empty string.
type LinkedChangeRequestRef struct {
	ID     string  `json:"id"`
	Number string  `json:"number"`
	Name   *string `json:"name"`
}

// DeployedProductRef is a compact reference to a deployed product with a
// computed display name combining the product name and version, plus the
// product catalogue entry that instance was deployed from.
//
// Product is a genuinely different record from the deployed product itself,
// with its own id: the deployed product is one installed instance, Product is
// the catalogue entry it came from. The two often read alike because a
// catalogue name usually already embeds its version.
//
// ID and DisplayName are pointers because a case can name a catalogue product
// without naming a deployed instance of it. The reference is still emitted in
// that situation, carrying Product alone with id and displayName null, so the
// catalogue entry stays reachable.
type DeployedProductRef struct {
	ID          *string    `json:"id"`
	DisplayName *string    `json:"displayName"`
	Product     *EntityRef `json:"product"`
}

// CaseView is the enriched read representation of a case.
type CaseView struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	// InternalID (work_item.wso2_id) stays a required, non-nullable string
	// -- see domain.Case's own doc comment for why.
	InternalID  string `json:"internalId"`
	Subject     string `json:"subject"`
	Description string `json:"description"`
	// Severity/IssueType/State are null in practice for a large share of
	// real cases -- see domain.Case's own doc comment for the confirmed
	// production null rates.
	Severity  *CaseSeverity  `json:"severity"`
	IssueType *CaseIssueType `json:"issueType"`
	State     *CaseState     `json:"state"`
	WorkState *CaseWorkState `json:"workState"`
	Type      *string        `json:"type"`
	// AnnouncementType is only meaningful when Type is "announcement" -- the
	// real ServiceNow classification (u_announcement_type, migrated into
	// Postgres' own announcement.announcement_type column) of "GENERAL" vs
	// "SECURITY", set at creation time from CreateCaseRequest.IsSecurityAnnouncement
	// (which already exists for a different purpose -- see that field's own
	// doc comment -- reused here rather than adding a second flag for the
	// same underlying yes/no). Nil for every other case-like type.
	AnnouncementType *string    `json:"announcementType,omitempty"`
	EngagementType   *string    `json:"engagementType"`
	CreatedOn        time.Time  `json:"createdOn"`
	UpdatedOn        time.Time  `json:"updatedOn"`
	ClosedOn         *time.Time `json:"closedOn"`
	// CreatedBy is the canonical user reference for the case creator. Its id is
	// populated only where the backing data source already supplies one, and
	// null otherwise: see UserReference.
	CreatedBy *UserReference `json:"createdBy"`
	// ProjectDetails is null for a case with no project linked -- a real,
	// valid state on the Postgres data source (work_item.project_id has no
	// NOT NULL constraint).
	ProjectDetails         *EntityRef          `json:"project"`
	DeploymentDetails      *EntityRef          `json:"deployment"`
	DeployedProductDetails *DeployedProductRef `json:"deployedProduct"`
	Catalog                *EntityRef          `json:"catalog"`
	CatalogItem            *EntityRef          `json:"catalogItem"`
	// Variables are the answers given to the catalog item's questions when the
	// service request was raised, in the order the backing data source returns
	// them. Only service-request cases carry them; the field is omitted
	// entirely for every other case type.
	Variables    []CaseVariable `json:"variables,omitempty"`
	AssignedTeam *EntityRef     `json:"assignedTeam"`
	Conversation *EntityRef     `json:"conversation"`
	// AssignedEngineer is the canonical user reference for the assigned
	// engineer. Its id is populated: the assignee's own id already arrives with
	// the response, so no extra lookup is involved. Null when the case is
	// unassigned.
	AssignedEngineer *UserReference `json:"assignedEngineer"`
	// AcknowledgedBy is the support engineer who acknowledged the case: a
	// first-write-wins claim that someone has seen it and picked it up, distinct
	// from assignment. Null until someone acknowledges, and cleared again by the
	// backing data source when the case's type or severity changes or it is
	// reopened, so that a materially changed case has to be re-acknowledged.
	AcknowledgedBy *AssignedEngineerRef `json:"acknowledgedBy"`
	// WorkaroundProvidedOn is when the case's workaround was marked provided, null
	// until marked (and cleared again on recall). Pauses the case's Workaround SLA
	// clock while set.
	WorkaroundProvidedOn *time.Time `json:"workaroundProvidedOn"`
	// WorkaroundProvidedBy is the engineer who marked the workaround as provided,
	// null until marked.
	WorkaroundProvidedBy *AssignedEngineerRef `json:"workaroundProvidedBy"`
	ParentCase           *CaseNumberRef       `json:"parentCase"`
	RelatedCase          *CaseNumberRef       `json:"relatedCase"`
	AccountDetails       *AccountRef          `json:"account"`
	// LinkedServiceRequests lists any service-request cases whose parent points to this
	// case. Populated on every case detail response, not just high-severity cases.
	LinkedServiceRequests []LinkedServiceRequestRef `json:"linkedServiceRequests"`
	// LinkedChangeRequests lists the change requests raised from this case. Only
	// service-request cases carry them; empty for every other case type.
	LinkedChangeRequests []LinkedChangeRequestRef `json:"linkedChangeRequests"`
	// Resolution fields — populated only for resolved/closed ServiceNow cases.
	ResolvedOn      *time.Time          `json:"resolvedOn"`
	ResolutionCode  *CaseResolutionCode `json:"resolutionCode"`
	Cause           *CaseCause          `json:"cause"`
	ResolutionNotes *string             `json:"resolutionNotes"`
	// WatchList is the set of users watching the case. For the Postgres data
	// source this is backed by work_item_watcher (migration 0042).
	WatchList []WatchListUser `json:"watchList,omitempty"`
	// AutoclosureStep indicates where the case sits in ServiceNow's staged auto-closure
	// sequence: DEFAULT -> FIRST_COMMENT -> ON_HOLD -> SECOND_COMMENT. Read-only —
	// informational only; the sequence itself is fully owned by ServiceNow's own flows.
	// On the Postgres data sources it is csm-sync-service's copy of u_autoclosure_step,
	// and ON_HOLD is also what AutocloseHoldUntil writes.
	AutoclosureStep *string `json:"autoclosureStep,omitempty"`
	// AutoclosureStateTime is when the auto-closure sequence next advances (e.g. the
	// "eligible again after" date for a held case). Read-only.
	AutoclosureStateTime *time.Time `json:"autoclosureStateTime,omitempty"`
	// BestCaseFixEta is the internal-only best-case fix-commitment date, as a
	// date-only "YYYY-MM-DD" string (ServiceNow u_best_case_fix_eta).
	// CSM-engineer-facing only, never shared with the customer.
	BestCaseFixEta *string `json:"bestCaseFixEta"`
	// MostLikelyFixEta is the internal-only most-likely fix-commitment date, as
	// a date-only "YYYY-MM-DD" string (ServiceNow u_most_likely_fix_eta).
	// CSM-engineer-facing only, never shared with the customer.
	MostLikelyFixEta *string `json:"mostLikelyFixEta"`
	// WorstCaseFixEta is the internal-only worst-case fix-commitment date, as a
	// date-only "YYYY-MM-DD" string (ServiceNow u_worst_case_fix_eta).
	// CSM-engineer-facing only, never shared with the customer.
	WorstCaseFixEta *string `json:"worstCaseFixEta"`
	// EtaSharedOn is when a fix ETA was last shared with the customer (the
	// "Share fix ETA with customer" action) -- nil when none has been shared
	// yet (work_item.eta_shared_on, migration 0021). Used by
	// SLAEngineService.CompleteFixEtaSharedClocks' own caller to detect a
	// newly-shared ETA and complete the workaround/resolution clocks -- see that
	// method's own doc comment.
	EtaSharedOn *time.Time `json:"etaSharedOn,omitempty"`
	// Tags are the free-text labels attached to the case via ServiceNow's generic
	// platform label/label_entry mechanism (not a case-specific column). Tags
	// themselves are managed out-of-band via AddCaseTag/RemoveCaseTag/SearchTags.
	//
	// Populated on the case detail read via a case-scoped tags-list lookup: the
	// Choreo GET /cases/{id} contract still does not inline a case's current tags, so
	// the case-detail read fetches them separately through the case-scoped "list tags
	// for this case" endpoint. That lookup is best-effort — if it fails, the case
	// detail read still succeeds and this field is left nil rather than failing the
	// whole read.
	Tags []Tag `json:"tags"`
	// Fields the upstream case response supplies that consumers read directly.
	// Nullable throughout: nil means the source gave no value, not zero.
	// Names mirror the Ballerina entity-service CaseResponse record.
	SLAResponseTime       *string    `json:"slaResponseTime"`
	ClosedBy              *EntityRef `json:"closedBy"`
	CloseNotes            *string    `json:"closeNotes"`
	HasAutoClosed         *bool      `json:"hasAutoClosed"`
	EngagementStartDate   *string    `json:"engagementStartDate"`
	EngagementEndDate     *string    `json:"engagementEndDate"`
	EngagementPaymentType *string    `json:"engagementPaymentType"`
	// Duration is the upstream's own humanised elapsed-time string
	// (e.g. "247 Days 4 Hours 31 Minutes"), passed through rather than parsed —
	// it is display text, not a computable interval.
	Duration *string `json:"duration"`
	// EscalationLevel is the level id ("0".."5"), the same vocabulary the
	// escalationLevel request filter accepts, so the value round-trips. Rendering
	// it as a label is the caller's concern.
	EscalationLevel *string `json:"escalationLevel"`
	IsEscalated     *bool   `json:"isEscalated"`
	// IsInternal is work_item.is_internal: customers and the customer portal
	// never see this case, so its events email WSO2 staff only.
	IsInternal bool `json:"isInternal"`
}

// Tag is a free-text label attached to a case via ServiceNow's generic
// label/label_entry mechanism. Color is optional because not every label in SN
// carries a display color.
type Tag struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Color *string `json:"color"`
}

// AddCaseTagRequest is the request body for POST /cases/{id}/tags. SN's tagging is
// the generic platform label/label_entry mechanism (table-agnostic, not a case
// column).
type AddCaseTagRequest struct {
	CaseID string `json:"-"`
	Label  string `json:"label"`
	// ActorEmail is set only by an M2M caller that has no x-user-id-token to
	// resolve an acting user from (e.g. UMT via csm-integration-service).
	// The handler checks the caller's own x-jwt-assertion client id against
	// the trusted M2M client set (config.Config.M2MClientIDs) before
	// honoring it -- an arbitrary caller-supplied value is never trusted
	// as-is, since that would let any caller claim to be any user. Mutually
	// exclusive with a real x-user-id-token on the same request.
	ActorEmail *string `json:"actorEmail,omitempty"`
}

// SearchTagsFilters holds the optional filters for a tag search.
type SearchTagsFilters struct {
	// SearchQuery matches tag labels partially, case-insensitively. Empty
	// returns all known tags.
	SearchQuery string `json:"searchQuery"`
}

// SearchTagsRequest is the request body for POST /tags/search. Limit caps the
// number of results (<=0 means use the backing data source's default of 20).
type SearchTagsRequest struct {
	Filters SearchTagsFilters `json:"filters"`
	Limit   int               `json:"limit"`
}
