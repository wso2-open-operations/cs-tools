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

// Package auth validates the Asgardeo-issued x-user-id-token entity-service
// receives, and carries the verified caller identity to the services that
// scope by it.
//
// Two tokens can arrive on a request:
//   - x-user-id-token: the token a portal backend forwards when it acts for a
//     user. Historically the end user's Asgardeo ID token, bound by its aud
//     claim; during the gateway transition it may instead be the gateway
//     minted assertion, which carries no aud but copies the originating SPA
//     application's client_id. Fully verified: signature, expiry, its issuer
//     against a configured set of trusted issuers, and a recipient binding:
//     a token that names an aud must name an accepted one, and a token with no
//     aud is accepted only for an issuer explicitly opted in to client_id/azp
//     binding (see checkApplicationBinding).
//   - x-jwt-assertion: the calling application's own client-credentials
//     assertion (client_id/azp claim). Present on every service-to-service
//     call; it is the ONLY token a machine-to-machine caller (e.g.
//     csm-integration-service) sends. Only decoded, never signature-verified
//     -- see ExtractClientID's own doc comment for why.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
)

// IssuerConfig is one trusted token issuer and the JWKS that serves its
// signing keys.
type IssuerConfig struct {
	Issuer  string
	JWKSURL string
	// BindByClientID opts this issuer in to binding a user token that has NO
	// aud claim by its copied SPA client_id/azp instead. It is an application
	// binding (which app the user signed in to), not a recipient binding (whom
	// the token was minted for): a token that DOES carry an aud is still bound
	// by aud alone, never by client_id/azp, whatever this is set to. Keep it
	// false for an ordinary ID-token issuer (Asgardeo), whose tokens always
	// carry an aud. Set it true only for the gateway issuer, whose minted token
	// carries no aud by default. The stricter end state is to configure "End
	// User Token Audiences" on the gateway so the forwarded token carries an
	// aud listed in UserTokenAudiences, after which this flag can be dropped.
	BindByClientID bool
}

// Config holds token validation settings. See config.Config.Auth* for what
// each means.
type Config struct {
	// Issuers are the trusted token issuers, each paired with its own JWKS. A
	// token is verified only if its iss claim names one of these, and only
	// against that issuer's JWKS (see parse for why selecting the key by the
	// unverified iss is safe). The set is how one deployment trusts both the
	// Asgardeo user token and the gateway assertion during the transition.
	Issuers []IssuerConfig
	// UserTokenAudiences is shared across all issuers: the accepted application
	// client ids a user token must be bound to. A token with an aud is bound by
	// aud; a token with no aud binds by client_id/azp only for an issuer opted
	// in via IssuerConfig.BindByClientID. It is a binding check, not a property
	// of any one issuer.
	UserTokenAudiences []string
	ClockSkew          time.Duration
}

// signingMethods restricts accepted algorithms to asymmetric ones, so a token
// can never be "verified" by treating a public key as an HMAC secret.
var signingMethods = []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512"}

// UserClaims is what a validated x-user-id-token yields.
type UserClaims struct {
	Email   string
	Subject string
	// UserID is the token's "userid" claim -- Asgardeo's stable, per-account
	// user identifier. Unlike Subject ("sub"), which csm-portal-backend's own
	// frontend has separately documented as per-session rather than stable
	// (see that repo's IdTokenClaims doc comment), UserID is the same value
	// both csm-portal-backend and customer-portal backend-v2 already decode
	// from this identical token into their own UserInfo.UserID and log on
	// every request they handle -- see that value's own doc comment for why
	// this one, not Subject, is the field to correlate a request across
	// services by.
	UserID string
	// Roles is the token's "roles" claim: the portal roles the identity
	// provider gave this person (csm-portal-backend's AUTH_*_ROLES map them
	// onto portal permissions). Read for the few decisions here that belong to
	// a portal role rather than to anything stored -- who may grant rota
	// access -- and empty when the token carries none.
	Roles []string
}

// ClientClaims is what a decoded client-credentials assertion yields. See
// ExtractClientID for why this is a decode, not a validation.
type ClientClaims struct {
	ClientID string
}

type tokenClaims struct {
	Email    string    `json:"email"`
	UserID   string    `json:"userid"`
	Roles    claimList `json:"roles"`
	ClientID string    `json:"client_id"`
	AZP      string    `json:"azp"`
	jwt.RegisteredClaims
}

// issuerEntry is the per-issuer validation state: the key function for that
// issuer's JWKS, and whether a no-aud token from it may bind by client_id/azp.
type issuerEntry struct {
	keyFunc        jwt.Keyfunc
	bindByClientID bool
}

// Validator verifies signatures against the configured issuers' JWKS and
// checks issuer, expiry and (for user tokens) a recipient binding.
type Validator struct {
	cfg Config
	// issuers maps each trusted issuer string to its validation state. A
	// token's issuer selects its entry; a token whose issuer is absent here is
	// rejected before any signature is checked.
	issuers map[string]issuerEntry
}

// duplicateIssuer reports the first issuer string configured more than once
// (compared trimmed) and the two entry indexes that carry it. A repeated
// issuer would otherwise silently overwrite its earlier entry in the issuer
// map (last one wins), losing that entry's JWKS URL and BindByClientID.
// Several client ids for one issuer belong in UserTokenAudiences, not in a
// repeated entry.
func duplicateIssuer(issuers []IssuerConfig) (issuer string, first, second int, dup bool) {
	seen := make(map[string]int, len(issuers))
	for i, ic := range issuers {
		key := strings.TrimSpace(ic.Issuer)
		if j, ok := seen[key]; ok {
			return key, j, i, true
		}
		seen[key] = i
	}
	return "", 0, 0, false
}

// NewValidator fetches every configured issuer's JWKS and fails unless each
// one yields at least one key, so a wrong or unreachable JWKS URL stops the
// process at startup. That check is deliberate: keyfunc itself only logs a
// failed initial fetch and keeps retrying in the background, which would
// otherwise leave a misconfigured deployment up while silently rejecting every
// token. Each issuer's JWKS is loaded and trusted independently.
func NewValidator(ctx context.Context, cfg Config) (*Validator, error) {
	// Reject a repeated issuer before fetching any JWKS: the map below is keyed
	// by issuer, so a duplicate would silently drop an entry (last one wins).
	if issuer, i, j, dup := duplicateIssuer(cfg.Issuers); dup {
		return nil, fmt.Errorf("auth: issuer %q is configured more than once (entries %d and %d); list each issuer once and put every accepted client id in AUTH_USER_TOKEN_AUDIENCES", issuer, i, j)
	}
	client := &http.Client{Transport: &x5cStrippingTransport{base: http.DefaultTransport}, Timeout: 15 * time.Second}
	issuers := make(map[string]issuerEntry, len(cfg.Issuers))
	for _, ic := range cfg.Issuers {
		jwks, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{ic.JWKSURL}, keyfunc.Override{Client: client})
		if err != nil {
			return nil, fmt.Errorf("auth: initialise JWKS from %s: %w", ic.JWKSURL, err)
		}
		keys, err := jwks.Storage().KeyReadAll(ctx)
		if err != nil {
			return nil, fmt.Errorf("auth: read JWKS from %s: %w", ic.JWKSURL, err)
		}
		if len(keys) == 0 {
			return nil, fmt.Errorf("auth: no signing keys loaded from %s", ic.JWKSURL)
		}
		issuers[ic.Issuer] = issuerEntry{keyFunc: jwks.Keyfunc, bindByClientID: ic.BindByClientID}
	}
	return &Validator{cfg: cfg, issuers: issuers}, nil
}

// NewValidatorWithKeyfunc builds a Validator that verifies every configured
// issuer with the same key function (tests supply a static key rather than a
// JWKS endpoint). Use NewValidatorWithKeyfuncs for distinct per-issuer keys.
// Each issuer's BindByClientID is carried through from cfg.
func NewValidatorWithKeyfunc(cfg Config, kf jwt.Keyfunc) *Validator {
	issuers := make(map[string]issuerEntry, len(cfg.Issuers))
	for _, ic := range cfg.Issuers {
		issuers[ic.Issuer] = issuerEntry{keyFunc: kf, bindByClientID: ic.BindByClientID}
	}
	return &Validator{cfg: cfg, issuers: issuers}
}

// NewValidatorWithKeyfuncs builds a Validator from an explicit issuer -> key
// function map, for tests covering several issuers with distinct keys. Each
// issuer's BindByClientID is taken from the matching cfg.Issuers entry.
func NewValidatorWithKeyfuncs(cfg Config, keyFuncs map[string]jwt.Keyfunc) *Validator {
	bindByClientID := make(map[string]bool, len(cfg.Issuers))
	for _, ic := range cfg.Issuers {
		bindByClientID[ic.Issuer] = ic.BindByClientID
	}
	issuers := make(map[string]issuerEntry, len(keyFuncs))
	for iss, kf := range keyFuncs {
		issuers[iss] = issuerEntry{keyFunc: kf, bindByClientID: bindByClientID[iss]}
	}
	return &Validator{cfg: cfg, issuers: issuers}
}

// parse verifies a token against the one configured issuer its iss claim
// names, and returns the claims together with that verified issuer string.
//
// The iss claim is read once UNVERIFIED, only to select which issuer's JWKS
// (key function) to verify against. That selection is not a trust decision: a
// forged iss can only point at one of the configured issuers (any other value
// is rejected here before any key is consulted), and the signature must
// then verify against THAT issuer's independently trusted JWKS, with WithIssuer
// re-pinning the same value. So a token cannot borrow a weaker issuer's key:
// claiming issuer A forces verification against A's keys, and a token A did not
// sign fails. Security comes entirely from the verified ParseWithClaims below,
// never from the unverified read. The returned issuer is therefore verified:
// callers may key per-issuer policy off it.
func (v *Validator) parse(raw string) (*tokenClaims, string, error) {
	var probe tokenClaims
	if _, _, err := new(jwt.Parser).ParseUnverified(raw, &probe); err != nil {
		return nil, "", fmt.Errorf("validate token: %w", err)
	}
	// Use the raw iss claim verbatim, with no trimming, for both the lookup and
	// the WithIssuer re-pin below: the configured issuer strings are the trusted
	// values and a token's iss must match one of them exactly (the single-issuer
	// path has always required an exact match).
	issuer := probe.Issuer
	entry, ok := v.issuers[issuer]
	if !ok {
		return nil, "", fmt.Errorf("validate token: issuer %q is not configured", issuer)
	}

	var c tokenClaims
	tok, err := jwt.ParseWithClaims(raw, &c, entry.keyFunc,
		jwt.WithIssuer(issuer),
		jwt.WithLeeway(v.cfg.ClockSkew),
		jwt.WithExpirationRequired(),
		jwt.WithValidMethods(signingMethods),
	)
	if err != nil {
		return nil, "", fmt.Errorf("validate token: %w", err)
	}
	if !tok.Valid {
		return nil, "", errors.New("invalid token")
	}
	return &c, issuer, nil
}

// ValidateUserToken validates a user token: signature and issuer (against the
// configured issuers), expiry, a recipient binding to one of the accepted
// application client ids, and a non-empty email claim.
func (v *Validator) ValidateUserToken(raw string) (UserClaims, error) {
	c, issuer, err := v.parse(raw)
	if err != nil {
		return UserClaims{}, err
	}
	// Decide the binding from the SELECTED issuer's entry, looked up by the now
	// verified iss: parse selected this entry and the signature verified
	// against its key, so it is the entry of the issuer that actually signed
	// the token, never a forgeable claim.
	if err := v.checkApplicationBinding(c, issuer, v.issuers[issuer]); err != nil {
		return UserClaims{}, err
	}
	if strings.TrimSpace(c.Email) == "" {
		return UserClaims{}, errors.New("token missing email claim")
	}
	return UserClaims{Email: strings.TrimSpace(c.Email), Subject: c.Subject, UserID: strings.TrimSpace(c.UserID), Roles: c.Roles}, nil
}

// checkApplicationBinding enforces that a user token is bound to one of the
// accepted application client ids (UserTokenAudiences), returning a non-nil
// error naming why when it is not.
//
// A token that carries an aud is bound by aud ALONE: it must name an accepted
// audience, and its client_id/azp are never consulted, whatever the issuer's
// BindByClientID is. aud is a recipient binding (whom the token was minted
// for); client_id/azp is only an application binding (which app the user signed
// in to). Letting an application binding stand in for a recipient binding would
// accept a validly signed token minted for a DIFFERENT audience merely because
// it names an accepted app, which is audience (token) confusion, so it is
// forbidden.
//
// A token with NO aud is accepted only when its issuer is explicitly opted in
// (BindByClientID) and its client_id or azp is an accepted id. This path exists
// for one reason: the gateway minted assertion carries no aud by default but
// copies the originating SPA application's client_id. The stricter end state is
// to configure "End User Token Audiences" on the gateway so the forwarded token
// carries an aud, after which the issuer's flag can be dropped and this path is
// never taken.
//
// The not-opted-in refusal is given a distinct message so a mis-set
// AUTH_ISSUERS (gateway issuer added but bindByClientId forgotten) is easy to
// diagnose from the access log. The HTTP response to the caller stays generic:
// see middleware.reject, which logs this error but never returns it.
func (v *Validator) checkApplicationBinding(c *tokenClaims, issuer string, entry issuerEntry) error {
	if len(c.Audience) > 0 {
		if hasAnyAudience(c.Audience, v.cfg.UserTokenAudiences) {
			return nil
		}
		return errors.New("token audience not accepted")
	}
	if !entry.bindByClientID {
		return fmt.Errorf("token audience not accepted: issuer %q sends no aud and is not opted in to client_id binding (set bindByClientId on its AUTH_ISSUERS entry)", issuer)
	}
	clientID := strings.TrimSpace(c.ClientID)
	azp := strings.TrimSpace(c.AZP)
	for _, accepted := range v.cfg.UserTokenAudiences {
		if accepted == "" {
			continue
		}
		if clientID == accepted || azp == accepted {
			return nil
		}
	}
	return errors.New("token audience not accepted")
}

// claimList is a claim the identity provider sends as one string or as an
// array of them ("roles" is a plain string when a person holds one role).
//
// Lenient by design: a "roles" claim in some other shape reads as no roles
// rather than failing the token. Nothing here was ever refused for its roles,
// and a token that is otherwise valid must not start being rejected because a
// claim only one decision reads is not the shape that decision expects.
type claimList []string

func (l *claimList) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		if one = strings.TrimSpace(one); one != "" {
			*l = []string{one}
		}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err == nil {
		*l = many
	}
	return nil
}

// ExtractClientID reads the client id (client_id claim, falling back to azp)
// out of a client-credentials assertion -- x-jwt-assertion -- WITHOUT
// verifying its signature, issuer, or expiry. Unlike ValidateUserToken, this
// is a plain decode.
//
// This is deliberate, not a shortcut: x-jwt-assertion is minted by the
// gateway in front of this service after it has already authenticated the
// caller by whatever means that gateway uses, and delivered over a path this
// service already trusts (the same reason apps/csm-portal/backend's own
// x-jwt-assertion handling runs with signature verification off in every
// Choreo deployment, not just locally -- see that repo's own
// middleware.Auth). Re-verifying it here against Asgardeo's JWKS doesn't add
// security (the token isn't necessarily even Asgardeo-issued or signed with a
// key that JWKS publishes) and did cause real outages: a JWKS refresh
// rate-limit or transient lookup failure turned into every internal caller
// being rejected. The client id is only ever used to check membership in
// M2MClientIDs, or equality with CSMPortalBackendClientID/
// CustomerPortalBackendClientID -- deployment-controlled configs, not a
// capability grant derived from unproven claims -- so trusting it at face
// value here carries no more risk than trusting any other value read off this
// same header elsewhere in the fleet.
func (v *Validator) ExtractClientID(raw string) (ClientClaims, error) {
	var c tokenClaims
	if _, _, err := new(jwt.Parser).ParseUnverified(raw, &c); err != nil {
		return ClientClaims{}, fmt.Errorf("decode token: %w", err)
	}
	id := strings.TrimSpace(c.ClientID)
	if id == "" {
		id = strings.TrimSpace(c.AZP)
	}
	if id == "" {
		return ClientClaims{}, errors.New("token has neither client_id nor azp claim")
	}
	return ClientClaims{ClientID: id}, nil
}

func hasAnyAudience(tokenAuds jwt.ClaimStrings, accepted []string) bool {
	for _, want := range accepted {
		for _, got := range tokenAuds {
			if got == want {
				return true
			}
		}
	}
	return false
}
