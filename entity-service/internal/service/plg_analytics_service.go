package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// AnalyticsService serves the dashboard and the work queue.
type AnalyticsService interface {
	Dashboard(ctx context.Context, rng domain.AnalyticsRange) (*domain.DashboardAnalytics, error)
	WorkQueue(ctx context.Context, req domain.SearchWorkQueueRequest) (*domain.WorkQueueResponse, error)
	DashboardDrilldown(ctx context.Context, req domain.DashboardDrilldownRequest) (*domain.DashboardDrilldownResponse, error)
	EligibleCorporateRegistrations(ctx context.Context, req domain.EligibleRegistrationsRequest) (*domain.EligibleRegistrationsResponse, error)
}

type analyticsService struct {
	repo repository.AnalyticsRepository
}

// NewAnalyticsService wires an AnalyticsService over its repository.
func NewAnalyticsService(repo repository.AnalyticsRepository) AnalyticsService {
	return &analyticsService{repo: repo}
}

func (s *analyticsService) Dashboard(ctx context.Context, rng domain.AnalyticsRange) (*domain.DashboardAnalytics, error) {
	return s.repo.Dashboard(ctx, rng)
}

// Valid queue reasons, mirroring the CASE expression in plg_work_queue_v.
//
// The view derives the reason; this map is what stops a filter asking for one
// the view can never produce. Kept in step by hand — the view is the source of
// truth and a new branch there needs an entry here, which is the same
// arrangement entity-service has between its enums and its validXxx maps.
var validQueueReason = map[domain.QueueReason]bool{
	domain.ReasonInProgress: true,
	domain.ReasonNotStarted: true,
	domain.ReasonNoPlaybook: true,
}

func (s *analyticsService) WorkQueue(ctx context.Context, req domain.SearchWorkQueueRequest) (*domain.WorkQueueResponse, error) {
	f := req.Filters
	if err := plgValidateUUIDs("filters.ownerIds", f.OwnerIDs); err != nil {
		return nil, err
	}
	if err := plgValidateUUIDs("filters.organizationIds", f.OrganizationIDs); err != nil {
		return nil, err
	}
	if err := plgValidateUUIDs("filters.playbookIds", f.PlaybookIDs); err != nil {
		return nil, err
	}
	if err := validateEnums("filters.lifecycleStages", f.LifecycleStages, domain.ValidLifecycleStage); err != nil {
		return nil, err
	}
	if err := validateEnums("filters.reasons", f.Reasons, validQueueReason); err != nil {
		return nil, err
	}
	return s.repo.WorkQueue(ctx, f.ToFilters())
}

// drilldownDimensions are the chart segments a drill-down can open.
var drilldownDimensions = map[string]bool{
	domain.DrilldownRegion: true, domain.DrilldownEntryProduct: true, domain.DrilldownActivatedProduct: true, domain.DrilldownUTMCampaign: true,
	domain.DrilldownEmailClass: true, domain.DrilldownQualification: true,
	domain.DrilldownQualifiedByCampaign: true, domain.DrilldownTrend: true,
}

// maxDrilldownLabelRunes is the longest value ingest stores for a region or UTM source.
const maxDrilldownLabelRunes = 255

var drilldownOutcomes = map[string]bool{"ELIGIBLE": true, "MONITOR": true, "EXCLUDED": true, "NOT_ASSESSED": true}

// DashboardDrilldown lists the registrations behind one chart segment.
func (s *analyticsService) DashboardDrilldown(ctx context.Context, req domain.DashboardDrilldownRequest) (*domain.DashboardDrilldownResponse, error) {
	if !drilldownDimensions[req.Dimension] {
		return nil, &apierror.ValidationError{Msg: "dimension is not a clickable chart"}
	}
	// The label is matched as the chart printed it. Ingest stores a UTM source
	// or region up to 255 characters, spaces included, so it is checked for being
	// blank and for that length (in characters) but never trimmed.
	if strings.TrimSpace(req.Label) == "" || utf8.RuneCountInString(req.Label) > maxDrilldownLabelRunes {
		return nil, &apierror.ValidationError{Msg: "label is required and at most 255 characters"}
	}
	if req.Outcome != "" && (req.Dimension != domain.DrilldownQualifiedByCampaign || !drilldownOutcomes[req.Outcome]) {
		return nil, &apierror.ValidationError{Msg: "outcome applies only to qualifiedByCampaign: ELIGIBLE, MONITOR, EXCLUDED or NOT_ASSESSED"}
	}
	if req.Series != "" && (req.Dimension != domain.DrilldownTrend || utf8.RuneCountInString(req.Series) > maxDrilldownLabelRunes) {
		return nil, &apierror.ValidationError{Msg: "series applies only to registrationTrend, at most 255 characters"}
	}
	if req.Dimension == domain.DrilldownTrend {
		if _, err := time.Parse("2006-01-02", req.Label); err != nil {
			return nil, &apierror.ValidationError{Msg: "label must be a YYYY-MM-DD day for registrationTrend"}
		}
	}
	rng, err := parseRangeStrings(req.From, req.To)
	if err != nil {
		return nil, err
	}
	plgNormalizePagination(&req.Pagination)
	rows, total, err := s.repo.DashboardDrilldown(ctx, req, rng)
	if err != nil {
		return nil, err
	}
	return &domain.DashboardDrilldownResponse{Registrations: rows, Total: total,
		Limit: req.Pagination.Limit, Offset: req.Pagination.Offset}, nil
}

// Default and largest number of rows the weekly report's table asks for.
const (
	defaultEligibleRows = 200
	maxEligibleRows     = 1000
)

// EligibleCorporateRegistrations lists the entry registrations of the period whose owner is
// CORPORATE and whose outcome is ELIGIBLE, newest first.
func (s *analyticsService) EligibleCorporateRegistrations(ctx context.Context, req domain.EligibleRegistrationsRequest) (*domain.EligibleRegistrationsResponse, error) {
	rng, err := parseRangeStrings(req.From, req.To)
	if err != nil {
		return nil, err
	}
	switch {
	case req.Limit < 0 || req.Limit > maxEligibleRows:
		return nil, &apierror.ValidationError{Msg: fmt.Sprintf("limit must be 0 to %d", maxEligibleRows)}
	case req.Limit == 0:
		req.Limit = defaultEligibleRows
	}
	rows, total, err := s.repo.EligibleCorporateRegistrations(ctx, rng, req.Limit)
	if err != nil {
		return nil, err
	}
	return &domain.EligibleRegistrationsResponse{Registrations: rows, Total: total, Limit: req.Limit}, nil
}

// parseRangeStrings reads the optional YYYY-MM-DD from/to, as the dashboard's
// own query string does, and refuses a malformed or inverted range.
func parseRangeStrings(from, to string) (domain.AnalyticsRange, error) {
	var rng domain.AnalyticsRange
	if from != "" {
		t, err := time.Parse("2006-01-02", from)
		if err != nil {
			return rng, &apierror.ValidationError{Msg: "from must be YYYY-MM-DD"}
		}
		rng.From = &t
	}
	if to != "" {
		t, err := time.Parse("2006-01-02", to)
		if err != nil {
			return rng, &apierror.ValidationError{Msg: "to must be YYYY-MM-DD"}
		}
		rng.To = &t
	}
	if rng.From != nil && rng.To != nil && rng.To.Before(*rng.From) {
		return rng, &apierror.ValidationError{Msg: "to must not be earlier than from"}
	}
	return rng, nil
}
