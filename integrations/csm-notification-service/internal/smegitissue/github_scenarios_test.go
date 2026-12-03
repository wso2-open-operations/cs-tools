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

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGitHub serves one issue and its comments, and records what was asked.
type fakeGitHub struct {
	mu        sync.Mutex
	state     string
	author    string
	assignees string
	createdAt string // "" sends no created_at
	comments  string
	pages     []string // when set, the comments by page (page=1 is pages[0]); past the end, []
	status    int      // non-zero: answer every request with it
	paths     []string
	queries   []string
	auth      []string
}

func (f *fakeGitHub) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The whole request holds the lock: tests change the fixture between
		// requests (setComments) and read what was asked (got) under it too.
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths, f.queries, f.auth = append(f.paths, r.URL.Path), append(f.queries, r.URL.RawQuery), append(f.auth, r.Header.Get("Authorization"))
		if f.status != 0 {
			w.WriteHeader(f.status)
			fmt.Fprint(w, `{"message":"secret issue title"}`)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/comments") && f.pages != nil:
			n, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if n >= 1 && n <= len(f.pages) {
				fmt.Fprint(w, f.pages[n-1])
			} else {
				fmt.Fprint(w, `[]`)
			}
		case strings.HasSuffix(r.URL.Path, "/comments"):
			fmt.Fprint(w, f.comments)
		default:
			created := ""
			if f.createdAt != "" {
				created = fmt.Sprintf(`,"created_at":%q`, f.createdAt)
			}
			fmt.Fprintf(w, `{"state":%q,"user":{"login":%q,"type":"User"},"assignees":%s%s}`, f.state, f.author, f.assignees, created)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// requests is what the server was asked, copied under its lock.
type requests struct{ paths, queries, auth []string }

func (f *fakeGitHub) got() requests {
	f.mu.Lock()
	defer f.mu.Unlock()
	return requests{append([]string(nil), f.paths...), append([]string(nil), f.queries...), append([]string(nil), f.auth...)}
}

// setComments changes the comments a running server answers, under its lock.
func (f *fakeGitHub) setComments(c string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = c
}

func newFakeGitHub() *fakeGitHub {
	return &fakeGitHub{state: "open", author: "Filing-Bot", assignees: `[]`, comments: `[]`}
}

// Scenario: a closed issue is Closed, without reading its comments.
func TestGitHubScenario_ClosedIssue(t *testing.T) {
	gh := newFakeGitHub()
	gh.state = "closed"
	st, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "example-org/integration-repo", 42, opened)
	if err != nil || !st.Closed || st.Taken {
		t.Fatalf("status %+v, %v", st, err)
	}
	if len(gh.got().paths) != 1 {
		t.Fatalf("requests %v, want only the issue", gh.got().paths)
	}
}

// Scenario: assigned but nobody commented yet: not taken.
func TestGitHubScenario_AssignedWithoutAComment(t *testing.T) {
	gh := newFakeGitHub()
	gh.assignees = `[{"login":"sme-person","type":"User"}]`
	st, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "example-org/integration-repo", 42, opened)
	if err != nil || st.Taken || st.Closed {
		t.Fatalf("status %+v, %v", st, err)
	}
}

// Scenario: only comments since the issue was opened are read, 100 a page.
func TestGitHubScenario_CommentsSinceTheIssueWasOpened(t *testing.T) {
	gh := newFakeGitHub()
	gh.assignees = `[{"login":"sme-person","type":"User"}]`
	if _, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "example-org/integration-repo", 42, opened); err != nil {
		t.Fatal(err)
	}
	want := "page=1&per_page=100&since=" + strings.ReplaceAll(opened.Format(time.RFC3339), ":", "%3A")
	if len(gh.got().queries) != 2 || gh.got().queries[1] != want || gh.got().paths[1] != "/repos/example-org/integration-repo/issues/42/comments" {
		t.Fatalf("comment request %v ? %v, want ?%s", gh.got().paths, gh.got().queries, want)
	}
}

// Scenario: the author (any letter case), a bot account and a [bot] login never
// count; any other person does (there is no list of ignored logins).
func TestGitHubScenario_WhoseCommentCounts(t *testing.T) {
	gh := newFakeGitHub()
	gh.assignees = `[{"login":"sme-person","type":"User"}]`
	g := NewGitHubClient(gh.start(t).URL, "tkn")
	for name, tc := range map[string]struct {
		comment string
		taken   bool
	}{
		"author, other case": {`{"login":"filing-bot","type":"User"}`, false},
		"bot type":           {`{"login":"dependabot","type":"Bot"}`, false},
		"[bot] login":        {`{"login":"helper[bot]","type":"User"}`, false},
		"a person":           {`{"login":"sme-person","type":"User"}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			gh.setComments(`[{"user":` + tc.comment + `}]`)
			st, err := g.Check(context.Background(), "example-org/integration-repo", 42, opened)
			if err != nil || st.Taken != tc.taken {
				t.Fatalf("status %+v, %v; want taken=%v", st, err, tc.taken)
			}
		})
	}
}

// Scenario: GitHub refuses: an error with the status only, never the body
// (it can carry the issue's content).
func TestGitHubScenario_RefusalDoesNotEchoTheBody(t *testing.T) {
	gh := newFakeGitHub()
	gh.status = http.StatusForbidden
	_, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "example-org/integration-repo", 42, opened)
	if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
}

// Scenario: a repository that is not owner/repo is an error, not a request.
func TestGitHubScenario_BadRepository(t *testing.T) {
	gh := newFakeGitHub()
	if _, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "integration-repo", 42, opened); err == nil || len(gh.got().paths) != 0 {
		t.Fatalf("err %v, requests %v", err, gh.got().paths)
	}
}

// Scenario: with no token the request carries no Authorization header.
func TestGitHubScenario_NoTokenNoHeader(t *testing.T) {
	gh := newFakeGitHub()
	if _, err := NewGitHubClient(gh.start(t).URL, "").Check(context.Background(), "example-org/integration-repo", 42, opened); err != nil {
		t.Fatal(err)
	}
	if gh.got().auth[0] != "" {
		t.Fatalf("Authorization = %q, want none", gh.got().auth[0])
	}
}

// Scenario: the client talks to github.com; there is no setting for another host.
func TestGitHubScenario_DefaultsToGitHubDotCom(t *testing.T) {
	if got := NewGitHubClient("", "tkn").baseURL; got != "https://api.github.com" {
		t.Fatalf("baseURL = %q", got)
	}
}

// Scenario: the first page is 100 comments from bots and the author, and the
// person who took the issue commented on the second: it is Taken, and the
// same since is kept on every page.
func TestGitHubScenario_TakenOnTheSecondCommentPage(t *testing.T) {
	gh := newFakeGitHub()
	gh.assignees = `[{"login":"sme-person","type":"User"}]`
	first := make([]string, 0, 100)
	for i := 0; i < 100; i++ {
		if i%2 == 0 {
			first = append(first, `{"user":{"login":"ci[bot]","type":"Bot"}}`)
		} else {
			first = append(first, `{"user":{"login":"filing-bot","type":"User"}}`)
		}
	}
	gh.pages = []string{"[" + strings.Join(first, ",") + "]", `[{"user":{"login":"sme-person","type":"User"}}]`}
	st, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "example-org/integration-repo", 42, opened)
	if err != nil || !st.Taken || st.TakenBy != "sme-person" {
		t.Fatalf("status %+v, %v", st, err)
	}
	since := "since=" + strings.ReplaceAll(opened.Format(time.RFC3339), ":", "%3A")
	if len(gh.got().queries) != 3 || gh.got().queries[1] != "page=1&per_page=100&"+since || gh.got().queries[2] != "page=2&per_page=100&"+since {
		t.Fatalf("queries %v", gh.got().queries)
	}
}

// Scenario: a short page is the last one: nothing past it is read.
func TestGitHubScenario_StopsAtAShortPage(t *testing.T) {
	gh := newFakeGitHub()
	gh.assignees = `[{"login":"sme-person","type":"User"}]`
	gh.pages = []string{`[{"user":{"login":"ci[bot]","type":"Bot"}}]`, `[{"user":{"login":"sme-person","type":"User"}}]`}
	st, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "example-org/integration-repo", 42, opened)
	if err != nil || st.Taken || len(gh.got().queries) != 2 {
		t.Fatalf("status %+v, %v, queries %v", st, err, gh.got().queries)
	}
}

// Scenario: the issue was assigned and commented on before it was given P0
// (the calls are timed from the label): comments are read from the issue's
// creation, so that earlier comment counts and the issue is taken.
func TestGitHubScenario_CommentsFromTheIssuesCreation(t *testing.T) {
	gh := newFakeGitHub()
	gh.assignees = `[{"login":"sme-person","type":"User"}]`
	gh.createdAt = "2026-11-30T08:00:00Z"
	gh.comments = `[{"user":{"login":"sme-person","type":"User"}}]`
	st, err := NewGitHubClient(gh.start(t).URL, "tkn").Check(context.Background(), "example-org/integration-repo", 42, opened)
	if err != nil || !st.Taken {
		t.Fatalf("status %+v, %v", st, err)
	}
	if want := "since=2026-11-30T08%3A00%3A00Z"; !strings.Contains(gh.got().queries[1], want) {
		t.Fatalf("comment query %q, want %s (the issue's creation, not the schedule)", gh.got().queries[1], want)
	}
}
