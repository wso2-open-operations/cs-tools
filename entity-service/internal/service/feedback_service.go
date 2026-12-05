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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// validFeedbackBuckets is the closed set of bucket granularities the backing
// data source accepts for POST /cases/feedback/aggregate.
var validFeedbackBuckets = map[domain.FeedbackBucket]bool{
	domain.FeedbackBucketDay:                     true,
	domain.FeedbackBucketWeek:                    true,
	domain.FeedbackBucketMonth:                   true,
	domain.FeedbackBucketRating:                  true,
	domain.FeedbackBucketReasonsVeryDissatisfied: true,
	domain.FeedbackBucketReasonsDissatisfied:     true,
	domain.FeedbackBucketReasonsNeutral:          true,
	domain.FeedbackBucketReasonsSatisfied:        true,
	domain.FeedbackBucketReasonsVerySatisfied:    true,
}

// feedbackUnavailableMsg is the reason returned by every
// unavailableFeedbackService method: only an unrecognised data source falls
// back to it, since feedback is implemented natively on PostgreSQL.
const feedbackUnavailableMsg = "case feedback is not available for this data source"

// unavailableFeedbackService is the FeedbackService stand-in for a data
// source that has no feedback store. Every operation reports a 503 rather than
// the route being left unregistered: an unregistered route answers 404, which
// the OpenAPI spec does not document for these paths and which callers cannot
// distinguish from a genuinely missing resource. Mirrors
// unavailableTaskService (task_service.go), which exists for the identical
// reason.
//
// routes.go no longer selects it for the Postgres data source
// (pgFeedbackService serves them from work_item_feedback); it is kept as the
// fallback for any future data source without a feedback store.
type unavailableFeedbackService struct{}

// NewUnavailableFeedbackService returns a FeedbackService that reports every
// feedback operation as unavailable for the current data source.
func NewUnavailableFeedbackService() FeedbackService { return &unavailableFeedbackService{} }

// SearchFeedback implements FeedbackService.
func (s *unavailableFeedbackService) SearchFeedback(_ context.Context, _ domain.SearchFeedbackRequest) (domain.SearchFeedbackResponse, error) {
	return domain.SearchFeedbackResponse{}, &apierror.ServiceUnavailableError{Msg: feedbackUnavailableMsg}
}

// AggregateFeedback implements FeedbackService.
func (s *unavailableFeedbackService) AggregateFeedback(_ context.Context, _ domain.AggregateFeedbackRequest) (domain.AggregateFeedbackResponse, error) {
	return domain.AggregateFeedbackResponse{}, &apierror.ServiceUnavailableError{Msg: feedbackUnavailableMsg}
}
