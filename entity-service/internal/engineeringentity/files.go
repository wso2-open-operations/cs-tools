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

package engineeringentity

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

// FileContent returns a file's contents from the repository's default branch.
// As in the GitHub client, a missing file is (nil, nil) and any other non-2xx
// is a *github.Error. The service serves one file per request and has no
// directory listing: asking for a directory fails with a *github.Error. The
// path is sent as a single percent-encoded segment, which is how the service
// declares it.
func (c *Client) FileContent(ctx context.Context, owner, repository, path string) ([]byte, error) {
	if owner == "" || repository == "" || path == "" {
		return nil, errors.New("engineeringentity: incomplete file reference")
	}
	var out struct {
		Content string `json:"content"`
	}
	err := c.call(ctx, http.MethodGet, repoPath(owner, repository)+"/contents/"+url.PathEscape(strings.TrimLeft(path, "/")), nil, &out)
	if err != nil {
		var apiErr *github.Error
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	// GitHub wraps its base64 every 60 characters.
	decoded, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(out.Content), ""))
	if err != nil {
		return nil, errors.New("engineeringentity: file content is not valid base64")
	}
	if len(decoded) > maxFileBytes {
		return nil, fmt.Errorf("engineeringentity: file is larger than %d bytes", maxFileBytes)
	}
	return decoded, nil
}
