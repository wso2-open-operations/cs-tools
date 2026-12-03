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
	"fmt"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

// AlertEventProducer publishes one record and waits for the broker; *eventbus.Producer satisfies it.
type AlertEventProducer interface {
	Publish(ctx context.Context, key, value []byte) error
}

// alertPublishTimeout bounds one alert.created publish.
const alertPublishTimeout = 10 * time.Second

// publishAlertEvents publishes alert.created for a message's stored alerts, in order. An alert whose event cannot be
// built is logged and skipped, so it never holds up the alerts after it. The first failed publish stops and is returned,
// with how many were published: the caller gives the message back, and its redelivery publishes them all again.
func publishAlertEvents(ctx context.Context, producer AlertEventProducer, alerts []domain.AlertToPublish) (int, error) {
	published := 0
	for _, alert := range alerts {
		value, key, err := alertEventValue(alert)
		if err != nil {
			slog.ErrorContext(ctx, "alert consumer: alert.created cannot be built for this alert; skipping it so the others are published",
				"alertId", alert.ID, "err", err)
			continue
		}
		publishCtx, cancel := context.WithTimeout(ctx, alertPublishTimeout)
		err = producer.Publish(publishCtx, key, value)
		cancel()
		if err != nil {
			return published, fmt.Errorf("publish alert.created for %s: %w", alert.ID, err)
		}
		published++
	}
	return published, nil
}

// maxAlertEventBytes bounds an alert.created value below Event Hubs' 1 MiB event limit, leaving room for the key and
// the record's headers.
const maxAlertEventBytes = 900 * 1024

// alertEventValue is the alert.created record value: an envelope whose payload is the stored alert with its raw body as
// raw_payload and its delivery_id. It is encoded without HTML escaping, which would turn each <, > and & into six bytes,
// and when it is still over maxAlertEventBytes raw_payload is cut, on a character boundary, until it fits; the whole
// body stays in raw_body. An event that cannot fit even so, or a stored alert that cannot be read, is an error the caller skips.
func alertEventValue(alert domain.AlertToPublish) (value, key []byte, err error) {
	var a model.Alert
	if err := json.Unmarshal(alert.Alert, &a); err != nil {
		return nil, nil, fmt.Errorf("read alert %s: %w", alert.ID, err)
	}
	// The fingerprint keeps one fingerprint's alerts on one partition, in the order they were published.
	key = []byte(model.Fingerprint(a))
	a.DeliveryID = alert.DeliveryID
	raw := string(alert.RawBody)
	for {
		a.RawPayload = raw
		if value, err = encodeAlertEvent(alert.ID, a); err != nil {
			return nil, nil, err
		}
		if len(value) <= maxAlertEventBytes {
			return value, key, nil
		}
		// Each byte of raw payload encodes to at least one byte, so cutting the overflow from it brings the value under the bound.
		keep := len(raw) - (len(value) - maxAlertEventBytes)
		for keep > 0 && !utf8.RuneStart(raw[keep]) {
			keep--
		}
		if keep <= 0 {
			// Only an event that is still too big with no raw payload at all cannot be published.
			if raw == "" {
				return nil, nil, fmt.Errorf("alert %s: alert.created is %d bytes even without its raw payload, over the %d byte limit", alert.ID, len(value), maxAlertEventBytes)
			}
			keep = 0
		}
		raw = raw[:keep]
	}
}

// encodeAlertEvent encodes the alert.created envelope for alert id without HTML escaping, payload included.
func encodeAlertEvent(id string, a model.Alert) ([]byte, error) {
	encode := func(v any) ([]byte, error) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return nil, err
		}
		return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
	}
	payload, err := encode(a)
	if err != nil {
		return nil, err
	}
	return encode(events.Envelope{Type: events.TypeAlertCreated, EntityID: id, Payload: payload})
}
