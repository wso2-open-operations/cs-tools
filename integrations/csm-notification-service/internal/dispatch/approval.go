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
	case "announcement_update":
		return "Announcement Update"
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
		Requester: firstNonBlank(p.RequestedByName, p.RequestedBy),
		Creator:   strings.TrimSpace(p.CreatedBy),
		Link:      d.links.ApprovalLink(p.ApprovalID),
		Audience:  strings.TrimSpace(p.Audience),
	}
	for _, project := range p.Projects {
		data.Projects = append(data.Projects, notifications.ApprovalProjectLink{Key: project.Key, URL: d.links.ProjectLink(project.ID)})
	}
	data.ProjectsMore = p.ProjectsMore
	if strings.EqualFold(strings.TrimSpace(p.EntityType), "announcement_update") {
		data.UpdateText = strings.TrimSpace(p.Summary)
	}
	data.Message = p.Message
	data.GreetingNames = approvalGreetingNames(p.Recipients, p.RecipientNames)
	// An announcement links to its sample (the dry-run case); a banner to the
	// start page of each portal it shows on, where the approver can see it.
	// The customer portal's link is the one that shows it as a customer will
	// see it; without the sample's project it falls back to the CSM portal's.
	if id := strings.TrimSpace(p.SampleCaseID); id != "" {
		if project := strings.TrimSpace(p.SampleProjectID); project != "" {
			data.SampleLink = d.links.CustomerLink(project, id)
		} else {
			data.SampleLink = d.links.CSMLink(id)
		}
	}
	if p.VisibleInCustomerPortal {
		data.PortalLinks = append(data.PortalLinks, notifications.ApprovalPortalLink{Label: "Customer portal", URL: d.links.PortalHomeLink("customer")})
	}
	if p.VisibleInCsmPortal {
		data.PortalLinks = append(data.PortalLinks, notifications.ApprovalPortalLink{Label: "CSM portal", URL: d.links.PortalHomeLink("csm")})
	}
	return d.sendApprovalEmail(ctx, "approval.requested", p.ApprovalID, p.EntityType, p.Recipients, p.CCRecipients, p.CreatedBy,
		approvalSubject(p.EntityType, p.Title), data, notifications.RenderApprovalRequestedEmail)
}

// handleApprovalDecided emails the requester the outcome and the approver's
// note.
func (d *Dispatcher) handleApprovalDecided(ctx context.Context, raw json.RawMessage) error {
	var p events.ApprovalDecidedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode approval.decided payload: %w", err)
	}
	return d.sendApprovalEmail(ctx, "approval.decided", p.ApprovalID, p.EntityType, p.Recipients, p.CCRecipients, p.CreatedBy,
		approvalSubject(p.EntityType, p.Title),
		notifications.ApprovalEmailData{
			TypeLabel: approvalTypeLabel(p.EntityType),
			Creator:   strings.TrimSpace(p.CreatedBy),
			Title:     p.Title,
			Note:      p.Note,
			Decision:  p.Decision,
			DecidedBy: firstNonBlank(p.DecidedByName, p.DecidedBy),
			Link:      d.links.ApprovalLink(p.ApprovalID),
		}, notifications.RenderApprovalDecidedEmail)
}

// approvalSubject is the subject of every email about one request, the ask and
// the decision alike: the email service sets no threading headers, so mail
// clients group a conversation by an identical subject. The outcome is in the
// email's headline, not here.
func approvalSubject(entityType, title string) string {
	return approvalSubjectPrefix + approvalTypeLabel(entityType) + " Approval: " + title
}

// approvalSubjectPrefix marks an approval email as coming from the CSM portal.
const approvalSubjectPrefix = "[CSM] "

// sendApprovalEmail is the shared send: internal recipients only, honouring
// EMAIL_SENDING_ENABLED and EMAIL_DEBUG_MODE. Nothing but the approval id and
// counts is logged.
func (d *Dispatcher) sendApprovalEmail(ctx context.Context, eventType, approvalID, entityType string, recipients, ccRecipients []string, createdBy, subject string, data notifications.ApprovalEmailData, render func(notifications.ApprovalEmailData) string) error {
	logAttrs := []any{"approvalId", approvalID, "entityType", entityType}
	domains := approvalDomainSuffixes(d.acpInternalDomains)
	to := d.internalRecipientsIn(ctx, eventType, recipients, domains, logAttrs)
	// The creator is copied, once, when they are internal and not already a
	// recipient. Never in debug mode, which exists so nothing reaches a real
	// mailbox.
	var cc []string
	if !d.emailDebugMode {
		// The people the requester added are Cc. With no approver to address, they
		// become the To list instead: an email needs someone in To.
		cc = d.internalRecipientsIn(ctx, eventType, ccRecipients, domains, logAttrs)
		if len(to) == 0 {
			to, cc = cc, nil
		}
		kept := cc[:0:0]
		for _, c := range cc {
			if !containsFold(to, c) {
				kept = append(kept, c)
			}
		}
		cc = kept
		if c := strings.TrimSpace(createdBy); c != "" {
			if kept := d.internalRecipientsIn(ctx, eventType, []string{c}, domains, logAttrs); len(kept) == 1 && !containsFold(to, kept[0]) && !containsFold(cc, kept[0]) {
				cc = append(cc, kept[0])
			}
		}
	}
	// In debug mode an approval request nobody was resolved for still goes to
	// the debug recipients, who stand in as the approvers, so the flow can be
	// tried end to end without a populated approver role.
	standInForApprovers := len(to) == 0 && eventType == string(events.TypeApprovalRequested) && d.emailDebugMode && len(d.emailDebugRecipients) > 0
	if len(to) == 0 && !standInForApprovers {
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
		if standInForApprovers {
			data.IntendedFor = "the approvers (none were resolved)"
		}
		to = d.emailDebugRecipients
	}
	if err := d.email.SendEmail(ctx, to, cc, nil, nil, subject, render(data), nil); err != nil {
		return fmt.Errorf("dispatch: send %s email for %s: %w", eventType, approvalID, err)
	}
	slog.InfoContext(ctx, "dispatch: "+eventType+" email sent", append(logAttrs, "recipients", len(to))...)
	return nil
}

// approvalDomainSuffixes are the address suffixes an approval email may go to:
// the configured internal domains plus the two company domains, so a person
// typed in as a recipient is accepted even when the lookup did not list them.
func approvalDomainSuffixes(configured []string) []string {
	out := internalDomainSuffixes(configured)
	for _, extra := range []string{"@wso2.com", "@choreolabs.com"} {
		if !hasAnySuffix(extra, out) && !containsFold(out, extra) {
			out = append(out, extra)
		}
	}
	return out
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// approvalGreetingNames is the first name of each approver in the To list, in
// order. The map is keyed by lower-cased address; an approver with no name in it
// gives "", which makes the greeting general.
func approvalGreetingNames(recipients []string, names map[string]string) []string {
	out := make([]string, 0, len(recipients))
	for _, r := range recipients {
		out = append(out, strings.TrimSpace(names[strings.ToLower(strings.TrimSpace(r))]))
	}
	return out
}
