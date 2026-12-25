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

// Package registry is the read-only HTTP client for the container registry
// (robot-account) service, a separate microservice and not the entity service.
// This backend only lists a project's registry tokens; it never creates,
// changes or revokes one and never handles a token secret.
package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// tokenFetchTimeout is the HTTP timeout for requests to the OAuth2 token endpoint.
var tokenFetchTimeout = 10 * time.Second

// maxResponseBodyBytes bounds how much of a registry-service response this
// client reads into memory.
const maxResponseBodyBytes = 10 << 20 // 10 MiB

// noRedirect stops the client following a redirect: every request carries a
// bearer token that must not be replayed to another host.
func noRedirect(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}

// Config holds the configuration for the registry service client.
type Config struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
	Scopes       []string
}

// Permission is one access grant on a registry token.
type Permission struct {
	Namespace string `json:"namespace"`
}

// Token is one registry token as the registry service returns it, reduced to
// the fields this backend passes on. The service's free-text description field
// (an internal encoding) is deliberately not decoded, and no secret is ever
// part of a listing. TokenType is a plain string: values are shown as the
// registry service sends them, not narrowed to a known set.
type Token struct {
	ID           *int64       `json:"id,omitempty"`
	Name         string       `json:"name"`
	DisplayName  *string      `json:"displayName,omitempty"`
	CreationTime *string      `json:"creationTime,omitempty"`
	TokenType    *string      `json:"tokenType,omitempty"`
	CreatedFor   *string      `json:"createdFor,omitempty"`
	CreatedBy    *string      `json:"createdBy,omitempty"`
	ExpiresAt    *int64       `json:"expiresAt,omitempty"`
	Disable      bool         `json:"disable"`
	Duration     int          `json:"duration"`
	Permissions  []Permission `json:"permissions"`
}

// SearchPayload is the request body for POST /robot-accounts/search. The
// listing is always made as an admin, which is why no user email is sent.
type SearchPayload struct {
	AccountID string `json:"snAccountId"`
	ProjectID string `json:"snProjectId"`
	IsAdmin   bool   `json:"isAdmin"`
}

// Client is an HTTP client for the registry service, authenticated through the
// OAuth2 client credentials grant. Tokens are acquired and refreshed
// automatically.
type Client struct {
	http    *http.Client
	baseURL string
}

// ValidateBaseURL rejects a base URL that is not https with a host. Every
// request carries an OAuth2 bearer token, so http is refused outright.
func ValidateBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("registry: base URL is not a valid URL: %w", err)
	}
	if u.Scheme != "https" || u.Hostname() == "" {
		return fmt.Errorf("registry: base URL must be an https URL with a host")
	}
	return nil
}

// NewClient validates cfg.BaseURL and builds a Client.
func NewClient(cfg Config) (*Client, error) {
	if err := ValidateBaseURL(cfg.BaseURL); err != nil {
		return nil, err
	}
	return newClient(cfg), nil
}

func newClient(cfg Config) *Client {
	cc := clientcredentials.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		TokenURL:     cfg.TokenURL,
		Scopes:       cfg.Scopes,
	}
	tokenCtx := context.WithValue(context.Background(), oauth2.HTTPClient,
		&http.Client{Timeout: tokenFetchTimeout, CheckRedirect: noRedirect})
	oauthClient := cc.Client(tokenCtx)
	return &Client{
		http: &http.Client{
			Transport:     oauthClient.Transport,
			Timeout:       25 * time.Second,
			CheckRedirect: noRedirect,
		},
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
	}
}

// SearchTokens calls POST /robot-accounts/search and returns every token the
// service lists for the project, unfiltered. A non-2xx answer is returned as an
// *apierror.Error.
func (c *Client) SearchTokens(ctx context.Context, req SearchPayload) ([]Token, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("registry: encode search request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/robot-accounts/search", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("registry: build search request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("registry: search tokens: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("registry: read response body: %w", err)
	}
	if len(raw) > maxResponseBodyBytes {
		return nil, fmt.Errorf("registry: search tokens: response body exceeds %d bytes", maxResponseBodyBytes)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, &apierror.Error{StatusCode: resp.StatusCode, Body: string(raw)}
	}

	var out []Token
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("registry: decode search response: %w", err)
	}
	return out, nil
}
