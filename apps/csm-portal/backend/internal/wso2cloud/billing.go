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

package wso2cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// DefaultBillingResource is the billing resource server a token is requested
// for (the token request's resource parameter).
const DefaultBillingResource = "urn:wso2:cloud:billing"

// DefaultBillingScopes are the scopes the CSM portal needs: read the
// organization's subscriptions, billing accounts, AI credit usage and
// overrides, create a wire billing account, update a subscription (an
// upgrade), and create an override (an AI credit raise).
var DefaultBillingScopes = []string{
	"billing-admin:organizations:read",
	"billing-admin:billing-accounts:create",
	"billing-admin:subscriptions:update",
	"billing-admin:entitlement-overrides:manage",
}

// billingTimeout bounds one call to the billing admin API (token included).
const billingTimeout = 20 * time.Second

// maxErrorMessage caps how much of WSO2 Cloud's error text is kept.
const maxErrorMessage = 500

// BillingConfig is how to reach WSO2 Cloud's billing admin API
// (base path /admin/api/v1). Everything about the token is in this struct and
// NewBillingClient.
type BillingConfig struct {
	// BaseURL ends at /admin/api/v1, e.g. https://<host>/admin/api/v1.
	BaseURL string
	// TokenURL, ClientID and ClientSecret are the platform IdP's
	// client_credentials app of the CSM portal (CSM_PORTAL).
	TokenURL     string
	ClientID     string
	ClientSecret string
	// Scopes requested with the token; empty for DefaultBillingScopes. The
	// IdP drops any scope the app's role does not grant.
	Scopes []string
	// Resource is sent as the token request's resource; empty for
	// DefaultBillingResource.
	Resource string
	// HTTPClient makes the API calls; nil for a default one. Tests set it.
	HTTPClient *http.Client
}

// BillingClient calls WSO2 Cloud's billing admin API with a client_credentials
// token. Every call it makes, reads included, is recorded in WSO2 Cloud's
// billing audit log against the acting user in its context (WithActingUser).
type BillingClient struct {
	baseURL string
	http    *http.Client
	tokens  *billingTokens
}

// billingTokens hands out the client_credentials token, fetching a new one only
// when the cached one has expired. Callers queue for a refresh on a channel, not a
// mutex, so a caller whose context ends stops waiting; the refresh itself runs on
// the caller's context, so it is inside that caller's deadline too.
type billingTokens struct {
	cfg    clientcredentials.Config
	client *http.Client
	sem    chan struct{}
	tok    *oauth2.Token
}

func (t *billingTokens) token(ctx context.Context) (*oauth2.Token, error) {
	select {
	case t.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-t.sem }()
	if t.tok.Valid() {
		return t.tok, nil
	}
	tok, err := t.cfg.Token(context.WithValue(ctx, oauth2.HTTPClient, t.client))
	if err != nil {
		return nil, err
	}
	t.tok = tok
	return tok, nil
}

// NewBillingClient checks cfg and returns a client. The token is fetched on the
// first call and refreshed when it expires.
func NewBillingClient(cfg BillingConfig) (*BillingClient, error) {
	var missing []string
	for name, v := range map[string]string{
		"base URL": cfg.BaseURL, "token URL": cfg.TokenURL, "client ID": cfg.ClientID, "client secret": cfg.ClientSecret,
	} {
		if strings.TrimSpace(v) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the billing API client needs a %s", strings.Join(sortedStrings(missing), ", "))
	}
	base, err := secureURL(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("the billing API base URL %w", err)
	}
	if _, err := secureURL(cfg.TokenURL); err != nil {
		return nil, fmt.Errorf("the billing API token URL %w", err)
	}
	resource := cfg.Resource
	if resource == "" {
		resource = DefaultBillingResource
	}
	scopes := cfg.Scopes
	if len(scopes) == 0 {
		scopes = DefaultBillingScopes
	}
	// The token request carries the client secret (Authorization: Basic), which Go copies to a same-host
	// redirect, plain http included, so the token endpoint's redirects are not followed.
	plain := &http.Client{Timeout: billingTimeout}
	if cfg.HTTPClient != nil {
		copied := *cfg.HTTPClient
		plain = &copied
	}
	plain.CheckRedirect = noRedirects
	cc := clientcredentials.Config{
		ClientID:       cfg.ClientID,
		ClientSecret:   cfg.ClientSecret,
		TokenURL:       cfg.TokenURL,
		Scopes:         scopes,
		EndpointParams: url.Values{"resource": {resource}},
		// Basic auth, as WSO2 Cloud's token endpoint takes it. Left to auto-detect, a refused first try
		// would make oauth2 try again with the secret in the body: two exchanges for one token.
		AuthStyle: oauth2.AuthStyleInHeader,
	}
	// The token is set on each request by call, so a redirect is never followed: it must not reach
	// wherever a redirect points.
	api := &http.Client{Timeout: billingTimeout}
	if cfg.HTTPClient != nil {
		copied := *cfg.HTTPClient
		api = &copied
	}
	api.CheckRedirect = noRedirects
	tokens := &billingTokens{cfg: cc, client: plain, sem: make(chan struct{}, 1)}
	return &BillingClient{baseURL: base.String(), http: api, tokens: tokens}, nil
}

// noRedirects stops a client at the first redirect and hands back that response.
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// secureURL parses raw and refuses anything but https, because the client
// secret and the access token travel to these URLs. Plain http is allowed only
// for a loopback host (localhost, 127.0.0.0/8, ::1), for local stacks and tests.
func secureURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, errors.New("must be an https URL")
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return u, nil
		}
		return nil, errors.New("must be an https URL (http is allowed only for localhost)")
	default:
		return nil, errors.New("must be an https URL")
	}
}

// APIError is a 4xx from WSO2 Cloud: it refused the call. Message is WSO2
// Cloud's own reason, cut to a readable length.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("WSO2 Cloud refused the call (%d): %s", e.Status, e.Message)
}

// ErrNotAuthorized is returned when WSO2 Cloud rejects the CSM backend's token
// (401) or the token lacks the operation's scope (403).
var ErrNotAuthorized = errors.New("WSO2 Cloud did not authorize the CSM backend for this call")

// ErrBillingUnavailable is a 503 from the billing admin API: it could not
// write its audit row, so it did nothing. Trying again later is safe.
var ErrBillingUnavailable = errors.New("WSO2 Cloud billing is unavailable")

// ErrOutcomeUnknown is returned when a write (POST, PATCH) may have reached WSO2
// Cloud but no clear answer came back: the connection broke after sending, the
// answer was cut short, or a 5xx other than 503. The change may have been made, so
// it must not be treated as refused; repeating it is safe (an upgrade reuses the
// billing account and a plan already set is not changed again).
var ErrOutcomeUnknown = errors.New("WSO2 Cloud may have made the change, but its answer was lost")

// neverSent reports a transport error that happened before the request could
// reach WSO2 Cloud: the address could not be resolved or the connection was not
// opened.
func neverSent(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// Subscription is one product subscription of an organization, as the CSM
// portal shows it.
type Subscription struct {
	ID       string `json:"id"`
	Product  string `json:"product"`
	PlanCode string `json:"planCode"`
	Status   string `json:"status"`
	TrialEnd string `json:"trialEnd,omitempty"`
	// BillingAccountID is the billing account the subscription is billed to,
	// when WSO2 Cloud says. Used to pick a wire account; not shown.
	BillingAccountID string `json:"-"`
}

// ListSubscriptions returns the organization's subscriptions
// (GET /organizations/{org_id}/subscriptions, scope
// billing-admin:organizations:read).
func (c *BillingClient) ListSubscriptions(ctx context.Context, orgID string) ([]Subscription, error) {
	var raw json.RawMessage
	if err := c.call(ctx, http.MethodGet, "/organizations/"+url.PathEscape(orgID)+"/subscriptions", nil, &raw); err != nil {
		return nil, err
	}
	return parseSubscriptions(raw)
}

// BillingAccount is one of an organization's billing accounts.
type BillingAccount struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	Status  string `json:"status"`
}

// ListBillingAccounts returns the organization's billing accounts
// (GET /organizations/{org_id}/billing-accounts, scope
// billing-admin:organizations:read).
func (c *BillingClient) ListBillingAccounts(ctx context.Context, orgID string) ([]BillingAccount, error) {
	var raw json.RawMessage
	if err := c.call(ctx, http.MethodGet, "/organizations/"+url.PathEscape(orgID)+"/billing-accounts", nil, &raw); err != nil {
		return nil, err
	}
	var accounts []BillingAccount
	if err := unwrapList(raw, &accounts); err != nil {
		return nil, fmt.Errorf("decode billing accounts: %w", err)
	}
	return accounts, nil
}

// CreateBillingAccount creates a wire-transfer billing account for the
// organization and returns its id (POST /organizations/{org_id}/billing-accounts
// with {"channel":"wire"}, scope billing-admin:billing-accounts:create).
func (c *BillingClient) CreateBillingAccount(ctx context.Context, orgID string) (string, error) {
	body := map[string]any{"channel": "wire"}
	var out struct {
		ID string `json:"id"`
	}
	if err := c.call(ctx, http.MethodPost, "/organizations/"+url.PathEscape(orgID)+"/billing-accounts", body, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ID) == "" {
		return "", errors.New("WSO2 Cloud created a billing account but returned no id")
	}
	return out.ID, nil
}

// BillingPeriodMonthly is the billing period of every Enterprise upgrade.
// It is how often WSO2 Cloud invoices and resets usage, whatever the
// contract's length.
const BillingPeriodMonthly = "monthly"

// SubscriptionUpdate is the body of an Enterprise upgrade. notify_customer is
// always false: customers are not emailed from here. ContractEnd is the last
// day of the contract (YYYY-MM-DD); left out, WSO2 Cloud runs the term one
// year from today.
type SubscriptionUpdate struct {
	PlanCode         string `json:"plan_code"`
	BillingAccountID string `json:"billing_account_id"`
	BillingPeriod    string `json:"billing_period"`
	NotifyCustomer   bool   `json:"notify_customer"`
	ContractEnd      string `json:"contract_end,omitempty"`
	Notes            string `json:"notes,omitempty"`
}

// UpdateSubscription moves a subscription to an Enterprise plan billed by the
// given wire account and makes it active
// (PATCH /organizations/{org_id}/subscriptions/{subscription_id}, scope
// billing-admin:subscriptions:update). WSO2 Cloud answers 409 when the plan
// change is refused (usage over the plan's limits, a linked product, a change
// that has to wait for the period end).
func (c *BillingClient) UpdateSubscription(ctx context.Context, orgID, subscriptionID string, update SubscriptionUpdate) error {
	path := "/organizations/" + url.PathEscape(orgID) + "/subscriptions/" + url.PathEscape(subscriptionID)
	return c.call(ctx, http.MethodPatch, path, update, nil)
}

// ContractUpdate sets the contract end of a subscription already on an
// Enterprise plan billed by wire (the guide's "extend a contract").
type ContractUpdate struct {
	ContractEnd string `json:"contract_end"`
	Notes       string `json:"notes,omitempty"`
}

// UpdateContract sets a subscription's contract end
// (PATCH /organizations/{org_id}/subscriptions/{subscription_id}, scope
// billing-admin:subscriptions:update).
func (c *BillingClient) UpdateContract(ctx context.Context, orgID, subscriptionID string, update ContractUpdate) error {
	path := "/organizations/" + url.PathEscape(orgID) + "/subscriptions/" + url.PathEscape(subscriptionID)
	return c.call(ctx, http.MethodPatch, path, update, nil)
}

func (c *BillingClient) call(ctx context.Context, method, path string, body, out any) error {
	// One deadline for the token and the call together.
	ctx, cancel := context.WithTimeout(ctx, billingTimeout)
	defer cancel()
	actor, err := ActingUser(ctx)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s %s: %w", method, path, err)
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build %s %s: %w", method, path, err)
	}
	// The token is fetched first, so a token failure means nothing was sent. Its
	// error never carries the secret.
	tok, err := c.tokens.token(ctx)
	if err != nil {
		return fmt.Errorf("%s %s: get a token: %w", method, path, err)
	}
	tok.SetAuthHeader(req)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Acting-User", actor)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// A write that may have reached WSO2 Cloud and then failed may have been made:
	// it is reported as ErrOutcomeUnknown, never as a refusal, so the caller keeps
	// its claim instead of treating the change as not made.
	write := method != http.MethodGet
	resp, err := c.http.Do(req)
	if err != nil {
		if write && !neverSent(err) {
			return fmt.Errorf("%s %s: %w: %w", method, path, ErrOutcomeUnknown, err)
		}
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		// A refusal is a refusal even when its body is cut short; any other answer to a write is not known.
		refused := resp.StatusCode >= 400 && resp.StatusCode < 500 || resp.StatusCode == http.StatusServiceUnavailable
		if write && !refused {
			return fmt.Errorf("read %s %s: %w: %w", method, path, ErrOutcomeUnknown, err)
		}
		return fmt.Errorf("read %s %s: %w", method, path, err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%s %s: %d: %w", method, path, resp.StatusCode, ErrNotAuthorized)
	case resp.StatusCode == http.StatusServiceUnavailable:
		return fmt.Errorf("%s %s: %w", method, path, ErrBillingUnavailable)
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return &APIError{Status: resp.StatusCode, Message: errorMessage(data, resp.StatusCode)}
	case resp.StatusCode >= 500 && write:
		// 503 (above) is billing saying it did nothing; any other 5xx (a gateway timeout, an error
		// after the change) does not say whether the change was made.
		return fmt.Errorf("%s %s: WSO2 Cloud answered %d: %w", method, path, resp.StatusCode, ErrOutcomeUnknown)
	case resp.StatusCode >= 300:
		return fmt.Errorf("%s %s: WSO2 Cloud answered %d", method, path, resp.StatusCode)
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode %s %s: %w", method, path, err)
	}
	return nil
}

// errorMessage picks WSO2 Cloud's reason out of an error body: the first of
// message, detail, description, error_description or error that is text, else
// the status text.
func errorMessage(data []byte, status int) string {
	var body map[string]any
	if json.Unmarshal(data, &body) == nil {
		for _, key := range []string{"message", "detail", "description", "error_description", "error"} {
			if s, ok := body[key].(string); ok && strings.TrimSpace(s) != "" {
				return truncate(strings.TrimSpace(s))
			}
		}
	}
	return http.StatusText(status)
}

func truncate(s string) string {
	if r := []rune(s); len(r) > maxErrorMessage {
		return string(r[:maxErrorMessage]) + "…"
	}
	return s
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
