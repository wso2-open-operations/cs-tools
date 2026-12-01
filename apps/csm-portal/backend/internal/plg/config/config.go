// Package config loads runtime configuration for the PLG CS portal backend.
//
// Configuration comes from a JSON file (default ./config.json, override with
// PLG_CONFIG_FILE or the -config flag). Every value can also be overridden by
// an environment variable, which is what a container deployment will use — the
// file is for local development.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// ServerConfig describes how the HTTP server is exposed.
type ServerConfig struct {
	Port int `json:"port"`
	// AllowedOrigins is the CORS allow-list for the local webapp dev server.
	// Empty disables CORS handling entirely.
	AllowedOrigins []string `json:"allowedOrigins"`
	// RequestTimeoutSeconds bounds every request. Zero means 15.
	RequestTimeoutSeconds int `json:"requestTimeoutSeconds"`
}

// OAuth2Config describes the client-credentials grant the portal uses to reach a
// protected queue.
//
// Client credentials rather than any interactive flow, because the portal acts
// as itself: there is no user behind a background poll and nothing to consent
// to.
type OAuth2Config struct {
	// TokenURL is the authorisation server's token endpoint.
	TokenURL string `json:"tokenUrl"`
	// ClientID and ClientSecret identify the portal. Sent as HTTP Basic
	// credentials, which is what RFC 6749 prefers and what Choreo's STS accepts.
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// Scope is optional and passed through verbatim when set.
	Scope string `json:"scope"`
}

// Enabled reports whether the client-credentials grant is configured at all.
// Any one field being present counts, so a half-filled block is caught by
// validate rather than silently ignored.
func (o OAuth2Config) Enabled() bool {
	return o.TokenURL != "" || o.ClientID != "" || o.ClientSecret != ""
}

// validate refuses a half-configured grant, and refuses to put a client secret
// on the wire in plaintext.

// validateNamed is validate with the configuration block's name in the message,
// so a failure says which grant is wrong when there is more than one.
func (o OAuth2Config) validateNamed(what string) error {
	if !o.Enabled() {
		return nil
	}

	var missing []string
	if o.TokenURL == "" {
		missing = append(missing, "tokenUrl")
	}
	if o.ClientID == "" {
		missing = append(missing, "clientId")
	}
	if o.ClientSecret == "" {
		missing = append(missing, "clientSecret")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s is missing %s — a client-credentials grant needs all three",
			what, strings.Join(missing, " and "))
	}

	u, err := url.Parse(o.TokenURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		// The URL is never quoted: it can carry credentials, and this error reaches the startup log.
		return fmt.Errorf("%s.tokenUrl must be an absolute http(s) URL", what)
	}
	// A client secret over plaintext HTTP is readable by anything on the path.
	// Permitted against loopback, because that is how this gets tested.
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return fmt.Errorf("%s.tokenUrl is plaintext http to a remote host — "+
			"the client secret would travel in the clear", what)
	}
	return nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// Config is the fully resolved runtime configuration.
type Config struct {
	// Entity is where the data lives. The BFF has no database of its own — it
	// reaches entity-service over HTTP, so this is a base URL.
	Entity  EntityConfig  `json:"entity"`
	Cloud   CloudConfig   `json:"cloud"`
	Reveal  RevealConfig  `json:"reveal"`
	Server  ServerConfig  `json:"server"`
	Logging LoggingConfig `json:"logging"`
}

// CloudConfig points the reveal at the WSO2 Cloud Directory API. Optional:
// without BaseURL, stored names still reveal and cloud ones report FAILED.
type CloudConfig struct {
	// BaseURL is the Cloud API's root. CLOUD_API_BASE_URL.
	BaseURL string `json:"baseUrl"`
	// OrgPath: CLOUD_API_ORG_PATH, default /orgs/{orgId}.
	OrgPath string `json:"orgPath"`
	// UserEmailPath: CLOUD_API_USER_EMAIL_PATH, default /users/{userId}/email.
	UserEmailPath string `json:"userEmailPath"`
	// OAuth is the API's own client (CSM_PORTAL), never the shared one:
	// CLOUD_API_TOKEN_URL, _CLIENT_ID, _CLIENT_SECRET, _SCOPES.
	OAuth OAuth2Config `json:"oauth2"`
	// TimeoutSeconds bounds one call. Defaults to 10.
	TimeoutSeconds int `json:"timeoutSeconds"`
	// EU is the EU Cloud, used for an organisation whose signup region is eu; the
	// settings above are the US (default) Cloud, which also answers an organisation
	// with no region or another one. Its client id, scopes and paths are shared.
	EU CloudRegionConfig `json:"eu"`
}

// CloudRegionConfig is what differs for one more region's Cloud: its own base URL,
// token URL and client secret. CLOUD_API_EU_BASE_URL, _TOKEN_URL and _CLIENT_SECRET.
type CloudRegionConfig struct {
	BaseURL      string `json:"baseUrl"`
	TokenURL     string `json:"tokenUrl"`
	ClientSecret string `json:"clientSecret"`
}

// Enabled reports whether any of the region's settings is present, so a partial set
// is caught by validation rather than ignored.
func (r CloudRegionConfig) Enabled() bool {
	return r.BaseURL != "" || r.TokenURL != "" || r.ClientSecret != ""
}

// EUOAuth is the EU Cloud's grant: its own token URL and secret with the shared client id and scope.
func (c CloudConfig) EUOAuth() OAuth2Config {
	return OAuth2Config{
		TokenURL: c.EU.TokenURL, ClientID: c.OAuth.ClientID,
		ClientSecret: c.EU.ClientSecret, Scope: c.OAuth.Scope,
	}
}

// RevealConfig caps reveals per user: PLG_REVEAL_LIMIT_PER_MINUTE (default 20)
// and PLG_REVEAL_LIMIT_PER_DAY (default 300).
type RevealConfig struct {
	PerMinute int `json:"perMinute"`
	PerDay    int `json:"perDay"`
}

// Enabled reports whether the Cloud API is configured.
func (c CloudConfig) Enabled() bool { return strings.TrimSpace(c.BaseURL) != "" }

// EntityConfig points the BFF at entity-service.
//
// No credentials. entity-service has no authentication — its security is
// network placement — so there is nothing to configure. When the slice merges
// and sits behind the Choreo gateway this grows a client-credentials block, and
// nothing else here changes.
type EntityConfig struct {
	// BaseURL is entity-service's root, e.g. http://localhost:8200.
	//
	// Left empty, it is filled from what csm-portal already knows — see
	// EntityDefaults. PLG and csm-portal talk to the same entity-service, so
	// this only needs setting when they must differ.
	BaseURL string `json:"baseUrl"`

	// OAuth is the client-credentials grant used to reach entity-service.
	//
	// entity-service sits behind a gateway that requires a token, and PLG
	// authenticates as the same OAuth2 application as every other upstream
	// client in this backend. Normally inherited from csm-portal rather than
	// configured here — see EntityDefaults.
	OAuth OAuth2Config `json:"oauth2"`
	// TimeoutSeconds bounds one call. Defaults to 20.
	TimeoutSeconds int `json:"timeoutSeconds"`
}

// LoggingConfig is the one place logging is configured.
//
// Both fields exist because a deployment wants something different from a
// laptop. Locally, text at DEBUG is readable and greppable; in a platform that
// collects stdout into a searchable store, JSON at INFO means every line's
// correlation id, user and status are queryable fields rather than substrings
// somebody has to write a regex for.
type LoggingConfig struct {
	// Level is DEBUG, INFO, WARN or ERROR. Anything below it is dropped before
	// it is formatted, so a silenced DEBUG line costs almost nothing.
	Level string `json:"level"`

	// Format is "text" or "json".
	Format string `json:"format"`
}

// Load reads the JSON config file at path (a missing file is not an error —
// environment variables alone can supply everything), applies environment
// overrides, fills in defaults, and validates the result.
// EntityDefaults is what csm-portal already knows about entity-service, handed
// to PLG so it does not keep a second copy of settings describing one service.
//
// PLG's own PLG_* settings win where they are set; anything left empty is
// filled from here. In practice nothing needs setting: both halves of this
// process talk to the same entity-service as the same OAuth2 application.
type EntityDefaults struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
	Scope        string
}

// Load reads the configuration with no inherited defaults. Used by tests; the
// server calls LoadWith so PLG inherits csm-portal's entity-service settings.
func Load(path string) (*Config, error) { return LoadWith(path, EntityDefaults{}) }

// LoadWith reads the configuration, filling anything PLG did not set from d.
func LoadWith(path string, d EntityDefaults) (*Config, error) {
	cfg := defaults()

	if path == "" {
		path = envOr("PLG_CONFIG_FILE", "config.json")
	}

	raw, err := os.ReadFile(path) // #nosec G304 -- operator-supplied config path
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, cfg); err != nil {
			return nil, fmt.Errorf("parse config file %s: %w", path, err)
		}
	case errors.Is(err, fs.ErrNotExist):
		// Fall through: environment variables must supply the required values.
	default:
		return nil, fmt.Errorf("read config file %s: %w", path, err)
	}

	applyEnvOverrides(cfg)
	applyEntityDefaults(cfg, d)
	applyDefaults(cfg)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func defaults() *Config {
	return &Config{
		Entity: EntityConfig{TimeoutSeconds: 20},
		Server: ServerConfig{Port: 8100},
	}
}

// applyEntityDefaults inherits csm-portal's entity-service settings for every
// field PLG left empty. Called after the environment, so an explicit PLG_* value
// always wins.
func applyEntityDefaults(c *Config, d EntityDefaults) {
	if c.Entity.BaseURL == "" {
		c.Entity.BaseURL = d.BaseURL
	}
	if c.Entity.OAuth.TokenURL == "" {
		c.Entity.OAuth.TokenURL = d.TokenURL
	}
	if c.Entity.OAuth.ClientID == "" {
		c.Entity.OAuth.ClientID = d.ClientID
	}
	if c.Entity.OAuth.ClientSecret == "" {
		c.Entity.OAuth.ClientSecret = d.ClientSecret
	}
	if c.Entity.OAuth.Scope == "" {
		c.Entity.OAuth.Scope = d.Scope
	}
}

func applyDefaults(c *Config) {
	if c.Entity.TimeoutSeconds <= 0 {
		c.Entity.TimeoutSeconds = 20
	}
	if c.Cloud.OrgPath == "" {
		c.Cloud.OrgPath = "/orgs/{orgId}"
	}
	if c.Cloud.UserEmailPath == "" {
		c.Cloud.UserEmailPath = "/users/{userId}/email"
	}
	if c.Cloud.TimeoutSeconds <= 0 {
		c.Cloud.TimeoutSeconds = 10
	}
	if c.Reveal.PerMinute <= 0 {
		c.Reveal.PerMinute = 20
	}
	// Only an unset limit is defaulted: a daily limit below the per-minute one is
	// a deliberate choice, and simply binds first.
	if c.Reveal.PerDay <= 0 {
		c.Reveal.PerDay = max(300, c.Reveal.PerMinute)
	}
	if c.Server.Port == 0 {
		c.Server.Port = 8090
	}
	if c.Server.RequestTimeoutSeconds <= 0 {
		c.Server.RequestTimeoutSeconds = 15
	}
	if c.Logging.Level == "" {
		// INFO, not ERROR: the access log and the poller's per-batch summary are
		// INFO, and they are the two things anyone actually wants when asking
		// what the portal has been doing.
		c.Logging.Level = "INFO"
	}
	if c.Logging.Format == "" {
		// Text by default so a laptop's terminal stays readable. Deployments set
		// json, which is what makes the fields queryable.
		c.Logging.Format = "text"
	}

}

func applyEnvOverrides(c *Config) {
	setString(&c.Entity.BaseURL, "PLG_ENTITY_BASE_URL")
	// Overrides, for the unusual case where PLG must reach entity-service as a
	// different application than the rest of this backend. Normally unset.
	setString(&c.Entity.OAuth.TokenURL, "PLG_ENTITY_OAUTH_TOKEN_URL")
	setString(&c.Entity.OAuth.ClientID, "PLG_ENTITY_OAUTH_CLIENT_ID")
	setString(&c.Entity.OAuth.ClientSecret, "PLG_ENTITY_OAUTH_CLIENT_SECRET")
	setString(&c.Entity.OAuth.Scope, "PLG_ENTITY_SCOPES")
	setInt(&c.Entity.TimeoutSeconds, "PLG_ENTITY_TIMEOUT_SECONDS")
	// The Cloud API, for the reveal.
	setString(&c.Cloud.BaseURL, "CLOUD_API_BASE_URL")
	setString(&c.Cloud.OAuth.TokenURL, "CLOUD_API_TOKEN_URL")
	setString(&c.Cloud.OAuth.ClientID, "CLOUD_API_CLIENT_ID")
	setString(&c.Cloud.OAuth.ClientSecret, "CLOUD_API_CLIENT_SECRET")
	setString(&c.Cloud.OAuth.Scope, "CLOUD_API_SCOPES")
	setString(&c.Cloud.OrgPath, "CLOUD_API_ORG_PATH")
	setString(&c.Cloud.UserEmailPath, "CLOUD_API_USER_EMAIL_PATH")
	setInt(&c.Cloud.TimeoutSeconds, "CLOUD_API_TIMEOUT_SECONDS")
	setString(&c.Cloud.EU.BaseURL, "CLOUD_API_EU_BASE_URL")
	setString(&c.Cloud.EU.TokenURL, "CLOUD_API_EU_TOKEN_URL")
	setString(&c.Cloud.EU.ClientSecret, "CLOUD_API_EU_CLIENT_SECRET")
	setInt(&c.Reveal.PerMinute, "PLG_REVEAL_LIMIT_PER_MINUTE")
	setInt(&c.Reveal.PerDay, "PLG_REVEAL_LIMIT_PER_DAY")
	setInt(&c.Server.Port, "PLG_SERVER_PORT")
	// The only config.json key that had no environment override. It mattered
	// because Choreo deploys from environment variables alone: the value was
	// reachable in a local config file and unreachable in the place it would
	// actually need tuning.
	setInt(&c.Server.RequestTimeoutSeconds, "PLG_SERVER_REQUEST_TIMEOUT_SECONDS")
	if v := os.Getenv("PLG_ALLOWED_ORIGINS"); v != "" {
		c.Server.AllowedOrigins = splitList(v)
	}
	setString(&c.Logging.Level, "PLG_LOG_LEVEL")
	setString(&c.Logging.Format, "PLG_LOG_FORMAT")

}

// splitList parses a comma-separated environment variable.
func splitList(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// Validate reports configuration that would fail at runtime in a confusing way.
func (c *Config) Validate() error {
	// The one setting a deployment cannot be without. A BFF that cannot reach
	// entity-service has no data at all, so this fails at startup rather than on
	// the first request.
	if strings.TrimSpace(c.Entity.BaseURL) == "" {
		return errors.New("entity.baseUrl is required — normally inherited from " +
			"CUSTOMER_ENTITY_BASE_URL, or set PLG_ENTITY_BASE_URL to override it")
	}
	if err := c.Entity.OAuth.validateNamed("entity.oauth2"); err != nil {
		return err
	}
	if !strings.HasPrefix(c.Entity.BaseURL, "http://") && !strings.HasPrefix(c.Entity.BaseURL, "https://") {
		return fmt.Errorf("entity.baseUrl %q must be an absolute http(s) URL", c.Entity.BaseURL)
	}
	if c.Cloud.Enabled() {
		// The client sends a bearer token there and reads names and emails back,
		// so plaintext is allowed against loopback only. The URL is never quoted:
		// it can carry credentials.
		u, err := url.Parse(c.Cloud.BaseURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("cloud.baseUrl must be an absolute http(s) URL")
		}
		if u.Scheme == "http" && !isLoopback(u.Hostname()) {
			return errors.New("cloud.baseUrl is plaintext http to a remote host; use https")
		}
		if !strings.Contains(c.Cloud.OrgPath, "{orgId}") {
			return fmt.Errorf("cloud.orgPath %q must contain {orgId}", c.Cloud.OrgPath)
		}
		if !strings.Contains(c.Cloud.UserEmailPath, "{userId}") {
			return fmt.Errorf("cloud.userEmailPath %q must contain {userId}", c.Cloud.UserEmailPath)
		}
		if err := c.Cloud.OAuth.validateNamed("cloud.oauth2"); err != nil {
			return err
		}
		// Without the grant every reveal would fail 401 at request time.
		if !isLoopback(u.Hostname()) && !c.Cloud.OAuth.Enabled() {
			return errors.New("cloud.baseUrl is set without the OAuth grant: set " +
				"CLOUD_API_TOKEN_URL, CLOUD_API_CLIENT_ID and CLOUD_API_CLIENT_SECRET")
		}
	}
	if c.Cloud.EU.Enabled() {
		eu := c.Cloud.EU
		var missing []string
		if eu.BaseURL == "" {
			missing = append(missing, "CLOUD_API_EU_BASE_URL")
		}
		if eu.TokenURL == "" {
			missing = append(missing, "CLOUD_API_EU_TOKEN_URL")
		}
		if eu.ClientSecret == "" {
			missing = append(missing, "CLOUD_API_EU_CLIENT_SECRET")
		}
		if len(missing) > 0 {
			return fmt.Errorf("the EU Cloud needs all of its settings together; missing %s", strings.Join(missing, ", "))
		}
		if !c.Cloud.Enabled() || c.Cloud.OAuth.ClientID == "" {
			return errors.New("the EU Cloud shares the US Cloud's client id: set CLOUD_API_BASE_URL and CLOUD_API_CLIENT_ID too")
		}
		u, err := url.Parse(eu.BaseURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("cloud.eu.baseUrl must be an absolute http(s) URL")
		}
		if u.Scheme == "http" && !isLoopback(u.Hostname()) {
			return errors.New("cloud.eu.baseUrl is plaintext http to a remote host; use https")
		}
		if err := c.Cloud.EUOAuth().validateNamed("cloud.eu"); err != nil {
			return err
		}
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port %d is out of range", c.Server.Port)
	}

	// Refused at startup rather than silently defaulted: a typo like "WARNING"
	// or "pretty" would otherwise leave the portal logging at a level nobody
	// chose, and the mistake only shows up when a log someone needed is absent.
	switch strings.ToUpper(c.Logging.Level) {
	case "DEBUG", "INFO", "WARN", "ERROR":
	default:
		return fmt.Errorf("logging.level %q must be DEBUG, INFO, WARN or ERROR", c.Logging.Level)
	}
	switch strings.ToLower(c.Logging.Format) {
	case "text", "json":
	default:
		return fmt.Errorf("logging.format %q must be \"text\" or \"json\"", c.Logging.Format)
	}

	return nil
}

// Redacted returns a copy safe to log.
//
// The BFF has no database and no ingest credentials of its own, so the only
// secret left is the entity-service client secret.
func (c *Config) Redacted() Config {
	cp := *c
	if cp.Entity.OAuth.ClientSecret != "" {
		cp.Entity.OAuth.ClientSecret = "********"
	}
	if cp.Cloud.OAuth.ClientSecret != "" {
		cp.Cloud.OAuth.ClientSecret = "********"
	}
	if cp.Cloud.EU.ClientSecret != "" {
		cp.Cloud.EU.ClientSecret = "********"
	}
	return cp
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func setString(dst *string, key string) {
	if v := os.Getenv(key); v != "" {
		*dst = v
	}
}

func setInt(dst *int, key string) {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			*dst = n
		}
	}
}
