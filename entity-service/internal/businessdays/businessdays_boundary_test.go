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

package businessdays

import (
	"testing"
	"time"
)

func TestBusinessDayBoundary(t *testing.T) {
	ny, err := time.LoadLocation(LocationName)
	if err != nil {
		t.Fatal(err)
	}
	at := func(y int, m time.Month, d, h, mi, s int) time.Time {
		return time.Date(y, m, d, h, mi, s, 0, ny)
	}
	utc := func(y int, m time.Month, d, h int) time.Time {
		return time.Date(y, m, d, h, 0, 0, 0, time.UTC)
	}
	cases := []struct {
		name         string
		now          time.Time
		wantBusiness bool
		wantNext     time.Time
	}{
		{"Friday afternoon", at(2026, time.January, 9, 15, 0, 0), true, utc(2026, time.January, 10, 5)},
		{"Friday 23:59:59", at(2026, time.January, 9, 23, 59, 59), true, utc(2026, time.January, 10, 5)},
		{"Saturday 00:00", at(2026, time.January, 10, 0, 0, 0), false, utc(2026, time.January, 12, 5)},
		{"Sunday", at(2026, time.January, 11, 12, 0, 0), false, utc(2026, time.January, 12, 5)},
		{"Monday 00:00", at(2026, time.January, 12, 0, 0, 0), true, utc(2026, time.January, 17, 5)},
		{"Friday before DST start", at(2026, time.March, 6, 12, 0, 0), true, utc(2026, time.March, 7, 5)},
		{"Saturday of DST start weekend", at(2026, time.March, 7, 12, 0, 0), false, utc(2026, time.March, 9, 4)},
		{"Friday before DST end", at(2026, time.October, 30, 12, 0, 0), true, utc(2026, time.October, 31, 4)},
		{"Saturday of DST end weekend", at(2026, time.October, 31, 12, 0, 0), false, utc(2026, time.November, 2, 5)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Pass the instant in UTC to prove the zone conversion is internal.
			now := tc.now.UTC()
			if got := IsBusinessDay(now); got != tc.wantBusiness {
				t.Fatalf("IsBusinessDay = %v, want %v", got, tc.wantBusiness)
			}
			if got := NextBusinessDayBoundary(now).UTC(); !got.Equal(tc.wantNext) {
				t.Fatalf("NextBusinessDayBoundary = %s, want %s", got, tc.wantNext)
			}
		})
	}
}
