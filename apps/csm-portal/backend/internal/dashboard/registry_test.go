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
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeDefinition writes one dashboard definition file into dir and returns
// its path. name is the filename, which means nothing.
func writeDefinition(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

const csDefinition = `{
  "id": "cs-overview",
  "displayName": "CS Overview",
  "type": "cs",
  "isDefault": true,
  "widgets": [
    {"id": "open-cases", "displayName": "Open Cases", "resourceType": "case", "shape": "count", "gridWidth": 3,
     "query": {"filters": [{"field": "state", "op": "in", "values": ["open"]}]}}
  ]
}`

const creDefinition = `{
  "id": "cre-team",
  "displayName": "CRE Team",
  "type": "cre",
  "isTeamBased": true,
  "targetTeam": "abt",
  "widgets": [
    {"id": "team-cases", "displayName": "Team Cases", "resourceType": "case", "shape": "count", "gridWidth": 3,
     "query": {"filters": [{"field": "state", "op": "in", "values": ["open"]}]}},
    {"id": "team-p1", "displayName": "Team P1", "resourceType": "case", "shape": "count", "gridWidth": 3,
     "query": {"filters": [{"field": "severity", "op": "in", "values": ["critical"]}]}}
  ]
}`

func TestLoadDir_HappyPath(t *testing.T) {
	dir := t.TempDir()
	// Deliberately unhelpful filenames: the loader must take id, displayName
	// and type from the content, never from the name, and must order by
	// filename so the result is deterministic.
	writeDefinition(t, dir, "02-second.json", creDefinition)
	writeDefinition(t, dir, "01-first.json", csDefinition)
	// Non-JSON siblings are ignored rather than erroring: the directory is
	// hand-maintained and will collect READMEs and editor droppings.
	writeDefinition(t, dir, "README.md", "not a dashboard")
	writeDefinition(t, dir, "notes.txt", "also not a dashboard")
	if err := os.Mkdir(filepath.Join(dir, "archive"), 0o750); err != nil {
		t.Fatalf("mkdir archive: %v", err)
	}

	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadDir returned %d dashboards, want 2: %+v", len(got), got)
	}
	if got[0].ID != "cs-overview" || got[1].ID != "cre-team" {
		t.Fatalf("dashboard order = %q, %q; want cs-overview then cre-team (lexical filename order)", got[0].ID, got[1].ID)
	}
	if got[0].Type != TypeCS || !got[0].IsDefault || got[0].IsTeamBased {
		t.Fatalf("cs-overview = %+v; want type cs, isDefault, not team based", got[0])
	}
	if got[1].Type != TypeCRE || !got[1].IsTeamBased || got[1].TargetTeam != "abt" {
		t.Fatalf("cre-team = %+v; want type cre, team based, targetTeam abt", got[1])
	}
	if len(got[1].Widgets) != 2 {
		t.Fatalf("cre-team has %d widgets, want 2", len(got[1].Widgets))
	}
}

func TestLoadDir_EmptyDirectory(t *testing.T) {
	got, err := LoadDir(t.TempDir())
	if err != nil {
		t.Fatalf("LoadDir(empty dir) returned error: %v; an empty directory is legal", err)
	}
	if len(got) != 0 {
		t.Fatalf("LoadDir(empty dir) = %+v, want no dashboards", got)
	}
}

// TestLoadDir_MalformedFileFailsNamingIt is the central guarantee: a broken
// definition must never be skipped, because a skipped dashboard is invisible.
func TestLoadDir_MalformedFileFailsNamingIt(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "good.json", csDefinition)
	writeDefinition(t, dir, "broken.json", `{"id": "broken", "displayName":`)

	got, err := LoadDir(dir)
	if err == nil {
		t.Fatalf("LoadDir returned no error for a malformed file; got %+v", got)
	}
	if !strings.Contains(err.Error(), "broken.json") {
		t.Fatalf("error %q does not name the offending file", err)
	}
	if got != nil {
		t.Fatalf("LoadDir returned %+v alongside the error; a partial load must not be served", got)
	}
}

func TestLoadDir_DuplicateIDFailsNamingBothFiles(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "a.json", csDefinition)
	writeDefinition(t, dir, "b.json", csDefinition)

	_, err := LoadDir(dir)
	if err == nil {
		t.Fatal("LoadDir returned no error for two files sharing one dashboard id")
	}
	for _, want := range []string{"a.json", "b.json", "cs-overview"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

func TestLoadDir_MissingIDFails(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "anonymous.json", `{"displayName": "No Id", "type": "cs", "widgets": []}`)

	_, err := LoadDir(dir)
	if err == nil {
		t.Fatal("LoadDir returned no error for a definition with no id")
	}
	if !strings.Contains(err.Error(), "anonymous.json") {
		t.Fatalf("error %q does not name the offending file", err)
	}
}

func TestLoadDir_MissingDisplayNameFails(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "nameless.json", `{"id": "nameless", "type": "cs", "widgets": []}`)

	_, err := LoadDir(dir)
	if err == nil {
		t.Fatal("LoadDir returned no error for a definition with no displayName")
	}
	if !strings.Contains(err.Error(), "nameless.json") {
		t.Fatalf("error %q does not name the offending file", err)
	}
}

func TestLoadDir_TypeIsRequiredAndClosed(t *testing.T) {
	t.Run("missing type", func(t *testing.T) {
		dir := t.TempDir()
		writeDefinition(t, dir, "untyped.json", `{"id": "untyped", "displayName": "Untyped", "widgets": []}`)
		_, err := LoadDir(dir)
		if err == nil || !strings.Contains(err.Error(), "untyped.json") {
			t.Fatalf("LoadDir error = %v; want a rejection naming untyped.json", err)
		}
	})

	t.Run("unknown type", func(t *testing.T) {
		dir := t.TempDir()
		writeDefinition(t, dir, "weird.json", `{"id": "weird", "displayName": "Weird", "type": "ops", "widgets": []}`)
		_, err := LoadDir(dir)
		if err == nil {
			t.Fatal("LoadDir returned no error for an unknown dashboard type")
		}
		for _, want := range []string{"weird.json", "ops"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q does not mention %q", err, want)
			}
		}
	})

	t.Run("every valid type is accepted", func(t *testing.T) {
		for _, tc := range []struct {
			typ         Type
			isTeamBased bool
		}{
			{TypeCRE, true},
			{TypeSRE, true},
			{TypeCS, false},
		} {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", `{"id": "d", "displayName": "D", "type": "`+string(tc.typ)+
				`", "isTeamBased": `+boolLiteral(tc.isTeamBased)+`, "widgets": []}`)
			got, err := LoadDir(dir)
			if err != nil {
				t.Fatalf("LoadDir(type %q) returned error: %v", tc.typ, err)
			}
			if len(got) != 1 || got[0].Type != tc.typ {
				t.Fatalf("LoadDir(type %q) = %+v", tc.typ, got)
			}
		}
	})
}

func boolLiteral(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// TestLoadDir_ContradictoryCombinations pins down exactly which
// type/isDefault/isTeamBased combinations are rejected. The three fields are
// independent by product decision, which is precisely why they need this.
func TestLoadDir_ContradictoryCombinations(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		wantErr []string
	}{
		{
			name: "team-scoped cre type with isTeamBased false",
			files: map[string]string{
				"a.json": `{"id": "a", "displayName": "A", "type": "cre", "isTeamBased": false, "widgets": []}`,
			},
			wantErr: []string{"a.json", "cre", "isTeamBased"},
		},
		{
			name: "team-scoped sre type with isTeamBased omitted (defaults false)",
			files: map[string]string{
				"a.json": `{"id": "a", "displayName": "A", "type": "sre", "widgets": []}`,
			},
			wantErr: []string{"a.json", "sre", "isTeamBased"},
		},
		{
			name: "organisation-wide cs type with isTeamBased true",
			files: map[string]string{
				"a.json": `{"id": "a", "displayName": "A", "type": "cs", "isTeamBased": true, "widgets": []}`,
			},
			wantErr: []string{"a.json", "cs", "isTeamBased"},
		},
		{
			name: "two defaults of the same type",
			files: map[string]string{
				"a.json": `{"id": "a", "displayName": "A", "type": "cs", "isDefault": true, "widgets": []}`,
				"b.json": `{"id": "b", "displayName": "B", "type": "cs", "isDefault": true, "widgets": []}`,
			},
			wantErr: []string{"a.json", "b.json", "isDefault"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range tc.files {
				writeDefinition(t, dir, name, body)
			}
			_, err := LoadDir(dir)
			if err == nil {
				t.Fatal("LoadDir returned no error, want a rejection")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not mention %q", err, want)
				}
			}
		})
	}
}

// Two defaults of DIFFERENT types coexist: the frontend selects its landing
// dashboard from the caller's own team family against "type", so a cre
// default and an sre default (or a cs default) do not compete for one
// global slot -- each type gets its own.
func TestLoadDir_AllowsDefaultsOfDifferentTypesToCoexist(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "a.json", `{"id": "a", "displayName": "A", "type": "cs", "isDefault": true, "widgets": []}`)
	writeDefinition(t, dir, "b.json", `{"id": "b", "displayName": "B", "type": "cre", "isDefault": true, "isTeamBased": true, "widgets": []}`)

	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir rejected two isDefault dashboards of different types: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadDir returned %d dashboards, want 2", len(got))
	}
	if !got[0].IsDefault || got[0].Type != TypeCS {
		t.Fatalf("a = %+v; want isDefault true, type cs", got[0])
	}
	if !got[1].IsDefault || got[1].Type != TypeCRE {
		t.Fatalf("b = %+v; want isDefault true, type cre", got[1])
	}
}

// A second isDefault dashboard of the SAME type is still rejected, exactly as
// before -- the one-per-type rule is not "no rule at all".
func TestLoadDir_RejectsASecondDefaultOfTheSameType(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "a.json", `{"id": "a", "displayName": "A", "type": "cre", "isDefault": true, "isTeamBased": true, "widgets": []}`)
	writeDefinition(t, dir, "b.json", `{"id": "b", "displayName": "B", "type": "cre", "isDefault": true, "isTeamBased": true, "widgets": []}`)

	_, err := LoadDir(dir)
	if err == nil {
		t.Fatal("LoadDir accepted two isDefault dashboards of the same type; expected an error")
	}
	for _, want := range []string{"a.json", "b.json", "isDefault", "cre"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err.Error(), want)
		}
	}
}

// An untyped isDefault dashboard (only reachable via the deprecated
// untyped path) does not share a "slot" with a typed isDefault
// dashboard -- it has no type to key off, so it must not collide with one.
func TestParseDashboardsConfig_UntypedDefaultDoesNotCollideWithTypedDefault(t *testing.T) {
	got, err := ParseDashboardsConfig(`[
		{"id":"a","displayName":"A","isDefault":true,"widgets":[]},
		{"id":"b","displayName":"B","type":"cs","isDefault":true,"widgets":[]}
	]`)
	if err != nil {
		t.Fatalf("ParseDashboardsConfig rejected an untyped default alongside a typed one: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ParseDashboardsConfig returned %d dashboards, want 2", len(got))
	}
	if !got[0].IsDefault || got[0].Type != "" {
		t.Fatalf("a = %+v; want isDefault true, no type", got[0])
	}
	if !got[1].IsDefault || got[1].Type != TypeCS {
		t.Fatalf("b = %+v; want isDefault true, type cs", got[1])
	}
}

// A single default alongside non-default dashboards of other types is of
// course still fine -- the rule is "at most one isDefault", not "at most one
// dashboard per type".
func TestLoadDir_OneDefaultAlongsideOtherTypes(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "a.json", `{"id": "a", "displayName": "A", "type": "cs", "isDefault": true, "widgets": []}`)
	writeDefinition(t, dir, "b.json", `{"id": "b", "displayName": "B", "type": "cre", "isTeamBased": true, "widgets": []}`)
	writeDefinition(t, dir, "c.json", `{"id": "c", "displayName": "C", "type": "sre", "isTeamBased": true, "widgets": []}`)

	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("LoadDir returned %d dashboards, want 3", len(got))
	}
}

// TestLoadDir_MigratesLegacyWidgetKeys proves the deprecated-key migration
// runs on typed definitions too, not just on untyped ones.
func TestLoadDir_MigratesLegacyWidgetKeys(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "legacy.json", `{
	  "id": "legacy", "displayName": "Legacy", "type": "cs",
	  "widgets": [
	    {"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
	     "filters": {"orGroups": [[{"field": "state", "op": "in", "values": ["open"]}]]}}
	  ]
	}`)

	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	query := got[0].Widgets[0].Query
	if query == nil {
		t.Fatal("widget Query is nil; the legacy \"filters\" key was not migrated")
	}
	if _, ok := query["orGroups"]; ok {
		t.Fatalf("widget Query still carries \"orGroups\": %+v", query)
	}
	branches, ok := query["anyOf"].([]any)
	if !ok || len(branches) != 1 {
		t.Fatalf("widget Query anyOf = %+v, want one migrated branch", query["anyOf"])
	}
	if _, ok := branches[0].(map[string]any)["filters"]; !ok {
		t.Fatalf("migrated branch = %+v, want it wrapped as {\"filters\": [...]}", branches[0])
	}
}

// TestLoadDir_MigrationWarningsNameTheFile: a deprecation warning must carry
// the source of the definition to edit.
func TestLoadDir_MigrationWarningsNameTheFile(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	dir := t.TempDir()
	writeDefinition(t, dir, "legacy.json", `{
	  "id": "legacy", "displayName": "Legacy", "type": "cs",
	  "widgets": [
	    {"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
	     "filters": {"orGroups": [[{"field": "state", "op": "in", "values": ["open"]}]]}}
	  ]
	}`)

	if _, err := LoadDir(dir); err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}

	logged := buf.String()
	if !strings.Contains(logged, filepath.Join(dir, "legacy.json")) {
		t.Errorf("migration warnings do not name the offending file:\n%s", logged)
	}
	for _, want := range []string{`widget key \"filters\" is deprecated`, `criteria key \"orGroups\" is deprecated`} {
		if !strings.Contains(logged, want) {
			t.Errorf("migration warnings do not contain %q:\n%s", want, logged)
		}
	}
}

// TestParseDashboardsConfig_ToleratesMissingType: the deprecated single-
// variable path predates the type field entirely, so requiring one there
// would break every already-deployed value. It warns instead. The
// contradiction rules still apply once a type IS set.
func TestParseDashboardsConfig_ToleratesMissingType(t *testing.T) {
	got, err := ParseDashboardsConfig(`[{"id":"a","displayName":"A","widgets":[]}]`)
	if err != nil {
		t.Fatalf("ParseDashboardsConfig returned error: %v", err)
	}
	if len(got) != 1 || got[0].Type != "" {
		t.Fatalf("ParseDashboardsConfig = %+v, want one dashboard with no type", got)
	}
}

// TestParseDashboardsConfig_RejectsTwoUntypedDefaults covers the one path that
// can produce untyped definitions at all: the deprecated single-variable one,
// which tolerates a missing type. Tolerating it must not also exempt those
// definitions from the one-default rule -- two untyped isDefault dashboards
// make automatic selection depend on the order they happen to appear in the
// variable, which is exactly what the rule exists to prevent.
func TestParseDashboardsConfig_RejectsTwoUntypedDefaults(t *testing.T) {
	_, err := ParseDashboardsConfig(`[
		{"id":"a","displayName":"A","isDefault":true,"widgets":[]},
		{"id":"b","displayName":"B","isDefault":true,"widgets":[]}
	]`)
	if err == nil {
		t.Fatal("ParseDashboardsConfig returned no error, want a rejection")
	}
	for _, want := range []string{"isDefault", `id "b"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

// TestParseDashboardsConfig_OneUntypedDefaultIsFine is the counterpart: a
// single untyped default is the already-deployed arrangement the deprecated
// path exists to keep working, and must not be swept up by the rule above.
func TestParseDashboardsConfig_OneUntypedDefaultIsFine(t *testing.T) {
	got, err := ParseDashboardsConfig(`[
		{"id":"a","displayName":"A","isDefault":true,"widgets":[]},
		{"id":"b","displayName":"B","widgets":[]}
	]`)
	if err != nil {
		t.Fatalf("ParseDashboardsConfig returned error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ParseDashboardsConfig returned %d dashboards, want 2", len(got))
	}
}

func TestParseDashboardsConfig_RejectsContradictions(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"cre type not team based", `[{"id":"a","displayName":"A","type":"cre","isTeamBased":false,"widgets":[]}]`},
		{"cs type team based", `[{"id":"a","displayName":"A","type":"cs","isTeamBased":true,"widgets":[]}]`},
		{"unknown type", `[{"id":"a","displayName":"A","type":"ops","widgets":[]}]`},
		{"duplicate id", `[{"id":"a","displayName":"A","widgets":[]},{"id":"a","displayName":"B","widgets":[]}]`},
		{"empty id", `[{"id":"","displayName":"A","widgets":[]}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseDashboardsConfig(tc.raw); err == nil {
				t.Fatal("ParseDashboardsConfig returned no error, want a rejection")
			}
		})
	}
}

// TestLoadDir_BothQueryAndLegacyFiltersWarns: when a definition carries BOTH
// the current "query" key and the deprecated "filters" key, the new one wins
// and the legacy one is dropped. That drop has to be logged for the same
// reason the sibling orGroups/anyOf drop is ("silent data loss otherwise"):
// the operator wrote a key this loader recognises and then never sees it
// again. The empty-"query" case is the one that actually bites -- an empty
// {} still wins over a populated "filters", so every widget renders 0 with
// nothing anywhere saying why.
func TestLoadDir_BothQueryAndLegacyFiltersWarns(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{
			name: "populated query alongside a legacy filters key",
			json: `{
			  "id": "both", "displayName": "Both", "type": "cs",
			  "widgets": [
			    {"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			     "query": {"filters": [{"field": "state", "op": "in", "values": ["closed"]}]},
			     "filters": {"filters": [{"field": "state", "op": "in", "values": ["open"]}]}}
			  ]
			}`,
		},
		{
			name: "EMPTY query silently beating a populated legacy filters key",
			json: `{
			  "id": "both", "displayName": "Both", "type": "cs",
			  "widgets": [
			    {"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			     "query": {},
			     "filters": {"filters": [{"field": "state", "op": "in", "values": ["open"]}]}}
			  ]
			}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
			t.Cleanup(func() { slog.SetDefault(prev) })

			dir := t.TempDir()
			writeDefinition(t, dir, "both.json", tc.json)

			if _, err := LoadDir(dir); err != nil {
				t.Fatalf("LoadDir returned error: %v", err)
			}

			logged := buf.String()
			if !strings.Contains(logged, `deprecated widget key \"filters\" dropped`) {
				t.Errorf("dropping the legacy \"filters\" key logged no warning:\n%s", logged)
			}
			if !strings.Contains(logged, filepath.Join(dir, "both.json")) {
				t.Errorf("the warning does not name the offending file:\n%s", logged)
			}
		})
	}
}

// The same drop, one level down: a pie slice carrying both keys.
func TestLoadDir_SliceBothQueryAndLegacyFiltersWarns(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	dir := t.TempDir()
	writeDefinition(t, dir, "slice.json", `{
	  "id": "slice", "displayName": "Slice", "type": "cs",
	  "widgets": [
	    {"id": "w", "displayName": "W", "resourceType": "case", "shape": "pie", "gridWidth": 4,
	     "query": {"filters": [{"field": "state", "op": "in", "values": ["open"]}]},
	     "slices": [
	       {"label": "Critical",
	        "query": {},
	        "filters": {"filters": [{"field": "severity", "op": "in", "values": ["critical"]}]}}
	     ]}
	  ]
	}`)

	if _, err := LoadDir(dir); err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}

	logged := buf.String()
	if !strings.Contains(logged, `deprecated slice key \"filters\" dropped`) {
		t.Errorf("dropping a slice's legacy \"filters\" key logged no warning:\n%s", logged)
	}
}

// Widget fields get the same fail-loud treatment the dashboard's own fields
// get. Every one of these used to load successfully and then misbehave only
// in the browser: an unknown shape renders nothing, a duplicate id collides
// as a React key and in the click-through URL, and gridWidth is interpolated
// straight into `grid-column: span N`.
func TestLoadDir_RejectsInvalidWidgets(t *testing.T) {
	const widget = `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3}`

	cases := []struct {
		name    string
		widgets string
		want    string
	}{
		{
			name:    "empty widget id",
			widgets: `{"id": "", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3}`,
			want:    `widgets[0]: "id" is empty`,
		},
		{
			name:    "duplicate widget id",
			widgets: widget + "," + widget,
			want:    `duplicate widget id "w"`,
		},
		{
			name:    "empty widget displayName",
			widgets: `{"id": "w", "displayName": "", "resourceType": "case", "shape": "count", "gridWidth": 3}`,
			want:    `widget "w": "displayName" is empty`,
		},
		{
			name:    "typo'd resourceType",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "cases", "shape": "count", "gridWidth": 3}`,
			want:    `widget "w": unknown "resourceType" "cases"`,
		},
		{
			name:    "missing resourceType",
			widgets: `{"id": "w", "displayName": "W", "shape": "count", "gridWidth": 3}`,
			want:    `widget "w": unknown "resourceType" ""`,
		},
		{
			name:    "typo'd shape",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "counter", "gridWidth": 3}`,
			want:    `widget "w": unknown "shape" "counter"`,
		},
		{
			name:    "gridWidth omitted entirely (zero)",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count"}`,
			want:    `widget "w": "gridWidth" is 0`,
		},
		{
			name:    "gridWidth above the 12-column grid",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 13}`,
			want:    `widget "w": "gridWidth" is 13`,
		},
		{
			name: "pie widget with neither slices nor groupBy",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "pie", "gridWidth": 3,
			 "query": {}}`,
			want: `widget "w": shape "pie" needs either "slices" or "groupBy"`,
		},
		{
			name: "bar widget with both slices and groupBy",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "bar", "gridWidth": 3,
			 "query": {}, "slices": [{"label": "A", "query": {}}], "groupBy": {"field": "account"}}`,
			want: `widget "w": carries both "slices" and "groupBy"`,
		},
		{
			name: "groupBy with an empty field",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "pie", "gridWidth": 3,
			 "query": {}, "groupBy": {"field": ""}}`,
			want: `widget "w": "groupBy.field" is empty`,
		},
		{
			name: "bar widget groupBy with both field and bucket",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case_feedback", "shape": "bar", "gridWidth": 3,
			 "query": {}, "groupBy": {"field": "account", "bucket": "day"}}`,
			want: `widget "w": "groupBy" carries both "field" and "bucket"`,
		},
		{
			name: "bar widget groupBy with an unknown bucket",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case_feedback", "shape": "bar", "gridWidth": 3,
			 "query": {}, "groupBy": {"bucket": "quarter"}}`,
			want: `widget "w": unknown "groupBy.bucket" "quarter"`,
		},
		{
			name: "bar widget with neither slices nor groupBy",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case_feedback", "shape": "bar", "gridWidth": 3,
			 "query": {}}`,
			want: `widget "w": shape "bar" needs either "slices" or "groupBy"`,
		},
		{
			name: "line widget on a resourceType other than case",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "incident", "shape": "line", "gridWidth": 6,
			 "query": {}}`,
			want: `widget "w": shape "line" only supports resourceType "case" or "plg_registration", got "incident"`,
		},
		{
			name: "line widget on PLG organisations",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "plg_organization", "shape": "line", "gridWidth": 6,
			 "query": {}}`,
			want: `widget "w": shape "line" only supports resourceType "case" or "plg_registration", got "plg_organization"`,
		},
		{
			name: "PLG registration line widget with a series",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "plg_registration", "shape": "line", "gridWidth": 6,
			 "query": {}, "series": ["opened"]}`,
			want: `widget "w": "series" is only meaningful for resourceType "case"; a "plg_registration" line has one line`,
		},
		{
			name: "PLG registration line widget over a window above the cap",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "plg_registration", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2024-01-01", "endDate": "2026-01-31", "bucket": "month"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 24 months`,
		},
		{
			name: "line widget with days above the endpoint's own cap",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "days": 91}`,
			want: `widget "w": "days" is 91; it must be between 1 and 90`,
		},
		{
			name: "line widget with an empty series",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "series": []}`,
			want: `widget "w": "series" is empty; leave it out to draw both lines`,
		},
		{
			name: "line widget with an unknown series",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "series": ["resolved"]}`,
			want: `widget "w": unknown "series" value "resolved" (want "opened" or "closed")`,
		},
		{
			name: "line widget with a series twice",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "series": ["opened", "opened"]}`,
			want: `widget "w": "series" lists "opened" twice`,
		},
		{
			name: "line widget with an unknown chart",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "chart": "column"}`,
			want: `widget "w": unknown "chart" "column" (want "line" or "bar")`,
		},
		{
			name: "chart on a bar widget",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "bar", "gridWidth": 6,
			 "query": {}, "groupBy": {"field": "state"}, "chart": "bar"}`,
			want: `widget "w": "chart" is only meaningful for shape "line", got "bar"`,
		},
		{
			name: "chart on a count widget",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "chart": "line"}`,
			want: `widget "w": "chart" is only meaningful for shape "line", got "count"`,
		},
		{
			name: "series on a bar widget",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "bar", "gridWidth": 6,
			 "query": {}, "groupBy": {"field": "state"}, "series": ["opened"]}`,
			want: `widget "w": "series" is only meaningful for shape "line", got "bar"`,
		},
		{
			name: "line window dates on a bar widget",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "bar", "gridWidth": 6,
			 "query": {}, "groupBy": {"field": "state"}, "startDate": "2025-12-01", "endDate": "2025-12-31"}`,
			want: `widget "w": "startDate", "endDate" and "bucket" are only meaningful for shape "line", got "bar"`,
		},
		{
			name: "line widget with a bucket but no dates",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "bucket": "week"}`,
			want: `widget "w": "bucket" needs "startDate" and "endDate"`,
		},
		{
			name: "line widget with days and dates",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "days": 30, "startDate": "2025-12-01", "endDate": "2025-12-31"}`,
			want: `widget "w": "days" cannot be combined with "startDate" and "endDate"`,
		},
		{
			name: "line widget with only a start date",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2025-12-01"}`,
			want: `widget "w": "startDate" and "endDate" are both needed`,
		},
		{
			name: "line widget with an unknown bucket",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2025-01-01", "endDate": "2025-12-31", "bucket": "quarter"}`,
			want: `widget "w": unknown "bucket" "quarter" (want "day", "week" or "month")`,
		},
		{
			name: "line widget with a timestamp for a date",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2025-12-01T00:00:00Z", "endDate": "2025-12-31"}`,
			want: `widget "w": "startDate" and "endDate" must be plain dates (YYYY-MM-DD) or relative dates`,
		},
		{
			name: "line widget with the dates out of order",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2025-12-31", "endDate": "2025-12-01"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 90 days`,
		},
		{
			name: "line widget with 91 days by day",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2026-01-01", "endDate": "2026-04-01"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 90 days`,
		},
		{
			name: "line widget with 55 weeks by week",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2025-01-01", "endDate": "2026-01-12", "bucket": "week"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 54 weeks`,
		},
		{
			name: "line widget with 25 months by month",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2025-01-01", "endDate": "2027-01-01", "bucket": "month"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 24 months`,
		},
		{
			name: "line widget with one plain and one relative date",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "2026-01-01", "endDate": "__today__", "bucket": "month"}`,
			want: `widget "w": "startDate" and "endDate" must be two plain dates or two relative dates, not one of each`,
		},
		{
			name: "line widget with a relative window too long on some days",
			// This year so far by day: within 90 days until the end of March.
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "__startOfYear:0__", "endDate": "__today__"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 90 days`,
		},
		{
			name: "line widget with a relative window too long only in some years",
			// Last week to the end of this year by week: at most 54 weeks on
			// every day of 2024-2027, but 55 in some years (from the last
			// days of a leap year that starts on a Sunday, such as 2039 into
			// 2040), which a check of a few sample years did not meet.
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "__startOfWeek:-1__", "endDate": "__endOfYear:0__", "bucket": "week"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 54 weeks`,
		},
		{
			name: "line widget with a relative window out of order on some days",
			// From the start of this year to the week after 52 weeks ago:
			// in order on most days, but not early in some years.
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "__startOfWeek:-52__", "endDate": "__startOfYear:0__", "bucket": "month"}`,
			want: `widget "w": "startDate" to "endDate" must be in order and cover at most 24 months`,
		},
		{
			name: "line widget with a relative date the dashboard cannot resolve",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "line", "gridWidth": 6,
			 "query": {}, "startDate": "__startOfMonth__", "endDate": "__today__"}`,
			want: `widget "w": "startDate" or "endDate" is not a relative date the dashboard can resolve`,
		},
		{
			name: "groupBy with an unknown linkResourceType",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "bar", "gridWidth": 6,
			 "query": {}, "groupBy": {"field": "account", "linkResourceType": "bogus"}}`,
			want: `widget "w": unknown "groupBy.linkResourceType" "bogus"`,
		},
		{
			name: "groupBy.bucket widget with a linkResourceType",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case_feedback", "shape": "bar", "gridWidth": 6,
			 "query": {}, "groupBy": {"bucket": "day", "linkResourceType": "account"}}`,
			want: `widget "w": "groupBy.linkResourceType" is only meaningful with "groupBy.field", not "groupBy.bucket"`,
		},
		{
			name: "groupBy.linkResourceType paired with a mismatched field",
			widgets: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "bar", "gridWidth": 6,
			 "query": {}, "groupBy": {"field": "state", "linkResourceType": "account"}}`,
			want: `widget "w": "groupBy.linkResourceType" "account" only supports "groupBy.field" "account", got "state"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", `{
			  "id": "d", "displayName": "D", "type": "cs",
			  "widgets": [`+tc.widgets+`]
			}`)

			_, err := LoadDir(dir)
			if err == nil {
				t.Fatal("LoadDir accepted an invalid widget; expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err.Error(), tc.want)
			}
			if !strings.Contains(err.Error(), filepath.Join(dir, "d.json")) {
				t.Errorf("err = %q, want it to name the offending file", err.Error())
			}
		})
	}
}

// A "bar" widget grouped by date bucket (case-feedback trend) loads clean,
// same as a field-grouped pie/bar widget always has -- the new
// GroupByConfig.Bucket branch is additive, not a narrowing of what already
// loaded.
func TestLoadDir_AcceptsBarWidgetWithBucketGroupBy(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "d.json", `{
	  "id": "d", "displayName": "D", "type": "cs",
	  "widgets": [
	    {"id": "feedback-trend", "displayName": "Feedback Trend", "resourceType": "case_feedback", "shape": "bar", "gridWidth": 6,
	     "query": {}, "groupBy": {"bucket": "week"}}
	  ]
	}`)

	dashboards, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	if len(dashboards) != 1 || len(dashboards[0].Widgets) != 1 {
		t.Fatalf("unexpected loaded dashboards: %+v", dashboards)
	}
	w := dashboards[0].Widgets[0]
	if w.ResourceType != ResourceCaseFeedback {
		t.Errorf("resourceType = %q, want %q", w.ResourceType, ResourceCaseFeedback)
	}
	if w.Shape != ShapeBar {
		t.Errorf("shape = %q, want %q", w.Shape, ShapeBar)
	}
	if w.GroupBy == nil || w.GroupBy.Bucket != "day" && w.GroupBy.Bucket != "week" && w.GroupBy.Bucket != "month" {
		t.Fatalf("groupBy = %+v, want a valid bucket", w.GroupBy)
	}
	if w.GroupBy.Field != "" {
		t.Errorf("groupBy.field = %q, want empty for a bucket-mode groupBy", w.GroupBy.Field)
	}
}

// A "line" widget (the Case Summary dashboard's case-volume trend) loads
// clean with an explicit days window, and defaults to zero (the frontend/
// endpoint default of 30) when omitted.
func TestLoadDir_AcceptsLineWidget(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "d.json", `{
	  "id": "d", "displayName": "D", "type": "cs",
	  "widgets": [
	    {"id": "volume-trend", "displayName": "Case volume, last 30 days", "resourceType": "case", "shape": "line", "gridWidth": 6,
	     "query": {}, "days": 30}
	  ]
	}`)

	dashboards, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	if len(dashboards) != 1 || len(dashboards[0].Widgets) != 1 {
		t.Fatalf("unexpected loaded dashboards: %+v", dashboards)
	}
	w := dashboards[0].Widgets[0]
	if w.Shape != ShapeLine {
		t.Errorf("shape = %q, want %q", w.Shape, ShapeLine)
	}
	if w.Days != 30 {
		t.Errorf("days = %d, want 30", w.Days)
	}
	if w.Series != nil {
		t.Errorf("series = %v, want nil (both lines) when omitted", w.Series)
	}
}

// A "line" widget may name the lines it draws: one of them, or both.
func TestLoadDir_AcceptsLineWidgetSeries(t *testing.T) {
	for _, tc := range []struct {
		series string
		want   []LineSeries
	}{
		{`["opened"]`, []LineSeries{LineSeriesOpened}},
		{`["closed"]`, []LineSeries{LineSeriesClosed}},
		{`["closed", "opened"]`, []LineSeries{LineSeriesClosed, LineSeriesOpened}},
	} {
		t.Run(tc.series, func(t *testing.T) {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", `{
			  "id": "d", "displayName": "D", "type": "cs",
			  "widgets": [
			    {"id": "trend", "displayName": "Trend", "resourceType": "case", "shape": "line", "gridWidth": 6,
			     "query": {}, "series": `+tc.series+`}
			  ]
			}`)
			dashboards, err := LoadDir(dir)
			if err != nil {
				t.Fatalf("LoadDir returned error: %v", err)
			}
			if got := dashboards[0].Widgets[0].Series; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("series = %v, want %v", got, tc.want)
			}
		})
	}
}

// A "line" widget may draw its points as bars ("chart": "bar"), with the
// trailing days or a fixed window; "line" and no chart at all draw lines.
func TestLoadDir_AcceptsLineWidgetChart(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		want         LineChart
	}{
		{"no chart", `"days": 30`, ""},
		{"line", `"days": 30, "chart": "line"`, LineChartLine},
		{"bar over the trailing days", `"days": 30, "chart": "bar"`, LineChartBar},
		{"bar over this year by month", `"startDate": "__startOfYear:0__", "endDate": "__today__", "bucket": "month", "series": ["opened"], "chart": "bar"`, LineChartBar},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", `{
			  "id": "d", "displayName": "D", "type": "cs",
			  "widgets": [
			    {"id": "trend", "displayName": "Trend", "resourceType": "case", "shape": "line", "gridWidth": 6,
			     "query": {}, `+tc.fields+`}
			  ]
			}`)
			dashboards, err := LoadDir(dir)
			if err != nil {
				t.Fatalf("LoadDir returned error: %v", err)
			}
			if got := dashboards[0].Widgets[0].Chart; got != tc.want {
				t.Errorf("chart = %q, want %q", got, tc.want)
			}
		})
	}
}

// A "line" widget may take a fixed window instead of days: plain dates for a
// named period, relative dates for one counted from today, by day, week or
// month, up to each bucket's limit.
func TestLoadDir_AcceptsLineWidgetWindow(t *testing.T) {
	for _, tc := range []struct {
		name, window string
		want         WidgetTemplate
	}{
		{"December 2025 by day", `"startDate": "2025-12-01", "endDate": "2025-12-31"`,
			WidgetTemplate{StartDate: "2025-12-01", EndDate: "2025-12-31"}},
		{"90 days by day", `"startDate": "2026-01-01", "endDate": "2026-03-31", "bucket": "day"`,
			WidgetTemplate{StartDate: "2026-01-01", EndDate: "2026-03-31", Bucket: LineBucketDay}},
		// 2026 runs from the week of Monday 29 December 2025 to the week of
		// Monday 28 December 2026: 53 weeks.
		{"2026 by week", `"startDate": "2026-01-01", "endDate": "2026-12-31", "bucket": "week"`,
			WidgetTemplate{StartDate: "2026-01-01", EndDate: "2026-12-31", Bucket: LineBucketWeek}},
		// 2040 is a leap year starting on a Sunday: from the week of Monday
		// 26 December 2039 to the week of Monday 31 December 2040, 54 weeks.
		{"2040 by week", `"startDate": "2040-01-01", "endDate": "2040-12-31", "bucket": "week"`,
			WidgetTemplate{StartDate: "2040-01-01", EndDate: "2040-12-31", Bucket: LineBucketWeek}},
		{"24 months by month", `"startDate": "2025-01-01", "endDate": "2026-12-31", "bucket": "month"`,
			WidgetTemplate{StartDate: "2025-01-01", EndDate: "2026-12-31", Bucket: LineBucketMonth}},
		{"last month by day", `"startDate": "__startOfMonth:-1__", "endDate": "__endOfMonth:-1__"`,
			WidgetTemplate{StartDate: "__startOfMonth:-1__", EndDate: "__endOfMonth:-1__"}},
		{"this year by week", `"startDate": "__startOfYear:0__", "endDate": "__endOfYear:0__", "bucket": "week"`,
			WidgetTemplate{StartDate: "__startOfYear:0__", EndDate: "__endOfYear:0__", Bucket: LineBucketWeek}},
		{"this year so far by month", `"startDate": "__startOfYear:0__", "endDate": "__today__", "bucket": "month"`,
			WidgetTemplate{StartDate: "__startOfYear:0__", EndDate: "__today__", Bucket: LineBucketMonth}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", `{
			  "id": "d", "displayName": "D", "type": "cs",
			  "widgets": [
			    {"id": "trend", "displayName": "Trend", "resourceType": "case", "shape": "line", "gridWidth": 6,
			     "query": {}, `+tc.window+`}
			  ]
			}`)
			dashboards, err := LoadDir(dir)
			if err != nil {
				t.Fatalf("LoadDir returned error: %v", err)
			}
			w := dashboards[0].Widgets[0]
			if w.StartDate != tc.want.StartDate || w.EndDate != tc.want.EndDate || w.Bucket != tc.want.Bucket || w.Days != 0 {
				t.Errorf("window = %q to %q by %q (days %d), want %q to %q by %q", w.StartDate, w.EndDate, w.Bucket, w.Days,
					tc.want.StartDate, tc.want.EndDate, tc.want.Bucket)
			}
		})
	}
}

// relativeLinePoints gives the fewest and most points a relative window makes
// on any day: this year by week is 53 weeks, or 54 in a leap year that starts
// on a Sunday; last month by day is 28 to 31 days. Its answer is kept.
func TestRelativeLinePoints(t *testing.T) {
	for _, tc := range []struct {
		start, end string
		bucket     LineBucket
		want       linePointRange
	}{
		{"__startOfYear:0__", "__endOfYear:0__", LineBucketWeek, linePointRange{min: 53, max: 54, resolves: true}},
		{"__startOfMonth:-1__", "__endOfMonth:-1__", LineBucketDay, linePointRange{min: 28, max: 31, resolves: true}},
		{"__startOfQuarter:0__", "__endOfQuarter:0__", LineBucketMonth, linePointRange{min: 3, max: 3, resolves: true}},
		{"__startOfMonth__", "__today__", LineBucketDay, linePointRange{}},
	} {
		got := relativeLinePoints(tc.start, tc.end, tc.bucket)
		if got != tc.want {
			t.Errorf("relativeLinePoints(%s, %s, %s) = %+v, want %+v", tc.start, tc.end, tc.bucket, got, tc.want)
		}
		if cached, ok := lineWindowCache.get(tc.start + "|" + tc.end + "|" + string(tc.bucket)); !ok || cached != got {
			t.Errorf("relativeLinePoints(%s, %s, %s) not kept: %+v %v", tc.start, tc.end, tc.bucket, cached, ok)
		}
	}
}

// A bar widget's "cases grouped by account" config may opt into linking each
// bucket to the account's own detail page instead of a filtered cases list.
func TestLoadDir_AcceptsGroupByLinkResourceType(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "d.json", `{
	  "id": "d", "displayName": "D", "type": "cs",
	  "widgets": [
	    {"id": "top-customers", "displayName": "Top customers", "resourceType": "case", "shape": "bar", "gridWidth": 6,
	     "query": {}, "groupBy": {"field": "account", "maxGroups": 5, "linkResourceType": "account"}}
	  ]
	}`)

	dashboards, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	w := dashboards[0].Widgets[0]
	if w.GroupBy == nil || w.GroupBy.LinkResourceType != ResourceAccount {
		t.Fatalf("groupBy = %+v, want linkResourceType %q", w.GroupBy, ResourceAccount)
	}
}

// A PLG organisation widget loads like any other resourceType: a count and a
// list, with the PLG list's own filters passed through as they are.
func TestLoadDir_AcceptsPlgOrganizationWidgets(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "d.json", `{
	  "id": "d", "displayName": "D", "type": "cs",
	  "widgets": [
	    {"id": "iam-orgs", "displayName": "IAM organisations", "resourceType": "plg_organization", "shape": "count", "gridWidth": 3,
	     "query": {"productCodes": ["IAM"]}},
	    {"id": "unowned", "displayName": "Unowned organisations", "resourceType": "plg_organization", "shape": "list", "gridWidth": 6,
	     "query": {"unowned": true}, "listLimit": 5}
	  ]
	}`)

	dashboards, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	for i, w := range dashboards[0].Widgets {
		if w.ResourceType != ResourcePlgOrganization {
			t.Errorf("widgets[%d].resourceType = %q, want %q", i, w.ResourceType, ResourcePlgOrganization)
		}
	}
}

// A PLG registration widget loads too, its "new registrations" flag beside
// the PLG list's other filters.
func TestLoadDir_AcceptsPlgRegistrationWidgets(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "d.json", `{
	  "id": "d", "displayName": "D", "type": "cs",
	  "widgets": [
	    {"id": "new", "displayName": "New registrations", "resourceType": "plg_registration", "shape": "count", "gridWidth": 3,
	     "query": {"unacknowledgedOnly": true}},
	    {"id": "iam", "displayName": "IAM registrations", "resourceType": "plg_registration", "shape": "list", "gridWidth": 6,
	     "query": {"productCodes": ["IAM"]}, "listLimit": 5}
	  ]
	}`)

	dashboards, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	for i, w := range dashboards[0].Widgets {
		if w.ResourceType != ResourcePlgRegistration {
			t.Errorf("widgets[%d].resourceType = %q, want %q", i, w.ResourceType, ResourcePlgRegistration)
		}
	}
}

// TestLoadDir_AcceptsPlgRegistrationLineWidgets: a PLG registration line takes
// the case line's trailing days or fixed window, its bars and its filters.
func TestLoadDir_AcceptsPlgRegistrationLineWidgets(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "d.json", `{
	  "id": "d", "displayName": "D", "type": "cs",
	  "widgets": [
	    {"id": "last30", "displayName": "Sign-ups", "resourceType": "plg_registration", "shape": "line", "gridWidth": 6,
	     "query": {"productCodes": ["IAM"]}, "days": 30},
	    {"id": "year", "displayName": "Sign-ups this year", "resourceType": "plg_registration", "shape": "line", "gridWidth": 6,
	     "query": {"unacknowledgedOnly": true}, "startDate": "__startOfYear:0__", "endDate": "__today__", "bucket": "month", "chart": "bar"}
	  ]
	}`)

	dashboards, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	last30, year := dashboards[0].Widgets[0], dashboards[0].Widgets[1]
	if last30.Shape != ShapeLine || last30.ResourceType != ResourcePlgRegistration || last30.Days != 30 {
		t.Errorf("last30 = %s %s days %d, want a plg_registration line over 30 days", last30.ResourceType, last30.Shape, last30.Days)
	}
	if year.StartDate != "__startOfYear:0__" || year.EndDate != "__today__" || year.Bucket != LineBucketMonth || year.Chart != LineChartBar {
		t.Errorf("year = %q to %q by %q as %q, want this year so far by month as bars", year.StartDate, year.EndDate, year.Bucket, year.Chart)
	}
}

// The deprecated single-variable path gets the same widget validation: unlike
// "type", none of these fields is new, so an already-deployed value carrying
// one is already broken.
func TestParseDashboardsConfig_RejectsInvalidWidgets(t *testing.T) {
	_, err := ParseDashboardsConfig(`[{"id":"d","displayName":"D","widgets":[
	  {"id":"w","displayName":"W","resourceType":"case","shape":"counter","gridWidth":3}
	]}]`)
	if err == nil {
		t.Fatal("ParseDashboardsConfig accepted an unknown shape; expected an error")
	}
	if !strings.Contains(err.Error(), `unknown "shape" "counter"`) {
		t.Errorf("err = %q, want it to name the unknown shape", err.Error())
	}
	if !strings.Contains(err.Error(), "definitions[0]") {
		t.Errorf("err = %q, want it to name the offending definition", err.Error())
	}
}

// A dashboard may claim a defaultForTeamKeys entry without any conflict --
// the common case, and the one every real deployment relies on to land a
// team's members on their own specialist dashboard.
func TestLoadDir_DefaultForTeamKeysWithNoConflictIsFine(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "a.json", `{"id": "onboarding-engineer", "displayName": "Onboarding Engineer", "type": "cs", "defaultForTeamKeys": ["customer_onboarding"], "widgets": []}`)
	writeDefinition(t, dir, "b.json", `{"id": "migration-engineer", "displayName": "Migration Engineer", "type": "cs", "defaultForTeamKeys": ["cs_migrations_team"], "widgets": []}`)

	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadDir returned %d dashboards, want 2", len(got))
	}
}

// TestLoadDir_RejectsDuplicateDefaultForTeamKeysOwnership is the fix for the
// gap CodeRabbit flagged: validate did not track defaultForTeamKeys
// ownership at all, so two dashboards claiming the same team key would both
// load, and CsmDashboardPage's find() would silently pick whichever came
// first in dashboard list order -- an outcome driven by LoadDir's filename
// ordering rather than by any config author's intent.
//
// Ownership is tracked by dashboard id (see
// TestParseDashboardsConfig_RejectsDuplicateDefaultForTeamKeysOwnershipAcrossSharedSource
// for why source alone is not enough), so the rejection here names the
// owning dashboard's id, not its source file.
func TestLoadDir_RejectsDuplicateDefaultForTeamKeysOwnership(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "a.json", `{"id": "onboarding-engineer", "displayName": "Onboarding Engineer", "type": "cs", "defaultForTeamKeys": ["customer_onboarding"], "widgets": []}`)
	writeDefinition(t, dir, "b.json", `{"id": "migration-engineer", "displayName": "Migration Engineer", "type": "cs", "defaultForTeamKeys": ["customer_onboarding"], "widgets": []}`)

	_, err := LoadDir(dir)
	if err == nil {
		t.Fatal("LoadDir accepted two dashboards claiming the same defaultForTeamKeys entry; expected an error")
	}
	for _, want := range []string{"b.json", "migration-engineer", "onboarding-engineer", "customer_onboarding", "defaultForTeamKeys"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err.Error(), want)
		}
	}
}

// TestParseDashboardsConfig_RejectsDuplicateDefaultForTeamKeysOwnershipAcrossSharedSource
// is the regression test for the bug in the fix above (commit faa5265a6):
// ownership was tracked by l.source, which is fine for LoadDir (one source
// file per dashboard) but not for the deprecated untyped path,
// where ParseDashboardsConfig decodes many distinct dashboard objects out of
// one JSON payload -- so every dashboard in that payload shares the exact
// same l.source string. Two different dashboards in that single payload
// claiming the same defaultForTeamKeys entry used to pass validation because
// prev == l.source for both; tracking by d.ID instead means they no longer
// share an owner and the second claim is correctly rejected.
func TestParseDashboardsConfig_RejectsDuplicateDefaultForTeamKeysOwnershipAcrossSharedSource(t *testing.T) {
	_, err := ParseDashboardsConfig(`[
		{"id": "onboarding-engineer", "displayName": "Onboarding Engineer", "defaultForTeamKeys": ["customer_onboarding"], "widgets": []},
		{"id": "migration-engineer", "displayName": "Migration Engineer", "defaultForTeamKeys": ["customer_onboarding"], "widgets": []}
	]`)
	if err == nil {
		t.Fatal("ParseDashboardsConfig accepted two dashboards (sharing one source) claiming the same defaultForTeamKeys entry; expected an error")
	}
	for _, want := range []string{"migration-engineer", "onboarding-engineer", "customer_onboarding", "defaultForTeamKeys"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err.Error(), want)
		}
	}
}

// distinctBy turns a Shape "count" widget into a distinct-values count. A
// valid config loads, an omitted maxGroups is filled with the default so the
// frontend always sees an explicit value, and the config is forwarded as-is.
func TestLoadDir_DistinctBy(t *testing.T) {
	cases := []struct {
		name          string
		widget        string
		wantField     string
		wantMaxGroups int
	}{
		{
			name: "explicit maxGroups",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {"filters": [{"field": "isEscalated", "op": "eq", "value": true}]},
			 "distinctBy": {"field": "account", "maxGroups": 250}}`,
			wantField: "account", wantMaxGroups: 250,
		},
		{
			name: "omitted maxGroups gets the default",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "account"}}`,
			wantField: "account", wantMaxGroups: DefaultDistinctByMaxGroups,
		},
		{
			name: "upper bound is accepted",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "severity", "maxGroups": 10000}}`,
			wantField: "severity", wantMaxGroups: MaxDistinctByMaxGroups,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", `{"id": "d", "displayName": "D", "type": "cs", "widgets": [`+tc.widget+`]}`)
			dashboards, err := LoadDir(dir)
			if err != nil {
				t.Fatalf("LoadDir returned error: %v", err)
			}
			db := dashboards[0].Widgets[0].DistinctBy
			if db == nil {
				t.Fatalf("distinctBy was dropped")
			}
			if db.Field != tc.wantField || db.MaxGroups != tc.wantMaxGroups {
				t.Errorf("distinctBy = %+v, want field %q maxGroups %d", db, tc.wantField, tc.wantMaxGroups)
			}
		})
	}
}

func TestLoadDir_RejectsInvalidDistinctBy(t *testing.T) {
	cases := []struct {
		name   string
		widget string
		want   string
	}{
		{
			name: "on a list widget",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "list", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "account"}}`,
			want: `"distinctBy" is only supported on shape "count"`,
		},
		{
			name: "on a bar widget",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "bar", "gridWidth": 3,
			 "query": {}, "groupBy": {"field": "account"}, "distinctBy": {"field": "account"}}`,
			want: `"distinctBy" is only supported on shape "count"`,
		},
		{
			name: "non-case resourceType",
			widget: `{"id": "w", "displayName": "W", "resourceType": "incident", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "account"}}`,
			want: `"distinctBy" only supports resourceType "case"`,
		},
		{
			name: "case-subtype resourceType",
			widget: `{"id": "w", "displayName": "W", "resourceType": "service_request", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "account"}}`,
			want: `"distinctBy" only supports resourceType "case"`,
		},
		{
			name: "combined with groupBy",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "groupBy": {"field": "account"}, "distinctBy": {"field": "account"}}`,
			want: `"distinctBy" cannot be combined with "groupBy" or "slices"`,
		},
		{
			name: "combined with slices",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "slices": [{"label": "A", "query": {}}], "distinctBy": {"field": "account"}}`,
			want: `"distinctBy" cannot be combined with "groupBy" or "slices"`,
		},
		{
			name: "missing field",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {}}`,
			want: `unknown "distinctBy.field" ""`,
		},
		{
			name: "field outside the aggregate allowlist",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "assignee"}}`,
			want: `unknown "distinctBy.field" "assignee"`,
		},
		{
			name: "negative maxGroups",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "account", "maxGroups": -1}}`,
			want: `"distinctBy.maxGroups" is -1`,
		},
		{
			name: "maxGroups above the ceiling",
			widget: `{"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
			 "query": {}, "distinctBy": {"field": "account", "maxGroups": 10001}}`,
			want: `"distinctBy.maxGroups" is 10001`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDefinition(t, dir, "d.json", `{"id": "d", "displayName": "D", "type": "cs", "widgets": [`+tc.widget+`]}`)
			_, err := LoadDir(dir)
			if err == nil {
				t.Fatalf("LoadDir accepted an invalid distinctBy config")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

// A count widget without distinctBy loads exactly as before: no DistinctBy is
// invented, and nothing about distinctBy appears when re-serialized.
func TestLoadDir_WidgetWithoutDistinctByIsUnchanged(t *testing.T) {
	dir := t.TempDir()
	writeDefinition(t, dir, "d.json", `{"id": "d", "displayName": "D", "type": "cs", "widgets": [
	  {"id": "w", "displayName": "W", "resourceType": "case", "shape": "count", "gridWidth": 3,
	   "query": {"filters": [{"field": "isEscalated", "op": "eq", "value": true}]}},
	  {"id": "p", "displayName": "P", "resourceType": "case", "shape": "pie", "gridWidth": 3,
	   "query": {}, "groupBy": {"field": "account", "maxGroups": 5}}
	]}`)
	dashboards, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir returned error: %v", err)
	}
	for _, w := range dashboards[0].Widgets {
		if w.DistinctBy != nil {
			t.Errorf("widget %q gained a distinctBy: %+v", w.ID, w.DistinctBy)
		}
		b, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "distinctBy") {
			t.Errorf("widget %q serializes distinctBy: %s", w.ID, b)
		}
	}
	if g := dashboards[0].Widgets[1].GroupBy; g == nil || g.MaxGroups != 5 {
		t.Errorf("groupBy widget changed: %+v", g)
	}
}
