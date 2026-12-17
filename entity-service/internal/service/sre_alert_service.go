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
	"slices"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// SRE alert search paging: 20 by default, at most 100 a page.
const (
	sreAlertDefaultLimit = 20
	sreAlertMaxLimit     = 100
)

// Facets come from the last 30 days of alerts, at most 200 values each.
const (
	sreAlertFacetWindow = 30 * 24 * time.Hour
	sreAlertFacetLimit  = 200
)

// The deployment panel lists at most 100 alerts, from 2 minutes either side of the incident's first alert unless
// WithDeploymentPanel says otherwise (ALERT_SMART_GROUP_WINDOW).
const (
	sreAlertDeploymentLimit         = 100
	sreAlertDefaultSmartGroupWindow = 2 * time.Minute
)

// SreAlertService serves the portal's Alerts pages from the alert table.
type SreAlertService interface {
	Search(ctx context.Context, req domain.SearchSreAlertsRequest) (domain.SearchSreAlertsResponse, error)
	Get(ctx context.Context, idOrNumber string) (domain.SreAlertDetail, error)
	Facets(ctx context.Context) (domain.SreAlertFacets, error)
	// DeploymentAlerts is an incident's deployment panel: other alerts of its first alert's service and environment
	// around that alert, received within the smart group window.
	DeploymentAlerts(ctx context.Context, incidentID string) (domain.IncidentDeploymentAlerts, error)
}

type sreAlertService struct {
	repo             repository.SreAlertRepository
	now              func() time.Time
	smartGroupWindow time.Duration
	defaultServiceID string
}

// SreAlertServiceOption configures NewSreAlertService.
type SreAlertServiceOption func(*sreAlertService)

// WithDeploymentPanel sets the deployment panel's window (ALERT_SMART_GROUP_WINDOW) and the default service
// (INCIDENT_DEFAULT_SERVICE_ID, "" when unset), whose incidents get no panel.
func WithDeploymentPanel(window time.Duration, defaultServiceID string) SreAlertServiceOption {
	return func(s *sreAlertService) {
		s.smartGroupWindow, s.defaultServiceID = window, strings.TrimSpace(defaultServiceID)
	}
}

// NewSreAlertService returns the service behind /sre-alerts and the incident deployment panel.
func NewSreAlertService(repo repository.SreAlertRepository, opts ...SreAlertServiceOption) SreAlertService {
	s := &sreAlertService{repo: repo, now: time.Now, smartGroupWindow: sreAlertDefaultSmartGroupWindow}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *sreAlertService) Search(ctx context.Context, req domain.SearchSreAlertsRequest) (domain.SearchSreAlertsResponse, error) {
	f := req.Filters
	switch f.Incident {
	case "", domain.SreAlertIncidentAll, domain.SreAlertIncidentLinked, domain.SreAlertIncidentUnlinked:
	default:
		return domain.SearchSreAlertsResponse{}, &apierror.ValidationError{Msg: "filters.incident must be all, linked or unlinked"}
	}
	if f.IncidentID != "" && !validate.IsUUID(f.IncidentID) {
		return domain.SearchSreAlertsResponse{}, &apierror.ValidationError{Msg: "filters.incidentId must be a UUID"}
	}
	for _, t := range f.Tiers {
		if t != domain.SreAlertTierPriority && t != domain.SreAlertTierStandard {
			return domain.SearchSreAlertsResponse{}, &apierror.ValidationError{Msg: "filters.tiers must be priority or standard"}
		}
	}
	if f.ReceivedFrom != nil && f.ReceivedTo != nil && !f.ReceivedFrom.Before(*f.ReceivedTo) {
		return domain.SearchSreAlertsResponse{}, &apierror.ValidationError{Msg: "filters.receivedFrom must be before filters.receivedTo"}
	}
	sort := domain.SreAlertSort{Field: "receivedOn", Order: "desc"}
	if req.SortBy != nil {
		if req.SortBy.Field != "" {
			if !slices.Contains(domain.SreAlertSortFields, req.SortBy.Field) {
				return domain.SearchSreAlertsResponse{}, &apierror.ValidationError{Msg: "sortBy.field must be receivedOn, number, severity, environment or service"}
			}
			sort.Field = req.SortBy.Field
		}
		switch strings.ToLower(req.SortBy.Order) {
		case "":
		case "asc", "desc":
			sort.Order = strings.ToLower(req.SortBy.Order)
		default:
			return domain.SearchSreAlertsResponse{}, &apierror.ValidationError{Msg: "sortBy.order must be asc or desc"}
		}
	}
	offset, limit := 0, sreAlertDefaultLimit
	if p := req.Pagination; p != nil {
		if p.Offset < 0 || p.Limit < 0 {
			return domain.SearchSreAlertsResponse{}, &apierror.ValidationError{Msg: "pagination.offset and pagination.limit must not be negative"}
		}
		offset = p.Offset
		if p.Limit > 0 {
			limit = min(p.Limit, sreAlertMaxLimit)
		}
	}
	alerts, total, err := s.repo.Search(ctx, f, sort, offset, limit)
	if err != nil {
		return domain.SearchSreAlertsResponse{}, err
	}
	if alerts == nil {
		alerts = []domain.SreAlertListItem{}
	}
	return domain.SearchSreAlertsResponse{Alerts: alerts, Total: total, Offset: offset, Limit: limit}, nil
}

func (s *sreAlertService) Get(ctx context.Context, idOrNumber string) (domain.SreAlertDetail, error) {
	idOrNumber = strings.TrimSpace(idOrNumber)
	if idOrNumber == "" {
		return domain.SreAlertDetail{}, &apierror.ValidationError{Msg: "alert id is required"}
	}
	d, err := s.repo.Get(ctx, idOrNumber)
	if err != nil {
		return domain.SreAlertDetail{}, err
	}
	if d == nil {
		return domain.SreAlertDetail{}, &apierror.NotFoundError{Msg: "alert not found"}
	}
	return *d, nil
}

func (s *sreAlertService) Facets(ctx context.Context) (domain.SreAlertFacets, error) {
	return s.repo.Facets(ctx, s.now().Add(-sreAlertFacetWindow), sreAlertFacetLimit)
}

func (s *sreAlertService) DeploymentAlerts(ctx context.Context, incidentID string) (domain.IncidentDeploymentAlerts, error) {
	incidentID = strings.TrimSpace(incidentID)
	if !validate.IsUUID(incidentID) {
		return domain.IncidentDeploymentAlerts{}, &apierror.ValidationError{Msg: "incident id must be a UUID"}
	}
	got, err := s.repo.DeploymentAlerts(ctx, domain.DeploymentAlertsQuery{
		IncidentID: incidentID, Window: s.smartGroupWindow, DefaultServiceID: s.defaultServiceID, Limit: sreAlertDeploymentLimit,
	})
	if err != nil {
		return domain.IncidentDeploymentAlerts{}, err
	}
	if got == nil {
		return domain.IncidentDeploymentAlerts{}, &apierror.NotFoundError{Msg: "incident not found"}
	}
	if got.Alerts == nil {
		got.Alerts = []domain.SreAlertListItem{}
	}
	return *got, nil
}
