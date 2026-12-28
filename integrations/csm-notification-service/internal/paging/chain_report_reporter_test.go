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

package paging

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The reporter's wire to entity-service, and the details of a snapshot.

// chainServer is an entity-service stand-in: it answers each PUT with the
// next status of answers (the last one repeats) and records what it saw.
type chainServer struct {
	mu      sync.Mutex
	answers []int
	hits    atomic.Int32
	method  string
	uri     string
	ctype   string
	body    []byte
	first   chan struct{}
}

func newChainClient(t *testing.T, answers ...int) (*EntityClient, *chainServer) {
	t.Helper()
	cs := &chainServer{answers: answers, first: make(chan struct{}, 1)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(cs.hits.Add(1))
		b, _ := io.ReadAll(r.Body)
		cs.mu.Lock()
		cs.method, cs.uri, cs.ctype, cs.body = r.Method, r.RequestURI, r.Header.Get("Content-Type"), b
		status := cs.answers[min(n, len(cs.answers))-1]
		cs.mu.Unlock()
		select {
		case cs.first <- struct{}{}:
		default:
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	t.Cleanup(tokenSrv.Close)
	return NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"}), cs
}

func sampleReport() CallAlertChainReport {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	return chainReportOf(LadderSRE, reportPlan(at), chainRunning, "", nil, at)
}

// 12. PUT /call-alert-chains/{chain id, path-escaped}, JSON body, no chain
// id or email in the body.
func TestChainReporter_PutsTheSnapshotToItsPath(t *testing.T) {
	c, cs := newChainClient(t, http.StatusOK)
	rep := sampleReport()
	r := NewChainReporter(c)
	r.send(context.Background(), rep)

	if cs.hits.Load() != 1 {
		t.Fatalf("%d requests; want 1", cs.hits.Load())
	}
	if cs.method != http.MethodPut || cs.uri != "/call-alert-chains/"+rep.ChainID {
		t.Errorf("request = %s %s; want PUT /call-alert-chains/%s", cs.method, cs.uri, rep.ChainID)
	}
	if cs.ctype != "application/json" {
		t.Errorf("content type = %q", cs.ctype)
	}
	var got map[string]any
	if err := json.Unmarshal(cs.body, &got); err != nil {
		t.Fatalf("body is not JSON: %v: %s", err, cs.body)
	}
	for _, k := range []string{"targetType", "targetId", "ladder", "status", "startedAt", "reportedAt", "levels"} {
		if _, ok := got[k]; !ok {
			t.Errorf("body lacks %q: %s", k, cs.body)
		}
	}
	if _, ok := got["chainId"]; ok || strings.Contains(string(cs.body), "@") {
		t.Errorf("body carries the chain id or an email: %s", cs.body)
	}
	if got["status"] != "running" || got["ladder"] != "SRE" || got["targetType"] != "incident" {
		t.Errorf("body = %s", cs.body)
	}
}

func TestChainReporter_PathEscapesTheChainID(t *testing.T) {
	c, cs := newChainClient(t, http.StatusOK)
	rep := sampleReport()
	rep.ChainID = "SRE:incident:a/b c?d:1"
	NewChainReporter(c).send(context.Background(), rep)
	if want := "/call-alert-chains/SRE:incident:a%2Fb%20c%3Fd:1"; cs.uri != want {
		t.Errorf("request uri = %q; want %q", cs.uri, want)
	}
}

// 13. Retries.
func TestChainReporter_RetryRules(t *testing.T) {
	cases := []struct {
		name    string
		answers []int
		hits    int32
	}{
		{"429 is retried", []int{429, 200}, 2},
		{"500 is retried", []int{500, 200}, 2},
		{"502 then 503 then ok", []int{502, 503, 200}, 3},
		{"gives up after 3 attempts", []int{500, 500, 500, 200}, 3},
		{"429 forever gives up after 3", []int{429}, 3},
		{"400 is not retried", []int{400, 200}, 1},
		{"404 is not retried", []int{404, 200}, 1},
		{"409 is not retried", []int{409, 200}, 1},
		{"200 is sent once", []int{200}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, cs := newChainClient(t, tc.answers...)
			r := NewChainReporter(c)
			r.retryDelay = time.Millisecond
			r.send(context.Background(), sampleReport())
			if got := cs.hits.Load(); got != tc.hits {
				t.Errorf("%d requests; want %d", got, tc.hits)
			}
		})
	}
}

// A cancelled context during the backoff returns at once, with no more tries.
func TestChainReporter_CancelDuringBackoffReturns(t *testing.T) {
	c, cs := newChainClient(t, http.StatusInternalServerError)
	r := NewChainReporter(c)
	r.retryDelay = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.send(ctx, sampleReport()); close(done) }()
	select {
	case <-cs.first:
	case <-time.After(2 * time.Second):
		t.Fatal("the first request never arrived")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("send did not return after the context was cancelled during backoff")
	}
	if got := cs.hits.Load(); got != 1 {
		t.Errorf("%d requests; want 1", got)
	}
}

// 14. Snapshot details.
func detailPlan(at time.Time) LadderState {
	return LadderState{Plan: Plan{
		Trigger: Trigger{IncidentID: "6f1c2a9e-1b2c-4d5e-8f90-1234567890ab", Priority: "P2", Record: RecordCase, At: at},
		Channel: ChannelCall,
	}}
}

func TestChainReportOf_ReferenceFallsBackToTheWSO2CaseID(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	st := detailPlan(at)
	st.Plan.Trigger.WSO2CaseID = "WSO2-1001"
	if got := chainReportOf(LadderCRE, st, chainRunning, "", nil, at).Reference; got != "WSO2-1001" {
		t.Errorf("reference = %q; want the WSO2 case id", got)
	}
	st.Plan.Trigger.Number = "CS0001"
	if got := chainReportOf(LadderCRE, st, chainRunning, "", nil, at).Reference; got != "CS0001" {
		t.Errorf("reference = %q; the number wins when there is one", got)
	}
}

func TestChainReportName_Bounds(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"empty", "", "Unnamed"},
		{"spaces only", "  \t ", "Unnamed"},
		{"an email", "rae@example.com", "Unnamed"},
		{"trimmed", "  Rae Example ", "Rae Example"},
		{"exactly 200 kept", strings.Repeat("a", 200), strings.Repeat("a", 200)},
		{"201 cut to 200", strings.Repeat("a", 201), strings.Repeat("a", 200)},
		{"200 multi-byte kept", strings.Repeat("é", 200), strings.Repeat("é", 200)},
		{"201 multi-byte cut by runes", strings.Repeat("é", 201), strings.Repeat("é", 200)},
	}
	for _, c := range cases {
		if got := reportName(c.in); got != c.want {
			t.Errorf("%s: reportName = %d runes %q; want %d runes", c.name, len([]rune(got)), got, len([]rune(c.want)))
		}
	}
	// And through the snapshot.
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	st := detailPlan(at)
	st.Plan.Calls = []PlannedCall{
		{Level: Level0, Ordinal: 1, At: at, Recipient: Recipient{Name: strings.Repeat("x", 250)}},
		{Level: Level0, Ordinal: 2, At: at, Recipient: Recipient{Name: "   "}},
	}
	r := chainReportOf(LadderCRE, st, chainRunning, "", nil, at)
	if got := r.Levels[0].Calls[0].Name; len([]rune(got)) != 200 {
		t.Errorf("a long name has %d runes; want 200", len([]rune(got)))
	}
	if got := r.Levels[0].Calls[1].Name; got != "Unnamed" {
		t.Errorf("a blank name = %q; want Unnamed", got)
	}
}

func TestChainReportOf_CallCountBound(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		calls   int
		cut     bool
		wantLen int
	}{{chainReportMaxCalls, false, 200}, {chainReportMaxCalls + 1, true, 200}} {
		st := detailPlan(at)
		for i := 0; i < c.calls; i++ {
			st.Plan.Calls = append(st.Plan.Calls, PlannedCall{Level: Level0, Ordinal: 1, At: at, Recipient: Recipient{Name: "P"}})
		}
		lv := chainReportOf(LadderCRE, st, chainRunning, "", nil, at).Levels[0]
		if len(lv.Calls) != c.wantLen {
			t.Errorf("%d calls: %d reported; want %d", c.calls, len(lv.Calls), c.wantLen)
		}
		has := len(lv.Issues) == 1 && lv.Issues[0] == chainCallsNotShown
		if has != c.cut || (!c.cut && len(lv.Issues) != 0) {
			t.Errorf("%d calls: issues = %v; cut = %v", c.calls, lv.Issues, c.cut)
		}
	}
}

func TestChainReportOf_LevelOpenedOnlyByAnIssueTakesTheIssueTime(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	st := detailPlan(at)
	st.Plan.Calls = []PlannedCall{{Level: Level0, Ordinal: 1, At: at, Recipient: Recipient{Name: "Rae Example"}}}
	issueAt := at.Add(15 * time.Minute)
	st.Plan.Issues = []PlanIssue{{Level: Level2, At: issueAt, Reason: "NO_RECIPIENTS", Detail: "nobody@example.com"}}
	r := chainReportOf(LadderCRE, st, chainRunning, "", nil, at)
	if len(r.Levels) != 2 {
		t.Fatalf("levels = %+v; want the call's and the issue's", r.Levels)
	}
	got := r.Levels[1]
	if got.Level != "L2" || !got.At.Equal(issueAt) || got.Calls == nil || len(got.Calls) != 0 || len(got.Issues) != 1 || got.Issues[0] != "NO_RECIPIENTS" {
		t.Errorf("issue-only level = %+v", got)
	}
}

func TestChainReportOf_NextAtAndEndedAt(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	now := at.Add(20 * time.Minute)
	st := reportPlan(at)
	for i := range st.Placed {
		st.Placed[i] = true
	}
	if r := chainReportOf(LadderSRE, st, chainRunning, "", nil, now); r.NextAt != nil || r.EndedAt != nil {
		t.Errorf("all calls placed on a running chain: next %v ended %v; want both nil", r.NextAt, r.EndedAt)
	}
	// An ended snapshot with no end time is stamped with now.
	ended := chainReportOf(LadderSRE, st, chainFinished, "", nil, now)
	if ended.EndedAt == nil || !ended.EndedAt.Equal(now) {
		t.Errorf("endedAt = %v; want now %v", ended.EndedAt, now)
	}
	// With one, that one.
	at2 := at.Add(time.Minute)
	if got := chainReportOf(LadderSRE, st, chainStopped, "x", &at2, now); got.EndedAt == nil || !got.EndedAt.Equal(at2) {
		t.Errorf("endedAt = %v; want %v", got.EndedAt, at2)
	}
}

// 15. wasPlaced: a call at exactly the stop instant is not counted as placed.
func TestWasPlaced_StopInstantIsNotPlaced(t *testing.T) {
	stop := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	call := func(at time.Time) PlannedCall { return PlannedCall{At: at} }
	if wasPlaced(nil, call(stop), &stop) {
		t.Error("a call due at exactly the stop instant counts as placed")
	}
	if !wasPlaced(nil, call(stop.Add(-time.Nanosecond)), &stop) {
		t.Error("a call due just before the stop does not count as placed")
	}
	if wasPlaced(nil, call(stop.Add(time.Nanosecond)), &stop) {
		t.Error("a call due after the stop counts as placed")
	}
	if !wasPlaced(nil, call(stop), nil) {
		t.Error("with no stop, an unrecorded call is taken as placed")
	}
	// With recorded flags the stop time is not consulted.
	if !wasPlaced([]bool{true}, call(stop), &stop) || wasPlaced([]bool{false}, call(stop.Add(-time.Hour)), &stop) {
		t.Error("recorded placed flags must win over the stop time")
	}
}
