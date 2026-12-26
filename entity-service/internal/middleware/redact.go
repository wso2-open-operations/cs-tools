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

package middleware

import (
	"net/http"
	"regexp"
)

// contactEmailPathRe matches the routes that key a membership by the
// contact's address: /projects/{id}/contacts/{email} and
// /projects/{id}/contacts/{email}/resend-invitation. The address is the
// decoded path segment, so it contains an "@" (and, for an unusual address,
// perhaps a "/"), which is why the segment is matched loosely.
var contactEmailPathRe = regexp.MustCompile(`^(/projects/[^/]+/contacts/)(.+?)(/resend-invitation)?$`)

// RedactPath returns the request path as it may appear in a log line. The
// deprecated email-keyed membership routes carry a contact's address in the
// path; it is replaced with {email} so access logs never hold it. The routes
// keyed by membership row id (/projects/{id}/memberships/{projectContactId})
// carry only a UUID and are logged as they are.
//
// GET /projects/{id}/contacts/{contactId} takes a user id, not an address,
// and POST .../contacts/search and .../contacts/validate are static, so none
// of those is redacted.
func RedactPath(method, path string) string {
	if method == http.MethodGet {
		return path
	}
	m := contactEmailPathRe.FindStringSubmatch(path)
	if m == nil {
		return path
	}
	if m[3] == "" && method == http.MethodPost && (m[2] == "search" || m[2] == "validate") {
		return path
	}
	return m[1] + "{email}" + m[3]
}
