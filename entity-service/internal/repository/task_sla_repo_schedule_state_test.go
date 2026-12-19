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
	"testing"
	"time"
)

func TestTaskSlaScheduleState(t *testing.T) {
	// Friday afternoon, New York winter time (UTC-5).
	fri := time.Date(2026, time.January, 9, 20, 0, 0, 0, time.UTC)
	// Saturday, New York winter time.
	sat := time.Date(2026, time.January, 10, 17, 0, 0, 0, time.UTC)

	t.Run("counting on a business day", func(t *testing.T) {
		s := taskSlaScheduleState(slaScheduleWSO2BusinessDays, "IN_PROGRESS", fri)
		if s == nil || !s.Counting || s.Timezone != "America/New_York" || s.NextChangeOn != "2026-01-10T05:00:00Z" {
			t.Fatalf("unexpected state %+v", s)
		}
	})
	t.Run("not counting on a weekend", func(t *testing.T) {
		s := taskSlaScheduleState(slaScheduleWSO2BusinessDays, "IN_PROGRESS", sat)
		if s == nil || s.Counting || s.NextChangeOn != "2026-01-12T05:00:00Z" {
			t.Fatalf("unexpected state %+v", s)
		}
	})
	t.Run("nil for 24 x 7", func(t *testing.T) {
		if s := taskSlaScheduleState("24 x 7", "IN_PROGRESS", sat); s != nil {
			t.Fatalf("want nil, got %+v", s)
		}
	})
	t.Run("nil for a paused business-day clock", func(t *testing.T) {
		if s := taskSlaScheduleState(slaScheduleWSO2BusinessDays, "PAUSED", sat); s != nil {
			t.Fatalf("want nil, got %+v", s)
		}
	})
	t.Run("nil for no schedule", func(t *testing.T) {
		if s := taskSlaScheduleState("", "IN_PROGRESS", sat); s != nil {
			t.Fatalf("want nil, got %+v", s)
		}
	})
}

// scanTaskSlaView wires the state from the (possibly corrected) stage using
// the injectable clock.
func TestScanTaskSlaView_ScheduleStateInjectedClock(t *testing.T) {
	orig := taskSlaNow
	defer func() { taskSlaNow = orig }()
	taskSlaNow = func() time.Time { return time.Date(2026, time.January, 10, 17, 0, 0, 0, time.UTC) }

	v, err := scanTaskSlaView(fakeTaskSlaRow{schedule: slaScheduleWSO2BusinessDays, stage: "IN_PROGRESS"})
	if err != nil {
		t.Fatal(err)
	}
	if v.ScheduleState == nil || v.ScheduleState.Counting {
		t.Fatalf("unexpected state %+v", v.ScheduleState)
	}
	v, err = scanTaskSlaView(fakeTaskSlaRow{schedule: "24 x 7", stage: "IN_PROGRESS"})
	if err != nil {
		t.Fatal(err)
	}
	if v.ScheduleState != nil {
		t.Fatalf("want nil for 24 x 7, got %+v", v.ScheduleState)
	}
}
