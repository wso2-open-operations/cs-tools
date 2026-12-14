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
	"fmt"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// The event types and client_payload field names below are read by the log
// collection workflows in LOG_COLLECTION_REPO, so they are not ours to rename.
const (
	logCollectionEventType = "request_logs"
	logPurgeEventType      = "purge_case"
)

// logRequestTag is the tag the CSM portal backend puts on a service request
// once its log collection has started.
const logRequestTag = "component-log-request"

// logCollectionStartWindow is how long after its creation a service request
// may still start log collection. The CSM portal backend calls within seconds
// of creating it and retries for up to two minutes; an older request cannot
// be reused to start a new collection.
const logCollectionStartWindow = 10 * time.Minute

// LogCollectionService starts the log collection pipeline for a Component Log
// Request, and asks it to delete the logs once the request is closed. Both send
// a repository dispatch to LOG_COLLECTION_REPO; the caller never chooses the
// repository, the event type or the requester.
type LogCollectionService interface {
	Start(ctx context.Context, caseID string, req domain.StartLogCollectionRequest) error
	Purge(ctx context.Context, caseID string) error
}

type logCollectionService struct {
	cases                    CaseService
	access                   AccessService
	github                   githubDispatcher
	owner, repo              string
	csmPortalBackendClientID string
	now                      func() time.Time
}

// NewLogCollectionService constructs a LogCollectionService. ownerAndRepo is
// LOG_COLLECTION_REPO, already validated; when it is empty, every call is
// refused as not configured.
func NewLogCollectionService(cases CaseService, access AccessService, github githubDispatcher, ownerAndRepo, csmPortalBackendClientID string) LogCollectionService {
	owner, repo, _ := strings.Cut(ownerAndRepo, "/")
	return &logCollectionService{
		cases:                    cases,
		access:                   access,
		github:                   github,
		owner:                    owner,
		repo:                     repo,
		csmPortalBackendClientID: csmPortalBackendClientID,
		now:                      time.Now,
	}
}

// requireCSMPortalUser lets through only the CSM portal backend calling for a
// signed-in person, and returns that person's email. The backend checks the
// catalog item when the request is created; nothing stored on the case does,
// so no other caller may start collection.
func (s *logCollectionService) requireCSMPortalUser(ctx context.Context) (string, error) {
	const msg = "log collection is only available through the CSM portal"
	if err := RequireInternalCaller(ctx, s.access, msg); err != nil {
		return "", err
	}
	id := auth.IdentityFromContext(ctx)
	if s.csmPortalBackendClientID == "" || id.ClientID != s.csmPortalBackendClientID {
		return "", &apierror.ForbiddenError{Msg: msg}
	}
	if id.UserEmail == "" {
		return "", &apierror.ForbiddenError{Msg: "log collection can only be requested by a signed-in person"}
	}
	return id.UserEmail, nil
}

func (s *logCollectionService) requireConfigured() error {
	if s.owner == "" || s.repo == "" {
		return &apierror.ServiceUnavailableError{Msg: "log collection is not configured: LOG_COLLECTION_REPO is unset"}
	}
	return nil
}

// Start implements LogCollectionService.
func (s *logCollectionService) Start(ctx context.Context, caseID string, req domain.StartLogCollectionRequest) error {
	requestedBy, err := s.requireCSMPortalUser(ctx)
	if err != nil {
		return err
	}
	if err := validateUUIDs("id", []string{caseID}); err != nil {
		return err
	}
	if err := s.requireConfigured(); err != nil {
		return err
	}
	req = trimLogCollectionRequest(req)
	if err := validateLogCollectionRequest(req); err != nil {
		return err
	}
	c, err := s.cases.GetCaseByID(ctx, caseID)
	if err != nil {
		return err
	}
	switch {
	case c.Type == nil || *c.Type != "service_request":
		return &apierror.ConflictError{Msg: "log collection can only be started for a service request"}
	case c.ClosedOn != nil || (c.State != nil && *c.State == domain.CaseStateClosed):
		return &apierror.ConflictError{Msg: "log collection cannot be started for a closed service request"}
	case s.now().Sub(c.CreatedOn) > logCollectionStartWindow:
		return &apierror.ConflictError{Msg: "log collection can only be started when the service request is created"}
	}
	return s.dispatch(ctx, logCollectionEventType, logCollectionPayload(c, requestedBy, req))
}

// Purge implements LogCollectionService. The pipeline keeps the logs for its
// grace period before deleting them.
func (s *logCollectionService) Purge(ctx context.Context, caseID string) error {
	if _, err := s.requireCSMPortalUser(ctx); err != nil {
		return err
	}
	if err := validateUUIDs("id", []string{caseID}); err != nil {
		return err
	}
	if err := s.requireConfigured(); err != nil {
		return err
	}
	c, err := s.cases.GetCaseByID(ctx, caseID)
	if err != nil {
		return err
	}
	if !hasTag(c.Tags, logRequestTag) {
		return &apierror.ConflictError{Msg: "this case has no collected logs to delete"}
	}
	return s.dispatch(ctx, logPurgeEventType, map[string]any{"case_id": c.ID})
}

func (s *logCollectionService) dispatch(ctx context.Context, eventType string, payload map[string]any) error {
	if err := s.github.Dispatch(ctx, s.owner, s.repo, eventType, payload); err != nil {
		return &apierror.ServiceUnavailableError{Msg: fmt.Sprintf("log collection %s dispatch failed: %v", eventType, err)}
	}
	return nil
}

func trimLogCollectionRequest(req domain.StartLogCollectionRequest) domain.StartLogCollectionRequest {
	for _, field := range []*string{
		&req.Cluster, &req.Environment, &req.PodName, &req.StartTime, &req.EndTime,
		&req.NamedEmails, &req.Namespace, &req.Component, &req.ComponentID,
		&req.EnvironmentID, &req.Query,
	} {
		*field = strings.TrimSpace(*field)
	}
	return req
}

func validateLogCollectionRequest(req domain.StartLogCollectionRequest) error {
	var missing []string
	for _, f := range []struct{ name, value string }{
		{"cluster", req.Cluster},
		{"startTime", req.StartTime},
		{"endTime", req.EndTime},
		{"namedEmails", req.NamedEmails},
	} {
		if f.value == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return &apierror.ValidationError{Msg: "missing required fields: " + strings.Join(missing, ", ")}
	}
	// Each of these narrows the search on its own; without one, it would cover
	// a whole environment or cluster.
	if req.PodName == "" && req.ComponentID == "" && req.Namespace == "" {
		return &apierror.ValidationError{Msg: "one of podName, componentId or namespace is required"}
	}
	for _, f := range []struct{ name, value string }{
		{"componentId", req.ComponentID},
		{"environmentId", req.EnvironmentID},
	} {
		if f.value != "" && !validate.IsUUID(f.value) {
			return &apierror.ValidationError{Msg: f.name + " must be a UUID"}
		}
	}
	return nil
}

// logCollectionPayload is the request_logs client_payload. GitHub accepts at
// most 10 top-level properties, so the optional filters go under "options".
func logCollectionPayload(c domain.CaseView, requestedBy string, req domain.StartLogCollectionRequest) map[string]any {
	payload := map[string]any{
		"case_id":      c.ID,
		"request_id":   c.Number,
		"requested_by": requestedBy,
		"cluster":      req.Cluster,
		"pod_name":     req.PodName,
		"start_time":   req.StartTime,
		"end_time":     req.EndTime,
		"named_emails": req.NamedEmails,
	}
	options := map[string]any{}
	for key, value := range map[string]string{
		"environment":    req.Environment,
		"namespace":      req.Namespace,
		"component":      req.Component,
		"component_id":   req.ComponentID,
		"environment_id": req.EnvironmentID,
		"query":          req.Query,
	} {
		if value != "" {
			options[key] = value
		}
	}
	payload["options"] = options
	return payload
}

func hasTag(tags []domain.Tag, label string) bool {
	for _, t := range tags {
		if strings.EqualFold(t.Label, label) {
			return true
		}
	}
	return false
}
