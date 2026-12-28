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

package dto

import (
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// The summary figures are entity-service's to compute; the portal must hand
// them on untouched.
func TestMapDeployedProductMetrics_CarriesInstanceCount(t *testing.T) {
	in := entity.DeployedProductMetricsResponse{
		Summary: entity.DeployedProductMetricsSummary{
			InstanceCount: &entity.DeployedProductInstanceCountStats{Min: 2, Max: 5, Avg: 4},
		},
	}
	got := MapDeployedProductMetrics(in).Summary.InstanceCount
	if got == nil || got.Min != 2 || got.Max != 5 || got.Avg != 4 {
		t.Fatalf("instanceCount = %+v, want 2/5/4", got)
	}
	if MapDeployedProductMetrics(entity.DeployedProductMetricsResponse{}).Summary.InstanceCount != nil {
		t.Fatal("instanceCount must stay nil when entity-service sent none")
	}
}

func TestMapDeployedProductUsageCounts_CarriesHeadline(t *testing.T) {
	in := entity.DeployedProductUsageCountsResponse{
		Summary: entity.DeployedProductUsageCountsSummary{
			CountTypes: map[string]entity.CountTypeAggregation{
				"TRANSACTION_COUNT": {Aggregation: "SUM", Min: 1, Max: 9, Avg: 4, Headline: 9},
			},
		},
	}
	got := MapDeployedProductUsageCounts(in).Summary.CountTypes["TRANSACTION_COUNT"]
	if got.Headline != 9 {
		t.Fatalf("headline = %v, want 9", got.Headline)
	}
}
