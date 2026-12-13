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
	"log/slog"
	"strings"
)

// withAsgardeoIDMatch lets POST /users/search find a user by pasting their
// Asgardeo ID. The entity service stores no Asgardeo ID (it matches a
// UUID-shaped query against its own user id), so when the free-text query is
// UUID-shaped this asks SCIM whose Asgardeo ID it is and, if someone's,
// forwards that email as filters.searchQueryEmails; the entity service ORs it
// with the username/email/id match.
//
// The key is owned by this layer: any caller-sent spelling of it is dropped
// first (case-insensitively, since the entity service's decoder is), so a caller
// cannot widen the match with emails of its own.
//
// Best-effort: a query that is not a UUID, an unknown ID, or a SCIM failure
// returns the body untouched, so the search degrades to the database-only
// match instead of failing.
func (h *UsersHandler) withAsgardeoIDMatch(ctx context.Context, body []byte, callerID string) []byte {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return body
	}
	var filters map[string]json.RawMessage
	if err := json.Unmarshal(envelope["filters"], &filters); err != nil {
		return body
	}
	dropped := false
	for key := range filters {
		if strings.EqualFold(key, "searchQueryEmails") {
			delete(filters, key)
			dropped = true
		}
	}

	// What to send when no email is added: the caller's body, minus any emails
	// of theirs that were dropped.
	passthrough := func() []byte {
		if !dropped {
			return body
		}
		return reencodeSearchFilters(envelope, filters, body)
	}

	var query string
	_ = json.Unmarshal(filters["searchQuery"], &query)
	query = strings.TrimSpace(query)
	if !uuidRe.MatchString(query) {
		return passthrough()
	}

	email, err := h.scim.LookupEmailByID(ctx, query)
	if err != nil {
		slog.WarnContext(ctx, "scim LookupEmailByID failed; searching the database only", "userID", callerID, "err", err)
		return passthrough()
	}
	if email == "" {
		return passthrough()
	}

	emails, err := json.Marshal([]string{email})
	if err != nil {
		return body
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
