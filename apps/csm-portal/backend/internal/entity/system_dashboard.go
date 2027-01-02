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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// SystemDashboard is a dashboard definition entity-service stores as a system
// dashboard (/system-dashboards): shared by every user and keyed by Key.
// Definition is the dashboard JSON as text.
type SystemDashboard struct {
	ID         string `json:"id"`
	Key        string `json:"systemKey"`
	IsSystem   bool   `json:"isSystem"`
	Name       string `json:"name"`
	Definition string `json:"definition"`
	CreatedOn  string `json:"createdOn"`
	UpdatedOn  string `json:"updatedOn"`
}

type systemDashboardListResponse struct {
	Dashboards []SystemDashboard `json:"dashboards"`
}

// ListSystemDashboards calls GET /system-dashboards, ordered by key. Never nil
// on success.
//
// The call carries only this backend's service credentials: the dashboards
// belong to no user and the list is shared across requests, so the caller's
// user token is not forwarded (an expired one would only make the service
// reject a call that needs no user).
func (c *CustomerEntityClient) ListSystemDashboards(ctx context.Context) ([]SystemDashboard, error) {
	raw, err := c.do(WithUserIDToken(ctx, ""), http.MethodGet, "/system-dashboards", nil)
	if err != nil {
		return nil, err
	}
	var resp systemDashboardListResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("entity: decode system dashboard list: %w", err)
	}
	if resp.Dashboards == nil {
		resp.Dashboards = []SystemDashboard{}
	}
	return resp.Dashboards, nil
}
