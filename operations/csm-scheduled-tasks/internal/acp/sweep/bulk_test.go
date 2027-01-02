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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
)

// bulkFunc is a BulkReader over a function.
type bulkFunc func(ctx context.Context, body []byte) ([]byte, error)

func (f bulkFunc) SearchACPProjects(ctx context.Context, body []byte) ([]byte, error) {
	return f(ctx, body)
}

// failingSeed is a dataset with several pages of two projects that sends and
// suspends.
const failingSeed = 33

// pagedBy serves w's bulk read two projects at a time, so a failure can be put
// on a later page.
func pagedBy(w *world) bulkFunc {
	return func(ctx context.Context, body []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		req["limit"] = 2
		return w.SearchACPProjects(ctx, toJSON(req))
	}
}

// editPage changes the decoded response of page number at (from 1).
func editPage(w *world, at int, edit func(page map[string]any)) bulkFunc {
	calls, next := 0, pagedBy(w)
	return func(ctx context.Context, body []byte) ([]byte, error) {
		raw, err := next(ctx, body)
		if calls++; err != nil || calls != at {
			return raw, err
		}
		var page map[string]any
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		edit(page)
		return toJSON(page), nil
	}
}

func failPage(w *world, at int, err error) bulkFunc {
	calls, next := 0, pagedBy(w)
	return func(ctx context.Context, body []byte) ([]byte, error) {
		if calls++; calls == at {
			return nil, err
		}
		return next(ctx, body)
	}
}

func rawPage(w *world, at int, response string) bulkFunc {
	calls, next := 0, pagedBy(w)
	return func(ctx context.Context, body []byte) ([]byte, error) {
		if calls++; calls == at {
			return []byte(response), nil
		}
		return next(ctx, body)
	}
}

type object = map[string]any

func first(v any) object { return v.([]any)[0].(object) }

// someProject finds a project of the page that has what the path needs.
func someWith(t *testing.T, page object, has func(object) bool) object {
	for _, p := range page["projects"].([]any) {
		if has(p.(object)) {
			return p.(object)
		}
	}
	t.Fatal("the dataset's first page has no such project")
	return nil
}

func failingScenario() scenario {
	return scenario{allowExternal: true, grace: 7, emailMax: 30, excluded: map[string]bool{}, times: []time.Time{worldBase}}
}

// A dataset for the failure tests whose every page-1 object exists.
func failureWorld() *world {
	w := newWorld(failingSeed)
	// Make the first two projects by id carry an account, an opportunity and
	// an unpaid invoice.
	sorted := slices.Clone(w.projects)
	slices.SortFunc(sorted, func(a, b *wProject) int { return strings.Compare(a.id, b.id) })
	due := time.Date(2027, 3, 8, 0, 0, 0, 0, time.UTC)
	for _, p := range sorted[:2] {
		p.closure = "Open"
		p.account = w.accounts[0]
		p.links = []*wOpportunity{{id: "opp-f" + p.id, stage: ref("50 - Closed Won"), eula: ref("EULA 3.4"), decimal: ref("3.4"),
			invoices: []wInvoice{{id: "inv-f" + p.id, dueDate: dateString(due), invoiceDate: dateString(due.AddDate(0, 0, -30))}}}}
	}
	return w
}

// Every way the bulk listing can go wrong warns once and then does exactly what
// a run without bulk reads does.
func TestBulkListingFailureFallsBack(t *testing.T) {
	s := failingScenario()
	baseline := failureWorld()
	want := runWorld(baseline, s, s.times[0], nil)
	if len(baseline.trace) == 0 || len(baseline.listedOpen()) < 3 {
		t.Fatalf("dataset too small: %d writes, %d open", len(baseline.trace), len(failureWorld().listedOpen()))
	}

	type broken struct {
		name string
		make func(*testing.T, *world) BulkReader
	}
	var cases []broken
	add := func(name string, make func(*testing.T, *world) BulkReader) {
		cases = append(cases, broken{name, make})
	}
	edit := func(name string, at int, f func(*testing.T, object)) {
		add(name, func(t *testing.T, w *world) BulkReader {
			return editPage(w, at, func(p map[string]any) { f(t, p) })
		})
	}
	for _, status := range []int{400, 401, 403, 404, 500, 502, 503} {
		for _, at := range []int{1, 2} {
			add(fmt.Sprintf("status %d on page %d", status, at), func(_ *testing.T, w *world) BulkReader {
				return failPage(w, at, &apierror.Error{StatusCode: status, Body: http.StatusText(status)})
			})
		}
	}
	add("no response on page 2", func(_ *testing.T, w *world) BulkReader { return failPage(w, 2, context.DeadlineExceeded) })
	add("transport error", func(_ *testing.T, w *world) BulkReader { return failPage(w, 1, errors.New("connection reset")) })
	for name, response := range map[string]string{
		"not JSON": "<html>", "cut off": `{"projects":[{"id":"p`, "empty body": "", "null": "null", "a list": "[]", "empty object": "{}",
		"projects null": `{"projects":null,"nextAfterId":null}`, "projects not a list": `{"projects":{},"nextAfterId":null}`,
		"project not an object": `{"projects":[7],"nextAfterId":null}`, "no cursor field": `{"projects":[]}`,
		"no open project": `{"projects":[],"nextAfterId":null}`, "empty page with a cursor": `{"projects":[],"nextAfterId":"x"}`,
	} {
		add(name, func(_ *testing.T, w *world) BulkReader { return rawPage(w, 1, response) })
	}
	edit("cursor is a number", 1, func(_ *testing.T, p object) { p["nextAfterId"] = 7 })
	edit("cursor is empty", 1, func(_ *testing.T, p object) { p["nextAfterId"] = "" })
	edit("cursor is not the last id", 1, func(_ *testing.T, p object) { p["nextAfterId"] = first(p["projects"])["id"] })
	edit("cursor past the last id", 1, func(_ *testing.T, p object) { p["nextAfterId"] = "zzz" })
	add("cursor repeats", func(_ *testing.T, w *world) BulkReader {
		var page []byte
		return bulkFunc(func(ctx context.Context, body []byte) ([]byte, error) {
			if page == nil {
				page, _ = pagedBy(w)(ctx, body)
			}
			return page, nil
		})
	})
	add("a project on two pages", func(_ *testing.T, w *world) BulkReader {
		var firstProject any
		calls := 0
		return bulkFunc(func(ctx context.Context, body []byte) ([]byte, error) {
			raw, err := pagedBy(w)(ctx, body)
			var page object
			_ = json.Unmarshal(raw, &page)
			if calls++; calls == 1 {
				firstProject = first(page["projects"])
			} else if calls == 2 {
				page["projects"] = append([]any{firstProject}, page["projects"].([]any)...)
			}
			return toJSON(page), err
		})
	})
	edit("a project twice on a page", 1, func(_ *testing.T, p object) {
		list := p["projects"].([]any)
		p["projects"] = append([]any{list[0]}, list...)
	})

	// Every field the listing must carry, missing, on a first and a later page.
	withAccount := func(p object) bool { return p["account"] != nil }
	withOpportunity := func(p object) bool { return len(p["opportunities"].([]any)) > 0 }
	for _, at := range []int{1, 2} {
		for _, key := range bulkPageKeys {
			if at == 2 || key == "projects" || key == "nextAfterId" {
				edit(fmt.Sprintf("page %d without %s", at, key), at, func(_ *testing.T, p object) { delete(p, key) })
			}
		}
	}
	for _, key := range bulkProjectKeys {
		edit("project without "+key, 1, func(_ *testing.T, p object) { delete(first(p["projects"]), key) })
	}
	for _, key := range bulkAccountKeys {
		edit("account without "+key, 1, func(t *testing.T, p object) { delete(someWith(t, p, withAccount)["account"].(object), key) })
	}
	for _, key := range bulkOpportunityKeys {
		edit("opportunity without "+key, 1, func(t *testing.T, p object) { delete(first(someWith(t, p, withOpportunity)["opportunities"]), key) })
	}
	for _, key := range bulkInvoiceKeys {
		edit("invoice without "+key, 1, func(t *testing.T, p object) {
			delete(first(first(someWith(t, p, withOpportunity)["opportunities"])["invoices"]), key)
		})
	}

	// Values of the wrong type or that the job cannot rely on.
	projectValue := func(name, key string, value any) {
		edit(name, 1, func(_ *testing.T, p object) { first(p["projects"])[key] = value })
	}
	projectValue("empty id", "id", "")
	projectValue("numeric id", "id", 4)
	projectValue("unreadable end date", "endDate", "2027-03-01")
	projectValue("name is a number", "name", 7)
	projectValue("override flag null", "suspensionProcessOverridden", nil)
	projectValue("closure state closed", "closureState", "Suspended")
	projectValue("closure state null", "closureState", nil)
	projectValue("account is a string", "account", "acc-00")
	projectValue("opportunities null", "opportunities", nil)
	projectValue("opportunities not a list", "opportunities", object{})
	edit("account id empty", 1, func(t *testing.T, p object) { someWith(t, p, withAccount)["account"].(object)["id"] = "" })
	edit("account manager is a string", 1, func(t *testing.T, p object) { someWith(t, p, withAccount)["account"].(object)["accountManager"] = "x" })
	edit("partner flag is a string", 1, func(t *testing.T, p object) { someWith(t, p, withAccount)["account"].(object)["isPartner"] = "no" })
	edit("opportunity id empty", 1, func(t *testing.T, p object) { first(someWith(t, p, withOpportunity)["opportunities"])["id"] = "" })
	edit("invoices null", 1, func(t *testing.T, p object) {
		first(someWith(t, p, withOpportunity)["opportunities"])["invoices"] = nil
	})
	edit("invoice id empty", 1, func(t *testing.T, p object) {
		first(first(someWith(t, p, withOpportunity)["opportunities"])["invoices"])["id"] = ""
	})
	edit("invoice due date is a number", 1, func(t *testing.T, p object) {
		first(first(someWith(t, p, withOpportunity)["opportunities"])["invoices"])["invoicedDueDate"] = 7
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := failureWorld()
			got := runWorld(w, s, s.times[0], tc.make(t, w))
			if a, b := strings.Join(baseline.trace, "\n"), strings.Join(w.trace, "\n"); a != b {
				t.Errorf("sends and writes differ\nwant:\n%s\ngot:\n%s", clip(a), clip(b))
			}
			if got.text != want.text {
				t.Errorf("result = %s\nwant %s", got.text, want.text)
			}
			if n := strings.Count(got.logs, "acp: bulk read failed"); n != 1 {
				t.Errorf("%d warnings, want 1\n%s", n, got.logs)
			}
			if w.calls["POST /projects/search"] == 0 || w.calls["GET /projects/{id}"] != baseline.calls["GET /projects/{id}"] {
				t.Errorf("calls = %v, want the per-item path", w.calls)
			}
		})
	}
}

// The page cap ends a cursor that keeps advancing.
func TestBulkListingPageCap(t *testing.T) {
	calls := 0
	_, err := loadBulk(context.Background(), bulkFunc(func(context.Context, []byte) ([]byte, error) {
		calls++
		id := fmt.Sprintf("prj-%06d", calls)
		return []byte(`{"projects":[{"id":"` + id + `","name":"n","key":"k","sfId":null,"subscriptionType":"","startDate":null,"endDate":null,` +
			`"closureState":"Open","endDateClosureState":"Open","invoiceDueDateClosureState":"Open","suspensionProcessState":null,` +
			`"suspensionProcessOverridden":false,"account":null,"opportunities":[]}],"nextAfterId":"` + id + `"}`), nil
	}))
	if err == nil || !strings.Contains(err.Error(), "pages") || calls != maxBulkPages {
		t.Errorf("err = %v after %d pages", err, calls)
	}
}

// The pages are asked for with the endpoint's maximum and each page's cursor,
// and the projects come out in the per-item listing's order, pages or not.
func TestBulkListingPagesAndOrder(t *testing.T) {
	w := newWorld(failingSeed)
	var bodies []string
	data, err := loadBulk(context.Background(), bulkFunc(func(ctx context.Context, body []byte) ([]byte, error) {
		bodies = append(bodies, string(body))
		return pagedBy(w)(ctx, body)
	}))
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, p := range data.projects {
		got = append(got, p.ID)
	}
	for _, p := range w.listedOpen() {
		want = append(want, p.id)
	}
	if !slices.Equal(got, want) || data.pages != (len(want)+1)/2 || data.pages < 2 {
		t.Errorf("order = %v over %d pages, want %v", got, data.pages, want)
	}
	if bodies[0] != `{"afterId":"","limit":100}` || !strings.Contains(bodies[1], `"afterId":"prj-`) {
		t.Errorf("requests = %v", bodies)
	}
}

// The real endpoint's response: testdata/bulk_page.json is one, from a local
// entity-service over fictional records.
func realPage(t *testing.T) []byte {
	raw, err := os.ReadFile("testdata/bulk_page.json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestBulkParsesARealPage(t *testing.T) {
	data := &bulkData{byID: map[string]*bulkProject{}}
	if _, err := data.addPage(realPage(t)); err != nil {
		t.Fatal(err)
	}
	accounts, invoices := 0, 0
	for _, p := range data.byID {
		if p.account != nil {
			accounts++
		}
		for _, o := range p.opportunities {
			invoices += len(o.invoices)
		}
	}
	if accounts == 0 || invoices == 0 {
		t.Errorf("%d accounts, %d invoices: the sample must have both", accounts, invoices)
	}
}

// keyPaths collects every object key of a JSON value by its path, leaving out
// the free-form state blob.
func keyPaths(prefix string, v any, into map[string]bool) {
	switch v := v.(type) {
	case object:
		for k, value := range v {
			into[prefix+"."+k] = true
			if k != "suspensionProcessState" {
				keyPaths(prefix+"."+k, value, into)
			}
		}
	case []any:
		for _, item := range v {
			keyPaths(prefix+"[]", item, into)
		}
	}
}

// The generated fake answers with the same fields as the real endpoint.
func TestBulkWorldHasTheRealShapes(t *testing.T) {
	want, got := map[string]bool{}, map[string]bool{}
	var page any
	if err := json.Unmarshal(realPage(t), &page); err != nil {
		t.Fatal(err)
	}
	keyPaths("", page, want)
	for seed := range uint64(50) {
		raw, err := newWorld(seed).SearchACPProjects(context.Background(), []byte(`{"limit":100}`))
		if err != nil {
			t.Fatal(err)
		}
		var page any
		_ = json.Unmarshal(raw, &page)
		keyPaths("", page, got)
	}
	for path := range want {
		if !got[path] {
			t.Errorf("the fake never sends %s", path)
		}
	}
	for path := range got {
		if !want[path] {
			t.Errorf("the fake sends %s, which the real sample does not", path)
		}
	}
}

// oneProject is a world of one Customer project with nothing to do: end date
// far away, one unpaid invoice due far away.
func oneProject() (*world, *wProject) {
	email := "jane.doe@wso2.com"
	a := &wAccount{id: "acc-1", name: "Example Corp", lifeCycle: ref("Customer"), manager: &wPerson{ID: "u1", Name: "Jane Doe", Email: &email},
		contacts: []wContact{}}
	far := time.Date(2028, 6, 1, 0, 0, 0, 0, time.UTC)
	p := &wProject{id: "prj-001", name: "Example Project", key: "EX", sfID: ref("a0dX"), kind: "subscription", end: &far,
		endState: "Open", invState: "Open", closure: "Open", state: json.RawMessage("null"), account: a,
		contacts: []wContact{{name: "John Roe", email: "john.roe@wso2.com", roles: []string{"BUSINESS_CONTACT"}}},
		links: []*wOpportunity{{id: "opp-1", stage: ref("50 - Closed Won"), eula: ref("EULA 3.4"), decimal: ref("3.4"),
			invoices: []wInvoice{{id: "inv-1", dueDate: dateString(far), invoiceDate: dateString(far)}}}}}
	return &world{projects: []*wProject{p}, accounts: []*wAccount{a}, calls: map[string]int{}, read: map[string]bool{}}, p
}

func runOne(t *testing.T, w *world) runOutcome {
	t.Helper()
	s := failingScenario()
	return runWorld(w, s, worldBase, w)
}

// A project with nothing to do costs no request of its own.
func TestBulkSkipsAProjectWithNothingToDo(t *testing.T) {
	w, _ := oneProject()
	got := runOne(t, w)
	want := map[string]int{"POST /accounts/search": 1, "POST /acp/projects/search": 1}
	if fmt.Sprint(w.calls) != fmt.Sprint(want) || len(w.trace) != 0 || got.result.ProjectsEvaluated != 1 {
		t.Errorf("calls = %v trace = %v result = %+v", w.calls, w.trace, got.result)
	}
	if !strings.Contains(got.logs, `msg="acp: bulk reads done" pages=1 projectsListed=1 projectsSkipped=1 projectsReadLive=0`) {
		t.Errorf("logs = %s", got.logs)
	}
}

// Each thing that means there is something to do sends the project down the
// live path, which reads it again.
func TestBulkReadsLiveWhatNeedsAction(t *testing.T) {
	due := func(days int) *time.Time {
		d := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days)
		return &d
	}
	for name, change := range map[string]func(*wProject){
		"end date notice": func(p *wProject) { p.end = due(80) },
		"suspension retry": func(p *wProject) {
			p.end, p.state = due(-3), json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"suspend_notice"}}`)
		},
		"overdue warning": func(p *wProject) { p.end = due(-3) },
		"invoice notice":  func(p *wProject) { p.links[0].invoices[0].dueDate = dateString(*due(20)) },
		"reset after a renewal": func(p *wProject) {
			p.state = json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"30_days_notice"}}`)
		},
		"reset after payment": func(p *wProject) {
			p.state = json.RawMessage(`{"based_on_due_invoices":{"event_type":"30_days_notice"}}`)
			p.links[0].invoices[0].paidDate = ref("2027-02-01")
		},
		"data error":          func(p *wProject) { p.state = json.RawMessage(`[1]`) },
		"unreadable due date": func(p *wProject) { p.links[0].invoices[0].dueDate = ref("soon") },
		"unreadable warned date": func(p *wProject) {
			p.end, p.state = due(-3), json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"7_days_notice","overdue_warned_on":"x"}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := oneProject()
			change(p)
			runOne(t, w)
			if w.calls["GET /projects/{id}"] != 1 {
				t.Errorf("calls = %v, want a live read", w.calls)
			}
		})
	}
}

// The selection filter's counters are those of a run that read each project.
func TestBulkSkipsFilteredProjectsWithTheSameCounters(t *testing.T) {
	for name, change := range map[string]func(*wProject){
		"overridden":     func(p *wProject) { p.overridden = true },
		"excluded type":  func(p *wProject) { p.kind = "internal" },
		"partner":        func(p *wProject) { p.account.partner = true },
		"not a customer": func(p *wProject) { p.account.lifeCycle = ref("Prospect") },
		"no account":     func(p *wProject) { p.account = nil },
	} {
		t.Run(name, func(t *testing.T) {
			off, p := oneProject()
			change(p)
			p.end = ref(worldBase.AddDate(0, 0, 80)) // due, were it not filtered
			on, q := oneProject()
			change(q)
			q.end = p.end
			s := failingScenario()
			a, b := runWorld(off, s, worldBase, nil), runWorld(on, s, worldBase, on)
			if a.text != b.text || on.calls["GET /projects/{id}"] != 0 || len(on.trace) != 0 {
				t.Errorf("off %s\non  %s calls %v", a.text, b.text, on.calls)
			}
		})
	}
}

// Nothing sent or written comes from the bulk copy: the project is read again,
// and what the live read says is what happens.
func TestBulkCopyNeverDecidesASend(t *testing.T) {
	stale, p := oneProject()
	p.end = ref(worldBase.AddDate(0, 0, 80))
	snapshot, err := stale.SearchACPProjects(context.Background(), []byte(`{"limit":100}`))
	if err != nil {
		t.Fatal(err)
	}
	live, q := oneProject() // renewed since the listing
	s := failingScenario()
	got := runWorld(live, s, worldBase, bulkFunc(func(context.Context, []byte) ([]byte, error) { return snapshot, nil }))
	if live.calls["GET /projects/{id}"] != 1 || len(live.trace) != 0 || got.result.ProjectsActed != 0 {
		t.Errorf("calls %v trace %v result %+v (end %v)", live.calls, live.trace, got.result, q.end)
	}
}

// What bulk reads change: a project with nothing to do is not read, so a read
// of it that would have failed no longer fails the run.
func TestBulkDoesNotReadAnIdleProject(t *testing.T) {
	off, _ := oneProject()
	failing := &failingGet{world: off}
	a, err := RunWith(context.Background(), failing, CSMOnlyDetails(failing, off), &mockProjectUpdater{}, delivering(), worldBase, "", nil, Options{})
	if err != nil || len(a.Failures) != 1 {
		t.Fatalf("without bulk reads: %+v %v", a, err)
	}
	b, err := RunWith(context.Background(), failing, CSMOnlyDetails(failing, off), &mockProjectUpdater{}, delivering(), worldBase, "", nil, Options{Bulk: off})
	if err != nil || len(b.Failures) != 0 {
		t.Errorf("with bulk reads: %+v %v", b, err)
	}
}

type failingGet struct{ *world }

func (f *failingGet) GetProject(context.Context, string) ([]byte, error) {
	return nil, errors.New("entity-service unavailable")
}

// Bulk reads apply only to a sweep deciding from CSM alone, and never to a
// single-project run.
func TestBulkNotUsed(t *testing.T) {
	for name, run := range map[string]func(w *world) error{
		"single project": func(w *world) error {
			_, err := RunWith(context.Background(), w, CSMOnlyDetails(w, w), &mockProjectUpdater{}, delivering(), worldBase, "prj-001", nil, Options{Bulk: w})
			return err
		},
		"screening": func(w *world) error {
			// The fake cannot answer the screening's own reads, so the run's
			// result is not looked at.
			_, _ = RunWith(context.Background(), w, CSMOnlyDetails(w, w), &mockProjectUpdater{}, delivering(), worldBase, "", nil, Options{Bulk: w, Screening: true})
			return nil
		},
		"repair": func(w *world) error {
			_, err := RunWith(context.Background(), w, CSMOnlyDetails(w, w), &mockProjectUpdater{}, delivering(), worldBase, "", nil, Options{Bulk: w, Repair: &Repair{DryRun: true}})
			return err
		},
		"another details source": func(w *world) error {
			_, err := RunWith(context.Background(), w, CSMDetails(w), &mockProjectUpdater{}, delivering(), worldBase, "", nil, Options{Bulk: w})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := oneProject()
			if err := run(w); err != nil {
				t.Fatal(err)
			}
			if w.calls["POST /acp/projects/search"] != 0 {
				t.Errorf("calls = %v", w.calls)
			}
		})
	}
}

// A trial run can only record that it was asked to act.
func TestTrialEffectsRecordAndRefuse(t *testing.T) {
	for name, call := range map[string]func(*trialEffects) error{
		"update": func(e *trialEffects) error { _, err := e.UpdateProject(context.Background(), "p", nil); return err },
		"probe":  func(e *trialEffects) error { return e.CheckRecordWritable(context.Background(), "p", nil) },
		"status": func(e *trialEffects) error { return e.SuspendInSalesforce(context.Background(), "s") },
		"send":   func(e *trialEffects) error { _, err := e.Send(context.Background(), notify.Notice{}); return err },
	} {
		e := &trialEffects{}
		if err := call(e); !errors.Is(err, errTrialEffect) || !e.touched {
			t.Errorf("%s: err = %v touched = %v", name, err, e.touched)
		}
	}
}

// A read the copy cannot answer is marked, whatever the caller does with the
// error.
func TestBulkReaderMarksWhatItCannotAnswer(t *testing.T) {
	w, _ := oneProject()
	data, err := loadBulk(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, call := range map[string]func(*bulkEntityReader) ([]byte, error){
		"project contacts": func(r *bulkEntityReader) ([]byte, error) { return r.SearchProjectContacts(ctx, "prj-001", nil) },
		"account contacts": func(r *bulkEntityReader) ([]byte, error) { return r.SearchAccountContacts(ctx, "acc-1", nil) },
		"another account":  func(r *bulkEntityReader) ([]byte, error) { return r.GetAccount(ctx, "acc-2") },
		"another project": func(r *bulkEntityReader) ([]byte, error) {
			return r.SearchProjectOpportunityLinks(ctx, []byte(`{"projectId":"x"}`))
		},
		"links by opportunity": func(r *bulkEntityReader) ([]byte, error) {
			return r.SearchProjectOpportunityLinks(ctx, []byte(`{"projectId":"prj-001","opportunityId":"opp-1"}`))
		},
		"another opportunity": func(r *bulkEntityReader) ([]byte, error) { return r.GetOpportunity(ctx, "opp-2") },
		"invoices of another": func(r *bulkEntityReader) ([]byte, error) {
			return r.SearchInvoices(ctx, []byte(`{"opportunityId":"opp-2"}`))
		},
		"an unreadable request": func(r *bulkEntityReader) ([]byte, error) { return r.SearchInvoices(ctx, []byte(`{`)) },
	} {
		r := &bulkEntityReader{p: data.byID["prj-001"]}
		if raw, err := call(r); err == nil || raw != nil || !r.missed {
			t.Errorf("%s: %s %v missed=%v", name, raw, err, r.missed)
		}
	}
}

// faulty is a world in which one live read, or the write, fails.
type faulty struct {
	*world
	route, project string // project "" is any
}

func (f *faulty) fail(route, id string) error {
	if f.route != route || (f.project != "" && f.project != id) {
		return nil
	}
	f.trace = append(f.trace, "FAILED "+route)
	return &apierror.Error{StatusCode: http.StatusBadGateway, Body: "upstream unavailable"}
}

func (f *faulty) GetProject(ctx context.Context, id string) ([]byte, error) {
	if err := f.fail("project", id); err != nil {
		return nil, err
	}
	return f.world.GetProject(ctx, id)
}

func (f *faulty) GetAccount(ctx context.Context, id string) ([]byte, error) {
	if err := f.fail("account", id); err != nil {
		return nil, err
	}
	return f.world.GetAccount(ctx, id)
}

func (f *faulty) GetOpportunity(ctx context.Context, id string) ([]byte, error) {
	if err := f.fail("opportunity", id); err != nil {
		return nil, err
	}
	return f.world.GetOpportunity(ctx, id)
}

func (f *faulty) SearchInvoices(ctx context.Context, body []byte) ([]byte, error) {
	if err := f.fail("invoices", ""); err != nil {
		return nil, err
	}
	return f.world.SearchInvoices(ctx, body)
}

func (f *faulty) SearchProjectOpportunityLinks(ctx context.Context, body []byte) ([]byte, error) {
	if err := f.fail("links", ""); err != nil {
		return nil, err
	}
	return f.world.SearchProjectOpportunityLinks(ctx, body)
}

func (f *faulty) SearchProjectContacts(ctx context.Context, id string, body []byte) ([]byte, error) {
	if err := f.fail("project contacts", id); err != nil {
		return nil, err
	}
	return f.world.SearchProjectContacts(ctx, id, body)
}

func (f *faulty) SearchAccountContacts(ctx context.Context, id string, body []byte) ([]byte, error) {
	if err := f.fail("account contacts", id); err != nil {
		return nil, err
	}
	return f.world.SearchAccountContacts(ctx, id, body)
}

func (f *faulty) UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error) {
	if err := f.fail("write", id); err != nil {
		return nil, err
	}
	return f.world.UpdateProject(ctx, id, body)
}

func runFaulty(f *faulty, bulk BulkReader) (string, string) {
	grace, emailMax := 7, 30
	result, err := RunWith(context.Background(), f, CSMOnlyDetails(f, f.world), NewWriter(f, f.world),
		&notify.EmailNotifier{Sender: f.world, Logger: slog.Default(), AllowNonWSO2Recipients: true},
		worldBase, "", nil, Options{OverdueGraceDays: &grace, CustomerEmailMaxOverdueDays: &emailMax, Bulk: bulk})
	return fmt.Sprintf("%+v err=%v", result, err), strings.Join(f.trace, "\n")
}

// A failing live read or write of a project with something to do ends the same
// way with bulk reads as without.
func TestBulkLiveFaultsEndTheSame(t *testing.T) {
	for _, route := range []string{"project", "account", "opportunity", "invoices", "links", "project contacts", "account contacts", "write"} {
		t.Run(route, func(t *testing.T) {
			build := func() *world {
				w, p := oneProject()
				p.end = ref(worldBase.AddDate(0, 0, 5))
				p.links[0].invoices[0].dueDate = dateString(worldBase.AddDate(0, 0, 20))
				// Account contacts are read only when the project has no
				// business contact of its own.
				if route == "account contacts" {
					p.contacts = nil
				}
				return w
			}
			off, on := build(), build()
			a, at := runFaulty(&faulty{world: off, route: route}, nil)
			b, bt := runFaulty(&faulty{world: on, route: route}, on)
			if a != b || at != bt {
				t.Errorf("off %s\n%s\non  %s\n%s", a, at, b, bt)
			}
			if !strings.Contains(bt, "FAILED "+route) {
				t.Errorf("the fault was never reached: %s", bt)
			}
		})
	}
}

// The same over generated datasets: one project that is read live fails.
func TestBulkLiveFaultsOverDatasets(t *testing.T) {
	faults := 0
	for seed := range uint64(300) {
		probe := newWorld(seed)
		runFaulty(&faulty{world: probe}, probe)
		var acting []string
		for id := range probe.read {
			acting = append(acting, id)
		}
		if len(acting) == 0 {
			continue
		}
		slices.Sort(acting)
		id := acting[int(seed)%len(acting)]
		for _, route := range []string{"project", "project contacts", "write"} {
			off, on := newWorld(seed), newWorld(seed)
			a, at := runFaulty(&faulty{world: off, route: route, project: id}, nil)
			b, bt := runFaulty(&faulty{world: on, route: route, project: id}, on)
			if a != b || at != bt {
				t.Fatalf("seed %d %s of %s\noff %s\n%s\non  %s\n%s", seed, route, id, a, clip(at), b, clip(bt))
			}
			if strings.Contains(bt, "FAILED ") {
				faults++
			}
		}
	}
	if faults < 100 {
		t.Errorf("only %d faults were reached", faults)
	}
}

// A project the copy does not hold, or whose copy cannot be read, is never
// skipped.
func TestBulkDoesNotSkipWhatItCannotRead(t *testing.T) {
	w, _ := oneProject()
	data, err := loadBulk(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	source := CSMOnlyDetails(w, w).(*csmOnlyDetails)
	if err := source.prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	od := &overdueRun{GraceDays: 7, CustomerEmailMaxOverdueDays: 30}
	skip := func(id string) bool {
		return data.nothingToDo(context.Background(), source, id, worldBase, nil, od, &Result{})
	}
	if !skip("prj-001") {
		t.Fatal("the idle project must be skipped")
	}
	if skip("prj-999") {
		t.Error("a project that is not in the copy was skipped")
	}
	data.byID["prj-001"].account = json.RawMessage(`[`)
	if skip("prj-001") {
		t.Error("a project whose account cannot be read was skipped")
	}
}

// A project waiting out its overdue grace days has nothing to do, so the trial
// run must use the run's own grace setting.
func TestBulkSkipsAProjectWaitingOutItsGrace(t *testing.T) {
	w, p := oneProject()
	p.end = ref(worldBase.AddDate(0, 0, -3))
	p.state = json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"7_days_notice","overdue_warned_on":"2027-02-28"}}`)
	got := runOne(t, w)
	if w.calls["GET /projects/{id}"] != 0 || len(w.trace) != 0 {
		t.Errorf("calls %v trace %v result %+v", w.calls, w.trace, got.result)
	}
}
