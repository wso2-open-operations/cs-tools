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

package engineeringentity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"":                              0,
		"7":                             7 * time.Second,
		" 30 ":                          30 * time.Second,
		"1":                             time.Second,
		"3600":                          time.Hour,
		"3601":                          time.Hour,
		"99999999999":                   time.Hour,
		"99999999999999999999999999":    time.Hour, // does not fit an integer
		"0":                             0,
		"-5":                            0,
		"-99999999999999999999999":      0,
		"soon":                          0,
		"1.5":                           0,
		"Wed, 21 Oct 2026 07:28:00 GMT": 0,
	} {
		if got := parseRetryAfter(in); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestClient_GetIssueContent_HugeRetryAfterIsClamped(t *testing.T) {
	c, _ := capture(t, 429, map[string]string{"Retry-After": "99999999999999999999"}, `{}`)
	_, err := c.GetIssueContent(context.Background(), "o", "o", "r", 1, 100)
	var ee *Error
	if !errors.As(err, &ee) || ee.RetryAfter != time.Hour {
		t.Fatalf("err = %#v, want RetryAfter 1h", err)
	}
}

func TestClient_GetIssueContent_ResponseOverTheReadLimit(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"body":"` + strings.Repeat("x", maxBodyBytes) + `"}`))
	}))
	defer api.Close()
	c := New(api.URL, ClientCredentialsConfig{})
	_, err := c.GetIssueContent(context.Background(), "o", "o", "r", 1, 100)
	var ee *Error
	if !errors.As(err, &ee) || !ee.ResponseTooLarge || ee.StatusCode != http.StatusBadGateway {
		t.Fatalf("err = %#v, want ResponseTooLarge", err)
	}
	if strings.Contains(ee.Error(), "xxxx") {
		t.Error("the error carries the body")
	}
}
