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

package handler

import (
	"context"
	"fmt"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
)

type roleMembersReader struct{ members []scim.RoleMember }

func (r roleMembersReader) GetRole(context.Context, string) ([]scim.RoleMember, error) {
	return r.members, nil
}

func TestApproverEmailResolver_CompanyApproversComeFirstOthersFillTheRest(t *testing.T) {
	var members []scim.RoleMember
	for i := 0; i < maxApproverEmails; i++ {
		members = append(members, scim.RoleMember{Email: fmt.Sprintf("guest%d@example.com", i)})
	}
	members = append(members, scim.RoleMember{Email: "approver@wso2.com"})
	got := NewApproverEmailResolver(roleMembersReader{members}, []string{"r"}).Resolve(context.Background(), "")
	if len(got) != maxApproverEmails || got[0] != "approver@wso2.com" {
		t.Fatalf("got %d addresses, first %q: the company approver must come first within the cap", len(got), got[0])
	}
	few := NewApproverEmailResolver(roleMembersReader{[]scim.RoleMember{{Email: "x@other.example"}, {Email: "a@wso2.com"}}}, []string{"r"}).Resolve(context.Background(), "")
	if len(few) != 2 || few[0] != "a@wso2.com" || few[1] != "x@other.example" {
		t.Fatalf("got %v, want the other-domain approver kept after the company one", few)
	}
}
