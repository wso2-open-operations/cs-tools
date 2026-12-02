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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

// fakeOutbox stands in for the alert table as the outbox. byMessage is what MarkMessageAlertsPublished returns for a
// message; waiting is what MarkAlertsToPublish hands out, a batch at a time.
type fakeOutbox struct {
	mu         sync.Mutex
	byMessage  map[string][]domain.AlertToPublish
	waiting    []domain.AlertToPublish
	unmarked   []string
	stale      int64
	staleCalls int
	graces     []time.Duration
	markErr    error
	// marked holds the message keys MarkMessageAlertsPublished was called with.
	marked []string
}

func (o *fakeOutbox) MarkMessageAlertsPublished(_ context.Context, messageID string) ([]domain.AlertToPublish, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.marked = append(o.marked, messageID)
	if o.markErr != nil {
		return nil, o.markErr
	}
	return slices.Clone(o.byMessage[messageID]), nil
}

func (o *fakeOutbox) MarkAlertsToPublish(_ context.Context, grace time.Duration, limit int) ([]domain.AlertToPublish, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.graces = append(o.graces, grace)
	n := min(limit, len(o.waiting))
	out := slices.Clone(o.waiting[:n])
	o.waiting = o.waiting[n:]
	return out, nil
}

func (o *fakeOutbox) UnmarkPublished(_ context.Context, ids []string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.unmarked = append(o.unmarked, ids...)
	return nil
}

func (o *fakeOutbox) RepublishStale(context.Context, time.Duration) (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.staleCalls++
	return o.stale, nil
}

type publishedRecord struct {
	key   string
	value []byte
}

// fakeAlertProducer records what was published; failOn makes the publish of that alert id fail, failAll every publish.
type fakeAlertProducer struct {
	mu        sync.Mutex
	published []publishedRecord
	failOn    string
	failAll   bool
}

func (p *fakeAlertProducer) Publish(_ context.Context, key, value []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var env events.Envelope
	if p.failAll || (json.Unmarshal(value, &env) == nil && env.EntityID == p.failOn) {
		return errors.New("broker unavailable")
	}
	p.published = append(p.published, publishedRecord{key: string(key), value: value})
	return nil
}

func (p *fakeAlertProducer) ids() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var ids []string
	for _, r := range p.published {
		var env events.Envelope
		_ = json.Unmarshal(r.value, &env)
		ids = append(ids, env.EntityID)
	}
	return ids
}

func toPublish(id, fingerprint string, tier domain.AlertTier) domain.AlertToPublish {
	return domain.AlertToPublish{ID: id, Alert: json.RawMessage(`{"service":"svc","metric_name":"cpu","source":"Azure"}`),
		RawBody: []byte(`{"raw":"` + id + `"}`), Fingerprint: fingerprint, Tier: tier, ReceivedOn: testAlertReceivedOn}
}

func TestPublishAlertEvents_InOrderKeyedByFingerprintWithTheAlert(t *testing.T) {
	producer, outbox := &fakeAlertProducer{}, &fakeOutbox{}
	n, err := publishAlertEvents(context.Background(), producer, outbox,
		[]domain.AlertToPublish{toPublish("ALT000000001", "fp-a", domain.AlertTierPriority), toPublish("ALT000000002", "", domain.AlertTierStandard)})
	if err != nil || n != 2 {
		t.Fatalf("publishAlertEvents = %d, %v; want 2, nil", n, err)
	}
	if got := producer.ids(); !slices.Equal(got, []string{"ALT000000001", "ALT000000002"}) {
		t.Fatalf("published %v, want both in order", got)
	}
	if producer.published[0].key != "fp-a" || producer.published[1].key != "ALT000000002" {
		t.Errorf("keys = %q, %q; want the fingerprint, and the id for an alert without one", producer.published[0].key, producer.published[1].key)
	}
	var env events.Envelope
	if err := json.Unmarshal(producer.published[0].value, &env); err != nil || env.Type != events.TypeAlertCreated {
		t.Fatalf("envelope = %+v, %v; want alert.created", env, err)
	}
	var payload map[string]any
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	// The payload is the transformed alert itself, with its message's raw body as raw_payload; the id is the envelope's.
	if env.EntityID != "ALT000000001" || payload["service"] != "svc" || payload["metric_name"] != "cpu" || payload["raw_payload"] != `{"raw":"ALT000000001"}` {
		t.Errorf("entity %q, payload = %v; want the alert id and the stored alert with its raw payload", env.EntityID, payload)
	}
	for _, key := range []string{"alertId", "fingerprint", "tier", "receivedOn", "alert"} {
		if _, ok := payload[key]; ok {
			t.Errorf("payload has %q; it must be the alert alone", key)
		}
	}
}

// An alert whose event cannot be built is skipped, and never holds up the alerts after it.
func TestPublishAlertEvents_SkipsAnAlertThatCannotBeBuilt(t *testing.T) {
	producer, outbox := &fakeAlertProducer{}, &fakeOutbox{}
	bad := toPublish("ALT000000002", "fp-a", domain.AlertTierPriority)
	bad.Alert = json.RawMessage(`not json`)
	n, err := publishAlertEvents(context.Background(), producer, outbox, []domain.AlertToPublish{
		toPublish("ALT000000001", "fp-a", domain.AlertTierPriority), bad, toPublish("ALT000000003", "fp-b", domain.AlertTierPriority)})
	if err != nil || n != 2 {
		t.Fatalf("publishAlertEvents = %d, %v; want 2, nil", n, err)
	}
	if got := producer.ids(); !slices.Equal(got, []string{"ALT000000001", "ALT000000003"}) || len(outbox.unmarked) != 0 {
		t.Errorf("published %v, unmarked %v; want the two good alerts and nothing given back", got, outbox.unmarked)
	}
}

// < > & are not HTML-escaped, so a body of them does not grow sixfold; one that is still too big is cut to fit.
func TestAlertEventValue_StaysUnderTheEventHubLimit(t *testing.T) {
	read := func(t *testing.T, value []byte) string {
		t.Helper()
		var env events.Envelope
		var a model.Alert
		if err := json.Unmarshal(value, &env); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(env.Payload, &a); err != nil {
			t.Fatal(err)
		}
		return a.RawPayload
	}
	angles := toPublish("ALT000000001", "fp", domain.AlertTierPriority)
	angles.RawBody = []byte(strings.Repeat("<", 180_000))
	value, err := alertEventValue(angles)
	if err != nil || len(value) > maxAlertEventBytes || read(t, value) != string(angles.RawBody) || bytes.Contains(value, []byte(`\u003c`)) {
		t.Fatalf("event of %d bytes (%v); want the whole body, unescaped, within %d", len(value), err, maxAlertEventBytes)
	}

	// Control characters still take six bytes each: 192 KiB of them is cut to fit, on a character boundary.
	control := toPublish("ALT000000002", "fp", domain.AlertTierPriority)
	control.RawBody = []byte(strings.Repeat(strings.Repeat("\x01", 10)+"é", 192*1024/12))
	value, err = alertEventValue(control)
	if err != nil || len(value) > maxAlertEventBytes {
		t.Fatalf("event of %d bytes (%v); want it cut to within %d", len(value), err, maxAlertEventBytes)
	}
	if got := read(t, value); got == "" || !strings.HasPrefix(string(control.RawBody), got) || len(got) >= len(control.RawBody) || !utf8.ValidString(got) {
		t.Fatalf("raw payload of %d bytes; want a non-empty, valid prefix of the %d byte body", len(got), len(control.RawBody))
	}
}

// alert.created carries the stored delivery_id in its payload, and leaves the key out when the row has none.
func TestAlertEventValue_CarriesTheDeliveryID(t *testing.T) {
	payload := func(t *testing.T, a domain.AlertToPublish) map[string]any {
		t.Helper()
		value, err := alertEventValue(a)
		if err != nil {
			t.Fatal(err)
		}
		var env events.Envelope
		var p map[string]any
		if err := json.Unmarshal(value, &env); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	with := toPublish("ALT000000001", "fp", domain.AlertTierPriority)
	with.DeliveryID = "azure-apim:1baf10e2-4856-4d56-9700-986c4e1f28a0"
	if got := payload(t, with)["delivery_id"]; got != with.DeliveryID {
		t.Errorf("payload delivery_id = %v, want %q", got, with.DeliveryID)
	}
	if p := payload(t, toPublish("ALT000000002", "fp", domain.AlertTierPriority)); p["delivery_id"] != nil {
		t.Errorf("payload delivery_id = %v, want no key for a row without one", p["delivery_id"])
	}
}

func TestPublishAlertEvents_StopsAtTheFirstFailureAndGivesTheRestBack(t *testing.T) {
	producer, outbox := &fakeAlertProducer{failOn: "ALT000000002"}, &fakeOutbox{}
	n, err := publishAlertEvents(context.Background(), producer, outbox, []domain.AlertToPublish{
		toPublish("ALT000000001", "fp-a", domain.AlertTierPriority), toPublish("ALT000000002", "fp-a", domain.AlertTierPriority),
		toPublish("ALT000000003", "fp-b", domain.AlertTierStandard)})
	if err == nil || n != 1 {
		t.Fatalf("publishAlertEvents = %d, %v; want 1 and the publish error", n, err)
	}
	if !slices.Equal(outbox.unmarked, []string{"ALT000000002", "ALT000000003"}) {
		t.Errorf("given back %v, want the failed alert and everything after it, so order is kept", outbox.unmarked)
	}
}

func TestAlertSweep_ReturnsStaleAlertsThenPublishesEverythingDue(t *testing.T) {
	outbox := &fakeOutbox{stale: 1}
	for i := range 5 {
		outbox.waiting = append(outbox.waiting, toPublish("ALT00000000"+string(rune('1'+i)), "fp", domain.AlertTierStandard))
	}
	producer := &fakeAlertProducer{}
	sweep := NewAlertSweep(outbox, producer, nil, AlertSweepConfig{BatchSize: 2, Grace: 45 * time.Second})

	sweep.sweep(context.Background())

	if outbox.staleCalls != 1 {
		t.Errorf("stale passes = %d, want 1 per sweep", outbox.staleCalls)
	}
	if got := producer.ids(); len(got) != 5 {
		t.Errorf("published %v, want all 5 due alerts, batch after batch", got)
	}
	if !slices.Equal(outbox.graces, []time.Duration{45 * time.Second, 45 * time.Second, 45 * time.Second}) {
		t.Errorf("graces passed %v, want the configured grace on each of the 3 batches (2, 2, 1)", outbox.graces)
	}
}

func TestAlertSweep_StopsThePassWhenPublishingFails(t *testing.T) {
	outbox := &fakeOutbox{waiting: []domain.AlertToPublish{toPublish("ALT000000001", "fp", domain.AlertTierPriority), toPublish("ALT000000002", "fp", domain.AlertTierPriority)}}
	sweep := NewAlertSweep(outbox, &fakeAlertProducer{failAll: true}, nil, AlertSweepConfig{BatchSize: 1})

	sweep.sweep(context.Background())

	if !slices.Equal(outbox.unmarked, []string{"ALT000000001"}) || len(outbox.waiting) != 1 {
		t.Errorf("unmarked %v, still waiting %d; want the failed alert given back and the pass stopped", outbox.unmarked, len(outbox.waiting))
	}
}

func TestAlertSweep_RunSweepsAtStartAndEveryInterval(t *testing.T) {
	outbox := &fakeOutbox{}
	sweep := NewAlertSweep(outbox, &fakeAlertProducer{}, nil, AlertSweepConfig{Interval: 30 * time.Second})
	var waits []time.Duration
	ctx, cancel := context.WithCancel(context.Background())
	sweep.sleep = func(_ context.Context, d time.Duration) bool {
		waits = append(waits, d)
		if len(waits) == 2 {
			cancel()
			return false
		}
		return true
	}

	sweep.Run(ctx)

	if outbox.staleCalls != 2 || !slices.Equal(waits, []time.Duration{30 * time.Second, 30 * time.Second}) {
		t.Errorf("sweeps %d with waits %v; want a sweep at start and after each 30s interval", outbox.staleCalls, waits)
	}
}

type countingNoteFlusher struct{ calls int }

func (f *countingNoteFlusher) FlushWorkNotes(context.Context) { f.calls++ }

func TestAlertSweep_EachPassFlushesTheWorkNotesThatAreDue(t *testing.T) {
	notes := &countingNoteFlusher{}
	sweep := NewAlertSweep(&fakeOutbox{}, &fakeAlertProducer{failAll: true}, notes, AlertSweepConfig{})
	sweep.outbox.(*fakeOutbox).waiting = []domain.AlertToPublish{toPublish("ALT000000001", "fp", domain.AlertTierPriority)}

	sweep.sweep(context.Background())
	sweep.sweep(context.Background())

	if notes.calls != 2 {
		t.Errorf("flushes = %d, want one per pass, even when publishing failed", notes.calls)
	}
}

func (o *fakeOutbox) markedMessages() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.marked)
}
