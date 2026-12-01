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

import { afterEach, describe, expect, it } from "vitest";
import { isGitInternalsEnabled, setGitInternalsFromBackend } from "@config/gitInternalsConfig";
import { featureState, resetFeatureStatesForTests } from "@config/featureFlags";

const PRODUCT_DISCUSSIONS_DASHBOARD_ID = "dashboard.product-discussions";

function setConfigKey(value: boolean | string | undefined): void {
  window.config = { ...window.config, CSM_GIT_INTERNALS_ENABLED: value } as typeof window.config;
}

afterEach(() => {
  setGitInternalsFromBackend(undefined);
  setConfigKey(undefined);
  resetFeatureStatesForTests();
});

describe("isGitInternalsEnabled", () => {
  it("follows the backend's value over the config key, in both directions", () => {
    setConfigKey(false);
    setGitInternalsFromBackend(true);
    expect(isGitInternalsEnabled()).toBe(true);

    setConfigKey(true);
    setGitInternalsFromBackend(false);
    expect(isGitInternalsEnabled()).toBe(false);
  });

  it("falls back to the config key when the backend sends no boolean", () => {
    setConfigKey("true");
    setGitInternalsFromBackend(undefined);
    expect(isGitInternalsEnabled()).toBe(true);

    setGitInternalsFromBackend("true");
    setConfigKey(undefined);
    expect(isGitInternalsEnabled()).toBe(false);
  });

  it("re-resolves the dashboard page's state when the backend's value arrives", () => {
    expect(featureState(PRODUCT_DISCUSSIONS_DASHBOARD_ID)).toBe("hidden");
    setGitInternalsFromBackend(true);
    expect(featureState(PRODUCT_DISCUSSIONS_DASHBOARD_ID)).not.toBe("hidden");
  });
});
