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
	"path"
	"regexp"
	"strings"
)

// contactEmailPathRe matches the routes that key a membership by the
// contact's address: /projects/{id}/contacts/{email} and
// /projects/{id}/contacts/{email}/resend-invitation. The address is the
// decoded path segment, so it contains an "@" (and, for an unusual address,
// perhaps a "/" or even a CR/LF that an encoded %0A/%0D decodes to), which is
// why the segment is matched loosely: (?s) lets "." match a newline, (?i)
// keeps a differently-cased route spelling (a 404 is still logged) from
// slipping past, and the prefix is not anchored so an unexpected mount prefix
// cannot either.
var contactEmailPathRe = regexp.MustCompile(`(?is)^(.*?/projects/[^/]+/contacts/)(.+?)(/resend-invitation)?$`)

// RedactPath returns the request path as it may appear in a log line. The
// deprecated email-keyed membership routes carry a contact's address in the
// path; it is replaced with {email} so access logs never hold it. The routes
// keyed by membership row id (/projects/{id}/memberships/{projectContactID})
// carry only a UUID and are logged as they are.
//
// GET /projects/{id}/contacts/{contactId} takes a user id, not an address,
// and POST .../contacts/search and .../contacts/validate are static, so none
// of those is redacted. Every other non-GET path of the form
// /projects/{id}/contacts/{segment}[/resend-invitation] is, whatever the
// segment holds.
//
// The path is matched both as given and cleaned (path.Clean: duplicate and
// trailing slashes and dot segments folded), so "//" or "/./" tricks cannot
// dodge the match. A path nothing was redacted from is returned exactly as
// given; one that was is returned in its redacted, cleaned form. The retry on
// the original has its duplicate slashes and "." segments folded first, but its
// ".." segments kept.
func RedactPath(method, p string) string {
	if method == http.MethodGet {
		return p
	}
	if out, ok := redactContactPath(method, path.Clean(p)); ok {
		return out
	}
	// The original too, but only when it holds a dot segment: cleaning can then
	// fold an address away together with a "/.." that is part of the raw
	// segment. Without one, the cleaned match is the whole story.
	if strings.Contains(p, "..") {
		if out, ok := redactContactPath(method, foldDotsKeepingParents(p)); ok {
			return out
		}
	}
	return p
}

// foldDotsKeepingParents drops empty and "." segments (duplicate slashes, "/./")
// from p but leaves ".." segments in place, so a path such as
// "/projects/1/./contacts/a@b.c/../search" still shows the address segment.
func foldDotsKeepingParents(p string) string {
	segs := strings.Split(p, "/")
	kept := segs[:0]
	for _, s := range segs {
		if s == "" || s == "." {
			continue
		}
		kept = append(kept, s)
	}
	return "/" + strings.Join(kept, "/")
}

// redactContactPath redacts p when it is an address-keyed membership route.
func redactContactPath(method, p string) (string, bool) {
	m := contactEmailPathRe.FindStringSubmatch(p)
	if m == nil {
		return "", false
	}
	if m[3] == "" && method == http.MethodPost && (strings.EqualFold(m[2], "search") || strings.EqualFold(m[2], "validate")) {
		return "", false
	}
	return m[1] + "{email}" + m[3], true
}
