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

package amusagescan

import "testing"

// allowedRecipient is the only check between customer data and an outside
// address, so it is pinned case by case.
func TestAllowedRecipient(t *testing.T) {
	domains := []string{"example.com"}
	cases := []struct {
		name, addr string
		domains    []string
		want       bool
	}{
		{"plain allowed", "a@example.com", domains, true},
		{"upper-case domain", "a@EXAMPLE.COM", domains, true},
		{"surrounding whitespace", "  a@example.com \t", domains, true},
		{"outside domain", "a@evil.test", domains, false},
		{"subdomain does not match", "x@sub.example.com", domains, false},
		{"parent domain does not match", "x@com", domains, false},
		{"trailing dot", "a@example.com.", domains, false},
		{"quoted local part", `"a@evil.test"@example.com`, domains, false},
		{"display name", "Bad <bad@example.com>", domains, false},
		{"two addresses", "a@example.com, b@evil.test", domains, false},
		{"two addresses, semicolon", "a@example.com; b@evil.test", domains, false},
		{"no at sign", "example.com", domains, false},
		{"empty", "", domains, false},
		{"domain lookalike suffix", "a@notexample.com", domains, false},
		{"no domains configured: any valid address", "a@evil.test", nil, true},
		{"no domains configured: still rejects malformed", "Bad <bad@example.com>", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := allowedRecipient(c.addr, c.domains); got != c.want {
				t.Fatalf("allowedRecipient(%q) = %v, want %v", c.addr, got, c.want)
			}
		})
	}
}
