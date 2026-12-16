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

// PlgOverviewImage is one chart of the weekly PLG overview email: an inline image the email
// carries (referenced as cid:ContentID) and the words a client shows in its place when it blocks images.
type PlgOverviewImage struct {
	ContentID string
	Alt       string
}

// PlgOverviewRow is one registration of the report's table, every field already in the words
// the email shows. Email is masked by the caller; this package never sees an address.
type PlgOverviewRow struct {
	CompanyID, OwnerUserID, Region, Email, Registered, EntryProduct, Campaign, Tier string
}

// PlgOverviewReport is what the weekly PLG overview email shows: the Overview's charts for the
// period as images, then the eligible corporate registrations of it as a table.
type PlgOverviewReport struct {
	// From and To are the period's first and last day (YYYY-MM-DD).
	From, To string
	// The charts, in the order the Overview draws them. Each is shown only when it has a ContentID.
	Trend, Regions, EntryProducts, Activations, Campaigns, EmailClasses, Qualification, QualifiedByCampaign PlgOverviewImage
	// Rows are the table's rows, at most what the caller asked for; TotalRows is what the period holds.
	Rows      []PlgOverviewRow
	TotalRows int
	// EmailNote, when set, says why the Email column is empty (no Cloud Directory configured).
	EmailNote string
}

// RenderPlgOverviewReport fills in the weekly PLG overview email: an introduction, the Overview's
// charts as inline images (an email client runs no script, and Gmail drops SVG and data: images),
// two to a row where they are half width, then the eligible corporate registrations as a table.
// Everything is HTML-escaped: the labels and ids are untrusted. [YEAR] is today's year, the
// footer-only detail every template here has.
func RenderPlgOverviewReport(r PlgOverviewReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<p style="margin:0 0 10px;">Here is the PLG overview for %s to %s.</p>`, escapeHTML(r.From), escapeHTML(r.To))
	fmt.Fprintf(&b, `<p style="margin:0 0 14px; font-size:13px; color:#8a8f98;">Charts count each organisation once, by its first registration in the period.</p>`)

	plgFull(&b, r.Trend)
	plgPair(&b, r.Regions, r.Campaigns, "")
	plgPair(&b, r.EntryProducts, r.Activations, "")
	plgPair(&b, r.EmailClasses, r.Qualification, "")
	plgFull(&b, r.QualifiedByCampaign)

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

// plgImage is the <img> of one chart, as wide as its cell.
func plgImage(i PlgOverviewImage) string {
	if i.ContentID == "" {
		return ""
	}
	return fmt.Sprintf(`<img src="cid:%s" alt="%s" width="100%%" style="display:block; width:100%%; height:auto; border:0;" />`,
		escapeHTML(i.ContentID), escapeHTML(i.Alt))
}

// plgFull is a chart across the whole width.
func plgFull(b *strings.Builder, i PlgOverviewImage) {
	if img := plgImage(i); img != "" {
		fmt.Fprintf(b, `<table border="0" cellpadding="0" cellspacing="0" width="100%%" style="margin:0 0 14px;"><tr><td>%s</td></tr></table>`, img)
	}
}

// plgPair is two charts side by side, stacking on a narrow screen. The caption, when there is
// one, goes under the pair.
func plgPair(b *strings.Builder, left, right PlgOverviewImage, caption string) {
	l, r := plgImage(left), plgImage(right)
	if l == "" && r == "" {
		return
	}
	b.WriteString(`<table border="0" cellpadding="0" cellspacing="0" width="100%" style="margin:0 0 14px;"><tr>`)
	fmt.Fprintf(b, `<td class="half" width="50%%" valign="top" style="padding:0 7px 0 0;">%s</td>`, l)
	fmt.Fprintf(b, `<td class="half" width="50%%" valign="top" style="padding:0 0 0 7px;">%s</td>`, r)
	b.WriteString(`</tr>`)
	if caption != "" {
		fmt.Fprintf(b, `<tr><td colspan="2" style="padding:6px 0 0; font-size:12px; color:#8a8f98;">%s</td></tr>`, escapeHTML(caption))
	}
	b.WriteString(`</table>`)
}

// plgRowsTable is the eligible corporate registrations, the eight columns the report was asked for.
func plgRowsTable(b *strings.Builder, rows []PlgOverviewRow) {
	b.WriteString(`<table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed; font-size:12px; border-collapse:collapse;"><thead><tr>`)
	for _, h := range []struct{ label, width string }{
		{"Company id", "12%"}, {"Owner user id", "23%"}, {"Region", "7%"}, {"Email", "19%"},
		{"Registered", "9%"}, {"Entry product", "12%"}, {"UTM campaign", "10%"}, {"Tier", "8%"},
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
