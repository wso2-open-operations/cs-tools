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

// Package engineeringentity is an HTTP client for the engineering entity
// service, which files GitHub issues on this service's behalf. It picks the
// GitHub access token itself (by organisation name), so this client never holds
// or sends a GitHub token: it authenticates with an OAuth2 client-credentials
// grant only.
package engineeringentity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

const (
	defaultTimeout   = 15 * time.Second
	tokenExpirySlack = 30 * time.Second
	// maxResponseBytes bounds what is read from either endpoint.
	maxResponseBytes = 1 << 20
)

// ClientCredentialsConfig holds the OAuth2 client credentials used to obtain
// a bearer token for calls to the engineering entity service.
type ClientCredentialsConfig struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	// Scopes is an optional space-separated list of OAuth2 scopes. Empty sends
	// no scope parameter at all.
	Scopes string
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

// createIssueResponse is the part of the service's camelCase issue JSON this
// client reads. The service returns no HTML URL.
type createIssueResponse struct {
	Number int `json:"number"`
}

var errUnauthorized = errors.New("engineeringentity: request unauthorized")

// Client files issues through the engineering entity service.
type Client struct {
	baseURL      string
	tokenURL     string
	clientID     string
	clientSecret string
	scopes       string
	httpClient   *http.Client

	mu          sync.Mutex
	cachedToken string
	tokenExpiry time.Time
}

// New constructs a Client with a default 15-second timeout.
func New(baseURL string, creds ClientCredentialsConfig) *Client {
	return &Client{
		baseURL:      strings.TrimRight(baseURL, "/"),
		tokenURL:     creds.TokenURL,
		clientID:     creds.ClientID,
		clientSecret: creds.ClientSecret,
		scopes:       strings.Join(strings.Fields(creds.Scopes), " "),
		httpClient:   &http.Client{Timeout: defaultTimeout},
	}
}

// CreateIssue files an issue in owner/repository and satisfies
// service.HandoffIssueCreator. The owner is passed as both the organisation
// and the owner the service asks for; it chooses its GitHub token by the
// organisation name. A non-2xx answer is returned as a *github.Error carrying
// the status, so callers treat it like a GitHub refusal. On 401 the token is
// refreshed and the request retried once.
func (c *Client) CreateIssue(ctx context.Context, owner, repository, title, body string, labels []string) (*github.CreatedIssue, error) {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(repository) == "" {
		return nil, fmt.Errorf("engineeringentity: create issue needs an owner and a repository")
	}
	if strings.TrimSpace(title) == "" {
		return nil, fmt.Errorf("engineeringentity: create issue needs a title")
	}
	payload := map[string]any{"title": title, "body": body}
	if len(labels) > 0 {
		payload["labels"] = labels
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("engineeringentity: marshal issue: %w", err)
	}
	path := "/orgs/" + url.PathEscape(owner) + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + "/issues"

	number, err := c.post(ctx, path, raw)
	if errors.Is(err, errUnauthorized) {
		c.invalidateToken()
		number, err = c.post(ctx, path, raw)
		if errors.Is(err, errUnauthorized) {
			return nil, &github.Error{StatusCode: http.StatusUnauthorized, Message: "engineering entity service rejected the credentials"}
		}
	}
	if err != nil {
		return nil, err
	}
	return &github.CreatedIssue{
		Number:  number,
		HTMLURL: fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repository, number),
	}, nil
}

func (c *Client) post(ctx context.Context, path string, payload []byte) (int, error) {
	token, err := c.accessToken(ctx)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("engineeringentity: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return 0, err
		}
		// Do's error names the URL, never a header, so it carries no token.
		return 0, fmt.Errorf("engineeringentity: create issue request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return 0, fmt.Errorf("engineeringentity: read response: %w", err)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		var out createIssueResponse
		if err := json.Unmarshal(raw, &out); err != nil || out.Number <= 0 {
			return 0, fmt.Errorf("engineeringentity: create issue response has no issue number")
		}
		return out.Number, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return 0, errUnauthorized
	default:
		// The response body is deliberately not echoed.
		return 0, &github.Error{StatusCode: resp.StatusCode, Message: "engineering entity service refused the request"}
	}
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cachedToken != "" && time.Now().Add(tokenExpirySlack).Before(c.tokenExpiry) {
		return c.cachedToken, nil
	}

	data := url.Values{}
	data.Set("grant_type", "client_credentials")
	data.Set("client_id", c.clientID)
	data.Set("client_secret", c.clientSecret)
	if c.scopes != "" {
		data.Set("scope", c.scopes)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", fmt.Errorf("engineeringentity: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return "", err
		}
		return "", fmt.Errorf("engineeringentity: token endpoint unavailable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("engineeringentity: read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("engineeringentity: token endpoint returned %d", resp.StatusCode)
	}
	var tr tokenResponse
	if err := json.Unmarshal(raw, &tr); err != nil {
		return "", fmt.Errorf("engineeringentity: parse token response: %w", err)
	}
	if tr.AccessToken == "" {
		return "", fmt.Errorf("engineeringentity: token endpoint returned empty access_token")
	}
	c.cachedToken = tr.AccessToken
	if tr.ExpiresIn > 0 {
		c.tokenExpiry = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	} else {
		c.tokenExpiry = time.Now().Add(3600 * time.Second)
	}
	return c.cachedToken, nil
}

func (c *Client) invalidateToken() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cachedToken = ""
	c.tokenExpiry = time.Time{}
}
