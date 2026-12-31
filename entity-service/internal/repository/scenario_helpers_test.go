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

package repository

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Shared helpers of the scenario tests (*_scenarios_test.go). Each of those
// files writes a rule out as a matrix a reader can check by eye, and guards it
// against the production enum growing without the matrix.

// scenarioEnumValues returns the string value of every constant of the named
// type in the domain package (Name Type = "value" or Name = Type("value")), read from its source so that a newly
// added constant is seen even when no validation map lists it yet.
func scenarioEnumValues(t *testing.T, typeName string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "domain", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("scenario guard: cannot list the domain package sources: %v", err)
	}
	var values []string
	fset := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("scenario guard: read %s: %v", path, err)
		}
		file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("scenario guard: parse %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				ident, _ := vs.Type.(*ast.Ident)
				declared := ident != nil && ident.Name == typeName
				for _, v := range vs.Values {
					// Name = Type("value") has the type too, from its initializer.
					converted := false
					if call, ok := v.(*ast.CallExpr); ok && len(call.Args) == 1 {
						if fun, ok := call.Fun.(*ast.Ident); ok && fun.Name == typeName {
							v, converted = call.Args[0], true
						}
					}
					if !declared && !converted {
						continue
					}
					lit, ok := v.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Fatalf("scenario guard: domain.%s has a constant that is not a string literal", typeName)
					}
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatalf("scenario guard: unquote %s: %v", lit.Value, err)
					}
					values = append(values, s)
				}
			}
		}
	}
	if len(values) == 0 {
		t.Fatalf("scenario guard: no constant of type domain.%s found; the type was renamed or moved, update the guard", typeName)
	}
	sort.Strings(values)
	return values
}

// requireScenarioCoverage fails when the production enum and the states a
// scenario table covers are not the same set.
func requireScenarioCoverage(t *testing.T, machine, typeName string, covered []string) {
	t.Helper()
	have := map[string]bool{}
	for _, s := range covered {
		have[s] = true
	}
	enum := map[string]bool{}
	for _, s := range scenarioEnumValues(t, typeName) {
		enum[s] = true
		if !have[s] {
			t.Errorf("%s: domain.%s now has the value %q, which the scenario table does not cover. "+
				"Add a row and a column for it (every from and to pair, for every caller) and state what the code decides.",
				machine, typeName, s)
		}
	}
	for _, s := range covered {
		if !enum[s] {
			t.Errorf("%s: the scenario table covers %q, which is no longer a value of domain.%s. Remove its rows.",
				machine, s, typeName)
		}
	}
}

// scenarioGrid is a matrix written one row per from-state, one
// whitespace-separated cell per to-state, in the order of columns.
type scenarioGrid struct {
	columns []string
	rows    map[string]string
}

// cells returns the grid as (from, to) -> cell and fails on a malformed grid.
func (g scenarioGrid) cells(t *testing.T, name string) map[[2]string]string {
	t.Helper()
	if len(g.rows) != len(g.columns) {
		t.Fatalf("%s: %d rows and %d columns; the grid must be square", name, len(g.rows), len(g.columns))
	}
	out := map[[2]string]string{}
	for _, from := range g.columns {
		row, ok := g.rows[from]
		if !ok {
			t.Fatalf("%s: column %q has no row; the grid must be square", name, from)
		}
		cells := strings.Fields(row)
		if len(cells) != len(g.columns) {
			t.Fatalf("%s: row %q has %d cells, want one per column (%d)", name, from, len(cells), len(g.columns))
		}
		for i, to := range g.columns {
			out[[2]string{from, to}] = cells[i]
		}
	}
	return out
}

// splitScenarioRow splits one matrix row into its cells and fails unless it
// has exactly want of them.
func splitScenarioRow(t *testing.T, name, row string, want int) []string {
	t.Helper()
	cells := strings.Fields(row)
	if len(cells) != want {
		t.Fatalf("row %q has %d cells, want %d", name, len(cells), want)
	}
	return cells
}
