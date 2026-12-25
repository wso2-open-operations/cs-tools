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

import { describe, expect, it } from "vitest";
import {
  getAdvisorySeverityColor,
  getHighestSeverityOfAdvisories,
  getHighestSeverityOfDescriptions,
} from "@features/updates/utils/severity";

describe("getHighestSeverityOfAdvisories", () => {
  it("ranks critical > high > medium > low, case-insensitively", () => {
    expect(
      getHighestSeverityOfAdvisories([{ severity: "low" }, { severity: "High" }, { severity: "Medium" }]),
    ).toBe("High");
    expect(
      getHighestSeverityOfAdvisories([{ severity: "HIGH" }, { severity: "critical" }]),
    ).toBe("critical");
  });

  it("returns null for no advisories or empty severities", () => {
    expect(getHighestSeverityOfAdvisories([])).toBeNull();
    expect(getHighestSeverityOfAdvisories(undefined)).toBeNull();
    expect(getHighestSeverityOfAdvisories([{ severity: "  " }, { severity: "" }])).toBeNull();
  });

  it("surfaces an unknown value only when no known severity exists", () => {
    expect(getHighestSeverityOfAdvisories([{ severity: "Weird" }])).toBe("Weird");
    expect(getHighestSeverityOfAdvisories([{ severity: "Weird" }, { severity: "Low" }])).toBe("Low");
  });
});

describe("getHighestSeverityOfDescriptions", () => {
  it("looks across the advisories of every description", () => {
    const advisory = (severity: string) => ({
      id: "ADV-0001", overview: "", severity, description: "", impact: "", solution: "", notes: "", credits: "",
    });
    expect(
      getHighestSeverityOfDescriptions([
        { securityAdvisories: [advisory("Low")] },
        { securityAdvisories: [advisory("High")] },
        { securityAdvisories: [] },
      ]),
    ).toBe("High");
    expect(getHighestSeverityOfDescriptions(undefined)).toBeNull();
  });
});

describe("getAdvisorySeverityColor", () => {
  it("maps known severities to palette keys and unknown to null", () => {
    expect(getAdvisorySeverityColor("Critical")).toBe("error");
    expect(getAdvisorySeverityColor("high")).toBe("warning");
    expect(getAdvisorySeverityColor("MEDIUM")).toBe("info");
    expect(getAdvisorySeverityColor("low")).toBe("success");
    expect(getAdvisorySeverityColor("other")).toBeNull();
    expect(getAdvisorySeverityColor(null)).toBeNull();
  });
});
