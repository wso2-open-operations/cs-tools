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

// Migration 0312 (product_discussions): the two-clock product discussion SLA policies it seeds. Run against a real Postgres
// with the migration applied; skipped without ENTITY_TEST_DATABASE_URL. The test runs the
// file's SQL again inside a transaction that is rolled back.

package repository_test

import (
	"os"
	"reflect"
	"testing"
)

func TestProductDiscussionTwoClockPoliciesMigration(t *testing.T) {
	ctx, tx := pdTx(t)
	sqlBytes, err := os.ReadFile("../../migrations/0312_product_discussions.sql")
	if err != nil {
		t.Fatal(err)
	}
	const dump = `
		SELECT name || '|' || is_active || '|' || target || '|' || duration || '|' || COALESCE(schedule, '') || '|' || retroactive || '|' ||
		       when_to_cancel || '|' || when_to_resume || '|' || COALESCE(start_condition, '') || '|' || COALESCE(stop_condition, '') || '|' ||
		       COALESCE(pause_condition, '') || '|' || source || '|' || created_by || '|' || updated_by
		  FROM sla_policy WHERE applies_to = 'PRODUCT_DISCUSSION' ORDER BY name`
	rows := func() []string {
		rs, err := tx.Query(ctx, dump)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		var out []string
		for rs.Next() {
			var s string
			if err := rs.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	before := rows()
	pdExec(t, ctx, tx, string(sqlBytes)) // a second (or third) application
	pdExec(t, ctx, tx, string(sqlBytes))
	after := rows()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("running 0312 again changed the policies:\n before %v\n after  %v", before, after)
	}

	const (
		start    = "^stateNOT INRESOLVED,CLOSED"
		ackStart = start + "^acknowledgedISEMPTY"
		ackStop  = "acknowledgedISNOTEMPTY^ORstateINRESOLVED,CLOSED"
		resStop  = "stateINRESOLVED,CLOSED"
	)
	row := func(name, target, dur, sched, startCond, stop string) string {
		return name + "|true|" + target + "|" + dur + "|" + sched + "|true|NEVER|PAUSE_CONDITIONS_ARE_NOT_MET|" + startCond + "|" + stop + "|waits_on=CS|CSM|migration-0312|migration-0312"
	}
	want := map[string]string{
		"Product Discussion P0 Response":        row("Product Discussion P0 Response", "RESPONSE", "01:00:00", "CS 24x7", "priority=P0"+ackStart, ackStop),
		"Product Discussion P1 Acknowledgement": row("Product Discussion P1 Acknowledgement", "RESPONSE", "08:00:00", "CS 24x7", "priority=P1"+ackStart, ackStop),
		"Product Discussion P2 Acknowledgement": row("Product Discussion P2 Acknowledgement", "RESPONSE", "12:00:00", "CS 12x5 IST", "priority=P2"+ackStart, ackStop),
		"Product Discussion P3 Acknowledgement": row("Product Discussion P3 Acknowledgement", "RESPONSE", "12:00:00", "CS 12x5 IST", "priority=P3"+ackStart, ackStop),
		"Product Discussion P1 Resolution":      row("Product Discussion P1 Resolution", "RESOLUTION", "24:00:00", "CS 24x7", "priority=P1"+start, resStop),
		"Product Discussion P2 Resolution":      row("Product Discussion P2 Resolution", "RESOLUTION", "24:00:00", "CS 12x5 IST", "priority=P2"+start, resStop),
		"Product Discussion P3 Resolution":      row("Product Discussion P3 Resolution", "RESOLUTION", "60:00:00", "CS 12x5 IST", "priority=P3"+start, resStop),
	}
	got := map[string]string{}
	for _, r := range after {
		for n := range want {
			if len(r) > len(n) && r[:len(n)+1] == n+"|" {
				got[n] = r
			}
		}
	}
	for n, w := range want {
		if got[n] != w {
			t.Errorf("%s:\n got  %s\n want %s", n, got[n], w)
		}
	}
	if n := pdScalar[int](t, ctx, tx, `SELECT count(*) FROM sla_policy WHERE applies_to = 'PRODUCT_DISCUSSION' AND is_active AND created_by = 'migration-0312'`); n != 7 {
		t.Errorf("active new policies = %d, want 7", n)
	}
	if n := pdScalar[int](t, ctx, tx, `SELECT count(*) FROM sla_policy WHERE applies_to = 'PRODUCT_DISCUSSION' AND is_active`); n != 7 {
		t.Errorf("active product discussion policies = %d, want exactly the 7 seeded ones", n)
	}
}
