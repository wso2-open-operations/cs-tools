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

package config

import "testing"

// TestConfig_GithubIntegration_EngineeringEntityNeedsNoToken: with the
// engineering entity service configured the sync and case issue route run with
// no GitHub token at all, but the outbound worker (repository_dispatch, which
// that service cannot send) still needs one.
func TestConfig_GithubIntegration_EngineeringEntityNeedsNoToken(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		enabled, engineering, pat     bool
		login                         string
		wantIntegration, wantOutbound bool
	}{
		{"engineering entity only", true, true, false, "csm-bot", true, false},
		{"engineering entity and token", true, true, true, "csm-bot", true, true},
		{"token only", true, false, true, "csm-bot", true, true},
		{"neither", true, false, false, "csm-bot", false, false},
		{"switched off", false, true, true, "csm-bot", false, false},
		{"no login", true, true, true, "", false, false},
	} {
		c := Config{GithubIntegrationEnabled: tc.enabled, GithubIntegrationLogins: parseGithubLogins(tc.login)}
		if tc.engineering {
			c.EngineeringEntityBaseURL = "https://engineering.example.com"
		}
		if tc.pat {
			c.GithubToken = "token-example-value"
		}
		if got := c.HasGithubIntegration(); got != tc.wantIntegration {
			t.Errorf("%s: HasGithubIntegration = %v, want %v", tc.name, got, tc.wantIntegration)
		}
		if got := c.HasGithubOutbound(); got != tc.wantOutbound {
			t.Errorf("%s: HasGithubOutbound = %v, want %v", tc.name, got, tc.wantOutbound)
		}
	}
}

// TestConfig_Validate_EngineeringEntityRequiresNoGithubToken: Validate does not
// ask for a GitHub token when the engineering entity service is configured.
func TestConfig_Validate_EngineeringEntityRequiresNoGithubToken(t *testing.T) {
	c := baseValidConfig()
	c.GithubIntegrationEnabled = true
	c.GithubIntegrationLogins = []string{"csm-bot"}
	c.GithubToken, c.GithubRepoTokens = "", ""
	c.EngineeringEntityBaseURL = "https://engineering.example.com"
	c.OAuth2TokenURL, c.OAuth2ClientID, c.OAuth2ClientSecret = "https://idp.example.com/token", "client-id-example", "secret-example-value"
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}
