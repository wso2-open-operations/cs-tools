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
	"fmt"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// caseFieldSet is the set of case-search fields that can appear both at the top
// level of a search and inside an anyOf branch. One builder (caseFieldPredicates)
// turns it into SQL, so the two places cannot drift apart -- an earlier state
// filter fixed in one and not the other is what this exists to prevent.
type caseFieldSet struct {
	Types            []string
	ProjectIDs       []string
	AccountIDs       []string
	DeploymentIDs    []string
	AssignedUserIDs  []string
	States           []domain.CaseState
	Severities       []domain.CaseSeverity
	IssueTypes       []domain.CaseIssueType
	EngagementTypes  []domain.EngagementType
	SalesRegions     []string
	WorkStates       []domain.CaseWorkState
	EscalationLevels []string
	Tags             []string
	ExcludeTags      []string

	// SeverityColumn is the severity column expression the Severities filter
	// matches (see severityColumnFor): "c.severity" when empty. It includes a
	// service request's severity only for a caller allowed to see it.
	SeverityColumn string

	// DefaultTypes limits an empty Types to the five case-like work-item types.
	// True for the top-level search, so it never returns change requests or
	// incidents; false inside an anyOf branch, where "no type" means no
	// constraint from that branch.
	DefaultTypes bool
}

// escalationEnumLabels maps escalationLevel filter ids ("0".."5") to
// case_escalation_level_enum labels ("EL0".."EL5"). Anything else is a
// validation error: an unknown id would otherwise reach the database as an
// invalid enum value and surface as a 500.
func escalationEnumLabels(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if len(id) != 1 || id[0] < '0' || id[0] > '5' {
			return nil, &apierror.ValidationError{Msg: "escalationLevel contains invalid value: " + id + " (expected 0-5)"}
		}
		out = append(out, "EL"+id)
	}
	return out, nil
}

// caseLikeStateLookupTables lists, for each of validCaseType's five
// case-like values, the per-type SQL that selects the ids of that type's
// rows matching a bound ANY() state list -- announcement's branch applies
// the same CLOSE->CLOSED normalization caseLikeStateColumn itself applies
// (see that const's own doc comment), so the two can never disagree on what
// "closed" means for an announcement row.
//
// This exists to avoid evaluating caseLikeStateColumn's five-way COALESCE
// as a post-join Filter, which real production-volume testing confirmed
// costs the most database time of any query this service runs, by far: the
// COALESCE is a runtime expression over five LEFT-joined tables, not a
// column, so it can never be served by any index, and every row
// caseSearchJoins admits has to be joined to all five extension tables
// before it can even be evaluated. Every dashboard widget's case search is,
// in practice, exactly a {field:"type"} filter alongside a {field:"state"}
// one -- so looking the matching ids up once, in just the type(s) actually
// requested, skips the other four extension-table joins entirely for the
// common case, instead of joining everything and filtering after.
//
// The gain is that single pass over one table, not a state index. These tables
// are under row-level security and enum equality is not leakproof, so for the
// service's own role the state condition runs as a filter after the policy and
// idx_case_state can never serve it as an index condition. The pass is cheap
// only for an internal caller, whose policy is decided once. For a scoped caller
// the policy probes work_item for every row of the table: see
// caseLikeStatePredicate, which does not use the lookup for them.
//
// Known, accepted divergence from the COALESCE it replaces: a work_item row
// whose own `type` column disagrees with which extension table actually
// holds its data (a pre-existing, rare sync/data-quality issue -- confirmed
// live) is found by the old COALESCE regardless of its declared type,
// because that approach blindly joins and checks all five tables for every
// row. This lookup trusts wi.type and only checks that type's own table, so
// it diverges from the COALESCE both ways for such a row: negate=false
// (the `in` filter) misses it when the caller narrows Types to something
// other than the table the row's data actually lives in, and negate=true
// (the `notIn` filter) wrongly keeps it for the mirror-image reason -- its
// declared type's own table has no row to find, so this lookup can never
// see the state that should have excluded it. Verified end-to-end against a
// wide range of real dashboard filter combinations: this was the only
// source of divergence found, and only for rows already affected by that
// pre-existing issue. Deliberately not fixed by also checking the other
// four tables regardless of Types -- that would reproduce the exact cost
// this function exists to
// avoid, to compensate for a sync-side bug that belongs in the data, not in
// every case search query from here on.
//
// The four enum-typed branches compare the state column itself, not
// state::TEXT, which saves a cast per row. It lets a role that bypasses
// row-level security use the state index too, but not the service's own role
// (see above), so a plan captured as a superuser does not show what the service
// gets. The bound list stays text[] and is turned into the table's own enum by
// keeping only the labels that enum has (caseLikeEnumStateList), so a label
// the enum does not know matches nothing, as the text comparison did, rather
// than failing the whole query the way a direct ::case_state_enum[] cast
// would. Announcement keeps the text comparison: its CLOSE->CLOSED
// normalization needs it.
var caseLikeStateLookupTables = map[string]string{
	"case":                     `SELECT id FROM "case" WHERE state = ANY(` + caseLikeEnumStateList("case_state_enum") + `)`,
	"engagement":               `SELECT id FROM engagement WHERE state = ANY(` + caseLikeEnumStateList("engagement_state_enum") + `)`,
	"service_request":          `SELECT id FROM service_request WHERE state = ANY(` + caseLikeEnumStateList("service_request_state_enum") + `)`,
	"security_report_analysis": `SELECT id FROM security_report_analysis WHERE state = ANY(` + caseLikeEnumStateList("security_report_analysis_state_enum") + `)`,
	"announcement":             `SELECT id FROM announcement WHERE (CASE WHEN state::TEXT = 'CLOSE' THEN 'CLOSED' ELSE state::TEXT END) = ANY(%[1]s)`,
	// product_discussion is not a case-like type and is deliberately absent from
	// caseLikeStateLookupAllTypes; it is reachable only when named explicitly.
	"product_discussion": `SELECT pdwi.id FROM work_item pdwi LEFT JOIN github_issue_link pdg ON pdg.work_item_id = pdwi.id
	WHERE pdwi.type = 'PRODUCT_DISCUSSION'
	  AND (CASE WHEN ` + productDiscussionEffectiveOpenSQL("pdwi", "pdg") + ` THEN 'OPEN' ELSE 'CLOSED' END) = ANY(%[1]s)`,
}

// caseLikeEnumStateList returns the SQL for an array of enumType holding the
// labels of the bound text[] (the %[1]s placeholder) that enumType has, in
// enum order. Unknown labels are dropped instead of raising "invalid input
// value for enum".
func caseLikeEnumStateList(enumType string) string {
	return `ARRAY(SELECT s FROM unnest(enum_range(NULL::` + enumType + `)) s WHERE s::TEXT = ANY(%[1]s))`
}

// caseLikeStateLookupAllTypes is every type caseLikeStateLookupTables covers,
// in a fixed order -- the scope used whenever the caller names no type
// filter of its own, so the lookup still covers exactly what
// caseLikeStateColumn's COALESCE always implicitly covers (any of the five).
var caseLikeStateLookupAllTypes = []string{"case", "engagement", "service_request", "security_report_analysis", "announcement"}

// caseLikeStateLookupClause renders a "wi.id = ANY(ARRAY(...))" (or, when
// negate, a "NOT EXISTS (... WHERE excluded.id = wi.id)") predicate equivalent to filtering
// caseLikeStateColumn against the bound parameter at placeholder (e.g.
// "$3::text[]"), as a UNION ALL of per-type id lookups scoped to types --
// every case-like type when types is empty (the DefaultTypes case, or an
// anyOf branch that names no type of its own, same as the COALESCE it
// replaces). A type not in caseLikeStateLookupTables (reachable only from an
// anyOf branch naming a non-case-like type, e.g. "incident") contributes no
// branch: such a row can never have a case-like state at all, exactly how
// the COALESCE already treats it (every one of the five joins is NULL for
// it). If no requested type is case-like, the predicate degrades to the same
// answer the COALESCE already gives in that situation -- FALSE for "in" (can
// never match), TRUE for "not in" (always satisfies an exclusion it has no
// state to violate) -- rather than emitting invalid empty SQL.
//
// Wrapped in ARRAY(...) rather than used as a bare "wi.id [NOT ]IN (...)"
// subquery: confirmed against real production-volume data that the ARRAY
// form evaluates the UNION ALL exactly once (an upfront, independent
// computation) and then probes work_item's own primary key per element,
// while a bare IN/NOT IN subquery here is prone to being planned as a join
// against the subquery's result set instead -- which, combined with this
// schema's row-level-security predicates layered onto every table, measured
// meaningfully slower than the ARRAY form for the same result.
//
// The negated form (the ExcludeStates / notIn filter) is deliberately NOT the
// ARRAY form. "wi.id <> ALL(ARRAY(...))" cannot be served by an index or a
// hash: PostgreSQL compares every candidate row with every element of the
// array in turn, so its cost is rows x excluded ids. For "state notIn closed"
// the array holds every closed case-like id -- ~115,000 on production-volume
// data -- and the search took tens of seconds (past the 10 s request timeout,
// so the case list came back empty). NOT EXISTS over the same UNION ALL is
// planned as a hash anti-join and checks each row once: measured on
// production-size data at 27-70 ms against 5.5-32.5 s, with identical
// results. ids are always non-NULL (each branch selects a primary key), so
// the anti-join is an exact negation of "= ANY" here, with no
// three-valued-logic subtlety to account for.
func caseLikeStateLookupClause(types []string, placeholder string, negate bool) string {
	scope := types
	if len(scope) == 0 {
		scope = caseLikeStateLookupAllTypes
	}
	branches := make([]string, 0, len(scope))
	for _, t := range scope {
		tmpl, ok := caseLikeStateLookupTables[t]
		if !ok {
			continue
		}
		branches = append(branches, fmt.Sprintf(tmpl, placeholder))
	}
	if len(branches) == 0 {
		if negate {
			return "TRUE"
		}
		return "FALSE"
	}
	union := strings.Join(branches, " UNION ALL ")
	if negate {
		return fmt.Sprintf("NOT EXISTS (SELECT 1 FROM (%s) excluded WHERE excluded.id = wi.id)", union)
	}
	return fmt.Sprintf("wi.id = ANY(ARRAY(%s))", union)
}

// caseLikeStateJoinedColumns is the state caseLikeStateLookupTables reads for
// each type, taken from the alias caseSearchJoins gives that type's table.
var caseLikeStateJoinedColumns = map[string]string{
	"case":                     `c.state::TEXT`,
	"engagement":               `eng.state::TEXT`,
	"service_request":          `sr.state::TEXT`,
	"security_report_analysis": `sra.state::TEXT`,
	"announcement":             `CASE WHEN ann.state::TEXT = 'CLOSE' THEN 'CLOSED' ELSE ann.state::TEXT END`,
}

// caseLikeStateJoinedClause selects the same rows as caseLikeStateLookupClause,
// by reading the state of the extension rows already joined to wi. The caller's
// query must carry caseSearchJoins.
//
// Each join is on the shared primary key, so "the id is in this table's matching
// ids" and "the joined row's state matches" are one condition, and a row the
// policy hides is absent from both. It checks the tables of the requested types,
// as the lookup does, and not only the table wi.type names (caseLikeOwnStateColumn):
// the two differ for an item whose extension row belongs to another type.
//
// product_discussion has no extension row in caseSearchJoins, so it keeps its
// id lookup here too.
//
// COALESCE(..., FALSE) gives an item with no state the lookup's answer, no match,
// which the negated form then keeps. It also stops the planner from turning the
// LEFT JOIN into an inner join it could start from, which would read the whole
// extension table through its policy again.
func caseLikeStateJoinedClause(types []string, placeholder string, negate bool) string {
	scope := types
	if len(scope) == 0 {
		scope = caseLikeStateLookupAllTypes
	}
	matches := make([]string, 0, len(scope))
	for _, t := range scope {
		if col, ok := caseLikeStateJoinedColumns[t]; ok {
			matches = append(matches, fmt.Sprintf("COALESCE(%s = ANY(%s), FALSE)", col, placeholder))
		} else if _, ok := caseLikeStateLookupTables[t]; ok {
			matches = append(matches, caseLikeStateLookupClause([]string{t}, placeholder, false))
		}
	}
	if len(matches) == 0 {
		if negate {
			return "TRUE"
		}
		return "FALSE"
	}
	clause := "(" + strings.Join(matches, " OR ") + ")"
	if negate {
		return "NOT " + clause
	}
	return clause
}

// caseLikeStatePredicate picks the cheaper of two equivalent state filters.
// An internal caller reads every row of an extension table for the price of a
// scan, so one id lookup wins. A scoped caller pays a work_item probe per row
// for the policy, while viewerProjectHint has already narrowed wi to their own
// projects, so reading the state of just those rows wins.
//
// Anything not explicitly Unrestricted counts as scoped, as in
// announcementLeakGuardFor.
func caseLikeStatePredicate(scope SearchScope, types []string, placeholder string, negate bool) string {
	if scope.Unrestricted {
		return caseLikeStateLookupClause(types, placeholder, negate)
	}
	return caseLikeStateJoinedClause(types, placeholder, negate)
}

// caseFieldPredicates returns the SQL conditions (no leading AND) and bound
// arguments for f, numbering placeholders from argIdx, and the next free index.
// scope only chooses how the state filter is written (caseLikeStatePredicate).
//
// Column notes: state is matched per extension table (all five case-like ones
// have it); severity (and, for an internal caller, a service request's), issue type,
// work state and escalation level live on "case" (migration 0023) and engagement type only on
// engagement, so those narrow the result to those rows. escalationLevel matches
// "case".current_escalation_level, the value the case detail shows. Labels are
// UPPER_SNAKE_CASE in the enums and lowercase in the domain, hence ToUpper;
// severity is the exception (S0..S4, see caseSeverityToEnum).
func caseFieldPredicates(f caseFieldSet, scope SearchScope, argIdx int) ([]string, []any, int, error) {
	var preds []string
	var args []any
	add := func(clause string, val any) {
		preds = append(preds, fmt.Sprintf(clause, argIdx))
		args = append(args, val)
		argIdx++
	}
	upper := func(n int, at func(int) string) []string {
		out := make([]string, n)
		for i := 0; i < n; i++ {
			out[i] = strings.ToUpper(at(i))
		}
		return out
	}

	switch {
	case len(f.Types) > 0:
		// Types holds validCaseType's lowercase values ("case", "service_request",
		// ...); work_item_type_enum's labels match 1:1 once uppercased.
		add("wi.type = ANY($%d::work_item_type_enum[])", upper(len(f.Types), func(i int) string { return f.Types[i] }))
	case f.DefaultTypes:
		preds = append(preds, "wi.type = ANY("+caseLikeWorkItemTypes+")")
	}
	if len(f.ProjectIDs) > 0 {
		add("wi.project_id = ANY($%d::uuid[])", f.ProjectIDs)
	}
	if len(f.AccountIDs) > 0 {
		add("wi.account_id = ANY($%d::uuid[])", f.AccountIDs)
	}
	if len(f.DeploymentIDs) > 0 {
		add("wi.deployment_id = ANY($%d::uuid[])", f.DeploymentIDs)
	}
	if len(f.States) > 0 {
		// See caseLikeStatePredicate for why this is not caseLikeStateColumn's
		// COALESCE.
		placeholder := fmt.Sprintf("$%d::text[]", argIdx)
		preds = append(preds, caseLikeStatePredicate(scope, f.Types, placeholder, false))
		args = append(args, upper(len(f.States), func(i int) string { return string(f.States[i]) }))
		argIdx++
	}
	if len(f.Severities) > 0 {
		sev := make([]string, len(f.Severities))
		for i, s := range f.Severities {
			sev[i] = caseSeverityToEnum[s]
		}
		col := f.SeverityColumn
		if col == "" {
			col = "c.severity"
		}
		add(col+" = ANY($%d::case_severity_enum[])", sev)
	}
	if len(f.IssueTypes) > 0 {
		add("c.issue_type = ANY($%d::case_issue_type_enum[])", upper(len(f.IssueTypes), func(i int) string { return string(f.IssueTypes[i]) }))
	}
	if len(f.EngagementTypes) > 0 {
		// engagement.type (migration 0024) is a column on the separate
		// engagement subtype table, not on "case".
		add("eng.type = ANY($%d::engagement_type_enum[])", upper(len(f.EngagementTypes), func(i int) string { return string(f.EngagementTypes[i]) }))
	}
	if len(f.SalesRegions) > 0 {
		// The parent account's sales region, on the "a" join caseSearchJoins
		// already carries for every search (no extra join). Case-insensitive on
		// trimmed values; the bound list is already trimmed by the filter parser.
		add("LOWER(BTRIM(a.sales_region)) = ANY($%d::text[])", lowerAll(f.SalesRegions))
	}
	if len(f.WorkStates) > 0 {
		// Every case-like type but announcement carries a work state (migration 0184).
		add(caseLikeWorkStateColumn+" = ANY($%d::text[])", upper(len(f.WorkStates), func(i int) string { return string(f.WorkStates[i]) }))
	}
	if len(f.AssignedUserIDs) > 0 {
		add("wi.assigned_to_id = ANY($%d::uuid[])", f.AssignedUserIDs)
	}
	if len(f.EscalationLevels) > 0 {
		labels, err := escalationEnumLabels(f.EscalationLevels)
		if err != nil {
			return nil, nil, argIdx, err
		}
		add("c.current_escalation_level = ANY($%d::text[]::case_escalation_level_enum[])", labels)
	}
	// tag: a case carries a tag when a work_item_tag row links it to a tag of that
	// name, compared case-insensitively as AddCaseTag looks tags up. in = carries
	// ANY of the names; notIn = carries NONE (an untagged case satisfies it).
	if len(f.Tags) > 0 {
		add("EXISTS (SELECT 1 FROM work_item_tag wit JOIN tag t ON t.id = wit.tag_id WHERE wit.work_item_id = wi.id AND LOWER(t.name) = ANY($%d::text[]))", lowerAll(f.Tags))
	}
	if len(f.ExcludeTags) > 0 {
		add("NOT EXISTS (SELECT 1 FROM work_item_tag wit JOIN tag t ON t.id = wit.tag_id WHERE wit.work_item_id = wi.id AND LOWER(t.name) = ANY($%d::text[]))", lowerAll(f.ExcludeTags))
	}
	return preds, args, argIdx, nil
}

// caseFieldSetFromGroup converts one anyOf branch into a caseFieldSet. A branch
// never defaults its types: an empty Types adds no constraint of its own.
func caseFieldSetFromGroup(g domain.CaseFilterGroup) caseFieldSet {
	return caseFieldSet{
		Types: g.Types, ProjectIDs: g.ProjectIDs, DeploymentIDs: g.DeploymentIDs,
		AssignedUserIDs: g.AssignedUserIDs, States: g.States, Severities: g.Severities,
		IssueTypes: g.IssueTypes, EngagementTypes: g.EngagementTypes, SalesRegions: g.SalesRegions, WorkStates: g.WorkStates,
		EscalationLevels: g.EscalationLevels, Tags: g.Tags, ExcludeTags: g.ExcludeTags,
	}
}
