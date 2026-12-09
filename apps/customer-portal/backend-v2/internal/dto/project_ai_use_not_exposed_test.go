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
	"encoding/json"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

// The account's internal AI tool setting must never reach the customer portal's
// webapp, even if entity-service sends it: the entity types do not decode it and
// the portal's own DTOs do not carry it.
func TestMapProjectDetails_NeverCarriesTheInternalAIUseSetting(t *testing.T) {
	var p entity.ProjectDetailsView
	if err := json.Unmarshal([]byte(`{"id":"p1","account":{"id":"a1","name":"Acme","agentEnabled":true,"isAiUseEnabled":false}}`), &p); err != nil {
		t.Fatalf("decode: %v", err)
	}
	out, err := json.Marshal(MapProjectDetails(p))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if s := strings.ToLower(string(out)); strings.Contains(s, "isaiuseenabled") || strings.Contains(s, "aitool") {
		t.Fatalf("project response carries the internal AI use setting: %s", out)
	}
}
