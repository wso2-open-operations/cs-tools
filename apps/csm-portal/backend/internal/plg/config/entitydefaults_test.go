package config

import (
	"os"
	"strings"
	"testing"
)

// PLG reaches the same entity-service as the rest of this backend, as the same
// OAuth2 application. These tests pin that it inherits those settings rather
// than keeping a second copy, because the copy is what goes stale: a deployment
// that rotates the client secret would otherwise fix csm-portal and silently
// leave PLG authenticating with the old one.
func TestEntitySettingsAreInherited(t *testing.T) {
	clearPLGEnv(t)

	cfg, err := LoadWith("does-not-exist.json", EntityDefaults{
		BaseURL:      "https://entity.example",
		TokenURL:     "https://sts.example/token",
		ClientID:     "csm-app",
		ClientSecret: "s3cret",
		Scope:        "read",
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Entity.BaseURL != "https://entity.example" {
		t.Errorf("baseURL = %q, want the inherited one", cfg.Entity.BaseURL)
	}
	if !cfg.Entity.OAuth.Enabled() {
		t.Fatal("the inherited grant should be enabled")
	}
	if cfg.Entity.OAuth.ClientID != "csm-app" || cfg.Entity.OAuth.ClientSecret != "s3cret" {
		t.Errorf("credentials not inherited: %+v", cfg.Entity.OAuth)
	}
}

// An explicit PLG_* value wins, for the case where PLG must reach entity-service
// as a different application.
func TestPLGOverridesBeatInheritance(t *testing.T) {
	clearPLGEnv(t)
	t.Setenv("PLG_ENTITY_BASE_URL", "https://plg-only.example")
	t.Setenv("PLG_ENTITY_OAUTH_CLIENT_ID", "plg-app")

	cfg, err := LoadWith("does-not-exist.json", EntityDefaults{
		BaseURL:      "https://entity.example",
		TokenURL:     "https://sts.example/token",
		ClientID:     "csm-app",
		ClientSecret: "s3cret",
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Entity.BaseURL != "https://plg-only.example" {
		t.Errorf("baseURL = %q, want the override", cfg.Entity.BaseURL)
	}
	if cfg.Entity.OAuth.ClientID != "plg-app" {
		t.Errorf("clientID = %q, want the override", cfg.Entity.OAuth.ClientID)
	}
	// Anything the override did not name is still inherited.
	if cfg.Entity.OAuth.ClientSecret != "s3cret" {
		t.Errorf("clientSecret = %q, want the inherited one", cfg.Entity.OAuth.ClientSecret)
	}
}

// With nothing to inherit and nothing set, startup fails. It used to default to
// http://localhost:8200, which meant a deployment that forgot the variable came
// up healthy and failed every PLG request against a port that was not there.
func TestMissingEntityBaseURLIsFatal(t *testing.T) {
	clearPLGEnv(t)

	_, err := LoadWith("does-not-exist.json", EntityDefaults{})
	if err == nil {
		t.Fatal("want an error when no base URL is available from anywhere")
	}
	if !strings.Contains(err.Error(), "entity.baseUrl") {
		t.Errorf("error should name the setting, got: %v", err)
	}
}

// A half-configured grant is refused rather than carried to the first request,
// where it would look like an authorisation problem instead of a config one.
func TestPartialEntityGrantIsRefused(t *testing.T) {
	clearPLGEnv(t)

	_, err := LoadWith("does-not-exist.json", EntityDefaults{
		BaseURL:  "https://entity.example",
		ClientID: "csm-app", // no token URL, no secret
	})
	if err == nil {
		t.Fatal("want an error for a grant missing tokenUrl and clientSecret")
	}
	if !strings.Contains(err.Error(), "entity.oauth2") {
		t.Errorf("error should name the block, got: %v", err)
	}
}

// The client secret must not reach a log.
func TestEntityClientSecretIsRedacted(t *testing.T) {
	clearPLGEnv(t)

	cfg, err := LoadWith("does-not-exist.json", EntityDefaults{
		BaseURL:      "https://entity.example",
		TokenURL:     "https://sts.example/token",
		ClientID:     "csm-app",
		ClientSecret: "s3cret",
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.Redacted().Entity.OAuth.ClientSecret; got != "********" {
		t.Errorf("redacted secret = %q", got)
	}
	if cfg.Entity.OAuth.ClientSecret != "s3cret" {
		t.Error("Redacted must not mutate the original")
	}
}

// clearPLGEnv removes any PLG_* variable the ambient environment happens to
// carry, so these tests describe the code rather than the developer's shell.
func clearPLGEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "PLG_") {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
}

// The Cloud Directory API is reached as its own machine client on the WSO2
// Cloud identity platform, not as the shared OAuth2 application, so none of
// the shared credentials may leak into it.
func TestCloudGrantIsNotInherited(t *testing.T) {
	clearPLGEnv(t)
	for _, k := range []string{"CLOUD_API_TOKEN_URL", "CLOUD_API_CLIENT_ID", "CLOUD_API_CLIENT_SECRET", "CLOUD_API_SCOPES"} {
		t.Setenv(k, "")
	}
	// A loopback base needs no grant, so the shared credentials show through
	// only if they leak into it.
	t.Setenv("CLOUD_API_BASE_URL", "http://localhost:9300")

	cfg, err := LoadWith("does-not-exist.json", EntityDefaults{
		BaseURL:      "https://entity.example",
		TokenURL:     "https://sts.example/token",
		ClientID:     "csm-app",
		ClientSecret: "s3cret",
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Cloud.OAuth.Enabled() {
		t.Errorf("the cloud grant inherited the shared credentials: %+v", cfg.Cloud.OAuth)
	}
	if cfg.Cloud.OrgPath != "/orgs/{orgId}" || cfg.Cloud.UserEmailPath != "/users/{userId}/email" {
		t.Errorf("paths = %q, %q", cfg.Cloud.OrgPath, cfg.Cloud.UserEmailPath)
	}

	t.Setenv("CLOUD_API_BASE_URL", "https://cloud.example/directory")
	t.Setenv("CLOUD_API_TOKEN_URL", "https://accounts.cloud.example/oauth2/token")
	t.Setenv("CLOUD_API_CLIENT_ID", "CSM_PORTAL")
	t.Setenv("CLOUD_API_CLIENT_SECRET", "cloud-secret")
	cfg, err = LoadWith("does-not-exist.json", EntityDefaults{BaseURL: "https://entity.example"})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Cloud.OAuth.ClientID != "CSM_PORTAL" || cfg.Redacted().Cloud.OAuth.ClientSecret != "********" {
		t.Errorf("cloud grant = %+v", cfg.Redacted().Cloud.OAuth)
	}
}

// A daily reveal limit below the per-minute one is kept; only an unset one is defaulted.
func TestRevealDailyLimitIsDefaultedOnlyWhenUnset(t *testing.T) {
	clearPLGEnv(t)
	for perDay, want := range map[string]int{"": 300, "0": 300, "5": 5, "500": 500} {
		t.Setenv("PLG_REVEAL_LIMIT_PER_MINUTE", "20")
		t.Setenv("PLG_REVEAL_LIMIT_PER_DAY", perDay)
		cfg, err := LoadWith("does-not-exist.json", EntityDefaults{BaseURL: "https://entity.example"})
		if err != nil || cfg.Reveal.PerDay != want {
			t.Errorf("PLG_REVEAL_LIMIT_PER_DAY=%q: perDay %d, %v; want %d", perDay, cfg.Reveal.PerDay, err, want)
		}
	}
}

// The Cloud client sends a bearer token and reads personal data: plaintext only to loopback.
func TestCloudBaseURLMustBeHTTPSUnlessLoopback(t *testing.T) {
	clearPLGEnv(t)
	for _, k := range []string{"CLOUD_API_TOKEN_URL", "CLOUD_API_CLIENT_ID", "CLOUD_API_CLIENT_SECRET", "CLOUD_API_SCOPES"} {
		t.Setenv(k, "")
	}
	t.Setenv("CLOUD_API_TOKEN_URL", "https://accounts.cloud.example/oauth2/token")
	t.Setenv("CLOUD_API_CLIENT_ID", "CSM_PORTAL")
	t.Setenv("CLOUD_API_CLIENT_SECRET", "cloud-secret")
	for base, ok := range map[string]bool{
		"https://cloud.example/directory":       true,
		"http://localhost:9300":                 true,
		"http://127.0.0.1:9300":                 true,
		"http://cloud.example/directory":        false,
		"http://user:pass@cloud.example/secret": false,
		"cloud.example":                         false,
	} {
		t.Setenv("CLOUD_API_BASE_URL", base)
		_, err := LoadWith("does-not-exist.json", EntityDefaults{BaseURL: "https://entity.example"})
		if (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok=%v", base, err, ok)
		}
		if err != nil && strings.Contains(err.Error(), "pass") {
			t.Errorf("%s: the error quotes the URL: %v", base, err)
		}
	}
}

// A remote Cloud base URL with no OAuth grant would fail every reveal with a
// 401, so it is refused at startup, without quoting any value.
func TestCloudBaseURLWithoutTheGrantIsRefused(t *testing.T) {
	clearPLGEnv(t)
	for _, k := range []string{"CLOUD_API_TOKEN_URL", "CLOUD_API_CLIENT_ID", "CLOUD_API_CLIENT_SECRET", "CLOUD_API_SCOPES"} {
		t.Setenv(k, "")
	}
	t.Setenv("CLOUD_API_BASE_URL", "https://cloud.example/directory")
	_, err := LoadWith("does-not-exist.json", EntityDefaults{BaseURL: "https://entity.example"})
	if err == nil || !strings.Contains(err.Error(), "CLOUD_API_CLIENT_ID") {
		t.Fatalf("err = %v, want a refusal naming the missing settings", err)
	}
}

// A zero or negative timeout would mean no timeout in net/http: it is defaulted.
func TestNonPositiveTimeoutsAreDefaulted(t *testing.T) {
	clearPLGEnv(t)
	t.Setenv("CLOUD_API_BASE_URL", "http://localhost:9300")
	for _, v := range []string{"-1", "0"} {
		t.Setenv("CLOUD_API_TIMEOUT_SECONDS", v)
		cfg, err := LoadWith("does-not-exist.json", EntityDefaults{BaseURL: "https://entity.example"})
		if err != nil || cfg.Cloud.TimeoutSeconds != 10 {
			t.Errorf("CLOUD_API_TIMEOUT_SECONDS=%s: %d, %v; want 10", v, cfg.Cloud.TimeoutSeconds, err)
		}
	}
}

// The EU Cloud has its own base URL, token URL and secret and shares the US client id:
// all three or none, and it needs the US Cloud (its fallback and client id) set too.
func TestEUCloudNeedsItsSettingsTogether(t *testing.T) {
	setUS := func() {
		clearPLGEnv(t)
		for _, k := range []string{"CLOUD_API_EU_BASE_URL", "CLOUD_API_EU_TOKEN_URL", "CLOUD_API_EU_CLIENT_SECRET"} {
			t.Setenv(k, "")
		}
		t.Setenv("CLOUD_API_BASE_URL", "https://us.cloud.example/directory")
		t.Setenv("CLOUD_API_TOKEN_URL", "https://accounts.us.cloud.example/oauth2/token")
		t.Setenv("CLOUD_API_CLIENT_ID", "CSM_PORTAL")
		t.Setenv("CLOUD_API_CLIENT_SECRET", "us-secret")
	}
	load := func() (*Config, error) {
		return LoadWith("does-not-exist.json", EntityDefaults{BaseURL: "https://entity.example"})
	}

	setUS()
	if cfg, err := load(); err != nil || cfg.Cloud.EU.Enabled() {
		t.Fatalf("no EU settings: %+v, %v; want fine and off", cfg, err)
	}

	setUS()
	t.Setenv("CLOUD_API_EU_BASE_URL", "https://eu.cloud.example/directory")
	t.Setenv("CLOUD_API_EU_TOKEN_URL", "https://accounts.eu.cloud.example/oauth2/token")
	t.Setenv("CLOUD_API_EU_CLIENT_SECRET", "eu-secret")
	cfg, err := load()
	if err != nil || !cfg.Cloud.EU.Enabled() {
		t.Fatalf("full EU settings: %v; want accepted", err)
	}
	if g := cfg.Cloud.EUOAuth(); g.ClientID != "CSM_PORTAL" || g.ClientSecret != "eu-secret" || g.TokenURL != "https://accounts.eu.cloud.example/oauth2/token" {
		t.Errorf("EU grant = %+v, want its own token URL and secret with the shared client id", g)
	}
	if red := cfg.Redacted(); red.Cloud.EU.ClientSecret != "********" || red.Cloud.OAuth.ClientSecret != "********" {
		t.Errorf("a client secret survived redaction: %+v", red.Cloud)
	}

	for _, missing := range []string{"CLOUD_API_EU_BASE_URL", "CLOUD_API_EU_TOKEN_URL", "CLOUD_API_EU_CLIENT_SECRET"} {
		setUS()
		t.Setenv("CLOUD_API_EU_BASE_URL", "https://eu.cloud.example/directory")
		t.Setenv("CLOUD_API_EU_TOKEN_URL", "https://accounts.eu.cloud.example/oauth2/token")
		t.Setenv("CLOUD_API_EU_CLIENT_SECRET", "eu-secret")
		t.Setenv(missing, "")
		if _, err := load(); err == nil || !strings.Contains(err.Error(), missing) || strings.Contains(err.Error(), "eu-secret") {
			t.Errorf("without %s: err = %v, want a refusal naming it", missing, err)
		}
	}

	setUS()
	t.Setenv("CLOUD_API_EU_BASE_URL", "http://eu.cloud.example/directory")
	t.Setenv("CLOUD_API_EU_TOKEN_URL", "https://accounts.eu.cloud.example/oauth2/token")
	t.Setenv("CLOUD_API_EU_CLIENT_SECRET", "eu-secret")
	if _, err := load(); err == nil {
		t.Error("a plaintext remote EU base URL was accepted")
	}

	// No US Cloud: the EU one has no fallback or client id to share.
	setUS()
	t.Setenv("CLOUD_API_BASE_URL", "")
	t.Setenv("CLOUD_API_EU_BASE_URL", "https://eu.cloud.example/directory")
	t.Setenv("CLOUD_API_EU_TOKEN_URL", "https://accounts.eu.cloud.example/oauth2/token")
	t.Setenv("CLOUD_API_EU_CLIENT_SECRET", "eu-secret")
	if _, err := load(); err == nil {
		t.Error("an EU Cloud without the US one was accepted")
	}
}

// A token URL can carry credentials (userinfo, a query token), and a configuration
// error reaches the startup log, so no token URL error may quote the URL, for the US
// and the EU Cloud alike.
func TestTokenURLErrorsNeverQuoteTheURL(t *testing.T) {
	clearPLGEnv(t)
	for _, k := range []string{"CLOUD_API_EU_BASE_URL", "CLOUD_API_EU_TOKEN_URL", "CLOUD_API_EU_CLIENT_SECRET"} {
		t.Setenv(k, "")
	}
	t.Setenv("CLOUD_API_BASE_URL", "https://us.cloud.example/directory")
	t.Setenv("CLOUD_API_CLIENT_ID", "CSM_PORTAL")
	t.Setenv("CLOUD_API_CLIENT_SECRET", "us-secret")
	load := func() error {
		_, err := LoadWith("does-not-exist.json", EntityDefaults{BaseURL: "https://entity.example"})
		return err
	}

	// Plaintext to a remote host, and a URL that cannot be parsed, each carrying a credential.
	for _, bad := range []string{"http://user:hunter2@accounts.cloud.example/oauth2/token", "ht tp://x:hunter2@%zz"} {
		t.Setenv("CLOUD_API_TOKEN_URL", bad)
		t.Setenv("CLOUD_API_EU_BASE_URL", "")
		if err := load(); err == nil || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "accounts.cloud") {
			t.Errorf("US token URL %q: err = %v, want a refusal that does not quote it", bad, err)
		}
	}

	t.Setenv("CLOUD_API_TOKEN_URL", "https://accounts.us.cloud.example/oauth2/token")
	t.Setenv("CLOUD_API_EU_BASE_URL", "https://eu.cloud.example/directory")
	t.Setenv("CLOUD_API_EU_CLIENT_SECRET", "eu-secret")
	for _, bad := range []string{"http://user:hunter2@accounts.eu.example/oauth2/token", "ht tp://x:hunter2@%zz"} {
		t.Setenv("CLOUD_API_EU_TOKEN_URL", bad)
		if err := load(); err == nil || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "accounts.eu") {
			t.Errorf("EU token URL %q: err = %v, want a refusal that does not quote it", bad, err)
		}
	}
}
