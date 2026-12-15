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

package server

import (
	"os"
	"regexp"
	"testing"
)

// GET /sme-git-issues/status answers csm-notification-service's stop check
// with what GitHub's webhook said about an issue: a service credential only
// (a user token, internal or not, gets 403 from serviceOnly).
func TestSMEGitIssueStatusRouteIsServiceOnly(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatalf("read routes.go: %v", err)
	}
	if !regexp.MustCompile(`HandleFunc\("GET /sme-git-issues/status",\s*serviceOnly\(accessSvc,`).Match(src) {
		t.Error(`GET /sme-git-issues/status must be registered wrapped in serviceOnly`)
	}
	// The recorder sits in front of everything on the delivery handler.
	if !regexp.MustCompile(`NewGithubDeliveryHandler\(\s*service\.WithSMEGitIssueStateRecorder\(`).Match(src) {
		t.Error("the GitHub delivery handler must be wrapped in the state recorder")
	}
}
