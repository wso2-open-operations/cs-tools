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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestParseProblemFieldFiltersPostgres_ServiceID(t *testing.T) {
	const id = "4a222222-0000-0000-0000-0000000000a1"
	_, _, _, services, err := parseProblemFieldFiltersPostgres([]domain.ProblemFieldFilter{
		{Field: "serviceId", Op: "in", Values: []string{id}},
	})
	if err != nil || len(services) != 1 || services[0] != id {
		t.Fatalf("services = %v err = %v, want [%s]", services, err, id)
	}

	for name, f := range map[string]domain.ProblemFieldFilter{
		"not a uuid":  {Field: "serviceId", Op: "in", Values: []string{"asgardeo"}},
		"no values":   {Field: "serviceId", Op: "in"},
		"unknown op":  {Field: "serviceId", Op: "eq", Values: []string{id}},
		"other field": {Field: "serviceName", Op: "in", Values: []string{id}},
	} {
		if _, _, _, _, err := parseProblemFieldFiltersPostgres([]domain.ProblemFieldFilter{f}); err == nil {
			t.Errorf("%s: want a validation error", name)
		} else if !strings.Contains(err.Error(), "filters") {
			t.Errorf("%s: error %q should name the filters", name, err)
		}
	}
}
