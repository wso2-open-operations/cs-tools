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
	"errors"
	"log/slog"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/libs/azblobstore"
)

const (
	// minRetentionDays is the shortest time a closed work item's files may be kept
	// before removal, so a mistyped value cannot remove recent files.
	minRetentionDays = 30
	// defaultRetentionLimit and maxRetentionLimit bound one call.
	defaultRetentionLimit = 100
	maxRetentionLimit     = 500
)

type attachmentRetentionService struct {
	repo   repository.StoredAttachmentRepository
	access AccessService
	store  FileStore
	now    func() time.Time
}

// NewAttachmentRetentionService constructs an AttachmentRetentionService. store is
// nil when no storage is configured, which makes every call fail.
func NewAttachmentRetentionService(repo repository.StoredAttachmentRepository, access AccessService, store FileStore) AttachmentRetentionService {
	return &attachmentRetentionService{repo: repo, access: access, store: store, now: time.Now}
}

// ExpireClosedWorkItemFiles implements AttachmentRetentionService.
func (s *attachmentRetentionService) ExpireClosedWorkItemFiles(ctx context.Context, req domain.ExpireAttachmentsRequest) (domain.ExpireAttachmentsResult, error) {
	if err := RequireInternalCaller(ctx, s.access, "attachment retention is only available to internal services"); err != nil {
		return domain.ExpireAttachmentsResult{}, err
	}
	if req.ClosedForDays < minRetentionDays {
		return domain.ExpireAttachmentsResult{}, &apierror.ValidationError{Msg: "closedForDays must be at least 30"}
	}
	if s.store == nil {
		return domain.ExpireAttachmentsResult{}, &apierror.ServiceUnavailableError{Msg: "File storage is unavailable or not configured."}
	}
	limit := req.Limit
	switch {
	case limit <= 0:
		limit = defaultRetentionLimit
	case limit > maxRetentionLimit:
		limit = maxRetentionLimit
	}

	sys := repository.WithSystemIdentity(ctx)
	closedBefore := s.now().AddDate(0, 0, -req.ClosedForDays)
	rows, err := s.repo.ListClosedWorkItemFiles(sys, closedBefore, limit)
	if err != nil {
		return domain.ExpireAttachmentsResult{}, err
	}
	res := domain.ExpireAttachmentsResult{DryRun: req.DryRun, Found: len(rows), More: len(rows) == limit}
	for _, row := range rows {
		if !req.DryRun {
			switch s.expire(ctx, sys, row, closedBefore) {
			case expireFailed:
				res.Failed++
				continue
			case expireSkipped:
				continue
			}
		}
		res.Expired++
		res.Attachments = append(res.Attachments, row.Number)
	}
	return res, nil
}

// expireOutcome is what happened to one row.
type expireOutcome int

const (
	expireDone    expireOutcome = iota // the file was removed and the row is EXPIRED
	expireFailed                       // the file could not be removed; the row is COMPLETE and goes to the back
	expireSkipped                      // the row is no longer due (its case was reopened, or it was already handled)
)

// expire claims one row, then removes its file. The row is claimed first, and only
// while its work item is still closed, so a case reopened after the list was read
// keeps its files. A file that cannot be removed gives the row back (COMPLETE,
// at the back of the list), so the next run tries it again after the others.
func (s *attachmentRetentionService) expire(ctx, sys context.Context, row domain.StoredAttachmentRow, closedBefore time.Time) expireOutcome {
	if row.StorageKey == nil {
		return expireFailed
	}
	claimed, err := s.repo.ClaimExpired(sys, row.ID, closedBefore)
	if err != nil {
		slog.WarnContext(ctx, "could not claim a closed work item's attachment to expire", "attachmentId", row.ID, "error", err)
		return expireFailed
	}
	if !claimed {
		return expireSkipped
	}
	// A file that is already gone counts as removed.
	if err := s.store.Delete(ctx, *row.StorageKey); err != nil && !errors.Is(err, azblobstore.ErrNotFound) {
		slog.WarnContext(ctx, "could not remove a closed work item's attachment", "attachmentId", row.ID, "error", err)
		if _, relErr := s.repo.ReleaseExpired(sys, row.ID); relErr != nil {
			// The row stays EXPIRED while its file stays in the container: say where it is.
			slog.ErrorContext(ctx, "could not give back an attachment whose file was not removed",
				"attachmentId", row.ID, "storageKey", *row.StorageKey, "error", relErr)
		}
		return expireFailed
	}
	slog.InfoContext(ctx, "attachment expired",
		"audit", true, "action", "expire", "callerId", auditCaller(ctx),
		"correlationId", middleware.CorrelationIDFromContext(ctx), "attachmentId", row.ID, "attachmentNumber", row.Number)
	return expireDone
}
