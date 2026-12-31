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

package server

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// maxUnclassifiedRoutes is the ceiling on PolicyUnclassified entries. It is
// the count at the time the registry was added and may only be lowered.
const maxUnclassifiedRoutes = 101

// guardPolicies maps each router-level authorization guard to the one policy
// a route wrapped in it must declare.
var guardPolicies = map[string]RoutePolicy{
	"serviceOnly":       PolicyService,
	"internalOnly":      PolicyInternal,
	"projectMemberOnly": PolicyProjectMember,
}

// nonPolicyGuards are wrappers the parser looks through because they do not
// decide who may call a route. guardCaseID filters by work item type.
var nonPolicyGuards = map[string]bool{"guardCaseID": true}

// forwardingRegistrars are the functions allowed to register a route whose
// pattern is not written at the mux call but received as a parameter. The
// parser reads such a route where the pattern literal is written: at the call
// to the local helper that forwards it. Add a function here only after
// checking that every route it registers is collected by
// TestRoutePolicyRegistry_ParserReadsTheHelperShapes.
var forwardingRegistrars = map[string]bool{
	// Hands mux.HandleFunc to registerPLGRoutesWith, whose `internal` and
	// `serviceRoute` helpers carry the pattern literals and the guards.
	"registerPLGRoutes": true,
}

// routePatternRE recognises a mux pattern: a method, a space, a path.
var routePatternRE = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS) /`)

// registration is one route as the router source declares it.
type registration struct {
	Pattern string
	// Guards are the known wrapper names around the handler, outermost first.
	Guards []string
	Pos    string
}

// policyGuards returns the authorization guards among r.Guards.
func (r registration) policyGuards() []string {
	var out []string
	for _, g := range r.Guards {
		if _, ok := guardPolicies[g]; ok {
			out = append(out, g)
		}
	}
	return out
}

// parseServerPackage parses every non-test Go file of this package.
func parseServerPackage(t *testing.T) (*token.FileSet, []*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the package directory: %v", err)
	}
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		t.Fatal("found no Go files to parse")
	}
	return fset, files
}

// collectRegistrations reads every route registration in files. It returns the
// registrations it could read and a description of every one it could not: a
// caller must treat a non-empty second result as a failure, never skip it.
//
// The shapes it reads:
//
//   - mux.HandleFunc("GET /x", h) and mux.Handle("GET /x", h), on any
//     receiver, anywhere in a function body (including inside if blocks);
//   - the handler wrapped in any nesting of the known guards;
//   - a pattern that is a string constant, or a concatenation of literals and
//     string constants;
//   - a local helper closure that takes the pattern as its first parameter and
//     forwards it (the `internal` and `serviceRoute` helpers in plg_routes.go):
//     each call to the helper is a registration carrying the guards found in
//     the helper's body.
func collectRegistrations(fset *token.FileSet, files []*ast.File) (regs []registration, unreadable []string) {
	consts := stringConstants(files)
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			r, u := collectFromFunc(fset, fn, consts)
			regs = append(regs, r...)
			unreadable = append(unreadable, u...)
		}
	}
	return regs, unreadable
}

// stringConstants returns every constant in files whose value is a single
// string literal, by name. Local and package-level constants share one map: a
// name declared twice with different values is dropped, so a pattern built
// from it is reported as unreadable instead of resolved to the wrong value.
func stringConstants(files []*ast.File) map[string]string {
	out := map[string]string{}
	conflict := map[string]bool{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			gd, ok := n.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				return true
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err != nil {
						continue
					}
					if prev, seen := out[name.Name]; seen && prev != v {
						conflict[name.Name] = true
					}
					out[name.Name] = v
				}
			}
			return true
		})
	}
	for name := range conflict {
		delete(out, name)
	}
	return out
}

// resolveString evaluates e as a compile-time string, if it is one.
func resolveString(e ast.Expr, consts map[string]string) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(v.Value)
		return s, err == nil
	case *ast.Ident:
		s, ok := consts[v.Name]
		return s, ok
	case *ast.ParenExpr:
		return resolveString(v.X, consts)
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return "", false
		}
		l, ok := resolveString(v.X, consts)
		if !ok {
			return "", false
		}
		r, ok := resolveString(v.Y, consts)
		return l + r, ok
	}
	return "", false
}

// stringParams returns the names of fn's parameters declared as string.
func stringParams(ft *ast.FuncType) map[string]bool {
	out := map[string]bool{}
	if ft == nil || ft.Params == nil {
		return out
	}
	for _, field := range ft.Params.List {
		if id, ok := field.Type.(*ast.Ident); ok && id.Name == "string" {
			for _, n := range field.Names {
				out[n.Name] = true
			}
		}
	}
	return out
}

// guardsAround returns the known guard names wrapping a handler expression,
// outermost first. It stops at the first call that is not a known guard: that
// call builds the handler, it does not guard it.
func guardsAround(e ast.Expr) []string {
	var out []string
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return out
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok {
			return out
		}
		if _, policy := guardPolicies[id.Name]; !policy && !nonPolicyGuards[id.Name] {
			return out
		}
		out = append(out, id.Name)
		e = call.Args[len(call.Args)-1]
	}
}

// guardsCalledIn returns the known guards called anywhere in body, in source
// order. Used for a helper closure, whose guard sits inside a nested literal.
func guardsCalledIn(body ast.Node) []string {
	var out []string
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok {
			if _, policy := guardPolicies[id.Name]; policy || nonPolicyGuards[id.Name] {
				out = append(out, id.Name)
			}
		}
		return true
	})
	return out
}

// forwardsFirstParam reports whether lit passes its first string parameter on
// as the first argument of some call: the mark of a registration helper.
func forwardsFirstParam(lit *ast.FuncLit) bool {
	if lit.Type.Params == nil || len(lit.Type.Params.List) == 0 {
		return false
	}
	first := lit.Type.Params.List[0]
	id, ok := first.Type.(*ast.Ident)
	if !ok || id.Name != "string" || len(first.Names) == 0 {
		return false
	}
	param := first.Names[0].Name
	found := false
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		if arg, ok := call.Args[0].(*ast.Ident); ok && arg.Name == param {
			found = true
		}
		return true
	})
	return found
}

// collectFromFunc reads the registrations in one top-level function.
func collectFromFunc(fset *token.FileSet, fn *ast.FuncDecl, consts map[string]string) (regs []registration, unreadable []string) {
	// Pass 1: local registration helpers, by name, with the guards they apply.
	helpers := map[string][]string{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
			return true
		}
		name, ok := as.Lhs[0].(*ast.Ident)
		if !ok {
			return true
		}
		if lit, ok := as.Rhs[0].(*ast.FuncLit); ok && forwardsFirstParam(lit) {
			helpers[name.Name] = guardsCalledIn(lit.Body)
		}
		return true
	})

	// Pass 2: every call, with the string parameters in scope at that call.
	var walk func(n ast.Node, params map[string]bool)
	walk = func(n ast.Node, params map[string]bool) {
		ast.Inspect(n, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.FuncLit:
				inner := map[string]bool{}
				for k := range params {
					inner[k] = true
				}
				for k := range stringParams(v.Type) {
					inner[k] = true
				}
				walk(v.Body, inner)
				return false
			case *ast.CallExpr:
				if len(v.Args) == 0 {
					return true
				}
				pos := fset.Position(v.Pos()).String()
				pattern, resolved := resolveString(v.Args[0], consts)
				switch fun := v.Fun.(type) {
				case *ast.SelectorExpr:
					if fun.Sel.Name != "HandleFunc" && fun.Sel.Name != "Handle" {
						break
					}
					if len(v.Args) != 2 {
						unreadable = append(unreadable, fmt.Sprintf("%s: %s call with %d arguments", pos, fun.Sel.Name, len(v.Args)))
						return true
					}
					if resolved {
						regs = append(regs, registration{Pattern: pattern, Guards: guardsAround(v.Args[1]), Pos: pos})
						return true
					}
					if id, ok := v.Args[0].(*ast.Ident); ok && params[id.Name] && forwardingRegistrars[fn.Name.Name] {
						return true // read at the helper call that carries the literal
					}
					unreadable = append(unreadable, fmt.Sprintf(
						"%s: the pattern of this %s call is not a string literal or constant", pos, fun.Sel.Name))
					return true
				case *ast.Ident:
					if guards, ok := helpers[fun.Name]; ok {
						if id, isIdent := v.Args[0].(*ast.Ident); isIdent && params[id.Name] {
							return true // a helper forwarding to another helper
						}
						if !resolved {
							unreadable = append(unreadable, fmt.Sprintf(
								"%s: the pattern passed to helper %s is not a string literal or constant", pos, fun.Name))
							return true
						}
						regs = append(regs, registration{Pattern: pattern, Guards: guards, Pos: pos})
						return true
					}
				}
				// Anything else that is handed a mux pattern as its first
				// argument is a registration shape this parser does not know.
				if resolved && routePatternRE.MatchString(pattern) {
					unreadable = append(unreadable, fmt.Sprintf(
						"%s: %q is passed to a call the parser does not recognise as a registration", pos, pattern))
				}
			}
			return true
		})
	}
	walk(fn.Body, stringParams(fn.Type))
	return regs, unreadable
}

// registeredRoutePolicies returns the guards of every registered pattern. A
// pattern registered more than once (GET /health is on both listeners) must
// carry the same guards each time.
func registeredRoutePolicies(t *testing.T) map[string]registration {
	t.Helper()
	fset, files := parseServerPackage(t)
	regs, unreadable := collectRegistrations(fset, files)
	if len(unreadable) > 0 {
		sort.Strings(unreadable)
		t.Fatalf("route registrations the policy test cannot read:\n  %s\n\n"+
			"Write the pattern as a string literal at the registration, or teach collectRegistrations the new shape. "+
			"A registration the test cannot read has no checked policy.",
			strings.Join(unreadable, "\n  "))
	}
	if len(regs) == 0 {
		t.Fatal("parsed no route registrations; the parser is broken, not the routes")
	}
	out := map[string]registration{}
	for _, r := range regs {
		if !routePatternRE.MatchString(r.Pattern) {
			t.Errorf("%s: pattern %q is not of the form \"METHOD /path\"", r.Pos, r.Pattern)
			continue
		}
		if prev, seen := out[r.Pattern]; seen {
			if strings.Join(prev.policyGuards(), ",") != strings.Join(r.policyGuards(), ",") {
				t.Errorf("%q is registered at %s and at %s with different guards (%v and %v); one declaration cannot describe both",
					r.Pattern, prev.Pos, r.Pos, prev.policyGuards(), r.policyGuards())
			}
			continue
		}
		out[r.Pattern] = r
	}
	return out
}

// declaredRoutePolicies merges the per-family tables, failing on a pattern
// declared in more than one of them.
func declaredRoutePolicies(t *testing.T) map[string]routePolicyEntry {
	t.Helper()
	out := map[string]routePolicyEntry{}
	for _, table := range routePolicyTables {
		for pattern, entry := range table {
			if _, dup := out[pattern]; dup {
				t.Errorf("%q is declared in more than one route policy table", pattern)
			}
			out[pattern] = entry
		}
	}
	return out
}

// TestRoutePolicyRegistry holds the router and the registry together: every
// registered route declares a policy, no declaration outlives its route, and a
// declaration never disagrees with the guard the router applies.
func TestRoutePolicyRegistry(t *testing.T) {
	registered := registeredRoutePolicies(t)
	declared := declaredRoutePolicies(t)

	var undeclared, stale, mismatched, incomplete []string
	for pattern, reg := range registered {
		entry, ok := declared[pattern]
		if !ok {
			undeclared = append(undeclared, fmt.Sprintf("%q (%s)", pattern, reg.Pos))
			continue
		}
		guards := reg.policyGuards()
		switch {
		case len(guards) > 1:
			mismatched = append(mismatched, fmt.Sprintf("%q is wrapped in more than one authorization guard %v; the registry has no policy for that", pattern, guards))
		case len(guards) == 1:
			if want := guardPolicies[guards[0]]; entry.Policy != want {
				mismatched = append(mismatched, fmt.Sprintf("%q is wrapped in %s, so it must be declared %s, not %s", pattern, guards[0], want, entry.Policy))
			}
		default:
			switch entry.Policy {
			case PolicyService, PolicyInternal, PolicyProjectMember:
				mismatched = append(mismatched, fmt.Sprintf(
					"%q is declared %s but the router wraps it in no authorization guard; "+
						"add the guard, or declare what the route relies on (PolicyScoped, PolicyServiceChecked or PolicyPublic)", pattern, entry.Policy))
			}
		}
	}
	unclassified := 0
	for pattern, entry := range declared {
		if _, ok := registered[pattern]; !ok {
			stale = append(stale, strconv.Quote(pattern))
		}
		switch entry.Policy {
		case PolicyService, PolicyInternal, PolicyProjectMember, PolicyScoped:
		case PolicyServiceChecked:
			if strings.TrimSpace(entry.Note) == "" {
				incomplete = append(incomplete, fmt.Sprintf("%q is PolicyServiceChecked and needs a note naming the check", pattern))
			}
		case PolicyPublic:
			if strings.TrimSpace(entry.Note) == "" {
				incomplete = append(incomplete, fmt.Sprintf("%q is PolicyPublic and needs a note saying what, if anything, authenticates the request", pattern))
			}
		case PolicyUnclassified:
			unclassified++
		default:
			incomplete = append(incomplete, fmt.Sprintf("%q has no valid Policy set", pattern))
		}
	}

	report := func(list []string, format string) {
		if len(list) == 0 {
			return
		}
		sort.Strings(list)
		t.Errorf(format, strings.Join(list, "\n  "))
	}
	report(undeclared, "routes registered without a declared policy:\n  %s\n\n"+
		"Add each pattern to the route policy table of its family (route_policy_*.go). See ROUTE_POLICY.md.")
	report(stale, "route policy entries that match no registered route:\n  %s\n\n"+
		"The route was removed or its pattern changed. Remove or rename the entry.")
	report(mismatched, "route policy declarations that disagree with the router:\n  %s")
	report(incomplete, "incomplete route policy entries:\n  %s")

	if unclassified > maxUnclassifiedRoutes {
		t.Errorf("%d routes are declared PolicyUnclassified; the ceiling is %d.\n"+
			"A new route must declare a real policy: classify the route you added instead of raising maxUnclassifiedRoutes. "+
			"See ROUTE_POLICY.md.", unclassified, maxUnclassifiedRoutes)
	}
	if unclassified < maxUnclassifiedRoutes {
		t.Errorf("%d routes are declared PolicyUnclassified, below the ceiling of %d. "+
			"Lower maxUnclassifiedRoutes to %d so the count cannot grow back.", unclassified, maxUnclassifiedRoutes, unclassified)
	}
}

// parseSnippet parses src as one file of a package, for the parser tests.
func parseSnippet(t *testing.T, src string) (*token.FileSet, []*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "snippet.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse snippet: %v", err)
	}
	return fset, []*ast.File{f}
}

// TestRoutePolicyRegistry_ParserReadsTheHelperShapes pins the registrations
// that are not written as a literal at the mux call: the PLG routes, which go
// through local helpers. If that file changes shape, this fails before the
// main test can silently lose its routes.
func TestRoutePolicyRegistry_ParserReadsTheHelperShapes(t *testing.T) {
	registered := registeredRoutePolicies(t)
	for pattern, wantGuard := range map[string]string{
		"GET /plg/products":              "internalOnly",
		"POST /plg/registrations/ingest": "serviceOnly",
	} {
		reg, ok := registered[pattern]
		if !ok {
			t.Errorf("%q was not collected", pattern)
			continue
		}
		if got := reg.policyGuards(); len(got) != 1 || got[0] != wantGuard {
			t.Errorf("%q: collected guards %v, want [%s]", pattern, got, wantGuard)
		}
	}
}

// TestCollectRegistrations_Shapes exercises the parser on each shape it claims
// to read, and on shapes it must refuse.
func TestCollectRegistrations_Shapes(t *testing.T) {
	const src = `package server

const prefix = "/things"

func build(mux *http.ServeMux, on bool) {
	const local = "GET " + "/local"
	mux.HandleFunc("GET /plain", h.Plain)
	mux.Handle("GET /handle", h)
	mux.HandleFunc("GET /internal", internalOnly(accessSvc, h.Internal))
	mux.HandleFunc("GET /service", serviceOnly(accessSvc, h.Service))
	mux.HandleFunc("GET /member", projectMemberOnly(accessSvc, h.Member))
	mux.HandleFunc("GET /nested", guardCaseID(internalOnly(accessSvc, h.Nested)))
	mux.HandleFunc("GET /built", internalOnly(accessSvc, newHandler(svc).Get))
	mux.HandleFunc("GET " + prefix + "/{id}", h.Const)
	if on {
		if on {
			mux.HandleFunc("GET /conditional", serviceOnly(accessSvc, h.Conditional))
		}
	}
	guarded := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, internalOnly(accessSvc, h))
	}
	guarded("GET /helper", h.Helper)
}
`
	fset, files := parseSnippet(t, src)
	regs, unreadable := collectRegistrations(fset, files)
	// The helper's own mux call forwards a parameter and "build" is not a
	// declared forwarding registrar, so it is reported: that is the refusal
	// asserted below. Everything else must be read.
	got := map[string]string{}
	for _, r := range regs {
		got[r.Pattern] = strings.Join(r.Guards, ">")
	}
	want := map[string]string{
		"GET /plain":       "",
		"GET /handle":      "",
		"GET /internal":    "internalOnly",
		"GET /service":     "serviceOnly",
		"GET /member":      "projectMemberOnly",
		"GET /nested":      "guardCaseID>internalOnly",
		"GET /built":       "internalOnly",
		"GET /things/{id}": "",
		"GET /conditional": "serviceOnly",
		"GET /helper":      "internalOnly",
	}
	for pattern, guards := range want {
		g, ok := got[pattern]
		if !ok {
			t.Errorf("%q was not collected", pattern)
		} else if g != guards {
			t.Errorf("%q: guards %q, want %q", pattern, g, guards)
		}
	}
	if len(got) != len(want) {
		t.Errorf("collected %d patterns, want %d: %v", len(got), len(want), got)
	}
	if len(unreadable) != 1 || !strings.Contains(unreadable[0], "not a string literal or constant") {
		t.Errorf("want exactly the helper's forwarding mux call reported as unreadable, got %v", unreadable)
	}

	for name, body := range map[string]string{
		"a pattern from a variable":     `mux.HandleFunc(pattern, h.X)`,
		"a pattern from a struct field": `for _, r := range routes { mux.HandleFunc(r.Pattern, r.Handler) }`,
		"an unknown registration call":  `register("GET /unknown", h.X)`,
		"a pattern built at run time":   `mux.HandleFunc(fmt.Sprintf("GET /%s", name), h.X)`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			fset, files := parseSnippet(t, "package server\n\nfunc build() {\n"+body+"\n}\n")
			_, unreadable := collectRegistrations(fset, files)
			if len(unreadable) == 0 {
				t.Error("the parser accepted a registration it cannot read")
			}
		})
	}
}
