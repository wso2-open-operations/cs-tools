// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

package model

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

// TestAlert_JSONKeysMatchAlertsCore guards the contract: these are the keys an alert travels with, raw_payload in place of description.
func TestAlert_JSONKeysMatchAlertsCore(t *testing.T) {
	raw, err := json.Marshal(Alert{RawPayload: `{"a":1}`})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := "category,environment,metric_name,raw_payload,service,severity,source,unique_identifier"
	if got := strings.Join(keys, ","); got != want {
		t.Errorf("keys = %s, want %s", got, want)
	}
	if m["raw_payload"] != `{"a":1}` {
		t.Errorf("raw_payload = %v, want the body as a string", m["raw_payload"])
	}
}
