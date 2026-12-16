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
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A new problem gets ServiceNow's defaults -- impact Low, urgency Low,
// priority Planning (discovery script 63) -- on both create paths, and
// migration 0194 gives them to problems created before. Run with
// ENTITY_TEST_DATABASE_URL; every row it makes is deleted afterwards.
const (
	ppSNProblemID = "47777777-0000-0000-0000-0000000000d1"
	ppOldID       = "47777777-0000-0000-0000-0000000000d2"
	ppSyncedID    = "47777777-0000-0000-0000-0000000000d3"
	ppHighID      = "47777777-0000-0000-0000-0000000000d4"
)

func ppRow(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id string) [3]string {
	t.Helper()
	var r [3]string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(priority::text,''), COALESCE(impact::text,''), COALESCE(urgency::text,'')
		FROM problem WHERE id = $1`, id).Scan(&r[0], &r[1], &r[2]); err != nil {
		t.Fatalf("read problem %s: %v", id, err)
	}
	return r
}

