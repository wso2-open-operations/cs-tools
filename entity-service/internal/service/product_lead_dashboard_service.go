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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// ProductLeadSnapshotRetentionDays is how long a snapshot row is kept.
const ProductLeadSnapshotRetentionDays = 400

const (
	leadDefaultDays  = 30
	leadMinDays      = 7
	leadMaxDays      = 365
	leadDefaultLimit = 20
	leadMaxLimit     = 100
)

// ProductLeadDashboardRequest is a request of the overview: both lists are repeatable query
// parameters ("Unmapped:<owner>/<repository>" names an unmapped repository, priority "none"
// the untracked ones).
type ProductLeadDashboardRequest struct {
	Products, Priorities []string
}

// ProductLeadTimeseriesRequest is a request of the trend. Days is the raw query value.
type ProductLeadTimeseriesRequest struct {
	Clock, Metric, GroupBy, Days string
	Products                     []string
}

// ProductLeadItemsRequest is a request of the items list; Limit and Offset are the raw
// query values.
type ProductLeadItemsRequest struct {
	Bucket, Clock                             string
	Products, Priorities, Statuses            []string
	AcknowledgementBuckets, ResolutionBuckets []string
	Q, Sort, Order, Limit, Offset             string
}

// ProductLeadDashboardService answers the three product-lead reads and writes the daily
// snapshot.
type ProductLeadDashboardService interface {
	Overview(ctx context.Context, req ProductLeadDashboardRequest) (domain.ProductLeadDashboard, error)
	Timeseries(ctx context.Context, req ProductLeadTimeseriesRequest) (domain.ProductLeadTimeseries, error)
	Items(ctx context.Context, req ProductLeadItemsRequest) (domain.ProductLeadItems, error)
	// WriteSnapshot stores the live state under date (YYYY-MM-DD, Asia/Kolkata; today or
	// yesterday; empty is today) and prunes the snapshots older than 400 days before today.
	// It reads the database, never the cache.
	WriteSnapshot(ctx context.Context, date string) (domain.ProductLeadSnapshotResult, error)
}

// leadData is what a read loads from the database; the standing is computed from it per
// request and never cached.
type leadData struct {
	rows     []domain.ProductDiscussionDashboardRow
	mappings []domain.ProductDiscussionDashboardMapping
	policies []domain.ProductLeadPolicy
	statuses []domain.ProductLeadStatus
}

type productLeadDashboardService struct {
	dash repository.ProductDiscussionDashboardRepository
	lead repository.ProductLeadDashboardRepository
	now  func() time.Time
	loc  *time.Location
	ttl  time.Duration

	mu       sync.Mutex
	cached   *leadData
	cachedAt time.Time
}

// NewProductLeadDashboardService wires the service. cacheTTL is how long the loaded rows,
// mappings, policies and status map are reused (0: not at all); now defaults to time.Now.
func NewProductLeadDashboardService(dash repository.ProductDiscussionDashboardRepository, lead repository.ProductLeadDashboardRepository,
	now func() time.Time, cacheTTL time.Duration) ProductLeadDashboardService {
	loc, err := time.LoadLocation(ProductDiscussionDashboardTimezone)
	if err != nil {
		loc = time.FixedZone(ProductDiscussionDashboardTimezone, 5*3600+30*60) // no tz database: the offset has no DST
	}
	if now == nil {
		now = time.Now
	}
	return &productLeadDashboardService{dash: dash, lead: lead, now: now, loc: loc, ttl: cacheTTL}
}

func (s *productLeadDashboardService) loadData(ctx context.Context) (*leadData, error) {
	d := &leadData{}
	var err error
	if d.rows, err = s.dash.ListRows(ctx); err != nil {
		return nil, err
	}
	if d.mappings, err = s.dash.ListMappings(ctx); err != nil {
		return nil, err
	}
	if d.policies, err = s.lead.ListPolicies(ctx); err != nil {
		return nil, err
	}
	if d.statuses, err = s.lead.ListStatuses(ctx); err != nil {
		return nil, err
	}
	return d, nil
}

// data returns the loaded data, from the cache while it is younger than the TTL. The lock is
// held while loading, so concurrent requests share one load.
func (s *productLeadDashboardService) data(ctx context.Context, now time.Time) (*leadData, error) {
	if s.ttl <= 0 {
		return s.loadData(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != nil && now.Sub(s.cachedAt) < s.ttl && !now.Before(s.cachedAt) {
		return s.cached, nil
	}
	d, err := s.loadData(ctx)
	if err != nil {
		return nil, err
	}
	s.cached, s.cachedAt = d, now
	return d, nil
}

func (s *productLeadDashboardService) model(ctx context.Context, now time.Time) (*leadModel, error) {
	d, err := s.data(ctx, now)
	if err != nil {
		return nil, err
	}
	return newLeadModel(d.rows, d.mappings, d.policies, d.statuses, now, s.loc), nil
}

func (s *productLeadDashboardService) Overview(ctx context.Context, req ProductLeadDashboardRequest) (domain.ProductLeadDashboard, error) {
	now := s.now()
	m, err := s.model(ctx, now)
	if err != nil {
		return domain.ProductLeadDashboard{}, err
	}
	f, err := m.newFilter(req.Products, req.Priorities)
	if err != nil {
		return domain.ProductLeadDashboard{}, err
	}
	dates := leadDates(now, s.loc, leadSparkDays)
	snaps, err := s.lead.ListSnapshots(ctx, dates[0], dates[leadSparkDays-2])
	if err != nil {
		return domain.ProductLeadDashboard{}, err
	}
	return m.overview(f, snaps), nil
}

func leadValidationError(msg string) error { return &apierror.ValidationError{Msg: msg} }

func leadOneOf(field, value string, allowed ...string) error {
	if leadContains(allowed, value) {
		return nil
	}
	return leadValidationError(field + " must be one of " + strings.Join(allowed, ", "))
}

// leadInt parses an optional integer query value within [min, max].
func leadInt(field, raw string, def, min, max int) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < min || n > max {
		return 0, leadValidationError(field + " must be a whole number from " + strconv.Itoa(min) + " to " + strconv.Itoa(max))
	}
	return n, nil
}

func (s *productLeadDashboardService) Timeseries(ctx context.Context, req ProductLeadTimeseriesRequest) (domain.ProductLeadTimeseries, error) {
	clock := strings.TrimSpace(req.Clock)
	metric := strings.TrimSpace(req.Metric)
	groupBy := strings.TrimSpace(req.GroupBy)
	if metric == "" {
		metric = "violated"
	}
	if groupBy == "" {
		groupBy = "priority"
	}
	if err := leadOneOf("metric", metric, "violated", "atRisk", "open"); err != nil {
		return domain.ProductLeadTimeseries{}, err
	}
	if err := leadOneOf("groupBy", groupBy, "priority", "none"); err != nil {
		return domain.ProductLeadTimeseries{}, err
	}
	if clock == "" && metric != "open" {
		return domain.ProductLeadTimeseries{}, leadValidationError("clock is required unless metric is open")
	}
	if clock != "" {
		if err := leadOneOf("clock", clock, LeadClockAcknowledgement, LeadClockResolution); err != nil {
			return domain.ProductLeadTimeseries{}, err
		}
	}
	days, err := leadInt("days", req.Days, leadDefaultDays, leadMinDays, leadMaxDays)
	if err != nil {
		return domain.ProductLeadTimeseries{}, err
	}
	now := s.now()
	m, err := s.model(ctx, now)
	if err != nil {
		return domain.ProductLeadTimeseries{}, err
	}
	f, err := m.newFilter(req.Products, nil)
	if err != nil {
		return domain.ProductLeadTimeseries{}, err
	}
	dates := leadDates(now, s.loc, days)
	snaps, err := s.lead.ListSnapshots(ctx, dates[0], dates[days-2])
	if err != nil {
		return domain.ProductLeadTimeseries{}, err
	}
	return m.timeseries(f, days, metric, groupBy, clock, snaps), nil
}

func (s *productLeadDashboardService) Items(ctx context.Context, req ProductLeadItemsRequest) (domain.ProductLeadItems, error) {
	q := leadItemQuery{Bucket: strings.TrimSpace(req.Bucket), Clock: strings.TrimSpace(req.Clock), Q: strings.TrimSpace(req.Q),
		Sort: strings.TrimSpace(req.Sort), Order: strings.TrimSpace(req.Order)}
	fail := func(err error) (domain.ProductLeadItems, error) { return domain.ProductLeadItems{}, err }
	if q.Clock != "" {
		if err := leadOneOf("clock", q.Clock, LeadClockAcknowledgement, LeadClockResolution); err != nil {
			return fail(err)
		}
	}
	if q.Bucket != "" {
		if leadContains(leadSLABuckets, q.Bucket) {
			if q.Clock == "" {
				return fail(leadValidationError("bucket " + q.Bucket + " needs clock"))
			}
		} else if err := leadOneOf("bucket", q.Bucket, append(append([]string{}, leadSLABuckets...), leadBucketProductSide, leadBucketAttention, leadBucketUntracked)...); err != nil {
			return fail(err)
		}
	}
	var err error
	for _, c := range []struct {
		field string
		in    []string
		out   *[]string
	}{
		{"acknowledgementBuckets", req.AcknowledgementBuckets, &q.AckBuckets},
		{"resolutionBuckets", req.ResolutionBuckets, &q.ResBuckets},
	} {
		for _, v := range c.in {
			if v = strings.TrimSpace(v); v == "" {
				continue
			}
			if err = leadOneOf(c.field, v, leadSLABuckets...); err != nil {
				return fail(err)
			}
			*c.out = append(*c.out, v)
		}
	}
	for _, v := range req.Statuses {
		if v = strings.TrimSpace(v); v != "" {
			q.Statuses = append(q.Statuses, v)
		}
	}
	if q.Sort == "" {
		q.Sort = leadSortSLAPercentage
	}
	if err = leadOneOf("sort", q.Sort, leadSortSLAPercentage, leadSortAckPercentage, leadSortResPercentage, leadSortCreated, leadSortUpdated); err != nil {
		return fail(err)
	}
	if q.Order == "" {
		q.Order = "desc"
	}
	if err = leadOneOf("order", q.Order, "desc", "asc"); err != nil {
		return fail(err)
	}
	if q.Limit, err = leadInt("limit", req.Limit, leadDefaultLimit, 1, leadMaxLimit); err != nil {
		return fail(err)
	}
	if q.Offset, err = leadInt("offset", req.Offset, 0, 0, 1<<30); err != nil {
		return fail(err)
	}
	m, err := s.model(ctx, s.now())
	if err != nil {
		return fail(err)
	}
	if q.Filter, err = m.newFilter(req.Products, req.Priorities); err != nil {
		return fail(err)
	}
	for _, st := range q.Statuses {
		known := false
		for _, o := range m.statusOptions {
			known = known || o.Status == st
		}
		if !known {
			return fail(leadValidationError("statuses: unknown status " + strconv.Quote(st)))
		}
	}
	return m.items(q), nil
}

func (s *productLeadDashboardService) WriteSnapshot(ctx context.Context, dateRaw string) (domain.ProductLeadSnapshotResult, error) {
	now := s.now()
	today := leadDayStart(now, s.loc)
	date := today.Format(leadDateLayout)
	if dateRaw = strings.TrimSpace(dateRaw); dateRaw != "" {
		d, err := time.ParseInLocation(leadDateLayout, dateRaw, s.loc)
		if err != nil || d.Format(leadDateLayout) != dateRaw {
			return domain.ProductLeadSnapshotResult{}, leadValidationError("date must be a date, formatted YYYY-MM-DD")
		}
		if dateRaw != date && dateRaw != today.AddDate(0, 0, -1).Format(leadDateLayout) {
			return domain.ProductLeadSnapshotResult{}, leadValidationError("date must be today or yesterday (Asia/Kolkata)")
		}
		date = dateRaw
	}
	rows, err := s.dash.ListRows(ctx)
	if err != nil {
		return domain.ProductLeadSnapshotResult{}, err
	}
	// The product is not stored, so no mapping or policy is needed.
	m := newLeadModel(rows, nil, nil, nil, now, s.loc)
	snapshot := m.snapshotRows()
	if err := s.lead.ReplaceSnapshot(ctx, date, snapshot); err != nil {
		return domain.ProductLeadSnapshotResult{}, err
	}
	deleted, err := s.lead.DeleteSnapshotsBefore(ctx, today.AddDate(0, 0, -ProductLeadSnapshotRetentionDays).Format(leadDateLayout))
	if err != nil {
		return domain.ProductLeadSnapshotResult{}, err
	}
	return domain.ProductLeadSnapshotResult{SnapshotDate: date, Written: len(snapshot), Deleted: deleted}, nil
}
