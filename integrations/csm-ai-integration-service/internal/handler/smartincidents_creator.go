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

package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/smartincidents"
)

// smartIncidentBodyLimit bounds a request: 50 alerts of cleaned fields fit
// well inside it.
const smartIncidentBodyLimit = 64 << 10

// smartIncidentAnalyzer is smartincidents.Analyzer.
type smartIncidentAnalyzer interface {
	Analyze(ctx context.Context, req smartincidents.Request) (smartincidents.Result, error)
}

// SmartIncidentHandler serves POST /ai/smart-incidents/analyse.
type SmartIncidentHandler struct {
	analyzer smartIncidentAnalyzer
}

// NewSmartIncidentHandler returns the handler.
func NewSmartIncidentHandler(analyzer *smartincidents.Analyzer) *SmartIncidentHandler {
	return &SmartIncidentHandler{analyzer: analyzer}
}

// Analyse groups one window of alerts by root cause:
//
//   - 200 {groups, usage}
//   - 400 invalid_request     the body or the alerts
//   - 503 not_configured      no API key
//   - 422, 429, 502, 504      the model call, as for dashboards
func (h *SmartIncidentHandler) Analyse(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, smartIncidentBodyLimit)
	var body smartincidents.Request
	if msg := decodeOne(r.Body, &body); msg != "" {
		writeError(w, http.StatusBadRequest, CodeInvalidRequest, msg)
		return
	}
	res, err := h.analyzer.Analyze(ctx, body)
	if err != nil {
		writeAnalyseError(w, r, err)
		return
	}
	slog.InfoContext(ctx, "smart incident analyse: done", "alerts", len(body.Alerts), "groups", len(res.Groups))
	writeJSON(w, http.StatusOK, res)
}

// writeAnalyseError maps an analysis error to a status and code. Never logs
// the alerts or the gateway's reply.
func writeAnalyseError(w http.ResponseWriter, r *http.Request, err error) {
	ctx := r.Context()
	switch {
	case errors.Is(err, smartincidents.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, CodeInvalidRequest, err.Error())
	case errors.Is(err, smartincidents.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, CodeNotConfigured, "model calls are not configured")
	case errors.Is(err, smartincidents.ErrRefused):
		writeError(w, http.StatusUnprocessableEntity, CodeRefused, "the model refused the request")
	case errors.Is(err, smartincidents.ErrTruncated):
		writeError(w, http.StatusBadGateway, CodeTruncated, "the model's reply was cut off")
	case errors.Is(err, smartincidents.ErrUnusable):
		slog.WarnContext(ctx, "smart incident analyse: unusable reply")
		writeError(w, http.StatusBadGateway, CodeUnusable, "the model's reply could not be used")
	case errors.Is(err, smartincidents.ErrUsageLimit):
		slog.WarnContext(ctx, "smart incident analyse: model usage limit reached", "err", modelErrorForLog(err))
		writeError(w, http.StatusTooManyRequests, CodeUsageLimit, "the model's usage limit was reached")
	case errors.Is(err, smartincidents.ErrCall) && isTimeout(err):
		writeError(w, http.StatusGatewayTimeout, CodeTimeout, "the model call timed out")
	case errors.Is(err, smartincidents.ErrCall):
		slog.ErrorContext(ctx, "smart incident analyse: model call failed", "err", modelErrorForLog(err))
		writeError(w, http.StatusBadGateway, CodeModelCallFailed, "the model could not be reached")
	default:
		slog.ErrorContext(ctx, "smart incident analyse: failed", "err", modelErrorForLog(err))
		writeError(w, http.StatusInternalServerError, CodeInternal, "internal error")
	}
}
