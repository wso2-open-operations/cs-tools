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

package service

// The smart incident creator's retries, its two loops, the trust boundary at the AI service and the retention purge.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/smartincident"
)

func twoGroups() smartincident.Result {
	return smartincident.Result{Groups: []smartincident.Group{
		{Title: "First", AlertIDs: []string{"a1", "a2"}},
		{Title: "Second", AlertIDs: []string{"a3", "a4"}},
	}}
}

// R1: a create that keeps failing is tried again later, a minute doubling per attempt; on the window's last attempt
// the window is recorded FAILED with its error, the groups already raised keeping their incidents. The model is asked
// once.
func TestACreateThatKeepsFailingFailsTheWindowOnItsLastAttempt(t *testing.T) {
	repo := newFakeSmartRepo()
	ai := &fakeAnalyser{res: twoGroups()}
	incidents := &fakeSmartIncidents{repo: repo, failOn: map[string]bool{}}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents)
	now := sw0.Add(10 * time.Minute)

	for _, tc := range []struct {
		attempt int
		retry   time.Duration
	}{{1, time.Minute}, {2, 2 * time.Minute}} {
		incidents.failOn["Second"] = true
		repo.due = dueWindow(tc.attempt)
		repo.windowAll = fourTypes()
		if _, err := w.FlushOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := repo.releasedAt[len(repo.releasedAt)-1]; !got.Equal(now.Add(tc.retry)) {
			t.Errorf("attempt %d: retry at %v, want %v", tc.attempt, got, now.Add(tc.retry))
		}
	}
	if len(repo.completed) != 0 {
		t.Fatalf("completed %+v before the last attempt", repo.completed)
	}

	incidents.failOn["Second"] = true
	repo.due = dueWindow(3)
	repo.windowAll = fourTypes()
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 2 || len(repo.completed) != 1 {
		t.Fatalf("released %v completed %d: the last attempt must close the window", repo.released, len(repo.completed))
	}
	res := repo.completed[0]
	if res.Outcome != domain.SmartOutcomeFailed || !strings.Contains(res.LastError, "create smart incident") {
		t.Errorf("outcome %s, last error %q; want FAILED with the create's error", res.Outcome, res.LastError)
	}
	if len(res.Incidents) != 2 || res.Incidents[0].IncidentID != "smart-inc-1" || res.Incidents[1].IncidentID != "" {
		t.Errorf("records %+v; want First with its incident, Second without", res.Incidents)
	}
	if ai.calls != 1 || len(incidents.creates) != 1 {
		t.Errorf("model asked %d times, %d incidents created; want 1 and 1 (First, found by its tag after)", ai.calls, len(incidents.creates))
	}
}

// R2: the wait before a window's next attempt doubles from a minute, at most 30 minutes.
func TestRetryDelayDoublesAndIsCapped(t *testing.T) {
	for attempts, want := range map[int]time.Duration{0: time.Minute, 1: time.Minute, 2: 2 * time.Minute, 3: 4 * time.Minute,
		6: 30 * time.Minute, 50: 30 * time.Minute} {
		if got := smartRetryDelay(attempts); got != want {
			t.Errorf("attempt %d: %v, want %v", attempts, got, want)
		}
	}
}

// R3: a group needs two firing alert types. One firing type with a resolving one is covered by its default incident;
// the resolving type still goes with a group that has two firing types.
func TestAGroupNeedsTwoFiringTypes(t *testing.T) {
	window := []domain.SmartAlert{
		smartAlert("a1", "checkout-api", "prod", "db", "critical", 0),
		smartAlert("a2", "checkout-api", "prod", "http", "major", 10*time.Second),
		smartAlert("a3", "checkout-api", "prod", "cache", "major", 20*time.Second),
		smartAlert("r3", "checkout-api", "prod", "cache", "ok", 30*time.Second),
	}
	for _, tc := range []struct {
		name    string
		groups  []smartincident.Group
		outcome string
		members []string
	}{
		{"one firing and one resolving", []smartincident.Group{{Title: "G", AlertIDs: []string{"a1", "a3"}}, {Title: "H", AlertIDs: []string{"a2"}}},
			domain.SmartOutcomeNoGroup, nil},
		{"two firing and one resolving", []smartincident.Group{{Title: "G", AlertIDs: []string{"a1", "a2", "a3"}}},
			domain.SmartOutcomeCreated, []string{"a1", "a2", "a3", "r3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.due = dueWindow(1)
			repo.windowAll = window
			incidents := &fakeSmartIncidents{repo: repo}
			ai := &fakeAnalyser{res: smartincident.Result{Groups: tc.groups}}
			if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			res := repo.completed[0]
			if res.Outcome != tc.outcome {
				t.Fatalf("outcome %s, want %s", res.Outcome, tc.outcome)
			}
			var ids []string
			for _, r := range res.Incidents {
				for _, m := range r.Members {
					ids = append(ids, m.AlertID)
				}
			}
			if !slices.Equal(ids, tc.members) || len(incidents.creates) != len(res.Incidents) {
				t.Errorf("members %v (%d created), want %v", ids, len(incidents.creates), tc.members)
			}
		})
	}
}

// R4: a shutdown during the analysis neither retries nor falls back, even on the last attempt: the window is given
// back, claimable at once, without counting the attempt. A shutdown during a create does the same.
func TestAShutdownGivesTheWindowBackUndecided(t *testing.T) {
	for _, tc := range []struct {
		name string
		ai   *fakeAnalyser
		fail map[string]bool
	}{
		{"during the analysis", &fakeAnalyser{err: context.Canceled}, nil},
		{"during a create", &fakeAnalyser{res: twoGroups()}, map[string]bool{"First": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.due = dueWindow(3)
			repo.windowAll = fourTypes()
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, tc.ai, &fakeSmartIncidents{repo: repo, failOn: tc.fail}).FlushOnce(ctx)
			if !errors.Is(err, errSmartInterrupted) {
				t.Errorf("err %v, want errSmartInterrupted", err)
			}
			if len(repo.completed) != 0 || len(repo.released) != 0 || !slices.Equal(repo.interrupted, []string{"win-1"}) {
				t.Errorf("completed %+v released %v interrupted %v; want only the window given back", repo.completed, repo.released, repo.interrupted)
			}
		})
	}
}

// R5: the AI service is a trust boundary. The title is one plain line no longer than a subject (an empty one gets the
// window's); the other text loses control characters; an alert id outside the window, a repeated one or one already
// grouped is dropped; root causes are ranked by their place, with a confidence of 0 to 100 and evidence from the
// window only, and one with no description is dropped.
func TestModelTextIsCleanedAndCheckedBeforeItIsStored(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = fourTypes()
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "Orders\nDB\x00 ‮ saturated", Summary: "line one\nline\x00 two\x07", Reasoning: strings.Repeat("r", 5000),
			AlertIDs: []string{"a1", "a1", "not-in-window", "a2"},
			RootCauses: []smartincident.RootCause{
				{Rank: 2, Description: "second\x00", ConfidenceScore: 150, Evidence: []string{"a2", "x", "a2"}},
				{Rank: 2, Description: "first", ConfidenceScore: -5, Evidence: []string{"a1"}},
				{Rank: 1, Description: "  ", ConfidenceScore: 50},
			}},
		{Title: strings.Repeat("t", 300), AlertIDs: []string{"a2", "a3", "a4"}},
		{Title: "\n\t", AlertIDs: []string{"a3", "a4"}},
	}}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeShadow, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	recs := repo.completed[0].Incidents
	if len(recs) != 2 {
		t.Fatalf("%d records, want 2 (the third group's types are already grouped): %+v", len(recs), recs)
	}
	r0, r1 := recs[0], recs[1]
	if r0.Title != "Orders DB saturated" || r0.Summary != "line one\nline two" || len([]rune(r0.Reasoning)) != smartIncidentTextRunes {
		t.Errorf("first: title %q summary %q reasoning %d runes", r0.Title, r0.Summary, len([]rune(r0.Reasoning)))
	}
	var ids []string
	for _, m := range r0.Members {
		ids = append(ids, m.AlertID)
	}
	if !slices.Equal(ids, []string{"a1", "a2"}) {
		t.Errorf("first members %v, want a1 a2", ids)
	}
	want := []domain.SmartRootCause{
		{Rank: 1, Description: "second", ConfidenceScore: 100, EvidenceAlertIDs: []string{"a2"}},
		{Rank: 2, Description: "first", ConfidenceScore: 0, EvidenceAlertIDs: []string{"a1"}},
	}
	if len(r0.RootCauses) != 2 || r0.RootCauses[0].Description != want[0].Description || r0.RootCauses[0].Rank != 1 ||
		r0.RootCauses[0].ConfidenceScore != 100 || !slices.Equal(r0.RootCauses[0].EvidenceAlertIDs, want[0].EvidenceAlertIDs) ||
		r0.RootCauses[1].Rank != 2 || r0.RootCauses[1].ConfidenceScore != 0 || !slices.Equal(r0.RootCauses[1].EvidenceAlertIDs, want[1].EvidenceAlertIDs) {
		t.Errorf("root causes %+v, want %+v", r0.RootCauses, want)
	}
	if len([]rune(r1.Title)) != maxWorkItemSubjectChars || r1.GroupIndex != 1 {
		t.Errorf("second: title %d runes, index %d; want %d and 1", len([]rune(r1.Title)), r1.GroupIndex, maxWorkItemSubjectChars)
	}

	// An empty title gets the window's.
	repo = newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = fourTypes()
	ai = &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{{Title: "\n\t​", AlertIDs: []string{"a3", "a4"}}}}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeShadow, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := repo.completed[0].Incidents[0].Title; got != "checkout-api prod: 2 alerts" {
		t.Errorf("empty title became %q", got)
	}
}

// R6: assignment reads from two windows before the last assignment when that is earlier than usual (the worker was
// stopped), at most an hour further back than usual.
func TestAssignReadsBackToTheLastAssignment(t *testing.T) {
	now := sw0.Add(10 * time.Minute)
	usual := now.Add(-2*2*time.Minute - smartIncidentGrace)
	for _, tc := range []struct {
		name string
		last time.Time
		want time.Time
	}{
		{"never assigned", time.Time{}, usual},
		{"assigned a minute ago", now.Add(-time.Minute), now.Add(-time.Minute - 4*time.Minute - smartIncidentGrace)},
		{"assigned after now (another clock)", now.Add(time.Minute), usual},
		{"stopped for 20 minutes", now.Add(-20 * time.Minute), now.Add(-20*time.Minute - 4*time.Minute - smartIncidentGrace)},
		{"stopped for 3 hours", now.Add(-3 * time.Hour), usual.Add(-smartIncidentMaxLookback)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.lastAssigned = tc.last
			if err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !repo.since.Equal(tc.want) {
				t.Errorf("since %v, want %v", repo.since, tc.want)
			}
		})
	}
}

// blockingAnalyser holds every analysis until its context ends.
type blockingAnalyser struct{ started chan struct{} }

func (a *blockingAnalyser) Analyse(ctx context.Context, _ smartincident.Request) (smartincident.Result, error) {
	close(a.started)
	<-ctx.Done()
	return smartincident.Result{}, ctx.Err()
}

// R7: assignment has its own loop: it keeps running while an analysis holds the flush loop, and a shutdown gives
// that window back.
func TestAssignmentRunsWhileAnAnalysisIsSlow(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	ai := &blockingAnalyser{started: make(chan struct{})}
	w := NewSmartIncidentCreator(repo, ai, &fakeSmartIncidents{}, SmartIncidentCreatorConfig{Mode: domain.SmartIncidentModeOn,
		Window: 2 * time.Minute, PollInterval: 5 * time.Millisecond, MaxAttempts: 3})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()

	<-ai.started
	passes := repo.assignPasses.Load()
	deadline := time.After(5 * time.Second)
	for repo.assignPasses.Load() < passes+3 {
		select {
		case <-deadline:
			cancel()
			t.Fatalf("assignment ran %d times while the analysis was held; want it to keep running", repo.assignPasses.Load()-passes)
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	<-done
	if !slices.Equal(repo.interrupted, []string{"win-1"}) || len(repo.completed) != 0 {
		t.Errorf("interrupted %v completed %+v; want the window given back", repo.interrupted, repo.completed)
	}
}

// R8: old windows are purged at most once an hour, in batches until a batch is short.
func TestOldWindowsArePurgedHourlyInBatches(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.purged = []int64{smartIncidentPurgeBatch, 5}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{}, &fakeSmartIncidents{})
	now := sw0.Add(10 * time.Minute)
	w.purgeIfDue(context.Background())
	w.purgeIfDue(context.Background())
	if len(repo.purges) != 2 || !repo.purges[0].Equal(now.Add(-smartIncidentRetention)) {
		t.Fatalf("purges %v; want two batches before %v, then nothing within the hour", repo.purges, now.Add(-smartIncidentRetention))
	}
	w.now = func() time.Time { return now.Add(smartIncidentPurgeEvery) }
	w.purgeIfDue(context.Background())
	if len(repo.purges) != 3 {
		t.Errorf("purges %d after an hour, want 3", len(repo.purges))
	}
}
