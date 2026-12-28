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
	"log/slog"
	"strings"
)

// renameKeyCanonical gives m's entry for name -- however the caller spelled it --
// the exact spelling name, reporting whether anything moved. The entity service
// decodes JSON keys case-insensitively, so a lookup here by exact key would miss
// a spelling it still honours. Two spellings of one key have no single meaning,
// so they are an error rather than a guess.
func renameKeyCanonical(m map[string]json.RawMessage, name string) (bool, error) {
	var found []string
	for key := range m {
		if strings.EqualFold(key, name) {
			found = append(found, key)
		}
	}
	switch {
	case len(found) == 0:
		return false, nil
	case len(found) > 1:
		return false, errors.New(ErrMsgBadRequest)
	case found[0] == name:
		return false, nil
	}
	m[name] = m[found[0]]
	delete(m, found[0])
	return true, nil
}

// canonicalizeUserSearchKeys runs first on a POST /users/search body, so every
// later step can look keys up exactly: `filters` and `filters.searchQuery` are
// renamed to their canonical spelling (a body that spells either twice is
// refused), and any caller-sent `filters.searchQueryEmails`, in any spelling, is
// dropped -- that key is set only by withAsgardeoIDMatch, from a SCIM result, so
// a caller cannot widen the match with emails of its own. A body that needs none
// of this is returned byte-for-byte.
func canonicalizeUserSearchKeys(body []byte) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return body, nil
	}
	changed, err := renameKeyCanonical(envelope, "filters")
	if err != nil {
		return nil, err
	}
	var filters map[string]json.RawMessage
	if err := json.Unmarshal(envelope["filters"], &filters); err != nil || filters == nil {
		if !changed {
			return body, nil
		}
		return json.Marshal(envelope)
	}

	renamed, err := renameKeyCanonical(filters, "searchQuery")
	if err != nil {
		return nil, err
	}
	changed = changed || renamed
	for key := range filters {
		if strings.EqualFold(key, "searchQueryEmails") {
			delete(filters, key)
			changed = true
		}
	}
	if !changed {
		return body, nil
	}
	return reencodeSearchFilters(envelope, filters, body), nil
}

// withAsgardeoIDMatch lets POST /users/search find a user by pasting their
// Asgardeo ID. The entity service stores no Asgardeo ID (it matches a
// UUID-shaped query against its own user id), so when the free-text query is
// UUID-shaped this asks SCIM whose Asgardeo ID it is and, if someone's,
// forwards that email as filters.searchQueryEmails; the entity service ORs it
// with the username/email/id match. A UUID query is forwarded trimmed, since the
// entity service's UUID check is anchored and would skip a padded one.
//
// Expects a body that went through canonicalizeUserSearchKeys.
//
// Best-effort: a query that is not a UUID, an unknown ID, or a SCIM failure
// forwards the body as it was (the trimmed query aside), so the search degrades
// to the database-only match instead of failing.
func (h *UsersHandler) withAsgardeoIDMatch(ctx context.Context, body []byte, callerID string) []byte {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return body
	}
	var filters map[string]json.RawMessage
	if err := json.Unmarshal(envelope["filters"], &filters); err != nil {
		return body
	}

	var raw string
	_ = json.Unmarshal(filters["searchQuery"], &raw)
	query := strings.TrimSpace(raw)
	if !uuidRe.MatchString(query) {
		return body
	}
	if query != raw {
		trimmed, err := json.Marshal(query)
		if err != nil {
			return body
		}
		filters["searchQuery"] = trimmed
	}
	// What to send when no email is added: the body, with the query trimmed.
	passthrough := func() []byte {
		if query == raw {
			return body
		}
		return reencodeSearchFilters(envelope, filters, body)
	}

	email, err := h.scim.LookupEmailByID(ctx, query)
	if err != nil {
		slog.WarnContext(ctx, "scim LookupEmailByID failed; searching the database only",
			"userID", callerID, "cause", scimFailureCause(err))
		return passthrough()
	}
	if email == "" {
		return passthrough()
	}

	emails, err := json.Marshal([]string{email})
	if err != nil {
		return passthrough()
	}
	filters["searchQueryEmails"] = emails
	return reencodeSearchFilters(envelope, filters, body)
}

// reencodeSearchFilters puts filters back into the request envelope, returning
// orig when it cannot be encoded.
func reencodeSearchFilters(envelope, filters map[string]json.RawMessage, orig []byte) []byte {
	rewrittenFilters, err := json.Marshal(filters)
	if err != nil {
		return orig
	}
	envelope["filters"] = rewrittenFilters
	out, err := json.Marshal(envelope)
	if err != nil {
		return orig
	}
	return out
}
