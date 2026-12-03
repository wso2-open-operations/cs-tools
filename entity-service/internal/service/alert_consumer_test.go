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
func (m fakeQueueMessage) Body() []byte          { return m.body }
func (m fakeQueueMessage) ContentType() string   { return m.contentType }
func (m fakeQueueMessage) Source() string        { return m.source }
func (m fakeQueueMessage) EnqueuedOn() time.Time { return m.enqueuedOn }
func (m fakeQueueMessage) ReceivedAt() time.Time { return m.receivedAt }
func (m fakeQueueMessage) DeliveryID() string    { return m.deliveryID }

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

// fakeAlertStore records the alerts it is asked to store, numbering them in order; storeErrs are returned by successive
// StoreAlerts calls, and existing holds what a delivery id already stored, as a redelivery finds it.
type fakeAlertStore struct {
	mu          sync.Mutex
	next        int
	inserts     [][]domain.NewAlert
	deliveryIDs []string
	storeErrs   []error
	existing    map[string][]domain.StoredAlert
	// block, when set, holds every StoreAlerts until it is closed.
	block chan struct{}
	// onInsert runs after each store is recorded.
	onInsert func(n int)
}

func (s *fakeAlertStore) StoreAlerts(_ context.Context, deliveryID string, rows []domain.NewAlert) ([]domain.StoredAlert, bool, error) {
	if s.block != nil {
		<-s.block
	}
	s.mu.Lock()
	var err error
	if len(s.storeErrs) > 0 {
		err, s.storeErrs = s.storeErrs[0], s.storeErrs[1:]
	}
	if existing, ok := s.existing[deliveryID]; ok && deliveryID != "" && err == nil {
		s.mu.Unlock()
		return slices.Clone(existing), false, nil
	}
	s.inserts = append(s.inserts, slices.Clone(rows))
	s.deliveryIDs = append(s.deliveryIDs, deliveryID)
	n := len(s.inserts)
	var stored []domain.StoredAlert
	if err == nil {
		for _, r := range rows {
			s.next++
			stored = append(stored, domain.StoredAlert{ID: fmt.Sprintf("ALT%09d", s.next), Alert: r.Alert, RawBody: r.RawBody, DeliveryID: r.DeliveryID})
		}
	}
	onInsert := s.onInsert
	s.mu.Unlock()
	if onInsert != nil {
		onInsert(n)
	}
	if err != nil {
		return nil, false, err
	}
	return stored, true, nil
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

// fakeDecider records the alerts it is asked to decide; errs are returned by successive Decide calls, failAll by every one.
type fakeDecider struct {
	mu      sync.Mutex
	decided []string
	errs    []error
	failAll bool
}

func (d *fakeDecider) Decide(_ context.Context, a domain.StoredAlert) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.decided = append(d.decided, a.ID)
	if d.failAll {
		return errors.New("incident service unavailable")
	}
	if len(d.errs) > 0 {
		err := d.errs[0]
		d.errs = d.errs[1:]
		return err
	}
	return nil
}

func (d *fakeDecider) ids() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.decided)
}

func storedAlert(id string) domain.StoredAlert {
	return domain.StoredAlert{ID: id, Alert: json.RawMessage(`{"service":"svc","metric_name":"cpu","source":"Azure"}`), RawBody: []byte(`{"raw":"` + id + `"}`)}
}

func newTestConsumer(store *fakeAlertStore, priority, standard []AlertQueue, concurrency int) *AlertConsumer {
	c, _ := newDecidingTestConsumer(store, &fakeDecider{}, priority, standard, concurrency)
	return c
}

func newDecidingTestConsumer(store *fakeAlertStore, decider *fakeDecider, priority, standard []AlertQueue, concurrency int) (*AlertConsumer, *fakeDecider) {
	c := NewAlertConsumer(store, decider, twoAlertTransform, priority, standard, AlertConsumerConfig{Concurrency: concurrency})
	c.now = func() time.Time { return testAlertReceivedOn }
	return c, decider
}

func handleOne(t *testing.T, c *AlertConsumer, q *fakeAlertQueue, tier domain.AlertTier, m AlertQueueMessage) {
	t.Helper()
	c.handle(context.Background(), c.hold(context.Background(), q, tier, m))
}

func TestAlertConsumer_StoresEveryAlertThenCompletes(t *testing.T) {
	store, q := &fakeAlertStore{}, newFakeAlertQueue("priority-queue")
	c, decider := newDecidingTestConsumer(store, &fakeDecider{}, nil, nil, 1)
	body := []byte(`{"alerts":[]}`)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m1", source: " Prometheus ", contentType: "application/json", body: body})

	if len(store.inserts) != 1 || len(store.inserts[0]) != 2 {
		t.Fatalf("inserts = %v, want one store of two alerts", store.inserts)
	}
	for i, r := range store.inserts[0] {
		var a model.Alert
		if err := json.Unmarshal(r.Alert, &a); err != nil {
			t.Fatal(err)
		}
		if a.Source != "Prometheus" || r.Tier != domain.AlertTierPriority || !r.ReceivedOn.Equal(testAlertReceivedOn) {
			t.Errorf("alert %d = %+v, want the transform's alert with its tier and arrival", i, r)
		}
		// Every alert keeps the body it came in.
		if string(r.RawBody) != string(body) {
			t.Errorf("alert %d raw body = %q, want the message body", i, r.RawBody)
		}
	}
	if got := decider.ids(); !slices.Equal(got, []string{"ALT000000001", "ALT000000002"}) {
		t.Errorf("decided %v, want both stored alerts in order", got)
	}
	if completed, abandoned, _ := q.snapshot(); !slices.Equal(completed, []string{"m1"}) || len(abandoned) != 0 {
		t.Errorf("completed %v, abandoned %v; want m1 completed after the store and the decisions", completed, abandoned)
	}
}

// Every alert of a message keeps the gateway's delivery_id, cleaned and bounded like other text, and the store is
// asked by that delivery id whether the message was already stored.
func TestAlertConsumer_StoresTheDeliveryIDOnEveryAlert(t *testing.T) {
	store, q := &fakeAlertStore{}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m1", source: "prometheus", body: []byte(`{"alerts":[]}`),
		deliveryID: " azure-apim:1baf10e2-4856-4d56-9700-986c4e1f28a0 "})
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m2", source: "prometheus", body: []byte(`{"alerts":[]}`), deliveryID: "azure-apim:r2\x00"})
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m5", source: "prometheus", body: []byte(`{"alerts":[]}`), deliveryID: "priority-queue/m1"})
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m3", source: "prometheus", body: []byte(`{"alerts":[]}`),
		deliveryID: strings.Repeat("d", maxAlertDeliveryID+10)})
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m4", source: "prometheus", body: []byte(`{"alerts":[]}`)})

	if len(store.inserts) != 5 {
		t.Fatalf("inserts = %d, want one per message", len(store.inserts))
	}
	// A gateway id is used only as sent: one that would be cleaned or cut, or that has a "/" (so could match a queue key),
	// falls back to the queue's own identity for the message, as does a message with none.
	for i, want := range []string{"azure-apim:1baf10e2-4856-4d56-9700-986c4e1f28a0", "priority-queue/m2",
		"priority-queue/m5", "priority-queue/m3", "priority-queue/m4"} {
		if store.deliveryIDs[i] != want {
			t.Errorf("message %d stored under delivery id %q, want %q", i+1, store.deliveryIDs[i], want)
		}
		for j, r := range store.inserts[i] {
			if r.DeliveryID != want {
				t.Errorf("message %d alert %d: delivery id %q, want %q", i+1, j, r.DeliveryID, want)
			}
		}
	}
}

func TestAlertConsumer_DeadLettersUnreadableMessages(t *testing.T) {
	cases := map[string]struct {
		source, wantReason string
	}{
		"no source":        {source: "", wantReason: domain.AlertErrorNoSource},
		"unknown source":   {source: "nagios", wantReason: domain.AlertErrorUnknownSource},
		"transform failed": {source: "broken", wantReason: domain.AlertErrorTransformFailed},
		"no alerts":        {source: "empty", wantReason: domain.AlertErrorNoAlerts},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store, q := &fakeAlertStore{}, newFakeAlertQueue("standard-queue")
			c := newTestConsumer(store, nil, nil, 1)
			handleOne(t, c, q, domain.AlertTierStandard, fakeQueueMessage{id: "m2", source: tc.source, body: []byte("not json")})

			if len(store.inserts) != 0 {
				t.Fatalf("inserts = %v, want nothing stored for an unreadable message", store.inserts)
			}
			completed, abandoned, deadLetters := q.snapshot()
			if len(completed) != 0 || len(abandoned) != 0 || !slices.Equal(deadLetters, []string{"m2:" + tc.wantReason}) {
				t.Errorf("completed %v, abandoned %v, dead-lettered %v; want m2 dead-lettered as %s", completed, abandoned, deadLetters, tc.wantReason)
			}
		})
	}
}

// An unreadable message is dead-lettered, so it must be logged with its reason, and never with the payload.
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

// A queue name too long for the key column is hashed with the message id, never cut, so two messages never share a key.
func TestStoreKey_HashesAQueueIdentityTooLongForTheColumn(t *testing.T) {
	q := newFakeAlertQueue(strings.Repeat("q", 260))
	c := newTestConsumer(&fakeAlertStore{}, nil, nil, 1)
	one := storeKey(c.hold(context.Background(), q, domain.AlertTierStandard, fakeQueueMessage{id: "m1"}))
	two := storeKey(c.hold(context.Background(), q, domain.AlertTierStandard, fakeQueueMessage{id: "m2"}))
	if one == two || utf8.RuneCountInString(one) > maxAlertDeliveryID || !strings.HasPrefix(one, "queue-message-sha256/") {
		t.Fatalf("keys %q and %q; want two different hashed keys within %d characters", one, two, maxAlertDeliveryID)
	}
	if again := storeKey(c.hold(context.Background(), q, domain.AlertTierStandard, fakeQueueMessage{id: "m1"})); again != one {
		t.Fatalf("redelivery key %q, want the same key %q", again, one)
	}
}

// A database outage at store time counts towards the breaker, so repeated failures pause intake.
func TestAlertConsumer_AStoreFailureCountsTowardsTheBreaker(t *testing.T) {
	down := errors.New("connection refused")
	var errs []error
	for range alertBreakerThreshold * (len(alertStoreRetryDelays) + 1) {
		errs = append(errs, down)
	}
	store, q := &fakeAlertStore{storeErrs: errs}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	noSleep(c)
	for i := range alertBreakerThreshold {
		handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: fmt.Sprintf("m%d", i), source: "prometheus"})
	}
	if d := c.breaker.pause(); d <= 0 {
		t.Fatalf("pause after %d failed stores = %s, want the breaker open", alertBreakerThreshold, d)
	}
}

func TestAlertConsumer_GivesTheMessageBackWhenTheDatabaseIsDown(t *testing.T) {
	down := errors.New("connection refused")
	store, q := &fakeAlertStore{storeErrs: []error{down, down, down, down}}, newFakeAlertQueue("priority-queue")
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

func TestAlertConsumer_DeadLettersARefusedMessage(t *testing.T) {
	refused := &pgconn.PgError{Code: "23514", Message: "check constraint"}
	store, q := &fakeAlertStore{storeErrs: []error{refused}}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m5", source: "prometheus", body: []byte("{}")})

	completed, abandoned, deadLetters := q.snapshot()
	if len(store.inserts) != 1 || len(completed) != 0 || len(abandoned) != 0 || !slices.Equal(deadLetters, []string{"m5:" + domain.AlertErrorStoreRefused}) {
		t.Fatalf("%d stores, completed %v, abandoned %v, dead-lettered %v; want one store, then m5 dead-lettered",
			len(store.inserts), completed, abandoned, deadLetters)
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

func TestAlertConsumer_ARedeliveryThatStoresNothingStillDecides(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	// An earlier delivery of the message stored its alert, then its decision failed: the store finds it by delivery id.
	store := &fakeAlertStore{existing: map[string][]domain.StoredAlert{"azure-apim:r8": {storedAlert("ALT000000009")}}}
	c, decider := newDecidingTestConsumer(store, &fakeDecider{}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m8", source: "prometheus", deliveryID: "azure-apim:r8"})

	if len(store.inserts) != 0 {
		t.Fatalf("inserts = %v, want nothing stored twice", store.inserts)
	}
	if got := decider.ids(); !slices.Equal(got, []string{"ALT000000009"}) {
		t.Fatalf("decided %v, want the alert the earlier delivery stored", got)
	}
	if completed, _, _ := q.snapshot(); !slices.Equal(completed, []string{"m8"}) {
		t.Fatalf("completed %v, want m8", completed)
	}
}

// A message with no delivery id is still recognised on redelivery, by its queue and message id.
func TestAlertConsumer_ARedeliveryWithoutADeliveryIDStoresNothingNew(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	store := &fakeAlertStore{existing: map[string][]domain.StoredAlert{"priority-queue/m12": {storedAlert("ALT000000012")}}}
	c, decider := newDecidingTestConsumer(store, &fakeDecider{}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m12", source: "prometheus"})

	if len(store.inserts) != 0 || !slices.Equal(decider.ids(), []string{"ALT000000012"}) {
		t.Fatalf("inserts %v, decided %v; want nothing stored twice and the stored alert decided again", store.inserts, decider.ids())
	}
}

// A brief failure is retried while the message is held; it is completed once the alert is decided.
func TestAlertConsumer_RetriesABriefDecisionFailureWhileHoldingTheMessage(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	c, decider := newDecidingTestConsumer(&fakeAlertStore{}, &fakeDecider{errs: []error{errors.New("connection reset")}}, nil, nil, 1)
	slept := noSleep(c)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m13", source: "prometheus"})

	if completed, _, _ := q.snapshot(); !slices.Equal(completed, []string{"m13"}) || !slices.Equal(*slept, alertDecideRetryDelays[:1]) {
		t.Fatalf("completed %v after waits %v; want m13 completed after one retry", completed, *slept)
	}
	if got := decider.ids(); !slices.Equal(got, []string{"ALT000000001", "ALT000000001", "ALT000000002"}) {
		t.Fatalf("decided %v, want the first alert retried, then the second", got)
	}
}

// A decision that keeps failing gives the message back, never completed undecided, and the alerts after it wait.
func TestAlertConsumer_AFailedDecisionGivesTheMessageBack(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	c, decider := newDecidingTestConsumer(&fakeAlertStore{}, &fakeDecider{failAll: true}, nil, nil, 1)
	slept := noSleep(c)

	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m9", source: "prometheus"})

	completed, abandoned, _ := q.snapshot()
	if len(completed) != 0 || !slices.Equal(abandoned, []string{"m9"}) || !slices.Equal(*slept, alertDecideRetryDelays) {
		t.Fatalf("completed %v, abandoned %v after waits %v; want m9 given back after every retry", completed, abandoned, *slept)
	}
	for _, id := range decider.ids() {
		if id != "ALT000000001" {
			t.Fatalf("decided %v, want only the first alert tried: the rest wait for the redelivery", decider.ids())
		}
	}
	if d := c.breaker.pause(); d != 0 {
		t.Fatalf("pause after one failed message = %s, want none below the threshold", d)
	}
}

// On shutdown no retry waits: the decision in progress finishes, then the message is given back for redelivery.
func TestAlertConsumer_AShutdownStopsTheDecisionRetries(t *testing.T) {
	q := newFakeAlertQueue("priority-queue")
	c, decider := newDecidingTestConsumer(&fakeAlertStore{}, &fakeDecider{failAll: true}, nil, nil, 1)
	slept := noSleep(c)
	ctx, cancel := context.WithCancel(context.Background())
	h := c.hold(ctx, q, domain.AlertTierPriority, fakeQueueMessage{id: "m14", source: "prometheus"})
	cancel()

	c.handle(ctx, h)

	if _, abandoned, _ := q.snapshot(); !slices.Equal(abandoned, []string{"m14"}) || len(decider.ids()) != 1 || len(*slept) != 1 {
		t.Fatalf("abandoned %v, decided %v, waits %v; want one attempt, no further wait, and m14 given back", abandoned, decider.ids(), *slept)
	}
}

func TestAlertConsumer_AnUnreadableMessageNeedsNoDecision(t *testing.T) {
	q := newFakeAlertQueue("standard-queue")
	c, decider := newDecidingTestConsumer(&fakeAlertStore{}, &fakeDecider{failAll: true}, nil, nil, 1)

	handleOne(t, c, q, domain.AlertTierStandard, fakeQueueMessage{id: "m10", source: "nagios"})

	if _, _, deadLetters := q.snapshot(); len(deadLetters) != 1 || len(decider.ids()) != 0 {
		t.Fatalf("dead-lettered %v, decided %v; want it dead-lettered with nothing decided", deadLetters, decider.ids())
	}
}

func TestAlertConsumer_AMessageWithNothingToDecideLeavesTheBreakerOpen(t *testing.T) {
	q := newFakeAlertQueue("standard-queue")
	c, _ := newDecidingTestConsumer(&fakeAlertStore{}, &fakeDecider{}, nil, nil, 1)
	for range alertBreakerThreshold {
		c.breaker.failed(context.Background())
	}

	handleOne(t, c, q, domain.AlertTierStandard, fakeQueueMessage{id: "m11", source: "nagios"})

	if d := c.breaker.pause(); d == 0 {
		t.Fatal("a dead-lettered message closed the breaker; only a message decided in full may")
	}
}

func TestAlertDecideBreaker_PausesAfterRepeatedFailuresAndClosesOnSuccess(t *testing.T) {
	now := testAlertReceivedOn
	b := newAlertDecideBreaker(func() time.Time { return now })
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
	store, q := &fakeAlertStore{storeErrs: []error{errors.New("connection reset")}}, newFakeAlertQueue("priority-queue")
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
	store, q := &fakeAlertStore{storeErrs: []error{refused}}, newFakeAlertQueue("priority-queue")
	c := newTestConsumer(store, nil, nil, 1)
	slept := noSleep(c)
	handleOne(t, c, q, domain.AlertTierPriority, fakeQueueMessage{id: "m7", source: "prometheus"})

	if len(*slept) != 0 || len(store.inserts) != 1 {
		t.Fatalf("waited %v over %d stores; a refusal fails the same way every time and is not retried", *slept, len(store.inserts))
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
	// The raw payload is kept in raw_body and the delivery id in delivery_id; alert has no column for the assignment
	// group, source topic and account.
	leftOut := map[string]bool{"RawPayload": true, "DeliveryID": true, "AssignmentGroup": true, "SourceTopic": true, "SourceAccount": true}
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
		"unique_identifier": {stored.UniqueIdentifier, 255},
	} {
		if n := utf8.RuneCountInString(tc.got); n != tc.max || !utf8.ValidString(tc.got) {
			t.Errorf("%s: %d characters (valid %v), want %d", name, n, utf8.ValidString(tc.got), tc.max)
		}
	}
	if stored.AssignmentGroup != "" {
		t.Errorf("assignment group %q, want it left out: alert has no column for it", stored.AssignmentGroup)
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
