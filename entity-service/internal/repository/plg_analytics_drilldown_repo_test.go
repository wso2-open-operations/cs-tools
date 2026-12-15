package repository

import (
	"strings"
	"testing"
)

func TestFoldedPredicateMatchesTheDashboardsFolding(t *testing.T) {
	cases := []struct {
		name, label, want string
		wantArg           any
	}{
		{"a real value is compared lower-cased", "US", "= $1", "us"},
		{"the folded remainder is everything outside the top", otherLabel, "NOT IN (TOP)", nil},
		{"a real value named other is kept apart", realOtherRegionLabel, "= 'other'", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := &argBuilder{}
			got := foldedPredicate(b, regionExpr, c.label, realOtherRegionLabel, "TOP", "")
			if !strings.Contains(got, c.want) {
				t.Fatalf("predicate %q does not contain %q", got, c.want)
			}
			if c.wantArg != nil && (len(b.list()) != 1 || b.list()[0] != c.wantArg) {
				t.Fatalf("args = %v, want [%v]", b.list(), c.wantArg)
			}
			if c.wantArg == nil && len(b.list()) != 0 {
				t.Fatalf("expected no bound argument, got %v", b.list())
			}
		})
	}
}

func TestUTMPredicateKeepsNotRecordedUpperCase(t *testing.T) {
	b := &argBuilder{}
	got := utmPredicate(b, notRecUTM)
	if !strings.Contains(got, "= $1") || b.list()[0] != notRecUTM {
		t.Fatalf("NOT_RECORDED must be bound as is, got %q %v", got, b.list())
	}
}

func TestValuePredicateTreatsThePlaceholderAsNoAnswer(t *testing.T) {
	b := &argBuilder{}
	if got := valuePredicate(b, "oc.value_text", "NOT_ASSESSED", "NOT_ASSESSED"); got != "(oc.value_text IS NULL OR oc.value_text = $1)" {
		t.Fatalf("got %q", got)
	}
	if got := valuePredicate(b, "oc.value_text", "ELIGIBLE", "NOT_ASSESSED"); got != "oc.value_text = $2" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskValueJoinBindsItsOwnParameterAndAlias(t *testing.T) {
	got := taskValueJoin("$4", "oc")
	if strings.Contains(got, "$3") || !strings.Contains(got, "t.code = $4") || !strings.Contains(got, ") oc ON TRUE") {
		t.Fatalf("unexpected join:\n%s", got)
	}
}
