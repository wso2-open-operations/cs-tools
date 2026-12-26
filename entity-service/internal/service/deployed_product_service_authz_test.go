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

// fakeDPReadsRepo owns the two projects, deployments and deployed products
// declared in instance_service_authz_test.go and counts reads that reach data.
type fakeDPReadsRepo struct {
	repository.DeployedProductRepository
	owner map[string]string
	reads int
}

func newFakeDPReadsRepo() *fakeDPReadsRepo {
	return &fakeDPReadsRepo{owner: map[string]string{
		instDeploymentA: instProjectA, instDeploymentB: instProjectB,
		instProductA: instProjectA, instProductB: instProjectB,
	}}
}

func (f *fakeDPReadsRepo) ProjectIDsForDeployedProductReads(_ context.Context, id, deploymentID string) ([]string, error) {
	return []string{f.owner[id], f.owner[deploymentID]}, nil
}

func (f *fakeDPReadsRepo) SearchDeployedProductMetrics(context.Context, string, string, string, string) (domain.DeployedProductMetricsResponse, error) {
	f.reads++
	return domain.DeployedProductMetricsResponse{}, nil
}

func (f *fakeDPReadsRepo) SearchDeployedProductUsageCounts(context.Context, string, string, string, string) (domain.DeployedProductUsageCountsResponse, error) {
	f.reads++
	return domain.DeployedProductUsageCountsResponse{}, nil
}

func deployedProductReadCalls() map[string]func(svc DeployedProductService, id, deploymentID string) error {
	ctx := context.Background()
	return map[string]func(DeployedProductService, string, string) error{
		"metrics": func(s DeployedProductService, id, dep string) error {
			_, err := s.SearchDeployedProductMetrics(ctx, id, domain.DeployedProductMetricsRequest{DeploymentID: dep, StartDate: "2026-01-01", EndDate: "2026-01-31"})
			return err
		},
		"usage-counts": func(s DeployedProductService, id, dep string) error {
			_, err := s.SearchDeployedProductUsageCounts(ctx, id, domain.DeployedProductUsageCountsRequest{DeployedProductMetricsRequest: domain.DeployedProductMetricsRequest{DeploymentID: dep, StartDate: "2026-01-01", EndDate: "2026-01-31"}})
			return err
		},
	}
}

func TestDeployedProductReads_ScopedToCallersProjects(t *testing.T) {
	const unknown = "00000000-0000-0000-0000-0000000000ff"
	external := AccessScope{ProjectIDs: []string{instProjectA}}
	cases := []struct {
		name       string
		scope      AccessScope
		id, dep    string
		wantNotFnd bool
	}{
		{"external, other project's product and deployment", external, instProductB, instDeploymentB, true},
		{"external, other project's product with own deployment", external, instProductB, instDeploymentA, true},
		{"external, own product with other project's deployment", external, instProductA, instDeploymentB, true},
		{"external, unknown product", external, unknown, instDeploymentA, true},
		{"external, own project", external, instProductA, instDeploymentA, false},
		{"unrestricted, other project", AccessScope{Unrestricted: true}, instProductB, instDeploymentB, false},
	}
	for callName, call := range deployedProductReadCalls() {
		for _, c := range cases {
			t.Run(callName+"/"+c.name, func(t *testing.T) {
				repo := newFakeDPReadsRepo()
				svc := NewDeployedProductService(repo, stubAccess{scope: c.scope})
				err := call(svc, c.id, c.dep)
				if c.wantNotFnd {
					var nf *apierror.NotFoundError
					if !errors.As(err, &nf) {
						t.Fatalf("expected not found, got %v", err)
					}
					if repo.reads != 0 {
						t.Fatal("out-of-scope read reached the repository")
					}
					return
				}
				if err != nil || repo.reads != 1 {
					t.Fatalf("err=%v reads=%d, want a single read", err, repo.reads)
				}
			})
		}
	}
}
