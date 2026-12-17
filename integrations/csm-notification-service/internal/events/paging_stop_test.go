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

package events

import (
	"strings"
	"testing"
)

func TestValidate_PagingStopRequested(t *testing.T) {
	good := `{"targetType":"git_issue","targetId":"example-org/repo#42","reason":"opened by mistake",` +
		`"requestedBy":"Jane Lead","requestedAt":"2026-12-08T10:00:00Z"}`
	if err := Validate("example-org/repo#42", TypePagingStopRequested, []byte(good)); err != nil {
		t.Fatalf("valid payload refused: %v", err)
	}
	if !TypePagingStopRequested.IsKnown() {
		t.Fatal("type not in KnownTypes")
	}
	for _, typ := range []string{"case", "incident", "mail_alert"} {
		raw := strings.Replace(good, `"git_issue"`, `"`+typ+`"`, 1)
		if err := Validate("example-org/repo#42", TypePagingStopRequested, []byte(raw)); err != nil {
			t.Fatalf("%s refused: %v", typ, err)
		}
	}
	for name, tc := range map[string]struct{ entity, raw string }{
		"unknown field":  {"example-org/repo#42", strings.Replace(good, `"reason"`, `"surprise":1,"reason"`, 1)},
		"unknown target": {"example-org/repo#42", strings.Replace(good, `"git_issue"`, `"sms"`, 1)},
		"other entity":   {"example-org/repo#43", good},
		"no entity":      {"", good},
		"no target id":   {"", strings.Replace(good, `"example-org/repo#42"`, `""`, 1)},
		"no reason":      {"example-org/repo#42", strings.Replace(good, `"opened by mistake"`, `""`, 1)},
		"bad time":       {"example-org/repo#42", strings.Replace(good, "2026-12-08T10:00:00Z", "now", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			if err := Validate(tc.entity, TypePagingStopRequested, []byte(tc.raw)); err == nil {
				t.Fatal("accepted; want an error")
			}
		})
	}
}
