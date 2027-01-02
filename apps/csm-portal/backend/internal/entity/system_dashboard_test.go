// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package entity

import (
	"net/http"
	"testing"
)

func TestListSystemDashboards(t *testing.T) {
	client, got := newCustomDashboardTestClient(t, http.StatusOK,
		`{"dashboards":[{"id":"d1","systemKey":"overview","isSystem":true,"name":"Overview","definition":"{}"}]}`)
	list, err := client.ListSystemDashboards(userContext())
	if err != nil {
		t.Fatalf("ListSystemDashboards: %v", err)
	}
	if len(list) != 1 || list[0].Key != "overview" || list[0].Definition != "{}" {
		t.Errorf("list = %+v", list)
	}
	if got.method != http.MethodGet || got.path != "/system-dashboards" {
		t.Errorf("request = %s %s", got.method, got.path)
	}
	if got.userToken != "" {
		t.Errorf("x-user-id-token = %q, want none", got.userToken)
	}
}
