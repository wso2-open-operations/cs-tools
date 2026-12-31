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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
)

// faultData is a random dataset whose two snapshot listings each need several
// pages.
func faultData(t *testing.T, seed uint64) *fkData {
	t.Helper()
	for s := seed; ; s += 1000 {
		d := genData(rand.New(rand.NewPCG(s, 11)), 130)
		unpaid, onOpp := 0, map[string]bool{}
		for _, i := range d.invoices {
			if i.paid == nil {
				unpaid++
				onOpp[i.opp] = true
			}
		}
		links := 0
		for _, l := range d.links {
			if l.opp != "" && onOpp[l.opp] {
				links++
			}
		}
		if unpaid > 110 && links > 110 {
			// Idle projects, so the snapshot has reads to save.
			for i := range 60 {
				d.projects = append(d.projects, &fkProject{id: fmt.Sprintf("idle-%03d", i), subType: "subscription", end: day(400)})
			}
			return d
		}
	}
}

func withoutSnapshot(requests []string) []string {
	return slices.DeleteFunc(slices.Clone(requests), func(r string) bool { return strings.HasPrefix(r, "snapshot.") })
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	old := slog.Default()
	buf := &bytes.Buffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

func rows(page map[string]any, key string) []map[string]any {
	raw, _ := json.Marshal(page[key])
	var out []map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

type faultFn func(key string, offset int, page map[string]any) (map[string]any, error)

// editRow rewrites the first row of the page at offset.
func editRow(at int, edit func(key string, row map[string]any)) faultFn {
	return func(key string, offset int, page map[string]any) (map[string]any, error) {
		if offset == at {
			r := rows(page, key)
			edit(key, r[0])
			page[key] = r
		}
		return page, nil
	}
}

func parentKeyOf(listKey string) string {
	if listKey == "links" {
		return "project"
	}
	return "opportunity"
}

func failWith(at int, err error) faultFn {
	return func(_ string, offset int, page map[string]any) (map[string]any, error) {
		if offset == at {
			return nil, err
		}
		return page, nil
	}
}

func setAt(at int, field string, value func(page map[string]any) any) faultFn {
	return func(_ string, offset int, page map[string]any) (map[string]any, error) {
		if offset == at || at < 0 {
			if value == nil {
				delete(page, field)
			} else {
				page[field] = value(page)
			}
		}
		return page, nil
	}
}

func plus(n int) func(map[string]any) any {
	return func(p map[string]any) any { return p["total"].(int) + n }
}

// secondPage is the offset of a listing's second page: it starts on the first
// page's last row.
const secondPage = pageSize - 1

func snapshotFaults() map[string]faultFn {
	return map[string]faultFn{
		"older entity-service answers 400": failWith(0, &apierror.Error{StatusCode: 400, Body: "unknown field"}),
		"500":                              failWith(0, &apierror.Error{StatusCode: 500}),
		"500 on the second page":           failWith(secondPage, &apierror.Error{StatusCode: 500}),
		"transport error":                  failWith(secondPage, errors.New("connection reset")),
		"not JSON":                         setAt(secondPage, "__raw", func(map[string]any) any { return "<html>" }),
		"empty object":                     setAt(0, "__raw", func(map[string]any) any { return "{}" }),
		"total missing":                    setAt(-1, "total", nil),
		"total a string":                   setAt(-1, "total", func(map[string]any) any { return "7" }),
		"hasMore missing":                  setAt(0, "hasMore", nil),
		"total too high":                   setAt(-1, "total", plus(1)),
		"total too low":                    setAt(-1, "total", plus(-1)),
		"total changes between pages":      setAt(secondPage, "total", plus(1)),
		"truncated: stops early":           setAt(0, "hasMore", func(map[string]any) any { return false }),
		"truncated: a row missing from a page": func(key string, offset int, page map[string]any) (map[string]any, error) {
			if offset == 0 {
				page[key] = rows(page, key)[1:]
			}
			return page, nil
		},
		"truncated: an empty second page": func(key string, offset int, page map[string]any) (map[string]any, error) {
			if offset == secondPage {
				page[key] = []any{}
			}
			return page, nil
		},
		"a row listed twice": func(key string, offset int, page map[string]any) (map[string]any, error) {
			if offset == 0 {
				r := rows(page, key)
				r[1] = r[0]
				page[key] = r
			}
			return page, nil
		},
		"a row listed twice and the total still matching": func(key string, offset int, page map[string]any) (map[string]any, error) {
			page["total"] = page["total"].(int) + 1
			if offset == 0 {
				r := rows(page, key)
				page[key] = append(r, r[0])
			}
			return page, nil
		},
		"a row repeated beside a matching total": func(key string, offset int, page map[string]any) (map[string]any, error) {
			if page["hasMore"] == false {
				r := rows(page, key)
				page[key] = append(r, r[0])
			}
			return page, nil
		},
		"hasMore a string on the last page": func(_ string, _ int, page map[string]any) (map[string]any, error) {
			if page["hasMore"] == false {
				page["hasMore"] = "no"
			}
			return page, nil
		},
		"a row without an id":       editRow(secondPage, func(_ string, r map[string]any) { delete(r, "id") }),
		"a row with an empty id":    editRow(0, func(_ string, r map[string]any) { r["id"] = "" }),
		"a row without its parent":  editRow(secondPage, func(k string, r map[string]any) { delete(r, parentKeyOf(k)) }),
		"a parent without an id":    editRow(0, func(k string, r map[string]any) { r[parentKeyOf(k)] = map[string]any{"name": "x"} }),
		"a parent that is a string": editRow(0, func(k string, r map[string]any) { r[parentKeyOf(k)] = "x" }),
	}
}

// TestLeanReadsUnusableSnapshotRunsAsOff breaks each listing in every way and
// requires the run to do, and to read, exactly what it does with lean reads
// off, after one WARN.
func TestLeanReadsUnusableSnapshotRunsAsOff(t *testing.T) {
	logs := captureLogs(t)
	newServer := func(d *fkData) *fkServer { return &fkServer{data: d.clone()} }
	faults := snapshotFaults()
	for seed := range uint64(5) {
		data := faultData(t, seed)
		off := runFake(newServer(data), false, fkOptions{})
		healthy := runFake(newServer(data), true, fkOptions{})
		if len(healthy.server.requests) >= len(off.server.requests) {
			t.Fatalf("seed %d: the healthy snapshot saved nothing, so a fallback cannot be told apart", seed)
		}
		check := func(name string, fault faultFn) {
			t.Helper()
			logs.Reset()
			server := newServer(data)
			server.fault = fault
			on := runFake(server, true, fkOptions{})
			if on.outcome() != off.outcome() {
				t.Errorf("seed %d, %s: outcome differs from lean reads off", seed, name)
			}
			if !slices.Equal(withoutSnapshot(on.server.requests), off.server.requests) {
				t.Errorf("seed %d, %s: reads differ from lean reads off (%d, want %d)", seed, name, len(withoutSnapshot(on.server.requests)), len(off.server.requests))
			}
			if n := strings.Count(logs.String(), "level=WARN msg=\"acp: lean reads:"); n != 1 {
				t.Errorf("seed %d, %s: %d fallback warnings, want 1", seed, name, n)
			}
		}
		for _, listing := range []string{"invoices", "links"} {
			for name, fault := range faults {
				check(listing+": "+name, func(key string, offset int, page map[string]any) (map[string]any, error) {
					if key != listing {
						return page, nil
					}
					return fault(key, offset, page)
				})
			}
			// The list itself absent or renamed.
			check(listing+": list missing", func(key string, _ int, page map[string]any) (map[string]any, error) {
				if key == listing {
					delete(page, key)
					page["total"] = 0
				}
				return page, nil
			})
		}
		check("no link listed although unpaid invoices exist", func(key string, _ int, page map[string]any) (map[string]any, error) {
			if key == "links" {
				page["links"], page["total"], page["hasMore"] = []any{}, 0, false
			}
			return page, nil
		})
	}
}

// A listing that never ends stops at the page cap and the run goes on as off.
func TestLeanReadsPageCap(t *testing.T) {
	logs := captureLogs(t)
	data := faultData(t, 1)
	off := runFake(&fkServer{data: data.clone()}, false, fkOptions{})
	for _, listing := range []string{"invoices", "links"} {
		logs.Reset()
		pages := 0
		server := &fkServer{data: data.clone()}
		server.fault = func(key string, offset int, page map[string]any) (map[string]any, error) {
			if key != listing {
				return page, nil
			}
			pages++
			endless := []any{}
			for i := range pageSize {
				endless = append(endless, map[string]any{"id": fmt.Sprintf("row-%d", offset+i), parentKeyOf(key): nil})
			}
			page[key], page["hasMore"], page["total"] = endless, true, 1<<30
			return page, nil
		}
		on := runFake(server, true, fkOptions{})
		if pages != maxLeanPages || on.outcome() != off.outcome() || !strings.Contains(logs.String(), "still more pages") {
			t.Errorf("%s: pages %d, want %d; same outcome %v", listing, pages, maxLeanPages, on.outcome() == off.outcome())
		}
	}
}

// Null parents and null or empty lists are not faults.
func TestLeanReadsOrphansAndEmptyListings(t *testing.T) {
	logs := captureLogs(t)
	data := faultData(t, 2)
	data.invoices = append(data.invoices, &fkInvoice{id: "inv-orphan", due: dayString(-5)})
	data.links = append(data.links, &fkLink{id: "lnk-orphan", opp: data.invoices[0].opp})
	on := runFake(&fkServer{data: data.clone()}, true, fkOptions{})
	if strings.Contains(logs.String(), "level=WARN msg=\"acp: lean reads:") || !strings.Contains(logs.String(), "msg=\"acp: lean reads\"") {
		t.Errorf("orphan rows made the snapshot unusable")
	}
	if off := runFake(&fkServer{data: data.clone()}, false, fkOptions{}); off.outcome() != on.outcome() {
		t.Errorf("orphan rows changed the outcome")
	}

	for _, i := range data.invoices {
		i.paid = dayString(-3)
	}
	for _, empty := range []any{[]any{}, nil} {
		logs.Reset()
		server := &fkServer{data: data.clone()}
		server.fault = func(key string, _ int, page map[string]any) (map[string]any, error) {
			page[key] = empty
			return page, nil
		}
		on = runFake(server, true, fkOptions{})
		if strings.Contains(logs.String(), "level=WARN msg=\"acp: lean reads:") {
			t.Errorf("an empty listing (%v) made the snapshot unusable", empty)
		}
		if off := runFake(&fkServer{data: data.clone()}, false, fkOptions{}); off.outcome() != on.outcome() {
			t.Errorf("empty listings changed the outcome")
		}
	}
}
