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
import { EMPTY_PROJECT_FILTERS, type ProjectFilters } from "@features/csm-projects/utils/projectFilters";

// Only the fields' own read/write logic is under test; the pickers they render need
// the backend, so they are stood in for.
vi.mock("@features/csm-projects/components/ProjectProductMultiSelect", () => ({ default: () => null }));
vi.mock("@features/csm-projects/components/ProjectProductVersionMultiSelect", () => ({ default: () => null }));
vi.mock("@features/csm-projects/components/ProjectRegionMultiSelect", () => ({ default: () => null }));
vi.mock("@features/csm-cases/components/AsyncAssignedUserIdMultiSelect", () => ({ default: () => null }));

const field = (key: string) => {
  const f = projectAdvancedFields().find((x) => x.key === key);
  if (!f) throw new Error(`no field ${key}`);
  return f;
};

describe("projectAdvancedFields", () => {
  it("offers project state, product, product version and deployment type", () => {
    const labels = projectAdvancedFields().map((f) => f.label);
    for (const l of ["Project state", "Product", "Product version", "Deployment type"]) expect(labels).toContain(l);
    // Product comes before its version, which depends on it.
    expect(labels.indexOf("Product")).toBeLessThan(labels.indexOf("Product version"));
  });

  it("reads and writes each of the three through the filter state", () => {
    const base = EMPTY_PROJECT_FILTERS;
    expect(field("productIds").write(base, "in", ["p1"]).productIds).toEqual(["p1"]);
    expect(field("productVersionIds").write(base, "in", ["v1"]).productVersionIds).toEqual(["v1"]);
    expect(field("deploymentTypes").write(base, "in", ["qa"]).deploymentTypes).toEqual(["qa"]);
    const f: ProjectFilters = { ...base, deploymentTypes: ["uat"] };
    expect(field("deploymentTypes").read(f)).toEqual([{ op: "in", values: ["uat"] }]);
  });

  it("keeps the versions when a product is added", () => {
    const f: ProjectFilters = { ...EMPTY_PROJECT_FILTERS, productIds: ["p1"], productVersionIds: ["v1"] };
    const next = field("productIds").write(f, "in", ["p1", "p2"]);
    expect(next.productIds).toEqual(["p1", "p2"]);
    expect(next.productVersionIds).toEqual(["v1"]);
  });

  it("takes the versions away with a removed product", () => {
    const f: ProjectFilters = { ...EMPTY_PROJECT_FILTERS, productIds: ["p1", "p2"], productVersionIds: ["v1", "v2"] };
    expect(field("productIds").write(f, "in", ["p1"]).productVersionIds).toEqual([]);
    expect(field("productIds").write(f, "in", []).productVersionIds).toEqual([]);
  });
});
