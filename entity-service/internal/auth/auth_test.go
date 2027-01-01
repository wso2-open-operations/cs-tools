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

package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testIssuer = "https://api.asgardeo.io/t/example/oauth2/token"
	testSPA    = "spa-client-id"
	testM2M    = "integration-client-id"
)

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func sign(t *testing.T, key *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func testConfig() Config {
	return Config{
		Issuers:            []IssuerConfig{{Issuer: testIssuer, JWKSURL: "https://jwks.test/legacy"}},
		UserTokenAudiences: []string{testSPA},
		ClockSkew:          5 * time.Second,
	}
}

func staticValidator(key *rsa.PrivateKey) *Validator {
	return NewValidatorWithKeyfunc(testConfig(), func(*jwt.Token) (any, error) { return &key.PublicKey, nil })
}

func userClaims(mod func(jwt.MapClaims)) jwt.MapClaims {
	c := jwt.MapClaims{"iss": testIssuer, "aud": []string{testSPA}, "sub": "user-1", "userid": "asgardeo-uuid-1", "email": "Jane@Example.com", "exp": time.Now().Add(time.Hour).Unix()}
	if mod != nil {
		mod(c)
	}
	return c
}

func clientClaims(mod func(jwt.MapClaims)) jwt.MapClaims {
	c := jwt.MapClaims{"iss": testIssuer, "aud": []string{testM2M}, "sub": "m2m-sub", "client_id": testM2M, "exp": time.Now().Add(time.Hour).Unix()}
	if mod != nil {
		mod(c)
	}
	return c
}

func TestValidateUserToken(t *testing.T) {
	key, other := newKey(t), newKey(t)
	v := staticValidator(key)

	uc, err := v.ValidateUserToken(sign(t, key, userClaims(nil)))
	if err != nil || uc.Email != "Jane@Example.com" || uc.Subject != "user-1" || uc.UserID != "asgardeo-uuid-1" {
		t.Fatalf("valid token: %+v, %v", uc, err)
	}

	bad := map[string]string{
		"wrong issuer":        sign(t, key, userClaims(func(c jwt.MapClaims) { c["iss"] = "https://evil.example/token" })),
		"audience not listed": sign(t, key, userClaims(func(c jwt.MapClaims) { c["aud"] = []string{"someone-else"} })),
		"expired":             sign(t, key, userClaims(func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() })),
		"no exp":              sign(t, key, userClaims(func(c jwt.MapClaims) { delete(c, "exp") })),
		"no email":            sign(t, key, userClaims(func(c jwt.MapClaims) { delete(c, "email") })),
		"blank email":         sign(t, key, userClaims(func(c jwt.MapClaims) { c["email"] = "  " })),
		"signed by other key": sign(t, other, userClaims(nil)),
		"not a jwt":           "garbage",
	}
	for name, tok := range bad {
		if _, err := v.ValidateUserToken(tok); err == nil {
			t.Errorf("%s: token was accepted", name)
		}
	}
}

// A token whose header says HS256 and is MACed with the (public) key bytes
// must never validate: accepted algorithms are asymmetric only.
func TestValidateUserToken_RejectsAlgorithmConfusion(t *testing.T) {
	key := newKey(t)
	v := NewValidatorWithKeyfunc(testConfig(), func(*jwt.Token) (any, error) { return []byte("public-key-bytes"), nil })
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, userClaims(nil))
	s, _ := tok.SignedString([]byte("public-key-bytes"))
	if _, err := v.ValidateUserToken(s); err == nil {
		t.Fatal("HS256 token was accepted")
	}
	_ = key
}

func TestExtractClientID(t *testing.T) {
	key, other := newKey(t), newKey(t)
	v := staticValidator(key)

	cc, err := v.ExtractClientID(sign(t, key, clientClaims(nil)))
	if err != nil || cc.ClientID != testM2M {
		t.Fatalf("client_id claim: %+v, %v", cc, err)
	}
	cc, err = v.ExtractClientID(sign(t, key, clientClaims(func(c jwt.MapClaims) { delete(c, "client_id"); c["azp"] = "from-azp" })))
	if err != nil || cc.ClientID != "from-azp" {
		t.Fatalf("azp fallback: %+v, %v", cc, err)
	}

	// Deliberately unverified -- see ExtractClientID's own doc comment for
	// why: the client id is still read out of a wrong-issuer, expired, or
	// wrong-key-signed token, since none of that is checked.
	unverified := map[string]string{
		"wrong issuer":        sign(t, key, clientClaims(func(c jwt.MapClaims) { c["iss"] = "https://evil.example/token" })),
		"expired":             sign(t, key, clientClaims(func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() })),
		"no exp claim at all": sign(t, key, clientClaims(func(c jwt.MapClaims) { delete(c, "exp") })),
		"signed by other key": sign(t, other, clientClaims(nil)),
	}
	for name, tok := range unverified {
		if cc, err := v.ExtractClientID(tok); err != nil || cc.ClientID != testM2M {
			t.Errorf("%s: expected the client id to still be extracted, got %+v, %v", name, cc, err)
		}
	}

	bad := map[string]string{
		"no client id, no azp": sign(t, key, clientClaims(func(c jwt.MapClaims) { delete(c, "client_id") })),
		"not a jwt":            "garbage",
	}
	for name, tok := range bad {
		if _, err := v.ExtractClientID(tok); err == nil {
			t.Errorf("%s: token was accepted", name)
		}
	}
}

func run(t *testing.T, v *Validator, headers map[string]string) (code int, id Identity, called bool) {
	t.Helper()
	_, code, id, called = runWithHolder(t, v, headers)
	return code, id, called
}

// runWithHolder is run's superset, also returning the *IdentityHolder --
// installed into context the same way middleware.Logger installs one in
// production, before Middleware runs -- so a test can assert what an outer
// access logger would see, including on a rejected request.
func runWithHolder(t *testing.T, v *Validator, headers map[string]string) (holder *IdentityHolder, code int, id Identity, called bool) {
	t.Helper()
	h := Middleware(v)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		called = true
		id = IdentityFromContext(r.Context())
	}))
	req := httptest.NewRequest(http.MethodPost, "/search", nil)
	for k, val := range headers {
		req.Header.Set(k, val)
	}
	ctx, holderRef := WithIdentityHolder(req.Context())
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return holderRef, rec.Code, id, called
}

// TestMiddleware_NilValidatorIsADefensiveFallbackNotADeploymentMode: routes.go
// always supplies a real Validator, so a nil one here is only reachable if
// some caller wires this middleware incorrectly -- it must still fail safe
// (pass through, never trust the token) rather than panic.
func TestMiddleware_NilValidatorIsADefensiveFallbackNotADeploymentMode(t *testing.T) {
	code, id, called := run(t, nil, map[string]string{"x-user-id-token": "garbage", "x-jwt-assertion": "garbage"})
	if code != http.StatusOK || !called {
		t.Fatalf("a nil validator must pass through, got %d called=%v", code, called)
	}
	if !reflect.DeepEqual(id, Identity{}) {
		t.Fatalf("unvalidated identity must be empty, got %+v", id)
	}
}

func TestMiddleware_Enabled(t *testing.T) {
	key := newKey(t)
	v := staticValidator(key)
	user := sign(t, key, userClaims(nil))
	clientAssertion := sign(t, key, clientClaims(nil))

	t.Run("no tokens passes as validated-but-anonymous", func(t *testing.T) {
		code, id, called := run(t, v, nil)
		if code != 200 || !called || !id.Validated || id.UserEmail != "" || id.ClientID != "" {
			t.Fatalf("got %d %+v called=%v", code, id, called)
		}
	})
	t.Run("m2m: client assertion only", func(t *testing.T) {
		_, id, _ := run(t, v, map[string]string{"x-jwt-assertion": clientAssertion})
		if !id.Validated || id.ClientID != testM2M || id.UserEmail != "" {
			t.Fatalf("got %+v", id)
		}
	})
	t.Run("an expired or wrong-key-signed client assertion still resolves the client id", func(t *testing.T) {
		other := newKey(t)
		expired := sign(t, key, clientClaims(func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }))
		wrongKey := sign(t, other, clientClaims(nil))
		for _, tok := range []string{expired, wrongKey} {
			code, id, _ := run(t, v, map[string]string{"x-jwt-assertion": tok})
			if code != http.StatusOK || id.ClientID != testM2M {
				t.Fatalf("x-jwt-assertion is decoded, not verified -- got %d %+v", code, id)
			}
		}
	})
	t.Run("on behalf of a user: client assertion + user token", func(t *testing.T) {
		_, id, _ := run(t, v, map[string]string{"x-jwt-assertion": clientAssertion, "x-user-id-token": user})
		if id.ClientID != testM2M || id.UserEmail != "Jane@Example.com" || id.UserSubject != "user-1" || id.UserID != "asgardeo-uuid-1" {
			t.Fatalf("got %+v", id)
		}
	})
	t.Run("invalid user token is rejected, not downgraded to anonymous", func(t *testing.T) {
		code, _, called := run(t, v, map[string]string{"x-jwt-assertion": clientAssertion, "x-user-id-token": "garbage"})
		if code != http.StatusUnauthorized || called {
			t.Fatalf("got %d called=%v", code, called)
		}
	})
	t.Run("invalid client assertion is rejected", func(t *testing.T) {
		code, _, called := run(t, v, map[string]string{"x-jwt-assertion": "garbage"})
		if code != http.StatusUnauthorized || called {
			t.Fatalf("got %d called=%v", code, called)
		}
	})
	t.Run("a client-credentials token is not accepted as a user token", func(t *testing.T) {
		code, _, called := run(t, v, map[string]string{"x-user-id-token": clientAssertion})
		if code != http.StatusUnauthorized || called {
			t.Fatalf("got %d called=%v", code, called)
		}
	})
}

// TestMiddleware_IdentityHolder covers what middleware.Logger actually reads
// to build its access-log line: the *IdentityHolder installed into context
// before Middleware runs, not IdentityFromContext (see IdentityHolder's own
// doc comment for why the two differ on a rejected request).
func TestMiddleware_IdentityHolder(t *testing.T) {
	key := newKey(t)
	v := staticValidator(key)
	user := sign(t, key, userClaims(nil))
	clientAssertion := sign(t, key, clientClaims(nil))

	t.Run("no tokens: holder stays empty", func(t *testing.T) {
		holder, _, _, _ := runWithHolder(t, v, nil)
		if holder.UserID != "" || holder.ClientID != "" {
			t.Fatalf("got %+v", holder)
		}
	})
	t.Run("m2m: holder carries the client id", func(t *testing.T) {
		holder, _, _, _ := runWithHolder(t, v, map[string]string{"x-jwt-assertion": clientAssertion})
		if holder.ClientID != testM2M || holder.UserID != "" {
			t.Fatalf("got %+v", holder)
		}
	})
	t.Run("on behalf of a user: holder carries the user UUID, not sub", func(t *testing.T) {
		holder, _, _, _ := runWithHolder(t, v, map[string]string{"x-jwt-assertion": clientAssertion, "x-user-id-token": user})
		if holder.UserID != "asgardeo-uuid-1" || holder.ClientID != testM2M {
			t.Fatalf("got %+v", holder)
		}
	})
	t.Run("invalid user token: holder stays empty, even though the client assertion alone would have validated", func(t *testing.T) {
		holder, code, _, called := runWithHolder(t, v, map[string]string{"x-jwt-assertion": clientAssertion, "x-user-id-token": "garbage"})
		if code != http.StatusUnauthorized || called {
			t.Fatalf("got %d called=%v", code, called)
		}
		if holder.UserID != "" || holder.ClientID != "" {
			t.Fatalf("a rejected request must never attribute the access log to an unproven claim, got %+v", holder)
		}
	})
	t.Run("invalid client assertion: holder stays empty", func(t *testing.T) {
		holder, code, _, called := runWithHolder(t, v, map[string]string{"x-jwt-assertion": "garbage"})
		if code != http.StatusUnauthorized || called {
			t.Fatalf("got %d called=%v", code, called)
		}
		if holder.UserID != "" || holder.ClientID != "" {
			t.Fatalf("got %+v", holder)
		}
	})
}

// Asgardeo publishes x5c certs Go's x509 parser rejects; NewValidator must
// still load the JWKS (the transport strips x5c) and validate real tokens.
func TestNewValidator_LoadsJWKSDespiteUnparseableX5C(t *testing.T) {
	key := newKey(t)
	jwk := map[string]any{
		"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
		"n":   base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes()),
		"x5c": []string{"bm90LWEtY2VydA=="},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk}})
	}))
	defer srv.Close()

	cfg := testConfig()
	cfg.Issuers[0].JWKSURL = srv.URL
	v, err := NewValidator(context.Background(), cfg)
	if err != nil {
		t.Fatalf("NewValidator: %v", err)
	}
	if _, err := v.ValidateUserToken(sign(t, key, userClaims(nil))); err != nil {
		t.Fatalf("token signed by the published key was rejected: %v", err)
	}
}

func TestNewValidator_FailsWhenJWKSUnreachable(t *testing.T) {
	cfg := testConfig()
	cfg.Issuers[0].JWKSURL = "http://127.0.0.1:1/jwks"
	if _, err := NewValidator(context.Background(), cfg); err == nil {
		t.Fatal("want an error at startup when the JWKS cannot be fetched")
	}
}

// The "roles" claim is read for rota access, and comes as one string or a
// list. Any other shape reads as no roles: the token stays valid, since
// nothing was ever refused for its roles.
func TestValidateUserToken_Roles(t *testing.T) {
	key := newKey(t)
	v := staticValidator(key)
	for name, tc := range map[string]struct {
		claim any
		want  []string
	}{
		"a list":        {[]string{"cs_admin", "cs_engineer"}, []string{"cs_admin", "cs_engineer"}},
		"one string":    {"cs_admin", []string{"cs_admin"}},
		"an empty one":  {"", nil},
		"another shape": {map[string]any{"x": 1}, nil},
		"none":          {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			tok := sign(t, key, userClaims(func(c jwt.MapClaims) {
				if tc.claim != nil {
					c["roles"] = tc.claim
				}
			}))
			uc, err := v.ValidateUserToken(tok)
			if err != nil {
				t.Fatalf("a token is never refused for its roles: %v", err)
			}
			if len(uc.Roles) != len(tc.want) || (len(tc.want) > 0 && !reflect.DeepEqual(uc.Roles, tc.want)) {
				t.Fatalf("roles = %#v, want %#v", uc.Roles, tc.want)
			}
		})
	}
}

func TestMiddleware_ScopeToMembershipsHeader(t *testing.T) {
	v := staticValidator(newKey(t))
	for name, tc := range map[string]struct {
		headers map[string]string
		want    bool
	}{
		"absent":       {nil, false},
		"exactly true": {map[string]string{ScopeToMembershipsHeader: "true"}, true},
		"other casing": {map[string]string{ScopeToMembershipsHeader: "TRUE"}, false},
		"other value":  {map[string]string{ScopeToMembershipsHeader: "1"}, false},
		"false":        {map[string]string{ScopeToMembershipsHeader: "false"}, false},
	} {
		if _, id, _ := run(t, v, tc.headers); id.ScopeToMemberships != tc.want {
			t.Errorf("%s: ScopeToMemberships = %v, want %v", name, id.ScopeToMemberships, tc.want)
		}
	}
}

// TestValidateUserToken_MultipleIssuers covers issuer SELECTION security: one
// deployment trusts two issuers, each with its own key. The gateway issuer
// (opted in to client_id binding) validates a no-aud token that copies the SPA
// client_id; the Asgardeo issuer validates an aud-bound token; a token from an
// unconfigured issuer is rejected; and a token whose iss names one issuer but
// is signed by another's key fails, because iss only selects the JWKS and the
// signature must still verify.
func TestValidateUserToken_MultipleIssuers(t *testing.T) {
	const (
		asgardeoIssuer = "https://issuer.test/asgardeo"
		gatewayIssuer  = "wso2.org/products/am"
	)
	asgardeoKey, gatewayKey := newKey(t), newKey(t)
	cfg := Config{
		Issuers: []IssuerConfig{
			{Issuer: asgardeoIssuer, JWKSURL: "https://jwks.test/asgardeo"},
			{Issuer: gatewayIssuer, JWKSURL: "https://jwks.test/gateway", BindByClientID: true},
		},
		UserTokenAudiences: []string{testSPA},
		ClockSkew:          5 * time.Second,
	}
	v := NewValidatorWithKeyfuncs(cfg, map[string]jwt.Keyfunc{
		asgardeoIssuer: func(*jwt.Token) (any, error) { return &asgardeoKey.PublicKey, nil },
		gatewayIssuer:  func(*jwt.Token) (any, error) { return &gatewayKey.PublicKey, nil },
	})

	// Gateway assertion: no aud, client_id = an accepted SPA id, signed by the
	// gateway issuer's key, issuer opted in -> validates.
	gatewayToken := sign(t, gatewayKey, jwt.MapClaims{
		"iss": gatewayIssuer, "client_id": testSPA, "azp": testSPA,
		"userid": "asgardeo-uuid-1", "email": "jane.doe@example.com",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	if uc, err := v.ValidateUserToken(gatewayToken); err != nil || uc.Email != "jane.doe@example.com" {
		t.Fatalf("gateway assertion (no aud, client_id bound, issuer opted in) must validate: %+v, %v", uc, err)
	}

	// The Asgardeo token validates against its own issuer by aud.
	asgardeoToken := sign(t, asgardeoKey, jwt.MapClaims{
		"iss": asgardeoIssuer, "aud": []string{testSPA}, "sub": "user-1",
		"userid": "asgardeo-uuid-1", "email": "jane.doe@example.com",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(asgardeoToken); err != nil {
		t.Fatalf("Asgardeo token must validate against its own issuer: %v", err)
	}

	// An unconfigured issuer is rejected even when properly signed and bound.
	foreign := sign(t, gatewayKey, jwt.MapClaims{
		"iss": "https://issuer.test/unconfigured", "client_id": testSPA,
		"email": "jane.doe@example.com", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(foreign); err == nil {
		t.Fatal("a token whose issuer is not configured must be rejected")
	}

	// iss names the gateway issuer but the token is signed by the Asgardeo key:
	// iss selects the gateway JWKS, which did not sign it, so it fails.
	crossSigned := sign(t, asgardeoKey, jwt.MapClaims{
		"iss": gatewayIssuer, "client_id": testSPA,
		"email": "jane.doe@example.com", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(crossSigned); err == nil {
		t.Fatal("iss of one issuer but signed by another issuer's key must be rejected")
	}
}

// TestValidateUserToken_IssuerMatchedExactly verifies the iss claim is matched
// against the configured issuers verbatim, with no trimming. A configured
// issuer that carries surrounding spaces is matched only by a token whose iss
// is the identical padded string; the unpadded form is rejected, and an
// ordinary unpadded issuer still validates.
func TestValidateUserToken_IssuerMatchedExactly(t *testing.T) {
	const (
		paddedIssuer = "  https://issuer.test/padded  "
		plainIssuer  = "https://issuer.test/plain"
	)
	paddedKey, plainKey := newKey(t), newKey(t)
	cfg := Config{
		Issuers: []IssuerConfig{
			{Issuer: paddedIssuer, JWKSURL: "https://jwks.test/padded"},
			{Issuer: plainIssuer, JWKSURL: "https://jwks.test/plain"},
		},
		UserTokenAudiences: []string{testSPA},
		ClockSkew:          5 * time.Second,
	}
	v := NewValidatorWithKeyfuncs(cfg, map[string]jwt.Keyfunc{
		paddedIssuer: func(*jwt.Token) (any, error) { return &paddedKey.PublicKey, nil },
		plainIssuer:  func(*jwt.Token) (any, error) { return &plainKey.PublicKey, nil },
	})

	// iss equals the padded configured issuer exactly: matches.
	matched := sign(t, paddedKey, jwt.MapClaims{
		"iss": paddedIssuer, "aud": []string{testSPA},
		"userid": "asgardeo-uuid-1", "email": "jane.doe@example.com",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(matched); err != nil {
		t.Fatalf("a token whose iss equals the padded configured issuer must validate: %v", err)
	}

	// The unpadded form is a different, unconfigured issuer and is rejected,
	// even though it is signed by the padded issuer's key.
	trimmed := sign(t, paddedKey, jwt.MapClaims{
		"iss": strings.TrimSpace(paddedIssuer), "aud": []string{testSPA},
		"userid": "asgardeo-uuid-1", "email": "jane.doe@example.com",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(trimmed); err == nil {
		t.Fatal("the unpadded form of a padded configured issuer must be rejected (exact match)")
	}

	// An ordinary unpadded issuer still validates normally.
	plain := sign(t, plainKey, jwt.MapClaims{
		"iss": plainIssuer, "aud": []string{testSPA},
		"userid": "asgardeo-uuid-1", "email": "jane.doe@example.com",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(plain); err != nil {
		t.Fatalf("an ordinary unpadded issuer must validate: %v", err)
	}
}

// TestValidateUserToken_AudienceBinding is the recipient-vs-application binding
// matrix. aud is a recipient binding and decides outright; client_id/azp is
// only an application binding, consulted solely for a no-aud token from an
// opted-in issuer. A foreign aud is never rescued by an accepted client_id/azp
// (audience confusion).
func TestValidateUserToken_AudienceBinding(t *testing.T) {
	const (
		strictIssuer  = "https://issuer.test/strict" // BindByClientID = false
		gatewayIssuer = "wso2.org/products/am"       // BindByClientID = true
	)
	strictKey, gatewayKey := newKey(t), newKey(t)
	cfg := Config{
		Issuers: []IssuerConfig{
			{Issuer: strictIssuer, JWKSURL: "https://jwks.test/strict", BindByClientID: false},
			{Issuer: gatewayIssuer, JWKSURL: "https://jwks.test/gateway", BindByClientID: true},
		},
		UserTokenAudiences: []string{testSPA},
		ClockSkew:          5 * time.Second,
	}
	v := NewValidatorWithKeyfuncs(cfg, map[string]jwt.Keyfunc{
		strictIssuer:  func(*jwt.Token) (any, error) { return &strictKey.PublicKey, nil },
		gatewayIssuer: func(*jwt.Token) (any, error) { return &gatewayKey.PublicKey, nil },
	})
	claims := func(iss string, mod func(jwt.MapClaims)) jwt.MapClaims {
		c := jwt.MapClaims{"iss": iss, "email": "jane.doe@example.com", "exp": time.Now().Add(time.Hour).Unix()}
		mod(c)
		return c
	}

	// (e) aud in audiences -> accepted regardless of the flag.
	for _, tc := range []struct {
		name string
		iss  string
		key  *rsa.PrivateKey
	}{
		{"flag false", strictIssuer, strictKey},
		{"flag true", gatewayIssuer, gatewayKey},
	} {
		tok := sign(t, tc.key, claims(tc.iss, func(c jwt.MapClaims) { c["aud"] = []string{testSPA} }))
		if _, err := v.ValidateUserToken(tok); err != nil {
			t.Errorf("(e) aud in audiences, %s: must be accepted: %v", tc.name, err)
		}
	}

	// (a) a foreign aud is rejected even when client_id or azp equals an
	// accepted id, for both flag states.
	for _, tc := range []struct {
		name  string
		iss   string
		key   *rsa.PrivateKey
		claim string
	}{
		{"flag true, azp accepted", gatewayIssuer, gatewayKey, "azp"},
		{"flag true, client_id accepted", gatewayIssuer, gatewayKey, "client_id"},
		{"flag false, azp accepted", strictIssuer, strictKey, "azp"},
		{"flag false, client_id accepted", strictIssuer, strictKey, "client_id"},
	} {
		tok := sign(t, tc.key, claims(tc.iss, func(c jwt.MapClaims) {
			c["aud"] = []string{"a-foreign-audience"}
			c[tc.claim] = testSPA
		}))
		if _, err := v.ValidateUserToken(tok); err == nil {
			t.Errorf("(a) %s: a foreign aud must be rejected even when %s is an accepted id", tc.name, tc.claim)
		}
	}

	// (b) no aud, client_id or azp in audiences, flag true -> accepted.
	for _, claim := range []string{"client_id", "azp"} {
		tok := sign(t, gatewayKey, claims(gatewayIssuer, func(c jwt.MapClaims) { c[claim] = testSPA }))
		if _, err := v.ValidateUserToken(tok); err != nil {
			t.Errorf("(b) no aud, %s in audiences, flag true: must be accepted: %v", claim, err)
		}
	}

	// (c) no aud, client_id in audiences, flag false -> rejected.
	tokC := sign(t, strictKey, claims(strictIssuer, func(c jwt.MapClaims) { c["client_id"] = testSPA; c["azp"] = testSPA }))
	if _, err := v.ValidateUserToken(tokC); err == nil {
		t.Error("(c) no aud with flag false must be rejected even when client_id is an accepted id")
	}

	// (d) no aud, flag true, client_id/azp NOT in audiences -> rejected.
	tokD := sign(t, gatewayKey, claims(gatewayIssuer, func(c jwt.MapClaims) { c["client_id"] = testM2M; c["azp"] = testM2M }))
	if _, err := v.ValidateUserToken(tokD); err == nil {
		t.Error("(d) no aud, flag true, client_id outside the accepted ids must be rejected")
	}
}

// TestValidateUserToken_LegacyFallbackBindsByAudience: the single-issuer
// configuration config.ResolvedAuthIssuers returns when AUTH_ISSUERS is unset
// (BindByClientID false) validates an Asgardeo-style token by aud, rejects a
// foreign aud, and rejects a no-aud token, because the fallback never binds by
// client_id.
func TestValidateUserToken_LegacyFallbackBindsByAudience(t *testing.T) {
	key := newKey(t)
	cfg := Config{
		Issuers:            []IssuerConfig{{Issuer: testIssuer, JWKSURL: "https://jwks.test/legacy"}},
		UserTokenAudiences: []string{testSPA},
		ClockSkew:          5 * time.Second,
	}
	v := NewValidatorWithKeyfunc(cfg, func(*jwt.Token) (any, error) { return &key.PublicKey, nil })

	// aud = [testSPA], no client_id -> accepted.
	if _, err := v.ValidateUserToken(sign(t, key, userClaims(nil))); err != nil {
		t.Fatalf("aud-bound Asgardeo token must validate on the single-issuer fallback: %v", err)
	}
	// Foreign aud -> rejected.
	foreignAud := sign(t, key, userClaims(func(c jwt.MapClaims) { c["aud"] = []string{"someone-else"} }))
	if _, err := v.ValidateUserToken(foreignAud); err == nil {
		t.Fatal("a token with a foreign aud must be rejected")
	}
	// No aud, client_id = an accepted id -> rejected: the fallback issuer is not
	// opted in to client_id binding.
	noAud := sign(t, key, jwt.MapClaims{
		"iss": testIssuer, "client_id": testSPA, "azp": testSPA,
		"email": "jane.doe@example.com", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(noAud); err == nil {
		t.Fatal("a no-aud token must be rejected on the single-issuer fallback (not opted in)")
	}
}

// TestNewValidator_RejectsDuplicateIssuer: the same issuer configured twice
// (even differing only by surrounding spaces) is rejected before any JWKS is
// fetched, so a duplicate never silently overwrites an earlier entry. The
// check runs ahead of the network, so the unreachable JWKS URLs below are
// never contacted.
func TestNewValidator_RejectsDuplicateIssuer(t *testing.T) {
	cfg := Config{
		Issuers: []IssuerConfig{
			{Issuer: "https://issuer.test/a", JWKSURL: "http://127.0.0.1:1/never"},
			{Issuer: "  https://issuer.test/a  ", JWKSURL: "http://127.0.0.1:1/never-either"},
		},
		UserTokenAudiences: []string{testSPA},
		ClockSkew:          5 * time.Second,
	}
	_, err := NewValidator(context.Background(), cfg)
	if err == nil {
		t.Fatal("a repeated issuer must be rejected before fetching any JWKS")
	}
	if !strings.Contains(err.Error(), "more than once") {
		t.Fatalf("want a duplicate-issuer error, got %v", err)
	}

	// Two distinct issuers pass the duplicate check (they then hit the JWKS
	// fetch, which is expected to fail against the unreachable URLs: that is a
	// different error, not the duplicate one).
	ok := Config{
		Issuers: []IssuerConfig{
			{Issuer: "https://issuer.test/a", JWKSURL: "http://127.0.0.1:1/never"},
			{Issuer: "https://issuer.test/b", JWKSURL: "http://127.0.0.1:1/never-either"},
		},
		UserTokenAudiences: []string{testSPA},
		ClockSkew:          5 * time.Second,
	}
	if _, err := NewValidator(context.Background(), ok); err != nil && strings.Contains(err.Error(), "more than once") {
		t.Fatalf("two distinct issuers must not be flagged as duplicate, got %v", err)
	}
}

// TestValidateUserToken_MultipleClientIDsOneIssuer: several accepted client ids
// for a single issuer are expressed through UserTokenAudiences, not by
// repeating the issuer. A token bound to any of them (by aud, or by
// client_id/azp on an opted-in issuer) validates; one outside the set, or one
// relying on client_id without the opt-in, is rejected.
func TestValidateUserToken_MultipleClientIDsOneIssuer(t *testing.T) {
	const (
		idA = "spa-a-client-id"
		idB = "spa-b-client-id"
	)
	const (
		strictIssuer  = "https://issuer.test/strict" // BindByClientID false
		gatewayIssuer = "wso2.org/products/am"       // BindByClientID true
	)
	strictKey, gatewayKey := newKey(t), newKey(t)
	cfg := Config{
		Issuers: []IssuerConfig{
			{Issuer: strictIssuer, JWKSURL: "https://jwks.test/strict"},
			{Issuer: gatewayIssuer, JWKSURL: "https://jwks.test/gateway", BindByClientID: true},
		},
		UserTokenAudiences: []string{idA, idB},
		ClockSkew:          5 * time.Second,
	}
	v := NewValidatorWithKeyfuncs(cfg, map[string]jwt.Keyfunc{
		strictIssuer:  func(*jwt.Token) (any, error) { return &strictKey.PublicKey, nil },
		gatewayIssuer: func(*jwt.Token) (any, error) { return &gatewayKey.PublicKey, nil },
	})

	// A token with aud = either accepted client id validates by aud.
	for _, id := range []string{idA, idB} {
		tok := sign(t, strictKey, jwt.MapClaims{
			"iss": strictIssuer, "aud": []string{id}, "email": "jane.doe@example.com",
			"exp": time.Now().Add(time.Hour).Unix(),
		})
		if _, err := v.ValidateUserToken(tok); err != nil {
			t.Errorf("aud = %q must be accepted: %v", id, err)
		}
	}

	// A no-aud token from the opted-in issuer with client_id = either id, or azp
	// = either id, validates.
	for _, claim := range []string{"client_id", "azp"} {
		for _, id := range []string{idA, idB} {
			tok := sign(t, gatewayKey, jwt.MapClaims{
				"iss": gatewayIssuer, claim: id, "email": "jane.doe@example.com",
				"exp": time.Now().Add(time.Hour).Unix(),
			})
			if _, err := v.ValidateUserToken(tok); err != nil {
				t.Errorf("no aud, %s = %q must be accepted: %v", claim, id, err)
			}
		}
	}

	// A client id outside the list is rejected (no aud, opted-in issuer).
	notListed := sign(t, gatewayKey, jwt.MapClaims{
		"iss": gatewayIssuer, "client_id": "spa-c-client-id", "azp": "spa-c-client-id",
		"email": "jane.doe@example.com", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(notListed); err == nil {
		t.Error("a client id outside AUTH_USER_TOKEN_AUDIENCES must be rejected")
	}

	// A no-aud token with an accepted client_id from the NON opted-in issuer is
	// rejected.
	noOptIn := sign(t, strictKey, jwt.MapClaims{
		"iss": strictIssuer, "client_id": idA, "azp": idA,
		"email": "jane.doe@example.com", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := v.ValidateUserToken(noOptIn); err == nil {
		t.Error("a no-aud token from a non opted-in issuer must be rejected even with an accepted client_id")
	}
}

func TestMiddleware_ExcludeSuspendedProjectsHeader(t *testing.T) {
	v := staticValidator(newKey(t))
	for name, tc := range map[string]struct {
		headers map[string]string
		want    bool
	}{
		"absent":       {nil, false},
		"exactly true": {map[string]string{ExcludeSuspendedProjectsHeader: "true"}, true},
		"other casing": {map[string]string{ExcludeSuspendedProjectsHeader: "TRUE"}, false},
		"other value":  {map[string]string{ExcludeSuspendedProjectsHeader: "1"}, false},
		"false":        {map[string]string{ExcludeSuspendedProjectsHeader: "false"}, false},
	} {
		if _, id, _ := run(t, v, tc.headers); id.ExcludeSuspendedProjects != tc.want {
			t.Errorf("%s: ExcludeSuspendedProjects = %v, want %v", name, id.ExcludeSuspendedProjects, tc.want)
		}
	}
}
