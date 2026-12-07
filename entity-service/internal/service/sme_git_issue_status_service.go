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
	"strconv"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// SMEGitIssueStatusService answers GET /sme-git-issues/status from what the
// GitHub webhook recorded (WithSMEGitIssueStateRecorder).
type SMEGitIssueStatusService interface {
	// Status reads one issue. repository is "owner/name" and number a
	// positive issue number, both as the query carried them; anything else
	// is a ValidationError. An issue never seen is Found false, not an error.
	Status(ctx context.Context, repository, number string) (domain.SMEGitIssueStatus, error)
}

type smeGitIssueStatusService struct {
	repo repository.SMEGitIssueStateRepository
}

// NewSMEGitIssueStatusService constructs the service.
func NewSMEGitIssueStatusService(repo repository.SMEGitIssueStateRepository) SMEGitIssueStatusService {
	return &smeGitIssueStatusService{repo: repo}
}

// Status implements SMEGitIssueStatusService.
func (s *smeGitIssueStatusService) Status(ctx context.Context, repo, number string) (domain.SMEGitIssueStatus, error) {
	repo = strings.TrimSpace(repo)
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") || len(repo) > 255 {
		return domain.SMEGitIssueStatus{}, &apierror.ValidationError{Msg: "repository must be owner/name"}
	}
	n, err := strconv.Atoi(strings.TrimSpace(number))
	if err != nil || n <= 0 {
		return domain.SMEGitIssueStatus{}, &apierror.ValidationError{Msg: "number must be a positive issue number"}
	}
	return s.repo.Status(ctx, repo, n)
}
