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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// The reason lines of the "Back to Open state" email, worded as the legacy
// email it replaces.
const (
	reactivatedRenewalLine = "The following project has been reopened following the successful renewal of the project subscription."
	reactivatedInvoiceLine = "The following project has been reopened following the payment of the due invoice."
	reactivatedBothLine    = "The following project has been reopened following the successful renewal of the project subscription and the payment of the due invoice."
	reactivatedOtherLine   = "The following project has been reopened."
)

// acpDefaultInternalDomain is where the "Back to Open state" email may go
// when no domain was configured.
const acpDefaultInternalDomain = "@wso2.com"

// handleProjectReactivated sends the "Back to Open state" email when
// entity-service's ACP reopen check has set a suspended project back to Open.
// To are the payload's recipients (account owner, renewal account manager,
// technical owner) that are well-formed internal addresses; CC is
// ACP_REACTIVATION_CC. With no such recipient the CC lists get the email in
// To, so somebody hears the project reopened.
//
// Duplicates: entity-service publishes at least once, so the same notice
// can arrive again (a redelivery after a restart or a rebalance, before the
// offset was committed). The ledger (Redis) owns this event's duplicate
// check; Handle's record-level claim is not taken for it (ownsItsDedup). The
// notice is reserved before the send and marked sent after it, keyed by
// project and reactivatedOn: a notice already sent is skipped, and one
// reserved by another attempt is waited for (reserveReactivation), so a
// redelivery after a crash mid-send still sends it. Within one process the
// claim also holds off a concurrent delivery of the same record, which
// returns nil (the winner owns the send). Without a ledger only the claim
// guards, so a redelivery after a restart can send the email again.
//
// Redis failing: the email is sent anyway, with a WARN (fail open, as
// Handle's record-level claim does). Failing closed would drop it for good
// once the consumer's and the dead-letter topic's retries ran out, and
// nothing would trigger it again, the project being Open already; the cost
// of failing open is at most one duplicate after a Redis outage.
//
// Debug mode (EMAIL_DEBUG_MODE): the email goes to the debug recipients and
// the ledger is not used, so a test send is never recorded as the real one
// (a debug deployment sharing Redis with a real one would otherwise make the
// real one skip the notice).
func (d *Dispatcher) handleProjectReactivated(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.ProjectReactivatedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode project.reactivated payload: %w", err)
	}
	logAttrs := []any{"projectId", p.ProjectID, "projectKey", p.ProjectKey}
	to := d.reactivationRecipients(ctx, p.Recipients, logAttrs)
	cc := withoutAddresses(d.acpReactivationCC, to)
	if len(to) == 0 {
		if len(cc) == 0 {
			slog.WarnContext(ctx, "dispatch: project.reactivated has no internal recipient and no CC list, no email sent", logAttrs...)
			return nil
		}
		slog.WarnContext(ctx, "dispatch: project.reactivated has no internal recipient, sending the back-to-open email to the CC lists", logAttrs...)
		to, cc = cc, nil
	}
	if !d.emailSendingEnabled {
		slog.InfoContext(ctx, "dispatch: email sending disabled, skipping the back-to-open email", logAttrs...)
		return nil
	}
	var intendedFor string
	if d.emailDebugMode {
		if len(d.emailDebugRecipients) == 0 {
			slog.WarnContext(ctx, "dispatch: email debug mode on with no debug recipients, skipping the back-to-open email", logAttrs...)
			return nil
		}
		intendedFor = strings.Join(append(append([]string{}, to...), cc...), ", ")
		to, cc = d.emailDebugRecipients, nil
	}

	key := recordBaseKey(record) + "/project-reactivated"
	if !d.claim(key) {
		// A concurrent delivery of the same record owns the send; returning
		// an error here would retry it after the winner released the claim.
		slog.InfoContext(ctx, "dispatch: back-to-open email already in progress for this record", logAttrs...)
		return nil
	}
	defer d.forget(key)

	ledgerKey := p.ProjectID + "/" + p.ReactivatedOn
	ledger := d.acpReactivationLedger
	if d.emailDebugMode {
		ledger = nil
	}
	var token string
	if ledger != nil {
		var sent bool
		var err error
		token, sent, err = d.reserveReactivation(ctx, ledger, ledgerKey)
		switch {
		case err != nil && ctx.Err() != nil:
			return fmt.Errorf("dispatch: reserve back-to-open email for project %s: %w", p.ProjectID, err)
		case err != nil:
			slog.WarnContext(ctx, "dispatch: back-to-open email ledger unavailable, sending without the duplicate check",
				append(logAttrs, "err", err)...)
			ledger = nil
		case sent:
			slog.InfoContext(ctx, "dispatch: back-to-open email already sent, not sending it again", logAttrs...)
			return nil
		case token == "":
			return fmt.Errorf("dispatch: back-to-open email for project %s is still being sent by another attempt", p.ProjectID)
		}
	}

	body := notifications.RenderProjectReactivatedEmail(notifications.ProjectReactivatedEmailData{
		GreetingName: greetingFirstName(p.AccountOwnerName),
		ReasonLine:   reactivatedReasonLine(p.Reasons),
		ProjectName:  p.ProjectName,
		ProjectKey:   p.ProjectKey,
		ProjectLink:  d.links.ProjectLink(p.ProjectID),
		AccountOwner: firstNonBlank(p.AccountOwnerName, p.AccountOwnerEmail),
		StartDate:    p.StartDate,
		EndDate:      p.EndDate,
		IntendedFor:  intendedFor,
	})
	subject := "Back to Open state : " + p.ProjectName
	// Bounded so the send ends well inside its reservation (see
	// reactivationSendTimeout): a delivery waiting on the reservation must
	// never see it expire while this attempt is still sending. Known and
	// accepted: if the email API takes the message but answers after the
	// deadline, this attempt counts it failed, releases the reservation, and
	// the retry sends the email a second time. The API (POST /send-email)
	// has no idempotency key to prevent that.
	sendCtx, cancel := context.WithTimeout(ctx, reactivationSendTimeout)
	err := d.email.SendEmail(sendCtx, to, cc, nil, nil, subject, body, nil)
	cancel()
	if err != nil {
		if ledger != nil {
			if relErr := ledger.Release(context.WithoutCancel(ctx), ledgerKey, token); relErr != nil {
				slog.WarnContext(ctx, "dispatch: release back-to-open reservation failed; it expires on its own", append(logAttrs, "err", relErr)...)
			}
		}
		return fmt.Errorf("dispatch: send back-to-open email for project %s: %w", p.ProjectID, err)
	}
	if ledger != nil {
		// Not cancellable: a shutdown that lost this write would let the
		// redelivery after the restart send the email again.
		if err := ledger.MarkSent(context.WithoutCancel(ctx), ledgerKey); err != nil {
			slog.ErrorContext(ctx, "dispatch: back-to-open email sent but not recorded as sent; a redelivery may send it again",
				append(logAttrs, "err", err)...)
		}
	}
	slog.InfoContext(ctx, "dispatch: back-to-open email sent", append(logAttrs, "to", len(to), "cc", len(cc))...)
	return nil
}

// reserveReactivation is ReactivationLedger.Reserve, waiting while another
// attempt holds the reservation: until it is released (a token), marked sent
// (sent), or acpReactivationWaitFor has passed (neither, so the record is
// retried). An attempt that crashed after Reserve leaves a reservation
// only its expiry clears, and failing at once would spend the consumer's and
// the dead-letter topic's retries, seconds in all, before it does: the
// record would be dropped and the email never sent. The wait holds the
// partition, at most about reactivationSendingTTL, and only after a crash or
// while another replica is sending the same notice.
func (d *Dispatcher) reserveReactivation(ctx context.Context, ledger ReactivationLedger, key string) (token string, sent bool, err error) {
	deadline := time.Now().Add(d.acpReactivationWaitFor)
	for {
		token, sent, err = ledger.Reserve(ctx, key)
		if err != nil || token != "" || sent || !time.Now().Before(deadline) {
			return token, sent, err
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(d.acpReactivationPoll):
		}
	}
}

// reactivationRecipients keeps the payload's recipients that are well-formed
// addresses in one of the internal domains, each once. A dropped one is
// counted in a WARN, never logged by address.
func (d *Dispatcher) reactivationRecipients(ctx context.Context, recipients []string, logAttrs []any) []string {
	return d.internalRecipients(ctx, "project.reactivated", recipients, logAttrs)
}

// internalRecipients is reactivationRecipients for any event type: the
// well-formed addresses in an internal domain, each once.
func (d *Dispatcher) internalRecipients(ctx context.Context, eventType string, recipients []string, logAttrs []any) []string {
	return d.internalRecipientsIn(ctx, eventType, recipients, internalDomainSuffixes(d.acpInternalDomains), logAttrs)
}

// internalRecipientsIn is internalRecipients against an explicit domain list.
func (d *Dispatcher) internalRecipientsIn(ctx context.Context, eventType string, recipients, domains []string, logAttrs []any) []string {
	var out []string
	invalid, external := 0, 0
	seen := map[string]bool{}
	for _, r := range recipients {
		a := strings.TrimSpace(r)
		switch {
		case !events.LooksLikeEmail(a):
			invalid++
		case !hasAnySuffix(strings.ToLower(a), domains):
			external++
		case !seen[strings.ToLower(a)]:
			seen[strings.ToLower(a)] = true
			out = append(out, a)
		}
	}
	if invalid > 0 || external > 0 {
		slog.WarnContext(ctx, "dispatch: "+eventType+" recipients dropped",
			append(logAttrs, "invalid", invalid, "notInternal", external, "kept", len(out))...)
	}
	return out
}

// internalDomainSuffixes are the address suffixes an internal address must
// end with: each configured domain trimmed, lower-cased and starting with "@"
// (added when missing), so "wso2.com" cannot admit "user@notwso2.com".
// acpDefaultInternalDomain alone when none is configured.
func internalDomainSuffixes(configured []string) []string {
	var out []string
	for _, c := range configured {
		domain := strings.ToLower(strings.TrimSpace(c))
		if domain == "" {
			continue
		}
		if !strings.HasPrefix(domain, "@") {
			domain = "@" + domain
		}
		out = append(out, domain)
	}
	if len(out) == 0 {
		return []string{acpDefaultInternalDomain}
	}
	return out
}

// hasAnySuffix reports whether s ends with one of suffixes.
func hasAnySuffix(s string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

// reactivatedReasonLine picks the sentence for why the project reopened.
func reactivatedReasonLine(reasons []string) string {
	var renewal, paid bool
	for _, r := range reasons {
		switch r {
		case events.ProjectReactivatedReasonRenewal:
			renewal = true
		case events.ProjectReactivatedReasonInvoicePaid:
			paid = true
		}
	}
	switch {
	case renewal && paid:
		return reactivatedBothLine
	case renewal:
		return reactivatedRenewalLine
	case paid:
		return reactivatedInvoiceLine
	}
	return reactivatedOtherLine
}

// greetingFirstName is the first word of the account owner's name, as the
// legacy email greets ("Dear Alex,"); "Team" when there is no name.
func greetingFirstName(name string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return "Team"
}

// firstNonBlank returns the first value that is not blank, trimmed.
func firstNonBlank(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// withoutAddresses returns list without the addresses already in exclude
// (compared ignoring case), so nobody gets the email twice.
func withoutAddresses(list, exclude []string) []string {
	seen := make(map[string]bool, len(exclude))
	for _, e := range exclude {
		seen[strings.ToLower(strings.TrimSpace(e))] = true
	}
	var out []string
	for _, a := range list {
		k := strings.ToLower(strings.TrimSpace(a))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, strings.TrimSpace(a))
	}
	return out
}
