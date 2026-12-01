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
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type fakeContentEng struct {
	calls   atomic.Int32
	raw     engineeringentity.IssueContent
	err     error
	gate    chan struct{} // when set, a call waits for it to close
	started chan struct{} // when set, receives one value per call
	gotOrg  string
	gotRepo string
	gotNum  int
	gotN    int
	panicOn any // when set, a call panics with it
}

func (f *fakeContentEng) GetIssueContent(ctx context.Context, org, owner, repo string, number, comments int) (engineeringentity.IssueContent, error) {
	f.calls.Add(1)
	if f.panicOn != nil {
		panic(f.panicOn)
	}
	f.gotOrg, f.gotRepo, f.gotNum, f.gotN = org, repo, number, comments
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return engineeringentity.IssueContent{}, ctx.Err()
		}
	}
	return f.raw, f.err
}

type fakeContentRepo struct {
	mu       sync.Mutex
	link     repository.ProductDiscussionContentLink
	linkErr  error
	refs     []repository.PortalCommentRef
	refsErr  error
	refReads int
	// clock and skew make the "database clock": the fake Go clock plus skew.
	clock *fakeClock
	skew  time.Duration
}

// dbNow is the database's clock_timestamp() as the fake sees it.
func (r *fakeContentRepo) dbNow() time.Time {
	if r.clock == nil {
		return time.Time{}
	}
	return r.clock.now().Add(r.skew)
}

func (r *fakeContentRepo) ContentLink(context.Context, string) (repository.ProductDiscussionContentLink, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.link
	l.DBNow = r.dbNow()
	return l, r.linkErr
}

func (r *fakeContentRepo) PortalComments(context.Context, string) ([]repository.PortalCommentRef, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refReads++
	return r.refs, r.refsErr
}

func (r *fakeContentRepo) setChanged(t time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.link.ContentChangedOn = &t
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

var contentT0 = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

func contentRaw() engineeringentity.IssueContent {
	return engineeringentity.IssueContent{
		Body:          strp("Details\n\nProduct : Gateway\nUpdate level : U12"),
		UpdatedOn:     contentT0,
		CommentsTotal: 2,
		Comments: []engineeringentity.IssueContentComment{
			{ID: 11, Body: "from github", CreatedOn: contentT0, AuthorLogin: strp("octo")},
			{ID: 12, Body: "**Ann Lee** (CS) wrote:\n\nplease look", CreatedOn: contentT0.Add(time.Minute), AuthorLogin: strp("portal-bot")},
		},
	}
}

type contentEnv struct {
	svc   *productDiscussionContentService
	eng   *fakeContentEng
	repo  *fakeContentRepo
	clock *fakeClock
}

func newContentEnv(ttl time.Duration, capacity int) *contentEnv {
	eng := &fakeContentEng{raw: contentRaw()}
	repo := &fakeContentRepo{
		link: repository.ProductDiscussionContentLink{WorkItemID: pdItem1, Owner: "example-org", Repository: "is", IssueNumber: 42, LinkState: "ACTIVE"},
		refs: []repository.PortalCommentRef{{GitHubCommentID: 12, CommandID: "cmd-1", RequestedBy: "ann@example.com"}},
	}
	clock := &fakeClock{t: contentT0.Add(time.Hour)}
	repo.clock = clock
	return &contentEnv{svc: newProductDiscussionContentService(eng, repo, internalAccess{}, ttl, clock.now, capacity), eng: eng, repo: repo, clock: clock}
}

func TestContent_BuildsPortalAndGitHubComments(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil {
		t.Fatal(err)
	}
	if e.eng.gotOrg != "example-org" || e.eng.gotRepo != "is" || e.eng.gotNum != 42 || e.eng.gotN != 100 {
		t.Errorf("upstream args %+v", e.eng)
	}
	if got.Description == nil || !strings.HasPrefix(*got.Description, "Details") {
		t.Fatalf("description %v", got.Description)
	}
	if got.IssueInfo == nil || got.IssueInfo.Product == nil || *got.IssueInfo.Product != "Gateway" || *got.IssueInfo.UpdateLevel != "U12" {
		t.Errorf("issueInfo %+v", got.IssueInfo)
	}
	if len(got.Conversation) != 2 || got.ConversationTotal != 2 || got.ConversationTruncated || got.Stale {
		t.Fatalf("conversation %+v total=%d truncated=%v stale=%v", got.Conversation, got.ConversationTotal, got.ConversationTruncated, got.Stale)
	}
	gh, portal := got.Conversation[0], got.Conversation[1]
	if gh.Origin != "GITHUB" || gh.Body != "from github" || gh.Author != nil || gh.CommandID != nil || gh.AuthorLogin == nil || *gh.AuthorLogin != "octo" {
		t.Errorf("github comment %+v", gh)
	}
	if portal.Origin != "PORTAL" || portal.Body != "please look" || portal.Author == nil || *portal.Author != "ann@example.com" ||
		portal.CommandID == nil || *portal.CommandID != "cmd-1" || portal.AuthorLogin == nil || *portal.AuthorLogin != "portal-bot" {
		t.Errorf("portal comment %+v", portal)
	}
	if !got.FetchedOn.Equal(e.clock.now()) {
		t.Errorf("fetchedOn %v", got.FetchedOn)
	}
}

func TestContent_Truncated_EmptyBody_NoComments(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	e.eng.raw = engineeringentity.IssueContent{Body: strp("  \n"), CommentsTotal: 130, Comments: nil}
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != nil || got.IssueInfo != nil {
		t.Errorf("empty body: description=%v info=%v, want nil", got.Description, got.IssueInfo)
	}
	if got.Conversation == nil || len(got.Conversation) != 0 || !got.ConversationTruncated || got.ConversationTotal != 130 {
		t.Errorf("conversation %#v truncated=%v total=%d", got.Conversation, got.ConversationTruncated, got.ConversationTotal)
	}
	e.eng.raw = engineeringentity.IssueContent{}
	e.repo.setChanged(e.clock.now()) // force a re-read
	got, err = e.svc.Content(pwCtx(), pdItem1)
	if err != nil || got.Description != nil || got.ConversationTruncated {
		t.Errorf("nil body: %+v err=%v", got, err)
	}
}

func TestContent_CacheHitWithinTTL(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	for i := 0; i < 2; i++ {
		if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
			t.Fatal(err)
		}
		e.clock.add(10 * time.Second)
	}
	if n := e.eng.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
}

func TestContent_MissAfterTTL(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	_, _ = e.svc.Content(pwCtx(), pdItem1)
	e.clock.add(time.Minute)
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil || e.eng.calls.Load() != 2 {
		t.Fatalf("calls=%d err=%v, want 2", e.eng.calls.Load(), err)
	}
	if got.Stale {
		t.Error("fresh read marked stale")
	}
}

func TestContent_MissWhenContentChangedAfterFetch(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	_, _ = e.svc.Content(pwCtx(), pdItem1)
	e.clock.add(time.Second)
	e.repo.setChanged(e.clock.now()) // a webhook or a delivery landed after the read
	e.clock.add(time.Second)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil || e.eng.calls.Load() != 2 {
		t.Fatalf("calls=%d err=%v, want 2", e.eng.calls.Load(), err)
	}
	// The re-read is after the change, so it is served again.
	e.clock.add(time.Second)
	if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil || e.eng.calls.Load() != 2 {
		t.Fatalf("calls=%d err=%v, want still 2", e.eng.calls.Load(), err)
	}
	// A change older than the read does not evict.
	e.repo.setChanged(e.clock.now().Add(-time.Hour))
	if _, _ = e.svc.Content(pwCtx(), pdItem1); e.eng.calls.Load() != 2 {
		t.Fatalf("calls=%d, an older change must not evict", e.eng.calls.Load())
	}
}

func TestContent_TTLZeroDisablesCacheAndStaleFallback(t *testing.T) {
	e := newContentEnv(0, 10)
	for i := 0; i < 2; i++ {
		if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
			t.Fatal(err)
		}
	}
	if e.eng.calls.Load() != 2 {
		t.Fatalf("calls=%d, want 2", e.eng.calls.Load())
	}
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var uf *UpstreamFailureError
	if !errors.As(err, &uf) || uf.Status != 503 || uf.Code != apierror.CodeGitHubUnavailable {
		t.Fatalf("err = %v, want 503 github_unavailable (no stale copy with TTL 0)", err)
	}
}

func TestContent_LRUEviction(t *testing.T) {
	e := newContentEnv(time.Hour, 2)
	read := func(id string) {
		t.Helper()
		e.repo.mu.Lock()
		e.repo.link.WorkItemID = id
		e.repo.mu.Unlock()
		if _, err := e.svc.Content(pwCtx(), pdItem1); err != nil {
			t.Fatal(err)
		}
	}
	read("a")
	read("b")
	read("a") // a is now the most recent
	read("c") // evicts b
	if n := e.eng.calls.Load(); n != 3 {
		t.Fatalf("calls=%d, want 3", n)
	}
	read("a")
	read("c")
	if n := e.eng.calls.Load(); n != 3 {
		t.Fatalf("a and c should be cached, calls=%d", n)
	}
	read("b")
	if n := e.eng.calls.Load(); n != 4 {
		t.Fatalf("b was evicted, calls=%d, want 4", n)
	}
	if len(e.svc.items) != 2 || e.svc.lru.Len() != 2 {
		t.Errorf("cache holds %d entries, want 2", len(e.svc.items))
	}
}

func TestContent_SingleFlight(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	e.eng.gate = make(chan struct{})
	e.eng.started = make(chan struct{}, 50)
	const n = 20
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
	<-e.eng.started // the one upstream call is running
	time.Sleep(50 * time.Millisecond)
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
}

func TestContent_CallerCancelDoesNotFailOthersOrCache(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	e.eng.gate = make(chan struct{})
	e.eng.started = make(chan struct{}, 5)
	ctx, cancel := context.WithCancel(pwCtx())
	res := make(chan error, 1)
	go func() { _, err := e.svc.Content(ctx, pdItem1); res <- err }()
	<-e.eng.started
	cancel()
	if err := <-res; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	close(e.eng.gate) // the call finishes for whoever asks next
	deadline := time.Now().Add(2 * time.Second)
	for {
		e.svc.mu.Lock()
		done := len(e.svc.flights) == 0
		e.svc.mu.Unlock()
		if done || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil || got.Stale {
		t.Fatalf("err=%v stale=%v", err, got.Stale)
	}
}

func TestContent_CancelledContextIsNotStale(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	_, _ = e.svc.Content(pwCtx(), pdItem1)
	e.clock.add(time.Hour) // expired entry exists
	e.eng.gate = make(chan struct{})
	e.eng.started = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(pwCtx())
	res := make(chan error, 1)
	go func() { _, err := e.svc.Content(ctx, pdItem1); res <- err }()
	<-e.eng.started
	cancel()
	if err := <-res; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled, not a stale copy", err)
	}
	close(e.eng.gate)
}

func TestContent_UpstreamFailureServesStaleEntry(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	first, _ := e.svc.Content(pwCtx(), pdItem1)
	e.clock.add(time.Hour)
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	got, err := e.svc.Content(pwCtx(), pdItem1)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Stale || !got.FetchedOn.Equal(first.FetchedOn) || len(got.Conversation) != 2 {
		t.Fatalf("stale=%v fetchedOn=%v want %v", got.Stale, got.FetchedOn, first.FetchedOn)
	}
	// An entry older than content_changed_on is served stale too.
	e.repo.setChanged(e.clock.now())
	got, err = e.svc.Content(pwCtx(), pdItem1)
	if err != nil || !got.Stale || !got.FetchedOn.Equal(first.FetchedOn) {
		t.Fatalf("err=%v stale=%v fetchedOn=%v", err, got.Stale, got.FetchedOn)
	}
	// GitHub back: fresh again, once the remembered failure has passed.
	e.eng.err = nil
	e.clock.add(contentFailureTTL + time.Second)
	got, err = e.svc.Content(pwCtx(), pdItem1)
	if err != nil || got.Stale || !got.FetchedOn.After(first.FetchedOn) {
		t.Fatalf("err=%v stale=%v fetchedOn=%v", err, got.Stale, got.FetchedOn)
	}
}

func TestContent_UpstreamFailureWithoutEntry(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	e.eng.err = &engineeringentity.Error{StatusCode: http.StatusTooManyRequests, RetryAfter: 42 * time.Second, Message: "x"}
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var uf *UpstreamFailureError
	if !errors.As(err, &uf) || uf.Status != 503 || uf.Code != "github_unavailable" || uf.RetryAfter != 42*time.Second {
		t.Fatalf("err = %#v", err)
	}
	e.clock.add(43 * time.Second) // the remembered rate limit has passed
	e.eng.err = errors.New("connection reset")
	_, err = e.svc.Content(pwCtx(), pdItem1)
	if !errors.As(err, &uf) || uf.Status != 503 || uf.RetryAfter != 0 {
		t.Fatalf("err = %#v", err)
	}
	if strings.Contains(uf.Msg, "connection") {
		t.Error("upstream words leaked into the message")
	}
}

func TestContent_Upstream404DropsEntry(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	_, _ = e.svc.Content(pwCtx(), pdItem1)
	e.clock.add(time.Hour)
	e.eng.err = &engineeringentity.Error{StatusCode: 404, GitHubStatus: 404, Message: "x"}
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var nf *apierror.NotFoundError
	if !errors.As(err, &nf) || nf.Code != apierror.CodeGitHubIssueNotFound {
		t.Fatalf("err = %#v, want 404 github_issue_not_found", err)
	}
	if len(e.svc.items) != 0 {
		t.Error("entry not dropped")
	}
	// With the entry gone, a later outage has no stale copy to serve.
	e.clock.add(contentFailureTTL + time.Second)
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	var uf *UpstreamFailureError
	if _, err = e.svc.Content(pwCtx(), pdItem1); !errors.As(err, &uf) {
		t.Fatalf("err = %v, want 503", err)
	}
}

func TestContent_LinkNotActive(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	e.repo.link.LinkState = "DELETED"
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != "link_not_active" || !strings.Contains(ce.Msg, "DELETED") {
		t.Fatalf("err = %#v", err)
	}
	if e.eng.calls.Load() != 0 {
		t.Error("GitHub was called for an inactive link")
	}
}

func TestContent_CallerAndIDChecks(t *testing.T) {
	e := newContentEnv(time.Minute, 10)
	e.svc.access = customerAccess{}
	_, err := e.svc.Content(pwCtx(), pdItem1)
	var fe *apierror.ForbiddenError
	if !errors.As(err, &fe) || e.eng.calls.Load() != 0 {
		t.Fatalf("err = %v calls=%d, want 403 and no read", err, e.eng.calls.Load())
	}
	e.svc.access = internalAccess{}
	var ve *apierror.ValidationError
	if _, err = e.svc.Content(pwCtx(), "nope"); !errors.As(err, &ve) {
		t.Fatalf("err = %v, want 400", err)
	}
	e.repo.linkErr = &apierror.NotFoundError{Msg: "product discussion not found"}
	var nf *apierror.NotFoundError
	if _, err = e.svc.Content(pwCtx(), pdItem1); !errors.As(err, &nf) {
		t.Fatalf("err = %v, want 404", err)
	}
}

func TestContent_PortalCommandsReadOncePerFetch(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	_, _ = e.svc.Content(pwCtx(), pdItem1)
	_, _ = e.svc.Content(pwCtx(), pdItem1)
	if e.repo.refReads != 1 {
		t.Errorf("command reads = %d, want 1 per fetch", e.repo.refReads)
	}
}

func TestContent_AttributionNotStaleAfterDelivery(t *testing.T) {
	e := newContentEnv(time.Hour, 10)
	e.repo.refs = nil // the comment is on GitHub but its command is not yet delivered
	got, _ := e.svc.Content(pwCtx(), pdItem1)
	if got.Conversation[1].Origin != "GITHUB" {
		t.Fatalf("origin = %s", got.Conversation[1].Origin)
	}
	// Delivery records the comment id and stamps content_changed_on.
	e.clock.add(time.Second)
	e.repo.refs = []repository.PortalCommentRef{{GitHubCommentID: 12, CommandID: "cmd-1", RequestedBy: "ann@example.com"}}
	e.repo.setChanged(e.clock.now())
	got, _ = e.svc.Content(pwCtx(), pdItem1)
	if got.Conversation[1].Origin != "PORTAL" || got.Conversation[1].Body != "please look" {
		t.Fatalf("after delivery: %+v", got.Conversation[1])
	}
}

func TestContent_ContainsAssetURL(t *testing.T) {
	const inBody = "https://github.com/user-attachments/assets/aaaa"
	const inComment = "https://github.com/user-attachments/assets/bbbb"
	const inAmp = "https://private-user-images.githubusercontent.com/1/x.png?jwt=a&amp;b=c"
	e := newContentEnv(time.Hour, 10)
	e.eng.raw.Body = strp("see <img src=\"" + inBody + "\"> and " + inAmp)
	e.eng.raw.Comments = []engineeringentity.IssueContentComment{
		{ID: 12, Body: "**Ann Lee** (CS) wrote:\n\n" + inComment},
	}
	for _, u := range []string{inBody, inComment, inAmp} {
		ok, err := e.svc.ContainsAssetURL(context.Background(), pdItem1, u)
		if err != nil || !ok {
			t.Errorf("%s: ok=%v err=%v", u, ok, err)
		}
	}
	ok, err := e.svc.ContainsAssetURL(context.Background(), pdItem1, "https://github.com/user-attachments/assets/zzzz")
	if err != nil || ok {
		t.Errorf("absent: ok=%v err=%v", ok, err)
	}
	if n := e.eng.calls.Load(); n != 1 {
		t.Errorf("upstream calls = %d, want 1 (cached)", n)
	}
	// An expired entry is acceptable when GitHub is down.
	e.clock.add(2 * time.Hour)
	e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	if ok, err = e.svc.ContainsAssetURL(context.Background(), pdItem1, inBody); err != nil || !ok {
		t.Errorf("stale: ok=%v err=%v", ok, err)
	}
	// Nothing cached and GitHub down: 503, not 404.
	e2 := newContentEnv(time.Hour, 10)
	e2.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
	var uf *UpstreamFailureError
	if _, err = e2.svc.ContainsAssetURL(context.Background(), pdItem1, inBody); !errors.As(err, &uf) || uf.Status != 503 {
		t.Errorf("err = %v, want 503", err)
	}
	// An inactive link shows nothing.
	e2.repo.link.LinkState = "DELETED"
	if ok, err = e2.svc.ContainsAssetURL(context.Background(), pdItem1, inBody); ok || err != nil {
		t.Errorf("inactive: ok=%v err=%v", ok, err)
	}
}

// The asset proxy asks the live content: a URL in the description, in a comment (as
// GitHub holds it, attribution line included) or in its &amp; form is served; an absent
// one is a 404; content that cannot be loaded is a 503.
func TestProductDiscussionAsset_AuthorisedByLiveContent(t *testing.T) {
	const inBody = "https://github.com/user-attachments/assets/" + assetUUID
	const inComment = "https://github.com/user-attachments/assets/11111111-1111-4111-8111-111111111111"
	const signed = "https://private-user-images.githubusercontent.com/1/2-" + assetUUID + ".png?jwt=a&b=c"
	run := func(t *testing.T, content *contentEnv, u string) (*fakeAssetEng, error) {
		t.Helper()
		eng := &fakeAssetEng{asset: engineeringentity.IssueAsset{Body: &closeTracker{Reader: strings.NewReader("x")}, Size: 1}}
		svc := NewProductDiscussionAssetServiceWithContent(eng, &fakePDRepo{}, internalAccess{}, content.svc)
		a, err := svc.GetGitHubAsset(pwCtx(), pdItem1, u)
		if err == nil {
			_ = a.Body.Close()
		}
		return eng, err
	}
	mk := func() *contentEnv {
		e := newContentEnv(time.Hour, 10)
		e.eng.raw.Body = strp("img " + inBody + " and <img src=\"" + strings.ReplaceAll(signed, "&", "&amp;") + "\">")
		e.eng.raw.Comments = []engineeringentity.IssueContentComment{{ID: 12, Body: "**Ann** (CS) wrote:\n\n" + inComment}}
		return e
	}
	for name, u := range map[string]string{"description": inBody, "comment": inComment, "amp-escaped form": signed} {
		t.Run(name, func(t *testing.T) {
			eng, err := run(t, mk(), u)
			if err != nil || eng.calls != 1 {
				t.Fatalf("err=%v calls=%d, want served", err, eng.calls)
			}
		})
	}
	t.Run("absent", func(t *testing.T) {
		eng, err := run(t, mk(), "https://github.com/user-attachments/assets/22222222-2222-4222-8222-222222222222")
		var nf *apierror.NotFoundError
		if !errors.As(err, &nf) || eng.calls != 0 {
			t.Fatalf("err=%v calls=%d, want 404 and no fetch", err, eng.calls)
		}
	})
	t.Run("content unavailable", func(t *testing.T) {
		e := mk()
		e.eng.err = &engineeringentity.Error{StatusCode: 502, Message: "x"}
		eng, err := run(t, e, inBody)
		var uf *UpstreamFailureError
		if !errors.As(err, &uf) || uf.Status != 503 || uf.Code != "github_unavailable" || eng.calls != 0 {
			t.Fatalf("err=%v calls=%d, want 503 github_unavailable", err, eng.calls)
		}
	})
}
