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
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// accountArrTodayByIDQuery reads the current ARR synced onto one account.
const accountArrTodayByIDQuery = `SELECT arr_today::float8 FROM account WHERE id = $1::uuid`

// readAccountArrTodayByID returns the account's ARR today, nil when it has not been synced.
func readAccountArrTodayByID(ctx context.Context, q querier, accountID string) (*float64, error) {
	var arr *float64
	err := q.QueryRow(ctx, accountArrTodayByIDQuery, accountID).Scan(&arr)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read account arr by id: %w", err)
	}
	return arr, nil
}
