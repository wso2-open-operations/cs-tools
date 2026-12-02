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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type fakeQueueMessage struct {
	id, source, contentType string
	deliveryID              string
	body                    []byte
	receivedAt, enqueuedOn  time.Time
}

func (m fakeQueueMessage) ID() string            { return m.id }
func (m fakeQueueMessage) DeliveryID() string    { return m.deliveryID }
func (m fakeQueueMessage) Body() []byte          { return m.body }
func (m fakeQueueMessage) ContentType() string   { return m.contentType }
func (m fakeQueueMessage) Source() string        { return m.source }
func (m fakeQueueMessage) EnqueuedOn() time.Time { return m.enqueuedOn }
func (m fakeQueueMessage) ReceivedAt() time.Time { return m.receivedAt }

// fakeAlertQueue hands out its pending messages, then waits like a long poll until ctx ends.
type fakeAlertQueue struct {
	name          string
	renewInterval time.Duration

	mu          sync.Mutex
	pending     []AlertQueueMessage
	completed   []string
	abandoned   []string
	deadLetters []string
	renewals    map[string]int
}

func newFakeAlertQueue(name string, msgs ...AlertQueueMessage) *fakeAlertQueue {
	return &fakeAlertQueue{name: name, pending: msgs, renewals: map[string]int{}}
}

func (q *fakeAlertQueue) Name() string { return q.name }

func (q *fakeAlertQueue) Receive(ctx context.Context, limit int) ([]AlertQueueMessage, error) {
	q.mu.Lock()
	if len(q.pending) > 0 {
		n := min(limit, len(q.pending))
		out := q.pending[:n]
		q.pending = q.pending[n:]
		q.mu.Unlock()
		return out, nil
	}
	q.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (q *fakeAlertQueue) Complete(_ context.Context, m AlertQueueMessage) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.completed = append(q.completed, m.ID())
	return nil
}

func (q *fakeAlertQueue) Abandon(_ context.Context, m AlertQueueMessage) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.abandoned = append(q.abandoned, m.ID())
	return nil
}

func (q *fakeAlertQueue) DeadLetter(_ context.Context, m AlertQueueMessage, reason, _ string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.deadLetters = append(q.deadLetters, m.ID()+":"+reason)
	return nil
}

func (q *fakeAlertQueue) RenewLock(_ context.Context, m AlertQueueMessage) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.renewals[m.ID()]++
	return nil
}

func (q *fakeAlertQueue) LockRenewInterval() time.Duration { return q.renewInterval }
func (q *fakeAlertQueue) Close(context.Context) error      { return nil }

func (q *fakeAlertQueue) snapshot() (completed, abandoned, deadLetters []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.completed), slices.Clone(q.abandoned), slices.Clone(q.deadLetters)
}

// fakeAlertStore records the rows it is asked to store; insertErrs are returned by successive InsertAlerts calls.
type fakeAlertStore struct {
	mu         sync.Mutex
	next       int
	inserts    [][]domain.NewAlert
	insertErrs []error
	// block, when set, holds every InsertAlerts until it is closed.
	block chan struct{}
	// onInsert runs after each insert is recorded.
	onInsert func(n int)
	// stored holds the message ids of successful inserts; reserved counts the ids handed out.
	stored   map[string]bool
	reserved int
}

func (s *fakeAlertStore) StoredMessageKey(_ context.Context, keys []string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		if s.stored[k] {
			return k, nil
		}
	}
	return "", nil
}

func (s *fakeAlertStore) ReserveAlertIDs(_ context.Context, n int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, n)
	for i := range ids {
		s.next++
		s.reserved++
		ids[i] = fmt.Sprintf("ALT%09d", s.next)
	}
	return ids, nil
}

func (s *fakeAlertStore) InsertAlerts(_ context.Context, rows []domain.NewAlert) (int64, error) {
	if s.block != nil {
		<-s.block
	}
	s.mu.Lock()
	s.inserts = append(s.inserts, slices.Clone(rows))
	n := len(s.inserts)
	var err error
	if len(s.insertErrs) > 0 {
		err, s.insertErrs = s.insertErrs[0], s.insertErrs[1:]
	}
	onInsert := s.onInsert
	s.mu.Unlock()
	if onInsert != nil {
		onInsert(n)
	}
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	if s.stored == nil {
		s.stored = map[string]bool{}
	}
	for _, r := range rows {
		s.stored[r.MessageID] = true
	}
	s.mu.Unlock()
	return int64(len(rows)), nil
}

type fakeTransforms map[string]alertsource.Transform

func (f fakeTransforms) Lookup(source string) (alertsource.Transform, bool) {
	t, ok := f[source]
	return t, ok
}

var twoAlertTransform = fakeTransforms{
	"prometheus": func(raw []byte) ([]model.Alert, error) {
		return []model.Alert{
			{Service: "svc", MetricName: "cpu", Severity: "critical", Environment: "prod", Source: "Prometheus", UniqueIdentifier: "a"},
			{Service: "svc", MetricName: "mem", Severity: "warning", Environment: "prod", Source: "Prometheus", UniqueIdentifier: "b"},
		}, nil
	},
	"broken": func([]byte) ([]model.Alert, error) { return nil, errors.New("bad payload") },
	"empty":  func([]byte) ([]model.Alert, error) { return nil, nil },
}

func newTestConsumer(store *fakeAlertStore, priority, standard []AlertQueue, concurrency int) *AlertConsumer {
	c, _, _ := newPublishingTestConsumer(store, &fakeOutbox{}, &fakeAlertProducer{}, priority, standard, concurrency)
	return c
}

func newPublishingTestConsumer(store *fakeAlertStore, outbox *fakeOutbox, producer *fakeAlertProducer, priority, standard []AlertQueue, concurrency int) (*AlertConsumer, *fakeOutbox, *fakeAlertProducer) {
	c := NewAlertConsumer(store, outbox, producer, twoAlertTransform, priority, standard, AlertConsumerConfig{Concurrency: concurrency})
	c.now = func() time.Time { return testAlertReceivedOn }
	return c, outbox, producer
}

func handleOne(t *testing.T, c *AlertConsumer, q *fakeAlertQueue, tier domain.AlertTier, m AlertQueueMessage) {
	t.Helper()
	c.handle(context.Background(), c.hold(context.Background(), q, tier, m))
}

func TestAlertConsumer_StoresEveryAlertThenCompletes(t *testing.T) {
	store, q := &fakeAlertStore{}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	body := []byte(`{"alerts":[]}`)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m1", source: " Prometheus ", contentType: "application/json", body: body})

	if len(store.inserts) != 1 || len(store.inserts[0]) != 2 {
		t.Fatalf("inserts = %v, want one insert of two rows", store.inserts)
	}
	rows := store.inserts[0]
	for i, r := range rows {
		var a model.Alert
		if err := json.Unmarshal(r.Alert, &a); err != nil {
			t.Fatal(err)
		}
		if r.Source != "prometheus" || r.Tier != domain.AlertTierPriority || r.MessageID != "priority-queue/m1" || r.MessageIndex != i ||
			r.Fingerprint != model.Fingerprint(a) || r.ErrorReason != "" || !r.ReceivedOn.Equal(testAlertReceivedOn) || r.ID == "" {
			t.Errorf("row %d = %+v, want the transform's alert with its fingerprint, tier and message key", i, r)
		}
	}
	if string(rows[0].RawBody) != string(body) || rows[0].ContentType != "application/json" || rows[1].RawBody != nil {
		t.Errorf("raw body on rows = %q / %q, want it on the first row only", rows[0].RawBody, rows[1].RawBody)
	}
	if completed, abandoned, _ := q.snapshot(); !slices.Equal(completed, []string{"m1"}) || len(abandoned) != 0 {
		t.Errorf("completed %v, abandoned %v; want m1 completed after the insert", completed, abandoned)
	}
}

// Every row of a message, error rows included, keeps the gateway's delivery_id, cleaned and bounded like other text.
func TestAlertConsumer_StoresTheDeliveryIDOnEveryRow(t *testing.T) {
	store, q := &fakeAlertStore{}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m1", source: "prometheus", body: []byte(`{"alerts":[]}`),
		deliveryID: " azure-apim:1baf10e2-4856-4d56-9700-986c4e1f28a0 "})
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m2", source: "nagios", deliveryID: "azure-apim:r2\x00"})
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m3", source: "prometheus", body: []byte(`{"alerts":[]}`),
		deliveryID: strings.Repeat("d", maxAlertDeliveryID+10)})
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m4", source: "prometheus", body: []byte(`{"alerts":[]}`)})

	if len(store.inserts) != 4 {
		t.Fatalf("inserts = %d, want one per message", len(store.inserts))
	}
	for i, want := range []string{"azure-apim:1baf10e2-4856-4d56-9700-986c4e1f28a0", "azure-apim:r2",
		strings.Repeat("d", maxAlertDeliveryID), ""} {
		for j, r := range store.inserts[i] {
			if r.DeliveryID != want {
				t.Errorf("message %d row %d: delivery id %q, want %q", i+1, j, r.DeliveryID, want)
			}
		}
	}
	if store.inserts[1][0].ErrorReason == "" {
		t.Fatal("message 2 should be stored as an error row")
	}
}

func TestAlertConsumer_KeepsUnreadableMessagesAsErrorRows(t *testing.T) {
	cases := map[string]struct {
		source, wantReason, wantSource string
	}{
		"no source":        {source: "", wantReason: domain.AlertErrorNoSource},
		"unknown source":   {source: "nagios", wantReason: domain.AlertErrorUnknownSource, wantSource: "nagios"},
		"transform failed": {source: "broken", wantReason: domain.AlertErrorTransformFailed, wantSource: "broken"},
		"no alerts":        {source: "empty", wantReason: domain.AlertErrorNoAlerts, wantSource: "empty"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store, q := &fakeAlertStore{}, newFakeAlertQueue("standard-queue")
			c := newTestConsumer(store, nil, nil, 1)
			handleOne(t, c, q, domain.AlertTierStandard, fakeQueueMessage{id: "m2", source: tc.source, body: []byte("not json")})

			if len(store.inserts) != 1 || len(store.inserts[0]) != 1 {
				t.Fatalf("inserts = %v, want one error row", store.inserts)
			}
			r := store.inserts[0][0]
			if r.ErrorReason != tc.wantReason || r.Error == "" || r.Source != tc.wantSource || r.Alert != nil || r.Fingerprint != "" ||
				string(r.RawBody) != "not json" || r.MessageID != "standard-queue/m2" || r.Tier != domain.AlertTierStandard {
				t.Fatalf("row = %+v, want an error row %s with the raw body", r, tc.wantReason)
			}
			if completed, _, _ := q.snapshot(); !slices.Equal(completed, []string{"m2"}) {
				t.Errorf("completed %v, want the message completed: it is kept, never retried", completed)
			}
		})
	}
}

// An unreadable message publishes nothing, so it must be logged with its reason, and never with the payload.
func TestAlertConsumer_LogsUnreadableMessages(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	store, q := &fakeAlertStore{}, newFakeAlertQueue("standard-queue")
	c := newTestConsumer(store, nil, nil, 1)
	handleOne(t, c, q, domain.AlertTierStandard, fakeQueueMessage{id: "m9", source: "nagios", body: []byte("secret-payload")})

	logged := buf.String()
	for _, want := range []string{"could not be read", "messageId=m9", "source=nagios", "reason=" + domain.AlertErrorUnknownSource} {
		if !strings.Contains(logged, want) {
			t.Errorf("log %q does not contain %q", logged, want)
		}
	}
	if strings.Contains(logged, "secret-payload") {
		t.Errorf("log %q quotes the payload", logged)
	}
}

// noSleep records the waits a test consumer asks for and returns at once.
func noSleep(c *AlertConsumer) *[]time.Duration {
	var slept []time.Duration
	c.sleep = func(ctx context.Context, d time.Duration) bool {
		slept = append(slept, d)
		return ctx.Err() == nil
	}
	return &slept
}

func TestAlertConsumer_GivesTheMessageBackWhenTheDatabaseIsDown(t *testing.T) {
	down := errors.New("connection refused")
	store, q := &fakeAlertStore{insertErrs: []error{down, down, down, down}}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	slept := noSleep(c)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m3", source: "prometheus"})

	if len(store.inserts) != 4 || !slices.Equal(*slept, alertStoreRetryDelays) {
		t.Fatalf("%d store attempts after waits %v; want 4, after %v", len(store.inserts), *slept, alertStoreRetryDelays)
	}

	completed, abandoned, deadLetters := q.snapshot()
	if len(completed) != 0 || !slices.Equal(abandoned, []string{"m3"}) || len(deadLetters) != 0 {
		t.Fatalf("completed %v, abandoned %v, dead-lettered %v; want m3 given back for redelivery", completed, abandoned, deadLetters)
	}
}

func TestAlertConsumer_KeepsARefusedMessageAsAnErrorRow(t *testing.T) {
	refused := &pgconn.PgError{Code: "23514", Message: "check constraint"}
	store, q := &fakeAlertStore{insertErrs: []error{refused}}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m4", source: "prometheus", body: []byte("{}")})

	if len(store.inserts) != 2 || len(store.inserts[1]) != 1 || store.inserts[1][0].ErrorReason != domain.AlertErrorStoreRefused || string(store.inserts[1][0].RawBody) != "{}" {
		t.Fatalf("inserts = %+v, want the alerts, then one StoreRefused error row with the raw body", store.inserts)
	}
	if completed, _, _ := q.snapshot(); !slices.Equal(completed, []string{"m4"}) {
		t.Errorf("completed %v, want m4 completed once its error row is stored", completed)
	}
}

func TestAlertConsumer_DeadLettersOnlyWhenEvenTheErrorRowIsRefused(t *testing.T) {
	refused := &pgconn.PgError{Code: "22001", Message: "value too long"}
	store, q := &fakeAlertStore{insertErrs: []error{refused, refused}}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m5", source: "prometheus"})

	completed, abandoned, deadLetters := q.snapshot()
	if len(completed) != 0 || len(abandoned) != 0 || !slices.Equal(deadLetters, []string{"m5:" + domain.AlertErrorStoreRefused}) {
		t.Fatalf("completed %v, abandoned %v, dead-lettered %v; want m5 dead-lettered", completed, abandoned, deadLetters)
	}
}

func TestAlertConsumer_AFreeWorkerTakesPriorityFirst(t *testing.T) {
	q := newFakeAlertQueue("q")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &fakeAlertStore{onInsert: func(n int) {
		if n == 4 {
			cancel()
		}
	}}
	c := newTestConsumer(store, nil, nil, 1)
	priority, standard := make(chan *heldAlertMessage, 4), make(chan *heldAlertMessage, 4)
	for _, id := range []string{"s1", "s2"} {
		standard <- c.hold(ctx, q, domain.AlertTierStandard, fakeQueueMessage{id: id, source: "prometheus"})
	}
	for _, id := range []string{"p1", "p2"} {
		priority <- c.hold(ctx, q, domain.AlertTierPriority, fakeQueueMessage{id: id, source: "prometheus"})
	}

	c.work(ctx, priority, standard, alertIntakeTokens{high: make(chan struct{}, 4), standard: make(chan struct{}, 4)})

	var order []domain.AlertTier
	for _, rows := range store.inserts {
		order = append(order, rows[0].Tier)
	}
	want := []domain.AlertTier{domain.AlertTierPriority, domain.AlertTierPriority, domain.AlertTierStandard, domain.AlertTierStandard}
	if !slices.Equal(order, want) {
		t.Fatalf("stored in order %v, want both priority messages before the standard ones", order)
	}
}

func TestAlertConsumer_RenewsTheLockWhileAMessageIsHeld(t *testing.T) {
	release := make(chan struct{})
	store, q := &fakeAlertStore{block: release}, newFakeAlertQueue("priority-queue")
	q.renewInterval = 5 * time.Millisecond
	c := newTestConsumer(store, nil, nil, 1)
	h := c.hold(context.Background(), q, domain.AlertTierPriority, fakeQueueMessage{id: "m6", source: "prometheus"})
	done := make(chan struct{})
	go func() { c.handle(context.Background(), h); close(done) }()

	deadline := time.After(5 * time.Second)
	for {
		q.mu.Lock()
		n := q.renewals["m6"]
		q.mu.Unlock()
		if n >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("renewals = %d while the message was held, want at least 2", n)
		case <-time.After(5 * time.Millisecond):
		}
	}
	close(release)
	<-done
	q.mu.Lock()
	after := q.renewals["m6"]
	q.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	q.mu.Lock()
	later := q.renewals["m6"]
	q.mu.Unlock()
	if later != after {
		t.Errorf("renewals went on after the message was settled: %d then %d", after, later)
	}
}

func TestAlertConsumer_ShutdownFinishesInFlightAndGivesTheRestBack(t *testing.T) {
	release := make(chan struct{})
	store := &fakeAlertStore{block: release}
	q := newFakeAlertQueue("priority-queue",
		fakeQueueMessage{id: "m1", source: "prometheus"}, fakeQueueMessage{id: "m2", source: "prometheus"})
	c := newTestConsumer(store, []AlertQueue{q}, nil, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()

	// Wait until one message is being stored and the other waits in the channel.
	deadline := time.After(5 * time.Second)
	for {
		q.mu.Lock()
		left := len(q.pending)
		q.mu.Unlock()
		if left == 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("the consumer never received the messages")
		case <-time.After(5 * time.Millisecond):
		}
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after shutdown")
	}
	completed, abandoned, _ := q.snapshot()
	if !slices.Equal(completed, []string{"m1"}) || !slices.Equal(abandoned, []string{"m2"}) {
		t.Fatalf("completed %v, abandoned %v; want m1 finished and m2 given back", completed, abandoned)
	}
}

func TestAlertConsumer_PublishesTheMessagesAlertsBeforeItCompletes(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	outbox := &fakeOutbox{byMessage: map[string][]domain.AlertToPublish{
		"priority-queue/m7": {toPublish("ALT000000001", "fp-a", domain.AlertTierPriority), toPublish("ALT000000002", "fp-b", domain.AlertTierPriority)}}}
	c, _, producer := newPublishingTestConsumer(&fakeAlertStore{}, outbox, &fakeAlertProducer{}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m7", source: "prometheus"})

	if got := producer.ids(); !slices.Equal(got, []string{"ALT000000001", "ALT000000002"}) {
		t.Fatalf("published %v, want the message's alerts in order", got)
	}
	if completed, abandoned, _ := q.snapshot(); !slices.Equal(completed, []string{"m7"}) || len(abandoned) != 0 {
		t.Fatalf("completed %v, abandoned %v; want m7 completed only after the publish", completed, abandoned)
	}
}

func TestAlertConsumer_ARedeliveryThatStoresNothingStillPublishes(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	// The rows were stored by an earlier delivery whose publish failed: the insert finds them and stores nothing new.
	store := &fakeAlertStore{insertErrs: nil}
	outbox := &fakeOutbox{byMessage: map[string][]domain.AlertToPublish{"priority-queue/m8": {toPublish("ALT000000009", "fp-a", domain.AlertTierPriority)}}}
	c, _, producer := newPublishingTestConsumer(store, outbox, &fakeAlertProducer{}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m8", source: "prometheus"})

	if got := producer.ids(); !slices.Equal(got, []string{"ALT000000009"}) {
		t.Fatalf("published %v, want the undecided alert the earlier delivery stored", got)
	}
	if completed, _, _ := q.snapshot(); !slices.Equal(completed, []string{"m8"}) {
		t.Fatalf("completed %v, want m8", completed)
	}
}

func TestAlertConsumer_AFailedPublishGivesTheMessageBack(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	outbox := &fakeOutbox{byMessage: map[string][]domain.AlertToPublish{"priority-queue/m9": {toPublish("ALT000000010", "fp-a", domain.AlertTierPriority)}}}
	c, _, _ := newPublishingTestConsumer(&fakeAlertStore{}, outbox, &fakeAlertProducer{failAll: true}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m9", source: "prometheus"})

	completed, abandoned, _ := q.snapshot()
	if len(completed) != 0 || !slices.Equal(abandoned, []string{"m9"}) {
		t.Fatalf("completed %v, abandoned %v; want m9 given back, never completed unpublished", completed, abandoned)
	}
	if !slices.Equal(outbox.unmarked, []string{"ALT000000010"}) {
		t.Fatalf("unmarked %v, want the alert back in the outbox for the sweep", outbox.unmarked)
	}
}

func TestAlertConsumer_AnErrorRowNeedsNoPublish(t *testing.T) {
	q := newFakeAlertQueue("standard-queue")
	c, _, producer := newPublishingTestConsumer(&fakeAlertStore{}, &fakeOutbox{}, &fakeAlertProducer{failAll: true}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierStandard, fakeQueueMessage{id: "m10", source: "nagios"})

	if completed, _, _ := q.snapshot(); !slices.Equal(completed, []string{"m10"}) || len(producer.ids()) != 0 {
		t.Fatalf("completed %v, published %v; want the error row completed with nothing published, even with the broker down", completed, producer.ids())
	}
}

func TestAlertConsumer_AMessageWithNothingToPublishLeavesTheBreakerOpen(t *testing.T) {
	q := newFakeAlertQueue("standard-queue")
	c, _, _ := newPublishingTestConsumer(&fakeAlertStore{}, &fakeOutbox{}, &fakeAlertProducer{}, nil, nil, 1)
	for range alertBreakerThreshold {
		c.breaker.failed(context.Background())
	}

	handleOne(t, c, q, domain.AlertTierStandard, fakeQueueMessage{id: "m11", source: "nagios"})

	if d := c.breaker.pause(); d == 0 {
		t.Fatal("an error row closed the breaker; only a publish that reached the hub may")
	}
}

func TestAlertPublishBreaker_PausesAfterRepeatedFailuresAndClosesOnSuccess(t *testing.T) {
	now := testAlertReceivedOn
	b := newAlertPublishBreaker(func() time.Time { return now })
	ctx := context.Background()
	b.failed(ctx)
	b.failed(ctx)
	if d := b.pause(); d != 0 {
		t.Fatalf("pause after 2 failures = %s, want none below the threshold", d)
	}
	b.failed(ctx)
	if d := b.pause(); d != alertBreakerMinPause {
		t.Fatalf("pause after 3 failures = %s, want %s", d, alertBreakerMinPause)
	}
	b.failed(ctx)
	if d := b.pause(); d != 2*alertBreakerMinPause {
		t.Fatalf("pause after 4 failures = %s, want it doubled", d)
	}
	for range 20 {
		b.failed(ctx)
	}
	if d := b.pause(); d != alertBreakerMaxPause {
		t.Fatalf("pause after many failures = %s, want the cap %s", d, alertBreakerMaxPause)
	}
	now = now.Add(alertBreakerMaxPause)
	if d := b.pause(); d != 0 {
		t.Fatalf("pause once it ran out = %s, want none", d)
	}
	b.failed(ctx)
	b.succeeded()
	if d := b.pause(); d != 0 {
		t.Fatalf("pause after a success = %s, want the breaker closed", d)
	}
}

func TestAlertConsumer_ReceiversWaitWhileTheBreakerIsOpen(t *testing.T) {
	q := newFakeAlertQueue("priority-queue", fakeQueueMessage{id: "m11", source: "prometheus"})
	c := newTestConsumer(&fakeAlertStore{}, nil, nil, 1)
	for range alertBreakerThreshold {
		c.breaker.failed(context.Background())
	}
	ctx, cancel := context.WithCancel(context.Background())
	var slept []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) bool {
		slept = append(slept, d)
		cancel()
		return false
	}
	c.receive(ctx, q, domain.AlertTierPriority, make(chan *heldAlertMessage, 1), make(chan struct{}, 1))

	q.mu.Lock()
	left := len(q.pending)
	q.mu.Unlock()
	if len(slept) != 1 || slept[0] <= 0 || left != 1 {
		t.Fatalf("slept %v with %d message(s) left; want one pause and nothing received while the breaker is open", slept, left)
	}
}

func TestAlertConsumer_RetriesABriefDatabaseFailureWhileHoldingTheMessage(t *testing.T) {
	store, q := &fakeAlertStore{insertErrs: []error{errors.New("connection reset")}}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	slept := noSleep(c)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m6", source: "prometheus"})

	completed, abandoned, _ := q.snapshot()
	if !slices.Equal(completed, []string{"m6"}) || len(abandoned) != 0 || len(store.inserts) != 2 || !slices.Equal(*slept, alertStoreRetryDelays[:1]) {
		t.Fatalf("completed %v, abandoned %v, %d attempts after %v; want m6 stored on the retry and completed", completed, abandoned, len(store.inserts), *slept)
	}
}

func TestAlertConsumer_DoesNotRetryARefusal(t *testing.T) {
	refused := &pgconn.PgError{Code: "23514", Message: "check constraint"}
	store, q := &fakeAlertStore{insertErrs: []error{refused}}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	slept := noSleep(c)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m7", source: "prometheus"})

	if len(*slept) != 0 {
		t.Fatalf("waited %v before the error row; a refusal fails the same way every time and is not retried", *slept)
	}
}

func TestAlertConsumer_ReceivedOnPrefersTheGatewayTimeThenTheQueueTime(t *testing.T) {
	c := newTestConsumer(&fakeAlertStore{}, nil, nil, 1)
	gateway := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	queue := gateway.Add(90 * time.Second)
	cases := map[string]struct {
		msg  fakeQueueMessage
		want time.Time
	}{
		"gateway time":         {fakeQueueMessage{receivedAt: gateway, enqueuedOn: queue}, gateway},
		"queue time":           {fakeQueueMessage{enqueuedOn: queue}, queue},
		"neither: local clock": {fakeQueueMessage{}, testAlertReceivedOn.UTC()},
	}
	for name, tc := range cases {
		if got := c.receivedOn(tc.msg); !got.Equal(tc.want) {
			t.Errorf("%s: receivedOn = %s, want %s", name, got, tc.want)
		}
	}
}

func TestStorableAlert_CleansEveryTextField(t *testing.T) {
	var a model.Alert
	v := reflect.ValueOf(&a).Elem()
	for i := range v.NumField() {
		if v.Field(i).Kind() == reflect.String {
			v.Field(i).SetString("a\x00b\xffc")
		}
	}
	stored := storableAlert(a)
	// The raw payload is kept once per message in raw_body and the delivery id in delivery_id; alert has no column for
	// the source topic and account.
	leftOut := map[string]bool{"RawPayload": true, "DeliveryID": true, "SourceTopic": true, "SourceAccount": true}
	got := reflect.ValueOf(stored)
	for i := range got.NumField() {
		name, f := got.Type().Field(i).Name, got.Field(i)
		if f.Kind() != reflect.String {
			continue
		}
		if leftOut[name] {
			if f.String() != "" {
				t.Errorf("%s = %q, want it left out of the stored alert", name, f.String())
			}
			continue
		}
		if f.String() != "ab\uFFFDc" {
			t.Errorf("%s = %q, want NUL dropped and invalid UTF-8 replaced", name, f.String())
		}
	}
	body, err := json.Marshal(storableAlert(model.Alert{MetricName: "cpu\x00 high"}))
	if err != nil || strings.Contains(string(body), `\u0000`) {
		t.Fatalf("stored alert %s (%v) still carries a NUL, which jsonb refuses", body, err)
	}
}

// Every field is cut to its column's length in alert, on a character boundary, so a long value never makes the
// database refuse the message.
func TestStorableAlert_CutsEveryFieldToItsColumn(t *testing.T) {
	long := strings.Repeat("é", 300)
	stored := storableAlert(model.Alert{Source: long, Service: long, Environment: long, MetricName: long, Severity: long,
		Category: long, UniqueIdentifier: long, AssignmentGroup: long})
	for name, tc := range map[string]struct {
		got string
		max int
	}{
		"source": {stored.Source, 255}, "service": {stored.Service, 255}, "environment": {stored.Environment, 100},
		"metric_name": {stored.MetricName, 255}, "severity": {stored.Severity, 50}, "category": {stored.Category, 100},
		"unique_identifier": {stored.UniqueIdentifier, 255}, "assignment_group": {stored.AssignmentGroup, 255},
	} {
		if n := utf8.RuneCountInString(tc.got); n != tc.max || !utf8.ValidString(tc.got) {
			t.Errorf("%s: %d characters (valid %v), want %d", name, n, utf8.ValidString(tc.got), tc.max)
		}
	}
}

func TestAlertConsumer_EachTierHasItsOwnIntakeTokensWhenBothAreConfigured(t *testing.T) {
	p, s := newFakeAlertQueue("priority-queue"), newFakeAlertQueue("standard-queue")
	both := newTestConsumer(&fakeAlertStore{}, []AlertQueue{p}, []AlertQueue{s}, 3).intakeTokens()
	if both.high == both.standard || len(both.high) != 3 || len(both.standard) != 3 {
		t.Fatalf("both tiers: high %d, standard %d, shared %v; want 3 each, separate", len(both.high), len(both.standard), both.high == both.standard)
	}
	one := newTestConsumer(&fakeAlertStore{}, nil, []AlertQueue{s}, 3).intakeTokens()
	if one.high != one.standard || len(one.standard) != 6 {
		t.Fatalf("standard only: %d tokens, shared %v; want all 6 for the one tier", len(one.standard), one.high == one.standard)
	}
}

// The gateway's delivery id keys the stored message, so one request sent twice (a retry after a lost reply, even to the
// other tier's queue, under a new queue message id) is stored once, and both deliveries are completed.
func TestAlertConsumer_AGatewayDeliveryIDIsStoredOnceWhicheverQueueItCameThrough(t *testing.T) {
	store := &fakeAlertStore{}
	priority, standard := newFakeAlertQueue("priority-queue"), newFakeAlertQueue("standard-queue")
	c := newTestConsumer(store, nil, nil, 1)

	handleOne(t, c, priority, domain.AlertTierPriority, fakeQueueMessage{id: "m1", deliveryID: " cloud_gateway:9f2c ", source: "prometheus", body: []byte("{}")})
	handleOne(t, c, standard, domain.AlertTierStandard, fakeQueueMessage{id: "m2", deliveryID: "cloud_gateway:9f2c", source: "prometheus", body: []byte("{}")})

	if len(store.inserts) != 1 {
		t.Fatalf("inserts = %d, want the request stored once", len(store.inserts))
	}
	for _, r := range store.inserts[0] {
		if r.MessageID != "cloud_gateway:9f2c" {
			t.Errorf("message id = %q, want the gateway's delivery id", r.MessageID)
		}
	}
	if completed, _, _ := priority.snapshot(); !slices.Equal(completed, []string{"m1"}) {
		t.Errorf("priority completed %v, want m1", completed)
	}
	if completed, _, _ := standard.snapshot(); !slices.Equal(completed, []string{"m2"}) {
		t.Errorf("standard completed %v, want the duplicate m2 completed too", completed)
	}
}

func TestAlertConsumer_KeysByQueueIDWithoutAUsableGatewayDeliveryID(t *testing.T) {
	// A delivery id with a "/" could equal another message's queue key, so it is not used as a key.
	cases := map[string]string{"none": "", "blank": "   ", "too long": strings.Repeat("x", maxAlertMessageKey+1), "not text": "id\x00",
		"a queue key's shape": "standard-queue/m9"}
	for name, deliveryID := range cases {
		t.Run(name, func(t *testing.T) {
			store, q := &fakeAlertStore{}, newFakeAlertQueue("priority-queue")
			c := newTestConsumer(store, nil, nil, 1)
			handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m1", deliveryID: deliveryID, source: "prometheus", body: []byte("{}")})
			if len(store.inserts) != 1 || store.inserts[0][0].MessageID != "priority-queue/m1" {
				t.Fatalf("inserts = %v, want the rows keyed priority-queue/m1", store.inserts)
			}
		})
	}
}

// A redelivered message is already stored: it reserves no ids, so the ALT numbers have no gaps from redeliveries.
func TestAlertConsumer_ARedeliveryReservesNoAlertIDs(t *testing.T) {
	store, q := &fakeAlertStore{}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	m := fakeQueueMessage{id: "m1", source: "prometheus", body: []byte("{}")}
	for range 5 {
		handleOne(t, c, q, domain.AlertTierPriority, m)
	}
	if store.reserved != 2 || len(store.inserts) != 1 {
		t.Errorf("reserved %d ids over %d inserts, want the message's 2 ids reserved once", store.reserved, len(store.inserts))
	}
	if completed, _, _ := q.snapshot(); len(completed) != 5 {
		t.Errorf("completed %d deliveries, want all 5", len(completed))
	}
}

// A message stored under its queue key before the gateway sent delivery ids, then delivered again with one (its completion
// failed across the deploy), is found under its queue key: nothing is stored twice, and its alerts are published under
// that key.
func TestAlertConsumer_AMessageStoredUnderItsQueueKeyKeepsIt(t *testing.T) {
	store, q := &fakeAlertStore{stored: map[string]bool{"priority-queue/m1": true}}, newFakeAlertQueue("priority-queue")
	outbox := &fakeOutbox{}
	c, _, _ := newPublishingTestConsumer(store, outbox, &fakeAlertProducer{}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m1", deliveryID: "cloud_gateway:9f2c", source: "prometheus", body: []byte("{}")})

	if len(store.inserts) != 0 || store.reserved != 0 {
		t.Errorf("%d inserts, %d ids reserved; want the message found under its queue key and nothing stored", len(store.inserts), store.reserved)
	}
	if got := outbox.markedMessages(); !slices.Equal(got, []string{"priority-queue/m1"}) {
		t.Errorf("published message keys %v, want the queue key it was stored under", got)
	}
	if completed, _, _ := q.snapshot(); !slices.Equal(completed, []string{"m1"}) {
		t.Errorf("completed %v, want m1", completed)
	}
}
