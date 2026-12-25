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

package config

import (
	"slices"
	"strings"
	"testing"
)

func TestParseGithubLogins(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      []string
	}{
		{"empty", "", nil},
		{"single", "csm-bot", []string{"csm-bot"}},
		{"list", "old-bot-login,git-repo-creation-app", []string{"old-bot-login", "git-repo-creation-app"}},
		{"spaces", "  old-bot-login ,\tgit-repo-creation-app  ", []string{"old-bot-login", "git-repo-creation-app"}},
		{"empties", ",old-bot-login,, ,git-repo-creation-app,", []string{"old-bot-login", "git-repo-creation-app"}},
		{"duplicates in other case keep the first spelling", "Old-Bot-Login,git-repo-creation-app,old-bot-login", []string{"Old-Bot-Login", "git-repo-creation-app"}},
		{"bot suffix", "jane-doe-bot[bot]", []string{"jane-doe-bot[bot]"}},
	} {
		if got := parseGithubLogins(tc.raw); !slices.Equal(got, tc.want) {
			t.Errorf("%s: parseGithubLogins(%q) = %q, want %q", tc.name, tc.raw, got, tc.want)
		}
	}
}

func TestConfig_Validate_GithubIntegrationLogins(t *testing.T) {
	tooMany := make([]string, maxGithubIntegrationLogins+1)
	for i := range tooMany {
		tooMany[i] = "bot-" + string(rune('a'+i))
	}
	for _, tc := range []struct {
		name    string
		logins  []string
		wantErr string
	}{
		{"none", nil, ""},
		{"single", []string{"csm-bot"}, ""},
		{"list", []string{"old-bot-login", "git-repo-creation-app"}, ""},
		{"bot suffix", []string{"jane-doe-bot[bot]"}, ""},
		{"inner whitespace", []string{"old-bot-login", "git repo"}, "entry 2"},
		{"underscore", []string{"jane_doe"}, "entry 1"},
		{"bot in the middle", []string{"jane[bot]doe"}, "entry 1"},
		{"too many", tooMany, "at most 10"},
	} {
		c := baseValidConfig()
		c.GithubIntegrationLogins = tc.logins
		err := c.Validate()
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%s: Validate() = %v, want nil", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "GITHUB_INTEGRATION_LOGIN") || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: Validate() = %v, want an error naming GITHUB_INTEGRATION_LOGIN and %q", tc.name, err, tc.wantErr)
		}
		for _, l := range tc.logins {
			if err != nil && strings.Contains(l, " ") && strings.Contains(err.Error(), l) {
				t.Errorf("%s: error echoes the offending entry: %v", tc.name, err)
			}
		}
	}
}

func TestConfig_Load_GithubIntegrationLogins(t *testing.T) {
	t.Setenv("GITHUB_INTEGRATION_LOGIN", " old-bot-login, git-repo-creation-app ,OLD-BOT-LOGIN")
	got := Load().GithubIntegrationLogins
	if want := []string{"old-bot-login", "git-repo-creation-app"}; !slices.Equal(got, want) {
		t.Errorf("Load().GithubIntegrationLogins = %q, want %q", got, want)
	}
}

func TestConfig_HasGithubIntegration_LoginList(t *testing.T) {
	c := Config{GithubIntegrationEnabled: true, GithubToken: "token-example-value"}
	if c.HasGithubIntegration() {
		t.Error("enabled with no logins")
	}
	c.GithubIntegrationLogins = []string{"old-bot-login", "git-repo-creation-app"}
	if !c.HasGithubIntegration() {
		t.Error("not enabled with a list of logins")
	}
}
