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

// Stored sources are lower-cased and every synthetic label is upper-case, and
// the label is matched case-sensitively, so a real campaign can never be taken for
// a synthetic bucket, even one spelled like it.
func TestUTMPredicateNeverMistakesARealCampaignForABucket(t *testing.T) {
	for _, label := range []string{"other", "other (utm_campaign)", "not_recorded"} {
		b := &argBuilder{}
		got := utmPredicate(b, label)
		if !strings.Contains(got, "= $1") || strings.Contains(got, "NOT IN") || b.list()[0] != label {
			t.Fatalf("real campaign %q became %q with args %v", label, got, b.list())
		}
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
