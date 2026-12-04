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
	"os"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acpexcludedreport"
)

func acpExcludedSample() []acpexcludedreport.Project {
	return []acpexcludedreport.Project{
		{ID: "00000000-0000-0000-0000-000000000001", Key: "PRJ-EXAMPLE-1", Name: "Example Roads & Co", Reason: "Suspended: subscription end date"},
		{ID: "00000000-0000-0000-0000-000000000002", Key: "PRJ-EXAMPLE-2", Name: "Example Open Project", Reason: "Not suspended (open, excluded from automatic closure)"},
		{ID: "id/with space", Key: "PRJ-EXAMPLE-3", Name: "Example Gamma", Reason: "Reason not recorded"},
	}
}

func TestRenderAcpExcludedProjectsReportLinksKeyAndName(t *testing.T) {
	body := RenderAcpExcludedProjectsReport(acpExcludedSample(), "https://csm.example.com/")
	for _, want := range []string{
		"The following projects are in the exclusion list for automatic closure (some were suspended). Please review and turn off the exclusion when it is ready.",
		"3 projects in the exclusion list.",
		">Project key</th>", ">Project name</th>", ">Suspended reason</th>",
		`<a href="https://csm.example.com/customers/projects/00000000-0000-0000-0000-000000000001" target="_blank" style="color:#0B1633;">PRJ-EXAMPLE-1</a>`,
		`<a href="https://csm.example.com/customers/projects/00000000-0000-0000-0000-000000000001" target="_blank" style="color:#0B1633;">Example Roads &amp; Co</a>`,
		// The id is path-escaped.
		"https://csm.example.com/customers/projects/id%2Fwith%20space",
		"Suspended: subscription end date",
		"Not suspended (open, excluded from automatic closure)",
		"Reason not recorded",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if n := strings.Count(body, "<th "); n != 3 {
		t.Errorf("columns = %d, want 3", n)
	}
}

func TestRenderAcpExcludedProjectsReportPlainTextWithoutPortalBase(t *testing.T) {
	body := RenderAcpExcludedProjectsReport(acpExcludedSample(), "")
	if strings.Contains(body, "/customers/projects/") || strings.Contains(body, "<a ") {
		t.Error("an unset portal base must leave plain text, no links")
	}
	if !strings.Contains(body, "PRJ-EXAMPLE-1") || !strings.Contains(body, "Example Roads &amp; Co") {
		t.Error("key and name must still be present")
	}
}

func TestRenderAcpExcludedProjectsReportEscapesUntrustedData(t *testing.T) {
	body := RenderAcpExcludedProjectsReport([]acpexcludedreport.Project{
		{ID: "x\"><script>", Key: "<b>K</b>", Name: "<script>alert(1)</script>", Reason: "<img src=x>"},
	}, "https://csm.example.com")
	for _, bad := range []string{"<script>", "<b>K</b>", "<img src=x>"} {
		if strings.Contains(body, bad) {
			t.Errorf("body contains unescaped %q", bad)
		}
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the name must appear escaped")
	}
}

// Writes the sample mail to ACP_EXCLUDED_REPORT_SAMPLE_OUT when set, for a
// human to open; a no-op otherwise.
func TestRenderAcpExcludedProjectsReportSample(t *testing.T) {
	out := os.Getenv("ACP_EXCLUDED_REPORT_SAMPLE_OUT")
	if out == "" {
		t.Skip("ACP_EXCLUDED_REPORT_SAMPLE_OUT not set")
	}
	if err := os.WriteFile(out, []byte(RenderAcpExcludedProjectsReport(acpExcludedSample(), "https://csm.example.com")), 0o600); err != nil {
		t.Fatal(err)
	}
}
