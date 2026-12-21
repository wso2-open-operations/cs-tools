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
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// maxWSO2CloudMAUCount caps one org's count: far above any real org, well inside the INTEGER column.
const maxWSO2CloudMAUCount = 100_000_000

// wso2CloudMAUOrgID is the shape of a Moesif company id (a WSO2 Cloud org id), once lower-cased.
var wso2CloudMAUOrgID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

// WSO2CloudMAUService records and reads WSO2 Cloud orgs' monthly active users.
type WSO2CloudMAUService interface {
	// Record stores one batch of a month's counts (POST /wso2-cloud/monthly-active-users).
	Record(ctx context.Context, req domain.RecordWSO2CloudMAURequest) (domain.RecordWSO2CloudMAUResponse, error)
	// OrgMonths returns an org's latest computed months; monthsParam is the raw ?months value ("" for the default).
	OrgMonths(ctx context.Context, orgID, monthsParam string) (domain.WSO2CloudOrgMAUResponse, error)
}

type wso2CloudMAUService struct {
	repo repository.WSO2CloudMAURepository
	now  func() time.Time
}

// NewWSO2CloudMAUService constructs a WSO2CloudMAUService.
func NewWSO2CloudMAUService(repo repository.WSO2CloudMAURepository) WSO2CloudMAUService {
	return &wso2CloudMAUService{repo: repo, now: time.Now}
}

func (s *wso2CloudMAUService) Record(ctx context.Context, req domain.RecordWSO2CloudMAURequest) (domain.RecordWSO2CloudMAUResponse, error) {
	now := s.now().UTC()
	month, err := parseWSO2CloudMAUMonth(req.Month, now)
	if err != nil {
		return domain.RecordWSO2CloudMAUResponse{}, err
	}
	if req.ComputedAt.IsZero() {
		return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{Msg: "computedAt is required"}
	}
	if req.ComputedAt.After(now.Add(5 * time.Minute)) {
		return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{Msg: "computedAt must not be in the future"}
	}
	if req.ComputedAt.Before(month) {
		return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{Msg: "computedAt must not be before the month starts"}
	}
	if req.Items == nil {
		return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{
			Msg: "items is required (an empty list records a month with no activity)"}
	}
	if len(req.Items) > domain.WSO2CloudMAUMaxItems {
		return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{
			Msg: fmt.Sprintf("items: at most %d per request", domain.WSO2CloudMAUMaxItems)}
	}
	items := make([]domain.WSO2CloudOrgMAUCount, 0, len(req.Items))
	seen := make(map[string]bool, len(req.Items))
	for i, it := range req.Items {
		id, ok := normalizeWSO2CloudMAUOrgID(it.OrgID)
		if !ok {
			return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{
				Msg: fmt.Sprintf("items[%d].orgId must be an organization id (letters, digits and hyphens)", i)}
		}
		if seen[id] {
			return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{
				Msg: fmt.Sprintf("items[%d].orgId appears more than once", i)}
		}
		seen[id] = true
		if it.ActiveUsers == nil {
			return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{
				Msg: fmt.Sprintf("items[%d].activeUsers is required", i)}
		}
		if *it.ActiveUsers < 0 || *it.ActiveUsers > maxWSO2CloudMAUCount {
			return domain.RecordWSO2CloudMAUResponse{}, &apierror.ValidationError{
				Msg: fmt.Sprintf("items[%d].activeUsers must be between 0 and %d", i, maxWSO2CloudMAUCount)}
		}
		items = append(items, domain.WSO2CloudOrgMAUCount{OrgID: id, ActiveUsers: *it.ActiveUsers})
	}
	written, err := s.repo.Record(ctx, month, req.ComputedAt.UTC(), items, req.Final)
	if err != nil {
		return domain.RecordWSO2CloudMAUResponse{}, err
	}
	return domain.RecordWSO2CloudMAUResponse{Month: month.Format("2006-01"), Recorded: written}, nil
}

func (s *wso2CloudMAUService) OrgMonths(ctx context.Context, orgID, monthsParam string) (domain.WSO2CloudOrgMAUResponse, error) {
	id, ok := normalizeWSO2CloudMAUOrgID(orgID)
	if !ok {
		return domain.WSO2CloudOrgMAUResponse{}, &apierror.ValidationError{Msg: "orgId must be an organization id (letters, digits and hyphens)"}
	}
	months := domain.WSO2CloudMAUDefaultMonths
	if monthsParam != "" {
		n, err := strconv.Atoi(monthsParam)
		if err != nil || n < 1 || n > domain.WSO2CloudMAUMaxMonths {
			return domain.WSO2CloudOrgMAUResponse{}, &apierror.ValidationError{
				Msg: fmt.Sprintf("months must be a whole number from 1 to %d", domain.WSO2CloudMAUMaxMonths)}
		}
		months = n
	}
	out, err := s.repo.OrgMonths(ctx, id, months)
	if err != nil {
		return domain.WSO2CloudOrgMAUResponse{}, err
	}
	if out == nil {
		out = []domain.WSO2CloudOrgMAUMonth{}
	}
	return domain.WSO2CloudOrgMAUResponse{OrgID: id, Months: out}, nil
}

// parseWSO2CloudMAUMonth reads YYYY-MM as the first day of that month (UTC); a month after the current one is refused.
func parseWSO2CloudMAUMonth(value string, now time.Time) (time.Time, error) {
	month, err := time.Parse("2006-01", value)
	if err != nil {
		return time.Time{}, &apierror.ValidationError{Msg: "month must be a month (YYYY-MM)"}
	}
	current := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	if month.After(current) {
		return time.Time{}, &apierror.ValidationError{Msg: "month must not be after the current month"}
	}
	if month.Year() < 2000 {
		return time.Time{}, &apierror.ValidationError{Msg: "month must be from 2000 on"}
	}
	return month, nil
}

func normalizeWSO2CloudMAUOrgID(value string) (string, bool) {
	id := strings.ToLower(strings.TrimSpace(value))
	return id, wso2CloudMAUOrgID.MatchString(id)
}
