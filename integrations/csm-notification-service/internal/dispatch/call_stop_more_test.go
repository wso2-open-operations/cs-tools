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

package dispatch

import (
	"context"
	"errors"
	"testing"
)

// Scenario: the alert-email engine fails. The error is returned, so the
// stop event is retried rather than lost.
func TestCallStop_MailAlertEngineErrorIsRetried(t *testing.T) {
	engineErr := errors.New("redis down")
	mail := &fakeMailRuleStopper{err: engineErr}
	d := newTestDispatcher(nil, nil, nil).WithMailRuleStops(mail)
	err := d.Handle(context.Background(), stopRecord("mail_alert", "Disk full", "Jane Lead", "known noise"))
	if !errors.Is(err, engineErr) {
		t.Fatalf("Handle error = %v, want the engine error so the record is retried", err)
	}
	if len(mail.rules) != 1 {
		t.Fatalf("engine calls = %v, want exactly one attempt", mail.rules)
	}
}

// Scenario: a payload that is not valid JSON for the stop payload returns an
// error rather than being acknowledged.
func TestCallStop_MalformedPayloadReturnsAnError(t *testing.T) {
	git, mail := &fakeGitIssueStopper{}, &fakeMailRuleStopper{}
	d := newTestDispatcher(nil, nil, nil).WithGitIssueStops(git).WithMailRuleStops(mail)
	for name, raw := range map[string]string{
		"not json":   `not json`,
		"wrong type": `{"targetType":["git_issue"],"targetId":"o/r#1"}`,
		"truncated":  `{"targetType":"mail_alert","targetId":`,
	} {
		if err := d.handlePagingStop(context.Background(), []byte(raw)); err == nil {
			t.Errorf("%s: want a decode error", name)
		}
	}
	if len(git.ids)+len(mail.rules) != 0 {
		t.Fatal("a malformed payload reached a stopper")
	}
}
