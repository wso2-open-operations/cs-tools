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
	"encoding/json"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

// The stored arr_today is the USD-converted value (arrTodayInUsd): decoded from
// a Sales Entity body where the record-currency arrToday differs, so reading the
// wrong key would fail. A null arrTodayInUsd clears it, even with arrToday set.
func TestMapSalesEntityCustomer_ArrTodayInUsd(t *testing.T) {
	cases := []struct {
		name string
		body string
		want *float64
	}{
		{"usd differs from record currency", `{"id":"001xx","arrToday":436102.08,"arrTodayInUsd":490787.04}`, f64(490787.04)},
		{"null usd clears, raw value ignored", `{"id":"001xx","arrToday":436102.08,"arrTodayInUsd":null}`, nil},
		{"both absent", `{"id":"001xx"}`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cust salesentity.Customer
			if err := json.Unmarshal([]byte(tc.body), &cust); err != nil {
				t.Fatalf("decode: %v", err)
			}
			got := mapSalesEntityCustomer(context.Background(), cust).ArrToday
			switch {
			case tc.want == nil && got != nil:
				t.Fatalf("ArrToday = %v, want nil", *got)
			case tc.want != nil && (got == nil || *got != *tc.want):
				t.Fatalf("ArrToday = %v, want %v", got, *tc.want)
			}
		})
	}
}

func f64(v float64) *float64 { return &v }
