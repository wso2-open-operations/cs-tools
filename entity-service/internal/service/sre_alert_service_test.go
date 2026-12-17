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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type fakeSreAlertRepo struct {
	sort          domain.SreAlertSort
	offset, limit int
	detail        *domain.SreAlertDetail
	facetsSince   time.Time
}

func (r *fakeSreAlertRepo) Search(_ context.Context, _ domain.SreAlertSearchFilters, sort domain.SreAlertSort, offset, limit int) ([]domain.SreAlertListItem, int, error) {
	r.sort, r.offset, r.limit = sort, offset, limit
	return nil, 0, nil
}

func (r *fakeSreAlertRepo) Get(context.Context, string) (*domain.SreAlertDetail, error) {
	return r.detail, nil
}

func (r *fakeSreAlertRepo) DeploymentAlerts(context.Context, domain.DeploymentAlertsQuery) (*domain.IncidentDeploymentAlerts, error) {
	return nil, nil
}

func (r *fakeSreAlertRepo) Facets(_ context.Context, since time.Time, _ int) (domain.SreAlertFacets, error) {
	r.facetsSince = since
	return domain.SreAlertFacets{}, nil
}

func TestSreAlertSearch_DefaultsToNewestFirstAndCapsThePage(t *testing.T) {
	repo := &fakeSreAlertRepo{}
	svc := NewSreAlertService(repo)

	resp, err := svc.Search(context.Background(), domain.SearchSreAlertsRequest{})
	if err != nil || repo.sort != (domain.SreAlertSort{Field: "receivedOn", Order: "desc"}) || repo.limit != 20 || resp.Alerts == nil {
		t.Fatalf("resp %+v, sort %+v limit %d, err %v; want newest first, 20 a page and an empty list, not null", resp, repo.sort, repo.limit, err)
	}
	_, err = svc.Search(context.Background(), domain.SearchSreAlertsRequest{
		SortBy: &domain.SreAlertSort{Field: "severity", Order: "ASC"}, Pagination: &domain.Pagination{Offset: 40, Limit: 500},
	})
	if err != nil || repo.sort != (domain.SreAlertSort{Field: "severity", Order: "asc"}) || repo.offset != 40 || repo.limit != 100 {
		t.Fatalf("sort %+v offset %d limit %d, err %v; want severity asc from 40, capped at 100", repo.sort, repo.offset, repo.limit, err)
	}
}

func TestSreAlertSearch_RejectsBadFilters(t *testing.T) {
	from := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	for name, req := range map[string]domain.SearchSreAlertsRequest{
		"incident":    {Filters: domain.SreAlertSearchFilters{Incident: "maybe"}},
		"tier":        {Filters: domain.SreAlertSearchFilters{Tiers: []domain.SreAlertTier{"high"}}},
		"date range":  {Filters: domain.SreAlertSearchFilters{ReceivedFrom: &from, ReceivedTo: &from}},
		"sort field":  {SortBy: &domain.SreAlertSort{Field: "raw_body"}},
		"sort order":  {SortBy: &domain.SreAlertSort{Order: "sideways"}},
		"pagination":  {Pagination: &domain.Pagination{Offset: -1}},
		"incident id": {Filters: domain.SreAlertSearchFilters{IncidentID: "INC0001"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewSreAlertService(&fakeSreAlertRepo{}).Search(context.Background(), req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want a validation error", err)
			}
		})
	}
}

func TestSreAlertGet_NotFound(t *testing.T) {
	_, err := NewSreAlertService(&fakeSreAlertRepo{}).Get(context.Background(), "ALT000000001")
	var nfe *apierror.NotFoundError
	if !errors.As(err, &nfe) {
		t.Fatalf("err = %v, want not found", err)
	}
}

func TestSreAlertFacets_LookBackThirtyDays(t *testing.T) {
	repo := &fakeSreAlertRepo{}
	svc := &sreAlertService{repo: repo, now: func() time.Time { return time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC) }}
	if _, err := svc.Facets(context.Background()); err != nil || !repo.facetsSince.Equal(time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("since = %s, err %v; want 30 days back", repo.facetsSince, err)
	}
}

// deploymentRepo answers DeploymentAlerts with result and records the query it got.
type deploymentRepo struct {
	fakeSreAlertRepo
	result *domain.IncidentDeploymentAlerts
	query  domain.DeploymentAlertsQuery
	calls  int
}

func (r *deploymentRepo) DeploymentAlerts(_ context.Context, q domain.DeploymentAlertsQuery) (*domain.IncidentDeploymentAlerts, error) {
	r.query, r.calls = q, r.calls+1
	return r.result, nil
}

func TestSreAlertDeploymentAlerts_PassesTheWindowDefaultServiceAndCap(t *testing.T) {
	repo := &deploymentRepo{result: &domain.IncidentDeploymentAlerts{Status: domain.DeploymentAlertsListed}}
	svc := NewSreAlertService(repo, WithDeploymentPanel(90*time.Second, "00000000-0000-4000-8000-00000000000d"))
	id := "00000000-0000-4000-8000-000000000001"

	got, err := svc.DeploymentAlerts(context.Background(), " "+id+" ")
	want := domain.DeploymentAlertsQuery{IncidentID: id, Window: 90 * time.Second, DefaultServiceID: "00000000-0000-4000-8000-00000000000d", Limit: 100}
	if err != nil || repo.query != want {
		t.Fatalf("query %+v, err %v; want %+v", repo.query, err, want)
	}
	if got.Alerts == nil {
		t.Fatal("alerts is null, want an empty list")
	}
}

func TestSreAlertDeploymentAlerts_DefaultsToTwoMinutes(t *testing.T) {
	repo := &deploymentRepo{result: &domain.IncidentDeploymentAlerts{Status: domain.DeploymentAlertsNoAlerts}}
	if _, err := NewSreAlertService(repo).DeploymentAlerts(context.Background(), "00000000-0000-4000-8000-000000000001"); err != nil || repo.query.Window != 2*time.Minute {
		t.Fatalf("window %s, err %v; want 2m without WithDeploymentPanel", repo.query.Window, err)
	}
}

func TestSreAlertDeploymentAlerts_RejectsAnIdThatIsNotAUUID(t *testing.T) {
	repo := &deploymentRepo{}
	_, err := NewSreAlertService(repo).DeploymentAlerts(context.Background(), "INC0010001")
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) || repo.calls != 0 {
		t.Fatalf("err = %v after %d repository calls, want a validation error and no query", err, repo.calls)
	}
}

func TestSreAlertDeploymentAlerts_UnknownIncidentIsNotFound(t *testing.T) {
	_, err := NewSreAlertService(&deploymentRepo{}).DeploymentAlerts(context.Background(), "00000000-0000-4000-8000-000000000001")
	var nfe *apierror.NotFoundError
	if !errors.As(err, &nfe) {
		t.Fatalf("err = %v, want not found", err)
	}
}
