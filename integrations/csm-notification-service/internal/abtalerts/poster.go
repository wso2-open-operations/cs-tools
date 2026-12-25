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
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

const (
	// PosterSpaces caps the spaces a Poster posts to at once. A slow space
	// holds at most one of them, so other spaces' cards keep going.
	PosterSpaces = 8
	// PosterSpaceQueue caps the cards waiting for one space.
	PosterSpaceQueue = 16
	// PosterWaiting caps the cards waiting for every space together. Over
	// either cap a card is dropped with a warning rather than block the
	// caller (the SLA tick, a Kafka partition).
	PosterWaiting = 256
	// PosterMaxWait is how long a card may wait for its turn. One that
	// waited longer (its space has been slow for a minute) is dropped
	// rather than posted late.
	PosterMaxWait = time.Minute
	// DropStopping is the reason a card is dropped once Stop has been called.
	DropStopping = "the service is stopping"
	// DropWaitedTooLong is the reason a card is dropped when its turn came
	// after PosterMaxWait.
	DropWaitedTooLong = "waited too long for its space"
)

// PosterLimits bounds a Poster. A zero field takes its default (the
// constants above, and PostTimeout).
type PosterLimits struct {
	// Spaces caps the spaces posting at once.
	Spaces int
	// SpaceQueue caps the cards waiting for one space.
	SpaceQueue int
	// Waiting caps the cards waiting for every space together.
	Waiting int
	// PostTimeout bounds one card's post to one space, from its turn.
	PostTimeout time.Duration
	// MaxWait is the longest a card may wait for its turn.
	MaxWait time.Duration
}

func (l PosterLimits) withDefaults() PosterLimits {
	if l.Spaces <= 0 {
		l.Spaces = PosterSpaces
	}
	if l.SpaceQueue <= 0 {
		l.SpaceQueue = PosterSpaceQueue
	}
	if l.Waiting <= 0 {
		l.Waiting = PosterWaiting
	}
	if l.PostTimeout <= 0 {
		l.PostTimeout = PostTimeout
	}
	if l.MaxWait <= 0 {
		l.MaxWait = PosterMaxWait
	}
	return l
}

// posterTask is one card for one space.
type posterTask struct {
	// ctx carries the caller's values without its cancellation.
	ctx      context.Context
	audience string
	queued   time.Time
	post     func(ctx context.Context, audience string) error
	done     func(ctx context.Context, audience string, err error)
	dropped  func(ctx context.Context, audience, reason string)
}

// spaceQueue is one space's waiting cards, oldest first. It exists, with
// one goroutine serving it, while the space has a card waiting or posting.
type spaceQueue struct {
	tasks []posterTask
}

// Poster posts ABT cards off the caller's path, so a slow ABT space delays
// neither the SLA tick's later members nor the Kafka records behind a case
// event. Each space has its own queue and posts one card at a time, in
// order (a space rate-limits per space), so a slow space only holds up its
// own cards; up to Spaces spaces post at once. The SLA engine and the
// dispatcher each own one.
type Poster struct {
	limits PosterLimits
	// fullReason is the drop reason logged when a queue is full.
	fullReason string
	// slots holds one token per space posting.
	slots chan struct{}
	// ctx is cancelled by Stop once its grace period ends.
	ctx    context.Context
	cancel context.CancelFunc
	// now is time.Now; tests replace it before the first Enqueue.
	now func() time.Time

	mu      sync.Mutex
	closed  bool
	spaces  map[string]*spaceQueue
	waiting int
	// pending counts queued and posting cards (Wait); serving counts the
	// spaces' goroutines (Stop).
	pending sync.WaitGroup
	serving sync.WaitGroup
}

// NewPoster returns a Poster within limits. fullReason is handed to a
// card's dropped func when its space's queue or the Poster is full. It
// starts no goroutine until a card is queued; Stop stops it.
func NewPoster(limits PosterLimits, fullReason string) *Poster {
	limits = limits.withDefaults()
	ctx, cancel := context.WithCancel(context.Background())
	return &Poster{
		limits: limits, fullReason: fullReason, slots: make(chan struct{}, limits.Spaces),
		ctx: ctx, cancel: cancel, now: time.Now, spaces: make(map[string]*spaceQueue),
	}
}

// Enqueue queues one card for each audience without waiting. Each space's
// card is its own task: post runs on its space's turn under its own
// PostTimeout deadline, and done gets its result as soon as it ends (a panic
// in post is its error). A card over a queue cap, queued once Stop was
// called, still waiting when Stop's grace period ends, or whose turn came
// after MaxWait never posts; dropped gets it with the reason instead, and
// the card's other spaces still go. For each audience exactly one of done
// and dropped runs, on the posting goroutine or, for a drop at once, inside
// Enqueue (so the caller must not hold a lock either takes). All three get
// ctx's values, not its cancellation: the caller usually returns long
// before the post. A nil Poster drops every card as stopping.
func (p *Poster) Enqueue(
	ctx context.Context, audiences []string,
	post func(ctx context.Context, audience string) error,
	done func(ctx context.Context, audience string, err error),
	dropped func(ctx context.Context, audience, reason string),
) {
	ctx = context.WithoutCancel(ctx)
	type drop struct{ audience, reason string }
	var drops []drop
	if p == nil {
		for _, audience := range audiences {
			drops = append(drops, drop{audience, DropStopping})
		}
	} else {
		p.mu.Lock()
		now := p.now()
		for _, audience := range audiences {
			q := p.spaces[audience]
			switch {
			case p.closed:
				drops = append(drops, drop{audience, DropStopping})
			case p.waiting >= p.limits.Waiting:
				drops = append(drops, drop{audience, p.fullReason})
			case q != nil && len(q.tasks) >= p.limits.SpaceQueue:
				drops = append(drops, drop{audience, p.fullReason + " for its space"})
			default:
				if q == nil {
					q = &spaceQueue{}
					p.spaces[audience] = q
					p.serving.Add(1)
					go p.serve(audience, q)
				}
				q.tasks = append(q.tasks, posterTask{
					ctx: ctx, audience: audience, queued: now, post: post, done: done, dropped: dropped,
				})
				p.waiting++
				p.pending.Add(1)
			}
		}
		p.mu.Unlock()
	}
	for _, d := range drops {
		callRecovered(ctx, d.audience, func() { dropped(ctx, d.audience, d.reason) })
	}
}

// serve posts audience's queued cards one at a time, in order, each once a
// slot is free, and returns (letting go of the queue) once none is left.
func (p *Poster) serve(audience string, q *spaceQueue) {
	defer p.serving.Done()
	for {
		held := false
		select {
		case p.slots <- struct{}{}:
			held = true
		case <-p.ctx.Done():
		}
		p.mu.Lock()
		task := q.tasks[0]
		q.tasks[0] = posterTask{}
		q.tasks = q.tasks[1:]
		p.waiting--
		p.mu.Unlock()

		p.run(task, held)

		p.mu.Lock()
		if len(q.tasks) == 0 {
			delete(p.spaces, audience)
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
	}
}

// run posts one card and reports it, or drops it when the Poster is
// stopping or the card waited too long. held is whether it has a slot,
// given back here. A panic in the callbacks is logged, so a bug in one card
// never stops its space's goroutine or the service.
func (p *Poster) run(task posterTask, held bool) {
	defer p.pending.Done()
	if held {
		defer func() { <-p.slots }()
	}
	if !held || p.ctx.Err() != nil {
		callRecovered(task.ctx, task.audience, func() { task.dropped(task.ctx, task.audience, DropStopping) })
		return
	}
	if waited := p.now().Sub(task.queued); waited > p.limits.MaxWait {
		callRecovered(task.ctx, task.audience, func() { task.dropped(task.ctx, task.audience, DropWaitedTooLong) })
		return
	}
	// The deadline starts now, at this card's turn, not when it was queued.
	ctx, cancel := context.WithTimeout(task.ctx, p.limits.PostTimeout)
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	err := postRecovered(ctx, task.audience, task.post)
	callRecovered(task.ctx, task.audience, func() { task.done(task.ctx, task.audience, err) })
}

// callRecovered runs f, logging a panic instead of passing it on.
func callRecovered(ctx context.Context, audience string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "abtalerts: abt card callback panicked",
				"chatSpace", audience, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
		}
	}()
	f()
}

// Wait returns once every queued and posting card has finished. For tests.
// A nil Poster does nothing.
func (p *Poster) Wait() {
	if p != nil {
		p.pending.Wait()
	}
}

// Stop takes no more cards, lets queued and posting ones finish until ctx
// is done, then cancels the rest (posts in flight end with the context's
// error, queued cards are dropped as stopping) and returns once every
// space's goroutine has let go of them. A nil Poster does nothing.
func (p *Poster) Stop(ctx context.Context) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	done := make(chan struct{})
	go func() {
		p.serving.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	p.cancel()
	<-done
}
