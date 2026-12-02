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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// AlertEventProducer publishes one record and waits for the broker; *eventbus.Producer satisfies it.
type AlertEventProducer interface {
	Publish(ctx context.Context, key, value []byte) error
}

// AlertNoteFlusher writes the rolled-up work notes that are due; *AlertProcessor satisfies it.
type AlertNoteFlusher interface {
	FlushWorkNotes(ctx context.Context)
}

// AlertSweepConfig tunes the alert sweep.
type AlertSweepConfig struct {
	// Interval is how often the sweep runs.
	Interval time.Duration
	// Grace is how long a stored alert may stay unpublished before the sweep publishes it; the consumer normally
	// publishes it within milliseconds of storing it.
	Grace time.Duration
	// StaleAfter is how long a published alert may stay undecided and unclaimed before it is published again.
	StaleAfter time.Duration
	// BatchSize is how many alerts the sweep takes from the table at a time.
	BatchSize int
}

// Defaults of AlertSweepConfig.
const (
	alertSweepDefaultInterval   = time.Minute
	alertSweepDefaultGrace      = time.Minute
	alertSweepDefaultStaleAfter = 5 * time.Minute
	alertSweepDefaultBatchSize  = 50
)

// alertPublishTimeout bounds one alert.created publish.
const alertPublishTimeout = 10 * time.Second

// AlertSweep is the safety net behind the consumer, which publishes alert.created itself right after storing an
// alert. Every Interval it publishes again what the consumer could not: alerts never published (a publish that failed,
// a crash between the commit and the publish) once they are older than Grace, alerts whose retry is due (a failed
// decision clears published_on and sets next_attempt_on), and alerts published but left undecided and unclaimed for
// StaleAfter (a lost event, a processor that died). The 8th failed decision makes an alert FAILED in the processor, so
// nothing is republished for ever. Each pass then writes the rolled-up work notes that are due.
type AlertSweep struct {
	outbox   repository.AlertOutboxRepository
	producer AlertEventProducer
	notes    AlertNoteFlusher
	cfg      AlertSweepConfig
	sleep    func(ctx context.Context, d time.Duration) bool
}

// NewAlertSweep returns an AlertSweep; Run starts it. notes may be nil (no work notes are flushed).
func NewAlertSweep(outbox repository.AlertOutboxRepository, producer AlertEventProducer, notes AlertNoteFlusher, cfg AlertSweepConfig) *AlertSweep {
	if cfg.Interval <= 0 {
		cfg.Interval = alertSweepDefaultInterval
	}
	if cfg.Grace <= 0 {
		cfg.Grace = alertSweepDefaultGrace
	}
	if cfg.StaleAfter <= 0 {
		cfg.StaleAfter = alertSweepDefaultStaleAfter
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = alertSweepDefaultBatchSize
	}
	return &AlertSweep{outbox: outbox, producer: producer, notes: notes, cfg: cfg, sleep: sleepContext}
}

// Run sweeps at start (a restart may follow a crash between a commit and its publish) and then every Interval, until
// ctx is done.
func (s *AlertSweep) Run(ctx context.Context) {
	for ctx.Err() == nil {
		s.sweep(ctx)
		if !s.sleep(ctx, s.cfg.Interval) {
			return
		}
	}
}

// sweep runs one pass: stale alerts are returned to the outbox first, then everything due is published, a batch at a
// time, until a batch comes back short or a publish fails (the next pass tries again); then the due work notes.
func (s *AlertSweep) sweep(ctx context.Context) {
	s.publish(ctx)
	if s.notes != nil && ctx.Err() == nil {
		s.notes.FlushWorkNotes(ctx)
	}
}

func (s *AlertSweep) publish(ctx context.Context) {
	if n, err := s.outbox.RepublishStale(ctx, s.cfg.StaleAfter); err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "alert sweep: returning stale alerts to the outbox failed", "err", err)
		}
	} else if n > 0 {
		slog.WarnContext(ctx, "alert sweep: publishing again alerts nobody acted on", "alerts", n, "after", s.cfg.StaleAfter)
	}
	for ctx.Err() == nil {
		marked, err := s.outbox.MarkAlertsToPublish(ctx, s.cfg.Grace, s.cfg.BatchSize)
		if err != nil {
			if ctx.Err() == nil {
				slog.ErrorContext(ctx, "alert sweep: taking alerts to publish failed", "err", err)
			}
			return
		}
		if len(marked) > 0 {
			slog.WarnContext(ctx, "alert sweep: publishing alerts the consumer did not", "alerts", len(marked))
		}
		if _, err := publishAlertEvents(ctx, s.producer, s.outbox, marked); err != nil {
			if ctx.Err() == nil {
				slog.ErrorContext(ctx, "alert sweep: publishing failed, the next pass tries again", "err", err)
			}
			return
		}
		if len(marked) < s.cfg.BatchSize {
			return
		}
	}
}

// publishAlertEvents publishes alert.created for alerts already marked published, in order. An alert whose event cannot
// be built is logged and skipped, so it never holds up the alerts after it; it stays marked, and the stale sweep tries it
// again later. At the first failed publish it clears published_on on the failed alert and the rest, so they are taken
// again in the same order, and returns how many were published with the error.
func publishAlertEvents(ctx context.Context, producer AlertEventProducer, outbox repository.AlertOutboxRepository, alerts []domain.AlertToPublish) (int, error) {
	published := 0
	for i, alert := range alerts {
		value, err := alertEventValue(alert)
		if err != nil {
			slog.ErrorContext(ctx, "alert outbox: alert.created cannot be built for this alert; skipping it so the others are published",
				"alertId", alert.ID, "err", err)
			continue
		}
		if err := publishAlertCreated(ctx, producer, alert, value); err != nil {
			rest := make([]string, 0, len(alerts)-i)
			for _, a := range alerts[i:] {
				rest = append(rest, a.ID)
			}
			unmarkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if uerr := outbox.UnmarkPublished(unmarkCtx, rest); uerr != nil {
				slog.ErrorContext(ctx, "alert outbox: could not clear published_on on unpublished alerts; the stale sweep publishes them",
					"alerts", len(rest), "err", uerr)
			}
			return published, fmt.Errorf("publish alert.created for %s: %w", alert.ID, err)
		}
		published++
	}
	return published, nil
}

// publishAlertCreated sends one alert.created value, keyed by fingerprint.
func publishAlertCreated(ctx context.Context, producer AlertEventProducer, alert domain.AlertToPublish, value []byte) error {
	// The fingerprint keeps one fingerprint's alerts on one partition; an alert without one goes by its own id.
	key := alert.Fingerprint
	if key == "" {
		key = alert.ID
	}
	publishCtx, cancel := context.WithTimeout(ctx, alertPublishTimeout)
	defer cancel()
	return producer.Publish(publishCtx, []byte(key), value)
}

// maxAlertEventBytes bounds an alert.created value below Event Hubs' 1 MiB event limit, leaving room for the key and
// the record's headers.
const maxAlertEventBytes = 900 * 1024

// alertEventValue is the alert.created record value: an envelope whose payload is the stored alert with its message's
// raw body put back as raw_payload (the row keeps the body once per message in raw_body) and its delivery_id. It is encoded without HTML
// escaping, which would turn each <, > and & into six bytes, and when it is still over maxAlertEventBytes raw_payload is
// cut, on a character boundary, until it fits; the whole body stays in raw_body. An event that cannot fit even so, or a
// stored alert that cannot be read, is an error the caller skips.
func alertEventValue(alert domain.AlertToPublish) ([]byte, error) {
	var a model.Alert
	if err := json.Unmarshal(alert.Alert, &a); err != nil {
		return nil, fmt.Errorf("read alert %s: %w", alert.ID, err)
	}
	a.DeliveryID = alert.DeliveryID
	raw := string(alert.RawBody)
	for {
		a.RawPayload = raw
		value, err := encodeAlertEvent(alert.ID, a)
		if err != nil {
			return nil, err
		}
		if len(value) <= maxAlertEventBytes {
			return value, nil
		}
		// Each byte of raw payload encodes to at least one byte, so cutting the overflow from it brings the value under the bound.
		keep := len(raw) - (len(value) - maxAlertEventBytes)
		for keep > 0 && !utf8.RuneStart(raw[keep]) {
			keep--
		}
		if keep <= 0 {
			return nil, fmt.Errorf("alert %s: alert.created is %d bytes even without its raw payload, over the %d byte limit", alert.ID, len(value), maxAlertEventBytes)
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
