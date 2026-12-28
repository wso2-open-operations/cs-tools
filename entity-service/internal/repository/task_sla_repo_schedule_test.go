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
	"encoding/json"
	"fmt"
	"testing"
)

// fakeTaskSlaRow feeds scanTaskSlaView values in taskSlaViewColumns order,
// with a policy attached and the given clock schedule.
type fakeTaskSlaRow struct{ schedule, stage string }

func (f fakeTaskSlaRow) Scan(dest ...any) error {
	if len(dest) != 16 {
		return fmt.Errorf("unexpected column count %d", len(dest))
	}
	sp := func(v string) *string { return &v }
	*(dest[0].(*string)) = "00000000-0000-0000-0000-000000000001"
	stage := f.stage
	if stage == "" {
		stage = "PAUSED"
	}
	*(dest[1].(**string)) = sp(stage)
	*(dest[5].(**string)) = sp("00000000-0000-0000-0000-000000000002")
	*(dest[6].(**string)) = sp("Policy A")
	*(dest[7].(**string)) = sp("RESPONSE")
	*(dest[13].(*string)) = f.schedule
	return nil
}

func TestScanTaskSlaView_ScheduleOnDefinition(t *testing.T) {
	cases := []struct {
		name     string
		schedule string
		want     any
	}{
		{"business days", slaScheduleWSO2BusinessDays, "WSO2 Business days"},
		{"24x7", "24 x 7", "24 x 7"},
		{"no schedule", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := scanTaskSlaView(fakeTaskSlaRow{schedule: tc.schedule})
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var out struct {
				SlaDefinition map[string]any `json:"slaDefinition"`
			}
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, present := out.SlaDefinition["schedule"]
			if !present {
				t.Fatalf("schedule key missing from %s", b)
			}
			if got != tc.want {
				t.Fatalf("schedule = %v, want %v", got, tc.want)
			}
		})
	}
}
