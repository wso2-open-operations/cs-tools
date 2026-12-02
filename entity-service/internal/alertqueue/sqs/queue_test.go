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

package sqs

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awssqs "github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

type fakeAPI struct {
	receive *awssqs.ReceiveMessageInput
	// receiveDeadline is how long the Receive's context had left when ReceiveMessage was called; zero means none.
	receiveDeadline time.Duration
	messages        []types.Message
	deleted         []string
	visibility      map[string]int32
	sent            []*awssqs.SendMessageInput
}

func (f *fakeAPI) ReceiveMessage(ctx context.Context, in *awssqs.ReceiveMessageInput, _ ...func(*awssqs.Options)) (*awssqs.ReceiveMessageOutput, error) {
	f.receive = in
	if d, ok := ctx.Deadline(); ok {
		f.receiveDeadline = time.Until(d)
	}
	return &awssqs.ReceiveMessageOutput{Messages: f.messages}, nil
}

func (f *fakeAPI) DeleteMessage(_ context.Context, in *awssqs.DeleteMessageInput, _ ...func(*awssqs.Options)) (*awssqs.DeleteMessageOutput, error) {
	f.deleted = append(f.deleted, aws.ToString(in.ReceiptHandle))
	return &awssqs.DeleteMessageOutput{}, nil
}

func (f *fakeAPI) ChangeMessageVisibility(_ context.Context, in *awssqs.ChangeMessageVisibilityInput, _ ...func(*awssqs.Options)) (*awssqs.ChangeMessageVisibilityOutput, error) {
	f.visibility[aws.ToString(in.ReceiptHandle)] = in.VisibilityTimeout
	return &awssqs.ChangeMessageVisibilityOutput{}, nil
}

func (f *fakeAPI) SendMessage(_ context.Context, in *awssqs.SendMessageInput, _ ...func(*awssqs.Options)) (*awssqs.SendMessageOutput, error) {
	f.sent = append(f.sent, in)
	return &awssqs.SendMessageOutput{}, nil
}

func TestRegionOf(t *testing.T) {
	for u, want := range map[string]string{
		"https://sqs.us-east-1.amazonaws.com/000000000000/q":   "us-east-1",
		"https://eu-west-1.queue.amazonaws.com/000000000000/q": "eu-west-1",
		"http://localstack:4566/000000000000/q":                "",
		"::not a url":                                          "",
	} {
		if got := RegionOf(u); got != want {
			t.Errorf("RegionOf(%q) = %q, want %q", u, got, want)
		}
	}
}

func TestQueue_ReceiveReadsSourceAndContentType(t *testing.T) {
	api := &fakeAPI{visibility: map[string]int32{}, messages: []types.Message{{
		MessageId: aws.String("m1"), ReceiptHandle: aws.String("r1"), Body: aws.String("{}"),
		MessageAttributes: map[string]types.MessageAttributeValue{
			"source":       {DataType: aws.String("String"), StringValue: aws.String("prometheus")},
			"content-type": {DataType: aws.String("String"), StringValue: aws.String("application/json")},
		},
		Attributes: map[string]string{"SentTimestamp": "1795593600123"},
	}}}
	q := NewQueue(api, "https://sqs.us-east-1.amazonaws.com/000000000000/alert-priority", "")
	msgs, err := q.Receive(context.Background(), 25)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("Receive = %v, %v", msgs, err)
	}
	if api.receive.MaxNumberOfMessages != 10 || api.receive.WaitTimeSeconds != waitSeconds || api.receive.VisibilityTimeout != visibilitySeconds {
		t.Errorf("receive input = %+v, want 10 messages at most, a long poll and the visibility timeout", api.receive)
	}
	m := msgs[0]
	if q.Name() != "alert-priority" || m.ID() != "m1" || string(m.Body()) != "{}" || m.Source() != "prometheus" ||
		m.ContentType() != "application/json" || m.EnqueuedOn().UnixMilli() != 1795593600123 {
		t.Errorf("message = %s %q %q %q %s, want the SQS fields", m.ID(), m.Body(), m.Source(), m.ContentType(), m.EnqueuedOn())
	}
}

func TestQueue_SettlesThroughVisibilityAndDelete(t *testing.T) {
	api := &fakeAPI{visibility: map[string]int32{}, messages: []types.Message{{MessageId: aws.String("m1"), ReceiptHandle: aws.String("r1"), Body: aws.String("x"),
		MessageAttributes: map[string]types.MessageAttributeValue{"source": {DataType: aws.String("String"), StringValue: aws.String("aws")}}}}}
	q := NewQueue(api, "https://sqs.us-east-1.amazonaws.com/000000000000/q", "https://sqs.us-east-1.amazonaws.com/000000000000/q-dlq")
	msgs, _ := q.Receive(context.Background(), 1)
	m := msgs[0]
	ctx := context.Background()

	if err := q.RenewLock(ctx, m); err != nil || api.visibility["r1"] != visibilitySeconds {
		t.Fatalf("RenewLock: %v, visibility %d", err, api.visibility["r1"])
	}
	if err := q.Abandon(ctx, m); err != nil || api.visibility["r1"] != 0 {
		t.Fatalf("Abandon: %v, visibility %d; want 0 (visible again at once)", err, api.visibility["r1"])
	}
	if err := q.DeadLetter(ctx, m, "StoreRefused", "check constraint"); err != nil {
		t.Fatal(err)
	}
	if len(api.sent) != 1 || aws.ToString(api.sent[0].QueueUrl) != "https://sqs.us-east-1.amazonaws.com/000000000000/q-dlq" ||
		aws.ToString(api.sent[0].MessageBody) != "x" || aws.ToString(api.sent[0].MessageAttributes[deadLetterReasonAttribute].StringValue) != "StoreRefused" ||
		aws.ToString(api.sent[0].MessageAttributes["source"].StringValue) != "aws" {
		t.Fatalf("dead letter sent = %+v, want the body, its source and the reason on the dead-letter queue", api.sent)
	}
	if len(api.deleted) != 1 || api.deleted[0] != "r1" {
		t.Fatalf("deleted = %v, want the original removed after the dead-letter send", api.deleted)
	}
}

func TestQueue_DeadLetterWithoutADeadLetterQueueGivesTheMessageBack(t *testing.T) {
	api := &fakeAPI{visibility: map[string]int32{"r1": 60}, messages: []types.Message{{MessageId: aws.String("m1"), ReceiptHandle: aws.String("r1")}}}
	q := NewQueue(api, "https://sqs.us-east-1.amazonaws.com/000000000000/q", "")
	msgs, _ := q.Receive(context.Background(), 1)
	if err := q.DeadLetter(context.Background(), msgs[0], "StoreRefused", ""); err != nil {
		t.Fatal(err)
	}
	if len(api.sent) != 0 || len(api.deleted) != 0 || api.visibility["r1"] != 0 {
		t.Fatalf("sent %d, deleted %v, visibility %d; want it given back for the redrive policy", len(api.sent), api.deleted, api.visibility["r1"])
	}
}

func TestQueue_ReceiveHasADeadlineBeyondTheLongPoll(t *testing.T) {
	api := &fakeAPI{visibility: map[string]int32{}}
	q := NewQueue(api, "https://sqs.us-east-1.amazonaws.com/000000000000/q", "")
	if _, err := q.Receive(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if api.receiveDeadline <= waitSeconds*time.Second || api.receiveDeadline > receiveTimeout {
		t.Fatalf("receive deadline in %s, want one past the %ds long poll and at most %s", api.receiveDeadline, waitSeconds, receiveTimeout)
	}
}

func TestMessage_DeliveryIDIsTheGatewaysAttribute(t *testing.T) {
	attrs := map[string]types.MessageAttributeValue{"delivery_id": {DataType: aws.String("String"), StringValue: aws.String("aws-apigw:r1")}}
	if got := (message{types.Message{MessageAttributes: attrs}}).DeliveryID(); got != "aws-apigw:r1" {
		t.Errorf("DeliveryID = %q, want aws-apigw:r1", got)
	}
	if got := (message{types.Message{}}).DeliveryID(); got != "" {
		t.Errorf("DeliveryID = %q, want empty without the attribute", got)
	}
}

func TestMessage_ReceivedAtIsTheGatewaysTime(t *testing.T) {
	attr := func(v string) map[string]types.MessageAttributeValue {
		return map[string]types.MessageAttributeValue{"received_at": {DataType: aws.String("String"), StringValue: aws.String(v)}}
	}
	want := time.Date(2026, 11, 30, 6, 30, 0, 123_000_000, time.UTC)
	if got := (message{types.Message{MessageAttributes: attr("2026-11-30T12:00:00.123+05:30")}}).ReceivedAt(); !got.Equal(want) {
		t.Errorf("ReceivedAt = %s, want %s", got, want)
	}
	for _, m := range []message{{types.Message{MessageAttributes: attr("yesterday")}}, {types.Message{}}} {
		if got := m.ReceivedAt(); !got.IsZero() {
			t.Errorf("ReceivedAt = %s, want zero for a missing or unreadable received_at", got)
		}
	}
}

func TestMessage_DeliveryIDIsTheGatewaysDeliveryIDAttribute(t *testing.T) {
	attr := func(name string) map[string]types.MessageAttributeValue {
		return map[string]types.MessageAttributeValue{name: {DataType: aws.String("String"), StringValue: aws.String("cloud_gateway:9f2c")}}
	}
	if got := (message{types.Message{MessageAttributes: attr("delivery_id")}}).DeliveryID(); got != "cloud_gateway:9f2c" {
		t.Errorf("DeliveryID = %q, want the delivery_id attribute", got)
	}
	// alert_id was the attribute's name before the gateways settled on delivery_id; it is not read.
	for _, m := range []message{{types.Message{MessageAttributes: attr("alert_id")}}, {types.Message{}}} {
		if got := m.DeliveryID(); got != "" {
			t.Errorf("DeliveryID = %q, want empty", got)
		}
	}
}
