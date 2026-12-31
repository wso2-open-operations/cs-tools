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

func TestParseLocalRedirect(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://localhost:3001":               true,
		"http://localhost:13001/callback?a=b": true,
		"http://127.0.0.1:3000":               true,
		"http://[::1]:3000":                   true,
		"":                                    false,
		"/relative":                           false,
		"//example.com":                       false,
		"https://example.com":                 false,
		"http://example.com":                  false,
		"http://localhost.example.com":        false,
		"http://localhost@example.com":        false,
		"javascript:alert(1)":                 false,
	} {
		if _, ok := parseLocalRedirect(raw); ok != want {
			t.Errorf("parseLocalRedirect(%q) = %v, want %v", raw, ok, want)
		}
	}
}
