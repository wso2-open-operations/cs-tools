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

package paging

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// The acknowledgement record runs its real Redis calls against miniredis: the
// first acknowledgement is kept, each ladder keeps its own, and it outlives
// the chain's state by its own expiry.
func TestStore_CaseAcknowledgedRecord(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	cre, sre := NewStore(rdb), NewStore(rdb).ForLadder(LadderSRE)

	if got, err := cre.CaseAcknowledgedAt(ctx, "case-1"); err != nil || !got.IsZero() {
		t.Fatalf("before = %v, %v; want none", got, err)
	}
	first, later := testClock, testClock.Add(time.Hour)
	for _, at := range []time.Time{first, later} {
		if err := cre.SetCaseAcknowledged(ctx, "case-1", at); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := cre.CaseAcknowledgedAt(ctx, "case-1"); err != nil || !got.Equal(first) {
		t.Fatalf("record = %v, %v; want the first acknowledgement %v", got, err, first)
	}
	if got, _ := sre.CaseAcknowledgedAt(ctx, "case-1"); !got.IsZero() {
		t.Fatalf("SRE record = %v; want none: each ladder keeps its own", got)
	}
	if ttl := mr.TTL("incident:escalation:case:acknowledged:case-1"); ttl != caseAcknowledgedTTL {
		t.Fatalf("expiry = %v, want %v", ttl, caseAcknowledgedTTL)
	}
	if caseAcknowledgedTTL <= stateTTL {
		t.Fatal("the record must outlive the chain's state")
	}
}
