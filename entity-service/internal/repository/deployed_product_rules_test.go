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
	"strings"
	"testing"
)

func TestCheckDeployedProductRules(t *testing.T) {
	str := func(s string) *string { return &s }

	cases := []struct {
		name             string
		class            *string
		isInternal       bool
		isCloud          bool
		hasVersion       bool
		versionOfProduct bool
		wantErr          string
	}{
		{"internal app in internal project, no version", str("INTERNAL_APP"), true, false, false, false, ""},
		{"internal app with a version", str("INTERNAL_APP"), true, false, true, true, "must be empty"},
		{"internal app in another project", str("INTERNAL_APP"), false, false, false, false, "only be deployed in an Internal"},
		{"software in internal project", str("SOFTWARE"), true, false, true, true, "only INTERNAL_APP"},
		{"software in ordinary project, matching version", str("SOFTWARE"), false, false, true, true, ""},
		{"software in ordinary project, wrong version", str("SOFTWARE"), false, false, true, false, "not a version"},
		{"software in ordinary project, no version", str("SOFTWARE"), false, false, false, false, "versionId is required"},
		{"service in cloud project, no version", str("SERVICE"), false, true, false, false, ""},
		{"service in cloud project, matching version", str("SERVICE"), false, true, true, true, ""},
		{"service in cloud project, wrong version", str("SERVICE"), false, true, true, false, "not a version"},
		{"service in ordinary project, no version", str("SERVICE"), false, false, false, false, "optional only for a SERVICE product"},
		{"service in ordinary project, matching version", str("SERVICE"), false, false, true, true, ""},
		{"software in cloud project, no version", str("SOFTWARE"), false, true, false, false, "versionId is required"},
		{"software in cloud project, matching version", str("SOFTWARE"), false, true, true, true, ""},
		{"service in internal project", str("SERVICE"), true, false, false, false, "only INTERNAL_APP"},
		{"internal app in cloud project", str("INTERNAL_APP"), false, true, false, false, "only be deployed in an Internal"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkDeployedProductRules(c.class, c.isInternal, c.isCloud, c.hasVersion, c.versionOfProduct)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
}
