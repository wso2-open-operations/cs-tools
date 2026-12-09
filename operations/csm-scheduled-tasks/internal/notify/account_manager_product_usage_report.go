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

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/amusagereport"
)

//go:embed templates/account_manager_product_usage_report.html
var accountManagerUsageReportTemplateRaw string

var accountManagerUsageReportTemplate = bakeLogo(accountManagerUsageReportTemplateRaw)

// AccountManagerUsageReportTitle is the heading of an account manager's
// email for month ("December 2026").
func AccountManagerUsageReportTitle(month string) string {
	return "EOL and Deprecated Product Usage - " + month
}

// UnassignedUsageReportTitle is the heading (and the subject) of the email
// listing the accounts without an account manager, for month.
func UnassignedUsageReportTitle(month string) string {
	return "EOL and Deprecated Product Usage - Customer Accounts Without an Account Manager - " + month
}

// The section notes, as agreed with CS. "Extended" and "Deprecated" are bold.
const (
	amUsageEOLNote        = `Past the support EOL date. <strong>Extended</strong>: support continues only at the customer&#39;s request, at extra cost under Extended Life Support (ELS), with limited support and a commitment to migrate.`
	amUsageDeprecatedNote = `<strong>Deprecated</strong>: the same level of support continues, but no new subscriptions are offered during this grace period.`
)

// RenderAccountManagerUsageReport fills in the monthly EOL and deprecated
// product usage email for one account manager (d.Manager set) or for the
// accounts without one (d.Manager nil): the greeting, the introduction and
// call to action, a summary line, then an EOL section and a Deprecated
// section (a section with no accounts is left out), each with its note and
// one table: Account, Project, Product Version, Support Status, EOL Date,
// Technical Owner. Each account's cells (account, technical owner) span its
// rows and each project's cell spans its versions. month is the report's
// month ("December 2026"); portalBaseURL, when set, links account and
// project names to their CSM portal pages.
func RenderAccountManagerUsageReport(d amusagereport.Digest, month, portalBaseURL string) string {
	var b strings.Builder
	title := AccountManagerUsageReportTitle(month)
	greeting := "Hi,"
	accounts := countOf(d.AccountCount(), "customer account", "customer accounts")
	versions := amUsageVersionsPhrase(amusagereport.VersionCount(d.EOL), amusagereport.VersionCount(d.Deprecated))
	asOf := `<strong>As of ` + escapeHTML(d.AsOf) + `</strong>: `
	if d.Manager != nil {
		if first := d.Manager.FirstName(); first != "" {
			greeting = "Hi " + first + ","
		}
		b.WriteString(amUsagePara(`This monthly summary lists your customer accounts that run <strong>EOL</strong> or <strong>deprecated</strong> product versions in their Primary Production deployments, as reflected in the deployment details available in the Customer Portal.`))
		b.WriteString(amUsagePara(`Please reach out to these customers. If the deployment information is outdated, ask the customer to update their deployment details. If they still run these versions, encourage them to plan their migration to a supported version.`))
		summary := asOf + escapeHTML(accounts+", with "+versions+" in Primary Production deployments.")
		if len(d.EOL) > 0 && len(d.Deprecated) > 0 {
			summary += " A deprecated version past its EOL date is in both sections."
		}
		b.WriteString(amUsagePara(summary))
	} else {
		title = UnassignedUsageReportTitle(month)
		b.WriteString(amUsagePara(`These customer accounts run <strong>EOL</strong> or <strong>deprecated</strong> product versions in their Primary Production deployments, but they have no usable account manager in CSM: none is set, or the account manager&#39;s email address is not allowed for these emails. No account manager received them in this month&#39;s personal reports.`))
		b.WriteString(amUsagePara(`Please set a valid account manager on these customer accounts in CSM (the reason is shown under each account name), or forward the details to the right person.`))
		b.WriteString(amUsagePara(asOf + escapeHTML(accounts+" without a usable account manager, with "+versions+" in Primary Production deployments.")))
	}
	b.WriteString(renderAmUsageSection("EOL product versions", amUsageEOLNote, d.EOL, portalBaseURL))
	b.WriteString(renderAmUsageSection("Deprecated product versions", amUsageDeprecatedNote, d.Deprecated, portalBaseURL))

	replacer := strings.NewReplacer(
		"<!-- [TITLE] -->", escapeHTML(title),
		"<!-- [GREETING] -->", escapeHTML(greeting),
		"<!-- [BODY] -->", b.String(),
		"<!-- [YEAR] -->", strconv.Itoa(time.Now().Year()),
	)
	return replacer.Replace(accountManagerUsageReportTemplate)
}

// amUsagePara is one body paragraph; html is already safe.
func amUsagePara(html string) string {
	return `<p style="margin:0 0 10px;">` + html + `</p>`
}

// amUsageVersionsPhrase is the summary's version count: "5 EOL and 4
// deprecated product versions", "1 EOL product version and 1 deprecated
// product version", or one kind alone when the other has none.
func amUsageVersionsPhrase(eol, dep int) string {
	eolText := countOf(eol, "EOL product version", "EOL product versions")
	depText := countOf(dep, "deprecated product version", "deprecated product versions")
	switch {
	case eol > 0 && dep > 0 && eol != 1 && dep != 1:
		return fmt.Sprintf("%d EOL and %d deprecated product versions", eol, dep)
	case eol > 0 && dep > 0:
		return eolText + " and " + depText
	case eol > 0:
		return eolText
	default:
		return depText
	}
}

// amUsageHeadings are the table's columns and their widths, in order.
var amUsageHeadings = []struct{ label, width string }{
	{"Account", "17%"}, {"Project", "23%"}, {"Product Version", "20%"}, {"Support Status", "10%"},
	{"EOL Date", "10%"}, {"Technical Owner", "20%"},
}

// renderAmUsageSection is a section's heading, note and table; "" when the
// section has no accounts.
func renderAmUsageSection(heading, note string, accs []amusagereport.Account, portalBaseURL string) string {
	if len(accs) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<p style="margin:30px 0 6px; font-size:16px; font-weight:700;">%s <span style="font-weight:400; color:#8a8f98;">(%s, %s)</span></p>`,
		escapeHTML(heading), escapeHTML(countOf(len(accs), "account", "accounts")),
		escapeHTML(countOf(amusagereport.VersionCount(accs), "product version", "product versions")))
	fmt.Fprintf(&b, `<p style="margin:0 0 10px; font-size:13px; line-height:18px; color:#8a8f98;">%s</p>`, note)
	b.WriteString(`<table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed; font-size:12px; border-collapse:collapse;"><thead><tr>`)
	for _, h := range amUsageHeadings {
		fmt.Fprintf(&b, `<th align="left" width="%s" style="padding:8px 10px; background-color:#f1f3f5; color:#465868; font-size:12px; text-transform:uppercase; letter-spacing:0.5px;">%s</th>`,
			h.width, escapeHTML(h.label))
	}
	b.WriteString(`</tr></thead><tbody>`)
	for _, acc := range accs {
		b.WriteString(renderAmUsageAccount(acc, portalBaseURL))
	}
	b.WriteString(`</tbody></table>`)
	return b.String()
}

// renderAmUsageAccount is an account's rows: its own cells on the first row,
// spanning them all, and each project's cell on the project's first row.
func renderAmUsageAccount(acc amusagereport.Account, portalBaseURL string) string {
	total := acc.Versions()
	if total == 0 {
		return ""
	}
	var b strings.Builder
	first := true
	for _, p := range acc.Projects {
		for i, v := range p.Versions {
			b.WriteString("<tr>")
			if first {
				cell := eolUsageLink(portalBaseURL, "accounts", acc.AccountID, acc.AccountName)
				if acc.UnassignedReason != "" {
					cell += `<br/><span style="font-size:11px; color:#8a8f98;">` + escapeHTML(acc.UnassignedReason) + `</span>`
				}
				b.WriteString(eolUsageCell(total, cell))
			}
			if i == 0 {
				name := p.ProjectName
				if p.ProjectKey != "" {
					name += " (" + p.ProjectKey + ")"
				}
				b.WriteString(eolUsageCell(len(p.Versions), eolUsageLink(portalBaseURL, "projects", p.ProjectID, name)))
			}
			b.WriteString(eolUsageCell(1, escapeHTML(strings.TrimSpace(v.ProductName+" "+v.Version))))
			b.WriteString(eolUsageCell(1, escapeHTML(supportStatusLabel(v.SupportStatus))))
			eolDate := v.EOLDate
			if eolDate == "" {
				eolDate = "Not set"
			}
			b.WriteString(eolUsageCell(1, `<span style="white-space:nowrap;">`+escapeHTML(eolDate)+`</span>`))
			if first {
				owner := ""
				if acc.TechnicalOwner != "" {
					owner = fmt.Sprintf(`<a href="mailto:%s" style="color:#1a73e8;">%s</a>`, escapeHTML(acc.TechnicalOwner), escapeHTML(acc.TechnicalOwner))
				}
				b.WriteString(eolUsageCell(total, owner))
				first = false
			}
			b.WriteString("</tr>")
		}
	}
	return b.String()
}
