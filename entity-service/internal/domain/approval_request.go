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

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"
)

// What an approval request can be about. A new kind is added here and in the
// service's allow-list; the table takes any entity_type.
const (
	ApprovalEntityBanner       = "banner"
	ApprovalEntityAnnouncement = "announcement"
	// ApprovalEntityAnnouncementUpdate is a follow-up on a published announcement;
	// its entity id is the update row's id.
	ApprovalEntityAnnouncementUpdate = "announcement_update"
)

// Approval request statuses.
const (
	ApprovalStatusPending   = "pending"
	ApprovalStatusApproved  = "approved"
	ApprovalStatusRejected  = "rejected"
	ApprovalStatusCancelled = "cancelled"
)

// Machine-readable refusals of the approval flow (apierror's errorCode).
const (
	ApprovalCodeRequired       = "approval_required"
	ApprovalCodeNotApplicable  = "approval_not_applicable"
	ApprovalCodeAlreadyPending = "approval_already_pending"
	ApprovalCodeNotPending     = "approval_not_pending"
	ApprovalCodeSelfDecision   = "approval_self_decision"
	ApprovalCodeContentChanged = "approval_content_changed"
	ApprovalCodeRequesterOnly  = "approval_requester_only"
)

// Limits the service applies before a request is stored.
const (
	MaxApprovalTitleRunes   = 200
	MaxApprovalSummaryRunes = 2000
	// MaxApprovalNotifyRecipients covers the portal's approvers (50) plus the
	// people a requester adds (20), so a merged list is never cut silently.
	MaxApprovalNotifyRecipients = 70
	// MaxApprovalMessageRunes bounds the requester's note (HTML) to the approvers.
	MaxApprovalMessageRunes = 20000
)

// ApprovalRequest is one row of approval_request. Stale is true for an
// approved banner request whose banner has changed since (its hash no longer
// matches), so the approval no longer lets it publish.
type ApprovalRequest struct {
	ID              string     `json:"id"`
	EntityType      string     `json:"entityType"`
	EntityID        string     `json:"entityId"`
	Title           string     `json:"title"`
	Summary         *string    `json:"summary"`
	Status          string     `json:"status"`
	RequestedBy     string     `json:"requestedBy"`
	RequestedByName *string    `json:"requestedByName"`
	RequestedOn     time.Time  `json:"requestedOn"`
	ApprovedBy      *string    `json:"approvedBy"`
	ApprovedOn      *time.Time `json:"approvedOn"`
	RejectedBy      *string    `json:"rejectedBy"`
	RejectedOn      *time.Time `json:"rejectedOn"`
	DecisionNote    *string    `json:"decisionNote"`
	CancelledOn     *time.Time `json:"cancelledOn"`
	Stale           bool       `json:"stale"`
	// Recipients are the approvers emailed (To) when the request was opened, as
	// they were then; CCRecipients are the people the requester added (Cc).
	// Neither holds the requester. Both are empty when no email was sent.
	Recipients   []string `json:"recipients"`
	CCRecipients []string `json:"ccRecipients"`
	// Message is the requester's note to the approvers (HTML, as the rich text
	// editor produced it), empty when there is none. Sanitise before rendering.
	Message string `json:"message"`
	// ContentHash is internal: it is never put on the wire.
	ContentHash *string `json:"-"`
}

// ApprovalRequestDetail is GET /approval-requests/{id}: the request plus a
// preview of what is being approved. Exactly one of Banner and Announcement is
// set, by EntityType; both are nil when the entity no longer exists.
type ApprovalRequestDetail struct {
	ApprovalRequest
	Banner       *ApprovalBannerPreview       `json:"banner,omitempty"`
	Announcement *ApprovalAnnouncementPreview `json:"announcement,omitempty"`
}

// ApprovalBannerPreview is the banner as the approver is shown it.
type ApprovalBannerPreview struct {
	HTML                    string     `json:"html"`
	VisibleInCustomerPortal bool       `json:"visibleInCustomerPortal"`
	VisibleInCsmPortal      bool       `json:"visibleInCsmPortal"`
	StartsAt                *time.Time `json:"startsAt"`
	ExpiresAt               *time.Time `json:"expiresAt"`
	// CreatedBy is the email of whoever created the banner.
	CreatedBy string `json:"createdBy,omitempty"`
}

// ApprovalAnnouncementPreview is the announcement as the approver is shown it.
type ApprovalAnnouncementPreview struct {
	Subject                string `json:"subject"`
	Description            string `json:"description"`
	IsSecurityAnnouncement bool   `json:"isSecurityAnnouncement"`
	// DryRunCaseID is the sample case the dry run created, the one the
	// approver can open to see how the announcement will look. Empty when none.
	DryRunCaseID string `json:"dryRunCaseId,omitempty"`
	// DryRunProjectID is the project that sample case is in (the test
	// project), which the customer portal link needs.
	DryRunProjectID string `json:"dryRunProjectId,omitempty"`
	// CreatedBy is the email of whoever wrote the announcement.
	CreatedBy string `json:"createdBy,omitempty"`
	// Audience words who it is sent to: the criteria chosen and how many projects
	// they resolve to (see DescribeAnnouncementAudience).
	Audience string `json:"audience,omitempty"`
	// Projects are, for an audience of specific projects, the ones chosen (key
	// and id, so each can be opened); ProjectsMore counts any beyond the first
	// ones named.
	Projects     []ApprovalProjectRef `json:"projects,omitempty"`
	ProjectsMore int                  `json:"projectsMore,omitempty"`
	// UpdateContent is, for a follow-up (entity type announcement_update), the
	// text to post as a comment on every case; the rest describes the
	// announcement it belongs to. Empty for an announcement itself.
	UpdateContent string `json:"updateContent,omitempty"`
}

// ApprovalProjectRef names a project by key, with the id to open it.
type ApprovalProjectRef struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// ApprovalBannerSummary is a banner's latest approval request, carried on the
// admin list of banners as `approval`.
type ApprovalBannerSummary struct {
	ID           string     `json:"id"`
	Status       string     `json:"status"`
	ApprovedBy   *string    `json:"approvedBy"`
	ApprovedOn   *time.Time `json:"approvedOn"`
	Stale        bool       `json:"stale"`
	DecisionNote *string    `json:"decisionNote"`
}

// CreateApprovalRequestRequest is the body of POST /approval-requests.
type CreateApprovalRequestRequest struct {
	EntityType string `json:"entityType"`
	EntityID   string `json:"entityId"`
	Title      string `json:"title,omitempty"`
	Summary    string `json:"summary,omitempty"`
	// SendEmail is whether the approvers are emailed; nil means yes. NotifyEmails
	// are the approvers (To), CCEmails the people the requester added (Cc) and
	// Message an optional note (HTML) shown in the email.
	SendEmail    *bool    `json:"sendEmail,omitempty"`
	NotifyEmails []string `json:"notifyEmails,omitempty"`
	CCEmails     []string `json:"ccEmails,omitempty"`
	Message      string   `json:"message,omitempty"`
}

// ApprovalDecisionRequest is the body of approve, reject and cancel. Note is
// required to reject.
type ApprovalDecisionRequest struct {
	Note string `json:"note,omitempty"`
}

// SearchApprovalRequestsRequest is the body of POST /approval-requests/search.
type SearchApprovalRequestsRequest struct {
	EntityType  string     `json:"entityType,omitempty"`
	EntityID    string     `json:"entityId,omitempty"`
	Statuses    []string   `json:"statuses,omitempty"`
	RequestedBy string     `json:"requestedBy,omitempty"`
	Limit       int        `json:"limit,omitempty"`
	Offset      int        `json:"offset,omitempty"`
	Pagination  Pagination `json:"-"`
}

// SearchApprovalRequestsResponse is the body of POST /approval-requests/search.
type SearchApprovalRequestsResponse struct {
	Requests []ApprovalRequest `json:"requests"`
	Total    int               `json:"total"`
	Limit    int               `json:"limit"`
	Offset   int               `json:"offset"`
}

// BannerContentHash fingerprints what an approver is shown for a banner: the
// stamped HTML, both audience switches and the start and end. The order and
// status are left out on purpose: moving a banner in the stack or publishing it
// does not change what was approved. Times are truncated to the microsecond
// the driver stores, so a value read back hashes the same as the value
// that was written.
func BannerContentHash(html string, customer, csm bool, startsAt, expiresAt *time.Time) string {
	h := sha256.New()
	write := func(s string) {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
	}
	write(html)
	write(strconv.FormatBool(customer))
	write(strconv.FormatBool(csm))
	for _, t := range []*time.Time{startsAt, expiresAt} {
		if t == nil {
			write("-")
			continue
		}
		write(t.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano))
	}
	return hex.EncodeToString(h.Sum(nil))
}
