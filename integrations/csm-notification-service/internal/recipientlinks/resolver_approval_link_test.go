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

package recipientlinks

import "testing"

func TestApprovalLink(t *testing.T) {
	r := &Resolver{csmBase: "https://csm.example"}
	if got := r.ApprovalLink("7b1c2f3e-4d5a-4b6c-8d9e-0f1a2b3c4d5e"); got != "https://csm.example/approvals/7b1c2f3e-4d5a-4b6c-8d9e-0f1a2b3c4d5e" {
		t.Errorf("ApprovalLink = %q", got)
	}
	if got := r.ApprovalLink("a/b"); got != "https://csm.example/approvals/a%2Fb" {
		t.Errorf("ApprovalLink escapes the id: %q", got)
	}
}
