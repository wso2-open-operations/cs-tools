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

package service

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

// The stored arr_today is the USD-converted value (arrTodayInUsd), and a
// Salesforce null clears it.
func TestMapSalesEntityCustomer_ArrTodayInUsd(t *testing.T) {
	usd := 490787.04
	got := mapSalesEntityCustomer(context.Background(), salesentity.Customer{ID: "001xx", ArrTodayInUsd: &usd})
	if got.ArrToday == nil || *got.ArrToday != usd {
		t.Fatalf("ArrToday = %v, want %v", got.ArrToday, usd)
	}
	got = mapSalesEntityCustomer(context.Background(), salesentity.Customer{ID: "001xx"})
	if got.ArrToday != nil {
		t.Fatalf("ArrToday = %v, want nil", *got.ArrToday)
	}
}
