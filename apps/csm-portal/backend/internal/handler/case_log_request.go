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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// logRequestTag marks a service request the pipeline was started for. A
// Postgres service request does not keep its catalog item, so closing one
// finds out it is a log request from this tag, as does the entity service's
// DELETE /cases/{id}/log-collection. The portal's close dialog keys its
// warning on the same label.
const logRequestTag = "component-log-request"

// Question ids of the "Component Log Request" catalog item. Entity-service
// migrations 0312 and 0348 fix them, so they are the same in every
// environment.
const (
	clusterQuestionID       = "f239e6be-0b03-49e9-8d66-4ea06858f161"
	environmentQuestionID   = "81f21d11-4ecd-43cb-ad44-256532137748"
	namespaceQuestionID     = "dd6c260d-049b-4dd4-969e-0d9acce0fbb1"
	podNameQuestionID       = "b7dcd5d4-2d62-4406-8dbd-1c7b4cd3bd78"
	startTimeQuestionID     = "48bcac1b-0c37-4882-bc7e-6f5afc699e9d"
	endTimeQuestionID       = "d3a37969-c277-4ab5-ba95-0df23a0f8478"
	namedEmailsQuestionID   = "1cae4e36-b64d-48e6-b196-8f62e0cfe044"
	componentIDQuestionID   = "f8f732aa-42d6-4da6-8872-2f3bc5bd0217"
	environmentIDQuestionID = "e16acd28-427e-4e4c-ac04-d4b6321a1767"
	searchTextQuestionID    = "fccb11bc-8911-4245-bf0b-f406f4840821"
)

type logRequestQuestion struct{ id, text string }

// The portal form marks these mandatory; nothing else enforces it.
var requiredLogRequestQuestions = []logRequestQuestion{
	{clusterQuestionID, "Cluster"},
	{startTimeQuestionID, "Start Time"},
	{endTimeQuestionID, "End Time"},
	{namedEmailsQuestionID, "People Who Need Access"},
}

// Each of these narrows the search on its own, so the form makes none of them
// mandatory, but at least one must be answered.
var oneOfLogRequestQuestions = []logRequestQuestion{
	{podNameQuestionID, "Pod Name"},
	{componentIDQuestionID, "Component ID"},
	{namespaceQuestionID, "Namespace"},
}

// Variables so tests can shorten them.
var (
	dispatchRetryDelays       = []time.Duration{2 * time.Second, 8 * time.Second}
	logCollectionStartTimeout = 2 * time.Minute
	logCollectionNoteTimeout  = 15 * time.Second
)

type pipelineDispatcher interface {
	StartLogCollection(ctx context.Context, caseID string, body []byte) error
	PurgeLogCollection(ctx context.Context, caseID string) error
}

// LogCollectionConfig says which catalog item starts the log collection
// pipeline. The entity service holds which repository runs it.
type LogCollectionConfig struct {
	CatalogItemID string
}

type logCollection struct {
	pipeline pipelineDispatcher
	cfg      LogCollectionConfig
	running  sync.WaitGroup
}

// WithLogCollection makes POST /cases start the log collection pipeline after
// a service request is created from cfg.CatalogItemID, and closing such a
// request (PATCH /cases/{id}) ask the pipeline to delete its logs. Unset,
// both are unchanged.
func (h *CaseHandler) WithLogCollection(pipeline pipelineDispatcher, cfg LogCollectionConfig) *CaseHandler {
	h.logCollection = &logCollection{pipeline: pipeline, cfg: cfg}
	return h
}

// WaitForLogCollection lets dispatches still retrying finish before shutdown,
// up to ctx's deadline. It reports whether they all finished.
func (h *CaseHandler) WaitForLogCollection(ctx context.Context) bool {
	if h.logCollection == nil {
		return true
	}
	allDone := make(chan struct{})
	go func() {
		h.logCollection.running.Wait()
		close(allDone)
	}()
	select {
	case <-allDone:
		return true
	case <-ctx.Done():
		slog.Warn("shutdown: abandoned log collection starts that were still retrying")
		return false
	}
}

type logRequestForm struct {
	Type          string `json:"type"`
	CatalogItemID string `json:"catalogItemId"`
	Variables     []struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	} `json:"variables"`
}

type createdCase struct {
	Case struct {
		ID     string `json:"id"`
		Number string `json:"number"`
	} `json:"case"`
}

// startLogCollection starts the pipeline in the background when the service
// request just created is a Component Log Request, so the response never
// waits on GitHub. The outcome is reported as a work note on the case.
func (h *CaseHandler) startLogCollection(ctx context.Context, user *middleware.UserInfo, requestBody, responseBody []byte) {
	lc := h.logCollection
	if lc == nil {
		return
	}
	var form logRequestForm
	if err := json.Unmarshal(requestBody, &form); err != nil || form.Type != "service_request" || !strings.EqualFold(form.CatalogItemID, lc.cfg.CatalogItemID) {
		return
	}
	var created createdCase
	if err := json.Unmarshal(responseBody, &created); err != nil || created.Case.ID == "" {
		slog.ErrorContext(ctx, "log collection not started: the create response has no case id", "userID", user.UserID, "err", err)
		return
	}

	// Keep the request's values (user token, correlation id) but not its
	// cancellation, which comes as soon as the response is written.
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logCollectionStartTimeout)
	lc.running.Add(1)
	go func() {
		defer lc.running.Done()
		defer cancel()
		h.dispatchLogCollection(bgCtx, user, form, created.Case.ID, created.Case.Number)
	}()
}

func (h *CaseHandler) dispatchLogCollection(ctx context.Context, user *middleware.UserInfo, form logRequestForm, caseID, caseNumber string) {
	lc := h.logCollection
	answerByQuestionID := make(map[string]string, len(form.Variables))
	for _, v := range form.Variables {
		answerByQuestionID[v.ID] = strings.TrimSpace(v.Value)
	}

	var missingQuestions []string
	for _, q := range requiredLogRequestQuestions {
		if answerByQuestionID[q.id] == "" {
			missingQuestions = append(missingQuestions, q.text)
		}
	}
	if !anyAnswered(answerByQuestionID, oneOfLogRequestQuestions) {
		missingQuestions = append(missingQuestions, "one of Pod Name, Component ID or Namespace")
	}
	if len(missingQuestions) > 0 {
		slog.WarnContext(ctx, "log collection not started: required answers missing", "userID", user.UserID, "caseID", caseID, "missing", missingQuestions)
		h.addLogCollectionWorkNote(ctx, user, caseID,
			"Log collection was not started: these answers are missing: "+strings.Join(missingQuestions, ", ")+". Raise a new request with them filled in.")
		return
	}

	body, err := json.Marshal(newLogCollectionAnswers(answerByQuestionID))
	if err != nil {
		slog.ErrorContext(ctx, "failed to build log collection request", "userID", user.UserID, "caseID", caseID, "err", err)
		return
	}
	err = dispatchWithRetry(ctx,
		func(ctx context.Context) error {
			return lc.pipeline.StartLogCollection(ctx, caseID, body)
		},
		func(attempt int, err error) {
			slog.WarnContext(ctx, "log collection dispatch attempt failed", "userID", user.UserID, "caseID", caseID, "attempt", attempt, "err", logSafeError(err))
		})
	if err != nil {
		slog.ErrorContext(ctx, "log collection could not be started", "userID", user.UserID, "caseID", caseID, "err", logSafeError(err))
		h.addLogCollectionWorkNote(ctx, user, caseID,
			"Log collection could not be started ("+dispatchFailureReason(err)+"). Raise the request again, or ask the SRE team to run it.")
		return
	}
	slog.InfoContext(ctx, "log collection started", "userID", user.UserID, "caseID", caseID, "requestID", caseNumber)
	h.tagLogRequest(ctx, user, caseID)
	h.addLogCollectionWorkNote(ctx, user, caseID,
		"Log collection started. The result will be posted here when it finishes.")
}

// tagLogRequest is best-effort. Without the tag, closing the request does not
// delete its logs; the pipeline's retention period still does.
func (h *CaseHandler) tagLogRequest(ctx context.Context, user *middleware.UserInfo, caseID string) {
	tag, err := json.Marshal(map[string]string{"label": logRequestTag})
	if err != nil {
		slog.ErrorContext(ctx, "failed to build log request tag", "userID", user.UserID, "caseID", caseID, "err", err)
		return
	}
	if _, err := h.entity.AddCaseTag(ctx, caseID, tag); err != nil {
		slog.WarnContext(ctx, "failed to tag log request; closing it will not delete its logs", "userID", user.UserID, "caseID", caseID, "err", logSafeError(err))
	}
}

type caseTags struct {
	Tags []struct {
		Label string `json:"label"`
	} `json:"tags"`
}

func (c caseTags) has(label string) bool {
	for _, t := range c.Tags {
		if t.Label == label {
			return true
		}
	}
	return false
}

// startLogPurge asks the pipeline, in the background, to delete a closed log
// request's logs. The pipeline keeps them for its grace period first, so the
// people on the request can still download them.
func (h *CaseHandler) startLogPurge(ctx context.Context, user *middleware.UserInfo, caseID string) {
	lc := h.logCollection
	if lc == nil {
		return
	}
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logCollectionStartTimeout)
	lc.running.Add(1)
	go func() {
		defer lc.running.Done()
		defer cancel()
		h.dispatchLogPurge(bgCtx, user, caseID)
	}()
}

func (h *CaseHandler) dispatchLogPurge(ctx context.Context, user *middleware.UserInfo, caseID string) {
	lc := h.logCollection
	err := dispatchWithRetry(ctx,
		func(ctx context.Context) error {
			return lc.pipeline.PurgeLogCollection(ctx, caseID)
		},
		func(attempt int, err error) {
			slog.WarnContext(ctx, "log deletion dispatch attempt failed", "userID", user.UserID, "caseID", caseID, "attempt", attempt, "err", logSafeError(err))
		})
	if err != nil {
		slog.ErrorContext(ctx, "log deletion could not be requested", "userID", user.UserID, "caseID", caseID, "err", logSafeError(err))
		h.addLogCollectionWorkNote(ctx, user, caseID,
			"The logs of this request could not be scheduled for deletion ("+dispatchFailureReason(err)+"). Ask the SRE team to delete them; otherwise they are deleted when the retention period ends.")
		return
	}
	slog.InfoContext(ctx, "log deletion requested", "userID", user.UserID, "caseID", caseID)
}

// logCollectionAnswers is the body of the entity service's
// POST /cases/{id}/log-collection. The entity service adds the case and the
// requester (the signed-in user) itself.
type logCollectionAnswers struct {
	Cluster       string `json:"cluster"`
	Environment   string `json:"environment,omitempty"`
	PodName       string `json:"podName,omitempty"`
	StartTime     string `json:"startTime"`
	EndTime       string `json:"endTime"`
	NamedEmails   string `json:"namedEmails"`
	Namespace     string `json:"namespace,omitempty"`
	Component     string `json:"component,omitempty"`
	ComponentID   string `json:"componentId,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
	Query         string `json:"query,omitempty"`
}

func newLogCollectionAnswers(answerByQuestionID map[string]string) logCollectionAnswers {
	answers := logCollectionAnswers{
		Cluster:       answerByQuestionID[clusterQuestionID],
		Environment:   answerByQuestionID[environmentQuestionID],
		PodName:       answerByQuestionID[podNameQuestionID],
		StartTime:     answerByQuestionID[startTimeQuestionID],
		EndTime:       answerByQuestionID[endTimeQuestionID],
		NamedEmails:   answerByQuestionID[namedEmailsQuestionID],
		Namespace:     answerByQuestionID[namespaceQuestionID],
		EnvironmentID: answerByQuestionID[environmentIDQuestionID],
		Query:         answerByQuestionID[searchTextQuestionID],
	}
	// Until migration 0348 runs, the same question asks for a component name,
	// which only names the archive; sending it as the ID would be refused.
	if component := answerByQuestionID[componentIDQuestionID]; uuidRe.MatchString(component) {
		answers.ComponentID = component
	} else {
		answers.Component = component
	}
	return answers
}

func anyAnswered(answerByQuestionID map[string]string, questions []logRequestQuestion) bool {
	for _, q := range questions {
		if answerByQuestionID[q.id] != "" {
			return true
		}
	}
	return false
}

// dispatchWithRetry tries once plus once per entry in dispatchRetryDelays,
// with up to 25% jitter on each wait. Only errors that may pass on a second
// try are retried.
func dispatchWithRetry(ctx context.Context, dispatch func(context.Context) error, onAttemptFailed func(attempt int, err error)) error {
	for attempt := 1; ; attempt++ {
		err := dispatch(ctx)
		if err == nil {
			return nil
		}
		onAttemptFailed(attempt, err)
		if attempt > len(dispatchRetryDelays) || !isRetryableDispatchError(err) {
			return err
		}
		wait := dispatchRetryDelays[attempt-1]
		if wait > 0 {
			wait += rand.N(wait/4 + 1)
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return err
		}
	}
}

// isRetryableDispatchError: a network error, timeout, 429 or 5xx may pass on
// a second try; any other 4xx will fail the same way again.
func isRetryableDispatchError(err error) bool {
	var upstream *apierror.Error
	if errors.As(err, &upstream) {
		return upstream.StatusCode == http.StatusTooManyRequests || upstream.StatusCode >= http.StatusInternalServerError
	}
	return true
}

// dispatchFailureReason never includes the upstream response body.
func dispatchFailureReason(err error) string {
	var upstream *apierror.Error
	if errors.As(err, &upstream) {
		return fmt.Sprintf("the entity service answered %d", upstream.StatusCode)
	}
	return "the entity service could not be reached"
}

// logSafeError leaves out an upstream or token endpoint response body, which
// may carry details that should not reach the logs.
func logSafeError(err error) string {
	var upstream *apierror.Error
	if errors.As(err, &upstream) {
		return fmt.Sprintf("upstream returned %d", upstream.StatusCode)
	}
	var tokenErr *oauth2.RetrieveError
	if errors.As(err, &tokenErr) {
		if tokenErr.Response != nil {
			return fmt.Sprintf("token endpoint returned %d", tokenErr.Response.StatusCode)
		}
		return "token request failed"
	}
	return err.Error()
}

// addLogCollectionWorkNote is best-effort: the case already exists. The note
// gets its own deadline, so a failure reported after a dispatch timed out
// still posts.
func (h *CaseHandler) addLogCollectionWorkNote(ctx context.Context, user *middleware.UserInfo, caseID, content string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logCollectionNoteTimeout)
	defer cancel()
	note, err := json.Marshal(map[string]string{"type": "work_note", "content": content})
	if err != nil {
		slog.ErrorContext(ctx, "failed to build log collection work note", "userID", user.UserID, "caseID", caseID, "err", err)
		return
	}
	if _, err := h.entity.CreateCaseComment(ctx, caseID, note); err != nil {
		slog.WarnContext(ctx, "failed to add log collection work note", "userID", user.UserID, "caseID", caseID, "err", logSafeError(err))
	}
}
