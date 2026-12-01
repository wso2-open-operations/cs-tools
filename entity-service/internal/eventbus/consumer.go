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

package eventbus

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	kafka "github.com/segmentio/kafka-go"
)

// The consumer half of this package, added for the deferred Salesforce
// membership writes (service.ProjectMembershipWriteService): entity-service
// publishes salesforce.membership_write.requested to itself and consumes it
// back on its own consumer group. Modeled on csm-notification-service's
// internal/eventbus/consumer.go -- same Record/Handle/OnExhausted shape, same
// commit-after-handle discipline -- with one deliberate difference: the retry
// policy is per Consumer and can back off exponentially, instead of a fixed
// package constant. The main topic keeps a short policy so one unreachable
// downstream cannot stall the partition for long; the dead-letter topic's
// Consumer gets a long one, because waiting IS its job (see RetryPolicy).

// RetryPolicy says how many times one record's Handle is called in total
// (Attempts; 3 means 3 calls, 2 of them retries) and how long to wait between
// calls: Delay before the second attempt, doubling each time up to MaxDelay.
// A zero MaxDelay means a fixed Delay, which is csm-notification-service's
// policy.
type RetryPolicy struct {
	Attempts int
	Delay    time.Duration
	MaxDelay time.Duration
}

// DefaultRetryPolicy is csm-notification-service's fixed policy: 3 attempts,
// 2 seconds apart, covering a transient blip and nothing longer.
var DefaultRetryPolicy = RetryPolicy{Attempts: 3, Delay: 2 * time.Second}

// normalized fills in anything a caller left at zero so Run always has a
// usable policy.
func (p RetryPolicy) normalized() RetryPolicy {
	if p.Attempts < 1 {
		p.Attempts = DefaultRetryPolicy.Attempts
	}
	if p.Delay <= 0 {
		p.Delay = DefaultRetryPolicy.Delay
	}
	if p.MaxDelay < 0 {
		p.MaxDelay = 0
	}
	return p
}

// wait is the pause before attempt number next (2 or more): Delay doubled
// once per completed attempt, capped at MaxDelay when one is set.
func (p RetryPolicy) wait(next int) time.Duration {
	d := p.Delay
	if p.MaxDelay <= 0 {
		return d
	}
	for i := 2; i < next; i++ {
		d *= 2
		if p.MaxDelay > 0 && d >= p.MaxDelay {
			return p.MaxDelay
		}
	}
	if p.MaxDelay > 0 && d > p.MaxDelay {
		return p.MaxDelay
	}
	return d
}

// TotalWait is how long a record can be retried in place before this policy
// gives up on it: the sum of every pause. Logged at startup so an operator
// can see how long an outage one tier covers.
func (p RetryPolicy) TotalWait() time.Duration {
	p = p.normalized()
	var total time.Duration
	for n := 2; n <= p.Attempts; n++ {
		total += p.wait(n)
	}
	return total
}

// Record is the eventbus-agnostic view of a consumed message.
type Record struct {
	Topic     string
	Partition int
	Offset    int64
	Key       []byte
	Value     []byte
	// IsFinalAttempt is true on the policy's last call for this record on
	// this topic. With an OnExhausted set (the main topic's Consumer), one
	// more tier follows on the dead-letter topic, so NoMoreRetries stays
	// false there.
	IsFinalAttempt bool
	// NoMoreRetries is true when nothing will attempt this content again
	// anywhere: the final attempt on a Consumer with no OnExhausted (the
	// dead-letter topic's own), or a dead-letter publish that itself failed.
	// A handler uses it to leave a durable record of the give-up.
	NoMoreRetries bool
}

// Handle processes a single record. A non-nil error makes Run retry per the
// policy, then hand the record to OnExhausted.
type Handle func(ctx context.Context, record Record) error

// OnExhausted is called once every attempt failed -- typically to publish the
// record to a dead-letter topic. Its error is logged and does not change
// whether the offset is committed: it always is, so one permanently failing
// record cannot block its partition forever.
type OnExhausted func(ctx context.Context, record Record, handleErr error) error

// Consumer reads one topic as a member of a consumer group and commits
// offsets explicitly, after the record has been handled (or given up on).
type Consumer struct {
	cfg     Config
	groupID string
	policy  RetryPolicy
	// topicReady reports whether the topic exists with partitions; a test
	// replaces it. topicWait is the pause between two checks.
	topicReady func(ctx context.Context) (bool, error)
	topicWait  time.Duration

	mu     sync.Mutex
	reader *kafka.Reader
	closed bool
	// done is closed by Close, so a Run still waiting for its topic stops.
	done chan struct{}
}

// consumerTopicWait is how often Run checks again for a topic that does not
// exist yet.
const consumerTopicWait = 10 * time.Second

// NewConsumer returns a consumer of groupID on cfg.Topic; Run joins the group.
// StartOffset FirstOffset only applies to a partition with no committed offset
// yet: a brand-new group reads the backlog rather than skipping it.
func NewConsumer(cfg Config, groupID string, policy RetryPolicy) *Consumer {
	c := &Consumer{cfg: cfg, groupID: groupID, policy: policy.normalized(), topicWait: consumerTopicWait, done: make(chan struct{})}
	c.topicReady = c.topicHasPartitions
	return c
}

func (c *Consumer) dialer() *kafka.Dialer {
	return &kafka.Dialer{
		TLS:           &tls.Config{MinVersion: tls.VersionTLS12},
		SASLMechanism: c.cfg.saslMechanism(),
	}
}

// newReader joins the group: kafka-go starts the group's membership as soon as
// the reader exists, so it is built only once the topic has partitions.
func (c *Consumer) newReader() *kafka.Reader {
	return kafka.NewReader(kafka.ReaderConfig{
		Brokers:     []string{c.cfg.Broker},
		GroupID:     c.groupID,
		Topic:       c.cfg.Topic,
		Dialer:      c.dialer(),
		StartOffset: kafka.FirstOffset,
		// A partition set that changes later (partitions added) re-triggers the
		// rebalance. It does not cover a group that joined before the topic
		// existed: kafka-go's watcher counts the partitions only after the
		// assignment, so a member assigned nothing while the topic was missing
		// sees no change once it appears, and consumes nothing until a restart.
		// Run therefore joins only once the topic exists (waitForTopic).
		WatchPartitionChanges: true,
		Logger:                kafka.LoggerFunc(logDebug),
		ErrorLogger:           kafka.LoggerFunc(logError),
	})
}

// topicLookupTimeout bounds one partition lookup, its SASL handshake included.
const topicLookupTimeout = 10 * time.Second

// topicHasPartitions asks the broker for the topic's partitions.
func (c *Consumer) topicHasPartitions(ctx context.Context) (bool, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, topicLookupTimeout)
	defer cancel()
	d := c.dialer()
	d.DialFunc = closeOnDone(lookupCtx)
	partitions, err := d.LookupPartitions(lookupCtx, "tcp", c.cfg.Broker, c.cfg.Topic)
	if err != nil {
		if ctxErr := lookupCtx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		return false, err
	}
	return len(partitions) > 0, nil
}

// closeOnDone dials as kafka-go would and closes the connection once ctx ends. kafka-go bounds the TCP and TLS
// handshakes by the context but runs the SASL handshake on the connection with no deadline, so a broker that stops
// answering mid-handshake would otherwise hold the lookup until it closed the connection itself.
func closeOnDone(ctx context.Context) func(context.Context, string, string) (net.Conn, error) {
	return func(dialCtx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(dialCtx, network, address)
		if err != nil {
			return nil, err
		}
		context.AfterFunc(ctx, func() { _ = conn.Close() })
		return conn, nil
	}
}

// waitForTopic returns once the topic has partitions (true), or when ctx ends
// first (false). Until then it checks every topicWait and logs what is missing,
// so a hub created after the service started is joined as soon as it exists.
func (c *Consumer) waitForTopic(ctx context.Context) bool {
	for checks := 0; ; checks++ {
		ready, err := c.topicReady(ctx)
		if ready {
			if checks > 0 {
				slog.InfoContext(ctx, "eventbus: topic exists now; joining the consumer group", "topic", c.cfg.Topic, "group", c.groupID)
			}
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		// Once at the start, then about every five minutes at the default pause.
		if checks%30 == 0 {
			slog.WarnContext(ctx, "eventbus: topic has no partitions yet (create the Event Hub); the consumer group joins once it does",
				"topic", c.cfg.Topic, "group", c.groupID, "checkEvery", c.topicWait, "err", err)
		}
		select {
		case <-ctx.Done():
			return false
		case <-c.done:
			return false
		case <-time.After(c.topicWait):
		}
	}
}

// start builds the reader; nil when Close came first.
func (c *Consumer) start() *kafka.Reader {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	if c.reader == nil {
		c.reader = c.newReader()
	}
	return c.reader
}

// Policy is the retry policy this consumer runs with.
func (c *Consumer) Policy() RetryPolicy { return c.policy }

// Run polls until ctx is cancelled, handling each record per the policy and
// committing its offset afterwards. A fetch error backs off briefly instead
// of spinning: a broker that is down would otherwise be hammered in a hot
// loop.
func (c *Consumer) Run(ctx context.Context, handle Handle, onExhausted OnExhausted) {
	if !c.waitForTopic(ctx) {
		return
	}
	reader := c.start()
	if reader == nil {
		return
	}
	for {
		msg, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, io.EOF) {
				return
			}
			slog.ErrorContext(ctx, "eventbus: fetch error", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		record := Record{
			Topic:     msg.Topic,
			Partition: msg.Partition,
			Offset:    msg.Offset,
			Key:       msg.Key,
			Value:     msg.Value,
		}
		if !processRecord(ctx, record, handle, onExhausted, c.policy) {
			// ctx was cancelled mid-wait (shutdown): no commit, so the
			// record is redelivered to whoever takes the partition next.
			continue
		}
		if cerr := reader.CommitMessages(ctx, msg); cerr != nil {
			slog.ErrorContext(ctx, "eventbus: commit failed", "topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "err", cerr)
		}
	}
}

// processRecord calls handle up to policy.Attempts times with the policy's
// pauses between, then, if every attempt failed, calls onExhausted (or logs
// the drop). Returns whether Run should commit -- false only when ctx was
// cancelled mid-wait. Split from Run so the retry logic is testable without
// a broker.
func processRecord(ctx context.Context, record Record, handle Handle, onExhausted OnExhausted, policy RetryPolicy) bool {
	var err error
	for attempt := 1; attempt <= policy.Attempts; attempt++ {
		record.IsFinalAttempt = attempt == policy.Attempts
		record.NoMoreRetries = record.IsFinalAttempt && onExhausted == nil
		if err = handle(ctx, record); err == nil {
			return true
		}
		slog.ErrorContext(ctx, "eventbus: handler failed",
			"topic", record.Topic, "partition", record.Partition, "offset", record.Offset,
			"attempt", attempt, "maxAttempts", policy.Attempts, "err", err)
		if attempt < policy.Attempts {
			wait := policy.wait(attempt + 1)
			slog.InfoContext(ctx, "eventbus: retrying record", "topic", record.Topic, "offset", record.Offset, "nextAttempt", attempt+1, "in", wait.String())
			select {
			case <-ctx.Done():
				return false
			case <-time.After(wait):
			}
		}
	}
	if onExhausted != nil {
		if dlqErr := onExhausted(ctx, record, err); dlqErr != nil {
			slog.ErrorContext(ctx, "eventbus: dead-letter publish also failed; record is now unrecoverable outside Event Hub's retention window",
				"topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "handleErr", err, "onExhaustedErr", dlqErr)
			// Nothing will try this content again: give the handler one
			// last call with NoMoreRetries so it can record the give-up.
			record.NoMoreRetries = true
			if cleanupErr := handle(ctx, record); cleanupErr != nil {
				slog.ErrorContext(ctx, "eventbus: final handle call after dead-letter failure returned an error (ignored; record is being dropped)",
					"topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "err", cleanupErr)
			}
		}
		return true
	}
	slog.ErrorContext(ctx, "eventbus: handler exhausted retries, dropping record",
		"topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "err", err)
	return true
}

// Close releases the reader; a Run in progress returns on its next fetch, and a
// Run still waiting for its topic never joins.
func (c *Consumer) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		close(c.done)
	}
	c.closed = true
	if c.reader != nil {
		_ = c.reader.Close()
	}
}
