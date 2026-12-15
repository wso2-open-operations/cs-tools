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

import "testing"

func TestLoadSalesforceBaseURL(t *testing.T) {
	tests := []struct {
		name, in, want string
		wantErr        bool
	}{
		{"unset is off", "", "", false},
		{"blank is off", "   ", "", false},
		{"valid", "https://example.lightning.force.com", "https://example.lightning.force.com", false},
		{"trailing slash trimmed", "https://example.lightning.force.com/", "https://example.lightning.force.com", false},
		{"whitespace trimmed", " https://example.lightning.force.com ", "https://example.lightning.force.com", false},
		{"http refused", "http://example.lightning.force.com", "", true},
		{"no scheme refused", "example.lightning.force.com", "", true},
		{"no host refused", "https://", "", true},
		{"userinfo refused", "https://user:pw@example.lightning.force.com", "", true},
		{"query refused", "https://example.lightning.force.com?a=b", "", true},
		{"fragment refused", "https://example.lightning.force.com#x", "", true},
		{"garbage refused", "://", "", true},
		{"trailing question mark refused", "https://example.lightning.force.com?", "", true},
		{"trailing question mark after slash refused", "https://example.lightning.force.com/?", "", true},
		{"trailing hash refused", "https://example.lightning.force.com#", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadSalesforceBaseURL(tt.in)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("loadSalesforceBaseURL(%q) = %q, %v; want %q, wantErr %v", tt.in, got, err, tt.want, tt.wantErr)
			}
		})
	}
}
