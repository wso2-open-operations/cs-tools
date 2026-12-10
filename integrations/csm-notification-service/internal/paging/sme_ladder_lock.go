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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// The SME ladder lock.
//
// A newer press for an SME team retires a stored ladder that a close covers
// (or that is cancelled) and stores its own under the same key
// (replaceAnsweredSMELadder). Its wake members are named by key and call
// index, so they are the old ladder's too. A stop of the old ladder already
// under way (a tick that found the close, a manual stop) saves, removes those
// members and deletes the key, seconds apart around its Chat card and note:
// interleaved with the replacement, it would take the new ladder's state and
// calls, leaving its page open with nobody called. The member names cannot
// change (a replica of the previous build reads them during a rollout), and a
// guard spanning the state key and the wake set would be a cross-slot call,
// which the sharded Redis refuses. So both sides take this lock, one key per
// ladder, and a stop works only on the ladder it read.
var (
	// smeLadderLockTTL outlasts a stop's Chat posts and note, each bounded
	// by its client's timeout, so a live holder never loses it; it lapses on
	// its own when a holder dies.
	smeLadderLockTTL  = 2 * time.Minute
	smeLadderLockPoll = 250 * time.Millisecond
	// smeLadderLockWait is how long an event (a press, a stop) waits for the
	// lock: past the TTL, so a dead holder's lock lapses within it and the
	// event is not lost to the consumer's short retries. A tick never waits.
	smeLadderLockWait = smeLadderLockTTL + smeLadderLockPoll
)

// errSMELadderBusy is a lock still held at the end of the wait.
var errSMELadderBusy = errors.New("escalation: the SME ladder is being changed by another worker")

// isSMELadderKey reports whether key is an SME ladder's (smeLadderKey).
func isSMELadderKey(key string) bool { return strings.Contains(key, ":sme:") }

// lockSMELadder takes key's lock, waiting up to wait, and returns its release.
// A Redis error or a lock still busy is an error, so the caller is retried:
// working unlocked would let the race back in.
func (e *Engine) lockSMELadder(ctx context.Context, key string, wait time.Duration) (func(), error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("escalation: SME ladder lock token: %w", err)
	}
	token := hex.EncodeToString(buf)
	deadline := time.Now().Add(wait)
	for {
		ok, err := e.store.LockLadder(ctx, key, token, smeLadderLockTTL)
		if err != nil {
			return nil, fmt.Errorf("escalation: lock the SME ladder %s: %w", key, err)
		}
		if ok {
			return func() {
				// Released even when ctx is cancelled: an unreleased lock
				// holds the next press back for the whole TTL.
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if err := e.store.UnlockLadder(rctx, key, token); err != nil {
					slog.WarnContext(ctx, "escalation: could not release the SME ladder lock; it lapses on its own",
						"ladderKey", key, "err", err)
				}
			}, nil
		}
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf("%w: %s", errSMELadderBusy, key)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(smeLadderLockPoll):
		}
	}
}

// stopSMELadder stops the SME ladder st under key's lock, waiting up to wait,
// and only while the stored ladder is still st's chain: one a newer press
// stored since, or one already gone, is left alone. The stop works on the
// stored copy, which carries every call recorded since st was read.
func (e *Engine) stopSMELadder(ctx context.Context, key string, st LadderState, reason cancelReason, wait time.Duration) error {
	unlock, err := e.lockSMELadder(ctx, key, wait)
	if err != nil {
		return err
	}
	defer unlock()
	cur, found, err := e.store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("escalation: reload the SME ladder %s: %w", key, err)
	}
	if !found || !sameChain(cur.Plan.Trigger, st.Plan.Trigger) {
		slog.InfoContext(ctx, "escalation: SME ladder already stopped or replaced; nothing to stop",
			"ladderKey", key, "found", found, "reason", loggedReason(reason))
		return nil
	}
	return e.stopLadderUnlocked(ctx, key, cur, reason)
}

// deleteFinishedLadder deletes a ladder whose calls have all settled. An SME
// ladder is deleted only while it is still the state just saved, so a newer
// press that replaced it while its summary was being written keeps its own.
func (e *Engine) deleteFinishedLadder(ctx context.Context, key string, st LadderState) error {
	if !isSMELadderKey(key) {
		return e.store.Delete(ctx, key)
	}
	deleted, err := e.store.DeleteIfUnchanged(ctx, key, st)
	if err != nil {
		return err
	}
	if !deleted {
		slog.InfoContext(ctx, "escalation: finished SME ladder was replaced or stopped meanwhile; left to its new owner",
			"ladderKey", key)
	}
	return nil
}
