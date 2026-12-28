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

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// emailPattern is a deliberately loose "does this look like an email
// address" check — local@domain.tld — not full RFC 5322 validation. Good
// enough to catch the actually-costly mistake (a blank or clearly-malformed
// recipient that would burn all of handleAttempts' retries downstream before
// being dropped), without trying to be a real email validator.
var emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// LooksLikeEmail reports whether s passes emailPattern: the same loose
// "local@domain.tld" check Validate applies, for callers that filter
// addresses instead of rejecting an event (project.reactivated) and for
// configuration checked at startup.
func LooksLikeEmail(s string) bool {
	return emailPattern.MatchString(s)
}

// e164Pattern matches E.164 phone numbers (e.g. "+14155552671") — a leading
// "+", a non-zero first digit, then up to 14 more digits.
var e164Pattern = regexp.MustCompile(`^\+[1-9]\d{1,14}$`)

// validSLATier mirrors slaengine's own fixed set of tiers — 50%, 75%, 100%
// elapsed. Kept here, not imported from slaengine, since this package is
// the schema/validation layer both slaengine and dispatch depend on, not
// the other way around.
var validSLATier = map[string]bool{"50": true, "75": true, "100": true}

// validRecipients reports whether every entry in recipients looks like an
// email address, and there's at least one. A single malformed entry fails
// the whole event — better to reject once here (and dead-letter it) than
// let the notification clients fail downstream on an address that can never
// succeed.
func validRecipients(recipients []string) bool {
	if len(recipients) == 0 {
		return false
	}
	for _, r := range recipients {
		if !emailPattern.MatchString(r) {
			return false
		}
	}
	return true
}

// Validate decodes raw as t's matching payload type (rejecting unknown
// fields) and checks its required fields are non-empty. This is the only
// validation boundary this service has left: callers (csm-portal-backend,
// customer-portal-backend) publish directly to the event bus themselves —
// this service never sees a request before the record is already on the
// topic — so dispatch.Dispatcher.Handle calls this before rendering/sending
// anything, rather than a since-removed HTTP handler validating before
// publish.
//
// This is deliberately duplicated per type rather than done via reflection —
// each type's required fields are exactly the ones its Render* function in
// internal/notifications needs. entityID is the envelope's own EntityID —
// for the three case.* types that carry their own CaseID, it must match:
// EntityID is the Kafka partition key (see Envelope's doc comment), so a
// payload whose CaseID disagrees with it would have been keyed under the
// wrong case's partition, breaking that other case's ordering guarantee.
func Validate(entityID string, t Type, raw json.RawMessage) error {
	switch t {
	case TypeCaseCreated:
		var p CaseCreatedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// Priority is deliberately NOT required here: entity-service only
		// ever sets a severity (and so a Priority) for type=="case" — every
		// other case type (service_request/security_report_analysis/
		// announcement/engagement) genuinely has none, by design, not a
		// data-quality bug (see entity-service's own validateCreateCaseRequest).
		// Requiring it unconditionally used to reject case.created outright
		// for every one of those types, before it ever reached dispatch's
		// own CaseType branching — no email or Chat alert ever went out for
		// them as a result. RenderCaseCreatedEmail drops its Priority row
		// entirely (not just blank) when it's empty, and
		// SendSecurityReportAnalysisAlert/SendCaseCreatedAlert both already
		// omit their severity-derived line entirely when it's empty.
		if p.ReporterName == "" || p.ProjectName == "" || p.ProjectID == "" || p.CaseID == "" || p.CaseTitle == "" ||
			p.CaseType == "" || p.CreatedAt == "" || p.Description == "" ||
			!validRecipients(p.Recipients) {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeCommentAdded:
		var p CommentAddedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// Name is deliberately not required: a comment posted by an automated
		// integration with no resolvable author arrives with a blank Name, and
		// dispatch renders it as "System" rather than dropping the event.
		if p.ProjectID == "" || p.CaseID == "" || p.CaseTitle == "" || p.CaseComment == "" ||
			p.CommentID == "" || !validRecipients(p.Recipients) {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeStatusChanged:
		var p StatusChangedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.ProjectID == "" || p.CaseID == "" || p.NewStatus == "" || !validRecipients(p.Recipients) {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeCaseAssigned:
		var p CaseAssignedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.AssigneeName == "" || p.AssigneeEmail == "" || p.ProjectID == "" || p.CaseID == "" ||
			!validRecipients(p.Recipients) {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeCaseAcknowledged:
		var p CaseAcknowledgedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// No Recipients check here — unlike every other case.* type, this
		// one is Chat-only (see CaseAcknowledgedPayload's own doc comment),
		// so there's no recipient list to validate.
		if p.CaseID == "" || p.AcknowledgerName == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeWorkaroundProvided:
		var p WorkaroundProvidedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.CaseID == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeSeverityChanged:
		var p SeverityChangedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// OldSeverity/NewSeverity are trimmed before the emptiness check —
		// unlike case.created's Priority (deliberately allowed blank, see
		// that case's own comment), a severity change is meaningless
		// without both values, and a whitespace-only value (which would
		// pass a bare =="" check) would otherwise reach dispatch as if it
		// were valid, only to render as a blank label once
		// dispatch.emailSeverityLabel trims it — producing an email/Chat
		// alert with an empty severity and, when CaseTitle is also empty,
		// a subject of "Severity changed to ".
		if p.ProjectID == "" || p.CaseID == "" || strings.TrimSpace(p.OldSeverity) == "" || strings.TrimSpace(p.NewSeverity) == "" ||
			p.OldSeverity == p.NewSeverity || !validRecipients(p.Recipients) {
			return fmt.Errorf("events: missing or invalid required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeCaseTypeChanged:
		var p CaseTypeChangedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.CaseID == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeIncidentCreated:
		var p IncidentCreatedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// entityID is required here (unlike its role for the case.* types
		// above, where it's checked against the payload's own CaseID
		// instead) — this event has no payload field of its own to compare
		// it against, but it's still the Kafka partition key (see
		// events.Envelope's own doc comment) and identifies the incident, so
		// an empty value is still rejected.
		if entityID == "" || p.Title == "" || p.ShortDescription == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		// CallTo is optional: a publisher that can't determine which on-call
		// number applies (e.g. entity-service) may omit it, and dispatch
		// substitutes its own configured default. A non-empty CallTo must
		// still be a valid E.164 number — this only relaxes "absent," not
		// "malformed." Product is accepted on the wire (decode-compatibility)
		// but is otherwise unconstrained — see IncidentCreatedPayload's own
		// doc comment.
		if p.CallTo != "" && !e164Pattern.MatchString(p.CallTo) {
			return fmt.Errorf("events: %s callTo %q is not a valid E.164 phone number", t, p.CallTo)
		}
	case TypeIncidentAcknowledged:
		var p IncidentAcknowledgedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// entityID is the incident id — the only thing that ties this signal
		// to the ladder it cancels, so an empty one is useless rather than
		// merely incomplete. PreviousState/NewState are both required: the
		// publisher only emits this on a transition it has already
		// established, so a missing side means the payload is wrong.
		if entityID == "" || p.PreviousState == "" || p.NewState == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
	case TypeIncidentAssigned:
		var p IncidentAssignedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// entityID ties the signal to the ladder it stops; AssigneeID is what
		// makes it an acknowledgement at all.
		if entityID == "" || p.AssigneeID == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
	case TypeCaseGitHubIssueOpened:
		var p CaseGitHubIssueOpenedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		return validateCaseGitHubIssueOpened(entityID, p)
	case TypeIncidentSpecialOpsAlert:
		var p IncidentSpecialOpsAlertPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// The incident is the page's key and the work note's target; the
		// team says who to page; changedOn is when to look the SME up, and
		// how a replay is recognised.
		if p.IncidentID == "" || p.TeamKey == "" || p.ChangedOn == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if entityID != "" && entityID != p.IncidentID {
			return fmt.Errorf("events: %s entityId does not match payload incidentId", t)
		}
		if _, err := time.Parse(time.RFC3339, p.ChangedOn); err != nil {
			return fmt.Errorf("events: %s changedOn %q is not RFC3339", t, p.ChangedOn)
		}
	case TypeMailAlertReceived:
		var p MailAlertReceivedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// The ruleName picks the ladder and the dedupeKey is what stops a
		// redelivery starting a second one.
		if p.RuleName == "" || p.MessageID == "" || p.DedupeKey == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if entityID != "" && entityID != p.MessageID {
			return fmt.Errorf("events: %s entityId does not match payload messageId", t)
		}
	case TypePagingTestCallRequested:
		var p PagingTestCallRequestedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// The result is written back against userId, and the call goes to
		// phone; neither is optional. The envelope is keyed by the same user.
		if p.UserID == "" || p.Phone == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if entityID != "" && entityID != p.UserID {
			return fmt.Errorf("events: %s entityId does not match payload userId", t)
		}
		if !e164Pattern.MatchString(p.Phone) {
			return fmt.Errorf("events: %s phone is not a valid E.164 phone number", t)
		}
	case TypePagingStopRequested:
		var p PagingStopRequestedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		switch p.TargetType {
		case StopTargetCase, StopTargetIncident, StopTargetGitIssue, StopTargetMailAlert:
		default:
			return fmt.Errorf("events: %s targetType %q is not known", t, p.TargetType)
		}
		if p.TargetID == "" || p.Reason == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if entityID != p.TargetID {
			return fmt.Errorf("events: %s entityId does not match payload targetId", t)
		}
		// A mail-alert stop ends the ladders started before this time.
		if _, err := time.Parse(time.RFC3339, p.RequestedAt); err != nil {
			return fmt.Errorf("events: %s requestedAt is not RFC3339", t)
		}
	case TypeIncidentCommentAdded:
		var p IncidentCommentAddedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// entityID is the incident id, and the only thing that ties this
		// comment to the ladder it might stop — the engine looks the ladder
		// up by it. An event without one cannot cancel anything, and being
		// accepted would see it quietly marked handled. CommentID is required
		// for the execution summary, which records which comment stopped the
		// ladder.
		if entityID == "" || p.CommentID == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		// IsPublic is deliberately not validated: false is a legitimate value
		// (a work note), not an absent one.
		return nil

	case TypeIncidentPriorityElevated:
		var p IncidentPriorityElevatedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// Same reasoning as incident.created for entityID; both priorities are
		// required because the elevation itself is the event.
		//
		// Title is deliberately NOT required, unlike incident.created's. It is
		// display-only (the escalation voice message is built from priority,
		// account, case id and team), it originates in a nilable ServiceNow
		// field, and a failure here is not free: an invalid payload is
		// retried, dead-lettered, retried again and dropped. Rejecting a
		// genuine escalation trigger because the subject was empty is the
		// wrong trade.
		if entityID == "" || p.OldPriority == "" || p.NewPriority == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
	case TypeSLATierReached:
		var p SLATierReachedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.CaseID == "" || p.ClockType == "" || !validSLATier[p.Tier] {
			return fmt.Errorf("events: missing or invalid required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeSLARecalculationRequested:
		var p SLARecalculationRequestedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.RequestedByEmail == "" || p.RequestedAt == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
	case TypeCRPlanDateNotice:
		var p CRPlanDateNoticePayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.ChangeRequestID == "" || p.Number == "" || p.Subject == "" || p.Kind == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.ChangeRequestID != entityID {
			return fmt.Errorf("events: payload changeRequestId %q does not match entityId %q", p.ChangeRequestID, entityID)
		}
		// Kind and Audience are not independent: the kind decides who the
		// notice is addressed to, and the audience decides the portal link
		// and whether recipients go in To or BCC. A mismatched pair sends
		// customer wording to an internal group, or puts an internal
		// audience's addresses where a customer can read them.
		switch {
		case p.Kind == "customer_proposed" && p.Audience == "internal":
		case p.Kind == "accepted" && p.Audience == "customer":
		case p.Kind == "rejected" && p.Audience == "customer":
		default:
			return fmt.Errorf("events: %s has kind %q that does not go with audience %q", t, p.Kind, p.Audience)
		}
		if !validRecipients(p.Recipients) {
			return fmt.Errorf("events: invalid recipients for %s", t)
		}
	case TypeOutageNotificationDue, TypeOutageCommunicationDue:
		var p OutageNoticePayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.OutageID == "" || p.Number == "" || p.Subject == "" || p.Body == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.OutageID != entityID {
			return fmt.Errorf("events: payload outageId %q does not match entityId %q", p.OutageID, entityID)
		}
		if !validOutageKind[t][p.Kind] {
			return fmt.Errorf("events: %s has unknown kind %q", t, p.Kind)
		}
		if !validRecipients(p.Recipients) {
			return fmt.Errorf("events: invalid recipients for %s", t)
		}
	case TypeCloudStatusSnapshot:
		return validateCloudStatusSnapshot(raw, entityID)
	case TypeOutageStatusPageDue:
		var p OutageStatusPageDuePayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.WebhookID == "" || p.ClaimToken == "" || p.OutageID == "" || p.Cloud == "" || p.Timestamp == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if !validStatusPageCloud(p.Cloud) {
			return fmt.Errorf("events: %s has a malformed cloud slug %q", t, p.Cloud)
		}
		if _, err := time.Parse(statusPageTimestampLayout, p.Timestamp); err != nil {
			return fmt.Errorf("events: %s timestamp %q is not ISO-8601 UTC with milliseconds", t, p.Timestamp)
		}
		if p.OutageID != entityID {
			return fmt.Errorf("events: payload outageId %q does not match entityId %q", p.OutageID, entityID)
		}
		if !validStatusPageEvent[p.Event] {
			return fmt.Errorf("events: %s has unknown event %q", t, p.Event)
		}
	case TypeCaseEscalated:
		var p CaseEscalatedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.CaseID == "" || p.CaseNumber == "" || p.EscalationID == "" || p.ActorEmail == "" || p.EscalatedOn == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
		if p.CurrentLevel < 1 || p.CurrentLevel > 5 || p.PreviousLevel < 0 || p.PreviousLevel >= p.CurrentLevel {
			return fmt.Errorf("events: %s levels EL%d -> EL%d are not an escalation", t, p.PreviousLevel, p.CurrentLevel)
		}
		if !validRecipients(p.Recipients) {
			return fmt.Errorf("events: invalid recipients for %s", t)
		}
	case TypeCRApprovalRequested:
		var p CRApprovalRequestedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// Subject and recipients are what makes this sendable at all: the
		// flow builds the subject (reproducing ServiceNow's per-branch
		// wording) and resolves the audience, and a notice missing either is
		// one this service cannot repair by retrying.
		if p.ChangeRequestID == "" || p.Number == "" || p.State == "" || p.Subject == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.ChangeRequestID != entityID {
			return fmt.Errorf("events: payload changeRequestId %q does not match entityId %q", p.ChangeRequestID, entityID)
		}
		if p.Audience != "internal" && p.Audience != "customer" {
			return fmt.Errorf("events: %s has unknown audience %q", t, p.Audience)
		}
		if !validRecipients(p.Recipients) {
			return fmt.Errorf("events: invalid recipients for %s", t)
		}
	case TypeProjectContactInvited:
		var p ProjectContactInvitedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// Only the two values no step can proceed without are required:
		// MembershipSfID keys every onboarding-step write, and Email is
		// both the Asgardeo userName and the invitation's recipient.
		// GivenName/FamilyName are optional (Salesforce doesn't require a
		// first name; dispatch falls back to the email's local part), and
		// ProjectName/ProjectKey/Roles/Type are display-only, and
		// IsResend is a marker dispatch acts on, valid either way —
		// an absent one is simply a first invitation.
		if p.MembershipSfID == "" || !emailPattern.MatchString(p.Email) {
			return fmt.Errorf("events: missing or invalid required field for %s", t)
		}
		if p.MembershipSfID != entityID {
			return fmt.Errorf("events: payload membershipSfId %q does not match entityId %q", p.MembershipSfID, entityID)
		}
		if p.EventModifiedOn != "" {
			if _, err := time.Parse(time.RFC3339Nano, p.EventModifiedOn); err != nil {
				return fmt.Errorf("events: eventModifiedOn %q is not RFC 3339: %w", p.EventModifiedOn, err)
			}
		}
	case TypeProjectContactRegistered:
		var p ProjectContactRegisteredPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.MembershipSfID == "" || !emailPattern.MatchString(p.Email) {
			return fmt.Errorf("events: missing or invalid required field for %s", t)
		}
		if p.MembershipSfID != entityID {
			return fmt.Errorf("events: payload membershipSfId %q does not match entityId %q", p.MembershipSfID, entityID)
		}
		if p.EventModifiedOn != "" {
			if _, err := time.Parse(time.RFC3339Nano, p.EventModifiedOn); err != nil {
				return fmt.Errorf("events: eventModifiedOn %q is not RFC 3339: %w", p.EventModifiedOn, err)
			}
		}
	case TypeProjectReactivated:
		var p ProjectReactivatedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.ProjectID == "" || strings.TrimSpace(p.ProjectName) == "" {
			return fmt.Errorf("events: missing or invalid required field for %s", t)
		}
		if p.ProjectID != entityID {
			return fmt.Errorf("events: payload projectId %q does not match entityId %q", p.ProjectID, entityID)
		}
		// Recipients are not checked here: one malformed address (the
		// technical owner is free text upstream) must not dead-letter the
		// email for everyone else. handleProjectReactivated drops it.
		for _, reason := range p.Reasons {
			if reason != ProjectReactivatedReasonRenewal && reason != ProjectReactivatedReasonInvoicePaid {
				return fmt.Errorf("events: unknown reason %q for %s", reason, t)
			}
		}
		if _, err := time.Parse(time.RFC3339Nano, p.ReactivatedOn); err != nil {
			return fmt.Errorf("events: reactivatedOn %q is not RFC 3339: %w", p.ReactivatedOn, err)
		}
	case TypeApprovalRequested:
		var p ApprovalRequestedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.ApprovalID == "" || p.EntityType == "" || strings.TrimSpace(p.Title) == "" {
			return fmt.Errorf("events: missing or invalid required field for %s", t)
		}
		if p.ApprovalID != entityID {
			return fmt.Errorf("events: payload approvalId %q does not match entityId %q", p.ApprovalID, entityID)
		}
		// Recipients are not checked here: one malformed approver address must
		// not dead-letter the notice for the others. The handler drops it.
		if _, err := time.Parse(time.RFC3339Nano, p.RequestedOn); err != nil {
			return fmt.Errorf("events: requestedOn %q is not RFC 3339: %w", p.RequestedOn, err)
		}
	case TypeApprovalDecided:
		var p ApprovalDecidedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.ApprovalID == "" || p.EntityType == "" || strings.TrimSpace(p.Title) == "" {
			return fmt.Errorf("events: missing or invalid required field for %s", t)
		}
		if p.Decision != ApprovalDecisionApproved && p.Decision != ApprovalDecisionRejected {
			return fmt.Errorf("events: unknown decision %q for %s", p.Decision, t)
		}
		if p.ApprovalID != entityID {
			return fmt.Errorf("events: payload approvalId %q does not match entityId %q", p.ApprovalID, entityID)
		}
		if _, err := time.Parse(time.RFC3339Nano, p.DecidedOn); err != nil {
			return fmt.Errorf("events: decidedOn %q is not RFC 3339: %w", p.DecidedOn, err)
		}
	case TypeSRCreated:
		var p SRCreatedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// SRETeamName is deliberately NOT required on any sr.* type: an SR
		// whose account has no SRE team is a valid event with no Chat space
		// to go to, which dispatch skips -- rejecting it would retry and
		// dead-letter something no retry can fix. Subject is not required
		// either, for the same reason: an SR raised from the customer
		// portal's catalog form has none (the form sends only the catalog
		// variables), and ServiceNow's own card shows "—" for an empty
		// short description rather than dropping the card.
		if p.CaseID == "" || p.Number == "" || p.CreatedOn == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeSRAcknowledged:
		var p SRAcknowledgedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		if p.CaseID == "" || p.Number == "" || p.CommentID == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	case TypeSRCommentAdded:
		var p SRCommentAddedPayload
		if err := decodeStrict(raw, &p); err != nil {
			return err
		}
		// Tags may be empty (most SRs have none); Content and AuthorName are
		// display-only.
		if p.CaseID == "" || p.Number == "" || p.CommentID == "" || p.AuthorEmail == "" || p.CreatedOn == "" {
			return fmt.Errorf("events: missing required field for %s", t)
		}
		if p.CommentType != SRCommentTypeComment && p.CommentType != SRCommentTypeWorkNote {
			return fmt.Errorf("events: %s has unknown commentType %q", t, p.CommentType)
		}
		if p.CaseID != entityID {
			return fmt.Errorf("events: payload caseId %q does not match entityId %q", p.CaseID, entityID)
		}
	default:
		return fmt.Errorf("events: unknown event type %q", t)
	}
	return nil
}

// decodeStrict unmarshals raw into v, rejecting any field not present in v's
// struct definition, or any trailing value after the first — raw is always
// exactly one JSON value in today's only call path (env.Payload, extracted
// by the outer Unmarshal in dispatch.Dispatcher.Handle, which already
// rejects trailing garbage on the envelope itself), but this stays defensive
// against a future caller passing something less strictly bounded.
func decodeStrict(raw json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("events: unexpected trailing data after payload")
	}
	return nil
}

// validOutageKind is which kinds each outage email can carry: the internal
// notification has an Update arm between declaration and resolution, the
// outage communication does not.
var validOutageKind = map[Type]map[string]bool{
	TypeOutageNotificationDue:  {"DECLARED": true, "UPDATE": true, "RESOLVED": true},
	TypeOutageCommunicationDue: {"DECLARED": true, "RESOLVED": true},
}
