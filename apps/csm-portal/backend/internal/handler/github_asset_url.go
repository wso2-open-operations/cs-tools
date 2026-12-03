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

package handler

import (
	"net/url"
	"regexp"
)

// maxGitHubAssetURLLen is the longest asset URL accepted.
const maxGitHubAssetURLLen = 2048

const assetUUIDPattern = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

var (
	userAttachmentPathRe = regexp.MustCompile(`^/user-attachments/assets/` + assetUUIDPattern + `$`)
	// The repository name needs a letter or digit, so "." and ".." (which
	// url.Parse does not collapse) are refused.
	repoAssetPathRe = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]*[A-Za-z0-9][A-Za-z0-9._-]*/assets/[0-9]+/` + assetUUIDPattern + `$`)
	userImagePathRe = regexp.MustCompile(`^/[0-9]+/[0-9]+-` + assetUUIDPattern + `\.[A-Za-z0-9]+$`)
)

// validGitHubAssetURL reports whether raw is a GitHub asset URL this proxy may
// fetch (the allowlist in the github-asset contract): https only, no userinfo,
// no port, at most 2048 characters, an exact host with an exact path pattern.
// /files/ URLs and everything else are rejected. A query string or fragment is
// accepted only on the signed private-user-images host. The repo-asset
// owner/repo is checked by the entity service, which knows the discussion.
func validGitHubAssetURL(raw string) bool {
	if raw == "" || len(raw) > maxGitHubAssetURLLen {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Port() != "" {
		return false
	}
	if u.RawPath != "" { // an encoded path that differs from its decoded form
		return false
	}
	switch u.Host {
	case "github.com":
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return false
		}
		return userAttachmentPathRe.MatchString(u.Path) || repoAssetPathRe.MatchString(u.Path)
	case "user-images.githubusercontent.com":
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return false
		}
		return userImagePathRe.MatchString(u.Path)
	case "private-user-images.githubusercontent.com":
		return userImagePathRe.MatchString(u.Path)
	}
	return false
}
