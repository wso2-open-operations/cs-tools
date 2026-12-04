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

// Package productdiscussions drives entity-service's hourly reconciliation of the
// product discussions linked to GitHub (git internals): it brings every linked
// issue's state, labels and board status up to date for what a webhook missed, and
// recovers missed board moves and inaccessible links and records the first reply. entity-service does the work (POST /product-work-items/reconcile,
// see its CLAUDE.md, "Product discussions"); this only calls it page after page.
//
// A run is single-flight by a hard deadline: it ends before the schedule's next
// slot (see runDeadline) and within the ledger's stale-claim window (maxRun), so
// neither the next period's run nor a re-claim of this period runs beside it. A run
// that reaches the deadline fails and is not retried; the next run starts from the
// beginning and does the same work.
package productdiscussions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/adhocore/gronx"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
)

// TaskName is the ledger key of the hourly reconciliation. Renaming it orphans
// its history there.
const TaskName = "product_discussion_reconcile"

// DefaultSchedule is every hour, on the hour.
const DefaultSchedule = "0 * * * *"

// deadlineMargin is kept back before the next slot on top of a call's timeout,
// for clock differences between the run that ends and the one that starts.
const deadlineMargin = time.Minute

// Reconciler is the entity-service call the task makes: one call of
// POST /product-work-items/reconcile. Satisfied by *entity.Client.
type Reconciler interface {
	ProductDiscussionReconcile(ctx context.Context, body []byte) ([]byte, error)
}

// maxPages stops a run whose calls never end (an upstream that keeps answering
// with a cursor): 5,000 calls of the limit below, far more than the boards hold.
const maxPages = 5000

// pageLimit is how many board items or linked issues one call works on.
const pageLimit = 200

// maxRateLimitWait is the longest Retry-After the run waits out; a longer one
// fails the run. maxRateLimitWaits bounds how many waits one run makes.
const (
	maxRateLimitWait  = 900 * time.Second
	maxRateLimitWaits = 3
)

// sleepFunc waits d or until ctx ends (tests replace it so they do not sleep).
type sleepFunc func(ctx context.Context, d time.Duration) error

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type request struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit"`
}

type response struct {
	Boards                 int    `json:"boards"`
	ItemsChecked           int    `json:"itemsChecked"`
	LinksUpdated           int    `json:"linksUpdated"`
	StatusEventsWritten    int    `json:"statusEventsWritten"`
	NotOnBoard             int    `json:"notOnBoard"`
	Failed                 int    `json:"failed"`
	CommentsChecked        int    `json:"commentsChecked"`
	FirstResponsesSet      int    `json:"firstResponsesSet"`
	LinksRecovered         int    `json:"linksRecovered"`
	StatusHistoriesChecked int    `json:"statusHistoriesChecked"`
	StatusEventsRecovered  int    `json:"statusEventsRecovered"`
	CreationsRecovered     int    `json:"creationsRecovered"`
	CreationsAbandoned     int    `json:"creationsAbandoned"`
	NextCursor             string `json:"nextCursor"`
	More                   bool   `json:"more"`
	RetryAfterSeconds      int    `json:"retryAfterSeconds"`
	// The three below are running totals for the whole reconcile, not per-call
	// increments, so the run reads them from the last response only. Absent means 0.
	CommandsFailed        int `json:"commandsFailed"`
	CommandsStuck         int `json:"commandsStuck"`
	LinksNeedingAttention int `json:"linksNeedingAttention"`
}

// isNotFound reports a 404 from entity-service: its route is not registered while
// the product discussions feature is switched off there.
func isNotFound(err error) bool {
	var ae *apierror.Error
	return errors.As(err, &ae) && ae.StatusCode == http.StatusNotFound
}

// reconcilePath is the entity-service route of the reconcile (see entity.Client).
const reconcilePath = "/product-work-items/reconcile"

// notFoundAttrs are the log attributes that make a "feature off" 404 diagnosable when a
// gateway is misrouted: the request path and the host of the base URL. Never the
// credentials, the scheme or the query of the URL.
func notFoundAttrs(baseURL, route string) []any {
	host, prefix := "", ""
	if u, err := url.Parse(baseURL); err == nil {
		host, prefix = u.Host, strings.TrimRight(u.Path, "/")
	}
	return []any{"path", prefix + route, "host", host}
}

// RunReconcile returns the product_discussion_reconcile handler: call entity-service
// from the start while it says more is left, following nextCursor. The run ends
// before the schedule's next slot (runDeadline) and within maxRun of its start (the
// ledger's stale-claim window, engine.StaleClaimAfter; 0 means no such cap), so
// neither the next period nor a re-claim of this one runs beside it: no call, and no rate-limit wait,
// is started that could reach past it, and a run that gets there fails with the
// position it reached. It is not retried; the next run starts from the beginning.
// A call that stopped on GitHub's rate limit (retryAfterSeconds) of at most 15
// minutes is waited out (at most 3 times a run, and only within the deadline) and
// the run goes on from the cursor it returned; a longer wait, or a fourth one,
// fails the run with the position it reached, so the engine alerts. A run in which
// boards or issues failed also returns an error (what is already up to date costs
// the next run little). entity-service's log names each failure.
func RunReconcile(client Reconciler, baseURL, expr string, callTimeout, maxRun time.Duration) func(ctx context.Context) error {
	return runReconcile(client, baseURL, expr, callTimeout, maxRun, sleepContext, time.Now)
}

// runDeadline is when a run must be over: the schedule's next firing after the
// run's period, less deadlineMargin. The period is the one the engine claimed
// (schedule.PeriodFromContext); a run without one (--run-now) uses now, and skips
// to a later firing while the next one is closer than callTimeout+deadlineMargin.
func runDeadline(ctx context.Context, expr string, now time.Time, callTimeout time.Duration) (time.Time, error) {
	if period, ok := schedule.PeriodFromContext(ctx); ok {
		next, err := gronx.NextTickAfter(expr, period, false)
		if err != nil {
			return time.Time{}, fmt.Errorf("product discussion reconcile: next firing of %q after %s: %w", expr, period, err)
		}
		return next.Add(-deadlineMargin), nil
	}
	next, err := gronx.NextTickAfter(expr, now, false)
	if err != nil {
		return time.Time{}, fmt.Errorf("product discussion reconcile: next firing of %q after %s: %w", expr, now, err)
	}
	for next.Sub(now) < callTimeout+deadlineMargin {
		next, err = gronx.NextTickAfter(expr, next, false)
		if err != nil {
			return time.Time{}, fmt.Errorf("product discussion reconcile: next firing of %q after %s: %w", expr, now, err)
		}
	}
	return next.Add(-deadlineMargin), nil
}

// CheckSchedule refuses a schedule on which no run could make its first call:
// a run's deadline is its period's next firing less deadlineMargin, and a call
// is started only when it ends before that, so firings callTimeout+deadlineMargin
// or less apart leave no room even for a run that starts at its firing. A run
// starts at the first driver tick after its firing, so a wider gap can still
// fail a run whose tick lands just before the next firing; that one is not
// refused here (the default hourly schedule with an hourly driver is such a case).
func CheckSchedule(expr string, callTimeout time.Duration, now time.Time) error {
	gap, err := schedule.ShortestGap(expr, now)
	if err != nil {
		return fmt.Errorf("product discussion reconcile: %w", err)
	}
	if need := callTimeout + deadlineMargin; gap <= need {
		return fmt.Errorf("product discussion reconcile: schedule %q fires %s apart; a run needs more than %s (one call plus the %s margin)", expr, gap, need, deadlineMargin)
	}
	return nil
}

func runReconcile(client Reconciler, baseURL, expr string, callTimeout, maxRun time.Duration, sleep sleepFunc, now func() time.Time) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		start := now()
		deadline, err := runDeadline(ctx, expr, start, callTimeout)
		if err != nil {
			return err
		}
		// Also end within the ledger's stale-claim window, or a later driver tick
		// could re-claim this period while the run is still going.
		if maxRun > 0 {
			if d := start.Add(maxRun - deadlineMargin); d.Before(deadline) {
				deadline = d
			}
		}
		var total, last response
		cursor := ""
		waits := 0
		for page := 0; ; page++ {
			if page >= maxPages {
				return fmt.Errorf("product discussion reconcile: still more after %d calls; stopping", maxPages)
			}
			if now().Add(callTimeout).After(deadline) {
				at := "the start"
				if cursor != "" {
					at = position(cursor)
				}
				return fmt.Errorf("product discussion reconcile: stopped before the next run's slot (deadline %s) at %s with %d items checked, %d links updated, %d comments checked, %d failed; the next run starts from the beginning",
					deadline.Format(time.RFC3339), at, total.ItemsChecked, total.LinksUpdated, total.CommentsChecked, total.Failed)
			}
			body, err := json.Marshal(request{Cursor: cursor, Limit: pageLimit})
			if err != nil {
				return fmt.Errorf("product discussion reconcile: build request: %w", err)
			}
			raw, err := client.ProductDiscussionReconcile(ctx, body)
			if err != nil {
				// The very first call answering 404 means the feature is off in
				// entity-service: nothing to reconcile, not a failure.
				if page == 0 && isNotFound(err) {
					slog.WarnContext(ctx, "product discussion reconcile: got 404 from entity-service: product discussions are not enabled there; nothing to reconcile",
						notFoundAttrs(baseURL, reconcilePath)...)
					return nil
				}
				return fmt.Errorf("product discussion reconcile: call after cursor %q: %w", cursor, err)
			}
			var r response
			if err := json.Unmarshal(raw, &r); err != nil {
				return fmt.Errorf("product discussion reconcile: parse the answer after cursor %q: %w", cursor, err)
			}
			last = r
			total.Boards += r.Boards
			total.ItemsChecked += r.ItemsChecked
			total.LinksUpdated += r.LinksUpdated
			total.StatusEventsWritten += r.StatusEventsWritten
			total.NotOnBoard += r.NotOnBoard
			total.Failed += r.Failed
			total.CommentsChecked += r.CommentsChecked
			total.FirstResponsesSet += r.FirstResponsesSet
			total.LinksRecovered += r.LinksRecovered
			total.StatusHistoriesChecked += r.StatusHistoriesChecked
			total.StatusEventsRecovered += r.StatusEventsRecovered
			total.CreationsRecovered += r.CreationsRecovered
			total.CreationsAbandoned += r.CreationsAbandoned
			if r.RetryAfterSeconds > 0 {
				wait := time.Duration(r.RetryAfterSeconds) * time.Second
				if wait > maxRateLimitWait || waits >= maxRateLimitWaits || !r.More || r.NextCursor == "" || now().Add(wait).Add(callTimeout).After(deadline) {
					reason := ""
					if wait <= maxRateLimitWait && waits < maxRateLimitWaits && r.More && r.NextCursor != "" {
						reason = fmt.Sprintf("; waiting would pass the run's deadline %s", deadline.Format(time.RFC3339))
					}
					return fmt.Errorf("product discussion reconcile: GitHub is rate limiting (retry after %ds, %d wait(s) used of %d); stopped at %s with %d items checked, %d links updated, %d failed%s",
						r.RetryAfterSeconds, waits, maxRateLimitWaits, position(r.NextCursor), total.ItemsChecked, total.LinksUpdated, total.Failed, reason)
				}
				waits++
				slog.WarnContext(ctx, "product discussion reconcile: GitHub is rate limiting; waiting",
					"retryAfterSeconds", r.RetryAfterSeconds, "wait", waits, "position", position(r.NextCursor), "itemsChecked", total.ItemsChecked)
				if err := sleep(ctx, wait); err != nil {
					return fmt.Errorf("product discussion reconcile: interrupted while waiting for the rate limit at %s with %d items checked: %w",
						position(r.NextCursor), total.ItemsChecked, err)
				}
				cursor = r.NextCursor
				continue
			}
			// more is the only end signal; while it is set the cursor must move on, or
			// the next call would repeat this one until the cap.
			if !r.More {
				break
			}
			if r.NextCursor == "" || r.NextCursor == cursor {
				return fmt.Errorf("product discussion reconcile: no progress after %q (more is set but the cursor did not move)", cursor)
			}
			cursor = r.NextCursor
		}
		slog.InfoContext(ctx, "product discussion reconcile: finished",
			"boards", total.Boards, "itemsChecked", total.ItemsChecked, "linksUpdated", total.LinksUpdated,
			"statusEventsWritten", total.StatusEventsWritten, "notOnBoard", total.NotOnBoard, "failed", total.Failed,
			"commentsChecked", total.CommentsChecked, "firstResponsesSet", total.FirstResponsesSet,
			"linksRecovered", total.LinksRecovered, "statusHistoriesChecked", total.StatusHistoriesChecked,
			"statusEventsRecovered", total.StatusEventsRecovered,
			"creationsRecovered", total.CreationsRecovered, "creationsAbandoned", total.CreationsAbandoned,
			"commandsFailed", last.CommandsFailed, "commandsStuck", last.CommandsStuck, "linksNeedingAttention", last.LinksNeedingAttention)
		return failedError(total.Failed, last.CommandsFailed, last.CommandsStuck, last.LinksNeedingAttention)
	}
}

// position names where a run stands from entity-service's cursor (opaque to this
// task, but base64 JSON with the board's owner "o", number "b" and phase "p"): the
// board and phase when it reads, else the cursor itself.
func position(cursor string) string {
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err == nil {
		var c struct {
			Owner string `json:"o"`
			Board int    `json:"b"`
			Phase string `json:"p"`
		}
		if json.Unmarshal(b, &c) == nil && (c.Owner != "" || c.Board != 0) {
			return fmt.Sprintf("board %s/%d (%s phase), cursor %q", c.Owner, c.Board, c.Phase, cursor)
		}
	}
	return fmt.Sprintf("cursor %q", cursor)
}

// plural picks the singular or plural form for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// failedError turns the run's counts into the error the engine alerts on, naming each
// non-zero count in plain words; nil when all are zero.
func failedError(failed, commandsFailed, commandsStuck, linksNeedingAttention int) error {
	var parts []string
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d board(s) or issue(s) failed", failed))
	}
	if commandsFailed > 0 {
		parts = append(parts, fmt.Sprintf("%d portal %s could not be delivered to GitHub",
			commandsFailed, plural(commandsFailed, "action", "actions")))
	}
	if commandsStuck > 0 {
		parts = append(parts, fmt.Sprintf("%d portal %s been waiting for more than 2 hours",
			commandsStuck, plural(commandsStuck, "action has", "actions have")))
	}
	if linksNeedingAttention > 0 {
		parts = append(parts, fmt.Sprintf("%d linked %s (transferred or inaccessible)",
			linksNeedingAttention, plural(linksNeedingAttention, "issue needs attention", "issues need attention")))
	}
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("product discussion reconcile: %s; see entity-service's log for each error", strings.Join(parts, "; "))
}
