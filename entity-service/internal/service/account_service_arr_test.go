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

package service

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type arrAccountRepo struct {
	repository.AccountRepository
	row repository.AccountRow
}

func (r arrAccountRepo) GetAccountByID(context.Context, string) (repository.AccountRow, error) {
	return r.row, nil
}

// TestGetAccountByID_ArrIsInternalOnly pins that the account's ARR is returned
// to internal staff on an internal portal and to nobody else: not a customer,
// not staff acting through the customer portal's backend, not a machine-to-machine client, not a caller whose
// identity cannot be resolved (no access service).
func TestGetAccountByID_ArrIsInternalOnly(t *testing.T) {
	arr := 125000.5
	repo := arrAccountRepo{row: repository.AccountRow{ID: healthDetailAccountID, Name: "Acme", ArrToday: &arr}}

	cases := []struct {
		name   string
		access AccessService
		want   bool
	}{
		{"internal portal", stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true}}, true},
		{"machine-to-machine client", stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true}}, false},
		{"customer", stubAccessServiceWithScope{scope: AccessScope{}}, false},
		{"internal staff via customer portal", stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true}}, false},
		{"no access service", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewAccountService(repo, tc.access).GetAccountByID(context.Background(), healthDetailAccountID)
			if err != nil {
				t.Fatalf("GetAccountByID: %v", err)
			}
			if tc.want && (got.ArrToday == nil || *got.ArrToday != "125000.5") {
				t.Fatalf("ArrToday = %v, want 125000.5", got.ArrToday)
			}
			if !tc.want && got.ArrToday != nil {
				t.Fatalf("ArrToday = %v, want nil", *got.ArrToday)
			}
		})
	}
}
