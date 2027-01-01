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

// ChangeRequestType classifies the change request type.
type ChangeRequestType string

const (
	ChangeRequestTypeStandard           ChangeRequestType = "standard"
	ChangeRequestTypeNormal             ChangeRequestType = "normal"
	ChangeRequestTypeEmergency          ChangeRequestType = "emergency"
	ChangeRequestTypeModel              ChangeRequestType = "model"
	ChangeRequestTypeSiteReliabilityOps ChangeRequestType = "site_reliability_ops"
	ChangeRequestTypeAzure              ChangeRequestType = "azure"
	// The following four have no ServiceNow-data-source equivalent today --
	// added for change_request.change_model (migration 0056), whose real
	// enum values only partially overlap this type's existing ones (see
	// changeRequestChangeModelToType in change_request_repo.go).
	ChangeRequestTypeChangeRegistration  ChangeRequestType = "change_registration"
	ChangeRequestTypeCloudInfrastructure ChangeRequestType = "cloud_infrastructure"
	ChangeRequestTypeInfra               ChangeRequestType = "infra"
	ChangeRequestTypeUnauthorizedChange  ChangeRequestType = "unauthorized_change"
)

// ChangeRequestCreatableTypes lists the only change types a change request may be
// created with: Standard, Normal and Emergency (ServiceNow's own three
// "What type of change is required?" choices). The wider ChangeRequestType
// enum still carries values (azure, infra, ...) that exist on synced legacy
// records and may be read back, but none of them can be chosen at create time.
var ChangeRequestCreatableTypes = []ChangeRequestType{
	ChangeRequestTypeStandard,
	ChangeRequestTypeNormal,
	ChangeRequestTypeEmergency,
}

// IsCreatableChangeRequestType reports whether t is one of the three types a
// change request may be created with.
func IsCreatableChangeRequestType(t ChangeRequestType) bool {
	for _, c := range ChangeRequestCreatableTypes {
		if c == t {
			return true
		}
	}
	return false
}

// Names of the approver groups the change request approval flow resolves by
// name (the "group" table has no stable key of its own; membership is mirrored
// from ServiceNow, so these names are the contract with that data).
//
//   - CABApprovalGroupName: the Change Advisory Board, the approver pool of a
//     Normal change's second (CAB) approval stage and of an Emergency change's
//     only approval stage (the previous system has no Emergency CAB: an Emergency change is
//     approved by this same group).
//   - PeerApprovalFallbackGroupName: the peer approval fallback group
//     ("Devops Approval" in the ServiceNow flow). A Normal change's peer stage
//     draws its approvers from the active internal members of the change's
//     assigned group; when there is no assigned group, or it yields nobody
//     eligible (no active internal member other than the creator), this group
//     is used. Who is experienced enough to peer-approve is decided when
//     people are added to the group, not when the stage is provisioned.
//
// CAB Approval is created by migration 0188_change_request_approval_groups.sql when
// absent (that migration also created an "ECAB Approval" group, which nothing
// resolves any more and which is left in place).
const (
	CABApprovalGroupName          = "CAB Approval"
	PeerApprovalFallbackGroupName = "Devops Approval"
)

// ChangeRequestState represents the current workflow state of a change request.
type ChangeRequestState string

const (
	ChangeRequestStateNew              ChangeRequestState = "new"
	ChangeRequestStateAssess           ChangeRequestState = "assess"
	ChangeRequestStateAuthorize        ChangeRequestState = "authorize"
	ChangeRequestStateCustomerApproval ChangeRequestState = "customer_approval"
	ChangeRequestStateScheduled        ChangeRequestState = "scheduled"
	ChangeRequestStateImplement        ChangeRequestState = "implement"
	ChangeRequestStateReview           ChangeRequestState = "review"
	ChangeRequestStateCustomerReview   ChangeRequestState = "customer_review"
	ChangeRequestStateRollback         ChangeRequestState = "rollback"
	ChangeRequestStateClosed           ChangeRequestState = "closed"
	ChangeRequestStateCanceled         ChangeRequestState = "canceled"
)

// ChangeRequestImpact represents the impact level of a change request.
type ChangeRequestImpact string

const (
	ChangeRequestImpactHigh   ChangeRequestImpact = "high"
	ChangeRequestImpactMedium ChangeRequestImpact = "medium"
	ChangeRequestImpactLow    ChangeRequestImpact = "low"
)

// ChangeRequestRisk represents the risk level of a change request.
type ChangeRequestRisk string

const (
	ChangeRequestRiskHigh     ChangeRequestRisk = "high"
	ChangeRequestRiskModerate ChangeRequestRisk = "moderate"
	ChangeRequestRiskLow      ChangeRequestRisk = "low"
)

// ChangeRequestPriority represents the priority of a change request.
type ChangeRequestPriority string

const (
	ChangeRequestPriorityCritical ChangeRequestPriority = "critical"
	ChangeRequestPriorityHigh     ChangeRequestPriority = "high"
	ChangeRequestPriorityModerate ChangeRequestPriority = "moderate"
	ChangeRequestPriorityLow      ChangeRequestPriority = "low"
)

// ChangeRequestCategory represents the category of a change request.
type ChangeRequestCategory string

const (
	ChangeRequestCategoryHardware             ChangeRequestCategory = "hardware"
	ChangeRequestCategorySoftware             ChangeRequestCategory = "software"
	ChangeRequestCategoryService              ChangeRequestCategory = "service"
	ChangeRequestCategorySystemSoftware       ChangeRequestCategory = "system_software"
	ChangeRequestCategoryApplicationsSoftware ChangeRequestCategory = "applications_software"
	ChangeRequestCategoryNetwork              ChangeRequestCategory = "network"
	ChangeRequestCategoryTelecom              ChangeRequestCategory = "telecom"
	ChangeRequestCategoryDocumentation        ChangeRequestCategory = "documentation"
	ChangeRequestCategoryOther                ChangeRequestCategory = "other"
	ChangeRequestCategoryRegularReleaseCloud  ChangeRequestCategory = "regular_release_cloud"
	ChangeRequestCategoryHotfixReleaseCloud   ChangeRequestCategory = "hotfix_release_cloud"
	ChangeRequestCategoryDevOps               ChangeRequestCategory = "devops"
	ChangeRequestCategoryCloudComputing       ChangeRequestCategory = "cloud_computing"
)

// ChangeRequest is the full change request detail returned by GET /change-requests/{id}.
// It extends SearchChangeRequestView with additional fields.
type ChangeRequest struct {
	SearchChangeRequestView
	CreatedBy           string  `json:"createdBy"`
	Justification       *string `json:"justification"`
	ImpactDescription   *string `json:"impactDescription"`
	ServiceOutage       *string `json:"serviceOutage"`
	CommunicationPlan   *string `json:"communicationPlan"`
	RollbackPlan        *string `json:"rollbackPlan"`
	TestPlan            *string `json:"testPlan"`
	HasCustomerApproved bool    `json:"hasCustomerApproved"`
	HasCustomerReviewed bool    `json:"hasCustomerReviewed"`
	// CustomerApprovalRequired / CustomerReviewRequired are the creation
	// form's two checkboxes: the change needs the customer's approval before
	// it is scheduled / the customer's review before it is closed. They drive
	// LegalNextStates. Distinct from HasCustomerApproved / HasCustomerReviewed,
	// which record the customer's outcome.
	CustomerApprovalRequired bool       `json:"customerApprovalRequired"`
	CustomerReviewRequired   bool       `json:"customerReviewRequired"`
	ApprovedBy               *EntityRef `json:"approvedBy"`
	ApprovedOn               *string    `json:"approvedOn"`
	LegalNextStates          []string   `json:"legalNextStates"`

	// CustomerCanAnswer is the VIEWER-specific "may I answer this change
	// request now": true when the caller is a customer (an external caller)
	// who, at this moment, could give the customer's approval / review of it
	// (PATCH {isCustomerApproved} in Customer Approval, {isCustomerReviewed} in
	// Customer Review). In Customer Approval it is also the "may propose a new
	// implementation time" signal, apart from the change being on hold (onHold),
	// which refuses a proposal and not an answer. It is computed on the
	// PostgreSQL data source for external callers only, from the same
	// rules the answer itself is checked against (see
	// repository.customerCanAnswer): the change is in Customer Approval /
	// Customer Review, the caller is a registered PORTAL_USER contact of its
	// project who holds a REQUESTED approval on the live customer stage of that
	// state, and is not blocked from approving (the creator is). It is false for
	// every other state, for the contact who has already been superseded
	// (a sibling answered, the change moved on, the window was re-scheduled),
	// and for any customer who was not asked.
	//
	// A pointer so that "not computed" stays distinct from false: absent (nil,
	// omitted from the JSON) for staff and internal callers, and when the check
	// could not be made. A client
	// that finds it absent falls back to what it knew before the field existed.
	CustomerCanAnswer *bool `json:"customerCanAnswer,omitempty"`

	// CustomerProposal is the conversation about a time the customer proposed
	// (see ChangeRequestCustomerProposal): present on the PostgreSQL data source
	// when customer_updated_on is set, absent otherwise. It is derived from the two
	// synced columns customer_updated_on / customer_updated_date_confirmation,
	// the approver rows and the record of who proposed the time (migration 0249).
	CustomerProposal *ChangeRequestCustomerProposal `json:"customerProposal,omitempty"`

	// The fields below are change-request field-parity additions. All 20 are
	// present on GET /change-requests/{id} and the PATCH receipt (both share
	// the same mapper); none are on the search response, which was
	// deliberately left untouched.

	// Group B -- the create path already writes these; this is the first time
	// they are read back.
	ImplementationPlan *string    `json:"implementationPlan"`
	Priority           *string    `json:"priority"`
	Category           *string    `json:"category"`
	RequestedBy        *EntityRef `json:"requestedBy"`

	// ImplementationDeviation is the "Deviation from the implementation plan":
	// what the implementation or the review actually did differently from
	// ImplementationPlan (rich text). Unlike the plan, it is recorded after the
	// approval: from implement on, until the change request is closed, canceled
	// or rolled back. A clone copies it, and the clone must fold it into its plan
	// and clear it before Request Approval. Internal: null for a restricted
	// (customer) caller, the same line Tags draws. Null when the backing data
	// source has no such field.
	ImplementationDeviation *string `json:"implementationDeviation"`

	// Group C1 -- real content the shared API did not surface before.
	AffectedServicesText   *string `json:"affectedServicesText"`
	AffectedComponentsText *string `json:"affectedComponentsText"`
	RollbackDurationText   *string `json:"rollbackDurationText"`
	// DeploymentProducts follow from Deployments (see
	// CreateChangeRequestRequest.ProjectID). Always a JSON array on the
	// PostgreSQL data source (empty when none). DeploymentProducts names read
	// "<product> <version>".
	DeploymentProducts []EntityRef `json:"deploymentProducts"`
	// CustomerContacts is the change request's Customer Group: the REGISTERED
	// portal-user contacts of its Customer Project, computed live on every read
	// (nothing is stored), name order. Always a JSON array on the PostgreSQL
	// data source: empty without a project or without registered contacts.
	// Read-only -- they are the customer's approvers at Customer Approval /
	// Customer Review.
	CustomerContacts []ChangeRequestCustomerContact `json:"customerContacts"`

	// Tags are the labels attached to the change request's work_item through
	// work_item_tag -- the same rows, read by the same helper (fetchCaseTags),
	// as CaseView.Tags, and managed through the same POST /cases/{id}/tags,
	// DELETE /cases/{id}/tags/{tagId} and POST /tags/search, which take a work
	// item id and accept a change request's. Tags are internal bookkeeping:
	// an array (empty when none) for an Unrestricted (staff) caller, and null for
	// every other read -- a customer (restricted) caller, or a lookup that failed
	// (best-effort, like the case read).
	Tags []Tag `json:"tags"`

	// StandardChange names the standard change template (and version) the change
	// request was raised from, with the values its parameters were given. Staff
	// only, PostgreSQL data sources only; omitted for a change request not raised
	// from a template, and for every other reader. While it is set, the fields the
	// template specifies are read-only (errorCode
	// change_request_standard_template_field).
	StandardChange *ChangeRequestStandardChange `json:"standardChange,omitempty"`

	// Group C2 -- carried for parity, read-through only; no write path is
	// exposed for any of these seven.
	// ChangeRequestType is named to avoid colliding with the ChangeRequestType
	// enum type; it is a distinct, unvalidated choice-list value.
	ChangeRequestType            *string     `json:"changeRequestType"`
	Likelihood                   *string     `json:"likelihood"`
	IsPlanningVisibleToCustomers bool        `json:"isPlanningVisibleToCustomers"`
	ConfirmCustomerUpdatedDate   *string     `json:"confirmCustomerUpdatedDate"`
	CustomerUpdatedOn            *string     `json:"customerUpdatedOn"`
	Labels                       []string    `json:"labels"`
	Deployments                  []EntityRef `json:"deployments"`

	// Group D -- system-maintained, read-only in the dictionary.
	WorkStart    *string `json:"workStart"`
	WorkEnd      *string `json:"workEnd"`
	GitReference *string `json:"gitReference"`
}

// ChangeRequestCustomerProposal is what the change request says about a time the
// customer proposed for it. The previous system already modelled that conversation and
// the synced schema carries it: change_request.customer_updated_on is the customer's
// proposed plan START and change_request.customer_updated_date_confirmation is WSO2's
// answer, AGREE or DISAGREE (the confirmation of the proposed date). Who proposed it is
// recorded by the proposal itself (customer_proposed_by_user_id / customer_proposed_for /
// customer_proposed_on, migration 0249). The object is derived on every read.
//
// Answer is one of
//
//   - "pending":     the change is in Customer Approval, the proposed start differs from
//     the planned start, WSO2 has not answered, and no approval but the customer's own is
//     still asked -- the only state WSO2 can act on (Accept proposed time / Propose a
//     different time). The planned window (PlannedStartOn / PlannedEndOn) is still the
//     one WSO2 planned: a proposal changes nothing until WSO2 answers. A stored time that
//     nobody is recorded as having proposed is pending for a staff reader (ProposerRecorded
//     false, nothing to accept) and "unanswered" for a customer.
//   - "agreed":      WSO2 accepted it (AGREE).
//   - "disagreed":   WSO2 asked for a different time (DISAGREE).
//   - "unanswered":  history -- the change moved on, or the proposal is the planned start
//     already, without an answer.
type ChangeRequestCustomerProposal struct {
	// StartOn is the proposed plan start (customer_updated_on), RFC 3339 in UTC.
	StartOn string `json:"startOn"`
	// EndOn is the proposed end: StartOn plus the length of the planned window (a
	// proposal is a start; the planned length is kept). Present only while the answer
	// is "pending" and the planned window has a length.
	EndOn  *string `json:"endOn,omitempty"`
	Answer string  `json:"answer"`
	// ProposerRecorded says whether a registered contact of the change's project is
	// recorded as having proposed the time: while the answer is "pending", true when the
	// proposal's own record (customer_proposed_by_user_id, written with the proposal) is
	// about the stored time and names a contact who is still a registered contact of the
	// project. A later write to the change by anybody else (a work note, the hold, another
	// writer's write to the work item) does not change it; only a new round does: entering
	// Customer Approval, or a plain Re-schedule, voids it. A change with no record
	// (customer_proposed_for NULL: a time stored before migration 0249, or one written later
	// by another writer on a change that has had no proposal since it entered Customer
	// Approval) is read by the rule that held before 0249: the change's last writer
	// (work_item.updated_by) when that is a registered contact; a write that replaces that
	// writer records them first when they have a user record (migration 0250), so such a
	// proposal stays recorded whoever writes to the change after it. No comment, audit or
	// other log is read. False when nobody is recorded -- a date a WSO2 user wrote in the
	// previous system, one left over from an older cycle, a stored time another writer
	// moved off its record, a contact who has left the project or whose user was deleted.
	// A time nobody is recorded as having proposed is not a proposal WSO2 can accept
	// (CanAccept is false, Accept is refused) and the banner says the proposer is not
	// recorded; proposing a different time is the way on, and the customer then approves
	// it. Absent unless pending. A customer is only ever shown a pending time that
	// somebody is recorded as having proposed (otherwise they read "unanswered").
	ProposerRecorded *bool `json:"proposerRecorded,omitempty"`
	// ProposedByName / ProposedByEmail / ProposedOn: the proposer and the time, only
	// for a staff reader, only while pending and ProposerRecorded is true.
	ProposedByName  *string `json:"proposedByName,omitempty"`
	ProposedByEmail *string `json:"proposedByEmail,omitempty"`
	ProposedOn      *string `json:"proposedOn,omitempty"`
	// ProposedByViewer is set for an external caller (a customer) while the answer is
	// "pending": whether the proposer is the person reading. No names or emails reach a
	// customer.
	ProposedByViewer *bool `json:"proposedByViewer,omitempty"`
	// CanAccept (a staff reader, while "pending"): whether "Accept proposed time"
	// would be accepted right now; when it would not, AcceptBlockedReason says why in
	// the words of the refusal the PATCH would give (nobody is recorded as having
	// proposed the time, the proposed start has passed, the change is on hold, the
	// planned window has no length to keep). The server stays the authority: every act
	// re-checks under the row lock.
	CanAccept           *bool   `json:"canAccept,omitempty"`
	AcceptBlockedReason *string `json:"acceptBlockedReason,omitempty"`
}

// ChangeRequestApproverType is a string enum for the kind of approver assigned to an
// approval stage: a static ServiceNow group, or the change request's dynamic customer contact.
type ChangeRequestApproverType string

const (
	ChangeRequestApproverTypeStaticGroup    ChangeRequestApproverType = "STATIC_GROUP"
	ChangeRequestApproverTypeDynamicContact ChangeRequestApproverType = "DYNAMIC_CONTACT"
)

// ChangeRequestApprovalStatus is a string enum for the overall status of an approval stage.
type ChangeRequestApprovalStatus string

const (
	ChangeRequestApprovalStatusApproved ChangeRequestApprovalStatus = "APPROVED"
	ChangeRequestApprovalStatusRejected ChangeRequestApprovalStatus = "REJECTED"
	ChangeRequestApprovalStatusPending  ChangeRequestApprovalStatus = "PENDING"
)

// ChangeRequestApprover is a single approver's response within an approval stage.
// Status is an open string set (e.g. APPROVED, NOT_REQUIRED, REQUESTED, REJECTED,
// CANCELLED, NO_CONSENSUS, or an unrecognized value uppercased) rather than a fixed
// enum, so it is passed through as-is rather than validated against a closed list.
type ChangeRequestApprover struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	CreatedOn   *string `json:"createdOn"`
	RespondedOn *string `json:"respondedOn"`
	Comments    *string `json:"comments"`
	// CanDecide is true only on the CALLING user's own approver row, and only
	// when that row is still REQUESTED and the caller may actually decide it
	// right now: they are not the change request's creator/requester, and (for
	// an internal stage: peer, CAB, review) are an active internal user,
	// and the change request is in the state the row's stage belongs to (a
	// REQUESTED row on a stage the change has moved past is false). The webapp
	// should render
	// Approve/Reject exactly when this is true. Populated by the Postgres data
	// source only; always false on every other row and under the ServiceNow
	// data source (where ServiceNow itself enforces who may decide).
	CanDecide bool `json:"canDecide"`
}

// ChangeRequestApproval represents a single approval stage (e.g. Assess, Authorize,
// Customer Approval) on a change request, along with the individual approvers within
// that stage. A change request may have zero to several stages depending on its
// current state.
type ChangeRequestApproval struct {
	Stage        string                      `json:"stage"`
	ApproverType ChangeRequestApproverType   `json:"approverType"`
	ApproverName string                      `json:"approverName"`
	Status       ChangeRequestApprovalStatus `json:"status"`
	// AssignmentGroup is the "group" row this stage was provisioned against
	// (approval_stage.assignment_group_id), so a client can open it
	// (GET /groups/{id}) and list who sits in it. null for the Customer
	// Approval / Customer Review stages (their approvers are the project's
	// registered contacts, not a group) and for any stage recorded against no
	// group. ApproverName is
	// unchanged and still carries the display name.
	AssignmentGroup *ChangeRequestApprovalGroup `json:"assignmentGroup"`
	Approvers       []ChangeRequestApprover     `json:"approvers"`
}

// ChangeRequestApprovalGroup is the id and name of the group an approval stage
// is assigned to.
type ChangeRequestApprovalGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ChangeRequestApprovals is the response for GET /change-requests/{id}/approvals.
type ChangeRequestApprovals struct {
	Approvals []ChangeRequestApproval `json:"approvals"`
}

// ChangeRequestApprovalDecisionRequest is the request body for
// POST /change-requests/{id}/approvals/decision.
type ChangeRequestApprovalDecisionRequest struct {
	// Decision is the caller's decision on their own pending approval
	// ("approved" or "rejected").
	Decision string `json:"decision"`
}

// ChangeRequestApprovalDecisionResponse is the response for
// POST /change-requests/{id}/approvals/decision.
type ChangeRequestApprovalDecisionResponse struct {
	// ID is the UUID of the approval record that was decided.
	ID string `json:"id"`
	// State is the resulting state of the approval ("approved" or "rejected").
	State string `json:"state"`
}
