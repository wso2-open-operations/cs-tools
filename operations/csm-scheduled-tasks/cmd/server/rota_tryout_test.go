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

// isTryoutOf says whether this process is a tryout (TRYOUT_TASK) of task.
func TestIsTryoutOf(t *testing.T) {
	for _, c := range []struct {
		task, tryout string
		want         bool
	}{
		{"rota_monday_reminder", "rota_monday_reminder", true},
		{"rota_monday_reminder", " rota_monday_reminder ", true},
		{"rota_monday_reminder", "rota_weekday_reminder", false},
		{"rota_monday_reminder", "", false},
	} {
		if got := isTryoutOf(c.task, c.tryout); got != c.want {
			t.Errorf("isTryoutOf(%q, %q) = %v, want %v", c.task, c.tryout, got, c.want)
		}
	}
}

// A tryout of the "Send now" task would claim real requests from the Rota
// Access card and report them sent to the debug list, so it is refused; every
// other task's tryout is not.
func TestTryoutRefusal(t *testing.T) {
	if tryoutRefusal("rota_manual_reminder") == "" {
		t.Error("a tryout of rota_manual_reminder is not refused")
	}
	for _, task := range []string{"rota_monday_reminder", "rota_weekend_notice", "holiday_availability_reminder", "stale_cases_report"} {
		if r := tryoutRefusal(task); r != "" {
			t.Errorf("tryout of %s refused: %s", task, r)
		}
	}
}
