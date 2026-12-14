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

package repository

import (
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestIsLocalOnlyTarget(t *testing.T) {
	cases := []struct {
		name   string
		target domain.MembershipWriteTarget
		want   bool
	}{
		{"internal account, no Salesforce ids", domain.MembershipWriteTarget{AccountIsInternal: true}, true},
		{"internal account but the project has a Salesforce id", domain.MembershipWriteTarget{AccountIsInternal: true, ProjectSfID: "a0X000000000001"}, false},
		{"internal account but the account has a Salesforce id", domain.MembershipWriteTarget{AccountIsInternal: true, AccountSfID: "001000000000001"}, false},
		{"customer account", domain.MembershipWriteTarget{}, false},
	}
	for _, c := range cases {
		if got := isLocalOnlyTarget(c.target); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
