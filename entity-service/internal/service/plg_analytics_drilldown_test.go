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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestDashboardDrilldownRefusesWhatNoChartCanSend(t *testing.T) {
	s := &analyticsService{}
	cases := map[string]domain.DashboardDrilldownRequest{
		"dimension":     {Dimension: "nope", Label: "x"},
		"label":         {Dimension: domain.DrilldownRegion, Label: "  "},
		"outcome":       {Dimension: domain.DrilldownRegion, Label: "us", Outcome: "ELIGIBLE"},
		"outcome value": {Dimension: domain.DrilldownQualifiedByCampaign, Label: "google", Outcome: "WON"},
		"series":        {Dimension: domain.DrilldownRegion, Label: "us", Series: "eu"},
		"day":           {Dimension: domain.DrilldownTrend, Label: "yesterday"},
		"series length": {Dimension: domain.DrilldownTrend, Label: "2026-01-01", Series: strings.Repeat("x", 256)},
		"range":         {Dimension: domain.DrilldownRegion, Label: "us", From: "2026-02-01", To: "2026-01-01"},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := s.DashboardDrilldown(context.Background(), req)
			if err == nil || strings.Contains(err.Error(), "nil pointer") {
				t.Fatalf("expected a validation error, got %v", err)
			}
		})
	}
}

// Every clickable chart has a dimension the service accepts, the activations chart's included.
func TestDrilldownDimensionsCoverEveryChart(t *testing.T) {
	for _, d := range []string{
		domain.DrilldownRegion, domain.DrilldownEntryProduct, domain.DrilldownActivatedProduct,
		domain.DrilldownUTMCampaign, domain.DrilldownEmailClass, domain.DrilldownQualification,
		domain.DrilldownQualifiedByCampaign, domain.DrilldownTrend,
	} {
		if !drilldownDimensions[d] {
			t.Errorf("dimension %q is not accepted", d)
		}
	}
}

func TestEligibleCorporateRegistrationsRefusesABadRequest(t *testing.T) {
	s := &analyticsService{}
	for name, req := range map[string]domain.EligibleRegistrationsRequest{
		"a negative limit":  {Limit: -1},
		"too many rows":     {Limit: maxEligibleRows + 1},
		"a malformed from":  {From: "yesterday"},
		"a malformed to":    {To: "2026-13-01"},
		"an inverted range": {From: "2026-02-01", To: "2026-01-01"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.EligibleCorporateRegistrations(context.Background(), req)
			if err == nil || strings.Contains(err.Error(), "nil pointer") {
				t.Fatalf("expected a validation error, got %v", err)
			}
		})
	}
}
