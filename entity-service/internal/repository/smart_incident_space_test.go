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
	"unicode"
)

// The unassigned-alerts query must trim what the creator trims (strings.TrimSpace, strings.Fields: unicode.IsSpace),
// or an alert the creator skips as the Default service, or as having no service, still takes a batch slot.
func TestSmartSpaceRangesAreUnicodeIsSpace(t *testing.T) {
	in := func(r rune) bool {
		for _, rg := range smartSpaceRanges {
			if r >= rg[0] && r <= rg[1] {
				return true
			}
		}
		return false
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if in(r) != unicode.IsSpace(r) {
			t.Fatalf("U+%04X: in smartSpaceRanges %v, unicode.IsSpace %v", r, in(r), unicode.IsSpace(r))
		}
	}
	for _, rg := range smartSpaceRanges {
		if rg[1] > 0xFFFF {
			t.Fatalf("range %U-%U needs more than a \\u escape", rg[0], rg[1])
		}
	}
}

func TestSmartSpaceClassSQL(t *testing.T) {
	got := smartSpaceClassBody()
	for _, want := range []string{`\u0009-\u000d`, `\u0020`, `\u00a0`, `\u2000-\u200a`, `\u3000`} {
		if !strings.Contains(got, want) {
			t.Errorf("class %q lacks %q", got, want)
		}
	}
	if q := unassignedSmartAlertsQuery; strings.Contains(q, "btrim(coalesce(a.service") || strings.Contains(q, "[[:space:]") {
		t.Errorf("query still trims with an ASCII-only class: %s", q)
	}
}
