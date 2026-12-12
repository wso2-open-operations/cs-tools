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

package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// The Call alerts tab: csm-notification-service reports each case and
// incident chain (PUT, service credential only); the rota admins and the
// CRE/CS heads read them (GET).

type stubChainRepo struct {
	upserts []repository.CallAlertChainRow
	listed  []string
	rows    []domain.CallAlertChain
}

func (s *stubChainRepo) Upsert(_ context.Context, row repository.CallAlertChainRow) error {
	s.upserts = append(s.upserts, row)
	return nil
}

func (s *stubChainRepo) List(_ context.Context, targetType, targetID string, limit int) ([]domain.CallAlertChain, error) {
	s.listed = append(s.listed, targetType+":"+targetID)
	return s.rows, nil
}

const chainIncidentID = "6f1c2a9e-1b2c-4d5e-8f90-1234567890ab"

var chainStart = time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)

func chainFixture() (*callAlertChainService, *stubChainRepo) {
	paging := pagingFixture()
	paging.callers["sreadmin@wso2.com"] = repository.PagingCaller{GlobalRoles: []string{"sre_rota_admin"}}
	repo := &stubChainRepo{}
	return NewCallAlertChainService(paging, repo, alwaysUnrestrictedAccess{}, []string{"cs_admin"}).(*callAlertChainService), repo
}

func serviceCaller() context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{Validated: true})
}

func validChainReport() domain.CallAlertChainReport {
	return domain.CallAlertChainReport{
		TargetType: "incident", TargetID: chainIncidentID, Ladder: "SRE", Reference: "INC-1016",
		Priority: "P2", Channel: "both", Status: "running", StartedAt: chainStart, ReportedAt: chainStart.Add(7 * time.Minute),
		Levels: []domain.CallAlertChainLevel{{
			Level: "L1", Role: "First responders", At: chainStart,
			Calls: []domain.CallAlertChainCall{
				{Name: "Rae Example", Attempt: 1, At: chainStart, Outcome: "called"},
				{Name: "Rae Example", Attempt: 2, At: chainStart.Add(5 * time.Minute), Outcome: "scheduled"},
			},
			Issues: []string{"NO_NUMBER"},
		}},
	}
}

func chainIDOf(r domain.CallAlertChainReport) string {
	return r.Ladder + ":" + r.TargetType + ":" + r.TargetID + ":" + strconv.FormatInt(r.StartedAt.Unix(), 10)
}

func TestCallAlertChain_PutStoresTheSnapshot(t *testing.T) {
	svc, repo := chainFixture()
	r := validChainReport()
	if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
		t.Fatal(err)
	}
	if len(repo.upserts) != 1 {
		t.Fatalf("upserts = %d", len(repo.upserts))
	}
	got := repo.upserts[0]
	if got.ChainID != chainIDOf(r) || got.TargetType != "incident" || got.TargetID != chainIncidentID ||
		got.Ladder != "SRE" || got.Status != "running" || got.EndedOn != nil || !got.StartedOn.Equal(chainStart) {
		t.Errorf("row = %+v", got)
	}
	if got.Snapshot.Levels[0].Calls[1].Outcome != "scheduled" {
		t.Errorf("snapshot = %+v", got.Snapshot)
	}
}

// An ended chain with no end time takes the report time.
func TestCallAlertChain_EndedNeedsAnEnd(t *testing.T) {
	svc, repo := chainFixture()
	r := validChainReport()
	r.Status = "stopped"
	r.EndReason = "Stopped manually: false alarm"
	if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
		t.Fatal(err)
	}
	if e := repo.upserts[0].EndedOn; e == nil || !e.Equal(r.ReportedAt) {
		t.Errorf("ended = %v; want the report time", e)
	}
}

func TestCallAlertChain_PutRefusesBadSnapshots(t *testing.T) {
	cases := map[string]func(r *domain.CallAlertChainReport) string{
		"id that does not match": func(r *domain.CallAlertChainReport) string { return "SRE:incident:" + chainIncidentID + ":1" },
		"unknown target type": func(r *domain.CallAlertChainReport) string {
			r.TargetType = "git_issue"
			return chainIDOf(*r)
		},
		"target not a UUID": func(r *domain.CallAlertChainReport) string {
			r.TargetID = "INC-1016"
			return chainIDOf(*r)
		},
		"unknown ladder": func(r *domain.CallAlertChainReport) string {
			r.Ladder = "SME"
			return chainIDOf(*r)
		},
		"unknown status": func(r *domain.CallAlertChainReport) string {
			r.Status = "replaced"
			return chainIDOf(*r)
		},
		"an email as a name": func(r *domain.CallAlertChainReport) string {
			r.Levels[0].Calls[0].Name = "rae@example.com"
			return chainIDOf(*r)
		},
		"an empty name": func(r *domain.CallAlertChainReport) string {
			r.Levels[0].Calls[0].Name = "  "
			return chainIDOf(*r)
		},
		"unknown outcome": func(r *domain.CallAlertChainReport) string {
			r.Levels[0].Calls[0].Outcome = "answered"
			return chainIDOf(*r)
		},
		"an issue with detail": func(r *domain.CallAlertChainReport) string {
			r.Levels[0].Issues = []string{"NO_NUMBER rae@example.com"}
			return chainIDOf(*r)
		},
		"bad level label": func(r *domain.CallAlertChainReport) string {
			r.Levels[0].Level = "LEVEL_1"
			return chainIDOf(*r)
		},
		"too many levels": func(r *domain.CallAlertChainReport) string {
			for len(r.Levels) <= callAlertChainMaxLevels {
				r.Levels = append(r.Levels, r.Levels[0])
			}
			return chainIDOf(*r)
		},
		"no report time": func(r *domain.CallAlertChainReport) string {
			r.ReportedAt = time.Time{}
			return chainIDOf(*r)
		},
		"running with an end": func(r *domain.CallAlertChainReport) string {
			end := chainStart.Add(time.Hour)
			r.EndedAt = &end
			return chainIDOf(*r)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			svc, repo := chainFixture()
			r := validChainReport()
			id := mutate(&r)
			err := svc.Put(serviceCaller(), id, r)
			var v *apierror.ValidationError
			if !errors.As(err, &v) {
				t.Fatalf("err = %v; want a validation error", err)
			}
			if len(repo.upserts) != 0 {
				t.Error("a refused snapshot was stored")
			}
		})
	}
}

// Only a service writes a snapshot; a signed-in person, even an admin, may not.
func TestCallAlertChain_PutIsForServicesOnly(t *testing.T) {
	svc, repo := chainFixture()
	r := validChainReport()
	err := svc.Put(pagingCaller("admin@wso2.com"), chainIDOf(r), r)
	var f *apierror.ForbiddenError
	if !errors.As(err, &f) || len(repo.upserts) != 0 {
		t.Fatalf("err = %v, upserts = %d; want 403 and nothing stored", err, len(repo.upserts))
	}
}

// Who may see the tab: the same people who may stop that target's calls. A
// case's: the portal admin, a CRE rota admin, the Americas Team Lead and the
// two heads. An incident's: the portal admin, an SRE rota admin and the two heads.
func TestCallAlertChain_ListWho(t *testing.T) {
	for target, cases := range map[string]map[string]bool{
		"incident": {
			"admin@wso2.com": true, "sreadmin@wso2.com": true, "crehead@wso2.com": true, "cshead@wso2.com": true,
			"rota@wso2.com": false, "vegalead@wso2.com": false, "amhead@wso2.com": false, "eng@wso2.com": false, "nobody@wso2.com": false,
		},
		"case": {
			"admin@wso2.com": true, "rota@wso2.com": true, "amhead@wso2.com": true, "crehead@wso2.com": true, "cshead@wso2.com": true,
			"sreadmin@wso2.com": false, "vegalead@wso2.com": false, "eng@wso2.com": false, "nobody@wso2.com": false,
		},
	} {
		for email, allowed := range cases {
			svc, repo := chainFixture()
			repo.rows = []domain.CallAlertChain{{ChainID: "x"}}
			got, err := svc.List(pagingCaller(email), target, strings.ToUpper(chainIncidentID))
			if allowed {
				if err != nil || len(got.Chains) != 1 || repo.listed[0] != target+":"+chainIncidentID {
					t.Errorf("%s / %s: got %+v, %v, listed %v", target, email, got, err, repo.listed)
				}
				continue
			}
			var f *apierror.ForbiddenError
			if !errors.As(err, &f) || len(repo.listed) != 0 {
				t.Errorf("%s / %s: err = %v; want 403 before reading", target, email, err)
			}
		}
	}
}

// A token holding an AUTH_ADMIN_ROLES role may read the tab, as it may stop
// the calls; another casing of the role is not that role.
func TestCallAlertChain_ListTokenOnlyAdmin(t *testing.T) {
	tokenCaller := func(roles ...string) context.Context {
		return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "tokenadmin@wso2.com", Roles: roles})
	}
	svc, repo := chainFixture()
	repo.rows = []domain.CallAlertChain{{ChainID: "x"}}
	if got, err := svc.List(tokenCaller("cs_admin"), "case", chainIncidentID); err != nil || len(got.Chains) != 1 {
		t.Fatalf("token admin: %+v, %v; want the chains", got, err)
	}
	var f *apierror.ForbiddenError
	if _, err := svc.List(tokenCaller("CS_ADMIN"), "case", chainIncidentID); !errors.As(err, &f) {
		t.Fatalf("other casing: err = %v, want 403", err)
	}
}

func TestCallAlertChain_ListValidates(t *testing.T) {
	svc, _ := chainFixture()
	for _, c := range [][2]string{{"git_issue", chainIncidentID}, {"case", "not-a-uuid"}} {
		_, err := svc.List(pagingCaller("admin@wso2.com"), c[0], c[1])
		var v *apierror.ValidationError
		if !errors.As(err, &v) {
			t.Errorf("List(%q, %q) err = %v; want 400", c[0], c[1], err)
		}
	}
	// A service credential has no person to check: refused.
	_, err := svc.List(serviceCaller(), "case", chainIncidentID)
	var f *apierror.ForbiddenError
	if !errors.As(err, &f) {
		t.Errorf("service credential list err = %v; want 403", err)
	}
	// An empty list is a list, not null.
	got, err := svc.List(pagingCaller("admin@wso2.com"), "case", chainIncidentID)
	if err != nil || got.Chains == nil {
		t.Errorf("empty list = %+v, %v", got, err)
	}
}

// Two chains for one record and ladder can start within one second (two quick
// severity changes): the id carries milliseconds, so each keeps its own row.
// An id in whole seconds, from a sender not updated yet, is still accepted.
func TestCallAlertChain_IDCarriesMilliseconds(t *testing.T) {
	svc, repo := chainFixture()
	msID := func(r domain.CallAlertChainReport) string {
		return r.Ladder + ":" + r.TargetType + ":" + r.TargetID + ":" + strconv.FormatInt(r.StartedAt.UnixMilli(), 10)
	}
	a, b := validChainReport(), validChainReport()
	a.StartedAt = chainStart.Add(100 * time.Millisecond)
	b.StartedAt = chainStart.Add(800 * time.Millisecond)
	for _, r := range []domain.CallAlertChainReport{a, b} {
		if err := svc.Put(serviceCaller(), msID(r), r); err != nil {
			t.Fatalf("id in milliseconds refused: %v", err)
		}
	}
	if repo.upserts[0].ChainID == repo.upserts[1].ChainID {
		t.Errorf("two chains started within one second share the id %q", repo.upserts[0].ChainID)
	}
	if err := svc.Put(serviceCaller(), chainIDOf(a), a); err != nil {
		t.Errorf("id in seconds refused: %v", err)
	}
	if err := svc.Put(serviceCaller(), msID(b), a); err == nil {
		t.Error("an id naming another start was accepted")
	}
}

// A level with many people (17 people, 3 attempts each) is a valid plan, and
// its snapshot is accepted; past the bound the sender trims the level itself.
func TestCallAlertChain_LargeLevelIsAccepted(t *testing.T) {
	svc, _ := chainFixture()
	level := func(n int) []domain.CallAlertChainCall {
		calls := make([]domain.CallAlertChainCall, n)
		for i := range calls {
			calls[i] = domain.CallAlertChainCall{Name: "Person " + strconv.Itoa(i/3), Attempt: i%3 + 1, At: chainStart, Outcome: "scheduled"}
		}
		return calls
	}
	r := validChainReport()
	r.Levels[0].Calls = level(51)
	if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
		t.Errorf("51 calls on a level refused: %v", err)
	}
	r.Levels[0].Calls = level(callAlertChainMaxCalls + 1)
	if err := svc.Put(serviceCaller(), chainIDOf(r), r); err == nil {
		t.Errorf("%d calls on a level accepted", callAlertChainMaxCalls+1)
	}
}
