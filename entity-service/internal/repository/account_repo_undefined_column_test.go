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
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Only Postgres' "column does not exist" lets an account read go on without the
// AI tool setting; every other failure must stay an error.
func TestIsUndefinedColumn(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"undefined column", &pgconn.PgError{Code: "42703"}, true},
		{"undefined column, wrapped", fmt.Errorf("read: %w", &pgconn.PgError{Code: "42703"}), true},
		{"another database error", &pgconn.PgError{Code: "57014"}, false},
		{"a plain error", errors.New("connection reset"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		if got := isUndefinedColumn(tc.err); got != tc.want {
			t.Errorf("%s: isUndefinedColumn = %v, want %v", tc.name, got, tc.want)
		}
	}
}
