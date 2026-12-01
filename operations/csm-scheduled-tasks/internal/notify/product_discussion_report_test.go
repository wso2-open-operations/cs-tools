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
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/productdiscussionreport"
)

func pdStr(s string) *string { return &s }

func pdDash(t *testing.T, start, end time.Time) productdiscussionreport.Dashboard {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	return productdiscussionreport.Dashboard{PeriodStart: start.In(loc), PeriodEnd: end.In(loc)}
}

func TestProductDiscussionReportSubject(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Kolkata")
	d := func(sy int, sm time.Month, sd int, ey int, em time.Month, ed int) productdiscussionreport.Dashboard {
		return productdiscussionreport.Dashboard{PeriodStart: time.Date(sy, sm, sd, 0, 0, 0, 0, loc), PeriodEnd: time.Date(ey, em, ed, 0, 0, 0, 0, loc)}
	}
	cases := []struct {
		period   string
		d        productdiscussionreport.Dashboard
		products []string
		want     string
	}{
		{"week", d(2026, 11, 9, 2026, 11, 16), nil, "Product discussions: weekly report, 9-15 Nov 2026"},
		{"week", d(2026, 11, 30, 2026, 12, 7), nil, "Product discussions: weekly report, 30 Nov-6 Dec 2026"},
		{"week", d(2026, 12, 28, 2027, 1, 4), nil, "Product discussions: weekly report, 28 Dec 2026-3 Jan 2027"},
		{"month", d(2026, 11, 1, 2026, 12, 1), nil, "Product discussions: monthly report, November 2026"},
		{"week", d(2026, 11, 9, 2026, 11, 16), []string{"API Manager", "Identity Server"}, "Product discussions: weekly report, 9-15 Nov 2026 (API Manager, Identity Server)"},
		{"month", d(2026, 11, 1, 2026, 12, 1), []string{"API Manager"}, "Product discussions: monthly report, November 2026 (API Manager)"},
		// A control character in a product name never reaches the mail header.
		{"month", d(2026, 11, 1, 2026, 12, 1), []string{"Evil\r\nBcc: x@example.com"}, "Product discussions: monthly report, November 2026 (Evil  Bcc: x@example.com)"},
	}
	for _, c := range cases {
		if got := ProductDiscussionReportSubject(c.period, c.d, c.products); got != c.want {
			t.Errorf("subject = %q, want %q", got, c.want)
		}
	}
	// A UTC-expressed period is still named in Kolkata.
	utc := productdiscussionreport.Dashboard{
		PeriodStart: time.Date(2026, 11, 8, 18, 30, 0, 0, time.UTC), PeriodEnd: time.Date(2026, 11, 15, 18, 30, 0, 0, time.UTC)}
	if got := ProductDiscussionReportSubject("week", utc, nil); got != "Product discussions: weekly report, 9-15 Nov 2026" {
		t.Errorf("utc subject = %q", got)
	}
}

func TestRenderProductDiscussionReportEmptyData(t *testing.T) {
	body := RenderProductDiscussionReport(pdDash(t, time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)), "week", nil, "")
	for _, want := range []string{"No product discussions.", "No discussions are waiting on CS.", "No cases are blocked by product discussions.", "No open discussion has a breached SLA.", "SLA compliance"} {
		if !strings.Contains(body, want) {
			t.Errorf("empty report lacks %q", want)
		}
	}
	if strings.Contains(body, "<!-- [") {
		t.Error("an unreplaced placeholder is left")
	}
	if strings.Contains(body, "href=\"/") || strings.Contains(body, "dashboard/product-discussions") {
		t.Error("no link base: no dashboard link")
	}
}

func TestRenderProductDiscussionReportNullComplianceIsDash(t *testing.T) {
	d := pdDash(t, time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC))
	d.ByProduct = []productdiscussionreport.ProductRow{{ProductName: pdStr("API Manager"), Open: 4}}
	body := RenderProductDiscussionReport(d, "week", nil, "")
	if !strings.Contains(body, "&ndash;") || strings.Contains(body, "0.0%") {
		t.Error("null compliance must render as a dash, not 0%")
	}
	pct := 87.54
	d.ByProduct[0].CompliancePercentage = &pct
	if !strings.Contains(RenderProductDiscussionReport(d, "week", nil, ""), "87.5%") {
		t.Error("compliance not rendered to one decimal")
	}
}

func TestRenderProductDiscussionReportEscapesAndLinks(t *testing.T) {
	d := pdDash(t, time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC))
	evil := "<script>alert(1)</script>"
	d.ByProduct = []productdiscussionreport.ProductRow{{ProductName: pdStr(evil), Open: 1}, {Owner: "wso2", Repository: "x"}}
	item := productdiscussionreport.Item{Title: evil, Owner: "wso2", Repository: "r", IssueNumber: 7, HTMLURL: "https://github.com/wso2/r/issues/7",
		ProductName: pdStr("API Manager"), Priority: "P1", BoardStatus: "WAITING_ON_CS", Case: &productdiscussionreport.CaseRef{ID: "id/1", Number: "CS001"},
		SLA: productdiscussionreport.SLA{State: "BREACHED", Percentage: 120}}
	bad := item
	bad.HTMLURL = "javascript:alert(1)"
	d.BreachedOpen = []productdiscussionreport.Item{item, bad}
	d.WocAgeing.Oldest = []productdiscussionreport.Item{item}
	d.BlockedCases = productdiscussionreport.BlockedCases{Total: 1, Cases: []productdiscussionreport.BlockedCase{{
		CaseID: "c1", CaseNumber: "CS001", Subject: evil,
		Issues: []productdiscussionreport.BlockedIssue{{Number: "PD1", Title: "t", BoardStatus: "TRIAGE", ProductName: pdStr("IS")}}}}}

	body := RenderProductDiscussionReport(d, "week", []string{"API Manager"}, "https://portal.example.com/")
	if strings.Contains(body, evil) || strings.Contains(body, "javascript:") {
		t.Error("unescaped content or unsafe URL in the body")
	}
	for _, want := range []string{
		"&lt;script&gt;", "Unmapped (wso2/x)",
		"https://portal.example.com/dashboard/product-discussions",
		"https://portal.example.com/cases/c1",
		"https://portal.example.com/cases/id%2F1",
		"https://github.com/wso2/r/issues/7",
		"(products: API Manager)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q", want)
		}
	}

	plain := RenderProductDiscussionReport(d, "week", nil, "")
	if strings.Contains(plain, "/cases/") || strings.Contains(plain, "dashboard/product-discussions") {
		t.Error("with no link base the dashboard and cases are plain text")
	}
	if !strings.Contains(plain, "CS001") {
		t.Error("case number must still show")
	}
}

func TestRenderProductDiscussionReportLimits(t *testing.T) {
	d := pdDash(t, time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 20; i++ {
		d.WocAgeing.Oldest = append(d.WocAgeing.Oldest, productdiscussionreport.Item{Title: "oldest-" + string(rune('a'+i)), Owner: "o", Repository: "r"})
		d.BlockedCases.Cases = append(d.BlockedCases.Cases, productdiscussionreport.BlockedCase{CaseID: "c", CaseNumber: "N" + string(rune('a'+i))})
	}
	d.BlockedCases.Total = 33
	body := RenderProductDiscussionReport(d, "week", nil, "")
	if strings.Count(body, "oldest-") != 10 {
		t.Errorf("oldest rows = %d, want 10", strings.Count(body, "oldest-"))
	}
	if !strings.Contains(body, "Showing the 20 oldest of 33 blocked cases.") {
		t.Error("blocked cases not capped at 20 with a note")
	}
}

// An issue linked to three cases is one row in the breached table and is named by
// each of the three blocked cases.
func TestRenderProductDiscussionReportIssueLinkedToManyCases(t *testing.T) {
	raw := `{
	  "totals": {"open": 1},
	  "breachedOpen": [{
	    "id": "i1", "number": "PD0000042", "title": "Shared outage", "owner": "acme", "repository": "prod", "issueNumber": 42,
	    "boardStatus": "WAITING_ON_PRODUCT_TEAM", "priority": "P1", "openedOn": "2026-11-10T10:00:00Z",
	    "case": {"id": "c1", "number": "CS0000001"},
	    "linkedCases": [{"id": "c1", "number": "CS0000001"}, {"id": "c2", "number": "CS0000002"}, {"id": "c3", "number": "CS0000003"}],
	    "sla": {"state": "BREACHED", "percentage": 130}
	  }],
	  "blockedCases": {"total": 3, "cases": [
	    {"caseId": "c1", "caseNumber": "CS0000001", "subject": "s1", "oldestOpenedOn": "2026-11-10T10:00:00Z", "issues": [{"number": "PD0000042", "title": "Shared outage", "boardStatus": "WAITING_ON_PRODUCT_TEAM"}]},
	    {"caseId": "c2", "caseNumber": "CS0000002", "subject": "s2", "oldestOpenedOn": "2026-11-10T10:00:00Z", "issues": [{"number": "PD0000042", "title": "Shared outage", "boardStatus": "WAITING_ON_PRODUCT_TEAM"}]},
	    {"caseId": "c3", "caseNumber": "CS0000003", "subject": "s3", "oldestOpenedOn": "2026-11-10T10:00:00Z", "issues": [{"number": "PD0000042", "title": "Shared outage", "boardStatus": "WAITING_ON_PRODUCT_TEAM"}]}
	  ]}
	}`
	var d productdiscussionreport.Dashboard
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	if d.BreachedOpen[0].Case == nil || d.BreachedOpen[0].Case.Number != "CS0000001" {
		t.Fatalf("item case = %+v, want the first (originating) case", d.BreachedOpen[0].Case)
	}
	body := RenderProductDiscussionReport(d, "week", nil, "https://portal.example.com")
	if n := strings.Count(body, "acme/prod#42"); n != 1 {
		t.Errorf("the issue row appears %d times, want once", n)
	}
	for _, c := range []string{"CS0000001", "CS0000002", "CS0000003"} {
		if !strings.Contains(body, "/cases/"+strings.ToLower(map[string]string{"CS0000001": "c1", "CS0000002": "c2", "CS0000003": "c3"}[c])) || !strings.Contains(body, c) {
			t.Errorf("blocked section lacks case %s", c)
		}
	}
	if n := strings.Count(body, "PD0000042"); n != 3 {
		t.Errorf("blocked cases name the issue %d times, want 3 (once per case)", n)
	}
}
