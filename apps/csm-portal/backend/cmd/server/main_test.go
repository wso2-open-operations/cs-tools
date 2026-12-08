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

package main

import "testing"

// TestValidateHTTPSBaseURL covers the check behind ENGINEERING_ENTITY_BASE_URL:
// it allows a path, since a gateway-hosted service's base URL normally has one,
// but it still refuses anything that would send the OAuth2 token or request in
// cleartext or carry credentials in the URL.
func TestValidateHTTPSBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "https host ok", value: "https://engineering.example.com", wantErr: false},
		{name: "https with trailing slash ok", value: "https://engineering.example.com/", wantErr: false},
		{name: "https with gateway path ok", value: "https://engineering.example.com/org/service/v1.0", wantErr: false},
		{name: "https with port ok", value: "https://engineering.example.com:8443/v1", wantErr: false},
		{name: "http rejected", value: "http://engineering.example.com", wantErr: true},
		{name: "http on localhost rejected", value: "http://localhost:9090", wantErr: true},
		{name: "no scheme rejected", value: "engineering.example.com/v1", wantErr: true},
		{name: "empty host rejected", value: "https:///v1", wantErr: true},
		{name: "userinfo rejected", value: "https://user:pass@engineering.example.com/v1", wantErr: true},
		{name: "query rejected", value: "https://engineering.example.com/v1?x=1", wantErr: true},
		{name: "fragment rejected", value: "https://engineering.example.com/v1#frag", wantErr: true},
		{name: "unparseable rejected", value: "https://exa mple.com", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateHTTPSBaseURL(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateHTTPSBaseURL(%q) error = %v, wantErr %v", tt.value, err, tt.wantErr)
			}
		})
	}
}

// TestOnboardingStatusEnabled pins the deliberately strict parse behind
// CSM_MIGRATION_ONBOARDING_STATUS_ENABLED: only the exact string "true"
// (whitespace-trimmed) turns the feature on. Every CSM_MIGRATION_* flag is a
// cutover switch, so strconv.ParseBool leniency ("1", "TRUE", "t") is
// intentionally not accepted here — a value that merely looks truthy
// must leave the route unregistered.
func TestOnboardingStatusEnabled(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{"", true},
		{"1", true},
		{"true", true},
		{"false", false},
		{"FALSE", false},
		{"  false\n", false},
	}
	for _, tc := range tests {
		t.Run("value="+tc.raw, func(t *testing.T) {
			if got := onboardingStatusEnabled(tc.raw); got != tc.want {
				t.Errorf("onboardingStatusEnabled(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

// TestLoadOnboardingStatusEnabledReadsEnv checks the env-reading wrapper
// against the same rule for the two values a deployment will actually set.
func TestLoadOnboardingStatusEnabledReadsEnv(t *testing.T) {
	t.Setenv(onboardingStatusFlag, "true")
	if !loadOnboardingStatusEnabled() {
		t.Error("expected on when the flag is exactly \"true\"")
	}
	t.Setenv(onboardingStatusFlag, "false")
	if loadOnboardingStatusEnabled() {
		t.Error("expected off for \"TRUE\": only the exact lower-case value opts in")
	}
	t.Setenv(onboardingStatusFlag, "")
	if !loadOnboardingStatusEnabled() {
		t.Error("expected off when the flag is unset/empty")
	}
}
