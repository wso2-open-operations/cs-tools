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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// TestUserService_GetMe_ResolvesCallerFromToken proves GetMe decodes the
// caller's email from the x-user-id-token JWT and returns the matching
// Postgres user row, with empty (not fabricated) roles/groups since the
// Postgres data source has no such tables.
func TestUserService_GetMe_ResolvesCallerFromToken(t *testing.T) {
	timezone := "Asia/Colombo"
	repo := stubUserRepo{
		getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
			if email != "jane.doe@example.com" {
				t.Fatalf("GetUserByEmail called with unexpected email: %q", email)
			}
			return domain.User{
				ID:        "11111111-1111-1111-1111-111111111111",
				FirstName: "Jane",
				LastName:  "Doe",
				Email:     email,
				Timezone:  &timezone,
			}, nil
		},
	}
	svc := NewUserService(repo, nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.GetMe(ctx)
	if err != nil {
		t.Fatalf("GetMe returned error: %v", err)
	}
	if resp.ID != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("ID = %q, want the user's row id", resp.ID)
	}
	if resp.Email != "jane.doe@example.com" {
		t.Errorf("Email = %q, want jane.doe@example.com", resp.Email)
	}
	if resp.FirstName == nil || *resp.FirstName != "Jane" {
		t.Errorf("FirstName = %v, want Jane", resp.FirstName)
	}
	if resp.LastName != "Doe" {
		t.Errorf("LastName = %q, want Doe", resp.LastName)
	}
	if resp.TimeZone == nil || *resp.TimeZone != timezone {
		t.Errorf("TimeZone = %v, want %q", resp.TimeZone, timezone)
	}
	if len(resp.Roles) != 0 {
		t.Errorf("Roles = %v, want empty (Postgres has no roles table)", resp.Roles)
	}
	if len(resp.Groups) != 0 {
		t.Errorf("Groups = %v, want empty (Postgres has no group tables)", resp.Groups)
	}
}

// TestUserService_GetMe_PopulatesUserType proves GetMe carries through
// GetUserByEmail's own already-resolved UserType -- a real, reported bug
// had this field always left at its zero value on the Postgres data source
// regardless of the caller's actual classification, which meant a caller
// like apps/customer-portal/backend's internal-write-group gate (keyed
// on this exact field) could never recognize an INTERNAL-type user at all.
func TestUserService_GetMe_PopulatesUserType(t *testing.T) {
	for _, userType := range []domain.UserType{domain.UserTypeInternal, domain.UserTypeCustomer, ""} {
		t.Run(string(userType), func(t *testing.T) {
			repo := stubUserRepo{
				getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
					return domain.User{ID: "11111111-1111-1111-1111-111111111111", Email: email, UserType: userType}, nil
				},
			}
			svc := NewUserService(repo, nil, "")
			resp, err := svc.GetMe(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")))
			if err != nil {
				t.Fatalf("GetMe returned error: %v", err)
			}
			if resp.UserType != userType {
				t.Errorf("UserType = %q, want %q", resp.UserType, userType)
			}
		})
	}
}

// TestUserService_GetMe_Phone proves the user's phone is passed through to the
// response and serialised as "phone", and that a NULL phone is omitted.
func TestUserService_GetMe_Phone(t *testing.T) {
	phone := "+15555550123"
	for _, tc := range []struct {
		name     string
		phone    *string
		wantJSON bool
	}{
		{"with phone", &phone, true},
		{"NULL phone", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := stubUserRepo{
				getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
					return domain.User{ID: "11111111-1111-1111-1111-111111111111", Email: email, Phone: tc.phone}, nil
				},
			}
			svc := NewUserService(repo, nil, "")
			resp, err := svc.GetMe(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")))
			if err != nil {
				t.Fatalf("GetMe returned error: %v", err)
			}
			raw, err := json.Marshal(resp)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, present := m["phone"]
			if present != tc.wantJSON {
				t.Fatalf("phone present = %v, want %v (body %s)", present, tc.wantJSON, raw)
			}
			if tc.wantJSON && got != phone {
				t.Errorf("phone = %v, want %q", got, phone)
			}
		})
	}
}

// TestUserService_GetMe_RequiresToken proves a missing x-user-id-token header
// fails as Unauthorized rather than falling through to some other identity.
func TestUserService_GetMe_RequiresToken(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, nil, "")
	ctx := contextWithUserIDToken("")

	_, err := svc.GetMe(ctx)
	if _, ok := err.(*apierror.UnauthorizedError); !ok {
		t.Fatalf("GetMe error = %v (%T), want *apierror.UnauthorizedError", err, err)
	}
}

// TestUserService_GetMe_RejectsMalformedToken proves an undecodable
// x-user-id-token surfaces as a ValidationError, not an opaque failure.
func TestUserService_GetMe_RejectsMalformedToken(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, nil, "")
	ctx := contextWithUserIDToken("not-a-jwt")

	_, err := svc.GetMe(ctx)
	if _, ok := err.(*apierror.ValidationError); !ok {
		t.Fatalf("GetMe error = %v (%T), want *apierror.ValidationError", err, err)
	}
}

// TestUserService_GetMe_PropagatesRepoNotFound proves a token whose email has
// no matching Postgres user surfaces the repository's NotFoundError verbatim
// -- and that its message never carries the caller's email address, since
// writeServiceError (internal/handler/decode.go) logs every NotFoundError's
// Msg verbatim.
func TestUserService_GetMe_PropagatesRepoNotFound(t *testing.T) {
	repo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{}, &apierror.NotFoundError{Msg: "no user found with that email"}
		},
	}
	svc := NewUserService(repo, nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "ghost@example.com"))

	_, err := svc.GetMe(ctx)
	nfe, ok := err.(*apierror.NotFoundError)
	if !ok {
		t.Fatalf("GetMe error = %v (%T), want *apierror.NotFoundError", err, err)
	}
	if strings.Contains(nfe.Msg, "ghost@example.com") {
		t.Errorf("NotFoundError.Msg = %q, must never contain the caller's email address", nfe.Msg)
	}
}

// patchCall records what PatchMe handed to UpdateUserProfile.
type patchCall struct {
	userID          string
	timezone, phone *string
	called          bool
}

func patchRepo(call *patchCall) stubUserRepo {
	return stubUserRepo{
		getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
			return domain.User{ID: "11111111-1111-1111-1111-111111111111", Email: email}, nil
		},
		updateUserProfile: func(_ context.Context, userID string, timezone, phone *string) (domain.UserProfileUpdate, error) {
			*call = patchCall{userID: userID, timezone: timezone, phone: phone, called: true}
			out := domain.UserProfileUpdate{UpdatedOn: time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)}
			if timezone != nil {
				out.Timezone = timezone
			}
			if phone != nil && *phone != "" {
				out.Phone = phone
			}
			return out, nil
		},
	}
}

// TestUserService_PatchMe_UpdatesTimeZone proves PatchMe resolves the caller
// from their token (same as GetMe), never a caller-supplied id, and writes
// the new TimeZone to that user's own row, leaving phone untouched.
func TestUserService_PatchMe_UpdatesTimeZone(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{TimeZone: "Asia/Colombo"})
	if err != nil {
		t.Fatalf("PatchMe returned error: %v", err)
	}
	if call.userID != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("UpdateUserProfile called with userID %q, want the caller's own id", call.userID)
	}
	if call.timezone == nil || *call.timezone != "Asia/Colombo" {
		t.Errorf("timezone = %v, want Asia/Colombo", call.timezone)
	}
	if call.phone != nil {
		t.Errorf("phone = %q, want nil (untouched)", *call.phone)
	}
	if resp.User.ID != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("response User.ID = %q, want the caller's own id", resp.User.ID)
	}
	if resp.User.UpdatedOn != "2026-10-03T12:00:00Z" {
		t.Errorf("response User.UpdatedOn = %q, want 2026-10-03T12:00:00Z", resp.User.UpdatedOn)
	}
	if resp.User.TimeZone == nil || *resp.User.TimeZone != "Asia/Colombo" {
		t.Errorf("response User.TimeZone = %v, want Asia/Colombo", resp.User.TimeZone)
	}
}

// TestUserService_PatchMe_PhoneOnly proves a phone-only PATCH is accepted, the
// value is trimmed, and timezone is left untouched.
func TestUserService_PatchMe_PhoneOnly(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{Phone: strp("  +15555550123 ")})
	if err != nil {
		t.Fatalf("PatchMe returned error: %v", err)
	}
	if call.timezone != nil {
		t.Errorf("timezone = %q, want nil (untouched)", *call.timezone)
	}
	if call.phone == nil || *call.phone != "+15555550123" {
		t.Errorf("phone = %v, want trimmed +15555550123", call.phone)
	}
	if resp.User.Phone == nil || *resp.User.Phone != "+15555550123" {
		t.Errorf("response User.Phone = %v, want +15555550123", resp.User.Phone)
	}
}

// TestUserService_PatchMe_BothFields proves timeZone and phone are written together.
func TestUserService_PatchMe_BothFields(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	if _, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{TimeZone: "Asia/Colombo", Phone: strp("+15555550123")}); err != nil {
		t.Fatalf("PatchMe returned error: %v", err)
	}
	if call.timezone == nil || *call.timezone != "Asia/Colombo" || call.phone == nil || *call.phone != "+15555550123" {
		t.Errorf("got timezone=%v phone=%v, want both set", call.timezone, call.phone)
	}
}

// TestUserService_PatchMe_BlankPhoneClears proves a whitespace-only phone is
// handed to the repository as an empty string, which clears the column.
func TestUserService_PatchMe_BlankPhoneClears(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	if _, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{Phone: strp("   ")}); err != nil {
		t.Fatalf("PatchMe returned error: %v", err)
	}
	if call.phone == nil || *call.phone != "" {
		t.Errorf("phone = %v, want empty string (clear)", call.phone)
	}
}

// TestUserService_PatchMe_PhoneTooLong proves 33 characters is a ValidationError
// before the repository is reached, and 32 (after trimming) is accepted.
func TestUserService_PatchMe_PhoneTooLong(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	_, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{Phone: strp(strings.Repeat("1", 33))})
	if _, ok := err.(*apierror.ValidationError); !ok {
		t.Fatalf("PatchMe error = %v (%T), want *apierror.ValidationError", err, err)
	}
	if call.called {
		t.Error("UpdateUserProfile was called for an over-long phone")
	}
	// 32 characters passes the length cap but is not E.164, so it is still a 400,
	// with the format message rather than the length one.
	_, err = svc.PatchMe(ctx, domain.PatchUserMeRequest{Phone: strp(" " + strings.Repeat("1", 32) + " ")})
	ve, ok := err.(*apierror.ValidationError)
	if !ok || strings.Contains(ve.Msg, "at most") {
		t.Errorf("32 non-E.164 characters: error = %v, want the E.164 ValidationError", err)
	}
}

var invalidPhones = []string{
	"+1 555-010-0000",
	"0771234567",
	"+94 77 123 4567",
	"12345678",
	"+0771234567",
	"+1234567",            // too short (6 digits)
	"+1234567890123456",   // too long (16 digits)
	"+1555abc0123",        // letters
	"(+15555550123)",      // wrapped
	"+15555550123 ext 4",  // trailing text
	"+15555550123\n+1555", // embedded newline
}

// TestUserService_PatchMe_RejectsNonE164Phone proves every non-E.164 value is a
// ValidationError before the repository is reached, and the value is not echoed.
func TestUserService_PatchMe_RejectsNonE164Phone(t *testing.T) {
	for _, in := range invalidPhones {
		var call patchCall
		svc := NewUserService(patchRepo(&call), nil, "")
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
		_, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{Phone: strp(in)})
		ve, ok := err.(*apierror.ValidationError)
		if !ok {
			t.Errorf("%q: error = %v (%T), want *apierror.ValidationError", in, err, err)
			continue
		}
		if ve.Msg != "phone must be in E.164 format, e.g. +14155552671" {
			t.Errorf("%q: Msg = %q", in, ve.Msg)
		}
		if call.called {
			t.Errorf("%q: UpdateUserProfile was called", in)
		}
	}
}

// TestUserService_PatchMe_AcceptsE164Phone covers the accepted boundaries.
func TestUserService_PatchMe_AcceptsE164Phone(t *testing.T) {
	for _, in := range []string{"+15550100000", "+94771234567", "+12345678", "+123456789012345"} {
		var call patchCall
		svc := NewUserService(patchRepo(&call), nil, "")
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
		if _, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{Phone: strp(in)}); err != nil {
			t.Errorf("%q: unexpected error %v", in, err)
			continue
		}
		if call.phone == nil || *call.phone != in {
			t.Errorf("%q: stored %v", in, call.phone)
		}
	}
}

// TestUserService_PatchMe_AbsentPhoneUnchanged proves an omitted phone is not
// validated and not written.
func TestUserService_PatchMe_AbsentPhoneUnchanged(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{TimeZone: "Asia/Colombo"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if call.phone != nil {
		t.Errorf("phone = %q, want nil (untouched)", *call.phone)
	}
}

// TestUserService_PatchMe_RejectsEmptyBody proves a PATCH with neither field is
// a ValidationError before the repository is ever reached.
func TestUserService_PatchMe_RejectsEmptyBody(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, nil, "")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	_, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{})
	if _, ok := err.(*apierror.ValidationError); !ok {
		t.Fatalf("PatchMe error = %v (%T), want *apierror.ValidationError", err, err)
	}
}

// TestUserService_PatchMe_RequiresToken mirrors GetMe's own requirement: no
// x-user-id-token means no caller to resolve, regardless of the request body.
func TestUserService_PatchMe_RequiresToken(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, nil, "")
	ctx := contextWithUserIDToken("")

	_, err := svc.PatchMe(ctx, domain.PatchUserMeRequest{TimeZone: "Asia/Colombo"})
	if _, ok := err.(*apierror.UnauthorizedError); !ok {
		t.Fatalf("PatchMe error = %v (%T), want *apierror.UnauthorizedError", err, err)
	}
}

// TestUserService_SearchUsers_SortBy proves the Postgres path accepts the same
// sort fields the API advertises (it used to reject any sortBy, so the CSM users
// page, which sends name/asc, got a 400) and passes a valid sort to the
// repository, while a malformed one is still a validation error.
func TestUserService_SearchUsers_SortBy(t *testing.T) {
	tests := []struct {
		name    string
		sort    domain.UserSortBy
		wantErr string
	}{
		{name: "none", sort: domain.UserSortBy{}},
		{name: "name asc (what the CSM page sends)", sort: domain.UserSortBy{Field: "name", Order: "asc"}},
		{name: "createdOn desc", sort: domain.UserSortBy{Field: "createdOn", Order: "desc"}},
		{name: "updatedOn, order omitted", sort: domain.UserSortBy{Field: "updatedOn"}},
		{name: "unknown field", sort: domain.UserSortBy{Field: "email"}, wantErr: "sortBy.field contains invalid value: email"},
		{name: "order without field", sort: domain.UserSortBy{Order: "asc"}, wantErr: "sortBy.order requires sortBy.field to be set"},
		{name: "unknown order", sort: domain.UserSortBy{Field: "name", Order: "up"}, wantErr: "sortBy.order contains invalid value: up"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got domain.UserSortBy
			called := false
			repo := stubUserRepo{
				searchUsers: func(_ context.Context, req domain.SearchUsersRequest) ([]domain.User, int, error) {
					called = true
					got = req.SortBy
					return nil, 0, nil
				},
			}
			_, err := NewUserService(repo, nil, "").SearchUsers(context.Background(), domain.SearchUsersRequest{SortBy: tt.sort})
			if tt.wantErr != "" {
				var ve *apierror.ValidationError
				if !errors.As(err, &ve) || ve.Msg != tt.wantErr {
					t.Fatalf("err = %v, want ValidationError %q", err, tt.wantErr)
				}
				if called {
					t.Fatal("repository must not be reached for an invalid sort")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !called || got != tt.sort {
				t.Fatalf("repo saw sort %+v (called=%v), want %+v", got, called, tt.sort)
			}
		})
	}
}

// TestUserService_SearchUsers_ActiveFilterReachesRepository is the
// regression guard for a real bug: POST /users/search with an active
// filter (e.g. {roleIds: ["timecard_approver"], active: true}, the Time
// Tracking tab's own approver search) 400'd unconditionally on this data
// source, even though "user".is_active is a real, already-read column.
// Proves both true and false reach the repository rather than being
// rejected.
func TestUserService_SearchUsers_ActiveFilterReachesRepository(t *testing.T) {
	for _, active := range []bool{true, false} {
		t.Run(fmt.Sprintf("active=%v", active), func(t *testing.T) {
			var got *bool
			repo := stubUserRepo{
				searchUsers: func(_ context.Context, req domain.SearchUsersRequest) ([]domain.User, int, error) {
					got = req.Filters.Active
					return nil, 0, nil
				},
			}
			active := active
			req := domain.SearchUsersRequest{Filters: domain.SearchUsersFilters{Active: &active}}
			if _, err := NewUserService(repo, nil, "").SearchUsers(context.Background(), req); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got == nil || *got != active {
				t.Fatalf("repo saw Active = %v, want %v", got, active)
			}
		})
	}
}

// TestUserService_SearchUsers_UserIDsGroupFiltersReachRepository is the
// regression guard for another instance of the same bug: userIds, groupIds
// and groupNames were rejected outright on this data source, even though
// they're a plain u.id = ANY(...) and an EXISTS against team_member/team --
// both already used elsewhere (e.g. GetUserGroups). Proves all three reach
// the repository rather than being rejected.
func TestUserService_SearchUsers_UserIDsGroupFiltersReachRepository(t *testing.T) {
	userID := "11111111-1111-1111-1111-111111111111"
	groupID := "22222222-2222-2222-2222-222222222222"
	var got domain.SearchUsersFilters
	repo := stubUserRepo{
		searchUsers: func(_ context.Context, req domain.SearchUsersRequest) ([]domain.User, int, error) {
			got = req.Filters
			return nil, 0, nil
		},
	}
	req := domain.SearchUsersRequest{Filters: domain.SearchUsersFilters{
		UserIDs:    []string{userID},
		GroupIDs:   []string{groupID},
		GroupNames: []string{"CAB Approval"},
	}}
	if _, err := NewUserService(repo, nil, "").SearchUsers(context.Background(), req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.UserIDs) != 1 || got.UserIDs[0] != userID {
		t.Fatalf("repo saw UserIDs = %v, want [%s]", got.UserIDs, userID)
	}
	if len(got.GroupIDs) != 1 || got.GroupIDs[0] != groupID {
		t.Fatalf("repo saw GroupIDs = %v, want [%s]", got.GroupIDs, groupID)
	}
	if len(got.GroupNames) != 1 || got.GroupNames[0] != "CAB Approval" {
		t.Fatalf("repo saw GroupNames = %v, want [CAB Approval]", got.GroupNames)
	}
}

// TestUserService_SearchUsers_UserIDsGroupFilters_RejectsMalformedUUID proves
// userIds/groupIds/teamIds still validate as UUIDs before reaching the repository --
// only the blanket "unsupported on Postgres" rejection was removed.
func TestUserService_SearchUsers_UserIDsGroupFilters_RejectsMalformedUUID(t *testing.T) {
	tests := []struct {
		name    string
		filters domain.SearchUsersFilters
	}{
		{name: "userIds", filters: domain.SearchUsersFilters{UserIDs: []string{"not-a-uuid"}}},
		{name: "groupIds", filters: domain.SearchUsersFilters{GroupIDs: []string{"not-a-uuid"}}},
		{name: "teamIds", filters: domain.SearchUsersFilters{TeamIDs: []string{"not-a-uuid"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := stubUserRepo{
				searchUsers: func(context.Context, domain.SearchUsersRequest) ([]domain.User, int, error) {
					t.Fatal("repository should not be called for a malformed uuid")
					return nil, 0, nil
				},
			}
			req := domain.SearchUsersRequest{Filters: tt.filters}
			_, err := NewUserService(repo, nil, "").SearchUsers(context.Background(), req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
		})
	}
}

func TestUserService_SearchUsers_UserTypes(t *testing.T) {
	var got domain.SearchUsersFilters
	repo := stubUserRepo{
		searchUsers: func(_ context.Context, req domain.SearchUsersRequest) ([]domain.User, int, error) {
			got = req.Filters
			return nil, 0, nil
		},
	}
	svc := NewUserService(repo, nil, "")

	req := domain.SearchUsersRequest{Filters: domain.SearchUsersFilters{UserTypes: []domain.UserType{domain.UserTypeInternal}}}
	if _, err := svc.SearchUsers(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(got.UserTypes) != 1 || got.UserTypes[0] != domain.UserTypeInternal {
		t.Fatalf("repo saw UserTypes = %v, want [internal]", got.UserTypes)
	}

	req.Filters.UserTypes = []domain.UserType{domain.UserTypeExternal}
	_, err := svc.SearchUsers(context.Background(), req)
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want ValidationError for a type Postgres users never have", err)
	}
}

const userDetailTestID = "11111111-1111-1111-1111-111111111111"

func TestUserService_GetUser(t *testing.T) {
	staff := domain.UserDetail{ID: userDetailTestID, Name: "Sam Staff", Email: "sam@example.com", UserType: domain.UserTypeInternal, Active: true}
	customer := domain.UserDetail{ID: userDetailTestID, Name: "Cy Customer", Email: "cy@customer.example", UserType: domain.UserTypeCustomer, Active: true}
	access := []domain.UserContactAccess{{ProjectID: "p1", ProjectKey: "ACME", RegistrationState: "REGISTERED", GrantsCaseAccess: true, Roles: []string{"PORTAL_USER"}}}

	t.Run("staff gets roles and groups but no project access lookup", func(t *testing.T) {
		repo := stubUserRepo{
			getUserDetail: func(context.Context, string) (domain.UserDetail, error) { return staff, nil },
			getUserRoles:  func(context.Context, string) ([]string, error) { return []string{"admin"}, nil },
			getUserGroups: func(context.Context, string) ([]domain.UserGroupRef, error) {
				return []domain.UserGroupRef{{ID: "t1", Name: "CAB Approval"}}, nil
			},
			// getUserProjectAccess left nil: calling it panics, proving it is skipped.
		}
		got, err := NewUserService(repo, nil, "").GetUser(context.Background(), userDetailTestID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Roles) != 1 || got.Roles[0] != "admin" || len(got.Groups) != 1 || got.ProjectAccess != nil {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("customer also gets project access, looked up by their email", func(t *testing.T) {
		var lookedUp string
		repo := stubUserRepo{
			getUserDetail: func(context.Context, string) (domain.UserDetail, error) { return customer, nil },
			getUserProjectAccess: func(_ context.Context, email string) ([]domain.UserContactAccess, error) {
				lookedUp = email
				return access, nil
			},
		}
		got, err := NewUserService(repo, nil, "").GetUser(context.Background(), userDetailTestID)
		if err != nil {
			t.Fatal(err)
		}
		if lookedUp != "cy@customer.example" || len(got.ProjectAccess) != 1 || !got.ProjectAccess[0].GrantsCaseAccess {
			t.Errorf("lookedUp=%q got=%+v", lookedUp, got.ProjectAccess)
		}
	})

	t.Run("system user (customer-side shared account) also gets project access", func(t *testing.T) {
		system := domain.UserDetail{ID: userDetailTestID, Name: "Shared Account", Email: "shared@customer.example", UserType: domain.UserTypeSystem, Active: true}
		var lookedUp string
		repo := stubUserRepo{
			getUserDetail: func(context.Context, string) (domain.UserDetail, error) { return system, nil },
			getUserProjectAccess: func(_ context.Context, email string) ([]domain.UserContactAccess, error) {
				lookedUp = email
				return access, nil
			},
		}
		got, err := NewUserService(repo, nil, "").GetUser(context.Background(), userDetailTestID)
		if err != nil {
			t.Fatal(err)
		}
		if lookedUp != "shared@customer.example" || len(got.ProjectAccess) != 1 || got.ProjectAccess[0].ProjectID != "p1" {
			t.Errorf("lookedUp=%q got=%+v", lookedUp, got.ProjectAccess)
		}
	})

	t.Run("user with no type set is treated as non-staff and gets project access", func(t *testing.T) {
		untyped := domain.UserDetail{ID: userDetailTestID, Name: "Un Typed", Email: "untyped@customer.example", Active: true}
		called := false
		repo := stubUserRepo{
			getUserDetail: func(context.Context, string) (domain.UserDetail, error) { return untyped, nil },
			getUserProjectAccess: func(context.Context, string) ([]domain.UserContactAccess, error) {
				called = true
				return access, nil
			},
		}
		got, err := NewUserService(repo, nil, "").GetUser(context.Background(), userDetailTestID)
		if err != nil {
			t.Fatal(err)
		}
		if !called || len(got.ProjectAccess) != 1 {
			t.Errorf("called=%v got=%+v", called, got.ProjectAccess)
		}
	})

	t.Run("non-staff user without an email skips the project access lookup", func(t *testing.T) {
		noEmail := domain.UserDetail{ID: userDetailTestID, Name: "Shared Account", UserType: domain.UserTypeSystem, Active: true}
		repo := stubUserRepo{
			getUserDetail: func(context.Context, string) (domain.UserDetail, error) { return noEmail, nil },
			// getUserProjectAccess left nil: calling it panics, proving it is skipped.
		}
		got, err := NewUserService(repo, nil, "").GetUser(context.Background(), userDetailTestID)
		if err != nil {
			t.Fatal(err)
		}
		if got.ProjectAccess != nil {
			t.Errorf("got %+v", got.ProjectAccess)
		}
	})

	t.Run("malformed id is a validation error and never reaches the repository", func(t *testing.T) {
		_, err := NewUserService(stubUserRepo{}, nil, "").GetUser(context.Background(), "not-a-uuid")
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
	})

	t.Run("unknown user is not found", func(t *testing.T) {
		repo := stubUserRepo{getUserDetail: func(context.Context, string) (domain.UserDetail, error) {
			return domain.UserDetail{}, &apierror.NotFoundError{Msg: "no user"}
		}}
		_, err := NewUserService(repo, nil, "").GetUser(context.Background(), userDetailTestID)
		var nf *apierror.NotFoundError
		if !errors.As(err, &nf) {
			t.Fatalf("err = %v, want NotFoundError", err)
		}
	})

	t.Run("a lookup failure is an error, not a silently partial profile", func(t *testing.T) {
		boom := errors.New("db down")
		repo := stubUserRepo{
			getUserDetail: func(context.Context, string) (domain.UserDetail, error) { return staff, nil },
			getUserRoles:  func(context.Context, string) ([]string, error) { return nil, boom },
		}
		if _, err := NewUserService(repo, nil, "").GetUser(context.Background(), userDetailTestID); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
	})
}

func TestUserService_CreateUser(t *testing.T) {
	validReq := domain.CreateUserRequest{FirstName: "Jane", LastName: "Doe", Email: "jane.doe@example.com"}

	t.Run("resolves the acting caller from the token and forwards it as actor", func(t *testing.T) {
		var gotReq domain.CreateUserRequest
		var gotActor string
		repo := stubUserRepo{
			createUser: func(_ context.Context, req domain.CreateUserRequest, actor string) (domain.User, error) {
				gotReq, gotActor = req, actor
				return domain.User{ID: userDetailTestID, Email: req.Email}, nil
			},
		}
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		got, err := NewUserService(repo, nil, "").CreateUser(ctx, validReq)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotActor != "admin@example.com" {
			t.Errorf("actor = %q, want the caller's own email", gotActor)
		}
		if gotReq.Email != validReq.Email || gotReq.FirstName != validReq.FirstName || gotReq.LastName != validReq.LastName {
			t.Errorf("repo saw %+v, want %+v", gotReq, validReq)
		}
		if got.ID != userDetailTestID {
			t.Errorf("got = %+v, want the repository's row echoed back", got)
		}
	})

	t.Run("requires a token, same as GetMe", func(t *testing.T) {
		_, err := NewUserService(stubUserRepo{}, nil, "").CreateUser(contextWithUserIDToken(""), validReq)
		if _, ok := err.(*apierror.UnauthorizedError); !ok {
			t.Fatalf("err = %v (%T), want *apierror.UnauthorizedError", err, err)
		}
	})

	t.Run("rejects a missing or malformed email before reaching the repository", func(t *testing.T) {
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		for name, req := range map[string]domain.CreateUserRequest{
			"empty":     {FirstName: "Jane", LastName: "Doe"},
			"malformed": {FirstName: "Jane", LastName: "Doe", Email: "not-an-email"},
		} {
			t.Run(name, func(t *testing.T) {
				_, err := NewUserService(stubUserRepo{}, nil, "").CreateUser(ctx, req)
				if _, ok := err.(*apierror.ValidationError); !ok {
					t.Fatalf("err = %v (%T), want *apierror.ValidationError", err, err)
				}
			})
		}
	})

	t.Run("requires at least a first or last name", func(t *testing.T) {
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		_, err := NewUserService(stubUserRepo{}, nil, "").CreateUser(ctx, domain.CreateUserRequest{Email: "jane.doe@example.com"})
		if _, ok := err.(*apierror.ValidationError); !ok {
			t.Fatalf("err = %v (%T), want *apierror.ValidationError", err, err)
		}
	})

	t.Run("rejects granting an internal-resolving role to a non-wso2.com email", func(t *testing.T) {
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		for _, role := range []domain.UserRole{"internal", "admin", "Admin"} {
			t.Run(string(role), func(t *testing.T) {
				req := domain.CreateUserRequest{FirstName: "Jane", LastName: "Doe", Email: "jane.doe@example.com", Roles: []domain.UserRole{role}}
				_, err := NewUserService(stubUserRepo{}, nil, "").CreateUser(ctx, req)
				if _, ok := err.(*apierror.ValidationError); !ok {
					t.Fatalf("err = %v (%T), want *apierror.ValidationError", err, err)
				}
			})
		}
	})

	t.Run("allows an internal-resolving role for a wso2.com email", func(t *testing.T) {
		repo := stubUserRepo{
			createUser: func(_ context.Context, req domain.CreateUserRequest, actor string) (domain.User, error) {
				return domain.User{ID: userDetailTestID, Email: req.Email}, nil
			},
		}
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		req := domain.CreateUserRequest{FirstName: "Jane", LastName: "Doe", Email: "jane.doe@wso2.com", Roles: []domain.UserRole{"internal"}}
		if _, err := NewUserService(repo, nil, "").CreateUser(ctx, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("allows a non-wso2.com email for a role that resolves to neither internal nor external", func(t *testing.T) {
		repo := stubUserRepo{
			createUser: func(_ context.Context, req domain.CreateUserRequest, actor string) (domain.User, error) {
				return domain.User{ID: userDetailTestID, Email: req.Email}, nil
			},
		}
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		req := domain.CreateUserRequest{FirstName: "Jane", LastName: "Doe", Email: "jane.doe@example.com", Roles: []domain.UserRole{"agent"}}
		if _, err := NewUserService(repo, nil, "").CreateUser(ctx, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("rejects granting an external-resolving role -- creating an external-type user is temporarily disabled", func(t *testing.T) {
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		for _, role := range []domain.UserRole{"external", "partner", "customer", "partner_admin", "customer_admin", "External"} {
			t.Run(string(role), func(t *testing.T) {
				req := domain.CreateUserRequest{FirstName: "Jane", LastName: "Doe", Email: "jane.doe@example.com", Roles: []domain.UserRole{role}}
				_, err := NewUserService(stubUserRepo{}, nil, "").CreateUser(ctx, req)
				if _, ok := err.(*apierror.ValidationError); !ok {
					t.Fatalf("err = %v (%T), want *apierror.ValidationError", err, err)
				}
			})
		}
	})

	t.Run("systemProvisioned overrides actor to SYSTEM only for a verified CSM-portal-backend caller", func(t *testing.T) {
		var gotActor string
		repo := stubUserRepo{
			createUser: func(_ context.Context, req domain.CreateUserRequest, actor string) (domain.User, error) {
				gotActor = actor
				return domain.User{ID: userDetailTestID, Email: req.Email}, nil
			},
		}
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "new.engineer@wso2.com"))
		req := domain.CreateUserRequest{FirstName: "Jane", LastName: "Doe", Email: "jane.doe@example.com", SystemProvisioned: true}
		csmPortalBackendAccess := stubAccessServiceWithScope{scope: AccessScope{
			Unrestricted: true, HasInternalAccess: true, ViewerEmail: "new.engineer@wso2.com",
		}}
		if _, err := NewUserService(repo, csmPortalBackendAccess, "").CreateUser(ctx, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotActor != domain.SystemActor {
			t.Errorf("actor = %q, want %q", gotActor, domain.SystemActor)
		}
	})

	t.Run("systemProvisioned is ignored for a caller whose scope doesn't match the CSM-portal-backend shape", func(t *testing.T) {
		for name, access := range map[string]AccessService{
			"plain unrestricted (e.g. a pure M2M client id)": alwaysUnrestrictedAccess{},
			"nil access (not wired up)":                      nil,
		} {
			t.Run(name, func(t *testing.T) {
				var gotActor string
				repo := stubUserRepo{
					createUser: func(_ context.Context, req domain.CreateUserRequest, actor string) (domain.User, error) {
						gotActor = actor
						return domain.User{ID: userDetailTestID, Email: req.Email}, nil
					},
				}
				ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "caller@example.com"))
				req := domain.CreateUserRequest{FirstName: "Jane", LastName: "Doe", Email: "jane.doe@example.com", SystemProvisioned: true}
				if _, err := NewUserService(repo, access, "").CreateUser(ctx, req); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if gotActor != "caller@example.com" {
					t.Errorf("actor = %q, want the caller's own email (systemProvisioned must be ignored)", gotActor)
				}
			})
		}
	})

	t.Run("propagates the repository's conflict on a duplicate email", func(t *testing.T) {
		repo := stubUserRepo{
			createUser: func(context.Context, domain.CreateUserRequest, string) (domain.User, error) {
				return domain.User{}, &apierror.ConflictError{Msg: "a user with this email already exists"}
			},
		}
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "admin@example.com"))
		_, err := NewUserService(repo, nil, "").CreateUser(ctx, validReq)
		ce, ok := err.(*apierror.ConflictError)
		if !ok {
			t.Fatalf("err = %v (%T), want *apierror.ConflictError", err, err)
		}
		if strings.Contains(ce.Msg, "jane.doe@example.com") {
			t.Errorf("ConflictError.Msg = %q, must never contain the submitted email address", ce.Msg)
		}
	})
}

const testUpdatePhoneUserID = "22222222-2222-2222-2222-222222222222"

func phoneReq(phone string) domain.UpdateUserRequest {
	return domain.UpdateUserRequest{Phone: &phone}
}

func TestUserService_UpdateUser_RequiresInternalCaller(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, restrictedAccess{}, "")

	_, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, phoneReq("+15555550123"))

	var fe *apierror.ForbiddenError
	if !errors.As(err, &fe) {
		t.Fatalf("expected ForbiddenError for a non-internal caller, got %v", err)
	}
}

func TestUserService_UpdateUser_RejectsMalformedUserID(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, alwaysUnrestrictedAccess{}, "")

	_, err := svc.UpdateUser(context.Background(), "not-a-uuid", phoneReq("+15555550123"))

	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected ValidationError for a malformed id, got %v", err)
	}
}

func TestUserService_UpdateUser_RejectsWhenNeitherFieldGiven(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, alwaysUnrestrictedAccess{}, "")

	_, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, domain.UpdateUserRequest{})

	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected ValidationError when neither timeZone nor phone is given, got %v", err)
	}
}

func TestUserService_UpdateUser_ClearsPhoneOnBlank(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), alwaysUnrestrictedAccess{}, "")

	_, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, phoneReq("   "))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if call.phone == nil || *call.phone != "" {
		t.Errorf("phone = %v, want a pointer to an empty string (clears it)", call.phone)
	}
}

func TestUserService_UpdateUser_RejectsOverLongPhone(t *testing.T) {
	svc := NewUserService(stubUserRepo{}, alwaysUnrestrictedAccess{}, "")

	_, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, phoneReq(strings.Repeat("1", maxPhoneLen+1)))

	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected ValidationError for an over-long phone, got %v", err)
	}
}

func TestUserService_UpdateUser_RejectsNonE164Phone(t *testing.T) {
	for _, in := range invalidPhones {
		var call patchCall
		svc := NewUserService(patchRepo(&call), alwaysUnrestrictedAccess{}, "")
		_, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, phoneReq(in))
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%q: expected ValidationError, got %v", in, err)
			continue
		}
		if ve.Msg != "phone must be in E.164 format, e.g. +14155552671" {
			t.Errorf("%q: Msg = %q", in, ve.Msg)
		}
		if call.called {
			t.Errorf("%q: UpdateUserProfile was called", in)
		}
	}
}

func TestUserService_UpdateUser_AbsentPhoneUnchanged(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), alwaysUnrestrictedAccess{}, "")
	tz := "Asia/Colombo"
	if _, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, domain.UpdateUserRequest{TimeZone: &tz}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if call.phone != nil {
		t.Errorf("phone = %q, want nil (untouched)", *call.phone)
	}
}

func TestUserService_UpdateUser_StoresTrimmedPhoneForGivenUser(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), alwaysUnrestrictedAccess{}, "")

	resp, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, phoneReq("  +15555550123  "))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !call.called {
		t.Fatal("expected UpdateUserProfile to be called")
	}
	if call.userID != testUpdatePhoneUserID {
		t.Errorf("UpdateUserProfile called with userID %q, want %q", call.userID, testUpdatePhoneUserID)
	}
	if call.timezone != nil {
		t.Errorf("timezone = %v, want nil (untouched)", call.timezone)
	}
	if call.phone == nil || *call.phone != "+15555550123" {
		t.Errorf("phone = %v, want +15555550123", call.phone)
	}
	if resp.User.ID != testUpdatePhoneUserID {
		t.Errorf("response User.ID = %q, want %q", resp.User.ID, testUpdatePhoneUserID)
	}
	if resp.User.Phone == nil || *resp.User.Phone != "+15555550123" {
		t.Errorf("response User.Phone = %v, want +15555550123", resp.User.Phone)
	}
	if resp.User.UpdatedBy != "internal" {
		t.Errorf("response User.UpdatedBy = %q, want internal (no caller token)", resp.User.UpdatedBy)
	}
}

func TestUserService_UpdateUser_SetsTimeZone(t *testing.T) {
	var call patchCall
	svc := NewUserService(patchRepo(&call), alwaysUnrestrictedAccess{}, "")

	tz := "Asia/Colombo"
	_, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, domain.UpdateUserRequest{TimeZone: &tz})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if call.timezone == nil || *call.timezone != tz {
		t.Errorf("timezone = %v, want %q", call.timezone, tz)
	}
	if call.phone != nil {
		t.Errorf("phone = %v, want nil (untouched)", call.phone)
	}
}

func TestUserService_UpdateUser_RepoError(t *testing.T) {
	boom := errors.New("boom")
	repo := stubUserRepo{
		updateUserProfile: func(context.Context, string, *string, *string) (domain.UserProfileUpdate, error) {
			return domain.UserProfileUpdate{}, boom
		},
	}
	svc := NewUserService(repo, alwaysUnrestrictedAccess{}, "")

	_, err := svc.UpdateUser(context.Background(), testUpdatePhoneUserID, phoneReq("+15555550123"))
	if !errors.Is(err, boom) {
		t.Fatalf("expected repo error, got %v", err)
	}
}

// ownerRepo is a user who owns accounts, with the projects per owner role.
type ownerRepo struct {
	stubUserRepo
	owns  bool
	owned map[string][]string
	err   error
}

func (r ownerRepo) OwnsAccount(context.Context, string) (bool, error) { return r.owns, nil }
func (r ownerRepo) OwnedProjectsByRole(context.Context, string) (map[string][]string, error) {
	return r.owned, r.err
}

// TestUserService_GetMe_OwnedProjects proves the owned projects are returned for
// an INTERNAL account owner only, and that a failed lookup leaves them out
// without failing the request.
func TestUserService_GetMe_OwnedProjects(t *testing.T) {
	owned := map[string][]string{"technicalOwner": {"p1", "p2"}, "accountManager": {"p3"}}
	for _, tc := range []struct {
		name     string
		userType domain.UserType
		repo     ownerRepo
		want     map[string][]string
	}{
		{"internal owner", domain.UserTypeInternal, ownerRepo{owns: true, owned: owned}, owned},
		{"internal, owns nothing", domain.UserTypeInternal, ownerRepo{owned: owned}, nil},
		{"customer", domain.UserTypeCustomer, ownerRepo{owns: true, owned: owned}, nil},
		{"lookup fails", domain.UserTypeInternal, ownerRepo{owns: true, err: errors.New("boom")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.repo.stubUserRepo = stubUserRepo{
				getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
					return domain.User{ID: "11111111-1111-1111-1111-111111111111", Email: email, UserType: tc.userType}, nil
				},
			}
			resp, err := NewUserService(tc.repo, nil, "").GetMe(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")))
			if err != nil {
				t.Fatalf("GetMe returned error: %v", err)
			}
			if !reflect.DeepEqual(resp.OwnedProjects, tc.want) {
				t.Errorf("OwnedProjects = %v, want %v", resp.OwnedProjects, tc.want)
			}
		})
	}
}
