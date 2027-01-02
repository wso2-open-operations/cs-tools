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

package entity

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// tokenFetchTimeout is the HTTP client timeout for token-endpoint requests.
// Overridden in tests to keep them fast.
var tokenFetchTimeout = 10 * time.Second

type ctxKey string

const userIDTokenKey ctxKey = "x-user-id-token"        // #nosec G101 -- context map key, not a credential
const correlationIDKey ctxKey = "x-csm-correlation-id" // #nosec G101 -- context map key, not a credential

// hideSecurityCasesHeader asks entity-service to leave out the cases whose issue
// type is security or compliance. It only ever narrows.
const hideSecurityCasesHeader = "x-hide-security-cases"

const hideSecurityCasesKey ctxKey = "x-hide-security-cases"

// WithHideSecurityComplianceCases returns a copy of ctx that marks every entity
// request made with it as one for a user who may not see security and
// compliance cases. The client sends the header itself (callerHeaders), so no
// call site can forget it.
func WithHideSecurityComplianceCases(ctx context.Context) context.Context {
	return context.WithValue(ctx, hideSecurityCasesKey, true)
}

// callerHeaders adds the headers every entity request carries for the caller
// that the request's context decides, whichever method built the request.
type callerHeaders struct{ base http.RoundTripper }

func (t callerHeaders) RoundTrip(req *http.Request) (*http.Response, error) {
	if hide, _ := req.Context().Value(hideSecurityCasesKey).(bool); hide {
		req = req.Clone(req.Context())
		req.Header.Set(hideSecurityCasesHeader, "true")
	}
	return t.base.RoundTrip(req)
}

// userAgentHeader carries the end user's sanitized User-Agent to entity-service.
const userAgentHeader = "X-CSM-User-Agent"

// userAgentKey keys the end user's sanitized User-Agent in a context. It is
// forwarded to entity-service as X-CSM-User-Agent, never to another service.
const userAgentKey ctxKey = "x-csm-user-agent"

// WithUserIDToken returns a copy of ctx carrying the x-user-id-token value to
// be forwarded on every outgoing entity request.
func WithUserIDToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, userIDTokenKey, token)
}

// UserIDTokenFromContext returns the x-user-id-token this request arrived with,
// or "" when it carried none.
//
// Exported because PLG's entity client is a different package with context keys
// of its own, so it cannot read this one. Its middleware copies the value across
// — the same bridge ForwardCorrelationID already builds for the correlation id,
// and for the same reason: two packages, one concept, package-private keys.
func UserIDTokenFromContext(ctx context.Context) string {
	v, _ := ctx.Value(userIDTokenKey).(string)
	return v
}

// WithCorrelationID returns a copy of ctx carrying the correlation ID to be
// forwarded as X-CSM-Correlation-ID on every outgoing entity request.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationIDKey, id)
}

func correlationIDFromContext(ctx context.Context) string {
	v, _ := ctx.Value(correlationIDKey).(string)
	return v
}

// WithUserAgent returns a copy of ctx carrying the end user's sanitized
// User-Agent to be forwarded as X-CSM-User-Agent on every outgoing
// entity-service request. This backend's own requests carry a Go HTTP client
// User-Agent, so without it entity-service could not tell what the user used.
func WithUserAgent(ctx context.Context, ua string) context.Context {
	return context.WithValue(ctx, userAgentKey, ua)
}

func userAgentFromContext(ctx context.Context) string {
	v, _ := ctx.Value(userAgentKey).(string)
	return v
}

// CustomerEntityConfig holds the configuration for the customer entity service client.
type CustomerEntityConfig struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
	Scopes       []string
	// Timeout is the per-request timeout for calls to the entity service.
	// Zero selects defaultCustomerEntityTimeout.
	Timeout time.Duration
}

// defaultCustomerEntityTimeout is the entity-service call timeout used when
// CustomerEntityConfig.Timeout is unset. Raised from 25s to 60s so slow
// upstream calls are not cut off; matches the customer-portal backend. Keeping it shorter than the REST server write timeout is advisable
// so a clean error can be returned, but is not enforced.
const defaultCustomerEntityTimeout = 60 * time.Second

// CustomerEntityClient is an HTTP client for the customer entity service (this
// repo's entity-service, covering cases/accounts/projects/products/etc.),
// authenticated via the OAuth2 client credentials grant. Tokens are acquired
// and refreshed automatically; callers need not manage them.
type CustomerEntityClient struct {
	http *http.Client
	// streamHTTP shares http's OAuth2 transport but has no Timeout, which would
	// cut a streamed body; callers bound a streamed call with a context deadline.
	streamHTTP *http.Client
	// fileHTTP carries the attachment files. It has no total timeout (a 100 MiB
	// download on a slow link outlasts any fixed one); each file call is bounded by
	// a deadline its caller puts on the context. It signs in with the same token
	// source as http.
	fileHTTP *http.Client
	baseURL  string
}

// NewCustomerEntityClient constructs a CustomerEntityClient that authenticates
// against the customer entity service using the OAuth2 client credentials
// grant type, mirroring the Ballerina ClientCredentialsOauth2Config pattern in
// the customer-portal entity module.
func NewCustomerEntityClient(cfg CustomerEntityConfig) *CustomerEntityClient {
	cc := clientcredentials.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		TokenURL:     cfg.TokenURL,
		Scopes:       cfg.Scopes,
	}

	// TODO: wrap the base transport with a retry transport that retries on
	// HTTP 502, 503, and 504 (up to 3 attempts with a 2 s interval) to match
	// the retryConfig defined in the Ballerina entity client.
	tokenCtx := context.WithValue(context.Background(), oauth2.HTTPClient,
		&http.Client{Timeout: tokenFetchTimeout})
	httpClient := cc.Client(tokenCtx)
	httpClient.Transport = callerHeaders{base: httpClient.Transport}
	httpClient.Timeout = cfg.Timeout
	if httpClient.Timeout <= 0 {
		httpClient.Timeout = defaultCustomerEntityTimeout
	}

	streamClient := *httpClient
	streamClient.Timeout = 0

	// The OAuth2 helper copies the token fetch's own short timeout onto the client it
	// returns, so it is cleared here: it must not cut off a large file. (The token
	// fetch keeps it: that client is the one the token source was built with.)
	fileClient := cc.Client(tokenCtx)
	fileClient.Transport = callerHeaders{base: fileClient.Transport}
	fileClient.Timeout = 0

	return &CustomerEntityClient{
		http:       httpClient,
		streamHTTP: &streamClient,
		fileHTTP:   fileClient,
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
	}
}

// maxEntityErrBody caps how much of an entity-service error body is kept on
// apierror.Error.Body. The handler layer parses that excerpt as the
// {"code","message"} envelope to show the caller the real reason
// (upstreamErrorMessageStrict), so it must hold a whole envelope: at 256
// bytes a long validation message was cut mid-string, failed to parse, and
// reached the portal as the generic "Invalid request payload." instead.
const maxEntityErrBody = 4096

// Health calls the entity service's own dependency-free GET /health (served on
// its main port) and returns an error unless it answers 2xx. Used by the
// portal's aggregating dependency health check, never on the request path.
func (c *CustomerEntityClient) Health(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/health", nil)
	return err
}

// do executes an authenticated HTTP request against the entity service and
// returns the raw JSON response body. The caller owns the returned slice.
func (c *CustomerEntityClient) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	_, respBody, err := c.doStatus(ctx, method, path, body, "")
	return respBody, err
}

// doStatus is do for a caller that needs the upstream success status (200 vs
// 202) and may send an Idempotency-Key header (sent when non-empty).
func (c *CustomerEntityClient) doStatus(ctx context.Context, method, path string, body []byte, idempotencyKey string) (int, []byte, error) {
	var reqBody io.Reader
	if len(body) > 0 {
		reqBody = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
	if err != nil {
		return 0, nil, fmt.Errorf("entity: build request %s %s: %w", method, path, err)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if token := UserIDTokenFromContext(ctx); token != "" {
		req.Header.Set("x-user-id-token", token)
	}
	if id := correlationIDFromContext(ctx); id != "" {
		req.Header.Set("X-CSM-Correlation-ID", id)
	}
	if ua := userAgentFromContext(ctx); ua != "" {
		req.Header.Set(userAgentHeader, ua)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("entity: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("entity: read response body: %w", err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		excerpt := respBody
		if len(excerpt) > maxEntityErrBody {
			excerpt = excerpt[:maxEntityErrBody]
		}
		return resp.StatusCode, nil, &apierror.Error{StatusCode: resp.StatusCode, Body: string(excerpt), RetryAfter: resp.Header.Get("Retry-After")}
	}

	return resp.StatusCode, respBody, nil
}
