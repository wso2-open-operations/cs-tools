package repository

import (
	"slices"
	"strings"
	"testing"
)

// The viewer project list row level security reads must leave closed projects out
// exactly when the scope says it already did, and not otherwise.
func TestViewerProjectIDsStatement_ClosureStateExclusion(t *testing.T) {
	customer := SearchScope{ViewerEmail: "jane@example.com", ProjectIDs: []string{"p1"}}

	plain, args := viewerProjectIDsStatement(customer)
	if strings.Contains(plain, "wso2_closure_state") || len(args) != 1 {
		t.Fatalf("a plain customer scope must not exclude anything: %q %v", plain, args)
	}

	for _, states := range [][]string{{ClosureStateSuspended}, {ClosureStateSuspended, ClosureStateRestricted}} {
		customer.ExcludedClosureStates = states
		excl, args := viewerProjectIDsStatement(customer)
		if !strings.Contains(excl, "p.wso2_closure_state::TEXT <> ALL($2::text[])") || len(args) != 2 || args[0] != "jane@example.com" {
			t.Fatalf("the excluding statement is wrong: %q %v", excl, args)
		}
		if got, _ := args[1].([]string); !slices.Equal(got, states) {
			t.Fatalf("the states are bound as a parameter, got %v want %v", args[1], states)
		}
		if strings.Contains(excl, "SUSPENDED") || strings.Contains(excl, "RESTRICTED") {
			t.Fatalf("a state name must never be written into the statement: %q", excl)
		}
		if !strings.HasPrefix(excl, "SELECT set_config('app.viewer_project_ids'") {
			t.Fatalf("it must still set the same setting: %q", excl)
		}
		if strings.Replace(excl, excludedClosureStatesPredicate("$2"), "", 1) != plain {
			t.Fatalf("the two statements differ by more than the exclusion:\n%q\n%q", plain, excl)
		}
	}

	// An unrestricted scope has no list to narrow, whatever the flag says.
	for _, sc := range []SearchScope{
		{Unrestricted: true, ExcludedClosureStates: []string{ClosureStateSuspended}},
		{Unrestricted: true, ReadOnly: true, ExcludedClosureStates: []string{ClosureStateSuspended}},
	} {
		sql, _ := viewerProjectIDsStatement(sc)
		if strings.Contains(sql, "wso2_closure_state") {
			t.Fatalf("an unrestricted scope must not be narrowed: %q", sql)
		}
	}
}
