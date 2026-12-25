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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package engineeringentity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

// The operations here are the ones the GitHub-facing consumers (the case issue
// route, the change-request sync, the repository config reads) use, so the
// client can stand where a *github.Router stands. Dispatch is deliberately
// absent: the engineering entity service has no repository_dispatch endpoint,
// and faking one with another GitHub event would send nothing the target
// workflows listen for.

const (
	commentsPerPage = 100
	// maxCommentPages bounds ListComments, as the GitHub client does.
	maxCommentPages = 50
	// maxFileBytes bounds FileContent, as the GitHub client does.
	maxFileBytes = 64 << 10
)

var (
	_ interface {
		CreateIssue(ctx context.Context, owner, repository, title, body string, labels []string) (*github.CreatedIssue, error)
	} = (*Client)(nil)
	_ interface {
		CreateComment(ctx context.Context, issue github.Issue, body string) (*github.Comment, error)
		SetLabels(ctx context.Context, issue github.Issue, labels []string) error
		RemoveLabel(ctx context.Context, issue github.Issue, label string) error
		AddLabel(ctx context.Context, issue github.Issue, label string) error
		SetState(ctx context.Context, issue github.Issue, state github.State) error
	} = (*Client)(nil)
	_ interface {
		FileContent(ctx context.Context, owner, repository, path string) ([]byte, error)
	} = (*Client)(nil)
	_ interface {
		ListComments(ctx context.Context, issue github.Issue) ([]github.Comment, error)
	} = (*Client)(nil)
)

type issueLabelJSON struct {
	Name string `json:"name"`
}

type issueJSON struct {
	Labels []issueLabelJSON `json:"labels"`
}

type commentJSON struct {
	ID          int64   `json:"id"`
	Body        string  `json:"body"`
	AuthorLogin *string `json:"authorLogin"`
	CreatedAt   string  `json:"createdAt"`
	HTMLURL     string  `json:"htmlUrl"`
}

func (c commentJSON) toComment() (github.Comment, error) {
	created, err := time.Parse(time.RFC3339, c.CreatedAt)
	if err != nil {
		return github.Comment{}, errors.New("engineeringentity: comment has an unreadable creation time")
	}
	out := github.Comment{ID: c.ID, Body: c.Body, HTMLURL: c.HTMLURL, CreatedAt: created}
	if c.AuthorLogin != nil {
		out.User.Login = *c.AuthorLogin
	}
	return out, nil
}

func repoPath(owner, repository string) string {
	return "/orgs/" + url.PathEscape(owner) + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repository)
}

func issuePath(issue github.Issue) string {
	return repoPath(issue.Owner, issue.Repository) + "/issues/" + strconv.Itoa(issue.Number)
}

func validIssue(issue github.Issue) error {
	if issue.Owner == "" || issue.Repository == "" || issue.Number <= 0 {
		return errors.New("engineeringentity: incomplete issue reference")
	}
	return nil
}

// CreateComment posts a comment on an issue. The service's answer carries no
// author, so the returned Comment has no user.
func (c *Client) CreateComment(ctx context.Context, issue github.Issue, body string) (*github.Comment, error) {
	if err := validIssue(issue); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("engineeringentity: refusing to post an empty comment")
	}
	var out commentJSON
	if err := c.call(ctx, http.MethodPost, issuePath(issue)+"/comments", map[string]string{"body": body}, &out); err != nil {
		return nil, err
	}
	comment, err := out.toComment()
	if err != nil {
		return nil, err
	}
	return &comment, nil
}

// ListComments returns every comment on an issue, oldest first, following
// pages until a short one. A runaway pager is an error, as in the GitHub client.
func (c *Client) ListComments(ctx context.Context, issue github.Issue) ([]github.Comment, error) {
	if err := validIssue(issue); err != nil {
		return nil, err
	}
	var all []github.Comment
	for page := 1; ; page++ {
		var batch []commentJSON
		path := issuePath(issue) + "/comments?perPage=" + strconv.Itoa(commentsPerPage) + "&page=" + strconv.Itoa(page)
		if err := c.call(ctx, http.MethodGet, path, nil, &batch); err != nil {
			return nil, err
		}
		for _, item := range batch {
			comment, err := item.toComment()
			if err != nil {
				return nil, err
			}
			all = append(all, comment)
		}
		if len(batch) < commentsPerPage {
			return all, nil
		}
		if page >= maxCommentPages {
			return all, fmt.Errorf("engineeringentity: comment listing exceeded %d pages", maxCommentPages)
		}
	}
}

// SetLabels replaces an issue's labels with exactly the set given.
func (c *Client) SetLabels(ctx context.Context, issue github.Issue, labels []string) error {
	if err := validIssue(issue); err != nil {
		return err
	}
	if labels == nil {
		labels = []string{}
	}
	return c.call(ctx, http.MethodPatch, issuePath(issue), map[string]any{"labels": labels}, nil)
}

// AddLabel adds one label, keeping the others. The service only replaces the
// whole label set, so this reads the issue, adds the label and writes the set
// back: read-modify-write, NOT atomic. A label another writer adds between the
// read and the write is lost.
func (c *Client) AddLabel(ctx context.Context, issue github.Issue, label string) error {
	if err := validIssue(issue); err != nil {
		return err
	}
	if label == "" {
		return errors.New("engineeringentity: empty label")
	}
	current, err := c.labelNames(ctx, issue)
	if err != nil {
		return err
	}
	for _, name := range current {
		if name == label {
			return nil
		}
	}
	return c.SetLabels(ctx, issue, append(current, label))
}

// RemoveLabel removes one label, keeping the others. Like AddLabel it is a
// read-modify-write over the whole set and not atomic. A label that is not
// there is not an error, matching the GitHub client.
func (c *Client) RemoveLabel(ctx context.Context, issue github.Issue, label string) error {
	if err := validIssue(issue); err != nil {
		return err
	}
	if label == "" {
		return errors.New("engineeringentity: empty label")
	}
	current, err := c.labelNames(ctx, issue)
	if err != nil {
		var apiErr *github.Error
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	kept := make([]string, 0, len(current))
	for _, name := range current {
		if name != label {
			kept = append(kept, name)
		}
	}
	if len(kept) == len(current) {
		return nil
	}
	return c.SetLabels(ctx, issue, kept)
}

func (c *Client) labelNames(ctx context.Context, issue github.Issue) ([]string, error) {
	var out issueJSON
	if err := c.call(ctx, http.MethodGet, issuePath(issue), nil, &out); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(out.Labels)+1)
	for _, l := range out.Labels {
		names = append(names, l.Name)
	}
	return names, nil
}

// SetState opens or closes an issue. No state reason is sent, as with the
// GitHub client.
func (c *Client) SetState(ctx context.Context, issue github.Issue, state github.State) error {
	if err := validIssue(issue); err != nil {
		return err
	}
	if state != github.StateOpen && state != github.StateClosed {
		return fmt.Errorf("engineeringentity: unknown state %q", state)
	}
	return c.call(ctx, http.MethodPatch, issuePath(issue), map[string]string{"state": string(state)}, nil)
}
