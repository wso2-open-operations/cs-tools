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

import { describe, expect, it } from "vitest";
import {
  buildUsageMetricsHref,
  readUsageMetricsProject,
  usageMetricsProjectLabel,
} from "@features/csm-usage-metrics/utils/usageMetricsLink";

const ID = "6a0e1b52-0000-4000-8000-000000000001";

describe("usageMetricsLink", () => {
  it("labels a project as the page does: key, then name", () => {
    expect(usageMetricsProjectLabel({ key: "EX-1", name: "Example Corp" })).toBe("EX-1 – Example Corp");
    expect(usageMetricsProjectLabel({ key: "EX-1", name: null })).toBe("EX-1");
    expect(usageMetricsProjectLabel({})).toBe("");
  });

  it("builds a link the page reads back to the same project", () => {
    const href = buildUsageMetricsHref({ id: ID, key: "EX-1", name: "Example & Co" });
    expect(href.startsWith("/usage-metrics?")).toBe(true);
    const params = new URL(href, "https://portal.test").searchParams;
    expect(readUsageMetricsProject(params)).toEqual({ id: ID, label: "EX-1 – Example & Co" });
  });

  it("leaves the label out when the project has neither key nor name, and falls back to the id", () => {
    const href = buildUsageMetricsHref({ id: ID });
    expect(href).toBe(`/usage-metrics?projectId=${ID}`);
    expect(readUsageMetricsProject(new URL(href, "https://portal.test").searchParams)).toEqual({ id: ID, label: ID });
  });

  it("ignores a missing or malformed project id rather than sending it on", () => {
    expect(readUsageMetricsProject(new URLSearchParams())).toBeNull();
    expect(readUsageMetricsProject(new URLSearchParams({ projectId: "not-a-uuid" }))).toBeNull();
    expect(readUsageMetricsProject(new URLSearchParams({ projectId: `${ID}' OR 1=1` }))).toBeNull();
  });
});
