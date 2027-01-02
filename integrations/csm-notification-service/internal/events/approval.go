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

// Approval decisions in ApprovalDecidedPayload.Decision.
const (
	ApprovalDecisionApproved = "approved"
	ApprovalDecisionRejected = "rejected"
)

// ApprovalRequestedPayload is TypeApprovalRequested's payload. Mirrors
// entity-service's copy (decoded with DisallowUnknownFields). EntityType is
// "banner" or "announcement" today, but is not a closed set here: an unknown
// type is still a valid notice, labelled generically. RequestedOn is RFC 3339.
type ApprovalRequestedPayload struct {
	ApprovalID      string `json:"approvalId"`
	EntityType      string `json:"entityType"`
	EntityID        string `json:"entityId"`
	Title           string `json:"title"`
	Summary         string `json:"summary,omitempty"`
	RequestedBy     string `json:"requestedBy"`
	RequestedByName string `json:"requestedByName,omitempty"`
	RequestedOn     string `json:"requestedOn"`
	// Recipients are the approvers to email (To); CCRecipients the people the
	// requester added (Cc). RecipientNames maps a Recipients address (lower case)
	// to that person's first name, for the greeting.
	Recipients     []string          `json:"recipients"`
	CCRecipients   []string          `json:"ccRecipients,omitempty"`
	RecipientNames map[string]string `json:"recipientNames,omitempty"`
	// Message is the requester's note to the approvers: HTML, sanitised before it
	// is put in the email.
	Message string `json:"message,omitempty"`
	// SampleCaseID is, for an announcement, the dry-run case the approver can
	// open to see how it will look.
	SampleCaseID string `json:"sampleCaseId,omitempty"`
	// SampleProjectID is the project the sample case is in, for the customer
	// portal link.
	SampleProjectID string `json:"sampleProjectId,omitempty"`
	// CreatedBy is the email of whoever created the banner or wrote the
	// announcement, who is copied on the email.
	CreatedBy string `json:"createdBy,omitempty"`
	// Audience words, for an announcement, who it is sent to: the criteria chosen
	// and how many projects they resolve to.
	Audience string `json:"audience,omitempty"`
	// Projects are, for an announcement sent to specific projects, the ones chosen
	// (key and id, so the email can link each); ProjectsMore counts any beyond those named.
	Projects     []ApprovalProject `json:"projects,omitempty"`
	ProjectsMore int               `json:"projectsMore,omitempty"`
	// VisibleInCustomerPortal and VisibleInCsmPortal are, for a banner, the
	// portals it shows on.
	VisibleInCustomerPortal bool `json:"visibleInCustomerPortal,omitempty"`
	VisibleInCsmPortal      bool `json:"visibleInCsmPortal,omitempty"`
}

// ApprovalDecidedPayload is TypeApprovalDecided's payload. Recipients is the
// requester. DecidedOn is RFC 3339.
type ApprovalDecidedPayload struct {
	ApprovalID    string   `json:"approvalId"`
	EntityType    string   `json:"entityType"`
	EntityID      string   `json:"entityId"`
	Title         string   `json:"title"`
	Decision      string   `json:"decision"`
	DecidedBy     string   `json:"decidedBy"`
	DecidedByName string   `json:"decidedByName,omitempty"`
	DecidedOn     string   `json:"decidedOn"`
	Note          string   `json:"note,omitempty"`
	Recipients    []string `json:"recipients"`
	// CCRecipients are copied on the decision, as they were on the request.
	CCRecipients []string `json:"ccRecipients,omitempty"`
	// CreatedBy is the email of whoever created the banner or wrote the
	// announcement, who is copied on the email.
	CreatedBy string `json:"createdBy,omitempty"`
}

// ApprovalProject names a project by key, with the id to link it.
type ApprovalProject struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}
