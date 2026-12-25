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
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// An attempt that gave up just before the time is over is not followed by one after it: the pause in between counts.
func TestRetryBusyRows_NoAttemptStartsAfterTheWait(t *testing.T) {
	for _, took := range []time.Duration{300 * time.Millisecond, smartRecordLockWait - time.Millisecond, smartRecordLockWait} {
		t.Run(took.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				busy := &pgconn.PgError{Code: "55P03"}
				began, attempts := time.Now(), 0
				err := retryBusyRows(t.Context(), func() error {
					if at := time.Since(began); at >= smartRecordLockWait {
						t.Errorf("attempt %d started after %v, want none from %v on", attempts+1, at, smartRecordLockWait)
					}
					attempts++
					time.Sleep(took)
					return fmt.Errorf("lock incident: %w", busy)
				})
				if !errors.Is(err, busy) {
					t.Errorf("got %v, want the last lock timeout", err)
				}
				if want := int((smartRecordLockWait-1)/(took+smartRecordLockPause)) + 1; attempts != want {
					t.Errorf("%d attempts, want %d", attempts, want)
				}
			})
		})
	}
}

// Only a lock timeout is tried again: success and any other error end it at once.
func TestRetryBusyRows_OnlyALockTimeoutIsTriedAgain(t *testing.T) {
	for name, last := range map[string]error{"success": nil, "another error": &pgconn.PgError{Code: "40P01"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				err := retryBusyRows(t.Context(), func() error {
					if attempts++; attempts == 1 {
						return &pgconn.PgError{Code: "55P03"}
					}
					return last
				})
				if !errors.Is(err, last) || attempts != 2 {
					t.Errorf("got %v after %d attempts, want %v after 2", err, attempts, last)
				}
			})
		})
	}
}

// A cancelled caller (the service stops) ends the pause: no new attempt starts.
func TestRetryBusyRows_ACancelledCallerStopsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), smartRecordLockPause/2)
		defer cancel()
		busy, attempts, began := &pgconn.PgError{Code: "55P03"}, 0, time.Now()
		err := retryBusyRows(ctx, func() error { attempts++; return busy })
		if !errors.Is(err, busy) || attempts != 1 || time.Since(began) != smartRecordLockPause/2 {
			t.Errorf("got %v after %d attempts and %v, want the lock timeout after 1 and %v", err, attempts,
				time.Since(began), smartRecordLockPause/2)
		}
	})
}
