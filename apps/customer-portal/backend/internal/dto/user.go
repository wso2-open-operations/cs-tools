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

// Package dto defines the portal-facing response shapes returned to the
// customer-portal frontend, together with Map* functions that translate
// entity-service's raw response structs into them: the frontend never sees
// an entity-service struct directly, only these.
package dto

import "github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"

// UserMeResponse is the portal's response for GET /users/me. PhoneNumber and
// LastPasswordUpdateTime are not part of entity-service's response — the
// handler sets them separately from the SCIM client's result, since both are
// sourced from SCIM, not entity-service.
type UserMeResponse struct {
	ID                     string   `json:"id"`
	Email                  string   `json:"email"`
	FirstName              *string  `json:"firstName,omitempty"`
	LastName               string   `json:"lastName"`
	TimeZone               *string  `json:"timeZone,omitempty"`
	Roles                  []string `json:"roles"`
	PhoneNumber            *string  `json:"phoneNumber,omitempty"`
	LastPasswordUpdateTime *string  `json:"lastPasswordUpdateTime,omitempty"`
	// IsReadOnly is true only for an internal user outside the staff groups who
	// owns an account (any owner column): they see the projects of the accounts
	// they own and may change nothing there. It is false for everyone else, including a user outside the staff
	// groups who owns no account, who is a customer on their contact projects.
	IsReadOnly bool `json:"isReadOnly"`
	// OwnedProjects is set only with IsReadOnly: the ids of the projects of the
	// accounts the user owns, per owner role (customerSuccessManager,
	// technicalOwner, secondaryTechnicalOwner, accountManager,
	// renewalAccountManager). A role the user does not hold is left out.
	OwnedProjects map[string][]string `json:"ownedProjects,omitempty"`
	// ContactProjectIDs is set only for an internal user and lists the projects
	// they are a registered contact of. The webapp treats the user as a customer
	// on these projects.
	ContactProjectIDs *[]string `json:"contactProjectIds,omitempty"`
	// CanViewAllProjects is true for an internal user in the staff groups, who
	// can see every project, and for an account owner outside them (their owned
	// projects, read only), and so gets the "My projects" / "All projects" views
	// ("Owned projects" for an owner).
	CanViewAllProjects bool `json:"canViewAllProjects,omitempty"`
}

// MapUserMe builds the portal response from entity-service's GetUserMeResponse.
func MapUserMe(u entity.GetUserMeResponse) UserMeResponse {
	return UserMeResponse{
		ID:        u.ID,
		Email:     u.Email,
		FirstName: u.FirstName,
		LastName:  u.LastName,
		TimeZone:  u.TimeZone,
		Roles:     u.Roles,
	}
}

// UserUpdateResponse is the portal's response for PATCH /users/me.
type UserUpdateResponse struct {
	TimeZone *string `json:"timeZone,omitempty"`
}
