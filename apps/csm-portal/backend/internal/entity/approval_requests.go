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

package entity

import (
	"context"
	"net/http"
	"net/url"
)

// CreateApprovalRequest calls POST /approval-requests.
func (c *CustomerEntityClient) CreateApprovalRequest(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/approval-requests", body)
}

// GetApprovalRequest calls GET /approval-requests/{id}.
func (c *CustomerEntityClient) GetApprovalRequest(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/approval-requests/"+url.PathEscape(id), nil)
}

// SearchApprovalRequests calls POST /approval-requests/search.
func (c *CustomerEntityClient) SearchApprovalRequests(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/approval-requests/search", body)
}

// ApproveApprovalRequest calls POST /approval-requests/{id}/approve.
func (c *CustomerEntityClient) ApproveApprovalRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/approval-requests/"+url.PathEscape(id)+"/approve", body)
}

// RejectApprovalRequest calls POST /approval-requests/{id}/reject.
func (c *CustomerEntityClient) RejectApprovalRequest(ctx context.Context, id string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/approval-requests/"+url.PathEscape(id)+"/reject", body)
}

// CancelApprovalRequest calls POST /approval-requests/{id}/cancel.
func (c *CustomerEntityClient) CancelApprovalRequest(ctx context.Context, id string) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/approval-requests/"+url.PathEscape(id)+"/cancel", nil)
}
