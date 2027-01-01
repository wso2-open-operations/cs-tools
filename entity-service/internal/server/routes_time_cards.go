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

package server

import (
	"net/http"
)

// registerTimeCardRoutes registers the time card routes.
func registerTimeCardRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc       = d.accessSvc
		timeCardHandler = d.timeCardHandler
	)

	mux.HandleFunc("POST /time-cards/search", timeCardHandler.SearchTimeCards)
	// Read-only, so open to the same callers as the search (RLS scopes both).
	mux.HandleFunc("POST /time-cards/aggregate", timeCardHandler.AggregateTimeCards)
	// Time cards are logged, edited and deleted by internal staff only;
	// customers can read them (the two search routes) but never write. The
	// gate makes that a property of entity-service itself rather than of
	// whichever caller happens to sit in front of it. It costs no extra
	// query: callerIdentityMiddleware has already resolved the caller's scope
	// and internalOnly reads it back from the request context.
	mux.HandleFunc("POST /time-cards", internalOnly(accessSvc, timeCardHandler.CreateTimeCard))
	mux.HandleFunc("PATCH /time-cards/{id}", internalOnly(accessSvc, timeCardHandler.UpdateTimeCard))
	mux.HandleFunc("POST /cases/time-cards/search", timeCardHandler.SearchCaseTimeCards)
	mux.HandleFunc("DELETE /time-cards/{id}", internalOnly(accessSvc, timeCardHandler.DeleteTimeCard))
}
