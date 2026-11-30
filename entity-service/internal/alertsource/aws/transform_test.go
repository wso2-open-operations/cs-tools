// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

package aws

import (
	"encoding/json"
	"errors"
	"testing"
)

func snsEnvelope(message any) []byte {
	b, _ := json.Marshal(message)
	raw, _ := json.Marshal(map[string]any{
		"Type":      "Notification",
		"MessageId": "abc-123",
		"TopicArn":  "arn:aws:sns:us-east-1:123456789012:alerts",
		"Message":   string(b),
	})
	return raw
}

func sampleAlarm(overrides map[string]any) map[string]any {
	alarm := map[string]any{
		"AlarmName":        "HighCPUAlarm",
		"AlarmArn":         "arn:aws:cloudwatch:us-east-1:123456789012:alarm:HighCPUAlarm",
		"NewStateValue":    "ALARM",
		"AlarmDescription": `{"service":"client-example-alert-integration","severity":"critical"}`,
	}
	for k, v := range overrides {
		alarm[k] = v
	}
	return alarm
}

// The core routes an alert-born incident to an assignment group by, in order: the group the alarm
// names, its service's support group, then the SNS topic and AWS account it came from. Everything
// but the service's group has to come out of the AWS payload here.
func TestTransform_CarriesRoutingSignals(t *testing.T) {
	alarm := sampleAlarm(map[string]any{
		"AlarmDescription": `{"service":"choreo","assignment_group":" SRE - Apollo "}`,
		"AWSAccountId":     "111122223333",
	})
	a, err := Transform(snsEnvelope(alarm), Config{})
	if err != nil {
		t.Fatal(err)
	}
	if a.AssignmentGroup != "SRE - Apollo" {
		t.Errorf("AssignmentGroup = %q, want the trimmed AlarmDescription value", a.AssignmentGroup)
	}
	if a.SourceTopic != "arn:aws:sns:us-east-1:123456789012:alerts" {
		t.Errorf("SourceTopic = %q, want the envelope's TopicArn", a.SourceTopic)
	}
	if a.SourceAccount != "111122223333" {
		t.Errorf("SourceAccount = %q, want the alarm's AWSAccountId", a.SourceAccount)
	}
}

// Without AWSAccountId the account comes from the AlarmArn; without a usable Message, from the TopicArn.
func TestTransform_SourceAccountFallsBack(t *testing.T) {
	a, err := Transform(snsEnvelope(sampleAlarm(nil)), Config{})
	if err != nil {
		t.Fatal(err)
	}
	if a.SourceAccount != "123456789012" || a.AssignmentGroup != "" {
		t.Errorf("SourceAccount = %q, AssignmentGroup = %q; want the AlarmArn's account and no group", a.SourceAccount, a.AssignmentGroup)
	}

	raw := []byte(`{"Type":"Notification","TopicArn":"arn:aws:sns:eu-west-1:444455556666:sre-artemis","Message":"not json"}`)
	a, err = Transform(raw, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if a.SourceTopic != "arn:aws:sns:eu-west-1:444455556666:sre-artemis" || a.SourceAccount != "444455556666" {
		t.Errorf("parse-error alert: topic %q account %q; want both from the TopicArn", a.SourceTopic, a.SourceAccount)
	}
}

func TestArnAccount(t *testing.T) {
	for arn, want := range map[string]string{
		"arn:aws:cloudwatch:us-east-1:123456789012:alarm:HighCPU": "123456789012",
		"arn:aws:sns:us-east-1:123456789012:alerts":               "123456789012",
		"not-an-arn": "",
		"":           "",
	} {
		if got := arnAccount(arn); got != want {
			t.Errorf("arnAccount(%q) = %q, want %q", arn, got, want)
		}
	}
}

func TestTransform_RejectsNonNotificationTypes(t *testing.T) {
	for _, typ := range []string{"UnsubscribeConfirmation", "SomethingNew"} {
		raw := []byte(`{"Type":"` + typ + `","TopicArn":"arn:aws:sns:us-east-1:123456789012:alerts","Message":"You have chosen to deactivate subscription."}`)
		if _, err := Transform(raw, Config{}); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: err = %v, want ErrUnsupportedType", typ, err)
		}
	}
}

func TestTransform_NoTypeStillTransforms(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"Message": `{"AlarmName":"HighCPUAlarm","NewStateValue":"ALARM"}`})
	if a, err := Transform(raw, Config{}); err != nil || a.MetricName != "HighCPUAlarm" {
		t.Errorf("alert = %+v, err = %v", a, err)
	}
}

// A recovered alarm whose AlarmDescription is the JSON literal null still recovers, instead of panicking on a nil map.
func TestTransform_NullAlarmDescriptionOnRecovery(t *testing.T) {
	a, err := Transform(snsEnvelope(sampleAlarm(map[string]any{"AlarmDescription": "null", "NewStateValue": "OK"})), Config{})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if a.Severity != "ok" {
		t.Errorf("severity = %q, want ok for a recovered alarm", a.Severity)
	}
}

// AWS Budgets alerts are not supported: a budget notification is plain-text SNS and takes the parse-error fallback.
func TestTransform_BudgetNotificationIsPlainText(t *testing.T) {
	raw := []byte(`{"Type":"Notification","TopicArn":"arn:aws:sns:us-east-1:999988887777:budgets","Subject":"AWS Budgets: monthly-cost has exceeded your alert threshold","Message":"AWS Budget Notification November 30, 2026\nAWS Account 123456789012\n\nDear AWS Customer,\n\nYou requested that we alert you when the ACTUAL Cost associated with your monthly-cost budget is greater than $80.00 for the current month."}`)
	a, err := Transform(raw, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if a.MetricName != "SNS Message Parse Error" || a.UniqueIdentifier != "" || a.SourceAccount != "999988887777" || a.SourceTopic != "arn:aws:sns:us-east-1:999988887777:budgets" {
		t.Errorf("alert = %+v, want the plain-text fallback with the topic's account", a)
	}
}
