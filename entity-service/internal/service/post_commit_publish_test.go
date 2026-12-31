// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// These tests pin that whatever follows a committed write still happens when
// the caller has gone: each one cancels the request's context as the write
// returns, over stubs that refuse a cancelled context the way the database and
// Event Hub do.

type requestValueKey struct{}

// disconnecting returns ctx carrying a request value, and the cancel that
// stands for the caller going away.
func disconnecting(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(context.WithValue(ctx, requestValueKey{}, "kept"))
}

// liveCtxPublisher is a publisher that, like the real producer, sends nothing
// on a cancelled context.
type liveCtxPublisher struct {
	t *testing.T
	mockEventPublisher
}

func (p *liveCtxPublisher) Publish(ctx context.Context, eventType events.Type, entityID string, payload json.RawMessage) error {
	p.t.Helper()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		p.t.Errorf("%s published with no deadline", eventType)
	}
	if ctx.Value(requestValueKey{}) != "kept" {
		p.t.Errorf("%s published without the request's context values", eventType)
	}
	return p.mockEventPublisher.Publish(ctx, eventType, entityID, payload)
}

func (p *liveCtxPublisher) want(types ...events.Type) {
	p.t.Helper()
	if got := publishedTypes(p.calls); !slices.Equal(got, types) {
		p.t.Fatalf("published %v, want %v", got, types)
	}
}

func liveCaseView() domain.CaseView {
	typ, state, severity := "case", domain.CaseStateWorkInProgress, domain.CaseSeverityHigh
	return domain.CaseView{
		ID: testDeploymentUUID, Number: "CS0001", InternalID: "WSO2-CS-1", Subject: "s",
		Type: &typ, State: &state, Severity: &severity,
		ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
		WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
	}
}

// The publishers called on an already cancelled context.
func TestPostCommitPublishers_CancelledContext(t *testing.T) {
	getCase := func(ctx context.Context, _ string) (domain.CaseView, error) { return liveCaseView(), ctx.Err() }
	watchers := func(ctx context.Context, _ string) ([]string, error) {
		return []string{"owner@example.com"}, ctx.Err()
	}
	view := func(ctx context.Context, id string) (domain.IncidentView, error) {
		return newTestIncidentView(id), ctx.Err()
	}
	svc := func(pub EventPublisherService) *caseService {
		return NewCaseService(&stubCaseRepo{getCaseByID: func(ctx context.Context, _ string, _ repository.SearchScope) (domain.CaseView, error) {
			return liveCaseView(), ctx.Err()
		}}, stubUserRepo{}, pub, alwaysUnrestrictedAccess{}, nil).(*caseService)
	}
	comment := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "hi"}

	tests := []struct {
		want    events.Type
		publish func(context.Context, EventPublisherService)
	}{
		{events.TypeWorkaroundProvided, func(ctx context.Context, p EventPublisherService) {
			publishWorkaroundProvidedEvent(ctx, p, testDeploymentUUID)
		}},
		{events.TypeStatusChanged, func(ctx context.Context, p EventPublisherService) {
			publishStatusChangedEvent(ctx, p, watchers, testDeploymentUUID, "Open", liveCaseView())
		}},
		{events.TypeSeverityChanged, func(ctx context.Context, p EventPublisherService) {
			publishSeverityChangedEvent(ctx, p, watchers, nil, testDeploymentUUID, "low", "high", liveCaseView())
		}},
		{events.TypeCommentAdded, func(ctx context.Context, p EventPublisherService) {
			publishCommentAddedEvent(ctx, p, watchers, nil, liveCaseView(), comment, "c1", "Jane Doe", "jane.doe@example.com", false)
		}},
		{events.TypeCaseCreated, func(ctx context.Context, p EventPublisherService) {
			publishCaseCreatedEvent(ctx, p, getCase, nil, watchers, nil, domain.CreateCaseRequest{Type: "case"}, testDeploymentUUID)
		}},
		{events.TypeIncidentCreated, func(ctx context.Context, p EventPublisherService) {
			publishIncidentCreatedEvent(ctx, p, validCreateIncidentRequest(), testDeploymentUUID, "INC0001", "", view)
		}},
		{events.TypeIncidentAcknowledged, func(ctx context.Context, p EventPublisherService) {
			publishIncidentAcknowledgedEvent(ctx, p, testDeploymentUUID, "NEW", "IN_PROGRESS")
		}},
		{events.TypeIncidentAssigned, func(ctx context.Context, p EventPublisherService) {
			publishIncidentAssignedEvent(ctx, p, testDeploymentUUID, domain.EntityRef{ID: "u1", Name: "Jane Doe"}, newTestIncidentView(testDeploymentUUID))
		}},
		{events.TypeCaseAssigned, func(ctx context.Context, p EventPublisherService) {
			svc(p).publishCaseAssigned(ctx, testDeploymentUUID, "Jane Doe", "jane.doe@example.com")
		}},
		{events.TypeCaseAcknowledged, func(ctx context.Context, p EventPublisherService) {
			svc(p).publishCaseAcknowledged(ctx, testDeploymentUUID, "Jane Doe")
		}},
		{events.TypeCaseTypeChanged, func(ctx context.Context, p EventPublisherService) {
			svc(p).publishCaseTypeChanged(ctx, testDeploymentUUID, repository.CaseTypeTransferResult{PreviousType: "case", Type: "engagement"})
		}},
	}
	for _, tc := range tests {
		t.Run(string(tc.want), func(t *testing.T) {
			pub := &liveCtxPublisher{t: t}
			ctx, cancel := disconnecting(context.Background())
			cancel()
			tc.publish(ctx, pub)
			pub.want(tc.want)
		})
	}
}

func TestCreateCase_CallerGoneAfterWrite(t *testing.T) {
	ctx, cancel := disconnecting(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")))
	defer cancel()

	var watchers []domain.WatchListUser
	add := func(ctx context.Context, email string) error {
		if ctx.Err() == nil {
			watchers = append(watchers, domain.WatchListUser{Email: email})
		}
		return ctx.Err()
	}
	repo := &stubCaseRepo{
		createCase: func(context.Context, domain.CreateCaseRequest) (domain.Case, error) {
			cancel()
			return domain.Case{ID: testDeploymentUUID, CreatedBy: "jane.doe@example.com"}, nil
		},
		setCaseWatchList: func(ctx context.Context, _ string, _ []string, _ string) ([]domain.WatchListUser, time.Time, error) {
			return nil, time.Time{}, add(ctx, "colleague@example.com")
		},
		addCaseWatcherByEmailIfAbsent: func(ctx context.Context, _, email string) error { return add(ctx, email) },
		getCaseByID: func(ctx context.Context, _ string, _ repository.SearchScope) (domain.CaseView, error) {
			cv := liveCaseView()
			cv.WatchList = watchers
			return cv, ctx.Err()
		},
	}
	userID := "22222222-2222-2222-2222-222222222222"
	contacts := &stubProjectContactRepo{searchProjectContacts: func(context.Context, string, domain.SearchProjectContactsRequest) ([]repository.ProjectContactRow, int, error) {
		return []repository.ProjectContactRow{{Email: "colleague@example.com", RegistrationState: "REGISTERED", ResolvedUserID: &userID}}, 1, nil
	}}
	users := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "user-1", Email: email}, nil
	}}
	pub := &liveCtxPublisher{t: t}
	svc := NewCaseService(repo, users, pub, alwaysUnrestrictedAccess{}, contacts)

	req := validCreateCaseRequest()
	req.WatchList = []string{"colleague@example.com"}
	if _, err := svc.CreateCase(ctx, req); err != nil {
		t.Fatalf("CreateCase: %v", err)
	}
	pub.want(events.TypeCaseCreated)
	var payload events.CaseCreatedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &payload); err != nil {
		t.Fatal(err)
	}
	if want := []string{"colleague@example.com", "jane.doe@example.com"}; !reflect.DeepEqual(payload.Recipients, want) {
		t.Errorf("recipients = %v, want %v", payload.Recipients, want)
	}
}

// departedWatcher is a watcher who has left the project: the pre-send check
// drops them, and keeps them if it cannot run.
const departedWatcher = "departed@example.com"

func postCommitCaseService(repo *stubCaseRepo, pub EventPublisherService) CaseService {
	users := stubUserRepo{
		getUserByEmail: func(ctx context.Context, email string) (domain.User, error) {
			return domain.User{ID: "user-1", Email: email, FirstName: "Jane", LastName: "Doe"}, ctx.Err()
		},
		getUserRoles:  func(ctx context.Context, _ string) ([]string, error) { return []string{"engineer"}, ctx.Err() },
		getUserDetail: func(ctx context.Context, _ string) (domain.UserDetail, error) { return domain.UserDetail{}, ctx.Err() },
	}
	contacts := &stubProjectContactRepo{getProjectContactByUserID: func(ctx context.Context, _, _, _ string) (repository.ProjectContactRow, error) {
		return repository.ProjectContactRow{RegistrationState: "DEACTIVATED"}, ctx.Err()
	}}
	return NewCaseService(repo, users, pub, alwaysUnrestrictedAccess{}, contacts)
}

func viewWithDepartedWatcher() domain.CaseView {
	cv := liveCaseView()
	cv.WatchList = append(cv.WatchList, domain.WatchListUser{ID: "user-gone", Email: departedWatcher})
	return cv
}

func wantNoDepartedWatcher(t *testing.T, payload json.RawMessage) {
	t.Helper()
	var p struct {
		Recipients []string `json:"recipients"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Recipients) == 0 || slices.Contains(p.Recipients, departedWatcher) {
		t.Errorf("recipients = %v, want the current watchers only", p.Recipients)
	}
}

func TestCreateCaseComment_CallerGoneAfterWrite(t *testing.T) {
	ctx, cancel := disconnecting(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")))
	defer cancel()

	subscribed := false
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			cancel()
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID}, nil
		},
		addCaseWatcherIfAbsent: func(ctx context.Context, _, _ string) error {
			subscribed = ctx.Err() == nil
			return ctx.Err()
		},
		getCaseByID: func(ctx context.Context, _ string, _ repository.SearchScope) (domain.CaseView, error) {
			return viewWithDepartedWatcher(), ctx.Err()
		},
	}
	pub := &liveCtxPublisher{t: t}
	svc := WithCSEngineerRole(postCommitCaseService(repo, pub), "engineer")

	if _, err := svc.CreateCaseComment(ctx, domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "hi"}); err != nil {
		t.Fatalf("CreateCaseComment: %v", err)
	}
	if !subscribed {
		t.Error("the commenter was not subscribed")
	}
	pub.want(events.TypeCommentAdded)
	wantNoDepartedWatcher(t, pub.calls[0].payload)
	var payload events.CommentAddedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.IsSupportEngineerResponse {
		t.Error("IsSupportEngineerResponse = false, want true")
	}
}

func TestUpdateCase_CallerGoneAfterWrite(t *testing.T) {
	state, severity, yes := domain.CaseStateWaitingOnWSO2, domain.CaseSeverityLow, true
	tests := []struct {
		name string
		req  domain.UpdateCaseRequest
		want events.Type
		// filtered: the payload's recipients went through the watch-list check.
		filtered bool
	}{
		{"state", domain.UpdateCaseRequest{State: &state}, events.TypeStatusChanged, true},
		{"severity", domain.UpdateCaseRequest{Severity: &severity}, events.TypeSeverityChanged, true},
		{"assignee", domain.UpdateCaseRequest{AssigneeEmail: json.RawMessage(`"john.roe@example.com"`)}, events.TypeCaseAssigned, true},
		{"acknowledge", domain.UpdateCaseRequest{Acknowledge: &yes}, events.TypeCaseAcknowledged, false},
		{"workaround", domain.UpdateCaseRequest{WorkaroundProvided: &yes}, events.TypeWorkaroundProvided, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := disconnecting(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")))
			defer cancel()
			repo := &stubCaseRepo{
				getCaseByID: func(ctx context.Context, _ string, _ repository.SearchScope) (domain.CaseView, error) {
					return viewWithDepartedWatcher(), ctx.Err()
				},
				updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
					cancel()
					old := domain.CaseSeverityHigh
					return domain.Case{ID: req.ID, State: req.State, Severity: req.Severity}, &old, nil
				},
				updateCaseAssignee: func(context.Context, string, *string, string) (time.Time, bool, error) {
					cancel()
					return time.Time{}, true, nil
				},
				acknowledgeCase: func(context.Context, string, string, string) (bool, domain.AssignedEngineerRef, string, time.Time, error) {
					cancel()
					return false, domain.AssignedEngineerRef{Name: "Jane Doe"}, "CS0001", time.Time{}, nil
				},
				updateCaseFields: func(context.Context, domain.UpdateCaseRequest, string, string) (time.Time, error) {
					cancel()
					return time.Time{}, nil
				},
			}
			pub := &liveCtxPublisher{t: t}
			tc.req.ID = testDeploymentUUID
			if _, err := postCommitCaseService(repo, pub).UpdateCase(ctx, tc.req); err != nil {
				t.Fatalf("UpdateCase: %v", err)
			}
			pub.want(tc.want)
			if tc.filtered {
				wantNoDepartedWatcher(t, pub.calls[0].payload)
			}
		})
	}
}

func TestUpdateIncident_CallerGoneAfterWrite(t *testing.T) {
	ctx, cancel := disconnecting(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")))
	defer cancel()

	engineer := domain.EntityRef{ID: "88888888-8888-8888-8888-888888888888", Name: "Jane Doe"}
	written := false
	repo := &stubIncidentRepo{
		updateIncidentLifecycle: func(context.Context, string, repository.IncidentLifecycleUpdate, string) error {
			written = true
			cancel()
			return nil
		},
		getIncidentByID: func(ctx context.Context, _ string) (domain.IncidentView, error) {
			if written {
				return incidentViewWith("IN_PROGRESS", &engineer), ctx.Err()
			}
			return incidentViewWith("NEW", nil), ctx.Err()
		},
	}
	pub := &liveCtxPublisher{t: t}
	svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, pub)

	state := domain.IncidentStateInProgress
	if _, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &state, AssignedEngineerID: &engineer.ID}); err != nil {
		t.Fatalf("UpdateIncident: %v", err)
	}
	pub.want(events.TypeIncidentAcknowledged, events.TypeIncidentAssigned)
}

// cancellingSRRepo refuses a cancelled context, and cancels the caller's on the
// first read.
type cancellingSRRepo struct {
	fakeSRNoticeRepo
	cancel context.CancelFunc
}

func (r *cancellingSRRepo) GetServiceRequest(ctx context.Context, id string) (repository.ServiceRequest, bool, error) {
	if err := ctx.Err(); err != nil {
		return repository.ServiceRequest{}, false, err
	}
	return r.fakeSRNoticeRepo.GetServiceRequest(ctx, id)
}

func TestSRNotices_CallerGone(t *testing.T) {
	newService := func(pub EventPublisherService) *SRNoticeService {
		repo := &cancellingSRRepo{fakeSRNoticeRepo: fakeSRNoticeRepo{sr: newTestSR(srTestTeamID, "MS/PC SRE Group"), found: true}}
		return NewSRNoticeService(repo, pub, []string{srTestTeamID})
	}
	ctx, cancel := disconnecting(context.Background())
	cancel()

	pub := &liveCtxPublisher{t: t}
	newService(pub).OnCreated(ctx, srTestCaseID)
	pub.want(events.TypeSRCreated, events.TypeSRAcknowledged)

	pub = &liveCtxPublisher{t: t}
	newService(pub).OnComment(ctx, srTestCaseID, "c1", domain.CommentTypeComment, "hi", "jane.doe@example.com", "Jane Doe", time.Now())
	pub.want(events.TypeSRCommentAdded)
}

// outOfTimePublisher takes the whole of its context's time over one event type.
type outOfTimePublisher struct {
	liveCtxPublisher
	slow events.Type
}

func (p *outOfTimePublisher) Publish(ctx context.Context, eventType events.Type, entityID string, payload json.RawMessage) error {
	if eventType == p.slow {
		<-ctx.Done()
		return ctx.Err()
	}
	return p.liveCtxPublisher.Publish(ctx, eventType, entityID, payload)
}

// ackRepo refuses an expired context on Acknowledge, and with slow set takes
// the whole of its context's time before succeeding.
type ackRepo struct {
	fakeSRNoticeRepo
	slow bool
}

func (r *ackRepo) Acknowledge(ctx context.Context, caseID, actor, comment string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if r.slow {
		<-ctx.Done()
	}
	return r.fakeSRNoticeRepo.Acknowledge(ctx, caseID, actor, comment)
}

func TestSRNotices_SlowStageDoesNotStarveTheNext(t *testing.T) {
	tests := []struct {
		name    string
		slowPub events.Type
		slowAck bool
		want    []events.Type
	}{
		{name: "slow sr.created publish", slowPub: events.TypeSRCreated, want: []events.Type{events.TypeSRAcknowledged}},
		{name: "slow acknowledgement", slowAck: true, want: []events.Type{events.TypeSRCreated, events.TypeSRAcknowledged}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &ackRepo{fakeSRNoticeRepo: fakeSRNoticeRepo{sr: newTestSR(srTestTeamID, "MS/PC SRE Group"), found: true}, slow: tc.slowAck}
			pub := &outOfTimePublisher{liveCtxPublisher: liveCtxPublisher{t: t}, slow: tc.slowPub}
			svc := NewSRNoticeService(repo, pub, []string{srTestTeamID})
			svc.timeout = 50 * time.Millisecond
			ctx, cancel := disconnecting(context.Background())
			defer cancel()

			svc.OnCreated(ctx, srTestCaseID)

			if len(repo.acknowledged) != 1 {
				t.Fatalf("acknowledged %d times, want once", len(repo.acknowledged))
			}
			pub.want(tc.want...)
		})
	}
}

type cancellingKBRepo struct {
	repository.KBArticleRepository
	cancel context.CancelFunc
}

func (r cancellingKBRepo) GetKBArticleByID(context.Context, string) (domain.KBArticle, error) {
	return domain.KBArticle{ID: "kb-1", State: domain.KBArticleStatePendingReview}, nil
}

func (r cancellingKBRepo) UpdateKBArticleState(context.Context, string, domain.UpdateKBArticleStateRequest) (domain.KBArticle, error) {
	r.cancel()
	return domain.KBArticle{ID: "kb-1", State: domain.KBArticleStatePublished}, nil
}

func TestKBArticlePublished_CallerGoneAfterWrite(t *testing.T) {
	ctx, cancel := disconnecting(context.Background())
	defer cancel()
	pub := &liveCtxPublisher{t: t}
	svc := NewKBArticleService(cancellingKBRepo{cancel: cancel}, pub)
	if _, err := svc.UpdateKBArticleState(ctx, "kb-1", domain.UpdateKBArticleStateRequest{State: domain.KBArticleStatePublished}); err != nil {
		t.Fatalf("UpdateKBArticleState: %v", err)
	}
	pub.want(events.TypeKBArticlePublished)
}

type cancellingStopRepo struct {
	*stubStopRepo
	cancel context.CancelFunc
}

func (r cancellingStopRepo) Create(ctx context.Context, row repository.CallAlertStopRow) (domain.CallAlertStop, string, error) {
	defer r.cancel()
	return r.stubStopRepo.Create(ctx, row)
}

func (r cancellingStopRepo) MarkPublished(ctx context.Context, id string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.stubStopRepo.MarkPublished(ctx, id, at)
}

func TestCallAlertStop_CallerGoneAfterWrite(t *testing.T) {
	ctx, cancel := disconnecting(pagingCaller("admin@wso2.com"))
	defer cancel()
	pub := &liveCtxPublisher{t: t}
	svc, stops := stopFixture(pub)
	svc.stops = cancellingStopRepo{stubStopRepo: stops, cancel: cancel}
	if _, err := svc.Stop(ctx, domain.CallAlertStopRequest{TargetType: "incident", TargetID: stopCaseID, Reason: "paged by mistake"}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	pub.want(events.TypePagingStopRequested)
	if len(stops.published) != 1 {
		t.Error("the stop was not marked published")
	}
}

type cancellingContacts struct {
	*stubContacts
	cancel context.CancelFunc
}

func (c cancellingContacts) MarkTestPending(ctx context.Context, actor, id string, now, notBefore time.Time) (repository.PagingContactRow, bool, error) {
	defer c.cancel()
	return c.stubContacts.MarkTestPending(ctx, actor, id, now, notBefore)
}

func (c cancellingContacts) RecordTestResult(ctx context.Context, actor, id, status string, at time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return c.stubContacts.RecordTestResult(ctx, actor, id, status, at)
}

func TestRequestTestCall_CallerGoneAfterWrite(t *testing.T) {
	run := func(t *testing.T, pub EventPublisherService) (*stubContacts, error) {
		ctx, cancel := disconnecting(pagingCaller("rota@wso2.com"))
		t.Cleanup(cancel)
		repo, contacts := phoneFixture()
		if _, err := contacts.Upsert(context.Background(), "x", uidVega, "+15550100000"); err != nil {
			t.Fatal(err)
		}
		svc := phoneService(repo, contacts, pub, time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC))
		svc.contacts = cancellingContacts{stubContacts: contacts, cancel: cancel}
		_, err := svc.RequestTestCall(ctx, uidVega)
		return contacts, err
	}
	t.Run("published", func(t *testing.T) {
		pub := &liveCtxPublisher{t: t}
		if _, err := run(t, pub); err != nil {
			t.Fatalf("RequestTestCall: %v", err)
		}
		pub.want(events.TypePagingTestCallRequested)
	})
	t.Run("failure recorded", func(t *testing.T) {
		contacts, err := run(t, &downGitIssuePublisher{})
		if err == nil {
			t.Fatal("want the publish failure")
		}
		if status := contacts.rows[uidVega].LastTestStatus; status == nil || *status != "failed" {
			t.Errorf("last test status = %v, want failed", status)
		}
	})
}

// cancellingAlertRepo cancels the caller's context once the test is claimed.
type cancellingAlertRepo struct {
	*fakeCaseAlertRepo
	cancel   context.CancelFunc
	recorded *bool
}

func (r cancellingAlertRepo) ClaimTest(ctx context.Context, actor, id string, now, notBefore time.Time) (bool, error) {
	defer r.cancel()
	return r.fakeCaseAlertRepo.ClaimTest(ctx, actor, id, now, notBefore)
}

func (r cancellingAlertRepo) RecordTest(ctx context.Context, actor, id, status string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	*r.recorded = status == caseAlertTestDelivered
	return r.fakeCaseAlertRepo.RecordTest(ctx, actor, id, status, at)
}

type liveCtxPoster struct{}

func (liveCtxPoster) Post(ctx context.Context, _, _ string) error { return ctx.Err() }

func TestCaseAlertTestCard_CallerGoneAfterClaim(t *testing.T) {
	repo := newFakeCaseAlertRepo()
	svc, _ := newCaseAlerts(repo, testCaseAlertKey)
	if _, err := svc.SetWebhook(asPerson("sre.rota@wso2.com"), roomApollo, domain.SetCaseAlertWebhookRequest{URL: testChatWebhook}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := disconnecting(asPerson("sre.rota@wso2.com"))
	defer cancel()
	recorded := false
	svc.repo = cancellingAlertRepo{fakeCaseAlertRepo: repo, cancel: cancel, recorded: &recorded}
	svc.poster = liveCtxPoster{}

	got, err := svc.SendTestCard(ctx, roomApollo)
	if err != nil {
		t.Fatalf("SendTestCard: %v", err)
	}
	if got.LastTestStatus != caseAlertTestDelivered || !recorded {
		t.Errorf("status = %q, recorded = %v, want delivered and recorded", got.LastTestStatus, recorded)
	}
}

type cancellingGitIssueRepo struct {
	*fakeGitIssueRepo
	cancel context.CancelFunc
}

func (r cancellingGitIssueRepo) Record(ctx context.Context, actor, caseID string, req domain.RecordCaseGitIssueRequest,
	event func(domain.CaseGitIssueRecord) (json.RawMessage, error)) (domain.CaseGitIssueRecord, int64, error) {
	defer r.cancel()
	return r.fakeGitIssueRepo.Record(ctx, actor, caseID, req, event)
}

func TestRecordCaseGitIssue_CallerGoneAfterWrite(t *testing.T) {
	ctx, cancel := disconnecting(pagingCaller("engineer@example.com"))
	defer cancel()
	outbox := newGitIssueFakeOutbox()
	repo := cancellingGitIssueRepo{fakeGitIssueRepo: &fakeGitIssueRepo{outbox: outbox}, cancel: cancel}
	pub := &liveCtxPublisher{t: t}
	svc := NewCaseGitIssueRecordService(repo, alwaysUnrestrictedAccess{}, pub, outbox)
	if _, err := svc.Record(ctx, gitIssueCaseID, gitIssueReq()); err != nil {
		t.Fatalf("Record: %v", err)
	}
	pub.want(events.TypeCaseGitHubIssueOpened)
}
