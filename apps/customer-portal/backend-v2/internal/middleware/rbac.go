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

package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

// CanonicalRole represents a normalized role identifier across the customer portal.
type CanonicalRole string

const (
	RoleAdmin         CanonicalRole = "admin"
	RoleAgent         CanonicalRole = "agent"
	RoleCustomerAdmin CanonicalRole = "customer_admin"
	RoleCustomerUser  CanonicalRole = "customer_user"
	RolePartnerAdmin  CanonicalRole = "partner_admin"
	RolePartnerUser   CanonicalRole = "partner_user"
	RoleInternal      CanonicalRole = "internal"
)

// NormalizeRole maps raw incoming role strings (from ServiceNow or Asgardeo)
// into canonical role enums.
func NormalizeRole(roleStr string) CanonicalRole {
	trimmed := strings.TrimSpace(roleStr)
	switch trimmed {
	case "sn_customerservice.admin", "admin":
		return RoleAdmin
	case "wso2_agent", "agent":
		return RoleAgent
	case "sn_customerservice.customer_admin", "customer_admin":
		return RoleCustomerAdmin
	// snc_external is ServiceNow's marker for a customer-side user (the CSM
	// backend calls it "a customer-facing role"), so it resolves to the same
	// persona as the customer role rather than granting nothing.
	case "sn_customerservice.customer", "customer", "customer_user", "snc_external", "external":
		return RoleCustomerUser
	case "sn_customerservice.partner_admin", "partner_admin":
		return RolePartnerAdmin
	case "sn_customerservice.partner", "partner", "partner_user":
		return RolePartnerUser
	// snc_internal is the ServiceNow wire form of internal, so both land on the
	// same persona. They used to diverge: snc_internal became agent and got
	// agent's grants, while the Postgres form became internal and got none, so
	// the same person's access depended on which data source entity-service was
	// running. RoleInternal now carries agent's grants, which is what
	// snc_internal holders already had.
	case "snc_internal", "internal":
		return RoleInternal
	default:
		return CanonicalRole(trimmed)
	}
}

// NormalizeRoles normalizes a slice of role strings, removing duplicates.
func NormalizeRoles(rawRoles []string) []CanonicalRole {
	if len(rawRoles) == 0 {
		return nil
	}
	result := make([]CanonicalRole, 0, len(rawRoles))
	seen := make(map[CanonicalRole]struct{}, len(rawRoles))
	for _, r := range rawRoles {
		nr := NormalizeRole(r)
		if nr == "" {
			continue
		}
		if _, ok := seen[nr]; !ok {
			seen[nr] = struct{}{}
			result = append(result, nr)
		}
	}
	return result
}

// Module represents a functional domain module in the Customer Portal.
type Module string

const (
	ModuleCases               Module = "cases"
	ModuleTimeCards           Module = "time_cards"
	ModuleProjects            Module = "projects"
	ModuleChangeRequests      Module = "change_requests"
	ModuleDeployments         Module = "deployments"
	ModuleDeploymentProducts  Module = "deployment_products"
	ModuleDeploymentResources Module = "deployment_resources"
)

// Action represents an operation performed on a module.
type Action string

const (
	ActionCreate Action = "create"
	ActionRead   Action = "read"
	ActionUpdate Action = "update"
	ActionDelete Action = "delete"
	// ActionDecide is the narrow "give the customer's own answer" grant: on a
	// change request it covers approving or rejecting what is waiting on the
	// customer (Customer Approval / Customer Review) and proposing a new
	// implementation time, and nothing else. It is a distinct action, not a
	// widening of ActionUpdate, so a role can hold it without being able to edit
	// the change request. Only ModuleChangeRequests defines it.
	ActionDecide Action = "decide"
)

// permissionMatrix maps each module and action to the set of canonical roles permitted.
var permissionMatrix = map[Module]map[Action][]CanonicalRole{
	ModuleCases: {
		ActionCreate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionRead:   {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionUpdate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionDelete: {RoleAdmin},
	},
	ModuleTimeCards: {
		ActionCreate: {RoleAdmin, RoleAgent, RoleInternal},
		ActionRead:   {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionUpdate: {RoleAdmin, RoleAgent, RoleInternal},
		ActionDelete: {RoleAdmin},
		// Stakeholder has no access to Time Cards.
	},
	ModuleProjects: {
		ActionCreate: {RoleAdmin},
		ActionRead:   {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		// Update is held by RoleCustomerAdmin ONLY. PATCH /projects/{id} (the
		// only route gated by ModuleProjects/ActionUpdate) is narrowly scoped to
		// exactly two AI-assistant settings (hasAgent/hasKbReferences -- see
		// entity.UpdateProjectRequest), and only a customer's own admin may change
		// them. WSO2-side roles (admin, agent, internal) are intentionally
		// excluded: they must not toggle a customer's assistant from this portal.
		// This grant's safety depends on entity.UpdateProjectRequest staying that
		// narrow -- it must never gain entity-service's closureState field (a
		// direct, admin-only closure-status override), which would silently hand
		// that override to a customer admin through this route.
		ActionUpdate: {RoleCustomerAdmin},
		ActionDelete: {RoleAdmin},
	},
	ModuleChangeRequests: {
		ActionCreate: {RoleAdmin, RoleAgent, RoleInternal},
		ActionRead:   {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionUpdate: {RoleAdmin, RoleAgent, RoleInternal},
		ActionDelete: {RoleAdmin},
		// ActionDecide: customers answer what is waiting on them (approve /
		// reject a Customer Approval or Customer Review, propose a new
		// implementation time) in this portal -- there is no other place they
		// can. It is held by exactly the roles that can read a change request,
		// because entity-service, not this matrix, decides who may actually
		// answer: only a REGISTERED PORTAL_USER contact of the change request's
		// own project (the Customer Group the approval was asked of) is
		// accepted, whatever their role here. Granting it to every external
		// reader therefore opens nothing the project's contact list does not,
		// and withholding it from partner roles would strand a partner contact
		// the approval was addressed to.
		//
		// It is deliberately NOT an ActionUpdate: a role holding only Decide may
		// send the customer-outcome body (see handler.PatchChangeRequest) and
		// nothing else, and still cannot create, edit or delete a change request.
		// The WSO2-side roles hold it because the approvals/decision route is
		// theirs too (internal stages are decided there).
		ActionDecide: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		// Stakeholder has no access to Change Requests.
	},
	ModuleDeployments: {
		ActionCreate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionRead:   {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionUpdate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionDelete: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
	},
	ModuleDeploymentProducts: {
		ActionCreate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionRead:   {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionUpdate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionDelete: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
	},
	ModuleDeploymentResources: {
		ActionCreate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionRead:   {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionUpdate: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
		ActionDelete: {RoleAdmin, RoleAgent, RoleInternal, RoleCustomerAdmin, RoleCustomerUser, RolePartnerAdmin, RolePartnerUser},
	},
}

// HasPermission checks whether any of the user's roles grant the requested action on the module.
//
// Every decision comes from permissionMatrix. There is deliberately no role
// that short-circuits it: a blanket grant above the matrix makes the matrix
// stop describing what the portal actually allows.
func HasPermission(userRoles []CanonicalRole, module Module, action Action) bool {
	actions, moduleExists := permissionMatrix[module]
	if !moduleExists {
		return false
	}
	allowedRoles, actionExists := actions[action]
	if !actionExists {
		return false
	}

	for _, userRole := range userRoles {
		for _, allowed := range allowedRoles {
			if userRole == allowed {
				return true
			}
		}
	}
	return false
}

// EntityUserClient defines the upstream client contract required by RoleResolver.
type EntityUserClient interface {
	GetMe(ctx context.Context) (entity.GetUserMeResponse, error)
}

// RoleResolver abstracts user role resolution with caching.
type RoleResolver interface {
	GetRoles(ctx context.Context) ([]CanonicalRole, error)
}

// cachedRoleEntry holds cached user roles alongside an expiration timestamp.
type cachedRoleEntry struct {
	roles     []CanonicalRole
	userType  string
	expiresAt time.Time
}

// CachedRoleResolver implements RoleResolver with an in-memory TTL cache.
type CachedRoleResolver struct {
	client EntityUserClient
	ttl    time.Duration
	mu     sync.RWMutex
	cache  map[string]cachedRoleEntry
	// internalWriteGroups is set via WithInternalWriteGroups; see
	// IsInternalWriteBlocked.
	internalWriteGroups []string
	// writeProjectKeys and projects are set via WithInternalWriteProjectKeys;
	// see WritableProjects.
	writeProjectKeys []string
	projects         ProjectSearcher
	writableMu       sync.RWMutex
	writable         map[string]writableEntry
}

// writableProjectPageSize and maxWritableProjectPages bound the project search
// WritableProjects runs per configured key.
const (
	writableProjectPageSize = 50
	maxWritableProjectPages = 20
)

// ProjectSearcher is the slice of the entity client WritableProjects needs.
type ProjectSearcher interface {
	SearchProjects(ctx context.Context, req entity.SearchProjectsRequest) (entity.SearchProjectsResponse, error)
}

// WritableProject is a project in which a read-only internal user may still
// write: they are a registered contact of it and its key is configured.
type WritableProject struct {
	ID  string
	Key string
}

type writableEntry struct {
	projects  []WritableProject
	expiresAt time.Time
}

// NewCachedRoleResolver creates a CachedRoleResolver backed by the given entity client and TTL.
func NewCachedRoleResolver(client EntityUserClient, ttl time.Duration) *CachedRoleResolver {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &CachedRoleResolver{
		client: client,
		ttl:    ttl,
		cache:  make(map[string]cachedRoleEntry),
	}
}

// WithInternalWriteGroups sets the JWT "groups" claim values that let an
// INTERNAL-type caller (entity-service's own user_type) reach a write path in
// this portal -- see IsInternalWriteBlocked's own doc comment. Returns r for
// chaining at the construction site. Leaving this unset (nil/empty) makes
// IsInternalWriteBlocked always report "not blocked" -- the gate is opt-in,
// not a default-on restriction, so a resolver built without it (every
// existing test fake and every resolver built before this feature) behaves
// exactly as it always has.
func (r *CachedRoleResolver) WithInternalWriteGroups(groups []string) *CachedRoleResolver {
	r.internalWriteGroups = groups
	return r
}

// WithInternalWriteProjectKeys sets the project keys in which a read-only
// internal user (see IsReadOnlyInternal) may write when they are also a
// registered contact of the project. Returns r for chaining. Unset/empty
// leaves the gate exactly as it was: a read-only internal user cannot write
// anywhere.
func (r *CachedRoleResolver) WithInternalWriteProjectKeys(keys []string, projects ProjectSearcher) *CachedRoleResolver {
	r.writeProjectKeys = keys
	r.projects = projects
	return r
}

// resolve returns the caller's cached entry (roles + user_type), fetching
// and caching it from entity-service on a miss. GetRoles and
// IsInternalWriteBlocked both go through this, so a cache hit never costs a
// second GetMe call to look up the other field.
func (r *CachedRoleResolver) resolve(ctx context.Context) (cachedRoleEntry, error) {
	user := UserInfoFromContext(ctx)
	if user == nil || user.UserID == "" {
		return cachedRoleEntry{}, errors.New("rbac: unauthenticated request")
	}

	r.mu.RLock()
	entry, found := r.cache[user.UserID]
	r.mu.RUnlock()

	if found && time.Now().Before(entry.expiresAt) {
		return entry, nil
	}

	resp, err := r.client.GetMe(ctx)
	if err != nil {
		return cachedRoleEntry{}, fmt.Errorf("rbac: failed to resolve user roles: %w", err)
	}

	entry = cachedRoleEntry{
		roles:    NormalizeRoles(resp.Roles),
		userType: resp.UserType,
	}

	// Sweeping the whole map under the write lock is O(n), but it runs only on
	// a cache miss, never on a hit: a hit returns above without ever taking
	// this lock. Misses are bounded by the TTL, so the work is roughly one
	// sweep per user per TTL rather than one per request, which is negligible
	// at this portal's scale (hundreds of concurrent users, not hundreds of
	// thousands).
	//
	// The alternative of never evicting is what this replaced: entries are
	// keyed by user id and the resolver outlives every request, so a long
	// running instance accumulated one entry per user who ever authenticated.
	// If the user population ever grows enough for this sweep to show up in
	// latency, move it to a background ticker rather than dropping eviction.
	r.mu.Lock()
	now := time.Now()
	for uid, e := range r.cache {
		if now.After(e.expiresAt) {
			delete(r.cache, uid)
		}
	}
	entry.expiresAt = now.Add(r.ttl)
	r.cache[user.UserID] = entry
	r.mu.Unlock()

	return entry, nil
}

// GetRoles returns the caller's canonical roles from cache or by fetching from entity-service.
func (r *CachedRoleResolver) GetRoles(ctx context.Context) ([]CanonicalRole, error) {
	entry, err := r.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return entry.roles, nil
}

// IsInternalWriteBlocked reports whether the caller is an INTERNAL-type user
// (entity-service's own user_type) who belongs to none of the configured
// internalWriteGroups on their own JWT token's "groups" claim.
//
// Why this exists: entity-service grants an INTERNAL-classified caller a much
// broader ("Unrestricted") access scope than a genuine customer/partner gets
// (see that service's own CLAUDE.md, AccessService.ResolveScope) -- so once a
// WSO2-internal account manager/technical owner is correctly reclassified as
// INTERNAL there, this portal must not let that alone grant them write access
// here too. Write access for an INTERNAL caller additionally requires proof,
// on the token itself, that they belong to one of the groups this deployment
// trusts for writing in the customer portal. A non-INTERNAL caller (a
// genuine customer/partner) is never blocked by this gate -- their write
// access is governed entirely by permissionMatrix, unaffected.
func (r *CachedRoleResolver) IsInternalWriteBlocked(ctx context.Context) (bool, error) {
	readOnly, err := r.IsReadOnlyInternal(ctx)
	if err != nil || !readOnly {
		return false, err
	}
	writable, err := r.WritableProjects(ctx)
	if err != nil {
		return false, err
	}
	// A read-only internal user who is a contact of a configured project may
	// write; the entity-service membership scope (see ScopeInternalReadOnly)
	// keeps those writes inside the projects they are a contact of.
	return len(writable) == 0, nil
}

// IsReadOnlyInternal reports whether the caller is an INTERNAL-type user who
// belongs to none of the configured internalWriteGroups. It is false whenever
// the gate is not configured and always false for a customer or partner.
func (r *CachedRoleResolver) IsReadOnlyInternal(ctx context.Context) (bool, error) {
	if len(r.internalWriteGroups) == 0 {
		return false, nil
	}
	entry, err := r.resolve(ctx)
	if err != nil {
		return false, err
	}
	if entry.userType != entity.UserTypeInternal {
		return false, nil
	}
	user := UserInfoFromContext(ctx)
	if user == nil {
		return true, nil
	}
	for _, want := range r.internalWriteGroups {
		for _, got := range user.Groups {
			if got == want {
				return false, nil
			}
		}
	}
	return true, nil
}

// WritableProjects returns the configured projects the caller is a registered
// contact of, for a read-only internal user; nil for everyone else and when no
// keys are configured. The lookup is a project search under the membership
// scope, so it can only return projects the caller is a contact of. Cached
// per user for the resolver's TTL.
func (r *CachedRoleResolver) WritableProjects(ctx context.Context) ([]WritableProject, error) {
	if len(r.writeProjectKeys) == 0 || r.projects == nil {
		return nil, nil
	}
	readOnly, err := r.IsReadOnlyInternal(ctx)
	if err != nil || !readOnly {
		return nil, err
	}
	user := UserInfoFromContext(ctx)
	if user == nil || user.UserID == "" {
		return nil, nil
	}

	r.writableMu.RLock()
	cached, found := r.writable[user.UserID]
	r.writableMu.RUnlock()
	if found && time.Now().Before(cached.expiresAt) {
		return cached.projects, nil
	}

	scoped := entity.WithScopeToMemberships(ctx)
	var out []WritableProject
	seen := make(map[string]struct{})
	for _, key := range r.writeProjectKeys {
		// The search is a substring match on name and key, so the exact key can
		// sit beyond the first page; read every page (bounded) before judging.
		for page := 0; page < maxWritableProjectPages; page++ {
			resp, err := r.projects.SearchProjects(scoped, entity.SearchProjectsRequest{
				Pagination:  entity.Pagination{Limit: writableProjectPageSize, Offset: page * writableProjectPageSize},
				SearchQuery: key,
			})
			if err != nil {
				return nil, fmt.Errorf("rbac: failed to resolve the caller's writable projects: %w", err)
			}
			for _, p := range resp.Projects {
				if p.Key != key {
					continue
				}
				if _, dup := seen[p.ID]; dup {
					continue
				}
				seen[p.ID] = struct{}{}
				out = append(out, WritableProject{ID: p.ID, Key: p.Key})
			}
			if len(resp.Projects) < writableProjectPageSize {
				break
			}
		}
	}

	r.writableMu.Lock()
	if r.writable == nil {
		r.writable = make(map[string]writableEntry)
	}
	now := time.Now()
	for uid, e := range r.writable {
		if now.After(e.expiresAt) {
			delete(r.writable, uid)
		}
	}
	r.writable[user.UserID] = writableEntry{projects: out, expiresAt: now.Add(r.ttl)}
	r.writableMu.Unlock()
	return out, nil
}

// ContactProjectIDs returns the ids of the projects the caller is a registered
// contact of. The search runs under the membership scope, so it can only
// return those projects. The caller decides whether to ask (only internal
// users need it).
func (r *CachedRoleResolver) ContactProjectIDs(ctx context.Context) ([]string, error) {
	if r.projects == nil {
		return nil, nil
	}
	scoped := entity.WithScopeToMemberships(ctx)
	var ids []string
	for page := 0; page < maxWritableProjectPages; page++ {
		resp, err := r.projects.SearchProjects(scoped, entity.SearchProjectsRequest{
			Pagination: entity.Pagination{Limit: writableProjectPageSize, Offset: page * writableProjectPageSize},
		})
		if err != nil {
			return nil, fmt.Errorf("rbac: failed to resolve the caller's contact projects: %w", err)
		}
		for _, p := range resp.Projects {
			ids = append(ids, p.ID)
		}
		if len(resp.Projects) < writableProjectPageSize {
			break
		}
	}
	return ids, nil
}

// WriteAccessResolver is the optional extension of RoleResolver that backs
// the internal-write-role gate. A resolver that doesn't implement it (e.g. a
// test fake implementing bare RoleResolver) is treated as never blocking --
// see internalWriteBlocked.
type WriteAccessResolver interface {
	RoleResolver
	IsInternalWriteBlocked(ctx context.Context) (bool, error)
}

// internalWriteBlocked applies the gate via an optional-interface check, so
// RequirePermission/RequirePermissionOneOf/RequireRoles need no new
// parameter and every existing caller/test fake keeps compiling and
// behaving exactly as before.
func internalWriteBlocked(ctx context.Context, resolver RoleResolver) (bool, error) {
	wr, ok := resolver.(WriteAccessResolver)
	if !ok {
		return false, nil
	}
	return wr.IsInternalWriteBlocked(ctx)
}

// writeRolesResolutionError writes the same 502 resolveRolesForRequest uses,
// for a failure in the internal-write-role gate specifically.
func writeRolesResolutionError(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "rbac: failed to resolve internal write access", "err", err)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
	_ = json.NewEncoder(w).Encode(authErrorBody{Message: "Failed to resolve user roles."})
}

func writeForbiddenError(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(authErrorBody{Message: message})
}

// grantedActionKey is the context key under which RequirePermissionOneOf
// records the action that let a request through.
type grantedActionKey struct{}

// GrantedActionFromContext returns the action RequirePermissionOneOf matched for
// this request, and false when the request did not pass through it. A handler
// that serves two levels of access reads this to decide how much of the request
// to honour, and must treat "not present" as the narrowest level (fail closed).
func GrantedActionFromContext(ctx context.Context) (Action, bool) {
	a, ok := ctx.Value(grantedActionKey{}).(Action)
	return a, ok
}

// WithGrantedAction returns a copy of ctx recording action as the one that let
// the request through. RequirePermissionOneOf is the only production caller; it
// is exported so handler tests can put a request at a given level without
// building the whole middleware chain.
func WithGrantedAction(ctx context.Context, action Action) context.Context {
	return context.WithValue(ctx, grantedActionKey{}, action)
}

// resolveRolesForRequest resolves the caller's roles, writing the 401 (no
// authenticated user) or 502 (roles could not be resolved) response itself and
// returning false when the request cannot go on.
func resolveRolesForRequest(w http.ResponseWriter, r *http.Request, resolver RoleResolver) ([]CanonicalRole, bool) {
	user := UserInfoFromContext(r.Context())
	if user == nil {
		writeAuthError(w, "You are not authorized to perform this action. Please try again.")
		return nil, false
	}

	roles, err := resolver.GetRoles(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "rbac: failed to resolve roles", "err", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(authErrorBody{Message: "Failed to resolve user roles."})
		return nil, false
	}
	return roles, true
}

// RequirePermission wraps next with authorization checking against the permission matrix.
func RequirePermission(resolver RoleResolver, module Module, action Action) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			roles, ok := resolveRolesForRequest(w, r, resolver)
			if !ok {
				return
			}

			if !HasPermission(roles, module, action) {
				writeForbiddenError(w, "You do not have permission to perform this action.")
				return
			}

			// The internal-write-role gate only ever narrows a write action;
			// a read never needs the caller's token to additionally prove a
			// write role.
			if action != ActionRead {
				blocked, err := internalWriteBlocked(r.Context(), resolver)
				if err != nil {
					writeRolesResolutionError(w, r, err)
					return
				}
				if blocked {
					writeForbiddenError(w, "You do not have permission to perform this action.")
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

type internalWriteBlockedKey struct{}

// InternalWriteBlockedFromContext reports whether the caller is blocked by the
// internal-write-role gate. Only set behind RequirePermissionDeferringInternalWrite.
func InternalWriteBlockedFromContext(ctx context.Context) bool {
	blocked, _ := ctx.Value(internalWriteBlockedKey{}).(bool)
	return blocked
}

// WithInternalWriteBlocked records whether the caller is blocked by the
// internal-write-role gate. Exported so handler tests can set it.
func WithInternalWriteBlocked(ctx context.Context, blocked bool) context.Context {
	return context.WithValue(ctx, internalWriteBlockedKey{}, blocked)
}

// RequirePermissionDeferringInternalWrite is RequirePermission for a route whose
// handler decides what a blocked caller may still do. A blocked caller is not
// refused here; the handler must refuse anything it does not allow.
func RequirePermissionDeferringInternalWrite(resolver RoleResolver, module Module, action Action) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			roles, ok := resolveRolesForRequest(w, r, resolver)
			if !ok {
				return
			}
			if !HasPermission(roles, module, action) {
				writeForbiddenError(w, "You do not have permission to perform this action.")
				return
			}

			blocked := false
			if action != ActionRead {
				var err error
				blocked, err = internalWriteBlocked(r.Context(), resolver)
				if err != nil {
					writeRolesResolutionError(w, r, err)
					return
				}
			}
			next.ServeHTTP(w, r.WithContext(WithInternalWriteBlocked(r.Context(), blocked)))
		})
	}
}

// CheckPermission is RequirePermission's check for a handler that only learns
// which module applies after reading the request body (a route that serves more
// than one resource type). It reports whether the caller may go on; when it
// returns false the response has already been written.
func CheckPermission(w http.ResponseWriter, r *http.Request, resolver RoleResolver, module Module, action Action) bool {
	roles, ok := resolveRolesForRequest(w, r, resolver)
	if !ok {
		return false
	}
	if !HasPermission(roles, module, action) {
		writeForbiddenError(w, "You do not have permission to perform this action.")
		return false
	}
	if action != ActionRead {
		blocked, err := internalWriteBlocked(r.Context(), resolver)
		if err != nil {
			writeRolesResolutionError(w, r, err)
			return false
		}
		if blocked {
			writeForbiddenError(w, "You do not have permission to perform this action.")
			return false
		}
	}
	return true
}

// RequirePermissionOneOf is RequirePermission for a route that serves more than
// one level of access: it lets the request through when the caller holds ANY of
// actions on module, and records the first one they hold (see
// GrantedActionFromContext) so the handler can tell which level it is serving.
// List actions broadest first -- the first match wins, so a caller who holds
// both is served at the broader level.
func RequirePermissionOneOf(resolver RoleResolver, module Module, actions ...Action) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			roles, ok := resolveRolesForRequest(w, r, resolver)
			if !ok {
				return
			}

			// Resolved once per request, up front: the gate is a property of
			// the caller, not of which action in the list ends up granting
			// access, so it would otherwise cost one GetMe round trip (well,
			// one cache read) per candidate action tried.
			writeBlocked, err := internalWriteBlocked(r.Context(), resolver)
			if err != nil {
				writeRolesResolutionError(w, r, err)
				return
			}

			for _, action := range actions {
				if !HasPermission(roles, module, action) {
					continue
				}
				if action != ActionRead && writeBlocked {
					continue
				}
				next.ServeHTTP(w, r.WithContext(WithGrantedAction(r.Context(), action)))
				return
			}

			writeForbiddenError(w, "You do not have permission to perform this action.")
		})
	}
}

// RequireRoles wraps next with authorization checking against an explicit set
// of allowed roles. Every current call site of this guard registers a write
// route (project-contact management), so the internal-write-role gate
// (internalWriteBlocked) always applies here -- unlike RequirePermission,
// which also guards reads and so only applies the gate for a non-read
// action.
func RequireRoles(resolver RoleResolver, allowedRoles ...CanonicalRole) func(http.Handler) http.Handler {
	return requireRoles(resolver, false, allowedRoles)
}

// RequireRolesOrDefer is RequireRoles for a route whose handler makes the real
// authorization decision itself. A caller holding one of allowedRoles is
// treated exactly as RequireRoles treats them. A caller holding none is not
// refused for that: the internal-write-role gate still applies to them, and
// the request then goes on to the handler, which must refuse anyone it does
// not accept. Use it only when the handler's own check is unconditional on
// that path; otherwise this lets every authenticated caller through.
func RequireRolesOrDefer(resolver RoleResolver, allowedRoles ...CanonicalRole) func(http.Handler) http.Handler {
	return requireRoles(resolver, true, allowedRoles)
}

func requireRoles(resolver RoleResolver, deferToHandler bool, allowedRoles []CanonicalRole) func(http.Handler) http.Handler {
	allowed := make(map[CanonicalRole]struct{}, len(allowedRoles))
	for _, role := range allowedRoles {
		allowed[role] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			roles, ok := resolveRolesForRequest(w, r, resolver)
			if !ok {
				return
			}

			// No blanket-grant role here either, for the same reason as
			// HasPermission: the allow-list at the call site is the whole rule.
			allowedRole := false
			for _, role := range roles {
				if _, ok := allowed[role]; ok {
					allowedRole = true
					break
				}
			}
			if !allowedRole && !deferToHandler {
				writeForbiddenError(w, "You do not have permission to perform this action.")
				return
			}

			blocked, err := internalWriteBlocked(r.Context(), resolver)
			if err != nil {
				writeRolesResolutionError(w, r, err)
				return
			}
			if blocked {
				writeForbiddenError(w, "You do not have permission to perform this action.")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
