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

package smartincidents

// The grouping rules: the system prompt states them, the reply schema asks for
// the alerts left alone, and readReply enforces what code can check (a group
// needs two firing alerts; an alert the model left alone is not swept into the
// leftover group). The window is the Claude tooling POC's: A1, A2, A3 and A5
// share one cause, A4 recurs on its own.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/claude"
)

// pocWindow is the POC's window, in the request's order alert-1 .. alert-5.
func pocWindow() Request {
	a1 := alert("A1", "db-proxy connection_pool_exhausted", StateFiring, 0)
	a2 := alert("A2", "orders-svc http_5xx_rate_above_5pct", StateFiring, time.Minute)
	a3 := alert("A3", "payments-svc p95_latency_above_2s", StateFiring, 2*time.Minute)
	a4 := alert("A4", "report-batch disk_usage_above_85pct", StateFiring, 3*time.Minute)
	a4.Severity, a4.FireCount = "minor", 6
	a5 := alert("A5", "orders-svc pod_restarts", StateFiring, 4*time.Minute)
	req := request(a1, a2, a3, a4, a5)
	req.WindowEnd = t0.Add(10 * time.Minute)
	return req
}

func TestTheSystemPromptStatesTheGroupingRules(t *testing.T) {
	model := &fakeModel{reply: dbGroupDiskApart}
	if _, err := newTestAnalyzer(t, model).Analyze(context.Background(), request(
		alert("a1", "db", StateFiring, 0), alert("a2", "http_5xx", StateFiring, 0), alert("a3", "disk", StateFiring, 0))); err != nil {
		t.Fatal(err)
	}
	system := fmt.Sprint(sentRequest(t, model)["system"])
	for _, want := range []string{
		"at least two firing alerts",   // rule 1
		"15 minutes",                   // rule 2: the cause comes first, close in time
		"recurring",                    // rule 3
		"ungrouped",                    // where an alert left alone goes
		"never invent a change",        // rule 4: name the component, no made-up change
		"Do not return an empty group", // the POC's S2 defect
	} {
		if !strings.Contains(system, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
}

func TestTheReplySchemaAsksForTheUngroupedAlerts(t *testing.T) {
	model := &fakeModel{reply: dbGroupDiskApart}
	if _, err := newTestAnalyzer(t, model).Analyze(context.Background(), request(
		alert("a1", "db", StateFiring, 0), alert("a2", "http_5xx", StateFiring, 0), alert("a3", "disk", StateFiring, 0))); err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprint(sentRequest(t, model)["output_config"])
	if !strings.Contains(schema, "ungrouped") {
		t.Errorf("schema has no ungrouped list: %s", schema)
	}
	if !strings.Contains(schema, "required:[groups ungrouped]") {
		t.Errorf("ungrouped must be required, so the model always decides it: %s", schema)
	}
}

// The POC's S6 answer: one group of four, the recurring alert left alone.
func TestThePOCWindowWithTheRulesFollowed(t *testing.T) {
	reply := `{"groups":[{"title":"db-proxy connection pool exhausted after max_connections was lowered",
	 "summary":"s","reasoning":"r","alert_ids":["alert-1","alert-2","alert-3","alert-5"],
	 "root_causes":[{"description":"db-proxy pool exhausted","confidence_score":95,"evidence":["alert-1"]},
	  {"description":"orders-svc errors and restarts","confidence_score":60,"evidence":["alert-2","alert-5"]}]}],
	 "ungrouped":["alert-4"]}`
	res, err := newTestAnalyzer(t, &fakeModel{reply: reply}).Analyze(context.Background(), pocWindow())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 {
		t.Fatalf("groups %+v: want the one cascade group, A4 neither grouped nor leftover", res.Groups)
	}
	if got := strings.Join(res.Groups[0].AlertIDs, ","); got != "A1,A2,A3,A5" {
		t.Errorf("group %s", got)
	}
}

// The POC's S2 answer (no rules): an empty group, A5 alone in a group of its
// own, and free text in ungrouped. Code keeps the real group only.
func TestThePOCWindowWithTheS2Defects(t *testing.T) {
	reply := `{"groups":[
	 {"title":"db-proxy cascade","summary":"","reasoning":"","alert_ids":["alert-1","alert-2","alert-3"],
	  "root_causes":[{"description":"db-proxy pool exhausted","confidence_score":90,"evidence":["alert-1"]}]},
	 {"title":"Pod restarts","summary":"","reasoning":"","alert_ids":["alert-5"],
	  "root_causes":[{"description":"orders-svc crash loop","confidence_score":50,"evidence":["alert-5"]}]},
	 {"title":"Empty","summary":"","reasoning":"","alert_ids":[],"root_causes":[]}],
	 "ungrouped":["alert-4 recurs daily, so it is left out","alert-4"]}`
	res, err := newTestAnalyzer(t, &fakeModel{reply: reply}).Analyze(context.Background(), pocWindow())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 {
		t.Fatalf("groups %+v: the empty group and the one-alert group are not kept, and A5 (judged alone) is not leftover", res.Groups)
	}
	if got := strings.Join(res.Groups[0].AlertIDs, ","); got != "A1,A2,A3" {
		t.Errorf("group %s", got)
	}
}

func TestAGroupNeedsTwoFiringAlerts(t *testing.T) {
	reply := `{"groups":[
	 {"title":"One firing, one recovered","summary":"","reasoning":"","alert_ids":["alert-1","alert-3"],
	  "root_causes":[{"description":"x","confidence_score":90,"evidence":["alert-1"]}]},
	 {"title":"Pair","summary":"","reasoning":"","alert_ids":["alert-2","alert-4"],
	  "root_causes":[{"description":"y","confidence_score":80,"evidence":["alert-2"]}]}],"ungrouped":[]}`
	res, err := newTestAnalyzer(t, &fakeModel{reply: reply}).Analyze(context.Background(), request(
		alert("a1", "m1", StateFiring, 0), alert("a2", "m2", StateFiring, 0),
		alert("r1", "m3", StateResolving, 0), alert("a4", "m4", StateFiring, 0)))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 || res.Groups[0].Title != "Pair" {
		t.Fatalf("groups %+v: a group with one firing alert is not an incident of its own", res.Groups)
	}
	if got := strings.Join(res.Groups[0].AlertIDs, ","); got != "a2,a4" {
		t.Errorf("group %s", got)
	}
}

func TestAnAlertTheModelLeftAloneIsNotLeftover(t *testing.T) {
	reply := `{"groups":[{"title":"Pair","summary":"","reasoning":"","alert_ids":["alert-1","alert-2"],
	 "root_causes":[{"description":"y","confidence_score":80,"evidence":["alert-1"]}]}],
	 "ungrouped":["alert-3","ghost","alert-1"]}`
	res, err := newTestAnalyzer(t, &fakeModel{reply: reply}).Analyze(context.Background(), request(
		alert("a1", "m1", StateFiring, 0), alert("a2", "m2", StateFiring, 0),
		alert("a3", "m3", StateFiring, 0), alert("a4", "m4", StateFiring, 0)))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 2 {
		t.Fatalf("groups %+v: want the pair and a leftover of a4 only", res.Groups)
	}
	if got := strings.Join(res.Groups[0].AlertIDs, ","); got != "a1,a2" {
		t.Errorf("group %s: an alert both grouped and ungrouped stays in its group", got)
	}
	if left := res.Groups[1]; !left.Leftover || strings.Join(left.AlertIDs, ",") != "a4" {
		t.Errorf("leftover %+v: a3 was left alone on purpose; only a4, placed nowhere, is leftover", left)
	}
}

func TestNothingToGroupIsAnAnswerNotAFailure(t *testing.T) {
	reply := `{"groups":[{"title":"Lone","summary":"","reasoning":"","alert_ids":["alert-1"],"root_causes":[]}],
	 "ungrouped":["alert-2"]}`
	res, err := newTestAnalyzer(t, &fakeModel{reply: reply}).Analyze(context.Background(), request(
		alert("a1", "m1", StateFiring, 0), alert("a2", "m2", StateFiring, 0)))
	if err != nil {
		t.Fatalf("err %v: unrelated alerts are a valid answer, not a reply to retry", err)
	}
	if res.Groups == nil || len(res.Groups) != 0 {
		t.Errorf("groups %#v, want an empty list (never null)", res.Groups)
	}
}

func TestAReplyNamingNoKnownAlertIsStillUnusable(t *testing.T) {
	reply := `{"groups":[],"ungrouped":["ghost","alert-9"]}`
	_, err := newTestAnalyzer(t, &fakeModel{reply: reply}).Analyze(context.Background(), request(
		alert("a1", "m1", StateFiring, 0), alert("a2", "m2", StateFiring, 0)))
	if !errors.Is(err, ErrUnusable) {
		t.Errorf("err %v, want ErrUnusable", err)
	}
}

// flakyModel fails the first `failures` calls with 503, then answers reply.
type flakyModel struct {
	fakeModel
	failures int32
}

func (f *flakyModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.calls.Load() < f.failures {
		f.calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After-Ms", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"upstream connect error"}}`)
		return
	}
	f.fakeModel.ServeHTTP(w, r)
}

func flakyAnalyzer(t *testing.T, m *flakyModel) *Analyzer {
	t.Helper()
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	client := claude.NewClient(claude.Config{APIKey: "test", BaseURL: srv.URL, Timeout: 5 * time.Second})
	return NewAnalyzer(&client, "claude-opus-5-5", 5*time.Second)
}

func TestTwoGatewayHiccupsInARowAreRetried(t *testing.T) {
	m := &flakyModel{fakeModel: fakeModel{reply: dbGroupDiskApart}, failures: 2}
	_, err := flakyAnalyzer(t, m).Analyze(context.Background(), request(
		alert("a1", "db", StateFiring, 0), alert("a2", "http_5xx", StateFiring, 0), alert("a3", "disk", StateFiring, 0)))
	if err != nil {
		t.Fatalf("err %v: two 503s in a row must be absorbed by the retries", err)
	}
	if n := m.calls.Load(); n != 3 {
		t.Errorf("calls %d, want 3 (the call and 2 retries)", n)
	}
}

func TestThreeGatewayFailuresInARowFail(t *testing.T) {
	m := &flakyModel{fakeModel: fakeModel{reply: dbGroupDiskApart}, failures: 3}
	_, err := flakyAnalyzer(t, m).Analyze(context.Background(), request(
		alert("a1", "db", StateFiring, 0), alert("a2", "http_5xx", StateFiring, 0)))
	if !errors.Is(err, ErrCall) {
		t.Errorf("err %v, want ErrCall", err)
	}
	if n := m.calls.Load(); n != 3 {
		t.Errorf("calls %d, want 3: no more than 2 retries", n)
	}
}
