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

// Package domain defines the core data types shared across all layers of the
// entity service. No business logic lives here — only plain structs and enums.
package domain

import "strings"

// Pagination controls which page of results is returned.
// Limit defaults to 10 and is capped at 50 by the service layer.
type Pagination struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// AccountRef is a compact reference to an account.
type AccountRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// CreTeam is the account's CRE (customer relationship engineering) team,
	// resolved to a named group reference -- account.cre_team_id (migration
	// 000074) on the Postgres data source, see CaseRepository.GetCaseByID.
	CreTeam *EntityRef `json:"creTeam,omitempty"`
	// SreTeam is the account's SRE team, resolved to a named group reference
	// -- account.sre_team_id (migration 0075) on the Postgres data
	// source, see CaseRepository.GetCaseByID.
	SreTeam *EntityRef `json:"sreTeam,omitempty"`
}

// UserIDEmailRef is a compact user reference carrying only id and email.
type UserIDEmailRef struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// EntityRef is a compact reference to a named entity (project or deployment).
type EntityRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PersonRef is a compact reference to a person (e.g. an account's manager or
// technical owner), carrying an optional email alongside id/name. Kept
// separate from EntityRef because EntityRef is also used for many
// non-person references (projects, deployments, products, catalogs, ...)
// where an email field would be semantically meaningless.
type PersonRef struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
}

// UserReference is the canonical reference to a person appearing anywhere in
// this service's responses: exactly the user's id, email and display name.
// Every person-valued field is one of these, so a consumer has a single shape
// for "who did this", whichever entity it hangs off.
//
// ID is a pointer, serialized as an explicit null and never omitted, and that
// is deliberate — do not "fix" it.
//
// The backing data source hands over a user id only at the sites where it
// already had to resolve the user record for another reason (comment and
// attachment rows). Everywhere else — case creator, assignee on some
// responses, activity-feed actors, watchers — filling the id in would mean an
// extra per-row user lookup on hot list endpoints, in a data-source layer that
// is shared with a live production consumer. That cost was weighed and
// rejected: the id is left null there on purpose. Resolving it lazily inside
// this service would reintroduce exactly the per-row query that was rejected.
//
// Email and Name are the load-bearing fields and are populated at every site.
// A consumer that needs the id resolves it from the email through its own
// cached user lookup. An explicit null says "no id available here, resolve it
// yourself"; an omitted key would be indistinguishable from an older producer
// that does not populate the field at all.
type UserReference struct {
	ID    *string `json:"id"`
	Email string  `json:"email"`
	Name  string  `json:"name"`
	// IsInternal is true when the person resolved to an INTERNAL-type user
	// (WSO2 staff). Comment authors, and the creator and watch-list users of a
	// case read from PostgreSQL, set it. Absent means "not known to be
	// internal", never "known external".
	IsInternal bool `json:"isInternal,omitempty"`
}

// NewUserReference builds a UserReference for an actor. Pass the user's id when
// the data source already supplies one for that site, or "" when it does not:
// an empty id becomes an explicit JSON null rather than a fabricated value.
// Returns nil only when there is no actor at all, so a caller never emits a
// reference to nobody.
func NewUserReference(id, email, name string) *UserReference {
	if id == "" && email == "" && name == "" {
		return nil
	}
	ref := &UserReference{Email: email, Name: name}
	if id != "" {
		ref.ID = &id
	}
	return ref
}

// SystemUserReference is the author an announcement and every update posted on
// one show: the literal "system", never the real person. An announcement is
// published by the platform on behalf of WSO2, so naming the CSM who typed it
// would put a staff member's name and email in front of customers. The email is
// the "system" sentinel both portal backends already read as the platform's own
// automation account. IsInternal stays false and ID null: there is no user row.
func SystemUserReference() *UserReference {
	return &UserReference{Email: SystemAuthorLabel, Name: "System"}
}

// SystemAuthorLabel is the email of SystemUserReference, and what
// comment.created_by stores for a comment posted as system.
const SystemAuthorLabel = "system"

// NewAuthorReference is NewUserReference for a stored comment author.
// The stored "system" author becomes the system user.
func NewAuthorReference(id, email, name string) *UserReference {
	if strings.EqualFold(email, SystemAuthorLabel) {
		return SystemUserReference()
	}
	return NewUserReference(id, email, name)
}

// TotalNotComputed is the total a search response reports when the request set
// SkipTotal and the count was skipped: there is no total to report. It is not a
// lower bound; callers that asked to skip it must not display it. Not every
// search honours SkipTotal (a grouped case search and the announcement
// registry report a total regardless), so a response only carries it where the
// repository skipped the count.
const TotalNotComputed = -1
