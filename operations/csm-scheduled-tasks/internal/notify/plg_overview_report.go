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
	"strconv"
	"strings"
	"time"
)

//go:embed templates/plg_overview_report.html
var plgOverviewReportTemplateRaw string

var plgOverviewReportTemplate = bakeLogo(plgOverviewReportTemplateRaw)

// PlgOverviewBar is one bar of a count chart in the weekly PLG overview report.
type PlgOverviewBar struct {
	Label string
	Count int
}

// PlgOverviewStack is one row of the qualified-by-campaign chart: its registrations by outcome.
type PlgOverviewStack struct {
	Label                                    string
	Eligible, Monitor, Excluded, NotAssessed int
}

// PlgOverviewRow is one registration of the report's table, every field already in the words
// the email shows. Email is masked by the caller; this package never sees an address.
type PlgOverviewRow struct {
	CompanyID, OwnerUserID, Region, Email, Registered, EntryProduct, Campaign, Tier string
}

// PlgOverviewReport is what the weekly PLG overview email shows: the Overview's charts for the
// period, then the eligible corporate registrations of it.
type PlgOverviewReport struct {
	// From and To are the period's first and last day (YYYY-MM-DD).
	From, To                                                                           string
	Trend, Regions, EntryProducts, Activations, Campaigns, EmailClasses, Qualification []PlgOverviewBar
	QualifiedByCampaign                                                                []PlgOverviewStack
	// Rows are the table's rows, at most what the caller asked for; TotalRows is what the period holds.
	Rows      []PlgOverviewRow
	TotalRows int
	// EmailNote, when set, says why the Email column is empty (no Cloud Directory configured).
	EmailNote string
}

// The outcome colours match the Overview's own chart.
const (
	plgBarColor      = "#2f6fdb"
	plgEligibleColor = "#2e9e5b"
	plgMonitorColor  = "#e0a030"
	plgExcludedColor = "#d64545"
	plgNotAssessed   = "#9aa3ad"
)

// RenderPlgOverviewReport fills in the weekly PLG overview email: an introduction, the Overview's
// cards drawn as bars made of table cells (an email client runs no script and often drops
// SVG), then the eligible corporate registrations as a table. Everything is HTML-escaped: the
// labels and ids are untrusted. [YEAR] is today's year, the footer-only detail every template here has.
func RenderPlgOverviewReport(r PlgOverviewReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<p style="margin:0 0 10px;">Here is the PLG overview for %s to %s.</p>`, escapeHTML(r.From), escapeHTML(r.To))
	fmt.Fprintf(&b, `<p style="margin:0 0 6px; font-size:13px; color:#8a8f98;">Charts count each organisation once, by its first registration in the period; activations count the organisations that first opened a product's console in it, from console access events.</p>`)

	plgBarSection(&b, "Registration trends", "Choreo Cloud registrations per day.", r.Trend, false)
	plgBarSection(&b, "Registrations by region", "", r.Regions, true)
	plgBarSection(&b, "Registrations by entry product", "", r.EntryProducts, true)
	plgBarSection(&b, "Organisations by activated product", "Created by tracking console access events.", r.Activations, true)
	plgBarSection(&b, "UTM campaigns of the registrations", "", r.Campaigns, true)
	plgBarSection(&b, "Email classification by registration", "", r.EmailClasses, true)
	plgBarSection(&b, "Registration qualification overview", "", r.Qualification, true)
	plgStackSection(&b, "Qualified registrations with UTM campaign", r.QualifiedByCampaign)

	fmt.Fprintf(&b, `<h3 style="margin:28px 0 6px; font-size:16px; color:#0B1633;">Eligible corporate registrations</h3>`)
	shown := len(r.Rows)
	switch {
	case r.TotalRows == 0:
		fmt.Fprintf(&b, `<p style="margin:0 0 10px; font-size:13px; color:#8a8f98;">No registration in the period is both corporate and eligible.</p>`)
	case r.TotalRows > shown:
		fmt.Fprintf(&b, `<p style="margin:0 0 10px; font-size:13px; color:#8a8f98;">Showing the newest %d of %d.</p>`, shown, r.TotalRows)
	default:
		fmt.Fprintf(&b, `<p style="margin:0 0 10px; font-size:13px; color:#8a8f98;">%s.</p>`, escapeHTML(countOf(r.TotalRows, "registration", "registrations")))
	}
	if r.EmailNote != "" {
		fmt.Fprintf(&b, `<p style="margin:0 0 10px; font-size:13px; color:#8a8f98;">%s</p>`, escapeHTML(r.EmailNote))
	}
	if shown > 0 {
		plgRowsTable(&b, r.Rows)
	}

	replacer := strings.NewReplacer(
		"<!-- [BODY] -->", b.String(),
		"<!-- [YEAR] -->", strconv.Itoa(time.Now().Year()),
	)
	return replacer.Replace(plgOverviewReportTemplate)
}

func plgHeading(b *strings.Builder, title, note string) {
	fmt.Fprintf(b, `<h3 style="margin:28px 0 2px; font-size:16px; color:#0B1633;">%s</h3>`, escapeHTML(title))
	if note != "" {
		fmt.Fprintf(b, `<p style="margin:0 0 8px; font-size:12px; color:#8a8f98;">%s</p>`, escapeHTML(note))
	}
}

// plgPercent is part as a whole percentage of whole, at least 1 for a part that is not zero so a
// small bar stays visible.
func plgPercent(part, whole int) int {
	if whole <= 0 || part <= 0 {
		return 0
	}
	p := part * 100 / whole
	if p < 1 {
		return 1
	}
	return p
}

// plgBarSection draws one count chart as a row per bar: label, a bar sized against the largest
// count, and the count (with its share of the total when asked).
func plgBarSection(b *strings.Builder, title, note string, bars []PlgOverviewBar, share bool) {
	plgHeading(b, title, note)
	if len(bars) == 0 {
		fmt.Fprintf(b, `<p style="margin:0 0 6px; font-size:13px; color:#8a8f98;">Nothing to show for the period.</p>`)
		return
	}
	largest, total := 0, 0
	for _, bar := range bars {
		total += bar.Count
		if bar.Count > largest {
			largest = bar.Count
		}
	}
	b.WriteString(`<table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed; font-size:12px; border-collapse:collapse;">`)
	for _, bar := range bars {
		count := strconv.Itoa(bar.Count)
		if share && total > 0 {
			count += fmt.Sprintf(" (%d%%)", bar.Count*100/total)
		}
		fmt.Fprintf(b, `<tr><td width="30%%" style="padding:4px 10px 4px 0; word-wrap:break-word;">%s</td>`+
			`<td width="58%%" style="padding:4px 0;">`, escapeHTML(bar.Label))
		if w := plgPercent(bar.Count, largest); w > 0 {
			fmt.Fprintf(b, `<table border="0" cellpadding="0" cellspacing="0" width="%d%%"><tr><td height="14" bgcolor="%s" style="background-color:%s; font-size:1px; line-height:14px;">&nbsp;</td></tr></table>`,
				w, plgBarColor, plgBarColor)
		}
		fmt.Fprintf(b, `</td><td width="12%%" align="right" style="padding:4px 0 4px 10px;">%s</td></tr>`, escapeHTML(count))
	}
	b.WriteString(`</table>`)
}

// plgStackSection draws the outcomes per campaign as one bar per row split into the four outcomes,
// each row sized against the largest total, with a legend.
func plgStackSection(b *strings.Builder, title string, rows []PlgOverviewStack) {
	plgHeading(b, title, "")
	if len(rows) == 0 {
		fmt.Fprintf(b, `<p style="margin:0 0 6px; font-size:13px; color:#8a8f98;">Nothing to show for the period.</p>`)
		return
	}
	segments := []struct {
		label, color string
		of           func(PlgOverviewStack) int
	}{
		{"Eligible", plgEligibleColor, func(s PlgOverviewStack) int { return s.Eligible }},
		{"Monitor", plgMonitorColor, func(s PlgOverviewStack) int { return s.Monitor }},
		{"Excluded", plgExcludedColor, func(s PlgOverviewStack) int { return s.Excluded }},
		{"Not assessed", plgNotAssessed, func(s PlgOverviewStack) int { return s.NotAssessed }},
	}
	largest := 0
	for _, r := range rows {
		if t := r.Eligible + r.Monitor + r.Excluded + r.NotAssessed; t > largest {
			largest = t
		}
	}
	b.WriteString(`<p style="margin:0 0 8px; font-size:12px;">`)
	for i, s := range segments {
		if i > 0 {
			b.WriteString(" &nbsp; ")
		}
		fmt.Fprintf(b, `<span style="color:%s;">&#9632;</span> %s`, s.color, escapeHTML(s.label))
	}
	b.WriteString(`</p><table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed; font-size:12px; border-collapse:collapse;">`)
	for _, r := range rows {
		total := r.Eligible + r.Monitor + r.Excluded + r.NotAssessed
		fmt.Fprintf(b, `<tr><td width="30%%" style="padding:4px 10px 4px 0; word-wrap:break-word;">%s</td><td width="58%%" style="padding:4px 0;">`, escapeHTML(r.Label))
		if w := plgPercent(total, largest); w > 0 {
			fmt.Fprintf(b, `<table border="0" cellpadding="0" cellspacing="0" width="%d%%"><tr>`, w)
			for _, s := range segments {
				if n := s.of(r); n > 0 {
					fmt.Fprintf(b, `<td width="%d%%" height="14" bgcolor="%s" style="background-color:%s; font-size:1px; line-height:14px;" title="%s: %d">&nbsp;</td>`,
						plgPercent(n, total), s.color, s.color, escapeHTML(s.label), n)
				}
			}
			b.WriteString(`</tr></table>`)
		}
		fmt.Fprintf(b, `</td><td width="12%%" align="right" style="padding:4px 0 4px 10px;">%d</td></tr>`, total)
	}
	b.WriteString(`</table>`)
}

// plgRowsTable is the eligible corporate registrations, the eight columns the report was asked for.
func plgRowsTable(b *strings.Builder, rows []PlgOverviewRow) {
	b.WriteString(`<table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed; font-size:12px; border-collapse:collapse;"><thead><tr>`)
	for _, h := range []struct{ label, width string }{
		{"Company id", "16%"}, {"Owner user id", "16%"}, {"Region", "8%"}, {"Email", "13%"},
		{"Registered", "9%"}, {"Entry product", "13%"}, {"UTM campaign", "15%"}, {"Tier", "10%"},
	} {
		fmt.Fprintf(b, `<th align="left" width="%s" style="padding:8px 6px; background-color:#f1f3f5; color:#465868; font-size:11px; text-transform:uppercase; letter-spacing:0.5px;">%s</th>`,
			h.width, escapeHTML(h.label))
	}
	b.WriteString(`</tr></thead><tbody>`)
	for _, r := range rows {
		b.WriteString("<tr>")
		for _, v := range []string{r.CompanyID, r.OwnerUserID, r.Region, r.Email, r.Registered, r.EntryProduct, r.Campaign, r.Tier} {
			b.WriteString(eolUsageCell(1, escapeHTML(v)))
		}
		b.WriteString("</tr>")
	}
	b.WriteString(`</tbody></table>`)
}
