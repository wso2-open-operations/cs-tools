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

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/domain"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/repository"
)

// drilldownRepo records the request that reached the repository, if any.
type drilldownRepo struct {
	repository.AnalyticsRepository
	got *domain.DashboardDrilldownRequest
}

func (r *drilldownRepo) DashboardDrilldown(_ context.Context, req domain.DashboardDrilldownRequest) (*domain.DashboardDrilldownResponse, error) {
	r.got = &req
	return &domain.DashboardDrilldownResponse{}, nil
}

func TestDashboardDrilldownValidatesBeforeForwarding(t *testing.T) {
	long := strings.Repeat("a", 256)
	cases := []struct {
		name string
		req  domain.DashboardDrilldownRequest
		ok   bool
	}{
		{"valid", domain.DashboardDrilldownRequest{Dimension: "region", Label: "us"}, true},
		{"activated product", domain.DashboardDrilldownRequest{Dimension: "activatedProduct", Label: "API Platform"}, true},
		{"label keeps its spaces", domain.DashboardDrilldownRequest{Dimension: "utmCampaign", Label: " spring "}, true},
		{"label at the stored cap", domain.DashboardDrilldownRequest{Dimension: "utmCampaign", Label: strings.Repeat("é", 255)}, true},
		{"unknown dimension", domain.DashboardDrilldownRequest{Dimension: "bogus", Label: "x"}, false},
		{"blank label", domain.DashboardDrilldownRequest{Dimension: "region", Label: "  "}, false},
		{"label too long", domain.DashboardDrilldownRequest{Dimension: "region", Label: long}, false},
		{"outcome on the wrong chart", domain.DashboardDrilldownRequest{Dimension: "region", Label: "us", Outcome: "ELIGIBLE"}, false},
		{"unknown outcome", domain.DashboardDrilldownRequest{Dimension: "qualifiedByCampaign", Label: "spring", Outcome: "MAYBE"}, false},
		{"valid outcome", domain.DashboardDrilldownRequest{Dimension: "qualifiedByCampaign", Label: "spring", Outcome: "EXCLUDED"}, true},
		{"series on the wrong chart", domain.DashboardDrilldownRequest{Dimension: "region", Label: "us", Series: "us"}, false},
		{"series too long", domain.DashboardDrilldownRequest{Dimension: "registrationTrend", Label: "2026-01-02", Series: long}, false},
		{"trend label not a day", domain.DashboardDrilldownRequest{Dimension: "registrationTrend", Label: "yesterday"}, false},
		{"trend with series", domain.DashboardDrilldownRequest{Dimension: "registrationTrend", Label: "2026-01-02", Series: "us"}, true},
		{"bad from", domain.DashboardDrilldownRequest{Dimension: "region", Label: "us", From: "01/02/2026"}, false},
		{"bad to", domain.DashboardDrilldownRequest{Dimension: "region", Label: "us", To: "nope"}, false},
		{"inverted range", domain.DashboardDrilldownRequest{Dimension: "region", Label: "us", From: "2026-02-01", To: "2026-01-01"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := &drilldownRepo{}
			_, err := NewAnalyticsService(repo).DashboardDrilldown(context.Background(), c.req)
			if c.ok {
				if err != nil {
					t.Fatalf("want accepted, got %v", err)
				}
				if repo.got == nil {
					t.Fatal("want it forwarded")
				}
				if repo.got.Label != c.req.Label {
					t.Fatalf("label changed on the way: %q -> %q", c.req.Label, repo.got.Label)
				}
				return
			}
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("want a validation error, got %v", err)
			}
			if repo.got != nil {
				t.Fatal("a refused request must not reach entity-service")
			}
		})
	}
}

func TestDashboardDrilldownBoundsThePage(t *testing.T) {
	repo := &drilldownRepo{}
	_, err := NewAnalyticsService(repo).DashboardDrilldown(context.Background(), domain.DashboardDrilldownRequest{
		Dimension: "region", Label: "us", Pagination: domain.Pagination{Limit: 5000, Offset: -3},
	})
	if err != nil {
		t.Fatal(err)
	}
	if repo.got.Pagination.Limit != 100 || repo.got.Pagination.Offset != 0 {
		t.Fatalf("got %+v", repo.got.Pagination)
	}
}
