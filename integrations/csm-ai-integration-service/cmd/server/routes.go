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

package main

import (
	"net/http"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/handler"
)

// route is one method and path the service serves.
type route struct {
	pattern string // "METHOD /path", as http.ServeMux takes it
	handle  http.HandlerFunc
}

// routes is every route the service serves. Each must be in openapi.yaml too:
// Choreo's gateway publishes that file and answers 404 for a path it does not
// list, before the request reaches this service (routes_test.go checks it).
func routes(dashboards *handler.DashboardHandler, emailDomains *handler.EmailDomainHandler, smartIncidents *handler.SmartIncidentHandler) []route {
	return []route{
		{"GET /health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }},
		{"POST /ai/dashboards/generate", dashboards.Generate},
		{"POST /ai/email-domains/classify", emailDomains.Classify},
		{"POST /ai/smart-incidents/analyse", smartIncidents.Analyse},
	}
}

// newMux is the service's routes.
func newMux(dashboards *handler.DashboardHandler, emailDomains *handler.EmailDomainHandler, smartIncidents *handler.SmartIncidentHandler) *http.ServeMux {
	mux := http.NewServeMux()
	for _, rt := range routes(dashboards, emailDomains, smartIncidents) {
		mux.HandleFunc(rt.pattern, rt.handle)
	}
	return mux
}
