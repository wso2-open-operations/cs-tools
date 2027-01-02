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

// AnnouncementRequestState is the lifecycle state of an announcement_requests
// row. Like SLAClock and EventPublishFailure, this entity has no ServiceNow
// equivalent and is always backed by Postgres.
//
//	draft             Editable. May have a recorded dry run (see
//	                   AnnouncementRequest.DryRunCaseID) but nothing has been
//	                   sent for approval yet.
//	pending_approval  Content locked; ResolvedProjectIDs is frozen (taken at
//	                   the moment of submission — not re-resolved later).
//	                   Approval itself happens entirely outside this
//	                   service, over email; this state only means "waiting
//	                   for that reply." Editing while in this state reverts
//	                   to draft (see AnnouncementRequestService.Update) —
//	                   the content is out for real review, so a silent
//	                   change under the reviewer isn't safe.
//	approved          A human has said yes over email and whoever is
//	                   working the request called Approve. Unlike
//	                   pending_approval, editing here does NOT revert state
//	                   — subject/description may still be tweaked in place
//	                   (the frozen ResolvedProjectIDs snapshot never
//	                   changes) since the decision has already been made.
//	published         MarkPublished has been called. This service never
//	                   creates the real per-project cases itself — that
//	                   fan-out is the caller's job, unchanged from before
//	                   this entity existed. This state only records that it
//	                   happened, by whom, and when.
type AnnouncementRequestState string

const (
	AnnouncementRequestStateDraft           AnnouncementRequestState = "draft"
	AnnouncementRequestStatePendingApproval AnnouncementRequestState = "pending_approval"
	AnnouncementRequestStateApproved        AnnouncementRequestState = "approved"
	AnnouncementRequestStatePublished       AnnouncementRequestState = "published"
)

// AnnouncementRequestKind distinguishes which of the two announcement create
// flows an announcement_requests row backs — the audience is resolved
// completely differently for each (see AnnouncementRequest.AudienceDefinition),
// but the state machine and every other field is shared.
type AnnouncementRequestKind string

const (
	AnnouncementRequestKindCustomer AnnouncementRequestKind = "customer"
	AnnouncementRequestKindEOL      AnnouncementRequestKind = "eol"
)

// AnnouncementRequest is a draft, in-review, or approved announcement that
// has not yet been published. It exists purely to carry an announcement
// through draft -> pending_approval -> approved -> published while the real
// approval decision happens over email, outside this service entirely (see
// AnnouncementRequestState's own doc comment for the full state machine).
//
// AudienceDefinition is whichever shape the caller's own create form
// already builds — {scope, excludeCloudTypes, excludeClosedStates,
// projectIds} for the customer flow, {productId, productVersionId} for EOL
// — stored opaquely (this service does not interpret it) so a draft can be
// re-opened and re-edited without re-deriving anything. ResolvedProjectIDs
// is a *different* thing: the actual resolved project id list, computed and
// frozen by the caller (with whatever exclusions it applies) at the moment
// of Submit — never re-resolved later, since that's the version the
// dry-run link and the approval email actually describe.
type AnnouncementRequest struct {
	ID                     string                   `json:"id"`
	Kind                   AnnouncementRequestKind  `json:"kind"`
	State                  AnnouncementRequestState `json:"state"`
	Subject                string                   `json:"subject"`
	Description            string                   `json:"description"`
	IsSecurityAnnouncement bool                     `json:"isSecurityAnnouncement"`
	AudienceDefinition     json.RawMessage          `json:"audienceDefinition"`
	// ResolvedProjectIDs and ResolvedProjectCount are nil/unset until Submit
	// has been called — see the struct's own doc comment.
	ResolvedProjectIDs   []string   `json:"resolvedProjectIds,omitempty"`
	ResolvedProjectCount *int       `json:"resolvedProjectCount,omitempty"`
	DryRunCaseID         *string    `json:"dryRunCaseId,omitempty"`
	DryRunAt             *time.Time `json:"dryRunAt,omitempty"`
	DryRunBy             *string    `json:"dryRunBy,omitempty"`
	CreatedBy            string     `json:"createdBy"`
	// CreatedByEmail/SubmittedByEmail/ApprovedByEmail/PublishedByEmail are
	// display-only companions to their own *By id field (the IdP's stable
	// per-account "userid", opaque and not human-readable — see
	// csm-portal-backend's middleware.UserInfo.UserID) — captured from that
	// same actor's resolved email at the moment of each action, purely so
	// the portal can show something readable instead of that raw id. The
	// *By field itself remains the actual identity used for every
	// creator-only check (Publish/AddUpdate) and must never be replaced by
	// email — an address can change ownership or get reused in a way a
	// stable account id can't. Nil for any row written before this field
	// existed, or if the caller didn't supply one.
	CreatedByEmail   *string    `json:"createdByEmail,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
	SubmittedBy      *string    `json:"submittedBy,omitempty"`
	SubmittedByEmail *string    `json:"submittedByEmail,omitempty"`
	SubmittedAt      *time.Time `json:"submittedAt,omitempty"`
	ApprovedBy       *string    `json:"approvedBy,omitempty"`
	ApprovedByEmail  *string    `json:"approvedByEmail,omitempty"`
	ApprovedAt       *time.Time `json:"approvedAt,omitempty"`
	PublishedBy      *string    `json:"publishedBy,omitempty"`
	PublishedByEmail *string    `json:"publishedByEmail,omitempty"`
	PublishedAt      *time.Time `json:"publishedAt,omitempty"`
	// PublishedCaseIDs is nil/unset until MarkPublished — the real case id
	// created for each project in ResolvedProjectIDs, self-reported by the
	// same creator-only caller MarkPublished restricts this transition to
	// (see that method's own doc comment). This is what lets a later update
	// (see AnnouncementRequestUpdate) target the exact cases this
	// announcement actually created, instead of re-deriving them.
	PublishedCaseIDs []string `json:"publishedCaseIds,omitempty"`
	// DueOn is set once, automatically, by Submit (now + one month) — purely
	// informational display in this slice, never enforced or acted on by
	// this service. Nil for any row that hasn't been submitted yet.
	DueOn *time.Time `json:"dueOn,omitempty"`
	// ScheduledFor is set/cleared only via Schedule, never by Update — when
	// non-nil and this row is approved, operations/csm-scheduled-tasks'
	// "publish_scheduled_announcements" sub-cron publishes it automatically
	// once this time arrives, exactly as if a human had clicked Publish.
	// Left as-is after MarkPublished (a harmless historical value — the
	// ReadyForScheduledPublish search filter already excludes anything not
	// approved).
	ScheduledFor *time.Time `json:"scheduledFor,omitempty"`
}

// CreateAnnouncementRequestRequest creates a new announcement_requests row
// in state draft. CreatedBy is the caller-resolved actor id — this service
// is called server-to-server (by csm-portal-backend, which is the one that
// actually authenticates the browser user), so unlike the CSM-native
// entities reachable directly from a browser (cases, comments, attachments),
// there is no token to resolve an actor from here; the caller supplies it
// directly, the same convention SLAClock/ScheduledTaskRun/EventPublishFailure
// already established for this class of entity.
type CreateAnnouncementRequestRequest struct {
	Kind                   AnnouncementRequestKind `json:"kind"`
	Subject                string                  `json:"subject"`
	Description            string                  `json:"description"`
	IsSecurityAnnouncement bool                    `json:"isSecurityAnnouncement"`
	AudienceDefinition     json.RawMessage         `json:"audienceDefinition"`
	CreatedBy              string                  `json:"createdBy"`
	// CreatedByEmail is optional — see AnnouncementRequest.CreatedByEmail's
	// own doc comment for what it's for. A caller that can't resolve one
	// (or an older caller not yet updated for this field) simply leaves it
	// empty; CreatedBy remains the real, required identity.
	CreatedByEmail string `json:"createdByEmail,omitempty"`
}

// UpdateAnnouncementRequestRequest edits an announcement_requests row's own
// content. Every field is optional — only non-nil fields are applied. What
// actually happens depends entirely on the row's *current* state when this
// arrives (see AnnouncementRequestService.Update's own doc comment); the
// caller does not choose the behavior, the current state does.
type UpdateAnnouncementRequestRequest struct {
	Subject                *string         `json:"subject,omitempty"`
	Description            *string         `json:"description,omitempty"`
	IsSecurityAnnouncement *bool           `json:"isSecurityAnnouncement,omitempty"`
	AudienceDefinition     json.RawMessage `json:"audienceDefinition,omitempty"`
	// ActorID is who performed this edit — recorded nowhere on the row
	// itself today (there's no "last edited by" field), but required so a
	// future audit addition doesn't need a wire-contract change, and so a
	// pending_approval -> draft revert (see Update's doc comment) has a
	// consistent actor-required shape with every other transition below.
	ActorID string `json:"actorId"`
}

// PublishClaimRequest is the body of the publish-claim calls: who is sending.
type PublishClaimRequest struct {
	ActorID string `json:"actorId"`
}

// ScheduleAnnouncementRequestRequest sets or clears an approved request's
// automatic-publish time — a dedicated action endpoint, not folded into the
// generic Update, so it never interacts with that method's own
// state-branching logic (see AnnouncementRequestService.Update's doc
// comment). ScheduledFor nil unambiguously means "clear the schedule" here,
// since setting/clearing that one field is this endpoint's entire job —
// unlike Update, where nil already means "leave unchanged" for every field.
type ScheduleAnnouncementRequestRequest struct {
	ScheduledFor *time.Time `json:"scheduledFor"`
	ActorID      string     `json:"actorId"`
	ActorEmail   string     `json:"actorEmail,omitempty"`
}

// RecordAnnouncementDryRunRequest records that a dry run has been completed
// for this request — CaseID is the real case id the caller's own dry-run
// mechanism already created (this service does not create it, does not
// validate that it exists, and does not know what "dry run" even means
// beyond "a case id the caller is vouching for"). Recording one is what
// Submit's own precondition checks for (see AnnouncementRequestService.Submit).
type RecordAnnouncementDryRunRequest struct {
	CaseID  string `json:"caseId"`
	ActorID string `json:"actorId"`
}

// SubmitAnnouncementRequestRequest moves a draft to pending_approval.
// ResolvedProjectIDs is the audience snapshot to freeze — computed and
// exclusion-filtered by the caller (see the BFF's own submit handler, which
// applies the mandatory excluded-project-key denylist before calling this),
// never re-derived by this service from AudienceDefinition. An empty slice
// is rejected (a submission with nothing to send to is not a valid state).
type SubmitAnnouncementRequestRequest struct {
	ResolvedProjectIDs []string `json:"resolvedProjectIds"`
	ActorID            string   `json:"actorId"`
	// NotifyEmails are the approvers to email about the new approval request,
	// resolved by csm-portal-backend. Optional: with none, nobody is emailed.
	NotifyEmails []string `json:"notifyEmails,omitempty"`
	// SendEmail, CCEmails and Message are as on CreateApprovalRequestRequest.
	SendEmail *bool    `json:"sendEmail,omitempty"`
	CCEmails  []string `json:"ccEmails,omitempty"`
	Message   string   `json:"message,omitempty"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
}

// AnnouncementRequestActorRequest is the minimal request shape for a
// transition that needs nothing but who's performing it — Approve uses
// this. MarkPublished does not (see PublishAnnouncementRequestRequest):
// it needs the created case ids too.
type AnnouncementRequestActorRequest struct {
	ActorID string `json:"actorId"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
}

// PublishAnnouncementRequestRequest moves approved -> published.
// CaseIDs is the real case id created for each project in the request's own
// ResolvedProjectIDs, from the caller's own fan-out (see
// domain.AnnouncementRequest.PublishedCaseIDs's own doc comment for the
// trust model). A ValidationError is returned if it's empty — a "published"
// request this service can't later target with an update is not a useful
// state to be in.
type PublishAnnouncementRequestRequest struct {
	ActorID string   `json:"actorId"`
	CaseIDs []string `json:"caseIds"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
}

// AnnouncementRequestUpdate is one dated follow-up comment applied, after
// the fact, to every case a published announcement request created — e.g.
// a correction the CS/Security team asks to have appended. Mirrors
// ServiceNow's own "Announcement Update with Comments" flow (see that
// flow's own doc reference), except targeting AnnouncementRequest's real,
// stored PublishedCaseIDs instead of a fragile short-description/
// created-date-range match. Append-only — there is no edit/delete for one
// of these once posted, the same audit-log shape comment/work_item_activity
// already use elsewhere in this schema.
type AnnouncementRequestUpdate struct {
	ID                    string `json:"id"`
	AnnouncementRequestID string `json:"announcementRequestId"`
	Content               string `json:"content"`
	CreatedBy             string `json:"createdBy"`
	// CreatedByEmail is optional — see AnnouncementRequest.CreatedByEmail's
	// own doc comment for what it's for.
	CreatedByEmail *string `json:"createdByEmail,omitempty"`
	// CreatedOn (not CreatedAt) -- this is a new type, added after this
	// codebase's timestamp fields were standardized on the "On" suffix for
	// both the DB column and the JSON wire field (see CLAUDE.md's "Domain
	// types" section) -- unlike AnnouncementRequest's own older CreatedAt
	// etc., which only got the DB-column half of that fix to avoid an
	// unrelated wire-contract break.
	CreatedOn time.Time `json:"createdOn"`
	// State is where the follow-up is: pending_approval, approved, posted or
	// declined (see AnnouncementUpdateState*). Only an approved one can be posted.
	State string `json:"state"`
	// ApprovalID is the follow-up's newest approval request, when it has one.
	ApprovalID *string `json:"approvalId,omitempty"`
	// PostedOn is when the comments went out.
	PostedOn *time.Time `json:"postedOn,omitempty"`
	// PostedCaseIDs are the cases the comment has already been posted to, so a
	// second poster skips them.
	PostedCaseIDs []string `json:"postedCaseIds"`
}

// RecordAnnouncementUpdateDeliveriesRequest records cases a follow-up was just
// posted to.
type RecordAnnouncementUpdateDeliveriesRequest struct {
	ActorID string   `json:"actorId"`
	CaseIDs []string `json:"caseIds"`
}

// States of an AnnouncementRequestUpdate.
const (
	AnnouncementUpdatePendingApproval = "pending_approval"
	AnnouncementUpdateApproved        = "approved"
	AnnouncementUpdatePosted          = "posted"
	AnnouncementUpdateDeclined        = "declined"
)

// CreateAnnouncementRequestUpdateRequest posts a new AnnouncementRequestUpdate.
// This only records that the update happened, by whom and when, and what it
// said — same "does not itself create any cases/comments" separation of
// concerns as MarkPublished; the caller's own fan-out is what actually
// applies Content as a comment on every PublishedCaseIDs case, separately,
// after this call succeeds.
type CreateAnnouncementRequestUpdateRequest struct {
	Content string `json:"content"`
	ActorID string `json:"actorId"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
	// SendEmail, NotifyEmails, CCEmails and Message are the approval email's
	// options, as on SubmitAnnouncementRequestRequest.
	SendEmail    *bool    `json:"sendEmail,omitempty"`
	NotifyEmails []string `json:"notifyEmails,omitempty"`
	CCEmails     []string `json:"ccEmails,omitempty"`
	Message      string   `json:"message,omitempty"`
}

// SearchAnnouncementRequestUpdatesResponse lists every update posted for one
// announcement request, newest first. No pagination: an announcement
// realistically receives at most a handful of these over its lifetime, not
// a volume that needs paging through.
type SearchAnnouncementRequestUpdatesResponse struct {
	Updates []AnnouncementRequestUpdate `json:"updates"`
}

// SearchAnnouncementRequestsRequest filters announcement_requests. State,
// States and CreatedBy are all optional; omitting all of them returns every
// row (subject to pagination) — there is no default filter, unlike some
// other search endpoints in this service, since every caller of this
// endpoint so far (the registry page's "Pending" tab) needs to choose its
// own filter explicitly rather than inherit an implicit one.
type SearchAnnouncementRequestsRequest struct {
	State *AnnouncementRequestState `json:"state,omitempty"`
	// States matches a row in any of the listed states, in one paginated
	// result (so Total/HasMore describe the merged list, not one state).
	// State stays for single-state callers (the registry's published-requests
	// lookup); the two are mutually exclusive -- naming both is rejected even
	// when States is an explicit empty list. On its own, an empty/omitted
	// States means "no state filter," same as an omitted State.
	States    []AnnouncementRequestState `json:"states,omitempty"`
	CreatedBy *string                    `json:"createdBy,omitempty"`
	// ReadyForScheduledPublish, when true, ignores State and instead matches
	// every approved row whose ScheduledFor is set and has already arrived
	// (scheduled_for <= now()) — the one query
	// operations/csm-scheduled-tasks' "publish_scheduled_announcements"
	// sub-cron needs. Mutually exclusive with State and States (ambiguous
	// otherwise), including an explicit empty States list.
	ReadyForScheduledPublish bool       `json:"readyForScheduledPublish,omitempty"`
	Pagination               Pagination `json:"pagination"`
}

type SearchAnnouncementRequestsResponse struct {
	Requests []AnnouncementRequest `json:"requests"`
	Total    int                   `json:"total"`
	Limit    int                   `json:"limit"`
	Offset   int                   `json:"offset"`
	HasMore  bool                  `json:"hasMore"`
}

// AnnouncementRegistryRow kinds.
const (
	// AnnouncementRegistryRowKindBatch is one published announcement request,
	// standing for every case it delivered.
	AnnouncementRegistryRowKindBatch = "batch"
	// AnnouncementRegistryRowKindCase is an announcement case that no
	// published request owns (sent before requests existed, or by another path).
	AnnouncementRegistryRowKindCase = "case"
)

// AnnouncementRegistryCaseMember is one case within a batch row.
type AnnouncementRegistryCaseMember struct {
	CaseID      string `json:"caseId"`
	CaseNumber  string `json:"caseNumber"`
	WSO2CaseID  string `json:"wso2CaseId"`
	ProjectName string `json:"projectName"`
}

// AnnouncementRegistryRow is one row of the grouped announcement registry:
// either a "batch" or a "case" (see the Kind constants). Kind says which of
// the per-kind fields are populated; the others are omitted from the JSON.
type AnnouncementRegistryRow struct {
	Kind      string `json:"kind"`
	Subject   string `json:"subject"`
	CreatedBy string `json:"createdBy,omitempty"`
	CreatedOn string `json:"createdOn,omitempty"`
	UpdatedOn string `json:"updatedOn,omitempty"`

	// Batch-only.
	AnnouncementRequestID  string                           `json:"announcementRequestId,omitempty"`
	ProjectCount           int                              `json:"projectCount,omitempty"`
	Cases                  []AnnouncementRegistryCaseMember `json:"cases,omitempty"`
	IsSecurityAnnouncement bool                             `json:"isSecurityAnnouncement,omitempty"`

	// Case-only.
	CaseID      string `json:"caseId,omitempty"`
	CaseNumber  string `json:"caseNumber,omitempty"`
	WSO2CaseID  string `json:"wso2CaseId,omitempty"`
	State       string `json:"state,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
}

// SearchAnnouncementRegistryRowsResponse is the response for POST
// /announcements/registry/rows. Total counts grouped rows, not cases.
type SearchAnnouncementRegistryRowsResponse struct {
	Rows    []AnnouncementRegistryRow `json:"rows"`
	Total   int                       `json:"total"`
	Limit   int                       `json:"limit"`
	Offset  int                       `json:"offset"`
	HasMore bool                      `json:"hasMore"`
}

// AnnouncementRequestDeliveryStatus is the outcome of one project's attempt
// within an announcement request's Publish fan-out. There is no "pending"
// value — a project with no recorded delivery yet simply has no row (see
// AnnouncementRequestDelivery's own doc comment).
type AnnouncementRequestDeliveryStatus string

const (
	// AnnouncementRequestDeliveryStatusSucceeded means the case was created
	// and (for a security announcement) its mandatory tag attached.
	AnnouncementRequestDeliveryStatusSucceeded AnnouncementRequestDeliveryStatus = "succeeded"
	// AnnouncementRequestDeliveryStatusTagFailed means the case was created
	// but attaching the mandatory security-announcement tag failed — the
	// case is real (CaseID is set), but a retry must reattach the tag
	// directly rather than creating a second case for the same project.
	AnnouncementRequestDeliveryStatusTagFailed AnnouncementRequestDeliveryStatus = "tag_failed"
	// AnnouncementRequestDeliveryStatusFailed means the case itself was
	// never created — a retry must attempt case creation again.
	AnnouncementRequestDeliveryStatusFailed AnnouncementRequestDeliveryStatus = "failed"
)

// AnnouncementRequestDelivery is the durable record of one project's outcome
// within an announcement request's own Publish fan-out — see this table's
// own migration (000081) doc comment for the full "why" (replacing purely
// in-memory retry tracking that was lost if the dialog closed mid-retry).
// No ServiceNow equivalent — always backed by Postgres.
type AnnouncementRequestDelivery struct {
	ID                    string `json:"id"`
	AnnouncementRequestID string `json:"announcementRequestId"`
	ProjectID             string `json:"projectId"`
	// CaseID is set for Succeeded and TagFailed (the case is real either
	// way), nil for Failed.
	CaseID       *string                           `json:"caseId,omitempty"`
	Status       AnnouncementRequestDeliveryStatus `json:"status"`
	ErrorMessage *string                           `json:"errorMessage,omitempty"`
	CreatedOn    time.Time                         `json:"createdOn"`
	UpdatedOn    time.Time                         `json:"updatedOn"`
}

// RecordAnnouncementRequestDeliveryInput is one project's outcome within a
// RecordAnnouncementRequestDeliveriesRequest batch.
type RecordAnnouncementRequestDeliveryInput struct {
	ProjectID    string                            `json:"projectId"`
	CaseID       *string                           `json:"caseId,omitempty"`
	Status       AnnouncementRequestDeliveryStatus `json:"status"`
	ErrorMessage *string                           `json:"errorMessage,omitempty"`
}

// RecordAnnouncementRequestDeliveriesRequest records (upserts) the outcome
// of one Publish fan-out pass — one input per project attempted in that
// pass, not the full resolved audience (a pass that only retried failures
// need not resend every already-succeeded project's own unchanged row).
// Batched into one call per pass (not one call per project) because the
// scenario this exists to fix is the dialog closing *between* passes, not a
// mid-pass browser crash — see the hook using this for the full reasoning.
type RecordAnnouncementRequestDeliveriesRequest struct {
	ActorID    string                                   `json:"actorId"`
	Deliveries []RecordAnnouncementRequestDeliveryInput `json:"deliveries"`
}

// SearchAnnouncementRequestDeliveriesResponse lists every delivery recorded
// for one announcement request — at most one row per resolved project, no
// particular order guaranteed beyond what the repository returns. No
// pagination: a request's own resolved audience is already bounded by
// whatever practical limit an announcement's project count has.
type SearchAnnouncementRequestDeliveriesResponse struct {
	Deliveries []AnnouncementRequestDelivery `json:"deliveries"`
}
