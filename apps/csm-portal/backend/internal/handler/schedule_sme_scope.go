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

package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// smeFamily is the Team Schedule family a product_team caller is limited to.
const smeFamily = "SME"

// errSmeOutOfScope is a request, from a caller limited to their own SME teams,
// that names a team or a person outside them.
var errSmeOutOfScope = errors.New("outside the caller's SME teams")

// smeScope is what a caller holding PermViewSmeSchedule but not PermView (the
// product_team role on its own) may read of the Team Schedule: the SME teams
// they belong to, and everyone on those teams.
type smeScope struct {
	// teams maps the lower-cased key of each of the caller's SME teams to the
	// key as the catalogue spells it, which is what goes back upstream.
	teams map[string]string
	// users holds the lower-cased platform user ids of everyone on them.
	users map[string]struct{}
}

func (s *smeScope) hasTeam(key string) bool {
	_, ok := s.teams[strings.ToLower(strings.TrimSpace(key))]
	return ok
}

func (s *smeScope) hasUser(id string) bool {
	_, ok := s.users[strings.ToLower(strings.TrimSpace(id))]
	return ok
}

// teamKeys lists the scope's team keys, for a body that names them.
func (s *smeScope) teamKeys() []string {
	keys := make([]string, 0, len(s.teams))
	for _, k := range s.teams {
		keys = append(keys, k)
	}
	return keys
}

// WithSmeScope turns on the narrowing for a caller who holds product_team but
// not PermWrite (see smeLimited): access decides who that is, and me
// resolves their platform user id (GET /users/me). Without it no caller is
// narrowed, which is only right where the route floor alone is enough, so
// cmd/server wires it and routes_test.go pins that.
func (h *ScheduleHandler) WithSmeScope(access *AccessGuard, me userMeGetter) *ScheduleHandler {
	h.access = access
	h.me = me
	return h
}

// smeLimited reports whether the caller is limited to their own SME teams: a
// guard is wired, the caller holds product_team and does not hold PermWrite
// (cs_engineer and admin, the roles that see every schedule). Holding PermView
// as well (a viewer) does not lift it: a viewer's own role never offers Team
// Schedule, so product_team is the only reason they are here and the narrowing
// it brings must hold. A caller without product_team is never narrowed: the
// route floor already refuses anyone who holds neither.
func (h *ScheduleHandler) smeLimited(user *middleware.UserInfo) bool {
	if h.access == nil || h.access.Permits(PermWrite, user.Roles) {
		return false
	}
	for _, key := range h.access.RolesFor(user.Roles) {
		if key == "product_team" {
			return true
		}
	}
	return false
}

// smeScopeFor works out the caller's scope. restricted is false for a caller
// with full read access, who gets no narrowing; ok is false once it has
// written the response (a failed lookup refuses, it never falls back to
// showing everything).
//
// The teams come from the catalogue entity-service already serves: a team of
// the SME family whose members include the caller's platform user id.
func (h *ScheduleHandler) smeScopeFor(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo) (scope *smeScope, restricted, ok bool) {
	if !h.smeLimited(user) {
		return nil, false, true
	}
	if h.me == nil {
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return nil, true, false
	}

	id := resolveCurrentUserID(r.Context(), h.me, user)
	if id == "" {
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return nil, true, false
	}

	raw, err := h.entity.GetScheduleCatalogue(r.Context())
	if err != nil {
		mapUpstreamErrorGeneric(w, err, "Failed to load the schedule catalogue.")
		return nil, true, false
	}
	scope, err = smeScopeFromCatalogue(raw, id)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Failed to load the schedule catalogue.")
		return nil, true, false
	}
	return scope, true, true
}

type catalogueTeam struct {
	Key     string `json:"key"`
	Family  string `json:"family"`
	Members []struct {
		UserID   string `json:"userId"`
		IsActive *bool  `json:"isActive"`
	} `json:"members"`
}

// smeScopeFromCatalogue picks the SME teams userID is an active member of.
func smeScopeFromCatalogue(raw []byte, userID string) (*smeScope, error) {
	var cat struct {
		Teams []catalogueTeam `json:"teams"`
	}
	if err := json.Unmarshal(raw, &cat); err != nil {
		return nil, err
	}
	scope := &smeScope{teams: map[string]string{}, users: map[string]struct{}{}}
	me := strings.ToLower(strings.TrimSpace(userID))
	for _, t := range cat.Teams {
		if !strings.EqualFold(t.Family, smeFamily) {
			continue
		}
		mine := false
		for _, m := range t.Members {
			if strings.ToLower(strings.TrimSpace(m.UserID)) == me && (m.IsActive == nil || *m.IsActive) {
				mine = true
				break
			}
		}
		if !mine {
			continue
		}
		scope.teams[strings.ToLower(strings.TrimSpace(t.Key))] = t.Key
		for _, m := range t.Members {
			scope.users[strings.ToLower(strings.TrimSpace(m.UserID))] = struct{}{}
		}
	}
	return scope, nil
}

// readScopedScheduleBody is readScheduleBody plus the narrowing: for a caller
// limited to their SME teams the body is rewritten by narrow (or refused 403
// when it names something outside them) before it is forwarded.
func (h *ScheduleHandler) readScopedScheduleBody(
	w http.ResponseWriter, r *http.Request, narrow func(body []byte, scope *smeScope) ([]byte, error),
) (body []byte, userID string, ok bool) {
	body, userID, ok = readScheduleBody(w, r)
	if !ok {
		return nil, "", false
	}
	user := middleware.UserInfoFromContext(r.Context())
	scope, restricted, ok := h.smeScopeFor(w, r, user)
	if !ok {
		return nil, "", false
	}
	if !restricted {
		return body, userID, true
	}
	narrowed, err := narrow(body, scope)
	if err != nil {
		if errors.Is(err, errSmeOutOfScope) {
			writeError(w, http.StatusForbidden, ErrMsgForbidden)
		} else {
			writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		}
		return nil, "", false
	}
	return narrowed, userID, true
}

// dropKeys removes every spelling of the given keys: entity-service's decoder
// matches a key without regard to case, so a check on one exact spelling could
// be walked around.
func dropKeys(m map[string]json.RawMessage, keys ...string) {
	for k := range m {
		for _, drop := range keys {
			if strings.EqualFold(k, drop) {
				delete(m, k)
			}
		}
	}
}

// valuesOf returns the value under every spelling of key.
func valuesOf(m map[string]json.RawMessage, key string) []json.RawMessage {
	var out []json.RawMessage
	for k, v := range m {
		if strings.EqualFold(k, key) {
			out = append(out, v)
		}
	}
	return out
}

// decodeObjectBody decodes a request body that must be a JSON object. A body
// of null decodes to a nil map without error, and writing a key to it panics,
// so it is refused here with the other non-objects.
func decodeObjectBody(body []byte) (map[string]json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("request body is not a JSON object")
	}
	return m, nil
}

// narrowAssignmentsSearchBody limits an assignments search to the scope: the
// family is SME and teamKeys the caller's teams, or the requested ones when
// all of them are the caller's own. Naming any other team is out of scope.
func narrowAssignmentsSearchBody(body []byte, scope *smeScope) ([]byte, error) {
	return narrowTeamSearchBody(body, scope, true)
}

// narrowAbsencesSearchBody is the same for an absences search, which takes no
// family (entity-service refuses a request carrying one), so only teamKeys is
// set. Every team in the scope is SME already.
func narrowAbsencesSearchBody(body []byte, scope *smeScope) ([]byte, error) {
	return narrowTeamSearchBody(body, scope, false)
}

func narrowTeamSearchBody(body []byte, scope *smeScope, withFamily bool) ([]byte, error) {
	if len(scope.teams) == 0 {
		return nil, errSmeOutOfScope
	}
	m, err := decodeObjectBody(body)
	if err != nil {
		return nil, err
	}

	teams := scope.teamKeys()
	var requested []string
	for _, v := range valuesOf(m, "teamKeys") {
		var keys []string
		if err := json.Unmarshal(v, &keys); err != nil {
			return nil, err
		}
		requested = append(requested, keys...)
	}
	if len(requested) > 0 {
		for _, k := range requested {
			if !scope.hasTeam(k) {
				return nil, errSmeOutOfScope
			}
		}
		teams = requested
	}

	dropKeys(m, "teamKeys", "family")
	teamsJSON, err := json.Marshal(teams)
	if err != nil {
		return nil, err
	}
	m["teamKeys"] = teamsJSON
	if withFamily {
		familyJSON, _ := json.Marshal(smeFamily)
		m["family"] = familyJSON
	}
	return json.Marshal(m)
}

// narrowUserIDsBody refuses a search that names a person outside the scope.
// The body is forwarded as it came: it only ever carries the ids it was
// refused or allowed for.
func narrowUserIDsBody(body []byte, scope *smeScope) ([]byte, error) {
	m, err := decodeObjectBody(body)
	if err != nil {
		return nil, err
	}
	for _, v := range valuesOf(m, "userIds") {
		var ids []string
		if err := json.Unmarshal(v, &ids); err != nil {
			return nil, err
		}
		for _, id := range ids {
			if !scope.hasUser(id) {
				return nil, errSmeOutOfScope
			}
		}
	}
	return body, nil
}

// filterCatalogue keeps the scope's own SME teams (with their members), and
// every SME rota. The rotas of other SME teams stay so the page can list them
// greyed out; a rota is a name and a code and names nobody, and what is read
// under it is still narrowed to the caller's teams. CRE and SRE rotas go. The
// zones, shifts and absence kinds are vocabulary and name nobody.
func filterCatalogue(raw []byte, scope *smeScope) ([]byte, error) {
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}

	var teams []map[string]json.RawMessage
	if v, ok := m["teams"]; ok {
		if err := json.Unmarshal(v, &teams); err != nil {
			return nil, err
		}
	}
	keptTeams := make([]map[string]json.RawMessage, 0, len(teams))
	for _, t := range teams {
		var key string
		_ = json.Unmarshal(t["key"], &key)
		if !scope.hasTeam(key) {
			continue
		}
		keptTeams = append(keptTeams, t)
	}
	teamsJSON, err := json.Marshal(keptTeams)
	if err != nil {
		return nil, err
	}
	m["teams"] = teamsJSON

	if v, ok := m["rotas"]; ok {
		var all []map[string]json.RawMessage
		if err := json.Unmarshal(v, &all); err != nil {
			return nil, err
		}
		keptRotas := make([]map[string]json.RawMessage, 0, len(all))
		for _, ro := range all {
			var family string
			_ = json.Unmarshal(ro["family"], &family)
			if strings.EqualFold(family, smeFamily) {
				keptRotas = append(keptRotas, ro)
			}
		}
		rotasJSON, err := json.Marshal(keptRotas)
		if err != nil {
			return nil, err
		}
		m["rotas"] = rotasJSON
	}
	return json.Marshal(m)
}

// filterEditMarkers keeps the markers of people in the scope, and recounts.
func filterEditMarkers(raw []byte, scope *smeScope) ([]byte, error) {
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	var markers []map[string]json.RawMessage
	if v, ok := m["markers"]; ok {
		if err := json.Unmarshal(v, &markers); err != nil {
			return nil, err
		}
	}
	kept := make([]map[string]json.RawMessage, 0, len(markers))
	for _, mk := range markers {
		var id string
		_ = json.Unmarshal(mk["userId"], &id)
		if scope.hasUser(id) {
			kept = append(kept, mk)
		}
	}
	keptJSON, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	countJSON, _ := json.Marshal(len(kept))
	m["markers"] = keptJSON
	m["count"] = countJSON
	return json.Marshal(m)
}
