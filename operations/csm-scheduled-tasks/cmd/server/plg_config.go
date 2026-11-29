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
	"strconv"
	"strings"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/plgvalidation"
)

const defaultPLGValidationProducts = "WSO2_CLOUD,AGENT_PLATFORM,IAM,API_PLATFORM,INTEGRATION_PLATFORM"

// plgSettings are the PLG tasks' numeric and list settings, checked at startup.
type plgSettings struct {
	SyncBatchSize, SyncMaxPages int // only read when the sync task is on

	// Only read when the validation task is on.
	Products           []string
	WindowHours        int
	Eligible, Moderate int
	ClassifyMaxPerRun  int
	MaxPages           int // Moesif pages per query
	GraceHours         int // how long a closed window stays in the queue
}

// positiveEnv reads an integer setting that must be at least 1 when set; unset
// or blank is def. A value that is not a whole number is refused too: falling
// back silently hides the typo.
func positiveEnv(getenv func(string) string, key string, def int) (int, error) {
	v := strings.TrimSpace(getenv(key))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a whole number of at least 1", key)
	}
	return n, nil
}

// nonNegativeEnv is positiveEnv for a setting where 0 is meaningful.
func nonNegativeEnv(getenv func(string) string, key string, def int) (int, error) {
	v := strings.TrimSpace(getenv(key))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a whole number of at least 0", key)
	}
	return n, nil
}

// validatePLGConfig reads and checks the PLG settings of the tasks that are on,
// so a mistake stops the start instead of silently validating nothing or
// reading everything as inactive.
func validatePLGConfig(getenv func(string) string, syncEnabled, validationEnabled bool) (plgSettings, error) {
	var s plgSettings
	var err error
	if syncEnabled {
		if s.SyncBatchSize, err = positiveEnv(getenv, "PLG_MOESIF_SYNC_BATCH_SIZE", 100); err != nil {
			return s, err
		}
		if s.SyncMaxPages, err = positiveEnv(getenv, "PLG_MOESIF_SYNC_MAX_PAGES", 100); err != nil {
			return s, err
		}
	}
	if !validationEnabled {
		return s, nil
	}
	if s.WindowHours, err = positiveEnv(getenv, "PLG_REGISTRATION_VALIDATION_WINDOW_HOURS", 12); err != nil {
		return s, err
	}
	if s.Eligible, err = positiveEnv(getenv, "PLG_REGISTRATION_VALIDATION_ELIGIBLE_ACTIONS", 10); err != nil {
		return s, err
	}
	if s.Moderate, err = positiveEnv(getenv, "PLG_REGISTRATION_VALIDATION_MODERATE_ACTIONS", 5); err != nil {
		return s, err
	}
	if s.Moderate > s.Eligible {
		return s, fmt.Errorf("PLG_REGISTRATION_VALIDATION_MODERATE_ACTIONS (%d) must not exceed PLG_REGISTRATION_VALIDATION_ELIGIBLE_ACTIONS (%d)", s.Moderate, s.Eligible)
	}
	if s.ClassifyMaxPerRun, err = positiveEnv(getenv, "PLG_REGISTRATION_VALIDATION_CLASSIFY_MAX_PER_RUN", plgvalidation.DefaultClassifyMaxPerRun); err != nil {
		return s, err
	}
	if s.MaxPages, err = positiveEnv(getenv, "PLG_REGISTRATION_VALIDATION_MAX_PAGES", 100); err != nil {
		return s, err
	}
	if s.GraceHours, err = nonNegativeEnv(getenv, "PLG_REGISTRATION_VALIDATION_GRACE_HOURS", 24); err != nil {
		return s, err
	}
	raw := getenv("PLG_REGISTRATION_VALIDATION_PRODUCTS")
	if strings.TrimSpace(raw) == "" {
		raw = defaultPLGValidationProducts
	}
	s.Products = splitComma(raw)
	if len(s.Products) == 0 {
		return s, errors.New("PLG_REGISTRATION_VALIDATION_PRODUCTS names no product")
	}
	for i, p := range s.Products {
		s.Products[i] = strings.ToUpper(p)
		if !plgvalidation.KnownProduct(s.Products[i]) {
			return s, fmt.Errorf("PLG_REGISTRATION_VALIDATION_PRODUCTS names a product that cannot be validated: %s", p)
		}
	}
	return s, nil
}
