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
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sort"
	"testing"
)

// portfolio is shaped like a large one: 780 open projects, about 8 linked
// opportunities each, about 20% with an unpaid invoice, most end dates far
// off. closedWonPercent is how many opportunities are invoice-eligible (only
// those have their invoices searched).
func portfolio(closedWonPercent int) *fkData {
	r := rand.New(rand.NewPCG(42, 1))
	d := &fkData{accounts: map[string]*fkAccount{}, opps: map[string]*fkOpp{}}
	for i := range 500 {
		id := fmt.Sprintf("acc-%03d", i)
		d.accounts[id] = &fkAccount{id: id, customer: true, managerEmail: "am@example.com", businessContact: true}
	}
	for i := range 780 {
		p := &fkProject{id: fmt.Sprintf("prj-%04d", i), account: fmt.Sprintf("acc-%03d", i%500), subType: "subscription", start: day(-800)}
		switch {
		case chance(r, 12): // within a notice window, already noticed
			p.end = day(pick(r, 20, 45, 75))
			p.state = `{"based_on_subscription_end_date":{"event_type":"15_days_notice"}}`
		case chance(r, 3): // due for something
			p.end = day(pick(r, 90, 60, 30, -3))
		default:
			p.end = day(100 + r.IntN(600))
		}
		d.projects = append(d.projects, p)
		unpaid := chance(r, 20)
		n := 6 + r.IntN(5)
		for k := range n {
			opp := fmt.Sprintf("opp-%04d-%02d", i, k)
			stage := "40 - Proposal"
			if chance(r, closedWonPercent) || (unpaid && k == 0) {
				stage = closedWonStage
			}
			d.opps[opp] = &fkOpp{id: opp, stage: fkStr(stage), eula: fkStr("3.4"), eulaDecimal: fkStr("3.4")}
			d.links = append(d.links, &fkLink{id: fmt.Sprintf("lnk-%04d-%02d", i, k), project: p.id, opp: opp})
			inv := &fkInvoice{id: fmt.Sprintf("inv-%04d-%02d", i, k), opp: opp, due: dayString(150), issued: dayString(100), paid: dayString(-3)}
			if unpaid && k == 0 {
				inv.paid = nil
				if chance(r, 2) {
					inv.due = dayString(30)
				}
			}
			d.invoices = append(d.invoices, inv)
		}
	}
	return d
}

// TestLeanReadsRequestCounts counts the reads of one dry run, off and on.
func TestLeanReadsRequestCounts(t *testing.T) {
	quiet(t)
	for _, closedWon := range []int{100, 60} {
		data := portfolio(closedWon)
		var totals [2]int
		var kinds [2]map[string]int
		var runs [2]fkRun
		for i, lean := range []bool{false, true} {
			runs[i] = runFake(&fkServer{data: data.clone()}, lean, fkOptions{dryRun: true})
			kinds[i] = map[string]int{}
			for _, r := range runs[i].server.requests {
				kinds[i][r]++
				totals[i]++
			}
		}
		if runs[0].outcome() != runs[1].outcome() {
			t.Fatal("outcomes differ")
		}
		names := map[string]bool{}
		for _, k := range kinds {
			for n := range k {
				names[n] = true
			}
		}
		sorted := []string{}
		for n := range names {
			sorted = append(sorted, n)
		}
		sort.Strings(sorted)
		t.Logf("%d%% of opportunities Closed Won: acted %d", closedWon, runs[0].result.ProjectsActed)
		for _, n := range sorted {
			t.Logf("  %-24s off %6d  on %6d", n, kinds[0][n], kinds[1][n])
		}
		t.Logf("  %-24s off %6d  on %6d", "TOTAL", totals[0], totals[1])

		// What skipping opportunities with no unpaid invoice inside the full
		// path would still save (not done): their GET, and their invoice
		// search when eligible.
		unpaidOpp := map[string]bool{}
		for _, inv := range data.invoices {
			if inv.paid == nil {
				unpaidOpp[inv.opp] = true
			}
		}
		full := map[string]bool{}
		lean := &leanRun{unpaidProjects: map[string]bool{}}
		for _, l := range data.links {
			if unpaidOpp[l.opp] {
				lean.unpaidProjects[l.project] = true
			}
		}
		server := &fkServer{data: data}
		for _, p := range data.projects {
			var listed project
			decodeInto(t, server.projectJSON(p, true), &listed)
			full[p.id] = lean.needsFullRead(listed, fkNow)
		}
		saved := 0
		for _, l := range data.links {
			if full[l.project] && !unpaidOpp[l.opp] {
				saved++
				if *data.opps[l.opp].stage == closedWonStage {
					saved++
				}
			}
		}
		t.Logf("  projects read in full %d; a further opportunity skip would save %d of %d", lean.read, saved, totals[1])
		if totals[1]*2 > totals[0] {
			t.Errorf("lean reads saved less than half: %d against %d", totals[1], totals[0])
		}
	}
}

func decodeInto(t *testing.T, v any, into any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(raw, into)
	}
	if err != nil {
		t.Fatal(err)
	}
}
