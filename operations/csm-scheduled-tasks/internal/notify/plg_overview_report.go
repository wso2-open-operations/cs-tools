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

// PlgOverviewStat is one headline figure above the charts: a label, a large value and a short note.
type PlgOverviewStat struct {
	Label, Value, Note string
}

// PlgOverviewRow is one registration of the report's table, every field already in the words
// the email shows. Email is masked by the caller; this package never sees an address.
type PlgOverviewRow struct {
	OrganisationID, Region, Email, Registered, EntryProduct, Campaign string
}

// PlgOverviewReport is what the weekly PLG overview email shows: the Overview's charts for the
// period as images, then the eligible corporate registrations of it as a table.
type PlgOverviewReport struct {
	// From and To are the period's first and last day (YYYY-MM-DD).
	From, To string
	// Stats are the headline figures shown first, as tiles.
	Stats []PlgOverviewStat
	// The charts, two to a row, in this order: the trend and the regions (bar charts), the email and
	// qualification donuts, the two product charts, then the campaigns and their outcomes. Each is shown
	// only when it has a ContentID.
	Trend, Regions, EmailClasses, Qualification, EntryProducts, Activations, Campaigns, QualifiedByCampaign PlgOverviewImage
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
	fmt.Fprintf(&b, `<p style="margin:0 0 16px;">This weekly report summarises Choreo Cloud Registrations from %s to %s.</p>`,
		escapeHTML(r.From), escapeHTML(r.To))

	plgStats(&b, r.Stats)
	plgRow(&b, "half", r.Trend, r.Regions)
	plgRow(&b, "half", r.EmailClasses, r.Qualification)
	plgRow(&b, "half", r.EntryProducts, r.Activations)
	plgRow(&b, "half", r.Campaigns, r.QualifiedByCampaign)

	fmt.Fprintf(&b, `<h3 style="margin:28px 0 6px; font-size:16px; color:#0B1633;">Corporate Registrations</h3>`)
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

// gutter is the space between cards in a row, in pixels: its own spacer cell, so every card in the row is
// exactly as wide as the others and a card drawn the same height as its neighbour is shown the same height.
const gutter = 14

// plgCells lays the cells of one row side by side, evenly, with a spacer between each; on a narrow screen
// they stack (class names "half" and "third", "gap" for the spacer, are in the template's CSS).
func plgCells(b *strings.Builder, class string, cells []string) {
	b.WriteString(`<table border="0" cellpadding="0" cellspacing="0" width="100%" style="margin:0 0 14px; table-layout:fixed;"><tr>`)
	for n, cell := range cells {
		if n > 0 {
			fmt.Fprintf(b, `<td class="gap" width="%d" style="font-size:0; line-height:0;">&nbsp;</td>`, gutter)
		}
		fmt.Fprintf(b, `<td class="%s" valign="top">%s</td>`, class, cell)
	}
	b.WriteString(`</tr></table>`)
}

// plgRow is charts side by side, stacking on a narrow screen: two ("half") or three ("third") to a row.
// A chart that was not drawn leaves no empty cell.
func plgRow(b *strings.Builder, class string, images ...PlgOverviewImage) {
	var drawn []string
	for _, i := range images {
		if img := plgImage(i); img != "" {
			drawn = append(drawn, img)
		}
	}
	switch len(drawn) {
	case 0:
	case 1:
		// A chart on its own takes the whole row, not half of it.
		plgCells(b, "full", drawn)
	default:
		plgCells(b, class, drawn)
	}
}

// plgStats is the headline figures as a row of tiles: a muted label, the value large, a short note.
func plgStats(b *strings.Builder, stats []PlgOverviewStat) {
	var tiles []string
	for _, s := range stats {
		tiles = append(tiles, fmt.Sprintf(
			`<table border="0" cellpadding="0" cellspacing="0" width="100%%" class="tile" style="background-color:#fcfcfb; border:1px solid #e6e5df; border-radius:12px;"><tr><td style="padding:16px 20px;">`+
				`<p style="margin:0; font-size:12px; line-height:16px; color:#898781;">%s</p>`+
				`<p style="margin:6px 0 2px; font-size:34px; line-height:38px; font-weight:700; color:#0b0b0b;">%s</p>`+
				`<p style="margin:0; font-size:12px; line-height:16px; color:#898781;">%s</p>`+
				`</td></tr></table>`, escapeHTML(s.Label), escapeHTML(s.Value), escapeHTML(s.Note)))
	}
	// Two tiles are half the width each, three a third.
	class := "third"
	if len(tiles) == 2 {
		class = "half"
	}
	if len(tiles) > 0 {
		plgCells(b, class, tiles)
	}
}

// plgRowsTable is the eligible corporate registrations, the eight columns the report was asked for.
func plgRowsTable(b *strings.Builder, rows []PlgOverviewRow) {
	b.WriteString(`<table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed; font-size:12px; border-collapse:collapse;"><thead><tr>`)
	for _, h := range []struct{ label, width string }{
		{"Organisation id", "16%"}, {"Region", "12%"}, {"Email", "24%"},
		{"Registered", "13%"}, {"Entry product", "18%"}, {"UTM campaign", "17%"},
	} {
		fmt.Fprintf(b, `<th align="left" width="%s" style="padding:8px 6px; background-color:#f1f3f5; color:#465868; font-size:11px; text-transform:uppercase; letter-spacing:0.5px;">%s</th>`,
			h.width, escapeHTML(h.label))
	}
	b.WriteString(`</tr></thead><tbody>`)
	for _, r := range rows {
		b.WriteString("<tr>")
		for _, v := range []string{r.OrganisationID, r.Region, r.Email, r.Registered, r.EntryProduct, r.Campaign} {
			b.WriteString(eolUsageCell(1, escapeHTML(v)))
		}
		b.WriteString("</tr>")
	}
	b.WriteString(`</tbody></table>`)
}
