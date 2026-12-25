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
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// posterLog records what a Poster did with each card, by "card/audience".
type posterLog struct {
	mu      sync.Mutex
	started []string
	done    map[string]error
	dropped map[string]string
}

func newPosterLog() *posterLog {
	return &posterLog{done: map[string]error{}, dropped: map[string]string{}}
}

// enqueue queues card id for audiences; post runs for each audience.
func (l *posterLog) enqueue(
	p *Poster, id string, audiences []string, post func(ctx context.Context, audience string) error,
) {
	p.Enqueue(context.Background(), audiences, func(ctx context.Context, audience string) error {
		l.mu.Lock()
		l.started = append(l.started, id+"/"+audience)
		l.mu.Unlock()
		return post(ctx, audience)
	}, func(_ context.Context, audience string, err error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, twice := l.done[id+"/"+audience]; twice {
			panic("done twice for " + id + "/" + audience)
		}
		l.done[id+"/"+audience] = err
	}, func(_ context.Context, audience, reason string) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.dropped[id+"/"+audience] = reason
	})
}

func (l *posterLog) snapshot() (started []string, done map[string]error, dropped map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.started), maps.Clone(l.done), maps.Clone(l.dropped)
}

// blockUntil returns a post that signals started, then waits for release or
// its context.
func blockUntil(started chan<- string, release <-chan struct{}) func(ctx context.Context, audience string) error {
	return func(ctx context.Context, audience string) error {
		started <- audience
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func ok(context.Context, string) error { return nil }

// stopAndCheckNoLeak stops p and checks every space's goroutine let go of
// its queue.
func stopAndCheckNoLeak(t *testing.T, p *Poster) {
	t.Helper()
	p.Stop(context.Background())
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := len(p.spaces); n != 0 || p.waiting != 0 {
		t.Errorf("%d space queues and %d waiting cards left after Stop, want none", n, p.waiting)
	}
}

// A burst of cards for one slow space holds up neither another space's card
// nor the other space of a card the slow space shares: they post while the
// slow space is still blocked, and the slow space has one post in flight.
func TestPoster_ASlowSpaceDoesNotHoldUpAnother(t *testing.T) {
	p := NewPoster(PosterLimits{}, "full")
	log := newPosterLog()
	release := make(chan struct{})
	started := make(chan string, 64)
	slow := blockUntil(started, release)
	for i := range PosterSpaces + 2 {
		log.enqueue(p, fmt.Sprint("slow", i), []string{"slow"}, slow)
	}
	<-started
	otherDone := make(chan struct{})
	log.enqueue(p, "shared", []string{"slow", "other"}, func(ctx context.Context, audience string) error {
		if audience == "other" {
			close(otherDone)
			return nil
		}
		return slow(ctx, audience)
	})
	select {
	case <-otherDone:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the other space's card did not post while the slow space was blocked")
	}
	if got, _, _ := log.snapshot(); len(got) != 2 {
		t.Errorf("posts started = %v, want the slow space's first and the other space's", got)
	}
	close(release)
	p.Wait()
	_, done, dropped := log.snapshot()
	if len(done) != PosterSpaces+4 || len(dropped) != 0 {
		t.Errorf("done = %d, dropped = %v; want all %d posted", len(done), dropped, PosterSpaces+4)
	}
	for k, err := range done {
		if err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
	stopAndCheckNoLeak(t, p)
}

// A space posts one card at a time, in the order they were queued.
func TestPoster_OneSpacePostsInOrder(t *testing.T) {
	p := NewPoster(PosterLimits{}, "full")
	log := newPosterLog()
	release := make(chan struct{})
	first := make(chan string, 1)
	var inFlight, peak atomic.Int32
	post := func(ctx context.Context, audience string) error {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for m := peak.Load(); n > m && !peak.CompareAndSwap(m, n); m = peak.Load() {
		}
		return nil
	}
	log.enqueue(p, "0", []string{"a"}, blockUntil(first, release))
	<-first
	var want []string
	want = append(want, "0/a")
	for i := 1; i < 6; i++ {
		log.enqueue(p, fmt.Sprint(i), []string{"a"}, post)
		want = append(want, fmt.Sprintf("%d/a", i))
	}
	close(release)
	p.Wait()
	if got, _, _ := log.snapshot(); !slices.Equal(got, want) {
		t.Errorf("posted in order %v, want %v", got, want)
	}
	if m := peak.Load(); m != 1 {
		t.Errorf("max posts in flight to one space = %d, want 1", m)
	}
	stopAndCheckNoLeak(t, p)
}

// A card's deadline starts at its own turn: the card behind one that used
// its whole window still gets a full window of its own.
func TestPoster_DeadlineStartsAtTheCardsTurn(t *testing.T) {
	const timeout = 300 * time.Millisecond
	p := NewPoster(PosterLimits{PostTimeout: timeout}, "full")
	log := newPosterLog()
	started := make(chan string, 1)
	log.enqueue(p, "slow", []string{"a"}, blockUntil(started, nil)) // ends at its deadline
	<-started
	var left time.Duration
	log.enqueue(p, "next", []string{"a"}, func(ctx context.Context, _ string) error {
		deadline, _ := ctx.Deadline()
		left = time.Until(deadline)
		return ctx.Err()
	})
	p.Wait()
	_, done, _ := log.snapshot()
	if !errors.Is(done["slow/a"], context.DeadlineExceeded) {
		t.Errorf("slow card: %v, want its deadline", done["slow/a"])
	}
	if done["next/a"] != nil || left < timeout/2 {
		t.Errorf("next card: err = %v, %v of its window left at its start; want a full window", done["next/a"], left)
	}
	stopAndCheckNoLeak(t, p)
}

// A card whose turn comes after MaxWait is dropped, not posted late; the
// space's next, fresh card still posts.
func TestPoster_ACardThatWaitedTooLongIsDropped(t *testing.T) {
	p := NewPoster(PosterLimits{}, "full")
	var clock atomic.Int64
	base := time.Now()
	p.now = func() time.Time { return base.Add(time.Duration(clock.Load())) }
	log := newPosterLog()
	release := make(chan struct{})
	started := make(chan string, 1)
	log.enqueue(p, "running", []string{"a"}, blockUntil(started, release))
	<-started
	log.enqueue(p, "stale", []string{"a"}, ok)
	clock.Store(int64(PosterMaxWait + time.Second))
	log.enqueue(p, "fresh", []string{"a"}, ok)
	close(release)
	p.Wait()
	posted, done, dropped := log.snapshot()
	if !slices.Equal(posted, []string{"running/a", "fresh/a"}) {
		t.Errorf("posted = %v, want the running and fresh cards", posted)
	}
	if dropped["stale/a"] != DropWaitedTooLong || len(dropped) != 1 {
		t.Errorf("dropped = %v, want the stale card as %q", dropped, DropWaitedTooLong)
	}
	if _, ran := done["stale/a"]; ran {
		t.Error("the stale card got a result as well as its drop")
	}
	stopAndCheckNoLeak(t, p)
}

// Over a space's queue cap or the Poster's, only the overflow is dropped,
// with its reason, and the same card's other spaces still go.
func TestPoster_FullQueuesDropOnlyTheOverflow(t *testing.T) {
	p := NewPoster(PosterLimits{Spaces: 1, SpaceQueue: 2, Waiting: 3}, "full")
	log := newPosterLog()
	release := make(chan struct{})
	started := make(chan string, 1)
	log.enqueue(p, "0", []string{"a"}, blockUntil(started, release))
	<-started // posting, so not waiting
	for _, id := range []string{"1", "2", "3"} {
		log.enqueue(p, id, []string{"a"}, ok) // "3" is over a's queue
	}
	log.enqueue(p, "4", []string{"b", "c"}, ok) // "c" is over the Poster's
	_, _, dropped := log.snapshot()
	want := map[string]string{"3/a": "full for its space", "4/c": "full"}
	if !maps.Equal(dropped, want) {
		t.Errorf("dropped at once = %v, want %v", dropped, want)
	}
	close(release)
	p.Wait()
	posted, done, _ := log.snapshot()
	slices.Sort(posted)
	if !slices.Equal(posted, []string{"0/a", "1/a", "2/a", "4/b"}) {
		t.Errorf("posted = %v", posted)
	}
	if len(done) != 4 {
		t.Errorf("results = %v, want one per posted card", done)
	}
	stopAndCheckNoLeak(t, p)
}

// Stop gives a post in flight its grace period, then cancels it (its error
// is reported) and drops the cards still waiting as stopping, and a card
// queued after the stop is dropped too. Each card either posts or is
// dropped, never both.
func TestPoster_StopDropsWaitingCards(t *testing.T) {
	p := NewPoster(PosterLimits{Spaces: 1}, "full")
	log := newPosterLog()
	started := make(chan string, 1)
	log.enqueue(p, "running", []string{"a"}, blockUntil(started, nil))
	<-started
	log.enqueue(p, "queued", []string{"a", "b"}, ok)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	p.Stop(ctx)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Stop took %v, want about its 50ms grace", took)
	}
	log.enqueue(p, "after", []string{"a"}, ok)

	posted, done, dropped := log.snapshot()
	if !slices.Equal(posted, []string{"running/a"}) {
		t.Errorf("posted = %v, want only the running card", posted)
	}
	if len(done) != 1 || !errors.Is(done["running/a"], context.Canceled) {
		t.Errorf("results = %v, want the running card cancelled", done)
	}
	want := map[string]string{"queued/a": DropStopping, "queued/b": DropStopping, "after/a": DropStopping}
	if !maps.Equal(dropped, want) {
		t.Errorf("dropped = %v, want %v", dropped, want)
	}
	stopAndCheckNoLeak(t, p)
}

// The post runs with the caller's values but not its cancellation: a Kafka
// handler's context ends when it returns, long before the post.
func TestPoster_PostOutlivesTheCallersContext(t *testing.T) {
	type key struct{}
	p := NewPoster(PosterLimits{}, "full")
	defer p.Stop(context.Background())
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "v"))
	release := make(chan struct{})
	var gotErr error
	var gotValue any
	p.Enqueue(ctx, []string{"a"}, func(ctx context.Context, _ string) error {
		<-release
		gotErr, gotValue = ctx.Err(), ctx.Value(key{})
		return nil
	}, func(context.Context, string, error) {}, func(context.Context, string, string) { t.Error("dropped") })
	cancel()
	close(release)
	p.Wait()
	if gotErr != nil || gotValue != "v" {
		t.Errorf("post ctx err = %v, value = %v; want no error and the caller's value", gotErr, gotValue)
	}
}

// A nil Poster drops every card as stopping, and its Wait and Stop do
// nothing (ABT alerts off).
func TestPoster_Nil(t *testing.T) {
	var p *Poster
	log := newPosterLog()
	log.enqueue(p, "c", []string{"a"}, ok)
	if _, _, dropped := log.snapshot(); dropped["c/a"] != DropStopping {
		t.Errorf("dropped = %v, want the card as stopping", dropped)
	}
	p.Wait()
	p.Stop(context.Background())
}

// A panic in one space's post is that space's error, the card's other space
// still posts, and the space keeps posting its later cards; a panic in a
// result callback is logged and stops nothing either.
func TestPoster_APanicIsThatSpacesError(t *testing.T) {
	p := NewPoster(PosterLimits{}, "full")
	log := newPosterLog()
	log.enqueue(p, "1", []string{"a", "b"}, func(_ context.Context, audience string) error {
		if audience == "a" {
			panic("render bug")
		}
		return nil
	})
	p.Wait()
	p.Enqueue(context.Background(), []string{"a"}, ok,
		func(context.Context, string, error) { panic("callback bug") },
		func(context.Context, string, string) {})
	p.Wait()
	log.enqueue(p, "2", []string{"a"}, ok)
	p.Wait()
	_, done, dropped := log.snapshot()
	if done["1/a"] == nil || done["1/b"] != nil || done["2/a"] != nil || len(dropped) != 0 {
		t.Errorf("results = %v, dropped = %v; want only 1/a to fail", done, dropped)
	}
	if _, posted := done["2/a"]; !posted {
		t.Error("the space's next card did not post after the panics")
	}
	stopAndCheckNoLeak(t, p)
}
