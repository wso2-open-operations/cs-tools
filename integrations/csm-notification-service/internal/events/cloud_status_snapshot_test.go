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
	"encoding/json"
	"strings"
	"testing"
)

func TestValidate_CloudStatusSnapshot(t *testing.T) {
	good := `{"cloud":"choreo","generatedAt":"2026-12-23T10:00:00.000Z","heartbeat":true,"monitors":{"cp":[]},"incidents":{},"availabilities":{"cp":[]}}`
	if err := Validate("choreo", TypeCloudStatusSnapshot, json.RawMessage(good)); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
	for name, tc := range map[string]struct{ entity, payload, want string }{
		"entity mismatch": {"asgardeo", good, "does not match entityId"},
		"bad slug":        {"Choreo!", strings.Replace(good, `"choreo"`, `"Choreo!"`, 1), "malformed cloud slug"},
		"bad time":        {"choreo", strings.Replace(good, "2026-12-23T10:00:00.000Z", "yesterday", 1), "not ISO-8601"},
		"no monitors":     {"choreo", strings.Replace(good, `"monitors":{"cp":[]},`, "", 1), "no monitors document"},
		"null incidents":  {"choreo", strings.Replace(good, `"incidents":{}`, `"incidents":null`, 1), "no incidents document"},
		"unknown field":   {"choreo", strings.Replace(good, `"heartbeat":true`, `"heartbeat":true,"extra":1`, 1), ""},
	} {
		err := Validate(tc.entity, TypeCloudStatusSnapshot, json.RawMessage(tc.payload))
		if err == nil || (tc.want != "" && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}
