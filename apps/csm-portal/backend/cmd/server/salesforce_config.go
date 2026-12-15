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

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// loadSalesforceBaseURL validates the optional SALESFORCE_WEB_BASE_URL value.
// Empty (after trimming) means the feature is off and returns "". Anything else
// must be an absolute https URL with a host, no userinfo, query or fragment; a
// trailing slash is dropped. A malformed value is an error so startup fails.
// The errors never quote the configured value or the parser's error, which
// echoes the raw URL: it can carry a password in its userinfo and main logs it.
func loadSalesforceBaseURL(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	// A bare trailing "?" or "#" parses with an empty query or fragment, but the
	// record path is later appended after it and becomes part of that query or
	// fragment, so every link would open the wrong page.
	if strings.ContainsAny(v, "?#") {
		return "", errors.New("SALESFORCE_WEB_BASE_URL: must not include a query string or fragment")
	}
	parsed, err := url.Parse(v)
	if err != nil {
		return "", errors.New("SALESFORCE_WEB_BASE_URL: not a valid URL")
	}
	// The shared validator's scheme error quotes the configured scheme, so
	// the scheme is checked here with a fixed message instead.
	if parsed.Scheme != "https" {
		return "", errors.New("SALESFORCE_WEB_BASE_URL: must use the https scheme")
	}
	v = strings.TrimRight(v, "/")
	if err := validateHTTPSBaseURL(v); err != nil {
		return "", fmt.Errorf("SALESFORCE_WEB_BASE_URL: %w", err)
	}
	return v, nil
}
