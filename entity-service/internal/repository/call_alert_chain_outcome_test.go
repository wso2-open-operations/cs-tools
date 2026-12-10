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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

import (
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func outcomeReport(outcomes ...string) domain.CallAlertChainReport {
	at := time.Date(2026, 12, 9, 8, 6, 0, 0, time.UTC)
	calls := make([]domain.CallAlertChainCall, len(outcomes))
	for i, o := range outcomes {
		calls[i] = domain.CallAlertChainCall{Name: "Amy Example", Attempt: i + 1, At: at.Add(time.Duration(i) * time.Minute), Outcome: o}
	}
	return domain.CallAlertChainReport{Status: "running", Levels: []domain.CallAlertChainLevel{{Level: "L0", Role: "First responders", At: at, Calls: calls}}}
}

// sameCallReport is one level whose calls share name, attempt and time: two
// people with the same display name, called on the same attempt at once.
func sameCallReport(outcomes ...string) domain.CallAlertChainReport {
	r := outcomeReport(outcomes...)
	for i := range r.Levels[0].Calls {
		r.Levels[0].Calls[i].Attempt = 1
		r.Levels[0].Calls[i].At = r.Levels[0].At
	}
	return r
}

func outcomesOf(r domain.CallAlertChainReport) []string {
	var out []string
	for _, l := range r.Levels {
		for _, c := range l.Calls {
			out = append(out, c.Outcome)
		}
	}
	return out
}

// A definite outcome (called, posted, failed) replaces a call shown as
// scheduled or cancelled, never the other way, and a call the other report
// does not have is left alone.
func TestMergeChainOutcomes(t *testing.T) {
	cases := []struct {
		name        string
		into, from  domain.CallAlertChainReport
		want        []string
		wantChanged bool
	}{
		{"cancelled becomes called", outcomeReport("cancelled", "cancelled"), outcomeReport("called", "scheduled"),
			[]string{"called", "cancelled"}, true},
		{"scheduled becomes failed", outcomeReport("scheduled"), outcomeReport("failed"), []string{"failed"}, true},
		{"called is never undone", outcomeReport("called", "posted"), outcomeReport("cancelled", "scheduled"),
			[]string{"called", "posted"}, false},
		{"one definite outcome does not replace another", outcomeReport("failed"), outcomeReport("called"), []string{"failed"}, false},
		{"nothing to take", outcomeReport("cancelled"), outcomeReport("cancelled"), []string{"cancelled"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, changed := mergeChainOutcomes(c.into, c.from)
			if changed != c.wantChanged || !equalStrings(outcomesOf(got), c.want) {
				t.Fatalf("merge = %v changed=%v; want %v changed=%v", outcomesOf(got), changed, c.want, c.wantChanged)
			}
		})
	}

	t.Run("a call is matched by level, attempt, time and name", func(t *testing.T) {
		from := outcomeReport("called")
		from.Levels[0].Calls[0].Name = "Someone Else"
		got, changed := mergeChainOutcomes(outcomeReport("cancelled"), from)
		if changed || outcomesOf(got)[0] != "cancelled" {
			t.Fatalf("another person's outcome was taken: %v", outcomesOf(got))
		}
	})

	// Two people with one display name, called on the same attempt at once,
	// are told apart by their order in the level, which the sender keeps.
	t.Run("same-name calls keep their own outcomes", func(t *testing.T) {
		cases := []struct {
			into, from domain.CallAlertChainReport
			want       []string
		}{
			{sameCallReport("called", "cancelled"), sameCallReport("called", "scheduled"), []string{"called", "cancelled"}},
			{sameCallReport("cancelled", "cancelled"), sameCallReport("called", "scheduled"), []string{"called", "cancelled"}},
			{sameCallReport("cancelled", "cancelled"), sameCallReport("scheduled", "called"), []string{"cancelled", "called"}},
		}
		for _, c := range cases {
			if got, _ := mergeChainOutcomes(c.into, c.from); !equalStrings(outcomesOf(got), c.want) {
				t.Errorf("merge %v <- %v = %v; want %v", outcomesOf(c.into), outcomesOf(c.from), outcomesOf(got), c.want)
			}
		}
	})

	t.Run("the stored report is not modified in place", func(t *testing.T) {
		into := outcomeReport("cancelled")
		_, _ = mergeChainOutcomes(into, outcomeReport("called"))
		if into.Levels[0].Calls[0].Outcome != "cancelled" {
			t.Fatal("merge wrote into its input")
		}
	})
}
