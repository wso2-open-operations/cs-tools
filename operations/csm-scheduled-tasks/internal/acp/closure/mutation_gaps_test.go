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

package closure

import (
	"testing"
	"time"
)

// A credit period just over 60 days keeps the due date: a grace suspension
// must never come before the invoice is due.
func TestGaps_GraceNeverSuspendsBeforeTheDueDate(t *testing.T) {
	issued := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, credit := range []int{59, 60, 61, 62} {
		due := issued.AddDate(0, 0, credit)
		want := issued.AddDate(0, 0, max(credit, 60))
		if got := InvoiceSuspendDate(issued, due, 3.2, false); !got.Equal(want) {
			t.Errorf("credit period %d days: suspend on %s, want %s", credit, got.Format(time.DateOnly), want.Format(time.DateOnly))
		}
	}
}
