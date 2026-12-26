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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

import (
	"errors"
	"testing"
)

const (
	touchedRowA = "5b3e8d6a-3b4c-4d5e-8f90-123456789abc"
	touchedRowB = "6c4e8d6a-3b4c-4d5e-8f90-123456789abc"
)

// The guard that makes a write by row id roll back when the upsert landed on
// another row of the same address. The query path around it needs a database
// (see the integration tests); the decision itself does not.
func TestCheckTouchedRow(t *testing.T) {
	if err := checkTouchedRow(touchedRowA, touchedRowA); err != nil {
		t.Errorf("same row: err = %v, want nil", err)
	}
	if err := checkTouchedRow("5B3E8D6A-3B4C-4D5E-8F90-123456789ABC", touchedRowA); err != nil {
		t.Errorf("same row, other case: err = %v, want nil", err)
	}
	if err := checkTouchedRow("", touchedRowB); err != nil {
		t.Errorf("address-keyed write has no expectation: err = %v, want nil", err)
	}
	for _, touched := range []string{touchedRowB, ""} {
		err := checkTouchedRow(touchedRowA, touched)
		if !errors.Is(err, errWrittenRowMismatch) {
			t.Errorf("touched %q: err = %v, want errWrittenRowMismatch", touched, err)
		}
	}
}
