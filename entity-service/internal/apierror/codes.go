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

package apierror

// Machine-readable names of the refusals a client has to tell apart from the
// other refusals of the same HTTP status, returned as the error body's
// errorCode (ErrorResponse.ErrorCode) beside the human-readable message.
//
// They exist because a client must never branch on the wording of a message:
// the words are for people and change as they are improved, a code does not.
// A code is a contract, so it is only ever added to, never renamed or reused
// for another meaning, and it is a plain lower-case snake_case string. It never
// changes the HTTP status or the message of the refusal it names, and nothing
// is stored: it is attached where the refusal is raised.
//
// These are the refusals of a customer's answer to a change request and of a
// proposed implementation time (PATCH /change-requests/{id} from an external
// caller), and of the approvals/decision route they share a rule set with. A
// client that does not know a code (a newer server than the client) handles
// the refusal as it would any other of its status; a client that gets none (an
// older server) does the same.
const (
	// CodeChangeRequestOnHold is the 409 for a proposed implementation time on a
	// change request that WSO2 has on hold. The customer is still being asked, so
	// the answer itself is still possible; only the proposal is refused.
	CodeChangeRequestOnHold = "change_request_on_hold"

	// CodeChangeRequestScheduleChanged is the 409 for an answer that names the
	// planned window the customer was shown, when the change request's window
	// is no longer that one (it was re-scheduled behind an open page). Nothing
	// was recorded; reading the change request again shows the new time. WSO2's
	// own response to a customer's proposed time (Accept proposed time, propose
	// a different time) names the window it was shown the same way and is
	// refused with the same code.
	CodeChangeRequestScheduleChanged = "change_request_schedule_changed"

	// CodeChangeRequestApprovalNotPending is the 409 for an answer to an approval
	// that is no longer waiting for one: it was already answered (by the caller or
	// by a sibling contact), the change request has left the state the answer
	// belongs to, or no request for the answer is open at all.
	CodeChangeRequestApprovalNotPending = "change_request_approval_not_pending"

	// CodeChangeRequestNotProposable is the 409 for a proposed implementation
	// time on a change request that is not open to one: it is not in Customer
	// Approval, or nobody has been asked for the customer's approval.
	CodeChangeRequestNotProposable = "change_request_not_proposable"

	// CodeChangeRequestProposalNotNow is the 409 for a proposed implementation
	// time that cannot be taken right now although the change request is in
	// Customer Approval and the customer is being asked: another approval (not
	// the customer's) is being asked at the same time. The customer's own answer
	// is still possible; only the proposal is refused, as with
	// CodeChangeRequestOnHold.
	CodeChangeRequestProposalNotNow = "change_request_proposal_not_now"

	// CodeChangeRequestNoPlannedWindow is the 409 for a proposed implementation
	// time on a change request that has no planned window to move (a proposal
	// is a new start, and the planned length is kept). The customer is still
	// being asked; only the proposal is refused, as with CodeChangeRequestOnHold.
	CodeChangeRequestNoPlannedWindow = "change_request_no_planned_window"

	// CodeChangeRequestProposerNotRecorded is the 409 for WSO2's acceptance of a
	// stored time that nobody is recorded as having proposed: the date may have been
	// written by someone at WSO2 or left over from an earlier cycle, and accepting it
	// would schedule the change for a time no customer ever consented to. No staff
	// action stands in for the customer's own answer, so the acceptance is refused;
	// proposing a different time (which asks the customers to approve it) still works.
	CodeChangeRequestProposerNotRecorded = "change_request_proposer_not_recorded"

	// CodeChangeRequestNotAsked is the 403 for a contact of the project who holds
	// no REQUESTED row on the customer stage that is LIVE (the customer is being
	// asked, and this contact is not among those asked): registered after the
	// request went out, or a row of theirs cancelled directly. Only the contacts
	// asked may answer or propose. A request that was withdrawn -- a sibling's
	// answer settled the stage, or the change left the state -- is not this refusal:
	// no stage is live then, and an answer is a 409
	// CodeChangeRequestApprovalNotPending (a proposal, a 409
	// CodeChangeRequestNotProposable).
	CodeChangeRequestNotAsked = "change_request_not_asked"

	// CodeChangeRequestForbidden is the 403 for every other refusal of who may
	// act: not a registered contact of the change request's project, the change
	// request's own creator, or a field a customer may not set. The caller may
	// not do this here, now or later.
	CodeChangeRequestForbidden = "change_request_forbidden"

	// CodeIncidentAssignmentGroupNotAllowed is the 400 for POST /incidents with an
	// assignmentGroupId that is not an active support group of any service: the
	// group the create form offered may have been retired or unlinked since it
	// was listed. Nothing was created; listing the groups again
	// (POST /groups/search with supportGroupsOnly) shows the current ones. A
	// value that is not a UUID is a plain 400 with no code.
	CodeIncidentAssignmentGroupNotAllowed = "incident_assignment_group_not_allowed"

	// CodeIncidentHandoffNeedsAssignee is the 409 for a specialist handoff
	// ("Escalate to Special Ops") on an incident nobody is assigned to: the
	// assignee is the person responsible for the page to the SME on duty.
	CodeIncidentHandoffNeedsAssignee = "incident_handoff_needs_assignee"

	// CodeChangeRequestApprovedReadOnly is the 400 for a PATCH /change-requests/{id}
	// that changes a field of a change request that has been approved (CAB approval
	// received; a Standard change once scheduled): what was approved is what gets
	// implemented, so its fields are read-only. Work notes can still be added and the
	// lifecycle still moves. Nothing was written.
	CodeChangeRequestApprovedReadOnly = "change_request_approved_read_only"

	// CodeChangeRequestDeviationFinal is the 400 for a PATCH /change-requests/{id}
	// that changes the deviation from the implementation plan of a change request
	// that is closed, canceled or rolled back: the record is final. Resending the
	// stored value is accepted. Nothing was written.
	CodeChangeRequestDeviationFinal = "change_request_deviation_final"

	// CodeChangeRequestDeviationNotYet is the 400 for a PATCH /change-requests/{id}
	// that changes the deviation from the implementation plan before implementation
	// has started: it is recorded from Implement on. In New the only change accepted
	// is clearing one carried over from a cloned change request; from Assess to
	// Scheduled no change is. Resending the stored value is accepted. Nothing was
	// written.
	CodeChangeRequestDeviationNotYet = "change_request_deviation_not_yet"

	// CodeChangeRequestDeviationNotIncorporated is the 400 for Request Approval
	// ({state: "assess"} on a change request in New) while the change request still
	// has a deviation from the implementation plan (one a clone carried over): it
	// has to be folded into the implementation plan and cleared first, which the
	// same PATCH may do. Nothing was written.
	CodeChangeRequestDeviationNotIncorporated = "change_request_deviation_not_incorporated"

	// CodeChangeRequestStandardTemplateField is the 400 for a create or PATCH of a
	// change request raised from a standard change template that sets or changes a
	// field the template specifies (the plans, the impact and risk, the customer
	// gates, the type): those come from the CAB-approved template and cannot
	// deviate from it. Only the template's parameters and the fields it does not
	// specify are the caller's. Nothing was written.
	CodeChangeRequestStandardTemplateField = "change_request_standard_template_field"

	// CodeStandardChangeTemplateUnavailable is the 409 for creating a change request
	// from, or requesting approval of a change request raised from, a standard
	// change template that is no longer usable: suspended, retired, or revised
	// since (the version the caller named, or the change was raised from, is not
	// the template's current one). Nothing was written.
	CodeStandardChangeTemplateUnavailable = "standard_change_template_unavailable"

	// CodeStandardChangeTemplateOtherCustomer is the 400 for raising a change
	// request from a standard change template for a project that is not the
	// template's customer's (or for no project), and for a PATCH that moves a
	// change request raised from a template to another customer's project, and
	// for Request Approval of one whose project is no longer the template's
	// customer's (the Salesforce project sync re-parented it): a template is
	// pre-authorised for one customer's deployments only. Nothing was written.
	CodeStandardChangeTemplateOtherCustomer = "standard_change_template_other_customer"
)

// The refusals of a portal membership write (PATCH / DELETE /
// projects/{id}/contacts/{email} and the resend) while the contact's
// Salesforce half is owed by a deferred write (see
// service/project_membership_deferred_write.go). The portal tells them
// apart from the generic missing-id refusal, which has no code.
const (
	// CodeSalesforceSyncPending: the deferred write is still PENDING; the
	// write needs the Salesforce ids it will produce. Retrying later helps.
	CodeSalesforceSyncPending = "salesforce_sync_pending"
	// CodeSalesforceSyncFailed: the deferred write ended FAILED (or was
	// never published). Role changes and resend are refused; removing the
	// contact is allowed and runs locally.
	CodeSalesforceSyncFailed = "salesforce_sync_failed"
)

// CodeAttachmentRemoved is the 410 for an attachment (an inline comment image)
// that was deleted or removed after its work item closed. A client shows
// "removed" for it and a plain "not available" for a 404.
const CodeAttachmentRemoved = "attachment_removed"

// CodeWSO2CloudNoSubscription is the 409 for a WSO2 Cloud customer upgrade
// whose Salesforce account has no active opportunity: raising it (POST
// /wso2-cloud-requests) is refused, and the CSM portal refuses to approve one
// whose subscription has lapsed since.
const CodeWSO2CloudNoSubscription = "wso2_cloud_no_subscription"

// CodeWSO2CloudProjectTaken is the 409 for a WSO2 Cloud customer upgrade that
// names a Salesforce project already linked to another organization: a project
// has at most one org.
const CodeWSO2CloudProjectTaken = "wso2_cloud_project_taken"

// Refusals of an idempotent create (POST /cases/{id}/product-work-items).
const (
	// CodeIdempotencyKeyReused is the 409 for an idempotency key already used by
	// a different request body on the same case: the key names one request, so
	// nothing is created and the first request's result is not returned.
	CodeIdempotencyKeyReused = "idempotency_key_reused"

	// CodeRequestInProgress is the 409 for a request whose key another attempt is
	// still processing. Nothing was created by this call; retry the same request
	// shortly and it returns the first attempt's result.
	CodeRequestInProgress = "request_in_progress"
)

// Refusals of the product discussion link routes (POST /cases/{id}/product-work-items/links,
// DELETE /cases/{id}/product-work-items/{workItemId}/link). Nothing was changed.
const (
	// CodeCaseClosed: the case is closed.
	CodeCaseClosed = "case_closed"
	// CodeIssueResolved: the product discussion is resolved or closed.
	CodeIssueResolved = "issue_resolved"
	// CodeOriginatingLink: the case is the one the issue was raised from; that link is never removed.
	CodeOriginatingLink = "originating_link"
)

// Refusals of the product discussion write-back routes (POST /product-work-items/{id}/
// comments, /board-status, /close and /commands/{commandId}/retry). Nothing was
// queued.
const (
	// CodeLinkInactive: the issue's GitHub link is no longer ACTIVE (deleted or
	// transferred on GitHub).
	CodeLinkInactive = "link_inactive"
	// CodeNotWaitingOnCS: the stored board status is not WAITING_ON_CS.
	CodeNotWaitingOnCS = "not_waiting_on_cs"
	// CodeCommandPending: the issue already has an open command of this kind.
	CodeCommandPending = "command_pending"
	// CodeNoTrackingBoard: no product_repo_mapping row names a board for the issue's repository.
	CodeNoTrackingBoard = "no_tracking_board"
	// CodeAlreadyClosed: the stored GitHub state is already closed.
	CodeAlreadyClosed = "already_closed"
	// CodeNotClosed: the stored GitHub state is not closed, so it cannot be re-opened.
	CodeNotClosed = "not_closed"
	// CodeDiscussionClosed: the issue is closed; comments are refused while it is closed.
	CodeDiscussionClosed = "discussion_closed"
	// CodeCommandNotFailed: a retry was asked for a command that is not FAILED.
	CodeCommandNotFailed = "not_failed"
	// CodeUnsupportedStatus: the board status asked for is not one the portal sets.
	CodeUnsupportedStatus = "unsupported_status"
	// CodeLinkNotActive: the issue's GitHub link is not ACTIVE, so its content cannot be read.
	CodeLinkNotActive = "link_not_active"
	// CodeGitHubUnavailable: GitHub (through the engineering entity) could not be read.
	CodeGitHubUnavailable = "github_unavailable"
	// CodeGitHubIssueNotFound: the issue no longer exists on GitHub.
	CodeGitHubIssueNotFound = "github_issue_not_found"
)

// CodeReconcileInProgress: another POST /product-work-items/reconcile call holds the
// reconciliation lock; call again shortly. Nothing was done.
const CodeReconcileInProgress = "reconcile_in_progress"

// CodeRedeliveryInProgress: another POST /product-work-items/webhook-redeliveries call
// holds the redelivery lock; call again shortly. Nothing was done.
const CodeRedeliveryInProgress = "redelivery_in_progress"

// CodeAttachmentExpired is the 410 for an attachment whose file was removed because
// its work item stayed closed past the retention period.
const CodeAttachmentExpired = "attachment_expired"
