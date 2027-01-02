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

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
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
	roles    []CanonicalRole
	userType string
	// ownsAccounts is GetMe's OwnsAccounts, cached with the roles so the
	// read-only view costs no extra call.
	ownsAccounts bool
	expiresAt    time.Time
}

// CachedRoleResolver implements RoleResolver with an in-memory TTL cache.
type CachedRoleResolver struct {
	client EntityUserClient
	ttl    time.Duration
	mu     sync.RWMutex
	cache  map[string]cachedRoleEntry
	// internalWriteGroups is set via WithInternalWriteGroups; see
	// IsInternalNonStaff.
	internalWriteGroups []string
	// projects is set via WithProjectSearcher; see ContactProjectIDs.
	projects ProjectSearcher
}

// contactProjectPageSize and maxContactProjectPages bound the project search
// ContactProjectIDs runs.
const (
	contactProjectPageSize = 50
	maxContactProjectPages = 20
)

// ProjectSearcher is the slice of the entity client ContactProjectIDs needs.
type ProjectSearcher interface {
	SearchProjects(ctx context.Context, req entity.SearchProjectsRequest) (entity.SearchProjectsResponse, error)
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

// WithInternalWriteGroups sets the JWT "groups" claim values of the internal
// staff who see every project in this portal. Returns r for chaining at the
// construction site. Leaving this unset (nil/empty) makes IsInternalNonStaff
// always report false, so every internal user is treated as staff.
func (r *CachedRoleResolver) WithInternalWriteGroups(groups []string) *CachedRoleResolver {
	r.internalWriteGroups = groups
	return r
}

// WithProjectSearcher sets the project search ContactProjectIDs runs. Returns r
// for chaining.
func (r *CachedRoleResolver) WithProjectSearcher(projects ProjectSearcher) *CachedRoleResolver {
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
		roles:        NormalizeRoles(resp.Roles),
		userType:     resp.UserType,
		ownsAccounts: resp.OwnsAccounts,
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

// IsInternalNonStaff reports whether the caller is an INTERNAL-type user who
// belongs to none of the configured internalWriteGroups, so they are scoped to
// their own projects as a customer. It is false whenever the groups are not
// configured and always false for a customer or partner.
func (r *CachedRoleResolver) IsInternalNonStaff(ctx context.Context) (bool, error) {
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

// IsStaff reports whether the caller is an INTERNAL-type user who is not scoped to
// their own projects as a customer: WSO2 staff, whom entity-service leaves
// unrestricted. It is the complement of IsInternalNonStaff among internal users,
// so it classifies exactly as ScopeInternalNonStaff does.
func (r *CachedRoleResolver) IsStaff(ctx context.Context) (bool, error) {
	entry, err := r.resolve(ctx)
	if err != nil {
		return false, err
	}
	if entry.userType != entity.UserTypeInternal {
		return false, nil
	}
	nonStaff, err := r.IsInternalNonStaff(ctx)
	if err != nil {
		return false, err
	}
	return !nonStaff, nil
}

// OwnsAccounts reports whether the caller is an INTERNAL-type user who is named
// in an owner column of an account. Such a user outside the staff groups sees
// the projects of those accounts, read only.
func (r *CachedRoleResolver) OwnsAccounts(ctx context.Context) (bool, error) {
	entry, err := r.resolve(ctx)
	if err != nil {
		return false, err
	}
	return entry.userType == entity.UserTypeInternal && entry.ownsAccounts, nil
}

// ContactProjectIDs returns the ids of the projects the caller is a registered
// contact of. The search runs under the membership scope, so it can only
// return those projects. The caller decides whether to ask (only internal
// users need it).
func (r *CachedRoleResolver) ContactProjectIDs(ctx context.Context) ([]string, error) {
	if r.projects == nil {
		return nil, nil
	}
	// Always scoped to the user's own projects, even for staff who see them all.
	scoped := entity.WithScopeToMemberships(ctx)
	var ids []string
	for page := 0; page < maxContactProjectPages; page++ {
		resp, err := r.projects.SearchProjects(scoped, entity.SearchProjectsRequest{
			Pagination: entity.Pagination{Limit: contactProjectPageSize, Offset: page * contactProjectPageSize},
		})
		if err != nil {
			return nil, fmt.Errorf("rbac: failed to resolve the caller's contact projects: %w", err)
		}
		for _, p := range resp.Projects {
			ids = append(ids, p.ID)
		}
		if len(resp.Projects) < contactProjectPageSize {
			break
		}
	}
	return ids, nil
}

// summarizeRoleErr is a log-safe summary of a failed role or view lookup: the
// upstream status when there is one, never the raw error, which for a transport
// failure can carry the request URL.
func summarizeRoleErr(err error) string {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) {
		return fmt.Sprintf("upstream status %d", apiErr.StatusCode)
	}
	return "request failed"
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
		slog.ErrorContext(r.Context(), "rbac: failed to resolve roles", "err", summarizeRoleErr(err))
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

			next.ServeHTTP(w, r)
		})
	}
}

// RequirePermissionOrDefer is RequirePermission for a route whose handler makes
// the real authorization decision itself. A caller holding the permission is
// let through with the action recorded (GrantedActionFromContext); a caller
// without it is let through unrecorded instead of refused, and the handler
// must refuse anyone it does not accept. Use it only when the handler's own
// check is unconditional on that path.
func RequirePermissionOrDefer(resolver RoleResolver, module Module, action Action) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			roles, ok := resolveRolesForRequest(w, r, resolver)
			if !ok {
				return
			}
			if HasPermission(roles, module, action) {
				r = r.WithContext(WithGrantedAction(r.Context(), action))
			}
			next.ServeHTTP(w, r)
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

			for _, action := range actions {
				if !HasPermission(roles, module, action) {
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
// route (project-contact management).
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

			next.ServeHTTP(w, r)
		})
	}
}
