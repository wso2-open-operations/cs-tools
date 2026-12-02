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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestCaseSearchTypeAllowList(t *testing.T) {
	if !validCaseSearchType["product_discussion"] {
		t.Error("search must accept product_discussion")
	}
	for t2 := range validCaseType {
		if !validCaseSearchType[t2] {
			t.Errorf("search must still accept %q", t2)
		}
	}
	if validCaseType["product_discussion"] {
		t.Error("case create/transfer must not accept product_discussion")
	}
}

// product_discussion is a valid search type only while git internals is served.
func TestValidateCaseFieldValues_ProductDiscussionOnlyWhenServed(t *testing.T) {
	g := domain.CaseFilterGroup{Types: []string{"product_discussion"}}
	if err := validateCaseFieldValues(g, true); err != nil {
		t.Errorf("served: %v", err)
	}
	if err := validateCaseFieldValues(g, false); err == nil {
		t.Error("not served: want a validation error")
	}
	if err := validateCaseFieldValues(domain.CaseFilterGroup{Types: []string{"engagement"}}, false); err != nil {
		t.Errorf("a case type stays valid: %v", err)
	}
}
