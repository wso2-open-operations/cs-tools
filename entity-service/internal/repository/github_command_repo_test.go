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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

import "testing"

func TestGitHubCommandDomain_TargetState(t *testing.T) {
	for name, tc := range map[string]struct {
		kind, payload string
		want          string // "" = nil
	}{
		"reopen":          {CommandSetState, `{"state":"open","stateReason":"reopened"}`, "OPEN"},
		"close":           {CommandSetState, `{"state":"closed","stateReason":"completed"}`, "CLOSED"},
		"empty object":    {CommandSetState, `{}`, "CLOSED"},
		"no payload":      {CommandSetState, ``, "CLOSED"},
		"unparseable":     {CommandSetState, `nope`, "CLOSED"},
		"other kind":      {CommandAddComment, `{"state":"open"}`, ""},
		"board move kind": {CommandSetBoardStatus, `{"status":"WOW"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := GitHubCommand{Kind: tc.kind, Payload: []byte(tc.payload)}.Domain().TargetState
			switch {
			case tc.want == "" && got != nil:
				t.Errorf("TargetState = %q, want nil", *got)
			case tc.want != "" && (got == nil || *got != tc.want):
				t.Errorf("TargetState = %v, want %q", got, tc.want)
			}
		})
	}
}
