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

// Package amusagereport regroups the two monthly product usage reports (EOL,
// internal/eolusagereport, and Deprecated, internal/deprecatedusagereport) by
// account manager: one Digest per manager, with that manager's customer
// accounts in an EOL section and a Deprecated section, and one Digest for the
// accounts that have no usable account manager. It fetches nothing and sends
// nothing: internal/amusagescan does both and internal/notify renders a
// Digest. The types live here, apart from the task, for the same reason
// eolusagereport's do: notify depends on them without a cycle.
package amusagereport

import (
	"slices"
	"strings"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/deprecatedusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/eolusagereport"
)

// Person is an account manager.
type Person struct {
	Name  string
	Email string
}

// FirstName is the first word of the person's name, "" when there is none.
func (p Person) FirstName() string {
	if f := strings.Fields(p.Name); len(f) > 0 {
		return f[0]
	}
	return ""
}

// Version is one product version listed for a project.
type Version struct {
	ProductName string
	Version     string
	// SupportStatus is the stored enum text, upper case; nil when unset.
	SupportStatus *string
	// EOLDate is "YYYY-MM-DD", "" when the version has none yet.
	EOLDate string
}

// Project is one project and its listed versions.
type Project struct {
	ProjectID   string
	ProjectName string
	ProjectKey  string
	Versions    []Version
}

// Why an account is in the unassigned digest, shown under its name there.
const (
	ReasonNoManager         = "No account manager set"
	ReasonManagerNotAllowed = "Account manager address not allowed"
)

// Account is one customer account in a section.
type Account struct {
	AccountID   string
	AccountName string
	// TechnicalOwner is the owner's email, "" when the account has none.
	TechnicalOwner string
	// UnassignedReason is set only in the unassigned digest: ReasonNoManager
	// or ReasonManagerNotAllowed.
	UnassignedReason string
	Projects         []Project
}

// Versions is how many version rows the account takes.
func (a Account) Versions() int {
	n := 0
	for _, p := range a.Projects {
		n += len(p.Versions)
	}
	return n
}

// Digest is one email's content: the accounts of one account manager, or,
// when Manager is nil, the accounts without one.
type Digest struct {
	Manager *Person
	// AsOf is the report date, "YYYY-MM-DD".
	AsOf string
	// EOL and Deprecated are the two sections, accounts in name order. A
	// deprecated version past its EOL date is in both, as in the full
	// reports.
	EOL        []Account
	Deprecated []Account
}

// Empty reports whether the digest lists nothing.
func (d Digest) Empty() bool { return len(d.EOL) == 0 && len(d.Deprecated) == 0 }

// AccountCount is the number of distinct accounts across both sections.
func (d Digest) AccountCount() int {
	seen := map[string]bool{}
	for _, accs := range [][]Account{d.EOL, d.Deprecated} {
		for _, a := range accs {
			seen[accountKey(a)] = true
		}
	}
	return len(seen)
}

// VersionCount is the number of version rows in a section.
func VersionCount(accs []Account) int {
	n := 0
	for _, a := range accs {
		n += a.Versions()
	}
	return n
}

// Result is Group's output.
type Result struct {
	// Managers is one digest per account manager, ordered by email.
	Managers []Digest
	// Unassigned is the accounts with no account manager, or one whose
	// address is not usable (see Group).
	Unassigned Digest
	// UnusableManagerAccounts counts the accounts (not managers) moved to
	// Unassigned because their manager's address failed the usable check.
	UnusableManagerAccounts int
}

// Group regroups the two reports by account manager. asOf is the date the
// emails show. usable decides whether a manager's address may be mailed (a
// single plain address, in the allowed domains); an account whose manager is
// missing, has no email or fails usable goes to Unassigned, so no listed
// account is dropped. Managers are matched by email ignoring case; the first
// name seen for an address is kept.
func Group(eol eolusagereport.Report, dep deprecatedusagereport.Report, asOf string, usable func(string) bool) Result {
	byEmail := map[string]*Digest{}
	var res Result
	res.Unassigned.AsOf = asOf
	unusable := map[string]bool{}

	// add puts acc in the digest of its manager am, or in Unassigned with the
	// reason, in the section section picks.
	add := func(acc Account, am *Person, section func(*Digest) *[]Account) {
		d := target(acc, am, unusable, byEmail, &res, usable)
		if d == &res.Unassigned {
			if am == nil || strings.TrimSpace(am.Email) == "" {
				acc.UnassignedReason = ReasonNoManager
			} else {
				acc.UnassignedReason = ReasonManagerNotAllowed
			}
		}
		s := section(d)
		*s = append(*s, acc)
	}
	eolSection := func(d *Digest) *[]Account { return &d.EOL }
	depSection := func(d *Digest) *[]Account { return &d.Deprecated }

	for _, region := range eol.Regions {
		for _, a := range region.Accounts {
			acc := fromEOL(a)
			if acc.Versions() == 0 {
				continue
			}
			add(acc, eolPerson(a.AccountManager), eolSection)
		}
	}
	for _, region := range dep.Regions {
		for _, a := range region.Accounts {
			acc := fromDeprecated(a)
			if acc.Versions() == 0 {
				continue
			}
			add(acc, deprecatedPerson(a.AccountManager), depSection)
		}
	}

	keys := make([]string, 0, len(byEmail))
	for k := range byEmail {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		d := byEmail[k]
		sortAccounts(d.EOL)
		sortAccounts(d.Deprecated)
		res.Managers = append(res.Managers, *d)
	}
	sortAccounts(res.Unassigned.EOL)
	sortAccounts(res.Unassigned.Deprecated)
	res.UnusableManagerAccounts = len(unusable)
	return res
}

// target is the digest acc belongs in: its manager's, created on first use,
// or Unassigned when the manager is missing, has no email or fails usable
// (recorded in unusable by account key, so an account in both reports, or
// with no id, counts once).
func target(acc Account, am *Person, unusable map[string]bool, byEmail map[string]*Digest, res *Result, usable func(string) bool) *Digest {
	if am == nil || strings.TrimSpace(am.Email) == "" {
		return &res.Unassigned
	}
	email := strings.TrimSpace(am.Email)
	if !usable(email) {
		unusable[accountKey(acc)] = true
		return &res.Unassigned
	}
	key := strings.ToLower(email)
	d, ok := byEmail[key]
	if !ok {
		d = &Digest{Manager: &Person{Name: strings.TrimSpace(am.Name), Email: email}, AsOf: res.Unassigned.AsOf}
		byEmail[key] = d
	}
	return d
}

// eolPerson and deprecatedPerson are the one place each report's manager
// becomes a Person, so the two reports cannot drift apart. (The two packages'
// types are distinct named types with the same fields; Go has no generic
// field access, so one helper per package is the smallest shared form.)
func eolPerson(p *eolusagereport.Person) *Person {
	if p == nil {
		return nil
	}
	return &Person{Name: p.Name, Email: p.Email}
}

func deprecatedPerson(p *deprecatedusagereport.Person) *Person {
	if p == nil {
		return nil
	}
	return &Person{Name: p.Name, Email: p.Email}
}

func fromEOL(a eolusagereport.Account) Account {
	acc := Account{AccountID: a.AccountID, AccountName: a.AccountName}
	if a.TechnicalOwner != nil {
		acc.TechnicalOwner = strings.TrimSpace(a.TechnicalOwner.Email)
	}
	for _, p := range a.Projects {
		proj := Project{ProjectID: p.ProjectID, ProjectName: p.ProjectName, ProjectKey: p.ProjectKey}
		for _, v := range p.Versions {
			proj.Versions = append(proj.Versions, Version{ProductName: v.ProductName, Version: v.Version, SupportStatus: v.SupportStatus, EOLDate: v.EOLDate})
		}
		if len(proj.Versions) > 0 {
			acc.Projects = append(acc.Projects, proj)
		}
	}
	return acc
}

func fromDeprecated(a deprecatedusagereport.Account) Account {
	acc := Account{AccountID: a.AccountID, AccountName: a.AccountName}
	if a.TechnicalOwner != nil {
		acc.TechnicalOwner = strings.TrimSpace(a.TechnicalOwner.Email)
	}
	for _, p := range a.Projects {
		proj := Project{ProjectID: p.ProjectID, ProjectName: p.ProjectName, ProjectKey: p.ProjectKey}
		for _, v := range p.Versions {
			proj.Versions = append(proj.Versions, Version{ProductName: v.ProductName, Version: v.Version, SupportStatus: v.SupportStatus, EOLDate: v.EOLDate})
		}
		if len(proj.Versions) > 0 {
			acc.Projects = append(acc.Projects, proj)
		}
	}
	return acc
}

// accountKey identifies an account across the two reports: its id, or its
// name when the id is missing.
func accountKey(a Account) string {
	if a.AccountID != "" {
		return "id:" + a.AccountID
	}
	return "name:" + strings.ToLower(a.AccountName)
}

// sortAccounts orders accounts by name, ignoring case; the reports' own
// order is by region first, which these emails do not show.
func sortAccounts(accs []Account) {
	slices.SortStableFunc(accs, func(x, y Account) int {
		return strings.Compare(strings.ToLower(x.AccountName), strings.ToLower(y.AccountName))
	})
}
