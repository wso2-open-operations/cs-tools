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

package cloudmau

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"
)

// fakeMoesif answers each aggregation with buckets for the asked month and partition.
type fakeMoesif struct {
	calls []struct {
		from, to time.Time
		aggs     map[string]any
	}
	// answers by month (YYYY-MM): bucket key -> users; leftOut is sum_other_doc_count.
	answers map[string]map[string]int
	leftOut int64
	err     error
	// errMonth fails only the aggregations of that month (YYYY-MM).
	errMonth map[string]error
}

func (f *fakeMoesif) AggregateEvents(_ context.Context, from, to time.Time, aggs map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, struct {
		from, to time.Time
		aggs     map[string]any
	}{from, to, aggs})
	if f.err != nil {
		return nil, f.err
	}
	if err := f.errMonth[from.Format("2006-01")]; err != nil {
		return nil, err
	}
	buckets := []any{}
	keys := []string{}
	for k := range f.answers[from.Format("2006-01")] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		buckets = append(buckets, map[string]any{
			"key": k, "doc_count": json.Number("10"),
			"users": map[string]any{"value": json.Number(fmt.Sprint(f.answers[from.Format("2006-01")][k]))},
		})
	}
	return map[string]any{"active": map[string]any{"doc_count": json.Number("99"), "orgs": map[string]any{
		"sum_other_doc_count": json.Number(fmt.Sprint(f.leftOut)), "buckets": buckets,
	}}}, nil
}

type fakeRecorder struct {
	batches []Batch
	err     error
}

func (f *fakeRecorder) Record(_ context.Context, b Batch) error {
	f.batches = append(f.batches, b)
	return f.err
}

var runAt = time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC)

func clock() time.Time { return runAt }

func TestRunCountsPreviousAndCurrentMonth(t *testing.T) {
	src := &fakeMoesif{answers: map[string]map[string]int{
		"2026-11": {"0F6C1A52-AAAA": 7, "globex": 3},
		"2026-12": {"acme": 2},
	}}
	dst := &fakeRecorder{}
	if err := Run(src, dst, Options{}, clock)(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(src.calls) != 2 {
		t.Fatalf("calls = %d", len(src.calls))
	}
	nov, dec := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if !src.calls[0].from.Equal(nov) || !src.calls[0].to.Equal(dec) {
		t.Errorf("November window = %v..%v", src.calls[0].from, src.calls[0].to)
	}
	if !src.calls[1].from.Equal(dec) || !src.calls[1].to.Equal(runAt) {
		t.Errorf("December window = %v..%v, want up to now", src.calls[1].from, src.calls[1].to)
	}
	if len(dst.batches) != 2 || dst.batches[0].Month != "2026-11" || dst.batches[1].Month != "2026-12" {
		t.Fatalf("batches = %+v", dst.batches)
	}
	got := map[string]int{}
	for _, it := range dst.batches[0].Items {
		got[it.OrgID] = it.ActiveUsers
	}
	if got["0f6c1a52-aaaa"] != 7 || got["globex"] != 3 || len(got) != 2 {
		t.Errorf("November items = %v (ids lower-cased)", got)
	}
	if !dst.batches[1].ComputedAt.Equal(runAt) {
		t.Errorf("computedAt = %v", dst.batches[1].ComputedAt)
	}
}

func TestRunRecordsAMonthWithNoActivity(t *testing.T) {
	dst := &fakeRecorder{}
	if err := Run(&fakeMoesif{}, dst, Options{}, clock)(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(dst.batches) != 2 || len(dst.batches[0].Items) != 0 {
		t.Fatalf("batches = %+v, want one empty batch per month", dst.batches)
	}
	// entity-service refuses a missing or null items, so an empty month must go out as `"items":[]`.
	body, err := json.Marshal(dst.batches[0])
	if err != nil || !strings.Contains(string(body), `"items":[]`) {
		t.Fatalf("an empty month is sent as %s (%v), want an empty items list", body, err)
	}
}

func TestRunSplitsIntoBatches(t *testing.T) {
	orgs := map[string]int{}
	for i := 0; i < 5; i++ {
		orgs[fmt.Sprintf("org-%d", i)] = i
	}
	dst := &fakeRecorder{}
	src := &fakeMoesif{answers: map[string]map[string]int{"2026-12": orgs}}
	if err := Run(src, dst, Options{BatchSize: 2}, clock)(context.Background()); err != nil {
		t.Fatal(err)
	}
	// November: one empty batch; December: 2 + 2 + 1. Only each month's last batch is final.
	if len(dst.batches) != 4 || len(dst.batches[3].Items) != 1 {
		t.Fatalf("batches = %d", len(dst.batches))
	}
	for i, want := range []bool{true, false, false, true} {
		if dst.batches[i].Final != want {
			t.Errorf("batch %d (%s) final = %v, want %v", i, dst.batches[i].Month, dst.batches[i].Final, want)
		}
	}
}

func TestRunTriesBothMonthsWhenOneFails(t *testing.T) {
	dst := &fakeRecorder{}
	src := &fakeMoesif{
		answers:  map[string]map[string]int{"2026-12": {"acme": 3}},
		errMonth: map[string]error{"2026-11": errors.New("moesif timeout")},
	}
	err := Run(src, dst, Options{}, clock)(context.Background())
	if err == nil || !strings.Contains(err.Error(), "2026-11") || strings.Contains(err.Error(), "2026-12") {
		t.Fatalf("err = %v, want only November's failure", err)
	}
	if len(dst.batches) != 1 || dst.batches[0].Month != "2026-12" || !dst.batches[0].Final {
		t.Fatalf("December not stored after November failed: %+v", dst.batches)
	}
	// Both failing reports both.
	src.errMonth["2026-12"] = errors.New("moesif timeout")
	err = Run(src, &fakeRecorder{}, Options{}, clock)(context.Background())
	if err == nil || !strings.Contains(err.Error(), "2026-11") || !strings.Contains(err.Error(), "2026-12") {
		t.Fatalf("err = %v, want both months", err)
	}
}

func TestAggregationMatchesExcludedActionsLiterally(t *testing.T) {
	// A "*" or "?" in an excluded action is not a wildcard: unescaped, "*" would leave out nearly every action.
	body, _ := json.Marshal(Aggregation([]string{`we*ird?\name`}, 10, 0, 1))
	if want := `"wildcard":{"action_name.raw":"*.we\\*ird\\?\\\\name"}`; !strings.Contains(string(body), want) {
		t.Fatalf("aggregation lacks %s:\n%s", want, body)
	}
}

func TestRunFailsWhenOrgsAreLeftOut(t *testing.T) {
	dst := &fakeRecorder{}
	err := Run(&fakeMoesif{leftOut: 12}, dst, Options{}, clock)(context.Background())
	if err == nil || !strings.Contains(err.Error(), "WSO2_CLOUD_MAU_PARTITIONS") {
		t.Fatalf("err = %v", err)
	}
	if len(dst.batches) != 0 {
		t.Fatal("a month with orgs left out must store nothing")
	}
}

func TestRunPartitions(t *testing.T) {
	src := &fakeMoesif{}
	if err := Run(src, &fakeRecorder{}, Options{Partitions: 3}, clock)(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(src.calls) != 6 {
		t.Fatalf("calls = %d, want 3 per month", len(src.calls))
	}
	terms := src.calls[2].aggs["active"].(map[string]any)["aggs"].(map[string]any)["orgs"].(map[string]any)["terms"].(map[string]any)
	include := terms["include"].(map[string]any)
	if include["partition"] != 2 || include["num_partitions"] != 3 {
		t.Errorf("include = %v", include)
	}
}

func TestRunDryRunStoresNothing(t *testing.T) {
	dst := &fakeRecorder{}
	src := &fakeMoesif{answers: map[string]map[string]int{"2026-12": {"acme": 2}}}
	if err := Run(src, dst, Options{DryRun: true}, clock)(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(dst.batches) != 0 {
		t.Fatal("dry run stored counts")
	}
}

func TestRunSkipsOddKeysAndKeepsTheLargerOfCaseVariants(t *testing.T) {
	dst := &fakeRecorder{}
	src := &fakeMoesif{answers: map[string]map[string]int{"2026-12": {"ACME": 2, "acme": 5, "": 9, "a/b": 4}}}
	var logs bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	if err := Run(src, dst, Options{}, clock)(context.Background()); err != nil {
		t.Fatal(err)
	}
	items := dst.batches[1].Items
	if len(items) != 1 || items[0].OrgID != "acme" || items[0].ActiveUsers != 5 {
		t.Fatalf("items = %+v", items)
	}
	// The larger count may undercount, so the run says how many ids came in more than one case.
	if !strings.Contains(logs.String(), `"month":"2026-12","orgs":1,"activeUsers":5,"skippedOrgIds":2,"caseVariantOrgIds":1`) {
		t.Errorf("log does not report the case variants: %s", logs.String())
	}
}

func TestRunErrors(t *testing.T) {
	if err := Run(&fakeMoesif{err: errors.New("moesif down")}, &fakeRecorder{}, Options{}, clock)(context.Background()); err == nil {
		t.Error("a Moesif failure must fail the run")
	}
	src := &fakeMoesif{answers: map[string]map[string]int{"2026-11": {"acme": 1}}}
	if err := Run(src, &fakeRecorder{err: errors.New("503")}, Options{}, clock)(context.Background()); err == nil {
		t.Error("a store failure must fail the run")
	}
}

func TestAggregationExcludesTheAutomaticActions(t *testing.T) {
	body, _ := json.Marshal(Aggregation(DefaultExcludedActions, 10000, 0, 1))
	s := string(body)
	for _, want := range []string{
		`"term":{"action_name.raw":"registered-gateway"}`,
		`"wildcard":{"action_name.raw":"*.rotated-gateway-token"}`,
		`"field":"company_id.raw","size":10000`,
		`"cardinality":{"field":"user_id.raw","precision_threshold":40000}`,
		`{"exists":{"field":"action_name"}}`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("aggregation lacks %s:\n%s", want, s)
		}
	}
	if strings.Contains(s, "include") {
		t.Error("one partition must not send include")
	}
}

func TestParseRefusesAnUnexpectedShape(t *testing.T) {
	for _, aggs := range []map[string]any{
		{},
		{"active": map[string]any{}},
		{"active": map[string]any{"orgs": map[string]any{"buckets": []any{map[string]any{"key": "a"}}}}},
		{"active": map[string]any{"orgs": map[string]any{"buckets": []any{map[string]any{"key": "a", "users": map[string]any{"value": json.Number("-1")}}}}}},
	} {
		if _, _, err := parse(aggs); err == nil {
			t.Errorf("parse(%v) accepted", aggs)
		}
	}
}

func TestClientPostsTheBatch(t *testing.T) {
	var got Batch
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
		case recordPath:
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer t" {
				t.Errorf("%s with %q", r.Method, r.Header.Get("Authorization"))
			}
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = w.Write([]byte(`{"month":"2026-12","recorded":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	batch := Batch{Month: "2026-12", ComputedAt: runAt, Items: []OrgCount{{OrgID: "acme", ActiveUsers: 2}}}
	if err := c.Record(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if got.Month != "2026-12" || len(got.Items) != 1 || got.Items[0].OrgID != "acme" {
		t.Errorf("posted %+v", got)
	}
}
