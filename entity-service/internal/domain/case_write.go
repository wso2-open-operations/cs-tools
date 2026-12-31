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
	"encoding/json"
	"time"
)

// UpdateCaseRequest is the input for PATCH /cases/{id}.
// At least one of State, Severity, WorkState, WatchList, AssigneeEmail, ParentID, RelatedCaseID,
// AutocloseHoldUntil, Subject, Description, DeploymentID, DeployedProductID,
// BestCaseFixEta, MostLikelyFixEta, or WorstCaseFixEta must be provided.
// State, Severity, WorkState, WatchList, AssigneeEmail, and ParentID are mutually exclusive of
// each other and of every other field in this request. RelatedCaseID, AutocloseHoldUntil,
// Subject, Description, DeploymentID, DeployedProductID, BestCaseFixEta, MostLikelyFixEta, and
// WorstCaseFixEta may be combined with each other in any subset within a single request.
// (AutocloseHoldUntil is supported for every case type except announcements,
// which have no auto-closure sequence.)
// An explicitly empty WatchList clears the case's watch list and counts as a provided field.
// ResolutionCode, Cause, and CloseNotes are optional resolution fields only allowed when
// State is closed or solution_proposed.
type UpdateCaseRequest struct {
	ID string `json:"-"`
	// ExpectedState, set by the service and never read from a request body, is the
	// state the service's checks were made against. The repository refuses the
	// write when the locked row is in another state, so a concurrent change cannot
	// slip past a check that skipped the resolution fields for an unchanged state.
	ExpectedState *CaseState     `json:"-"`
	State         *CaseState     `json:"state"`
	Severity      *CaseSeverity  `json:"severity"`
	WorkState     *CaseWorkState `json:"workState"`
	// Type transfers the case to another type. One of
	// "case" / "engagement" / "security_report_analysis" / "service_request" —
	// "announcement" and the hosting_* types are system-managed and are never
	// transfer targets. EngagementType and EngagementPaymentType are both required
	// alongside Type when transferring into "engagement"; CatalogID/CatalogItemID
	// (and optionally Variables) are required alongside Type when transferring into
	// "service_request". Neither combination is meaningful for any other Type
	// value and both are rejected if supplied otherwise.
	Type                  *string                `json:"type"`
	EngagementType        *EngagementType        `json:"engagementType"`
	EngagementPaymentType *EngagementPaymentType `json:"engagementPaymentType"`
	// IssueType classifies the case when transferring to type "case". Required in that
	// transfer and rejected for every other target type: the backing data source stores
	// issue type only on Incident/Query records.
	IssueType     *CaseIssueType `json:"issueType"`
	CatalogID     *string        `json:"catalogId"`
	CatalogItemID *string        `json:"catalogItemId"`
	// Variables answers the target catalog item's questions, same shape as
	// CreateCaseRequest.Variables. Optional even when transferring into
	// service_request -- a catalog item with no questions has nothing to answer.
	Variables []Variable `json:"variables"`
	// WatchList replaces the case's watch list wholesale with the given watcher
	// emails (Customer Portal / Ballerina). Platform user UUIDs are still
	// accepted and resolved to emails for CSM callers. It is a pointer so an
	// absent field and an explicitly empty list are distinguishable: nil leaves
	// the watch list untouched, while an empty list clears it.
	WatchList *[]string `json:"watchList"`
	// AddWatchers and RemoveWatchers change the watch list by delta, as platform
	// user UUIDs, instead of replacing it: the server applies them in one
	// transaction against whatever list is stored at that moment, so a caller
	// working from a stale copy cannot drop a watcher someone else added after
	// it loaded the case (WatchList can, as it is a full replacement). Adding
	// someone already watching and removing someone not watching are no-ops.
	// Same exclusivity as WatchList (not combinable with it or any other field);
	// the two may be sent together but must not name the same user. Supported
	// for the PostgreSQL data source only.
	AddWatchers    []string `json:"addWatchers"`
	RemoveWatchers []string `json:"removeWatchers"`
	// AssigneeEmail uses json.RawMessage to preserve three states: nil/empty = omit,
	// "null" = clear (unassign), `"value"` = set -- mirroring
	// UpdateAttachmentRequest.Description, since a plain *string cannot tell an omitted
	// field apart from an explicit null.
	AssigneeEmail  json.RawMessage     `json:"assigneeEmail"`
	ResolutionCode *CaseResolutionCode `json:"resolutionCode"`
	Cause          *CaseCause          `json:"cause"`
	CloseNotes     *string             `json:"closeNotes"`
	// ParentID links this case (typically a service request) to another task-derived
	// record (case, incident, change request, or problem) as its parent. Platform UUID,
	// converted to the backing data source's internal id before dispatch. This is the
	// native hierarchical "major case / child case" relationship — subject to the
	// close-gating rule that rejects closing a case with open children.
	ParentID *string `json:"parentId"`
	// RelatedCaseID links this case to another case via a looser, non-hierarchical
	// cross-link, not subject to any close-gating rule. Platform UUID.
	RelatedCaseID *string `json:"relatedCaseId"`
	// AutocloseHoldUntil places the case on hold in ServiceNow's staged auto-closure
	// sequence: internally sets u_autoclosure_step = ON_HOLD and u_autoclosure_state_time
	// to this date together, mirroring the real UX (an engineer picks a hold-until date).
	// This is the only supported write against the auto-closure sequence — the raw step
	// enum is not freely settable. Not supported for announcements (a 400: they
	// have no auto-closure sequence). It is stored in the extension table's
	// autoclosure_step/autoclosure_state_on.
	//
	// The hold is a calendar day, and the day is the UTC date of this instant: send the chosen
	// day at 00:00 UTC (2026-10-22T00:00:00Z holds until 22 Oct). An instant at the end of the
	// chosen day in a timezone west of UTC is already the next UTC day (23:59 on 22 Oct in
	// New York is 03:59 on 23 Oct UTC) and would hold a day late, so a client must not derive
	// the instant from local end-of-day.
	AutocloseHoldUntil *time.Time `json:"autocloseHoldUntil"`
	// Subject updates the case's short description/title.
	Subject *string `json:"subject"`
	// Description updates the case's full description.
	Description *string `json:"description"`
	// DeploymentID moves the case to a different deployment. Platform UUID.
	DeploymentID *string `json:"deploymentId"`
	// DeployedProductID moves the case to a different deployed product. Platform UUID.
	DeployedProductID *string `json:"deployedProductId"`
	// BestCaseFixEta sets the internal-only best-case fix-commitment date
	// (ServiceNow u_best_case_fix_eta), as a date-only "YYYY-MM-DD" string.
	BestCaseFixEta *string `json:"bestCaseFixEta"`
	// MostLikelyFixEta sets the internal-only most-likely fix-commitment date
	// (ServiceNow u_most_likely_fix_eta), as a date-only "YYYY-MM-DD" string.
	MostLikelyFixEta *string `json:"mostLikelyFixEta"`
	// WorstCaseFixEta sets the internal-only worst-case fix-commitment date
	// (ServiceNow u_worst_case_fix_eta), as a date-only "YYYY-MM-DD" string.
	WorstCaseFixEta *string `json:"worstCaseFixEta"`
	// AddPublicComment, when true and at least one of the 3 fix-ETA fields above is
	// set in the same request, posts a customer-visible comment summarizing the fix
	// ETA (built from Product + PublicTicket + the 3 ETA dates), mirroring ServiceNow's
	// "Share Fix ETA" CWF action. Ignored (no comment posted) when false or omitted,
	// but the 3 ETA fields still update either way. Currently rejected with a 400.
	AddPublicComment *bool `json:"addPublicComment"`
	// Product names the product the fix ETA applies to, echoed into the public comment.
	// Currently rejected with a 400 (not supported).
	Product *string `json:"product"`
	// PublicTicket is the public-facing ticket/issue reference (e.g. a public GitHub
	// issue) echoed into the public comment. Currently rejected with a 400 (not
	// supported).
	PublicTicket *string `json:"publicTicket"`
	// Acknowledge, when true, claims the case for the calling engineer: it records
	// them as the acknowledger if nobody has acknowledged it yet, and otherwise
	// succeeds without changing anything (the response then carries
	// AlreadyAcknowledged). Only true is accepted — there is no unacknowledge — and
	// it cannot be combined with any other field in the same request. Requires an
	// elevated support role.
	Acknowledge *bool `json:"acknowledge"`
	// WorkaroundProvided marks (true) or recalls (false) the case's workaround.
	// Unlike Acknowledge, both true and false are meaningful and accepted -- this
	// is a toggle, not a one-way claim. Marking it stamps the calling engineer as
	// the provider and pauses the case's Workaround SLA clock; recalling clears both.
	WorkaroundProvided *bool `json:"workaroundProvided"`
	// MarkFixIssued, when true, records that a fix has been issued for the case:
	// it stamps work_item.fix_issued_on with the current time if it isn't already set,
	// and otherwise succeeds without changing anything (first-write-wins, same
	// shape as Acknowledge -- there is no un-mark). Only true is accepted -- like
	// Acknowledge, there is no unmark path -- and it cannot be combined with any
	// other field in the same request.
	MarkFixIssued *bool `json:"markFixIssued"`
	// ActorEmail is set only by an M2M caller that has no x-user-id-token to
	// resolve an acting user from (e.g. a third-party consumer calling
	// through csm-integration-service's PatchCase). The handler checks the
	// caller's own x-jwt-assertion client id against the trusted M2M client
	// set (config.Config.M2MClientIDs) before honoring it -- an arbitrary
	// caller-supplied value is never trusted as-is, since that would let any
	// caller claim to be any user. Mutually exclusive with a real
	// x-user-id-token on the same request, and only meaningful alongside
	// MarkFixIssued today -- the only UpdateCase branch an M2M-only caller
	// (no forwarded end-user identity) can reach on the Postgres data source.
	// Stored verbatim (trimmed, not lowercased) as work_item_activity's
	// created_by/user_email -- despite the field's name, it is not required
	// to be a real email address; a configured display label (e.g. a team or
	// system name) is an intended use, not a misuse.
	ActorEmail *string `json:"actorEmail,omitempty"`
	// InternalSeverityWrite is set only by caseService.updateServiceRequestSeverity,
	// after it has checked the caller may set a service request's severity. The
	// repository refuses a severity write on a service request without it, so no
	// other path can reach that write. Never read from the request body.
	InternalSeverityWrite bool `json:"-"`
	// AdminReopen moves a closed case to any other state, bypassing the
	// normal state-transition table (closed has no entry in either table in
	// case_state_transitions.go -- it is otherwise terminal for every
	// caller). Only honored when the case's current state is actually
	// closed, the caller is internal (isInternalCaller in UpdateCase), AND
	// the caller's own client id is the configured CSM portal backend's
	// (CaseService.csmPortalClientID) -- isInternalCaller alone only
	// distinguishes WSO2 staff from an external/customer caller, not an
	// admin from any other internal user, so the client-id check is what
	// actually ties this bypass to apps/csm-portal/backend's own, separate
	// PermAdmin check, which is the only place the real "is this caller an
	// admin" decision is made. apps/csm-portal/backend is the only intended
	// source of this field -- it sets it itself, after its own PermAdmin
	// check, and never forwards whatever a client sent for this key
	// verbatim. Only true is meaningful; omit it rather than sending false.
	AdminReopen *bool `json:"adminReopen,omitempty"`
	// ReopenReason is an optional free-text note on why the case was
	// reopened, stored only when AdminReopen moves it out of closed. It is
	// write-only: never echoed in UpdateCaseResponse/UpdatedCase, never
	// returned by any other read of the case, and never shown in any UI.
	// Ignored unless AdminReopen is also true.
	ReopenReason *string `json:"reopenReason,omitempty"`
}

// UpdateCaseResponse is the response for PATCH /cases/{id}.
type UpdateCaseResponse struct {
	Message string      `json:"message"`
	Case    UpdatedCase `json:"case"`
	// Warnings lists non-fatal notices about what the update did that the caller
	// may want to show: the update succeeded either way. Absent when there is
	// none. Today the only one is ResponseWarningSeverityDowngraded.
	Warnings []ResponseWarning `json:"warnings,omitempty"`
}

// ResponseWarningSeverityDowngraded is the ResponseWarning code returned when a
// case moved to a service request had a severity a service request cannot hold
// (catastrophic) and was stored one level lower (critical). From and To are the
// severity values, in the wire vocabulary of CaseSeverity.
const ResponseWarningSeverityDowngraded = "SEVERITY_DOWNGRADED"

// ResponseWarning is a machine-readable, non-fatal notice attached to a
// successful response. Code is a stable identifier to build UI on; Message is
// English text for logs and fallback display; From and To are set when the
// warning describes a value that was changed.
type ResponseWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
}

// CaseLabelRef is a generic id/label pair returned by ServiceNow for choice-list fields.
type CaseLabelRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// UpdatedCase carries the fields of a case that may change after an update.
type UpdatedCase struct {
	ID        string        `json:"id"`
	UpdatedOn time.Time     `json:"updatedOn"`
	UpdatedBy string        `json:"updatedBy,omitempty"`
	State     *CaseState    `json:"state,omitempty"`
	Severity  *CaseSeverity `json:"severity,omitempty"`
	// Type echoes the case's new type back on a successful transfer.
	// EngagementType/CatalogID/CatalogItemID/Variables aren't echoed -- same as every
	// other field this update accepts alongside a type-defining field (subject,
	// description, deploymentId, ...), none of which echo back either.
	Type       string               `json:"type,omitempty"`
	WorkState  *CaseWorkState       `json:"workState"`
	WatchList  []WatchListUser      `json:"watchList,omitempty"`
	AssignedTo *AssignedEngineerRef `json:"assignedTo,omitempty"`
	// AssignedToUser is the canonical user reference for the new assignee, a
	// sibling of assignedTo. Present only when the update set the assignee, and
	// its id is populated from the assignee id the response already carries.
	AssignedToUser *UserReference      `json:"assignedToUser,omitempty"`
	ResolutionCode *CaseResolutionCode `json:"resolutionCode,omitempty"`
	Cause          *CaseCause          `json:"cause,omitempty"`
	CloseNotes     *string             `json:"closeNotes,omitempty"`
	ResolvedOn     *time.Time          `json:"resolvedOn,omitempty"`
	ParentCase     *CaseNumberRef      `json:"parentCase,omitempty"`
	// BestCaseFixEta echoes the updated internal-only best-case fix-commitment
	// date (u_best_case_fix_eta) back on a successful PATCH, as a date-only
	// "YYYY-MM-DD" string. Present only when the update set bestCaseFixEta.
	BestCaseFixEta *string `json:"bestCaseFixEta,omitempty"`
	// MostLikelyFixEta echoes the updated internal-only most-likely
	// fix-commitment date (u_most_likely_fix_eta) back on a successful PATCH,
	// as a date-only "YYYY-MM-DD" string. Present only when the update set
	// mostLikelyFixEta.
	MostLikelyFixEta *string `json:"mostLikelyFixEta,omitempty"`
	// WorstCaseFixEta echoes the updated internal-only worst-case
	// fix-commitment date (u_worst_case_fix_eta) back on a successful PATCH,
	// as a date-only "YYYY-MM-DD" string. Present only when the update set
	// worstCaseFixEta.
	WorstCaseFixEta *string `json:"worstCaseFixEta,omitempty"`
	// Number echoes the case's human-readable number. Present only when the update
	// acknowledged the case, whose confirmation message names the case by number.
	Number string `json:"number,omitempty"`
	// AlreadyAcknowledged reports that the case already had an acknowledger, so the
	// request changed nothing and AcknowledgedBy names whoever claimed it first.
	// Present only when the update set acknowledge.
	AlreadyAcknowledged *bool `json:"alreadyAcknowledged,omitempty"`
	// AcknowledgedBy is the engineer who now holds the acknowledgement, whether this
	// request set it or found it already set. Present only when the update set
	// acknowledge.
	AcknowledgedBy *AssignedEngineerRef `json:"acknowledgedBy,omitempty"`
	// FixIssued echoes the case's fix-issued timestamp back on a successful
	// markFixIssued update, whether this request just set it (first write) or it
	// was already set (first-write-wins no-op). Present only when the update set
	// markFixIssued -- not part of the general read model (CaseView/GetCaseByID/
	// SearchCases), which is a separate, later piece of work.
	FixIssued *time.Time `json:"fixIssued,omitempty"`
	// WorkaroundProvidedOn/WorkaroundProvidedBy are not echoed here: ServiceNow's
	// Update Case response only ever returns {id, updatedOn, updatedBy} for a plain
	// field write like this one (same as Subject/Description/the fix-ETA fields
	// above, none of which echo back either) -- the caller re-reads the case detail
	// to see the new value, same as for those.
}

// CaseVariable is one answered question on a service request: Name is the
// question as it was shown on the request form, Value the answer recorded
// against it. Both are plain strings on the backing data source, which stores
// every answer -- including numbers, dates and choice selections -- as text.
type CaseVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// WatchListUser is a compact user reference within the watch list.
type WatchListUser struct {
	ID       string `json:"id"`
	UserName string `json:"userName"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	// IsProjectContact is true for a watcher who is a REGISTERED, INVITED or
	// RE-INVITED contact of the case's project (not DEACTIVATED, not one with
	// no state), whatever their user type: the case emails send such a person the
	// customer-portal link and never the CSM one (see caseCustomerRecipients).
	// Read by fetchCaseWatchers; never part of an API response.
	IsProjectContact bool `json:"-"`
	// Locked is true for an entry fetchCaseWatchers synthesized rather than
	// read from a real work_item_watcher row: one of the case's project's
	// account's five named stakeholders (technical owner, secondary
	// technical owner, account manager, renewal account manager, and
	// customer success manager -- the same five AccountDefaultWatcherEmails
	// resolves into a case.* email's Recipients, plus, conditionally, the
	// project's own onboarding owner during active onboarding, which is a
	// project-level role and so is not one of this display's stakeholders).
	// These five are never auto-persisted into work_item_watcher (see
	// addRequestedWatchers' own doc comment) -- fetchCaseWatchers now adds
	// them to every read, always, specifically so a caller can see every
	// stakeholder associated with the case -- and this IS an enforcement
	// signal: CaseRepository.SetCaseWatchList has no way to submit one of
	// these five as an explicit watcher, so a Locked entry can never be
	// removed by an add/remove request, only by the account's own
	// stakeholder reassignment changing who resolves into this slot. A user
	// who is both a real persisted watcher and one of the five stakeholders
	// appears once, as the Locked copy.
	Locked bool `json:"locked"`
	// User is the canonical user reference for this watcher, a sibling of the
	// flat id/userName/name/email fields. Its id is always null: a watch-list
	// entry is not guaranteed to point at a user record (the list collapses
	// several upstream lists, which may also name groups), so emitting the
	// entry's own id here could hand a consumer an id that is not a user's.
	// See UserReference.
	User *UserReference `json:"user"`
}

// CreateCaseResponse is the unified response for POST /cases across all data sources.
type CreateCaseResponse struct {
	Message string            `json:"message"`
	Case    CreateCaseDetails `json:"case"`
}

// CreateCaseDetails carries the key fields of a newly created case.
type CreateCaseDetails struct {
	ID         string    `json:"id"`
	InternalID string    `json:"internalId"`
	Number     string    `json:"number"`
	CreatedBy  string    `json:"createdBy"`
	CreatedOn  time.Time `json:"createdOn"`
	State      string    `json:"state"`
}

// Variable is a key-value pair used in service request case creation.
type Variable struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// CreateCaseRequest is the input for creating a new case.
// id, number, and internal_id are auto-generated; state defaults to open.
// CreatedBy is not accepted from the request body and will be wired from auth context later.
// For type "service_request": catalogId, catalogItemId, and variables are required.
// For type "security_report_analysis": subject, description and at least one report file
// are required. The files are uploaded BEFORE the case, as drafts of its project
// (POST /attachments/upload with type work_item and projectId), and named here in
// attachmentIds; they are linked to the case in the same request, so a case never
// exists without its report. Machine callers (no user token) are not held to the
// minimum.
type CreateCaseRequest struct {
	CreatedBy         string        `json:"-"`
	Type              string        `json:"type"`
	ProjectID         string        `json:"projectId"`
	DeploymentID      string        `json:"deploymentId"`
	DeployedProductID string        `json:"deployedProductId"`
	Subject           string        `json:"subject"`
	Description       string        `json:"description"`
	Severity          CaseSeverity  `json:"severity"`
	IssueType         CaseIssueType `json:"issueType"`
	// For service_request type
	CatalogID     string     `json:"catalogId"`
	CatalogItemID string     `json:"catalogItemId"`
	Variables     []Variable `json:"variables"`
	// AttachmentIDs are draft work item attachments the caller uploaded to ProjectID
	// before this request (see the type's comment): checked before the case is
	// created and linked to it right after. At most service.MaxCreateAttachments.
	AttachmentIDs []string `json:"attachmentIds,omitempty"`
	// ReportDraftOwnerEmail is the email AttachmentIDs were checked against, set by the
	// service (never read from the request). The plain-Postgres create links the files in
	// its own transaction as that uploader, atomically with the case.
	ReportDraftOwnerEmail string `json:"-"`
	// IsInternal creates the work item internal (work_item.is_internal): hidden
	// from customers and the customer portal. Set by the service (never read from
	// the request) for a service request raised from a staff-only catalog item.
	IsInternal bool `json:"-"`
	// Optional fields
	RelatedCaseID string `json:"relatedCaseId"`
	// ResolvedRelatedCaseID is the related-case id already checked against
	// Postgres. Nil binds NULL: the id was empty, or the target is not mirrored yet.
	ResolvedRelatedCaseID *string `json:"-"`
	ConversationID        string  `json:"conversationId"`
	// WatchList is watcher emails (Customer Portal / Ballerina). Platform user
	// UUIDs are still accepted and resolved to emails for CSM callers.
	WatchList []string `json:"watchList"`
	// For engagement type
	EngagementType        EngagementType        `json:"engagementType"`
	EngagementPaymentType EngagementPaymentType `json:"engagementPaymentType"`
	// For announcement type only -- decides the case's default audience:
	// true resolves to every project contact holding the SECURITY_CONTACT
	// project role, false to every contact holding PORTAL_USER. Ignored for
	// every other type. See publishCaseCreatedEvent's own doc comment.
	IsSecurityAnnouncement bool `json:"isSecurityAnnouncement,omitempty"`
}
