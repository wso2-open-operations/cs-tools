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
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// wakeKey is the one sorted set the ladder runs from: member = a
	// self-contained step (see step), score = when it is due.
	wakeKey = "mailpage:wake"
	// startedKeyPrefix marks an alert whose ladder was scheduled, so a
	// redelivered event does not start a second one.
	startedKeyPrefix = "mailpage:started:"
	// startedTTL outlives any realistic redelivery window.
	startedTTL = 7 * 24 * time.Hour
	// firstStartPrefix holds each alert's ladder start (Unix nanoseconds;
	// milliseconds when an earlier build wrote it):
	// its receive time, else when it was first handled. A manual stop
	// compares it; it is kept out of the step so the step's member string
	// is the same in every build.
	firstStartPrefix = "mailpage:start:"
	// stoppedKeyPrefix marks a rule whose ladders were stopped by hand
	// (paging.stop_requested); the value is the stop's cutoff in Unix
	// nanoseconds, only ever moved forward (markStoppedScript; seconds or
	// milliseconds when an earlier build wrote it). A step of a ladder
	// started at or before it is dropped when it comes due.
	stoppedKeyPrefix = "mailpage:stopped:"
	// stoppedTTL outlives a next level that a level in flight at the stop
	// schedules after it (up to maxLevelWait later, then leased for
	// leaseTTL), with room to spare; the pending steps are removed at once.
	stoppedTTL = 2 * time.Hour
)

// Store is the Redis state behind the ladder. Every call touches exactly one
// key: a sharded Redis rejects a call across slots (CROSSSLOT).
type Store interface {
	// Started reports whether the alert's ladder was already scheduled.
	Started(ctx context.Context, alertID string) (bool, error)
	// MarkStarted records that it was.
	MarkStarted(ctx context.Context, alertID string) error
	// Schedule adds a step unless the identical step is already pending.
	Schedule(ctx context.Context, member string, at time.Time) error
	// Due returns up to limit steps due at or before now, including a leased
	// step whose lease has run out.
	Due(ctx context.Context, now time.Time, limit int64) ([]string, error)
	// Lease takes a due step for ttl and reports whether this caller took it:
	// the step stays stored, but is not due again until the lease runs out, so
	// only one replica works on it at a time and a worker that dies mid-step
	// leaves it to be picked up again.
	Lease(ctx context.Context, member string, now time.Time, ttl time.Duration) (bool, error)
	// Ack removes a step once its work is done.
	Ack(ctx context.Context, member string) error
	// Pending lists every stored step, due or not.
	Pending(ctx context.Context) ([]string, error)
	// FirstStart fixes the start of alertID's ladder at at, once: a later
	// call returns the start the first one fixed.
	FirstStart(ctx context.Context, alertID string, at time.Time) (time.Time, error)
	// StartOf is the start FirstStart fixed for alertID, if one is recorded.
	StartOf(ctx context.Context, alertID string) (time.Time, bool, error)
	// MarkRuleStopped records a manual stop of rule's ladders at at.
	MarkRuleStopped(ctx context.Context, rule string, at time.Time) error
	// RuleStoppedAt is the last manual stop of rule, if one is recorded.
	RuleStoppedAt(ctx context.Context, rule string) (time.Time, bool, error)
}

// RedisStore is Store over Redis.
type RedisStore struct{ rdb *redis.Client }

// NewRedisStore wraps rdb.
func NewRedisStore(rdb *redis.Client) *RedisStore { return &RedisStore{rdb: rdb} }

// Started implements Store.
func (s *RedisStore) Started(ctx context.Context, alertID string) (bool, error) {
	n, err := s.rdb.Exists(ctx, startedKeyPrefix+alertID).Result()
	return n > 0, err
}

// MarkStarted implements Store.
func (s *RedisStore) MarkStarted(ctx context.Context, alertID string) error {
	return s.rdb.Set(ctx, startedKeyPrefix+alertID, "1", startedTTL).Err()
}

// Schedule implements Store.
func (s *RedisStore) Schedule(ctx context.Context, member string, at time.Time) error {
	return s.rdb.ZAddNX(ctx, wakeKey, redis.Z{Score: float64(at.Unix()), Member: member}).Err()
}

// Due implements Store.
func (s *RedisStore) Due(ctx context.Context, now time.Time, limit int64) ([]string, error) {
	return s.rdb.ZRangeByScore(ctx, wakeKey, &redis.ZRangeBy{
		Min: "-inf", Max: fmt.Sprint(now.Unix()), Count: limit,
	}).Result()
}

// leaseScript moves a due step's score to the lease expiry. It reads and
// writes only the wake set, so it is one atomic single-key operation: of two
// callers racing for the same step, the second sees a score in the future.
var leaseScript = redis.NewScript(`
local score = redis.call('ZSCORE', KEYS[1], ARGV[1])
if not score or tonumber(score) > tonumber(ARGV[2]) then
	return 0
end
redis.call('ZADD', KEYS[1], 'XX', ARGV[3], ARGV[1])
return 1
`)

// Lease implements Store.
func (s *RedisStore) Lease(ctx context.Context, member string, now time.Time, ttl time.Duration) (bool, error) {
	n, err := leaseScript.Run(ctx, s.rdb, []string{wakeKey}, member, now.Unix(), now.Add(ttl).Unix()).Int()
	return n == 1, err
}

// Ack implements Store.
func (s *RedisStore) Ack(ctx context.Context, member string) error {
	return s.rdb.ZRem(ctx, wakeKey, member).Err()
}

// Pending implements Store.
func (s *RedisStore) Pending(ctx context.Context) ([]string, error) {
	return s.rdb.ZRange(ctx, wakeKey, 0, -1).Result()
}

// markStoppedScript writes a rule's stop mark only when it is newer than the
// one stored, so a retried older stop (the dead-letter topic, after a newer
// one succeeded) never moves the cutoff back. One key. Times are compared as
// 19-digit nanosecond strings: Lua numbers are doubles and would round them.
// A mark from an earlier build is widened first: 10 digits are seconds (the
// end of that second), 13 are milliseconds.
var markStoppedScript = redis.NewScript(`
local cur = redis.call('GET', KEYS[1])
if cur then
  if #cur == 10 then cur = cur .. '999999999'
  elseif #cur == 13 then cur = cur .. '000000' end
  if #cur == #ARGV[1] and cur >= ARGV[1] then return 0 end
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`)

// MarkRuleStopped implements Store: the cutoff in Unix nanoseconds, kept only
// if it is newer than the stored one.
func (s *RedisStore) MarkRuleStopped(ctx context.Context, rule string, at time.Time) error {
	return markStoppedScript.Run(ctx, s.rdb, []string{stoppedKeyPrefix + strings.ToLower(rule)},
		fmt.Sprintf("%019d", at.UnixNano()), stoppedTTL.Milliseconds()).Err()
}

// RuleStoppedAt implements Store.
func (s *RedisStore) RuleStoppedAt(ctx context.Context, rule string) (time.Time, bool, error) {
	n, err := s.rdb.Get(ctx, stoppedKeyPrefix+strings.ToLower(rule)).Int64()
	if errors.Is(err, redis.Nil) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	if n < 1e11 { // seconds, from an earlier build: the stop covered its second
		return time.Unix(n, 0).Add(time.Second - time.Nanosecond), true, nil
	}
	return storedTime(n), true, nil
}

// storedTime decodes a Unix time in nanoseconds, or in milliseconds from an
// earlier build (stop marks and starts written before nanoseconds).
func storedTime(n int64) time.Time {
	if n < 1e14 {
		return time.UnixMilli(n)
	}
	return time.Unix(0, n)
}

// FirstStart implements Store: SET NX, then the stored value. One key.
func (s *RedisStore) FirstStart(ctx context.Context, alertID string, at time.Time) (time.Time, error) {
	key := firstStartPrefix + alertID
	if err := s.rdb.SetNX(ctx, key, at.UnixNano(), startedTTL).Err(); err != nil {
		return time.Time{}, err
	}
	n, err := s.rdb.Get(ctx, key).Int64()
	if err != nil {
		return time.Time{}, err
	}
	return storedTime(n), nil
}

// StartOf implements Store. One key.
func (s *RedisStore) StartOf(ctx context.Context, alertID string) (time.Time, bool, error) {
	n, err := s.rdb.Get(ctx, firstStartPrefix+alertID).Int64()
	if errors.Is(err, redis.Nil) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return storedTime(n), true, nil
}
