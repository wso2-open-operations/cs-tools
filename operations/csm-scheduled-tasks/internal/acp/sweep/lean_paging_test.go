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
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// Rows entering and leaving a filtered listing while its pages are read.

// overdueData has one project, link, opportunity and overdue invoice per
// index, so the listings are in index order.
func overdueData(n int) *fkData {
	d := &fkData{accounts: map[string]*fkAccount{"a": {id: "a", customer: true, managerEmail: "am@example.com", businessContact: true}}, opps: map[string]*fkOpp{}}
	for i := range n {
		id, opp := fmt.Sprintf("prj-%04d", i), fmt.Sprintf("opp-%04d", i)
		d.opps[opp] = &fkOpp{id: opp, stage: fkStr(closedWonStage), eula: fkStr("3.4"), eulaDecimal: fkStr("3.4")}
		d.projects = append(d.projects, &fkProject{id: id, account: "a", subType: "subscription", start: day(-800), end: day(400)})
		d.links = append(d.links, &fkLink{id: fmt.Sprintf("lnk-%04d", i), project: id, opp: opp})
		d.invoices = append(d.invoices, &fkInvoice{id: fmt.Sprintf("inv-%04d", i), opp: opp, name: fkStr("US0001"), due: dayString(-2), issued: dayString(-90)})
	}
	return d
}

func handled(run fkRun, projectID string) bool {
	return strings.Contains(strings.Join(run.server.events, "\n"), projectID)
}

// One row leaves the page already read and another enters further on, between
// two page reads: the total is unchanged and no row repeats, but a row in
// between moves onto the page already read. Its project is overdue and must
// still be handled.
func TestLeanReadsRowsMovingBetweenPages(t *testing.T) {
	for _, listing := range []string{"invoices", "links"} {
		t.Run(listing, func(t *testing.T) {
			logs := captureLogs(t)
			data := overdueData(60)
			data.invoices[59].paid = dayString(-1)
			server := &fkServer{data: data}
			moved := false
			server.fault = func(key string, offset int, page map[string]any) (map[string]any, error) {
				if key == listing && offset == 0 && !moved {
					moved = true
					data.invoices[0].paid = dayString(-1)
					data.invoices[59].paid = nil
				}
				return page, nil
			}
			run := runFake(server, true, fkOptions{})
			for i := 1; i < 60; i++ {
				if id := fmt.Sprintf("prj-%04d", i); !handled(run, id) {
					t.Errorf("%s has an overdue invoice and was not handled", id)
				}
			}
			// Only the links decide who is skipped, but either listing moving
			// makes the snapshot unusable.
			if !strings.Contains(logs.String(), "the listing moved between pages") {
				t.Errorf("no fallback warning: %s", logs.String())
			}
		})
	}
}

// The service counts in a separate query, which can be older than the page: a
// row added since pushes the last one past a full last page while total and
// hasMore say there is no more.
func TestLeanReadsCountOlderThanPage(t *testing.T) {
	quiet(t)
	data := overdueData(pageSize + 1)
	added := data.links[10]
	data.links = slices.Delete(data.links, 10, 11) // 50 links when counted
	server := &fkServer{data: data}
	raced := false
	server.fault = func(key string, offset int, page map[string]any) (map[string]any, error) {
		if key != "links" || offset != 0 || raced {
			return page, nil
		}
		raced = true
		data.links = slices.Insert(data.links, 10, added)
		var seen []any
		for _, l := range data.links[:pageSize] {
			seen = append(seen, map[string]any{"id": l.id, "project": ref(l.project), "opportunity": ref(l.opp)})
		}
		page["links"] = seen // the newer rows, the older total and hasMore
		return page, nil
	}
	run := runFake(server, true, fkOptions{})
	if last := fmt.Sprintf("prj-%04d", pageSize); !handled(run, last) {
		t.Errorf("%s has an overdue invoice and was not handled", last)
	}
}

// Random rows enter and leave between every page read. Either the snapshot is
// unusable, or it holds every project whose link matched at every page read.
func TestLeanReadsSnapshotUnderChurn(t *testing.T) {
	quiet(t)
	var usable, unusable, changedAndUsable int
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 13))
		data := overdueData(60 + r.IntN(150))
		for _, inv := range data.invoices {
			if chance(r, 20) {
				inv.paid = dayString(-1)
			}
		}
		throughout := map[string]bool{}
		for i, inv := range data.invoices {
			if inv.paid == nil {
				throughout[data.links[i].project] = true
			}
		}
		changed := false
		flip := func(i int) {
			inv := data.invoices[i]
			changed = true
			if inv.paid == nil {
				inv.paid = dayString(-1)
				delete(throughout, data.links[i].project)
			} else {
				inv.paid = nil
			}
		}
		server := &fkServer{data: data}
		server.fault = func(key string, _ int, page map[string]any) (map[string]any, error) {
			if key != "links" || !chance(r, 70) {
				return page, nil
			}
			// Mostly one out and one in, which leaves the total as it was.
			var unpaid, paid []int
			for i, inv := range data.invoices {
				if inv.paid == nil {
					unpaid = append(unpaid, i)
				} else {
					paid = append(paid, i)
				}
			}
			for range 1 + r.IntN(2) {
				if len(unpaid) > 0 && len(paid) > 0 {
					a, b := r.IntN(len(unpaid)), r.IntN(len(paid))
					flip(unpaid[a])
					flip(paid[b])
					unpaid, paid = slices.Delete(unpaid, a, a+1), slices.Delete(paid, b, b+1)
				}
			}
			return page, nil
		}
		// The page reply is cut before fault runs, so a change shows from the
		// next page on.
		snapshot, err := readUnpaidSnapshot(context.Background(), server)
		if err != nil {
			unusable++
			continue
		}
		usable++
		if changed {
			changedAndUsable++
		}
		// A change after the last page read is not the snapshot's to see, and
		// only removes from throughout.
		for id := range throughout {
			if !snapshot.unpaidProjects[id] {
				raw, _ := json.Marshal(throughout)
				t.Fatalf("seed %d: %s matched at every page and is not in the snapshot (%s)", seed, id, raw)
			}
		}
	}
	t.Logf("usable %d (%d of them changed while listing), unusable %d", usable, changedAndUsable, unusable)
	if changedAndUsable == 0 || unusable == 0 {
		t.Fatal("the churn did not exercise both outcomes")
	}
}
