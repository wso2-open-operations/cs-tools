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

package events

import (
	"testing"
	"time"
)

// A stop time with a fraction of a second is the cutoff as sent. One in whole
// seconds (an older entity-service) covers its whole second: the cutoff is
// the second's last nanosecond, so every reader compares exactly.
func TestPagingStopCutoff(t *testing.T) {
	base := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		in   string
		want time.Time
		ok   bool
	}{
		{"2026-12-10T10:00:00Z", base.Add(time.Second - time.Nanosecond), true},
		{"2026-12-10T10:00:00.0005Z", base.Add(500 * time.Microsecond), true},
		{"2026-12-10T10:00:00.1Z", base.Add(100 * time.Millisecond), true},
		{"2026-12-10T15:30:00+05:30", base.Add(time.Second - time.Nanosecond), true},
		{"", time.Time{}, false},
		{"yesterday", time.Time{}, false},
	} {
		got, ok := PagingStopRequestedPayload{RequestedAt: tc.in}.Cutoff()
		if ok != tc.ok || !got.Equal(tc.want) {
			t.Errorf("%q: got %v %v, want %v %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// A chain started in the stop's own whole second is covered; one started in
// the next second is not. A fractional stop splits its second exactly.
func TestPagingStopCutoff_Covers(t *testing.T) {
	whole, _ := PagingStopRequestedPayload{RequestedAt: "2026-12-10T10:00:00Z"}.Cutoff()
	frac, _ := PagingStopRequestedPayload{RequestedAt: "2026-12-10T10:00:00.0005Z"}.Cutoff()
	at := func(ns int) time.Time { return time.Date(2026, 12, 10, 10, 0, 0, ns, time.UTC) }
	if at(999_999_999).After(whole) || !at(0).Add(time.Second).After(whole) {
		t.Fatal("a whole-second stop must cover its second and only it")
	}
	if at(500_000).After(frac) || !at(500_001).After(frac) || !at(900_000_000).After(frac) {
		t.Fatal("a fractional stop must compare exactly")
	}
}
