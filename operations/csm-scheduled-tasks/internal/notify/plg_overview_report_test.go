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

package notify

import (
	"strings"
	"testing"
)

func TestRenderPlgOverviewReportDrawsBarsAndEscapesEverything(t *testing.T) {
	out := RenderPlgOverviewReport(PlgOverviewReport{
		From: "2026-12-14", To: "2026-12-21",
		Trend:               []PlgOverviewBar{{"2026-12-20", 9}, {"2026-12-21", 0}},
		Regions:             []PlgOverviewBar{{"<script>alert(1)</script>", 4}, {"us", 1}},
		QualifiedByCampaign: []PlgOverviewStack{{Label: "launch", Eligible: 2, Monitor: 1, NotAssessed: 1}},
		Rows: []PlgOverviewRow{{CompanyID: "co-<b>1</b>", OwnerUserID: "u-1", Region: "us", Email: "***@example.com",
			Registered: "2026-12-20", EntryProduct: "API Platform", Campaign: "launch", Tier: "Trial"}},
		TotalRows: 1,
	})
	if strings.Contains(out, "<script>") || strings.Contains(out, "<b>1</b>") {
		t.Error("a label or id was not escaped")
	}
	for _, want := range []string{
		"2026-12-14 to 2026-12-21", "&lt;script&gt;", "Registration trends", "Qualified registrations with UTM campaign",
		"Company id", "Owner user id", "Email", "Registered", "Entry product", "UTM campaign", "Tier", "***@example.com",
		"1 registration.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not contain %q", want)
		}
	}
	// The largest bar fills its cell, a quarter-sized one does not, and a zero has none.
	if !strings.Contains(out, `width="100%"><tr><td height="14"`) || !strings.Contains(out, `width="25%"><tr><td height="14"`) {
		t.Errorf("the bars are not sized against the largest count")
	}
	if strings.Contains(out, "<!-- [BODY] -->") || strings.Contains(out, "<!-- [YEAR] -->") {
		t.Error("a placeholder was left in the template")
	}
}

func TestPlgOverviewPercentKeepsASmallBarVisible(t *testing.T) {
	for _, c := range []struct{ part, whole, want int }{{0, 10, 0}, {5, 0, 0}, {1, 1000, 1}, {5, 10, 50}, {10, 10, 100}} {
		if got := plgPercent(c.part, c.whole); got != c.want {
			t.Errorf("plgPercent(%d, %d) = %d, want %d", c.part, c.whole, got, c.want)
		}
	}
}

func TestRenderPlgOverviewReportSaysWhenNothingQualifies(t *testing.T) {
	out := RenderPlgOverviewReport(PlgOverviewReport{From: "2026-12-14", To: "2026-12-21"})
	if !strings.Contains(out, "is both corporate and eligible") || !strings.Contains(out, "Nothing to show for the period.") {
		t.Error("an empty report does not say so")
	}
}
