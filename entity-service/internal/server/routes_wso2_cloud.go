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

package server

import (
	"net/http"
)

// registerWSO2CloudRoutes registers the WSO2 Cloud request and monthly
// active user routes.
func registerWSO2CloudRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc               = d.accessSvc
		wso2CloudRequestHandler = d.wso2CloudRequestHandler
		wso2CloudMAUHandler     = d.wso2CloudMAUHandler
	)

	if wso2CloudRequestHandler != nil {
		// WSO2 Cloud tab requests (CSM portal): internal callers only.
		mux.HandleFunc("POST /wso2-cloud-requests", internalOnly(accessSvc, wso2CloudRequestHandler.CreateWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/search", internalOnly(accessSvc, wso2CloudRequestHandler.SearchWSO2CloudRequests))
		mux.HandleFunc("GET /wso2-cloud-requests/{id}", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/{id}/resolve", internalOnly(accessSvc, wso2CloudRequestHandler.ResolveWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/{id}/billing-account", internalOnly(accessSvc, wso2CloudRequestHandler.SetWSO2CloudRequestBillingAccount))
		mux.HandleFunc("DELETE /wso2-cloud-requests/{id}", internalOnly(accessSvc, wso2CloudRequestHandler.DeleteWSO2CloudRequest))
		mux.HandleFunc("POST /wso2-cloud-requests/{id}/claim", internalOnly(accessSvc, wso2CloudRequestHandler.ClaimWSO2CloudRequest))
		mux.HandleFunc("DELETE /wso2-cloud-requests/{id}/claim", internalOnly(accessSvc, wso2CloudRequestHandler.ReleaseWSO2CloudRequestClaim))
		mux.HandleFunc("GET /wso2-cloud-requests/{id}/salesforce-account", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudRequestSalesforceAccount))
		mux.HandleFunc("PUT /wso2-cloud-requests/{id}/salesforce-link", internalOnly(accessSvc, wso2CloudRequestHandler.PutWSO2CloudRequestSalesforceLink))
		mux.HandleFunc("GET /wso2-cloud/organizations/{orgId}/salesforce", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudOrganizationSalesforce))
		mux.HandleFunc("GET /wso2-cloud/salesforce-accounts/{accountId}", internalOnly(accessSvc, wso2CloudRequestHandler.GetWSO2CloudSalesforceAccount))
	}
	if wso2CloudMAUHandler != nil {
		// Counts only, no personal data. Written by a service credential (the scheduled tasks), read by internal callers.
		mux.HandleFunc("POST /wso2-cloud/monthly-active-users", serviceOnly(accessSvc, wso2CloudMAUHandler.RecordWSO2CloudMAU))
		mux.HandleFunc("GET /wso2-cloud/organizations/{orgId}/monthly-active-users", internalOnly(accessSvc, wso2CloudMAUHandler.GetWSO2CloudOrgMAU))
	}
}
