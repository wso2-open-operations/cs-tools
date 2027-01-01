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

package sweep

// Runs with bulk reads off and on over the same generated data must send,
// write, count, fail and log the same, run after run on the records the
// earlier runs changed. ACP_BULK_SEEDS sets how many datasets (default 600),
// ACP_BULK_FIRST_SEED the first one.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
)

// scenario is the settings of one sequence of runs, drawn from the seed.
type scenario struct {
	dryRun, logOnly, allowExternal bool
	limit, grace, emailMax         int
	excluded                       map[string]bool
	excludedTypes                  map[string]bool
	standing                       []string
	times                          []time.Time
}

func newScenario(seed uint64) scenario {
	r := rand.New(rand.NewPCG(seed, 0xfeed))
	s := scenario{dryRun: chance(r, 15), allowExternal: chance(r, 50), grace: pick(r, 0, 1, 7, 7, 7), emailMax: pick(r, 0, 30, 30, 5),
		excluded: map[string]bool{}}
	s.logOnly = s.dryRun && chance(r, 60)
	if chance(r, 30) {
		s.limit = 1 + r.IntN(4)
	}
	if chance(r, 15) {
		s.excluded[fmt.Sprintf("prj-%03d", (r.IntN(10)*37)%101)] = true
	}
	if chance(r, 10) {
		s.excludedTypes = map[string]bool{}
	}
	if chance(r, 40) {
		s.standing = []string{"lifecycle@wso2.com"}
	}
	now := worldBase.AddDate(0, 0, pick(r, 0, 0, 1, 3, -2))
	for range 1 + r.IntN(6) {
		now = now.Add(time.Duration(r.IntN(24)) * time.Hour / 6)
		s.times = append(s.times, now)
		now = now.AddDate(0, 0, pick(r, 0, 1, 1, 2, 7, 8, 15, 30, 61))
	}
	return s
}

type runOutcome struct {
	result Result
	text   string // result and error
	logs   string
}

// runWorld runs the sweep once on w, with bulk reads through bulk when not nil.
func runWorld(w *world, s scenario, now time.Time, bulk BulkReader) runOutcome {
	var logs bytes.Buffer
	handler := slog.NewTextHandler(&logs, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	defer slog.SetDefault(previous)

	var updater projectUpdater = NewWriter(w, w)
	if s.dryRun {
		updater = &DryRunProjectUpdater{}
	}
	var ntf notifier = &notify.EmailNotifier{Sender: w, Logger: slog.Default(), AllowNonWSO2Recipients: s.allowExternal, StandingRecipients: s.standing}
	if s.logOnly {
		ntf = &notify.LoggingNotifier{Logger: slog.Default()}
	}
	grace, emailMax := s.grace, s.emailMax
	result, err := RunWith(context.Background(), w, CSMOnlyDetails(w, w), updater, ntf, now, "", s.excluded,
		Options{Limit: s.limit, OverdueGraceDays: &grace, CustomerEmailMaxOverdueDays: &emailMax, ExcludedTypes: s.excludedTypes, Bulk: bulk})
	return runOutcome{result: result, text: fmt.Sprintf("%+v err=%v", result, err), logs: logs.String()}
}

func withoutBulkLine(logs string) string {
	var kept []string
	for line := range strings.SplitSeq(logs, "\n") {
		// An empty listing is checked against the per-item one, with a warning.
		if !strings.Contains(line, "acp: bulk reads done") && !strings.Contains(line, "no open project listed") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func envInt(name string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return fallback
}

type tally struct {
	runs, evaluated                                           int
	emails, patches, suspensions, resets, warnings, limited   int
	failures, dataErrors, filtered, liveReadsOn, liveReadsOff int
	differences                                               int
}

// compare runs seed's scenario with bulk reads off and on and returns what
// differs, "" when nothing does.
func compare(seed uint64, t *tally) string {
	s := newScenario(seed)
	off, on := newWorld(seed), newWorld(seed)
	for n, now := range s.times {
		off.trace, on.trace = nil, nil
		off.calls, on.calls = map[string]int{}, map[string]int{}
		on.read = map[string]bool{}
		nothingOpen := len(off.listedOpen()) == 0
		a := runWorld(off, s, now, nil)
		b := runWorld(on, s, now, on)
		where := fmt.Sprintf("seed %d run %d at %s (dry=%v limit=%d)", seed, n+1, now.Format("2006-01-02"), s.dryRun, s.limit)
		switch {
		case strings.Join(off.trace, "\n") != strings.Join(on.trace, "\n"):
			return where + ": sends and writes differ\noff:\n" + clip(strings.Join(off.trace, "\n")) + "\non:\n" + clip(strings.Join(on.trace, "\n"))
		case a.text != b.text:
			return where + ": results differ\noff: " + a.text + "\non:  " + b.text
		case off.dump() != on.dump():
			return where + ": records differ\noff:\n" + off.dump() + "on:\n" + on.dump()
		case withoutBulkLine(a.logs) != withoutBulkLine(b.logs):
			return where + ": logs differ\noff:\n" + clip(a.logs) + "\non:\n" + clip(b.logs)
		}
		if !nothingOpen && on.calls["POST /projects/search"] != 0 {
			return where + ": the per-item listing ran with bulk reads on\n" + b.logs
		}
		// Every PATCH and Salesforce write of the run is of a project that was
		// read live in it.
		for _, line := range on.trace {
			if fields := strings.Fields(line); fields[0] == "PATCH" && !on.read[fields[1]] {
				return where + ": write without a live read: " + line
			}
		}
		if t != nil {
			t.runs++
			t.evaluated += b.result.ProjectsEvaluated
			t.filtered += b.result.ProjectsFiltered + b.result.ProjectsFilteredOverridden + b.result.ProjectsFilteredStatus + b.result.ProjectsFilteredNoStatus + b.result.ProjectsFilteredPartner
			t.warnings += b.result.ProjectsOverdueWarned
			t.failures += len(b.result.Failures)
			t.dataErrors += len(b.result.Skipped)
			if b.result.NotEvaluatedByLimit > 0 {
				t.limited++
			}
			for _, line := range on.trace {
				switch {
				case strings.HasPrefix(line, "EMAIL"):
					t.emails++
				case strings.HasPrefix(line, "PATCH"):
					t.patches++
					if strings.Contains(line, `"event_type":"open"`) {
						t.resets++
					}
				case strings.HasPrefix(line, "SALESFORCE"):
					t.suspensions++
				}
			}
			t.liveReadsOn += on.calls["GET /projects/{id}"]
			t.liveReadsOff += off.calls["GET /projects/{id}"]
		}
	}
	return ""
}

func clip(s string) string {
	if len(s) > 4000 {
		return s[:4000] + "..."
	}
	return s
}

func TestBulkReadsMakeNoDifference(t *testing.T) {
	seeds, first := envInt("ACP_BULK_SEEDS", 600), envInt("ACP_BULK_FIRST_SEED", 1)
	var got tally
	for seed := first; seed < first+seeds; seed++ {
		if diff := compare(uint64(seed), &got); diff != "" {
			t.Error(diff)
			if got.differences++; got.differences == 5 {
				break
			}
		}
	}
	t.Logf("%d datasets: %+v", seeds, got)
	// The generator must keep reaching what the comparison is for.
	for what, n := range map[string]int{"emails": got.emails, "patches": got.patches, "suspensions": got.suspensions, "resets": got.resets,
		"overdue warnings": got.warnings, "runs at the daily limit": got.limited, "failures": got.failures, "data errors": got.dataErrors,
		"filtered projects": got.filtered} {
		if n < seeds/60 {
			t.Errorf("only %d %s over %d datasets", n, what, seeds)
		}
	}
	if got.liveReadsOn >= got.liveReadsOff {
		t.Errorf("live project reads: %d with bulk reads, %d without", got.liveReadsOn, got.liveReadsOff)
	}
}
