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
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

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

const testPublishAlert = `{"service":"svc","metric_name":"cpu","source":"Azure"}`

func toPublish(id string) domain.AlertToPublish {
	return domain.AlertToPublish{ID: id, Alert: json.RawMessage(testPublishAlert), RawBody: []byte(`{"raw":"` + id + `"}`)}
}

func TestPublishAlertEvents_InOrderKeyedByFingerprintWithTheAlert(t *testing.T) {
	producer := &fakeAlertProducer{}
	n, err := publishAlertEvents(context.Background(), producer, []domain.AlertToPublish{toPublish("ALT000000001"), toPublish("ALT000000002")})
	if err != nil || n != 2 {
		t.Fatalf("publishAlertEvents = %d, %v; want 2, nil", n, err)
	}
	if got := producer.ids(); !slices.Equal(got, []string{"ALT000000001", "ALT000000002"}) {
		t.Fatalf("published %v, want both in order", got)
	}
	var stored model.Alert
	if err := json.Unmarshal([]byte(testPublishAlert), &stored); err != nil {
		t.Fatal(err)
	}
	if want := model.Fingerprint(stored); producer.published[0].key != want || producer.published[1].key != want {
		t.Errorf("keys = %q, %q; want the fingerprint of the stored fields, %q", producer.published[0].key, producer.published[1].key, want)
	}
	var env events.Envelope
	if err := json.Unmarshal(producer.published[0].value, &env); err != nil || env.Type != events.TypeAlertCreated {
		t.Fatalf("envelope = %+v, %v; want alert.created", env, err)
	}
	var payload map[string]any
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	// The payload is the transformed alert itself, with its raw body as raw_payload; the id is the envelope's.
	if env.EntityID != "ALT000000001" || payload["service"] != "svc" || payload["metric_name"] != "cpu" || payload["raw_payload"] != `{"raw":"ALT000000001"}` {
		t.Errorf("entity %q, payload = %v; want the alert id and the stored alert with its raw payload", env.EntityID, payload)
	}
	for _, key := range []string{"alertId", "fingerprint", "tier", "receivedOn", "alert", "assignment_group"} {
		if _, ok := payload[key]; ok {
			t.Errorf("payload has %q; it must be the stored alert alone", key)
		}
	}
}

// An alert whose event cannot be built is skipped, and never holds up the alerts after it.
func TestPublishAlertEvents_SkipsAnAlertThatCannotBeBuilt(t *testing.T) {
	producer := &fakeAlertProducer{}
	bad := toPublish("ALT000000002")
	bad.Alert = json.RawMessage(`not json`)
	n, err := publishAlertEvents(context.Background(), producer, []domain.AlertToPublish{toPublish("ALT000000001"), bad, toPublish("ALT000000003")})
	if err != nil || n != 2 {
		t.Fatalf("publishAlertEvents = %d, %v; want 2, nil", n, err)
	}
	if got := producer.ids(); !slices.Equal(got, []string{"ALT000000001", "ALT000000003"}) {
		t.Errorf("published %v, want the two good alerts", got)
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
	angles := toPublish("ALT000000001")
	angles.RawBody = []byte(strings.Repeat("<", 180_000))
	value, _, err := alertEventValue(angles)
	if err != nil || len(value) > maxAlertEventBytes || read(t, value) != string(angles.RawBody) || bytes.Contains(value, []byte(`\u003c`)) {
		t.Fatalf("event of %d bytes (%v); want the whole body, unescaped, within %d", len(value), err, maxAlertEventBytes)
	}

	// Control characters still take six bytes each: 192 KiB of them is cut to fit, on a character boundary.
	control := toPublish("ALT000000002")
	control.RawBody = []byte(strings.Repeat(strings.Repeat("\x01", 10)+"é", 192*1024/12))
	value, _, err = alertEventValue(control)
	if err != nil || len(value) > maxAlertEventBytes {
		t.Fatalf("event of %d bytes (%v); want it cut to within %d", len(value), err, maxAlertEventBytes)
	}
	if got := read(t, value); got == "" || !strings.HasPrefix(string(control.RawBody), got) || len(got) >= len(control.RawBody) || !utf8.ValidString(got) {
		t.Fatalf("raw payload of %d bytes; want a non-empty, valid prefix of the %d byte body", len(got), len(control.RawBody))
	}
}

// A body whose every byte escapes to six (control bytes) can need cutting to nothing; the alert is still published,
// with an empty raw payload, the whole body staying in raw_body.
func TestAlertEventValue_CutsTheRawPayloadToNothingRatherThanDropTheAlert(t *testing.T) {
	a := toPublish("ALT000000003")
	a.RawBody = []byte(strings.Repeat("\x01", 200*1024))
	value, _, err := alertEventValue(a)
	if err != nil || len(value) > maxAlertEventBytes {
		t.Fatalf("event of %d bytes (%v); want it published within %d", len(value), err, maxAlertEventBytes)
	}
	var env events.Envelope
	var got model.Alert
	if err := json.Unmarshal(value, &env); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(env.Payload, &got); err != nil || got.MetricName != "cpu" || !strings.HasPrefix(string(a.RawBody), got.RawPayload) {
		t.Fatalf("payload %+v (%v), want the alert with a prefix of its raw body", got, err)
	}
}

// alert.created carries the stored delivery_id in its payload, and leaves the key out when the alert has none.
func TestAlertEventValue_CarriesTheDeliveryID(t *testing.T) {
	payload := func(t *testing.T, a domain.AlertToPublish) map[string]any {
		t.Helper()
		value, _, err := alertEventValue(a)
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
	with := toPublish("ALT000000001")
	with.DeliveryID = "azure-apim:1baf10e2-4856-4d56-9700-986c4e1f28a0"
	if got := payload(t, with)["delivery_id"]; got != with.DeliveryID {
		t.Errorf("payload delivery_id = %v, want %q", got, with.DeliveryID)
	}
	if p := payload(t, toPublish("ALT000000002")); p["delivery_id"] != nil {
		t.Errorf("payload delivery_id = %v, want no key for an alert without one", p["delivery_id"])
	}
}

// The first failed publish stops the batch: the message is given back and its redelivery publishes the rest in order.
func TestPublishAlertEvents_StopsAtTheFirstFailure(t *testing.T) {
	producer := &fakeAlertProducer{failOn: "ALT000000002"}
	n, err := publishAlertEvents(context.Background(), producer, []domain.AlertToPublish{
		toPublish("ALT000000001"), toPublish("ALT000000002"), toPublish("ALT000000003")})
	if err == nil || n != 1 {
		t.Fatalf("publishAlertEvents = %d, %v; want 1 and the publish error", n, err)
	}
	if got := producer.ids(); !slices.Equal(got, []string{"ALT000000001"}) {
		t.Errorf("published %v, want only the alert before the failure", got)
	}
}
