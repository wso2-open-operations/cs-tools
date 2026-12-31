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

package sweep

// Every field the sweep reads must be one entity-service sends
// (../testdata/contract/responses.json, the captured output of its real
// handlers): a renamed field would otherwise just decode as empty.

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestWireResponseFields(t *testing.T) {
	b, err := os.ReadFile("../testdata/contract/responses.json")
	if err != nil {
		t.Fatal(err)
	}
	var responses map[string]map[string]any
	if err := json.Unmarshal(b, &responses); err != nil {
		t.Fatal(err)
	}
	// objects returns the objects at path (dot separated; a list is walked
	// into) of every response whose key starts with prefix.
	objects := func(prefix, path string) []map[string]any {
		var out []map[string]any
		var walk func(v any, path []string)
		walk = func(v any, path []string) {
			switch x := v.(type) {
			case []any:
				for _, e := range x {
					walk(e, path)
				}
			case map[string]any:
				if len(path) == 0 {
					out = append(out, x)
					return
				}
				walk(x[path[0]], path[1:])
			}
		}
		for _, key := range slices.Sorted(maps.Keys(responses)) {
			if strings.HasPrefix(key, prefix) {
				var parts []string
				if path != "" {
					parts = strings.Split(path, ".")
				}
				walk(responses[key], parts)
			}
		}
		return out
	}
	for _, tc := range []struct {
		prefix, path string
		into         any
	}{
		{"POST /projects/search", "", searchProjectsResponse{}},
		{"POST /projects/search", "projects", project{}},
		{"POST /projects/search", "projects.account", projectAccountRef{}},
		{"GET /projects/", "", project{}},
		{"GET /projects/", "account", projectAccountRef{}},
		{"GET /accounts/", "", accountDTO{}},
		{"GET /accounts/", "accountManager", personRefDTO{}},
		{"GET /accounts/", "technicalOwner", personRefDTO{}},
		{"GET /accounts/", "renewalAccountManager", personRefDTO{}},
		{"POST /projects/00000000-0000-4000-8000-000000000004/contacts", "", projectContactSearchResponse{}},
		{"POST /projects/00000000-0000-4000-8000-000000000004/contacts", "contacts", projectContactDTO{}},
		{"POST /accounts/00000000-0000-4000-8000-0000000000a2/contacts", "", accountContactSearchResponse{}},
		{"POST /accounts/00000000-0000-4000-8000-0000000000a2/contacts", "contacts", accountContactDTO{}},
		{"GET /opportunities/", "", opportunityDTO{}},
		{"POST /invoices/search", "", searchInvoicesResponse{}},
		{"POST /invoices/search", "invoices", invoiceDTO{}},
		{"POST /invoices/search", "invoices.opportunity", entityRefDTO{}},
		{"POST /project-opportunity-links/search", "", searchProjectOpportunityLinksResponse{}},
		{"POST /project-opportunity-links/search", "links", projectOpportunityLinkDTO{}},
		{"POST /project-opportunity-links/search", "links.project", entityRefDTO{}},
		{"POST /project-opportunity-links/search", "links.opportunity", entityRefDTO{}},
	} {
		typ := reflect.TypeOf(tc.into)
		found := objects(tc.prefix, tc.path)
		if len(found) == 0 {
			t.Errorf("%s: no captured object at %q for %s", tc.prefix, tc.path, typ.Name())
			continue
		}
		for _, field := range reflect.VisibleFields(typ) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if !field.IsExported() || name == "" {
				continue
			}
			for _, o := range found {
				if _, ok := o[name]; !ok {
					t.Errorf("%s %q: %s reads %q, which entity-service does not send", tc.prefix, tc.path, typ.Name(), name)
					break
				}
			}
		}
	}
}

// entity-service compares this list with its own subscription types.
func TestWireKnownProjectTypes(t *testing.T) {
	b, err := os.ReadFile("../testdata/contract/project_types.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(knownSubscriptionTypes)); !slices.Equal(got, want) {
		t.Errorf("knownSubscriptionTypes = %v, testdata/contract/project_types.json = %v", got, want)
	}
	for _, name := range want {
		if _, err := ParseExcludedProjectTypes(name); err != nil {
			t.Errorf("ACP_EXCLUDED_PROJECT_TYPES=%s: %v", name, err)
		}
	}
}
