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

// Package plgvalidation fills a product's registration playbook from its Moesif
// activity. Each run lists the pairings whose activity window is open (or
// closed within the grace period), reads their events, classifies the owner's
// email domain, and writes the values through entity-service, which never
// overwrites an engineer's value.
package plgvalidation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/moesif"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/plgactivity"
)

// Platforms maps a portal product to its Moesif metadata.platform.
var Platforms = map[string]string{
	"AGENT_PLATFORM":       "Agent Manager",
	"IAM":                  "Identity Platform",
	"API_PLATFORM":         "API Platform",
	"INTEGRATION_PLATFORM": "Integration Platform",
}

// CloudProduct is the entry product of a signup on the Cloud itself. It has no
// platform of its own, so it is validated like the others, against every platform.
const CloudProduct = "WSO2_CLOUD"

// KnownProduct reports whether a registration entering through code can be validated.
func KnownProduct(code string) bool {
	_, ok := Platforms[code]
	return ok || code == CloudProduct
}

// platformNames are the Moesif platforms read for every registration, whatever its
// entry product: a registration is active if its owner did real work on any of them.
func platformNames() []string {
	names := make([]string, 0, len(Platforms))
	for _, n := range Platforms {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// ActionField is the Moesif field every product's events name their action in:
// created-agent style for Agent Manager, identity-platform.organization.overview-view,
// apip.admin.landing-page-open or integration-platform.console.navigation.page-view
// for the others. It is the one property populated in all products.
const ActionField = "action_name"

// Task codes and option codes of the registration playbook.
const (
	codeInitiate = "INITIATE_PLAYBOOK"
	codeClass    = "REGISTERED_EMAIL_CLASSIFICATION"
	codeSession  = "INITIAL_SESSION_DURATION_MINUTES"
	codeLevel    = "INITIAL_ACTIVITY_LEVEL"
	codeOutcome  = "ELIGIBILITY_ASSESSMENT_OUTCOME"
	codeReason   = "ELIGIBILITY_ASSESSMENT_REASON"

	OutcomeEligible = "ELIGIBLE"
	OutcomeMonitor  = "MONITOR"
	OutcomeExcluded = "EXCLUDED"

	LevelHigh     = "HIGH"
	LevelModerate = "MODERATE"
	LevelLow      = "LOW"
	LevelNone     = "NONE"
)

const failuresNamed = 10

// DefaultClassifyMaxPerRun is the classification attempts allowed in one run.
const DefaultClassifyMaxPerRun = 200

// runState is shared by the products of one run.
type runState struct {
	classifyLeft    int
	classifySkipped int
	throttled       bool // the AI service or Directory answered 429; no more attempts this run
}

// Searcher is the subset of *moesif.Client used here.
type Searcher interface {
	SearchEvents(ctx context.Context, q moesif.Query) ([]moesif.Hit, bool, error)
}

// Entity is the subset of *Client used here.
type Entity interface {
	Queue(ctx context.Context, product string, registeredAfter time.Time, limit int) ([]QueueItem, error)
	Apply(ctx context.Context, orgPlatformID string, req ApplyRequest) (ApplyResult, error)
}

// Options configure a run.
type Options struct {
	Products   []string      // entry products to validate: each in Platforms, or CloudProduct
	Window     time.Duration // activity counted after signup
	Thresholds Thresholds
	Grace      time.Duration // how long a closed window stays in the queue
	DryRun     bool          // derive and log, write nothing
	BatchSize  int           // company ids per Moesif query
	QueueLimit int
	MaxPages   int
	// ClassifyMaxPerRun caps classification attempts (a Directory read and an AI
	// call) in one run, across all products; <= 0 is DefaultClassifyMaxPerRun.
	ClassifyMaxPerRun int
	// Directory and Classifier classify the owner's email domain; either nil
	// leaves the classification to engineers.
	Directory  Directory
	Classifier DomainClassifier
}

// Run returns a registry.Task.Handler. Moesif or the queue failing fails the
// run; one pairing failing does not stop the others but fails the run at the end.
func Run(src Searcher, ent Entity, opts Options, now func() time.Time) func(ctx context.Context) error {
	if opts.BatchSize <= 0 {
		opts.BatchSize = 50
	}
	if opts.QueueLimit <= 0 {
		opts.QueueLimit = 1000
	}
	if opts.Thresholds.Eligible <= 0 {
		opts.Thresholds.Eligible = 10
	}
	if opts.Thresholds.Moderate <= 0 {
		opts.Thresholds.Moderate = 5
	}
	if opts.ClassifyMaxPerRun <= 0 {
		opts.ClassifyMaxPerRun = DefaultClassifyMaxPerRun
	}
	return func(ctx context.Context) error {
		// An empty window would read every pairing as inactive and write that.
		if opts.Window <= 0 {
			return errors.New("plg registration validation: the activity window must be positive")
		}
		var failed []string
		st := &runState{classifyLeft: opts.ClassifyMaxPerRun}
		for _, product := range opts.Products {
			f, err := runProduct(ctx, src, ent, opts, st, product, now().UTC())
			if err != nil {
				return err
			}
			failed = append(failed, f...)
		}
		if st.classifySkipped > 0 && !st.throttled {
			slog.InfoContext(ctx, "plg registration validation: classification cap reached; the rest is classified on later runs",
				"cap", opts.ClassifyMaxPerRun, "skipped", st.classifySkipped)
		}
		if len(failed) > 0 {
			named := failed[:min(len(failed), failuresNamed)]
			return fmt.Errorf("plg registration validation: %d pairings failed: %s", len(failed), strings.Join(named, ", "))
		}
		return nil
	}
}

func runProduct(ctx context.Context, src Searcher, ent Entity, opts Options, st *runState, product string, now time.Time) ([]string, error) {
	items, err := ent.Queue(ctx, product, now.Add(-opts.Window-opts.Grace), opts.QueueLimit)
	if err != nil {
		return nil, fmt.Errorf("plg registration validation: %s queue: %w", product, err)
	}
	events, partial, err := readEvents(ctx, src, opts, platformNames(), items, now)
	if err != nil {
		return nil, fmt.Errorf("plg registration validation: %s: read Moesif events: %w", product, err)
	}

	var failed []string
	counts := map[string]int{}
	for _, it := range items {
		if partial[it.CompanyID] {
			counts["partial"]++
		}
		end := minTime(it.RegisteredOn.Add(opts.Window), now)
		act := plgactivity.Derive(events[it.CompanyID], it.RegisteredOn, end)
		class := it.EmailClassification
		var newClass *string
		if opts.DryRun {
			// A dry run reads no personal data and spends no AI call or cap.
			_, outcome, abandon := Decide(act, class, opts.Thresholds)
			counts[outcome]++
			slog.InfoContext(ctx, "plg registration validation: dry run", "product", product,
				"orgPlatformId", it.OrgPlatformID, "events", act.EventCount, "actions", act.Actions,
				"classification", deref(class), "classificationAttempted", false, "outcome", outcome, "abandon", abandon,
				"promote", shouldPromote(opts, it, outcome, class))
			continue
		}
		// UNKNOWN is the model's own answer (a failed call is an error, not UNKNOWN) and the AI service
		// does not cache it, so asking again every run only repeats the call; an engineer can set it.
		if deref(class) == "" {
			switch {
			case !canClassify(opts, it):
			case st.classifyLeft <= 0:
				st.classifySkipped++
				counts["classifySkipped"]++
			default:
				st.classifyLeft--
				counts["classifyAttempts"]++ // one Directory read each
				c, ok, throttled := classify(ctx, opts, it)
				if ok {
					class, newClass = &c, &c
					counts["classified"]++
				}
				if throttled {
					// Stop for the rest of the run; the rest is classified later.
					if !st.throttled {
						slog.WarnContext(ctx, "plg registration validation: classification throttled (429); no more attempts this run")
					}
					st.throttled = true
					st.classifyLeft = 0
				}
			}
		}
		values, outcome, abandon := Decide(act, class, opts.Thresholds)
		if newClass != nil {
			values = append(values, Value{Code: codeClass, TextValue: newClass})
		}
		counts[outcome]++
		res, err := ent.Apply(ctx, it.OrgPlatformID, ApplyRequest{
			Summary: summary(act, it.RegisteredOn, end), Values: values, Abandon: abandon,
			Promote: shouldPromote(opts, it, outcome, class),
		})
		var ae *apierror.Error
		if errors.As(err, &ae) && ae.StatusCode == http.StatusNotFound && strings.Contains(ae.Body, "playbook") {
			slog.WarnContext(ctx, "plg registration validation: no active registration playbook; product skipped", "product", product)
			return failed, nil
		}
		if err != nil {
			slog.ErrorContext(ctx, "plg registration validation: write failed", "orgPlatformId", it.OrgPlatformID, "err", err)
			failed = append(failed, it.OrgPlatformID)
			continue
		}
		if res.Stale {
			// The classification changed since the queue was read; the next run decides again.
			counts["stale"]++
			continue
		}
		counts["written"] += len(res.Written)
		counts["skipped"] += len(res.Skipped)
		if res.Abandoned {
			counts["abandoned"]++
		}
		if res.Promoted {
			counts["promoted"]++
		}
	}
	slog.InfoContext(ctx, "plg registration validation: done", "product", product, "dryRun", opts.DryRun,
		"pairings", len(items), "eligible", counts[OutcomeEligible], "monitor", counts[OutcomeMonitor],
		"excluded", counts[OutcomeExcluded], "abandoned", counts["abandoned"], "promoted", counts["promoted"], "stale", counts["stale"], "classified", counts["classified"],
		"classifyAttempts", counts["classifyAttempts"], "classifySkipped", counts["classifySkipped"],
		"partial", counts["partial"],
		"valuesWritten", counts["written"],
		"valuesSkipped", counts["skipped"], "failed", len(failed))
	return failed, nil
}

const classUnknown = "UNKNOWN"

// shouldPromote says whether an ELIGIBLE pairing is closed and moved to PLG_CS_ELIGIBLE
// now. Not while its owner's email is still to be classified (a failed or capped
// lookup, retried next run): an internal or disposable one would be excluded, and a
// promoted pairing leaves the queue, so it would never be looked at again.
func shouldPromote(opts Options, it QueueItem, outcome string, class *string) bool {
	return outcome == OutcomeEligible && (deref(class) != "" || !canClassify(opts, it))
}

// canClassify says whether classification is on and the pairing has an owner, so
// classify will read the Directory.
func canClassify(opts Options, it QueueItem) bool {
	return opts.Directory != nil && opts.Classifier != nil && it.OwnerUserID != nil
}

// classify reads the owner's email, keeps only its domain and whether it is a
// role mailbox, and asks the AI service about the domain. A personal domain
// with a role or test mailbox is DISPOSABLE. Any failure leaves the pairing
// unclassified until the next run; logs carry the pairing id only.
func classify(ctx context.Context, opts Options, it QueueItem) (class string, ok, throttled bool) {
	if !canClassify(opts, it) {
		return "", false, false
	}
	email, err := opts.Directory.UserEmail(ctx, deref(it.Region), *it.OwnerUserID)
	if err != nil {
		if errors.Is(err, ErrThrottled) {
			return "", false, true
		}
		slog.WarnContext(ctx, "plg registration validation: owner email lookup failed", "orgPlatformId", it.OrgPlatformID, "err", err)
		return "", false, false
	}
	domain, role, valid := splitEmail(email)
	if !valid {
		slog.WarnContext(ctx, "plg registration validation: owner email is malformed", "orgPlatformId", it.OrgPlatformID)
		return "", false, false
	}
	class, err = opts.Classifier.Classify(ctx, domain)
	if err != nil {
		if errors.Is(err, ErrThrottled) {
			return "", false, true
		}
		slog.WarnContext(ctx, "plg registration validation: domain classification failed", "orgPlatformId", it.OrgPlatformID, "err", err)
		return "", false, false
	}
	if class == "PERSONAL" && role {
		class = "DISPOSABLE"
	}
	return class, true, false
}

// readEvents reads the platform's events for the queued companies, grouped by
// company id. A batch that overflows MaxPages is split in half by company and
// each half read, down to one company; a company that still overflows keeps the
// partial read (oldest events first, a lower bound), logged by id, and counts as
// partial.
func readEvents(ctx context.Context, src Searcher, opts Options, platforms []string, items []QueueItem, now time.Time) (map[string][]plgactivity.Event, map[string]bool, error) {
	byCompany := map[string][]plgactivity.Event{}
	partial := map[string]bool{}
	for start := 0; start < len(items); start += opts.BatchSize {
		batch := items[start:min(start+opts.BatchSize, len(items))]
		var ids []string
		for _, it := range batch {
			if !slices.Contains(ids, it.CompanyID) {
				ids = append(ids, it.CompanyID)
			}
		}
		if err := readBatch(ctx, src, opts, platforms, batch, ids, now, byCompany, partial); err != nil {
			return nil, nil, err
		}
	}
	return byCompany, partial, nil
}

// readBatch reads the events of ids (the distinct companies of batch).
func readBatch(ctx context.Context, src Searcher, opts Options, platforms []string, batch []QueueItem, ids []string, now time.Time, byCompany map[string][]plgactivity.Event, partial map[string]bool) error {
	from, to := batch[0].RegisteredOn, batch[0].RegisteredOn
	for _, it := range batch {
		from = minTime(from, it.RegisteredOn)
		to = maxTime(to, it.RegisteredOn.Add(opts.Window))
	}
	hits, more, err := src.SearchEvents(ctx, moesif.Query{
		From:     from,
		To:       minTime(to, now),
		Filter:   platformFilter(platforms, ids),
		Fields:   []string{"company_id", "request.time", ActionField},
		MaxPages: opts.MaxPages,
	})
	if err != nil {
		return err
	}
	if more {
		if len(ids) > 1 {
			half := len(ids) / 2
			for _, part := range [][]string{ids[:half], ids[half:]} {
				var sub []QueueItem
				for _, it := range batch {
					if slices.Contains(part, it.CompanyID) {
						sub = append(sub, it)
					}
				}
				if err := readBatch(ctx, src, opts, platforms, sub, part, now, byCompany, partial); err != nil {
					return err
				}
			}
			return nil
		}
		// One company with more events than a query reads: use what was read.
		slog.WarnContext(ctx, "plg registration validation: company has more events than one query reads; using the partial read; raise PLG_REGISTRATION_VALIDATION_MAX_PAGES",
			"companyId", ids[0])
		partial[ids[0]] = true
	}
	for _, h := range hits {
		at, ok := moesif.ParseTime(moesif.Text(h.Source, "request.time"))
		company := moesif.Text(h.Source, "company_id")
		if !ok || company == "" {
			continue
		}
		byCompany[company] = append(byCompany[company], plgactivity.Event{At: at, Action: moesif.Text(h.Source, ActionField)})
	}
	return nil
}

func platformFilter(platforms []string, companyIDs []string) map[string]any {
	return map[string]any{"bool": map[string]any{"must": []map[string]any{
		{"terms": map[string]any{"metadata.platform.raw": platforms}},
		{"terms": map[string]any{"company_id.raw": companyIDs}},
		{"exists": map[string]any{"field": ActionField}},
	}}}
}

// Thresholds split the user's actions in the window into levels.
type Thresholds struct {
	Eligible int // this many or more: ELIGIBLE, HIGH
	Moderate int // this many or more: MODERATE; fewer: LOW, or NONE at zero
}

// Decide turns the activity and the classification into task values. The
// onboarding tasks are left alone. INTERNAL or DISPOSABLE
// excludes and abandons the pairing; CORPORATE or enough actions is ELIGIBLE.
func Decide(act plgactivity.Activity, classification *string, th Thresholds) (values []Value, outcome string, abandon bool) {
	level := LevelNone
	switch {
	case act.Actions >= th.Eligible:
		level = LevelHigh
	case act.Actions >= th.Moderate:
		level = LevelModerate
	case act.Actions > 0:
		level = LevelLow
	}
	values = []Value{
		{Code: codeInitiate, BoolValue: ptr(true)},
		{Code: codeSession, NumberValue: number(act.SessionMinutes)},
		{Code: codeLevel, TextValue: ptr(level)},
	}
	busy := level == LevelHigh
	var reasons []string
	switch class := deref(classification); {
	case class == "INTERNAL":
		outcome, reasons, abandon = OutcomeExcluded, []string{"EXCLUDED_INTERNAL_WSO2_REGISTRATION"}, true
	case class == "DISPOSABLE":
		outcome, reasons, abandon = OutcomeExcluded, []string{"EXCLUDED_DISPOSABLE_EMAIL_ADDRESS"}, true
	case class == "CORPORATE":
		outcome, reasons = OutcomeEligible, []string{"ELIGIBLE_CORPORATE_EMAIL_ADDRESS"}
		if busy {
			reasons = append(reasons, "ELIGIBLE_MEANINGFUL_PRODUCT_ACTIVITY")
		}
	case busy:
		outcome, reasons = OutcomeEligible, []string{"ELIGIBLE_MEANINGFUL_PRODUCT_ACTIVITY"}
	default:
		outcome, reasons = OutcomeMonitor, []string{"MONITOR_MORE_EVIDENCE_NEEDED"}
	}
	values = append(values, Value{Code: codeOutcome, TextValue: ptr(outcome)}, Value{Code: codeReason, CheckedCodes: &reasons})
	return values, outcome, abandon
}

func summary(act plgactivity.Activity, from, to time.Time) Summary {
	return Summary{
		WindowStart: from, WindowEnd: to,
		FirstEventOn: act.FirstEventOn, LastEventOn: act.LastEventOn,
		EventCount: act.EventCount, ActionCounts: act.ActionCounts,
	}
}

func ptr[T any](v T) *T { return &v }

func number(n *int) *float64 {
	if n == nil {
		return nil
	}
	f := float64(*n)
	return &f
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
