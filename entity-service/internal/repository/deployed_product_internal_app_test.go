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

func TestCheckInternalAppRules(t *testing.T) {
	str := func(s string) *string { return &s }
	internalType := str(domain.InternalProjectTypeName)

	cases := []struct {
		name             string
		class, typeName  *string
		hasVersion, isOf bool
		wantErr          bool
	}{
		{"internal app in internal project, no version", str("INTERNAL_APP"), internalType, false, false, false},
		{"internal app with a version", str("INTERNAL_APP"), internalType, true, true, true},
		{"internal app in another project type", str("INTERNAL_APP"), str("Subscription"), false, false, true},
		{"software in internal project", str("SOFTWARE"), internalType, true, true, true},
		{"software in ordinary project, matching version", str("SOFTWARE"), str("Subscription"), true, true, false},
		{"software in ordinary project, wrong version", str("SOFTWARE"), str("Subscription"), true, false, true},
		{"software in ordinary project, no version", str("SOFTWARE"), nil, false, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkInternalAppRules(c.class, c.typeName, c.hasVersion, c.isOf)
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}
