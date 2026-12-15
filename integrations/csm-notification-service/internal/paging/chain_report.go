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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// The portal's Call alerts tab shows a case's or an incident's call chain:
// which level it is at, who each level calls and how each call went. The
// chain lives only in this service's Redis, and this service has no inbound
// API, so every change to a chain is reported to entity-service as a full
// snapshot (PUT /call-alert-chains/{chainId}). Reporting is best effort and
// off the calling path: a report that cannot be sent is logged and never
// delays, repeats or stops a call. Each report is the whole chain, so a lost
// one is made good by the next.

// chainStatus is where a chain is, as the tab shows it.
type chainStatus string

const (
	chainRunning      chainStatus = "running"
	chainAcknowledged chainStatus = "acknowledged"
	chainStopped      chainStatus = "stopped"  // stopped by hand
	chainEnded        chainStatus = "ended"    // closed, handed to SME, or another end
	chainFinished     chainStatus = "finished" // every level called, nobody acknowledged
)

// chainStatusFor maps why a chain was cancelled to its status.
func chainStatusFor(reason cancelReason) chainStatus {
	switch {
	case strings.HasPrefix(string(reason), manualStopPrefix):
		return chainStopped
	case reason == cancelStateChange, reason == cancelPublicComment, reason == cancelAcknowledged,
		reason == cancelAssigned, reason == cancelCaseAcknowledged, reason == cancelAssigneeComment,
		reason == cancelEngineerComment:
		return chainAcknowledged
	default:
		return chainEnded
	}
}

// CallAlertChainReport is one chain's snapshot. Names only: never an email or
// a phone number, since the tab shows it and entity-service stores it.
type CallAlertChainReport struct {
	// ChainID is the path id: <ladder>:<targetType>:<targetId>:<started unix>.
	ChainID    string             `json:"-"`
	TargetType string             `json:"targetType"`
	TargetID   string             `json:"targetId"`
	Ladder     string             `json:"ladder"`
	Reference  string             `json:"reference,omitempty"`
	Priority   string             `json:"priority,omitempty"`
	Channel    string             `json:"channel,omitempty"`
	Status     string             `json:"status"`
	EndReason  string             `json:"endReason,omitempty"`
	StartedAt  time.Time          `json:"startedAt"`
	EndedAt    *time.Time         `json:"endedAt,omitempty"`
	NextAt     *time.Time         `json:"nextAt,omitempty"`
	ReportedAt time.Time          `json:"reportedAt"`
	Levels     []ChainLevelReport `json:"levels"`
}

// ChainLevelReport is one level of the chain, as its ladder names it (L0 on
// the CRE ladder, L1 on the SRE one).
type ChainLevelReport struct {
	Level string            `json:"level"`
	Role  string            `json:"role"`
	At    time.Time         `json:"at"`
	Calls []ChainCallReport `json:"calls"`
	// Issues are why someone on this level cannot be called (NO_NUMBER, ...),
	// the reason only: the plan's detail is an email.
	Issues []string `json:"issues,omitempty"`
}

// ChainCallReport is one planned call.
type ChainCallReport struct {
	Name    string    `json:"name"`
	Attempt int       `json:"attempt"`
	At      time.Time `json:"at"`
	// Outcome: scheduled, called, posted (a chat card only), failed, or
	// cancelled (the chain ended before it rang).
	Outcome string `json:"outcome"`
	// Held is a call kept off while its card still goes (phone numbers not
	// verified yet).
	Held bool `json:"held,omitempty"`
}

// chainReportNameMax bounds a name; entity-service refuses a longer one.
const chainReportNameMax = 200

// chainReportMaxCalls is the most calls a level's snapshot carries, as
// entity-service keeps; a larger level is cut there and carries
// chainCallsNotShown, so the rest of the snapshot is still stored.
const chainReportMaxCalls = 200

// chainReportMaxIssues is the most issue codes a level's snapshot carries, as
// entity-service keeps. Each code is listed once, so it is reached only by many
// distinct codes; chainCallsNotShown, added first, always keeps its place.
const chainReportMaxIssues = 50

// chainCallsNotShown is the issue code of a level cut to chainReportMaxCalls.
const chainCallsNotShown = "MORE_CALLS_NOT_SHOWN"

// chainReportOf builds the snapshot of st.
func chainReportOf(ladder Ladder, st LadderState, status chainStatus, endReason string, endedAt *time.Time, now time.Time) CallAlertChainReport {
	t := st.Plan.Trigger
	target := "incident"
	if t.isCase() {
		target = "case"
	}
	ref := t.Number
	if ref == "" {
		ref = t.WSO2CaseID
	}
	r := CallAlertChainReport{
		// Milliseconds: two chains for one record can start within one second.
		ChainID:    fmt.Sprintf("%s:%s:%s:%d", ladderName(ladder), target, t.IncidentID, t.At.UnixMilli()),
		TargetType: target, TargetID: t.IncidentID, Ladder: ladderName(ladder),
		Reference: ref, Priority: t.Priority, Channel: string(st.Plan.Channel),
		Status: string(status), EndReason: endReason,
		StartedAt: t.At, ReportedAt: now, Levels: []ChainLevelReport{},
	}
	if status != chainRunning {
		end := now
		if endedAt != nil {
			end = *endedAt
		}
		r.EndedAt = &end
	}

	byLevel := map[Level]*ChainLevelReport{}
	level := func(l Level, at time.Time) *ChainLevelReport {
		lr, ok := byLevel[l]
		if !ok {
			lr = &ChainLevelReport{Level: l.LabelIn(ladder), Role: l.RoleIn(ladder), At: at, Calls: []ChainCallReport{}}
			byLevel[l] = lr
		}
		if at.Before(lr.At) {
			lr.At = at
		}
		return lr
	}
	for i, c := range st.Plan.Calls {
		lr := level(c.Level, c.At)
		outcome := "scheduled"
		switch {
		case i < len(st.Placed) && st.Placed[i]:
			outcome = "called"
			if !st.Plan.intendsCall(c) {
				outcome = "posted"
			}
		case i < len(st.Failed) && st.Failed[i] != "":
			outcome = "failed"
		case status != chainRunning:
			outcome = "cancelled"
		default:
			if r.NextAt == nil || c.At.Before(*r.NextAt) {
				at := c.At
				r.NextAt = &at
			}
		}
		if len(lr.Calls) == chainReportMaxCalls {
			if !slices.Contains(lr.Issues, chainCallsNotShown) {
				lr.Issues = append(lr.Issues, chainCallsNotShown)
			}
			continue
		}
		lr.Calls = append(lr.Calls, ChainCallReport{
			Name: reportName(c.Recipient.Name), Attempt: c.Ordinal, At: c.At, Outcome: outcome, Held: c.HoldCall,
		})
	}
	for _, is := range st.Plan.Issues {
		lr := level(is.Level, is.At)
		if len(lr.Issues) == chainReportMaxIssues || slices.Contains(lr.Issues, is.Reason) {
			continue
		}
		lr.Issues = append(lr.Issues, is.Reason)
	}
	levels := make([]Level, 0, len(byLevel))
	for l := range byLevel {
		levels = append(levels, l)
	}
	sort.Slice(levels, func(i, j int) bool { return levels[i] < levels[j] })
	for _, l := range levels {
		r.Levels = append(r.Levels, *byLevel[l])
	}
	return r
}

// reportName is a recipient's name for the tab: never an email.
func reportName(name string) string {
	// entity-service collapses control characters the same way and refuses
	// a name left empty, which would drop the whole snapshot.
	n := strings.TrimSpace(strings.Join(strings.FieldsFunc(name, unicode.IsControl), " "))
	if n == "" || strings.Contains(n, "@") {
		return "Unnamed"
	}
	if utf8.RuneCountInString(n) > chainReportNameMax {
		n = string([]rune(n)[:chainReportNameMax])
	}
	return n
}

// reportLateOutcome reports the outcome of call index, which went out while
// st's chain was ended or replaced: the end's snapshot froze it as never
// called, and nothing is left to record it on. entity-service takes a definite
// outcome (called, posted, failed) over a cancelled or scheduled one, whatever
// the order the two arrive in. The report is stamped readAt, when the running
// chain was read: the end came after that, so it is at least as new and this
// report can never make the chain look running again.
func (e *Engine) reportLateOutcome(st LadderState, index int, failure string, readAt time.Time) {
	st.Placed = slices.Clone(st.Placed)
	st.Failed = slices.Clone(st.Failed)
	if failure != "" {
		st.setFailure(index, failure)
	} else {
		st.Placed[index] = true
	}
	e.reportChainAt(st, chainRunning, "", nil, readAt)
}

// ChainSink receives chain snapshots. ChainReporter sends them to
// entity-service; tests record them.
type ChainSink interface {
	Report(CallAlertChainReport)
}

// WithChainReporter makes the engine report its case and incident chains.
// Without it nothing is reported.
func (e *Engine) WithChainReporter(s ChainSink) *Engine {
	e.chainSink = s
	return e
}

// reportChain reports st's snapshot. An SME page (its own key, its own
// SMETeam) is not a case or incident chain and is not reported.
func (e *Engine) reportChain(st LadderState, status chainStatus, endReason string, endedAt *time.Time) {
	e.reportChainAt(st, status, endReason, endedAt, e.now())
}

// reportChainAt is reportChain with the report stamped at.
func (e *Engine) reportChainAt(st LadderState, status chainStatus, endReason string, endedAt *time.Time, at time.Time) {
	if e.chainSink == nil || st.Plan.Trigger.IncidentID == "" || st.Plan.Trigger.Routing.SMETeam != "" {
		return
	}
	if e.cfg.Kind != LadderCRE && e.cfg.Kind != LadderSRE {
		return
	}
	r := chainReportOf(e.cfg.Kind, st, status, endReason, endedAt, at)
	if !e.cfg.CallSendingEnabled {
		// The killswitch contacts nobody: the tab reads the steps as logged.
		r.Channel = string(ChannelLog)
	}
	e.chainSink.Report(r)
}

// reportEnded reports a cancelled chain with its reason.
func (e *Engine) reportEnded(st LadderState) {
	reason := cancelReason(st.CancelReason)
	e.reportChain(st, chainStatusFor(reason), st.CancelReason, st.Cancelled)
}

// chainPutter is the entity-service write ChainReporter uses.
type chainPutter interface {
	PutCallAlertChain(ctx context.Context, chainID string, body []byte) error
}

const (
	// chainReportQueue is how many snapshots wait to be sent; a full queue
	// drops the newest (the next change resends the whole chain).
	chainReportQueue    = 256
	chainReportAttempts = 3
	chainReportTimeout  = 5 * time.Second
)

// ChainReporter sends snapshots to entity-service from one goroutine, in the
// order they were made, so an older snapshot never lands after a newer one
// from this process.
type ChainReporter struct {
	put        chainPutter
	queue      chan CallAlertChainReport
	retryDelay time.Duration
}

// NewChainReporter constructs a ChainReporter; call Run to start sending.
func NewChainReporter(p chainPutter) *ChainReporter {
	return &ChainReporter{put: p, queue: make(chan CallAlertChainReport, chainReportQueue), retryDelay: time.Second}
}

// Report queues a snapshot without blocking.
func (r *ChainReporter) Report(rep CallAlertChainReport) {
	select {
	case r.queue <- rep:
	default:
		slog.Warn("escalation: call alert chain snapshot dropped; the queue is full", "chainId", rep.ChainID)
	}
}

// Run sends queued snapshots until ctx ends.
func (r *ChainReporter) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case rep := <-r.queue:
			r.send(ctx, rep)
		}
	}
}

func (r *ChainReporter) send(ctx context.Context, rep CallAlertChainReport) {
	body, err := json.Marshal(rep)
	if err != nil {
		slog.Error("escalation: encode call alert chain snapshot", "chainId", rep.ChainID, "err", err)
		return
	}
	for attempt := 1; attempt <= chainReportAttempts; attempt++ {
		cctx, cancel := context.WithTimeout(ctx, chainReportTimeout)
		err = r.put.PutCallAlertChain(cctx, rep.ChainID, body)
		cancel()
		if err == nil {
			return
		}
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 && apiErr.StatusCode != http.StatusTooManyRequests {
			// Refused: sending it again would be refused again. The status
			// only; the body can echo the snapshot.
			slog.Warn("escalation: call alert chain snapshot refused", "chainId", rep.ChainID, "status", apiErr.StatusCode)
			return
		}
		if attempt == chainReportAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.retryDelay * time.Duration(attempt)):
		}
	}
	slog.Warn("escalation: call alert chain snapshot not sent", "chainId", rep.ChainID, "errKind", errKind(err))
}

// errKind names an error without its text, which can carry a URL.
func errKind(err error) string {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) {
		return fmt.Sprintf("status_%d", apiErr.StatusCode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "transport"
}

// PutCallAlertChain stores one chain snapshot on entity-service.
func (c *EntityClient) PutCallAlertChain(ctx context.Context, chainID string, body []byte) error {
	_, err := c.do(ctx, http.MethodPut, "/call-alert-chains/"+url.PathEscape(chainID), body)
	return err
}
