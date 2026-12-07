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

package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestSearchProjects_ConsumptionFiltersReachRepository(t *testing.T) {
	req := domain.SearchProjectsRequest{
		LicenseDownloaded: ptrBool(true), LicenseDownloadedFrom: "2026-01-01", LicenseDownloadedTo: "2026-06-30",
		UsagePublished: ptrBool(true), UsagePublishedFrom: "2026-09-21", UsagePublishedTo: "2026-10-21",
		UsageSource: domain.UsageSourceAPICall,
	}
	repo := &recordingProjectRepo{}
	if _, err := NewProjectService(repo, alwaysUnrestrictedAccess{}).SearchProjects(t.Context(), req); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !reflect.DeepEqual(repo.gotReq, func() domain.SearchProjectsRequest { r := req; r.Pagination = repo.gotReq.Pagination; return r }()) {
		t.Fatalf("repo got %+v, want the consumption filters unchanged", repo.gotReq)
	}
}

func TestSearchProjects_ConsumptionFiltersAreRefusedWhenMalformed(t *testing.T) {
	cases := []struct {
		name string
		req  domain.SearchProjectsRequest
		want string
	}{
		{"unknown usageSource", domain.SearchProjectsRequest{UsageSource: "SCRAPE"}, `usageSource: "SCRAPE" is not a valid usage source`},
		{"bad licence date", domain.SearchProjectsRequest{LicenseDownloadedFrom: "01/02/2026"}, "licenseDownloadedFrom"},
		{"licence window inverted", domain.SearchProjectsRequest{LicenseDownloadedFrom: "2026-02-01", LicenseDownloadedTo: "2026-01-01"},
			"licenseDownloadedFrom must not be after licenseDownloadedTo"},
		{"bad usage date", domain.SearchProjectsRequest{UsagePublishedTo: "yesterday"}, "usagePublishedTo"},
		{"usage window inverted", domain.SearchProjectsRequest{UsagePublishedFrom: "2026-02-01", UsagePublishedTo: "2026-01-01"},
			"usagePublishedFrom must not be after usagePublishedTo"},
		{"not downloaded with a download window", domain.SearchProjectsRequest{LicenseDownloaded: ptrBool(false), LicenseDownloadedFrom: "2026-01-01"},
			"licenseDownloaded false cannot be combined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &recordingProjectRepo{}
			_, err := NewProjectService(repo, alwaysUnrestrictedAccess{}).SearchProjects(t.Context(), tc.req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) || !strings.Contains(ve.Msg, tc.want) {
				t.Fatalf("err = %v, want 400 containing %q", err, tc.want)
			}
			if repo.called {
				t.Fatal("repository must not be called for an invalid request")
			}
		})
	}
}

// A caller who is not internal never learns whether a project downloaded its
// licence or published usage, and the repository is not reached.
func TestSearchProjects_ConsumptionFiltersNeedAnInternalCaller(t *testing.T) {
	cases := map[string]domain.SearchProjectsRequest{
		"licenseDownloaded":  {LicenseDownloaded: ptrBool(true)},
		"licence window":     {LicenseDownloadedFrom: "2026-01-01"},
		"usagePublished":     {UsagePublished: ptrBool(false)},
		"usage window":       {UsagePublishedFrom: "2026-09-21"},
		"usageSource":        {UsageSource: domain.UsageSourceFileUpload},
		"alongside a filter": {ClosureStatus: "Open", LicenseDownloaded: ptrBool(true)},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &recordingProjectRepo{}
			_, err := NewProjectService(repo, restrictedAccess{}).SearchProjects(t.Context(), req)
			var fe *apierror.ForbiddenError
			if !errors.As(err, &fe) {
				t.Fatalf("err = %v, want 403", err)
			}
			if repo.called {
				t.Fatal("repository must not be called for a forbidden request")
			}
		})
	}
	// A search with none of them is as open as it was.
	repo := &recordingProjectRepo{}
	if _, err := NewProjectService(repo, restrictedAccess{}).SearchProjects(t.Context(), domain.SearchProjectsRequest{ClosureStatus: "Open"}); err != nil {
		t.Fatalf("an ordinary search by a non-internal caller must still work: %v", err)
	}
}

func TestSearchProjects_LegacySourceRejectsConsumptionFilters(t *testing.T) {
	cases := map[string]domain.SearchProjectsRequest{
		"licenseDownloaded": {LicenseDownloaded: ptrBool(true)},
		"licence window":    {LicenseDownloadedTo: "2026-01-01"},
		"usagePublished":    {UsagePublished: ptrBool(true)},
		"usage window":      {UsagePublishedFrom: "2026-01-01"},
		"usageSource":       {UsageSource: domain.UsageSourceAPICall},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			// A nil client would panic if the request got as far as the upstream call.
			_, err := NewServiceNowProjectService(nil, nil).SearchProjects(t.Context(), req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "is not supported on this data source") {
				t.Fatalf("err = %v, want 400 unsupported", err)
			}
		})
	}
}

func TestAggregateProjects_ConsumptionGroupings(t *testing.T) {
	for _, groupBy := range []string{domain.ProjectGroupByLicenseDownloaded, domain.ProjectGroupByUsagePublished} {
		t.Run(groupBy+" for an internal caller", func(t *testing.T) {
			repo := &fakeProjectAggregateRepo{buckets: []domain.AggregateBucket{bucket("false", 7), bucket("true", 3)}}
			resp, err := NewProjectAggregateService(repo, alwaysUnrestrictedAccess{}).
				AggregateProjects(t.Context(), domain.AggregateProjectsRequest{GroupBy: groupBy})
			if err != nil || resp.TotalRecords != 10 || resp.OthersCount != 0 || !repo.called {
				t.Fatalf("resp = %+v, err = %v, called = %v", resp, err, repo.called)
			}
		})
		t.Run(groupBy+" is refused for anyone else", func(t *testing.T) {
			repo := &fakeProjectAggregateRepo{}
			_, err := NewProjectAggregateService(repo, restrictedAccess{}).
				AggregateProjects(t.Context(), domain.AggregateProjectsRequest{GroupBy: groupBy})
			var fe *apierror.ForbiddenError
			if !errors.As(err, &fe) || repo.called {
				t.Fatalf("err = %v, called = %v, want 403 and no repository call", err, repo.called)
			}
		})
	}
	t.Run("a grouping beside its own dimension's filter is refused, so the count never drops one", func(t *testing.T) {
		for name, tc := range map[string]struct {
			groupBy string
			filters domain.SearchProjectsRequest
			want    string
		}{
			"licence flag":           {domain.ProjectGroupByLicenseDownloaded, domain.SearchProjectsRequest{LicenseDownloaded: ptrBool(true)}, "groupBy licenseDownloaded cannot be combined with licenseDownloaded"},
			"licence flag false":     {domain.ProjectGroupByLicenseDownloaded, domain.SearchProjectsRequest{LicenseDownloaded: ptrBool(false)}, "groupBy licenseDownloaded cannot be combined"},
			"licence download from":  {domain.ProjectGroupByLicenseDownloaded, domain.SearchProjectsRequest{LicenseDownloadedFrom: "2026-01-01"}, "groupBy licenseDownloaded cannot be combined"},
			"licence download to":    {domain.ProjectGroupByLicenseDownloaded, domain.SearchProjectsRequest{LicenseDownloadedTo: "2026-06-30"}, "groupBy licenseDownloaded cannot be combined"},
			"usage flag":             {domain.ProjectGroupByUsagePublished, domain.SearchProjectsRequest{UsagePublished: ptrBool(true)}, "groupBy usagePublished cannot be combined with usagePublished"},
			"usage flag with window": {domain.ProjectGroupByUsagePublished, domain.SearchProjectsRequest{UsagePublished: ptrBool(false), UsagePublishedFrom: "2026-09-21"}, "groupBy usagePublished cannot be combined"},
		} {
			t.Run(name, func(t *testing.T) {
				repo := &fakeProjectAggregateRepo{}
				_, err := NewProjectAggregateService(repo, alwaysUnrestrictedAccess{}).
					AggregateProjects(t.Context(), domain.AggregateProjectsRequest{GroupBy: tc.groupBy, Filters: tc.filters})
				var ve *apierror.ValidationError
				if !errors.As(err, &ve) || !strings.Contains(ve.Msg, tc.want) || repo.called {
					t.Fatalf("err = %v, called = %v, want 400 containing %q and no repository call", err, repo.called, tc.want)
				}
			})
		}
	})
	t.Run("what still goes with a consumption grouping", func(t *testing.T) {
		for name, tc := range map[string]struct {
			groupBy string
			filters domain.SearchProjectsRequest
		}{
			"usage window and source define the usage groups": {domain.ProjectGroupByUsagePublished, domain.SearchProjectsRequest{UsagePublishedFrom: "2026-09-21", UsagePublishedTo: "2026-10-21", UsageSource: domain.UsageSourceAPICall}},
			"the other dimension narrows the usage groups":    {domain.ProjectGroupByUsagePublished, domain.SearchProjectsRequest{LicenseDownloaded: ptrBool(true)}},
			"usage narrows the licence groups":                {domain.ProjectGroupByLicenseDownloaded, domain.SearchProjectsRequest{UsagePublished: ptrBool(true), UsagePublishedFrom: "2026-09-21"}},
		} {
			t.Run(name, func(t *testing.T) {
				repo := &fakeProjectAggregateRepo{}
				if _, err := NewProjectAggregateService(repo, alwaysUnrestrictedAccess{}).
					AggregateProjects(t.Context(), domain.AggregateProjectsRequest{GroupBy: tc.groupBy, Filters: tc.filters}); err != nil || !repo.called {
					t.Fatalf("err = %v, called = %v, want it answered", err, repo.called)
				}
			})
		}
	})
	t.Run("a consumption filter on an ordinary grouping is refused for anyone else", func(t *testing.T) {
		repo := &fakeProjectAggregateRepo{}
		_, err := NewProjectAggregateService(repo, restrictedAccess{}).AggregateProjects(t.Context(),
			domain.AggregateProjectsRequest{GroupBy: "region", Filters: domain.SearchProjectsRequest{UsagePublished: ptrBool(true)}})
		var fe *apierror.ForbiddenError
		if !errors.As(err, &fe) || repo.called {
			t.Fatalf("err = %v, called = %v, want 403 and no repository call", err, repo.called)
		}
	})
	t.Run("the unknown-grouping message lists the new ones", func(t *testing.T) {
		_, err := NewProjectAggregateService(&fakeProjectAggregateRepo{}, alwaysUnrestrictedAccess{}).
			AggregateProjects(t.Context(), domain.AggregateProjectsRequest{GroupBy: "account"})
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "licenseDownloaded") || !strings.Contains(ve.Msg, "usagePublished") {
			t.Fatalf("err = %v, want the valid groupings listed", err)
		}
	})
}
