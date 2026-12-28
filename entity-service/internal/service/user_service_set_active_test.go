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

package service

import (
	"context"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

var (
	activeTrue  = true
	activeFalse = false
)

func setActiveReq(active *bool) domain.UpdateUserRequest {
	return domain.UpdateUserRequest{Active: active}
}

// req.Active is for apps/csm-portal/backend only, like makeInternal: any other
// client, or no signed-in person, is refused before the repository is reached.
func TestSetUserActive_IsForTheCSMPortalBackendOnly(t *testing.T) {
	called := false
	repo := stubUserRepo{
		getUserDetail: func(context.Context, string) (domain.UserDetail, error) {
			called = true
			return domain.UserDetail{Email: "staff@example.com"}, nil
		},
		setUserActive: func(context.Context, string, bool, string) (time.Time, error) {
			called = true
			return time.Now(), nil
		},
	}
	svc := newMakeInternalUserService(repo)
	for name, ctx := range map[string]context.Context{
		"another client, even with a signed-in person": auth.WithIdentity(context.Background(), auth.Identity{
			Validated: true, UserEmail: "admin@example.com", ClientID: "some-other-client",
		}),
		"no signed-in user": auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: makeInternalTestClientID}),
	} {
		for _, active := range []*bool{&activeTrue, &activeFalse} {
			_, err := svc.UpdateUser(ctx, userDetailTestID, setActiveReq(active))
			wantForbidden(t, err, name)
		}
	}
	if called {
		t.Fatal("a refused caller reached the repository")
	}
}

func TestSetUserActive_DeactivatesAndReportsTheResult(t *testing.T) {
	var gotUserID, gotActor string
	var gotActive bool
	repo := stubUserRepo{
		getUserDetail: func(context.Context, string) (domain.UserDetail, error) {
			return domain.UserDetail{Email: "someone@example.com"}, nil
		},
		setUserActive: func(_ context.Context, userID string, active bool, actor string) (time.Time, error) {
			gotUserID, gotActive, gotActor = userID, active, actor
			return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), nil
		},
	}
	resp, err := newMakeInternalUserService(repo).UpdateUser(viaCSMPortalForUsers("admin@example.com"), userDetailTestID, setActiveReq(&activeFalse))
	if err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	if gotUserID != userDetailTestID || gotActive || gotActor != "admin@example.com" {
		t.Errorf("repo got (%q, %v, %q), want the user, false, and the signed-in person", gotUserID, gotActive, gotActor)
	}
	if resp.User.Active == nil || *resp.User.Active {
		t.Errorf("response active = %v, want false", resp.User.Active)
	}
	if resp.User.UpdatedOn != "2026-01-02T03:04:05Z" {
		t.Errorf("updatedOn = %q, want the repository's", resp.User.UpdatedOn)
	}
}

func TestSetUserActive_ActivatesWithoutLookingTheTargetUp(t *testing.T) {
	repo := stubUserRepo{
		getUserDetail: func(context.Context, string) (domain.UserDetail, error) {
			t.Fatal("activating needs no target lookup")
			return domain.UserDetail{}, nil
		},
	}
	resp, err := newMakeInternalUserService(repo).UpdateUser(viaCSMPortalForUsers("admin@example.com"), userDetailTestID, setActiveReq(&activeTrue))
	if err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	if resp.User.Active == nil || !*resp.User.Active {
		t.Errorf("response active = %v, want true", resp.User.Active)
	}
}

// An admin who deactivated their own account could not undo it from the portal.
func TestSetUserActive_RefusesDeactivatingYourself(t *testing.T) {
	written := false
	repo := stubUserRepo{
		getUserDetail: func(context.Context, string) (domain.UserDetail, error) {
			return domain.UserDetail{Email: "Admin@Example.com"}, nil
		},
		setUserActive: func(context.Context, string, bool, string) (time.Time, error) {
			written = true
			return time.Now(), nil
		},
		updateUserProfile: func(context.Context, string, *string, *string) (domain.UserProfileUpdate, error) {
			written = true
			return domain.UserProfileUpdate{}, nil
		},
	}
	tz := "Asia/Colombo"
	req := domain.UpdateUserRequest{TimeZone: &tz, Active: &activeFalse}
	_, err := newMakeInternalUserService(repo).UpdateUser(viaCSMPortalForUsers("admin@example.com"), userDetailTestID, req)
	wantInvalid(t, err, "deactivating yourself")
	if written {
		t.Fatal("a refused request still wrote something")
	}
}

func TestSetUserActive_AloneCountsAsAField(t *testing.T) {
	_, err := newMakeInternalUserService(stubUserRepo{}).UpdateUser(viaCSMPortalForUsers("admin@example.com"), userDetailTestID, domain.UpdateUserRequest{})
	wantInvalid(t, err, "no fields")
}
