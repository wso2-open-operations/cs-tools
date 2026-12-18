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

func TestRenderPlgOverviewReportLaysOutTheChartsAndEscapesEverything(t *testing.T) {
	img := func(id string) PlgOverviewImage {
		return PlgOverviewImage{ContentID: id, Alt: "Alt of " + id + " <b>x</b>"}
	}
	out := RenderPlgOverviewReport(PlgOverviewReport{
		From: "2026-12-14", To: "2026-12-21",
		Stats: []PlgOverviewStat{{"Registrations", "24", "over 8 days"}, {"Eligible corporate", "3", "registrations"}, {"Organisations activated", "21", "opened a console"}},
		Trend: img("trend"), Regions: img("region"), Campaigns: img("campaign"), EntryProducts: img("entry"),
		Activations: img("activation"), EmailClasses: img("email"), Qualification: img("qualification"),
		QualifiedByCampaign: img("stack"),
		Rows: []PlgOverviewRow{{CompanyID: "co-<b>1</b>", OwnerUserID: "u-1", Region: "us", Email: "***@example.com",
			Registered: "2026-12-20", EntryProduct: "API Platform", Campaign: "launch", Tier: "Trial"}},
		TotalRows: 1,
	})
	if strings.Contains(out, "<b>x</b>") || strings.Contains(out, "<b>1</b>") {
		t.Error("an alt text or an id was not escaped")
	}
	for _, id := range []string{"trend", "region", "campaign", "entry", "activation", "email", "qualification", "stack"} {
		if !strings.Contains(out, `src="cid:`+id+`"`) {
			t.Errorf("the chart %q is not in the email", id)
		}
	}
	// The headline tiles and the three donuts are a third each, the two product charts a half each,
	// with a spacer between cards, and each row stacks on a narrow screen.
	if n := strings.Count(out, `class="third"`); n != 6 {
		t.Errorf("%d third-width cells, want 6 (three tiles and three donuts)", n)
	}
	if n := strings.Count(out, `class="half"`); n != 2 {
		t.Errorf("%d half-width cells, want 2", n)
	}
	if n := strings.Count(out, `class="gap"`); n != 5 {
		t.Errorf("%d spacers, want 5", n)
	}
	for _, want := range []string{"Registrations", ">24<", ">21<", "opened a console"} {
		if !strings.Contains(out, want) {
			t.Errorf("the headline tiles do not contain %q", want)
		}
	}
	for _, want := range []string{
		"2026-12-14 to 2026-12-21", "Eligible corporate registrations",
		"Company id", "Owner user id", "Email", "Registered", "Entry product", "UTM campaign", "Tier", "***@example.com",
		"1 registration.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not contain %q", want)
		}
	}
	if strings.Contains(out, "<!-- [BODY] -->") || strings.Contains(out, "<!-- [YEAR] -->") {
		t.Error("a placeholder was left in the template")
	}
}

func TestRenderPlgOverviewReportLeavesOutAChartThatWasNotDrawn(t *testing.T) {
	out := RenderPlgOverviewReport(PlgOverviewReport{From: "2026-12-14", To: "2026-12-21", Trend: PlgOverviewImage{ContentID: "trend"}})
	if strings.Count(out, "<img src=\"cid:") != 1 || strings.Contains(out, `class="half"`) || strings.Contains(out, `class="third"`) {
		t.Error("a chart that has no image left an empty cell")
	}
	if !strings.Contains(out, "is both corporate and eligible") {
		t.Error("an empty table does not say so")
	}
}

func TestInlineAttachmentCarriesItsContentID(t *testing.T) {
	b, err := Attachment{ContentName: "a.png", ContentType: "image/png", Content: []byte{1, 2}, Inline: true, ContentID: "chart-1"}.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.Contains(s, `"inline":true`) || !strings.Contains(s, `"contentId":"chart-1"`) || !strings.Contains(s, `"attachment":[1,2]`) {
		t.Errorf("inline attachment = %s", s)
	}
	plain, _ := Attachment{ContentName: "a.ics", ContentType: "text/calendar", Content: []byte{1}}.MarshalJSON()
	if strings.Contains(string(plain), "inline") || strings.Contains(string(plain), "contentId") {
		t.Errorf("a plain attachment names inline fields: %s", plain)
	}
}
