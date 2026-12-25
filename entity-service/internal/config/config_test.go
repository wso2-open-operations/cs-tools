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

package config

import (
	"bytes"
	"log/slog"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// baseValidConfig returns a minimally valid postgres-backed Config so each
// test only needs to override the field(s) under test.
func baseValidConfig() Config {
	return Config{
		DBUser:     "user",
		DBPassword: "password",
		DBName:     "db",
		// Both ports carry their real defaults: Load always populates them,
		// and Validate rejects the two being equal — which a zero-value
		// Config would be.
		ServerPort: "8080",
		HealthPort: "8081",
		// Token validation is always on (no config flag disables it), so
		// these three are as mandatory to a valid Config as the DB settings
		// above — see TestConfig_Validate_Auth for the dedicated tests.
		AuthIssuer:             "https://api.asgardeo.io/t/x/oauth2/token",
		AuthJWKSURL:            "https://api.asgardeo.io/t/x/oauth2/jwks",
		AuthUserTokenAudiences: []string{"spa"},
		// Timeouts carry their real defaults for the same reason: Load always
		// populates them and Validate rejects non-positive values.
		ServerReadTimeout:     DefaultServerReadTimeout,
		ServerWriteTimeout:    DefaultServerWriteTimeout,
		RequestTimeout:        DefaultRequestTimeout,
		UpstreamClientTimeout: DefaultUpstreamClientTimeout,
	}
}

func TestConfig_Validate_BaseConfigIsValid(t *testing.T) {
	c := baseValidConfig()
	if err := c.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestConfig_Validate_EventHubAllOrNothing verifies EVENT_HUB_BROKER/
// EVENT_HUB_CONNECTION_STRING/EVENT_HUB_TOPIC must be set together or not at
// all — a partial set would let routes.go construct EventPublisherService
// with an empty connection string or topic, so every publish attempt would
// fail silently while the deployment otherwise looks healthy.
func TestConfig_Validate_EventHubAllOrNothing(t *testing.T) {
	tests := []struct {
		name          string
		broker        string
		connectionStr string
		topic         string
		wantErr       bool
	}{
		{name: "none set", wantErr: false},
		{name: "all three set", broker: "b", connectionStr: "c", topic: "t", wantErr: false},
		{name: "only broker", broker: "b", wantErr: true},
		{name: "only connection string", connectionStr: "c", wantErr: true},
		{name: "only topic", topic: "t", wantErr: true},
		{name: "broker and connection string, missing topic", broker: "b", connectionStr: "c", wantErr: true},
		{name: "broker and topic, missing connection string", broker: "b", topic: "t", wantErr: true},
		{name: "connection string and topic, missing broker", connectionStr: "c", topic: "t", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			c.EventHubBroker = tt.broker
			c.EventHubConnectionString = tt.connectionStr
			c.EventHubTopic = tt.topic

			err := c.Validate()
			if tt.wantErr && err == nil {
				t.Error("Validate() = nil, want an error for a partial Event Hub configuration")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestConfig_Validate_SalesEntityAllOrNothing(t *testing.T) {
	tests := []struct {
		name         string
		baseURL      string
		tokenURL     string
		clientID     string
		clientSecret string
		scopes       string
		wantErr      bool
	}{
		{name: "none set", wantErr: false},
		{name: "all four set", baseURL: "b", tokenURL: "t", clientID: "c", clientSecret: "s", wantErr: false},
		{name: "four plus scopes", baseURL: "b", tokenURL: "t", clientID: "c", clientSecret: "s", scopes: "x", wantErr: false},
		{name: "only scopes", scopes: "x", wantErr: true},
		{name: "only base URL", baseURL: "b", wantErr: true},
		{name: "only token URL", tokenURL: "t", wantErr: true},
		{name: "only client ID", clientID: "c", wantErr: true},
		{name: "missing client secret", baseURL: "b", tokenURL: "t", clientID: "c", wantErr: true},
		{name: "missing base URL", tokenURL: "t", clientID: "c", clientSecret: "s", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			c.SalesEntityBaseURL = tt.baseURL
			c.SalesEntityTokenURL = tt.tokenURL
			c.SalesEntityClientID = tt.clientID
			c.SalesEntityClientSecret = tt.clientSecret
			c.SalesEntityScopes = tt.scopes

			err := c.Validate()
			if tt.wantErr && err == nil {
				t.Error("Validate() = nil, want an error for a partial sales-entity configuration")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestConfig_SalesEntityConfigured(t *testing.T) {
	c := baseValidConfig()
	if c.SalesEntityConfigured() {
		t.Fatal("SalesEntityConfigured() = true, want false when unset")
	}
	c.SalesEntityBaseURL = "b"
	c.SalesEntityTokenURL = "t"
	c.SalesEntityClientID = "c"
	c.SalesEntityClientSecret = "s"
	if !c.SalesEntityConfigured() {
		t.Fatal("SalesEntityConfigured() = false, want true when all four are set")
	}
}

func TestConfig_Validate_RequiresDBFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(c *Config)
	}{
		{"missing DBUser", func(c *Config) { c.DBUser = "" }},
		{"missing DBPassword", func(c *Config) { c.DBPassword = "" }},
		{"missing DBName", func(c *Config) { c.DBName = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			tt.mutate(&c)
			if err := c.Validate(); err == nil {
				t.Errorf("Validate() = nil, want an error when %s", tt.name)
			}
		})
	}
}

func TestConfig_Validate_RejectsPortsThatResolveToTheSameNumber(t *testing.T) {
	// A string comparison would wave "8080"/"08080" through: different
	// strings, same TCP port, so both listeners race for one port and the
	// process ends up half dead.
	c := baseValidConfig()
	c.ServerPort = "8080"
	c.HealthPort = "08080"
	if err := c.Validate(); err == nil {
		t.Error("Validate() = nil, want an error when the two ports resolve to the same number")
	}
}

func TestConfig_Validate_RejectsUnbindablePort(t *testing.T) {
	// Caught here, naming the offending variable, rather than at
	// ListenAndServe time inside a goroutine.
	for _, port := range []string{"99999", "not-a-port", "-1"} {
		t.Run(port, func(t *testing.T) {
			c := baseValidConfig()
			c.HealthPort = port
			if err := c.Validate(); err == nil {
				t.Errorf("Validate() = nil, want an error for HEALTH_PORT %q", port)
			}
		})
	}
}

func TestConfig_Validate_RejectsHealthPortCollidingWithServerPort(t *testing.T) {
	// The health listener is a separate server precisely so only its own
	// routes are reachable at public visibility. Sharing a port would mean
	// the second ListenAndServe fails with "address already in use" after
	// the first is already serving — the process stays up with one of the
	// two ports simply dead, which is exactly the kind of failure the
	// health endpoint is meant to surface rather than suffer from.
	c := baseValidConfig()
	c.HealthPort = c.ServerPort
	if err := c.Validate(); err == nil {
		t.Error("Validate() = nil, want an error when HEALTH_PORT equals SERVER_PORT")
	}
}

func TestParseInternalClientIDs(t *testing.T) {
	got := ParseInternalClientIDs(" csm-portal , csm-integration ,")
	if len(got) != 2 || !got["csm-portal"] || !got["csm-integration"] {
		t.Fatalf("got %v", got)
	}
	if got := ParseInternalClientIDs(""); len(got) != 0 {
		t.Fatalf("empty must be a valid empty set, got %v", got)
	}
	// A client id absent from the set is simply not internal -- there is no
	// error case here (unlike the old clientId=role grammar): any non-empty,
	// trimmed entry is a valid client id.
	if got := ParseInternalClientIDs("a,,b"); len(got) != 2 || !got["a"] || !got["b"] {
		t.Errorf("blank entries between commas should just be skipped, got %v", got)
	}
}

// TestConfig_Validate_CSMPortalBackendClientIDAndDomainAllOrNothing pins the pairing
// requirement: CSM_PORTAL_BACKEND_CLIENT_ID and CSM_PORTAL_USER_DOMAIN are only
// meaningful together (ResolveScope's domain check needs both), so a
// deployment setting only one almost certainly meant to set both.
func TestConfig_Validate_CSMPortalBackendClientIDAndDomainAllOrNothing(t *testing.T) {
	c := baseValidConfig()
	c.CSMPortalBackendClientID = "csm-portal"
	if err := c.Validate(); err == nil {
		t.Error("CSMPortalBackendClientID with no CSMPortalUserDomain: want an error, got nil")
	}

	c = baseValidConfig()
	c.CSMPortalUserDomain = "wso2.com"
	if err := c.Validate(); err == nil {
		t.Error("CSMPortalUserDomain with no CSMPortalBackendClientID: want an error, got nil")
	}

	c = baseValidConfig()
	c.CSMPortalBackendClientID = "csm-portal"
	c.CSMPortalUserDomain = "wso2.com"
	if err := c.Validate(); err != nil {
		t.Errorf("both set together: unexpected error: %v", err)
	}
}

// TestConfig_Validate_RejectsSameClientIDForCSMAndCustomerPortal pins the
// guard against the one config value that can't be resolved by ResolveScope's
// own ordering: CSMPortalBackendClientID and CustomerPortalBackendClientID being equal would
// mean a single client id is both "unrestricted given a matching domain" and
// "never unrestricted, full stop" at once -- a copy-paste mistake, not a
// valid deployment.
func TestConfig_Validate_RejectsSameClientIDForCSMAndCustomerPortal(t *testing.T) {
	c := baseValidConfig()
	c.CSMPortalBackendClientID = "shared-id"
	c.CSMPortalUserDomain = "wso2.com"
	c.CustomerPortalBackendClientID = "shared-id"
	if err := c.Validate(); err == nil {
		t.Error("CSMPortalBackendClientID == CustomerPortalBackendClientID: want an error, got nil")
	}
}

// TestConfig_Validate_DistinctCSMAndCustomerPortalBackendClientIDsAreValid guards
// against the above check being too broad and rejecting the normal case.
func TestConfig_Validate_DistinctCSMAndCustomerPortalBackendClientIDsAreValid(t *testing.T) {
	c := baseValidConfig()
	c.CSMPortalBackendClientID = "csm-portal"
	c.CSMPortalUserDomain = "wso2.com"
	c.CustomerPortalBackendClientID = "customer-portal"
	if err := c.Validate(); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestLoad_CSMPortalUserDomain pins CSM_PORTAL_USER_DOMAIN's one bit of
// normalization: a value typed with a leading "@" (an easy mistake, since
// email addresses are usually written that way) is accepted the same as one
// without, so isCSMPortalUserDomain's own "@"+domain suffix match is never
// built from a doubled "@@".
func TestLoad_CSMPortalUserDomain(t *testing.T) {
	t.Setenv("CSM_PORTAL_USER_DOMAIN", "@wso2.com")
	if got := Load().CSMPortalUserDomain; got != "wso2.com" {
		t.Errorf("CSMPortalUserDomain = %q, want %q (leading @ stripped)", got, "wso2.com")
	}

	t.Setenv("CSM_PORTAL_USER_DOMAIN", "wso2.com")
	if got := Load().CSMPortalUserDomain; got != "wso2.com" {
		t.Errorf("CSMPortalUserDomain = %q, want %q (unchanged)", got, "wso2.com")
	}
}

// The ABT case alert fields on case events are off unless exactly "true",
// so entity-service can deploy before csm-notification-service.
func TestLoad_CaseEventsABTFields(t *testing.T) {
	for v, want := range map[string]bool{"": false, "false": false, "1": false, "true": true, " TRUE ": true} {
		t.Setenv("CASE_EVENTS_ABT_FIELDS_ENABLED", v)
		if got := Load().CaseEventsABTFields; got != want {
			t.Errorf("CASE_EVENTS_ABT_FIELDS_ENABLED=%q: CaseEventsABTFields = %v, want %v", v, got, want)
		}
	}
}

// TestLoad_M2MClientIDsFieldName guards against M2M_CLIENT_IDS silently
// going unread after the AUTH_INTERNAL_CLIENT_IDS rename -- a stale env var
// name here would leave every M2M caller unexpectedly unauthorized.
func TestLoad_M2MClientIDsFieldName(t *testing.T) {
	t.Setenv("M2M_CLIENT_IDS", "svc-a,svc-b")
	got := Load().M2MClientIDs
	if !got["svc-a"] || !got["svc-b"] || len(got) != 2 {
		t.Errorf("M2MClientIDs = %v, want {svc-a, svc-b}", got)
	}
}

// TestLoad_CSMMigrationPortalWritesEnabled pins the kill switch's parsing:
// only the exact string "true" turns the portal membership writes on, so a
// typo, a "1", or a "TRUE" leaves them off rather than half-enabling a write
// path that touches Salesforce.
func TestLoad_CSMMigrationPortalWritesEnabled(t *testing.T) {
	for value, want := range map[string]bool{
		"true": true, "TRUE": true, "1": true, "": true, "false": false, "FALSE": false, " false ": false,
	} {
		t.Setenv("CSM_MIGRATION_PORTAL_WRITES_ENABLED", value)
		if got := Load().CSMMigrationPortalWritesEnabled; got != want {
			t.Errorf("CSM_MIGRATION_PORTAL_WRITES_ENABLED=%q -> %v, want %v", value, got, want)
		}
	}
}

// TestLoad_CSMSLAEngineEnabled pins envFlagOn's own semantics for the
// CSM-native SLA engine's toggle: default true (unset, or anything but a
// case/whitespace-insensitive "false"), so the engine runs on every data
// source unless a deployment explicitly opts out.
func TestLoad_CSMSLAEngineEnabled(t *testing.T) {
	for value, want := range map[string]bool{
		"true": true, "TRUE": true, "1": true, "": true, "false": false, "FALSE": false, " false ": false,
	} {
		t.Setenv("CSM_SLA_ENGINE_ENABLED", value)
		if got := Load().CSMSLAEngineEnabled; got != want {
			t.Errorf("CSM_SLA_ENGINE_ENABLED=%q -> %v, want %v", value, got, want)
		}
	}
}

// TestLoad_CSMMigrationMembershipRegistrationEnabled pins the same parse for
// the registration kill switch. It gates POST /users/me/memberships/register,
// which clears a contact's Salesforce lockout and flips the membership to
// REGISTERED, so a "TRUE" or a "1" must leave the route unregistered rather
// than half-enabling a path that writes to Salesforce.
func TestLoad_CSMMigrationMembershipRegistrationEnabled(t *testing.T) {
	for value, want := range map[string]bool{
		"true": true, "TRUE": true, "1": true, "": true, "false": false, "FALSE": false, " false ": false,
	} {
		t.Setenv("CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED", value)
		if got := Load().CSMMigrationMembershipRegistrationEnabled; got != want {
			t.Errorf("CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED=%q -> %v, want %v", value, got, want)
		}
	}
}

// TestConfig_HasPortalMembershipWrites covers the whole gate, not just the
// flag: the writes are a Postgres transaction whose other half is a
// Salesforce call, so both the data source and a complete
// sales-entity-service connection are part of it.
func TestConfig_HasPortalMembershipWrites(t *testing.T) {
	complete := func() Config {
		c := baseValidConfig()
		c.SalesEntityBaseURL = "https://example.invalid"
		c.SalesEntityTokenURL = "https://example.invalid/oauth2/token"
		c.SalesEntityClientID = "id"
		c.SalesEntityClientSecret = "secret"
		c.CSMMigrationPortalWritesEnabled = true
		return c
	}
	if c := complete(); !c.HasPortalMembershipWrites() {
		t.Error("a complete configuration with the flag on must enable the writes")
	}
	for name, mod := range map[string]func(*Config){
		"flag off":               func(c *Config) { c.CSMMigrationPortalWritesEnabled = false },
		"no sales entity base":   func(c *Config) { c.SalesEntityBaseURL = "" },
		"no sales entity secret": func(c *Config) { c.SalesEntityClientSecret = "" },
		"no sales entity at all": func(c *Config) {
			c.SalesEntityBaseURL, c.SalesEntityTokenURL, c.SalesEntityClientID, c.SalesEntityClientSecret = "", "", "", ""
		},
		"no sales entity client": func(c *Config) { c.SalesEntityClientID = "" },
		"no sales entity token":  func(c *Config) { c.SalesEntityTokenURL = "" },
	} {
		c := complete()
		mod(&c)
		if c.HasPortalMembershipWrites() {
			t.Errorf("%s: the writes must stay off", name)
		}
	}
}

// TestConfig_Validate_Auth locks in that token validation has no off switch:
// AuthIssuer/AuthJWKSURL/AuthUserTokenAudiences are as mandatory to a valid
// Config as the DB settings baseValidConfig() already supplies.
func TestConfig_Validate_Auth(t *testing.T) {
	if c := baseValidConfig(); c.Validate() != nil {
		t.Fatalf("complete auth config rejected: %v", c.Validate())
	}
	for name, mod := range map[string]func(*Config){
		"missing issuer":    func(c *Config) { c.AuthIssuer = "" },
		"missing JWKS URL":  func(c *Config) { c.AuthJWKSURL = "" },
		"missing audiences": func(c *Config) { c.AuthUserTokenAudiences = nil },
	} {
		c := baseValidConfig()
		mod(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: want a startup error", name)
		}
	}
}

// TestParseAuthIssuers covers AUTH_ISSUERS parsing: a valid JSON array yields
// one entry per object (trimmed), bindByClientId parses and defaults to false
// when absent, an empty or whitespace value yields nothing and no error (the
// single-issuer fallback is used instead), and malformed JSON is an error.
func TestParseAuthIssuers(t *testing.T) {
	issuers, err := parseAuthIssuers(`[{"issuer":"https://issuer.test/a","jwksUrl":"https://issuer.test/a/jwks"},{"issuer":" https://issuer.test/b ","jwksUrl":"https://issuer.test/b/jwks","bindByClientId":false},{"issuer":"https://issuer.test/c","jwksUrl":"https://issuer.test/c/jwks","bindByClientId":true}]`)
	if err != nil {
		t.Fatalf("valid AUTH_ISSUERS rejected: %v", err)
	}
	want := []AuthIssuer{
		{Issuer: "https://issuer.test/a", JWKSURL: "https://issuer.test/a/jwks", BindByClientID: false}, // absent -> false
		{Issuer: "https://issuer.test/b", JWKSURL: "https://issuer.test/b/jwks", BindByClientID: false}, // explicit false
		{Issuer: "https://issuer.test/c", JWKSURL: "https://issuer.test/c/jwks", BindByClientID: true},  // explicit true
	}
	if !reflect.DeepEqual(issuers, want) {
		t.Fatalf("parsed %#v, want %#v", issuers, want)
	}

	for _, raw := range []string{"", "   "} {
		if got, err := parseAuthIssuers(raw); err != nil || got != nil {
			t.Fatalf("empty AUTH_ISSUERS must yield no entries and no error, got %#v, %v", got, err)
		}
	}

	if _, err := parseAuthIssuers(`{not-json`); err == nil {
		t.Fatal("malformed AUTH_ISSUERS JSON must be an error")
	}

	// "null" unmarshals to a nil slice without error; it must be rejected so it
	// cannot silently fall back to the legacy AUTH_ISSUER pair.
	if _, err := parseAuthIssuers("null"); err == nil {
		t.Fatal("AUTH_ISSUERS=null must be an error")
	}

	// "[]" is a valid empty list: no error, no entries (treated as unset).
	if got, err := parseAuthIssuers("[]"); err != nil || len(got) != 0 {
		t.Fatalf("AUTH_ISSUERS=[] must be accepted as an empty list, got %#v, %v", got, err)
	}
}

// TestParseAuthIssuers_StrictDecode: an entry with an unknown key is a startup
// error that names the key, the Go field spelling still parses (field matching
// is case-insensitive), and any content after the JSON array is rejected.
func TestParseAuthIssuers_StrictDecode(t *testing.T) {
	// The Go field spelling bindByClientID parses (case-insensitive) and sets
	// the flag, so correct config keeps working.
	got, err := parseAuthIssuers(`[{"issuer":"https://issuer.test/a","jwksUrl":"https://issuer.test/a/jwks","bindByClientID":true}]`)
	if err != nil {
		t.Fatalf("bindByClientID must parse case-insensitively: %v", err)
	}
	if len(got) != 1 || !got[0].BindByClientID {
		t.Fatalf("bindByClientID true must set the flag, got %#v", got)
	}

	// An unknown key is rejected and the error names the offending key.
	_, err = parseAuthIssuers(`[{"issuer":"https://issuer.test/a","jwksUrl":"https://issuer.test/a/jwks","bindByClient":true}]`)
	if err == nil {
		t.Fatal("an unknown key in an AUTH_ISSUERS entry must be rejected")
	}
	if !strings.Contains(err.Error(), "bindByClient") {
		t.Fatalf("the error must name the unknown key, got %v", err)
	}

	// A valid two-entry list using all three keys parses, flags included.
	two, err := parseAuthIssuers(`[{"issuer":"https://issuer.test/a","jwksUrl":"https://issuer.test/a/jwks","bindByClientId":false},{"issuer":"https://issuer.test/gw","jwksUrl":"https://issuer.test/gw/jwks","bindByClientId":true}]`)
	if err != nil {
		t.Fatalf("a valid two-entry list must parse: %v", err)
	}
	if len(two) != 2 || two[0].BindByClientID || !two[1].BindByClientID {
		t.Fatalf("two-entry list must carry its per-entry flags, got %#v", two)
	}

	// Content after the array is rejected (a stray token, a stray close bracket,
	// a second array).
	for _, raw := range []string{`[] x`, `[]]`, `[] []`} {
		if _, err := parseAuthIssuers(raw); err == nil {
			t.Fatalf("trailing content after the JSON array must be rejected: %q", raw)
		}
	}

	// Empty list stays unset; null stays rejected under the strict decoder.
	if got, err := parseAuthIssuers("[]"); err != nil || len(got) != 0 {
		t.Fatalf("[] must be accepted as an empty list, got %#v, %v", got, err)
	}
	if _, err := parseAuthIssuers("null"); err == nil {
		t.Fatal("null must be rejected")
	}
}

// TestResolvedAuthIssuers: the AUTH_ISSUERS list when set, otherwise the single
// legacy AUTH_ISSUER/AUTH_JWKS_URL pair, which never binds by client_id.
func TestResolvedAuthIssuers(t *testing.T) {
	legacy := Config{AuthIssuer: "https://issuer.test/legacy", AuthJWKSURL: "https://issuer.test/legacy/jwks"}
	got := legacy.ResolvedAuthIssuers()
	if !reflect.DeepEqual(got, []AuthIssuer{{Issuer: "https://issuer.test/legacy", JWKSURL: "https://issuer.test/legacy/jwks"}}) {
		t.Fatalf("empty AUTH_ISSUERS must fall back to the single AUTH_ISSUER/AUTH_JWKS_URL pair, got %#v", got)
	}
	if got[0].BindByClientID {
		t.Fatal("the legacy fallback entry must never bind by client_id")
	}

	// A set AUTH_ISSUERS, including its per-entry flag, is used verbatim.
	multi := Config{
		AuthIssuer:  "https://issuer.test/legacy",
		AuthJWKSURL: "https://issuer.test/legacy/jwks",
		AuthIssuers: []AuthIssuer{
			{Issuer: "https://issuer.test/a", JWKSURL: "https://issuer.test/a/jwks", BindByClientID: false},
			{Issuer: "https://issuer.test/gw", JWKSURL: "https://issuer.test/gw/jwks", BindByClientID: true},
		},
	}
	if got := multi.ResolvedAuthIssuers(); !reflect.DeepEqual(got, multi.AuthIssuers) {
		t.Fatalf("a set AUTH_ISSUERS must be used verbatim, got %#v", got)
	}
}

// TestConfig_Validate_AuthIssuers: a valid AUTH_ISSUERS list validates and
// frees the legacy pair; an entry missing its issuer or jwksUrl is a startup
// error; and a malformed AUTH_ISSUERS value fails Validate via loadErr.
func TestConfig_Validate_AuthIssuers(t *testing.T) {
	valid := baseValidConfig()
	valid.AuthIssuers = []AuthIssuer{
		{Issuer: "https://issuer.test/a", JWKSURL: "https://issuer.test/a/jwks"},
		{Issuer: "https://issuer.test/b", JWKSURL: "https://issuer.test/b/jwks"},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("a complete AUTH_ISSUERS list was rejected: %v", err)
	}

	// With AUTH_ISSUERS set, the legacy AUTH_ISSUER/AUTH_JWKS_URL pair is no
	// longer required.
	noLegacy := baseValidConfig()
	noLegacy.AuthIssuer, noLegacy.AuthJWKSURL = "", ""
	noLegacy.AuthIssuers = []AuthIssuer{{Issuer: "https://issuer.test/a", JWKSURL: "https://issuer.test/a/jwks"}}
	if err := noLegacy.Validate(); err != nil {
		t.Fatalf("AUTH_ISSUERS set must not require AUTH_ISSUER/AUTH_JWKS_URL: %v", err)
	}

	for name, mod := range map[string]func(*Config){
		"entry missing issuer":  func(c *Config) { c.AuthIssuers = []AuthIssuer{{JWKSURL: "https://issuer.test/a/jwks"}} },
		"entry missing jwksUrl": func(c *Config) { c.AuthIssuers = []AuthIssuer{{Issuer: "https://issuer.test/a"}} },
	} {
		c := baseValidConfig()
		mod(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: want a startup error", name)
		}
	}

	// Malformed AUTH_ISSUERS JSON is a startup error, surfaced through Load +
	// Validate (loadErr is checked first), not silently ignored.
	t.Setenv("AUTH_ISSUERS", `[{"issuer":`)
	if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "AUTH_ISSUERS") {
		t.Fatalf("malformed AUTH_ISSUERS JSON must fail Validate with an AUTH_ISSUERS error, got %v", err)
	}
}

// TestConfig_Validate_AuthIssuers_RejectsDuplicateIssuer: the same issuer must
// not appear twice in AUTH_ISSUERS (the second entry would silently overwrite
// the first); several client ids for one issuer go in AUTH_USER_TOKEN_AUDIENCES
// instead. Two distinct issuers are accepted.
func TestConfig_Validate_AuthIssuers_RejectsDuplicateIssuer(t *testing.T) {
	distinct := baseValidConfig()
	distinct.AuthIssuers = []AuthIssuer{
		{Issuer: "https://issuer.test/a", JWKSURL: "https://issuer.test/a/jwks"},
		{Issuer: "https://issuer.test/b", JWKSURL: "https://issuer.test/b/jwks"},
	}
	if err := distinct.Validate(); err != nil {
		t.Fatalf("two distinct issuers must validate: %v", err)
	}

	// The same issuer twice is rejected, including when the two differ only by
	// surrounding spaces (they are compared trimmed). The error points the
	// operator at AUTH_USER_TOKEN_AUDIENCES.
	for name, second := range map[string]string{
		"identical":       "https://issuer.test/a",
		"differ by space": "  https://issuer.test/a  ",
	} {
		c := baseValidConfig()
		c.AuthIssuers = []AuthIssuer{
			{Issuer: "https://issuer.test/a", JWKSURL: "https://issuer.test/a/jwks"},
			{Issuer: second, JWKSURL: "https://issuer.test/a/jwks-2"},
		}
		err := c.Validate()
		if err == nil {
			t.Errorf("%s: a repeated issuer must be rejected", name)
			continue
		}
		if !strings.Contains(err.Error(), "AUTH_USER_TOKEN_AUDIENCES") {
			t.Errorf("%s: error should point at AUTH_USER_TOKEN_AUDIENCES, got %v", name, err)
		}
	}
}

// TestConfig_Validate_EscalationRecipientsOptional confirms every
// Escalation* recipient stays optional -- a completely unset set must still
// validate, since not every deployment configures every tier on day one.
func TestConfig_Validate_EscalationRecipientsOptional(t *testing.T) {
	c := baseValidConfig()
	if err := c.Validate(); err != nil {
		t.Fatalf("unexpected error with every Escalation* recipient unset: %v", err)
	}
}

// TestConfig_Validate_EscalationRecipientsMustBeEmailsIfSet confirms a SET
// Escalation* recipient is checked for looking like one email address -- a
// typo would otherwise silently drop that tier at escalation time instead of
// failing loudly at startup.
func TestConfig_Validate_EscalationRecipientsMustBeEmailsIfSet(t *testing.T) {
	c := baseValidConfig()
	c.EscalationEL1AmericasTLEmails = []string{"tl1@wso2.com", "tl2@wso2.com"}
	c.EscalationEL2ProductDefaultEmail = "default@wso2.com"
	if err := c.Validate(); err != nil {
		t.Fatalf("well-formed addresses must not be rejected: %v", err)
	}

	for name, mod := range map[string]func(*Config){
		"no at sign":        func(c *Config) { c.EscalationEL2ProductDefaultEmail = "default.wso2.com" },
		"two addresses":     func(c *Config) { c.EscalationEL2ProductServiceEmail = "a@wso2.com;b@wso2.com" },
		"list entry broken": func(c *Config) { c.EscalationEL2AmericasTUEmails = []string{"tu@wso2.com", "@wso2.com"} },
	} {
		c := baseValidConfig()
		mod(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: want a startup error", name)
		}
	}
}

// TestLoad_SalesforceIngestRetryInterval pins the one interval that can be
// switched off: unset is the 5m default, an explicit zero disables the retry
// job, and a typo or a negative value costs the override, not the default.
func TestLoad_SalesforceIngestRetryInterval(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"": 5 * time.Minute, "0": 0, "0s": 0, "0m": 0, "2m": 2 * time.Minute, "90s": 90 * time.Second,
		// Invalid values fail closed: disabled, not the default.
		"bogus": 0, "off": 0, "-1m": 0,
	} {
		t.Setenv("SALESFORCE_INGEST_RETRY_INTERVAL", value)
		if got := Load().SalesforceIngestRetryInterval; got != want {
			t.Errorf("SALESFORCE_INGEST_RETRY_INTERVAL=%q -> %v, want %v", value, got, want)
		}
	}
}

func TestConfig_Validate_CustomerEngagementFirefightingTypeID(t *testing.T) {
	c := baseValidConfig()
	c.CSMMigrationCustomerEngagementIngestEnabled = true
	if err := c.Validate(); err != nil {
		t.Fatalf("an unset type id must not fail startup: %v", err)
	}
	c.CustomerEngagementFirefightingTypeID = "fc7f2d171b81f910d64e64a2604bcb9b"
	if err := c.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	c.CustomerEngagementFirefightingTypeID = "not-a-sys-id"
	if c.Validate() == nil {
		t.Error("Validate() = nil for a malformed type id")
	}
	if !c.HasCustomerEngagementIngest() {
		t.Error("HasCustomerEngagementIngest() = false on a Postgres config")
	}
}

// TestConfig_Validate_RedisURL: a malformed REDIS_URL fails startup, and the
// error never echoes the URL, since it carries the Redis password.
func TestConfig_Validate_RedisURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{name: "unset", url: "", wantErr: false},
		{name: "tls", url: "rediss://:s3cr3t%3D@cache.example.net:10000", wantErr: false},
		{name: "plain", url: "redis://localhost:6379/0", wantErr: false},
		{name: "wrong scheme", url: "https://:s3cr3t@cache.example.net", wantErr: true},
		{name: "no host", url: "rediss://:s3cr3t@", wantErr: true},
		{name: "unparseable", url: "rediss://:s3cr3t@[::1", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			c.RedisURL = tt.url
			err := c.Validate()
			if tt.wantErr != (err != nil) {
				t.Fatalf("Validate() = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("Validate() error leaks the password: %v", err)
			}
		})
	}
}

func TestLoad_TimeoutDefaults(t *testing.T) {
	for _, k := range []string{"SERVER_READ_TIMEOUT", "SERVER_WRITE_TIMEOUT", "REQUEST_TIMEOUT", "UPSTREAM_CLIENT_TIMEOUT"} {
		t.Setenv(k, "")
	}
	c := Load()
	if c.ServerReadTimeout != 60*time.Second || c.ServerWriteTimeout != 60*time.Second ||
		c.RequestTimeout != 60*time.Second || c.UpstreamClientTimeout != 60*time.Second {
		t.Errorf("defaults = %v/%v/%v/%v, want 60s/60s/60s/60s",
			c.ServerReadTimeout, c.ServerWriteTimeout, c.RequestTimeout, c.UpstreamClientTimeout)
	}
	c.DBUser, c.DBPassword, c.DBName = "u", "p", "d"
	c.AuthIssuer, c.AuthJWKSURL, c.AuthUserTokenAudiences = "https://issuer.example/token", "https://issuer.example/jwks", []string{"spa"}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate() with defaults = %v, want nil", err)
	}
}

func TestLoad_TimeoutOverrides(t *testing.T) {
	t.Setenv("SERVER_READ_TIMEOUT", "2m")
	t.Setenv("SERVER_WRITE_TIMEOUT", "90s")
	t.Setenv("REQUEST_TIMEOUT", "80s")
	t.Setenv("UPSTREAM_CLIENT_TIMEOUT", "75s")
	c := Load()
	c.DBUser, c.DBPassword, c.DBName = "u", "p", "d"
	c.AuthIssuer, c.AuthJWKSURL, c.AuthUserTokenAudiences = "https://issuer.example/token", "https://issuer.example/jwks", []string{"spa"}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if c.ServerReadTimeout != 2*time.Minute || c.ServerWriteTimeout != 90*time.Second ||
		c.RequestTimeout != 80*time.Second || c.UpstreamClientTimeout != 75*time.Second {
		t.Errorf("overrides not applied: %v/%v/%v/%v",
			c.ServerReadTimeout, c.ServerWriteTimeout, c.RequestTimeout, c.UpstreamClientTimeout)
	}
}

func TestLoad_InvalidTimeoutFailsValidate(t *testing.T) {
	for _, k := range []string{"SERVER_READ_TIMEOUT", "SERVER_WRITE_TIMEOUT", "REQUEST_TIMEOUT", "UPSTREAM_CLIENT_TIMEOUT"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, "fifty")
			c := Load()
			c.DBUser, c.DBPassword, c.DBName = "u", "p", "d"
			c.AuthIssuer, c.AuthJWKSURL, c.AuthUserTokenAudiences = "https://issuer.example/token", "https://issuer.example/jwks", []string{"spa"}
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), k) {
				t.Errorf("Validate() = %v, want an error naming %s", err, k)
			}
		})
	}
}

func TestLoad_DBPoolDefaults(t *testing.T) {
	for _, k := range []string{"DB_POOL_MAX_CONNS", "DB_POOL_MIN_CONNS", "DB_POOL_MAX_CONN_LIFETIME", "DB_POOL_MAX_CONN_IDLE_TIME"} {
		t.Setenv(k, "")
	}
	c := Load()
	if c.DBPoolMaxConns != 20 || c.DBPoolMinConns != 2 ||
		c.DBPoolMaxConnLifetime != 30*time.Minute || c.DBPoolMaxConnIdleTime != 5*time.Minute {
		t.Errorf("defaults = %d/%d/%v/%v, want 20/2/30m/5m",
			c.DBPoolMaxConns, c.DBPoolMinConns, c.DBPoolMaxConnLifetime, c.DBPoolMaxConnIdleTime)
	}
	c.DBUser, c.DBPassword, c.DBName = "u", "p", "d"
	c.AuthIssuer, c.AuthJWKSURL, c.AuthUserTokenAudiences = "https://issuer.example/token", "https://issuer.example/jwks", []string{"spa"}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate() with defaults = %v, want nil", err)
	}
}

func TestLoad_DBPoolOverrides(t *testing.T) {
	t.Setenv("DB_POOL_MAX_CONNS", "50")
	t.Setenv("DB_POOL_MIN_CONNS", "5")
	t.Setenv("DB_POOL_MAX_CONN_LIFETIME", "10m")
	t.Setenv("DB_POOL_MAX_CONN_IDLE_TIME", "2m")
	c := Load()
	if c.DBPoolMaxConns != 50 || c.DBPoolMinConns != 5 ||
		c.DBPoolMaxConnLifetime != 10*time.Minute || c.DBPoolMaxConnIdleTime != 2*time.Minute {
		t.Errorf("overrides not applied: %d/%d/%v/%v",
			c.DBPoolMaxConns, c.DBPoolMinConns, c.DBPoolMaxConnLifetime, c.DBPoolMaxConnIdleTime)
	}
}

func TestLoad_InvalidDBPoolIntFallsBackToDefaultAndFailsValidate(t *testing.T) {
	for _, tc := range []struct {
		key, value string
	}{
		{"DB_POOL_MAX_CONNS", "fifty"},
		{"DB_POOL_MIN_CONNS", "-1"},
		{"DB_POOL_MAX_CONNS", "-3"},
		{"DB_POOL_MAX_CONNS", "0"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			c := Load()
			c.DBUser, c.DBPassword, c.DBName = "u", "p", "d"
			c.AuthIssuer, c.AuthJWKSURL, c.AuthUserTokenAudiences = "https://issuer.example/token", "https://issuer.example/jwks", []string{"spa"}
			if c.DBPoolMaxConns != 20 && tc.key == "DB_POOL_MAX_CONNS" {
				t.Errorf("DBPoolMaxConns = %d, want the default (20) on an invalid value", c.DBPoolMaxConns)
			}
			if c.DBPoolMinConns != 2 && tc.key == "DB_POOL_MIN_CONNS" {
				t.Errorf("DBPoolMinConns = %d, want the default (2) on an invalid value", c.DBPoolMinConns)
			}
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Errorf("Validate() = %v, want an error naming %s", err, tc.key)
			}
		})
	}
}

// TestLoad_DBPoolMinConnsZeroIsValid is the regression guard for the
// CodeRabbit-caught overreach: pgxpool genuinely permits MinConns=0 (a
// deployment that doesn't want to retain any idle connections at all), so
// DB_POOL_MIN_CONNS=0 must be accepted, not treated as an invalid value
// that falls back to the default.
func TestLoad_DBPoolMinConnsZeroIsValid(t *testing.T) {
	t.Setenv("DB_POOL_MIN_CONNS", "0")
	c := Load()
	if c.DBPoolMinConns != 0 {
		t.Errorf("DBPoolMinConns = %d, want 0", c.DBPoolMinConns)
	}
	c.DBUser, c.DBPassword, c.DBName = "u", "p", "d"
	c.AuthIssuer, c.AuthJWKSURL, c.AuthUserTokenAudiences = "https://issuer.example/token", "https://issuer.example/jwks", []string{"spa"}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate() with DB_POOL_MIN_CONNS=0 = %v, want nil", err)
	}
}

func TestLoad_Redis(t *testing.T) {
	t.Setenv("REDIS_URL", "")
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("USER_CACHE_TTL", "")
	t.Setenv("PRODUCT_VULNERABILITY_META_CACHE_TTL", "")
	c := Load()
	if c.VulnerabilityMetaCacheTTL != 24*time.Hour {
		t.Errorf("VulnerabilityMetaCacheTTL = %v, want the 24h default", c.VulnerabilityMetaCacheTTL)
	}
	if c.HasRedis() {
		t.Error("HasRedis() = true with neither REDIS_URL nor REDIS_ADDR set")
	}
	if c.UserCacheTTL != 10*time.Minute {
		t.Errorf("UserCacheTTL = %v, want the 10m default", c.UserCacheTTL)
	}

	t.Setenv("REDIS_ADDR", " localhost:6379 ")
	t.Setenv("USER_CACHE_TTL", "90s")
	t.Setenv("PRODUCT_VULNERABILITY_META_CACHE_TTL", "2h")
	c = Load()
	if c.VulnerabilityMetaCacheTTL != 2*time.Hour {
		t.Errorf("VulnerabilityMetaCacheTTL = %v, want 2h", c.VulnerabilityMetaCacheTTL)
	}
	if !c.HasRedis() || c.RedisAddr != "localhost:6379" {
		t.Errorf("HasRedis() = %v, RedisAddr = %q; want true, %q", c.HasRedis(), c.RedisAddr, "localhost:6379")
	}
	if c.UserCacheTTL != 90*time.Second {
		t.Errorf("UserCacheTTL = %v, want 90s", c.UserCacheTTL)
	}

	t.Setenv("REDIS_ADDR", "")
	t.Setenv("REDIS_URL", "rediss://:pw@cache.example.net:10000")
	if !Load().HasRedis() {
		t.Error("HasRedis() = false with REDIS_URL set")
	}
}

// dsnSearchPath extracts the search_path value DSN embedded in its "options"
// query parameter, so a test can assert on the schema alone rather than the
// whole connection string.
func dsnSearchPath(t *testing.T, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse DSN %q: %v", dsn, err)
	}
	return strings.TrimPrefix(u.Query().Get("options"), "-c search_path=")
}

// TestConfig_DSN_SchemaFallsBackToDBUserPlusPublic pins DSN's search_path
// behavior: an explicit DBSchema wins verbatim (no "public" appended — an
// operator who set one is assumed to mean it), and an empty one falls back
// to "DBUser,public" (no space — see DSN's own doc comment on why), Postgres'
// own default search_path. "public"
// must survive the fallback: entity-service's migrations create every table
// unqualified, so every deployment's real tables live there, and an explicit
// search_path replaces Postgres' own default rather than extending it — a
// fallback of DBUser alone would make every one of those tables unresolvable.
func TestConfig_DSN_SchemaFallsBackToDBUserPlusPublic(t *testing.T) {
	base := baseValidConfig()
	base.DBHost = "localhost"
	base.DBPort = "5432"

	t.Run("explicit schema wins, verbatim", func(t *testing.T) {
		c := base
		c.DBSchema = "csm"
		if got := dsnSearchPath(t, c.DSN()); got != "csm" {
			t.Errorf("search_path = %q, want %q", got, "csm")
		}
	})

	t.Run("unset schema falls back to DBUser, public", func(t *testing.T) {
		c := base
		c.DBSchema = ""
		want := c.DBUser + ",public"
		if got := dsnSearchPath(t, c.DSN()); got != want {
			t.Errorf("search_path = %q, want %q", got, want)
		}
	})

	t.Run("unset schema and unset DBUser falls back to public alone", func(t *testing.T) {
		c := base
		c.DBSchema = ""
		c.DBUser = ""
		if got := dsnSearchPath(t, c.DSN()); got != "public" {
			t.Errorf("search_path = %q, want %q", got, "public")
		}
	})
}

func TestSREEventHubTopicMovesBothOperationsPublishers(t *testing.T) {
	t.Setenv("CR_EVENT_HUB_TOPIC", "cr-events")
	t.Setenv("OUTAGE_EVENT_HUB_TOPIC", "outage-events")

	t.Setenv("SRE_EVENT_HUB_TOPIC", "")
	if c := Load(); c.CREventHubTopic != "cr-events" || c.OutageEventHubTopic != "outage-events" {
		t.Errorf("unset SRE topic changed the publishers: cr=%q outage=%q", c.CREventHubTopic, c.OutageEventHubTopic)
	}

	t.Setenv("SRE_EVENT_HUB_TOPIC", " sre-events ")
	c := Load()
	if c.CREventHubTopic != "sre-events" || c.OutageEventHubTopic != "sre-events" {
		t.Errorf("SRE topic set: cr=%q outage=%q, want both sre-events", c.CREventHubTopic, c.OutageEventHubTopic)
	}
	if c.EventHubTopic == "sre-events" {
		t.Error("the case-events topic must not move")
	}
}

func TestIncidentEventHubTopic(t *testing.T) {
	t.Setenv("EVENT_HUB_TOPIC", "case-events")

	t.Setenv("INCIDENT_EVENT_HUB_TOPIC", "")
	if c := Load(); c.IncidentEventHubTopic != "" {
		t.Errorf("unset: %q, want empty (incidents stay on EVENT_HUB_TOPIC)", c.IncidentEventHubTopic)
	}

	t.Setenv("INCIDENT_EVENT_HUB_TOPIC", " sre-events ")
	c := Load()
	if c.IncidentEventHubTopic != "sre-events" {
		t.Errorf("set: %q, want sre-events", c.IncidentEventHubTopic)
	}
	if c.EventHubTopic != "case-events" {
		t.Errorf("the case-events topic moved: %q", c.EventHubTopic)
	}
}

func TestConfig_Validate_Timeouts(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"zero read", func(c *Config) { c.ServerReadTimeout = 0 }, "SERVER_READ_TIMEOUT"},
		{"negative write", func(c *Config) { c.ServerWriteTimeout = -time.Second }, "SERVER_WRITE_TIMEOUT"},
		{"zero request", func(c *Config) { c.RequestTimeout = 0 }, "REQUEST_TIMEOUT"},
		{"zero upstream", func(c *Config) { c.UpstreamClientTimeout = 0 }, "UPSTREAM_CLIENT_TIMEOUT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			tt.mutate(&c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() = %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

// CR_STRICT_VISIBILITY_FROM is the cutover instant of the customer-visibility
// rule of change requests: unset is "no cutover" (every change request is
// legacy, today's behaviour), a value is an RFC 3339 instant WITH a zone, and
// anything else refuses to start so a typo can never silently change who sees what.
func TestConfig_CRStrictVisibilityFrom(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      *time.Time
		wantErr   bool
	}{
		{"unset", "", nil, false},
		{"blank", "   ", nil, false},
		{"UTC", "2026-11-01T00:00:00Z", ptrTime(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)), false},
		{"with an offset, normalised to UTC", "2026-11-01T05:30:00+05:30", ptrTime(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)), false},
		{"padded", " 2026-11-01T00:00:00Z ", ptrTime(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)), false},
		{"a date with no zone", "2026-11-01", nil, true},
		{"a datetime with no zone", "2026-11-01T00:00:00", nil, true},
		{"words", "tomorrow", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CR_STRICT_VISIBILITY_FROM", tc.raw)
			c := Load()
			got, err := c.CRStrictVisibilityFrom()
			if (err != nil) != tc.wantErr {
				t.Fatalf("CRStrictVisibilityFrom() error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				if !strings.Contains(err.Error(), "CR_STRICT_VISIBILITY_FROM") {
					t.Errorf("error %q must name the variable", err)
				}
				return
			}
			if (got == nil) != (tc.want == nil) || (got != nil && !got.Equal(*tc.want)) {
				t.Fatalf("CRStrictVisibilityFrom() = %v, want %v", got, tc.want)
			}
			if got != nil && got.Location() != time.UTC {
				t.Errorf("the instant is in %v, want UTC", got.Location())
			}
		})
	}
}

func TestConfig_Validate_CRStrictVisibilityFromRefusesAnUnparsableValue(t *testing.T) {
	c := baseValidConfig()
	c.CRStrictVisibilityFromRaw = "next tuesday"
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "CR_STRICT_VISIBILITY_FROM") {
		t.Fatalf("Validate() = %v, want an error naming CR_STRICT_VISIBILITY_FROM", err)
	}
	c.CRStrictVisibilityFromRaw = "2026-11-01T00:00:00Z"
	if err := c.Validate(); err != nil {
		t.Fatalf("a valid cutover refused: %v", err)
	}
	c.CRStrictVisibilityFromRaw = ""
	if err := c.Validate(); err != nil {
		t.Fatalf("an unset cutover refused: %v", err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// INCIDENT_DEFAULT_SERVICE_ID is optional, and a UUID when set.
func TestConfig_IncidentDefaultServiceID(t *testing.T) {
	for value, wantErr := range map[string]bool{
		"":                                     false,
		"5ddddddd-dddd-4ddd-8ddd-dddddddddddd": false,
		"not-a-uuid":                           true,
	} {
		c := baseValidConfig()
		c.IncidentDefaultServiceID = value
		if err := c.Validate(); (err != nil) != wantErr {
			t.Errorf("INCIDENT_DEFAULT_SERVICE_ID=%q: err = %v, want error %v", value, err, wantErr)
		}
	}
	t.Setenv("INCIDENT_DEFAULT_SERVICE_ID", "  5ddddddd-dddd-4ddd-8ddd-dddddddddddd ")
	if got := Load().IncidentDefaultServiceID; got != "5ddddddd-dddd-4ddd-8ddd-dddddddddddd" {
		t.Errorf("Load() = %q, want the trimmed id", got)
	}
}

// TestConfig_CaseEscalationNoticesOn: on unless switched off.
func TestConfig_CaseEscalationNoticesOn(t *testing.T) {
	for _, tc := range []struct {
		setting string
		want    bool
	}{
		{"", true},
		{"true", true},
		{"false", false},
	} {
		c := Config{CaseEscalationNotices: tc.setting}
		if got := c.CaseEscalationNoticesOn(); got != tc.want {
			t.Errorf("CASE_ESCALATION_NOTICES_ENABLED=%q: got %v, want %v", tc.setting, got, tc.want)
		}
	}
}

// TestConfig_Validate_CaseEscalationNotices: anything but true / false / unset
// refuses to start, so a typo can't silently pick the default.
func TestConfig_Validate_CaseEscalationNotices(t *testing.T) {
	for _, v := range []string{"", "true", "false"} {
		c := baseValidConfig()
		c.CaseEscalationNotices = v
		if err := c.Validate(); err != nil {
			t.Errorf("%q: unexpected error %v", v, err)
		}
	}
	c := baseValidConfig()
	c.CaseEscalationNotices = "yes"
	if err := c.Validate(); err == nil {
		t.Error(`"yes": want a startup error`)
	}
}

// TestConfig_HasGithubIntegration_RepoTokens: per-repository tokens alone are
// enough to run the sync -- GITHUB_TOKEN becomes the optional fallback.
func TestConfig_HasGithubIntegration_RepoTokens(t *testing.T) {
	for _, tc := range []struct {
		name              string
		token, repoTokens string
		want              bool
	}{
		{"GITHUB_TOKEN only", "pat", "", true},
		{"GITHUB_REPO_TOKENS only", "", `{"wso2-enterprise/choreo":"pat"}`, true},
		{"both", "pat", `{"wso2-enterprise/choreo":"pat"}`, true},
		{"neither", "", "", false},
		{"GITHUB_REPO_TOKENS set but empty", "", `{}`, false},
		{"GITHUB_REPO_TOKENS null", "", `null`, false},
		{"GITHUB_REPO_TOKENS malformed", "", `{"org/ repo":"pat"}`, false},
	} {
		c := Config{GithubIntegrationEnabled: true, GithubIntegrationLogin: "csm-bot", GithubToken: tc.token, GithubRepoTokens: tc.repoTokens}
		if got := c.HasGithubIntegration(); got != tc.want {
			t.Errorf("%s: HasGithubIntegration = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestConfig_Validate_GithubRepoTokens: a malformed GITHUB_REPO_TOKENS refuses
// to start rather than leaving repositories without their token.
func TestConfig_Validate_GithubRepoTokens(t *testing.T) {
	for _, v := range []string{"", `{"wso2-enterprise/choreo":"pat","asgardeo-org":"pat2"}`} {
		c := baseValidConfig()
		c.GithubRepoTokens = v
		if err := c.Validate(); err != nil {
			t.Errorf("%q: unexpected error %v", v, err)
		}
	}
	for _, v := range []string{`not json`, `null`, `{"a/b/c":"pat"}`, `{"org/ repo":"pat"}`, `{"wso2-enterprise/choreo":""}`} {
		c := baseValidConfig()
		c.GithubRepoTokens = v
		if err := c.Validate(); err == nil {
			t.Errorf("%q: want a startup error", v)
		}
	}
}

// TestConfig_Validate_LogCollectionRepo: LOG_COLLECTION_REPO must be
// owner/repository and have its own token in GITHUB_REPO_TOKENS; the shared
// GITHUB_TOKEN does not count.
func TestConfig_Validate_LogCollectionRepo(t *testing.T) {
	for _, tc := range []struct{ repo, repoTokens string }{
		{"", ""},
		{"wso2-cs/saas-sre-automations", `{"wso2-cs/saas-sre-automations":"pat"}`},
		{"WSO2-CS/saas-sre-automations", `{"wso2-cs":"pat"}`},
	} {
		c := baseValidConfig()
		c.LogCollectionRepo, c.GithubRepoTokens = tc.repo, tc.repoTokens
		if err := c.Validate(); err != nil {
			t.Errorf("%q: unexpected error %v", tc.repo, err)
		}
	}
	for _, tc := range []struct{ repo, repoTokens string }{
		{"saas-sre-automations", `{"wso2-cs":"pat"}`},
		{"wso2-cs/", `{"wso2-cs":"pat"}`},
		{"/saas-sre-automations", `{"wso2-cs":"pat"}`},
		{"wso2-cs/saas/sre", `{"wso2-cs":"pat"}`},
		{"wso2-cs/ saas-sre-automations", `{"wso2-cs":"pat"}`},
		{"wso2-cs/saas-sre\nautomations", `{"wso2-cs":"pat"}`},
		{"wso2-cs/saas-sre-automations", `{"wso2-enterprise/choreo":"pat"}`},
		{"wso2-cs/saas-sre-automations", ""},
	} {
		c := baseValidConfig()
		c.LogCollectionRepo, c.GithubRepoTokens, c.GithubToken = tc.repo, tc.repoTokens, "shared"
		if err := c.Validate(); err == nil {
			t.Errorf("%q with %q: want a startup error", tc.repo, tc.repoTokens)
		}
	}
}

// TestConfig_Validate_QueryHourInternalEmailDomain covers the one thing a
// reader of this setting is likely to get wrong. The service matches it with
// strings.HasSuffix, so "wso2.com" without the leading "@" also accepts
// someone@notwso2.com -- the report names accounts, their owners and what
// each has spent, so that is a disclosure, not a cosmetic slip. Empty stays
// valid: NewQueryHourService falls back to "@wso2.com".
func TestConfig_Validate_QueryHourInternalEmailDomain(t *testing.T) {
	tests := []struct {
		name    string
		domain  string
		wantErr bool
	}{
		{name: "unset is valid, the service defaults", domain: "", wantErr: false},
		{name: "with the @ is valid", domain: "@wso2.com", wantErr: false},
		{name: "without the @ is rejected", domain: "wso2.com", wantErr: true},
		{name: "a bare suffix is rejected", domain: ".com", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			c.QueryHourInternalEmailDomain = tt.domain
			err := c.Validate()
			if tt.wantErr && err == nil {
				t.Fatalf("QueryHourInternalEmailDomain=%q: expected an error, got none", tt.domain)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("QueryHourInternalEmailDomain=%q: unexpected error: %v", tt.domain, err)
			}
		})
	}
}

// ACP_INTERNAL_EMAIL_DOMAINS is matched with strings.HasSuffix like the
// setting above, so every entry needs its "@"; unset keeps @wso2.com.
func TestConfig_Validate_ACPInternalEmailDomains(t *testing.T) {
	tests := []struct {
		name    string
		domains []string
		wantErr bool
	}{
		{name: "unset is valid, the service defaults", domains: nil},
		{name: "two domains with the @", domains: []string{"@example.com", "@example.org"}},
		{name: "one without the @ is rejected", domains: []string{"@example.com", "example.org"}, wantErr: true},
		{name: "no dot is rejected", domains: []string{"@localhost"}, wantErr: true},
		{name: "a bare suffix is rejected", domains: []string{"@.com"}, wantErr: true},
		{name: "a full address is rejected", domains: []string{"@me@example.com"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			c.ACPInternalEmailDomains = tt.domains
			err := c.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("ACPInternalEmailDomains=%q: err = %v, want error %v", tt.domains, err, tt.wantErr)
			}
		})
	}
}

func TestLoad_ACPInternalEmailDomains(t *testing.T) {
	t.Setenv("ACP_INTERNAL_EMAIL_DOMAINS", " @example.com , ,@example.org")
	cfg := Load()
	if want := []string{"@example.com", "@example.org"}; !reflect.DeepEqual(cfg.ACPInternalEmailDomains, want) {
		t.Errorf("ACPInternalEmailDomains = %q, want %q", cfg.ACPInternalEmailDomains, want)
	}
}

// INCIDENT_EXTRA_ASSIGNMENT_GROUP_IDS is optional: comma-separated UUIDs,
// trimmed, empty entries dropped; a non-UUID entry refuses
// to start.
func TestConfig_IncidentExtraAssignmentGroupIDs(t *testing.T) {
	const a = "791ae9fb-1b41-8d10-a30d-edb8b04bcbd4"
	const b = "5ddddddd-dddd-4ddd-8ddd-dddddddddddd"
	for name, tc := range map[string]struct {
		env     string
		want    []string
		wantErr bool
	}{
		"unset":              {env: "", want: nil},
		"only separators":    {env: " , ,, ", want: []string{}},
		"one":                {env: a, want: []string{a}},
		"whitespace":         {env: "  " + a + " ,\t" + b + "  ", want: []string{a, b}},
		"empty entries":      {env: "," + a + ",," + b + ",", want: []string{a, b}},
		"invalid uuid":       {env: a + ",not-a-uuid", want: []string{a, "not-a-uuid"}, wantErr: true},
		"name instead of id": {env: "Security Operations Center", want: []string{"Security Operations Center"}, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("INCIDENT_EXTRA_ASSIGNMENT_GROUP_IDS", tc.env)
			c := Load()
			if !reflect.DeepEqual(c.IncidentExtraAssignmentGroupIDs, tc.want) {
				t.Errorf("Load() = %#v, want %#v", c.IncidentExtraAssignmentGroupIDs, tc.want)
			}
			base := baseValidConfig()
			base.IncidentExtraAssignmentGroupIDs = c.IncidentExtraAssignmentGroupIDs
			if err := base.Validate(); (err != nil) != tc.wantErr {
				t.Errorf("Validate() err = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_AttachmentSizeLimits(t *testing.T) {
	keys := []string{
		"ATTACHMENT_MAX_MB", "INLINE_IMAGES_TOTAL_MAX_MB",
		"ATTACHMENT_MAX_BYTES", "INLINE_IMAGES_TOTAL_MAX_BYTES",
	}
	clear := func() {
		for _, k := range keys {
			t.Setenv(k, "")
		}
	}
	got := func() [2]int64 {
		c := Load()
		return [2]int64{c.AttachmentMaxBytes, c.InlineImagesTotalMaxBytes}
	}

	clear()
	if g := got(); g != [2]int64{16 << 20, 1 << 20} {
		t.Errorf("defaults = %v, want 16 / 1 MiB", g)
	}

	// The megabyte settings: a whole number or a decimal.
	t.Setenv("ATTACHMENT_MAX_MB", "50")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_MB", "0.5")
	if g := got(); g != [2]int64{50 << 20, 1 << 19} {
		t.Errorf("MB settings = %v, want 50 MiB / 512 KiB", g)
	}

	// The older bytes settings still work when the MB one is unset...
	clear()
	t.Setenv("ATTACHMENT_MAX_BYTES", "52428800")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_BYTES", "2097152")
	if g := got(); g != [2]int64{52428800, 2097152} {
		t.Errorf("bytes fallback = %v", g)
	}
	// ...and the MB one wins when both are set.
	t.Setenv("ATTACHMENT_MAX_MB", "10")
	if g := got(); g[0] != 10<<20 {
		t.Errorf("ATTACHMENT_MAX_MB did not win over ATTACHMENT_MAX_BYTES: %d", g[0])
	}

	// A MB setting that is set but invalid gives the default, even when the
	// older bytes setting is also set: the bytes one is read only when the MB
	// one is unset.
	clear()
	t.Setenv("ATTACHMENT_MAX_MB", "lots")
	t.Setenv("ATTACHMENT_MAX_BYTES", "1048576")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_MB", "0")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_BYTES", "1048576")
	if g := got(); g != [2]int64{16 << 20, 1 << 20} {
		t.Errorf("invalid MB with a bytes setting = %v, want the defaults", g)
	}

	// Above the ceiling (100 MB file, 25 MB images) is as unusable as a typo:
	// the default is used. The ceiling itself is accepted.
	clear()
	t.Setenv("ATTACHMENT_MAX_MB", "100.5")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_MB", "26")
	if g := got(); g != [2]int64{16 << 20, 1 << 20} {
		t.Errorf("above the ceiling = %v, want the defaults", g)
	}
	t.Setenv("ATTACHMENT_MAX_MB", "100")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_MB", "25")
	if g := got(); g != [2]int64{100 << 20, 25 << 20} {
		t.Errorf("at the ceiling = %v, want 100 / 25 MiB", g)
	}
	clear()
	t.Setenv("ATTACHMENT_MAX_BYTES", "209715200")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_BYTES", "52428800")
	if g := got(); g != [2]int64{16 << 20, 1 << 20} {
		t.Errorf("bytes above the ceiling = %v, want the defaults", g)
	}

	// A typo costs the override, not the service.
	clear()
	t.Setenv("ATTACHMENT_MAX_MB", "lots")
	t.Setenv("INLINE_IMAGES_TOTAL_MAX_MB", "-5")
	if g := got(); g != [2]int64{16 << 20, 1 << 20} {
		t.Errorf("bad values did not fall back to the defaults: %v", g)
	}
}

// TestLoad_LongOpenCasesReportSets pins the long-open cases report's two
// filter sets: the defaults, comma-list trimming with blanks dropped, and a
// blank value falling back to the default rather than emptying the set.
func TestLoad_LongOpenCasesReportSets(t *testing.T) {
	t.Setenv("LONG_OPEN_CASES_REPORT_PROJECT_TYPES", "")
	t.Setenv("LONG_OPEN_CASES_REPORT_EXCLUDED_TAGS", "")
	c := Load()
	if want := []string{"Subscription", "Managed Cloud Subscription", "Cloud Support", "Development Support", "Professional Services"}; !reflect.DeepEqual(c.LongOpenCasesReportProjectTypes, want) {
		t.Errorf("default project types = %v, want %v", c.LongOpenCasesReportProjectTypes, want)
	}
	if want := []string{"migrartion", "migration-assistance"}; !reflect.DeepEqual(c.LongOpenCasesReportExcludedTags, want) {
		t.Errorf("default excluded tags = %v, want %v", c.LongOpenCasesReportExcludedTags, want)
	}

	t.Setenv("LONG_OPEN_CASES_REPORT_PROJECT_TYPES", " Subscription , ,Cloud Support,")
	t.Setenv("LONG_OPEN_CASES_REPORT_EXCLUDED_TAGS", "a, b")
	c = Load()
	if want := []string{"Subscription", "Cloud Support"}; !reflect.DeepEqual(c.LongOpenCasesReportProjectTypes, want) {
		t.Errorf("project types = %v, want %v (trimmed, blanks dropped)", c.LongOpenCasesReportProjectTypes, want)
	}
	if want := []string{"a", "b"}; !reflect.DeepEqual(c.LongOpenCasesReportExcludedTags, want) {
		t.Errorf("excluded tags = %v, want %v", c.LongOpenCasesReportExcludedTags, want)
	}

	// Only commas and spaces is as good as blank: the default applies.
	t.Setenv("LONG_OPEN_CASES_REPORT_PROJECT_TYPES", " , ,")
	if got := Load().LongOpenCasesReportProjectTypes; len(got) != 5 {
		t.Errorf("project types from a blank-only list = %v, want the 5 defaults", got)
	}
}

// TestLoad_OpenBeforeYesterdayReportSets pins the open-before-yesterday
// variant's two project type sets: the defaults, trimming, and a blank value
// falling back to the default.
func TestLoad_OpenBeforeYesterdayReportSets(t *testing.T) {
	t.Setenv("OPEN_BEFORE_YESTERDAY_REPORT_PROJECT_TYPES", "")
	t.Setenv("OPEN_BEFORE_YESTERDAY_REPORT_PRODUCT_PROJECT_TYPES", " , ")
	c := Load()
	if want := []string{"Subscription", "Managed Cloud Subscription"}; !reflect.DeepEqual(c.OpenBeforeYesterdayReportProjectTypes, want) {
		t.Errorf("default project types = %v, want %v", c.OpenBeforeYesterdayReportProjectTypes, want)
	}
	if want := []string{"Cloud Support"}; !reflect.DeepEqual(c.OpenBeforeYesterdayReportProductProjectTypes, want) {
		t.Errorf("default product project types = %v, want %v", c.OpenBeforeYesterdayReportProductProjectTypes, want)
	}
	t.Setenv("OPEN_BEFORE_YESTERDAY_REPORT_PROJECT_TYPES", " A , ,B")
	t.Setenv("OPEN_BEFORE_YESTERDAY_REPORT_PRODUCT_PROJECT_TYPES", "C")
	c = Load()
	if want := []string{"A", "B"}; !reflect.DeepEqual(c.OpenBeforeYesterdayReportProjectTypes, want) {
		t.Errorf("project types = %v, want %v", c.OpenBeforeYesterdayReportProjectTypes, want)
	}
	if want := []string{"C"}; !reflect.DeepEqual(c.OpenBeforeYesterdayReportProductProjectTypes, want) {
		t.Errorf("product project types = %v, want %v", c.OpenBeforeYesterdayReportProductProjectTypes, want)
	}
}

// TestConfig_Validate_ServiceRequestDefaultSeverity: unset means S4 and is
// valid; S1-S4 (any case, surrounding space ignored) are valid; anything else,
// S0 included, refuses to start.
func TestConfig_Validate_ServiceRequestDefaultSeverity(t *testing.T) {
	for _, v := range []string{"", "S1", "s2", " S3 ", "S4"} {
		c := baseValidConfig()
		c.ServiceRequestDefaultSeverity = v
		if err := c.Validate(); err != nil {
			t.Errorf("SERVICE_REQUEST_DEFAULT_SEVERITY %q: unexpected error %v", v, err)
		}
	}
	for _, v := range []string{"S0", "S5", "critical", "4", "S"} {
		c := baseValidConfig()
		c.ServiceRequestDefaultSeverity = v
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "SERVICE_REQUEST_DEFAULT_SEVERITY") {
			t.Errorf("SERVICE_REQUEST_DEFAULT_SEVERITY %q: error = %v, want one naming the variable", v, err)
		}
	}
	if got, _ := NormalizeServiceRequestSeverity(""); got != "S4" {
		t.Errorf("unset normalizes to %q, want S4", got)
	}
	if got, _ := NormalizeServiceRequestSeverity(" s2 "); got != "S2" {
		t.Errorf("\" s2 \" normalizes to %q, want S2", got)
	}
}

// TestConfig_Validate_AzureStorageAllOrNothing verifies the attachment storage
// settings come together: a container with no account (or an account with no
// container) would start cleanly and then fail every file transfer.
func TestConfig_Validate_AzureStorageAllOrNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		set     func(*Config)
		wantErr bool
		wantOn  bool
	}{
		"none":                  {func(*Config) {}, false, false},
		"account and container": {func(c *Config) { c.AzureStorageAccount, c.AzureStorageContainer = "acct", "files" }, false, true},
		"connection string and container": {func(c *Config) {
			c.AzureStorageConnectionString, c.AzureStorageContainer = "UseDevelopmentStorage=true", "files"
		}, false, true},
		"container only":         {func(c *Config) { c.AzureStorageContainer = "files" }, true, false},
		"account only":           {func(c *Config) { c.AzureStorageAccount = "acct" }, true, false},
		"secret with no account": {func(c *Config) { c.AzureClientSecret = "s" }, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			c := baseValidConfig()
			tc.set(&c)
			if err := c.Validate(); (err != nil) != tc.wantErr {
				t.Errorf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
			if got := c.HasAttachmentStorage(); got != tc.wantOn {
				t.Errorf("HasAttachmentStorage() = %v, want %v", got, tc.wantOn)
			}
		})
	}
}

// TestLoad_AttachmentDirectTransfers: off unless asked for, and the size above
// which a file goes direct is 16 MiB unless set.
func TestLoad_AttachmentDirectTransfers(t *testing.T) {
	cfg := Load()
	if cfg.AttachmentDirectTransfers || cfg.AttachmentDirectMinBytes != 16<<20 {
		t.Errorf("defaults = %v, %d; want off and 16 MiB", cfg.AttachmentDirectTransfers, cfg.AttachmentDirectMinBytes)
	}
	t.Setenv("ATTACHMENT_DIRECT_TRANSFERS_ENABLED", " TRUE ")
	t.Setenv("ATTACHMENT_DIRECT_MIN_MB", "12")
	cfg = Load()
	if !cfg.AttachmentDirectTransfers || cfg.AttachmentDirectMinBytes != 12<<20 {
		t.Errorf("set = %v, %d; want on and 12 MiB", cfg.AttachmentDirectTransfers, cfg.AttachmentDirectMinBytes)
	}
	t.Setenv("ATTACHMENT_DIRECT_TRANSFERS_ENABLED", "yes")
	t.Setenv("ATTACHMENT_DIRECT_MIN_MB", "not a number")
	cfg = Load()
	if cfg.AttachmentDirectTransfers || cfg.AttachmentDirectMinBytes != 16<<20 {
		t.Errorf("bad values = %v, %d; want off and the 16 MiB default", cfg.AttachmentDirectTransfers, cfg.AttachmentDirectMinBytes)
	}
}

// TestLoad_AttachmentDirectAboveFollowsLowerPortalCap: unset, the direct-transfer
// size is the lower of 16 MiB and the portal cap; an explicit value is kept.
func TestLoad_AttachmentDirectAboveFollowsLowerPortalCap(t *testing.T) {
	t.Setenv("ATTACHMENT_VIA_PORTAL_MAX_MB", "8")
	if got := Load().AttachmentDirectMinBytes; got != 8<<20 {
		t.Errorf("default with an 8 MiB portal cap = %d, want 8 MiB", got)
	}
	t.Setenv("ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB", "12")
	if got := Load().AttachmentDirectMinBytes; got != 12<<20 {
		t.Errorf("explicit = %d, want 12 MiB", got)
	}
}

// TestLoad_AttachmentDirectMax: a file sent straight to Azure may be up to 1 GiB
// by default, which is also the ceiling.
func TestLoad_AttachmentDirectMax(t *testing.T) {
	if got := Load().AttachmentDirectMaxBytes; got != 1<<30 {
		t.Errorf("default = %d, want 1 GiB", got)
	}
	t.Setenv("ATTACHMENT_DIRECT_MAX_MB", "512")
	if got := Load().AttachmentDirectMaxBytes; got != 512<<20 {
		t.Errorf("512 = %d", got)
	}
	for _, bad := range []string{"2048", "0", "-5", "lots"} {
		t.Setenv("ATTACHMENT_DIRECT_MAX_MB", bad)
		if got := Load().AttachmentDirectMaxBytes; got != 1<<30 {
			t.Errorf("%q = %d, want the 1 GiB default", bad, got)
		}
	}
}

// TestLoad_AttachmentSettingNames: the four attachment settings have clear
// names; the older names still work, and the new name wins when both are set.
func TestLoad_AttachmentSettingNames(t *testing.T) {
	// Start each case from a clean slate, so a value inherited from the
	// environment cannot change what it checks.
	clearAttachmentEnv := func(t *testing.T) {
		for _, k := range []string{
			"ATTACHMENT_VIA_PORTAL_MAX_MB", "ATTACHMENT_DIRECT_UPLOAD_ENABLED", "ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB", "ATTACHMENT_DIRECT_UPLOAD_MAX_MB",
			"ATTACHMENT_MAX_MB", "ATTACHMENT_DIRECT_TRANSFERS_ENABLED", "ATTACHMENT_DIRECT_MIN_MB", "ATTACHMENT_DIRECT_MAX_MB",
			"ATTACHMENT_MAX_BYTES", "ATTACHMENT_DIRECT_MIN_BYTES", "ATTACHMENT_DIRECT_MAX_BYTES",
		} {
			t.Setenv(k, "")
		}
	}
	t.Run("new names", func(t *testing.T) {
		clearAttachmentEnv(t)
		t.Setenv("ATTACHMENT_VIA_PORTAL_MAX_MB", "20")
		t.Setenv("ATTACHMENT_DIRECT_UPLOAD_ENABLED", "true")
		t.Setenv("ATTACHMENT_DIRECT_UPLOAD_ABOVE_MB", "16")
		t.Setenv("ATTACHMENT_DIRECT_UPLOAD_MAX_MB", "512")
		c := Load()
		if c.AttachmentMaxBytes != 20<<20 || !c.AttachmentDirectTransfers || c.AttachmentDirectMinBytes != 16<<20 || c.AttachmentDirectMaxBytes != 512<<20 {
			t.Errorf("new names = %d, %v, %d, %d", c.AttachmentMaxBytes, c.AttachmentDirectTransfers, c.AttachmentDirectMinBytes, c.AttachmentDirectMaxBytes)
		}
	})
	t.Run("older names still work", func(t *testing.T) {
		clearAttachmentEnv(t)
		t.Setenv("ATTACHMENT_MAX_MB", "30")
		t.Setenv("ATTACHMENT_DIRECT_TRANSFERS_ENABLED", "true")
		t.Setenv("ATTACHMENT_DIRECT_MIN_MB", "12")
		t.Setenv("ATTACHMENT_DIRECT_MAX_MB", "256")
		c := Load()
		if c.AttachmentMaxBytes != 30<<20 || !c.AttachmentDirectTransfers || c.AttachmentDirectMinBytes != 12<<20 || c.AttachmentDirectMaxBytes != 256<<20 {
			t.Errorf("older names = %d, %v, %d, %d", c.AttachmentMaxBytes, c.AttachmentDirectTransfers, c.AttachmentDirectMinBytes, c.AttachmentDirectMaxBytes)
		}
	})
	t.Run("the new name wins over the older one", func(t *testing.T) {
		clearAttachmentEnv(t)
		t.Setenv("ATTACHMENT_MAX_MB", "30")
		t.Setenv("ATTACHMENT_VIA_PORTAL_MAX_MB", "40")
		t.Setenv("ATTACHMENT_DIRECT_TRANSFERS_ENABLED", "true")
		t.Setenv("ATTACHMENT_DIRECT_UPLOAD_ENABLED", "false")
		c := Load()
		if c.AttachmentMaxBytes != 40<<20 || c.AttachmentDirectTransfers {
			t.Errorf("both set = %d, %v; want the new names to win", c.AttachmentMaxBytes, c.AttachmentDirectTransfers)
		}
	})
}

// TestConfig_Validate_PublicHolidaySourcesAllOrNothing checks that the holiday
// calendar and HR entity connections each validate only when all four settings
// are given or none are.
func TestConfig_Validate_PublicHolidaySourcesAllOrNothing(t *testing.T) {
	type set struct{ base, token, id, secret string }
	cases := []struct {
		name     string
		calendar set
		hr       set
		wantErr  bool
	}{
		{name: "none set"},
		{name: "calendar only, complete", calendar: set{"b", "t", "c", "s"}},
		{name: "hr only, complete", hr: set{"b", "t", "c", "s"}},
		{name: "both complete", calendar: set{"b", "t", "c", "s"}, hr: set{"b", "t", "c", "s"}},
		{name: "calendar missing secret", calendar: set{"b", "t", "c", ""}, wantErr: true},
		{name: "hr only base URL", hr: set{base: "b"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseValidConfig()
			c.HolidayCalendarBaseURL, c.HolidayCalendarTokenURL = tc.calendar.base, tc.calendar.token
			c.HolidayCalendarClientID, c.HolidayCalendarClientSecret = tc.calendar.id, tc.calendar.secret
			c.HREntityBaseURL, c.HREntityTokenURL = tc.hr.base, tc.hr.token
			c.HREntityClientID, c.HREntityClientSecret = tc.hr.id, tc.hr.secret
			err := c.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr {
				if got := c.HolidayCalendarConfigured(); got != (tc.calendar.secret != "") {
					t.Errorf("HolidayCalendarConfigured() = %v", got)
				}
				if got := c.HREntityConfigured(); got != (tc.hr.secret != "") {
					t.Errorf("HREntityConfigured() = %v", got)
				}
			}
		})
	}
}

func TestEnvIntInRange(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int
	}{
		{"unset uses the default", "", 3},
		{"lowest allowed", "2", 2},
		{"in range", "6", 6},
		{"highest allowed", "24", 24},
		{"below the range uses the default", "1", 3},
		{"above the range uses the default", "25", 3},
		{"not a number uses the default", "many", 3},
		{"zero uses the default", "0", 3},
		{"negative uses the default", "-4", 3},
		{"surrounding spaces are ignored", " 6 ", 6},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CSM_TEST_MONTHS_AHEAD", tc.value)
			if got := envIntInRange("CSM_TEST_MONTHS_AHEAD", 3, 2, 24); got != tc.want {
				t.Errorf("envIntInRange(%q) = %d, want %d", tc.value, got, tc.want)
			}
		})
	}
}

// captureWarnings returns what slog logs while the test runs.
func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// A value that is wrong in any way is reported, naming the setting and the value
// as written, before the default is used. Unset and valid values log nothing.
func TestEnvIntInRange_WarnsOnEveryKindOfBadValue(t *testing.T) {
	for _, tc := range []struct {
		value string
		warn  bool
	}{
		{"", false}, {"12", false}, {"120", false},
		{"many", true}, {"0", true}, {"-3", true}, {"11", true}, {"121", true}, {"1.5", true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			logs := captureWarnings(t)
			t.Setenv("CSM_TEST_RETENTION", tc.value)
			envIntInRange("CSM_TEST_RETENTION", 18, 12, 120)
			got := logs.String()
			if tc.warn != (got != "") {
				t.Fatalf("value %q: warning logged = %v, want %v (%q)", tc.value, got != "", tc.warn, got)
			}
			if tc.warn && (!strings.Contains(got, "CSM_TEST_RETENTION") || !strings.Contains(got, tc.value)) {
				t.Errorf("warning %q does not name the setting and the value %q", got, tc.value)
			}
		})
	}
}

// The retention setting: 18 by default, 12 to 120 accepted, anything else falls
// back to 18, so a typo can never shorten how long audit history is kept.
func TestLoad_AuditLogRetentionMonths(t *testing.T) {
	for value, want := range map[string]int{
		"": 18, "12": 12, "24": 24, "120": 120,
		"11": 18, "121": 18, "0": 18, "-6": 18, "eighteen": 18,
	} {
		t.Setenv("CSM_AUDIT_LOG_RETENTION_MONTHS", value)
		if got := Load().AuditLogRetentionMonths; got != want {
			t.Errorf("CSM_AUDIT_LOG_RETENTION_MONTHS=%q: AuditLogRetentionMonths = %d, want %d", value, got, want)
		}
	}
}

// TestLoad_AuditLogEnabled pins the audit log's switch: off unless it parses as
// true, so a typo leaves the upkeep endpoint unregistered.
func TestLoad_AuditLogEnabled(t *testing.T) {
	for value, want := range map[string]bool{
		"": false, "true": true, "TRUE": true, "1": true,
		"false": false, "0": false, "yes": false, "on": false, "garbage": false,
	} {
		t.Setenv("CSM_AUDIT_LOG_ENABLED", value)
		if got := Load().AuditLogEnabled; got != want {
			t.Errorf("CSM_AUDIT_LOG_ENABLED=%q -> %v, want %v", value, got, want)
		}
	}
}

func TestConfig_Validate_EngineeringEntity(t *testing.T) {
	tests := []struct {
		name                          string
		baseURL, tokenURL, id, secret string
		scopes                        string
		wantErr                       bool
	}{
		{name: "none set"},
		{name: "base URL only (no auth, local use)", baseURL: "http://localhost:9090"},
		{name: "all set", baseURL: "b", tokenURL: "t", id: "c", secret: "s3cr3t-value"},
		{name: "all plus scopes", baseURL: "b", tokenURL: "t", id: "c", secret: "s3cr3t-value", scopes: "x"},
		{name: "partial token settings", baseURL: "b", tokenURL: "t", id: "c", wantErr: true},
		{name: "secret only", baseURL: "b", secret: "s3cr3t-value", wantErr: true},
		{name: "token settings without base URL", tokenURL: "t", id: "c", secret: "s3cr3t-value", wantErr: true},
		{name: "scopes without base URL", scopes: "x", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidConfig()
			c.EngineeringEntityBaseURL = tt.baseURL
			c.EngineeringEntityTokenURL = tt.tokenURL
			c.EngineeringEntityClientID = tt.id
			c.EngineeringEntityClientSecret = tt.secret
			c.EngineeringEntityScopes = tt.scopes
			err := c.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.secret != "" && strings.Contains(err.Error(), tt.secret) {
				t.Fatalf("error echoes the secret: %v", err)
			}
		})
	}
}

func TestConfig_GitInternalsActive(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		base    string
		want    bool
	}{{false, "", false}, {false, "http://x", false}, {true, "", false}, {true, "http://x", true}} {
		c := Config{GitInternalsEnabled: tc.enabled, EngineeringEntityBaseURL: tc.base}
		if got := c.GitInternalsActive(); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}

func TestSplitLoginList(t *testing.T) {
	got := splitLoginList(" a , ,b[bot],,c ")
	if len(got) != 3 || got[0] != "a" || got[1] != "b[bot]" || got[2] != "c" {
		t.Fatalf("got %q", got)
	}
	if splitLoginList("") != nil {
		t.Error("empty must give none")
	}
}

func TestConfig_Validate_RejectsAMalformedBotLogin(t *testing.T) {
	c := baseValidConfig()
	c.GitInternalsBotLogins = []string{"ok-bot", "not a login"}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "GIT_INTERNALS_BOT_LOGINS") {
		t.Fatalf("err = %v", err)
	}
	c.GitInternalsBotLogins = []string{"ok-bot", "app[bot]"}
	if err := c.Validate(); err != nil {
		t.Fatalf("valid logins refused: %v", err)
	}
}

func TestConfig_GitInternalsServed(t *testing.T) {
	base := Config{GitInternalsEnabled: true, EngineeringEntityBaseURL: "http://x"}
	if !base.GitInternalsServed(true) {
		t.Error("enabled, base URL, pool: want served")
	}
	if base.GitInternalsServed(false) {
		t.Error("no pool: want not served")
	}
	off := base
	off.GitInternalsEnabled = false
	if off.GitInternalsServed(true) {
		t.Error("flag off: want not served (neither routes nor worker)")
	}
}

func TestConfig_GitInternalsCommandInterval(t *testing.T) {
	t.Setenv("GIT_INTERNALS_COMMAND_INTERVAL", "")
	if got := Load().GitInternalsCommandInterval; got != 10*time.Second {
		t.Errorf("default = %v", got)
	}
	t.Setenv("GIT_INTERNALS_COMMAND_INTERVAL", "3s")
	if got := Load().GitInternalsCommandInterval; got != 3*time.Second {
		t.Errorf("set = %v", got)
	}
}

func TestConfig_GitInternalsContentCacheTTL(t *testing.T) {
	for _, c := range []struct {
		name, env string
		want      time.Duration
	}{
		{"unset", "", 15 * time.Minute},
		{"set", "2m", 2 * time.Minute},
		{"zero turns the cache off", "0", 0},
		{"negative is the default", "-5s", 15 * time.Minute},
		{"unparseable is the default", "soon", 15 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("GIT_INTERNALS_CONTENT_CACHE_TTL", c.env)
			if got := Load().GitInternalsContentCacheTTL; got != c.want {
				t.Errorf("ttl = %v, want %v", got, c.want)
			}
		})
	}
}

func TestConfig_GitInternalsLeadDashboardCacheTTL(t *testing.T) {
	for _, c := range []struct {
		name, env string
		want      time.Duration
	}{
		{"unset", "", 30 * time.Second},
		{"set", "2m", 2 * time.Minute},
		{"zero turns the cache off", "0", 0},
		{"negative is the default", "-5s", 30 * time.Second},
		{"unparseable is the default", "soon", 30 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("GIT_INTERNALS_LEAD_DASHBOARD_CACHE_TTL", c.env)
			if got := Load().GitInternalsLeadDashboardCacheTTL; got != c.want {
				t.Errorf("ttl = %v, want %v", got, c.want)
			}
		})
	}
}

// GIT_INTERNALS_ENABLED=true without ENGINEERING_ENTITY_BASE_URL would leave the
// routes, worker and guard silently unregistered; Validate refuses it.
func TestConfig_Validate_GitInternalsRequiresEngineeringBaseURL(t *testing.T) {
	c := baseValidConfig()
	c.GitInternalsEnabled = true
	c.EngineeringEntityBaseURL = ""
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "ENGINEERING_ENTITY_BASE_URL") {
		t.Fatalf("Validate() = %v, want an error naming ENGINEERING_ENTITY_BASE_URL", err)
	}
	c.EngineeringEntityBaseURL = "https://engineering.example.test"
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() with the base URL set = %v, want nil", err)
	}
}

func TestParseWebhookHooks(t *testing.T) {
	got, err := ParseWebhookHooks(splitLoginList(" wso2-enterprise/123456789 , ,my.org_1/7 "))
	if err != nil || len(got) != 2 || got[0] != (WebhookHook{Org: "wso2-enterprise", HookID: 123456789}) || got[1] != (WebhookHook{Org: "my.org_1", HookID: 7}) {
		t.Fatalf("got %+v err=%v", got, err)
	}
	if got, err := ParseWebhookHooks(nil); err != nil || got != nil {
		t.Errorf("empty = %+v err=%v, want none", got, err)
	}
	for _, bad := range []string{"noslash", "org/abc", "/123", "org/", "org/0", "org/-5", "or g/1", "org$/1", "org/1/2", "org/12x", "a@b/1"} {
		if _, err := ParseWebhookHooks([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestConfig_Validate_RejectsABadWebhookHook(t *testing.T) {
	c := baseValidConfig()
	c.GitInternalsEnabled = true
	c.EngineeringEntityBaseURL = "https://engineering.example.com"
	c.GitInternalsWebhookHooks = []string{"wso2-enterprise/1", "org/x"}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "GIT_INTERNALS_WEBHOOK_HOOKS") {
		t.Fatalf("err = %v", err)
	}
	c.GitInternalsWebhookHooks = []string{"wso2-enterprise/1"}
	if err := c.Validate(); err != nil {
		t.Fatalf("valid hook refused: %v", err)
	}
	if h := c.WebhookHooks(); len(h) != 1 || h[0].Org != "wso2-enterprise" || h[0].HookID != 1 {
		t.Errorf("hooks = %+v", h)
	}
}

// With git internals off a webhook hook list is not validated (a bad one must not stop the
// service) and is reported as ignored; the bot logins are still validated as before.
func TestConfig_Validate_WebhookHooksIgnoredWhenGitInternalsIsOff(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	c := baseValidConfig()
	c.GitInternalsEnabled = false
	c.GitInternalsWebhookHooks = []string{"org/x"}
	if err := c.Validate(); err != nil {
		t.Fatalf("a bad hook with git internals off refused: %v", err)
	}
	if out := buf.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "GIT_INTERNALS_WEBHOOK_HOOKS") || !strings.Contains(out, "ignored") {
		t.Errorf("log = %q, want a WARN that the hooks are ignored", out)
	}
	c.GitInternalsBotLogins = []string{"bad login"}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "GIT_INTERNALS_BOT_LOGINS") {
		t.Fatalf("bot logins must still be validated while git internals is off: %v", err)
	}
}
