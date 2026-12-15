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

package notify

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acpexcludedreport"
)

//go:embed templates/acp_excluded_projects_report.html
var acpExcludedProjectsReportTemplateRaw string

var acpExcludedProjectsReportTemplate = bakeLogo(acpExcludedProjectsReportTemplateRaw)

// acpExcludedIntro is the report's introduction.
const acpExcludedIntro = "The following projects are in the exclusion list for automatic closure (some were suspended). Please review and turn off the exclusion when it is ready."

// RenderAcpExcludedProjectsReport fills in the weekly excluded-projects
// report's HTML email template: the introduction, a count, then a table of
// exactly three columns (Project key, Project name, Suspended reason). The
// key and the name link to the project's CSM portal page when portalBaseURL
// is set (the same <base>/customers/projects/<id> link as the EOL report),
// and are plain text otherwise. Everything is HTML-escaped: project data is
// untrusted. [YEAR] is today's year, the footer-only detail every template
// here has.
func RenderAcpExcludedProjectsReport(projects []acpexcludedreport.Project, portalBaseURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<p style="margin:0 0 10px;">%s</p>`, escapeHTML(acpExcludedIntro))
	fmt.Fprintf(&b, `<p style="margin:20px 0 10px; font-size:13px; color:#8a8f98;">%s in the exclusion list.</p>`,
		escapeHTML(countOf(len(projects), "project", "projects")))
	b.WriteString(`<table class="reportTable" border="0" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed; font-size:12px; border-collapse:collapse;"><thead><tr>`)
	for _, h := range []struct{ label, width string }{{"Project key", "22%"}, {"Project name", "40%"}, {"Suspended reason", "38%"}} {
		fmt.Fprintf(&b, `<th align="left" width="%s" style="padding:8px 10px; background-color:#f1f3f5; color:#465868; font-size:12px; text-transform:uppercase; letter-spacing:0.5px;">%s</th>`,
			h.width, escapeHTML(h.label))
	}
	b.WriteString(`</tr></thead><tbody>`)
	for _, p := range projects {
		b.WriteString("<tr>")
		b.WriteString(eolUsageCell(1, eolUsageLink(portalBaseURL, "projects", p.ID, p.Key)))
		b.WriteString(eolUsageCell(1, eolUsageLink(portalBaseURL, "projects", p.ID, p.Name)))
		b.WriteString(eolUsageCell(1, escapeHTML(p.Reason)))
		b.WriteString("</tr>")
	}
	b.WriteString(`</tbody></table>`)
	replacer := strings.NewReplacer(
		"<!-- [BODY] -->", b.String(),
		"<!-- [YEAR] -->", strconv.Itoa(time.Now().Year()),
	)
	return replacer.Replace(acpExcludedProjectsReportTemplate)
}
