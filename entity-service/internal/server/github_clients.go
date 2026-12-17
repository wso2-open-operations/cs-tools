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

package server

import (
	"context"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

// githubAPI is what the case issue route, the change-request sync and the
// repository config reads need from GitHub. Both *github.Router (personal
// access tokens) and *engineeringentity.Client satisfy it.
type githubAPI interface {
	CreateIssue(ctx context.Context, owner, repository, title, body string, labels []string) (*github.CreatedIssue, error)
	CreateComment(ctx context.Context, issue github.Issue, body string) (*github.Comment, error)
	SetLabels(ctx context.Context, issue github.Issue, labels []string) error
	AddLabel(ctx context.Context, issue github.Issue, label string) error
	RemoveLabel(ctx context.Context, issue github.Issue, label string) error
	SetState(ctx context.Context, issue github.Issue, state github.State) error
	FileContent(ctx context.Context, owner, repository, path string) ([]byte, error)
}

var (
	_ githubAPI = (*github.Router)(nil)
	_ githubAPI = (*engineeringentity.Client)(nil)
)

// newEngineeringClient builds the one engineering entity client the process
// shares (it caches its access token), or nil when ENGINEERING_ENTITY_BASE_URL
// is not set.
func newEngineeringClient(cfg *config.Config) *engineeringentity.Client {
	if !cfg.HasEngineeringEntity() {
		return nil
	}
	return engineeringentity.New(cfg.EngineeringEntityBaseURL, engineeringentity.ClientCredentialsConfig{
		TokenURL:     cfg.OAuth2TokenURL,
		ClientID:     cfg.OAuth2ClientID,
		ClientSecret: cfg.OAuth2ClientSecret,
		Scopes:       cfg.EngineeringEntityScopes,
	})
}

// newGithubAPI picks the GitHub access for the sync, case issue route and
// repository config reads: the engineering entity client when there is one
// (no GitHub token is parsed or read), else a router over GITHUB_REPO_TOKENS
// and GITHUB_TOKEN. A malformed GITHUB_REPO_TOKENS is an error only on the
// token path.
func newGithubAPI(cfg *config.Config, engineering *engineeringentity.Client) (githubAPI, error) {
	if engineering != nil {
		return engineering, nil
	}
	repoTokens, err := github.ParseRepoTokens(cfg.GithubRepoTokens)
	if err != nil {
		return nil, err
	}
	return github.NewRouter(github.Config{BaseURL: cfg.GithubBaseURL}, cfg.GithubToken, repoTokens), nil
}
