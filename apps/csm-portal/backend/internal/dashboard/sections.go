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
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
)

// A shared section is a named, reusable group of widgets. The catalogue is
// read for the dashboard builder to list; a stored system dashboard carries
// its widgets already expanded, so nothing is expanded here.

// SharedSection is one entry of the shared-section file
// (DASHBOARD_SECTIONS_FILE, conventionally "_sections.json" alongside
// DASHBOARD_PRESETS_FILE -- see LoadSharedSections).
type SharedSection struct {
	// DisplayName is the section heading.
	DisplayName string `json:"displayName"`
	// Widgets are the section's widget templates, in render order, authored
	// exactly as they would be inline in a dashboard's own "widgets" array.
	Widgets []WidgetTemplate `json:"widgets"`
}

// LoadCatalogues reads the shared preset and section files; "" for either
// means none is configured. A file that cannot be read or parsed, or a
// section that could not be served, is an error.
func LoadCatalogues(presetsFile, sectionsFile string) (map[string]map[string]any, map[string]SharedSection, error) {
	presets, err := LoadSharedPresets(presetsFile)
	if err != nil {
		return nil, nil, err
	}
	sections, err := LoadSharedSections(sectionsFile)
	if err != nil {
		return nil, nil, err
	}
	if err := validateSharedSections(sections, presets, sectionsFile); err != nil {
		return nil, nil, err
	}
	return presets, sections, nil
}

// LoadSharedSections reads path (DASHBOARD_SECTIONS_FILE -- see
// cmd/server/main.go) as a JSON object mapping sectionKey -> SharedSection.
// An empty path is legal and yields an empty, nil-error map: a deployment
// with no shared sections is the normal case.
//
// A path that is set but unreadable, unparseable, or that defines a section
// with no widgets or no displayName, is fatal and names the file: a section
// with nothing in it is a mistake that should not pass silently.
func LoadSharedSections(path string) (map[string]SharedSection, error) {
	if strings.TrimSpace(path) == "" {
		return map[string]SharedSection{}, nil
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- path is deployment configuration, not user input
	if err != nil {
		return nil, fmt.Errorf("dashboard sections: read %q: %w", path, err)
	}
	var sections map[string]SharedSection
	if err := json.Unmarshal(raw, &sections); err != nil {
		return nil, fmt.Errorf("dashboard sections: parse %q: %w", path, err)
	}
	// A document of literal `null` parses fine and leaves the map nil, which
	// would then behave as "no sections configured" -- but the path WAS set, so
	// this is a malformed file, not an absent one. An empty object is a
	// different thing and stays legal: that really is "none configured".
	if sections == nil {
		return nil, fmt.Errorf("dashboard sections: %s: document is null; use {} for no sections, or remove DASHBOARD_SECTIONS_FILE", path)
	}
	for key, s := range sections {
		// A key is how a section is referenced, so stray whitespace makes it
		// unreferenceable. Rejected here rather than normalized: silently trimming would make
		// two keys that differ only in whitespace collide, and quietly picking
		// a winner between them is worse than refusing the file.
		if key != strings.TrimSpace(key) {
			return nil, fmt.Errorf("dashboard sections: %s: section key %q has leading or trailing whitespace; this key could never be referenced", path, key)
		}
		if key == "" {
			return nil, fmt.Errorf("dashboard sections: %s: has an empty section key; the key is how the section is referenced", path)
		}
		if strings.TrimSpace(s.DisplayName) == "" {
			return nil, fmt.Errorf("dashboard sections: %s: section %q has an empty \"displayName\"; it is the heading every widget in the section is grouped under", path, key)
		}
		if len(s.Widgets) == 0 {
			return nil, fmt.Errorf("dashboard sections: %s: section %q has no widgets", path, key)
		}
	}
	return sections, nil
}

// validateSharedSections proves every section in the catalogue is usable
// before anything can read it.
//
// Validation runs against a THROWAWAY deep copy put through the real pipeline
// (resolveDashboardFilterPresets then validateWidgets) rather than a second set
// of checks written out by hand here, so a section passes exactly the checks
// its widgets face in a dashboard. The copy is discarded, so the catalogue
// keeps its authored form — unexpanded {"preset": ...} references and all —
// which is what the builder edits.
//
// A preset name the shared file does not define is only warned about: a
// section may rely on a preset a dashboard defines for itself, and stored
// dashboards are not read here, so there is no telling it from a typo. The
// rest of the section is still checked, without those entries.
//
// Sections are visited in sorted order so a file with more than one broken
// section always reports the same one first.
func validateSharedSections(sections map[string]SharedSection, presets map[string]map[string]any, path string) error {
	names := make([]string, 0, len(sections))
	for name := range sections {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		section := sections[name]
		probe := Dashboard{ID: name, Widgets: make([]WidgetTemplate, 0, len(section.Widgets))}
		for _, w := range section.Widgets {
			probe.Widgets = append(probe.Widgets, copyWidget(w))
		}
		for _, w := range probe.Widgets {
			dropUndefinedPresets(w.Query, presets, path, name)
			for _, slice := range w.Slices {
				dropUndefinedPresets(slice.Query, presets, path, name)
			}
		}
		if err := resolveDashboardFilterPresets(&probe, presets, path); err != nil {
			return fmt.Errorf("dashboard sections: %s: section %q is invalid: %w", path, name, err)
		}
		if err := validateWidgets(probe, path); err != nil {
			return fmt.Errorf("dashboard sections: %s: section %q is invalid: %w", path, name, err)
		}
	}
	return nil
}

// dropUndefinedPresets removes from query every {"preset": name} entry whose
// name presets does not define, warning about each. It edits query in place.
func dropUndefinedPresets(query map[string]any, presets map[string]map[string]any, path, section string) {
	drop := func(holder map[string]any) {
		filters, ok := holder["filters"].([]any)
		if !ok {
			return
		}
		kept := make([]any, 0, len(filters))
		for _, f := range filters {
			if m, ok := f.(map[string]any); ok && len(m) == 1 {
				if key, ok := m["preset"].(string); ok && strings.TrimSpace(key) != "" {
					if _, defined := presets[key]; !defined {
						slog.Warn("dashboard sections: a section references a preset the shared presets file does not define",
							"path", path, "section", section, "preset", key)
						continue
					}
				}
			}
			kept = append(kept, f)
		}
		holder["filters"] = kept
	}
	drop(query)
	if anyOf, ok := query["anyOf"].([]any); ok {
		for _, branch := range anyOf {
			if m, ok := branch.(map[string]any); ok {
				drop(m)
			}
		}
	}
}

// copyWidget returns a deep copy of w: the WidgetTemplate itself is copied
// by value, and every decoded-JSON structure hanging off it (Query, SortBy,
// each slice's Query) is copied deeply, since those are the maps the rest of
// the load pipeline mutates in place. Columns and Slices are copied as fresh
// slices so an append to one dashboard's copy cannot reach another's.
func copyWidget(w WidgetTemplate) WidgetTemplate {
	out := w
	out.Query = deepCopyMap(w.Query)
	out.SortBy = deepCopyMap(w.SortBy)
	if w.Columns != nil {
		out.Columns = append([]Column(nil), w.Columns...)
	}
	if w.GroupBy != nil {
		g := *w.GroupBy
		out.GroupBy = &g
	}
	if w.Slices != nil {
		out.Slices = make([]PieSlice, len(w.Slices))
		for i, s := range w.Slices {
			cs := s
			cs.Query = deepCopyMap(s.Query)
			out.Slices[i] = cs
		}
	}
	return out
}

// deepCopyMap and deepCopyValue copy a decoded-JSON value: maps and slices
// are rebuilt, everything else (string, float64, bool, nil) is immutable and
// shared. nil in, nil out -- an absent Query stays absent rather than
// becoming an empty object that later steps would have to distinguish.
func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return deepCopyMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = deepCopyValue(e)
		}
		return out
	default:
		return v
	}
}
