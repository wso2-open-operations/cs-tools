package notify

import (
	_ "embed"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/regressionreport"
)

//go:embed templates/product_regression_report.html
var productRegressionReportTemplateRaw string

var productRegressionReportTemplate = bakeLogo(productRegressionReportTemplateRaw)

// productRegressionReportTimezone is the zone the report's month is named
// in: the one entity-service takes the month in.
const productRegressionReportTimezone = "Asia/Colombo"

// RenderProductRegressionReport fills in the monthly product regression
// report's HTML email template, the same branded shape as the other
// reports here: the introduction the report has always carried, naming
// the business unit and the month, then one table of the cases grouped by
// product with a count per product and in total -- the layout of the
// report it replaces. A month with no cases gets a short good-news note
// instead of the action items and an empty table. unitLabel names the
// business unit ("APIM").
// caseLinkBase is a case page prefix; when set, each row's case id links
// to <caseLinkBase>/<case id>, else it is plain text. [YEAR] is
// today's year, the footer-only detail every template here has.
func RenderProductRegressionReport(r regressionreport.Report, unitLabel, caseLinkBase string) string {
	loc, err := time.LoadLocation(productRegressionReportTimezone)
	if err != nil {
		loc = time.UTC
	}
	tmpl := keepRegion(productRegressionReportTemplate, "CASES", r.TotalCases > 0)
	tmpl = keepRegion(tmpl, "NONE", r.TotalCases == 0)
	replacer := strings.NewReplacer(
		"<!-- [UNIT] -->", escapeHTML(unitLabel),
		"<!-- [MONTH] -->", escapeHTML(r.PeriodStart.In(loc).Format("January 2006")),
		"<!-- [TOTAL] -->", escapeHTML(caseCount(r.TotalCases)),
		"<!-- [ROWS] -->", renderRegressionRows(r.Groups, caseLinkBase),
		"<!-- [YEAR] -->", strconv.Itoa(time.Now().Year()),
	)
	return replacer.Replace(tmpl)
}

// keepRegion resolves the template's <!-- [IF_name] -->...<!-- [END_name] -->
// region: the markers always go, and the content between them only stays
// when keep is true.
func keepRegion(tmpl, name string, keep bool) string {
	start, end := "<!-- [IF_"+name+"] -->", "<!-- [END_"+name+"] -->"
	i := strings.Index(tmpl, start)
	j := strings.Index(tmpl, end)
	if i < 0 || j < i {
		return tmpl
	}
	inner := tmpl[i+len(start) : j]
	if !keep {
		inner = ""
	}
	return tmpl[:i] + inner + tmpl[j+len(end):]
}

// regressionRowColumns is how many columns the table has; a product's
// heading row spans them all.
const regressionRowColumns = 3

// caseCount is "1 Case" or "N Cases", as the report has always counted.
func caseCount(n int) string {
	if n == 1 {
		return "1 Case"
	}
	return strconv.Itoa(n) + " Cases"
}

// renderRegressionRows builds the table body: for each product, a heading
// row naming it with its count, then one row per case in the order given.
func renderRegressionRows(groups []regressionreport.Group, caseLinkBase string) string {
	if len(groups) == 0 {
		return fmt.Sprintf(`<tr><td colspan="%d" style="padding:16px 10px; text-align:center; color:#8a8f98;">No regression cases this month.</td></tr>`, regressionRowColumns)
	}
	const cell = `<td style="padding:5px 8px; line-height:16px; border-bottom:1px solid #e8eaed; vertical-align:top; word-wrap:break-word;">%s</td>`
	// The case id is a single token; breaking it across two lines doubles
	// the row height and helps nobody.
	const idCell = `<td style="padding:5px 8px; line-height:16px; border-bottom:1px solid #e8eaed; vertical-align:top; white-space:nowrap;">%s</td>`
	var b strings.Builder
	for _, g := range groups {
		fmt.Fprintf(&b, `<tr><td colspan="%d" style="padding:10px; background-color:#f8f9fa; border-bottom:1px solid #e8eaed; font-weight:700;">%s Product: %s <span style="font-weight:400; color:#8a8f98;">(%d)</span></td></tr>`,
			regressionRowColumns, escapeHTML(CompanyName()), escapeHTML(g.Product), len(g.Cases))
		for _, row := range g.Cases {
			b.WriteString("<tr>")
			fmt.Fprintf(&b, idCell, regressionCaseLink(caseLinkBase, row))
			fmt.Fprintf(&b, cell, orDash(escapeHTML(row.Subject)))
			fmt.Fprintf(&b, cell, orDash(escapeHTML(row.DeployedProduct)))
			b.WriteString("</tr>")
		}
	}
	return b.String()
}

// regressionCaseLink is the row's case id, linked to the case page
// (<caseLinkBase>/<case id>) when a base URL is configured. The CSM portal
// addresses a case by its id, not its number, so the link uses the id; a
// row without one stays plain text. The key falls back to the number so
// the cell is never blank; the id is path-escaped because it is data.
func regressionCaseLink(caseLinkBase string, row regressionreport.Row) string {
	text := row.IssueKey
	if text == "" {
		text = row.Number
	}
	if caseLinkBase == "" || row.ID == "" {
		return escapeHTML(text)
	}
	href := strings.TrimRight(caseLinkBase, "/") + "/" + url.PathEscape(row.ID)
	return fmt.Sprintf(`<a href="%s" target="_blank" style="color:#0B1633;">%s</a>`, escapeHTML(href), escapeHTML(text))
}
