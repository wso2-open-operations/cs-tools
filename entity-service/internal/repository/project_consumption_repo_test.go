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

package repository

import (
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	usageExistsHead = "EXISTS (SELECT 1 FROM daily_usage_summary dus JOIN deployment_node dn ON dn.id = dus.deployment_node_id WHERE dn.project_key = p.key"
	licenseDay      = "(p.consumption_tracking_file_generated_on AT TIME ZONE 'UTC')::date"
)

func TestBuildProjectSearchWhere_LicenseAndUsage(t *testing.T) {
	cases := []struct {
		name     string
		req      domain.SearchProjectsRequest
		wantSQL  string
		wantArgs []any
	}{
		{"none applies no filter", domain.SearchProjectsRequest{}, "", []any{}},
		{"licenseDownloaded true", domain.SearchProjectsRequest{LicenseDownloaded: boolPtr(true)},
			" AND p.consumption_tracking_file_generated_on IS NOT NULL", []any{}},
		{"licenseDownloaded false", domain.SearchProjectsRequest{LicenseDownloaded: boolPtr(false)},
			" AND p.consumption_tracking_file_generated_on IS NULL", []any{}},
		{"licence window is in UTC days", domain.SearchProjectsRequest{LicenseDownloadedFrom: "2026-01-01", LicenseDownloadedTo: "2026-01-31"},
			" AND " + licenseDay + " >= $1::date AND " + licenseDay + " <= $2::date", []any{"2026-01-01", "2026-01-31"}},
		{"usagePublished true", domain.SearchProjectsRequest{UsagePublished: boolPtr(true)},
			" AND " + usageExistsHead + ")", []any{}},
		{"usagePublished false is NOT EXISTS", domain.SearchProjectsRequest{UsagePublished: boolPtr(false)},
			" AND NOT " + usageExistsHead + ")", []any{}},
		{"a usage window alone reads as published in it", domain.SearchProjectsRequest{UsagePublishedFrom: "2026-09-21", UsagePublishedTo: "2026-10-21"},
			" AND " + usageExistsHead + " AND dus.summary_date >= $1::date AND dus.summary_date <= $2::date)", []any{"2026-09-21", "2026-10-21"}},
		{"a usage source alone reads as published from it", domain.SearchProjectsRequest{UsageSource: domain.UsageSourceFileUpload},
			" AND " + usageExistsHead + " AND dus.data_source = $1::usage_data_source_enum)", []any{"FILE_UPLOAD"}},
		{"no usage in the window", domain.SearchProjectsRequest{UsagePublished: boolPtr(false), UsagePublishedFrom: "2026-09-21", UsageSource: domain.UsageSourceAPICall},
			" AND NOT " + usageExistsHead + " AND dus.summary_date >= $1::date AND dus.data_source = $2::usage_data_source_enum)", []any{"2026-09-21", "API_CALL"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where, args, next, err := buildProjectSearchWhere(tc.req, SearchScope{Unrestricted: true})
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if where != "WHERE 1=1"+tc.wantSQL {
				t.Errorf("where = %q, want suffix %q", where, tc.wantSQL)
			}
			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Errorf("args = %#v, want %#v", args, tc.wantArgs)
			}
			if next != len(tc.wantArgs)+1 {
				t.Errorf("next arg = %d, want %d", next, len(tc.wantArgs)+1)
			}
		})
	}
}

// The consumption conditions come after every other filter, so their
// placeholders continue the numbering instead of colliding with earlier ones.
func TestBuildProjectSearchWhere_ConsumptionPlaceholdersFollowOtherFilters(t *testing.T) {
	req := domain.SearchProjectsRequest{
		ClosureStatus: "Open", LicenseDownloadedFrom: "2026-01-01", UsagePublishedFrom: "2026-09-21",
	}
	where, args, next, err := buildProjectSearchWhere(req, SearchScope{Unrestricted: true})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	for _, frag := range []string{"wso2_closure_state::text = $1", ">= $2::date", "dus.summary_date >= $3::date"} {
		if !strings.Contains(where, frag) {
			t.Errorf("where %q missing %q", where, frag)
		}
	}
	if len(args) != 3 || next != 4 {
		t.Errorf("args = %v (next %d), want 3 args", args, next)
	}
}

// The usage rows are matched by the project's key and never joined into the
// project row, so a project that published many days is still one row.
func TestProjectUsageExistsSQL_NeverFansOut(t *testing.T) {
	sql, args, next := projectUsageExistsSQL(domain.SearchProjectsRequest{UsagePublishedFrom: "2026-09-21"}, []any{"x"}, 2)
	if !strings.HasPrefix(sql, "EXISTS (") || strings.Contains(strings.ToUpper(sql), " JOIN daily_usage_summary") {
		t.Errorf("sql = %q, want a bare EXISTS subquery", sql)
	}
	if !strings.Contains(sql, "$2::date") || !reflect.DeepEqual(args, []any{"x", "2026-09-21"}) || next != 3 {
		t.Errorf("placeholder numbering is off: sql=%q args=%v next=%d", sql, args, next)
	}
}

func TestProjectConsumptionGroup(t *testing.T) {
	cases := []struct {
		name      string
		groupBy   string
		req       domain.SearchProjectsRequest
		args      []any
		wantCond  string
		wantArgs  []any
		wantYes   string
		wantNoSQL string
	}{
		{"licence, no window", domain.ProjectGroupByLicenseDownloaded, domain.SearchProjectsRequest{}, []any{"x"},
			"p.consumption_tracking_file_generated_on IS NOT NULL", []any{"x"}, "License downloaded", "License not downloaded"},
		{"licence in a window", domain.ProjectGroupByLicenseDownloaded,
			domain.SearchProjectsRequest{LicenseDownloadedFrom: "2026-01-01", LicenseDownloadedTo: "2026-06-30"}, []any{"x"},
			"p.consumption_tracking_file_generated_on IS NOT NULL AND " + licenseDay + " >= $2::date AND " + licenseDay + " <= $3::date",
			[]any{"x", "2026-01-01", "2026-06-30"}, "License downloaded", "License not downloaded"},
		{"usage, no window", domain.ProjectGroupByUsagePublished, domain.SearchProjectsRequest{}, nil,
			usageExistsHead + ")", nil, "Usage published", "No usage published"},
		{"usage in a window from one source", domain.ProjectGroupByUsagePublished,
			domain.SearchProjectsRequest{UsagePublishedFrom: "2026-09-21", UsageSource: domain.UsageSourceAPICall}, []any{"x", "y"},
			usageExistsHead + " AND dus.summary_date >= $3::date AND dus.data_source = $4::usage_data_source_enum)",
			[]any{"x", "y", "2026-09-21", "API_CALL"}, "Usage published", "No usage published"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, label, args, ok := projectConsumptionGroup(tc.groupBy, tc.req, tc.args, len(tc.args)+1)
			if !ok {
				t.Fatal("ok = false, want a consumption grouping")
			}
			if want := "((" + tc.wantCond + "))::TEXT"; key != want {
				t.Errorf("key = %q, want %q", key, want)
			}
			if want := "MIN(CASE WHEN " + tc.wantCond + " THEN '" + tc.wantYes + "' ELSE '" + tc.wantNoSQL + "' END)"; label != want {
				t.Errorf("label = %q, want %q", label, want)
			}
			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Errorf("args = %#v, want %#v", args, tc.wantArgs)
			}
		})
	}
	if _, _, _, ok := projectConsumptionGroup(domain.ProjectGroupByRegion, domain.SearchProjectsRequest{}, nil, 1); ok {
		t.Error("an ordinary grouping must not be built here")
	}
}

// A consumption grouping takes its own dimension's filters out of the WHERE
// clause, so "downloaded vs not" in a window shows both buckets; every other
// filter and every other grouping is untouched.
func TestProjectGroupingFilters(t *testing.T) {
	all := domain.SearchProjectsRequest{
		ClosureStatus:     "Open",
		LicenseDownloaded: boolPtr(true), LicenseDownloadedFrom: "2026-01-01", LicenseDownloadedTo: "2026-06-30",
		UsagePublished: boolPtr(true), UsagePublishedFrom: "2026-09-21", UsagePublishedTo: "2026-10-21", UsageSource: domain.UsageSourceAPICall,
	}
	got := projectGroupingFilters(domain.ProjectGroupByLicenseDownloaded, all)
	if got.LicenseDownloaded != nil || got.LicenseDownloadedFrom != "" || got.LicenseDownloadedTo != "" {
		t.Errorf("licence filters survived: %+v", got)
	}
	if got.ClosureStatus != "Open" || got.UsagePublished == nil || got.UsagePublishedFrom == "" || got.UsageSource == "" {
		t.Errorf("another dimension's filters were cleared: %+v", got)
	}
	got = projectGroupingFilters(domain.ProjectGroupByUsagePublished, all)
	if got.UsagePublished != nil || got.UsagePublishedFrom != "" || got.UsagePublishedTo != "" || got.UsageSource != "" {
		t.Errorf("usage filters survived: %+v", got)
	}
	if got.ClosureStatus != "Open" || got.LicenseDownloaded == nil || got.LicenseDownloadedFrom == "" {
		t.Errorf("another dimension's filters were cleared: %+v", got)
	}
	if got := projectGroupingFilters(domain.ProjectGroupByRegion, all); !reflect.DeepEqual(got, all) {
		t.Errorf("an ordinary grouping changed the filters: %+v", got)
	}
	if all.LicenseDownloaded == nil || all.UsagePublished == nil {
		t.Error("the caller's request was modified")
	}
}
