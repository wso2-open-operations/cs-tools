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


package service

import (
	"context"
	"testing"
	"time"
)

// TestFollowUps_PanicIsContainedAndLaterOnesStillRun: a follow-up that panics must not crash
// the process, must give its slot back, and must not stop later follow-ups or the drain.
func TestFollowUps_PanicIsContainedAndLaterOnesStillRun(t *testing.T) {
	f := newFollowUps()
	ctx := context.Background()
	f.submit(ctx, "w1", func(context.Context) { panic("boom") })

	ran := make(chan struct{})
	// More submissions than slots: they only fit if the panicking one released its slot.
	for i := 0; i < webhookFollowUpSlots+1; i++ {
		last := i == webhookFollowUpSlots
		f.submit(ctx, "w2", func(context.Context) {
			if last {
				close(ran)
			}
		})
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := f.drain(dctx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	select {
	case <-ran:
	default:
		t.Error("a follow-up submitted after the panic did not run")
	}
}

// TestFollowUps_DrainIsBounded: a follow-up that does not finish makes drain return the
// context's error instead of hanging shutdown.
func TestFollowUps_DrainIsBounded(t *testing.T) {
	f := newFollowUps()
	release := make(chan struct{})
	defer close(release)
	f.submit(context.Background(), "w", func(context.Context) { <-release })
	dctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := f.drain(dctx); err == nil {
		t.Error("drain returned nil with a follow-up still running")
	}
}
