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
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

const (
	// MaxGitHubAssetBytes is the largest asset the proxy serves (25 MB).
	MaxGitHubAssetBytes int64 = 26214400

	// githubAssetTimeout stays inside the server's 60 s REQUEST_TIMEOUT and write
	// timeout (defaults), which cut a longer request anyway.
	githubAssetTimeout   = 55 * time.Second
	githubAssetRateLimit = 60

	msgGitHubAssetRateLimited = "GitHub is rate limiting requests; try again later."
	msgGitHubAssetFailed      = "The asset could not be loaded from GitHub."
)

// ErrGitHubAssetTooLarge is returned when the asset is over MaxGitHubAssetBytes.
var ErrGitHubAssetTooLarge = errors.New("github asset too large")

type productDiscussionAssetEngineering interface {
	GetIssueAsset(ctx context.Context, org, owner, repo string, number int, assetURL string) (engineeringentity.IssueAsset, error)
}

// ProductDiscussionAssetService streams a GitHub asset shown in a product discussion.
type ProductDiscussionAssetService interface {
	// GetGitHubAsset returns the asset's stream; the caller must Close its Body.
	GetGitHubAsset(ctx context.Context, id, rawURL string) (engineeringentity.IssueAsset, error)
}

// discussionContentSource says whether a discussion's content (issue body and
// comments, which CSM does not store) contains an asset URL. The asset proxy serves
// only URLs the discussion shows.
type discussionContentSource interface {
	ContainsAssetURL(ctx context.Context, workItemID, url string) (bool, error)
}

// noDiscussionContent is the source of NewProductDiscussionAssetService (no content
// wired in): it contains no URL, so every asset request is refused.
type noDiscussionContent struct{}

func (noDiscussionContent) ContainsAssetURL(context.Context, string, string) (bool, error) {
	return false, nil
}

type productDiscussionAssetService struct {
	eng     productDiscussionAssetEngineering
	repo    repository.ProductDiscussionRepository
	access  AccessService
	content discussionContentSource
	limiter *shareLimiter
}

// NewProductDiscussionAssetService constructs the service.
func NewProductDiscussionAssetService(eng productDiscussionAssetEngineering, repo repository.ProductDiscussionRepository, access AccessService) ProductDiscussionAssetService {
	return newProductDiscussionAssetService(eng, repo, access, noDiscussionContent{})
}

// NewProductDiscussionAssetServiceWithContent is NewProductDiscussionAssetService with
// the live GitHub content as the source of the URLs a discussion shows.
func NewProductDiscussionAssetServiceWithContent(eng productDiscussionAssetEngineering, repo repository.ProductDiscussionRepository, access AccessService, content ProductDiscussionContentService) ProductDiscussionAssetService {
	return newProductDiscussionAssetService(eng, repo, access, content)
}

func newProductDiscussionAssetService(eng productDiscussionAssetEngineering, repo repository.ProductDiscussionRepository, access AccessService, content discussionContentSource) ProductDiscussionAssetService {
	return &productDiscussionAssetService{eng: eng, repo: repo, access: access, content: content, limiter: newShareLimiter(githubAssetRateLimit, time.Minute)}
}

// cancelBody closes the body and releases the request context with it.
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

func (s *productDiscussionAssetService) GetGitHubAsset(ctx context.Context, id, rawURL string) (engineeringentity.IssueAsset, error) {
	if err := RequireInternalCaller(ctx, s.access, productWorkItemForbidden); err != nil {
		return engineeringentity.IssueAsset{}, err
	}
	if !validate.IsUUID(id) {
		return engineeringentity.IssueAsset{}, &apierror.ValidationError{Msg: "id must be a UUID"}
	}
	ref, err := ParseGitHubAssetURL(rawURL)
	if err != nil {
		return engineeringentity.IssueAsset{}, &apierror.ValidationError{Msg: "url is not a supported GitHub asset URL"}
	}
	link, err := s.repo.LinkTarget(ctx, id)
	if err != nil {
		return engineeringentity.IssueAsset{}, err
	}
	if ref.Kind == GitHubAssetRepoAsset &&
		(!strings.EqualFold(ref.Owner, link.Owner) || !strings.EqualFold(ref.Repo, link.Repository)) {
		return engineeringentity.IssueAsset{}, &apierror.ValidationError{Msg: "url is not a supported GitHub asset URL"}
	}
	// The per-user limit comes before any content read, so a caller cannot trigger
	// unlimited reads of GitHub through this route.
	if !s.limiter.allow(limiterKey(ctx), 1) {
		return engineeringentity.IssueAsset{}, &apierror.TooManyRequestsError{Msg: "too many asset requests; try again in a minute"}
	}
	found, err := s.content.ContainsAssetURL(ctx, id, rawURL)
	if err != nil {
		return engineeringentity.IssueAsset{}, err
	}
	if !found && strings.Contains(rawURL, "&") {
		// In raw HTML (`<img src="...?a=1&amp;b=2">`) the stored text has the
		// entity; the browser sends the decoded URL.
		found, err = s.content.ContainsAssetURL(ctx, id, strings.ReplaceAll(rawURL, "&", "&amp;"))
		if err != nil {
			return engineeringentity.IssueAsset{}, err
		}
	}
	if !found {
		return engineeringentity.IssueAsset{}, &apierror.NotFoundError{Msg: "asset not found in this discussion"}
	}

	cctx, cancel := context.WithTimeout(ctx, githubAssetTimeout)
	asset, err := s.eng.GetIssueAsset(cctx, link.Owner, link.Owner, link.Repository, link.IssueNumber, rawURL)
	if err != nil {
		cancel()
		return engineeringentity.IssueAsset{}, mapGitHubAssetError(err)
	}
	asset.Body = cancelBody{ReadCloser: asset.Body, cancel: cancel}
	if asset.Size > MaxGitHubAssetBytes {
		_ = asset.Body.Close()
		return engineeringentity.IssueAsset{}, ErrGitHubAssetTooLarge
	}
	return asset, nil
}

func mapGitHubAssetError(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var ee *engineeringentity.Error
	if errors.As(err, &ee) {
		switch ee.StatusCode {
		case http.StatusNotFound, http.StatusForbidden:
			return &apierror.NotFoundError{Msg: "asset not found"}
		case http.StatusBadRequest:
			return &apierror.ValidationError{Msg: "url is not a supported GitHub asset URL"}
		case http.StatusRequestEntityTooLarge:
			return ErrGitHubAssetTooLarge
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			return &UpstreamFailureError{Status: http.StatusServiceUnavailable, Msg: msgGitHubAssetRateLimited, RetryAfter: ee.RetryAfter}
		}
	}
	return &UpstreamFailureError{Status: http.StatusBadGateway, Msg: msgGitHubAssetFailed}
}
