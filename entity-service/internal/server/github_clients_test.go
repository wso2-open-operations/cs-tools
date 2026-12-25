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
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

func TestNewEngineeringClient_OnlyWhenConfigured(t *testing.T) {
	if newEngineeringClient(&config.Config{}) != nil {
		t.Fatal("no base URL must give no client")
	}
	cfg := &config.Config{EngineeringEntityBaseURL: "https://engineering.example.com"}
	if newEngineeringClient(cfg) == nil {
		t.Fatal("a base URL must give a client")
	}
}

// TestNewGithubAPI_EngineeringEntityReadsNoToken: with the engineering client
// the selection returns it as is and never parses the token settings, so even
// a malformed GITHUB_REPO_TOKENS cannot matter.
func TestNewGithubAPI_EngineeringEntityReadsNoToken(t *testing.T) {
	cfg := &config.Config{GithubRepoTokens: "not json"}
	client := engineeringentity.New("https://engineering.example.com", engineeringentity.ClientCredentialsConfig{})
	got, err := newGithubAPI(cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if got != githubAPI(client) {
		t.Fatalf("got %T, want the shared engineering client", got)
	}
}

func TestNewGithubAPI_WithoutEngineeringEntityUsesTokens(t *testing.T) {
	got, err := newGithubAPI(&config.Config{GithubToken: "token-example-value"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.(*github.Router); !ok {
		t.Fatalf("got %T, want *github.Router", got)
	}
	if _, err := newGithubAPI(&config.Config{GithubRepoTokens: "not json"}, nil); err == nil {
		t.Fatal("a malformed GITHUB_REPO_TOKENS must still be refused on the token path")
	}
}
