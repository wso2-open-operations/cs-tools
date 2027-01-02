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

import "testing"

func TestBannerApprovalTitle(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"empty", "", "Banner"},
		{"tags stripped", "<p>Planned <b>maintenance</b></p>", "Banner: Planned maintenance"},
		{"entities decoded", "<p>R&amp;D maintenance</p>", "Banner: R&D maintenance"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := bannerApprovalTitle(tt.in); got != tt.want {
				t.Fatalf("bannerApprovalTitle(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
