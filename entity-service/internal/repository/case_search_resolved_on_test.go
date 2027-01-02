// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package repository

import (
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const resolvedOnLookupSQL = `wi.id = ANY(ARRAY(SELECT id FROM "case" WHERE resolved_on >= `

func TestResolvedOnLowerBoundClause(t *testing.T) {
	now := time.Date(2030, time.June, 15, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		start  time.Time
		lookup bool
	}{
		{"today", now.Add(-12 * time.Hour), true},
		{"in the future", now.Add(24 * time.Hour), true},
		{"exactly at the window edge", now.Add(-resolvedOnLookupWindow), true},
		{"just past the window edge", now.Add(-resolvedOnLookupWindow - time.Nanosecond), false},
		{"ten years back", now.AddDate(-10, 0, 0), false},
	} {
		want := "c.resolved_on >= $7"
		if tc.lookup {
			want = resolvedOnLookupSQL + "$7))"
		}
		if got := resolvedOnLowerBoundClause(tc.start, now, "$7"); got != want {
			t.Errorf("%s: got %q, want %q", tc.name, got, want)
		}
	}
}

func TestBuildCaseSearchWhere_ResolvedOnBounds(t *testing.T) {
	recent := time.Now().UTC().Add(-24 * time.Hour)
	old := time.Now().UTC().AddDate(-10, 0, 0)
	end := time.Now().UTC()
	number := "CS-TEST-1"

	for _, tc := range []struct {
		name       string
		start, end *time.Time
		want       []string
		absent     []string
	}{
		{"recent lower bound", &recent, nil,
			[]string{resolvedOnLookupSQL + "$2))"}, []string{"c.resolved_on"}},
		{"old lower bound", &old, nil,
			[]string{"c.resolved_on >= $2"}, []string{resolvedOnLookupSQL}},
		{"upper bound only", nil, &end,
			[]string{"c.resolved_on <= $2"}, []string{"c.resolved_on >=", resolvedOnLookupSQL}},
		{"recent lower and upper bound", &recent, &end,
			[]string{resolvedOnLookupSQL + "$2))", "c.resolved_on <= $3"}, []string{"c.resolved_on >="}},
		{"old lower and upper bound", &old, &end,
			[]string{"c.resolved_on >= $2", "c.resolved_on <= $3"}, []string{resolvedOnLookupSQL}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// number binds $1, so the bounds start at $2.
			where, args, next, err := buildCaseSearchWhere(domain.SearchCasesRequest{
				Parsed: domain.ParsedCaseFilters{Number: &number, ResolvedStartDate: tc.start, ResolvedEndDate: tc.end},
			}, SearchScope{Unrestricted: true})
			if err != nil {
				t.Fatal(err)
			}
			bounds := 0
			for _, b := range []*time.Time{tc.start, tc.end} {
				if b != nil {
					bounds++
				}
			}
			if len(args) != 1+bounds || next != len(args)+1 {
				t.Fatalf("args = %v, next = %d, want %d args", args, next, 1+bounds)
			}
			i := 1
			for _, b := range []*time.Time{tc.start, tc.end} {
				if b == nil {
					continue
				}
				if got, ok := args[i].(*time.Time); !ok || !got.Equal(*b) {
					t.Errorf("args[%d] = %v, want %v", i, args[i], *b)
				}
				i++
			}
			for _, want := range tc.want {
				if !strings.Contains(where, want) {
					t.Errorf("missing %q in %s", want, where)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(where, absent) {
					t.Errorf("unexpected %q in %s", absent, where)
				}
			}
		})
	}
}
