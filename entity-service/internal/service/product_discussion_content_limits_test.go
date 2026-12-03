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
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
)

type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// captureDebugLogs routes slog to a buffer for the test.
func captureDebugLogs(t *testing.T) *lockedBuf {
	t.Helper()
	buf := &lockedBuf{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

// An entry fetched before a stamp is never served after it, whichever way the
// database clock is skewed against the app clock.
func TestContent_DatabaseClockSkew(t *testing.T) {
	for name, skew := range map[string]time.Duration{
		"database behind": -10 * time.Minute, "database ahead": 10 * time.Minute, "same clock": 0,
	} {
		t.Run(name, func(t *testing.T) {
			e := newContentEnv(time.Hour, 10)
			e.repo.skew = skew
			if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
				t.Fatal(err)
			}
			e.clock.add(time.Second)
			e.repo.setChanged(e.repo.dbNow()) // stamped on the database's clock after the read
			e.clock.add(time.Second)
			if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil || e.eng.calls.Load() != 2 {
				t.Fatalf("calls=%d err=%v, want 2: the entry predates the stamp", e.eng.calls.Load(), err)
			}
			e.clock.add(time.Second)
			if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil || e.eng.calls.Load() != 2 {
				t.Fatalf("calls=%d err=%v, want still 2", e.eng.calls.Load(), err)
			}
		})
	}
}

func TestContent_FetchedOnIsTheDatabaseInstant(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	e.repo.skew = 10 * time.Minute
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil || !got.FetchedOn.Equal(e.clock.now().Add(10*time.Minute)) {
		t.Fatalf("fetchedOn=%v err=%v", got.FetchedOn, err)
	}
}

func TestContent_PanicInTheFetchIsAnError(t *testing.T) {
	logs := captureDebugLogs(t)
	e := newContentEnv(time.Hour, 10)
	e.eng.panicOn = "boom-value"
	var uf *UpstreamFailureError
	if _, err := e.svc.Content(pwCtx(), pdItem1); !errors.As(err, &uf) || uf.Status != 503 {
		t.Fatalf("err = %v, want 503", err)
	}
	e.svc.mu.Lock()
	n := len(e.svc.flights)
	e.svc.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d flights left behind", n)
	}
	out := logs.String()
	if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, pdItem1) || !strings.Contains(out, "panicType=string") {
		t.Errorf("log = %s", out)
	}
	if strings.Contains(out, "boom-value") {
		t.Errorf("the panic value was logged: %s", out)
	}
	e.eng.panicOn = nil
	e.clock.add(contentFailureTTL + time.Second) // the failure is remembered for a moment
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatalf("second call: %v", err)
	}
}

func TestContent_NewerThanRunningFlightSharesOneFollowUp(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	e.eng.gate = make(chan struct{})
	e.eng.started = make(chan struct{}, 50)
	first := make(chan error, 1)
	go func() { _, err := e.svc.Content(pwCtx(), pdItem1); first <- err }()
	<-e.eng.started
	e.clock.add(time.Second)
	e.repo.setChanged(e.repo.dbNow()) // moves while the first call runs
	e.clock.add(time.Second)
	const n = 10
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.svc.Content(pwCtx(), pdItem1)
			errs <- err
		}()
	}
	<-e.eng.started // the follow-up call
	time.Sleep(100 * time.Millisecond)
	close(e.eng.gate)
	wg.Wait()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if c := e.eng.calls.Load(); c != 2 {
		t.Fatalf("upstream calls = %d, want exactly 2", c)
	}
}

func readAs(t *testing.T, e *contentEnv, id string) {
	t.Helper()
	e.repo.mu.Lock()
	e.repo.link.WorkItemID = id
	e.repo.mu.Unlock()
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatal(err)
	}
}

func TestContent_TotalSizeCapEvictsLeastRecentlyUsed(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	e.svc.maxTotalBytes, e.svc.maxEntryBytes = 100, 60
	e.eng.raw.Body = strp(strings.Repeat("x", 30))
	e.eng.raw.Comments = e.eng.raw.Comments[:1]
	e.eng.raw.Comments[0].Body = strings.Repeat("y", 10) // 40 bytes an entry
	readAs(t, e, "a")
	readAs(t, e, "b")
	readAs(t, e, "a") // a is the most recent
	readAs(t, e, "c") // 120 > 100: b goes
	if e.svc.totalBytes != 80 || len(e.svc.items) != 2 {
		t.Fatalf("total=%d items=%d, want 80 and 2", e.svc.totalBytes, len(e.svc.items))
	}
	if _, ok := e.svc.items["b"]; ok {
		t.Error("b should be evicted")
	}
	// Replacing an entry does not count it twice.
	e.repo.setChanged(e.repo.dbNow())
	e.clock.add(time.Second)
	readAs(t, e, "c")
	if e.svc.totalBytes != 80 {
		t.Errorf("total=%d after a replace, want 80", e.svc.totalBytes)
	}
}

func TestContent_ConstantsAreTheDocumentedLimits(t *testing.T) {
	if contentCacheMaxTotalBytes != 64<<20 || contentCacheMaxEntryBytes != 4<<20 || contentStaleMaxAge != 24*time.Hour {
		t.Fatal("cache limits changed; update CLAUDE.md")
	}
	s := newProductDiscussionContentService(&fakeContentEng{}, &fakeContentRepo{}, internalAccess{}, time.Minute, time.Now, 5)
	if s.maxTotalBytes != contentCacheMaxTotalBytes || s.maxEntryBytes != contentCacheMaxEntryBytes {
		t.Fatal("service does not use the constants")
	}
}

func TestContent_OversizedEntryIsServedButNotCached(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	e.svc.maxEntryBytes = 20
	e.eng.raw.Body = strp(strings.Repeat("x", 30))
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil || got.Description == nil || len(*got.Description) != 30 {
		t.Fatalf("err=%v got=%+v", err, got)
	}
	if len(e.svc.items) != 0 || e.svc.totalBytes != 0 {
		t.Fatal("an oversized entry was cached")
	}
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	var uf *UpstreamFailureError
	if _, err = e.svc.Content(pwCtx(), pdItem1); !errors.As(err, &uf) || uf.Status != 503 {
		t.Fatalf("err = %v, want 503: no stale copy of an uncached entry", err)
	}
}

func TestContent_StaleCopyOnlyWithin24Hours(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatal(err)
	}
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	e.clock.add(23 * time.Hour)
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil || !got.Stale {
		t.Fatalf("23h old: err=%v stale=%v, want a stale copy", err, got.Stale)
	}
	e.clock.add(2 * time.Hour) // 25 h old
	var uf *UpstreamFailureError
	if _, err = e.svc.Content(pwCtx(), pdItem1); !errors.As(err, &uf) || uf.Status != 503 {
		t.Fatalf("25h old: err = %v, want 503", err)
	}
	if len(e.svc.items) != 0 || e.svc.totalBytes != 0 {
		t.Error("an entry older than 24 hours was kept")
	}
}

func TestContent_TTLZeroStillSharesConcurrentReads(t *testing.T) {
	e := newContentEnv(0, 10)
	e.eng.gate = make(chan struct{})
	e.eng.started = make(chan struct{}, 50)
	const n = 10
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.svc.Content(pwCtx(), pdItem1)
			errs <- err
		}()
	}
	<-e.eng.started
	time.Sleep(100 * time.Millisecond)
	close(e.eng.gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if c := e.eng.calls.Load(); c != 1 {
		t.Fatalf("upstream calls = %d, want 1", c)
	}
	if len(e.svc.items) != 0 {
		t.Error("TTL 0 stored an entry")
	}
}

func TestContent_RetryAfterOnlyForRateLimits(t *testing.T) {
	for name, tc := range map[string]struct {
		err  *engineeringentity.Error
		want time.Duration
	}{
		"429":                     {&engineeringentity.Error{StatusCode: 429, RetryAfter: 30 * time.Second}, 30 * time.Second},
		"429 huge is clamped":     {&engineeringentity.Error{StatusCode: 429, RetryAfter: 1 << 62}, time.Hour},
		"429 over an hour":        {&engineeringentity.Error{StatusCode: 429, RetryAfter: 2 * time.Hour}, time.Hour},
		"429 sub-second":          {&engineeringentity.Error{StatusCode: 429, RetryAfter: 200 * time.Millisecond}, time.Second},
		"429 none":                {&engineeringentity.Error{StatusCode: 429}, 0},
		"429 negative":            {&engineeringentity.Error{StatusCode: 429, RetryAfter: -5 * time.Second}, 0},
		"github 429 via 500":      {&engineeringentity.Error{StatusCode: 500, GitHubStatus: 429, RetryAfter: 12 * time.Second}, 12 * time.Second},
		"github 403 retry-after":  {&engineeringentity.Error{StatusCode: 500, GitHubStatus: 403, RetryAfter: 9 * time.Second}, 9 * time.Second},
		"503 is not a rate limit": {&engineeringentity.Error{StatusCode: 503, RetryAfter: 30 * time.Second}, 0},
		"500 is not a rate limit": {&engineeringentity.Error{StatusCode: 500, GitHubStatus: 500, RetryAfter: 30 * time.Second}, 0},
		"403 without retry-after": {&engineeringentity.Error{StatusCode: 500, GitHubStatus: 403}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e := newContentEnv(time.Minute, 10)
			e.eng.err = tc.err
			_, err := e.svc.Content(pwCtx(), pdItem1)
			var uf *UpstreamFailureError
			if !errors.As(err, &uf) || uf.Status != 503 || uf.Code != apierror.CodeGitHubUnavailable || uf.RetryAfter != tc.want {
				t.Fatalf("err = %#v, want 503 with retry-after %v", err, tc.want)
			}
		})
	}
}

func TestContent_ResponseTooLargeIsLoggedAndUnavailable(t *testing.T) {
	logs := captureDebugLogs(t)
	e := newContentEnv(time.Minute, 10)
	e.eng.err = &engineeringentity.Error{StatusCode: 502, ResponseTooLarge: true, Message: "response larger than the read limit"}
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var uf *UpstreamFailureError
	if !errors.As(err, &uf) || uf.Status != 503 || uf.Code != apierror.CodeGitHubUnavailable {
		t.Fatalf("err = %#v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "content larger than the read limit") || !strings.Contains(out, pdItem1) {
		t.Errorf("log = %s", out)
	}
}

func TestContent_CachedEntryNotServedOnceLinkIsNotActive(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	const u = "https://github.com/user-attachments/assets/aaaa"
	e.eng.raw.Body = strp("see " + u)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.svc.ContainsAssetURL(context.Background(), pdItem1, u); err != nil || !ok {
		t.Fatalf("active: ok=%v err=%v", ok, err)
	}
	e.repo.mu.Lock()
	e.repo.link.LinkState = "DELETED"
	e.repo.mu.Unlock()
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != apierror.CodeLinkNotActive {
		t.Fatalf("err = %#v, want 409 link_not_active", err)
	}
	if ok, err := e.svc.ContainsAssetURL(context.Background(), pdItem1, u); err != nil || ok {
		t.Fatalf("inactive: ok=%v err=%v, want false", ok, err)
	}
	if n := e.eng.calls.Load(); n != 1 {
		t.Errorf("calls = %d, want 1", n)
	}
}

func TestContainsBoundedURL(t *testing.T) {
	const u = "https://github.com/user-attachments/assets/aaaa"
	const signed = "https://private-user-images.githubusercontent.com/1/x.png?jwt=a&b=c"
	for _, tc := range []struct {
		name, text, url string
		want            bool
	}{
		{"markdown image", "![x](" + u + ")", u, true},
		{"html img", `<img src="` + u + `" width="3">`, u, true},
		{"html img single quote", `<img src='` + u + `'>`, u, true},
		{"bare at end", "see " + u, u, true},
		{"bare then space", u + " more", u, true},
		{"bare then newline", u + "\nmore", u, true},
		{"bracket", "[" + u + "]", u, true},
		{"angle", "<" + u + ">", u, true},
		{"backtick", "`" + u + "`", u, true},
		{"backslash", u + `\n`, u, true},
		{"prefix of a longer url", u + "b", u, false},
		{"suffix .evil", u + ".evil", u, false},
		{"longer path", u + "/more", u, false},
		{"query continues", u + "?x=1", u, false},
		{"punctuation continues", u + ".", u, false},
		{"second occurrence is exact", u + "x and " + u + ")", u, true},
		{"only a longer one among several", u + "x and " + u + "y", u, false},
		{"amp form", `<img src="` + strings.ReplaceAll(signed, "&", "&amp;") + `">`, strings.ReplaceAll(signed, "&", "&amp;"), true},
		{"amp form at end", strings.ReplaceAll(signed, "&", "&amp;"), strings.ReplaceAll(signed, "&", "&amp;"), true},
		{"amp form continues", strings.ReplaceAll(signed, "&", "&amp;") + "z", strings.ReplaceAll(signed, "&", "&amp;"), false},
		{"empty url", "anything", "", false},
		{"absent", "nothing", u, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := containsBoundedURL(tc.text, tc.url); got != tc.want {
				t.Errorf("containsBoundedURL(%q, %q) = %v, want %v", tc.text, tc.url, got, tc.want)
			}
		})
	}
}

func TestContent_ContainsAssetURLRefusesALongerURL(t *testing.T) {
	const u = "https://github.com/user-attachments/assets/aaaa.png"
	e := newContentEnv(time.Hour, 10)
	e.eng.raw.Body = strp("img " + u + ".evil")
	e.eng.raw.Comments = nil
	if ok, err := e.svc.ContainsAssetURL(context.Background(), pdItem1, u); err != nil || ok {
		t.Fatalf("ok=%v err=%v, want refused", ok, err)
	}
}

func TestProductDiscussionCommentBody_AttributionRoundTrip(t *testing.T) {
	names := []string{"Ann Lee", "", "   ", "***", "a*b", "line\nbreak", "ann@example.com", "\r\n"}
	texts := []string{
		"plain", "two\n\nparagraphs", "crlf one\r\ncrlf two", "**bold** start", "**Bob** (CS) wrote:\n\nnested",
		"\r\nleading crlf", "trailing\r\n",
	}
	for _, n := range names {
		for _, txt := range texts {
			body := productDiscussionCommentBody(n, txt)
			if strings.HasPrefix(body, "****") {
				t.Errorf("name %q: empty attribution %q", n, body)
			}
			if got := stripPortalAttribution(body); got != txt {
				t.Errorf("name %q text %q: round trip gave %q", n, txt, got)
			}
		}
	}
	if got := productDiscussionCommentBody("", "x"); !strings.HasPrefix(got, "**CS** ") {
		t.Errorf("empty name: %q", got)
	}
	// GitHub may hand the same body back with CRLF line ends.
	crlf := "**Ann Lee** " + productDiscussionCommentNote + "\r\n\r\nhello"
	if got := stripPortalAttribution(crlf); got != "hello" {
		t.Errorf("crlf body: %q", got)
	}
}
