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

package dashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sharedSectionsFile writes a shared-section file into dir and returns its
// path, mirroring writeDefinition for the DASHBOARD_SECTIONS_FILE half.
func sharedSectionsFile(t *testing.T, dir, body string) string {
	t.Helper()
	return writeDefinition(t, dir, "_sections.json", body)
}

// oneCaseSection is a minimal shared section: two widgets, one of them a
// non-case resource, so extraFilters' case-only scoping is observable.
const oneCaseSection = `{
  "my-work": {
    "displayName": "My Work",
    "widgets": [
      {"id": "my_cases", "displayName": "My Cases", "resourceType": "case", "shape": "list", "gridWidth": 12,
       "query": {"filters": [{"field": "assignedUserId", "op": "in", "values": ["__current_user__"]}]}},
      {"id": "my_call_requests", "displayName": "My Call Requests", "resourceType": "call_request", "shape": "list", "gridWidth": 12,
       "query": {"assignedUserIds": ["__current_user__"]}}
    ]
  }
}`

// TestLoadSharedSections_EmptyPathIsLegal — a deployment with no shared
// sections is the normal case and must still boot.
func TestLoadSharedSections_EmptyPathIsLegal(t *testing.T) {
	got, err := LoadSharedSections("")
	if err != nil {
		t.Fatalf("LoadSharedSections(\"\") returned error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("LoadSharedSections(\"\") = %v, want empty", got)
	}
}

// TestLoadSharedSections_RejectsEmptySection — a section with no widgets, or
// no heading, expands to a hole in the page rather than an error.
func TestLoadSharedSections_RejectsEmptySection(t *testing.T) {
	for name, body := range map[string]string{
		"no widgets":     `{"my-work": {"displayName": "My Work", "widgets": []}}`,
		"no displayName": `{"my-work": {"widgets": [{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := sharedSectionsFile(t, dir, body)
			if _, err := LoadSharedSections(path); err == nil {
				t.Fatalf("LoadSharedSections returned no error for a section with %s", name)
			}
		})
	}
}

// TestLoadSharedSections_UnreadableFileIsFatal — a configured-but-missing
// file must not degrade to "no sections", which would take every including
// dashboard's section down with it.
func TestLoadSharedSections_UnreadableFileIsFatal(t *testing.T) {
	if _, err := LoadSharedSections(filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Fatal("LoadSharedSections returned no error for a missing file")
	}
}

// TestLoadSharedSectionsRejectsUnreferenceableKeys covers the two ways a
// sections file can look configured while being unusable: a null document, and
// a key that no include could ever match.
func TestLoadSharedSectionsRejectsUnreferenceableKeys(t *testing.T) {
	write := func(t *testing.T, body string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "_sections.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("writing sections file: %v", err)
		}
		return path
	}

	const oneGoodSection = `{"my-work":{"displayName":"My Work","widgets":[` +
		`{"id":"w","displayName":"W","resourceType":"case","shape":"count","gridWidth":3,` +
		`"query":{"filters":[{"field":"state","op":"in","values":["open"]}]}}]}}`

	t.Run("a null document is rejected, not treated as no sections", func(t *testing.T) {
		// The path WAS configured, so null is a malformed file. Treating it as
		// "none configured" defers the failure to every includeSections
		// reference, each blaming the dashboard instead of this file.
		_, err := LoadSharedSections(write(t, `null`))
		if err == nil {
			t.Fatal("expected an error for a null sections document")
		}
		if !strings.Contains(err.Error(), "null") {
			t.Errorf("error should name the problem: %v", err)
		}
	})

	t.Run("an empty object stays legal", func(t *testing.T) {
		got, err := LoadSharedSections(write(t, `{}`))
		if err != nil {
			t.Fatalf("an empty object is 'none configured', not an error: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("got %d sections, want 0", len(got))
		}
	})

	t.Run("a whitespace-padded key is rejected", func(t *testing.T) {
		// expandIncludedSections trims the include before lookup, so this key
		// is unreachable by any reference.
		_, err := LoadSharedSections(write(t, `{" my-work":{"displayName":"X","widgets":[]}}`))
		if err == nil {
			t.Fatal("expected an error for a whitespace-padded section key")
		}
		if !strings.Contains(err.Error(), "whitespace") {
			t.Errorf("error should name the problem: %v", err)
		}
	})

	t.Run("an empty key is rejected", func(t *testing.T) {
		_, err := LoadSharedSections(write(t, `{"":{"displayName":"X","widgets":[]}}`))
		if err == nil {
			t.Fatal("expected an error for an empty section key")
		}
	})

	t.Run("a canonical key still loads", func(t *testing.T) {
		got, err := LoadSharedSections(write(t, oneGoodSection))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d sections, want 1", len(got))
		}
	})
}

// TestValidateSharedSectionsRejectsUnreferencedBreakage proves a broken section
// fails the load.
func TestValidateSharedSectionsRejectsUnreferencedBreakage(t *testing.T) {
	dir := t.TempDir()
	presetsPath := filepath.Join(dir, "_presets.json")
	sectionsPath := filepath.Join(dir, "_sections.json")
	writeFile := func(t *testing.T, path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("writing %s: %v", path, err)
		}
	}
	writeFile(t, presetsPath, `{"activeCaseStates":{"field":"state","op":"in","values":["open"]}}`)
	section := func(widget string) string {
		return `{"orphan":{"displayName":"Orphan","widgets":[` + widget + `]}}`
	}

	t.Run("a preset the shared file does not define is not fatal", func(t *testing.T) {
		writeFile(t, sectionsPath, section(
			`{"id":"w1","displayName":"W1","resourceType":"case","shape":"count","gridWidth":3,`+
				`"query":{"filters":[{"preset":"noSuchPreset"}]}}`))
		if _, _, err := LoadCatalogues(presetsPath, sectionsPath); err != nil {
			t.Fatalf("a section may rely on a dashboard's own preset: %v", err)
		}
	})

	t.Run("a structurally invalid widget in an section is fatal", func(t *testing.T) {
		// gridWidth 99 is out of the 1-12 column range.
		writeFile(t, sectionsPath, section(
			`{"id":"w1","displayName":"W1","resourceType":"case","shape":"count","gridWidth":99,`+
				`"query":{"filters":[{"field":"state","op":"in","values":["open"]}]}}`))
		_, _, err := LoadCatalogues(presetsPath, sectionsPath)
		if err == nil {
			t.Fatal("expected the load to fail on the unreferenced section's bad widget")
		}
		if !strings.Contains(err.Error(), "orphan") {
			t.Errorf("error should name the offending section: %v", err)
		}
	})

	t.Run("a duplicate widget id within one section is fatal", func(t *testing.T) {
		writeFile(t, sectionsPath, section(
			`{"id":"dup","displayName":"A","resourceType":"case","shape":"count","gridWidth":3,`+
				`"query":{"filters":[{"field":"state","op":"in","values":["open"]}]}},`+
				`{"id":"dup","displayName":"B","resourceType":"case","shape":"count","gridWidth":3,`+
				`"query":{"filters":[{"field":"state","op":"in","values":["open"]}]}}`))
		if _, _, err := LoadCatalogues(presetsPath, sectionsPath); err == nil {
			t.Fatal("expected the load to fail on duplicate widget ids inside a section")
		}
	})

	t.Run("a valid section loads, and keeps its preset reference authored", func(t *testing.T) {
		writeFile(t, sectionsPath, section(
			`{"id":"w1","displayName":"W1","resourceType":"case","shape":"count","gridWidth":3,`+
				`"query":{"filters":[{"preset":"activeCaseStates"}]}}`))
		_, sections, err := LoadCatalogues(presetsPath, sectionsPath)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// The validation probe must not have mutated the catalogue: the
		// builder edits the authored form, so the reference has to survive.
		got := sections["orphan"]
		filters, ok := got.Widgets[0].Query["filters"].([]any)
		if !ok || len(filters) != 1 {
			t.Fatalf("query.filters missing: %#v", got.Widgets[0].Query)
		}
		entry, ok := filters[0].(map[string]any)
		if !ok || entry["preset"] != "activeCaseStates" {
			t.Errorf("validation expanded the catalogue's preset reference: %#v", filters[0])
		}
	})
}

// The committed sample is what .env.example points an operator at.
func TestLoadCatalogues_ShippedSampleIsValid(t *testing.T) {
	_, sections, err := LoadCatalogues("", "../../dashboards.example/_sections.json")
	if err != nil || len(sections) == 0 {
		t.Fatalf("LoadCatalogues = %d sections, %v", len(sections), err)
	}
}

func TestValidateSharedSections_ChecksAWidgetThatNamesAnUndefinedPreset(t *testing.T) {
	sections := map[string]SharedSection{"mine": {DisplayName: "Mine", Widgets: []WidgetTemplate{{
		ID: "w", DisplayName: "W", ResourceType: "case", Shape: "count", GridWidth: 99,
		Query: map[string]any{"filters": []any{map[string]any{"preset": "dashboardLocal"}}},
	}}}}
	if err := validateSharedSections(sections, nil, "sections.json"); err == nil {
		t.Fatal("expected the invalid grid width to be rejected")
	}
}
