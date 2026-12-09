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

package paging

import (
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// The typed stop reason is shown on the card and the note, so it is bounded:
// one line, 300 runes kept, then "...", and never a name.

func stopReasonOf(reason string) string {
	return string(manualStopReason(events.PagingStopRequestedPayload{Reason: reason, RequestedBy: "Rae Example"}))
}

func TestManualStopReason_Bounds(t *testing.T) {
	const prefix = "Stopped manually: "
	cases := []struct {
		name, in, want string
	}{
		{"short", "paged by mistake", "paged by mistake"},
		{"exactly 300 kept whole", strings.Repeat("a", 300), strings.Repeat("a", 300)},
		{"301 cut to 300 and dots", strings.Repeat("a", 301), strings.Repeat("a", 300) + "..."},
		{"much longer", strings.Repeat("a", 5000), strings.Repeat("a", 300) + "..."},
		{"300 multi-byte runes kept whole", strings.Repeat("é", 300), strings.Repeat("é", 300)},
		{"301 multi-byte runes cut by runes", strings.Repeat("é", 301), strings.Repeat("é", 300) + "..."},
		{"emoji counted as one rune", strings.Repeat("😀", 301), strings.Repeat("😀", 300) + "..."},
		{"tab and newline become one space", "a\tb\nc", "a b c"},
		{"runs of control characters collapse", "a\t\t\n\r\nb", "a b"},
		{"leading and trailing controls dropped", "\n\t reason \r\n", "reason"},
		{"blank", "", ""},
		{"controls only", "\t\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stopReasonOf(c.in)
			if got != prefix+c.want {
				t.Errorf("manualStopReason = %q; want exactly %q", got, prefix+c.want)
			}
			if strings.Contains(got, "Rae Example") {
				t.Errorf("the reason names who stopped the calls: %q", got)
			}
			if !isManualStop(cancelReason(got)) || chainStatusFor(cancelReason(got)) != chainStopped {
				t.Errorf("%q is not read as a manual stop", got)
			}
		})
	}
}

func TestOneLine_CutsAtTheGivenRunes(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "abc..."},
		{"éééé", 3, "ééé..."},
		{"a\tb", 10, "a b"},
		{"\t", 10, ""},
		{"", 10, ""},
	}
	for _, c := range cases {
		if got := oneLine(c.in, c.max); got != c.want {
			t.Errorf("oneLine(%q, %d) = %q; want %q", c.in, c.max, got, c.want)
		}
	}
}
