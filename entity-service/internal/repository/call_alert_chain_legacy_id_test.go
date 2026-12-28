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

// A millisecond chain id has a seconds twin an older sender used for the same
// chain; a seconds id has none.
func TestLegacyChainID(t *testing.T) {
	const prefix = "SRE:incident:6f1c2a7e-0d3b-4c55-9a51-1e2f3a4b5c6d:"
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{prefix + "1796803200250", prefix + "1796803200", true},
		{prefix + "1796803200999", prefix + "1796803200", true},
		{prefix + "1796803200", "", false},
		{prefix + "abc", "", false},
		{"no-colon", "", false},
	} {
		got, ok := legacyChainID(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("legacyChainID(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
