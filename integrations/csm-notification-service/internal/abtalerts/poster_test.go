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

package abtalerts

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A full queue drops the job instead of waiting, stopping drops the jobs
// still queued without posting them, and a job after the stop is dropped.
// Each job either posts or is dropped, never both.
func TestPoster_FullQueueAndStopDrop(t *testing.T) {
	var (
		mu      sync.Mutex
		posted  []string
		dropped = map[string]string{}
	)
	started := make(chan struct{}, 4)
	p := NewPoster(1, 1, "queue full")
	enqueue := func(id string, block bool) {
		p.Enqueue(context.Background(), func(ctx context.Context) {
			mu.Lock()
			posted = append(posted, id)
			mu.Unlock()
			started <- struct{}{}
			if block {
				<-ctx.Done()
			}
		}, func(_ context.Context, reason string) {
			mu.Lock()
			dropped[id] = reason
			mu.Unlock()
		})
	}
	enqueue("running", true)
	<-started
	enqueue("queued", true)
	enqueue("dropped", true) // queue full: must return at once

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	p.Stop(ctx)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Stop took %v, want about its 50ms grace", took)
	}
	enqueue("after stop", false)

	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(posted, []string{"running"}) {
		t.Errorf("posted = %v, want only the running job", posted)
	}
	want := map[string]string{"dropped": "queue full", "queued": DropStopping, "after stop": DropStopping}
	for id, reason := range want {
		if dropped[id] != reason {
			t.Errorf("job %q dropped with %q, want %q", id, dropped[id], reason)
		}
	}
	if len(dropped) != len(want) {
		t.Errorf("dropped = %v, want %v", dropped, want)
	}
}

// The post runs with the caller's values but not its cancellation: a Kafka
// handler's context ends when it returns, long before the post.
func TestPoster_PostOutlivesTheCallersContext(t *testing.T) {
	type key struct{}
	p := NewPoster(1, 1, "full")
	defer p.Stop(context.Background())
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "v"))
	release := make(chan struct{})
	var gotErr error
	var gotValue any
	p.Enqueue(ctx, func(ctx context.Context) {
		<-release
		gotErr, gotValue = ctx.Err(), ctx.Value(key{})
	}, func(context.Context, string) { t.Error("dropped") })
	cancel()
	close(release)
	p.Wait()
	if gotErr != nil || gotValue != "v" {
		t.Errorf("post ctx err = %v, value = %v; want no error and the caller's value", gotErr, gotValue)
	}
}

// A nil Poster's Stop does nothing (ABT alerts off).
func TestPoster_NilStop(t *testing.T) {
	var p *Poster
	p.Stop(context.Background())
}

// PostOne lets one post per audience run at a time: a second post to the same
// space waits until the first ends, a post to another space does not wait,
// and a waiting post whose deadline passes returns that error without
// posting. The slot is let go once no post uses it.
func TestPoster_PostOneSerializesPerAudience(t *testing.T) {
	p := NewPoster(1, 1, "full")
	defer p.Stop(context.Background())
	release := make(chan struct{})
	firstIn := make(chan struct{})
	var inFlight, maxInFlight atomic.Int32
	post := func(ctx context.Context) error {
		n := inFlight.Add(1)
		for {
			m := maxInFlight.Load()
			if n <= m || maxInFlight.CompareAndSwap(m, n) {
				break
			}
		}
		defer inFlight.Add(-1)
		select {
		case firstIn <- struct{}{}:
		default:
		}
		<-release
		return nil
	}
	var wg sync.WaitGroup
	wg.Go(func() { _ = p.PostOne(context.Background(), "a", post) })
	<-firstIn
	secondDone := make(chan error, 1)
	wg.Go(func() { secondDone <- p.PostOne(context.Background(), "a", post) })

	// Another audience is not held up by "a".
	if err := p.PostOne(context.Background(), "b", func(context.Context) error { return nil }); err != nil {
		t.Errorf("other audience: %v", err)
	}
	// A post for "a" whose deadline passes while waiting never runs.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	ran := false
	if err := p.PostOne(ctx, "a", func(context.Context) error { ran = true; return nil }); !errors.Is(err, context.DeadlineExceeded) || ran {
		t.Errorf("waiting post past its deadline: err = %v, ran = %v; want DeadlineExceeded, not run", err, ran)
	}
	select {
	case err := <-secondDone:
		t.Fatalf("second post to the same audience ended (%v) while the first was in flight", err)
	default:
	}
	close(release)
	wg.Wait()
	if err := <-secondDone; err != nil {
		t.Errorf("second post: %v", err)
	}
	if m := maxInFlight.Load(); m != 1 {
		t.Errorf("max posts in flight to one audience = %d, want 1", m)
	}
	p.slotsMu.Lock()
	left := len(p.slots)
	p.slotsMu.Unlock()
	if left != 0 {
		t.Errorf("%d audience slots left after every post ended, want 0", left)
	}
}

// A nil Poster's PostOne just posts.
func TestPoster_NilPostOne(t *testing.T) {
	var p *Poster
	called := false
	if err := p.PostOne(context.Background(), "a", func(context.Context) error { called = true; return nil }); err != nil || !called {
		t.Errorf("nil PostOne: err = %v, called = %v", err, called)
	}
}
