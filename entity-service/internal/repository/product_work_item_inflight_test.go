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
	"testing"
	"time"
)

// The lease age is measured on the database clock: a replica whose clock is far ahead of or
// behind Postgres must not change the answer.
func TestCreationInFlight_UsesTheDatabaseClockWhenKnown(t *testing.T) {
	dbNow := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	cr := CreationRequest{
		Status:    CreationStatusPending,
		UpdatedOn: dbNow.Add(-30 * time.Second), // far in the app clock's past
		ReadAt:    dbNow,
	}
	if !CreationInFlight(cr, 2*time.Minute, 0) {
		t.Fatal("30s old on the database clock: want in flight")
	}
	cr.UpdatedOn = dbNow.Add(-3 * time.Minute)
	if CreationInFlight(cr, 2*time.Minute, 0) {
		t.Fatal("3m old on the database clock: want not in flight")
	}
}

func TestCreationInFlight_FallsBackToTheAppClockForAHandBuiltRequest(t *testing.T) {
	cr := CreationRequest{Status: CreationStatusPending, UpdatedOn: time.Now().Add(-10 * time.Second)}
	if !CreationInFlight(cr, 2*time.Minute, 0) {
		t.Fatal("want in flight")
	}
	cr.UpdatedOn = time.Now().Add(-10 * time.Minute)
	if CreationInFlight(cr, 2*time.Minute, 0) {
		t.Fatal("want not in flight")
	}
}
