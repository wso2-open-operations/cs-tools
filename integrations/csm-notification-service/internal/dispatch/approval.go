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

package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// approvalTypeLabel is what an approval request's entity type is called in an
// email. An unknown type is still a valid notice and reads "Request".
func approvalTypeLabel(entityType string) string {
	switch strings.ToLower(strings.TrimSpace(entityType)) {
	case "banner":
		return "Banner"
	case "announcement":
		return "Announcement"
	}
	return "Request"
}

// handleApprovalRequested emails the approvers that something is waiting for
// their decision. Recipients are the payload's, kept when well-formed and in an
// internal domain (ACP_INTERNAL_EMAIL_DOMAINS, default @wso2.com). With none
// left nothing is sent and the event is acknowledged: no retry can add an
// approver, and the request stays visible on the portal's Approvals page.
func (d *Dispatcher) handleApprovalRequested(ctx context.Context, raw json.RawMessage) error {
	var p events.ApprovalRequestedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode approval.requested payload: %w", err)
	}
	data := notifications.ApprovalEmailData{
		TypeLabel: approvalTypeLabel(p.EntityType),
		Title:     p.Title,
		Summary:   p.Summary,
		Requester: firstNonBlank(p.RequestedByName, p.RequestedBy),
		Link:      d.links.ApprovalLink(p.ApprovalID),
	}
	// An announcement links to its sample (the dry-run case); a banner to the
	// start page of each portal it shows on, where the approver can see it.
	if id := strings.TrimSpace(p.SampleCaseID); id != "" {
		data.SampleLink = d.links.CSMLink(id)
	}
	if p.VisibleInCustomerPortal {
		data.PortalLinks = append(data.PortalLinks, notifications.ApprovalPortalLink{Label: "Customer portal", URL: d.links.PortalHomeLink("customer")})
	}
	if p.VisibleInCsmPortal {
		data.PortalLinks = append(data.PortalLinks, notifications.ApprovalPortalLink{Label: "CSM portal", URL: d.links.PortalHomeLink("csm")})
	}
	return d.sendApprovalEmail(ctx, "approval.requested", p.ApprovalID, p.EntityType, p.Recipients,
		"Approval requested: "+p.Title, data, notifications.RenderApprovalRequestedEmail)
}

// handleApprovalDecided emails the requester the outcome and the approver's
// note.
func (d *Dispatcher) handleApprovalDecided(ctx context.Context, raw json.RawMessage) error {
	var p events.ApprovalDecidedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode approval.decided payload: %w", err)
	}
	outcome := "Approved"
	if p.Decision == events.ApprovalDecisionRejected {
		outcome = "Rejected"
	}
	return d.sendApprovalEmail(ctx, "approval.decided", p.ApprovalID, p.EntityType, p.Recipients,
		outcome+": "+p.Title,
		notifications.ApprovalEmailData{
			TypeLabel: approvalTypeLabel(p.EntityType),
			Title:     p.Title,
			Note:      p.Note,
			Decision:  p.Decision,
			DecidedBy: firstNonBlank(p.DecidedByName, p.DecidedBy),
			Link:      d.links.ApprovalLink(p.ApprovalID),
		}, notifications.RenderApprovalDecidedEmail)
}

// sendApprovalEmail is the shared send: internal recipients only, honouring
// EMAIL_SENDING_ENABLED and EMAIL_DEBUG_MODE. Nothing but the approval id and
// counts is logged.
func (d *Dispatcher) sendApprovalEmail(ctx context.Context, eventType, approvalID, entityType string, recipients []string, subject string, data notifications.ApprovalEmailData, render func(notifications.ApprovalEmailData) string) error {
	logAttrs := []any{"approvalId", approvalID, "entityType", entityType}
	to := d.internalRecipients(ctx, eventType, recipients, logAttrs)
	if len(to) == 0 {
		slog.WarnContext(ctx, "dispatch: "+eventType+" has no internal recipient, no email sent", logAttrs...)
		return nil
	}
	if !d.emailSendingEnabled {
		slog.InfoContext(ctx, "dispatch: email sending disabled, skipping the "+eventType+" email", logAttrs...)
		return nil
	}
	if d.emailDebugMode {
		if len(d.emailDebugRecipients) == 0 {
			slog.WarnContext(ctx, "dispatch: email debug mode on with no debug recipients, skipping the "+eventType+" email", logAttrs...)
			return nil
		}
		data.IntendedFor = strings.Join(to, ", ")
		to = d.emailDebugRecipients
	}
	if err := d.email.SendEmail(ctx, to, nil, nil, nil, subject, render(data), nil); err != nil {
		return fmt.Errorf("dispatch: send %s email for %s: %w", eventType, approvalID, err)
	}
	slog.InfoContext(ctx, "dispatch: "+eventType+" email sent", append(logAttrs, "recipients", len(to))...)
	return nil
}
