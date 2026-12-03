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
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// fakeLeadRepos implements both repositories the lead service reads, and counts the loads.
type fakeLeadRepos struct {
	mu             sync.Mutex
	rows           []domain.ProductDiscussionDashboardRow
	listRows       int
	listMappings   int
	listPolicies   int
	listStatuses   int
	snapshotsAsked [][2]string
	replacedDate   string
	replacedRows   []domain.ProductLeadSnapshotRow
	deletedBefore  string
	deleteCount    int
	failRows       error
}

func (f *fakeLeadRepos) ListRows(context.Context) ([]domain.ProductDiscussionDashboardRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listRows++
	return f.rows, f.failRows
}
func (f *fakeLeadRepos) ListMappings(context.Context) ([]domain.ProductDiscussionDashboardMapping, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listMappings++
	return leadMaps, nil
}
func (f *fakeLeadRepos) ListLeads(context.Context) ([]domain.ProductDiscussionLead, error) {
	return nil, nil
}
func (f *fakeLeadRepos) ListPolicies(context.Context) ([]domain.ProductLeadPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listPolicies++
	return leadPolicies(), nil
}
func (f *fakeLeadRepos) ListStatuses(context.Context) ([]domain.ProductLeadStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listStatuses++
	return leadStatuses, nil
}
func (f *fakeLeadRepos) ReplaceSnapshot(_ context.Context, date string, rows []domain.ProductLeadSnapshotRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replacedDate, f.replacedRows = date, rows
	return nil
}
func (f *fakeLeadRepos) DeleteSnapshotsBefore(_ context.Context, date string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedBefore = date
	return f.deleteCount, nil
}
func (f *fakeLeadRepos) ListSnapshots(_ context.Context, from, to string) ([]domain.ProductLeadSnapshotRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshotsAsked = append(f.snapshotsAsked, [2]string{from, to})
	return nil, nil
}

func newLeadService(f *fakeLeadRepos, now func() time.Time, ttl time.Duration) ProductLeadDashboardService {
	return NewProductLeadDashboardService(f, f, now, ttl)
}

func TestLeadServiceValidation(t *testing.T) {
	f := &fakeLeadRepos{rows: []domain.ProductDiscussionDashboardRow{leadRow(1, "P1", nil, nil)}}
	svc := newLeadService(f, func() time.Time { return dashNow }, 0)
	ctx := context.Background()
	isBadRequest := func(err error) bool {
		var ve *apierror.ValidationError
		return errors.As(err, &ve)
	}
	type itemsReq = ProductLeadItemsRequest
	for name, req := range map[string]itemsReq{
		"unknown product":            {Products: []string{"Nope"}},
		"unknown priority":           {Priorities: []string{"P7"}},
		"unknown bucket":             {Bucket: "bad", Clock: "resolution"},
		"clock bucket without clock": {Bucket: "violated"},
		"unknown clock":              {Bucket: "violated", Clock: "both"},
		"unknown ack bucket":         {AcknowledgementBuckets: []string{"violated", "x"}},
		"unknown res bucket":         {ResolutionBuckets: []string{"x"}},
		"unknown sort":               {Sort: "title"},
		"unknown order":              {Order: "up"},
		"limit zero":                 {Limit: "0"},
		"limit over max":             {Limit: "101"},
		"limit not a number":         {Limit: "ten"},
		"negative offset":            {Offset: "-1"},
		"unknown status":             {Statuses: []string{"bogus"}},
		"status is case-sensitive":   {Statuses: []string{"open"}},
	} {
		if _, err := svc.Items(ctx, req); !isBadRequest(err) {
			t.Errorf("items %s: error = %v, want a validation error", name, err)
		}
	}
	for name, req := range map[string]itemsReq{
		"defaults":                 {},
		"no-clock buckets":         {Bucket: "attention"},
		"clock bucket with clock":  {Bucket: "paused", Clock: "acknowledgement"},
		"limit max":                {Limit: "100", Offset: "5"},
		"all sorts and orders":     {Sort: "resolutionPercentage", Order: "asc"},
		"known statuses":           {Statuses: []string{"OPEN", "REOPENED", "WAITING_ON_CS", "OTHER"}},
		"repeatable bucket filter": {AcknowledgementBuckets: []string{"none", "paused"}},
	} {
		if _, err := svc.Items(ctx, req); err != nil {
			t.Errorf("items %s: %v", name, err)
		}
	}
	if res, err := svc.Items(ctx, itemsReq{}); err != nil || res.Limit != 20 || res.Offset != 0 {
		t.Errorf("default paging = %+v, %v, want limit 20 offset 0", res, err)
	}

	for name, req := range map[string]ProductLeadTimeseriesRequest{
		"clock missing":                {Metric: "violated"},
		"default metric needs a clock": {},
		"unknown clock":                {Clock: "x"},
		"unknown metric":               {Clock: "resolution", Metric: "breached"},
		"unknown groupBy":              {Clock: "resolution", GroupBy: "product"},
		"days too small":               {Clock: "resolution", Days: "6"},
		"days too big":                 {Clock: "resolution", Days: "366"},
		"days not number":              {Clock: "resolution", Days: "x"},
		"unknown product":              {Clock: "resolution", Products: []string{"Nope"}},
	} {
		if _, err := svc.Timeseries(ctx, req); !isBadRequest(err) {
			t.Errorf("timeseries %s: error = %v, want a validation error", name, err)
		}
	}
	for name, req := range map[string]ProductLeadTimeseriesRequest{
		"open needs no clock": {Metric: "open"},
		"defaults":            {Clock: "acknowledgement"},
		"bounds":              {Clock: "resolution", Days: "365", Metric: "atRisk", GroupBy: "none"},
		"min days":            {Clock: "resolution", Days: "7"},
	} {
		if _, err := svc.Timeseries(ctx, req); err != nil {
			t.Errorf("timeseries %s: %v", name, err)
		}
	}
	if ts, _ := svc.Timeseries(ctx, ProductLeadTimeseriesRequest{Clock: "resolution"}); ts.Days != 30 || ts.Metric != "violated" || ts.GroupBy != "priority" {
		t.Errorf("timeseries defaults = %d %s %s", ts.Days, ts.Metric, ts.GroupBy)
	}
	if _, err := svc.Overview(ctx, ProductLeadDashboardRequest{Priorities: []string{"P7"}}); !isBadRequest(err) {
		t.Errorf("overview with an unknown priority: %v", err)
	}
	if _, err := svc.Overview(ctx, ProductLeadDashboardRequest{Products: []string{"Nope"}}); !isBadRequest(err) {
		t.Errorf("overview with an unknown product: %v", err)
	}
}

func TestLeadServiceAsksForTheRightSnapshotDays(t *testing.T) {
	f := &fakeLeadRepos{}
	svc := newLeadService(f, func() time.Time { return dashNow }, 0)
	if _, err := svc.Overview(context.Background(), ProductLeadDashboardRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Timeseries(context.Background(), ProductLeadTimeseriesRequest{Clock: "resolution", Days: "7"}); err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"2026-11-03", "2026-11-17"}, {"2026-11-12", "2026-11-17"}}
	if len(f.snapshotsAsked) != 2 || f.snapshotsAsked[0] != want[0] || f.snapshotsAsked[1] != want[1] {
		t.Errorf("snapshot ranges = %v, want %v", f.snapshotsAsked, want)
	}
}

func TestLeadServiceCache(t *testing.T) {
	ctx := context.Background()
	now := dashNow
	clock := func() time.Time { return now }
	read := func(svc ProductLeadDashboardService) {
		t.Helper()
		if _, err := svc.Overview(ctx, ProductLeadDashboardRequest{}); err != nil {
			t.Fatal(err)
		}
	}

	f := &fakeLeadRepos{}
	svc := newLeadService(f, clock, 30*time.Second)
	read(svc)
	read(svc)
	if f.listRows != 1 || f.listMappings != 1 || f.listPolicies != 1 || f.listStatuses != 1 {
		t.Errorf("two reads inside the TTL loaded rows %d mappings %d policies %d statuses %d times, want once each", f.listRows, f.listMappings, f.listPolicies, f.listStatuses)
	}
	now = now.Add(31 * time.Second)
	read(svc)
	if f.listRows != 2 {
		t.Errorf("a read after the TTL loaded rows %d times, want 2", f.listRows)
	}

	// The snapshot write never uses the cache, and does not fill it.
	if _, err := svc.WriteSnapshot(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if f.listRows != 3 {
		t.Errorf("the snapshot write loaded rows %d times in all, want 3", f.listRows)
	}
	read(svc)
	if f.listRows != 3 {
		t.Errorf("a read after the write (inside the TTL) loaded rows %d times, want 3", f.listRows)
	}

	// A TTL of 0 disables the cache.
	f = &fakeLeadRepos{}
	svc = newLeadService(f, clock, 0)
	read(svc)
	read(svc)
	if f.listRows != 2 {
		t.Errorf("ttl 0: rows loaded %d times, want 2", f.listRows)
	}

	// Concurrent reads share one load and are race free.
	f = &fakeLeadRepos{rows: []domain.ProductDiscussionDashboardRow{leadRow(1, "P1", leadClockOf("violated"), nil)}}
	svc = newLeadService(f, clock, time.Minute)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Items(ctx, ProductLeadItemsRequest{}); err != nil {
				t.Error(err)
			}
			if _, err := svc.Overview(ctx, ProductLeadDashboardRequest{}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if f.listRows != 1 {
		t.Errorf("16 concurrent reads loaded rows %d times, want 1", f.listRows)
	}

	// A failed load is not cached.
	f = &fakeLeadRepos{failRows: errors.New("boom")}
	svc = newLeadService(f, clock, time.Minute)
	if _, err := svc.Overview(ctx, ProductLeadDashboardRequest{}); err == nil {
		t.Fatal("expected the load error")
	}
	f.failRows = nil
	read(svc)
}

func TestLeadServiceStandingIsNotCached(t *testing.T) {
	// The cached rows are evaluated at each request's own now: a clock 7h into 8h is at risk,
	// two hours later (inside the TTL, so the rows are not loaded again) it is violated.
	f := &fakeLeadRepos{rows: []domain.ProductDiscussionDashboardRow{leadRow(1, "P1", nil, leadClockOf("atRisk"))}}
	now := dashNow
	svc := newLeadService(f, func() time.Time { return now }, 6*time.Hour)
	ov, _ := svc.Overview(context.Background(), ProductLeadDashboardRequest{})
	if ov.Hero.AtRisk.Resolution.N != 1 || ov.Hero.Violated.Resolution.N != 0 {
		t.Fatalf("before: %+v", ov.Hero)
	}
	now = now.Add(2 * time.Hour)
	ov, _ = svc.Overview(context.Background(), ProductLeadDashboardRequest{})
	if f.listRows != 1 || ov.Hero.Violated.Resolution.N != 1 || ov.Hero.AtRisk.Resolution.N != 0 {
		t.Errorf("after: rows loaded %d times, hero %+v, want 1 load and the clock now violated", f.listRows, ov.Hero)
	}
}

func TestLeadServiceWriteSnapshot(t *testing.T) {
	// The date is the Asia/Kolkata calendar day of the instant.
	late := time.Date(2026, 11, 18, 18, 25, 0, 0, time.UTC) // 23:55 IST
	f := &fakeLeadRepos{deleteCount: 7, rows: []domain.ProductDiscussionDashboardRow{
		leadRow(1, "P1", leadClockOf("violated"), leadClockOf("onTrack")), leadRow(2, "P2", nil, nil),
	}}
	closed := leadRow(3, "P1", nil, nil)
	closed.GitHubState = "CLOSED"
	f.rows = append(f.rows, closed)
	res, err := newLeadService(f, func() time.Time { return late }, time.Minute).WriteSnapshot(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if res != (domain.ProductLeadSnapshotResult{SnapshotDate: "2026-11-18", Written: 2, Deleted: 7}) {
		t.Errorf("result = %+v", res)
	}
	if f.replacedDate != "2026-11-18" || len(f.replacedRows) != 2 {
		t.Errorf("replaced %s with %d rows", f.replacedDate, len(f.replacedRows))
	}
	if f.deletedBefore != "2025-10-14" { // 400 days before 18 Nov 2026
		t.Errorf("deleted before %s, want 2025-10-14", f.deletedBefore)
	}
	// Just after midnight UTC+5:30 the date has moved on though UTC has not.
	early := time.Date(2026, 11, 18, 18, 35, 0, 0, time.UTC) // 00:05 IST on the 19th
	res, _ = newLeadService(f, func() time.Time { return early }, 0).WriteSnapshot(context.Background(), "")
	if res.SnapshotDate != "2026-11-19" {
		t.Errorf("snapshot date = %s, want 2026-11-19", res.SnapshotDate)
	}
}

func TestLeadServiceSnapshotDateParameter(t *testing.T) {
	now := time.Date(2026, 11, 18, 18, 35, 0, 0, time.UTC) // 00:05 IST on 19 Nov
	for _, c := range []struct {
		date, want string
		ok         bool
	}{
		{"", "2026-11-19", true},
		{"2026-11-19", "2026-11-19", true},
		{"2026-11-18", "2026-11-18", true}, // yesterday in Asia/Kolkata
		{"2026-11-17", "", false},
		{"2026-11-20", "", false},
		{"2026-11-1", "", false},
		{"18-11-2026", "", false},
		{"yesterday", "", false},
	} {
		f := &fakeLeadRepos{}
		res, err := newLeadService(f, func() time.Time { return now }, 0).WriteSnapshot(context.Background(), c.date)
		if c.ok {
			if err != nil || res.SnapshotDate != c.want || f.replacedDate != c.want {
				t.Errorf("date %q: %+v, %v, replaced %q, want %s", c.date, res, err, f.replacedDate, c.want)
			}
			// Retention stays relative to today, whatever the label.
			if f.deletedBefore != "2025-10-15" {
				t.Errorf("date %q: deleted before %s, want 2025-10-15", c.date, f.deletedBefore)
			}
			continue
		}
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || f.replacedDate != "" || f.listRows != 0 {
			t.Errorf("date %q: error %v (replaced %q, rows loaded %d), want a validation error before any work", c.date, err, f.replacedDate, f.listRows)
		}
	}
}
