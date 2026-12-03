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
	"strings"
	"testing"
)

func TestParseGitHubAssetURL(t *testing.T) {
	const u = "0190a4b0-1111-4222-8333-444455556666"
	cases := []struct {
		name, raw, kind, owner, repo string
		ok                           bool
	}{
		{"user attachment", "https://github.com/user-attachments/assets/" + u, GitHubAssetUserAttachment, "", "", true},
		{"repo asset", "https://github.com/Acme/widget/assets/12345/" + u, GitHubAssetRepoAsset, "Acme", "widget", true},
		{"private user image signed", "https://private-user-images.githubusercontent.com/1/2-" + u + ".png?jwt=abc", GitHubAssetPrivateUserImage, "", "", true},
		{"user image", "https://user-images.githubusercontent.com/1/2-" + u + ".gif", GitHubAssetUserImage, "", "", true},
		{"user attachment with query", "https://github.com/user-attachments/assets/" + u + "?x=1#f", GitHubAssetUserAttachment, "", "", true},
		{"files url", "https://github.com/user-attachments/files/123/a.zip", "", "", "", false},
		{"repo files url", "https://github.com/o/r/files/123/a.zip", "", "", "", false},
		{"http", "http://github.com/user-attachments/assets/" + u, "", "", "", false},
		{"userinfo", "https://a:b@github.com/user-attachments/assets/" + u, "", "", "", false},
		{"port", "https://github.com:8443/user-attachments/assets/" + u, "", "", "", false},
		{"other host", "https://evil.example/user-attachments/assets/" + u, "", "", "", false},
		{"subdomain host", "https://x.github.com/user-attachments/assets/" + u, "", "", "", false},
		{"bad uuid", "https://github.com/user-attachments/assets/not-a-uuid", "", "", "", false},
		{"trailing path", "https://github.com/user-attachments/assets/" + u + "/x", "", "", "", false},
		{"empty", "", "", "", "", false},
		{"too long", "https://github.com/user-attachments/assets/" + u + "?" + strings.Repeat("a", 2100), "", "", "", false},
		{"user image bad ext", "https://user-images.githubusercontent.com/1/2-" + u, "", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ref, err := ParseGitHubAssetURL(c.raw)
			if (err == nil) != c.ok {
				t.Fatalf("err=%v want ok=%v", err, c.ok)
			}
			if !c.ok {
				return
			}
			if ref.Kind != c.kind || ref.Owner != c.owner || ref.Repo != c.repo || ref.UUID != u {
				t.Errorf("ref=%+v", ref)
			}
		})
	}
}
