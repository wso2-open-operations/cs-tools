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
	"os"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// TestACPJobContractPatchValues checks the values of every PATCH the account
// closure job sent (its testdata/contract/requests.json) against what the
// project update stores: closure states that are enum labels, and a
// suspensionProcessState that reaches the column.
func TestACPJobContractPatchValues(t *testing.T) {
	b, err := os.ReadFile("../../../operations/csm-scheduled-tasks/internal/acp/testdata/contract/requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var requests []struct {
		Method string
		Body   json.RawMessage
	}
	if err := json.Unmarshal(b, &requests); err != nil {
		t.Fatal(err)
	}
	var endDate, invoice int
	for _, r := range requests {
		if r.Method != "PATCH" {
			continue
		}
		var req domain.ProjectUpdateRequest
		if err := json.Unmarshal(r.Body, &req); err != nil {
			t.Fatalf("%s: %v", r.Body, err)
		}
		if err := validateClosureFields(req); err != nil {
			t.Errorf("%s: %v", r.Body, err)
		}
		if s := suspensionStateArg(req.SuspensionProcessState); s == nil || !json.Valid([]byte(*s)) {
			t.Errorf("%s: suspensionProcessState would not be written", r.Body)
		}
		if req.EndDateClosureState != nil {
			endDate++
		}
		if req.InvoiceDueDateClosureState != nil {
			invoice++
		}
	}
	if endDate == 0 || invoice == 0 {
		t.Errorf("end date suspensions = %d, invoice suspensions = %d, want both covered", endDate, invoice)
	}
}
