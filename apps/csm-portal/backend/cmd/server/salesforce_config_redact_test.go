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
	"strings"
	"testing"
)

// main logs the error from loadSalesforceBaseURL, so it must never quote the
// configured value (a malformed URL with userinfo would put the password in
// the startup log) or the parser's error, which echoes the raw URL.
func TestLoadSalesforceBaseURLErrorsDoNotQuoteTheValue(t *testing.T) {
	const secret = "not-a-real-password"
	for name, in := range map[string]string{
		"unparsable with userinfo": "https://user:" + secret + "@exa mple.test",
		"userinfo":                 "https://user:" + secret + "@example.test",
		"query with userinfo":      "https://user:" + secret + "@example.test?a=b",
		"scheme":                   "ftp://user:" + secret + "@example.test",
	} {
		_, err := loadSalesforceBaseURL(in)
		if err == nil {
			t.Errorf("%s: expected an error", name)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error quotes the configured value: %v", name, err)
		}
	}
	// The configured scheme is not echoed either.
	_, err := loadSalesforceBaseURL("not-a-real-scheme://example.test")
	if err == nil {
		t.Fatal("expected an error for a non-https scheme")
	}
	if strings.Contains(err.Error(), "not-a-real-scheme") {
		t.Errorf("error quotes the configured scheme: %v", err)
	}
}
