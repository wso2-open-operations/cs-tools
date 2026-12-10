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
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type fakeITServiceRepo struct {
	calls       int
	gotQuery    string
	gotIDs      []string
	gotLimit    int
	gotOffset   int
	returned    []domain.ITService
	returnedTot int
}

func (f *fakeITServiceRepo) SearchITServices(_ context.Context, q string, ids []string, limit, offset int) ([]domain.ITService, int, error) {
	f.calls++
	f.gotQuery, f.gotIDs, f.gotLimit, f.gotOffset = q, ids, limit, offset
	return f.returned, f.returnedTot, nil
}

const (
	itSvcIDA = "00000000-0000-0000-0000-00000000000a"
	itSvcIDB = "00000000-0000-0000-0000-00000000000b"
)

func TestSearchITServicesPassesIDsToTheRepository(t *testing.T) {
	acme := "Acme Service"
	repo := &fakeITServiceRepo{returned: []domain.ITService{{ID: itSvcIDA, Name: &acme}}, returnedTot: 1}
	svc := NewITServiceService(repo)

	resp, err := svc.SearchITServices(context.Background(), domain.SearchITServicesRequest{
		Filters: &domain.SearchITServicesFilters{SearchQuery: "acme", IDs: []string{itSvcIDA, itSvcIDB}},
	})
	if err != nil {
		t.Fatalf("SearchITServices: %v", err)
	}
	if !reflect.DeepEqual(repo.gotIDs, []string{itSvcIDA, itSvcIDB}) || repo.gotQuery != "acme" {
		t.Errorf("repo got query=%q ids=%v, want acme and both ids (the filters combine)", repo.gotQuery, repo.gotIDs)
	}
	if len(resp.Services) != 1 || resp.Services[0].ID != itSvcIDA || resp.Total != 1 {
		t.Errorf("response = %+v", resp)
	}
}

// Absent ids and an explicit empty list both mean "no id filter", the same
// convention as SearchDeploymentsRequest.IDs: the repository sees no ids.
func TestSearchITServicesAbsentOrEmptyIDsApplyNoIDFilter(t *testing.T) {
	for name, filters := range map[string]*domain.SearchITServicesFilters{
		"no filters":  nil,
		"nil ids":     {SearchQuery: "acme"},
		"explicit []": {IDs: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeITServiceRepo{}
			if _, err := NewITServiceService(repo).SearchITServices(context.Background(), domain.SearchITServicesRequest{Filters: filters}); err != nil {
				t.Fatalf("SearchITServices: %v", err)
			}
			if len(repo.gotIDs) != 0 {
				t.Errorf("repo got ids %v, want none", repo.gotIDs)
			}
		})
	}
}

func TestSearchITServicesRejectsBadIDs(t *testing.T) {
	tooMany := make([]string, maxITServiceSearchIDs+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("00000000-0000-0000-0000-%012d", i)
	}
	cases := map[string][]string{
		"not a uuid":   {itSvcIDA, "not-a-uuid"},
		"over the cap": tooMany,
	}
	for name, ids := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &fakeITServiceRepo{}
			_, err := NewITServiceService(repo).SearchITServices(context.Background(), domain.SearchITServicesRequest{
				Filters: &domain.SearchITServicesFilters{IDs: ids},
			})
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want a ValidationError", err)
			}
			if repo.calls != 0 {
				t.Errorf("repository was called despite the invalid ids")
			}
		})
	}

	// Exactly at the cap is accepted.
	repo := &fakeITServiceRepo{}
	if _, err := NewITServiceService(repo).SearchITServices(context.Background(), domain.SearchITServicesRequest{
		Filters: &domain.SearchITServicesFilters{IDs: tooMany[:maxITServiceSearchIDs]},
	}); err != nil {
		t.Errorf("%d ids rejected: %v", maxITServiceSearchIDs, err)
	}
}

func TestSearchITServicesFiltersIDsJSONShape(t *testing.T) {
	var req domain.SearchITServicesRequest
	body := `{"filters":{"ids":["` + itSvcIDA + `"]},"pagination":{"limit":10,"offset":0}}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	if req.Filters == nil || !reflect.DeepEqual(req.Filters.IDs, []string{itSvcIDA}) {
		t.Errorf("filters = %+v", req.Filters)
	}
}
