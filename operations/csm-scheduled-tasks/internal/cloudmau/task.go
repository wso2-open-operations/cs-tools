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

// Package cloudmau counts WSO2 Cloud orgs' monthly active users (MAU) from Moesif and stores them in
// entity-service. An org's MAU is the number of different people (Moesif user ids) who did at least one console
// action for it (an event with a company id, a user id and an action name) in a calendar month (UTC), leaving out
// the platform's automatic actions. Moesif answers with counts only (an aggregation with no events), so no user id
// reaches this job.
package cloudmau

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
)

// DefaultExcludedActions are emitted by the platform, not a person (the same ones internal/plgactivity leaves
// out of a user's actions). Matched as the whole action name or the end of a dotted one: "x" also leaves out
// "a.x", and "a.x" also leaves out "b.a.x".
var DefaultExcludedActions = []string{"registered-gateway", "rotated-gateway-token"}

// precisionThreshold is the count below which Elasticsearch's cardinality is close to exact (its maximum).
const precisionThreshold = 40000

// orgID is the shape entity-service accepts for an org id, once lower-cased.
var orgID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

// Aggregator runs a Moesif event aggregation (moesif.Client).
type Aggregator interface {
	AggregateEvents(ctx context.Context, from, to time.Time, aggs map[string]any) (map[string]any, error)
}

// Recorder stores one batch of a month's counts (Client).
type Recorder interface {
	Record(ctx context.Context, batch Batch) error
}

// OrgCount is one org's MAU for the month.
type OrgCount struct {
	OrgID       string `json:"orgId"`
	ActiveUsers int    `json:"activeUsers"`
}

// Batch is the body of entity-service's POST /wso2-cloud/monthly-active-users. Final is set on a month's last
// batch: entity-service marks the month computed only then, so a run that stops part way leaves a month never
// computed before unknown rather than 0 for the orgs it did not send.
type Batch struct {
	Month      string     `json:"month"` // YYYY-MM
	ComputedAt time.Time  `json:"computedAt"`
	Items      []OrgCount `json:"items"`
	Final      bool       `json:"final"`
}

// Options tune a run.
type Options struct {
	// ExcludedActions do not make anyone active; nil means DefaultExcludedActions.
	ExcludedActions []string
	// MaxOrgs is the most orgs one aggregation returns (the terms size).
	MaxOrgs int
	// Partitions splits the orgs over that many aggregations, for more orgs than MaxOrgs.
	Partitions int
	// BatchSize is the most orgs per entity-service request (it accepts 500).
	BatchSize int
	// DryRun computes and logs the totals, and stores nothing.
	DryRun bool
}

// Run returns the task handler: it computes the current month so far and the previous month (late events), and
// stores every org's count. A month whose orgs do not all fit (Moesif reports some left out) fails the run instead
// of storing part of it. Both months are always tried: one failing does not stop the other, and the run fails with
// both errors. A failed run is retried by the engine on its next tick.
func Run(src Aggregator, dst Recorder, opts Options, now func() time.Time) func(context.Context) error {
	if opts.ExcludedActions == nil {
		opts.ExcludedActions = DefaultExcludedActions
	}
	if opts.MaxOrgs <= 0 {
		opts.MaxOrgs = 10000
	}
	if opts.Partitions <= 0 {
		opts.Partitions = 1
	}
	if opts.BatchSize <= 0 || opts.BatchSize > 500 {
		opts.BatchSize = 500
	}
	return func(ctx context.Context) error {
		t := now().UTC()
		current := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		var errs []error
		for _, month := range []time.Time{current.AddDate(0, -1, 0), current} {
			if err := runMonth(ctx, src, dst, opts, month, t); err != nil {
				errs = append(errs, fmt.Errorf("wso2_cloud_mau %s: %w", month.Format("2006-01"), err))
			}
		}
		return errors.Join(errs...)
	}
}

func runMonth(ctx context.Context, src Aggregator, dst Recorder, opts Options, month, now time.Time) error {
	to := month.AddDate(0, 1, 0)
	if now.Before(to) {
		to = now
	}
	counts := map[string]int{}
	skipped, caseVariants := 0, 0
	for p := 0; p < opts.Partitions; p++ {
		aggs, err := src.AggregateEvents(ctx, month, to, Aggregation(opts.ExcludedActions, opts.MaxOrgs, p, opts.Partitions))
		if err != nil {
			return err
		}
		got, left, err := parse(aggs)
		if err != nil {
			return err
		}
		if left > 0 {
			return fmt.Errorf("orgs with %d events did not fit in the answer: raise WSO2_CLOUD_MAU_PARTITIONS or WSO2_CLOUD_MAU_MAX_ORGS", left)
		}
		for key, n := range got {
			id := strings.ToLower(strings.TrimSpace(key))
			if !orgID.MatchString(id) {
				skipped++
				continue
			}
			// Two keys that differ only in case cannot be added up (the same person may be in both), and Moesif
			// returns counts, not the users, so the true number is unknown: keep the larger, which may undercount.
			// Org ids are lower-case UUIDs, so this should not happen; the log says how often it does.
			if _, seen := counts[id]; seen {
				caseVariants++
			}
			counts[id] = max(counts[id], n)
		}
	}

	items := make([]OrgCount, 0, len(counts))
	total := 0
	for id, n := range counts {
		items = append(items, OrgCount{OrgID: id, ActiveUsers: n})
		total += n
	}
	// Org ids are not logged; the totals are enough to follow a run.
	slog.Info("wso2_cloud_mau: month counted", "month", month.Format("2006-01"), "orgs", len(items),
		"activeUsers", total, "skippedOrgIds", skipped, "caseVariantOrgIds", caseVariants, "dryRun", opts.DryRun)
	if opts.DryRun {
		return nil
	}
	// One request even with no orgs, so the month is recorded as computed. The last batch is marked final.
	for start := 0; start == 0 || start < len(items); start += opts.BatchSize {
		end := min(start+opts.BatchSize, len(items))
		batch := Batch{Month: month.Format("2006-01"), ComputedAt: now, Items: items[start:end], Final: end == len(items)}
		if err := dst.Record(ctx, batch); err != nil {
			return fmt.Errorf("store counts: %w", err)
		}
	}
	return nil
}

// Aggregation is the Moesif "aggs" body: the events that make someone active, grouped by org, with the number of
// different users in each. With more than one partition it covers partition p of them.
func Aggregation(excluded []string, maxOrgs, p, partitions int) map[string]any {
	mustNot := []map[string]any{}
	for _, a := range excluded {
		mustNot = append(mustNot,
			map[string]any{"term": map[string]any{"action_name.raw": a}},
			map[string]any{"wildcard": map[string]any{"action_name.raw": "*." + escapeWildcard(a)}})
	}
	terms := map[string]any{"field": "company_id.raw", "size": maxOrgs}
	if partitions > 1 {
		terms["include"] = map[string]any{"partition": p, "num_partitions": partitions}
	}
	return map[string]any{
		"active": map[string]any{
			"filter": map[string]any{"bool": map[string]any{
				"filter": []map[string]any{
					{"exists": map[string]any{"field": "company_id"}},
					{"exists": map[string]any{"field": "user_id"}},
					{"exists": map[string]any{"field": "action_name"}},
				},
				"must_not": mustNot,
			}},
			"aggs": map[string]any{
				"orgs": map[string]any{
					"terms": terms,
					"aggs": map[string]any{
						"users": map[string]any{"cardinality": map[string]any{
							"field": "user_id.raw", "precision_threshold": precisionThreshold}},
					},
				},
			},
		},
	}
}

// wildcardEscaper escapes the characters an Elasticsearch wildcard pattern treats as special, so an action name is
// matched literally: unescaped, a "*" or "?" in WSO2_CLOUD_MAU_EXCLUDED_ACTIONS would widen the exclusion (a
// leading "*" leaves out nearly every action).
var wildcardEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`)

func escapeWildcard(s string) string { return wildcardEscaper.Replace(s) }

var errUnreadable = errors.New("moesif: the MAU aggregation's answer is not in the expected shape")

// parse reads the org buckets of Aggregation's answer, and how many events fell in orgs left out of them.
func parse(aggs map[string]any) (counts map[string]int, leftOut int64, err error) {
	active, ok := aggs["active"].(map[string]any)
	if !ok {
		return nil, 0, errUnreadable
	}
	orgs, ok := active["orgs"].(map[string]any)
	if !ok {
		return nil, 0, errUnreadable
	}
	if n, ok := orgs["sum_other_doc_count"].(json.Number); ok {
		if leftOut, err = n.Int64(); err != nil {
			return nil, 0, errUnreadable
		}
	}
	buckets, ok := orgs["buckets"].([]any)
	if !ok {
		return nil, 0, errUnreadable
	}
	counts = make(map[string]int, len(buckets))
	for _, b := range buckets {
		bucket, ok := b.(map[string]any)
		if !ok {
			return nil, 0, errUnreadable
		}
		key, _ := bucket["key"].(string)
		users, _ := bucket["users"].(map[string]any)
		value, ok := users["value"].(json.Number)
		if !ok {
			return nil, 0, errUnreadable
		}
		n, err := value.Int64()
		if err != nil || n < 0 {
			return nil, 0, errUnreadable
		}
		counts[key] = int(n)
	}
	return counts, leftOut, nil
}
