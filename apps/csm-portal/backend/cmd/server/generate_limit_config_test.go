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

import "testing"

func TestLoadGenerateRateLimits(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	got, err := loadGenerateRateLimits(env(nil))
	if err != nil || got != (generateRateLimits{PerMinute: 10, PerDay: 100}) {
		t.Errorf("unset: %+v, %v; want the defaults 10 / 100", got, err)
	}
	got, err = loadGenerateRateLimits(env(map[string]string{
		"DASHBOARD_GENERATE_LIMIT_PER_MINUTE": " 5 ", "DASHBOARD_GENERATE_LIMIT_PER_DAY": "40",
	}))
	if err != nil || got != (generateRateLimits{PerMinute: 5, PerDay: 40}) {
		t.Errorf("set: %+v, %v; want 5 / 40", got, err)
	}
	for name, m := range map[string]map[string]string{
		"zero":         {"DASHBOARD_GENERATE_LIMIT_PER_MINUTE": "0"},
		"negative":     {"DASHBOARD_GENERATE_LIMIT_PER_DAY": "-1"},
		"not a number": {"DASHBOARD_GENERATE_LIMIT_PER_MINUTE": "ten"},
		"day < minute": {"DASHBOARD_GENERATE_LIMIT_PER_MINUTE": "20", "DASHBOARD_GENERATE_LIMIT_PER_DAY": "10"},
	} {
		if _, err := loadGenerateRateLimits(env(m)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestLoadWso2CloudDirectoryLimits(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	got, err := loadWso2CloudDirectoryLimits(env(nil), 2)
	if err != nil || got != (generateRateLimits{PerMinute: 30, PerDay: 2000}) {
		t.Errorf("unset: %+v, %v; want the defaults 30 / 2000", got, err)
	}
	got, err = loadWso2CloudDirectoryLimits(env(map[string]string{
		"WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE": " 12 ", "WSO2_CLOUD_DIRECTORY_LIMIT_PER_DAY": "500",
	}), 2)
	if err != nil || got != (generateRateLimits{PerMinute: 12, PerDay: 500}) {
		t.Errorf("set: %+v, %v; want 12 / 500", got, err)
	}
	for name, m := range map[string]map[string]string{
		"zero":         {"WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE": "0"},
		"negative":     {"WSO2_CLOUD_DIRECTORY_LIMIT_PER_DAY": "-1"},
		"not a number": {"WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE": "thirty"},
		"day < minute": {"WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE": "50", "WSO2_CLOUD_DIRECTORY_LIMIT_PER_DAY": "40"},
		// A lookup with no region asks both.
		"below the region count": {"WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE": "1"},
	} {
		if _, err := loadWso2CloudDirectoryLimits(env(m), 2); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestLoadWso2CloudBillingReadLimits(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got, err := loadWso2CloudBillingReadLimits(env(nil)); err != nil || got != (generateRateLimits{PerMinute: 60, PerDay: 2000}) {
		t.Errorf("unset: %+v, %v; want the defaults 60 / 2000", got, err)
	}
	got, err := loadWso2CloudBillingReadLimits(env(map[string]string{
		"WSO2_CLOUD_BILLING_READ_LIMIT_PER_MINUTE": "12", "WSO2_CLOUD_BILLING_READ_LIMIT_PER_DAY": "500",
	}))
	if err != nil || got != (generateRateLimits{PerMinute: 12, PerDay: 500}) {
		t.Errorf("set: %+v, %v; want 12 / 500", got, err)
	}
	if _, err := loadWso2CloudBillingReadLimits(env(map[string]string{"WSO2_CLOUD_BILLING_READ_LIMIT_PER_DAY": "10"})); err == nil {
		t.Error("a day below the minute: no error")
	}
}
