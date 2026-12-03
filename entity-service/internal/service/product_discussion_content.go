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
	"container/list"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

const (
	contentCommentsWanted  = 100
	contentCacheCapacity   = 500
	contentUpstreamTimeout = 20 * time.Second // under the 60 s request timeout
	// contentRateLimitWarnBelow is the GitHub rate limit remainder under which a read logs a WARN.
	contentRateLimitWarnBelow = 500

	// The cache's memory and staleness bounds. Sizes count the bytes of the issue body
	// and the comment bodies of an entry.
	contentCacheMaxTotalBytes = 64 << 20 // least recently used entries go until the total fits
	contentCacheMaxEntryBytes = 4 << 20  // a larger read is served but never cached (no stale copy)
	contentStaleMaxAge        = 24 * time.Hour
	// contentRetryAfterMax bounds the Retry-After handed to a caller, in seconds.
	contentRetryAfterMax = 3600

	// The limits on upstream reads (page views must not multiply GitHub calls):
	//   - a failed read is remembered per work item for contentFailureTTL, or for the
	//     upstream Retry-After (clamped to 1..contentFailureRetryMax seconds) when GitHub
	//     was rate limiting; further requests for it are answered without calling upstream.
	//     At most contentFailureCapacity failures are remembered (least recently used go).
	//   - a rate limit also pauses every content read, for any work item, until its
	//     Retry-After has passed.
	//   - at most contentMaxFlights upstream reads run at once in the process; a request
	//     that would start one more waits up to contentSlotWait for a slot, then gets 503
	//     with Retry-After contentBusyRetryAfter.
	contentFailureTTL      = 15 * time.Second
	contentFailureRetryMax = 300 * time.Second
	contentFailureCapacity = 1000
	contentMaxFlights      = 8
	contentSlotWait        = 2 * time.Second
	contentBusyRetryAfter  = 2 * time.Second

	msgGitHubContentUnavailable = "The discussion content could not be loaded from GitHub."
	msgGitHubContentRateLimited = "GitHub is rate limiting requests; try again later."
	msgGitHubIssueGone          = "The GitHub issue no longer exists."
	msgContentLinkNotActive     = "The GitHub issue is not linked to this product discussion (link state %s); its content cannot be read."
)

// ProductDiscussionContentService reads a product discussion's issue body and
// conversation live from GitHub. CSM stores none of it: a small in-memory cache per
// process keeps the last reads.
type ProductDiscussionContentService interface {
	Content(ctx context.Context, id string) (domain.ProductDiscussionContent, error)
	// ContainsAssetURL implements discussionContentSource for the asset proxy: it is
	// true when the URL occurs in the issue body or any conversation comment, as
	// GitHub holds them (before the portal's attribution line is removed). A stale
	// copy is accepted; no caller check (the asset service makes it).
	ContainsAssetURL(ctx context.Context, workItemID, url string) (bool, error)
}

type productDiscussionContentEngineering interface {
	GetIssueContent(ctx context.Context, org, owner, repo string, number, comments int) (engineeringentity.IssueContent, error)
}

// contentEntry is one cached read. It keeps what GitHub answered (the asset check
// needs the bodies as they are) and which comments were the portal's.
type contentEntry struct {
	id  string
	raw engineeringentity.IssueContent
	// portal maps a GitHub comment id to the delivered portal command that posted it.
	portal map[int64]repository.PortalCommentRef
	// version is the database's clock_timestamp() of the link read that came before the
	// upstream call, so a change stamped while the call was running still invalidates
	// the entry. It is compared with github_issue_link.content_changed_on, both read
	// from the database's clock; the app's clock is never compared with either. It is
	// also the fetchedOn shown to the caller.
	version time.Time
	// storedOn is when the entry was cached, by the app's clock (monotonic reading
	// kept), for the TTL and the stale limit.
	storedOn time.Time
	size     int // body bytes: description plus comment bodies
}

// contentFlight is the one upstream call in progress for a work item.
type contentFlight struct {
	version time.Time // the database instant its link read was taken at
	done    chan struct{}
	entry   *contentEntry
	err     error
}

// contentFailure is one remembered failed upstream read.
type contentFailure struct {
	id          string
	until       time.Time
	err         error // what the upstream read returned
	rateLimited bool
}

// contentRememberedError is returned by fetch for a work item whose failure is
// remembered: no upstream call was made.
type contentRememberedError struct {
	f         *contentFailure
	remaining time.Duration
}

func (e *contentRememberedError) Error() string {
	return "product discussion content: failure remembered"
}

// contentPausedError is returned by fetch while a GitHub rate limit pauses all reads.
type contentPausedError struct{ remaining time.Duration }

func (e *contentPausedError) Error() string {
	return "product discussion content: paused by a GitHub rate limit"
}

// errContentBusy: every upstream read slot stayed taken for contentSlotWait.
var errContentBusy = errors.New("product discussion content: too many upstream reads in progress")

// contentDBError marks a database failure inside a read, which is not GitHub's.
type contentDBError struct{ err error }

func (e *contentDBError) Error() string { return e.err.Error() }
func (e *contentDBError) Unwrap() error { return e.err }

type productDiscussionContentService struct {
	eng    productDiscussionContentEngineering
	repo   repository.ProductDiscussionContentRepository
	access AccessService
	ttl    time.Duration // 0: no cache
	now    func() time.Time
	cap    int

	maxTotalBytes int
	maxEntryBytes int

	mu         sync.Mutex
	lru        *list.List // of *contentEntry, most recently used first
	items      map[string]*list.Element
	totalBytes int
	flights    map[string]*contentFlight

	// Failure memory (bounded LRU), the rate-limit pause and the upstream read slots.
	failLRU    *list.List // of *contentFailure, most recently used first
	failItems  map[string]*list.Element
	failCap    int
	pauseUntil time.Time
	slots      chan struct{} // one token per running upstream read
	slotWait   time.Duration
}

// NewProductDiscussionContentService constructs the service. ttl is how long a cached
// read is served; 0 turns the cache off.
func NewProductDiscussionContentService(eng productDiscussionContentEngineering, repo repository.ProductDiscussionContentRepository, access AccessService, ttl time.Duration) ProductDiscussionContentService {
	return newProductDiscussionContentService(eng, repo, access, ttl, time.Now, contentCacheCapacity)
}

func newProductDiscussionContentService(eng productDiscussionContentEngineering, repo repository.ProductDiscussionContentRepository, access AccessService, ttl time.Duration, now func() time.Time, capacity int) *productDiscussionContentService {
	if ttl < 0 {
		ttl = 0
	}
	return &productDiscussionContentService{
		eng: eng, repo: repo, access: access, ttl: ttl, now: now, cap: capacity,
		maxTotalBytes: contentCacheMaxTotalBytes, maxEntryBytes: contentCacheMaxEntryBytes,
		lru: list.New(), items: map[string]*list.Element{}, flights: map[string]*contentFlight{},
		failLRU: list.New(), failItems: map[string]*list.Element{}, failCap: contentFailureCapacity,
		slots: make(chan struct{}, contentMaxFlights), slotWait: contentSlotWait,
	}
}

func (s *productDiscussionContentService) Content(ctx context.Context, id string) (domain.ProductDiscussionContent, error) {
	if err := RequireInternalCaller(ctx, s.access, productWorkItemForbidden); err != nil {
		return domain.ProductDiscussionContent{}, err
	}
	if !validate.IsUUID(id) {
		return domain.ProductDiscussionContent{}, &apierror.ValidationError{Msg: fmt.Sprintf("id contains invalid UUID: %q", id)}
	}
	link, err := s.repo.ContentLink(ctx, id)
	if err != nil {
		return domain.ProductDiscussionContent{}, err
	}
	if link.LinkState != "ACTIVE" {
		return domain.ProductDiscussionContent{}, &apierror.ConflictError{
			Msg: fmt.Sprintf(msgContentLinkNotActive, link.LinkState), Code: apierror.CodeLinkNotActive}
	}
	e, stale, err := s.load(ctx, link)
	if err != nil {
		return domain.ProductDiscussionContent{}, err
	}
	return buildProductDiscussionContent(e, stale), nil
}

func (s *productDiscussionContentService) ContainsAssetURL(ctx context.Context, workItemID, url string) (bool, error) {
	link, err := s.repo.ContentLink(ctx, workItemID)
	if err != nil {
		return false, err
	}
	if link.LinkState != "ACTIVE" {
		return false, nil
	}
	e, _, err := s.load(ctx, link)
	if err != nil {
		return false, err
	}
	if e.raw.Body != nil && containsBoundedURL(*e.raw.Body, url) {
		return true, nil
	}
	for _, c := range e.raw.Comments {
		if containsBoundedURL(c.Body, url) {
			return true, nil
		}
	}
	return false, nil
}

// containsBoundedURL is true when text holds the URL as a whole: some occurrence is
// followed by the end of the text or by a character that cannot continue a URL in
// Markdown or HTML (white space, ) ] > < " ' ` or a backslash). Without that, a URL
// that is a prefix of a longer one (or of "a.png.evil") would be authorised by it.
// Later occurrences are tried when an earlier one is cut short. The caller passes
// the "&amp;" form as its own URL; its boundary is the character after the whole
// escaped URL.
func containsBoundedURL(text, url string) bool {
	if url == "" {
		return false
	}
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], url)
		if i < 0 {
			return false
		}
		end := from + i + len(url)
		if end == len(text) {
			return true
		}
		r, _ := utf8.DecodeRuneInString(text[end:])
		if unicode.IsSpace(r) || strings.ContainsRune(")]><\"'`\\", r) {
			return true
		}
		from += i + 1
	}
	return false
}

// load returns the content entry for the link: from the cache while it is fresh,
// otherwise from GitHub. stale is true when GitHub failed and an older entry is served.
func (s *productDiscussionContentService) load(ctx context.Context, link repository.ProductDiscussionContentLink) (e *contentEntry, stale bool, err error) {
	id := link.WorkItemID
	if s.ttl > 0 {
		s.mu.Lock()
		hit := s.freshLocked(id, link)
		s.mu.Unlock()
		if hit != nil {
			slog.DebugContext(ctx, "product discussion content: cache hit", "workItemId", id)
			return hit, false, nil
		}
	}
	e, err = s.fetch(ctx, link)
	if err == nil {
		return e, false, nil
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, false, cerr // the caller gave up: nothing to cache, nothing to fall back on
	}
	var dbErr *contentDBError
	if errors.As(err, &dbErr) {
		return nil, false, dbErr.err
	}
	return s.failed(ctx, id, err)
}

// contentGone is true only for GitHub's own 404: the engineering entity also
// answers 404 for an unknown organisation or token or a missing route, which says
// nothing about the issue.
func contentGone(ee *engineeringentity.Error) bool {
	return ee != nil && ee.StatusCode == http.StatusNotFound && ee.GitHubStatus == http.StatusNotFound
}

// failed turns a failed read into its answer: not found when GitHub says the issue is
// gone, else the stale entry, else 503. err is what fetch returned: GitHub's failure,
// or one of the answers made without an upstream call (remembered failure, pause, busy).
func (s *productDiscussionContentService) failed(ctx context.Context, id string, err error) (*contentEntry, bool, error) {
	var (
		replay      bool // answered without an upstream call
		rateLimited bool
		retryAfter  time.Duration
		rem         *contentRememberedError
		paused      *contentPausedError
	)
	switch {
	case errors.As(err, &rem):
		// The same answer as the failed read gave: a Retry-After only for a rate limit, as
		// many seconds as are left.
		err, replay, rateLimited = rem.f.err, true, rem.f.rateLimited
		if rateLimited {
			retryAfter = rem.remaining
		}
	case errors.As(err, &paused):
		replay, rateLimited, retryAfter = true, true, paused.remaining
	case errors.Is(err, errContentBusy):
		replay, retryAfter = true, contentBusyRetryAfter
	}
	var ee *engineeringentity.Error
	errors.As(err, &ee)
	if !replay && ee != nil && contentRateLimited(ee) {
		rateLimited, retryAfter = true, clampRetryAfter(ee.RetryAfter)
	}
	logf := slog.WarnContext
	if replay {
		logf = slog.DebugContext
	}
	if contentGone(ee) {
		s.drop(id)
		slog.InfoContext(ctx, "product discussion content: issue not found on GitHub", "workItemId", id)
		return nil, false, &apierror.NotFoundError{Msg: msgGitHubIssueGone, Code: apierror.CodeGitHubIssueNotFound}
	}
	if ee != nil && ee.ResponseTooLarge && !replay {
		// The read fails for as long as the issue is this big; say so once, plainly.
		slog.WarnContext(ctx, "product discussion content: content larger than the read limit", "workItemId", id)
	}
	if s.ttl > 0 {
		s.mu.Lock()
		old := s.peekLocked(id)
		s.mu.Unlock()
		if old != nil {
			logf(ctx, "product discussion content: GitHub read failed, serving the earlier copy", "workItemId", id, "cache", "stale", "err", err)
			return old, true, nil
		}
	}
	logf(ctx, "product discussion content: GitHub read failed", "workItemId", id, "err", err)
	out := &UpstreamFailureError{Status: http.StatusServiceUnavailable, Msg: msgGitHubContentUnavailable, Code: apierror.CodeGitHubUnavailable, RetryAfter: retryAfter}
	if rateLimited {
		out.Msg = msgGitHubContentRateLimited
	}
	return nil, false, out
}

// remainingRetry is how long until t in whole seconds, at least one second.
func remainingRetry(t, now time.Time) time.Duration {
	d := t.Sub(now)
	if d <= time.Second {
		return time.Second
	}
	return (d + time.Second - 1) / time.Second * time.Second
}

// failureWindow is how long a failed read is remembered.
func failureWindow(err error) (d time.Duration, rateLimited bool) {
	var ee *engineeringentity.Error
	if errors.As(err, &ee) && contentRateLimited(ee) {
		if ee.RetryAfter <= 0 {
			return contentFailureTTL, true // rate limited with no Retry-After
		}
		d = ee.RetryAfter
		if d > contentFailureRetryMax {
			d = contentFailureRetryMax
		}
		if d < time.Second {
			d = time.Second
		}
		return d, true
	}
	return contentFailureTTL, false
}

// recordFailureLocked remembers a failed upstream read and, for a rate limit, pauses
// every read until the Retry-After has passed. A database failure or a cancelled
// context is not GitHub's failure and is not remembered.
func (s *productDiscussionContentService) recordFailureLocked(id string, err error) {
	var dbErr *contentDBError
	if errors.As(err, &dbErr) || errors.Is(err, context.Canceled) {
		return
	}
	d, rl := failureWindow(err)
	until := s.now().Add(d)
	if rl && until.After(s.pauseUntil) {
		s.pauseUntil = until
	}
	f := &contentFailure{id: id, until: until, err: err, rateLimited: rl}
	if el, ok := s.failItems[id]; ok {
		el.Value = f
		s.failLRU.MoveToFront(el)
	} else {
		s.failItems[id] = s.failLRU.PushFront(f)
	}
	for s.failLRU.Len() > s.failCap && s.failLRU.Len() > 1 {
		old := s.failLRU.Remove(s.failLRU.Back()).(*contentFailure)
		delete(s.failItems, old.id)
	}
}

func (s *productDiscussionContentService) clearFailureLocked(id string) {
	if el, ok := s.failItems[id]; ok {
		s.failLRU.Remove(el)
		delete(s.failItems, id)
	}
}

// gateLocked is non-nil while no upstream read may start for the work item: its
// failure is remembered, or a rate limit pauses every read.
func (s *productDiscussionContentService) gateLocked(id string) error {
	now := s.now()
	if el, ok := s.failItems[id]; ok {
		f := el.Value.(*contentFailure)
		if now.Before(f.until) {
			s.failLRU.MoveToFront(el)
			return &contentRememberedError{f: f, remaining: remainingRetry(f.until, now)}
		}
		s.failLRU.Remove(el)
		delete(s.failItems, id)
	}
	if now.Before(s.pauseUntil) {
		return &contentPausedError{remaining: remainingRetry(s.pauseUntil, now)}
	}
	return nil
}

// acquireSlot takes one of the upstream read slots, waiting up to slotWait.
func (s *productDiscussionContentService) acquireSlot(ctx context.Context) error {
	select {
	case s.slots <- struct{}{}:
		return nil
	default:
	}
	t := time.NewTimer(s.slotWait)
	defer t.Stop()
	select {
	case s.slots <- struct{}{}:
		return nil
	case <-t.C:
		return errContentBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

// contentRateLimited is true when the failure is GitHub's rate limit: a 429, or the
// engineering entity relaying GitHub's 429, or GitHub's 403 with a Retry-After (the
// engineering entity answers 500 with GitHub's status in a header, never 429 itself).
// Retry-After means nothing for any other failure.
func contentRateLimited(ee *engineeringentity.Error) bool {
	return ee.StatusCode == http.StatusTooManyRequests || ee.GitHubStatus == http.StatusTooManyRequests ||
		(ee.GitHubStatus == http.StatusForbidden && ee.RetryAfter > 0)
}

// clampRetryAfter is d in whole seconds within 1..contentRetryAfterMax, 0 (none) when
// d is not positive.
func clampRetryAfter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	if d >= contentRetryAfterMax*time.Second {
		return contentRetryAfterMax * time.Second
	}
	secs := (d + time.Second - 1) / time.Second
	return secs * time.Second
}

// flightServes is true when the call in progress began (by the database's clock) after
// the link's last content change, so its answer includes that change.
func flightServes(f *contentFlight, link repository.ProductDiscussionContentLink) bool {
	return link.ContentChangedOn == nil || f.version.After(*link.ContentChangedOn)
}

// fetch makes the upstream call, one at a time per work item: callers that arrive
// while one is running wait for its answer. A caller whose link was stamped after the
// running call began replaces it as the flight to join with ONE follow-up call that
// every such caller shares (the older call still answers its own waiters). The call
// outlives the caller that began it, so that caller going away does not fail the
// others. With the cache off the calls are still shared; nothing is stored.
func (s *productDiscussionContentService) fetch(ctx context.Context, link repository.ProductDiscussionContentLink) (*contentEntry, error) {
	id := link.WorkItemID
	s.mu.Lock()
	hit, f, gate := s.joinLocked(id, link)
	s.mu.Unlock()
	if hit != nil {
		return hit, nil
	}
	if f != nil {
		return s.wait(ctx, f)
	}
	if gate != nil {
		return nil, gate
	}
	// A new call: it needs one of the process-wide read slots.
	if err := s.acquireSlot(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	// The wait may have been long: what was true before may not be any more.
	hit, f, gate = s.joinLocked(id, link)
	if hit != nil || f != nil || gate != nil {
		s.mu.Unlock()
		<-s.slots
		if hit != nil {
			return hit, nil
		}
		if f != nil {
			return s.wait(ctx, f)
		}
		return nil, gate
	}
	f = &contentFlight{version: link.DBNow, done: make(chan struct{})}
	s.flights[id] = f
	s.mu.Unlock()

	bg := context.WithoutCancel(ctx)
	go s.runFlight(bg, link, f)
	return s.wait(ctx, f)
}

// joinLocked decides how a read for the link goes on: from a fresh entry (a call
// that just finished may have stored one), by joining the call in progress, refused
// by the failure memory or the rate-limit pause, or none of these (start a call).
func (s *productDiscussionContentService) joinLocked(id string, link repository.ProductDiscussionContentLink) (*contentEntry, *contentFlight, error) {
	if hit := s.freshLocked(id, link); hit != nil {
		return hit, nil, nil
	}
	if f, ok := s.flights[id]; ok && flightServes(f, link) {
		return nil, f, nil
	}
	return nil, nil, s.gateLocked(id)
}

// runFlight reads upstream for the flight. A panic becomes an error for every waiter:
// the flight always ends, is always removed, and never takes the process down.
func (s *productDiscussionContentService) runFlight(ctx context.Context, link repository.ProductDiscussionContentLink, f *contentFlight) {
	id := link.WorkItemID
	var e *contentEntry
	var err error
	defer func() { <-s.slots }() // the slot fetch took; released last
	defer func() {
		if r := recover(); r != nil {
			// The type only: the value could hold issue content.
			slog.ErrorContext(ctx, "product discussion content: the read panicked", "workItemId", id, "panicType", fmt.Sprintf("%T", r))
			e, err = nil, errors.New("product discussion content read failed unexpectedly")
		}
		s.mu.Lock()
		if err == nil && e != nil {
			s.storeLocked(e)
			s.clearFailureLocked(id)
		} else if err != nil {
			s.recordFailureLocked(id, err)
		}
		if s.flights[id] == f {
			delete(s.flights, id)
		}
		f.entry, f.err = e, err
		s.mu.Unlock()
		close(f.done)
	}()
	e, err = s.upstream(ctx, link)
}

func (s *productDiscussionContentService) wait(ctx context.Context, f *contentFlight) (*contentEntry, error) {
	select {
	case <-f.done:
		return f.entry, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// upstream reads the issue from GitHub and which comments are the portal's. The
// entry's version is the database instant of the link read the caller made before.
//
// Why that instant is safe against content_changed_on: a stamp is written with the
// database's NOW(), which is the START of the stamping transaction. It orders
// correctly against a read's clock_timestamp() only because the stamping transaction
// starts after the GitHub change it records (a webhook delivery starts it on arrival,
// a portal action stamps when its command was delivered). A stamp made in a
// transaction opened BEFORE the GitHub change, and held open across it, would carry
// an instant earlier than a read that missed the change. Keep every stamping
// transaction short and started after the change.
func (s *productDiscussionContentService) upstream(ctx context.Context, link repository.ProductDiscussionContentLink) (*contentEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, contentUpstreamTimeout)
	defer cancel()
	began := time.Now()
	raw, err := s.eng.GetIssueContent(ctx, link.Owner, link.Owner, link.Repository, link.IssueNumber, contentCommentsWanted)
	elapsed := time.Since(began)
	if err != nil {
		slog.DebugContext(ctx, "product discussion content: upstream failed", "workItemId", link.WorkItemID, "durationMs", elapsed.Milliseconds())
		return nil, err
	}
	attrs := []any{"workItemId", link.WorkItemID, "cache", "miss", "durationMs", elapsed.Milliseconds()}
	if rl := raw.RateLimit; rl != nil {
		attrs = append(attrs, "rateLimitRemaining", rl.Remaining)
		if rl.Remaining < contentRateLimitWarnBelow {
			slog.WarnContext(ctx, "product discussion content: GitHub rate limit is low", attrs...)
		} else {
			slog.InfoContext(ctx, "product discussion content: read from GitHub", attrs...)
		}
	} else {
		slog.InfoContext(ctx, "product discussion content: read from GitHub", attrs...)
	}
	// Read after the upstream call: a portal comment delivered meanwhile is then
	// known as the portal's (its delivery also moves content_changed_on).
	refs, err := s.repo.PortalComments(ctx, link.WorkItemID)
	if err != nil {
		return nil, &contentDBError{err: err}
	}
	portal := make(map[int64]repository.PortalCommentRef, len(refs))
	for _, r := range refs {
		portal[r.GitHubCommentID] = r
	}
	size := 0
	if raw.Body != nil {
		size += len(*raw.Body)
	}
	for _, c := range raw.Comments {
		size += len(c.Body)
	}
	return &contentEntry{id: link.WorkItemID, raw: raw, portal: portal, version: link.DBNow, size: size}, nil
}

// freshLocked is the cached entry when it may still be served: younger than the TTL
// and read (by the database's clock) after the link's last content change.
func (s *productDiscussionContentService) freshLocked(id string, link repository.ProductDiscussionContentLink) *contentEntry {
	if s.ttl <= 0 {
		return nil
	}
	e := s.peekLocked(id)
	if e == nil {
		return nil
	}
	if s.now().Sub(e.storedOn) >= s.ttl {
		return nil
	}
	if link.ContentChangedOn != nil && !e.version.After(*link.ContentChangedOn) {
		return nil
	}
	return e
}

// peekLocked returns the entry whatever its age up to contentStaleMaxAge, and marks it
// recently used. An older entry is removed and is no entry at all.
func (s *productDiscussionContentService) peekLocked(id string) *contentEntry {
	el, ok := s.items[id]
	if !ok {
		return nil
	}
	e := el.Value.(*contentEntry)
	if s.now().Sub(e.storedOn) >= contentStaleMaxAge {
		s.removeLocked(el)
		return nil
	}
	s.lru.MoveToFront(el)
	return e
}

func (s *productDiscussionContentService) removeLocked(el *list.Element) {
	e := s.lru.Remove(el).(*contentEntry)
	delete(s.items, e.id)
	s.totalBytes -= e.size
}

func (s *productDiscussionContentService) storeLocked(e *contentEntry) {
	if s.ttl <= 0 || s.cap <= 0 {
		return
	}
	if e.size > s.maxEntryBytes {
		// Served to the caller that asked, never cached: no stale copy either.
		return
	}
	e.storedOn = s.now()
	if el, ok := s.items[e.id]; ok {
		// Never replace an entry with an older read.
		old := el.Value.(*contentEntry)
		if old.version.After(e.version) {
			s.lru.MoveToFront(el)
			return
		}
		s.totalBytes += e.size - old.size
		el.Value = e
		s.lru.MoveToFront(el)
	} else {
		s.items[e.id] = s.lru.PushFront(e)
		s.totalBytes += e.size
	}
	for s.lru.Len() > 1 && (s.lru.Len() > s.cap || s.totalBytes > s.maxTotalBytes) {
		s.removeLocked(s.lru.Back())
	}
}

func (s *productDiscussionContentService) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, ok := s.items[id]; ok {
		s.removeLocked(el)
	}
}

// buildProductDiscussionContent derives the response from a cached read.
func buildProductDiscussionContent(e *contentEntry, stale bool) domain.ProductDiscussionContent {
	out := domain.ProductDiscussionContent{
		DescriptionEditedOn: e.raw.BodyEditedOn,
		Conversation:        make([]domain.ProductDiscussionContentComment, 0, len(e.raw.Comments)),
		ConversationTotal:   e.raw.CommentsTotal,
		FetchedOn:           e.version,
		Stale:               stale,
	}
	if e.raw.Body != nil && strings.TrimSpace(*e.raw.Body) != "" {
		d := *e.raw.Body
		out.Description = &d
		out.IssueInfo = ParseProductDiscussionInfo(d)
	}
	for _, c := range e.raw.Comments {
		item := domain.ProductDiscussionContentComment{
			GitHubCommentID: c.ID, Body: c.Body, CreatedOn: c.CreatedOn, LastEditedOn: c.EditedOn,
			Origin: domain.ProductDiscussionOriginGitHub, AuthorLogin: c.AuthorLogin,
		}
		if ref, ok := e.portal[c.ID]; ok {
			author, cmd := ref.RequestedBy, ref.CommandID
			item.Origin = domain.ProductDiscussionOriginPortal
			item.Body = stripPortalAttribution(c.Body)
			item.Author, item.CommandID = &author, &cmd
		}
		out.Conversation = append(out.Conversation, item)
	}
	out.ConversationTruncated = e.raw.CommentsTotal > len(e.raw.Comments)
	return out
}
