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

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestPLGConfigDefaults(t *testing.T) {
	s, err := validatePLGConfig(envMap(nil), true, true)
	if err != nil {
		t.Fatal(err)
	}
	if s.SyncBatchSize != 100 || s.SyncMaxPages != 100 || s.WindowHours != 12 || s.Eligible != 10 || s.Moderate != 5 || s.ClassifyMaxPerRun != 200 || s.MaxPages != 100 || s.GraceHours != 24 {
		t.Errorf("defaults = %+v", s)
	}
	if len(s.Products) != 5 || s.Products[0] != "WSO2_CLOUD" {
		t.Errorf("products = %v", s.Products)
	}
}

func TestPLGConfigAcceptsValidOverrides(t *testing.T) {
	s, err := validatePLGConfig(envMap(map[string]string{
		"PLG_REGISTRATION_VALIDATION_PRODUCTS":         " iam , wso2_cloud ",
		"PLG_REGISTRATION_VALIDATION_ELIGIBLE_ACTIONS": "5",
		"PLG_REGISTRATION_VALIDATION_MODERATE_ACTIONS": "5",
		"PLG_MOESIF_SYNC_MAX_PAGES":                    "7",
	}), true, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(s.Products, ",") != "IAM,WSO2_CLOUD" || s.SyncMaxPages != 7 || s.Moderate != 5 {
		t.Errorf("settings = %+v", s)
	}
}

func TestPLGConfigGraceMayBeZero(t *testing.T) {
	s, err := validatePLGConfig(envMap(map[string]string{"PLG_REGISTRATION_VALIDATION_GRACE_HOURS": "0", "PLG_REGISTRATION_VALIDATION_MAX_PAGES": "3"}), false, true)
	if err != nil || s.GraceHours != 0 || s.MaxPages != 3 {
		t.Errorf("settings = %+v, err = %v", s, err)
	}
}

func TestPLGConfigRefusals(t *testing.T) {
	for _, tc := range []struct {
		name         string
		env          map[string]string
		sync, valid  bool
		wantContains string
	}{
		{"window zero", map[string]string{"PLG_REGISTRATION_VALIDATION_WINDOW_HOURS": "0"}, false, true, "WINDOW_HOURS"},
		{"window junk", map[string]string{"PLG_REGISTRATION_VALIDATION_WINDOW_HOURS": "abc"}, false, true, "WINDOW_HOURS"},
		{"products empty after trim", map[string]string{"PLG_REGISTRATION_VALIDATION_PRODUCTS": " , "}, false, true, "no product"},
		{"products unknown", map[string]string{"PLG_REGISTRATION_VALIDATION_PRODUCTS": "NOPE"}, false, true, "NOPE"},
		{"eligible zero", map[string]string{"PLG_REGISTRATION_VALIDATION_ELIGIBLE_ACTIONS": "0"}, false, true, "ELIGIBLE_ACTIONS"},
		{"moderate zero", map[string]string{"PLG_REGISTRATION_VALIDATION_MODERATE_ACTIONS": "0"}, false, true, "MODERATE_ACTIONS"},
		{"moderate above eligible", map[string]string{"PLG_REGISTRATION_VALIDATION_MODERATE_ACTIONS": "20"}, false, true, "must not exceed"},
		{"eligible below default moderate", map[string]string{"PLG_REGISTRATION_VALIDATION_ELIGIBLE_ACTIONS": "3"}, false, true, "must not exceed"},
		{"classify cap zero", map[string]string{"PLG_REGISTRATION_VALIDATION_CLASSIFY_MAX_PER_RUN": "0"}, false, true, "CLASSIFY_MAX_PER_RUN"},
		{"max pages zero", map[string]string{"PLG_REGISTRATION_VALIDATION_MAX_PAGES": "0"}, false, true, "VALIDATION_MAX_PAGES"},
		{"max pages junk", map[string]string{"PLG_REGISTRATION_VALIDATION_MAX_PAGES": "x"}, false, true, "VALIDATION_MAX_PAGES"},
		{"grace negative", map[string]string{"PLG_REGISTRATION_VALIDATION_GRACE_HOURS": "-1"}, false, true, "GRACE_HOURS"},
		{"grace junk", map[string]string{"PLG_REGISTRATION_VALIDATION_GRACE_HOURS": "1h"}, false, true, "GRACE_HOURS"},
		{"sync pages zero", map[string]string{"PLG_MOESIF_SYNC_MAX_PAGES": "0"}, true, false, "MAX_PAGES"},
		{"sync batch zero", map[string]string{"PLG_MOESIF_SYNC_BATCH_SIZE": "0"}, true, false, "BATCH_SIZE"},
	} {
		_, err := validatePLGConfig(envMap(tc.env), tc.sync, tc.valid)
		if err == nil || !strings.Contains(err.Error(), tc.wantContains) {
			t.Errorf("%s: err = %v, want one naming %q", tc.name, err, tc.wantContains)
		}
	}
}

func TestPLGConfigIgnoresTasksThatAreOff(t *testing.T) {
	env := envMap(map[string]string{"PLG_REGISTRATION_VALIDATION_WINDOW_HOURS": "0", "PLG_MOESIF_SYNC_MAX_PAGES": "0"})
	if _, err := validatePLGConfig(env, false, false); err != nil {
		t.Errorf("both off: %v", err)
	}
}
