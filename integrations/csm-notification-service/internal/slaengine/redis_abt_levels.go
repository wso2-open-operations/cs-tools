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

package slaengine

import (
	"context"
	"strconv"
	"time"
)

// abtLevelClaimKeyPrefix namespaces one key per (caseID, clockType, custom
// level, startedAt): ABTLevelChecker's claim that it has handled that level
// for that clock incarnation (posted it, or passed it too late to post). As
// with tierClaimKeyPrefix, startedAt keeps an old incarnation's claim from
// suppressing a new one's. Separate from the tier claims; expires with clockTTL.
const abtLevelClaimKeyPrefix = "sla:abt-level-claimed:"

func abtLevelClaimKey(caseID, clockType string, level int, startedAt time.Time) string {
	return abtLevelClaimKeyPrefix + caseID + "|" + clockType + "|" + strconv.Itoa(level) + "|" +
		strconv.FormatInt(startedAt.UnixNano(), 10)
}

// ClaimABTLevel claims a custom level of a clock incarnation with SETNX, so
// it is handled once across restarts and replicas; claimed is false when it
// was already claimed.
func (s *Store) ClaimABTLevel(
	ctx context.Context, caseID, clockType string, level int, startedAt time.Time,
) (claimed bool, err error) {
	return s.rdb.SetNX(ctx, abtLevelClaimKey(caseID, clockType, level, startedAt), 1, clockTTL).Result()
}

// ReleaseABTLevel gives a claimed level back, for a card no space got, so a
// later run can claim it again.
func (s *Store) ReleaseABTLevel(ctx context.Context, caseID, clockType string, level int, startedAt time.Time) error {
	return s.rdb.Del(ctx, abtLevelClaimKey(caseID, clockType, level, startedAt)).Err()
}

// abtLevelNotesKey is one HASH of ABTLevelChecker's notes, one field per
// clock incarnation (abtLevelNote): when to look the clock up next, and for
// which levels. Kept in Redis so a restart, or another replica, does not
// start again from nothing. It expires with clockTTL after the last write;
// the checker drops the fields of clocks that are gone.
const abtLevelNotesKey = "sla:abt-level-notes"

// ABTLevelNotes returns every note, by clock incarnation.
func (s *Store) ABTLevelNotes(ctx context.Context) (map[string]string, error) {
	return s.rdb.HGetAll(ctx, abtLevelNotesKey).Result()
}

// SetABTLevelNote writes one clock incarnation's note.
func (s *Store) SetABTLevelNote(ctx context.Context, inc, note string) error {
	pipe := s.rdb.TxPipeline()
	pipe.HSet(ctx, abtLevelNotesKey, inc, note)
	pipe.Expire(ctx, abtLevelNotesKey, clockTTL)
	_, err := pipe.Exec(ctx)
	return err
}

// DropABTLevelNotes removes the notes of incs; with none, every note.
func (s *Store) DropABTLevelNotes(ctx context.Context, incs []string) error {
	if len(incs) == 0 {
		return s.rdb.Del(ctx, abtLevelNotesKey).Err()
	}
	return s.rdb.HDel(ctx, abtLevelNotesKey, incs...).Err()
}

// WakeScores returns the wake time (epoch seconds) of each member of the SLA
// engine's wake index that has one; read only.
func (s *Store) WakeScores(ctx context.Context, members []string) (map[string]float64, error) {
	out := map[string]float64{}
	if len(members) == 0 {
		return out, nil
	}
	scores, err := s.rdb.ZMScore(ctx, wakeKey, members...).Result()
	if err != nil {
		return nil, err
	}
	// go-redis reports a missing member as 0.
	for i, sc := range scores {
		if sc > 0 {
			out[members[i]] = sc
		}
	}
	return out, nil
}
