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
	_ "embed"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/productdiscussionreport"
)

//go:embed templates/product_discussion_report.html
var productDiscussionReportTemplateRaw string

var productDiscussionReportTemplate = bakeLogo(productDiscussionReportTemplateRaw)

// productDiscussionReportTimezone is the calendar the report's period is named in.
const productDiscussionReportTimezone = "Asia/Kolkata"

const (
	// productDiscussionOldestShown is how many oldest waiting-on-CS issues the
	// mail lists; the dashboard route sends up to 20.
	productDiscussionOldestShown = 10
	// productDiscussionBlockedShown is how many blocked cases the mail lists.
	productDiscussionBlockedShown = 20
)

func productDiscussionLocation() *time.Location {
	if loc, err := time.LoadLocation(productDiscussionReportTimezone); err == nil {
		return loc
	}
	return time.FixedZone("IST", 5*3600+30*60)
}

// ProductDiscussionReportSubject is "Product discussions: weekly report, 9-15 Nov 2026"
// or "Product discussions: monthly report, November 2026"; for a lead's report
// (products non-empty) their products follow in parentheses.
func ProductDiscussionReportSubject(period string, d productdiscussionreport.Dashboard, products []string) string {
	kind := "weekly"
	if period == productdiscussionreport.PeriodMonth {
		kind = "monthly"
	}
	s := "Product discussions: " + kind + " report"
	if label := productDiscussionPeriodLabel(period, d, productDiscussionLocation()); label != "" {
		s += ", " + label
	}
	if len(products) > 0 {
		s += " (" + strings.Join(products, ", ") + ")"
	}
	// Product names are data (product_repo_mapping): a control character such as
	// CR/LF must never reach a mail header.
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// productDiscussionPeriodLabel names the period: "9-15 Nov 2026" for a week (the
// end is exclusive, so the last day is the day before it) and "November 2026"
// for a month. A response with no period yields "".
func productDiscussionPeriodLabel(period string, d productdiscussionreport.Dashboard, loc *time.Location) string {
	if d.PeriodStart.IsZero() {
		return ""
	}
	start := d.PeriodStart.In(loc)
	if period == productdiscussionreport.PeriodMonth {
		return start.Format("January 2006")
	}
	if d.PeriodEnd.IsZero() {
		return start.Format("2 Jan 2006")
	}
	last := d.PeriodEnd.In(loc).AddDate(0, 0, -1)
	switch {
	case start.Year() != last.Year():
		return start.Format("2 Jan 2006") + "-" + last.Format("2 Jan 2006")
	case start.Month() != last.Month():
		return start.Format("2 Jan") + "-" + last.Format("2 Jan 2006")
	default:
		return start.Format("2") + "-" + last.Format("2 Jan 2006")
	}
}

// RenderProductDiscussionReport fills in the product discussion report's HTML email.
// products is the lead's product list (empty for the all-products report).
// linkBase, when set, links the dashboard ({base}/dashboard/product-discussions)
// and each case ({base}/cases/{caseId}); otherwise they are plain text.
func RenderProductDiscussionReport(d productdiscussionreport.Dashboard, period string, products []string, linkBase string) string {
	loc := productDiscussionLocation()
	linkBase = strings.TrimRight(linkBase, "/")
	kind := "Weekly"
	if period == productdiscussionreport.PeriodMonth {
		kind = "Monthly"
	}
	scope := ""
	if len(products) > 0 {
		scope = " (products: " + strings.Join(products, ", ") + ")"
	}
	dashLink := ""
	if linkBase != "" {
		dashLink = fmt.Sprintf(`<p style="margin:0 0 10px;"><a href="%s" target="_blank" style="color:#ff7300;">Open the product discussions dashboard</a></p>`,
			escapeHTML(linkBase+"/dashboard/product-discussions"))
	}
	generated := ""
	if !d.GeneratedOn.IsZero() {
		generated = d.GeneratedOn.In(loc).Format("2 Jan 2006 15:04") + " IST"
	}

	replacer := strings.NewReplacer(
		"<!-- [HEADING] -->", escapeHTML("Product discussions: "+strings.ToLower(kind)+" report"),
		"<!-- [PERIOD] -->", escapeHTML(productDiscussionPeriodLabel(period, d, loc)),
		"<!-- [SCOPE] -->", escapeHTML(scope),
		"<!-- [GENERATED] -->", escapeHTML(generated),
		"<!-- [DASHBOARD_LINK] -->", dashLink,
		"<!-- [TOTALS] -->", renderProductDiscussionTotals(d.Totals),
		"<!-- [PRODUCT_HEAD] -->", productDiscussionHead("Product", "Open", "Opened", "Resolved", "Waiting on CS", "Waiting on product team", "Breached open", "SLA compliance"),
		"<!-- [PRODUCT_ROWS] -->", renderProductDiscussionProducts(d.ByProduct),
		"<!-- [AGEING] -->", renderProductDiscussionAgeing(d.WocAgeing.Buckets),
		"<!-- [OLDEST] -->", renderProductDiscussionItems(firstItems(d.WocAgeing.Oldest, productDiscussionOldestShown), linkBase, loc, true, "No discussions are waiting on CS."),
		"<!-- [BLOCKED_TOTAL] -->", escapeHTML(strconv.Itoa(d.BlockedCases.Total)),
		"<!-- [BLOCKED] -->", renderProductDiscussionBlocked(d.BlockedCases, linkBase, loc),
		"<!-- [BREACHED] -->", renderProductDiscussionItems(d.BreachedOpen, linkBase, loc, false, "No open discussion has a breached SLA."),
		"<!-- [YEAR] -->", strconv.Itoa(time.Now().Year()),
	)
	return replacer.Replace(productDiscussionReportTemplate)
}

const (
	pdHeadCell = `<th align="left" style="padding:8px 10px; background-color:#f1f3f5; color:#465868; font-size:12px; letter-spacing:0.5px;">%s</th>`
	pdCell     = `<td style="padding:5px 8px; line-height:16px; border-bottom:1px solid #e8eaed; vertical-align:top; word-wrap:break-word;">%s</td>`
	pdNowrap   = `<td style="padding:5px 8px; line-height:16px; border-bottom:1px solid #e8eaed; vertical-align:top; white-space:nowrap;">%s</td>`
	pdTable    = `<table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="font-size:12px; border-collapse:collapse;">`
)

func pdEmptyRow(cols int, msg string) string {
	return fmt.Sprintf(`<tr><td colspan="%d" style="padding:16px 10px; text-align:center; color:#8a8f98;">%s</td></tr>`, cols, escapeHTML(msg))
}

func productDiscussionHead(cols ...string) string {
	var b strings.Builder
	for _, c := range cols {
		fmt.Fprintf(&b, pdHeadCell, escapeHTML(c))
	}
	return b.String()
}

func pdInt(n int) string { return strconv.Itoa(n) }

// pdCompliance renders a compliance percentage; null (no SLA outcome in the
// period) is a dash, not 0%.
func pdCompliance(p *float64) string {
	if p == nil {
		return "&ndash;"
	}
	return escapeHTML(strconv.FormatFloat(*p, 'f', 1, 64) + "%")
}

func pdProductName(name *string, owner, repo string) string {
	if name != nil && strings.TrimSpace(*name) != "" {
		return *name
	}
	if owner != "" || repo != "" {
		return "Unmapped (" + owner + "/" + repo + ")"
	}
	return "Unmapped"
}

func renderProductDiscussionTotals(t productdiscussionreport.Totals) string {
	type kpi struct{ label, value string }
	kpis := []kpi{
		{"Open", pdInt(t.Open)},
		{"Opened in period", pdInt(t.OpenedInPeriod)},
		{"Resolved in period", pdInt(t.ResolvedInPeriod)},
		{"Waiting on CS", pdInt(t.WaitingOnCs)},
		{"Waiting on product team", pdInt(t.WaitingOnProductTeam)},
		{"Open, no case linked", pdInt(t.UnmatchedOpen)},
		{"Open, non-standard column", pdInt(t.NonStandardColumnOpen)},
		{"Open, SLA at risk", pdInt(t.OpenBySLA.AtRisk)},
		{"Open, SLA breached", pdInt(t.OpenBySLA.Breached)},
		{"SLA met in period", pdInt(t.SLAMet)},
		{"SLA breached in period", pdInt(t.SLABreached)},
		{"SLA compliance", ""},
	}
	var b strings.Builder
	b.WriteString(pdTable + "<tbody>")
	for i, k := range kpis {
		if i%4 == 0 {
			b.WriteString("<tr>")
		}
		v := escapeHTML(k.value)
		if k.label == "SLA compliance" {
			v = pdCompliance(t.CompliancePercentage)
		}
		fmt.Fprintf(&b, `<td style="padding:10px; border-bottom:1px solid #e8eaed; vertical-align:top; width:25%%;"><span style="color:#8a8f98; font-size:12px;">%s</span><br/><span style="font-size:20px; font-weight:700;">%s</span></td>`, escapeHTML(k.label), v)
		if i%4 == 3 {
			b.WriteString("</tr>")
		}
	}
	b.WriteString("</tbody></table>")
	return b.String()
}

func renderProductDiscussionProducts(rows []productdiscussionreport.ProductRow) string {
	if len(rows) == 0 {
		return pdEmptyRow(8, "No product discussions.")
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString("<tr>")
		fmt.Fprintf(&b, pdCell, escapeHTML(pdProductName(r.ProductName, r.Owner, r.Repository)))
		for _, n := range []int{r.Open, r.OpenedInPeriod, r.ResolvedInPeriod, r.WaitingOnCs, r.WaitingOnProductTeam, r.OpenBySLA.Breached} {
			fmt.Fprintf(&b, pdNowrap, pdInt(n))
		}
		fmt.Fprintf(&b, pdNowrap, pdCompliance(r.CompliancePercentage))
		b.WriteString("</tr>")
	}
	return b.String()
}

func renderProductDiscussionAgeing(buckets []productdiscussionreport.AgeingBucket) string {
	if len(buckets) == 0 {
		return `<p style="margin:0; color:#8a8f98;">No ageing data.</p>`
	}
	var head, row strings.Builder
	for _, bk := range buckets {
		fmt.Fprintf(&head, pdHeadCell, escapeHTML(bk.Label))
		fmt.Fprintf(&row, pdNowrap, pdInt(bk.Count))
	}
	return pdTable + "<thead><tr>" + head.String() + "</tr></thead><tbody><tr>" + row.String() + "</tr></tbody></table>"
}

func firstItems(items []productdiscussionreport.Item, n int) []productdiscussionreport.Item {
	if len(items) > n {
		return items[:n]
	}
	return items
}

// pdDate renders an instant as a calendar date in the report's zone; zero is "".
func pdDate(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	return t.In(loc).Format("2 Jan 2006")
}

// pdCaseLink is the case number, linked to {base}/cases/{caseId} when a base is
// set and the case has an id.
func pdCaseLink(linkBase, id, number string) string {
	if number == "" {
		number = id
	}
	if linkBase == "" || id == "" {
		return orDash(escapeHTML(number))
	}
	href := linkBase + "/cases/" + url.PathEscape(id)
	return fmt.Sprintf(`<a href="%s" target="_blank" style="color:#ff7300;">%s</a>`, escapeHTML(href), escapeHTML(number))
}

func pdIssueText(it productdiscussionreport.Item) string {
	ref := it.Owner + "/" + it.Repository
	if it.IssueNumber > 0 {
		ref += "#" + strconv.FormatInt(it.IssueNumber, 10)
	}
	text := ref
	if it.Title != "" {
		text += " " + it.Title
	}
	return text
}

// renderProductDiscussionItems renders an issue list. woc swaps the last column
// from the opened date to the date the issue started waiting on CS.
func renderProductDiscussionItems(items []productdiscussionreport.Item, linkBase string, loc *time.Location, woc bool, empty string) string {
	lastHead := "Opened"
	if woc {
		lastHead = "Waiting since"
	}
	head := productDiscussionHead("Discussion", "Product", "Priority", "Status", "SLA", "Case", lastHead)
	if len(items) == 0 {
		return pdTable + "<tbody>" + pdEmptyRow(7, empty) + "</tbody></table>"
	}
	var b strings.Builder
	b.WriteString(pdTable + "<thead><tr>" + head + "</tr></thead><tbody>")
	for _, it := range items {
		b.WriteString("<tr>")
		text := escapeHTML(pdIssueText(it))
		if strings.HasPrefix(it.HTMLURL, "https://") {
			text = fmt.Sprintf(`<a href="%s" target="_blank" style="color:#ff7300;">%s</a>`, escapeHTML(it.HTMLURL), text)
		}
		fmt.Fprintf(&b, pdCell, text)
		fmt.Fprintf(&b, pdCell, orDash(escapeHTML(pdProductName(it.ProductName, it.Owner, it.Repository))))
		fmt.Fprintf(&b, pdNowrap, orDash(escapeHTML(it.Priority)))
		fmt.Fprintf(&b, pdNowrap, orDash(escapeHTML(it.BoardStatus)))
		sla := ""
		if it.SLA.State != "" {
			sla = it.SLA.State + " " + strconv.FormatFloat(it.SLA.Percentage, 'f', 0, 64) + "%"
		}
		fmt.Fprintf(&b, pdNowrap, orDash(escapeHTML(sla)))
		if it.Case != nil {
			fmt.Fprintf(&b, pdNowrap, pdCaseLink(linkBase, it.Case.ID, it.Case.Number))
		} else {
			fmt.Fprintf(&b, pdNowrap, "&mdash;")
		}
		when := it.OpenedOn
		if woc && it.WocSince != nil {
			when = *it.WocSince
		}
		fmt.Fprintf(&b, pdNowrap, orDash(escapeHTML(pdDate(when, loc))))
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table>")
	return b.String()
}

func renderProductDiscussionBlocked(bc productdiscussionreport.BlockedCases, linkBase string, loc *time.Location) string {
	head := productDiscussionHead("Case", "Subject", "Blocking discussions", "Oldest discussion opened")
	if len(bc.Cases) == 0 {
		return pdTable + "<tbody>" + pdEmptyRow(4, "No cases are blocked by product discussions.") + "</tbody></table>"
	}
	shown := bc.Cases
	if len(shown) > productDiscussionBlockedShown {
		shown = shown[:productDiscussionBlockedShown]
	}
	var b strings.Builder
	b.WriteString(pdTable + "<thead><tr>" + head + "</tr></thead><tbody>")
	for _, c := range shown {
		b.WriteString("<tr>")
		fmt.Fprintf(&b, pdNowrap, pdCaseLink(linkBase, c.CaseID, c.CaseNumber))
		fmt.Fprintf(&b, pdCell, orDash(escapeHTML(c.Subject)))
		var issues []string
		for _, is := range c.Issues {
			line := is.Number
			if is.Title != "" {
				line += " " + is.Title
			}
			if is.ProductName != nil && *is.ProductName != "" {
				line += " [" + *is.ProductName + "]"
			}
			if is.BoardStatus != "" {
				line += " (" + is.BoardStatus + ")"
			}
			issues = append(issues, escapeHTML(line))
		}
		fmt.Fprintf(&b, pdCell, orDash(strings.Join(issues, "<br/>")))
		fmt.Fprintf(&b, pdNowrap, orDash(escapeHTML(pdDate(c.OldestOpenedOn, loc))))
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table>")
	if bc.Total > len(shown) {
		fmt.Fprintf(&b, `<p style="margin:8px 0 0; color:#8a8f98; font-size:12px;">Showing the %d oldest of %d blocked cases.</p>`, len(shown), bc.Total)
	}
	return b.String()
}
