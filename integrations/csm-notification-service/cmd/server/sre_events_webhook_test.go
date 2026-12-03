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

package main

import (
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

func TestParseSREventsWebhook(t *testing.T) {
	spaces := parseSREventsWebhook(`{
		"Apollo_SRE_Group": {"sr": "https://chat.example/apollo-sr", "comments": "https://chat.example/apollo-comments"},
		"artemis_sre_group": {"sr": "https://chat.example/artemis-sr"},
		"comments_only": {"comments": "https://chat.example/c"},
		"empty": {"sr": " ", "comments": ""},
		"": {"sr": "https://chat.example/x"},
		"dup_team": {"sr": "https://chat.example/d1"},
		" DUP_TEAM ": {"sr": "https://chat.example/d2"}
	}`)
	got := map[string]string{}
	for _, s := range spaces {
		got[s.Audience] = s.WebhookURL
	}
	want := map[string]string{
		notifications.SRSpaceAudience("apollo_sre_group"):    "https://chat.example/apollo-sr",
		notifications.SRCommentsAudience("apollo_sre_group"): "https://chat.example/apollo-comments",
		notifications.SRSpaceAudience("artemis_sre_group"):   "https://chat.example/artemis-sr",
		notifications.SRCommentsAudience("comments_only"):    "https://chat.example/c",
	}
	if len(got) != len(want) || len(spaces) != len(want) {
		t.Fatalf("spaces = %+v, want %+v", got, want)
	}
	for a, u := range want {
		if got[a] != u {
			t.Errorf("space %q = %q, want %q", a, got[a], u)
		}
	}
	for _, raw := range []string{"", "   ", "not json", `["a"]`, `{"apollo_sre_group":"https://chat.example/a"}`, `{"apollo_sre_group":{"sr":"https://chat.example/a","comment":"https://chat.example/b"}}`} {
		if got := parseSREventsWebhook(raw); got != nil {
			t.Errorf("parseSREventsWebhook(%q) = %+v, want nil", raw, got)
		}
	}
}
