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
	"slices"
	"strings"
	"testing"
)

// TestNeedsFullRead states each reason to read a project again on its own.
func TestNeedsFullRead(t *testing.T) {
	quietProject := func() project {
		no := false
		return project{ID: "PRJ-1", EndDate: day(400), SuspensionProcessOverridden: &no}
	}
	lean := &leanRun{unpaidProjects: map[string]bool{"prj-2": true}}
	if lean.needsFullRead(quietProject(), fkNow) {
		t.Fatal("a project with nothing to do must not be read again")
	}
	cases := map[string]func(*project){
		"no id":                        func(p *project) { p.ID = "" },
		"no end date":                  func(p *project) { p.EndDate = nil },
		"no override flag":             func(p *project) { p.SuspensionProcessOverridden = nil },
		"unpaid invoice":               func(p *project) { p.ID = "prj-2" },
		"unpaid invoice, other case":   func(p *project) { p.ID = "PRJ-2" },
		"invoice notice recorded":      state(`{"based_on_due_invoices":{"event_type":"7_days_notice"}}`),
		"invoice suspension recorded":  state(`{"based_on_due_invoices":{"event_type":"suspend"}}`),
		"unknown invoice event":        state(`{"based_on_due_invoices":{"event_type":"new"}}`),
		"unreadable invoice section":   state(`{"based_on_due_invoices":"x"}`),
		"unreadable state":             state(`"x"`),
		"end date within a window":     func(p *project) { p.EndDate = day(60) },
		"end date passed":              func(p *project) { p.EndDate = day(-3) },
		"end date moved out (a reset)": state(`{"based_on_subscription_end_date":{"event_type":"30_days_notice"}}`),
		"unreadable end date section": func(p *project) {
			p.SuspensionProcessState = json.RawMessage(`{"based_on_subscription_end_date":5}`)
		},
	}
	for name, change := range cases {
		p := quietProject()
		change(&p)
		if !lean.needsFullRead(p, fkNow) {
			t.Errorf("%s: not read again", name)
		}
	}
	for name, change := range map[string]func(*project){
		"nothing recorded on either track": state(`{"based_on_due_invoices":{"event_type":"open"},"based_on_subscription_end_date":{"event_type":"open"}}`),
		"null state":                       state(`null`),
		"window already noticed": func(p *project) {
			p.EndDate = day(60)
			p.SuspensionProcessState = json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"60_days_notice"}}`)
		},
		"end date track closed": func(p *project) { p.EndDate = day(-3); p.EndDateClosureState = fkStr("Closed") },
	} {
		p := quietProject()
		change(&p)
		if lean.needsFullRead(p, fkNow) {
			t.Errorf("%s: read again although nothing can happen", name)
		}
	}
}

func state(s string) func(*project) {
	return func(p *project) { p.SuspensionProcessState = json.RawMessage(s) }
}

// Lean reads apply only to the CSM-only details, and never to a
// single-project run.
func TestLeanReadsOnlyWhereItApplies(t *testing.T) {
	quiet(t)
	data := faultData(t, 3)
	server := &fkServer{data: data.clone()}
	_, err := RunWith(context.Background(), server, CSMDetails(server), &DryRunProjectUpdater{}, server, fkNow, "", nil, Options{LeanReads: true})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(server.requests, func(r string) bool { return strings.HasPrefix(r, "snapshot.") }) {
		t.Error("lean reads applied to another details source")
	}
	one := runFake(&fkServer{data: data.clone()}, true, fkOptions{projectID: data.projects[0].id})
	if slices.ContainsFunc(one.server.requests, func(r string) bool { return strings.HasPrefix(r, "snapshot.") }) {
		t.Error("lean reads applied to a single-project run")
	}
}

// The one intended difference from lean reads off: a project with no unpaid
// invoice is no longer read, so an error its reads would have hit is no
// longer reported. Nothing is sent or written either way.
func TestLeanReadsDoNotReportReadErrorsOfIdleProjects(t *testing.T) {
	quiet(t)
	data := &fkData{
		accounts: map[string]*fkAccount{"a": {id: "a", customer: true}},
		opps:     map[string]*fkOpp{"o": {id: "o", stage: fkStr(closedWonStage), eula: fkStr("3.4"), eulaDecimal: fkStr("bad")}},
		projects: []*fkProject{{id: "p", account: "a", subType: "subscription", end: day(400), start: day(-100)}},
		links:    []*fkLink{{id: "l", project: "p", opp: "o"}},
	}
	off := runFake(&fkServer{data: data.clone()}, false, fkOptions{})
	on := runFake(&fkServer{data: data.clone()}, true, fkOptions{})
	if len(off.result.Failures) != 1 || len(on.result.Failures) != 0 || len(on.server.events)+len(off.server.events) != 0 {
		t.Errorf("failures off %d on %d, events %v %v", len(off.result.Failures), len(on.result.Failures), off.server.events, on.server.events)
	}
}
