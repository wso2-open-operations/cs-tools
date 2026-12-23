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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type fakeWSO2CloudMAURepo struct {
	recordedMonth time.Time
	recordedAt    time.Time
	recorded      []domain.WSO2CloudOrgMAUCount
	recordCalls   int
	recordedFinal bool
	askedOrg      string
	askedMonths   int
	months        []domain.WSO2CloudOrgMAUMonth
	// stale makes Record behave as the repository does for a batch older than the month's latest computation.
	stale bool
}

func (f *fakeWSO2CloudMAURepo) Record(_ context.Context, month, computedAt time.Time, items []domain.WSO2CloudOrgMAUCount, final bool) (int, error) {
	f.recordCalls++
	f.recordedFinal = final
	f.recordedMonth, f.recordedAt, f.recorded = month, computedAt, items
	if f.stale {
		return 0, nil
	}
	return len(items), nil
}

func mauCount(n int) *int { return &n }

func (f *fakeWSO2CloudMAURepo) OrgMonths(_ context.Context, orgID string, months int) ([]domain.WSO2CloudOrgMAUMonth, error) {
	f.askedOrg, f.askedMonths = orgID, months
	return f.months, nil
}

var mauNow = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func newMAUService(repo *fakeWSO2CloudMAURepo) *wso2CloudMAUService {
	return &wso2CloudMAUService{repo: repo, now: func() time.Time { return mauNow }}
}

func TestWSO2CloudMAURecord_StoresNormalizedCounts(t *testing.T) {
	repo := &fakeWSO2CloudMAURepo{}
	out, err := newMAUService(repo).Record(context.Background(), domain.RecordWSO2CloudMAURequest{
		Month:      "2026-11",
		ComputedAt: mauNow.Add(-time.Minute),
		Items: []domain.WSO2CloudOrgMAUItem{
			{OrgID: " 0F6C1A52-5B1E-4C39-9A51-2D7E1F3B8A01 ", ActiveUsers: mauCount(12)},
			{OrgID: "4b2d9e7c-0a3f-4e11-8c6d-7f5a2b9c1e02", ActiveUsers: mauCount(0)},
		},
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if out.Month != "2026-11" || out.Recorded != 2 {
		t.Fatalf("response = %+v", out)
	}
	if !repo.recordedMonth.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("month = %v", repo.recordedMonth)
	}
	if repo.recorded[0].OrgID != "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01" || repo.recorded[0].ActiveUsers != 12 {
		t.Fatalf("first item = %+v", repo.recorded[0])
	}
}

func TestWSO2CloudMAURecord_EmptyBatchStillRecordsTheMonth(t *testing.T) {
	repo := &fakeWSO2CloudMAURepo{}
	if _, err := newMAUService(repo).Record(context.Background(), domain.RecordWSO2CloudMAURequest{
		Month: "2026-12", ComputedAt: mauNow, Items: []domain.WSO2CloudOrgMAUItem{},
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if repo.recordCalls != 1 || len(repo.recorded) != 0 {
		t.Fatalf("calls=%d items=%d", repo.recordCalls, len(repo.recorded))
	}
}

func TestWSO2CloudMAURecord_ReportsWhatTheRepositoryWrote(t *testing.T) {
	repo := &fakeWSO2CloudMAURepo{stale: true}
	out, err := newMAUService(repo).Record(context.Background(), domain.RecordWSO2CloudMAURequest{
		Month: "2026-12", ComputedAt: mauNow,
		Items: []domain.WSO2CloudOrgMAUItem{{OrgID: "acme", ActiveUsers: mauCount(3)}},
	})
	if err != nil || out.Recorded != 0 {
		t.Fatalf("a batch older than the month's latest computation wrote %+v (err %v), want 0", out, err)
	}
}

func TestWSO2CloudMAURecord_Refusals(t *testing.T) {
	ok := domain.WSO2CloudOrgMAUItem{OrgID: "acme-org", ActiveUsers: mauCount(1)}
	tooMany := make([]domain.WSO2CloudOrgMAUItem, domain.WSO2CloudMAUMaxItems+1)
	for i := range tooMany {
		tooMany[i] = domain.WSO2CloudOrgMAUItem{OrgID: fmt.Sprintf("org-%d", i), ActiveUsers: mauCount(0)}
	}
	none := []domain.WSO2CloudOrgMAUItem{}
	cases := []struct {
		name string
		req  domain.RecordWSO2CloudMAURequest
		want string
	}{
		{"bad month", domain.RecordWSO2CloudMAURequest{Month: "2026-13", ComputedAt: mauNow, Items: none}, "month must be a month"},
		{"day given", domain.RecordWSO2CloudMAURequest{Month: "2026-11-01", ComputedAt: mauNow, Items: none}, "month must be a month"},
		{"future month", domain.RecordWSO2CloudMAURequest{Month: "2027-01", ComputedAt: mauNow, Items: none}, "after the current month"},
		{"ancient month", domain.RecordWSO2CloudMAURequest{Month: "1999-12", ComputedAt: mauNow, Items: none}, "from 2000 on"},
		{"no computedAt", domain.RecordWSO2CloudMAURequest{Month: "2026-11", Items: none}, "computedAt is required"},
		{"future computedAt", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow.Add(time.Hour), Items: none}, "in the future"},
		{"computedAt before month", domain.RecordWSO2CloudMAURequest{Month: "2026-12", ComputedAt: mauNow.AddDate(0, -1, 0), Items: none}, "before the month starts"},
		{"missing items", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow}, "items is required"},
		{"missing activeUsers", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow,
			Items: []domain.WSO2CloudOrgMAUItem{{OrgID: "acme"}}}, "items[0].activeUsers is required"},
		{"too many items", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow, Items: tooMany}, "at most 500"},
		{"empty org id", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow,
			Items: []domain.WSO2CloudOrgMAUItem{{OrgID: " ", ActiveUsers: mauCount(0)}}}, "items[0].orgId must be an organization id"},
		{"odd org id", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow,
			Items: []domain.WSO2CloudOrgMAUItem{ok, {OrgID: "acme/../x", ActiveUsers: mauCount(0)}}}, "items[1].orgId must be an organization id"},
		{"duplicate org id", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow,
			Items: []domain.WSO2CloudOrgMAUItem{ok, {OrgID: "ACME-ORG", ActiveUsers: mauCount(0)}}}, "items[1].orgId appears more than once"},
		{"negative count", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow,
			Items: []domain.WSO2CloudOrgMAUItem{{OrgID: "acme", ActiveUsers: mauCount(-1)}}}, "between 0 and"},
		{"huge count", domain.RecordWSO2CloudMAURequest{Month: "2026-11", ComputedAt: mauNow,
			Items: []domain.WSO2CloudOrgMAUItem{{OrgID: "acme", ActiveUsers: mauCount(maxWSO2CloudMAUCount + 1)}}}, "between 0 and"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeWSO2CloudMAURepo{}
			_, err := newMAUService(repo).Record(context.Background(), tc.req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) || !strings.Contains(ve.Msg, tc.want) {
				t.Fatalf("err = %v, want a ValidationError containing %q", err, tc.want)
			}
			if repo.recordCalls != 0 {
				t.Fatal("a refused batch must write nothing")
			}
		})
	}
}

func TestWSO2CloudMAUOrgMonths(t *testing.T) {
	repo := &fakeWSO2CloudMAURepo{}
	svc := newMAUService(repo)

	out, err := svc.OrgMonths(context.Background(), "ACME", "")
	if err != nil {
		t.Fatalf("OrgMonths: %v", err)
	}
	if repo.askedOrg != "acme" || repo.askedMonths != domain.WSO2CloudMAUDefaultMonths {
		t.Fatalf("asked %q for %d months", repo.askedOrg, repo.askedMonths)
	}
	if out.Months == nil || len(out.Months) != 0 {
		t.Fatalf("no computed months must be an empty list, got %#v", out.Months)
	}

	if _, err := svc.OrgMonths(context.Background(), "acme", "24"); err != nil || repo.askedMonths != 24 {
		t.Fatalf("months=24: err=%v asked=%d", err, repo.askedMonths)
	}
	for _, bad := range []string{"0", "25", "x", "-1", "1.5"} {
		if _, err := svc.OrgMonths(context.Background(), "acme", bad); err == nil {
			t.Fatalf("months=%q accepted", bad)
		}
	}
	if _, err := svc.OrgMonths(context.Background(), "acme org", ""); err == nil {
		t.Fatal("an org id with a space was accepted")
	}
}

// TestWSO2CloudMAURecord_PassesFinal pins that the batch's final flag reaches the repository, which marks the month
// complete only on the computation's last batch.
func TestWSO2CloudMAURecord_PassesFinal(t *testing.T) {
	for _, final := range []bool{false, true} {
		repo := &fakeWSO2CloudMAURepo{}
		if _, err := newMAUService(repo).Record(context.Background(), domain.RecordWSO2CloudMAURequest{
			Month: "2026-11", ComputedAt: mauNow.Add(-time.Minute), Items: []domain.WSO2CloudOrgMAUItem{}, Final: final,
		}); err != nil {
			t.Fatal(err)
		}
		if repo.recordedFinal != final {
			t.Fatalf("final = %v, want %v", repo.recordedFinal, final)
		}
	}
}
