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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/cloudclient"
)

// fakeLookup answers as one region's Directory API would.
type fakeLookup struct {
	org   *cloudclient.Org
	email *cloudclient.UserEmail
	err   error
	calls int
}

func (f *fakeLookup) GetOrg(context.Context, string) (*cloudclient.Org, error) {
	f.calls++
	return f.org, f.err
}

func (f *fakeLookup) LookupOrg(context.Context, string) (*cloudclient.Org, error) {
	f.calls++
	return f.org, f.err
}

func (f *fakeLookup) GetUserEmail(context.Context, string) (*cloudclient.UserEmail, error) {
	f.calls++
	return f.email, f.err
}

func TestRegionalDirectory(t *testing.T) {
	const orgID = "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"
	t.Run("asks US first, moves on after a 404", func(t *testing.T) {
		us := &fakeLookup{err: cloudclient.ErrNotFound}
		eu := &fakeLookup{org: &cloudclient.Org{UUID: orgID, FriendlyName: "Acme", Handle: "acme"}}
		d := regionalDirectory{regions: []string{"eu", "us"}, clients: map[string]directoryLookup{"us": us, "eu": eu}}
		got, err := d.Organization(context.Background(), "", orgID)
		if err != nil || got != (DirectoryOrg{ID: orgID, Name: "Acme", Handle: "acme", Region: "eu"}) || us.calls != 1 {
			t.Fatalf("got %+v err %v us calls %d", got, err, us.calls)
		}
	})
	t.Run("a named region is the only one asked", func(t *testing.T) {
		us := &fakeLookup{org: &cloudclient.Org{Handle: "acme"}}
		eu := &fakeLookup{err: cloudclient.ErrNotFound}
		d := regionalDirectory{regions: []string{"us", "eu"}, clients: map[string]directoryLookup{"us": us, "eu": eu}}
		if _, err := d.Organization(context.Background(), "EU", orgID); !errors.Is(err, ErrDirectoryNotFound) || us.calls != 0 {
			t.Fatalf("err %v us calls %d", err, us.calls)
		}
		var re *RegionError
		if _, err := d.Organization(context.Background(), "ap", orgID); !errors.As(err, &re) {
			t.Fatalf("unknown region: %v", err)
		}
	})
	t.Run("the rate limit and other failures are not a not-found", func(t *testing.T) {
		d := regionalDirectory{regions: []string{"us"}, clients: map[string]directoryLookup{"us": &fakeLookup{err: cloudclient.ErrRateLimited}}}
		if _, err := d.User(context.Background(), "", orgID); !errors.Is(err, ErrDirectoryBusy) {
			t.Fatalf("busy: %v", err)
		}
		d.clients["us"] = &fakeLookup{err: errors.New("status 500")}
		if _, err := d.User(context.Background(), "", orgID); err == nil || errors.Is(err, ErrDirectoryNotFound) {
			t.Fatalf("failure: %v", err)
		}
	})
	t.Run("a region with no client is not connected", func(t *testing.T) {
		d := regionalDirectory{regions: []string{"us", "eu"}, clients: map[string]directoryLookup{"us": &fakeLookup{}}}
		if _, err := d.Organization(context.Background(), "eu", orgID); !errors.Is(err, ErrDirectoryNotConnected) {
			t.Fatalf("eu: %v", err)
		}
		d.clients = map[string]directoryLookup{}
		if _, err := d.Organization(context.Background(), "", orgID); !errors.Is(err, ErrDirectoryNotConnected) {
			t.Fatalf("none: %v", err)
		}
	})
	t.Run("a user's email", func(t *testing.T) {
		d := regionalDirectory{regions: []string{"us"}, clients: map[string]directoryLookup{"us": &fakeLookup{email: &cloudclient.UserEmail{UserUUID: orgID, OrgUUID: "o-1", Email: "jane@acme.com"}}}}
		got, err := d.User(context.Background(), "", orgID)
		if err != nil || got != (DirectoryUser{ID: orgID, Email: "jane@acme.com", OrganizationID: "o-1", Region: "us"}) {
			t.Fatalf("got %+v err %v", got, err)
		}
	})
}

func TestRegionDirectoryConfig(t *testing.T) {
	billing := BillingConfig{TokenURL: "https://idp.example/token", ClientID: "id", ClientSecret: "secret"}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	t.Run("the region's own URL wins", func(t *testing.T) {
		cfg, ok := regionDirectoryConfig(env(map[string]string{
			"WSO2_CLOUD_EU_DIRECTORY_BASE_URL": "https://eu.example/dir", "CLOUD_API_BASE_URL": "https://shared.example/dir",
		}), "eu", true, billing)
		if !ok || cfg.BaseURL != "https://eu.example/dir" || cfg.TokenURL != billing.TokenURL || cfg.ClientID != "id" {
			t.Fatalf("%+v %v", cfg, ok)
		}
	})
	t.Run("one region falls back to PLG's CLOUD_API settings", func(t *testing.T) {
		cfg, ok := regionDirectoryConfig(env(map[string]string{
			"CLOUD_API_BASE_URL": "https://shared.example/dir", "CLOUD_API_TOKEN_URL": "https://shared.example/token",
		}), "us", true, billing)
		if !ok || cfg.BaseURL != "https://shared.example/dir" || cfg.TokenURL != "https://shared.example/token" {
			t.Fatalf("%+v %v", cfg, ok)
		}
	})
	t.Run("with two regions CLOUD_API is not guessed for either", func(t *testing.T) {
		if _, ok := regionDirectoryConfig(env(map[string]string{"CLOUD_API_BASE_URL": "https://shared.example/dir"}), "eu", false, billing); ok {
			t.Fatal("used the shared URL for one of two regions")
		}
	})
}

func TestDirectoryClientCallsTheAPIWithAToken(t *testing.T) {
	const orgID = "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			// client_secret_basic, client_credentials, no resource.
			if u, p, ok := r.BasicAuth(); !ok || u != "id" || p != "secret" || r.FormValue("resource") != "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "token_type": "Bearer", "expires_in": 3600})
		case r.URL.Path == "/dir/orgs/"+orgID && r.Header.Get("Authorization") == "Bearer tok":
			_, _ = w.Write([]byte(`{"uuid":"` + orgID + `","friendlyName":"Acme","handle":"acme"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	client, err := newDirectoryClient(directoryConfig{BaseURL: base + "/dir", TokenURL: base + "/token", ClientID: "id", ClientSecret: "secret"}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	org, err := client.GetOrg(context.Background(), orgID)
	if err != nil || org.Handle != "acme" {
		t.Fatalf("org %+v err %v", org, err)
	}
	if _, err := newDirectoryClient(directoryConfig{BaseURL: "http://dir.example", TokenURL: base + "/token"}, nil); err == nil {
		t.Fatal("accepted a plain http directory URL")
	}
}

func TestFromEnvDirectory(t *testing.T) {
	conn, err := FromEnv(func(k string) string { return map[string]string{"WSO2_CLOUD_APPLY_MODE": "dry_run"}[k] })
	if err != nil {
		t.Fatal(err)
	}
	org, err := conn.Directory.Organization(context.Background(), "", "6B1F0C2E-8F6B")
	if err != nil || org.Handle != "sample-6b1f0c2e" || org.Region != "us" {
		t.Fatalf("dry run: %+v %v", org, err)
	}
	conn, _ = FromEnv(func(string) string { return "" })
	if _, err := conn.Directory.User(context.Background(), "", "x"); !errors.Is(err, ErrDirectoryNotConnected) {
		t.Fatalf("not connected: %v", err)
	}
}

func TestRegionalDirectory_OrganizationByHandle(t *testing.T) {
	const orgID = "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"
	t.Run("asks US first, then EU, and names the region that knew it", func(t *testing.T) {
		us := &fakeLookup{err: cloudclient.ErrNotFound}
		eu := &fakeLookup{org: &cloudclient.Org{UUID: orgID, FriendlyName: "Acme", Handle: "Acme"}}
		d := regionalDirectory{regions: []string{"us", "eu"}, clients: map[string]directoryLookup{"us": us, "eu": eu}}
		got, err := d.OrganizationByHandle(context.Background(), "", "acme")
		if err != nil || got != (DirectoryOrg{ID: orgID, Name: "Acme", Handle: "Acme", Region: "eu"}) || us.calls != 1 {
			t.Fatalf("got %+v err %v us calls %d", got, err, us.calls)
		}
	})
	t.Run("no region knows it", func(t *testing.T) {
		d := regionalDirectory{regions: []string{"us", "eu"}, clients: map[string]directoryLookup{
			"us": &fakeLookup{err: cloudclient.ErrNotFound}, "eu": &fakeLookup{err: cloudclient.ErrNotFound}}}
		if _, err := d.OrganizationByHandle(context.Background(), "", "acme"); !errors.Is(err, ErrDirectoryNotFound) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("an ambiguous handle stops the search", func(t *testing.T) {
		eu := &fakeLookup{org: &cloudclient.Org{UUID: orgID}}
		d := regionalDirectory{regions: []string{"us", "eu"}, clients: map[string]directoryLookup{
			"us": &fakeLookup{err: cloudclient.ErrAmbiguous}, "eu": eu}}
		if _, err := d.OrganizationByHandle(context.Background(), "", "acme"); !errors.Is(err, ErrDirectoryAmbiguous) || eu.calls != 0 {
			t.Fatalf("err %v eu calls %d", err, eu.calls)
		}
	})
	t.Run("an answer without an id is a failure, not an org", func(t *testing.T) {
		d := regionalDirectory{regions: []string{"us"}, clients: map[string]directoryLookup{"us": &fakeLookup{org: &cloudclient.Org{Handle: "acme"}}}}
		if _, err := d.OrganizationByHandle(context.Background(), "", "acme"); err == nil || errors.Is(err, ErrDirectoryNotFound) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("not connected", func(t *testing.T) {
		if _, err := (notConnectedDirectory{}).OrganizationByHandle(context.Background(), "", "acme"); !errors.Is(err, ErrDirectoryNotConnected) {
			t.Fatalf("err %v", err)
		}
	})
}

func TestDryRunDirectory_SampleOrganizations(t *testing.T) {
	d := dryRunDirectory{}
	got, err := d.OrganizationByHandle(context.Background(), "", "ACME-dev")
	if err != nil || got.Handle != "acme-dev" {
		t.Fatalf("got %+v err %v", got, err)
	}
	byID, err := d.Organization(context.Background(), "", got.ID)
	if err != nil || byID != got {
		t.Fatalf("by id %+v err %v", byID, err)
	}
	if _, err := d.OrganizationByHandle(context.Background(), "", "nobody"); !errors.Is(err, ErrDirectoryNotFound) {
		t.Fatalf("unknown handle: %v", err)
	}
	if _, err := d.OrganizationByHandle(context.Background(), "us", "globex"); !errors.Is(err, ErrDirectoryNotFound) {
		t.Fatalf("globex is in eu: %v", err)
	}
	if other, _ := d.Organization(context.Background(), "", "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"); other.Handle != "sample-6b1f0c2e" {
		t.Fatalf("any other id still gets a sample name: %+v", other)
	}
}

func TestHandleRe(t *testing.T) {
	for h, want := range map[string]bool{
		"ac": true, "acme-corp": true, "9lives": true, strings.Repeat("a", 63): true,
		"a": false, "-acme": false, "Acme": false, "acme_corp": false, "acme corp": false, strings.Repeat("a", 64): false,
	} {
		if HandleRe.MatchString(h) != want {
			t.Errorf("%q: want %v", h, want)
		}
	}
}

// A failed Directory call's error is logged, so it must not carry the address,
// the id looked up or the token endpoint's answer.
func TestRegionalDirectory_ErrorsAreSafeToLog(t *testing.T) {
	const userID = "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"
	lookup := func(t *testing.T, tokenURL, baseURL string) string {
		t.Helper()
		client, err := newDirectoryClient(directoryConfig{BaseURL: baseURL, TokenURL: tokenURL, ClientID: "id", ClientSecret: "test-value"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		d := regionalDirectory{regions: []string{"us"}, clients: map[string]directoryLookup{"us": client}}
		_, err = d.User(context.Background(), "", userID)
		if err == nil {
			t.Fatal("no error")
		}
		for _, leaked := range []string{userID, "127.0.0.1", "http://", "private detail"} {
			if strings.Contains(err.Error(), leaked) {
				t.Errorf("the error carries %q: %v", leaked, err)
			}
		}
		return err.Error()
	}
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer token.Close()
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"invalid_client","error_description":"private detail"}`, http.StatusUnauthorized)
	}))
	defer refusing.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer failing.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	if got := lookup(t, token.URL, gone.URL); !strings.Contains(got, "could not be made") {
		t.Errorf("unreachable: %s", got)
	}
	if got := lookup(t, refusing.URL, failing.URL); !strings.Contains(got, "refused with status 401") {
		t.Errorf("token refused: %s", got)
	}
	if got := lookup(t, token.URL, failing.URL); !strings.Contains(got, "status 500") {
		t.Errorf("a status is still named: %s", got)
	}
}
