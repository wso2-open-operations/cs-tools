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
package suspensionstate

import (
	"encoding/json"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/closure"
)

func TestOverdueWarnedOn(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"empty blob", "", ""},
		{"no section", `{"based_on_compliance":{}}`, ""},
		{"notice recorded on schedule has no date", `{"based_on_subscription_end_date":{"event_type":"7_days_notice"}}`, ""},
		{"overdue warning", `{"based_on_subscription_end_date":{"event_type":"7_days_notice","overdue_warned_on":"2026-07-21"}}`, "2026-07-21"},
		{"the date only counts on a 7-day notice", `{"based_on_subscription_end_date":{"event_type":"suspend_notice","overdue_warned_on":"2026-07-21"}}`, ""},
		{"the invoice track is not read", `{"based_on_due_invoices":{"event_type":"7_days_notice","overdue_warned_on":"2026-07-21"}}`, ""},
		{"a non-string date is not ours", `{"based_on_subscription_end_date":{"event_type":"7_days_notice","overdue_warned_on":5}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := OverdueWarnedOn(json.RawMessage(tc.raw))
			if err != nil || got != tc.want {
				t.Errorf("OverdueWarnedOn() = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// The overdue warning is still read as the 7-day window by every reader, and
// the other keys are carried through byte for byte.
func TestOverdueWarningStateIsBackwardCompatible(t *testing.T) {
	const compliance = `{"event_type":"open","note":"a < b & c"}`
	raw := json.RawMessage(`{"based_on_compliance":` + compliance + `}`)
	out, err := WithSubscriptionEndDateState(raw, closure.NoticeWindow7, map[string]string{
		"actionSendEmailNotification": "SUCCESSFUL", OverdueWarnedOnField: "2026-07-21",
	})
	if err != nil {
		t.Fatal(err)
	}
	var blob map[string]json.RawMessage
	if err := json.Unmarshal(out, &blob); err != nil {
		t.Fatal(err)
	}
	if string(blob["based_on_compliance"]) != compliance {
		t.Errorf("based_on_compliance = %s, want it byte for byte", blob["based_on_compliance"])
	}
	w, err := LastNoticeWindow(out)
	if err != nil || w == nil || *w != closure.NoticeWindow7 {
		t.Errorf("LastNoticeWindow = %v, %v, want 7", w, err)
	}
	if !HasRecordedEvent(out) {
		t.Error("HasRecordedEvent = false")
	}
	if done, err := SuspensionCompleted(out); err != nil || done {
		t.Errorf("SuspensionCompleted = %v, %v, want false", done, err)
	}
	if on, _ := OverdueWarnedOn(out); on != "2026-07-21" {
		t.Errorf("OverdueWarnedOn = %q", on)
	}
}
