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

package dashboard

import (
	"errors"
	"strings"
	"testing"
)

// projectConsumptionWidget is a project widget of the given shape with rest
// (further JSON members) appended.
func projectConsumptionWidget(shape, rest string) string {
	return opsDashboard(`{"id":"w","displayName":"W","resourceType":"project","shape":"` + shape + `","gridWidth":6` + rest + `}`)
}

// TestParseGenerated_AcceptsProjectLicenseAndUsage: the licence download and
// usage filters on a count, a list and a slice, and the two yes/no groupings.
func TestParseGenerated_AcceptsProjectLicenseAndUsage(t *testing.T) {
	for name, raw := range map[string]string{
		"licence downloaded count":  projectConsumptionWidget("count", `,"query":{"licenseDownloaded":true}`),
		"licence in a window":       projectConsumptionWidget("count", `,"query":{"licenseDownloadedFrom":"__daysAgo:29__","licenseDownloadedTo":"__today__"}`),
		"usage in the last 30 days": projectConsumptionWidget("count", `,"query":{"usagePublished":true,"usagePublishedFrom":"__daysAgo:29__","usagePublishedTo":"__today__"}`),
		"a window alone":            projectConsumptionWidget("list", `,"listLimit":10,"query":{"usagePublishedFrom":"2026-09-21"}`),
		"silent for 30 days":        projectConsumptionWidget("list", `,"listLimit":10,"query":{"usagePublished":false,"usagePublishedFrom":"__daysAgo:29__"}`),
		"api calls only":            projectConsumptionWidget("count", `,"query":{"usagePublishedFrom":"__daysAgo:29__","usageSource":"API_CALL"}`),
		"downloaded, never used":    projectConsumptionWidget("count", `,"query":{"licenseDownloaded":true,"usagePublished":false}`),
		"pie by licence":            projectConsumptionWidget("pie", `,"query":{},"groupBy":{"field":"licenseDownloaded"}`),
		"bar by usage published":    projectConsumptionWidget("bar", `,"query":{"usagePublishedFrom":"__daysAgo:29__"},"groupBy":{"field":"usagePublished"}`),
		"a slice overriding a base false with true, beside a window": projectConsumptionWidget("pie",
			`,"query":{"licenseDownloaded":false},"slices":[{"label":"Downloaded this year","query":{"licenseDownloaded":true,"licenseDownloadedFrom":"2026-01-01"}},{"label":"Never","query":{}}]`),
		"usage grouping beside its window and source": projectConsumptionWidget("pie", `,"query":{"usagePublishedFrom":"__daysAgo:29__","usageSource":"FILE_UPLOAD"},"groupBy":{"field":"usagePublished"}`),
		"licence grouping beside the other dimension": projectConsumptionWidget("pie", `,"query":{"usagePublished":true},"groupBy":{"field":"licenseDownloaded"}`),
		"a slice": projectConsumptionWidget("pie", `,"query":{},"slices":[{"label":"Downloaded","query":{"licenseDownloaded":true}},{"label":"Not","query":{"licenseDownloaded":false}}]`),
	} {
		if _, err := ParseGenerated([]byte(raw)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseGenerated_RefusesProjectLicenseAndUsageItCannotRun(t *testing.T) {
	for name, tc := range map[string]struct{ raw, want string }{
		"licence flag as a string": {projectConsumptionWidget("count", `,"query":{"licenseDownloaded":"true"}`), "licenseDownloaded must be true or false"},
		"usage flag as a list":     {projectConsumptionWidget("count", `,"query":{"usagePublished":["true"]}`), "usagePublished must be true or false"},
		"unknown source":           {projectConsumptionWidget("count", `,"query":{"usageSource":"SCRAPE"}`), "usageSource must be one of API_CALL, FILE_UPLOAD"},
		"source as a list":         {projectConsumptionWidget("count", `,"query":{"usageSource":["API_CALL"]}`), "usageSource must be one of"},
		"bad usage date":           {projectConsumptionWidget("count", `,"query":{"usagePublishedFrom":"last month"}`), "usagePublishedFrom must be a date"},
		"timestamp on a window":    {projectConsumptionWidget("count", `,"query":{"licenseDownloadedFrom":"2026-01-01T00:00:00Z"}`), "licenseDownloadedFrom must be a date"},
		"never downloaded in a window": {projectConsumptionWidget("count", `,"query":{"licenseDownloaded":false,"licenseDownloadedFrom":"2026-01-01"}`),
			`"licenseDownloaded": false cannot be combined with "licenseDownloadedFrom"`},
		"a slice that is never downloaded in the widget's window": {projectConsumptionWidget("pie",
			`,"query":{"licenseDownloadedTo":"2026-06-30"},"slices":[{"label":"A","query":{"licenseDownloaded":false}}]`), `cannot be combined with "licenseDownloadedTo"`},
		"a slice that turns the flag off beside the widget's window": {projectConsumptionWidget("pie",
			`,"query":{"licenseDownloaded":true,"licenseDownloadedFrom":"2026-01-01"},"slices":[{"label":"A","query":{"licenseDownloaded":false}}]`), `cannot be combined with "licenseDownloadedFrom"`},
		"licence grouping with its own flag": {projectConsumptionWidget("pie", `,"query":{"licenseDownloaded":true},"groupBy":{"field":"licenseDownloaded"}`),
			"grouping by licenseDownloaded cannot take query.licenseDownloaded"},
		"usage grouping with its own flag": {projectConsumptionWidget("pie", `,"query":{"usagePublished":true,"usagePublishedFrom":"__daysAgo:29__"},"groupBy":{"field":"usagePublished"}`),
			"grouping by usagePublished cannot take query.usagePublished"},
		"licence grouping with a download window": {projectConsumptionWidget("pie", `,"query":{"licenseDownloadedFrom":"__daysAgo:29__"},"groupBy":{"field":"licenseDownloaded"}`),
			"grouping by licenseDownloaded cannot take query.licenseDownloadedFrom"},
		"unknown grouping":    {projectConsumptionWidget("pie", `,"query":{},"groupBy":{"field":"usageSource"}`), "groups by onboardingOwner, onboardingStatus, region, licenseDownloaded or usagePublished only"},
		"grouping as a count": {projectConsumptionWidget("count", `,"query":{},"groupBy":{"field":"licenseDownloaded"}`), "groups only as a pie or bar"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseGenerated([]byte(tc.raw))
			if !errors.Is(err, ErrGeneratedInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want ErrGeneratedInvalid containing %q", err, tc.want)
			}
		})
	}
}

// A hand-authored (file-loaded) definition is held to the same rules: its
// widgets never pass through ParseGenerated, and a bucket click on such a widget
// would open a 400.
func TestLoadDir_RefusesProjectLicenseAndUsageConflicts(t *testing.T) {
	widget := func(rest string) string {
		return `{"id":"d","displayName":"D","type":"cs","isDefault":true,"widgets":[{"id":"w","displayName":"W","resourceType":"project","shape":"pie","gridWidth":4` + rest + `}]}`
	}
	for name, tc := range map[string]struct{ body, want string }{
		"licence grouping with a download window": {widget(`,"query":{"licenseDownloadedTo":"2026-06-30"},"groupBy":{"field":"licenseDownloaded"}`), "grouping by licenseDownloaded cannot take query.licenseDownloadedTo"},
		"licence grouping with its flag":          {widget(`,"query":{"licenseDownloaded":true},"groupBy":{"field":"licenseDownloaded"}`), "grouping by licenseDownloaded cannot take query.licenseDownloaded"},
		"usage grouping with its flag":            {widget(`,"query":{"usagePublished":false},"groupBy":{"field":"usagePublished"}`), "grouping by usagePublished cannot take query.usagePublished"},
		"a false flag beside a window in a slice": {widget(`,"query":{},"slices":[{"label":"A","query":{"licenseDownloaded":false,"licenseDownloadedFrom":"2026-01-01"}}]`), "slices[0]"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", tc.body)
			_, err := LoadDir(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a rejection containing %q", err, tc.want)
			}
		})
	}
	t.Run("a usage grouping beside its window loads", func(t *testing.T) {
		dir := t.TempDir()
		writeDefinition(t, dir, "d.json", widget(`,"query":{"usagePublishedFrom":"__daysAgo:29__"},"groupBy":{"field":"usagePublished"}`))
		if _, err := LoadDir(dir); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
}
