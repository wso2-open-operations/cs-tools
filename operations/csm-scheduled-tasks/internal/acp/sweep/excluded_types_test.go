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
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParseExcludedProjectTypes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      string
		want    []string
		wantErr string
	}{
		{name: "empty excludes none", in: "", want: nil},
		{name: "whitespace and commas only excludes none", in: " , ,, ", want: nil},
		{name: "one type", in: "evaluation_subscription", want: []string{"evaluation_subscription"}},
		{name: "normalised", in: "  Cloud_Support , INTERNAL,,", want: []string{"cloud_support", "internal"}},
		{name: "duplicates are harmless", in: "internal,internal, Internal", want: []string{"internal"}},
		{name: "a type outside the default four is accepted", in: "professional_services", want: []string{"professional_services"}},
		{name: "unknown value is refused by name", in: "internal,cloud-support", wantErr: "\"cloud-support\""},
		{name: "a display name is refused", in: "Cloud Support", wantErr: "not a known project type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseExcludedProjectTypes(tc.in)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if got == nil {
				t.Fatal("got a nil map: an empty list must be non-nil, nil means the default")
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", sortedTypes(got), tc.want)
			}
			for _, w := range tc.want {
				if !got[w] {
					t.Errorf("%q missing from %v", w, sortedTypes(got))
				}
			}
		})
	}
}

func TestDefaultExcludedProjectTypesAreKnown(t *testing.T) {
	got := sortedTypes(nil)
	want := []string{"cloud_evaluation_support", "cloud_support", "evaluation_subscription", "internal", "internal_app_support"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("default = %v, want %v", got, want)
	}
	for _, ty := range got {
		if !knownSubscriptionTypes[ty] {
			t.Errorf("default %q is not a known type", ty)
		}
	}
}

// listedTypes lists one project per type, each due for a notice, ids p1..pN.
func listedTypes(now time.Time, types []string) *mockEntityReader {
	end := now.AddDate(0, 0, 89).Format(time.RFC3339)
	var parts []string
	for i, ty := range types {
		parts = append(parts, fmt.Sprintf(`{"suspensionProcessOverridden": false, "id":"p%d","endDate":"%s","subscriptionType":"%s"}`, i+1, end, ty))
	}
	body := fmt.Sprintf(`{"projects":[%s],"total":%d,"hasMore":false}`, strings.Join(parts, ","), len(types))
	return &mockEntityReader{searchProjectsFn: func(context.Context, []byte) ([]byte, error) { return []byte(body), nil }}
}

func TestRunWith_ConfiguredExcludedTypes(t *testing.T) {
	now := time.Date(2026, 7, 28, 0, 0, 0, 0, time.UTC)
	types := []string{"subscription", "evaluation_subscription", "cloud_support", "cloud_evaluation_support", "internal", "professional_services", "internal_app_support"}
	for _, tc := range []struct {
		name         string
		excluded     map[string]bool
		wantFiltered int
		wantNoticed  []string
	}{
		{name: "nil is the default list", excluded: nil, wantFiltered: 5, wantNoticed: []string{"p1", "p6"}},
		{name: "empty map excludes none", excluded: map[string]bool{}, wantFiltered: 0, wantNoticed: []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7"}},
		{name: "only evaluation_subscription", excluded: map[string]bool{"evaluation_subscription": true}, wantFiltered: 1, wantNoticed: []string{"p1", "p3", "p4", "p5", "p6", "p7"}},
		{name: "a type outside the default", excluded: map[string]bool{"professional_services": true}, wantFiltered: 1, wantNoticed: []string{"p1", "p2", "p3", "p4", "p5", "p7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := listedTypes(now, types)
			ntf := delivering()
			result, err := RunWith(context.Background(), reader, CSMDetails(reader), &mockProjectUpdater{}, ntf, now, "", nil, Options{ExcludedTypes: tc.excluded})
			if err != nil {
				t.Fatalf("RunWith() error = %v", err)
			}
			if result.ProjectsFiltered != tc.wantFiltered || len(result.Failures) != 0 || result.ProjectsActed != len(tc.wantNoticed) {
				t.Errorf("filtered=%d acted=%d failures=%d, want %d/%d/0", result.ProjectsFiltered, result.ProjectsActed, len(result.Failures), tc.wantFiltered, len(tc.wantNoticed))
			}
			var got []string
			for _, n := range ntf.sent {
				got = append(got, n.ProjectID)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.wantNoticed) {
				t.Errorf("notices for %v, want %v", got, tc.wantNoticed)
			}
		})
	}
}

func TestRunWith_ExcludedTypesDoNotCountAgainstTheCap(t *testing.T) {
	now := time.Date(2026, 7, 28, 0, 0, 0, 0, time.UTC)
	reader := listedTypes(now, []string{"cloud_support", "cloud_support", "subscription", "subscription"})
	ntf := delivering()
	result, err := RunWith(context.Background(), reader, CSMDetails(reader), &mockProjectUpdater{}, ntf, now, "", nil,
		Options{Limit: 1, ExcludedTypes: map[string]bool{"cloud_support": true}})
	if err != nil {
		t.Fatalf("RunWith() error = %v", err)
	}
	if result.ProjectsFiltered != 2 || result.ProjectsActed != 1 || result.NotEvaluatedByLimit != 1 || len(result.Failures) != 0 {
		t.Errorf("filtered=%d acted=%d notEvaluated=%d failures=%d, want 2/1/1/0", result.ProjectsFiltered, result.ProjectsActed, result.NotEvaluatedByLimit, len(result.Failures))
	}
}

func TestRunWith_ScopedRunHonoursConfiguredExcludedTypes(t *testing.T) {
	now := time.Date(2026, 7, 28, 0, 0, 0, 0, time.UTC)
	end := now.AddDate(0, 0, 89).Format(time.RFC3339)
	for _, tc := range []struct {
		name         string
		excluded     map[string]bool
		wantFiltered int
		wantSent     int
	}{
		{name: "default skips cloud_support", excluded: nil, wantFiltered: 1, wantSent: 0},
		{name: "empty list processes cloud_support", excluded: map[string]bool{}, wantFiltered: 0, wantSent: 1},
		{name: "another list processes cloud_support", excluded: map[string]bool{"internal": true}, wantFiltered: 0, wantSent: 1},
		{name: "list naming it skips it", excluded: map[string]bool{"cloud_support": true}, wantFiltered: 1, wantSent: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &mockEntityReader{getProjectFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"suspensionProcessOverridden": false, "id":"p1","endDate":"` + end + `","subscriptionType":"cloud_support"}`), nil
			}}
			ntf := delivering()
			result, err := RunWith(context.Background(), reader, CSMDetails(reader), &mockProjectUpdater{}, ntf, now, "p1", nil, Options{ExcludedTypes: tc.excluded})
			if err != nil || result.ProjectsFiltered != tc.wantFiltered || len(ntf.sent) != tc.wantSent {
				t.Errorf("err=%v filtered=%d sent=%d, want nil/%d/%d", err, result.ProjectsFiltered, len(ntf.sent), tc.wantFiltered, tc.wantSent)
			}
		})
	}
}
