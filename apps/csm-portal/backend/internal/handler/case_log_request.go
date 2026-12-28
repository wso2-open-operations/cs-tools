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

// Names (catalog_variable.name) of the "Component Log Request" questions.
// The form submits answers by question id, and the ids may differ between
// environments, so answers are matched to these names through the item's
// questions.
const (
	clusterQuestion       = "cluster"
	environmentQuestion   = "choreo_environment"
	namespaceQuestion     = "namespace"
	podNameQuestion       = "pod_name"
	startTimeQuestion     = "start_time"
	endTimeQuestion       = "end_time"
	namedEmailsQuestion   = "people_who_need_access"
	componentIDQuestion   = "component_id"
	environmentIDQuestion = "environment_id"
	searchTextQuestion    = "search_text"
	// componentQuestion is componentIDQuestion's name until migration 0348
	// renames it.
	componentQuestion = "component"
)

// The portal form marks these mandatory; nothing else enforces it.
var requiredLogRequestQuestions = []struct{ name, text string }{
	{clusterQuestion, "Cluster"},
	{startTimeQuestion, "Start Time"},
	{endTimeQuestion, "End Time"},
	{namedEmailsQuestion, "People Who Need Access"},
}

// Variables so tests can shorten them. logCollectionStartTimeout bounds every
// dispatch to the entity service, the purge on close as well as the start.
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

// WaitForLogCollection lets dispatches still retrying (starts and purges) finish
// before shutdown, up to ctx's deadline. It reports whether they all finished.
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
	CatalogID     string `json:"catalogId"`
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
	answerByName, err := h.answersByQuestionName(ctx, user, form, caseID)
	if err != nil {
		slog.ErrorContext(ctx, "log collection not started: the catalog item's questions could not be read", "userID", user.UserID, "caseID", caseID, "err", logSafeError(err))
		h.addLogCollectionWorkNote(ctx, user, caseID,
			"Log collection could not be started (the form's questions could not be read). Raise the request again, or ask the SRE team to run it.")
		return
	}

	answers := newLogCollectionAnswers(answerByName)
	var missingQuestions []string
	for _, q := range requiredLogRequestQuestions {
		if answerByName[q.name] == "" {
			missingQuestions = append(missingQuestions, q.text)
		}
	}
	// Each of these narrows the search on its own, so the form makes none of
	// them mandatory, but at least one is needed. A component name is not an
	// ID, so it does not count.
	if answers.PodName == "" && answers.ComponentID == "" && answers.Namespace == "" {
		missingQuestions = append(missingQuestions, "one of Pod Name, Component ID or Namespace")
	}
	if len(missingQuestions) > 0 {
		slog.WarnContext(ctx, "log collection not started: required answers missing", "userID", user.UserID, "caseID", caseID, "missing", missingQuestions)
		h.addLogCollectionWorkNote(ctx, user, caseID,
			"Log collection was not started: these answers are missing: "+strings.Join(missingQuestions, ", ")+". Raise a new request with them filled in.")
		return
	}
	if invalid := invalidIDQuestions(answers); len(invalid) > 0 {
		slog.WarnContext(ctx, "log collection not started: an ID answer is not a UUID", "userID", user.UserID, "caseID", caseID, "invalid", invalid)
		h.addLogCollectionWorkNote(ctx, user, caseID,
			"Log collection was not started: these answers must be UUIDs, as on the CRE case: "+strings.Join(invalid, ", ")+". Raise a new request with them corrected.")
		return
	}

	body, err := json.Marshal(answers)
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

type catalogItemQuestions struct {
	Variables []struct {
		ID   string  `json:"id"`
		Name *string `json:"name"`
	} `json:"variables"`
}

// answersByQuestionName keys the form's answers by question name, reading the
// item's questions from the entity service. The read is retried like the
// dispatch.
func (h *CaseHandler) answersByQuestionName(ctx context.Context, user *middleware.UserInfo, form logRequestForm, caseID string) (map[string]string, error) {
	var raw []byte
	err := dispatchWithRetry(ctx,
		func(ctx context.Context) error {
			var err error
			raw, err = h.entity.GetCatalogItemVariables(ctx, form.CatalogID, form.CatalogItemID)
			return err
		},
		func(attempt int, err error) {
			slog.WarnContext(ctx, "catalog item questions read attempt failed", "userID", user.UserID, "caseID", caseID, "attempt", attempt, "err", logSafeError(err))
		})
	if err != nil {
		return nil, err
	}
	var questions catalogItemQuestions
	if err := json.Unmarshal(raw, &questions); err != nil {
		return nil, fmt.Errorf("parse catalog item questions: %w", err)
	}
	nameByID := make(map[string]string, len(questions.Variables))
	for _, q := range questions.Variables {
		if q.Name != nil {
			nameByID[strings.ToLower(q.ID)] = *q.Name
		}
	}
	answerByName := make(map[string]string, len(form.Variables))
	for _, v := range form.Variables {
		if name, ok := nameByID[strings.ToLower(strings.TrimSpace(v.ID))]; ok {
			answerByName[name] = strings.TrimSpace(v.Value)
		}
	}
	return answerByName, nil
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

func newLogCollectionAnswers(answerByName map[string]string) logCollectionAnswers {
	answers := logCollectionAnswers{
		Cluster:       answerByName[clusterQuestion],
		Environment:   answerByName[environmentQuestion],
		PodName:       answerByName[podNameQuestion],
		StartTime:     answerByName[startTimeQuestion],
		EndTime:       answerByName[endTimeQuestion],
		NamedEmails:   answerByName[namedEmailsQuestion],
		Namespace:     answerByName[namespaceQuestion],
		ComponentID:   answerByName[componentIDQuestion],
		EnvironmentID: answerByName[environmentIDQuestion],
		Query:         answerByName[searchTextQuestion],
	}
	// Until migration 0348 runs, the question is "component" and asks for a
	// component name, which only names the archive; sending it as the ID would
	// be refused.
	if legacy := answerByName[componentQuestion]; uuidRe.MatchString(legacy) {
		answers.ComponentID = legacy
	} else {
		answers.Component = legacy
	}
	return answers
}

// invalidIDQuestions names the ID questions whose answer is not a UUID. The
// form checks them, but a request can be sent without the form.
func invalidIDQuestions(answers logCollectionAnswers) []string {
	var invalid []string
	for _, q := range []struct{ text, value string }{
		{"Component ID", answers.ComponentID},
		{"Environment ID", answers.EnvironmentID},
	} {
		if q.value != "" && !uuidRe.MatchString(q.value) {
			invalid = append(invalid, q.text)
		}
	}
	return invalid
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
			wait += rand.N(wait/4 + 1) // #nosec G404 -- retry jitter, not a security value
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
