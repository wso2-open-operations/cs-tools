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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertqueue"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// AlertQueueMessage and AlertQueue are the consumer's view of a cloud queue (internal/alertqueue).
type (
	AlertQueueMessage = alertqueue.Message
	AlertQueue        = alertqueue.Queue
)

// AlertTransforms looks up a source's transform; *alertsource.Registry satisfies it.
type AlertTransforms interface {
	Lookup(source string) (alertsource.Transform, bool)
}

// AlertConsumerConfig tunes the alert consumer.
type AlertConsumerConfig struct {
	// Concurrency is how many messages are stored at once.
	Concurrency int
}

// alertReceiveBatch is the most messages one Receive asks for; SQS returns at most 10.
const alertReceiveBatch = 10

// alertStoreTimeout bounds storing one message's rows.
const alertStoreTimeout = 30 * time.Second

// alertSettleTimeout bounds one complete, abandon or dead-letter call, also during shutdown.
const alertSettleTimeout = 15 * time.Second

// Receive errors are retried after alertReceiveRetryMin, doubling up to alertReceiveRetryMax.
const (
	alertReceiveRetryMin = time.Second
	alertReceiveRetryMax = 30 * time.Second
)

// maxAlertErrorText keeps a stored or dead-lettered error description short; the full error is in the log.
const maxAlertErrorText = 1000

// maxAlertDeliveryID bounds a stored delivery_id. A gateway's is its name and a request id, far shorter; the bound keeps
// a malformed property from being stored whole.
const maxAlertDeliveryID = 255

// AlertConsumer receives SRE alerts from the priority and standard queues of every cloud, turns each message into
// canonical alerts with its source's transform, stores them in the alert table, publishes alert.created for them, and
// only then completes the message: a queue message is acknowledged once its alerts are both committed and published.
// A message it cannot read is stored as an error row and completed, so it is kept, not lost or retried forever. A
// free worker always takes a waiting priority message before a standard one. When publishing keeps failing, the
// receivers pause (alertPublishBreaker), so an Event Hub outage does not use up the queues' delivery counts.
type AlertConsumer struct {
	store      repository.AlertRepository
	outbox     repository.AlertOutboxRepository
	producer   AlertEventProducer
	breaker    *alertPublishBreaker
	transforms AlertTransforms
	priority   []AlertQueue
	standard   []AlertQueue
	cfg        AlertConsumerConfig
	now        func() time.Time
	sleep      func(ctx context.Context, d time.Duration) bool
}

// NewAlertConsumer returns an AlertConsumer; Run starts it.
func NewAlertConsumer(store repository.AlertRepository, outbox repository.AlertOutboxRepository, producer AlertEventProducer,
	transforms AlertTransforms, priority, standard []AlertQueue, cfg AlertConsumerConfig) *AlertConsumer {
	cfg.Concurrency = max(cfg.Concurrency, 1)
	return &AlertConsumer{
		store:      store,
		outbox:     outbox,
		producer:   producer,
		breaker:    newAlertPublishBreaker(time.Now),
		transforms: transforms,
		priority:   priority,
		standard:   standard,
		cfg:        cfg,
		now:        time.Now,
		sleep:      sleepContext,
	}
}

// heldAlertMessage is a received message with the queue it came from and the renewal that keeps it locked.
type heldAlertMessage struct {
	queue AlertQueue
	// key is the stored message id (messageKey); queueKey is <queue>/<message id> when key is the gateway's delivery id,
	// else empty.
	key, queueKey string
	tier          domain.AlertTier
	msg           AlertQueueMessage
	receivedOn    time.Time
	stopRenewal   context.CancelFunc
	renewalDone   chan struct{}
}

// Run receives and stores alerts until ctx is done. Messages in flight are finished; messages received but not yet
// started are abandoned, so they are delivered again at once.
func (c *AlertConsumer) Run(ctx context.Context) {
	// Each tier's channel holds received messages until a worker is free. Its capacity, with the workers, bounds how
	// many messages are held (locked) at once.
	priorityCh := make(chan *heldAlertMessage, c.cfg.Concurrency)
	standardCh := make(chan *heldAlertMessage, c.cfg.Concurrency)
	// One token per message held anywhere: a receiver takes tokens before it receives, a worker gives one back when it
	// settles a message. So no more is received than can be stored before the locks need renewing many times.
	tokens := c.intakeTokens()

	var receivers sync.WaitGroup
	for _, q := range c.priority {
		receivers.Go(func() {
			c.receive(ctx, q, domain.AlertTierPriority, priorityCh, tokens.forTier(domain.AlertTierPriority))
		})
	}
	for _, q := range c.standard {
		receivers.Go(func() {
			c.receive(ctx, q, domain.AlertTierStandard, standardCh, tokens.forTier(domain.AlertTierStandard))
		})
	}
	var workers sync.WaitGroup
	for range c.cfg.Concurrency {
		workers.Go(func() { c.work(ctx, priorityCh, standardCh, tokens) })
	}

	receivers.Wait()
	workers.Wait()
	// Nobody reads the channels any more: give back what was received but never started.
	close(priorityCh)
	close(standardCh)
	for _, ch := range []chan *heldAlertMessage{priorityCh, standardCh} {
		for h := range ch {
			c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Abandon(sctx, h.msg) }, "abandon")
		}
	}
}

// alertIntakeTokens are the intake tokens, 2 × Concurrency in all. With queues in both tiers each tier has its own half,
// so a standard receiver long-polling an empty queue never holds the capacity a priority message needs; with one tier
// configured, that tier has them all.
type alertIntakeTokens struct {
	high, standard chan struct{}
}

func (c *AlertConsumer) intakeTokens() alertIntakeTokens {
	fill := func(n int) chan struct{} {
		ch := make(chan struct{}, n)
		for range n {
			ch <- struct{}{}
		}
		return ch
	}
	total := 2 * c.cfg.Concurrency
	if len(c.priority) == 0 || len(c.standard) == 0 {
		shared := fill(total)
		return alertIntakeTokens{high: shared, standard: shared}
	}
	return alertIntakeTokens{high: fill(c.cfg.Concurrency), standard: fill(total - c.cfg.Concurrency)}
}

// forTier is the token pool of a tier's receivers, and where a settled message of that tier returns its token.
func (t alertIntakeTokens) forTier(tier domain.AlertTier) chan struct{} {
	if tier == domain.AlertTierPriority {
		return t.high
	}
	return t.standard
}

// receive long-polls one queue and hands every message to its tier's channel, holding its lock meanwhile.
func (c *AlertConsumer) receive(ctx context.Context, q AlertQueue, tier domain.AlertTier, out chan<- *heldAlertMessage, tokens chan struct{}) {
	wait := alertReceiveRetryMin
	for ctx.Err() == nil {
		// While publishing keeps failing, receive nothing: a received message could not be completed anyway, and
		// receiving it again and again would use up its delivery count.
		if d := c.breaker.pause(); d > 0 {
			if !c.sleep(ctx, d) {
				return
			}
			continue
		}
		// Take at least one token, then as many more as are free, up to a batch.
		select {
		case <-tokens:
		case <-ctx.Done():
			return
		}
		taken := 1
		for taken < alertReceiveBatch {
			select {
			case <-tokens:
				taken++
				continue
			default:
			}
			break
		}
		msgs, err := q.Receive(ctx, taken)
		for range taken - len(msgs) {
			tokens <- struct{}{}
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.ErrorContext(ctx, "alert consumer: receiving failed, retrying", "queue", q.Name(), "in", wait, "err", err)
			if !c.sleep(ctx, wait) {
				return
			}
			wait = min(wait*2, alertReceiveRetryMax)
			continue
		}
		wait = alertReceiveRetryMin
		for _, m := range msgs {
			h := c.hold(ctx, q, tier, m)
			select {
			case out <- h:
			case <-ctx.Done():
				// Shutting down before a worker took it: give it back now.
				c.settle(ctx, h, func(sctx context.Context) error { return q.Abandon(sctx, m) }, "abandon")
				tokens <- struct{}{}
			}
		}
	}
}

// storableText drops what PostgreSQL text and jsonb refuse: NUL characters and invalid UTF-8. Without it, one alert of
// a batch with a NUL in its description makes the database refuse the whole message, and its other alerts with it.
func storableText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// storableAlert is a as the alert table stores it: every field cleaned by storableText and cut to its column's length
// (migration 0308), without its raw payload, which is stored once per message as bytes in raw_body, its delivery id,
// which has its own column, or the fields alert has no column for (source_topic, source_account).
func storableAlert(a model.Alert) model.Alert {
	for _, f := range []struct {
		value *string
		max   int
	}{
		{&a.Source, 255}, {&a.Service, 255}, {&a.Environment, 100}, {&a.MetricName, 255}, {&a.Severity, 50},
		{&a.Category, 100}, {&a.UniqueIdentifier, 255}, {&a.AssignmentGroup, 255},
	} {
		*f.value = truncateRunes(storableText(*f.value), f.max)
	}
	a.RawPayload = ""
	a.DeliveryID = ""
	a.SourceTopic = ""
	a.SourceAccount = ""
	return a
}

// receivedOn is when the alert arrived: when the gateway accepted the request, else when the queue accepted the
// message, else now. The gateway's time survives a redelivery, so a fire whose first store failed keeps its place
// before a resolve that was stored in the meantime, and the processor sees that it was already cleared.
func (c *AlertConsumer) receivedOn(m AlertQueueMessage) time.Time {
	if t := m.ReceivedAt(); !t.IsZero() {
		return t.UTC()
	}
	if t := m.EnqueuedOn(); !t.IsZero() {
		return t.UTC()
	}
	return c.now().UTC()
}

// hold starts renewing a received message's lock until it is settled.
func (c *AlertConsumer) hold(ctx context.Context, q AlertQueue, tier domain.AlertTier, m AlertQueueMessage) *heldAlertMessage {
	renewCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	h := &heldAlertMessage{queue: q, key: c.messageKey(ctx, q, m), tier: tier, msg: m, receivedOn: c.receivedOn(m), stopRenewal: stop, renewalDone: make(chan struct{})}
	if queueKey := queueMessageKey(q, m); h.key != queueKey {
		h.queueKey = queueKey
	}
	go func() {
		defer close(h.renewalDone)
		interval := q.LockRenewInterval()
		if interval <= 0 {
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-ticker.C:
				rctx, cancel := context.WithTimeout(renewCtx, alertSettleTimeout)
				err := q.RenewLock(rctx, m)
				cancel()
				if err != nil && renewCtx.Err() == nil {
					slog.WarnContext(ctx, "alert consumer: renewing a message lock failed; it may be delivered again", "queue", q.Name(), "messageId", m.ID(), "err", err)
				}
			}
		}
	}()
	return h
}

// work stores messages, priority first, until ctx is done.
func (c *AlertConsumer) work(ctx context.Context, priority, standard <-chan *heldAlertMessage, tokens alertIntakeTokens) {
	for ctx.Err() == nil {
		var h *heldAlertMessage
		select {
		case h = <-priority:
		default:
			select {
			case h = <-priority:
			case h = <-standard:
			case <-ctx.Done():
				return
			}
		}
		c.handle(ctx, h)
		tokens.forTier(h.tier) <- struct{}{}
	}
}

// handle stores one message's alerts and settles it. A message in flight is finished even during shutdown.
func (c *AlertConsumer) handle(ctx context.Context, h *heldAlertMessage) {
	rows := c.rowsFor(h)
	if len(rows) == 1 && rows[0].ErrorReason != "" {
		// An unreadable message is stored but never published, so without this nothing shows why alert.created did not appear. The detail stays in the row: it can quote the payload.
		slog.WarnContext(ctx, "alert consumer: message could not be read; storing it as an error row, no alert.created is published",
			"queue", h.queue.Name(), "messageId", h.msg.ID(), "source", rows[0].Source, "reason", rows[0].ErrorReason)
	}
	storeCtx, cancel := context.WithTimeout(repository.WithSystemIdentity(context.WithoutCancel(ctx)), alertStoreTimeout)
	defer cancel()
	err := c.storeWithRetry(storeCtx, h, rows)
	if err == nil {
		c.publishThenComplete(ctx, storeCtx, h)
		return
	}
	if !isPermanentStoreError(err) {
		// The database is unreachable or busy: give the message back; the queue delivers it again.
		slog.ErrorContext(ctx, "alert consumer: storing a message failed, it will be delivered again", "queue", h.queue.Name(), "messageId", h.msg.ID(), "err", err)
		c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Abandon(sctx, h.msg) }, "abandon")
		return
	}
	// The database refused the rows themselves. Keep the message as one error row with its raw body instead.
	slog.ErrorContext(ctx, "alert consumer: the database refused a message's alerts; storing it as an error row", "queue", h.queue.Name(), "messageId", h.msg.ID(), "err", err)
	errRow := c.errorRow(h, domain.AlertErrorStoreRefused, err.Error())
	if err2 := c.storeWithRetry(storeCtx, h, []domain.NewAlert{errRow}); err2 == nil {
		// An error row is never published; completing it needs nothing more.
		c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Complete(sctx, h.msg) }, "complete")
		return
	} else if !isPermanentStoreError(err2) {
		c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Abandon(sctx, h.msg) }, "abandon")
		return
	}
	// Not even the error row can be stored: dead-letter the message, the last resort.
	slog.ErrorContext(ctx, "alert consumer: not even an error row could be stored; dead-lettering the message", "queue", h.queue.Name(), "messageId", h.msg.ID())
	c.settle(ctx, h, func(sctx context.Context) error {
		return h.queue.DeadLetter(sctx, h.msg, domain.AlertErrorStoreRefused, truncateRunes(err.Error(), maxAlertErrorText))
	}, "dead-letter")
}

// publishThenComplete publishes alert.created for the message's undecided alerts, including on a redelivery that stored
// nothing new, and completes the message only when that worked. A failed publish gives the message back, so the queue
// delivers it again; the alerts are already stored, and the sweep publishes them if the queue gives up first.
func (c *AlertConsumer) publishThenComplete(ctx, storeCtx context.Context, h *heldAlertMessage) {
	marked, err := c.outbox.MarkMessageAlertsPublished(storeCtx, h.key)
	if err == nil {
		_, err = publishAlertEvents(storeCtx, c.producer, c.outbox, marked)
	}
	if err != nil {
		c.breaker.failed(ctx)
		slog.ErrorContext(ctx, "alert consumer: publishing alert.created failed; the message will be delivered again",
			"queue", h.queue.Name(), "messageId", h.msg.ID(), "err", err)
		c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Abandon(sctx, h.msg) }, "abandon")
		return
	}
	if len(marked) > 0 {
		// Only a publish that reached the hub closes the breaker; a message with nothing to publish proves nothing.
		c.breaker.succeeded()
	}
	c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Complete(sctx, h.msg) }, "complete")
}

// alertStoreRetryDelays are the waits before each retry of a failed store, while the message is still held: a short
// database blip then costs no delivery, which matters once a message is near its queue's delivery limit. They fit well
// inside alertStoreTimeout.
var alertStoreRetryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}

// storeWithRetry stores rows, retrying after each of alertStoreRetryDelays. An error that fails the same way every time
// (the database refused the rows) is not retried: it goes to the error-row path at once.
func (c *AlertConsumer) storeWithRetry(ctx context.Context, h *heldAlertMessage, rows []domain.NewAlert) error {
	err := c.store1(ctx, h, rows)
	for _, delay := range alertStoreRetryDelays {
		if err == nil || isPermanentStoreError(err) || !c.sleep(ctx, delay) {
			return err
		}
		slog.WarnContext(ctx, "alert consumer: storing a message failed, retrying", "queue", h.queue.Name(), "messageId", h.msg.ID(), "in", delay, "err", err)
		err = c.store1(ctx, h, rows)
	}
	return err
}

// store1 stores rows under new ids, unless the message is already stored: a redelivery then reserves no ids. Two
// deliveries of one message at once may both reserve, and the unique message key keeps one, so that race can still
// leave a gap. A message keyed by its gateway delivery id is also looked up under its queue key, which it was stored under
// if it arrived before the gateway sent delivery ids; it then keeps that key, for its store and its publish.
func (c *AlertConsumer) store1(ctx context.Context, h *heldAlertMessage, rows []domain.NewAlert) error {
	keys := []string{h.key}
	if h.queueKey != "" {
		keys = append(keys, h.queueKey)
	}
	stored, err := c.store.StoredMessageKey(ctx, keys)
	if err != nil {
		return err
	}
	if stored != "" {
		if stored != h.key {
			slog.InfoContext(ctx, "alert consumer: message was stored under its queue id; keeping that key", "queue", h.queue.Name(), "messageId", h.msg.ID())
			h.key = stored
		}
		slog.InfoContext(ctx, "alert consumer: message already stored; publishing its undecided alerts again", "queue", h.queue.Name(), "messageId", h.msg.ID(), "key", h.key)
		return nil
	}
	ids, err := c.store.ReserveAlertIDs(ctx, len(rows))
	if err != nil {
		return err
	}
	if len(ids) != len(rows) {
		return fmt.Errorf("reserved %d alert ids for %d rows", len(ids), len(rows))
	}
	for i := range rows {
		rows[i].ID = ids[i]
	}
	n, err := c.store.InsertAlerts(ctx, rows)
	if err != nil {
		return err
	}
	if n == 0 {
		slog.InfoContext(ctx, "alert consumer: message already stored; publishing its undecided alerts again", "queue", h.queue.Name(), "messageId", h.msg.ID())
	}
	return nil
}

// rowsFor turns a message into rows: one per alert its source's transform returns, or one error row saying why it
// could not be read. The first row keeps the raw body.
func (c *AlertConsumer) rowsFor(h *heldAlertMessage) []domain.NewAlert {
	source := strings.ToLower(strings.TrimSpace(h.msg.Source()))
	if source == "" {
		return []domain.NewAlert{c.errorRow(h, domain.AlertErrorNoSource, "the message has no source property")}
	}
	transform, ok := c.transforms.Lookup(source)
	if !ok {
		row := c.errorRow(h, domain.AlertErrorUnknownSource, "no transform for source "+source)
		row.Source = source
		return []domain.NewAlert{row}
	}
	alerts, err := transform(h.msg.Body())
	if err != nil {
		row := c.errorRow(h, domain.AlertErrorTransformFailed, err.Error())
		row.Source = source
		return []domain.NewAlert{row}
	}
	if len(alerts) == 0 {
		row := c.errorRow(h, domain.AlertErrorNoAlerts, "the transform found no alert in the message")
		row.Source = source
		return []domain.NewAlert{row}
	}
	rows := make([]domain.NewAlert, 0, len(alerts))
	for i := range alerts {
		// The registry fills the raw payload; a transform that did not still gets the message body, so every alert carries it.
		if alerts[i].RawPayload == "" {
			alerts[i].RawPayload = string(h.msg.Body())
		}
	}
	for i, a := range alerts {
		// The fingerprint is taken from the alert as transformed, as v1 takes it; only what is stored is cleaned.
		body, err := json.Marshal(storableAlert(a))
		if err != nil {
			row := c.errorRow(h, domain.AlertErrorTransformFailed, err.Error())
			row.Source = source
			return []domain.NewAlert{row}
		}
		rows = append(rows, domain.NewAlert{
			Source:       source,
			Alert:        body,
			Fingerprint:  model.Fingerprint(a),
			Tier:         h.tier,
			MessageID:    h.key,
			MessageIndex: i,
			DeliveryID:   deliveryID(h.msg),
			ReceivedOn:   h.receivedOn,
		})
	}
	// raw_body is written from the alert's own raw payload, byte for byte, on the message's first row only.
	rows[0].RawBody, rows[0].ContentType = []byte(alerts[0].RawPayload), h.msg.ContentType()
	return rows
}

func (c *AlertConsumer) errorRow(h *heldAlertMessage, reason, text string) domain.NewAlert {
	return domain.NewAlert{
		Tier:        h.tier,
		MessageID:   h.key,
		DeliveryID:  deliveryID(h.msg),
		RawBody:     c.rawBody(h),
		ContentType: h.msg.ContentType(),
		ErrorReason: reason,
		Error:       truncateRunes(text, maxAlertErrorText),
		ReceivedOn:  h.receivedOn,
	}
}

// deliveryID is the message's delivery_id as stored: trimmed, cleaned of what PostgreSQL text refuses, and bounded.
func deliveryID(m AlertQueueMessage) string {
	return truncateRunes(storableText(strings.TrimSpace(m.DeliveryID())), maxAlertDeliveryID)
}

// maxAlertMessageKey bounds a gateway delivery id used as the stored message id.
const maxAlertMessageKey = 255

// messageKey is the stored message id, which a message is stored once per: the gateway's delivery id when it set one, so
// a request the gateway sent twice (a retry after a lost reply, or to the other tier's queue) is stored once; else its
// queue key. A queue key always has a "/" and a delivery id used as a key never has one, so the two never collide: a
// delivery id with a "/" falls back to the queue key.
func (c *AlertConsumer) messageKey(ctx context.Context, q AlertQueue, m AlertQueueMessage) string {
	if id := strings.TrimSpace(m.DeliveryID()); id != "" {
		if len(id) <= maxAlertMessageKey && utf8.ValidString(id) && !strings.ContainsAny(id, "/\x00") {
			return id
		}
		slog.WarnContext(ctx, "alert consumer: the gateway's delivery id is too long, has a \"/\" or is not text; keying the message by its queue id",
			"queue", q.Name(), "messageId", m.ID(), "deliveryIdBytes", len(id))
	}
	return queueMessageKey(q, m)
}

// queueMessageKey is <queue>/<message id>: two queues never share one.
func queueMessageKey(q AlertQueue, m AlertQueueMessage) string {
	return q.Name() + "/" + m.ID()
}

// rawBody is the message body; an empty body is stored as an empty value, so the first row always has one.
func (c *AlertConsumer) rawBody(h *heldAlertMessage) []byte {
	if b := h.msg.Body(); b != nil {
		return b
	}
	return []byte{}
}

// settle stops the lock renewal, then completes, abandons or dead-letters the message; a failure is logged, and the
// queue delivers the message again once its lock lapses.
func (c *AlertConsumer) settle(ctx context.Context, h *heldAlertMessage, do func(context.Context) error, what string) {
	h.stopRenewal()
	<-h.renewalDone
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertSettleTimeout)
	defer cancel()
	if err := do(sctx); err != nil {
		slog.ErrorContext(ctx, "alert consumer: settling a message failed; it will be delivered again", "action", what, "queue", h.queue.Name(), "messageId", h.msg.ID(), "err", err)
	}
}

// isPermanentStoreError reports a database refusal of the rows themselves (a data or integrity error), which a retry
// cannot fix, as opposed to the database being unreachable or busy.
func isPermanentStoreError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return strings.HasPrefix(pgErr.Code, "22") || strings.HasPrefix(pgErr.Code, "23")
	}
	return false
}

// After alertBreakerThreshold publish failures in a row the receivers pause, first for alertBreakerMinPause, doubling
// with each further failure up to alertBreakerMaxPause. One successful publish closes the breaker.
const (
	alertBreakerThreshold = 3
	alertBreakerMinPause  = time.Second
	alertBreakerMaxPause  = 30 * time.Second
)

// alertPublishBreaker counts publish failures in a row across workers and tells the receivers how long to pause.
type alertPublishBreaker struct {
	mu        sync.Mutex
	now       func() time.Time
	failures  int
	openUntil time.Time
}

func newAlertPublishBreaker(now func() time.Time) *alertPublishBreaker {
	return &alertPublishBreaker{now: now}
}

// failed counts a failed publish and, at the threshold and beyond, opens the breaker for a growing pause.
func (b *alertPublishBreaker) failed(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures++
	if b.failures < alertBreakerThreshold {
		return
	}
	pause := alertBreakerMinPause
	for i := alertBreakerThreshold; i < b.failures && pause < alertBreakerMaxPause; i++ {
		pause *= 2
	}
	pause = min(pause, alertBreakerMaxPause)
	b.openUntil = b.now().Add(pause)
	slog.WarnContext(ctx, "alert consumer: publishing keeps failing, pausing intake", "failuresInARow", b.failures, "pause", pause)
}

// succeeded closes the breaker.
func (b *alertPublishBreaker) succeeded() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
	b.openUntil = time.Time{}
}

// pause is how long receivers should still wait; zero when the breaker is closed.
func (b *alertPublishBreaker) pause() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if d := b.openUntil.Sub(b.now()); d > 0 {
		return d
	}
	return 0
}

// sleepContext waits d; false when ctx ends first.
func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
