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

package events

// TypeApprovalRequested is published when someone asks for a banner or an
// announcement to be approved. Recipients are the approvers to tell, resolved
// by csm-portal-backend and passed through. csm-notification-service sends the
// email from it. Keyed by the approval request id on the shared case topic.
const TypeApprovalRequested Type = "approval.requested"

// TypeApprovalDecided is published when an approver approves or rejects a
// request. Recipients is the person who asked.
const TypeApprovalDecided Type = "approval.decided"

// Decisions in ApprovalDecidedPayload.Decision.
const (
	ApprovalDecisionApproved = "approved"
	ApprovalDecisionRejected = "rejected"
)

// ApprovalRequestedPayload is the payload of TypeApprovalRequested.
// csm-notification-service decodes it strictly: keep both copies identical.
// RequestedOn is RFC 3339.
type ApprovalRequestedPayload struct {
	ApprovalID      string `json:"approvalId"`
	EntityType      string `json:"entityType"`
	EntityID        string `json:"entityId"`
	Title           string `json:"title"`
	Summary         string `json:"summary"`
	RequestedBy     string `json:"requestedBy"`
	RequestedByName string `json:"requestedByName"`
	RequestedOn     string `json:"requestedOn"`
	// Recipients are the approvers (To); CCRecipients the people the requester
	// added (Cc). RecipientNames maps a Recipients address (lower case) to that
	// person's first name, for the greeting; an address with no name is left out.
	Recipients     []string          `json:"recipients"`
	CCRecipients   []string          `json:"ccRecipients"`
	RecipientNames map[string]string `json:"recipientNames"`
	// Message is the requester's note to the approvers: HTML, not yet sanitised.
	Message string `json:"message"`
	// SampleCaseID is, for an announcement, the dry-run case the approver can
	// open to see how it will look; empty otherwise.
	SampleCaseID string `json:"sampleCaseId"`
	// SampleProjectID is the project the sample case is in, for the customer
	// portal link.
	SampleProjectID string `json:"sampleProjectId"`
	// CreatedBy is the email of whoever created the banner or wrote the
	// announcement, who is copied on the email.
	CreatedBy string `json:"createdBy"`
	// Audience words, for an announcement, who it is sent to: the criteria chosen
	// and how many projects they resolve to.
	Audience string `json:"audience"`
	// Projects are, for an announcement sent to specific projects, the ones chosen
	// (key and id, so the email can link each); ProjectsMore counts any beyond those named.
	Projects     []ApprovalProject `json:"projects"`
	ProjectsMore int               `json:"projectsMore"`
	// VisibleInCustomerPortal and VisibleInCsmPortal are, for a banner, the
	// portals it shows on, so the email can link to each.
	VisibleInCustomerPortal bool `json:"visibleInCustomerPortal"`
	VisibleInCsmPortal      bool `json:"visibleInCsmPortal"`
}

// ApprovalDecidedPayload is the payload of TypeApprovalDecided. DecidedOn is
// RFC 3339; Note is the approver's note, empty when they left none.
type ApprovalDecidedPayload struct {
	ApprovalID    string   `json:"approvalId"`
	EntityType    string   `json:"entityType"`
	EntityID      string   `json:"entityId"`
	Title         string   `json:"title"`
	Decision      string   `json:"decision"`
	DecidedBy     string   `json:"decidedBy"`
	DecidedByName string   `json:"decidedByName"`
	DecidedOn     string   `json:"decidedOn"`
	Note          string   `json:"note"`
	Recipients    []string `json:"recipients"`
	// CCRecipients are copied on the decision, as they were on the request.
	CCRecipients []string `json:"ccRecipients"`
	// CreatedBy is the email of whoever created the banner or wrote the
	// announcement, who is copied on the email.
	CreatedBy string `json:"createdBy"`
}

// ApprovalProject names a project by key, with the id to link it.
type ApprovalProject struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}
