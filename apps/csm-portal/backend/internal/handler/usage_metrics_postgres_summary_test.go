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

package handler

import (
	"context"
	"encoding/json"
	"testing"
)

// summaryEntityStub answers the two deployed-product reads with fixed bodies.
type summaryEntityStub struct {
	entityUsageMetricsClient
	metrics, counts string
}

func (s summaryEntityStub) SearchDeployedProductMetrics(context.Context, string, []byte) ([]byte, error) {
	return []byte(s.metrics), nil
}

func (s summaryEntityStub) SearchDeployedProductUsageCounts(context.Context, string, []byte) ([]byte, error) {
	return []byte(s.counts), nil
}

// The response is decoded into typed structs and re-encoded, so a field the
// structs do not name is silently dropped. The summary figures entity-service
// computes must survive that round trip.
func TestPostgresUsageMetricsClient_KeepsEntitySummaryFigures(t *testing.T) {
	c := NewPostgresUsageMetricsClient(summaryEntityStub{
		metrics: `{"deployedProduct":{"id":"p"},"summary":{"dateRange":{"start":"a","end":"b"},"totalInstances":3,` +
			`"instanceCount":{"min":2,"max":5,"avg":4}},"chartData":[]}`,
		counts: `{"deployedProduct":{"id":"p"},"summary":{"dateRange":{"start":"a","end":"b"},` +
			`"countTypes":{"TRANSACTION_COUNT":{"aggregation":"SUM","min":1,"max":9,"avg":4,"headline":9}}},"chartData":[]}`,
	})
	payload := []byte(`{"deploymentId":"d","startDate":"2026-01-01","endDate":"2026-02-01"}`)

	raw, err := c.GetDeployedProductMetrics(context.Background(), "p", payload)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Summary struct {
			InstanceCount *struct{ Min, Max, Avg int } `json:"instanceCount"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if ic := m.Summary.InstanceCount; ic == nil || ic.Min != 2 || ic.Max != 5 || ic.Avg != 4 {
		t.Errorf("instanceCount = %+v, want 2/5/4", ic)
	}

	raw, err = c.GetDeployedProductUsageCounts(context.Background(), "p", payload)
	if err != nil {
		t.Fatal(err)
	}
	var u struct {
		Summary struct {
			CountTypes map[string]struct{ Headline float64 } `json:"countTypes"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		t.Fatal(err)
	}
	if got := u.Summary.CountTypes["TRANSACTION_COUNT"].Headline; got != 9 {
		t.Errorf("headline = %v, want 9", got)
	}
}
