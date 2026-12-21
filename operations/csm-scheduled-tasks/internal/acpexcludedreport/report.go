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

// Package acpexcludedreport reads, from entity-service, every project whose
// automatic-closure exclusion flag (suspensionProcessOverridden) is set, and
// derives for each the plain-text reason it is on the list. It is the data
// side of the weekly excluded-projects report; the mail is built by
// internal/notify and sent by internal/acpexcludedscan.
package acpexcludedreport

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// PageSize is the largest page entity-service's project search accepts: a
// limit above it is a validation error, not clamped.
const PageSize = 50

// maxPages bounds the paging loop (10,000 projects at PageSize), so an
// upstream that always says "more" cannot spin the task forever.
const maxPages = 200

// Searcher is the subset of the entity-service client this package needs:
// POST /projects/search with a JSON body, returning the raw response.
type Searcher interface {
	SearchProjects(ctx context.Context, body []byte) ([]byte, error)
}

// Project is one row of the report.
type Project struct {
	// ID is the project's id, used only to link to its portal page.
	ID string
	// Key is the project key, e.g. PRJ-EXAMPLE-1.
	Key string
	// Name is the project name.
	Name string
	// Reason is the derived "Suspended reason" cell; see Reason.
	Reason string
}

// searchRequest is the body of POST /projects/search. The flag filter is
// an optional boolean, sent as true: only flagged projects.
type searchRequest struct {
	Pagination                  pagination `json:"pagination"`
	SuspensionProcessOverridden bool       `json:"suspensionProcessOverridden"`
}

type pagination struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// wireProject is the part of a search result this report reads.
type wireProject struct {
	ID                          string          `json:"id"`
	Key                         string          `json:"key"`
	Name                        string          `json:"name"`
	EndDateClosureState         *string         `json:"endDateClosureState"`
	InvoiceDueDateClosureState  *string         `json:"invoiceDueDateClosureState"`
	ComplianceClosureState      *string         `json:"complianceViolationClosureState"`
	SuspensionProcessState      json.RawMessage `json:"suspensionProcessState"`
	SuspensionProcessOverridden *bool           `json:"suspensionProcessOverridden"`
}

type searchResponse struct {
	Projects []wireProject `json:"projects"`
	Total    int           `json:"total"`
	HasMore  bool          `json:"hasMore"`
}

// Fetch pages through POST /projects/search with the exclusion filter until
// hasMore is false and returns the flagged projects, sorted by key then name
// then id so the table is stable from week to week. The selection is the flag
// alone: no closure-state condition, because an open flagged project is never
// suspended and a reopened one is never suspended again, so every flagged
// project needs a review.
//
// GUARD: an entity-service build without the filter ignores the unknown body
// field and returns every project. Whatever the server returns, a project
// whose suspensionProcessOverridden is not true is dropped here, so the report
// can never list an unflagged project. A warning is logged when that happens.
func Fetch(ctx context.Context, s Searcher) ([]Project, error) {
	var out []Project
	seen := map[string]bool{}
	dropped := 0
	offset := 0
	for page := 1; ; page++ {
		body, err := json.Marshal(searchRequest{
			Pagination:                  pagination{Limit: PageSize, Offset: offset},
			SuspensionProcessOverridden: true,
		})
		if err != nil {
			return nil, fmt.Errorf("acpexcludedreport: build search request: %w", err)
		}
		raw, err := s.SearchProjects(ctx, body)
		if err != nil {
			return nil, fmt.Errorf("acpexcludedreport: search projects at offset %d: %w", offset, err)
		}
		var resp searchResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("acpexcludedreport: parse search response at offset %d: %w", offset, err)
		}
		for _, p := range resp.Projects {
			if p.SuspensionProcessOverridden == nil || !*p.SuspensionProcessOverridden {
				dropped++
				continue
			}
			if p.ID != "" {
				if seen[p.ID] {
					continue
				}
				seen[p.ID] = true
			}
			out = append(out, Project{
				ID: p.ID, Key: p.Key, Name: p.Name,
				Reason: Reason(p.EndDateClosureState, p.InvoiceDueDateClosureState,
					p.ComplianceClosureState, p.SuspensionProcessState),
			})
		}
		if len(resp.Projects) == 0 || !resp.HasMore {
			break
		}
		if page >= maxPages {
			return nil, fmt.Errorf("acpexcludedreport: project search still reports more pages after %d pages; stopping", maxPages)
		}
		offset += PageSize
	}
	if dropped > 0 {
		slog.Warn("acpexcludedreport: entity-service returned projects without the exclusion flag; they were left out (is the search filter deployed?)",
			"dropped", dropped)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	return out, nil
}

// Reason texts. The cell is deterministic plain text; the report never
// stores a reason, it is derived at send time.
const (
	reasonNotRecorded    = "Reason not recorded"
	reasonNeverSuspended = "Never suspended"
)

// suspensionTracks are the tracks of suspensionProcessState, in the order a
// reason lists them, with the label each gets.
var suspensionTracks = []struct {
	key, label string
}{
	{"based_on_subscription_end_date", "subscription end date"},
	{"based_on_due_invoices", "unpaid invoice"},
	{"based_on_compliance", "compliance"},
}

// Reason derives the "Suspended reason" cell of a flagged project: the LAST
// suspension recorded in its closure process record, whatever state the
// project is in now. A reopened project keeps its record, so an Open project
// still shows why it was suspended. The overall closureState is not read.
//
// Mapping:
//
//  1. A track is suspended when its section of suspensionProcessState
//     (based_on_subscription_end_date, based_on_due_invoices,
//     based_on_compliance) has event_type "suspend" or actionSuspendProject
//     "SUCCESSFUL" (what persists after a reopen) and its actionSuspendProject
//     is not "FAILED", or when its per-track
//     closure state column (endDateClosureState, invoiceDueDateClosureState,
//     complianceViolationClosureState) is Suspended or Closed, any case. A
//     "suspend_notice" is a notice, not a suspension.
//  2. One or more suspended tracks: "Suspended: " plus their labels, in the
//     order subscription end date, unpaid invoice, compliance, joined with
//     ", ". When suspended tracks carry a suspended_on date (YYYY-MM-DD), only
//     those with the latest date are kept among the dated ones; a suspended
//     track with no date is kept too (nothing says it is older).
//  3. No suspended track, and the record is a non-empty JSON object:
//     "Never suspended".
//  4. No suspended track, and the record is empty, null, "{}" or not a JSON
//     object: "Reason not recorded".
func Reason(endDateState, invoiceState, complianceState *string, state json.RawMessage) string {
	columns := []*string{endDateState, invoiceState, complianceState}
	var sections map[string]json.RawMessage
	if len(state) > 0 {
		// An unparseable blob leaves sections nil: the columns still count.
		_ = json.Unmarshal(state, &sections)
	}
	type hit struct{ label, on string }
	var hits []hit
	latest := ""
	for i, tr := range suspensionTracks {
		suspended, on := sectionSuspended(sections[tr.key])
		if !suspended && !columnSuspended(columns[i]) {
			continue
		}
		hits = append(hits, hit{tr.label, on})
		if on > latest {
			latest = on
		}
	}
	var found []string
	for _, h := range hits {
		if h.on != "" && h.on < latest {
			continue
		}
		found = append(found, h.label)
	}
	switch {
	case len(found) > 0:
		return "Suspended: " + strings.Join(found, ", ")
	case len(sections) > 0:
		return reasonNeverSuspended
	}
	return reasonNotRecorded
}

// columnSuspended is true for a per-track closure state of Suspended or
// Closed (the end-date suspension has been recorded as either).
func columnSuspended(s *string) bool {
	if s == nil {
		return false
	}
	v := strings.TrimSpace(*s)
	return strings.EqualFold(v, "Suspended") || strings.EqualFold(v, "Closed")
}

// sectionSuspended reports whether one track's section records a suspension,
// and its suspended_on date when it has a valid YYYY-MM-DD one, else "".
func sectionSuspended(raw json.RawMessage) (bool, string) {
	if len(raw) == 0 {
		return false, ""
	}
	var sec struct {
		EventType            string `json:"event_type"`
		ActionSuspendProject string `json:"actionSuspendProject"`
		SuspendedOn          string `json:"suspended_on"`
	}
	if err := json.Unmarshal(raw, &sec); err != nil {
		return false, ""
	}
	// A suspend whose action failed is not a suspension (the legacy-saved
	// shape; suspensionstate.SuspensionCompleted reads it the same way). The
	// per-track column can still make the track suspended: see Reason.
	if sec.ActionSuspendProject == "FAILED" {
		return false, ""
	}
	if sec.EventType != "suspend" && sec.ActionSuspendProject != "SUCCESSFUL" {
		return false, ""
	}
	on := sec.SuspendedOn
	if _, err := time.Parse("2006-01-02", on); err != nil {
		on = ""
	}
	return true, on
}
