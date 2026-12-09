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

package paging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// manualStopPrefix starts every cancel reason of a chain stopped by hand
// (paging.stop_requested): "Stopped manually by <name>: <reason>". The card
// and the summary note show the whole reason; logs show only the prefix,
// since the reason is free text.
const manualStopPrefix = "Stopped manually"

// manualStopReasonMax bounds the typed reason shown on the card and note.
const manualStopReasonMax = 300

// ManualStopReason is the cancel reason a manual stop records.
func manualStopReason(p events.PagingStopRequestedPayload) cancelReason {
	by := strings.TrimSpace(p.RequestedBy)
	if by == "" || strings.Contains(by, "@") {
		by = "someone"
	}
	return cancelReason(fmt.Sprintf("%s by %s: %s", manualStopPrefix, oneLine(by, 80), oneLine(p.Reason, manualStopReasonMax)))
}

// oneLine drops control characters and cuts s at max runes.
func oneLine(s string, max int) string {
	s = strings.Join(strings.FieldsFunc(s, unicode.IsControl), " ")
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "..."
	}
	return s
}

// isManualStop reports whether reason is a manual stop's.
func isManualStop(reason cancelReason) bool {
	return strings.HasPrefix(string(reason), manualStopPrefix)
}

// loggedReason is a cancel reason as the logs carry it: a manual stop's
// free text is left out.
func loggedReason(reason cancelReason) string {
	if isManualStop(reason) {
		return manualStopPrefix
	}
	return string(reason)
}

// handleStopRequest stops what this ladder runs for a paging.stop_requested
// target: the case's or the incident's chain, and for an incident on the SRE
// engine its SME pages raised up to the stop. Only what is running stops; a
// later event starts a new chain as usual. A chain of the other kind under the
// same id (a case id sent as an incident, say) is left running. Git issue and
// alert-email stops are the dispatcher's (smegitissue, mailpaging).
func (e *Engine) handleStopRequest(ctx context.Context, p events.PagingStopRequestedPayload) error {
	wantCase := p.TargetType == events.StopTargetCase
	if !wantCase && p.TargetType != events.StopTargetIncident {
		return nil
	}
	id := p.TargetID
	reason := manualStopReason(p)
	requestedAt, atErr := time.Parse(time.RFC3339, p.RequestedAt)
	var errs []error
	st, found, err := e.store.Get(ctx, id)
	switch {
	case err != nil:
		return fmt.Errorf("escalation: load ladder for a manual stop of %s: %w", id, err)
	case !found:
		slog.InfoContext(ctx, "escalation: manual stop; no chain running on this ladder",
			"incidentId", id, "ladder", e.cfg.Kind, "target", p.TargetType)
	case st.Plan.Trigger.isCase() != wantCase:
		slog.WarnContext(ctx, "escalation: manual stop names the other kind of record; chain left running",
			"incidentId", id, "ladder", e.cfg.Kind, "target", p.TargetType)
	case atErr == nil && startedAfterStop(st.Plan.Trigger.At, requestedAt):
		// A late delivery (a retry, the dead-letter topic): the chain it was
		// asked for has ended, and this one started after the stop.
		slog.InfoContext(ctx, "escalation: manual stop is older than the running chain; chain left running",
			"incidentId", id, "ladder", e.cfg.Kind, "target", p.TargetType)
	default:
		slog.InfoContext(ctx, "escalation: chain stopped manually",
			"incidentId", id, "ladder", e.cfg.Kind, "target", p.TargetType, "reachedLevel", st.ReachedLevel())
		errs = append(errs, e.stopLadder(ctx, id, st, reason))
	}
	if !wantCase {
		at := requestedAt
		if atErr != nil {
			at = time.Now()
		}
		errs = append(errs, e.closeSMEPages(ctx, id, at, reason))
	}
	return errors.Join(errs...)
}

// startedAfterStop reports whether a chain started at started is newer than a
// stop asked for at requestedAt. A stop time in whole seconds (an older
// entity-service) covers a chain started within that second; one with a
// fraction of a second is compared exactly.
func startedAfterStop(started, requestedAt time.Time) bool {
	if requestedAt.Nanosecond() == 0 {
		started = started.Truncate(time.Second)
	}
	return started.After(requestedAt)
}
