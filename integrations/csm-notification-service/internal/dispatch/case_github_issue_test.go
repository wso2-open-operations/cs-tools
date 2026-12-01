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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

type fakeGitIssuePager struct {
	got []events.CaseGitHubIssueOpenedPayload
	err error
}

func (f *fakeGitIssuePager) HandleOpened(_ context.Context, p events.CaseGitHubIssueOpenedPayload) error {
	f.got = append(f.got, p)
	return f.err
}

const gitIssueRecord = `{"type":"case.github_issue_opened","entityId":"c1","payload":{"caseId":"c1","caseNumber":"CS0001",` +
	`"repository":"example-org/integration-repo","issueNumber":42,"issueUrl":"https://github.com/example-org/integration-repo/issues/42",` +
	`"priority":"P0","productName":"Product B","openedBy":"engineer@example.com","openedOn":"2026-12-01T10:00:00Z"}}`

// Scenario: the event on sre-events reaches the SME pager with its payload.
func TestCaseGitIssueScenario_RoutedToThePager(t *testing.T) {
	pager := &fakeGitIssuePager{}
	d := newTestDispatcher(nil, nil, nil).WithCaseGitIssuePager(pager)
	if err := d.HandleShared(context.Background(), eventbus.Record{Topic: "sre-events", Value: []byte(gitIssueRecord)}); err != nil {
		t.Fatal(err)
	}
	if len(pager.got) != 1 || pager.got[0].IssueNumber != 42 || pager.got[0].ProductName != "Product B" {
		t.Fatalf("pager got %+v", pager.got)
	}
}

// Scenario: a pager failure is returned, so the record is retried.
func TestCaseGitIssueScenario_PagerFailureIsRetried(t *testing.T) {
	d := newTestDispatcher(nil, nil, nil).WithCaseGitIssuePager(&fakeGitIssuePager{err: errors.New("redis down")})
	if err := d.HandleShared(context.Background(), eventbus.Record{Value: []byte(gitIssueRecord)}); err == nil {
		t.Fatal("want the error, so the record is retried")
	}
}

// Scenario: a service without the SME pager acknowledges the event.
func TestCaseGitIssueScenario_NoPagerAcknowledges(t *testing.T) {
	if err := newTestDispatcher(nil, nil, nil).HandleShared(context.Background(), eventbus.Record{Value: []byte(gitIssueRecord)}); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

// Scenario: a broken payload never reaches the pager.
func TestCaseGitIssueScenario_InvalidPayloadIsRefused(t *testing.T) {
	pager := &fakeGitIssuePager{}
	d := newTestDispatcher(nil, nil, nil).WithCaseGitIssuePager(pager)
	bad := strings.Replace(gitIssueRecord, "https://github.com/", "https://example.com/", 1)
	if err := d.HandleShared(context.Background(), eventbus.Record{Value: []byte(bad)}); err == nil || len(pager.got) != 0 {
		t.Fatalf("err %v, pager got %v", err, pager.got)
	}
}
