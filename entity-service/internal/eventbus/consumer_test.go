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

package eventbus

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestRetryPolicy_WaitDoublesUpToTheCap(t *testing.T) {
	p := RetryPolicy{Attempts: 10, Delay: 30 * time.Second, MaxDelay: 15 * time.Minute}.normalized()
	want := []time.Duration{
		30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		15 * time.Minute, 15 * time.Minute, 15 * time.Minute, 15 * time.Minute,
	}
	for i, w := range want {
		if got := p.wait(i + 2); got != w {
			t.Errorf("wait before attempt %d = %s, want %s", i+2, got, w)
		}
	}
	// 30s+1m+2m+4m+8m = 15m30s, plus four capped waits of 15m.
	if got, want := p.TotalWait(), 15*time.Minute+30*time.Second+4*15*time.Minute; got != want {
		t.Errorf("TotalWait = %s, want %s", got, want)
	}
}

func TestRetryPolicy_FixedDelayWithoutACap(t *testing.T) {
	p := DefaultRetryPolicy
	for n := 2; n <= 3; n++ {
		if got := p.wait(n); got != 2*time.Second {
			t.Errorf("wait(%d) = %s, want 2s", n, got)
		}
	}
	if got := p.TotalWait(); got != 4*time.Second {
		t.Errorf("TotalWait = %s, want 4s", got)
	}
}

func TestRetryPolicy_NormalizedFillsZeroes(t *testing.T) {
	p := RetryPolicy{}.normalized()
	if p.Attempts != 3 || p.Delay != 2*time.Second || p.MaxDelay != 0 {
		t.Errorf("normalized zero policy = %+v", p)
	}
}

// TestProcessRecord_RetriesThenDeadLetters is the main-topic tier: every
// attempt fails, the record goes to OnExhausted, and the offset is
// committed. NoMoreRetries stays false throughout because a DLQ tier follows.
func TestProcessRecord_RetriesThenDeadLetters(t *testing.T) {
	policy := RetryPolicy{Attempts: 3, Delay: time.Millisecond}
	var finals, noMore, calls int
	handle := func(_ context.Context, r Record) error {
		calls++
		if r.IsFinalAttempt {
			finals++
		}
		if r.NoMoreRetries {
			noMore++
		}
		return errors.New("salesforce down")
	}
	deadLettered := 0
	onExhausted := func(_ context.Context, _ Record, handleErr error) error {
		deadLettered++
		if handleErr == nil || handleErr.Error() != "salesforce down" {
			t.Errorf("onExhausted got %v", handleErr)
		}
		return nil
	}
	if !processRecord(context.Background(), Record{Topic: "t"}, handle, onExhausted, policy) {
		t.Fatal("want commit after dead-lettering")
	}
	if calls != 3 || finals != 1 || noMore != 0 || deadLettered != 1 {
		t.Errorf("calls=%d finals=%d noMoreRetries=%d deadLettered=%d", calls, finals, noMore, deadLettered)
	}
}

// TestProcessRecord_DLQTierSignalsTheLastAttempt is the dead-letter tier
// (no OnExhausted): the final call carries NoMoreRetries so the handler can
// record the give-up, and the record is then committed (dropped).
func TestProcessRecord_DLQTierSignalsTheLastAttempt(t *testing.T) {
	policy := RetryPolicy{Attempts: 4, Delay: time.Millisecond, MaxDelay: 2 * time.Millisecond}
	var seen []bool
	handle := func(_ context.Context, r Record) error {
		seen = append(seen, r.NoMoreRetries)
		return errors.New("still down")
	}
	if !processRecord(context.Background(), Record{}, handle, nil, policy) {
		t.Fatal("want commit after exhausting the DLQ tier")
	}
	if len(seen) != 4 || seen[0] || seen[1] || seen[2] || !seen[3] {
		t.Errorf("NoMoreRetries per attempt = %v, want only the last true", seen)
	}
}

func TestProcessRecord_SucceedsOnARetry(t *testing.T) {
	policy := RetryPolicy{Attempts: 3, Delay: time.Millisecond}
	calls := 0
	handle := func(context.Context, Record) error {
		calls++
		if calls < 2 {
			return errors.New("blip")
		}
		return nil
	}
	exhausted := false
	if !processRecord(context.Background(), Record{}, handle, func(context.Context, Record, error) error { exhausted = true; return nil }, policy) {
		t.Fatal("want commit")
	}
	if calls != 2 || exhausted {
		t.Errorf("calls=%d exhausted=%v", calls, exhausted)
	}
}

// TestProcessRecord_DeadLetterFailureGivesTheHandlerALastCall covers the
// one path where content is lost: the dead-letter publish itself failed. The
// handler is called once more with NoMoreRetries so it can leave a record.
func TestProcessRecord_DeadLetterFailureGivesTheHandlerALastCall(t *testing.T) {
	policy := RetryPolicy{Attempts: 2, Delay: time.Millisecond}
	var lastCallNoMore bool
	calls := 0
	handle := func(_ context.Context, r Record) error {
		calls++
		lastCallNoMore = r.NoMoreRetries
		return errors.New("down")
	}
	onExhausted := func(context.Context, Record, error) error { return errors.New("dlq unreachable") }
	if !processRecord(context.Background(), Record{}, handle, onExhausted, policy) {
		t.Fatal("want commit: the record cannot be held")
	}
	if calls != 3 || !lastCallNoMore {
		t.Errorf("calls=%d lastCallNoMoreRetries=%v, want 3 and true", calls, lastCallNoMore)
	}
}

func TestProcessRecord_ShutdownMidWaitDoesNotCommit(t *testing.T) {
	policy := RetryPolicy{Attempts: 3, Delay: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	handle := func(context.Context, Record) error {
		cancel()
		return errors.New("down")
	}
	if processRecord(ctx, Record{}, handle, nil, policy) {
		t.Fatal("a record interrupted by shutdown must not be committed")
	}
}

// consumerWithTopic is a consumer whose topic check answers from ready, one answer per call (the last one repeats).
func consumerWithTopic(ready ...bool) (*Consumer, *int) {
	calls := 0
	c := NewConsumer(Config{Broker: "broker:9093", Topic: "alerts"}, "group", RetryPolicy{})
	c.topicWait = time.Millisecond
	c.topicReady = func(context.Context) (bool, error) {
		i := min(calls, len(ready)-1)
		calls++
		if !ready[i] {
			return false, errors.New("[3] Unknown Topic Or Partition")
		}
		return true, nil
	}
	return c, &calls
}

// A group that joins before its topic exists is assigned nothing and never rebalances, so it must not join until the
// topic has partitions.
func TestWaitForTopic_JoinsOnlyOnceTheTopicExists(t *testing.T) {
	c, calls := consumerWithTopic(false, false, true)
	if !c.waitForTopic(context.Background()) {
		t.Fatal("waitForTopic = false, want true once the topic exists")
	}
	if *calls != 3 {
		t.Errorf("topic checked %d times, want 3", *calls)
	}
	if c.reader != nil {
		t.Error("the reader (the group membership) exists before Run started it")
	}
}

func TestWaitForTopic_ShutdownWhileWaitingReturnsFalse(t *testing.T) {
	c, _ := consumerWithTopic(false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if c.waitForTopic(ctx) {
		t.Fatal("waitForTopic = true for a topic that never exists")
	}
}

func TestRun_ClosedBeforeTheTopicExistedNeverJoins(t *testing.T) {
	c, _ := consumerWithTopic(true)
	c.Close()
	done := make(chan struct{})
	go func() {
		c.Run(context.Background(), func(context.Context, Record) error { return nil }, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run kept going after Close")
	}
	if c.reader != nil {
		t.Error("Run joined the group after Close")
	}
}

// Close stops a Run that is still waiting for a topic that does not exist, even when Run's own context never ends.
func TestRun_CloseStopsTheWaitForAMissingTopic(t *testing.T) {
	c, _ := consumerWithTopic(false)
	done := make(chan struct{})
	go func() {
		c.Run(context.Background(), func(context.Context, Record) error { return nil }, nil)
		close(done)
	}()
	time.Sleep(10 * time.Millisecond)
	c.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run kept waiting for the topic after Close")
	}
	if c.reader != nil {
		t.Error("Run joined the group after Close")
	}
}

// A broker that accepts the connection and then says nothing (as one stalled mid-SASL does) cannot hold the lookup past
// its context: the connection is closed when the context ends, so a blocked read returns.
func TestCloseOnDone_ClosesTheConnectionWhenTheContextEnds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close() // accept, never answer
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := closeOnDone(ctx)(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	read := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 1))
		read <- err
	}()
	cancel()
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("read returned no error after the context ended")
		}
	case <-time.After(time.Second):
		t.Fatal("the read stayed blocked after the context ended")
	}
}
