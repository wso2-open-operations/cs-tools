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
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// GitHub asset URL kinds (see the github-asset contract).
const (
	GitHubAssetUserAttachment    = "user-attachment"
	GitHubAssetRepoAsset         = "repo-asset"
	GitHubAssetPrivateUserImage  = "private-user-image"
	GitHubAssetUserImage         = "user-image"
	maxGitHubAssetURLLength      = 2048
	githubAssetUUID              = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`
	githubAssetUserImageFileExpr = `/[0-9]+/[0-9]+-(` + githubAssetUUID + `)\.[A-Za-z0-9]+`
)

var (
	reUserAttachment = regexp.MustCompile(`^/user-attachments/assets/(` + githubAssetUUID + `)$`)
	reRepoAsset      = regexp.MustCompile(`^/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/assets/[0-9]+/(` + githubAssetUUID + `)$`)
	reUserImage      = regexp.MustCompile(`^` + githubAssetUserImageFileExpr + `$`)
)

// GitHubAssetRef is a parsed, allowlisted GitHub asset URL.
type GitHubAssetRef struct {
	Kind        string
	Owner, Repo string // repo-asset only
	UUID        string
}

var errGitHubAssetURL = errors.New("not a supported GitHub asset URL")

// ParseGitHubAssetURL accepts only the asset URL forms of the contract: https,
// no userinfo, no port, at most 2048 characters, exact hosts and paths. Query and
// fragment are ignored for matching. It never echoes the input in an error.
func ParseGitHubAssetURL(raw string) (GitHubAssetRef, error) {
	if raw == "" || len(raw) > maxGitHubAssetURLLength {
		return GitHubAssetRef{}, errGitHubAssetURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return GitHubAssetRef{}, errGitHubAssetURL
	}
	if u.Port() != "" || strings.Contains(u.Host, ":") || u.Host != u.Hostname() {
		return GitHubAssetRef{}, errGitHubAssetURL
	}
	// Match on the escaped path so an encoded slash or dot cannot slip through.
	path := u.EscapedPath()
	switch u.Host {
	case "github.com":
		if m := reUserAttachment.FindStringSubmatch(path); m != nil {
			return GitHubAssetRef{Kind: GitHubAssetUserAttachment, UUID: strings.ToLower(m[1])}, nil
		}
		if m := reRepoAsset.FindStringSubmatch(path); m != nil {
			if m[1] == "user-attachments" {
				return GitHubAssetRef{}, errGitHubAssetURL
			}
			return GitHubAssetRef{Kind: GitHubAssetRepoAsset, Owner: m[1], Repo: m[2], UUID: strings.ToLower(m[3])}, nil
		}
	case "private-user-images.githubusercontent.com":
		if m := reUserImage.FindStringSubmatch(path); m != nil {
			return GitHubAssetRef{Kind: GitHubAssetPrivateUserImage, UUID: strings.ToLower(m[1])}, nil
		}
	case "user-images.githubusercontent.com":
		if m := reUserImage.FindStringSubmatch(path); m != nil {
			return GitHubAssetRef{Kind: GitHubAssetUserImage, UUID: strings.ToLower(m[1])}, nil
		}
	}
	return GitHubAssetRef{}, errGitHubAssetURL
}
