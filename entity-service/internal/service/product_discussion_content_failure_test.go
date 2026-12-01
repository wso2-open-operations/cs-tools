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
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
)

func failureID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func asUpstream(t *testing.T, err error) *UpstreamFailureError {
	t.Helper()
	var uf *UpstreamFailureError
	if !errors.As(err, &uf) || uf.Status != 503 || uf.Code != apierror.CodeGitHubUnavailable {
		t.Fatalf("err = %#v, want 503 github_unavailable", err)
	}
	return uf
}

// Only GitHub's own 404 means the issue is gone; any other 404 from the engineering
// entity (unknown organisation or token, a missing route) is an upstream failure.
func TestContent_Bare404IsAnUpstreamFailure(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Hour)
	e.eng.err = &engineeringentity.Error{StatusCode: 404, Message: "no such route"}
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil || !got.Stale {
		t.Fatalf("err=%v stale=%v, want the stale copy", err, got.Stale)
	}
	if len(e.svc.items) != 1 {
		t.Error("a bare 404 dropped the cache entry")
	}
	// No entry: 503, not 404.
	e2 := newContentEnv(time.Minute, 10)
	e2.eng.err = &engineeringentity.Error{StatusCode: 404, GitHubStatus: 0, Message: "unknown organisation"}
	_, err = e2.svc.Content(pwCtx(), pdItem1)
	asUpstream(t, err)
	// A 404 that is not GitHub's own status is no proof either.
	e3 := newContentEnv(time.Minute, 10)
	e3.eng.err = &engineeringentity.Error{StatusCode: 404, GitHubStatus: 403, Message: "x"}
	_, err = e3.svc.Content(pwCtx(), pdItem1)
	asUpstream(t, err)
}

func TestContent_GitHub404IsNotFoundAndDropsTheEntry(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	_, _ = e.svc.Content(pwCtx(), pdItem1)
	e.clock.add(time.Hour)
	e.eng.err = &engineeringentity.Error{StatusCode: 404, GitHubStatus: 404, Message: "x"}
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var nf *apierror.NotFoundError
	if !errors.As(err, &nf) || nf.Code != apierror.CodeGitHubIssueNotFound || len(e.svc.items) != 0 {
		t.Fatalf("err = %#v items=%d", err, len(e.svc.items))
	}
}

// A failed read is remembered: further requests are answered without calling upstream.
func TestContent_FailureIsRememberedAndClearedBySuccess(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	for i := 0; i < 5; i++ {
		_, err := e.svc.Content(pwCtx(), pdItem1)
		if uf := asUpstream(t, err); uf.RetryAfter != 0 {
			t.Fatalf("retry-after = %v on a plain failure", uf.RetryAfter)
		}
	}
	if n := e.eng.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1 for five requests", n)
	}
	e.clock.add(contentFailureTTL - time.Second)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err == nil || e.eng.calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d: still remembered", err, e.eng.calls.Load())
	}
	e.clock.add(2 * time.Second)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err == nil || e.eng.calls.Load() != 2 {
		t.Fatalf("err=%v calls=%d: asked again after the window", err, e.eng.calls.Load())
	}
	// GitHub back: a success clears the memory.
	e.clock.add(contentFailureTTL + time.Second)
	e.eng.err = nil
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatal(err)
	}
	if len(e.svc.failItems) != 0 || e.svc.failLRU.Len() != 0 {
		t.Error("a success did not clear the remembered failure")
	}
}

func TestContent_RememberedFailureServesTheStaleEntry(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Hour)
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	for i := 0; i < 3; i++ {
		got, err := e.svc.Content(pwCtx(), pdItem1)
		if err != nil || !got.Stale {
			t.Fatalf("err=%v stale=%v", err, got.Stale)
		}
	}
	if n := e.eng.calls.Load(); n != 2 { // the first read and the one failing call
		t.Fatalf("upstream calls = %d, want 2", n)
	}
}

// A rate limit is remembered for its Retry-After, answered with the remaining seconds.
func TestContent_RateLimitIsRememberedForItsRetryAfter(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	e.eng.err = &engineeringentity.Error{StatusCode: 429, RetryAfter: 30 * time.Second, Message: "x"}
	_, err := e.svc.Content(pwCtx(), pdItem1)
	if uf := asUpstream(t, err); uf.RetryAfter != 30*time.Second || uf.Msg != msgGitHubContentRateLimited {
		t.Fatalf("first answer = %+v", uf)
	}
	e.clock.add(10 * time.Second)
	_, err = e.svc.Content(pwCtx(), pdItem1)
	if uf := asUpstream(t, err); uf.RetryAfter != 20*time.Second || uf.Msg != msgGitHubContentRateLimited {
		t.Fatalf("replayed answer = %+v, want 20 s left", uf)
	}
	if n := e.eng.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
	e.clock.add(21 * time.Second)
	e.eng.err = nil
	if _, err = e.svc.Content(pwCtx(), pdItem1); err != nil || e.eng.calls.Load() != 2 {
		t.Fatalf("err=%v calls=%d after the Retry-After", err, e.eng.calls.Load())
	}
}

func TestContent_RetryAfterWindowIsClamped(t *testing.T) {
	for name, tc := range map[string]struct{ in, want time.Duration }{
		"huge is 300 s":       {2 * time.Hour, 300 * time.Second},
		"sub-second is 1 s":   {200 * time.Millisecond, time.Second},
		"none is the default": {0, contentFailureTTL},
	} {
		t.Run(name, func(t *testing.T) {
			d, rl := failureWindow(&engineeringentity.Error{StatusCode: 429, RetryAfter: tc.in})
			if !rl || d != tc.want {
				t.Fatalf("window = %v rl=%v, want %v", d, rl, tc.want)
			}
		})
	}
	if d, rl := failureWindow(&engineeringentity.Error{StatusCode: 503, RetryAfter: time.Minute}); rl || d != contentFailureTTL {
		t.Errorf("a 503's Retry-After is not used: %v %v", d, rl)
	}
}

func TestContent_FailureMemoryIsBounded(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	e.svc.failCap = 2
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	for i := 1; i <= 3; i++ {
		e.repo.link.WorkItemID = failureID(i)
		_, _ = e.svc.Content(pwCtx(), failureID(i))
	}
	if len(e.svc.failItems) != 2 || e.svc.failLRU.Len() != 2 {
		t.Fatalf("remembered %d failures, want 2", len(e.svc.failItems))
	}
	if _, ok := e.svc.failItems[failureID(1)]; ok {
		t.Error("the least recently used failure was kept")
	}
	if contentFailureCapacity != 1000 {
		t.Error("the capacity is documented as 1000")
	}
}

// A GitHub rate limit pauses the reads of every work item until its Retry-After passed.
func TestContent_RateLimitPausesEveryRead(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	// B has an older copy.
	e.repo.link.WorkItemID = failureID(2)
	if _, err := e.svc.Content(pwCtx(), failureID(2)); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Hour)
	calls := e.eng.calls.Load()

	e.repo.link.WorkItemID = failureID(1)
	e.eng.err = &engineeringentity.Error{StatusCode: 500, GitHubStatus: 429, RetryAfter: 40 * time.Second, Message: "x"}
	_, err := e.svc.Content(pwCtx(), failureID(1))
	asUpstream(t, err)
	if e.eng.calls.Load() != calls+1 {
		t.Fatal("the rate limited read was not made")
	}
	e.eng.err = nil // GitHub itself would answer, but must not be asked

	// Another id, no copy: 503 with the remaining seconds, no call.
	e.clock.add(15 * time.Second)
	e.repo.link.WorkItemID = failureID(3)
	_, err = e.svc.Content(pwCtx(), failureID(3))
	if uf := asUpstream(t, err); uf.RetryAfter != 25*time.Second || uf.Msg != msgGitHubContentRateLimited {
		t.Fatalf("paused answer = %+v, want 25 s left", uf)
	}
	// Another id with a copy: the stale entry.
	e.repo.link.WorkItemID = failureID(2)
	got, err := e.svc.Content(pwCtx(), failureID(2))
	if err != nil || !got.Stale {
		t.Fatalf("err=%v stale=%v, want the stale copy", err, got.Stale)
	}
	if e.eng.calls.Load() != calls+1 {
		t.Fatalf("upstream calls = %d during the pause", e.eng.calls.Load()-calls)
	}
	// Over: reads go through again.
	e.clock.add(26 * time.Second)
	e.repo.link.WorkItemID = failureID(3)
	if _, err = e.svc.Content(pwCtx(), failureID(3)); err != nil || e.eng.calls.Load() != calls+2 {
		t.Fatalf("err=%v calls=%d after the pause", err, e.eng.calls.Load()-calls)
	}
}

// gatedEng blocks every call until released and counts them; safe for concurrent calls.
type gatedEng struct {
	calls   atomic.Int32
	started chan struct{}
	gate    chan struct{}
	raw     engineeringentity.IssueContent
}

func (g *gatedEng) GetIssueContent(ctx context.Context, _, _, _ string, _, _ int) (engineeringentity.IssueContent, error) {
	g.calls.Add(1)
	g.started <- struct{}{}
	select {
	case <-g.gate:
	case <-ctx.Done():
		return engineeringentity.IssueContent{}, ctx.Err()
	}
	return g.raw, nil
}

// At most contentMaxFlights upstream reads run at once; another request waits for a slot
// and otherwise gets 503 with Retry-After 2 (the stale copy first when there is one).
func TestContent_ConcurrentUpstreamReadsAreBounded(t *testing.T) {
	if contentMaxFlights != 8 || contentSlotWait != 2*time.Second || contentBusyRetryAfter != 2*time.Second {
		t.Fatal("the flight limits are documented as 8, 2 s and 2 s")
	}
	e := newContentEnv(time.Minute, 20)
	g := &gatedEng{started: make(chan struct{}), gate: make(chan struct{}), raw: contentRaw()}
	e.svc.eng = g
	e.svc.slotWait = 30 * time.Millisecond

	// The ninth id has an older copy.
	staleID := failureID(9)
	e.repo.link.WorkItemID = staleID
	seed := &fakeContentEng{raw: contentRaw()}
	e.svc.eng = seed
	if _, err := e.svc.Content(pwCtx(), staleID); err != nil {
		t.Fatal(err)
	}
	e.svc.eng = g
	e.clock.add(time.Hour)

	var wg sync.WaitGroup
	errs := make(chan error, contentMaxFlights)
	for i := 1; i <= contentMaxFlights; i++ {
		id := failureID(i)
		e.repo.link.WorkItemID = id
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.svc.Content(pwCtx(), id)
			errs <- err
		}()
		<-g.started // its call is running, holding a slot
	}
	if n := g.calls.Load(); n != contentMaxFlights {
		t.Fatalf("calls = %d", n)
	}

	// A ninth, with no copy: waits, then 503 Retry-After 2.
	e.repo.link.WorkItemID = failureID(10)
	_, err := e.svc.Content(pwCtx(), failureID(10))
	if uf := asUpstream(t, err); uf.RetryAfter != contentBusyRetryAfter || uf.Msg != msgGitHubContentUnavailable {
		t.Fatalf("busy answer = %+v", uf)
	}
	// With a copy: the stale entry.
	e.repo.link.WorkItemID = staleID
	got, err := e.svc.Content(pwCtx(), staleID)
	if err != nil || !got.Stale {
		t.Fatalf("err=%v stale=%v, want the stale copy", err, got.Stale)
	}
	if n := g.calls.Load(); n != contentMaxFlights {
		t.Fatalf("a refused request called upstream: %d", n)
	}
	// A busy refusal is not remembered as a failure.
	if len(e.svc.failItems) != 0 {
		t.Error("a busy refusal was remembered")
	}

	close(g.gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("a gated read failed: %v", err)
		}
	}
	if len(e.svc.slots) != 0 {
		t.Errorf("%d slots left taken", len(e.svc.slots))
	}
	// A slot is free again.
	e.repo.link.WorkItemID = failureID(10)
	go func() { <-g.started }()
	if _, err := e.svc.Content(pwCtx(), failureID(10)); err != nil {
		t.Fatalf("after the release: %v", err)
	}
}

// A request that waits for a slot gets it when one frees within the wait.
func TestContent_WaitsForAFreeSlot(t *testing.T) {
	e := newContentEnv(time.Minute, 20)
	e.svc.slotWait = 5 * time.Second
	for i := 0; i < contentMaxFlights; i++ {
		e.svc.slots <- struct{}{}
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		<-e.svc.slots
	}()
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatalf("err = %v, want the freed slot used", err)
	}
}

// countingContent is a discussionContentSource that counts its reads.
type countingContent struct{ reads atomic.Int32 }

func (c *countingContent) ContainsAssetURL(context.Context, string, string) (bool, error) {
	c.reads.Add(1)
	return false, nil
}

// The per-user asset limit comes before any content read.
func TestProductDiscussionAsset_LimiterRunsBeforeTheContentRead(t *testing.T) {
	content := &countingContent{}
	svc := newProductDiscussionAssetService(&fakeAssetEng{}, &fakePDRepo{}, internalAccess{}, content).(*productDiscussionAssetService)
	svc.limiter = newShareLimiter(2, time.Minute)
	u := "https://github.com/user-attachments/assets/" + assetUUID
	var tooMany *apierror.TooManyRequestsError
	for i := 1; i <= 5; i++ {
		_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, u)
		if i <= 2 {
			var nf *apierror.NotFoundError
			if !errors.As(err, &nf) {
				t.Fatalf("request %d: err = %v, want 404", i, err)
			}
			continue
		}
		if !errors.As(err, &tooMany) {
			t.Fatalf("request %d: err = %v, want 429", i, err)
		}
	}
	if n := content.reads.Load(); n != 2 {
		t.Fatalf("content reads = %d, want 2: a limited caller must not read content", n)
	}
}
