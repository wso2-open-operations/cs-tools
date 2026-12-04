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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type fakeHookEng struct {
	lists     map[int64]engineeringentity.HookDeliveries
	listErr   map[int64]error
	redeliver []string // "org/hook/deliveryId"
	redErr    func(id string) error
	redCtx    func(ctx context.Context, id string) error // consulted first when set
	since     []time.Time

	repoIDs  map[string]int64 // "owner/repo" to its id; absent answers 404
	repoErr  map[string]error
	repoCall []string
}

func (f *fakeHookEng) GetRepository(_ context.Context, org, owner, repo string) (engineeringentity.Repository, error) {
	key := owner + "/" + repo
	f.repoCall = append(f.repoCall, org+"|"+key)
	if err := f.repoErr[key]; err != nil {
		return engineeringentity.Repository{}, err
	}
	id, ok := f.repoIDs[key]
	if !ok {
		return engineeringentity.Repository{}, &engineeringentity.Error{StatusCode: 404}
	}
	return engineeringentity.Repository{ID: id, Name: repo}, nil
}

func (f *fakeHookEng) ListHookDeliveries(_ context.Context, org string, hook int64, since time.Time) (engineeringentity.HookDeliveries, error) {
	f.since = append(f.since, since)
	if err := f.listErr[hook]; err != nil {
		return engineeringentity.HookDeliveries{}, err
	}
	return f.lists[hook], nil
}

func (f *fakeHookEng) RedeliverHookDelivery(ctx context.Context, org string, hook int64, id string) error {
	if f.redCtx != nil {
		if err := f.redCtx(ctx, id); err != nil {
			return err
		}
	}
	f.redeliver = append(f.redeliver, fmt.Sprintf("%s/%d/%s", org, hook, id))
	if f.redErr != nil {
		return f.redErr(id)
	}
	return nil
}

type fakeHookRepo struct {
	repos  []repository.MappedProductRepo
	locked bool
	err    error
}

func (r *fakeHookRepo) ListProductRepositories(context.Context) ([]repository.MappedProductRepo, error) {
	return r.repos, r.err
}

// productRepos is a catalogue with one product repository, org/product, whose id is productRepo.
func productRepos() *fakeHookRepo {
	return &fakeHookRepo{repos: []repository.MappedProductRepo{{Owner: "org", Repository: "product"}}}
}
func (r *fakeHookRepo) TryRedeliveryLock(context.Context) (func(), bool, error) {
	if r.locked {
		return nil, false, nil
	}
	return func() {}, true, nil
}

var hookT0 = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

func hd(guid, id, event string, status int, minutes int, redelivery bool, repo int64) engineeringentity.HookDelivery {
	d := engineeringentity.HookDelivery{ID: id, GUID: guid, Event: event, StatusCode: status, DeliveredAt: hookT0.Add(time.Duration(minutes) * time.Minute), Redelivery: redelivery}
	if repo != 0 {
		d.RepositoryID = &repo
	}
	return d
}

func newHookSvc(eng *fakeHookEng, repo *fakeHookRepo, hooks ...config.WebhookHook) *productWebhookRedelivery {
	if eng.repoIDs == nil {
		eng.repoIDs = map[string]int64{"org/product": productRepo}
	}
	return &productWebhookRedelivery{eng: eng, repo: repo, hooks: hooks, now: func() time.Time { return hookT0 },
		budget: time.Minute, repoID: map[string]cachedRepositoryID{}}
}

var hook1 = config.WebhookHook{Org: "org", HookID: 1}

const productRepo = 1460909058

func TestWebhookRedelivery_NotConfigured(t *testing.T) {
	resp, err := newHookSvc(&fakeHookEng{}, &fakeHookRepo{}).Redeliver(context.Background())
	if err != nil || !resp.NotConfigured {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	b, _ := resp.MarshalJSON()
	if string(b) != `{"skipped":"not_configured"}` {
		t.Errorf("json = %s", b)
	}
}

func TestWebhookRedelivery_HappyPath(t *testing.T) {
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
		hd("a", "11", "issues", 429, 5, false, productRepo),
		hd("b", "12", "issue_comment", 500, 4, false, productRepo),
		hd("c", "13", "projects_v2_item", 502, 3, false, 0), // no repository: kept
	}}}}
	svc := newHookSvc(eng, productRepos(), hook1)
	resp, err := svc.Redeliver(context.Background())
	if err != nil || resp.Checked != 3 || resp.Redelivered != 3 || resp.Skipped != 0 || resp.Failed != 0 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	if fmt.Sprint(eng.redeliver) != "[org/1/11 org/1/12 org/1/13]" {
		t.Errorf("redelivered %v", eng.redeliver)
	}
	if !eng.since[0].Equal(hookT0.Add(-24 * time.Hour)) {
		t.Errorf("since = %v", eng.since[0])
	}
	b, _ := resp.MarshalJSON()
	if string(b) != `{"checked":3,"redelivered":3,"skipped":0,"failed":0,"givenUp":0}` {
		t.Errorf("json = %s", b)
	}
}

func TestWebhookRedelivery_NewestAttemptDecides(t *testing.T) {
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
		// Newest first, as listed. g1: the original failed, its redelivery succeeded.
		hd("g1", "21", "issues", 200, 10, true, productRepo),
		hd("g1", "20", "issues", 429, 1, false, productRepo),
		// g2: a success older than a failure is still a failure (the newest attempt counts).
		hd("g2", "31", "issues", 500, 10, true, productRepo),
		hd("g2", "30", "issues", 200, 1, false, productRepo),
	}}}}
	resp, err := newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if err != nil || resp.Checked != 2 || resp.Redelivered != 1 || resp.Skipped != 0 || fmt.Sprint(eng.redeliver) != "[org/1/31]" {
		t.Fatalf("resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
}

func TestWebhookRedelivery_Filters(t *testing.T) {
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
		hd("a", "1", "push", 500, 1, false, productRepo),          // other event
		hd("b", "2", "issues", 500, 1, false, 999),                // unknown repository
		hd("c", "3", "issues", 500, 1, false, 0),                  // no repository on an issues event
		hd("d", "4", "projects_v2_item", 500, 1, false, 999),      // project item: kept whatever it says
		hd("e", "5", "issue_comment", 500, 1, false, productRepo), // kept
		hd("f", "6", "issues", 204, 1, false, productRepo),        // delivered
	}}}}
	resp, err := newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if err != nil || resp.Checked != 6 || resp.Redelivered != 2 || resp.Skipped != 3 || resp.Failed != 0 || fmt.Sprint(eng.redeliver) != "[org/1/4 org/1/5]" {
		t.Fatalf("resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
}

func TestWebhookRedelivery_GivesUpAfterThreeRedeliveries(t *testing.T) {
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
		hd("g", "44", "issues", 500, 40, true, productRepo),
		hd("g", "43", "issues", 500, 30, true, productRepo),
		hd("g", "42", "issues", 500, 20, true, productRepo),
		hd("g", "41", "issues", 500, 10, false, productRepo),
		hd("h", "52", "issues", 500, 20, true, productRepo), // two redeliveries: tried again
		hd("h", "51", "issues", 500, 10, false, productRepo),
	}}}}
	resp, err := newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if err != nil || resp.Checked != 2 || resp.Failed != 0 || resp.GivenUp != 1 || resp.Redelivered != 1 || fmt.Sprint(eng.redeliver) != "[org/1/52]" {
		t.Fatalf("resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
}

func TestWebhookRedelivery_CapOf200(t *testing.T) {
	var ds []engineeringentity.HookDelivery
	for i := 0; i < 230; i++ {
		ds = append(ds, hd(fmt.Sprintf("g%d", i), fmt.Sprint(1000+i), "issues", 500, 1, false, productRepo))
	}
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: ds}}}
	resp, err := newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if err != nil || resp.Checked != 230 || resp.Redelivered != 200 || resp.Skipped != 30 || len(eng.redeliver) != 200 {
		t.Fatalf("resp = %+v err=%v redelivered=%d", resp, err, len(eng.redeliver))
	}
}

func TestWebhookRedelivery_TruncatedListingContinues(t *testing.T) {
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Truncated: true, Deliveries: []engineeringentity.HookDelivery{
		hd("a", "1", "issues", 500, 1, false, productRepo)}}}}
	resp, err := newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if err != nil || resp.Redelivered != 1 || resp.Failed != 0 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
}

func TestWebhookRedelivery_RateLimitStopsWithTheCountsSoFar(t *testing.T) {
	hook2 := config.WebhookHook{Org: "org", HookID: 2}
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{
		1: {Deliveries: []engineeringentity.HookDelivery{
			hd("a", "1", "issues", 500, 1, false, productRepo),
			hd("b", "2", "issues", 500, 1, false, productRepo),
			hd("c", "3", "issues", 500, 1, false, productRepo),
		}},
		2: {Deliveries: []engineeringentity.HookDelivery{hd("z", "9", "issues", 500, 1, false, productRepo)}},
	}}
	eng.redErr = func(id string) error {
		if id == "2" {
			return &engineeringentity.Error{StatusCode: 429, RetryAfter: time.Minute}
		}
		return nil
	}
	resp, err := newHookSvc(eng, productRepos(), hook1, hook2).Redeliver(context.Background())
	if err != nil || resp.Checked != 2 || resp.Redelivered != 1 || resp.Failed != 0 || fmt.Sprint(eng.redeliver) != "[org/1/1 org/1/2]" {
		t.Fatalf("resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
	// A 429 on the listing stops too, with nothing counted.
	eng2 := &fakeHookEng{listErr: map[int64]error{1: &engineeringentity.Error{StatusCode: 500, GitHubStatus: 429, RetryAfter: time.Minute}}}
	resp, err = newHookSvc(eng2, &fakeHookRepo{}, hook1, hook2).Redeliver(context.Background())
	if err != nil || resp.Failed != 0 || len(eng2.since) != 1 {
		t.Fatalf("listing 429: resp = %+v err=%v listings=%d", resp, err, len(eng2.since))
	}
}

func TestWebhookRedelivery_OneHookFailingDoesNotStopTheOther(t *testing.T) {
	hook2 := config.WebhookHook{Org: "org", HookID: 2}
	eng := &fakeHookEng{
		listErr: map[int64]error{1: &engineeringentity.Error{StatusCode: 404}},
		lists:   map[int64]engineeringentity.HookDeliveries{2: {Deliveries: []engineeringentity.HookDelivery{hd("a", "7", "issues", 500, 1, false, productRepo)}}},
	}
	resp, err := newHookSvc(eng, productRepos(), hook1, hook2).Redeliver(context.Background())
	if err != nil || resp.Failed != 1 || resp.Redelivered != 1 || resp.Checked != 1 || fmt.Sprint(eng.redeliver) != "[org/2/7]" {
		t.Fatalf("resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
	// A failing redelivery call counts as failed and the next guid is still tried.
	eng = &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
		hd("a", "1", "issues", 500, 1, false, productRepo), hd("b", "2", "issues", 500, 1, false, productRepo)}}},
		redErr: func(id string) error {
			if id == "1" {
				return errors.New("boom")
			}
			return nil
		}}
	resp, _ = newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if resp.Failed != 1 || resp.Redelivered != 1 {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestWebhookRedelivery_ConcurrentCallIs409(t *testing.T) {
	_, err := newHookSvc(&fakeHookEng{}, &fakeHookRepo{locked: true}, hook1).Redeliver(context.Background())
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != apierror.CodeRedeliveryInProgress {
		t.Fatalf("err = %v", err)
	}
}

func TestWebhookRedelivery_ResolvesRepositoryIDsOncePerDayAndIgnoresOtherOrgs(t *testing.T) {
	eng := &fakeHookEng{
		repoIDs: map[string]int64{"org/product": productRepo, "other/elsewhere": 777},
		lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
			hd("a", "1", "issues", 500, 1, false, productRepo),
			hd("b", "2", "issues", 500, 1, false, 777), // a product repository of another organisation
		}}},
	}
	repo := &fakeHookRepo{repos: []repository.MappedProductRepo{{Owner: "org", Repository: "product"}, {Owner: "other", Repository: "elsewhere"}}}
	svc := newHookSvc(eng, repo, hook1)
	resp, err := svc.Redeliver(context.Background())
	if err != nil || resp.Redelivered != 1 || resp.Skipped != 1 || fmt.Sprint(eng.redeliver) != "[org/1/1]" {
		t.Fatalf("resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
	if fmt.Sprint(eng.repoCall) != "[org|org/product]" {
		t.Fatalf("resolved %v, want only the hook's organisation", eng.repoCall)
	}
	// The second call answers from memory.
	if _, err := svc.Redeliver(context.Background()); err != nil || len(eng.repoCall) != 1 {
		t.Fatalf("second call resolved again: %v err=%v", eng.repoCall, err)
	}
	// After 24 hours it is resolved again.
	svc.now = func() time.Time { return hookT0.Add(25 * time.Hour) }
	if _, err := svc.Redeliver(context.Background()); err != nil || len(eng.repoCall) != 2 {
		t.Fatalf("not resolved after the TTL: %v err=%v", eng.repoCall, err)
	}
}

func TestWebhookRedelivery_UnresolvedRepositoryIsLeftOutAndNotRemembered(t *testing.T) {
	eng := &fakeHookEng{
		repoIDs: map[string]int64{"org/product": productRepo}, // org/gone answers 404
		lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
			hd("a", "1", "issues", 500, 1, false, productRepo),
			hd("b", "2", "issues", 500, 1, false, 555), // the unresolvable repository's own id
		}}},
	}
	repo := &fakeHookRepo{repos: []repository.MappedProductRepo{{Owner: "org", Repository: "gone"}, {Owner: "org", Repository: "product"}}}
	svc := newHookSvc(eng, repo, hook1)
	resp, err := svc.Redeliver(context.Background())
	if err != nil || resp.Redelivered != 1 || resp.Skipped != 1 || resp.Failed != 1 || fmt.Sprint(eng.redeliver) != "[org/1/1]" {
		t.Fatalf("resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
	// The failure was not cached: the next call asks again, and now succeeds.
	eng.repoIDs["org/gone"] = 555
	eng.redeliver = nil
	resp, err = svc.Redeliver(context.Background())
	if err != nil || resp.Redelivered != 2 || fmt.Sprint(eng.redeliver) != "[org/1/1 org/1/2]" {
		t.Fatalf("second call: resp = %+v err=%v redelivered=%v", resp, err, eng.redeliver)
	}
}

// A mapped repository that does not exist on GitHub (the engineering entity relays GitHub's
// own 404) is a failure too; the others are still processed. A repository is one failure per
// call however many hooks of its organisation there are.
func TestWebhookRedelivery_UnknownRepositoryIsOneFailurePerCall(t *testing.T) {
	eng := &fakeHookEng{
		repoIDs: map[string]int64{"org/product": productRepo},
		repoErr: map[string]error{"org/gone": &engineeringentity.Error{StatusCode: 404, GitHubStatus: 404}},
		lists: map[int64]engineeringentity.HookDeliveries{
			1: {Deliveries: []engineeringentity.HookDelivery{hd("a", "1", "issues", 500, 1, false, productRepo)}},
			2: {Deliveries: []engineeringentity.HookDelivery{hd("b", "2", "issues", 500, 1, false, productRepo)}},
		},
	}
	repo := &fakeHookRepo{repos: []repository.MappedProductRepo{{Owner: "org", Repository: "gone"}, {Owner: "org", Repository: "product"}}}
	svc := newHookSvc(eng, repo, hook1, config.WebhookHook{Org: "org", HookID: 2})
	resp, err := svc.Redeliver(context.Background())
	if err != nil || resp.Failed != 1 || resp.Redelivered != 2 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	// Every call counts it again.
	if resp, err = svc.Redeliver(context.Background()); err != nil || resp.Failed != 1 {
		t.Fatalf("second call: resp = %+v err=%v", resp, err)
	}
}

// Any other resolution error (here a 502) is a failure as well, once.
func TestWebhookRedelivery_UnresolvedRepositoryOtherErrorCountsOnce(t *testing.T) {
	eng := &fakeHookEng{
		repoIDs: map[string]int64{},
		repoErr: map[string]error{"org/product": &engineeringentity.Error{StatusCode: 502}},
		lists:   map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{hd("a", "1", "issues", 500, 1, false, productRepo)}}},
	}
	resp, err := newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if err != nil || resp.Failed != 1 || resp.Redelivered != 0 || resp.Skipped != 1 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
}

func TestWebhookRedelivery_RepositoryResolutionRateLimitStops(t *testing.T) {
	eng := &fakeHookEng{
		repoErr: map[string]error{"org/product": &engineeringentity.Error{StatusCode: 500, GitHubStatus: 429, RetryAfter: time.Minute}},
		lists:   map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{hd("a", "1", "issues", 500, 1, false, productRepo)}}},
	}
	resp, err := newHookSvc(eng, productRepos(), hook1).Redeliver(context.Background())
	if err != nil || resp.Redelivered != 0 || resp.Failed != 0 || len(eng.redeliver) != 0 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
}

func TestWebhookRedelivery_BudgetCutOffAnswersTheCountsSoFar(t *testing.T) {
	eng := &fakeHookEng{lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
		hd("a", "1", "issues", 500, 1, false, productRepo),
		hd("b", "2", "issues", 500, 1, false, productRepo),
		hd("c", "3", "issues", 500, 1, false, productRepo),
	}}}}
	eng.redCtx = func(ctx context.Context, id string) error {
		if id == "2" {
			<-ctx.Done() // the budget runs out during the second call
			return ctx.Err()
		}
		return nil
	}
	svc := newHookSvc(eng, productRepos(), hook1)
	svc.budget = 100 * time.Millisecond
	resp, err := svc.Redeliver(context.Background())
	if err != nil {
		t.Fatalf("err = %v, want the partial counts", err)
	}
	if resp.Redelivered != 1 || resp.Failed != 0 || resp.Checked != 2 || fmt.Sprint(eng.redeliver) != "[org/1/1]" {
		t.Fatalf("resp = %+v redelivered=%v", resp, eng.redeliver)
	}
}

func TestWebhookRedelivery_GivenUpIsNotFailed(t *testing.T) {
	eng := &fakeHookEng{
		listErr: map[int64]error{2: errors.New("boom")},
		lists: map[int64]engineeringentity.HookDeliveries{1: {Deliveries: []engineeringentity.HookDelivery{
			hd("g", "43", "issues", 500, 30, true, productRepo),
			hd("g", "42", "issues", 500, 20, true, productRepo),
			hd("g", "41", "issues", 500, 10, true, productRepo),
		}}},
	}
	hook2 := config.WebhookHook{Org: "org", HookID: 2}
	resp, err := newHookSvc(eng, productRepos(), hook1, hook2).Redeliver(context.Background())
	if err != nil || resp.GivenUp != 1 || resp.Failed != 1 || resp.Redelivered != 0 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	b, _ := resp.MarshalJSON()
	if string(b) != `{"checked":1,"redelivered":0,"skipped":0,"failed":1,"givenUp":1}` {
		t.Errorf("json = %s", b)
	}
}
