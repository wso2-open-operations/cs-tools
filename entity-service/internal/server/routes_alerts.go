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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
	"net/http"
)

// registerAlertRoutes registers the alert mute rule, SRE alert and smart
// incident routes.
func registerAlertRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db        = d.db
		cfg       = d.cfg
		accessSvc = d.accessSvc
	)

	// Alert mute rules (Operations > Alert mute rules, migration 0278).
	// internalOnly: the rules
	// name internal services and the staff who muted them.
	var alertMuteRuleHandler *handler.AlertMuteRuleHandler
	if db != nil {
		alertMuteRuleHandler = handler.NewAlertMuteRuleHandler(service.NewAlertMuteRuleService(repository.NewAlertMuteRuleRepository(repository.NewScoped(db))))
	}
	if alertMuteRuleHandler != nil {
		mux.HandleFunc("POST /alert-mute-rules/search", internalOnly(accessSvc, alertMuteRuleHandler.SearchAlertMuteRules))
		mux.HandleFunc("GET /alert-mute-rules/active", internalOnly(accessSvc, alertMuteRuleHandler.GetActiveAlertMuteRules))
		mux.HandleFunc("GET /alert-mute-rules/{id}", internalOnly(accessSvc, alertMuteRuleHandler.GetAlertMuteRule))
		mux.HandleFunc("POST /alert-mute-rules", internalOnly(accessSvc, alertMuteRuleHandler.CreateAlertMuteRule))
		mux.HandleFunc("PATCH /alert-mute-rules/{id}", internalOnly(accessSvc, alertMuteRuleHandler.UpdateAlertMuteRule))
		mux.HandleFunc("POST /alert-mute-rules/{id}/extend", internalOnly(accessSvc, alertMuteRuleHandler.ExtendAlertMuteRule))
		mux.HandleFunc("POST /alert-mute-rules/{id}/end", internalOnly(accessSvc, alertMuteRuleHandler.EndAlertMuteRule))
		mux.HandleFunc("DELETE /alert-mute-rules/{id}", internalOnly(accessSvc, alertMuteRuleHandler.DeleteAlertMuteRule))
	}

	// SRE alerts the alert consumer stored (Operations > Alerts, migrations 0306 and 0308): Postgres
	// only, read-only, and internal only twice over: internalOnly on the route and alert's own RLS.
	// /sre-alerts, because /alerts/{id} is ServiceNow's incident alert.
	if db != nil {
		sreAlertHandler := handler.NewSreAlertHandler(service.NewSreAlertService(repository.NewSreAlertRepository(repository.NewScoped(db)),
			service.WithDeploymentPanel(cfg.AlertSmartGroupWindow, cfg.IncidentDefaultServiceID)))
		mux.HandleFunc("POST /sre-alerts/search", internalOnly(accessSvc, sreAlertHandler.SearchSreAlerts))
		mux.HandleFunc("GET /sre-alerts/facets", internalOnly(accessSvc, sreAlertHandler.GetSreAlertFacets))
		mux.HandleFunc("GET /sre-alerts/{id}", internalOnly(accessSvc, sreAlertHandler.GetSreAlert))
		mux.HandleFunc("GET /incidents/{id}/deployment-alerts", internalOnly(accessSvc, sreAlertHandler.GetIncidentDeploymentAlerts))
		// Smart incidents (migration 0323): read only, under the caller's identity, so their RLS applies too.
		smartIncidentHandler := handler.NewSmartIncidentHandler(service.NewSmartIncidentReadService(
			repository.NewSmartIncidentReader(repository.NewScoped(db))))
		mux.HandleFunc("GET /incidents/{id}/smart-incident", internalOnly(accessSvc, smartIncidentHandler.GetIncidentSmartIncident))
	}
}
