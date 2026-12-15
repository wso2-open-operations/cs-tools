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

package elasticsearch

import "testing"

// TestTransform_Environment: the payload's environment wins, then the
// ELASTICSEARCH_ALERT_CONFIG ENVIRONMENT override, then the "production"
// default.
func TestTransform_Environment(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		cfg     Config
		want    string
	}{
		{"from the payload", `{"rule_id":"r1","environment":"staging"}`, nil, "staging"},
		{"payload over config", `{"rule_id":"r1","environment":"staging"}`, Config{"ENVIRONMENT": "development"}, "staging"},
		{"config when the payload has none", `{"rule_id":"r1"}`, Config{"ENVIRONMENT": "development"}, "development"},
		{"default when neither has one", `{"rule_id":"r1"}`, nil, "production"},
		{"blank payload value falls through", `{"rule_id":"r1","environment":""}`, nil, "production"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, err := Transform([]byte(c.payload), c.cfg)
			if err != nil {
				t.Fatalf("Transform() error = %v", err)
			}
			if a.Environment != c.want {
				t.Errorf("Environment = %q, want %q", a.Environment, c.want)
			}
		})
	}
}
