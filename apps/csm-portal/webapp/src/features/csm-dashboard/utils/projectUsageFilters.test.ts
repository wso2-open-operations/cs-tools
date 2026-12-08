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
import { projectFiltersAskForLicense, projectFiltersAskForUsage } from "@features/csm-dashboard/utils/projectUsageFilters";

describe("projectFiltersAskForUsage", () => {
  it("is true for usagePublished true, a usage window or a usage source", () => {
    expect(projectFiltersAskForUsage({ usagePublished: true })).toBe(true);
    expect(projectFiltersAskForUsage({ usagePublishedFrom: "2026-11-09" })).toBe(true);
    expect(projectFiltersAskForUsage({ usagePublishedTo: "2026-12-08" })).toBe(true);
    expect(projectFiltersAskForUsage({ usageSource: "FILE_UPLOAD" })).toBe(true);
    expect(projectFiltersAskForUsage({ usagePublished: true, usagePublishedFrom: "2026-11-09", usagePublishedTo: "2026-12-08" })).toBe(true);
  });

  it("reads the preview page's URL round trip (string lists) the same way", () => {
    expect(projectFiltersAskForUsage({ usagePublished: ["true"], usagePublishedFrom: ["2026-11-09"] })).toBe(true);
    expect(projectFiltersAskForUsage({ usagePublished: ["false"], usagePublishedFrom: ["2026-11-09"] })).toBe(false);
  });

  it("is false for projects with no usage, whatever window they carry", () => {
    expect(projectFiltersAskForUsage({ usagePublished: false })).toBe(false);
    expect(projectFiltersAskForUsage({ usagePublished: false, usagePublishedFrom: "2026-11-09" })).toBe(false);
  });

  it("is false when no usage filter is set, or the values are empty", () => {
    expect(projectFiltersAskForUsage(undefined)).toBe(false);
    expect(projectFiltersAskForUsage({})).toBe(false);
    expect(projectFiltersAskForUsage({ onboardingStatus: ["In-Progress"], licenseDownloaded: true })).toBe(false);
    expect(projectFiltersAskForUsage({ usagePublishedFrom: "", usageSource: [] })).toBe(false);
  });
});

describe("projectFiltersAskForLicense", () => {
  it("is true for licenseDownloaded true or a download window on its own", () => {
    expect(projectFiltersAskForLicense({ licenseDownloaded: true })).toBe(true);
    expect(projectFiltersAskForLicense({ licenseDownloaded: ["true"] })).toBe(true);
    expect(projectFiltersAskForLicense({ licenseDownloadedFrom: "2026-11-09" })).toBe(true);
    expect(projectFiltersAskForLicense({ licenseDownloadedTo: ["2026-12-08"] })).toBe(true);
  });

  it("is false for projects that never downloaded, and when no license filter is set", () => {
    expect(projectFiltersAskForLicense({ licenseDownloaded: false })).toBe(false);
    expect(projectFiltersAskForLicense({ licenseDownloaded: ["false"] })).toBe(false);
    expect(projectFiltersAskForLicense(undefined)).toBe(false);
    expect(projectFiltersAskForLicense({})).toBe(false);
    expect(projectFiltersAskForLicense({ usagePublished: true, licenseDownloadedFrom: "" })).toBe(false);
  });
});
