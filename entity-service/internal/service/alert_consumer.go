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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// maxAlertErrorText keeps a dead-lettered error description short; the full error is in the log.
const maxAlertErrorText = 1000

// maxAlertDeliveryID bounds a stored delivery_id. A gateway's is its name and a request id, far shorter; the bound keeps
// a malformed property from being stored whole.
const maxAlertDeliveryID = 255

// AlertDecider decides one stored alert; *AlertProcessor satisfies it. A returned error is one a retry can fix.
type AlertDecider interface {
	Decide(ctx context.Context, alert domain.StoredAlert) error
}

// AlertConsumer receives SRE alerts from the priority and standard queues of every cloud, turns each message into
// canonical alerts with its source's transform, stores them in the alert table, has the alert processor decide each
// one, and only then completes the message: a queue message is acknowledged once its alerts are committed and decided,
// so a crash or a failed decision leaves it to be delivered again, and the redelivery (recognised by its delivery id,
// or its queue message id when the gateway set none) decides the stored alerts again instead of storing them twice;
// the processor skips those already linked. A message it cannot read is dead-lettered with the reason. A free worker
// always takes a waiting priority message before a standard one, so a priority alert is decided first. When deciding
// keeps failing, the receivers pause (alertDecideBreaker), so a database or CSM outage does not use up the queues'
// delivery counts.
type AlertConsumer struct {
	store      repository.AlertRepository
	decider    AlertDecider
	breaker    *alertDecideBreaker
	transforms AlertTransforms
	priority   []AlertQueue
	standard   []AlertQueue
	cfg        AlertConsumerConfig
	now        func() time.Time
	sleep      func(ctx context.Context, d time.Duration) bool
}

// NewAlertConsumer returns an AlertConsumer; Run starts it.
func NewAlertConsumer(store repository.AlertRepository, decider AlertDecider, transforms AlertTransforms,
	priority, standard []AlertQueue, cfg AlertConsumerConfig) *AlertConsumer {
	cfg.Concurrency = max(cfg.Concurrency, 1)
	return &AlertConsumer{
		store:      store,
		decider:    decider,
		breaker:    newAlertDecideBreaker(time.Now),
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
	queue       AlertQueue
	tier        domain.AlertTier
	msg         AlertQueueMessage
	receivedOn  time.Time
	stopRenewal context.CancelFunc
	renewalDone chan struct{}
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
		// While deciding keeps failing, receive nothing: a received message could not be completed anyway, and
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
// (migration 0308), without its raw payload, which is stored as bytes in raw_body, or the fields alert has no column
// for (assignment_group, source_topic, source_account).
func storableAlert(a model.Alert) model.Alert {
	for _, f := range []struct {
		value *string
		max   int
	}{
		{&a.Source, 255}, {&a.Service, 255}, {&a.Environment, 100}, {&a.MetricName, 255}, {&a.Severity, 50},
		{&a.Category, 100}, {&a.UniqueIdentifier, 255},
	} {
		*f.value = truncateRunes(storableText(*f.value), f.max)
	}
	a.RawPayload = ""
	a.AssignmentGroup = ""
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
	h := &heldAlertMessage{queue: q, tier: tier, msg: m, receivedOn: c.receivedOn(m), stopRenewal: stop, renewalDone: make(chan struct{})}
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
	rows, reason, detail := c.rowsFor(h)
	if reason != "" {
		// Nothing is stored for an unreadable message, so the dead-letter queue keeps it; the detail can quote the payload.
		slog.WarnContext(ctx, "alert consumer: message could not be read; dead-lettering it",
			"queue", h.queue.Name(), "messageId", h.msg.ID(), "source", h.msg.Source(), "reason", reason)
		c.settle(ctx, h, func(sctx context.Context) error {
			return h.queue.DeadLetter(sctx, h.msg, reason, truncateRunes(detail, maxAlertErrorText))
		}, "dead-letter")
		return
	}
	storeCtx, cancel := context.WithTimeout(repository.WithSystemIdentity(context.WithoutCancel(ctx)), alertStoreTimeout)
	defer cancel()
	alerts, err := c.storeWithRetry(storeCtx, h, rows)
	if err == nil {
		c.decideThenComplete(ctx, h, alerts)
		return
	}
	if !isPermanentStoreError(err) {
		// The database is unreachable or busy: give the message back; the queue delivers it again. It counts towards the
		// breaker, so an outage pauses intake instead of using up the queues' delivery counts.
		c.breaker.failed(ctx)
		slog.ErrorContext(ctx, "alert consumer: storing a message failed, it will be delivered again", "queue", h.queue.Name(), "messageId", h.msg.ID(), "err", err)
		c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Abandon(sctx, h.msg) }, "abandon")
		return
	}
	// The database refused the alerts themselves, which no retry fixes: dead-letter the message.
	slog.ErrorContext(ctx, "alert consumer: the database refused a message's alerts; dead-lettering it", "queue", h.queue.Name(), "messageId", h.msg.ID(), "err", err)
	c.settle(ctx, h, func(sctx context.Context) error {
		return h.queue.DeadLetter(sctx, h.msg, domain.AlertErrorStoreRefused, truncateRunes(err.Error(), maxAlertErrorText))
	}, "dead-letter")
}

// alertDecideRetryDelays are the waits before each retry of a decision that failed for a reason a retry can fix, while
// the message is still held (its lock renewed): 8 attempts, 5 s doubling to 5 min, about ten minutes, so a database or
// CSM outage of that length uses no delivery. Only then is the message given back.
var alertDecideRetryDelays = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second,
	80 * time.Second, 160 * time.Second, 5 * time.Minute}

// decideThenComplete has the processor decide the message's alerts in order, also on a redelivery that stored nothing
// new, and completes the message only when every decision is done. A decision that keeps failing gives the message
// back, so the queue delivers it again and the alerts not yet linked are decided then. A decision in progress finishes
// on shutdown, but no retry waits for it: the message is given back instead.
func (c *AlertConsumer) decideThenComplete(ctx context.Context, h *heldAlertMessage, alerts []domain.StoredAlert) {
	decideCtx := repository.WithSystemIdentity(context.WithoutCancel(ctx))
	for _, a := range alerts {
		if err := c.decideWithRetry(ctx, decideCtx, h, a); err != nil {
			c.breaker.failed(ctx)
			slog.ErrorContext(ctx, "alert consumer: deciding an alert failed; the message will be delivered again",
				"queue", h.queue.Name(), "messageId", h.msg.ID(), "alertId", a.ID, "err", err)
			c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Abandon(sctx, h.msg) }, "abandon")
			return
		}
	}
	if len(alerts) > 0 {
		c.breaker.succeeded()
	}
	c.settle(ctx, h, func(sctx context.Context) error { return h.queue.Complete(sctx, h.msg) }, "complete")
}

// decideWithRetry decides one alert, retrying after each of alertDecideRetryDelays.
// decideWithRetry decides one alert under decideCtx, retrying after each of alertDecideRetryDelays; a wait ends early
// when ctx (the consumer's) is done, so a shutdown is not held up by retries.
func (c *AlertConsumer) decideWithRetry(ctx, decideCtx context.Context, h *heldAlertMessage, a domain.StoredAlert) error {
	err := c.decider.Decide(decideCtx, a)
	for _, delay := range alertDecideRetryDelays {
		if err == nil || !c.sleep(ctx, delay) {
			return err
		}
		slog.WarnContext(ctx, "alert consumer: deciding an alert failed, retrying", "queue", h.queue.Name(), "messageId", h.msg.ID(),
			"alertId", a.ID, "in", delay, "err", err)
		err = c.decider.Decide(decideCtx, a)
	}
	return err
}

// alertStoreRetryDelays are the waits before each retry of a failed store, while the message is still held: a short
// database blip then costs no delivery, which matters once a message is near its queue's delivery limit. They fit well
// inside alertStoreTimeout.
var alertStoreRetryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}

// storeWithRetry stores the message's alerts, retrying after each of alertStoreRetryDelays, and returns the alerts to
// decide. An error that fails the same way every time (the database refused the alerts) is not retried.
func (c *AlertConsumer) storeWithRetry(ctx context.Context, h *heldAlertMessage, rows []domain.NewAlert) ([]domain.StoredAlert, error) {
	alerts, err := c.store1(ctx, h, rows)
	for _, delay := range alertStoreRetryDelays {
		if err == nil || isPermanentStoreError(err) || !c.sleep(ctx, delay) {
			return alerts, err
		}
		slog.WarnContext(ctx, "alert consumer: storing a message failed, retrying", "queue", h.queue.Name(), "messageId", h.msg.ID(), "in", delay, "err", err)
		alerts, err = c.store1(ctx, h, rows)
	}
	return alerts, err
}

func (c *AlertConsumer) store1(ctx context.Context, h *heldAlertMessage, rows []domain.NewAlert) ([]domain.StoredAlert, error) {
	key := storeKey(h)
	alerts, stored, err := c.store.StoreAlerts(ctx, key, rows)
	if err != nil {
		return nil, err
	}
	if !stored {
		slog.InfoContext(ctx, "alert consumer: message already stored; deciding its alerts again", "queue", h.queue.Name(),
			"messageId", h.msg.ID(), "deliveryId", key, "alerts", len(alerts))
	}
	return alerts, nil
}

// rowsFor turns a message into one row per alert its source's transform returns, each with the raw body. A message that
// cannot be read returns no rows, with the dead-letter reason and its detail.
func (c *AlertConsumer) rowsFor(h *heldAlertMessage) (rows []domain.NewAlert, reason, detail string) {
	source := strings.ToLower(strings.TrimSpace(h.msg.Source()))
	if source == "" {
		return nil, domain.AlertErrorNoSource, "the message has no source property"
	}
	transform, ok := c.transforms.Lookup(source)
	if !ok {
		return nil, domain.AlertErrorUnknownSource, "no transform for source " + source
	}
	alerts, err := transform(h.msg.Body())
	if err != nil {
		return nil, domain.AlertErrorTransformFailed, err.Error()
	}
	if len(alerts) == 0 {
		return nil, domain.AlertErrorNoAlerts, "the transform found no alert in the message"
	}
	rows = make([]domain.NewAlert, 0, len(alerts))
	for _, a := range alerts {
		// The registry fills the raw payload; a transform that did not still gets the message body, so every alert carries it.
		raw := a.RawPayload
		if raw == "" {
			raw = string(h.msg.Body())
		}
		body, err := json.Marshal(storableAlert(a))
		if err != nil {
			return nil, domain.AlertErrorTransformFailed, err.Error()
		}
		rows = append(rows, domain.NewAlert{
			Alert:      body,
			Tier:       h.tier,
			DeliveryID: storeKey(h),
			// raw_body is the alert's own raw payload, byte for byte.
			RawBody:    []byte(raw),
			ReceivedOn: h.receivedOn,
		})
	}
	return rows, "", ""
}

// storeKey is what the message's alerts are stored under, in delivery_id, and how a redelivery finds them: the gateway's
// delivery id as sent, else the queue's own identity for the message, <queue>/<message id>, which a redelivery keeps
// too. A gateway id is used only when it is stored unchanged and has no "/"; every queue key has one, so the two can
// never match. A queue key too long for the column is replaced by its SHA-256, never cut.
func storeKey(h *heldAlertMessage) string {
	if id := strings.TrimSpace(h.msg.DeliveryID()); id != "" && !strings.Contains(id, "/") &&
		storableText(id) == id && utf8.RuneCountInString(id) <= maxAlertDeliveryID {
		return id
	}
	key := storableText(h.queue.Name() + "/" + h.msg.ID())
	if utf8.RuneCountInString(key) <= maxAlertDeliveryID {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return "queue-message-sha256/" + hex.EncodeToString(sum[:])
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

// After alertBreakerThreshold failed messages in a row the receivers pause, first for alertBreakerMinPause, doubling
// with each further failure up to alertBreakerMaxPause. One message decided in full closes the breaker.
const (
	alertBreakerThreshold = 3
	alertBreakerMinPause  = time.Second
	alertBreakerMaxPause  = 30 * time.Second
)

// alertDecideBreaker counts messages whose decisions failed in a row across workers and tells the receivers how long to pause.
type alertDecideBreaker struct {
	mu        sync.Mutex
	now       func() time.Time
	failures  int
	openUntil time.Time
}

func newAlertDecideBreaker(now func() time.Time) *alertDecideBreaker {
	return &alertDecideBreaker{now: now}
}

// failed counts a message whose decision failed and, at the threshold and beyond, opens the breaker for a growing pause.
func (b *alertDecideBreaker) failed(ctx context.Context) {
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
	slog.WarnContext(ctx, "alert consumer: deciding keeps failing, pausing intake", "failuresInARow", b.failures, "pause", pause)
}

// succeeded closes the breaker.
func (b *alertDecideBreaker) succeeded() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
	b.openUntil = time.Time{}
}

// pause is how long receivers should still wait; zero when the breaker is closed.
func (b *alertDecideBreaker) pause() time.Duration {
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
