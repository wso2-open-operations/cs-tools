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
	// PostTimeout bounds one PostAll call's posts to all its spaces
	// together, and a Poster card's post to one space from its turn.
	PostTimeout = 15 * time.Second
	// postConcurrency caps the posts in flight for one PostAll call.
	postConcurrency = 8
)

// PostAll calls post for each audience at once, at most postConcurrency in
// flight, under one PostTimeout deadline, and returns each audience's error
// (nil when it posted). A post still waiting when the deadline passes fails
// with the context's error, which a caller treats as temporary.
func PostAll(
	ctx context.Context, audiences []string, post func(ctx context.Context, audience string) error,
) map[string]error {
	errs := make(map[string]error, len(audiences))
	var mu sync.Mutex
	PostEach(ctx, audiences, post, func(audience string, err error) {
		mu.Lock()
		errs[audience] = err
		mu.Unlock()
	})
	return errs
}

// PostEach is PostAll that hands each audience's result to done as soon as
// that audience's attempt ends, rather than after the slowest one, so a
// caller can act on a fast failure (release its claim) while other spaces
// are still posting. done runs on the posting goroutines, once per audience,
// possibly concurrently; PostEach returns after every done has returned. An
// audience whose post never started before the deadline gets the context's
// error.
func PostEach(
	ctx context.Context, audiences []string, post func(ctx context.Context, audience string) error,
	done func(audience string, err error),
) {
	if len(audiences) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, PostTimeout)
	defer cancel()
	var (
		wg  sync.WaitGroup
		sem = make(chan struct{}, postConcurrency)
	)
	for _, audience := range audiences {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			select {
			case sem <- struct{}{}:
				err = postRecovered(ctx, audience, post)
				<-sem
			case <-ctx.Done():
				err = ctx.Err()
			}
			done(audience, err)
		}()
	}
	wg.Wait()
}

// postRecovered runs post, turning a panic into that audience's error, so a
// bug in one card's send fails that space like any other error (its claim is
// released, its space's next card posts) instead of killing the service.
func postRecovered(
	ctx context.Context, audience string, post func(ctx context.Context, audience string) error,
) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "abtalerts: abt card post panicked, not sent",
				"chatSpace", audience, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			err = fmt.Errorf("abtalerts: post panicked: %v", r)
		}
	}()
	return post(ctx, audience)
}
