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

// registerReportRoutes registers the report routes and the query-hours recompute.
func registerReportRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc                           = d.accessSvc
		worklogReportHandler                = d.worklogReportHandler
		queryHourHandler                    = d.queryHourHandler
		migrationCaseReportHandler          = d.migrationCaseReportHandler
		deprecatedProductUsageReportHandler = d.deprecatedProductUsageReportHandler
		longOpenCaseReportHandler           = d.longOpenCaseReportHandler
		mttrReportHandler                   = d.mttrReportHandler
		productRegressionReportHandler      = d.productRegressionReportHandler
		eolProductUsageReportHandler        = d.eolProductUsageReportHandler
		slaBreachReportHandler              = d.slaBreachReportHandler
	)

	if worklogReportHandler != nil {
		// internalOnly, not merely authenticated. The report names every
		// engineer, what they worked on and how long it took; a customer
		// token must never reach it.
		mux.HandleFunc("GET /reports/worklogs", internalOnly(accessSvc, worklogReportHandler.GetWorklogReport))
	}
	if queryHourHandler != nil {
		// internalOnly: the report names accounts, their owners and
		// what each has spent. A customer token must never reach it.
		mux.HandleFunc("GET /reports/query-hours", internalOnly(accessSvc, queryHourHandler.GetWeeklyReport))
		mux.HandleFunc("POST /query-hours/recompute", internalOnly(accessSvc, queryHourHandler.RecomputeQueryHours))
	}

	if migrationCaseReportHandler != nil {
		// internalOnly: the scan names accounts, their owners and who is
		// assigned to each migration; a customer token must never reach it.
		mux.HandleFunc("GET /reports/migration-cases", internalOnly(accessSvc, migrationCaseReportHandler.GetMigrationCaseReport))
	}
	if deprecatedProductUsageReportHandler != nil {
		// internalOnly: the report names customers and their deployments.
		mux.HandleFunc("GET /reports/deprecated-product-usage", internalOnly(accessSvc, deprecatedProductUsageReportHandler.GetDeprecatedProductUsageReport))
	}
	if longOpenCaseReportHandler != nil {
		// internalOnly: the report names customers' cases and who is
		// assigned to each; a customer token must never reach it.
		mux.HandleFunc("GET /reports/long-open-cases", internalOnly(accessSvc, longOpenCaseReportHandler.GetLongOpenCaseReport))
	}
	if mttrReportHandler != nil {
		// internalOnly: an aggregate, but still an internal operational
		// metric with no per-project/customer scoping concept -- same
		// posture as the reports above.
		mux.HandleFunc("GET /reports/mttr", internalOnly(accessSvc, mttrReportHandler.GetMTTRReport))
	}
	if productRegressionReportHandler != nil {
		// internalOnly: the report names customers' cases and deployments; a
		// customer token must never reach it.
		mux.HandleFunc("GET /reports/product-regressions", internalOnly(accessSvc, productRegressionReportHandler.GetProductRegressionReport))
	}

	if eolProductUsageReportHandler != nil {
		// internalOnly: the report names customers and their deployments.
		mux.HandleFunc("GET /reports/eol-product-usage", internalOnly(accessSvc, eolProductUsageReportHandler.GetEolProductUsageReport))
	}
	if slaBreachReportHandler != nil {
		// internalOnly, same reasoning as the regression report above: the
		// report names customers' cases, accounts and assignees.
		mux.HandleFunc("GET /reports/sla-breaches", internalOnly(accessSvc, slaBreachReportHandler.GetSLABreachReport))
	}
}
