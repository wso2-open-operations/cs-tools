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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	instProjectA    = "00000000-0000-0000-0000-00000000000a"
	instProjectB    = "00000000-0000-0000-0000-00000000000b"
	instDeploymentA = "00000000-0000-0000-0000-0000000000a1"
	instDeploymentB = "00000000-0000-0000-0000-0000000000b1"
	instProductA    = "00000000-0000-0000-0000-0000000000a2"
	instProductB    = "00000000-0000-0000-0000-0000000000b2"
)

// fakeInstanceRepo owns two projects with one deployment and one deployed
// product each, and counts how often a query reached the data.
type fakeInstanceRepo struct {
	repository.InstanceRepository
	owner map[string]string
	reads int
	// lookups counts ownership queries (ProjectIDsFor).
	lookups int
}

func newFakeInstanceRepo() *fakeInstanceRepo {
	return &fakeInstanceRepo{owner: map[string]string{
		instProjectA: instProjectA, instProjectB: instProjectB,
		instDeploymentA: instProjectA, instDeploymentB: instProjectB,
		instProductA: instProjectA, instProductB: instProjectB,
	}}
}

func (f *fakeInstanceRepo) ProjectIDsFor(_ context.Context, p, d, dp []string) ([]string, error) {
	f.lookups++
	ids := append(append(append([]string{}, p...), d...), dp...)
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, f.owner[id])
	}
	return out, nil
}

func (f *fakeInstanceRepo) SearchInstances(context.Context, domain.SearchInstancesRequest) ([]domain.Instance, int, error) {
	f.reads++
	return []domain.Instance{{}}, 1, nil
}

func (f *fakeInstanceRepo) SearchInstanceMetrics(context.Context, domain.InstanceDateRangeFilters) ([]domain.InstanceMetric, int, error) {
	f.reads++
	return nil, 1, nil
}

func (f *fakeInstanceRepo) SearchInstanceUsage(context.Context, domain.InstanceDateRangeFilters) ([]domain.InstanceUsageEntry, int, error) {
	f.reads++
	return nil, 1, nil
}

func (f *fakeInstanceRepo) SearchInstanceMetricsStats(context.Context, domain.InstanceDateRangeFilters) (domain.InstanceMetricsStatsResponse, error) {
	f.reads++
	return domain.InstanceMetricsStatsResponse{}, nil
}

func (f *fakeInstanceRepo) SearchInstanceUsageStats(context.Context, domain.InstanceDateRangeFilters, *string) (domain.InstanceUsageStatsResponse, error) {
	f.reads++
	return domain.InstanceUsageStatsResponse{}, nil
}

type instanceCall struct {
	name string
	run  func(svc InstanceService, p, d, dp []string) error
}

func instanceCalls() []instanceCall {
	rng := func(p, d, dp []string) domain.InstanceDateRangeFilters {
		return domain.InstanceDateRangeFilters{StartDate: "2026-01-01", EndDate: "2026-01-31", ProjectIDs: p, DeploymentIDs: d, DeployedProductIDs: dp}
	}
	ctx := context.Background()
	return []instanceCall{
		{"search", func(s InstanceService, p, d, dp []string) error {
			_, err := s.SearchInstances(ctx, domain.SearchInstancesRequest{Filters: &domain.InstanceSearchFilters{ProjectIDs: p, DeploymentIDs: d, DeployedProductIDs: dp}})
			return err
		}},
		{"metrics", func(s InstanceService, p, d, dp []string) error {
			_, err := s.SearchInstanceMetrics(ctx, domain.InstanceMetricsRequest{Filters: rng(p, d, dp)})
			return err
		}},
		{"metrics-stats", func(s InstanceService, p, d, dp []string) error {
			_, err := s.SearchInstanceMetricsStats(ctx, domain.InstanceMetricsStatsRequest{Filters: domain.InstanceStatsFilters{InstanceDateRangeFilters: rng(p, d, dp)}})
			return err
		}},
		{"usages", func(s InstanceService, p, d, dp []string) error {
			_, err := s.SearchInstanceUsage(ctx, domain.InstanceUsageRequest{Filters: rng(p, d, dp)})
			return err
		}},
		{"usages-stats", func(s InstanceService, p, d, dp []string) error {
			_, err := s.SearchInstanceUsageStats(ctx, domain.InstanceUsageStatsRequest{Filters: domain.InstanceStatsFilters{InstanceDateRangeFilters: rng(p, d, dp)}})
			return err
		}},
	}
}

func assertNotFound(t *testing.T, err error) {
	t.Helper()
	var nf *apierror.NotFoundError
	if !errors.As(err, &nf) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestInstanceSearch_ExternalCallerCannotReadAnotherProjectsDeployment(t *testing.T) {
	for _, c := range instanceCalls() {
		repo := newFakeInstanceRepo()
		svc := NewInstanceService(repo, stubAccess{scope: AccessScope{ProjectIDs: []string{instProjectA}}})
		assertNotFound(t, c.run(svc, nil, []string{instDeploymentB}, nil))
		if repo.reads != 0 {
			t.Fatalf("%s: out-of-scope deployment reached the repository", c.name)
		}
	}
}

func TestInstanceReads_ExternalCallerCannotReadAnotherProject(t *testing.T) {
	for _, c := range instanceCalls() {
		for name, ids := range map[string][3][]string{
			"project":          {{instProjectB}, nil, nil},
			"deployed-product": {nil, nil, {instProductB}},
			"unknown-id":       {nil, {"00000000-0000-0000-0000-0000000000ff"}, nil},
			"no-filter":        {nil, nil, nil},
		} {
			repo := newFakeInstanceRepo()
			svc := NewInstanceService(repo, stubAccess{scope: AccessScope{ProjectIDs: []string{instProjectA}}})
			if err := c.run(svc, ids[0], ids[1], ids[2]); err == nil {
				t.Fatalf("%s/%s: expected refusal", c.name, name)
			}
			if repo.reads != 0 {
				t.Fatalf("%s/%s: reached the repository", c.name, name)
			}
		}
	}
}

func TestInstanceReads_ExternalCallerReadsOwnProject(t *testing.T) {
	for _, c := range instanceCalls() {
		repo := newFakeInstanceRepo()
		svc := NewInstanceService(repo, stubAccess{scope: AccessScope{ProjectIDs: []string{instProjectA}}})
		if err := c.run(svc, nil, []string{instDeploymentA}, nil); err != nil {
			t.Fatalf("%s: own deployment: %v", c.name, err)
		}
		if err := c.run(svc, nil, nil, []string{instProductA}); err != nil {
			t.Fatalf("%s: own product: %v", c.name, err)
		}
		if repo.reads != 2 {
			t.Fatalf("%s: reads = %d, want 2", c.name, repo.reads)
		}
	}
}

func TestInstanceReads_UnrestrictedCallerStillReadsAnyProject(t *testing.T) {
	for _, c := range instanceCalls() {
		repo := newFakeInstanceRepo()
		svc := NewInstanceService(repo, stubAccess{scope: AccessScope{Unrestricted: true}})
		if err := c.run(svc, nil, []string{instDeploymentB}, nil); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if err := c.run(svc, nil, nil, nil); err != nil {
			t.Fatalf("%s no filter: %v", c.name, err)
		}
		if repo.reads != 2 {
			t.Fatalf("%s: reads = %d, want 2", c.name, repo.reads)
		}
	}
}

// An invalid dataSource is rejected as a validation error before any ownership
// query runs, for a caller whose own-project filters are otherwise valid.
func TestInstanceUsageStats_InvalidDataSourceRejectedBeforeOwnershipLookup(t *testing.T) {
	repo := newFakeInstanceRepo()
	svc := NewInstanceService(repo, stubAccess{scope: AccessScope{ProjectIDs: []string{instProjectA}}})
	bad := 3
	_, err := svc.SearchInstanceUsageStats(context.Background(), domain.InstanceUsageStatsRequest{Filters: domain.InstanceStatsFilters{
		InstanceDateRangeFilters: domain.InstanceDateRangeFilters{StartDate: "2026-01-01", EndDate: "2026-01-31", ProjectIDs: []string{instProjectA}},
		DataSource:               &bad,
	}})
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected validation error, got %v", err)
	}
	if repo.lookups != 0 || repo.reads != 0 {
		t.Fatalf("lookups = %d, reads = %d, want 0 and 0", repo.lookups, repo.reads)
	}
}
