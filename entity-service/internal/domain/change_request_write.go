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

// CreateChangeRequestRequest is the input for POST /change-requests.
// Subject is the only required field; all others are optional.
type CreateChangeRequestRequest struct {
	Subject             string                 `json:"subject"`
	Category            *ChangeRequestCategory `json:"category,omitempty"`
	ServiceID           *string                `json:"serviceId,omitempty"`
	ServiceOfferingID   *string                `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string                `json:"configurationItemId,omitempty"`
	Priority            *ChangeRequestPriority `json:"priority,omitempty"`
	Impact              *ChangeRequestImpact   `json:"impact,omitempty"`
	Type                *ChangeRequestType     `json:"type,omitempty"`
	State               *ChangeRequestState    `json:"state,omitempty"`
	GroupID             *string                `json:"groupId,omitempty"`
	AssignedEngineerID  *string                `json:"assignedEngineerId,omitempty"`
	Risk                *ChangeRequestRisk     `json:"risk,omitempty"`
	RequestedByID       *string                `json:"requestedById,omitempty"`
	Description         *string                `json:"description,omitempty"`
	Justification       *string                `json:"justification,omitempty"`
	ImplementationPlan  *string                `json:"implementationPlan,omitempty"`
	RiskImpactAnalysis  *string                `json:"riskImpactAnalysis,omitempty"`
	BackoutPlan         *string                `json:"backoutPlan,omitempty"`
	TestPlan            *string                `json:"testPlan,omitempty"`
	PlannedStartDate    *string                `json:"plannedStartDate,omitempty"`
	PlannedEndDate      *string                `json:"plannedEndDate,omitempty"`
	// Comment is the customer-visible "Additional comments" entry and WorkNote
	// the internal "Work notes" entry. On the PostgreSQL data source each
	// becomes a row in comment (type COMMENT / WORK_NOTE) written with the
	// change request; a blank value is ignored. See ChangeRequestLinks for
	// the customer-scope fields below.
	Comment  *string `json:"comment,omitempty"`
	WorkNote *string `json:"workNote,omitempty"`
	// ProjectID is the change request's Customer Project (work_item.project_id).
	// DeploymentIDs are the project's deployments the change touches: each must
	// belong to ProjectID (and be active), so DeploymentIDs requires ProjectID.
	// DeploymentProductIDs follow from the chosen deployments: Deployment
	// products are READ-ONLY -- always the deployed products of the chosen
	// deployments -- so DeploymentProductIDs, when given, must be exactly that
	// set. A deployment already carries its environment role (deployment.type),
	// so there is no separate environments field. See entity-service's
	// CLAUDE.md "Change requests" -> "Customer project and deployments".
	ProjectID     *string  `json:"projectId,omitempty"`
	DeploymentIDs []string `json:"deploymentIds,omitempty"`
	// AffectedServicesText, AffectedComponentsText, RollbackDurationText,
	// DeploymentProductIDs and DurationInput are field-parity additions -- see
	// PatchChangeRequestRequest for the shared documentation of each. On create
	// there is no prior value to clear, so none of them need tri-state handling
	// here.
	AffectedServicesText   *string  `json:"affectedServicesText,omitempty"`
	AffectedComponentsText *string  `json:"affectedComponentsText,omitempty"`
	RollbackDurationText   *string  `json:"rollbackDurationText,omitempty"`
	DeploymentProductIDs   []string `json:"deploymentProductIds,omitempty"`
	// CustomerGroupID and EnvironmentIDs are NO LONGER ACCEPTED. They exist
	// only so a client that still sends one is refused with a clear 400 rather
	// than having it silently dropped: the Customer Group is derived from the
	// Customer Project's registered contacts (ChangeRequest.CustomerContacts)
	// and a deployment already carries its environment (deployment.type).
	CustomerGroupID *string  `json:"customerGroupId,omitempty"`
	EnvironmentIDs  []string `json:"environmentIds,omitempty"`
	// DurationInput is the calendar duration in whole seconds. It is accepted
	// only when it exactly matches the effective planned window (PlannedStartDate
	// to PlannedEndDate, in this same request): the backing data source derives
	// calendar_duration nowhere else, and a divergent value would silently
	// disagree with the planned window on a column a customer-facing calendar
	// view reads.
	DurationInput *int `json:"durationInput,omitempty"`
	// IsPlanningVisibleToCustomers ("Implementation Plan visible to customers")
	// controls whether the Implementation Plan is exposed to the customer on
	// the customer-facing portal. Optional; when omitted, the backing data
	// source's own default applies.
	IsPlanningVisibleToCustomers *bool `json:"isPlanningVisibleToCustomers,omitempty"`
	// CustomerApprovalRequired / CustomerReviewRequired are the creation
	// form's "Customer Approval" and "Customer Review" checkboxes: this change
	// needs the customer's approval before it is scheduled / the customer's
	// review before it is closed. Optional; omitted means false. They are the
	// REQUIREMENT, not the customer's outcome (that is PatchChangeRequestRequest.
	// IsCustomerApproved / IsCustomerReviewed). Postgres data source only.
	CustomerApprovalRequired *bool `json:"customerApprovalRequired,omitempty"`
	CustomerReviewRequired   *bool `json:"customerReviewRequired,omitempty"`
}

// CreateChangeRequestResponse is the output for POST /change-requests.
type CreateChangeRequestResponse struct {
	Message       string `json:"message"`
	ChangeRequest struct {
		ID        string `json:"id"`
		Number    string `json:"number"`
		CreatedOn string `json:"createdOn"`
		CreatedBy string `json:"createdBy"`
	} `json:"changeRequest"`
}

// PatchChangeRequestRequest is the request body for PATCH /change-requests/{id}.
// All fields are optional, but at least one must be provided.
type PatchChangeRequestRequest struct {
	Title              *string              `json:"title,omitempty"`
	Description        *string              `json:"description,omitempty"`
	ProjectID          *string              `json:"projectId,omitempty"`
	CaseID             *string              `json:"caseId,omitempty"`
	DeploymentID       *string              `json:"deploymentId,omitempty"`
	DeployedProductID  *string              `json:"deployedProductId,omitempty"`
	ServiceID          *string              `json:"serviceId,omitempty"`
	ServiceOfferingID  *string              `json:"serviceOfferingId,omitempty"`
	AssignedEngineerID *string              `json:"assignedEngineerId,omitempty"`
	AssignedTeamID     *string              `json:"assignedTeamId,omitempty"`
	PlannedStartOn     *string              `json:"plannedStartOn,omitempty"`
	PlannedEndOn       *string              `json:"plannedEndOn,omitempty"`
	Impact             *ChangeRequestImpact `json:"impact,omitempty"`
	State              *ChangeRequestState  `json:"state,omitempty"`
	Type               *ChangeRequestType   `json:"type,omitempty"`
	Justification      *string              `json:"justification,omitempty"`
	ImpactDescription  *string              `json:"impactDescription,omitempty"`
	ServiceOutage      *string              `json:"serviceOutage,omitempty"`
	CommunicationPlan  *string              `json:"communicationPlan,omitempty"`
	RollbackPlan       *string              `json:"rollbackPlan,omitempty"`
	TestPlan           *string              `json:"testPlan,omitempty"`
	// IsCustomerApproved / IsCustomerReviewed are the CUSTOMER's answer, which only
	// the customer can give (a registered contact of the change request's project,
	// in the Customer Portal): no staff action records the customer's approval or
	// review on their behalf, because it is the customer's decision and
	// ServiceNow's record of it is audited. From anyone else, on the PostgreSQL
	// data source, any value is a 400 and nothing is written. See
	// repository.refuseStaffCustomerOutcomeFlags and entity-service's CLAUDE.md.
	IsCustomerApproved *bool `json:"isCustomerApproved,omitempty"`
	IsCustomerReviewed *bool `json:"isCustomerReviewed,omitempty"`
	RequestApproval    *bool `json:"requestApproval,omitempty"`
	// ExpectedPlannedStartOn / ExpectedPlannedEndOn go with a CUSTOMER'S answer
	// (IsCustomerApproved / IsCustomerReviewed from an external caller) and
	// nothing else: the planned window the customer was shown when they gave it
	// (RFC 3339, as the change request reads). Each one sent must still equal
	// the stored bound, under the same row lock as the answer, or the answer is
	// refused with a 409 -- a page opened before the change was re-scheduled
	// cannot approve a time its reader never saw. Omitted: no check (an answer
	// sent without them is recorded as it always was). Postgres data source
	// only; refused for any other caller or request.
	ExpectedPlannedStartOn *string `json:"expectedPlannedStartOn,omitempty"`
	ExpectedPlannedEndOn   *string `json:"expectedPlannedEndOn,omitempty"`
	// ConfirmCustomerUpdatedDate is WSO2's ACCEPTANCE of the time a customer
	// proposed for the change (change_request.customer_updated_date_confirmation, the
	// confirmation of the proposed date): the only value this API takes
	// is "agree", sent by staff with the proposal's own version
	// (ExpectedCustomerUpdatedOn) and the planned window the page showed
	// (ExpectedPlannedStartOn / ExpectedPlannedEndOn, all three required). It
	// applies the customer's proposed start to the planned window (the planned
	// length is kept) and moves the change from Customer Approval straight to
	// Scheduled in one write: no CAB approval again, no second ask of the
	// customer. To decline a proposal, staff propose a different time (state
	// "authorize" with the window they want, which writes "disagree"). It goes
	// alone: with nothing but the three expected* fields. Refused for an external
	// caller (403), while no proposal is waiting and for a time that no registered
	// contact of the project is recorded as having proposed (409, errorCode
	// change_request_proposer_not_recorded). PostgreSQL data source
	// only. See repository.acceptCustomerProposal and entity-service's CLAUDE.md,
	// "A customer's proposed time".
	ConfirmCustomerUpdatedDate *string `json:"confirmCustomerUpdatedDate,omitempty"`
	// ExpectedCustomerUpdatedOn names the proposal a staff answer is about (RFC 3339,
	// as ChangeRequest.CustomerProposal.StartOn prints it): it must still be the
	// stored proposed start, under the row lock, or the answer is refused with a 409
	// -- a page opened before the customer proposed another time can never answer
	// the new one. Required with ConfirmCustomerUpdatedDate; on a staff state
	// "authorize" it is required while a proposal is waiting and refused (409) when
	// none is. Over a stored time that nobody is recorded as having proposed it is
	// optional on "authorize" (no proposal waits) and must be the stored time when sent.
	// Postgres data source only.
	ExpectedCustomerUpdatedOn *string `json:"expectedCustomerUpdatedOn,omitempty"`
	// OnHold/OnHoldReason gate change_request.is_on_hold/on_hold_reason
	// (migration 0178). Combinable with every other field
	// on this PATCH, including State -- this endpoint has no exclusive/
	// combinable grouping at all (unlike UpdateCaseRequest's state/watchList/
	// assigneeEmail/... exclusive group; see entity-service's own CLAUDE.md
	// "Change requests" -> "On hold" for why that precedent was deliberately
	// NOT followed here), so OnHold slots in as just another independently
	// settable field, same as Impact or AssignedTeamID.
	//
	// OnHold is the gate: when the change request is CURRENTLY on hold
	// (change_request.is_on_hold = true, read fresh inside the PATCH
	// transaction, not from this request), a PATCH that also sets State is
	// rejected with a ValidationError UNLESS this same PATCH is also setting
	// OnHold to false -- "take it off hold and advance in one call" is
	// explicitly allowed. Taking a record off hold (OnHold: false) is never
	// itself blocked by anything, state change or not. A PATCH that does not
	// touch State at all is never affected by this gate regardless of the
	// record's on-hold status -- editing, say, Description while on hold
	// still succeeds.
	//
	// Setting OnHold to true sets on_hold_reason to OnHoldReason if
	// provided in the same request, else NULL (a fresh hold event does not inherit a stale reason
	// from a previous hold period). Setting OnHold to false always clears
	// on_hold_reason, regardless of whether
	// OnHoldReason also accompanies this same request. OnHoldReason may also
	// be sent alone (OnHold omitted) to edit the reason text of an existing
	// hold without touching OnHold itself.
	OnHold       *bool   `json:"onHold,omitempty"`
	OnHoldReason *string `json:"onHoldReason,omitempty"`
	// IsPlanningVisibleToCustomers ("Implementation Plan visible to customers")
	// controls whether the Implementation Plan is exposed to the customer on
	// the customer-facing portal. Like IsCustomerApproved/IsCustomerReviewed
	// above, a plain *bool is sufficient here: nil means omitted, and a
	// non-nil pointer -- including one pointing at false -- is forwarded
	// as-is, so an explicit false is never confused with "not provided".
	IsPlanningVisibleToCustomers *bool `json:"isPlanningVisibleToCustomers,omitempty"`

	// CustomerApprovalRequired / CustomerReviewRequired: see
	// CreateChangeRequestRequest. Editable only until the gate they control
	// has been passed -- CustomerApprovalRequired while the change is New,
	// Assess or Authorize; CustomerReviewRequired until it leaves Review --
	// after which a change is refused with a ValidationError (a write that
	// does not change the stored value is always accepted). Distinct from
	// IsCustomerApproved / IsCustomerReviewed above, which record the
	// customer's outcome. Postgres data source only.
	CustomerApprovalRequired *bool `json:"customerApprovalRequired,omitempty"`
	CustomerReviewRequired   *bool `json:"customerReviewRequired,omitempty"`

	// The fields below are the change-request field-parity additions. Except
	// Comment and WorkNote (journal entries, append-only, cannot be cleared),
	// every one of them uses a pointer-to-pointer to distinguish three states:
	//   - nil outer pointer: field omitted -- leave the value unchanged
	//   - non-nil outer, nil inner: explicit null -- clear the value
	//   - non-nil outer, non-nil inner: set the value
	// DeploymentProductIDs uses a single pointer instead: nil
	// means omitted, and any non-nil slice (including an explicitly empty one)
	// replaces the whole list -- the same convention CreateIncidentRequest's
	// WatchList already uses, since an array field has no separate "null" state
	// worth distinguishing from "empty".
	ImplementationPlan     **string                `json:"implementationPlan"`
	Priority               **ChangeRequestPriority `json:"priority"`
	Category               **ChangeRequestCategory `json:"category"`
	RequestedByID          **string                `json:"requestedById"`
	AffectedServicesText   **string                `json:"affectedServicesText"`
	AffectedComponentsText **string                `json:"affectedComponentsText"`
	// RollbackDurationText is a raw, unvalidated string (e.g. "2 hours");
	// parsing or normalizing it is a decision for the layer above, not this one.
	RollbackDurationText **string  `json:"rollbackDurationText"`
	DeploymentProductIDs *[]string `json:"deploymentProductIds"`
	// CustomerGroupID and EnvironmentIDs are NO LONGER ACCEPTED (any value,
	// null included, is a 400); see CreateChangeRequestRequest.
	CustomerGroupID **string  `json:"customerGroupId"`
	EnvironmentIDs  *[]string `json:"environmentIds"`
	// DeploymentIDs replaces the whole list of the project's deployments the
	// change touches (an explicitly empty array clears it, and with it the
	// deployment products that follow from it). Together
	// with ProjectID and DeploymentProductIDs it is editable
	// only until the change request is approved: once it has reached
	// customer_approval or scheduled (or any later state) a change is refused
	// with a ValidationError, while resending the stored value is accepted. The
	// relationship rules are those of CreateChangeRequestRequest.ProjectID.
	// Changing ProjectID while deployments are stored requires DeploymentIDs
	// in the same request. Cannot be combined with the single DeploymentID /
	// DeployedProductID fields. PostgreSQL data source only.
	DeploymentIDs *[]string `json:"deploymentIds"`
	// Comment and WorkNote append a new journal entry (the customer-visible
	// "Additional comments" and the internal "Work notes"); they reject an
	// empty or whitespace-only value, and neither can be used to clear anything.
	Comment  *string `json:"comment,omitempty"`
	WorkNote *string `json:"workNote,omitempty"`
	// DurationInput is the calendar duration in whole seconds. It is accepted
	// only when it exactly matches the effective planned window: PlannedStartOn
	// if provided in this same request, else the change request's stored start,
	// and likewise for the end. See CreateChangeRequestRequest.DurationInput.
	DurationInput **int `json:"durationInput"`
}

// PatchChangeRequestResponse is the response for PATCH /change-requests/{id}.
type PatchChangeRequestResponse struct {
	Message       string        `json:"message"`
	ChangeRequest ChangeRequest `json:"changeRequest"`
}

// ChangeRequestLinkSelection is a change request's customer-scope selection as
// a caller states it: the project and, within it, the deployments the change
// touches, plus the deployment products that follow from those deployments.
// It is what the repository validates and derives from.
type ChangeRequestLinkSelection struct {
	ProjectID *string
	// AssignmentGroupID is the group the change is assigned to (the create
	// form's "Assignment group"). When stated it must be a row of "group", the
	// table work_item.assignment_group_id references and the one ServiceNow's
	// groups are mirrored into. It is checked here, ahead of the write, so a
	// group that is not one is refused in words naming the field.
	AssignmentGroupID *string
	// DeploymentIDs are the chosen deployments, in the order given.
	DeploymentIDs []string
	// DeploymentProductIDs is nil when the caller did not state them. Deployment
	// products are read-only: when stated they must equal the derived set.
	DeploymentProductIDs []string
}

// ChangeRequestLinkSet is a validated, derived ChangeRequestLinkSelection --
// exactly what is stored and returned on the change request detail.
type ChangeRequestLinkSet struct {
	ProjectID          string
	Deployments        []EntityRef
	DeploymentProducts []EntityRef
}

// ChangeRequestLinkOptionsRequest is the input for POST /change-requests/link-options:
// the lookup behind the change request form's Customer Project -> Deployments ->
// Deployment products cascade (and the read-only Customer Group).
type ChangeRequestLinkOptionsRequest struct {
	// ProjectID is the selected Customer Project (required).
	ProjectID string `json:"projectId"`
	// DeploymentIDs are the deployments chosen so far (optional). When present
	// they must belong to ProjectID and the response lists the deployment
	// products that follow from them.
	DeploymentIDs []string `json:"deploymentIds,omitempty"`
}

// ChangeRequestDeploymentOption is one selectable deployment of the project.
type ChangeRequestDeploymentOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Type is the deployment type, i.e. its environment role
	// (primary_production, staging, qa, ...).
	Type string `json:"type"`
}

// ChangeRequestCustomerContact is one member of a change request's Customer
// Group: a REGISTERED portal-user contact of the change request's Customer
// Project. The group is derived (never stored): see
// repository.loadProjectCustomerContacts.
type ChangeRequestCustomerContact struct {
	// ID is the project contact's id (project_contact.id).
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

// ChangeRequestDeploymentProductOption is one deployment product (a deployed
// product) that follows from the chosen deployments.
type ChangeRequestDeploymentProductOption struct {
	ID string `json:"id"`
	// Name is "<product> <version>".
	Name string `json:"name"`
	// Deployment is the chosen deployment this product is deployed in.
	Deployment EntityRef `json:"deployment"`
}

// ChangeRequestLinkOptionsResponse is the response for POST /change-requests/link-options.
type ChangeRequestLinkOptionsResponse struct {
	// Deployments are the project's active deployments, name order.
	Deployments []ChangeRequestDeploymentOption `json:"deployments"`
	// DeploymentProducts follow from the chosen deployments; read-only on the
	// form. Empty when none were chosen.
	DeploymentProducts []ChangeRequestDeploymentProductOption `json:"deploymentProducts"`
	// CustomerContacts are the project's registered contacts -- the read-only
	// Customer Group of a change request on it, name order; empty when it has
	// none.
	CustomerContacts []ChangeRequestCustomerContact `json:"customerContacts"`
}
