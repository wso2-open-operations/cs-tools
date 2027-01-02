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
const maxUnclassifiedRoutes = 71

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
//     each call to the helper is a registration carrying the helper's guards.
//     helperGuards lists the bodies a helper may have.
//
// A registration function (a mux method, a helper, or a function parameter that
// takes a pattern) may only be called. Stored or passed on, it could register a
// route under another name, so that is reported too.
func collectRegistrations(fset *token.FileSet, files []*ast.File) (regs []registration, unreadable []string) {
	consts, ambiguous := stringConstants(files)
	for guard := range guardPolicies {
		if ambiguous[guard] {
			unreadable = append(unreadable, fmt.Sprintf("%s is also declared as a variable or parameter, so a call to it may not be the guard", guard))
		}
	}
	types := namedTypes(files)
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				unreadable = append(unreadable, packageLevelRegistrations(fset, decl, types)...)
				continue
			}
			if fn.Body == nil {
				continue
			}
			r, u := collectFromFunc(fset, fn, consts, types)
			regs = append(regs, r...)
			unreadable = append(unreadable, u...)
		}
	}
	return regs, unreadable
}

// stringConstants returns the constants in files whose value is a single string
// literal, by name. The lookup ignores scope, so a name is kept only when it
// has one possible meaning: a name also declared as another value, an
// expression, a variable or a parameter anywhere in files is dropped, and a
// pattern built from it is reported as unreadable instead of resolved wrongly.
// The second result holds the names dropped.
func stringConstants(files []*ast.File) (out map[string]string, ambiguous map[string]bool) {
	out = map[string]string{}
	ambiguous = map[string]bool{}
	drop := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok {
			ambiguous[id.Name] = true
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.GenDecl:
				for _, spec := range v.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, name := range vs.Names {
						value, literal := "", false
						if v.Tok == token.CONST && i < len(vs.Values) {
							if lit, ok := vs.Values[i].(*ast.BasicLit); ok {
								value, literal = resolveString(lit, nil)
							}
						}
						if prev, seen := out[name.Name]; !literal || (seen && prev != value) {
							ambiguous[name.Name] = true
							continue
						}
						out[name.Name] = value
					}
				}
			case *ast.AssignStmt:
				if v.Tok == token.DEFINE {
					for _, e := range v.Lhs {
						drop(e)
					}
				}
			case *ast.RangeStmt:
				if v.Tok == token.DEFINE {
					drop(v.Key)
					drop(v.Value)
				}
			case *ast.FuncDecl:
				if v.Recv != nil {
					dropFields(v.Recv, ambiguous)
				}
			case *ast.FuncType:
				dropFields(v.Params, ambiguous)
				dropFields(v.Results, ambiguous)
			}
			return true
		})
	}
	for name := range ambiguous {
		delete(out, name)
	}
	return out, ambiguous
}

// dropFields marks the names declared in a parameter, result or receiver list.
func dropFields(list *ast.FieldList, ambiguous map[string]bool) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		for _, name := range field.Names {
			ambiguous[name.Name] = true
		}
	}
}

// namedTypes returns the types declared in files, by name.
func namedTypes(files []*ast.File) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if ts, ok := n.(*ast.TypeSpec); ok {
				out[ts.Name.Name] = ts.Type
			}
			return true
		})
	}
	return out
}

// underlying follows the named types in e to the type they stand for.
func underlying(e ast.Expr, types map[string]ast.Expr) ast.Expr {
	for range len(types) + 1 {
		if p, ok := e.(*ast.ParenExpr); ok {
			e = p.X
			continue
		}
		id, ok := e.(*ast.Ident)
		if !ok || types[id.Name] == nil {
			break
		}
		e = types[id.Name]
	}
	return e
}

// isMuxMethod reports whether sel names a method that registers a route.
func isMuxMethod(sel *ast.SelectorExpr) bool {
	return sel.Sel.Name == "HandleFunc" || sel.Sel.Name == "Handle"
}

// packageLevelRegistrations reports every registration written in a declaration
// outside a function, such as a closure held in a package variable. None is
// read: routes are registered in functions.
func packageLevelRegistrations(fset *token.FileSet, decl ast.Decl, types map[string]ast.Expr) (unreadable []string) {
	ast.Inspect(decl, func(n ast.Node) bool {
		registers := false
		switch v := n.(type) {
		case *ast.SelectorExpr:
			registers = isMuxMethod(v)
		case *ast.FuncLit:
			registers = len(patternFuncParams(v.Type, types)) > 0
		}
		if registers {
			unreadable = append(unreadable, fmt.Sprintf("%s: a route is registered outside a function", fset.Position(n.Pos())))
		}
		return true
	})
	return unreadable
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
// outermost first, and the expression they wrap. It stops at the first call
// that is not a known guard: that call builds the handler, it does not guard it.
func guardsAround(e ast.Expr) (guards []string, handler ast.Expr) {
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return guards, e
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok {
			return guards, e
		}
		if _, policy := guardPolicies[id.Name]; !policy && !nonPolicyGuards[id.Name] {
			return guards, e
		}
		guards = append(guards, id.Name)
		e = call.Args[len(call.Args)-1]
	}
}

// paramNames returns the parameter names of ft in order.
func paramNames(ft *ast.FuncType) []string {
	var out []string
	if ft.Params == nil {
		return nil
	}
	for _, field := range ft.Params.List {
		for _, name := range field.Names {
			out = append(out, name.Name)
		}
	}
	return out
}

// isName reports whether e is the identifier name.
func isName(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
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

// onlyCall returns the call that is the whole body of lit, or nil when the body
// does anything else. A body that branches could treat one pattern differently,
// which reading it once for every pattern would miss.
func onlyCall(lit *ast.FuncLit) *ast.CallExpr {
	if lit == nil || len(lit.Body.List) != 1 {
		return nil
	}
	stmt, ok := lit.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, _ := stmt.X.(*ast.CallExpr)
	return call
}

// appliesForwardedGuard reports whether lit is exactly
//
//	func(pattern string, guard routeGuard, h http.HandlerFunc) {
//		mux.HandleFunc(pattern, guard(h))
//	}
//
// with call as its mux call. The helpers that call lit say which guard a route
// has; this is what makes that guard the one the mux gets.
func appliesForwardedGuard(lit *ast.FuncLit, call *ast.CallExpr) bool {
	if onlyCall(lit) != call || len(call.Args) != 2 {
		return false
	}
	names := paramNames(lit.Type)
	wrapped, ok := call.Args[1].(*ast.CallExpr)
	return ok && len(names) == 3 && len(wrapped.Args) == 1 &&
		isName(call.Args[0], names[0]) && isName(wrapped.Fun, names[1]) && isName(wrapped.Args[0], names[2])
}

// helperGuards returns the guards a registration helper applies, and false
// unless lit takes (pattern, h) and its whole body is one of
//
//	mux.HandleFunc(pattern, guard(access, h))
//	handle(pattern, func(next http.HandlerFunc) http.HandlerFunc { return guard(access, next) }, h)
//
// where guard is any nesting of the known guards, or none, and handle is one of
// registrars. Anything else could leave out the guard, or the route, for some
// patterns. That includes a helper that calls another helper.
func helperGuards(lit *ast.FuncLit, registrars map[string]bool) ([]string, bool) {
	call, names := onlyCall(lit), paramNames(lit.Type)
	if call == nil || len(names) != 2 || len(call.Args) < 2 || !isName(call.Args[0], names[0]) {
		return nil, false
	}
	if len(call.Args) == 2 {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		guards, inner := guardsAround(call.Args[1])
		return guards, ok && isMuxMethod(sel) && isName(inner, names[1])
	}
	if id, ok := call.Fun.(*ast.Ident); !ok || !registrars[id.Name] {
		return nil, false
	}
	callback, ok := call.Args[1].(*ast.FuncLit)
	if !ok || len(call.Args) != 3 || !isName(call.Args[2], names[1]) || len(callback.Body.List) != 1 {
		return nil, false
	}
	ret, ok := callback.Body.List[0].(*ast.ReturnStmt)
	next := paramNames(callback.Type)
	if !ok || len(ret.Results) != 1 || len(next) != 1 {
		return nil, false
	}
	guards, inner := guardsAround(ret.Results[0])
	return guards, isName(inner, next[0])
}

// patternFuncParams returns the names of ft's parameters that are functions
// taking a string first: a registrar handed in, such as `handle`.
func patternFuncParams(ft *ast.FuncType, types map[string]ast.Expr) map[string]bool {
	out := map[string]bool{}
	if ft.Params == nil {
		return out
	}
	for _, field := range ft.Params.List {
		f, ok := underlying(field.Type, types).(*ast.FuncType)
		if !ok || f.Params == nil || len(f.Params.List) == 0 || !isName(underlying(f.Params.List[0].Type, types), "string") {
			continue
		}
		for _, name := range field.Names {
			out[name.Name] = true
		}
	}
	return out
}

// registrationHelper is a local closure that registers the pattern it is given.
type registrationHelper struct {
	guards []string
	// readable is false when helperGuards does not know the body, or the name
	// is assigned more than once.
	readable bool
}

// collectFromFunc reads the registrations in one top-level function.
func collectFromFunc(fset *token.FileSet, fn *ast.FuncDecl, consts map[string]string, types map[string]ast.Expr) (regs []registration, unreadable []string) {
	// Pass 1: local registration helpers, by name, with the guards they apply.
	helpers := map[string]registrationHelper{}
	registrars := patternFuncParams(fn.Type, types)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			for name := range patternFuncParams(lit.Type, types) {
				registrars[name] = true
			}
		}
		return true
	})
	// The identifiers and selectors that are allowed where they stand.
	allowed := map[ast.Node]bool{}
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
			guards, readable := helperGuards(lit, registrars)
			if readable {
				allowed[onlyCall(lit).Fun] = true
			}
			_, again := helpers[name.Name]
			helpers[name.Name] = registrationHelper{guards: guards, readable: readable && !again}
			allowed[name] = true
		}
		return true
	})

	// Pass 2: every call, with the string parameters in scope at that call.
	// enclosing is the function literal the call is written in, if any.
	var walk func(n ast.Node, params map[string]bool, enclosing *ast.FuncLit)
	walk = func(n ast.Node, params map[string]bool, enclosing *ast.FuncLit) {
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
				walk(v.Body, inner, v)
				return false
			case *ast.SelectorExpr:
				allowed[v.Sel] = true // a field or method, not one of the names below
				if isMuxMethod(v) && !allowed[v] {
					unreadable = append(unreadable, fmt.Sprintf("%s: %s is used without being called", fset.Position(v.Pos()), v.Sel.Name))
				}
			case *ast.Ident:
				if _, helper := helpers[v.Name]; (helper || registrars[v.Name]) && !allowed[v] {
					unreadable = append(unreadable, fmt.Sprintf(
						"%s: %s registers routes and is used in a way the parser does not read", fset.Position(v.Pos()), v.Name))
				}
			case *ast.CallExpr:
				if id, ok := v.Fun.(*ast.Ident); !ok || !registrars[id.Name] {
					allowed[v.Fun] = true
				}
				if len(v.Args) == 0 {
					return true
				}
				pos := fset.Position(v.Pos()).String()
				pattern, resolved := resolveString(v.Args[0], consts)
				switch fun := v.Fun.(type) {
				case *ast.SelectorExpr:
					if !isMuxMethod(fun) {
						break
					}
					if len(v.Args) != 2 {
						unreadable = append(unreadable, fmt.Sprintf("%s: %s call with %d arguments", pos, fun.Sel.Name, len(v.Args)))
						return true
					}
					if resolved {
						guards, h := guardsAround(v.Args[1])
						allowed[h] = true // the handler itself may be a method named Handle
						regs = append(regs, registration{Pattern: pattern, Guards: guards, Pos: pos})
						return true
					}
					if id, ok := v.Args[0].(*ast.Ident); ok && params[id.Name] && forwardingRegistrars[fn.Name.Name] {
						if !appliesForwardedGuard(enclosing, v) {
							unreadable = append(unreadable, fmt.Sprintf(
								"%s: %s must do nothing but register the pattern with the guard it is given, guard(h)", pos, fn.Name.Name))
						}
						return true // read at the helper call that carries the literal
					}
					unreadable = append(unreadable, fmt.Sprintf(
						"%s: the pattern of this %s call is not a string literal or constant", pos, fun.Sel.Name))
					return true
				case *ast.Ident:
					if helper, ok := helpers[fun.Name]; ok {
						if !resolved {
							unreadable = append(unreadable, fmt.Sprintf(
								"%s: the pattern passed to helper %s is not a string literal or constant", pos, fun.Name))
							return true
						}
						if !helper.readable {
							unreadable = append(unreadable, fmt.Sprintf(
								"%s: helper %s has a body the parser does not know, so its guard may not apply to %q", pos, fun.Name, pattern))
							return true
						}
						regs = append(regs, registration{Pattern: pattern, Guards: helper.guards, Pos: pos})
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
	walk(fn.Body, stringParams(fn.Type), nil)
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
	mux.HandleFunc("GET /method", h.Handle)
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
		"GET /method":      "",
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
		"a constant shadowed by a constant expression": `const p = "GET /health"
			{
				const p = "GET " + "/new"
				mux.HandleFunc(p, h.X)
			}`,
		"a constant shadowed by a variable": `const p = "GET /health"
			{
				p := newPattern()
				mux.HandleFunc(p, h.X)
			}`,
		"a constant shadowed by a parameter": `const p = "GET /health"
			each(func(p string) { mux.HandleFunc(p, h.X) })`,
		"a helper that treats one pattern differently": `guarded := func(pattern string, h http.HandlerFunc) {
				if pattern == "GET /open" {
					handle(pattern, open, h)
					return
				}
				handle(pattern, internalGuard(internalOnly), h)
			}
			guarded("GET /open", h.X)`,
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

// TestCollectRegistrations_ForwardingAdapter checks that a forwarding registrar
// is accepted only while it gives the mux the guard it was handed.
func TestCollectRegistrations_ForwardingAdapter(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		read bool
	}{
		"applies the guard": {`mux.HandleFunc(pattern, guard(h))`, true},
		"drops the guard":   {`mux.HandleFunc(pattern, h)`, false},
		"drops the guard for one pattern": {`if pattern == "GET /plg/products" {
				mux.HandleFunc(pattern, h)
				return
			}
			mux.HandleFunc(pattern, guard(h))`, false},
		"replaces the guard": {`guard = open
			mux.HandleFunc(pattern, guard(h))`, false},
		"applies something else": {`mux.HandleFunc(pattern, open(h))`, false},
	} {
		t.Run(name, func(t *testing.T) {
			fset, files := parseSnippet(t, `package server

func registerPLGRoutes(mux *http.ServeMux) {
	registerPLGRoutesWith(func(pattern string, guard routeGuard, h http.HandlerFunc) {
		`+tc.body+`
	})
}
`)
			if _, unreadable := collectRegistrations(fset, files); (len(unreadable) == 0) != tc.read {
				t.Errorf("unreadable = %v, want read = %v", unreadable, tc.read)
			}
		})
	}
}

// TestCollectRegistrations_ForwardedRegistrar checks the helpers that register
// through a function they are handed, in the shape of registerPLGRoutesWith.
func TestCollectRegistrations_ForwardedRegistrar(t *testing.T) {
	const internal = `internal := func(pattern string, h http.HandlerFunc) {
			handle(pattern, func(next http.HandlerFunc) http.HandlerFunc { return internalOnly(access, next) }, h)
		}
		`
	for name, tc := range map[string]struct {
		body string
		read bool
	}{
		"a helper with its guard": {internal + `internal("GET /x", h.X)`, true},
		"a callback that returns the bare handler on one branch": {`internal := func(pattern string, h http.HandlerFunc) {
			handle(pattern, func(next http.HandlerFunc) http.HandlerFunc {
				if open {
					return next
				}
				return internalOnly(access, next)
			}, h)
		}
		internal("GET /x", h.X)`, false},
		"a callback that guards another handler": {`internal := func(pattern string, h http.HandlerFunc) {
			handle(pattern, func(next http.HandlerFunc) http.HandlerFunc { return internalOnly(access, other) }, h)
		}
		internal("GET /x", h.X)`, false},
		"a variable pattern given to the registrar": {`p := "GET /x"
		handle(p, func(next http.HandlerFunc) http.HandlerFunc { return internalOnly(access, next) }, h.X)`, false},
		"a literal pattern given to the registrar": {`handle("GET /x", guard, h.X)`, false},
		"the registrar under another name": {`other := handle
		other(p, guard, h.X)`, false},
		"a helper under another name": {internal + `other := internal
		other(p, h.X)`, false},
		"a helper assigned again": {internal + `internal = func(pattern string, h http.HandlerFunc) {
			handle(pattern, func(next http.HandlerFunc) http.HandlerFunc { return next }, h)
		}
		internal("GET /x", h.X)`, false},
		"a mux method under another name": {`other := mux.HandleFunc
		other(p, h.X)`, false},
		"a helper that registers nothing": {`internal := func(pattern string, h http.HandlerFunc) {
			discard(pattern, func(next http.HandlerFunc) http.HandlerFunc { return internalOnly(access, next) }, h)
		}
		internal("GET /x", h.X)`, false},
		"a helper that calls a helper": {internal + `outer := func(pattern string, h http.HandlerFunc) {
			internal(pattern, h)
		}
		outer("GET /x", h.X)`, false},
		"a helper called in a loop over patterns": {internal + `each(func(p string) { internal(p, h.X) })`, false},
		"a guard name declared again": {internal + `internalOnly := open
		internal("GET /x", h.X)`, false},
	} {
		t.Run(name, func(t *testing.T) {
			fset, files := parseSnippet(t, `package server

func registerWith(handle func(pattern string, guard routeGuard, h http.HandlerFunc)) {
		`+tc.body+`
}
`)
			regs, unreadable := collectRegistrations(fset, files)
			if (len(unreadable) == 0) != tc.read {
				t.Errorf("unreadable = %v, want read = %v", unreadable, tc.read)
			}
			if tc.read && (len(regs) != 1 || strings.Join(regs[0].Guards, ",") != "internalOnly") {
				t.Errorf("registrations = %v, want one guarded by internalOnly", regs)
			}
		})
	}
}

// TestCollectRegistrations_OutsideTheKnownPlaces covers a registration in a
// package variable and a registrar whose function type has a name.
func TestCollectRegistrations_OutsideTheKnownPlaces(t *testing.T) {
	for name, src := range map[string]string{
		"a closure in a package variable": `var register = func(mux *http.ServeMux) {
	mux.HandleFunc("GET /x", h.X)
}`,
		"a registrar closure in a package variable": `var register = func(handle func(string, http.HandlerFunc)) {
	handle(pattern, h.X)
}`,
		"a registrar with a named type": `type registrar func(string, routeGuard, http.HandlerFunc)

func registerWith(handle registrar) {
	p := "GET /x"
	handle(p, guard, h.X)
}`,
		"a registrar with an alias of a named type": `type registrar func(string, routeGuard, http.HandlerFunc)
type alias = registrar

func registerWith(handle alias) {
	p := "GET /x"
	handle(p, guard, h.X)
}`,
	} {
		t.Run(name, func(t *testing.T) {
			fset, files := parseSnippet(t, "package server\n\n"+src+"\n")
			if _, unreadable := collectRegistrations(fset, files); len(unreadable) == 0 {
				t.Error("the parser accepted a registration it cannot read")
			}
		})
	}
}
