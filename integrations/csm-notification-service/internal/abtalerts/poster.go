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
	"sync"
)

const (
	// PosterWorkers caps the alerts whose cards post at once (each through
	// PostAll, itself capped and bounded).
	PosterWorkers = 4
	// PosterQueueSize is how many alerts' cards may wait for a worker. A full
	// queue drops the cards with a warning rather than block the caller: it
	// only fills when ABT spaces have been slow for minutes, and waiting would
	// hold the caller (the SLA tick, a Kafka partition) again.
	PosterQueueSize = 256
	// DropStopping is the reason a card is dropped once Stop has been called.
	DropStopping = "the service is stopping"
)

// posterJob is one alert's posts.
type posterJob struct {
	// ctx carries the caller's values without its cancellation.
	ctx     context.Context
	post    func(ctx context.Context)
	dropped func(ctx context.Context, reason string)
}

// Poster posts ABT cards off the caller's path, so a slow ABT space (up to
// PostTimeout per alert) delays neither the SLA tick's later members nor the
// Kafka records behind a case event. The SLA engine and the dispatcher each
// own one.
type Poster struct {
	// fullReason is the drop reason logged when the queue is full.
	fullReason string

	mu     sync.Mutex
	closed bool
	queue  chan posterJob
	// pending counts queued and running jobs.
	pending sync.WaitGroup
	// ctx is cancelled by Stop once its grace period ends.
	ctx    context.Context
	cancel context.CancelFunc

	// slots holds one token per audience with a post in flight or waiting
	// (PostOne), so a space gets one post at a time; refs counts the posts
	// using a slot, which is deleted when none do.
	slotsMu sync.Mutex
	slots   map[string]*audienceSlot
}

// audienceSlot is one audience's turn: a post holds tok while it posts.
type audienceSlot struct {
	tok  chan struct{}
	refs int
}

// NewPoster starts workers that post queued alerts; Stop stops them.
// fullReason is handed to a job's dropped func when the queue is full.
func NewPoster(workers, queueSize int, fullReason string) *Poster {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Poster{fullReason: fullReason, queue: make(chan posterJob, queueSize), ctx: ctx, cancel: cancel}
	for range workers {
		go p.work()
	}
	return p
}

func (p *Poster) work() {
	for job := range p.queue {
		if p.ctx.Err() != nil {
			job.dropped(job.ctx, DropStopping)
		} else {
			ctx, cancel := context.WithCancel(job.ctx)
			stop := context.AfterFunc(p.ctx, cancel)
			job.post(ctx)
			stop()
			cancel()
		}
		p.pending.Done()
	}
}

// Enqueue hands post to a worker without waiting. When the queue is full or
// the poster has stopped, post never runs and dropped is called instead, with
// the reason; a job still queued when Stop's grace period ends is dropped the
// same way. Exactly one of the two runs. Both get ctx's values, not its
// cancellation: the caller usually returns long before the post.
func (p *Poster) Enqueue(
	ctx context.Context, post func(ctx context.Context), dropped func(ctx context.Context, reason string),
) {
	job := posterJob{ctx: context.WithoutCancel(ctx), post: post, dropped: dropped}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		dropped(job.ctx, DropStopping)
		return
	}
	p.pending.Add(1)
	select {
	case p.queue <- job:
	default:
		p.pending.Done()
		dropped(job.ctx, p.fullReason)
	}
}

// PostOne runs post for audience once no other PostOne for the same audience
// is in flight on this Poster, so two alerts never post to one Chat space at
// once (a space rate-limits per space). A post waiting its turn waits within
// ctx (the caller's PostAll deadline): when ctx ends first, post never runs
// and ctx's error is returned, which callers log as not delivered, never
// drop silently. A nil Poster just runs post.
func (p *Poster) PostOne(ctx context.Context, audience string, post func(ctx context.Context) error) error {
	if p == nil {
		return post(ctx)
	}
	p.slotsMu.Lock()
	if p.slots == nil {
		p.slots = make(map[string]*audienceSlot)
	}
	slot := p.slots[audience]
	if slot == nil {
		slot = &audienceSlot{tok: make(chan struct{}, 1)}
		p.slots[audience] = slot
	}
	slot.refs++
	p.slotsMu.Unlock()
	defer func() {
		p.slotsMu.Lock()
		if slot.refs--; slot.refs == 0 {
			delete(p.slots, audience)
		}
		p.slotsMu.Unlock()
	}()
	select {
	case slot.tok <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-slot.tok }()
	return post(ctx)
}

// Wait returns once every queued and running job has finished. For tests.
func (p *Poster) Wait() { p.pending.Wait() }

// Stop takes no more jobs, lets queued and running ones finish until ctx is
// done, then cancels the rest (queued ones are dropped) and returns once the
// workers have let go of them. A nil Poster does nothing.
func (p *Poster) Stop(ctx context.Context) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.queue)
	}
	p.mu.Unlock()
	done := make(chan struct{})
	go func() {
		p.pending.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	p.cancel()
	<-done
}
