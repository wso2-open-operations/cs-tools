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
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/cloudclient"
)

// WSO2 Cloud's Directory API answers who an organization or a user is: an
// org's name and handle, a user's email. Its terms say not to store names,
// handles or emails but to look them up each time, so WSO2 Cloud requests keep
// only the target's id and the portal reads the rest here when it shows them.
// Each region has its own Directory API, token endpoint and secret, and
// answers 404 for an org or user of the other region.

var (
	// ErrDirectoryNotConnected: no Directory API is configured for the region
	// (or for any region).
	ErrDirectoryNotConnected = errors.New("wso2 cloud: the directory is not connected")
	// ErrDirectoryNotFound: no region asked knows the organization or user.
	ErrDirectoryNotFound = errors.New("wso2 cloud: not found in the directory")
	// ErrDirectoryBusy: the Directory API's rate limit (600 calls a minute for
	// every caller together) was reached.
	ErrDirectoryBusy = errors.New("wso2 cloud: the directory is busy")
	// ErrDirectoryAmbiguous: a handle matched more than one organization.
	ErrDirectoryAmbiguous = errors.New("wso2 cloud: the handle matches more than one organization")
)

// HandleRe is what the Directory API accepts as a handle to find, once
// lower-cased: 2 to 63 lower-case letters, digits and hyphens, starting with a
// letter or digit.
var HandleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

// DirectoryOrg is an organization as the Directory API describes it.
type DirectoryOrg struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Handle string `json:"handle"`
	Region string `json:"region"`
}

// DirectoryUser is a user's email as the Directory API gives it.
type DirectoryUser struct {
	ID             string `json:"id"`
	Email          string `json:"email"`
	OrganizationID string `json:"organizationId"`
	Region         string `json:"region"`
}

// Directory reads organizations and users from WSO2 Cloud. An empty region
// asks the regions this deployment reaches in turn, US first, and answers with
// the first that knows the id.
type Directory interface {
	Organization(ctx context.Context, region, orgID string) (DirectoryOrg, error)
	// OrganizationByHandle finds the one organization with this exact handle
	// (case ignored). There is no partial or name search.
	OrganizationByHandle(ctx context.Context, region, handle string) (DirectoryOrg, error)
	User(ctx context.Context, region, userID string) (DirectoryUser, error)
}

// Default Directory API paths (the guide's; PLG's CLOUD_API_*_PATH defaults).
const (
	directoryOrgPath       = "/orgs/{orgId}"
	directoryUserEmailPath = "/users/{userId}/email"
	directoryTimeout       = 10 * time.Second
)

type notConnectedDirectory struct{}

func (notConnectedDirectory) Organization(context.Context, string, string) (DirectoryOrg, error) {
	return DirectoryOrg{}, ErrDirectoryNotConnected
}

func (notConnectedDirectory) OrganizationByHandle(context.Context, string, string) (DirectoryOrg, error) {
	return DirectoryOrg{}, ErrDirectoryNotConnected
}

func (notConnectedDirectory) User(context.Context, string, string) (DirectoryUser, error) {
	return DirectoryUser{}, ErrDirectoryNotConnected
}

// dryRunDirectory answers every id with a sample name, for local stacks. Its
// sample organizations can also be found by handle; any other handle is not
// found.
type dryRunDirectory struct{}

var dryRunOrgs = []DirectoryOrg{
	{ID: "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01", Name: "Acme Corp", Handle: "acme", Region: "us"},
	{ID: "4b2d9e7c-0a3f-4e11-8c6d-7f5a2b9c1e02", Name: "Acme Corp (dev)", Handle: "acme-dev", Region: "us"},
	{ID: "9e8a7b6c-1d2e-4f30-a1b2-c3d4e5f60703", Name: "Globex", Handle: "globex", Region: "eu"},
	{ID: "2c3d4e5f-6a7b-4c8d-9e0f-1a2b3c4d5e04", Name: "Initech", Handle: "initech", Region: "us"},
}

// dryRunFind is the sample organization match finds, in the named region (any
// region when it is empty).
func dryRunFind(region string, match func(DirectoryOrg) bool) (DirectoryOrg, bool) {
	for _, o := range dryRunOrgs {
		if match(o) && (region == "" || strings.EqualFold(region, o.Region)) {
			return o, true
		}
	}
	return DirectoryOrg{}, false
}

func dryRunRegion(region string) string {
	if region == "" {
		return KnownRegions[0]
	}
	return strings.ToLower(region)
}

func shortID(id string) string {
	id = strings.ToLower(strings.ReplaceAll(id, "-", ""))
	if len(id) > 8 {
		id = id[:8]
	}
	return id
}

func (dryRunDirectory) Organization(_ context.Context, region, orgID string) (DirectoryOrg, error) {
	if o, ok := dryRunFind(region, func(o DirectoryOrg) bool { return strings.EqualFold(o.ID, orgID) }); ok {
		return o, nil
	}
	return DirectoryOrg{ID: orgID, Name: "Sample organization " + shortID(orgID), Handle: "sample-" + shortID(orgID), Region: dryRunRegion(region)}, nil
}

func (dryRunDirectory) OrganizationByHandle(_ context.Context, region, handle string) (DirectoryOrg, error) {
	if o, ok := dryRunFind(region, func(o DirectoryOrg) bool { return strings.EqualFold(o.Handle, handle) }); ok {
		return o, nil
	}
	return DirectoryOrg{}, ErrDirectoryNotFound
}

func (dryRunDirectory) User(_ context.Context, region, userID string) (DirectoryUser, error) {
	return DirectoryUser{ID: userID, Email: "user-" + shortID(userID) + "@example.com", Region: dryRunRegion(region)}, nil
}

// directoryLookup is the part of cloudclient.Client this package calls.
type directoryLookup interface {
	GetOrg(ctx context.Context, orgID string) (*cloudclient.Org, error)
	LookupOrg(ctx context.Context, handle string) (*cloudclient.Org, error)
	GetUserEmail(ctx context.Context, userID string) (*cloudclient.UserEmail, error)
}

// regionalDirectory holds one Directory API client per region that has one.
type regionalDirectory struct {
	regions []string
	clients map[string]directoryLookup
}

// regionsToAsk is the named region, or every region with a client, US first.
func (d regionalDirectory) regionsToAsk(region string) ([]string, error) {
	if region != "" {
		picked, err := PickRegion(region, d.regions)
		if err != nil {
			return nil, err
		}
		if d.clients[picked] == nil {
			return nil, ErrDirectoryNotConnected
		}
		return []string{picked}, nil
	}
	var out []string
	for _, r := range KnownRegions {
		if d.clients[r] != nil {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, ErrDirectoryNotConnected
	}
	return out, nil
}

// ask calls get in each region in turn until one knows the id. A 404 moves on
// to the next region; any other failure is kept and returned when no region
// knew it.
func ask[T any](d regionalDirectory, region string, get func(directoryLookup) (T, error)) (T, string, error) {
	var zero T
	regions, err := d.regionsToAsk(region)
	if err != nil {
		return zero, "", err
	}
	var failure error
	for _, r := range regions {
		out, err := get(d.clients[r])
		switch {
		case err == nil:
			return out, r, nil
		case errors.Is(err, cloudclient.ErrNotFound):
			continue
		case errors.Is(err, cloudclient.ErrRateLimited):
			failure = ErrDirectoryBusy
		case errors.Is(err, cloudclient.ErrAmbiguous):
			return zero, "", ErrDirectoryAmbiguous
		default:
			failure = fmt.Errorf("wso2 cloud directory (%s): %s", r, directoryCause(err))
		}
	}
	if failure != nil {
		return zero, "", failure
	}
	return zero, "", ErrDirectoryNotFound
}

// directoryCause is what may be logged about a failed Directory call. A
// transport error's text carries the request URL (the gateway's address and the
// id looked up), and a refused token's the token endpoint's answer, so those
// are named by kind; the client's own errors (a status, an unreadable reply)
// carry neither.
func directoryCause(err error) string {
	var token *oauth2.RetrieveError
	if errors.As(err, &token) {
		if token.Response != nil {
			return fmt.Sprintf("the token request was refused with status %d", token.Response.StatusCode)
		}
		return "the token request was refused"
	}
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "the request was cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "the request timed out"
	case errors.As(err, new(*url.Error)), netErr != nil:
		return "the request could not be made or its answer was lost"
	}
	return err.Error()
}

func (d regionalDirectory) Organization(ctx context.Context, region, orgID string) (DirectoryOrg, error) {
	org, r, err := ask(d, region, func(c directoryLookup) (*cloudclient.Org, error) { return c.GetOrg(ctx, orgID) })
	if err != nil {
		return DirectoryOrg{}, err
	}
	id := org.UUID
	if id == "" {
		id = orgID
	}
	return DirectoryOrg{ID: id, Name: org.FriendlyName, Handle: org.Handle, Region: r}, nil
}

// OrganizationByHandle asks each region in turn, US first: a handle is unique
// within a region, and a region answers 404 for an org of the other one.
func (d regionalDirectory) OrganizationByHandle(ctx context.Context, region, handle string) (DirectoryOrg, error) {
	org, r, err := ask(d, region, func(c directoryLookup) (*cloudclient.Org, error) { return c.LookupOrg(ctx, handle) })
	if err != nil {
		return DirectoryOrg{}, err
	}
	if org.UUID == "" {
		return DirectoryOrg{}, fmt.Errorf("wso2 cloud directory (%s): the lookup returned no organization id", r)
	}
	return DirectoryOrg{ID: org.UUID, Name: org.FriendlyName, Handle: org.Handle, Region: r}, nil
}

func (d regionalDirectory) User(ctx context.Context, region, userID string) (DirectoryUser, error) {
	u, r, err := ask(d, region, func(c directoryLookup) (*cloudclient.UserEmail, error) { return c.GetUserEmail(ctx, userID) })
	if err != nil {
		return DirectoryUser{}, err
	}
	id := u.UserUUID
	if id == "" {
		id = userID
	}
	return DirectoryUser{ID: id, Email: u.Email, OrganizationID: u.OrgUUID, Region: r}, nil
}

// directoryConfig is one region's Directory API settings.
type directoryConfig struct {
	BaseURL, TokenURL, ClientID, ClientSecret string
}

// regionDirectoryConfig reads a region's Directory API settings:
// WSO2_CLOUD_<REGION>_DIRECTORY_BASE_URL, else, when the deployment has a
// single region, CLOUD_API_BASE_URL (the URL PLG's reveal uses). The token URL
// is WSO2_CLOUD_<REGION>_DIRECTORY_TOKEN_URL, else CLOUD_API_TOKEN_URL with
// CLOUD_API_BASE_URL, else the region's billing token URL. The client is the
// region's billing client (its own, or CLOUD_API_CLIENT_*). ok is false when
// the region has no Directory API URL.
func regionDirectoryConfig(getenv func(string) string, region string, single bool, billing BillingConfig) (directoryConfig, bool) {
	prefix := "WSO2_CLOUD_" + strings.ToUpper(region) + "_"
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	cfg := directoryConfig{BaseURL: get(prefix + "DIRECTORY_BASE_URL"), TokenURL: get(prefix + "DIRECTORY_TOKEN_URL"),
		ClientID: billing.ClientID, ClientSecret: billing.ClientSecret}
	if cfg.BaseURL == "" && single {
		cfg.BaseURL = get("CLOUD_API_BASE_URL")
		if cfg.TokenURL == "" {
			cfg.TokenURL = get("CLOUD_API_TOKEN_URL")
		}
	}
	if cfg.BaseURL == "" {
		return directoryConfig{}, false
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = billing.TokenURL
	}
	return cfg, true
}

// newDirectoryClient builds one region's Directory API client. The token
// request carries the client secret, so the token endpoint's redirects are not
// followed, nor the API's (the token would go with them).
func newDirectoryClient(cfg directoryConfig, base *http.Client) (*cloudclient.Client, error) {
	baseURL, err := secureURL(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("the directory base URL %w", err)
	}
	if _, err := secureURL(cfg.TokenURL); err != nil {
		return nil, fmt.Errorf("the directory token URL %w", err)
	}
	plain := &http.Client{Timeout: directoryTimeout}
	if base != nil {
		copied := *base
		plain = &copied
	}
	plain.CheckRedirect = noRedirects
	cc := clientcredentials.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, TokenURL: cfg.TokenURL}
	tokenCtx := context.WithValue(context.Background(), oauth2.HTTPClient, plain)
	authed := oauth2.NewClient(tokenCtx, cc.TokenSource(tokenCtx))
	authed.Timeout = directoryTimeout
	authed.CheckRedirect = noRedirects
	return cloudclient.New(cloudclient.Config{
		BaseURL: baseURL.String(), OrgPath: directoryOrgPath, UserEmailPath: directoryUserEmailPath,
		Timeout: directoryTimeout, HTTPClient: authed,
	}), nil
}

// buildDirectory builds the Directory API clients of billing_api mode. A
// region with no Directory API URL has none (logged); it is not an error, as
// requests still work without names, but a customer upgrade's Salesforce link
// then fails until one is set.
func buildDirectory(getenv func(string) string, regions []string, billing map[string]BillingConfig) (regionalDirectory, error) {
	dir := regionalDirectory{regions: regions, clients: map[string]directoryLookup{}}
	for _, region := range regions {
		cfg, ok := regionDirectoryConfig(getenv, region, len(regions) == 1, billing[region])
		if !ok {
			slog.Warn("wso2 cloud: no Directory API for this region; org handles and user emails will not be shown",
				"region", region, "set", "WSO2_CLOUD_"+strings.ToUpper(region)+"_DIRECTORY_BASE_URL")
			continue
		}
		client, err := newDirectoryClient(cfg, nil)
		if err != nil {
			return regionalDirectory{}, fmt.Errorf("WSO2_CLOUD_%s_DIRECTORY_*: %w", strings.ToUpper(region), err)
		}
		dir.clients[region] = client
	}
	return dir, nil
}
