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

// GET /sme-git-issues/status: one test per scenario.

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type statusRepoSpy struct {
	repository.SMEGitIssueStateRepository
	asked []string
	st    domain.SMEGitIssueStatus
	err   error
}

func (s *statusRepoSpy) Status(_ context.Context, repo string, number int) (domain.SMEGitIssueStatus, error) {
	s.asked = append(s.asked, repo)
	_ = number
	return s.st, s.err
}

// Scenario: a well-formed question is answered from what the webhook stored.
func TestSMEGitIssueStatus_Answers(t *testing.T) {
	spy := &statusRepoSpy{st: domain.SMEGitIssueStatus{Found: true, Taken: true, TakenBy: "sme-lead", Assignees: []string{"sme-lead"}}}
	got, err := NewSMEGitIssueStatusService(spy).Status(context.Background(), " Example-Org/Integration-Repo ", "42")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Taken || got.TakenBy != "sme-lead" || len(spy.asked) != 1 || spy.asked[0] != "Example-Org/Integration-Repo" {
		t.Fatalf("got %+v, asked %v", got, spy.asked)
	}
}

// Scenario: an issue the webhook never told us about is found:false, not an
// error.
func TestSMEGitIssueStatus_NotFound(t *testing.T) {
	spy := &statusRepoSpy{st: domain.SMEGitIssueStatus{Assignees: []string{}}}
	got, err := NewSMEGitIssueStatusService(spy).Status(context.Background(), "example-org/integration-repo", "42")
	if err != nil || got.Found {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// Scenario: a malformed repository or number is a 400 and the database is
// never asked.
func TestSMEGitIssueStatus_RefusesBadInput(t *testing.T) {
	for _, c := range []struct{ repo, number string }{
		{"", "42"}, {"example-org", "42"}, {"/repo", "42"}, {"org/", "42"}, {"a/b/c", "42"},
		{"example-org/integration-repo", ""}, {"example-org/integration-repo", "0"},
		{"example-org/integration-repo", "-1"}, {"example-org/integration-repo", "x"},
	} {
		spy := &statusRepoSpy{}
		_, err := NewSMEGitIssueStatusService(spy).Status(context.Background(), c.repo, c.number)
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || len(spy.asked) != 0 {
			t.Errorf("%q #%q: err %v, asked %v", c.repo, c.number, err, spy.asked)
		}
	}
}

// Scenario: a database failure is returned as it is (a 500), never as
// found:false, which the notification service would read as "keep calling"
// either way but would hide the outage.
func TestSMEGitIssueStatus_DatabaseFailure(t *testing.T) {
	spy := &statusRepoSpy{err: errors.New("connection refused")}
	if _, err := NewSMEGitIssueStatusService(spy).Status(context.Background(), "o/r", "1"); err == nil {
		t.Fatal("want an error")
	}
}
