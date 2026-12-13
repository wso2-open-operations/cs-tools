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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const searchAsgardeoID = "70aa5b28-c8ca-4fc7-9da4-6a9ebfaad99e"

// searchWithLookup runs POST /users/search with a SCIM lookup stub and returns
// the body the entity service received and the IDs SCIM was asked about.
func searchWithLookup(t *testing.T, body string, lookup func(string) (string, error)) (string, []string) {
	t.Helper()
	var captured string
	var asked []string
	h := NewUsersHandler(&mockSCIMClient{
		lookupEmailByIDFn: func(_ context.Context, id string) (string, error) {
			asked = append(asked, id)
			return lookup(id)
		},
	}, &mockEntityUserClient{
		searchUsersFn: func(_ context.Context, b []byte) ([]byte, error) {
			captured = string(b)
			return []byte(`{"users":[],"total":0,"limit":10,"offset":0}`), nil
		},
	}, testDirectory(t), nil)
	w := httptest.NewRecorder()
	h.SearchUsers(w, withUser(httptest.NewRequest(http.MethodPost, "/users/search", strings.NewReader(body))))
	assertStatus(t, w, http.StatusOK)
	return captured, asked
}

func TestSearchUsers_AsgardeoIDQueryForwardsTheUsersEmail(t *testing.T) {
	captured, asked := searchWithLookup(t,
		`{"filters":{"searchQuery":" `+searchAsgardeoID+` ","active":true},"pagination":{"limit":5}}`,
		func(string) (string, error) { return "jane@example.com", nil })

	if len(asked) != 1 || asked[0] != searchAsgardeoID {
		t.Fatalf("SCIM asked about %v, want the trimmed query once", asked)
	}
	var got struct {
		Filters struct {
			SearchQuery       string   `json:"searchQuery"`
			SearchQueryEmails []string `json:"searchQueryEmails"`
			Active            bool     `json:"active"`
		} `json:"filters"`
		Pagination struct {
			Limit int `json:"limit"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal([]byte(captured), &got); err != nil {
		t.Fatalf("forwarded body is not JSON: %v (%s)", err, captured)
	}
	if len(got.Filters.SearchQueryEmails) != 1 || got.Filters.SearchQueryEmails[0] != "jane@example.com" {
		t.Errorf("searchQueryEmails = %v, want the SCIM user's email", got.Filters.SearchQueryEmails)
	}
	if !strings.Contains(got.Filters.SearchQuery, searchAsgardeoID) || !got.Filters.Active || got.Pagination.Limit != 5 {
		t.Errorf("the rest of the body must survive the rewrite, got %s", captured)
	}
}

func TestSearchUsers_NonUUIDQueryNeverCallsSCIM(t *testing.T) {
	body := `{"filters":{"searchQuery":"jane"}}`
	captured, asked := searchWithLookup(t, body, func(string) (string, error) { return "x@example.com", nil })
	if len(asked) != 0 {
		t.Errorf("SCIM was asked about %v for a plain-text query", asked)
	}
	if captured != body {
		t.Errorf("forwarded body = %s, want it unchanged", captured)
	}
}

// Neither an unknown ID nor a SCIM outage may fail the search or alter the
// body: the database id match still works without SCIM.
func TestSearchUsers_AsgardeoLookupMissOrFailureForwardsTheBodyUnchanged(t *testing.T) {
	body := `{"filters":{"searchQuery":"` + searchAsgardeoID + `"}}`
	for name, lookup := range map[string]func(string) (string, error){
		"unknown id": func(string) (string, error) { return "", nil },
		"scim error": func(string) (string, error) { return "", errors.New("scim down") },
	} {
		t.Run(name, func(t *testing.T) {
			captured, _ := searchWithLookup(t, body, lookup)
			if captured != body {
				t.Errorf("forwarded body = %s, want it unchanged", captured)
			}
		})
	}
}

// searchQueryEmails belongs to this layer: a caller-sent one, in any case, must
// never reach the entity service, whether or not the query is an Asgardeo ID.
func TestSearchUsers_CallerSentSearchQueryEmailsAreDropped(t *testing.T) {
	for name, query := range map[string]string{"plain text": "jane", "asgardeo id": searchAsgardeoID} {
		t.Run(name, func(t *testing.T) {
			captured, _ := searchWithLookup(t,
				`{"filters":{"searchQuery":"`+query+`","searchqueryemails":["other@example.com"],"SearchQueryEmails":["x@example.com"]}}`,
				func(string) (string, error) { return "", nil })
			if strings.Contains(strings.ToLower(captured), "searchqueryemails") || strings.Contains(captured, "example.com") {
				t.Errorf("forwarded body = %s, want the caller's emails gone", captured)
			}
		})
	}
}

func TestSearchUsers_ResolvedEmailReplacesCallerSentOnes(t *testing.T) {
	captured, _ := searchWithLookup(t,
		`{"filters":{"searchQuery":"`+searchAsgardeoID+`","searchQueryEmails":["other@example.com"]}}`,
		func(string) (string, error) { return "jane@example.com", nil })
	if strings.Contains(captured, "other@example.com") || !strings.Contains(captured, `"searchQueryEmails":["jane@example.com"]`) {
		t.Errorf("forwarded body = %s, want only the SCIM user's email", captured)
	}
}

// The entity service decodes keys case-insensitively, so a differently-cased
// `filters` must not slip a caller's emails past the drop.
func TestSearchUsers_CallerEmailsAreDroppedFromAnyFiltersSpelling(t *testing.T) {
	captured, _ := searchWithLookup(t,
		`{"Filters":{"searchQuery":"jane","SEARCHQUERYEMAILS":["other@example.com"]}}`,
		func(string) (string, error) { return "", nil })
	if strings.Contains(captured, "example.com") {
		t.Errorf("forwarded body = %s, want the caller's emails gone", captured)
	}
	var got struct {
		Filters struct {
			SearchQuery string `json:"searchQuery"`
		} `json:"filters"`
	}
	if err := json.Unmarshal([]byte(captured), &got); err != nil || got.Filters.SearchQuery != "jane" {
		t.Errorf("forwarded body = %s, want the rest of the filters kept under the canonical key", captured)
	}
}

func TestSearchUsers_TwoSpellingsOfFiltersAreRefused(t *testing.T) {
	h := NewUsersHandler(&mockSCIMClient{}, &mockEntityUserClient{}, testDirectory(t), nil)
	w := httptest.NewRecorder()
	h.SearchUsers(w, withUser(httptest.NewRequest(http.MethodPost, "/users/search",
		strings.NewReader(`{"filters":{"searchQuery":"a"},"Filters":{"searchQueryEmails":["x@example.com"]}}`))))
	assertStatus(t, w, http.StatusBadRequest)
}

func TestSearchUsers_DifferentlyCasedSearchQueryStillResolvesAnAsgardeoID(t *testing.T) {
	captured, asked := searchWithLookup(t,
		`{"filters":{"SearchQuery":"`+searchAsgardeoID+`"}}`,
		func(string) (string, error) { return "jane@example.com", nil })
	if len(asked) != 1 || !strings.Contains(captured, `"searchQueryEmails":["jane@example.com"]`) {
		t.Errorf("asked %v, forwarded %s; want the lookup made and the email forwarded", asked, captured)
	}
}

// The entity service's UUID check is anchored, so a padded query must go
// forward trimmed on every path or the database id match is skipped.
func TestSearchUsers_PaddedUUIDQueryIsForwardedTrimmed(t *testing.T) {
	for name, lookup := range map[string]func(string) (string, error){
		"scim hit":   func(string) (string, error) { return "jane@example.com", nil },
		"scim miss":  func(string) (string, error) { return "", nil },
		"scim error": func(string) (string, error) { return "", errors.New("scim down") },
	} {
		t.Run(name, func(t *testing.T) {
			captured, _ := searchWithLookup(t, `{"filters":{"searchQuery":"  `+searchAsgardeoID+` "}}`, lookup)
			if !strings.Contains(captured, `"searchQuery":"`+searchAsgardeoID+`"`) {
				t.Errorf("forwarded body = %s, want the trimmed query", captured)
			}
		})
	}
}
