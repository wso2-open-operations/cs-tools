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


import { describe, expect, it, vi } from "vitest";
import { projectAdvancedFields } from "@features/csm-projects/utils/projectAdvancedFields";

// Only the fields' own read/write logic is under test; the pickers they render need
// the backend, so they are stood in for.
vi.mock("@features/csm-projects/components/ProjectRegionMultiSelect", () => ({ default: () => null }));
vi.mock("@features/csm-cases/components/AsyncAssignedUserIdMultiSelect", () => ({ default: () => null }));

describe("projectAdvancedFields", () => {
  it("leaves out the always-visible filters", () => {
    const labels = projectAdvancedFields().map((f) => f.label);
    for (const l of ["Project state", "Product", "Product version", "Deployment type"]) expect(labels).not.toContain(l);
    expect(labels).toContain("Onboarding status");
  });
});
