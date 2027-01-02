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

package notifications

import (
	"strings"
	"testing"
)

func TestRenderApprovalEmails_EscapeEveryValue(t *testing.T) {
	d := ApprovalEmailData{
		TypeLabel: "Banner",
		Title:     `Maintenance <script>alert(1)</script>`,
		Note:      `<b>no</b>`,
		Requester: `Sam "S" Requester`,
		Decision:  "rejected",
		DecidedBy: "Alex Ápprover",
		Link:      `https://csm.example/approvals/1?a=1&b="2"`,
	}
	for name, body := range map[string]string{"requested": RenderApprovalRequestedEmail(d), "decided": RenderApprovalDecidedEmail(d)} {
		for _, bad := range []string{"<script>", "<b>no</b>", `b="2"`, "Á"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s: body carries %q unescaped", name, bad)
			}
		}
		for _, want := range []string{"&lt;script&gt;", "&amp;b=&#34;2&#34;", "<!DOCTYPE html>", defaultLogoLightURL, "Choreo Labs Team"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body does not contain %q", name, want)
			}
		}
		if strings.Contains(body, "<!-- [") {
			t.Errorf("%s: a placeholder was left in the body", name)
		}
	}
}

func TestRenderApprovalEmails_OptionalRowsDropWhenEmpty(t *testing.T) {
	body := RenderApprovalRequestedEmail(ApprovalEmailData{TypeLabel: "Banner", Title: "T", Requester: "Sam", Link: "https://csm.example/approvals/1"})
	for _, gone := range []string{">Note<", ">Created by<", "Expected sent to"} {
		if strings.Contains(body, gone) {
			t.Errorf("an empty row still shows %q", gone)
		}
	}
	with := RenderApprovalDecidedEmail(ApprovalEmailData{TypeLabel: "Banner", Title: "T", Note: "Please fix", Decision: "rejected", DecidedBy: "Alex", IntendedFor: "a@example.com"})
	for _, want := range []string{"Please fix", "Expected sent to: a@example.com", "Changes requested", "asked for a few changes"} {
		if !strings.Contains(with, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestRenderApprovalRequestedEmail_NamesOnlyThePortalsTheBannerShowsOn(t *testing.T) {
	customer := ApprovalPortalLink{Label: "Customer portal", URL: "https://customer.example"}
	csm := ApprovalPortalLink{Label: "CSM portal", URL: "https://csm.example"}
	cases := map[string]struct {
		links []ApprovalPortalLink
		want  string
		not   []string
	}{
		"both":     {[]ApprovalPortalLink{customer, csm}, ">Customer portal</a> and the <a", nil},
		"customer": {[]ApprovalPortalLink{customer}, "appear on the <a", []string{">CSM portal</a>", " and the "}},
		"csm":      {[]ApprovalPortalLink{csm}, "appear on the <a", []string{">Customer portal</a>", " and the "}},
		"neither":  {nil, "", []string{"this banner will appear"}},
	}
	for name, tc := range cases {
		body := RenderApprovalRequestedEmail(ApprovalEmailData{TypeLabel: "Banner", Title: "T", Requester: "Sam", Link: "https://csm.example/approvals/1", PortalLinks: tc.links})
		if tc.want != "" && !strings.Contains(body, tc.want) {
			t.Errorf("%s: body does not contain %q", name, tc.want)
		}
		for _, n := range tc.not {
			if strings.Contains(body, n) {
				t.Errorf("%s: body contains %q", name, n)
			}
		}
	}
}

func TestRenderApprovalRequestedEmail_ButtonIsReviewAndLeadSaysWhereToDecide(t *testing.T) {
	body := RenderApprovalRequestedEmail(ApprovalEmailData{TypeLabel: "Banner", Title: "T", Requester: "Sam", Link: "https://csm.example/approvals/1"})
	for _, want := range []string{">Review<", "approve or reject it in the CSM portal"} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestRenderApprovalRequestedEmail_ShowsTheAudience(t *testing.T) {
	d := ApprovalEmailData{TypeLabel: "Announcement", Title: "T", Requester: "Sam", Link: "https://csm.example/approvals/1", Audience: "All customer projects, excluding Restricted / Suspended projects (12 projects)"}
	body := RenderApprovalRequestedEmail(d)
	for _, want := range []string{">Audience<", "All customer projects, excluding Restricted / Suspended projects (12 projects)"} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	d.Audience = ""
	if strings.Contains(RenderApprovalRequestedEmail(d), ">Audience<") {
		t.Error("an empty audience still shows its row")
	}
}

func TestRenderApprovalRequestedEmail_LinksTheSelectedProjects(t *testing.T) {
	d := ApprovalEmailData{TypeLabel: "Announcement", Title: "T", Requester: "Sam", Link: "https://csm.example/approvals/1",
		Projects:     []ApprovalProjectLink{{Key: "ACME-1", URL: "https://csm.example/customers/projects/p1"}, {Key: "B&B", URL: ""}},
		ProjectsMore: 3}
	body := RenderApprovalRequestedEmail(d)
	for _, want := range []string{">Projects<", `<a href="https://csm.example/customers/projects/p1" target="_blank" style="color:#1B2A49;font-weight:700;">ACME-1</a>`, "B&amp;B", " and 3 more"} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	d.Projects, d.ProjectsMore = nil, 0
	if strings.Contains(RenderApprovalRequestedEmail(d), ">Projects<") {
		t.Error("no projects still shows the row")
	}
}

func TestRenderApprovalDecidedEmail_SaysReviewedByAndViewButton(t *testing.T) {
	body := RenderApprovalDecidedEmail(ApprovalEmailData{TypeLabel: "Announcement", Title: "T", Decision: "approved", DecidedBy: "Alex", Link: "https://csm.example/approvals/1"})
	for _, want := range []string{">Reviewed by<", ">View<"} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if strings.Contains(body, ">Decided by<") || strings.Contains(body, "View request") {
		t.Error("the old wording is still there")
	}
}

func TestApprovalGreeting(t *testing.T) {
	for name, tc := range map[string]struct {
		names []string
		want  string
	}{
		"none":             {nil, "Hi,"},
		"one":              {[]string{"Alex"}, "Hi Alex,"},
		"several":          {[]string{"Alex", "Sam", "Kim"}, "Hi Alex/Sam/Kim,"},
		"one unnamed":      {[]string{""}, "Hi,"},
		"one of many gone": {[]string{"Alex", " "}, "Hi all,"},
		"too many":         {[]string{"a", "b", "c", "d", "e", "f", "g"}, "Hi all,"},
	} {
		if got := approvalGreeting(tc.names); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestRenderApprovalRequestedEmail_GreetsByNameAndShowsTheSanitisedMessage(t *testing.T) {
	out := RenderApprovalRequestedEmail(ApprovalEmailData{
		TypeLabel: "Banner", Title: "T", Requester: "Sam", Link: "https://x.example/a",
		GreetingNames: []string{"Alex <b>", "Kim"},
		Message:       `<p>Please check <strong>the dates</strong>.</p><script>alert(1)</script><img src="data:image/png;base64,iVBORw0KGgo=">`,
	})
	for _, want := range []string{"Hi Alex &lt;b&gt;/Kim,", "Sam wrote:", "the dates"} {
		if !strings.Contains(out, want) {
			t.Errorf("email does not contain %q", want)
		}
	}
	for _, bad := range []string{"<script", "cid:", "data:image", "<!-- ["} {
		if strings.Contains(out, bad) {
			t.Errorf("email contains %q", bad)
		}
	}
	plain := RenderApprovalRequestedEmail(ApprovalEmailData{TypeLabel: "Banner", Title: "T", Link: "https://x.example/a"})
	if strings.Contains(plain, "wrote:") || !strings.Contains(plain, ">Hi,<") {
		t.Error("an email with no message or names shows a message box or a named greeting")
	}
}
