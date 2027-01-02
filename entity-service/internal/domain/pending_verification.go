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

// PendingVerificationAddedReason is how a pending_verification entry entered
// the list.
type PendingVerificationAddedReason string

const (
	PendingVerificationAddedReasonAutoClosed PendingVerificationAddedReason = "AUTO_CLOSED"
	PendingVerificationAddedReasonManual     PendingVerificationAddedReason = "MANUAL"
)

// PendingVerificationPreviousStatus is the work item's state immediately
// before an auto-closed entry was added. Only ever set when AddedReason is
// AUTO_CLOSED — a manually-added entry always has this nil, since manual
// entries are only ever created from a work item that's already Closed (not
// a state this enum covers) and there is no staged sequence to record a
// "previous" state for.
type PendingVerificationPreviousStatus string

const (
	PendingVerificationPreviousStatusSolutionProposed PendingVerificationPreviousStatus = "SOLUTION_PROPOSED"
	PendingVerificationPreviousStatusAwaitingInfo     PendingVerificationPreviousStatus = "AWAITING_INFO"
	// PendingVerificationPreviousStatusWorkInProgress covers the CSM portal's
	// own close flow (apps/csm-portal/backend's state machine only ever
	// reaches Closed from Work In Progress or Solution Proposed), added
	// (migration 0269) once that backend needed to record an auto-closed
	// entry's real previous state instead of falling back to a manual entry.
	PendingVerificationPreviousStatusWorkInProgress PendingVerificationPreviousStatus = "WORK_IN_PROGRESS"
)

// PendingVerification is a single entry in a project's Pending Verification
// list — a work item (Case, Engagement, Security Report, Service Request,
// Announcement, or Change Request) flagged as needing formal customer
// sign-off before being considered done, either because the system
// auto-closed it while it was Solution Proposed/Awaiting Info, or because
// the customer manually flagged an already-Closed record.
//
// Like EventPublishFailure/SLAClock, this has no ServiceNow equivalent and
// is always backed by Postgres. WorkItemID is a
// real foreign key into work_item(id) — every in-scope record type is a
// work_item row (case-like types via the shared "case" extension table,
// Change Request via its own work_item extension), so this one FK covers
// all of them uniformly.
//
// RecordID/RecordNumber/RecordTitle/Severity/RecordType are never stored on
// this table — they're joined from work_item (and "case" where the record
// is case-like) at read time, so this list can never show a stale title or
// severity if the underlying record is later edited.
type PendingVerification struct {
	ID           string `json:"id"`
	WorkItemID   string `json:"workItemId"`
	RecordNumber string `json:"recordNumber"`
	// InternalID (work_item.wso2_id) is the record's own internal/WSO2 id
	// (e.g. "CUPRSUB-1170", a per-project prefix + counter), distinct from
	// RecordNumber (the record's human-readable number, e.g. "CS0441731") --
	// the same pairing Case.InternalID/Number already carries. Unlike
	// Case.InternalID (which stays a required, non-nullable string for
	// cross-repo contract reasons -- see that field's own doc comment), this
	// is a brand-new wire type with no existing contract to preserve, so it
	// stays nil/omitted rather than "" when the joined work_item row has no
	// wso2_id.
	InternalID     *string                            `json:"internalId,omitempty"`
	RecordTitle    string                             `json:"recordTitle"`
	Severity       *string                            `json:"severity"`
	RecordType     string                             `json:"recordType"`
	AddedReason    PendingVerificationAddedReason     `json:"addedReason"`
	PreviousStatus *PendingVerificationPreviousStatus `json:"previousStatus"`
	AddedOn        time.Time                          `json:"addedOn"`
	AddedBy        string                             `json:"addedBy"`
	VerifiedOn     *time.Time                         `json:"verifiedOn"`
	VerifiedBy     *string                            `json:"verifiedBy"`
	Note           *string                            `json:"note"`
}

// CreatePendingVerificationRequest is the input for
// POST /pending-verifications. AddedBy is never accepted from the caller —
// the service resolves it from the caller's own authenticated
// x-user-id-token, the same way CreateComment/CreateTimeCard already do,
// since a client-supplied value would let one caller attribute an entry to
// someone else.
type CreatePendingVerificationRequest struct {
	WorkItemID     string                             `json:"workItemId"`
	AddedReason    PendingVerificationAddedReason     `json:"addedReason"`
	PreviousStatus *PendingVerificationPreviousStatus `json:"previousStatus,omitempty"`
	Note           *string                            `json:"note,omitempty"`
	AddedBy        string                             `json:"-"`
}

// CreatePendingVerificationResponse is the response for
// POST /pending-verifications.
type CreatePendingVerificationResponse struct {
	Message             string              `json:"message"`
	PendingVerification PendingVerification `json:"pendingVerification"`
}

// VerifyPendingVerificationRequest is the input for
// PATCH /pending-verifications/{id}. VerifiedBy is never accepted
// from the caller, same reasoning as CreatePendingVerificationRequest.AddedBy.
type VerifyPendingVerificationRequest struct {
	ID         string `json:"-"`
	VerifiedBy string `json:"-"`
}

// VerifyPendingVerificationResponse is the response for
// PATCH /pending-verifications/{id}.
type VerifyPendingVerificationResponse struct {
	Message             string              `json:"message"`
	PendingVerification PendingVerification `json:"pendingVerification"`
}

// PendingVerificationSearchFilters holds the optional filter criteria for
// searching pending_verification entries. ProjectID is required — the
// Pending Verification list is always project-scoped. WorkItemID narrows to
// a single record's entries (used both by the Case Detail "is this pending
// verification?" check and by the Verifications tab history, the latter via
// IncludeVerified=true). WorkItemTypes narrows to one or more record types
// (the list page's type filter); a caller restricted to a subset of types
// (e.g. a Security-role user who may only ever see SRA records) enforces
// that by only ever sending the types it's allowed to ask for — this
// service has no identity/role layer of its own to enforce it independently.
// Kept on the wire for backward compatibility with callers still sending it,
// but the feature is now scoped to Case only (product decision, 2026-10-06):
// every search unconditionally returns CASE rows regardless of this field's
// value -- see buildSearchWhere's own hardcoded wi.type predicate. Remove
// this field once every caller has stopped sending it.
// VerifiedOnly, when true, overrides IncludeVerified entirely and narrows to
// one row per work_item_id — that work item's LATEST verification cycle
// (by added_on, not verified_on) — INCLUDED only when that latest cycle is
// itself verified. This is deliberately not "any work item ever verified":
// a case re-added for a second cycle after already being verified once
// (re-add-after-verified) must disappear from this set the moment the new
// cycle starts, even though its earlier, now-superseded cycle is still a
// verified row in the table — it belongs in the Unverified set until the
// new cycle is verified too, never in both at once. Added so the list
// page's Verified tab can paginate independently of the Unverified tab and
// show one entry per case rather than one per historical add-and-verify
// round. Every count field (Total/AutoClosedCount/ManualCount/TypeCounts) is
// computed against that same set. A work item's full multi-round history is
// still available, undeduped, via IncludeVerified=true (what the
// Verifications tab history panel uses).
type PendingVerificationSearchFilters struct {
	ProjectID     string   `json:"projectId"`
	WorkItemID    *string  `json:"workItemId,omitempty"`
	WorkItemTypes []string `json:"workItemTypes,omitempty"`
	// AddedReason narrows to entries added for this one reason (AUTO_CLOSED
	// or MANUAL) — backs the Support page's Auto-closed/Manual stat boxes,
	// which link straight into a pre-filtered view of the list rather than
	// landing on the unfiltered Unverified tab.
	AddedReason     *PendingVerificationAddedReason `json:"addedReason,omitempty"`
	SearchQuery     string                          `json:"searchQuery,omitempty"`
	IncludeVerified bool                            `json:"includeVerified,omitempty"`
	VerifiedOnly    bool                            `json:"verifiedOnly,omitempty"`
}

// SearchPendingVerificationsRequest is the input for
// POST /pending-verifications/search.
type SearchPendingVerificationsRequest struct {
	Pagination Pagination                       `json:"pagination"`
	Filters    PendingVerificationSearchFilters `json:"filters"`
}

// PendingVerificationTypeCount is one row of the per-type breakdown used to
// show a count next to each record type in the list page's type filter
// dropdown — computed against every filter except WorkItemTypes itself, so
// selecting one type doesn't hide the counts the others would have yielded.
type PendingVerificationTypeCount struct {
	RecordType string `json:"recordType"`
	Count      int    `json:"count"`
}

// SearchPendingVerificationsResponse is the paginated result of a
// pending_verification search. AutoClosedCount/ManualCount back the "Auto
// Marked"/"Manually Marked" summary tiles and, like Total, are computed
// against the current filters (not global counts).
type SearchPendingVerificationsResponse struct {
	PendingVerifications []PendingVerification          `json:"pendingVerifications"`
	Total                int                            `json:"total"`
	AutoClosedCount      int                            `json:"autoClosedCount"`
	ManualCount          int                            `json:"manualCount"`
	TypeCounts           []PendingVerificationTypeCount `json:"typeCounts"`
	Limit                int                            `json:"limit"`
	Offset               int                            `json:"offset"`
	HasMore              bool                           `json:"hasMore"`
}
