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
		Summary:   "Fish & chips",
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
		for _, want := range []string{"&lt;script&gt;", "&amp;b=&#34;2&#34;", "<!DOCTYPE html>", choreoLogoLightURL, "Choreo Labs Team"} {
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
	for _, gone := range []string{">Details<", ">Note<", ">Created by<", "Expected sent to"} {
		if strings.Contains(body, gone) {
			t.Errorf("an empty row still shows %q", gone)
		}
	}
	with := RenderApprovalDecidedEmail(ApprovalEmailData{TypeLabel: "Banner", Title: "T", Note: "Please fix", Decision: "rejected", DecidedBy: "Alex", IntendedFor: "a@example.com"})
	for _, want := range []string{"Please fix", "Expected sent to: a@example.com", "Rejected", "was not approved"} {
		if !strings.Contains(with, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}
