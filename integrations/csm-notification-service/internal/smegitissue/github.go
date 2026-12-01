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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// IssueStatus is what the stop check found on GitHub.
type IssueStatus struct {
	Closed bool
	// Taken: the issue has an assignee and a comment, made since it was
	// opened, by a person other than its author and not a bot.
	Taken bool
	// TakenBy is the GitHub login whose comment counted.
	TakenBy string
}

// IssueChecker reads an issue's state for the stop check.
type IssueChecker interface {
	Check(ctx context.Context, repository string, number int, since time.Time) (IssueStatus, error)
}

// GitHubClient reads issues with a read-only token (Issues: read).
type GitHubClient struct {
	baseURL string
	token   string
	ignored map[string]bool
	http    *http.Client
}

// NewGitHubClient builds the client. baseURL empty is https://api.github.com;
// ignoredLogins are bots whose comments never count (case-insensitive).
func NewGitHubClient(baseURL, token string, ignoredLogins []string) *GitHubClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.github.com"
	}
	ig := map[string]bool{}
	for _, l := range ignoredLogins {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" {
			ig[l] = true
		}
	}
	return &GitHubClient{baseURL: strings.TrimRight(baseURL, "/"), token: token, ignored: ig,
		http: &http.Client{Timeout: 15 * time.Second}}
}

type ghUser struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

type ghIssue struct {
	State     string   `json:"state"`
	User      ghUser   `json:"user"`
	Assignees []ghUser `json:"assignees"`
}

type ghComment struct {
	User ghUser `json:"user"`
}

func (g *GitHubClient) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("smegitissue: build GitHub request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return fmt.Errorf("smegitissue: GitHub request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("smegitissue: read GitHub response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// The body is not echoed: it can carry the issue's content.
		return fmt.Errorf("smegitissue: GitHub answered %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("smegitissue: decode GitHub response: %w", err)
	}
	return nil
}

func (g *GitHubClient) countsAsPerson(u ghUser, author string) bool {
	login := strings.ToLower(strings.TrimSpace(u.Login))
	return login != "" && u.Type == "User" && login != strings.ToLower(author) &&
		!strings.HasSuffix(login, "[bot]") && !g.ignored[login]
}

// Check reads the issue and, when it has an assignee, its comments since
// it was opened.
func (g *GitHubClient) Check(ctx context.Context, repository string, number int, since time.Time) (IssueStatus, error) {
	owner, repo, ok := strings.Cut(repository, "/")
	if !ok {
		return IssueStatus{}, fmt.Errorf("smegitissue: repository %q is not owner/repo", repository)
	}
	base := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/issues/" + strconv.Itoa(number)
	var issue ghIssue
	if err := g.get(ctx, base, &issue); err != nil {
		return IssueStatus{}, err
	}
	if strings.EqualFold(issue.State, "closed") {
		return IssueStatus{Closed: true}, nil
	}
	if len(issue.Assignees) == 0 {
		return IssueStatus{}, nil
	}
	q := url.Values{}
	q.Set("since", since.UTC().Format(time.RFC3339))
	q.Set("per_page", "100")
	var comments []ghComment
	if err := g.get(ctx, base+"/comments?"+q.Encode(), &comments); err != nil {
		return IssueStatus{}, err
	}
	for _, c := range comments {
		if g.countsAsPerson(c.User, issue.User.Login) {
			return IssueStatus{Taken: true, TakenBy: c.User.Login}, nil
		}
	}
	return IssueStatus{}, nil
}
