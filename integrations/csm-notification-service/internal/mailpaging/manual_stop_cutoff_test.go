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

package mailpaging

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func redisStoreForTest(t *testing.T) (*RedisStore, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	return NewRedisStore(redis.NewClient(&redis.Options{Addr: mr.Addr()})), mr
}

// The stop mark keeps the cutoff to the nanosecond: a stop at .0005 s must not
// come back as a whole second, or a ladder started at .9 s would be dropped.
func TestRedisStore_StopMarkKeepsNanoseconds(t *testing.T) {
	s, _ := redisStoreForTest(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 10, 0, 0, 500_000, time.UTC)
	if err := s.MarkRuleStopped(ctx, "sre", at); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.RuleStoppedAt(ctx, "sre"); !ok || err != nil || !got.Equal(at) {
		t.Fatalf("stop mark = %v %v %v; want %v", got, ok, err, at)
	}
}

// A retry of an older stop (the dead-letter topic, after a newer stop already
// succeeded) never moves the mark back: the newer cutoff is kept. A newer stop
// replaces an older mark.
func TestRedisStore_StopMarkKeepsTheNewerStop(t *testing.T) {
	s, _ := redisStoreForTest(t)
	ctx := context.Background()
	older := time.Date(2026, 12, 10, 10, 0, 0, 100, time.UTC)
	newer := older.Add(time.Minute)
	if err := s.MarkRuleStopped(ctx, "sre", newer); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRuleStopped(ctx, "SRE", older); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RuleStoppedAt(ctx, "sre"); !got.Equal(newer) {
		t.Fatalf("after an older retry the mark is %v; want the newer %v", got, newer)
	}
	newest := newer.Add(time.Nanosecond)
	if err := s.MarkRuleStopped(ctx, "sre", newest); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RuleStoppedAt(ctx, "sre"); !got.Equal(newest) {
		t.Fatalf("a newer stop left the mark at %v; want %v", got, newest)
	}
}

// Marks written by earlier builds still read and still compare: seconds cover
// their whole second, milliseconds are that millisecond. A newer stop replaces
// one, an older one does not.
func TestRedisStore_StopMarkOlderFormats(t *testing.T) {
	s, mr := redisStoreForTest(t)
	ctx := context.Background()
	sec := time.Unix(1765177200, 0)
	mr.Set(stoppedKeyPrefix+"secs", "1765177200")
	if got, ok, err := s.RuleStoppedAt(ctx, "secs"); !ok || err != nil || !got.Equal(sec.Add(time.Second-time.Nanosecond)) {
		t.Fatalf("seconds mark = %v %v %v; want the end of its second", got, ok, err)
	}
	if err := s.MarkRuleStopped(ctx, "secs", sec.Add(500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RuleStoppedAt(ctx, "secs"); !got.Equal(sec.Add(time.Second - time.Nanosecond)) {
		t.Fatalf("an older stop replaced a seconds mark: %v", got)
	}
	if err := s.MarkRuleStopped(ctx, "secs", sec.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RuleStoppedAt(ctx, "secs"); !got.Equal(sec.Add(2 * time.Second)) {
		t.Fatalf("a newer stop did not replace a seconds mark: %v", got)
	}

	ms := sec.Add(250 * time.Millisecond)
	mr.Set(stoppedKeyPrefix+"millis", "1765177200250")
	if got, ok, err := s.RuleStoppedAt(ctx, "millis"); !ok || err != nil || !got.Equal(ms) {
		t.Fatalf("milliseconds mark = %v %v %v; want %v", got, ok, err, ms)
	}
	if err := s.MarkRuleStopped(ctx, "millis", ms.Add(time.Microsecond)); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RuleStoppedAt(ctx, "millis"); !got.Equal(ms.Add(time.Microsecond)) {
		t.Fatalf("a newer stop did not replace a milliseconds mark: %v", got)
	}
}

// The ladder's start keeps nanoseconds too, and a start stored in
// milliseconds by an earlier build still reads.
func TestRedisStore_StartKeepsNanoseconds(t *testing.T) {
	s, mr := redisStoreForTest(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 10, 0, 0, 900_000_123, time.UTC)
	if got, err := s.FirstStart(ctx, "m1/sre", at); err != nil || !got.Equal(at) {
		t.Fatalf("FirstStart = %v %v; want %v", got, err, at)
	}
	mr.Set(firstStartPrefix+"m2/sre", "1765177200250")
	if got, ok, err := s.StartOf(ctx, "m2/sre"); !ok || err != nil || !got.Equal(time.UnixMilli(1765177200250)) {
		t.Fatalf("milliseconds start = %v %v %v", got, ok, err)
	}
}

// The reported case: a stop at 10:00:00.0005 and a ladder that started at
// 10:00:00.900 in the same second. The ladder is newer than the stop and keeps
// ringing, both in the stop's own scan and when its next level comes due.
func TestManualStop_LadderStartedLaterInTheStopsSecondKeepsRinging(t *testing.T) {
	s, _ := redisStoreForTest(t)
	ctx := context.Background()
	sec := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	now := sec.Add(900 * time.Millisecond)
	cfg, err := Parse([]byte(goodConfig))
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(cfg, s, &fakeLookup{numbers: testNumbers}, &fakeCaller{fail: map[string]bool{}}, true)
	e.now = func() time.Time { return now }
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	removed, err := e.StopRule(ctx, "sre", sec.Add(500*time.Microsecond))
	if err != nil || removed != 0 {
		t.Fatalf("StopRule = %d, %v; want the newer ladder left alone", removed, err)
	}
	pending, _ := s.Pending(ctx)
	if len(pending) != 1 {
		t.Fatalf("pending = %v; want the ladder's R1", pending)
	}
	var st step
	if err := json.Unmarshal([]byte(pending[0]), &st); err != nil {
		t.Fatal(err)
	}
	if e.stoppedByHand(ctx, st) {
		t.Fatal("a ladder started after the stop was dropped when due")
	}
}
