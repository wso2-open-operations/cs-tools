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

import (
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func quiet(t *testing.T) {
	t.Helper()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
}

// actionKinds counts what a run did, by kind.
func actionKinds(run fkRun, into map[string]int) {
	for _, e := range run.server.events {
		switch {
		case strings.HasPrefix(e, "salesforce"):
			into["salesforce suspend"]++
		case strings.HasPrefix(e, "write"):
			switch {
			case strings.Contains(e, `"endDateClosureState"`):
				into["write end date suspension"]++
			case strings.Contains(e, `"invoiceDueDateClosureState"`):
				into["write invoice suspension"]++
			}
			for _, track := range []string{"based_on_subscription_end_date", "based_on_due_invoices"} {
				if strings.Contains(e, `"`+track+`":{"event_type":"open"}`) {
					into["write holding open "+track]++
				}
			}
			if strings.Contains(e, "SKIPPED_OLD") {
				into["write customer email skipped"]++
			}
		case strings.HasPrefix(e, "notice"):
			kind := "internal"
			switch {
			case strings.Contains(e, "No Business Contacts"):
				kind = "no business contact"
			case strings.Contains(e, "Overdue Project Warning"):
				kind = "overdue warning"
			case strings.Contains(e, "Payment Reminder"):
				kind = "customer invoice"
			case strings.Contains(e, "Upcoming Project Suspension"):
				kind = "customer end date"
			case strings.Contains(e, "Project Suspension Notice - "):
				kind = "customer suspended"
			case strings.Contains(e, "due invoice") || strings.Contains(e, "unpaid invoices"):
				kind = "internal invoice"
			}
			window := e[strings.Index(e, `"Window":`):]
			window = window[:strings.IndexAny(window, ",}")]
			into["notice "+kind+" "+window]++
		}
	}
	into["failures"] += len(run.result.Failures)
	into["skipped"] += len(run.result.Skipped)
	into["result filtered"] += run.result.ProjectsFiltered + run.result.ProjectsFilteredStatus + run.result.ProjectsFilteredNoStatus + run.result.ProjectsFilteredPartner + run.result.ProjectsFilteredOverridden
	into["result excluded"] += run.result.ProjectsExcluded
	into["result not evaluated by limit"] += run.result.NotEvaluatedByLimit
	if run.err != nil {
		into["run stopped"]++
	}
}

func count(requests []string, kind string) (n int) {
	for _, r := range requests {
		if r == kind {
			n++
		}
	}
	return n
}

func seeds() uint64 {
	if v, err := strconv.ParseUint(os.Getenv("LEAN_SEEDS"), 10, 64); err == nil {
		return v
	}
	return 600
}

// TestLeanReadsEquivalence runs each random dataset with lean reads off and on
// over several consecutive weekdays, each run seeing what its own earlier runs
// wrote, and requires the same notices, writes (in order) and results.
func TestLeanReadsEquivalence(t *testing.T) {
	quiet(t)
	kinds := map[string]int{}
	var runs, getsOff, getsOn, reachedPages int
	for seed := range seeds() {
		r := rand.New(rand.NewPCG(seed, 7))
		maxProjects := pick(r, 5, 20, 20, 60, 130)
		data := genData(r, maxProjects)
		off := &fkServer{data: data.clone(), refuse400: map[string]bool{}, down503: map[string]bool{}, sfFails: map[string]bool{}, sendFails: map[string]bool{}}
		for _, p := range data.projects {
			off.refuse400[p.id] = chance(r, 2)
			off.sfFails[p.id] = chance(r, 2)
			off.sendFails[p.id] = chance(r, 2)
			off.down503[p.id] = chance(r, 1) && chance(r, 30)
		}
		on := *off
		on.data = data.clone()
		opts := fkOptions{excluded: map[string]bool{}, limit: pick(r, 0, 0, 0, 1, 3, 10), dryRun: chance(r, 10)}
		if chance(r, 20) {
			opts.excluded[data.projects[r.IntN(len(data.projects))].id] = true
		}
		if chance(r, 5) {
			opts.projectID = data.projects[r.IntN(len(data.projects))].id
		}
		for i, ahead := range []int{0, 1, 2, 8, 30} {
			opts.now = fkNow.AddDate(0, 0, ahead)
			off.events, on.events, off.requests, on.requests = nil, nil, nil, nil
			a, b := runFake(off, false, opts), runFake(&on, true, opts)
			runs++
			if a.outcome() != b.outcome() {
				t.Fatalf("seed %d run %d: lean reads changed the outcome\n--- off\n%s\n--- on\n%s", seed, i, a.outcome(), b.outcome())
			}
			if n := count(off.requests, "snapshot.invoices") + count(off.requests, "snapshot.links"); n != 0 {
				t.Fatalf("seed %d: lean reads off made %d snapshot requests", seed, n)
			}
			if count(on.requests, "snapshot.invoices") > 1 && count(on.requests, "snapshot.links") > 1 {
				reachedPages++
			}
			getsOff += count(off.requests, "projects.get")
			getsOn += count(on.requests, "projects.get")
			actionKinds(a, kinds)
		}
	}
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		t.Logf("%7d  %s", kinds[k], k)
	}
	t.Logf("datasets %d, run pairs %d, project re-reads off %d on %d, run pairs with multi-page snapshots %d",
		seeds(), runs, getsOff, getsOn, reachedPages)
	if getsOn >= getsOff || reachedPages == 0 {
		t.Fatalf("lean reads were not exercised")
	}
	want := []string{"salesforce suspend", "write end date suspension", "write invoice suspension",
		"write holding open based_on_subscription_end_date", "write holding open based_on_due_invoices", "write customer email skipped",
		"notice overdue warning \"Window\":7", "notice customer end date \"Window\":15", "notice customer end date \"Window\":7",
		"notice customer suspended \"Window\":0", "notice customer invoice \"Window\":15", "notice customer invoice \"Window\":7", "notice no business contact \"Window\":0",
		"failures", "skipped", "run stopped", "result not evaluated by limit", "result filtered", "result excluded"}
	for _, w := range []int{0, 7, 15, 30, 60, 90} {
		want = append(want, fmt.Sprintf("notice internal \"Window\":%d", w), fmt.Sprintf("notice internal invoice \"Window\":%d", w))
	}
	for _, k := range want {
		if kinds[k] == 0 && !slices.Contains([]string{}, k) {
			t.Errorf("the generator produced no %q: equivalence is not shown for it", k)
		}
	}
}
