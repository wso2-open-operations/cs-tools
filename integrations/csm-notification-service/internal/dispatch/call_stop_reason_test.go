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

package dispatch

import (
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// stopWhy is the reason that goes on an SME Git issue's case note and Chat
// card: one line, 300 runes kept then "...", blank when nothing was typed.
func TestStopWhy_Bounds(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"short", "wrong issue", "wrong issue"},
		{"exactly 300 kept whole", strings.Repeat("a", 300), strings.Repeat("a", 300)},
		{"301 cut to 300 and dots", strings.Repeat("a", 301), strings.Repeat("a", 300) + "..."},
		{"300 multi-byte runes kept whole", strings.Repeat("é", 300), strings.Repeat("é", 300)},
		{"301 multi-byte runes cut by runes", strings.Repeat("é", 301), strings.Repeat("é", 300) + "..."},
		{"tab and newline become one space", "a\tb\nc", "a b c"},
		{"surrounding controls trimmed", "\n reason \t", "reason"},
		{"blank", "", ""},
		{"spaces only", "   ", ""},
		{"controls only", "\t\n\r", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stopWhy(events.PagingStopRequestedPayload{Reason: c.in, RequestedBy: "Rae Example"})
			if got != c.want {
				t.Errorf("stopWhy = %q; want %q", got, c.want)
			}
			if strings.Contains(got, "Rae Example") {
				t.Errorf("the reason names who stopped the calls: %q", got)
			}
		})
	}
}
