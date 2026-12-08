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

package repository_test

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// ensureExampleCorpGroup makes sure the "group" row seededGroupID exists.
//
// The change request tests use seededGroupID as a ready-made assignment group.
// The local compose seed script inserts it, but a database that only had the
// migrations applied (CI) does not have it, and the code under test refuses an
// assignment group that is not a "group" row. The row is created when absent
// and removed on cleanup only if this call created it, so a seeded database is
// left exactly as it was found.
func ensureExampleCorpGroup(t *testing.T, scoped *repository.Scoped) {
	t.Helper()
	sys := repository.WithSystemIdentity(context.Background())
	tag, err := scoped.Exec(sys,
		`INSERT INTO "group" (id, created_on, updated_on, created_by, updated_by, name, is_active)
		 VALUES ($1, now(), now(), 'cr-test', 'cr-test', 'Example Corp ABT', true)
		 ON CONFLICT (id) DO NOTHING`, seededGroupID)
	if err != nil {
		t.Fatalf("seed group %s: %v", seededGroupID, err)
	}
	if tag.RowsAffected() == 1 {
		t.Cleanup(func() {
			_, _ = scoped.Exec(sys, `DELETE FROM "group" WHERE id = $1`, seededGroupID)
		})
	}
}
