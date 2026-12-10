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
	"time"
	"unicode"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// gitIssueStopper ends an SME Git issue's calls by hand; internal/smegitissue's
// Pager implements it. id is owner/repo#n; why is "by <name>: <reason>".
type gitIssueStopper interface {
	Stop(ctx context.Context, id, why string, at time.Time) error
}

// mailRuleStopper ends an alert-email rule's ladders started at or before at;
// internal/mailpaging's Engine implements it.
type mailRuleStopper interface {
	StopRule(ctx context.Context, rule string, at time.Time) (int, error)
}

// WithGitIssueStops routes paging.stop_requested for a git_issue target to
// the SME Git issue pager. Left unset, such a stop is logged and acknowledged
// (that flow is off here). Set before the consumers start.
func (d *Dispatcher) WithGitIssueStops(s gitIssueStopper) *Dispatcher {
	d.gitIssueStops = s
	return d
}

// WithMailRuleStops routes paging.stop_requested for a mail_alert target to
// the alert-email engine. Case and incident targets are the paging engines'
// own, which read the same topic. Set before the consumers start.
func (d *Dispatcher) WithMailRuleStops(s mailRuleStopper) *Dispatcher {
	d.mailStops = s
	return d
}

// handlePagingStop stops an SME Git issue's calls or an alert email's
// ladders by hand. Other targets are acknowledged: the paging engines act on
// them from their own consumer groups.
func (d *Dispatcher) handlePagingStop(ctx context.Context, raw json.RawMessage) error {
	var p events.PagingStopRequestedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode paging.stop_requested payload: %w", err)
	}
	// The stop covers what started at or before its cutoff; a stop time that
	// cannot be read (validation refuses one) falls back to now.
	at, ok := p.Cutoff()
	if !ok {
		at = time.Now()
	}
	switch p.TargetType {
	case events.StopTargetGitIssue:
		if d.gitIssueStops == nil {
			slog.InfoContext(ctx, "dispatch: SME Git issue calls are not configured here; stop ignored", "ladder", p.TargetID)
			return nil
		}
		return d.gitIssueStops.Stop(ctx, p.TargetID, stopWhy(p), at)
	case events.StopTargetMailAlert:
		if d.mailStops == nil {
			slog.InfoContext(ctx, "dispatch: alert-email calls are not configured here; stop ignored", "rule", p.TargetID)
			return nil
		}
		_, err := d.mailStops.StopRule(ctx, p.TargetID, at)
		return err
	}
	return nil
}

// stopWhy is "by <name>: <reason>", one line, never an email, the reason cut
// at 300 runes: it goes on a case note and a Chat card.
func stopWhy(p events.PagingStopRequestedPayload) string {
	line := func(s string, max int) string {
		s = strings.TrimSpace(strings.Join(strings.FieldsFunc(s, unicode.IsControl), " "))
		if r := []rune(s); len(r) > max {
			return string(r[:max]) + "..."
		}
		return s
	}
	by := line(p.RequestedBy, 80)
	if by == "" || strings.Contains(by, "@") {
		by = "someone"
	}
	return fmt.Sprintf("by %s: %s", by, line(p.Reason, 300))
}
