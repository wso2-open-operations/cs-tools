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
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/directory"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// entityTeamSearchClient is the subset of internal/entity.CustomerEntityClient
// the team search needs.
type entityTeamSearchClient interface {
	SearchTeams(ctx context.Context, body []byte) ([]byte, error)
}

// ReferenceHandler serves the role catalogue and the team list, both of which
// back the user-directory filters and the dashboard team picker.
//
// The role catalogue is deployment configuration this service resolves once at
// startup (see package directory), so it is a memory read. The team list comes
// from the entity service's `team` table when an entity client is wired (see
// WithEntityClient), with the configured registry supplying each matching
// team's key, family and backing group ids; without one it is the registry alone.
type ReferenceHandler struct {
	dir    *directory.Directory
	entity entityTeamSearchClient
}

// NewReferenceHandler creates a ReferenceHandler backed by the startup-resolved
// directory.
func NewReferenceHandler(dir *directory.Directory) *ReferenceHandler {
	return &ReferenceHandler{dir: dir}
}

// WithEntityClient makes POST /teams/search read the `team` table through the
// entity service instead of serving the configured registry alone.
func (h *ReferenceHandler) WithEntityClient(c entityTeamSearchClient) *ReferenceHandler {
	h.entity = c
	return h
}

// SearchRoles handles POST /roles/search.
func (h *ReferenceHandler) SearchRoles(w http.ResponseWriter, r *http.Request) {
	req, ok := h.decodeSearch(w, r)
	if !ok {
		return
	}
	writeJSONValue(w, http.StatusOK, h.dir.SearchRoles(req))
}

// SearchTeams handles POST /teams/search.
func (h *ReferenceHandler) SearchTeams(w http.ResponseWriter, r *http.Request) {
	req, ok := h.decodeSearch(w, r)
	if !ok {
		return
	}

	// Family exists only in the configured registry, not on the `team` table, so
	// a family-scoped request (the discipline pickers) is answered from it, as
	// is every request when no entity client is wired.
	if h.entity == nil || strings.TrimSpace(req.Filters.Family) != "" {
		writeJSONValue(w, http.StatusOK, h.dir.SearchTeams(req))
		return
	}

	page := directory.ClampPagination(req.Pagination)
	upstreamTeams, total, err := h.searchEntityTeams(r.Context(), strings.TrimSpace(req.Filters.SearchQuery), page)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchTeams failed", "err", err)
		if errors.Is(err, errUnreadableTeams) {
			writeError(w, http.StatusBadGateway, "Failed to search teams.")
			return
		}
		mapUpstreamErrorGeneric(w, err, "Failed to search teams.")
		return
	}

	// A team the registry knows keeps its registry key as id, plus its family and
	// group ids, because every consumer of a team id resolves it by key. One it
	// does not know is listed by its `team` id and name, and, for an account-based
	// team (type cre-abt / sre-abt), its family and group id read off the row.
	teams := make([]directory.TeamResult, 0, len(upstreamTeams))
	for _, t := range upstreamTeams {
		if known, ok := h.dir.TeamResultByGroupName(t.Name); ok {
			teams = append(teams, known)
			continue
		}
		// An account-based type that is no `group` row is a rota-only team: no
		// account filter can use it, so it is left out of the pickers.
		if accountTeamType(t.Type) && t.AccountTeam != nil && !*t.AccountTeam {
			continue
		}
		teams = append(teams, teamResultFromRow(t))
	}
	writeJSONValue(w, http.StatusOK, directory.SearchTeamsResponse{
		Teams: teams, Total: total, Offset: page.Offset, Limit: page.Limit,
	})
}

// entityTeamPageSize is the most teams entity-service returns per request; it
// rejects a larger limit, so a bigger catalogue page is fetched in several calls.
const entityTeamPageSize = 50

var errUnreadableTeams = errors.New("unreadable team search response")

type upstreamTeam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// AccountTeam is nil from an entity service that does not send it yet.
	AccountTeam *bool `json:"accountTeam"`
}

// teamResultFromRow lists a `team` row the registry has no display name for.
// An account-based team's row id is the group id its accounts reference
// (account.cre_team_id / sre_team_id), so the case-search team filters can use
// it directly; without this a team missing from, or renamed against, the
// registry vanished from the Cases CRE/SRE Team dropdowns.
func teamResultFromRow(t upstreamTeam) directory.TeamResult {
	r := directory.TeamResult{ID: t.ID, Name: t.Name}
	if accountTeamType(t.Type) {
		r.Name = displayTeamName(t.Name)
	}
	groupID := strings.ToLower(t.ID)
	switch strings.ToLower(strings.TrimSpace(t.Type)) {
	case string(directory.FamilyCREAbt):
		r.Family, r.CreGroupID = string(directory.FamilyCREAbt), groupID
	case string(directory.FamilySREAbt):
		r.Family, r.SreGroupID = string(directory.FamilySREAbt), groupID
	}
	return r
}

// searchEntityTeams reads page from the entity service's `team` table, one
// request of at most entityTeamPageSize at a time, and returns the teams with
// the upstream total.
func (h *ReferenceHandler) searchEntityTeams(ctx context.Context, query string, page directory.Pagination) ([]upstreamTeam, int, error) {
	var teams []upstreamTeam
	total := 0
	for len(teams) < page.Limit {
		size := min(entityTeamPageSize, page.Limit-len(teams))
		body, err := json.Marshal(map[string]any{
			"filters":    map[string]string{"searchQuery": query},
			"pagination": directory.Pagination{Limit: size, Offset: page.Offset + len(teams)},
		})
		if err != nil {
			return nil, 0, err
		}
		raw, err := h.entity.SearchTeams(ctx, body)
		if err != nil {
			return nil, 0, err
		}
		var upstream struct {
			Teams []upstreamTeam `json:"teams"`
			Total int            `json:"total"`
		}
		if err := json.Unmarshal(raw, &upstream); err != nil {
			return nil, 0, errUnreadableTeams
		}
		teams = append(teams, upstream.Teams...)
		total = upstream.Total
		if len(upstream.Teams) < size {
			break
		}
	}
	return teams, total, nil
}

// decodeSearch carries the shared auth / read-body / decode sequence for both
// catalogue endpoints. It writes the error response itself and reports false
// when the caller should stop.
func (h *ReferenceHandler) decodeSearch(w http.ResponseWriter, r *http.Request) (directory.SearchRequest, bool) {
	var req directory.SearchRequest

	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return req, false
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return req, false
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return req, false
	}

	// Both endpoints accept an absent body, meaning "no filters, default page".
	// Only a non-empty body has to be valid JSON.
	if len(body) == 0 {
		return req, true
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return directory.SearchRequest{}, false
	}
	return req, true
}

// accountTeamType reports whether a `team` row type is an account-based CRE or SRE team.
func accountTeamType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case string(directory.FamilyCREAbt), string(directory.FamilySREAbt):
		return true
	}
	return false
}

// displayTeamName capitalises a team name stored all lower case ("apollo"), as
// the registry spells its display names; any other spelling is kept.
func displayTeamName(name string) string {
	if name == "" || name != strings.ToLower(name) {
		return name
	}
	r, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r)) + name[size:]
}
