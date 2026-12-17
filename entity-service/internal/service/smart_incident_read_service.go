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
package service

import (
	"context"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// SmartIncidentReadService backs GET /incidents/{id}/smart-incident.
type SmartIncidentReadService interface {
	IncidentSmartIncident(ctx context.Context, incidentID string) (domain.IncidentSmartIncident, error)
}

type smartIncidentReadService struct {
	repo repository.SmartIncidentReader
}

// NewSmartIncidentReadService returns a SmartIncidentReadService.
func NewSmartIncidentReadService(repo repository.SmartIncidentReader) SmartIncidentReadService {
	return &smartIncidentReadService{repo: repo}
}

func (s *smartIncidentReadService) IncidentSmartIncident(ctx context.Context, incidentID string) (domain.IncidentSmartIncident, error) {
	incidentID = strings.TrimSpace(incidentID)
	if !validate.IsUUID(incidentID) {
		return domain.IncidentSmartIncident{}, &apierror.ValidationError{Msg: "incident id must be a UUID"}
	}
	got, err := s.repo.IncidentSmartIncident(ctx, incidentID)
	if err != nil {
		return domain.IncidentSmartIncident{}, err
	}
	if got == nil {
		return domain.IncidentSmartIncident{}, &apierror.NotFoundError{Msg: "incident not found"}
	}
	return *got, nil
}
