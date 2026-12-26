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

package middleware

import "testing"

func TestRedactContactEmailPath(t *testing.T) {
	const p = "/projects/00000000-0000-0000-0000-000000000000/contacts"
	tests := []struct{ name, in, want string }{
		{"delete or patch", p + "/jane.doe@example.com", p + "/{email}"},
		{"plus sign", p + "/jane.doe+x@example.com", p + "/{email}"},
		{"legacy resend", p + "/jane.doe@example.com/resend-invitation", p + "/{email}/resend-invitation"},
		{"validate is static", p + "/validate", p + "/validate"},
		{"remove is static", p + "/remove", p + "/remove"},
		{"update-roles is static", p + "/update-roles", p + "/update-roles"},
		{"body resend is static", p + "/resend-invitation", p + "/resend-invitation"},
		{"encoded slash in the address", p + "/jane/doe@example.com", p + "/{email}"},
		{"encoded slash with resend", p + "/jane/doe@example.com/resend-invitation", p + "/{email}/resend-invitation"},
		{"duplicate slash before contacts", "/projects/00000000-0000-0000-0000-000000000000//contacts/jane.doe@example.com", p + "/{email}"},
		{"dot segment before contacts", "/projects/00000000-0000-0000-0000-000000000000/./contacts/jane.doe@example.com", p + "/{email}"},
		{"dot segments around the address", p + "/jane.doe@example.com/../remove", p + "/{email}"},
		{"duplicate slash with parent segment", "/projects/00000000-0000-0000-0000-000000000000//contacts/jane.doe@example.com/../remove", p + "/{email}"},
		{"dot segment with parent segment", "/projects/00000000-0000-0000-0000-000000000000/./contacts/jane.doe@example.com/../remove", p + "/{email}"},
		{"list", p, p},
		{"unrelated", "/projects/00000000-0000-0000-0000-000000000000/cases/search", "/projects/00000000-0000-0000-0000-000000000000/cases/search"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactContactEmailPath(tc.in); got != tc.want {
				t.Errorf("redactContactEmailPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
