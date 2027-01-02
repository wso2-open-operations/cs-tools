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

// Package service is declared in interfaces.go.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// emailRE matches the Ballerina `Email` constraint used by the Customer Portal
// backend (`^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`).
var emailRE = regexp.MustCompile(`^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`)

// internalUserTypeRoles are the role names recompute_user_type's trigger
// (migration 0011_users_add_user_type.sql) resolves to user_type = INTERNAL.
var internalUserTypeRoles = []string{"admin", "internal"}

// requestsInternalUserType reports whether granting roles at user creation
// would resolve the new user's user_type to INTERNAL via that trigger.
func requestsInternalUserType(roles []domain.UserRole) bool {
	for _, role := range roles {
		for _, internal := range internalUserTypeRoles {
			if strings.EqualFold(string(role), internal) {
				return true
			}
		}
	}
	return false
}

// externalUserTypeRoles are the role names recompute_user_type's trigger
// resolves to user_type = EXTERNAL. Creating an EXTERNAL-type user via this
// endpoint is temporarily disabled -- see requestsExternalUserType.
var externalUserTypeRoles = []string{"external", "partner", "customer", "partner_admin", "customer_admin"}

// requestsExternalUserType reports whether granting roles at user creation
// would resolve the new user's user_type to EXTERNAL via that trigger.
func requestsExternalUserType(roles []domain.UserRole) bool {
	for _, role := range roles {
		for _, external := range externalUserTypeRoles {
			if strings.EqualFold(string(role), external) {
				return true
			}
		}
	}
	return false
}

// validateEmail returns a ValidationError unless email is present and matches
// emailRE. Used where a caller-supplied address is documented as
// `format: email` in openapi.yaml and would otherwise be forwarded upstream
// unchecked — a schema constraint the service does not enforce is not a
// constraint.
func validateEmail(email string) error {
	if email == "" {
		return &apierror.ValidationError{Msg: "email is required"}
	}
	if !emailRE.MatchString(email) {
		return &apierror.ValidationError{Msg: "email is not a valid email address"}
	}
	return nil
}

// validateUUIDs returns a ValidationError if any element of ids is not a valid UUID.
func validateUUIDs(field string, ids []string) error {
	for _, id := range ids {
		if !validate.IsUUID(id) {
			return &apierror.ValidationError{Msg: fmt.Sprintf("%s contains invalid UUID: %q", field, id)}
		}
	}
	return nil
}

// derefSeverity/derefState dereference domain.CaseView/Case's optional
// Severity/State (nil in practice for most real Postgres cases) to their plain
// zero-valued type, for a caller that predates those fields becoming optional.
func derefSeverity(s *domain.CaseSeverity) domain.CaseSeverity {
	if s == nil {
		return ""
	}
	return *s
}

func derefState(s *domain.CaseState) domain.CaseState {
	if s == nil {
		return ""
	}
	return *s
}

func derefWorkState(s *domain.CaseWorkState) domain.CaseWorkState {
	if s == nil {
		return ""
	}
	return *s
}

// validateDateRange enforces the same rules as the Ballerina reference's
// shared validateDateRange helper: both dates must be exactly 10 characters
// in YYYY-MM-DD format, startDate must be strictly before endDate, and the
// span between them must not exceed one year.
func validateDateRange(startDate, endDate string) error {
	if len(startDate) != 10 || len(endDate) != 10 ||
		startDate[4:5] != "-" || startDate[7:8] != "-" ||
		endDate[4:5] != "-" || endDate[7:8] != "-" {
		return &apierror.ValidationError{Msg: "invalid date format. Expected YYYY-MM-DD"}
	}

	startYear, errSY := strconv.Atoi(startDate[0:4])
	startMonth, errSM := strconv.Atoi(startDate[5:7])
	startDay, errSD := strconv.Atoi(startDate[8:10])
	endYear, errEY := strconv.Atoi(endDate[0:4])
	endMonth, errEM := strconv.Atoi(endDate[5:7])
	endDay, errED := strconv.Atoi(endDate[8:10])
	if errSY != nil || errSM != nil || errSD != nil || errEY != nil || errEM != nil || errED != nil {
		return &apierror.ValidationError{Msg: "invalid date format. Expected YYYY-MM-DD"}
	}

	if startDate >= endDate {
		return &apierror.ValidationError{Msg: "endDate must be after startDate"}
	}

	yearDiff := endYear - startYear
	if yearDiff > 1 || (yearDiff == 1 && (endMonth > startMonth || (endMonth == startMonth && endDay > startDay))) {
		return &apierror.ValidationError{Msg: "date range must not exceed 1 year"}
	}

	return nil
}

const (
	defaultLimit = 20
	// maxLimit is 50 because the backing data source rejects anything above 50 with
	// an opaque validation error. Capping here, at the single choke point every
	// search normalizes through, means a new search cannot silently reintroduce the
	// mismatch: it gets a named error naming the limit instead of a downstream 400.
	maxLimit          = 50
	maxSearchQueryLen = 200

	defaultUserLimit = 10
	maxUserLimit     = 50
)

// normalizePagination applies defaults and clamps to p in-place.
// Returns a ValidationError if the limit exceeds maxLimit.
func normalizePagination(p *domain.Pagination) error {
	if p.Limit <= 0 {
		p.Limit = defaultLimit
	}
	if p.Limit > maxLimit {
		return &apierror.ValidationError{Msg: fmt.Sprintf("limit cannot exceed %d", maxLimit)}
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	return nil
}

// normalizeUserPagination applies user-search-specific defaults (limit 10, max 50).
func normalizeUserPagination(p *domain.Pagination) error {
	if p.Limit <= 0 {
		p.Limit = defaultUserLimit
	}
	if p.Limit > maxUserLimit {
		return &apierror.ValidationError{Msg: "limit cannot exceed 50"}
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	return nil
}

// validateSearchQuery returns a ValidationError if q exceeds the character limit.
// maxProjectSfIDs bounds a projectSfIds filter.
const maxProjectSfIDs = 100

// validateProjectSfIDs rejects a projectSfIds filter that could never match
// (empty or padded values) or is oversized, so it fails loudly instead of
// silently returning nothing.
func validateProjectSfIDs(ids []string) error {
	if len(ids) > maxProjectSfIDs {
		return &apierror.ValidationError{Msg: fmt.Sprintf("projectSfIds cannot contain more than %d values", maxProjectSfIDs)}
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return &apierror.ValidationError{Msg: "projectSfIds must not contain empty values"}
		}
		if id != strings.TrimSpace(id) {
			return &apierror.ValidationError{Msg: "projectSfIds must not contain leading or trailing whitespace: " + strconv.Quote(id)}
		}
	}
	return nil
}

// validateDeploymentActiveFilter rejects asking for a specific active state and
// also asking to include inactive deployments, which contradict each other.
func validateDeploymentActiveFilter(active *bool, includeInactive bool) error {
	if active != nil && includeInactive {
		return &apierror.ValidationError{Msg: "active cannot be combined with includeInactive"}
	}
	return nil
}

func validateSearchQuery(q string) error {
	if utf8.RuneCountInString(q) > maxSearchQueryLen {
		return &apierror.ValidationError{Msg: "searchQuery cannot exceed 200 characters"}
	}
	return nil
}

type userService struct {
	repo repository.UserRepository
	// access gates UpdateUser/MakeUserInternal to internal callers only --
	// see UpdateUser's own doc comment for why this write needs stricter
	// gating than PatchMe (a user editing their own profile). nil is safe
	// for every other method, which never reads it -- only tests that don't
	// exercise UpdateUser/MakeUserInternal pass nil.
	access AccessService
	// csmPortalBackendClientID gates MakeUserInternal to apps/csm-portal/backend
	// specifically, not just any internal service -- see
	// requireCSMPortalBackendCaller's own doc comment. Empty disables the
	// route entirely (every call fails the client-id check), same posture
	// as the other three services that share this exact pattern.
	csmPortalBackendClientID string
}

// NewUserService constructs a UserService backed by the given repository and
// access service.
func NewUserService(repo repository.UserRepository, access AccessService, csmPortalBackendClientID string) UserService {
	return &userService{repo: repo, access: access, csmPortalBackendClientID: csmPortalBackendClientID}
}

// GetUser implements UserService.
func (s *userService) GetUser(ctx context.Context, id string) (domain.UserDetail, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.UserDetail{}, err
	}
	u, err := s.repo.GetUserDetail(ctx, id)
	if err != nil {
		return domain.UserDetail{}, err
	}
	if u.Roles, err = s.repo.GetUserRoles(ctx, id); err != nil {
		return domain.UserDetail{}, err
	}
	if u.Groups, err = s.repo.GetUserGroups(ctx, id); err != nil {
		return domain.UserDetail{}, err
	}
	// Project access applies to every non-staff user: customers and the
	// customer-side system accounts both hold project-contact rows.
	if u.UserType != domain.UserTypeInternal && u.Email != "" {
		if u.ProjectAccess, err = s.repo.GetUserProjectAccess(ctx, u.Email); err != nil {
			return domain.UserDetail{}, err
		}
	}
	return u, nil
}

// SearchUsers implements UserService.
// searchableUserTypes are the userTypes filter values: the types a Postgres
// user can have (see userTypeToEnum).
var searchableUserTypes = map[domain.UserType]bool{
	domain.UserTypeInternal: true,
	domain.UserTypeCustomer: true,
	domain.UserTypeSystem:   true,
}

func (s *userService) SearchUsers(ctx context.Context, req domain.SearchUsersRequest) (domain.SearchUsersResponse, error) {
	if err := normalizeUserPagination(&req.Pagination); err != nil {
		return domain.SearchUsersResponse{}, err
	}
	if err := validateSearchQuery(req.Filters.SearchQuery); err != nil {
		return domain.SearchUsersResponse{}, err
	}
	if err := validateUUIDs("userIds", req.Filters.UserIDs); err != nil {
		return domain.SearchUsersResponse{}, err
	}
	if err := validateUUIDs("groupIds", req.Filters.GroupIDs); err != nil {
		return domain.SearchUsersResponse{}, err
	}
	if err := validateUUIDs("teamIds", req.Filters.TeamIDs); err != nil {
		return domain.SearchUsersResponse{}, err
	}
	if req.SortBy.Field != "" && !validUserSortField[req.SortBy.Field] {
		return domain.SearchUsersResponse{}, &apierror.ValidationError{Msg: "sortBy.field contains invalid value: " + string(req.SortBy.Field)}
	}
	if req.SortBy.Order != "" && req.SortBy.Field == "" {
		return domain.SearchUsersResponse{}, &apierror.ValidationError{Msg: "sortBy.order requires sortBy.field to be set"}
	}
	if req.SortBy.Order != "" && !validUserSortOrder[req.SortBy.Order] {
		return domain.SearchUsersResponse{}, &apierror.ValidationError{Msg: "sortBy.order contains invalid value: " + string(req.SortBy.Order)}
	}
	if len(req.Filters.UserNames) > 50 {
		return domain.SearchUsersResponse{}, &apierror.ValidationError{Msg: "userNames cannot contain more than 50 values"}
	}
	if len(req.Filters.Emails) > 50 {
		return domain.SearchUsersResponse{}, &apierror.ValidationError{Msg: "emails cannot contain more than 50 values"}
	}
	if len(req.Filters.SearchQueryEmails) > 50 {
		return domain.SearchUsersResponse{}, &apierror.ValidationError{Msg: "searchQueryEmails cannot contain more than 50 values"}
	}
	if len(req.Filters.RoleIDs) > 50 {
		return domain.SearchUsersResponse{}, &apierror.ValidationError{Msg: "roleIds cannot contain more than 50 values"}
	}
	if err := validateEnums("userTypes", req.Filters.UserTypes, searchableUserTypes); err != nil {
		return domain.SearchUsersResponse{}, err
	}

	users, total, err := s.repo.SearchUsers(ctx, req)
	if err != nil {
		return domain.SearchUsersResponse{}, err
	}

	return domain.SearchUsersResponse{
		Users:   users,
		Total:   total,
		Limit:   req.Pagination.Limit,
		Offset:  req.Pagination.Offset,
		HasMore: req.Pagination.Offset+len(users) < total,
	}, nil
}

// GetMe implements UserService.
//
// The Postgres data source has no JWT validation of its own (that happens at
// the BFF), so the caller's identity is resolved the same way the rest of
// this package resolves an acting user from a forwarded token: decode the
// (already-validated) x-user-id-token JWT's email claim and look up the
// matching row. See case_service.go's identical pattern for CreateCase /
// CreateCaseComment.
//
// Postgres has role/user_role tables (migrations 0008/0010 -- see
// SearchUsers' roleIds filter, which does query them) and no group-membership
// table at all. GetMe doesn't resolve groups here: Groups is always empty
// because there is genuinely nothing to resolve it from — the frontend's
// team resolution is simply a no-op for this data source today. UserType IS
// populated (straight from GetUserByEmail's own already-resolved value) --
// a caller (apps/customer-portal/backend's internal-write-group gate, for
// one) relies on it to tell an INTERNAL-classified caller apart from a
// genuine customer/partner.
func (s *userService) GetMe(ctx context.Context) (domain.GetUserMeResponse, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return domain.GetUserMeResponse{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return domain.GetUserMeResponse{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		var nfe *apierror.NotFoundError
		if errors.As(err, &nfe) {
			// callerId, not email — see user_repo.go's GetUserByEmail for why
			// no log line on this path may carry the caller's email address.
			// UserID is Asgardeo's own stable per-account identifier (the
			// validated x-user-id-token's "userid" claim), already resolved
			// into context by auth.Middleware earlier in the chain.
			slog.WarnContext(ctx, "get me: no user found for caller", "callerId", auth.IdentityFromContext(ctx).UserID)
		}
		return domain.GetUserMeResponse{}, err
	}
	roles, err := s.repo.GetUserRoles(ctx, user.ID)
	if err != nil {
		return domain.GetUserMeResponse{}, err
	}
	// GetUserMeResponse.Groups's own doc comment: best-effort, empty rather
	// than a failed request when the lookup errors.
	groups, err := s.repo.GetUserGroups(ctx, user.ID)
	if err != nil {
		groups = []domain.UserGroupRef{}
	}

	// Best effort, and only for an INTERNAL user: a failed lookup reads as "owns
	// nothing", which can only take the read-only view away, never add one.
	ownsAccounts := false
	var ownedProjects map[string][]string
	if user.UserType == domain.UserTypeInternal {
		if owns, oerr := s.repo.OwnsAccount(ctx, user.ID); oerr != nil {
			slog.WarnContext(ctx, "get me: could not tell whether the caller owns an account", "err", oerr)
		} else {
			ownsAccounts = owns
		}
		if ownsAccounts {
			if owned, oerr := s.repo.OwnedProjectsByRole(ctx, user.ID); oerr != nil {
				slog.WarnContext(ctx, "get me: could not list the caller's owned projects", "err", oerr)
			} else {
				ownedProjects = owned
			}
		}
	}

	firstName := user.FirstName
	return domain.GetUserMeResponse{
		ID:            user.ID,
		Email:         user.Email,
		FirstName:     &firstName,
		LastName:      user.LastName,
		TimeZone:      user.Timezone,
		Phone:         user.Phone,
		UserType:      user.UserType,
		Roles:         roles,
		Groups:        groups,
		OwnsAccounts:  ownsAccounts,
		OwnedProjects: ownedProjects,
	}, nil
}

// GetUsersByIDs implements UserService.
//
// Ids that are not UUIDs are dropped rather than rejected. Callers build the
// list from records whose user reference is not always a user id -- a KB
// article's updated_by, for one, is free text (an email address, a system
// name) -- and "user".id is a UUID column, so such a value can never match a
// row. Passing it through makes Postgres reject the whole query ("invalid
// input syntax for type uuid"), which fails the lookup for every valid id in
// the same batch; a 400 (as validateUUIDs does for a single id) would fail it
// just the same. Skipping gives the answer a query would have: no match.
func (s *userService) GetUsersByIDs(ctx context.Context, ids []string) (domain.GetUsersByIDsResponse, error) {
	validIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		if validate.IsUUID(id) {
			validIDs = append(validIDs, id)
		}
	}
	if len(validIDs) == 0 {
		return domain.GetUsersByIDsResponse{Users: []domain.User{}}, nil
	}
	users, err := s.repo.GetUsersByIDs(ctx, validIDs)
	if err != nil {
		return domain.GetUsersByIDsResponse{}, err
	}
	return domain.GetUsersByIDsResponse{Users: users}, nil
}

// PatchMe implements UserService. Resolves the caller the same way GetMe
// does (x-user-id-token's email claim -> GetUserByEmail), so there is no
// caller-supplied id to trust -- a user can only ever update their own
// timezone through this endpoint.
// maxPhoneLen is the width of "user".phone (migration 0141); checked up front
// so an over-long value is a 400, not a database error.
const maxPhoneLen = 32

// phoneE164RE is the format a non-empty profile phone must have: E.164 with a
// leading "+", no separators. Same rule as the webapp and paging.
var phoneE164RE = regexp.MustCompile(`^\+[1-9]\d{7,14}$`)

// validateProfilePhone trims raw and checks it. An empty result means "clear
// the phone" and is valid. The value is never echoed in the error.
func validateProfilePhone(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if utf8.RuneCountInString(trimmed) > maxPhoneLen {
		return "", &apierror.ValidationError{Msg: fmt.Sprintf("phone must be at most %d characters", maxPhoneLen)}
	}
	if trimmed != "" && !phoneE164RE.MatchString(trimmed) {
		return "", &apierror.ValidationError{Msg: "phone must be in E.164 format, e.g. +14155552671"}
	}
	return trimmed, nil
}

func (s *userService) PatchMe(ctx context.Context, req domain.PatchUserMeRequest) (domain.PatchUserMeResponse, error) {
	var timezone, phone *string
	if req.TimeZone != "" {
		timezone = &req.TimeZone
	}
	if req.Phone != nil {
		trimmed, err := validateProfilePhone(*req.Phone)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
		phone = &trimmed
	}
	if timezone == nil && phone == nil {
		return domain.PatchUserMeResponse{}, &apierror.ValidationError{Msg: "at least one of timeZone or phone is required"}
	}
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return domain.PatchUserMeResponse{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return domain.PatchUserMeResponse{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return domain.PatchUserMeResponse{}, err
	}

	updated, err := s.repo.UpdateUserProfile(ctx, user.ID, timezone, phone)
	if err != nil {
		return domain.PatchUserMeResponse{}, err
	}

	return domain.PatchUserMeResponse{
		Message: "User updated successfully",
		User: domain.PatchUserMeUpdated{
			ID:        user.ID,
			UpdatedBy: email,
			UpdatedOn: updated.UpdatedOn.UTC().Format(time.RFC3339),
			TimeZone:  updated.Timezone,
			Phone:     updated.Phone,
		},
	}, nil
}

// UpdateUser implements UserService. Unlike PatchMe, userID comes from the
// caller (a portal admin acting on someone else's profile), not resolved
// from the caller's own token -- so this is gated to internal callers only,
// never reachable by an ordinary authenticated end user for an arbitrary id.
// Fine-grained authorization beyond "internal service" (e.g. Asgardeo admin
// only) is the caller's job (apps/csm-portal/backend), same posture as
// TeamService.AssignTeamLead -- except for req.MakeInternal, which this
// service itself restricts further (see requireCSMPortalBackendCaller below):
// that one field needs a narrower gate than the rest of this endpoint,
// because unlike a timezone or phone number it changes who the platform
// trusts as staff.
//
// req.MakeInternal true grants the "internal" role and revokes the
// external-side role set (external/customer/partner/customer_admin/
// partner_admin) -- the only way to actually change user_type, which
// migration 0011's trigger derives from user_role membership; writing the
// column directly would be silently overwritten by the next role change
// (confirmed live against a real deployment, which is why this exists at
// all: there was no admin action anywhere to fix that kind of mistake
// properly). Restricted to a @wso2.com target the same way CreateUser
// restricts an internal-type user at creation (see that method's own
// wso2EmailDomain check, above) -- an external/customer address must never
// become internal regardless of who asks. Combinable with timeZone/phone in
// the same call (e.g. an admin sets a newly-internalized user's timezone in
// one request), or sent alone.
func (s *userService) UpdateUser(ctx context.Context, userID string, req domain.UpdateUserRequest) (domain.PatchUserMeResponse, error) {
	makeInternal := req.MakeInternal != nil && *req.MakeInternal

	var actor string
	if makeInternal || req.Active != nil {
		action := "making a user internal"
		if !makeInternal {
			action = "activating or deactivating a user"
		}
		a, err := s.requireCSMPortalBackendCaller(ctx, action)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
		actor = a
	} else if err := RequireInternalCaller(ctx, s.access, "updating another user's profile is only available to internal services"); err != nil {
		return domain.PatchUserMeResponse{}, err
	}

	if err := validateUUIDs("id", []string{userID}); err != nil {
		return domain.PatchUserMeResponse{}, err
	}
	var timezone, phone *string
	if req.TimeZone != nil {
		if trimmedTZ := strings.TrimSpace(*req.TimeZone); trimmedTZ != "" {
			timezone = &trimmedTZ
		}
	}
	if req.Phone != nil {
		trimmed, err := validateProfilePhone(*req.Phone)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
		phone = &trimmed
	}
	if timezone == nil && phone == nil && !makeInternal && req.Active == nil {
		return domain.PatchUserMeResponse{}, &apierror.ValidationError{Msg: "at least one of timeZone, phone, makeInternal or active is required"}
	}
	// Checked before any write, so a refused combined request changes nothing.
	if req.Active != nil && !*req.Active {
		target, err := s.repo.GetUserDetail(ctx, userID)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
		if strings.EqualFold(target.Email, actor) {
			return domain.PatchUserMeResponse{}, &apierror.ValidationError{Msg: "you cannot deactivate your own account"}
		}
	}

	var updated domain.UserProfileUpdate
	if timezone != nil || phone != nil {
		var err error
		updated, err = s.repo.UpdateUserProfile(ctx, userID, timezone, phone)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
	}

	var userType domain.UserType
	if makeInternal {
		target, err := s.repo.GetUserDetail(ctx, userID)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
		if !strings.HasSuffix(strings.ToLower(target.Email), wso2EmailDomain) {
			return domain.PatchUserMeResponse{}, &apierror.ValidationError{Msg: "only a " + wso2EmailDomain + " user can be made internal"}
		}
		userType, err = s.repo.MakeUserInternal(ctx, userID, actor)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
	}

	var active *bool
	if req.Active != nil {
		on, err := s.repo.SetUserActive(ctx, userID, *req.Active, actor)
		if err != nil {
			return domain.PatchUserMeResponse{}, err
		}
		updated.UpdatedOn = on
		a := *req.Active
		active = &a
	}

	if actor == "" {
		actor = "internal"
		if token := middleware.UserIDTokenFromContext(ctx); token != "" {
			if email, err := emailFromJWT(token); err == nil {
				actor = email
			}
		}
	}

	updatedOn := updated.UpdatedOn
	if updatedOn.IsZero() {
		// No profile write happened (makeInternal was the only field set),
		// so there is no UpdateUserProfile result to read it from.
		updatedOn = time.Now().UTC()
	}

	resp := domain.PatchUserMeUpdated{
		ID:        userID,
		UpdatedBy: actor,
		UpdatedOn: updatedOn.UTC().Format(time.RFC3339),
		TimeZone:  updated.Timezone,
		Phone:     updated.Phone,
	}
	if makeInternal {
		resp.UserType = userType
	}
	resp.Active = active
	return domain.PatchUserMeResponse{Message: "User updated successfully", User: resp}, nil
}

// requireCSMPortalBackendCaller gates req.MakeInternal and req.Active (UpdateUser) on the
// caller being apps/csm-portal/backend itself, mirroring
// caseEscalationAccessService.requireCSMPortalBackendCaller/
// portalBannerService.requireCSMPortalBackendCaller/
// slaStatusService.requireCSMPortalBackendCaller exactly (see any of those
// for the full reasoning): whether the signed-in person is a CSM admin is
// decided once, by csm-portal-backend's own PermAdmin gate on this route,
// not a second time here against an independently-configured role list that
// can silently disagree with it. Returns the signed-in person's email for
// the audit trail (user_role.created_by/updated_by).
// action names the gated change for the refusal messages.
func (s *userService) requireCSMPortalBackendCaller(ctx context.Context, action string) (string, error) {
	if err := RequireInternalCaller(ctx, s.access, action+" is only available to internal services"); err != nil {
		return "", err
	}
	id := auth.IdentityFromContext(ctx)
	if id.UserEmail == "" {
		return "", &apierror.ForbiddenError{Msg: action + " needs a user token, not a service credential"}
	}
	if s.csmPortalBackendClientID == "" || id.ClientID != s.csmPortalBackendClientID {
		return "", &apierror.ForbiddenError{Msg: action + " is only available through the CSM Portal"}
	}
	return id.UserEmail, nil
}

// CreateUser implements UserService.
func (s *userService) CreateUser(ctx context.Context, req domain.CreateUserRequest) (domain.User, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return domain.User{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	actor, err := emailFromJWT(token)
	if err != nil {
		return domain.User{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}

	if err := validateEmail(req.Email); err != nil {
		return domain.User{}, err
	}
	if strings.TrimSpace(req.FirstName) == "" && strings.TrimSpace(req.LastName) == "" {
		return domain.User{}, &apierror.ValidationError{Msg: "firstName or lastName is required"}
	}
	if len(req.Roles) > 50 {
		return domain.User{}, &apierror.ValidationError{Msg: "roles cannot contain more than 50 values"}
	}
	if requestsInternalUserType(req.Roles) && !strings.HasSuffix(strings.ToLower(req.Email), wso2EmailDomain) {
		return domain.User{}, &apierror.ValidationError{Msg: "an internal-type user must have a " + wso2EmailDomain + " email address"}
	}
	if requestsExternalUserType(req.Roles) {
		return domain.User{}, &apierror.ValidationError{Msg: "creating an external-type user is not available at this time"}
	}

	// SystemProvisioned overrides actor to SystemActor, but only for a
	// caller verified as apps/csm-portal/backend forwarding a real
	// WSO2-domain user token -- the one combination ResolveScope's own
	// CSMPortalBackendClientID branch produces (Unrestricted and
	// HasInternalAccess together with a non-empty ViewerEmail; every other
	// branch leaves at least one of the three unset -- see AccessService's
	// own doc comment). Any other caller setting this flag is silently
	// ignored, not honored or rejected: it is never a caller-supplied actor
	// override, just a signal this one trusted, verified channel can send.
	if req.SystemProvisioned && s.access != nil {
		if scope, err := s.access.ResolveScope(ctx); err == nil && scope.Unrestricted && scope.HasInternalAccess && scope.ViewerEmail != "" {
			actor = domain.SystemActor
		}
	}

	return s.repo.CreateUser(ctx, req, actor)
}
