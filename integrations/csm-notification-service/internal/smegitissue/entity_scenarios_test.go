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

package smegitissue

// EntityIssueChecker: the stop check read from entity-service, which keeps
// what GitHub's webhook said about the issue. One test per scenario.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeStatusReader struct {
	repo   string
	number int
	raw    string
	err    error
}

func (f *fakeStatusReader) SMEGitIssueStatus(_ context.Context, repository string, number int) ([]byte, error) {
	f.repo, f.number = repository, number
	return []byte(f.raw), f.err
}

func checkEntity(t *testing.T, r *fakeStatusReader) (IssueStatus, error) {
	t.Helper()
	return NewEntityIssueChecker(r).Check(context.Background(), "example-org/integration-repo", 42, time.Now())
}

// Scenario: taken (an assignee, and In Progress on a board) stops the calls,
// and names who took it.
func TestEntityScenario_TakenStops(t *testing.T) {
	r := &fakeStatusReader{raw: `{"found":true,"closed":false,"inProgress":true,"taken":true,"takenBy":"sme-lead","assignees":["sme-lead"]}`}
	st, err := checkEntity(t, r)
	if err != nil || !st.Taken || st.TakenBy != "sme-lead" || st.Closed {
		t.Fatalf("status %+v, %v", st, err)
	}
	if r.repo != "example-org/integration-repo" || r.number != 42 {
		t.Fatalf("asked %q #%d", r.repo, r.number)
	}
}

// Scenario: closed stops the calls.
func TestEntityScenario_ClosedStops(t *testing.T) {
	st, err := checkEntity(t, &fakeStatusReader{raw: `{"found":true,"closed":true,"taken":false,"assignees":[]}`})
	if err != nil || !st.Closed {
		t.Fatalf("status %+v, %v", st, err)
	}
}

// Scenario: open and not taken keeps the calls going, with no error: In
// Progress with no assignee, or assigned and not In Progress.
func TestEntityScenario_OpenKeepsCalling(t *testing.T) {
	for _, raw := range []string{
		`{"found":true,"assignees":["sme-lead"],"futureField":1}`,
		`{"found":true,"inProgress":true,"taken":false,"assignees":[]}`,
	} {
		st, err := checkEntity(t, &fakeStatusReader{raw: raw})
		if err != nil || st != (IssueStatus{}) {
			t.Fatalf("%s: status %+v, %v", raw, st, err)
		}
	}
}

// Scenario: an issue the webhook never told entity-service about is an
// error, so the calls keep going and the log says why (a repository webhook
// without Issues ticked looks like this).
func TestEntityScenario_NotFoundIsAnError(t *testing.T) {
	if _, err := checkEntity(t, &fakeStatusReader{raw: `{"found":false,"assignees":[]}`}); err == nil {
		t.Fatal("want an error")
	}
}

// Scenario: a failed read (refused, unreachable, a 404 from an entity-service
// without the endpoint) or an answer that is not JSON is an error, never
// "taken" or "closed".
func TestEntityScenario_FailuresKeepCalling(t *testing.T) {
	for name, r := range map[string]*fakeStatusReader{
		"read failed": {err: errors.New("entity-service: 404")},
		"not JSON":    {raw: `<html>gateway</html>`},
		"empty":       {raw: ``},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := checkEntity(t, r)
			if err == nil || st.Taken || st.Closed {
				t.Fatalf("status %+v, %v", st, err)
			}
			if strings.Contains(err.Error(), "gateway") {
				t.Fatalf("error carries the body: %v", err)
			}
		})
	}
}

// Scenario: the stop check's own failures are logged by kind, never by text.
func TestEntityScenario_FailuresLogByKind(t *testing.T) {
	_, notFound := checkEntity(t, &fakeStatusReader{raw: `{"found":false}`})
	_, notJSON := checkEntity(t, &fakeStatusReader{raw: `<html>`})
	for err, want := range map[error]string{notFound: "issue_not_recorded", notJSON: "status_not_json"} {
		if got := errAttrs(err); len(got) != 2 || got[1] != want {
			t.Errorf("errAttrs(%v) = %v, want %s", err, got, want)
		}
	}
}
