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

// The SME closed watermark only moves forward: an assignment and a manual
// stop closing pages at once cannot move it back, whatever order they write
// in, and a value an earlier build wrote (RFC3339Nano, trailing zeros dropped)
// still compares correctly.
func TestStore_SMEClosedWatermarkOnlyMovesForward(t *testing.T) {
	mr := miniredis.RunT(t)
	s := NewStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 10, 0, 0, 500_000_000, time.UTC)

	if _, err := s.CloseSMEPages(ctx, testIncidentID, at); err != nil {
		t.Fatal(err)
	}
	if err := s.setClosedThrough(ctx, testIncidentID, at.Add(-time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SMEClosedThrough(ctx, testIncidentID); !got.Equal(at) {
		t.Fatalf("watermark = %v after an older write; want %v", got, at)
	}
	if err := s.setClosedThrough(ctx, testIncidentID, at.Add(time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SMEClosedThrough(ctx, testIncidentID); !got.Equal(at.Add(time.Nanosecond)) {
		t.Fatalf("watermark = %v; a later write must move it", got)
	}

	// An earlier build's value: ".5Z" must compare as .500000000.
	mr.Set(smeClosedPrefix+"old", at.Format(time.RFC3339Nano))
	if err := s.setClosedThrough(ctx, "old", at.Add(-100*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SMEClosedThrough(ctx, "old"); !got.Equal(at) {
		t.Fatalf("an older write replaced an earlier build's value: %v", got)
	}
	mr.Set(smeClosedPrefix+"whole", "2026-12-10T10:00:00Z")
	if err := s.setClosedThrough(ctx, "whole", at); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SMEClosedThrough(ctx, "whole"); !got.Equal(at) {
		t.Fatalf("a later write did not replace a whole-second value: %v", got)
	}
}
