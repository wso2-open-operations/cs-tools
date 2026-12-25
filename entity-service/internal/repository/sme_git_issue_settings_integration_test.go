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

// The SME call settings' stale-save check against a live PostgreSQL: a save
// that carries the updated_on it was read at is written only while the row
// still has it. Skipped unless ENTITY_TEST_DATABASE_URL is set. The settings
// row is put back as it was afterwards.

package repository

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestSMEGitIssueSettings_StaleSaveRefused(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := WithCallerIdentity(context.Background(), SearchScope{Unrestricted: true, ViewerEmail: "fixture@example.com"})
	var had bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sme_git_issue_setting WHERE id = 1)`).Scan(&had); err != nil {
		t.Fatalf("read settings row: %v", err)
	}
	// Kept to put the row back exactly, updated_on included.
	var saved []any
	if had {
		rows, err := pool.Query(ctx, `SELECT enabled, channel, initial_wait_minutes, interval_minutes, rounds, updated_by, updated_on, priorities FROM sme_git_issue_setting WHERE id = 1`)
		if err != nil {
			t.Fatalf("save settings: %v", err)
		}
		for rows.Next() {
			if saved, err = rows.Values(); err != nil {
				t.Fatalf("save settings: %v", err)
			}
		}
		rows.Close()
	}
	t.Cleanup(func() {
		if !had {
			mustExec(t, pool, `DELETE FROM sme_git_issue_setting WHERE id = 1`)
			return
		}
		mustExec(t, pool, `UPDATE sme_git_issue_setting SET enabled = $1, channel = $2, initial_wait_minutes = $3,
			interval_minutes = $4, rounds = $5, updated_by = $6, updated_on = $7, priorities = $8 WHERE id = 1`, saved...)
	})

	repo := NewSMEGitIssueAlertRepository(pool)
	in := domain.SMEGitIssueSettings{Enabled: false, Channel: "log", InitialWaitMinutes: 11, IntervalMinutes: 12, Rounds: 2}

	// Scenario (priorities, migration 0323): a save that sends them stores
	// them; one that leaves them out (nil) keeps what is stored; the column
	// itself refuses a list without P0 or with anything but P0 to P3.
	in.Priorities = []string{"P0", "P2"}
	withP2, _, err := repo.UpdateSettings(ctx, "fixture@example.com", in, nil)
	if err != nil || !reflect.DeepEqual(withP2.Priorities, []string{"P0", "P2"}) {
		t.Fatalf("save with priorities = %+v, %v", withP2.Priorities, err)
	}
	in.Priorities = nil
	kept, _, err := repo.UpdateSettings(ctx, "fixture@example.com", in, nil)
	if err != nil || !reflect.DeepEqual(kept.Priorities, []string{"P0", "P2"}) {
		t.Fatalf("save without priorities = %+v, %v; want the stored P0, P2 kept", kept.Priorities, err)
	}
	for _, bad := range [][]string{{"P2"}, {"P0", "P4"}} {
		in.Priorities = bad
		if _, _, err := repo.UpdateSettings(ctx, "fixture@example.com", in, nil); err == nil {
			t.Fatalf("priorities %v were stored; the column must refuse them", bad)
		}
	}
	in.Priorities = nil

	// Scenario: a save with no expected time always writes (the first save).
	first, stale, err := repo.UpdateSettings(ctx, "fixture@example.com", in, nil)
	if err != nil || stale || first.InitialWaitMinutes != 11 {
		t.Fatalf("unconditional save = %+v, stale %v, %v", first, stale, err)
	}
	// Scenario: the time read back is the one stored, to the microsecond, so a
	// save based on it is written.
	at, err := time.Parse(time.RFC3339Nano, first.UpdatedOn)
	if err != nil {
		t.Fatalf("updatedOn %q: %v", first.UpdatedOn, err)
	}
	in.Rounds = 4
	second, stale, err := repo.UpdateSettings(ctx, "fixture@example.com", in, &at)
	if err != nil || stale || second.Rounds != 4 || second.UpdatedOn == first.UpdatedOn {
		t.Fatalf("current save = %+v, stale %v, %v", second, stale, err)
	}
	// Scenario: a save based on the older time is refused, nothing written,
	// and the stored row is returned to say who changed it.
	in.Rounds = 5
	third, stale, err := repo.UpdateSettings(ctx, "someone-else@example.com", in, &at)
	if err != nil || !stale || third.Rounds != 4 || third.UpdatedBy != "fixture@example.com" {
		t.Fatalf("stale save = %+v, stale %v, %v", third, stale, err)
	}
}
