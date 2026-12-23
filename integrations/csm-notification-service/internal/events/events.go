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

// Package events defines the domain events csm-portal-backend and
// customer-portal-backend publish directly to the event bus (this service
// has no HTTP ingest endpoint — see internal/dispatch and cmd/server/main.go)
// and that this service's consumer reads back to decide what notification to
// send. Validate is the only structural check this service still performs on
// them, since there's no HTTP handler upstream doing it before publish
// anymore.
//
// v1 payloads are still denormalized for display values (names, titles) that
// this service has no other way to obtain — but case links are no longer one
// of them: the four case.* payloads below carry ProjectID/CaseID (and
// CommentID, for case.comment_added) instead of pre-built CaseLink/
// CommentLink strings, and internal/dispatch resolves each recipient's own
// portal-appropriate link itself via internal/recipientlinks. Recipients is
// still caller-supplied, unchanged — this service resolves which *link* a
// recipient gets, not *who* to notify; audience resolution would need its
// own entity-service lookups (watchers/assignee/reporter) that don't exist
// here.
package events

import (
	"encoding/json"
	"strings"
	"time"
)

// Type identifies which of the event types below Envelope.Payload holds.
type Type string

const (
	// CASE OR INCIDENT? Two different entities, and the distinction matters
	// before touching anything below.
	//
	// A case is entity-service's POST /cases, domain.CaseView, the case.*
	// events here. An incident is POST /incidents, domain.IncidentView, the
	// incident.* events. They have separate endpoints, separate domain types
	// and separate handlers; a "comment added" on one is not a "comment
	// added" on the other, which is why case.comment_added and
	// incident.comment_added both exist and carry different payloads.
	//
	// "SRE incident" is not a third thing. integrations/sre-alert-ingestion-service
	// turns a vendor alert (Azure, Grafana, Site24x7, OpenSearch) into a
	// platform incident through the same POST /incidents, so it produces
	// exactly the entity the incident.* events describe and the call-
	// escalation ladder escalates.
	TypeCaseCreated      Type = "case.created"
	TypeCommentAdded     Type = "case.comment_added"
	TypeStatusChanged    Type = "case.status_changed"
	TypeCaseAssigned     Type = "case.assigned"
	TypeCaseAcknowledged Type = "case.acknowledged"
	TypeSeverityChanged  Type = "case.severity_changed"
	// TypeWorkaroundProvided belongs to internal/slaengine, not
	// internal/dispatch's own email/Chat reactions — see
	// WorkaroundProvidedPayload's own doc comment. Published by
	// entity-service whenever a case's workaroundProvided field is set to
	// true via PATCH.
	TypeWorkaroundProvided Type = "case.workaround_provided"
	TypeIncidentCreated    Type = "incident.created"
	// TypeIncidentAcknowledged / TypeIncidentPriorityElevated belong to the
	// incident call-escalation ladder (internal/paging), not to
	// internal/dispatch. Published by entity-service's UpdateIncident. Both
	// are in KnownTypes and have Validate cases so a malformed one is still
	// rejected, but dispatch.Handle deliberately no-ops on them exactly as it
	// does for the sla.* types — see that switch's own comment.
	TypeIncidentAcknowledged     Type = "incident.acknowledged"
	TypeIncidentPriorityElevated Type = "incident.priority_elevated"
	// TypeIncidentCommentAdded is the second signal that stops a ladder, and
	// the only one an elevation-triggered ladder has. Section 3.0 pairs one
	// acknowledgement gesture with each trigger: a status change for a newly
	// reported incident, a PUBLIC COMMENT for a priority elevation — which is
	// exactly what section 10.0's voice message tells an elevation's recipient
	// to do. An elevated incident has normally already left NEW, so
	// TypeIncidentAcknowledged can never fire for it again; without this event
	// an elevation's ladder ran to exhaustion no matter what anyone did.
	TypeIncidentCommentAdded Type = "incident.comment_added"
	// TypeIncidentAssigned is published when an engineer is set as an
	// incident's assignee. It is the SRE ladder's acknowledgement gesture
	// ("assignee set on incident"): whoever takes the incident stops the
	// calls. Like the other incident.* signals above it belongs to
	// internal/paging, and dispatch.Handle no-ops on it.
	TypeIncidentAssigned Type = "incident.assigned"
	// TypeIncidentSpecialOpsAlert is published by entity-service on the
	// operations topic (SRE_EVENT_HUB_TOPIC, sre-events) whenever an
	// incident's assignment group changes to a Special Ops team's group -- in
	// practice the "Escalate to Special Ops Team" button. dispatch hands it to
	// the SRE engine's SME page (internal/paging, sme.go), which stops the
	// SaaS SRE chain and places ONE call to the SME on duty. Only that
	// dispatcher path acts on it; the paging engines' own consumers ignore it.
	TypeIncidentSpecialOpsAlert Type = "incident.special_ops_alert"

	// TypeSLATierReached belongs to internal/slaengine, not internal/dispatch
	// — see SLATierReachedPayload below. Not an email trigger (no
	// Recipients), so dispatch.Handle's switch has no case for it; it's
	// declared here anyway since this is the one place every event Type
	// this service touches is registered. Published by internal/slaengine's
	// own Engine.Tick, scanning its own Redis wake-index for a newly-due
	// tier — not consuming a Kafka registration event, and not polling
	// entity-service either; see that package's own doc comment for the
	// full design.
	TypeSLATierReached Type = "sla.tier_reached"

	// TypeSLARecalculationRequested is the CSM portal's "Recalculate SLA"
	// admin action — published once per click by entity-service
	// (SLAStatusService.RequestRecalculation), consumed by
	// internal/slaengine.Dispatcher.handleSLARecalculationRequested, which
	// kicks off Engine.RecalculateFromEntity in its own detached goroutine
	// (never on this consumer's own goroutine — see that method's own doc
	// comment for why). Like TypeSLATierReached, not an email/Chat trigger,
	// so dispatch.Handle's main switch still has no reaction for it beyond
	// handing it to the SLA engine.
	TypeSLARecalculationRequested Type = "sla.recalculation_requested"

	// TypeCRApprovalRequested is published by csm-flow-service's
	// cr_approval_notice flow when a change request enters an approval state.
	// Unlike the case.* types, its recipients and subject arrive already
	// resolved: the flow owns the branch-specific wording and the audience
	// lookup, so this service renders and sends rather than deciding who.
	TypeCRApprovalRequested Type = "change_request.approval_requested"

	// TypeProjectContactInvited is published by entity-service's Salesforce
	// membership ingest once a Project_Contact__c in state INVITED /
	// RE-INVITED has been written to Postgres (see that repo's own CLAUDE.md,
	// "Salesforce membership ingest and onboarding steps"). This service is
	// its consumer: dispatch.handleProjectContactInvited provisions the
	// invitee's Asgardeo identity through the SCIM operations service
	// (internal/scim) and sends the invitation email, recording each step's
	// outcome back on entity-service's onboarding-step ledger
	// (internal/entity.RecordOnboardingStep). Keyed by the Salesforce
	// membership Id — see ProjectContactInvitedPayload.
	TypeProjectContactInvited Type = "project_contact.invited"

	// TypePagingTestCallRequested is published by entity-service, on the
	// main shared topic, when a lead or admin presses "Test call" on a
	// person's paging-only phone number. internal/paging's TestCaller places
	// one short call and PUTs the outcome back to entity-service.
	TypePagingTestCallRequested Type = "paging.test_call_requested"

	// TypePagingStopRequested is published by entity-service, on the main
	// shared topic, when an admin or lead stops a call alert by hand
	// (POST /call-alert-stops). Each engine stops what it runs for the
	// target: the CRE and SRE engines a case's or an incident's chain (and an
	// incident's SME pages), the dispatcher an SME Git issue's calls or an
	// alert email's ladders. Only the running chain stops.
	TypePagingStopRequested Type = "paging.stop_requested"

	// TypeProjectContactRegistered is published by entity-service when a
	// membership moves into REGISTERED; dispatch sends the Welcome email.
	TypeProjectContactRegistered Type = "project_contact.registered"

	// TypeMailAlertReceived is published by csm-mail-paging-service for each
	// email that matches one of its rules. internal/mailpaging calls the
	// rule's escalation levels by phone. The envelope's entityId is the Gmail
	// message id.
	TypeMailAlertReceived Type = "mail.alert.received"

	// TypeProjectReactivated is published by entity-service's ACP reopen
	// check when a project the Account Closure Process suspended is back to
	// Open (renewed, or its overdue invoice paid); dispatch sends the "Back to
	// Open state" email. On PROJECT_EVENT_HUB_TOPIC, keyed by the project id.
	TypeProjectReactivated Type = "project.reactivated"
	// TypeCaseTypeChanged is published by entity-service's case type
	// transfer (PATCH /cases/{id} with a "type") whenever it revises this
	// case's own SLA clocks -- see CaseTypeChangedPayload's own doc comment
	// for the false-breach-alert incident this closes. No Chat/email
	// reaction reads this; it exists purely so Engine.ReviseClocks can
	// re-sync this engine's own Redis-held clock tracking with
	// entity-service's now-revised state.
	TypeCaseTypeChanged Type = "case.type_changed"

	// TypeApprovalRequested is published by entity-service when a banner or an
	// announcement is put up for approval; dispatch emails the approvers.
	// Keyed by the approval request id.
	TypeApprovalRequested Type = "approval.requested"
	// TypeApprovalDecided is published when an approver approves or rejects
	// that request; dispatch emails the requester.
	TypeApprovalDecided Type = "approval.decided"
)

// KnownTypes lists every Type this service accepts, in the order they're
// checked — used both for request validation and for generating docs/errors
// that enumerate valid values.
var KnownTypes = []Type{
	TypeCaseCreated, TypeCommentAdded, TypeStatusChanged, TypeCaseAssigned, TypeCaseAcknowledged, TypeSeverityChanged, TypeWorkaroundProvided, TypeIncidentCreated,
	TypeIncidentAcknowledged, TypeIncidentPriorityElevated, TypeIncidentCommentAdded, TypeIncidentAssigned,
	TypeIncidentSpecialOpsAlert,
	TypePagingTestCallRequested,
	TypePagingStopRequested,
	TypeSLATierReached,
	TypeSLARecalculationRequested,
	TypeCRApprovalRequested, TypeCRPlanDateNotice,
	TypeOutageNotificationDue, TypeOutageCommunicationDue, TypeOutageStatusPageDue,
	TypeCloudStatusSnapshot,
	TypeProjectContactInvited, TypeProjectContactRegistered, TypeProjectReactivated,
	TypeSRCreated, TypeSRAcknowledged, TypeSRCommentAdded,
	TypeCaseEscalated,
	TypeMailAlertReceived,
	TypeCaseTypeChanged,
	TypeCaseGitHubIssueOpened,
	TypeApprovalRequested, TypeApprovalDecided,
}

// Envelope is the wire shape of every record on the event bus: Payload's
// shape depends on Type (see the Type constants' matching Payload struct
// below). EntityID is whatever this event is about — a case ID for the
// case.* types, an incident ID for incident.created — and is duplicated at
// the envelope level (also present inside most payloads) because it's used
// as the Kafka record's partition key — see eventbus.Producer.Publish — so
// it must be readable without unmarshaling Payload first. Everything with
// the same EntityID lands on the same partition and is processed in publish
// order.
//
// Deduplicating a retried publish, or two independent callers racing to
// publish the same logical event, is the publishing backend's own concern —
// this service has no database and deliberately doesn't talk to one
// directly.
type Envelope struct {
	Type     Type            `json:"type"`
	EntityID string          `json:"entityId"`
	Payload  json.RawMessage `json:"payload"`
}

// IsKnown reports whether t is one of KnownTypes.
func (t Type) IsKnown() bool {
	for _, known := range KnownTypes {
		if t == known {
			return true
		}
	}
	return false
}

// CaseCreatedPayload is TypeCaseCreated's payload — one field per
// notifications.CaseCreatedEmailData value, since case.created currently has
// exactly one reaction (the case-created email). Recipients is who to email
// — the caller (e.g. csm-portal-backend) already knows the audience (case
// watchers, assignee, reporter) at publish time, so it's supplied here
// rather than resolved by this service. ProjectID is required to build the
// customer-portal link (see internal/recipientlinks) — ProjectName is a
// separate, purely-display value shown in the email body, not used for link
// construction.
type CaseCreatedPayload struct {
	ReporterName string `json:"reporterName"`
	ProjectName  string `json:"projectName"`
	ProjectID    string `json:"projectId"`
	CaseID       string `json:"caseId"`
	// CaseNumber is the case's human-readable reference (e.g. "CS0023001")
	// — purely for display in the email body/subject; CaseID (the UUID)
	// remains what's used for link construction and the caseId/entityId
	// match Validate enforces. Optional: internal/dispatch's
	// displayCaseRef falls back to CaseID (the UUID, meaningless to an end
	// user, but better than a blank subject/body) when a publisher hasn't
	// been updated to send CaseNumber yet.
	CaseNumber string `json:"caseNumber,omitempty"`
	// WSO2CaseID is the CSM portal's own case identifier (e.g.
	// "WSO2-1000" — ServiceNow's u_wso2_case_id custom field), distinct
	// from both CaseNumber (ServiceNow's own "CS..." number) and CaseID
	// (the raw UUID) — matches the "<wso2CaseId>/<caseNumber>" pairing the
	// CSM portal frontend already shows (see caseIdentity.ts's
	// caseIdLabel). internal/dispatch's subjectLine uses this in the
	// subject's first slot, falling back to CaseID only when a publisher
	// hasn't sent it yet.
	WSO2CaseID string `json:"wso2CaseId,omitempty"`
	CaseTitle  string `json:"caseTitle"`
	CaseType   string `json:"caseType"`
	// EngagementType mirrors CommentAddedPayload.EngagementType's own
	// convention (entity-service's cv.EngagementType, lowercase, e.g.
	// "migration"; "" for every non-engagement case-like type) — lets
	// slaengine.Engine tell a migration engagement apart from any other the
	// same way dispatch.checkFrustration already can from
	// CommentAddedPayload's own copy of this field.
	EngagementType string `json:"engagementType,omitempty"`
	Priority       string `json:"priority"`
	Product        string `json:"product,omitempty"`
	// Team is the case's account's CRE team display name (e.g. "Castor") —
	// displayed in Chat cards; purely a display value, no routing role
	// (unlike Product).
	Team string `json:"team,omitempty"`
	// ABTTeam and NoABT are read only by ABT case alert rules (sent with the
	// other ABT fields): ABTTeam is the case's CRE team name, which
	// entity-service fills from its database when its case view left Team
	// out; NoABT is true only when it confirmed the account has no CRE team.
	// Strict decode: deploy this service before an entity-service that sends
	// them.
	ABTTeam string `json:"abtTeam,omitempty"`
	NoABT   bool   `json:"noAbt,omitempty"`
	// SRETeamID/SRETeamName are the account's SRE team; an S0 case's SRE ladder pages it, and none means every team on the default rota.
	SRETeamID   string `json:"sreTeamId,omitempty"`
	SRETeamName string `json:"sreTeamName,omitempty"`
	CreatedAt   string `json:"createdAt"`
	Description string `json:"description"`
	// DescriptionTruncated is true when entity-service stripped embedded
	// base64-encoded inline image(s) out of Description (replacing each with
	// a plain text placeholder) before publishing, to stay under Event Hub's
	// own per-message size limit — a case description with a pasted
	// screenshot can otherwise carry several MB of base64 image data and
	// silently fail the whole publish. dispatch.handleCaseCreated checks
	// this flag and, when true, re-fetches the full, untouched description
	// via entity-service's GET /cases/{id} (outside Kafka's size limit
	// entirely) before building the notification EMAIL, so the email still
	// shows the original image(s); the Chat card never read embedded images
	// from this field anyway and uses Description as sent regardless.
	// omitempty: false/absent both mean "nothing was stripped," the normal
	// case, and must read identically for a publisher that hasn't been
	// updated to send this field yet.
	DescriptionTruncated      bool     `json:"descriptionTruncated,omitempty"`
	IncidentImpactDescription string   `json:"incidentImpactDescription,omitempty"`
	Recipients                []string `json:"recipients"`
	// CustomerRecipients: see CommentAddedPayload's own doc comment.
	CustomerRecipients *[]string `json:"customerRecipients,omitempty"`
	// RecipientUserIDs maps a recipient's email (lowercased) to their
	// entity-service user id, for the send log, which names who was emailed by
	// id and never by address. Recipients entity-service has no user for are
	// absent. Used only with CustomerRecipients; otherwise the ids come from
	// the role lookup.
	RecipientUserIDs map[string]string `json:"recipientUserIds,omitempty"`
	// ProjectOnboardingStatus/IsEvaluationAccount are deprecated and unused
	// — a since-reverted feature briefly routed this event's Chat alert by
	// team/audience and needed these two facts; case.created is back to
	// product-based routing (see Product above) and no longer reads
	// either. Kept, accepting-but-ignoring the value, purely so
	// events.Validate's strict decode doesn't reject a payload from an
	// entity-service deployment that hasn't yet redeployed past that
	// revert — entity-service and csm-notification-service are separate
	// deployables with no atomic joint-deploy guarantee. Remove once both
	// services are known to have deployed past the revert.
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
}

// CommentAddedPayload is TypeCommentAdded's payload. See CaseCreatedPayload's
// doc comment for why Recipients is here. CaseID must match the envelope's
// EntityID — see Validate's doc comment — same requirement as the other
// three case.* payloads below. CommentID is the new comment's id — appended
// by internal/dispatch as a URL fragment (#<commentId>) to the resolved case
// link, matching the CSM portal frontend's own comment-permalink format
// (CsmCaseCommentBubble sets id={comment.id} and reads location.hash
// directly) — the customer portal has no such fragment handling today, so
// the same suffix is simply inert there, not an error.
type CommentAddedPayload struct {
	Name      string `json:"name"`
	ProjectID string `json:"projectId"`
	CaseID    string `json:"caseId"`
	// CaseNumber — see CaseCreatedPayload's own doc comment.
	CaseNumber string `json:"caseNumber,omitempty"`
	// WSO2CaseID — see CaseCreatedPayload's own doc comment.
	WSO2CaseID  string `json:"wso2CaseId,omitempty"`
	CaseTitle   string `json:"caseTitle"`
	CaseComment string `json:"caseComment"`
	// CaseCommentTruncated — see CaseCreatedPayload.DescriptionTruncated's
	// own doc comment; identical reasoning and fix, for a comment's body
	// instead of a case description. dispatch.handleCommentAdded re-fetches
	// via entity-service's GET /comments/{id} when this is set.
	CaseCommentTruncated bool   `json:"caseCommentTruncated,omitempty"`
	CommentID            string `json:"commentId"`
	// IsInternalNote is true when this comment is an internal note — never
	// customer-visible, and the publisher is expected to have already
	// restricted Recipients accordingly (see entity-service's own
	// CommentAddedPayload.IsInternalNote doc comment; this service doesn't
	// re-check the recipient list itself, since it has no notion of who
	// counts as "internal" beyond what the publisher already decided).
	// dispatch.handleCommentAdded renders a distinct layout for it —
	// RenderInternalNoteEmail instead of RenderCommentAddedEmail — dropping
	// the "Re: <title>" strap and using WSO2CaseID instead of CaseNumber as
	// the case reference, matching an existing internal WSO2-support email
	// format recipients are already used to.
	IsInternalNote bool     `json:"isInternalNote,omitempty"`
	Recipients     []string `json:"recipients"`
	// CustomerRecipients is the part of Recipients entity-service found to be
	// REGISTERED contacts of the case's project (and not default watchers):
	// they are sent the customer-portal link, whatever their user type, and
	// everyone else the CSM-portal link, with no role lookup. A pointer so an
	// empty list ("nobody is a contact") reads differently from an absent
	// field (an older publisher), for which recipients are classified by role.
	CustomerRecipients *[]string `json:"customerRecipients,omitempty"`
	// RecipientUserIDs: see CommentAddedPayload's own doc comment.
	RecipientUserIDs map[string]string `json:"recipientUserIds,omitempty"`
	// AuthorEmail is the comment author's own resolved email, added so
	// dispatch.handleCommentAdded can classify the author as internal/
	// external (the same role-then-domain classification
	// internal/recipientlinks already applies to a *recipient's* email) to
	// decide whether to run frustration detection on this comment. Empty
	// when the publisher couldn't resolve it -- the check is then skipped
	// rather than guessed.
	AuthorEmail string `json:"authorEmail,omitempty"`
	// Product is the case's deployed product's display name (e.g. "WSO2 API
	// Manager") -- purely display, shown on a frustration-detection Chat
	// alert's card, if one is sent.
	Product string `json:"product,omitempty"`
	// Team/IsEvaluationAccount/ProjectOnboardingStatus let
	// dispatch.checkFrustration route a frustration-detection Chat alert
	// through chataudience.Resolve the same way an SLA breach alert is
	// routed, instead of always the fixed Incident Monitor audience.
	Team                    string `json:"team,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	// IsSupportEngineerResponse is true when this comment is a public
	// comment authored by a user holding entity-service's own
	// CS_ENGINEER_ROLE -- entity-service computes this (it owns the role
	// data; this service has no identity/role lookup of its own), so
	// internal/slaengine's own RegisterClocks/CompleteResponseClock can
	// complete a case's response clock the moment a qualifying reply lands
	// with no lookup here at all. See entity-service's own
	// CommentAddedPayload.IsSupportEngineerResponse doc comment.
	IsSupportEngineerResponse bool `json:"isSupportEngineerResponse,omitempty"`
	// SupportEngineerUnknown is true when entity-service could not decide
	// IsSupportEngineerResponse (no CS_ENGINEER_ROLE, or the author or role
	// lookup failed), so a false there is not a confirmed non-engineer.
	SupportEngineerUnknown bool `json:"supportEngineerUnknown,omitempty"`
	// CreatedOn is when the comment was published (RFC 3339, UTC). The
	// paging engine uses it to ignore a comment written before the severity
	// change that started the running chain. Empty from older publishers.
	CreatedOn string `json:"createdOn,omitempty"`
	// CaseType/EngagementType let dispatch.checkFrustration route a
	// frustration-detection Chat alert to the Migration audience instead of
	// the usual team/Incident Monitor routing, when the comment landed on a
	// migration engagement. CaseType is entity-service's uppercase
	// strings.ToUpper(cv.Type) (e.g. "ENGAGEMENT", "ANNOUNCEMENT");
	// EngagementType is entity-service's own lowercase value (e.g.
	// "migration"), empty for every non-engagement type. CaseType is also
	// what makes the comment email omit an announcement's commenter name.
	CaseType       string `json:"caseType,omitempty"`
	EngagementType string `json:"engagementType,omitempty"`
}

// StatusChangedPayload is TypeStatusChanged's payload. See
// CaseCreatedPayload's doc comment for why Recipients is here, why
// ProjectID is required, and for CaseNumber.
type StatusChangedPayload struct {
	ProjectID  string `json:"projectId"`
	CaseID     string `json:"caseId"`
	CaseNumber string `json:"caseNumber,omitempty"`
	// WSO2CaseID — see CaseCreatedPayload's own doc comment.
	WSO2CaseID string `json:"wso2CaseId,omitempty"`
	// CaseTitle is used only for the email subject line (dispatch's
	// subjectLine) — optional, same as CaseNumber, so an older publisher
	// still produces a valid (just less descriptive) subject.
	CaseTitle string `json:"caseTitle,omitempty"`
	NewStatus string `json:"newStatus"`
	// PreviousStatus is the state before this change, as a display label.
	// Optional: an older publisher omits it, and the customer email is then
	// always sent, since there is nothing to compare against. See
	// dispatch.handleStatusChanged.
	PreviousStatus string   `json:"previousStatus,omitempty"`
	Recipients     []string `json:"recipients"`
	// CustomerRecipients: see CommentAddedPayload's own doc comment.
	CustomerRecipients *[]string `json:"customerRecipients,omitempty"`
	// RecipientUserIDs: see CommentAddedPayload's own doc comment.
	RecipientUserIDs map[string]string `json:"recipientUserIds,omitempty"`
	// Team through ProjectName are optional, read only by ABT case alert
	// rules. Team and Product are as on CaseCreatedPayload; Severity ("HIGH")
	// and CaseType ("CASE") are raw uppercase. Strict decode: deploy this
	// service before an entity-service that sends them.
	Team        string `json:"team,omitempty"`
	Severity    string `json:"severity,omitempty"`
	CaseType    string `json:"caseType,omitempty"`
	Product     string `json:"product,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
	// ABTTeam and NoABT are read only by ABT case alert rules (sent with the
	// other ABT fields): ABTTeam is the case's CRE team name, which
	// entity-service fills from its database when its case view left Team
	// out; NoABT is true only when it confirmed the account has no CRE team.
	ABTTeam string `json:"abtTeam,omitempty"`
	NoABT   bool   `json:"noAbt,omitempty"`
}

// CaseAssignedPayload is TypeCaseAssigned's payload. See CaseCreatedPayload's
// doc comment for why Recipients is here, and for why ProjectID is required.
type CaseAssignedPayload struct {
	AssigneeName  string `json:"assigneeName"`
	AssigneeEmail string `json:"assigneeEmail"`
	ProjectID     string `json:"projectId"`
	CaseID        string `json:"caseId"`
	CaseNumber    string `json:"caseNumber,omitempty"`
	// WSO2CaseID — see CaseCreatedPayload's own doc comment.
	WSO2CaseID string `json:"wso2CaseId,omitempty"`
	// CaseTitle — see StatusChangedPayload's own doc comment.
	CaseTitle  string   `json:"caseTitle,omitempty"`
	Recipients []string `json:"recipients"`
	// CustomerRecipients: see CommentAddedPayload's own doc comment.
	CustomerRecipients *[]string `json:"customerRecipients,omitempty"`
	// RecipientUserIDs: see CommentAddedPayload's own doc comment.
	RecipientUserIDs map[string]string `json:"recipientUserIds,omitempty"`
}

// CaseAcknowledgedPayload is TypeCaseAcknowledged's payload — Chat-only,
// unlike every other case.* payload above: acknowledging a case has no
// email reaction, so there's no Recipients/watch-list concept here at all
// (see entity-service's own CaseAcknowledgedPayload doc comment). Severity
// is the raw uppercase severity string (e.g. "CRITICAL"), the same value
// CaseCreatedPayload.Priority carries — dispatch.severityDisplay maps it to
// a display label/color for the Chat card. Product routes this alert to
// the same Google Chat space as the case's own case.created alert, same
// convention as CaseCreatedPayload.Product.
type CaseAcknowledgedPayload struct {
	CaseID     string `json:"caseId"`
	CaseNumber string `json:"caseNumber,omitempty"`
	// WSO2CaseID — see CaseCreatedPayload's own doc comment.
	WSO2CaseID       string `json:"wso2CaseId,omitempty"`
	Severity         string `json:"severity,omitempty"`
	Product          string `json:"product,omitempty"`
	Team             string `json:"team,omitempty"`
	AcknowledgerName string `json:"acknowledgerName"`
	// ProjectOnboardingStatus/IsEvaluationAccount are deprecated and
	// unused — see CaseCreatedPayload's own doc comment for why this
	// decode-compatibility pair exists.
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
	// CaseType — see CaseCreatedPayload's own doc comment (the same
	// strings.ToUpper(req.Type) convention entity-service uses). A
	// security_report_analysis case never carries a severity, so
	// handleCaseAcknowledged uses this to pick the dedicated ack card that
	// omits the severity line, instead of rendering "Unknown".
	//
	// This field is new, and decodeStrict rejects any field not declared on
	// this struct -- deploy this service's build that declares it BEFORE
	// deploying the entity-service build that starts sending it, same
	// deployment-order requirement as every other strictly-decoded new field
	// added to a payload here (e.g. incident.assigned's assignedOn). An
	// overlapping rollout where entity-service ships first would have every
	// case.acknowledged event fail this field's unknown-field check, retry,
	// dead-letter and eventually drop.
	CaseType string `json:"caseType,omitempty"`
}

// WorkaroundProvidedPayload is TypeWorkaroundProvided's payload — mirrors
// entity-service's own WorkaroundProvidedPayload (events.go there is the
// schema authority; keep this in sync by hand, same convention as every
// other payload in this file). It's the one genuine "a workaround was
// provided" signal anywhere in the events this engine consumes — before
// this event existed, internal/slaengine had no way to complete a
// workaround clock at all (see that package's own CLAUDE.md, "ApplyStateEffects",
// for the documented, carried-forward gap this closes). No Recipients, no
// Chat alert — this is a pure tracking signal for internal/slaengine's own
// CompleteWorkaroundClock, consumed directly from dispatch.handleWorkaroundProvided
// the same way CompleteResponseClock is from handleCommentAdded.
type WorkaroundProvidedPayload struct {
	CaseID string `json:"caseId"`
}

// SeverityChangedPayload is TypeSeverityChanged's payload. Unlike
// CaseAcknowledgedPayload, this carries Recipients — a severity change has
// both an email reaction (same audience/link-resolution shape as
// StatusChangedPayload/CaseAssignedPayload) and a Google Chat alert
// (Product, same routing convention as CaseCreatedPayload.Product), so
// dispatch.handleSeverityChanged is a two-channel handler like
// handleCaseCreated, not a one-channel handler like handleCaseAcknowledged.
// OldSeverity/NewSeverity are the raw uppercase severity strings (e.g.
// "CRITICAL"), the same convention CaseAcknowledgedPayload.Severity uses —
// dispatch.severityLabelAndColor maps each to its own display label/color.
type SeverityChangedPayload struct {
	ProjectID  string `json:"projectId"`
	CaseID     string `json:"caseId"`
	CaseNumber string `json:"caseNumber,omitempty"`
	// WSO2CaseID — see CaseCreatedPayload's own doc comment.
	WSO2CaseID  string `json:"wso2CaseId,omitempty"`
	CaseTitle   string `json:"caseTitle,omitempty"`
	OldSeverity string `json:"oldSeverity"`
	NewSeverity string `json:"newSeverity"`
	Product     string `json:"product,omitempty"`
	Team        string `json:"team,omitempty"`
	// SRETeamID/SRETeamName: see CaseCreatedPayload's own doc comment.
	SRETeamID   string   `json:"sreTeamId,omitempty"`
	SRETeamName string   `json:"sreTeamName,omitempty"`
	Recipients  []string `json:"recipients"`
	// CustomerRecipients: see CommentAddedPayload's own doc comment.
	CustomerRecipients *[]string `json:"customerRecipients,omitempty"`
	// RecipientUserIDs: see CommentAddedPayload's own doc comment.
	RecipientUserIDs map[string]string `json:"recipientUserIds,omitempty"`
	// ChangedAt is when the severity changed (RFC 3339, UTC). The paging
	// engine uses it to recognise a replay of a change it already handled.
	// Empty from older publishers.
	ChangedAt string `json:"changedAt,omitempty"`
	// ProjectOnboardingStatus/IsEvaluationAccount are deprecated and
	// unused — see CaseCreatedPayload's own doc comment for why this
	// decode-compatibility pair exists.
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
	// ProjectName and CaseType ("ENGAGEMENT") are optional, read only by ABT
	// case alert rules. Strict decode: deploy this service before an
	// entity-service that sends them.
	ProjectName string `json:"projectName,omitempty"`
	CaseType    string `json:"caseType,omitempty"`
	// ABTTeam and NoABT are read only by ABT case alert rules (sent with the
	// other ABT fields): ABTTeam is the case's CRE team name, which
	// entity-service fills from its database when its case view left Team
	// out; NoABT is true only when it confirmed the account has no CRE team.
	// Strict decode: deploy this service before an entity-service that sends
	// them.
	ABTTeam string `json:"abtTeam,omitempty"`
	NoABT   bool   `json:"noAbt,omitempty"`
}

// CaseTypeChangedPayload is TypeCaseTypeChanged's payload -- see that
// constant's own doc comment. Priority is this case's CURRENT severity
// (raw uppercase, e.g. "CRITICAL") when it's still/now a "case" after the
// transfer, "" when it transferred OUT of "case" entirely -- passed
// straight through to Engine.ReviseClocks' own Priority parameter the same
// way SeverityChangedPayload.NewSeverity is. CaseNumber/WSO2CaseID/
// CaseTitle/Product/Team are display-only (a newly-registered clock's own
// Redis metadata for a later breach card); PreviousType/NewType are purely
// informational, read by no handler logic today.
type CaseTypeChangedPayload struct {
	CaseID       string `json:"caseId"`
	CaseNumber   string `json:"caseNumber,omitempty"`
	WSO2CaseID   string `json:"wso2CaseId,omitempty"`
	CaseTitle    string `json:"caseTitle,omitempty"`
	Product      string `json:"product,omitempty"`
	Team         string `json:"team,omitempty"`
	Priority     string `json:"priority,omitempty"`
	PreviousType string `json:"previousType,omitempty"`
	NewType      string `json:"newType,omitempty"`
	// NewEngagementType mirrors entity-service's own CaseTypeChangedPayload
	// field of the same name -- see that repo's own events.go doc comment
	// for why this exists (keeping a transferred clock's Redis-held
	// EngagementType current for slaengine.Engine.sendBreachAlert's
	// migration suppression check).
	NewEngagementType string `json:"newEngagementType,omitempty"`
}

// IncidentCreatedPayload is TypeIncidentCreated's payload. This event has
// exactly one reaction now — a Twilio voice call to CallTo, reading Title
// and ShortDescription aloud — per explicit product direction: an incident
// pages on-call directly, and a separate Chat post was redundant with that.
//
// There is deliberately no IncidentLink field: the "Open in Portal" target is
// built by this service itself (recipientlinks.Resolver.IncidentLink), the
// same way case.created's own portal link is, rather than trusting a
// caller-supplied one. A publisher only needs to know that an incident was
// created, not this service's portal URL configuration.
//
// Its other reaction is the call-escalation ladder (internal/paging),
// which needs considerably more than a direct call does: the priority that
// keys the timing table, the routing attributes that pick recipients, and the
// real report time the ladder's offsets are measured from. Every one of those
// fields is OPTIONAL on the wire. A publisher that cannot supply them still
// produces a valid event with exactly the behaviour it had before they
// existed -- the single direct call -- and the ladder simply does not start
// (Engine.start logs and skips when the priority resolves to no policy).
// Making any of them required would dead-letter every event from a publisher
// that has not been updated yet.
type IncidentCreatedPayload struct {
	// Product is no longer read by dispatch.handleIncidentCreated: the Google
	// Chat alert it used to select a space for is gone, per explicit product
	// direction. It is still read by internal/paging, where it is rules
	// R7/R8/R13/R14's "is a WSO2 product present" routing input, and it is
	// still accepted on the wire regardless -- events.Validate decodes
	// strictly (DisallowUnknownFields), so removing the field outright would
	// break a rolling deploy where a not-yet-redeployed publisher still sends
	// it (see SeverityChangedPayload's own ProjectOnboardingStatus comment for
	// the precedent).
	Product          string `json:"product,omitempty"`
	Title            string `json:"title"`
	ShortDescription string `json:"shortDescription"`
	// CallTo is the on-call phone number (E.164, e.g. "+14155552671") the
	// voice call is placed to.
	CallTo string `json:"callTo"`

	// --- escalation ladder inputs, all optional (see the doc comment above) ---
	// ContactType is how the incident was raised, as the incident view spells
	// it: AZURE, SITE_247 or SENTINEL when a monitoring source raised it,
	// EMAIL, PHONE, SELF_SERVICE and so on when a person did. The SRE ladder
	// reads it: a monitoring-raised incident climbs the SRE ladder whatever
	// team it is assigned to, or when it is assigned to none. Optional.
	ContactType string `json:"contactType,omitempty"`

	// Number is the incident's human-readable reference (e.g. "INC0012345"),
	// used as the case reference the voice message reads out and in the
	// execution summary's header.
	Number string `json:"number,omitempty"`
	// WSO2CaseID is the platform's own identifier when the record has one.
	// Section 10.0's template reads ServiceNow's u_wso2_case_id, which exists
	// on CSM case records but not on incidents — so this is usually empty for
	// an incident and Number stands in for it.
	WSO2CaseID string `json:"wso2CaseId,omitempty"`
	// Priority keys the whole section 7.0 timing table. Accepts either
	// P-notation ("P1") or a priority/severity label ("CRITICAL",
	// "MODERATE") — see escalation.Lookup. Empty, or a value with no policy
	// row, means no ladder.
	Priority string `json:"priority,omitempty"`
	// Account is the customer account name, read out in the voice alert.
	Account string `json:"account,omitempty"`
	// Team is the assigned CRE team — both a spoken field and rules R3/R4's
	// "is assigned to CRE team" input.
	Team string `json:"team,omitempty"`
	// ABTEligible is whether the account qualifies for ABT-based support.
	// Section 5.0 routes on it, and it is also what decides whether a
	// USA_WEEKEND incident has a LEVEL_0 at all (see
	// escalation.RoutingContext.HasNotificationLevel).
	//
	// A POINTER so an absent field stays absent. It splits the rule table in
	// half — ABT rows against sub-team ones — so "not told" is a different
	// situation from "told no", and it is the common one: no publisher sets
	// this today. Decoding an omission as false made every such incident
	// indistinguishable from an explicit sub-team answer.
	ABTEligible *bool `json:"abtEligible,omitempty"`
	// ReportedAt is when the incident was actually reported, RFC3339. Every
	// call in the ladder is an offset from this, never from consume time, so
	// a backlogged consumer does not shift the whole ladder later than
	// section 7.0 intends. Empty falls back to consume time.
	ReportedAt string `json:"reportedAt,omitempty"`

	// Category, State, Service and Environment fill the "Incident Reported" Chat card; all optional.
	Category    string `json:"category,omitempty"`
	State       string `json:"state,omitempty"`
	Service     string `json:"service,omitempty"`
	Environment string `json:"environment,omitempty"`

	// SuppressPaging is set by entity-service on a smart incident (one incident per root-cause group of a window of
	// SRE alerts) while ALERT_SMART_INCIDENT_BY_CALL is off: its alerts' own incidents already paged. No call is placed
	// and no ladder starts; the Chat card and the SLA clocks are unchanged. A later priority elevation still pages.
	SuppressPaging bool `json:"suppressPaging,omitempty"`
}

// IncidentCommentAddedPayload is TypeIncidentCommentAdded's payload.
//
// IsPublic is what the escalation engine gates on: a work note is an internal
// jotting and must not stop anyone's pager, while a public comment is section
// 3.0's acknowledgement gesture for a priority elevation. entity-service
// publishes both kinds and lets this service decide, keeping the event a
// statement of fact.
//
// KNOWN GAP (mirrored from the publisher): no author is carried. Incidents
// have no customer-portal surface here — recipientlinks builds only a CSM
// /operations/incidents link for them — so a public comment on one is written
// by internal staff in practice. If that ever changes, an author must be added
// and checked, or a customer's own comment would silence the page meant to get
// their incident attended to.
type IncidentCommentAddedPayload struct {
	// CommentID is the created comment, recorded in the escalation execution
	// summary so the work note says what stopped the ladder.
	CommentID string `json:"commentId"`
	// IsPublic is false for a work note.
	IsPublic bool `json:"isPublic"`
}

// IncidentAssignedPayload is TypeIncidentAssigned's payload. Published by
// entity-service's UpdateIncident when the assignee genuinely changes to
// someone, never on a no-op re-PATCH or when the assignee is cleared.
type IncidentAssignedPayload struct {
	// AssigneeID is the engineer now assigned, as entity-service identifies
	// them. Required: an assignment to nobody acknowledges nothing.
	AssigneeID string `json:"assigneeId"`
	// AssigneeName is for the execution summary, so the work note says who
	// took the incident. Optional; a publisher that cannot resolve it omits it.
	AssigneeName string `json:"assigneeName,omitempty"`
	// AssignedOn is when the assignee was set, RFC3339. The Special Ops (SME)
	// page compares an alert's changedOn against it, so an assignment that
	// arrives before the alert it answers still answers it. Optional: without
	// it the time the event is handled stands in.
	AssignedOn string `json:"assignedOn,omitempty"`
	// Number, Team and UpdatedBy fill the threaded "Incident Acknowledged" Chat reply; all optional.
	Number    string `json:"number,omitempty"`
	Team      string `json:"team,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
}

// IncidentSpecialOpsAlertPayload is TypeIncidentSpecialOpsAlert's payload,
// mirroring entity-service's internal/events/incident_special_ops.go field for
// field (this package decodes strictly; keep the two in step). The envelope's
// entityId is the incident id. Incident fields are as they stand when the
// alert is published; the group fields are the change that raised it.
type IncidentSpecialOpsAlertPayload struct {
	IncidentID  string `json:"incidentId"`
	Number      string `json:"number"`
	Subject     string `json:"subject"`
	Description string `json:"description,omitempty"`
	State       string `json:"state,omitempty"`
	Priority    string `json:"priority,omitempty"`
	Impact      string `json:"impact,omitempty"`
	Urgency     string `json:"urgency,omitempty"`
	ServiceID   string `json:"serviceId,omitempty"`
	ServiceName string `json:"serviceName,omitempty"`
	// Product, TeamKey and TeamLabel name the Special Ops team the new group
	// belongs to (entity-service's SPECIALIST_HANDOFF_CONFIG).
	Product   string `json:"product"`
	TeamKey   string `json:"teamKey"`
	TeamLabel string `json:"teamLabel"`
	// AssignmentGroupID/Name is the Special Ops group the incident moved to;
	// PreviousAssignmentGroupID/Name the group it left -- what decides
	// whether it was a SaaS SRE incident at all.
	AssignmentGroupID           string `json:"assignmentGroupId"`
	AssignmentGroupName         string `json:"assignmentGroupName,omitempty"`
	PreviousAssignmentGroupID   string `json:"previousAssignmentGroupId,omitempty"`
	PreviousAssignmentGroupName string `json:"previousAssignmentGroupName,omitempty"`
	// ChangedBy is who changed the group (an email, or "system"); ChangedOn
	// when, RFC3339 -- the instant the SME on duty is looked up at.
	ChangedBy string `json:"changedBy,omitempty"`
	ChangedOn string `json:"changedOn"`
	// SMETeam is the rota team key of the SME team to page, when the
	// publisher's configuration names one; empty falls back to the paging
	// configuration's sme.teams.
	SMETeam string `json:"smeTeam,omitempty"`
}

// PagingTestCallRequestedPayload is TypePagingTestCallRequested's payload,
// mirroring entity-service's field for field. The envelope's entityId is the
// person's userId.
type PagingTestCallRequestedPayload struct {
	UserID string `json:"userId"`
	Email  string `json:"email"`
	// Name is spoken in the call ("a Case Paging test call for <name>").
	Name string `json:"name"`
	// Phone is the paging-only number under test, E.164.
	Phone       string `json:"phone"`
	RequestedBy string `json:"requestedBy"`
	RequestedAt string `json:"requestedAt"`
}

// Stop targets, PagingStopRequestedPayload.TargetType.
const (
	StopTargetCase      = "case"
	StopTargetIncident  = "incident"
	StopTargetGitIssue  = "git_issue"
	StopTargetMailAlert = "mail_alert"
)

// PagingStopRequestedPayload is TypePagingStopRequested's payload, mirroring
// entity-service's field for field. The envelope's entityId is TargetID.
type PagingStopRequestedPayload struct {
	// TargetType is one of the StopTarget* values.
	TargetType string `json:"targetType"`
	// TargetID is the case or incident id, the Git issue as owner/repo#n
	// (lower case), or the alert-email rule name.
	TargetID string `json:"targetId"`
	// Reason is why, as typed; shown on the stopped card and the note.
	Reason string `json:"reason"`
	// RequestedBy is who stopped it, a name, never an email.
	RequestedBy string `json:"requestedBy"`
	// RequestedAt is when, RFC3339, with its fraction of a second from
	// entity-service, in whole seconds from an older one. Read it through
	// Cutoff.
	RequestedAt string `json:"requestedAt"`
}

// Cutoff is the last instant the stop covers: what started at or before it
// stops, what started after it keeps running. A RequestedAt with a fraction of
// a second is the cutoff as sent. One in whole seconds (an older
// entity-service, or a stop made exactly on the second, which RFC3339Nano
// prints without a fraction) covers its whole second, so the cutoff is that
// second's last nanosecond. The format is read from the text, never from the
// parsed value: a fraction that rounds away elsewhere must not turn an exact
// stop into a whole-second one. ok is false when RequestedAt does not parse.
func (p PagingStopRequestedPayload) Cutoff() (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, p.RequestedAt)
	if err != nil {
		return time.Time{}, false
	}
	if !strings.Contains(p.RequestedAt, ".") {
		at = at.Add(time.Second - time.Nanosecond)
	}
	return at, true
}

// MailAlertReceivedPayload is TypeMailAlertReceived's payload, mirroring
// csm-mail-paging-service's poller.Payload field for field (kept in sync by
// hand).
type MailAlertReceivedPayload struct {
	// RuleName is the mail rule that matched; it selects the escalation ladder.
	RuleName  string `json:"ruleName"`
	MessageID string `json:"messageId"`
	// DedupeKey is stable across redeliveries and distinct per rule.
	DedupeKey  string `json:"dedupeKey"`
	Subject    string `json:"subject"`
	From       string `json:"from"`
	ReceivedAt string `json:"receivedAt,omitempty"`
}

// SLATierReachedPayload is TypeSLATierReached's payload — published by
// internal/slaengine.Engine.Tick when its own Redis wake-index shows a
// clock has newly crossed a tier (50, 75, or 100 percent elapsed) since it
// was registered (case.created) or last adjusted (case.status_changed/
// case.comment_added). Nothing in this service consumes it yet; it exists
// for whatever future notification (e.g. a breach-warning email) or other
// system reacts to it.
type SLATierReachedPayload struct {
	CaseID    string `json:"caseId"`
	ClockType string `json:"clockType"`
	Tier      string `json:"tier"`
}

// SLARecalculationRequestedPayload is the Payload shape for
// TypeSLARecalculationRequested — mirrors entity-service's own
// SLARecalculationRequestedPayload. Both fields are purely for this
// service's own log line (who asked, and when); nothing about the
// recalculation itself is scoped by them — it always rebuilds every
// currently-active clock, not just ones touched by this particular request.
type SLARecalculationRequestedPayload struct {
	RequestedByEmail string `json:"requestedByEmail"`
	RequestedAt      string `json:"requestedAt"`
}

// IncidentAcknowledgedPayload is the Payload shape for
// TypeIncidentAcknowledged — the signal that cancels a running call
// escalation for an incident. Published by entity-service's UpdateIncident
// when an incident genuinely leaves the NEW state, never on a no-op re-PATCH.
//
// Carries no Recipients and no acknowledger identity: nothing is sent to
// anyone on acknowledgement (it only stops what is already running), and
// entity-service has no actor to resolve — see its own payload doc comment.
type IncidentAcknowledgedPayload struct {
	// PreviousState is the state the incident left, e.g. "NEW".
	PreviousState string `json:"previousState"`
	// NewState is the state it moved to, e.g. "IN_PROGRESS". Included so a
	// consumer can distinguish "picked up" from a terminal state
	// (RESOLVED/CLOSED/CANCELLED) — both cancel the ladder, but they read
	// differently in the execution summary.
	NewState string `json:"newState"`
}

// IncidentPriorityElevatedPayload is the Payload shape for
// TypeIncidentPriorityElevated — the second trigger that starts a call
// escalation, alongside incident.created. Published only when the priority
// genuinely increases in urgency; a downgrade or a no-op re-PATCH publishes
// nothing.
type IncidentPriorityElevatedPayload struct {
	// OldPriority is the priority before the change, e.g. "MODERATE".
	OldPriority string `json:"oldPriority"`
	// NewPriority is the priority after the change, e.g. "HIGH" — the
	// escalation timings are keyed by this one.
	NewPriority string `json:"newPriority"`
	// Title is the incident subject, for display only — unlike
	// IncidentCreatedPayload's own Title, this one is optional. It comes from
	// a nilable ServiceNow field, and rejecting the event over it would
	// dead-letter a genuine escalation trigger for a cosmetic reason.
	Title string `json:"title,omitempty"`

	// The remaining fields mirror IncidentCreatedPayload's own escalation
	// inputs and are optional for the same reason — see its doc comment.
	// There is no Priority here: NewPriority is what keys the ladder.
	Number      string `json:"number,omitempty"`
	WSO2CaseID  string `json:"wso2CaseId,omitempty"`
	Account     string `json:"account,omitempty"`
	Team        string `json:"team,omitempty"`
	Product     string `json:"product,omitempty"`
	ABTEligible *bool  `json:"abtEligible,omitempty"`
	// ElevatedAt is when the priority actually changed, RFC3339 — the instant
	// this ladder's offsets are measured from.
	ElevatedAt string `json:"elevatedAt,omitempty"`
}

// TypeCRPlanDateNotice is published by csm-flow-service's cr_plan_date_notice
// flow — the plan-start-date conversation between WSO2 and a customer. One
// type for all three notices because they differ only in wording and audience.
const TypeCRPlanDateNotice Type = "change_request.plan_date_notice"

// CRPlanDateNoticePayload is TypeCRPlanDateNotice's payload. Mirrors
// csm-flow-service's struct of the same name.
type CRPlanDateNoticePayload struct {
	ChangeRequestID string `json:"changeRequestId"`
	Number          string `json:"number"`
	// Kind is "customer_proposed" (internal audience), or "accepted" /
	// "rejected" (customer audience). It selects the body wording.
	Kind string `json:"kind"`
	// Audience is "internal" or "customer" — picks the portal to link to, and
	// whether the recipient list goes in To or BCC.
	Audience  string `json:"audience"`
	GroupName string `json:"groupName,omitempty"`
	// ActorName is whoever changed the date, already rendered LAST NAME FIRST
	// by the flow, matching the ServiceNow templates' pill order.
	ActorName        string   `json:"actorName,omitempty"`
	ProjectID        string   `json:"projectId,omitempty"`
	ProjectName      string   `json:"projectName,omitempty"`
	ShortDescription string   `json:"shortDescription,omitempty"`
	Description      string   `json:"description,omitempty"`
	Subject          string   `json:"subject"`
	Recipients       []string `json:"recipients"`
}

// CRApprovalRequestedPayload is TypeCRApprovalRequested's payload. Mirrors
// csm-flow-service's copy; keep the two in sync by hand.
type CRApprovalRequestedPayload struct {
	ChangeRequestID string `json:"changeRequestId"`
	// Number is the human-readable CR reference (e.g. "CHG0031234").
	Number string `json:"number"`
	// State is the approval state just entered: ASSESS / AUTHORIZE /
	// CUSTOMER_APPROVAL / REVIEW / CUSTOMER_REVIEW.
	State string `json:"state"`
	// Audience is "internal" (a WSO2 approval group) or "customer" (the
	// project's contacts). It selects the portal the link points at.
	Audience string `json:"audience"`
	// Team is the owning team for an internal notice (Choreo / Asgardeo / MS),
	// empty for a customer one.
	Team string `json:"team,omitempty"`
	// GroupName is the approval group whose members were resolved, empty for a
	// customer notice.
	GroupName     string `json:"groupName,omitempty"`
	RequesterName string `json:"requesterName,omitempty"`
	ProjectName   string `json:"projectName,omitempty"`
	// ProjectID is the project the change request belongs to, needed to build a
	// customer-portal link: that portal nests its change-request page under the
	// project. Absent on an internal notice, which links into the CSM portal.
	ProjectID string `json:"projectId,omitempty"`
	// Subject is the fully rendered subject line. Used as sent, apart from its
	// "[WSO2 Support]" prefix, which names the configured company: the flow
	// reproduces ServiceNow's per-branch wording, and re-deriving it here would
	// mean keeping two copies of that in step.
	Subject string `json:"subject"`
	// Recipients are already resolved and de-duplicated. Never empty — a notice
	// with nobody to send to is not published.
	Recipients []string `json:"recipients"`
}

// ProjectContactInvitedPayload is TypeProjectContactInvited's payload —
// mirrors entity-service's own ProjectContactInvitedPayload exactly (keep
// the two in sync by hand, the same way every other shared payload here
// is): everything this service needs to provision the invited person and
// address the invitation, so it never has to re-read Salesforce.
//
// MembershipSfID is the Salesforce Project_Contact__c Id — also the
// envelope's EntityID (Validate enforces the match, like the case.* types'
// CaseID) and the key every onboarding-step write is recorded under.
// ContactSfID is the Salesforce Contact Id, passed through to the step
// ledger for cross-referencing. GivenName/FamilyName may both be empty
// (Salesforce doesn't require a first name) — dispatch falls back to the
// email's local part for display. Roles are the raw Salesforce
// Project_Role__c values (e.g. "Admin", "Portal user"), shown in the email
// when non-empty. IsIntegrationUser=true means the contact is a machine
// account that never signs in: dispatch records IDENTITY and EMAIL as
// SKIPPED and does nothing else. Type is the Salesforce Contact_Type__c
// ("OWN CONTACT" / "PARTNER CONTACT" / an integration-user type) — carried
// for completeness, not used to branch on here today.
type ProjectContactInvitedPayload struct {
	MembershipSfID    string   `json:"membershipSfId"`
	ContactSfID       string   `json:"contactSfId"`
	Email             string   `json:"email"`
	GivenName         string   `json:"givenName"`
	FamilyName        string   `json:"familyName"`
	ProjectName       string   `json:"projectName"`
	ProjectKey        string   `json:"projectKey"`
	Roles             []string `json:"roles"`
	IsIntegrationUser bool     `json:"isIntegrationUser"`
	Type              string   `json:"type"`
	// EventModifiedOn is the Salesforce LastModifiedDate of the membership
	// version this event describes (RFC 3339); dispatch stamps its
	// onboarding-step writes with it. Optional: an empty value means
	// entity-service could not parse the Salesforce date.
	EventModifiedOn string `json:"eventModifiedOn,omitempty"`
	// IsResend marks a deliberate re-invitation — an admin pressing
	// "Resend invitation" in the portal, which entity-service republishes
	// as this same event with the marker set. Optional: an absent value
	// means a normal, first invitation. dispatch then skips the
	// duplicate-invitation ledger check (the whole point of a resend is to
	// send again) and uses the short reminder wording, which claims
	// nothing about whether the account was just created — see
	// dispatch.handleProjectContactInvited.
	IsResend bool `json:"isResend,omitempty"`
	// ProjectID is the project's id, so the email can link to it in the
	// Customer Portal. Set only for an internal member.
	ProjectID string `json:"projectId,omitempty"`
	// IsInternalMember marks a person added to an internal project (one with no
	// Salesforce record). They already have an account and are REGISTERED when
	// added, so no identity is provisioned and the email only says they were
	// added. Omitted on every other invitation.
	IsInternalMember bool `json:"isInternalMember,omitempty"`
}

// ProjectContactRegisteredPayload is TypeProjectContactRegistered's payload.
// Mirrors entity-service's copy exactly (decoded with DisallowUnknownFields).
type ProjectContactRegisteredPayload struct {
	MembershipSfID    string `json:"membershipSfId"`
	ContactSfID       string `json:"contactSfId"`
	Email             string `json:"email"`
	GivenName         string `json:"givenName"`
	FamilyName        string `json:"familyName"`
	ProjectName       string `json:"projectName"`
	ProjectKey        string `json:"projectKey"`
	IsIntegrationUser bool   `json:"isIntegrationUser,omitempty"`
	EventModifiedOn   string `json:"eventModifiedOn,omitempty"`
}

// Reasons in ProjectReactivatedPayload.Reasons.
const (
	// ProjectReactivatedReasonRenewal: the project's end date is in the
	// future again.
	ProjectReactivatedReasonRenewal = "renewal"
	// ProjectReactivatedReasonInvoicePaid: no invoice is overdue any more.
	ProjectReactivatedReasonInvoicePaid = "invoice_paid"
)

// ProjectReactivatedPayload is TypeProjectReactivated's payload. Mirrors
// entity-service's copy exactly (decoded with DisallowUnknownFields). Dates
// are "2006-01-02"; ReactivatedOn is RFC 3339.
type ProjectReactivatedPayload struct {
	ProjectID         string   `json:"projectId"`
	ProjectSfID       string   `json:"projectSfId"`
	ProjectName       string   `json:"projectName"`
	ProjectKey        string   `json:"projectKey"`
	AccountOwnerName  string   `json:"accountOwnerName,omitempty"`
	AccountOwnerEmail string   `json:"accountOwnerEmail,omitempty"`
	StartDate         string   `json:"startDate,omitempty"`
	EndDate           string   `json:"endDate,omitempty"`
	Reasons           []string `json:"reasons"`
	// Recipients are the To addresses (account owner, renewal account
	// manager, technical owner); the CC list is ACP_REACTIVATION_CC.
	Recipients    []string `json:"recipients"`
	ReactivatedOn string   `json:"reactivatedOn"`
}
