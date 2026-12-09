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

package amusagereport_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/amusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/deprecatedusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/eolusagereport"
)

func str(s string) *string { return &s }

// allowExample is the usable check: only @example.com addresses.
func allowExample(addr string) bool { return strings.HasSuffix(strings.ToLower(addr), "@example.com") }

func eolAccount(id, name string, am *eolusagereport.Person) eolusagereport.Account {
	return eolusagereport.Account{AccountID: id, AccountName: name, AccountManager: am,
		TechnicalOwner: &eolusagereport.Person{Email: "owner@example.com"},
		Projects: []eolusagereport.Project{{ProjectID: "p-" + id, ProjectName: name + " Prod", ProjectKey: "KEY",
			Versions: []eolusagereport.Version{{ProductName: "Product A", Version: "1.0", SupportStatus: str("DEPRECATED"), EOLDate: "2026-01-01"}}}}}
}

func depAccount(id, name string, am *deprecatedusagereport.Person) deprecatedusagereport.Account {
	return deprecatedusagereport.Account{AccountID: id, AccountName: name, AccountManager: am,
		TechnicalOwner: &deprecatedusagereport.Person{Email: "owner@example.com"},
		Projects: []deprecatedusagereport.Project{{ProjectID: "p-" + id, ProjectName: name + " Prod", ProjectKey: "KEY",
			Versions: []deprecatedusagereport.Version{{ProductName: "Product A", Version: "1.0", SupportStatus: str("DEPRECATED"), EOLDate: "2026-01-01"}}}}}
}

func eolReport(accs ...eolusagereport.Account) eolusagereport.Report {
	return eolusagereport.Report{Regions: []eolusagereport.Region{{Accounts: accs}}}
}

func depReport(accs ...deprecatedusagereport.Account) deprecatedusagereport.Report {
	return deprecatedusagereport.Report{Regions: []deprecatedusagereport.Region{{Accounts: accs}}}
}

func TestGroup_SameManagerAcrossReportsIgnoringCase(t *testing.T) {
	res := amusagereport.Group(
		eolReport(eolAccount("a1", "Beta", &eolusagereport.Person{Name: "Alex Example", Email: "Alex@Example.com"})),
		depReport(depAccount("a2", "Alpha", &deprecatedusagereport.Person{Name: "Other Name", Email: "alex@example.com"})),
		"2026-12-07", allowExample)
	if len(res.Managers) != 1 {
		t.Fatalf("got %d digests, want 1 for one manager in two cases", len(res.Managers))
	}
	d := res.Managers[0]
	if d.Manager.Name != "Alex Example" || d.Manager.FirstName() != "Alex" || d.AsOf != "2026-12-07" {
		t.Errorf("manager = %+v (first name seen should win)", d.Manager)
	}
	if len(d.EOL) != 1 || len(d.Deprecated) != 1 || d.AccountCount() != 2 {
		t.Errorf("sections EOL %d Deprecated %d accounts %d", len(d.EOL), len(d.Deprecated), d.AccountCount())
	}
	if !res.Unassigned.Empty() || res.UnusableManagerAccounts != 0 {
		t.Errorf("nothing should be unassigned: %+v", res.Unassigned)
	}
}

func TestGroup_EmptyManagerName(t *testing.T) {
	res := amusagereport.Group(eolReport(eolAccount("a1", "Beta", &eolusagereport.Person{Email: "sam@example.com"})),
		depReport(), "2026-12-07", allowExample)
	if len(res.Managers) != 1 || res.Managers[0].Manager.FirstName() != "" {
		t.Fatalf("want one digest with no first name, got %+v", res.Managers)
	}
}

func TestGroup_UnassignedReasonsAndCount(t *testing.T) {
	outside := &eolusagereport.Person{Name: "Out Side", Email: "x@outside.test"}
	res := amusagereport.Group(
		eolReport(
			eolAccount("", "No Id One", outside),
			eolAccount("", "No Id Two", outside),
			eolAccount("a3", "No Manager", nil),
			eolAccount("a4", "Blank Email", &eolusagereport.Person{Name: "Blank"}),
			eolAccount("a5", "In Both", outside),
		),
		depReport(depAccount("a5", "In Both", &deprecatedusagereport.Person{Email: "x@outside.test"})),
		"2026-12-07", allowExample)
	if len(res.Managers) != 0 {
		t.Fatalf("no manager should be mailed, got %d", len(res.Managers))
	}
	// Two accounts with no id are two accounts, and one account in both
	// reports is one account.
	if res.UnusableManagerAccounts != 3 {
		t.Errorf("UnusableManagerAccounts = %d, want 3", res.UnusableManagerAccounts)
	}
	reasons := map[string]string{}
	var names []string
	for _, a := range res.Unassigned.EOL {
		reasons[a.AccountName] = a.UnassignedReason
		names = append(names, a.AccountName)
	}
	want := map[string]string{
		"No Id One": amusagereport.ReasonManagerNotAllowed, "No Id Two": amusagereport.ReasonManagerNotAllowed,
		"In Both": amusagereport.ReasonManagerNotAllowed, "No Manager": amusagereport.ReasonNoManager,
		"Blank Email": amusagereport.ReasonNoManager,
	}
	if !reflect.DeepEqual(reasons, want) {
		t.Errorf("reasons = %v, want %v", reasons, want)
	}
	if !reflect.DeepEqual(names, []string{"Blank Email", "In Both", "No Id One", "No Id Two", "No Manager"}) {
		t.Errorf("unassigned accounts not in name order: %v", names)
	}
	if got := res.Unassigned.Deprecated; len(got) != 1 || got[0].UnassignedReason != amusagereport.ReasonManagerNotAllowed {
		t.Errorf("deprecated unassigned = %+v", got)
	}
}

// The two reports' types are separate, so each has its own conversion; the
// same account must come out the same from either.
func TestGroup_BothReportsConvertIdentically(t *testing.T) {
	res := amusagereport.Group(
		eolReport(eolAccount("a1", "Same", &eolusagereport.Person{Name: "Alex", Email: "alex@example.com"})),
		depReport(depAccount("a1", "Same", &deprecatedusagereport.Person{Name: "Alex", Email: "alex@example.com"})),
		"2026-12-07", allowExample)
	d := res.Managers[0]
	if !reflect.DeepEqual(d.EOL[0], d.Deprecated[0]) {
		t.Fatalf("conversions differ:\nEOL        %+v\nDeprecated %+v", d.EOL[0], d.Deprecated[0])
	}
	if d.EOL[0].TechnicalOwner != "owner@example.com" || d.EOL[0].Projects[0].Versions[0].EOLDate != "2026-01-01" {
		t.Errorf("fields lost: %+v", d.EOL[0])
	}
}

func TestGroup_ManagersOrderedByEmailAndEmptyAccountsSkipped(t *testing.T) {
	empty := eolAccount("a9", "Nothing", &eolusagereport.Person{Email: "zed@example.com"})
	empty.Projects[0].Versions = nil
	res := amusagereport.Group(
		eolReport(
			eolAccount("a1", "One", &eolusagereport.Person{Email: "zoe@example.com"}),
			eolAccount("a2", "Two", &eolusagereport.Person{Email: "amy@example.com"}),
			empty,
		),
		depReport(), "2026-12-07", allowExample)
	var got []string
	for _, d := range res.Managers {
		got = append(got, d.Manager.Email)
	}
	if !reflect.DeepEqual(got, []string{"amy@example.com", "zoe@example.com"}) {
		t.Fatalf("managers = %v", got)
	}
}
