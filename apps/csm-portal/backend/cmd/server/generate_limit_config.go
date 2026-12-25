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
	"fmt"
	"strconv"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// generateRateLimits are the per-user limits on POST /dashboards/generate
// (handler.GenerateRateLimiter).
type generateRateLimits struct {
	PerMinute int
	PerDay    int
}

// loadGenerateRateLimits reads DASHBOARD_GENERATE_LIMIT_PER_MINUTE and
// DASHBOARD_GENERATE_LIMIT_PER_DAY: whole numbers > 0, defaulting to
// handler.DefaultGenerateLimitPerMinute and DefaultGenerateLimitPerDay. There
// is no "off": each generate call is a paid model call. Pure, so tests pass
// their own getenv.
func loadGenerateRateLimits(getenv func(string) string) (generateRateLimits, error) {
	perMinute, err := positiveIntEnv(getenv, "DASHBOARD_GENERATE_LIMIT_PER_MINUTE", handler.DefaultGenerateLimitPerMinute)
	if err != nil {
		return generateRateLimits{}, err
	}
	perDay, err := positiveIntEnv(getenv, "DASHBOARD_GENERATE_LIMIT_PER_DAY", handler.DefaultGenerateLimitPerDay)
	if err != nil {
		return generateRateLimits{}, err
	}
	if perDay < perMinute {
		return generateRateLimits{}, fmt.Errorf("DASHBOARD_GENERATE_LIMIT_PER_DAY (%d) must not be below DASHBOARD_GENERATE_LIMIT_PER_MINUTE (%d)", perDay, perMinute)
	}
	return generateRateLimits{PerMinute: perMinute, PerDay: perDay}, nil
}

// loadWso2CloudDirectoryLimits reads WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE and
// WSO2_CLOUD_DIRECTORY_LIMIT_PER_DAY, each user's cap on WSO2 Cloud Directory API
// lookups: whole numbers > 0, defaulting to
// handler.DefaultWso2CloudDirectoryLimitPerMinute and ...PerDay. There is no
// "off": the Directory API's limit is shared by every caller. A lookup that names
// no region counts once for each of this deployment's regions, so a limit below
// their number would refuse every such lookup and is an error.
func loadWso2CloudDirectoryLimits(getenv func(string) string, regions int) (generateRateLimits, error) {
	limits, err := loadUserLimits(getenv, "WSO2_CLOUD_DIRECTORY_LIMIT",
		handler.DefaultWso2CloudDirectoryLimitPerMinute, handler.DefaultWso2CloudDirectoryLimitPerDay)
	if err != nil {
		return generateRateLimits{}, err
	}
	if limits.PerMinute < regions {
		return generateRateLimits{}, fmt.Errorf("WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE (%d) must not be below the number of WSO2 Cloud regions (%d)", limits.PerMinute, regions)
	}
	return limits, nil
}

// loadWso2CloudBillingReadLimits reads WSO2_CLOUD_BILLING_READ_LIMIT_PER_MINUTE
// and WSO2_CLOUD_BILLING_READ_LIMIT_PER_DAY, each user's cap on WSO2 Cloud
// billing reads, by the same rules. There is no "off" either: every read writes
// a row to WSO2 Cloud's audit log.
func loadWso2CloudBillingReadLimits(getenv func(string) string) (generateRateLimits, error) {
	return loadUserLimits(getenv, "WSO2_CLOUD_BILLING_READ_LIMIT",
		handler.DefaultWso2CloudBillingReadLimitPerMinute, handler.DefaultWso2CloudBillingReadLimitPerDay)
}

// loadUserLimits reads <prefix>_PER_MINUTE and <prefix>_PER_DAY, whole numbers
// > 0 with the day's not below the minute's.
func loadUserLimits(getenv func(string) string, prefix string, defPerMinute, defPerDay int) (generateRateLimits, error) {
	perMinute, err := positiveIntEnv(getenv, prefix+"_PER_MINUTE", defPerMinute)
	if err != nil {
		return generateRateLimits{}, err
	}
	perDay, err := positiveIntEnv(getenv, prefix+"_PER_DAY", defPerDay)
	if err != nil {
		return generateRateLimits{}, err
	}
	if perDay < perMinute {
		return generateRateLimits{}, fmt.Errorf("%s_PER_DAY (%d) must not be below %s_PER_MINUTE (%d)", prefix, perDay, prefix, perMinute)
	}
	return generateRateLimits{PerMinute: perMinute, PerDay: perDay}, nil
}

// positiveIntEnv reads key as a whole number > 0 (whitespace trimmed), or def
// when it is unset or blank.
func positiveIntEnv(getenv func(string) string, key string, def int) (int, error) {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s: must be a whole number > 0, got %q", key, raw)
	}
	return n, nil
}
