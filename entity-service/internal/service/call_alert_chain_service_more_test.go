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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// More call alert chain service scenarios: caller checks, the snapshot bounds,
// what an end does to the row, and repository failures.

// moreChainRepo records the list limit and can fail either call.
type moreChainRepo struct {
	upserts   []repository.CallAlertChainRow
	upsertErr error
	listErr   error
	limit     int
	rows      []domain.CallAlertChain
}

func (s *moreChainRepo) Upsert(_ context.Context, row repository.CallAlertChainRow) error {
	if s.upsertErr != nil {
		return s.upsertErr
	}
	s.upserts = append(s.upserts, row)
	return nil
}

func (s *moreChainRepo) List(_ context.Context, _, _ string, limit int) ([]domain.CallAlertChain, error) {
	s.limit = limit
	return s.rows, s.listErr
}

func moreChainService(access AccessService) (*callAlertChainService, *moreChainRepo) {
	paging := pagingFixture()
	repo := &moreChainRepo{}
	return NewCallAlertChainService(paging, repo, access, []string{"cs_admin"}).(*callAlertChainService), repo
}

// 12. Put and List refuse a caller who is not internal.
func TestCallAlertChainMore_NotInternalIsRefused(t *testing.T) {
	svc, repo := moreChainService(moreRefusingAccess)
	var forbidden *apierror.ForbiddenError
	r := validChainReport()
	if err := svc.Put(serviceCaller(), chainIDOf(r), r); !errors.As(err, &forbidden) || len(repo.upserts) != 0 {
		t.Errorf("Put: %v, want 403 and nothing stored", err)
	}
	if _, err := svc.List(pagingCaller("admin@wso2.com"), "case", chainIncidentID); !errors.As(err, &forbidden) || repo.limit != 0 {
		t.Errorf("List: %v, want 403 before reading", err)
	}
}

// A failed scope read is returned, not turned into a refusal.
func TestCallAlertChainMore_ScopeErrorIsReturned(t *testing.T) {
	boom := errors.New("scope failed")
	svc, _ := moreChainService(moreErrAccess{err: boom})
	r := validChainReport()
	if err := svc.Put(serviceCaller(), chainIDOf(r), r); !errors.Is(err, boom) {
		t.Errorf("Put: %v", err)
	}
	if _, err := svc.List(pagingCaller("admin@wso2.com"), "case", chainIncidentID); !errors.Is(err, boom) {
		t.Errorf("List: %v", err)
	}
}

// 13. Put refuses an out-of-bounds snapshot.
func TestCallAlertChainMore_PutBounds(t *testing.T) {
	refused := map[string]func(r *domain.CallAlertChainReport){
		"started at zero":     func(r *domain.CallAlertChainReport) { r.StartedAt = time.Time{} },
		"channel not allowed": func(r *domain.CallAlertChainReport) { r.Channel = "sms" },
		"reference 101":       func(r *domain.CallAlertChainReport) { r.Reference = strings.Repeat("r", 101) },
		"priority 101":        func(r *domain.CallAlertChainReport) { r.Priority = strings.Repeat("p", 101) },
		"end reason 601":      func(r *domain.CallAlertChainReport) { r.EndReason = strings.Repeat("e", 601) },
		"role 101":            func(r *domain.CallAlertChainReport) { r.Levels[0].Role = strings.Repeat("r", 101) },
		"name 201 characters": func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Name = strings.Repeat("n", 201) },
		"name 201 multi-byte": func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Name = strings.Repeat("é", 201) },
		"attempt -1":          func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Attempt = -1 },
		"attempt 21":          func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Attempt = 21 },
		"51 issues": func(r *domain.CallAlertChainReport) {
			r.Levels[0].Issues = make([]string, 51)
			for i := range r.Levels[0].Issues {
				r.Levels[0].Issues[i] = "NO_NUMBER"
			}
		},
	}
	for name, mutate := range refused {
		t.Run("refused "+name, func(t *testing.T) {
			svc, repo := moreChainService(alwaysUnrestrictedAccess{})
			r := validChainReport()
			mutate(&r)
			// The id is built from the start, which "started at zero" blanks.
			id := "SRE:incident:" + chainIncidentID + ":1796803200"
			if !r.StartedAt.IsZero() {
				id = chainIDOf(r)
			}
			err := svc.Put(serviceCaller(), id, r)
			var v *apierror.ValidationError
			if !errors.As(err, &v) || len(repo.upserts) != 0 {
				t.Errorf("err = %v, upserts %d; want 400 and nothing stored", err, len(repo.upserts))
			}
		})
	}

	accepted := map[string]func(r *domain.CallAlertChainReport){
		"reference 100":       func(r *domain.CallAlertChainReport) { r.Reference = strings.Repeat("r", 100) },
		"priority 100":        func(r *domain.CallAlertChainReport) { r.Priority = strings.Repeat("p", 100) },
		"end reason 600":      func(r *domain.CallAlertChainReport) { r.EndReason = strings.Repeat("e", 600) },
		"role 100":            func(r *domain.CallAlertChainReport) { r.Levels[0].Role = strings.Repeat("r", 100) },
		"name 200 multi-byte": func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Name = strings.Repeat("é", 200) },
		"attempt 0":           func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Attempt = 0 },
		"attempt 20":          func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Attempt = 20 },
		"level L9":            func(r *domain.CallAlertChainReport) { r.Levels[0].Level = "L9" },
		"50 issues": func(r *domain.CallAlertChainReport) {
			r.Levels[0].Issues = make([]string, 50)
			for i := range r.Levels[0].Issues {
				r.Levels[0].Issues[i] = "NO_NUMBER"
			}
		},
		"no channel":          func(r *domain.CallAlertChainReport) { r.Channel = "" },
		"status acknowledged": func(r *domain.CallAlertChainReport) { r.Status = "acknowledged" },
		"status ended":        func(r *domain.CallAlertChainReport) { r.Status = "ended" },
		"status finished":     func(r *domain.CallAlertChainReport) { r.Status = "finished" },
		"outcome posted":      func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Outcome = "posted" },
		"outcome failed":      func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Outcome = "failed" },
		"outcome cancelled":   func(r *domain.CallAlertChainReport) { r.Levels[0].Calls[0].Outcome = "cancelled" },
	}
	for name, mutate := range accepted {
		t.Run("accepted "+name, func(t *testing.T) {
			svc, repo := moreChainService(alwaysUnrestrictedAccess{})
			r := validChainReport()
			mutate(&r)
			if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil || len(repo.upserts) != 1 {
				t.Errorf("err = %v, upserts %d; want accepted", err, len(repo.upserts))
			}
		})
	}
}

// 13. An upper-case target id is stored lower-case; nil levels and calls
// become empty lists, not null.
func TestCallAlertChainMore_PutTidiesTheSnapshot(t *testing.T) {
	t.Run("target id lower-cased", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		r := validChainReport()
		id := chainIDOf(r) // built from the lower-case id
		r.TargetID = " " + strings.ToUpper(chainIncidentID) + " "
		if err := svc.Put(serviceCaller(), id, r); err != nil {
			t.Fatal(err)
		}
		if got := repo.upserts[0]; got.TargetID != chainIncidentID || got.Snapshot.TargetID != chainIncidentID {
			t.Errorf("stored target %q / %q, want %q", got.TargetID, got.Snapshot.TargetID, chainIncidentID)
		}
	})
	t.Run("nil levels", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		r := validChainReport()
		r.Levels = nil
		if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
			t.Fatal(err)
		}
		if l := repo.upserts[0].Snapshot.Levels; l == nil || len(l) != 0 {
			t.Errorf("levels = %#v, want an empty list", l)
		}
	})
	t.Run("nil calls", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		r := validChainReport()
		r.Levels[0].Calls = nil
		if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
			t.Fatal(err)
		}
		if c := repo.upserts[0].Snapshot.Levels[0].Calls; c == nil || len(c) != 0 {
			t.Errorf("calls = %#v, want an empty list", c)
		}
	})
}

// 14. An end keeps the reported endedAt; every non-running status clears nextAt.
func TestCallAlertChainMore_EndedRows(t *testing.T) {
	t.Run("endedAt is kept", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		r := validChainReport()
		r.Status = "ended"
		end := chainStart.Add(3 * time.Minute)
		r.EndedAt = &end
		if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
			t.Fatal(err)
		}
		got := repo.upserts[0]
		if got.EndedOn == nil || !got.EndedOn.Equal(end) || got.Snapshot.EndedAt == nil || !got.Snapshot.EndedAt.Equal(end) {
			t.Errorf("EndedOn %v, snapshot EndedAt %v, want %v", got.EndedOn, got.Snapshot.EndedAt, end)
		}
	})
	next := chainStart.Add(5 * time.Minute)
	for _, status := range []string{"acknowledged", "stopped", "ended", "finished"} {
		t.Run(status+" clears nextAt", func(t *testing.T) {
			svc, repo := moreChainService(alwaysUnrestrictedAccess{})
			r := validChainReport()
			r.Status = status
			r.NextAt = &next
			if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
				t.Fatal(err)
			}
			got := repo.upserts[0]
			if got.Snapshot.NextAt != nil || got.EndedOn == nil {
				t.Errorf("nextAt %v, endedOn %v; want nextAt cleared and an end set", got.Snapshot.NextAt, got.EndedOn)
			}
		})
	}
	t.Run("running keeps nextAt", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		r := validChainReport()
		r.NextAt = &next
		if err := svc.Put(serviceCaller(), chainIDOf(r), r); err != nil {
			t.Fatal(err)
		}
		if got := repo.upserts[0]; got.Snapshot.NextAt == nil || !got.Snapshot.NextAt.Equal(next) || got.EndedOn != nil {
			t.Errorf("nextAt %v, endedOn %v; want nextAt kept, no end", got.Snapshot.NextAt, got.EndedOn)
		}
	})
}

// 15. Repository errors are returned; List asks for 10; List refuses no type.
func TestCallAlertChainMore_RepositoryAndList(t *testing.T) {
	boom := errors.New("db down")
	t.Run("upsert error", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		repo.upsertErr = boom
		r := validChainReport()
		if err := svc.Put(serviceCaller(), chainIDOf(r), r); !errors.Is(err, boom) {
			t.Errorf("err = %v, want the repository error", err)
		}
	})
	t.Run("list error", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		repo.listErr = boom
		if _, err := svc.List(pagingCaller("admin@wso2.com"), "case", chainIncidentID); !errors.Is(err, boom) {
			t.Errorf("err = %v, want the repository error", err)
		}
	})
	t.Run("list limit is 10", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		if _, err := svc.List(pagingCaller("admin@wso2.com"), "incident", chainIncidentID); err != nil {
			t.Fatal(err)
		}
		if repo.limit != 10 {
			t.Errorf("limit = %d, want 10", repo.limit)
		}
	})
	t.Run("empty target type", func(t *testing.T) {
		svc, repo := moreChainService(alwaysUnrestrictedAccess{})
		_, err := svc.List(pagingCaller("admin@wso2.com"), "", chainIncidentID)
		var v *apierror.ValidationError
		if !errors.As(err, &v) || repo.limit != 0 {
			t.Errorf("err = %v, want 400 before reading", err)
		}
	})
}
