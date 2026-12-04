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

func TestBoardStatusResolve(t *testing.T) {
	cases := []struct {
		raw, status, waitsOn string
		mapped               bool
	}{
		{"wow", "WAITING_ON_PRODUCT_TEAM", "PRODUCT_TEAM", true},
		{" WOW ", "WAITING_ON_PRODUCT_TEAM", "PRODUCT_TEAM", true},
		{"In progress", "IN_PROGRESS", "PRODUCT_TEAM", true},
		{"WOC", "WAITING_ON_CS", "CS", true},
		{"Resolved", "RESOLVED", "NOBODY", true},
		{"Something else", "OTHER", "PRODUCT_TEAM", false},
	}
	for _, c := range cases {
		got := ResolveBoardStatus(c.raw)
		if got.Status != c.status || got.WaitsOn != c.waitsOn || got.Mapped != c.mapped {
			t.Errorf("ResolveBoardStatus(%q) = %+v, want %s/%s/%v", c.raw, got, c.status, c.waitsOn, c.mapped)
		}
	}
}

func TestBoardStatusMapOneTerminal(t *testing.T) {
	var terminal []string
	for _, e := range boardStatusMap {
		if e.IsTerminal {
			terminal = append(terminal, e.Raw)
		}
	}
	if len(terminal) != 1 || terminal[0] != "Resolved" {
		t.Errorf("terminal entries = %v, want only Resolved", terminal)
	}
}
