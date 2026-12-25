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
import type { BannerApproval } from "@features/csm-approvals/types/approvalRequests";
import {
  approvalChip,
  bannerApprovalChip,
  canRequestBannerApproval,
  isBannerPublishable,
  sameEmail,
} from "@features/csm-approvals/utils/approvalStatus";

const approval = (partial: Partial<BannerApproval>): BannerApproval => ({
  id: "a1",
  status: "pending",
  approvedBy: null,
  approvedOn: null,
  stale: false,
  decisionNote: null,
  ...partial,
});

describe("approvalChip", () => {
  it("labels each status and flags an approval whose content changed", () => {
    expect(approvalChip("pending", false)).toEqual({ role: "info", label: "Pending" });
    expect(approvalChip("approved", false)).toEqual({ role: "success", label: "Approved" });
    expect(approvalChip("approved", true)).toEqual({ role: "warning", label: "Approved, changed since" });
    expect(approvalChip("rejected", false)).toEqual({ role: "warning", label: "Changes requested" });
    expect(approvalChip("cancelled", false)).toEqual({ role: "default", label: "Cancelled" });
  });
});

describe("banner approval rules", () => {
  it("reads no request, or a cancelled one, as not requested", () => {
    expect(bannerApprovalChip(null).label).toBe("Approval not requested");
    expect(bannerApprovalChip(approval({ status: "cancelled" })).label).toBe("Approval not requested");
  });

  it("is publishable only on an approved request whose content has not changed", () => {
    expect(isBannerPublishable(approval({ status: "approved" }))).toBe(true);
    expect(isBannerPublishable(approval({ status: "approved", stale: true }))).toBe(false);
    expect(isBannerPublishable(approval({ status: "pending" }))).toBe(false);
    expect(isBannerPublishable(approval({ status: "rejected" }))).toBe(false);
    expect(isBannerPublishable(undefined)).toBe(false);
  });

  it("offers a request unless one is pending or a still-valid approval exists", () => {
    expect(canRequestBannerApproval(null)).toBe(true);
    expect(canRequestBannerApproval(approval({ status: "pending" }))).toBe(false);
    expect(canRequestBannerApproval(approval({ status: "approved" }))).toBe(false);
    expect(canRequestBannerApproval(approval({ status: "approved", stale: true }))).toBe(true);
    expect(canRequestBannerApproval(approval({ status: "rejected" }))).toBe(true);
    expect(canRequestBannerApproval(approval({ status: "cancelled" }))).toBe(true);
  });
});

describe("sameEmail", () => {
  it("compares ignoring case and whitespace, and never matches a missing address", () => {
    expect(sameEmail("A@Example.com", " a@example.com ")).toBe(true);
    expect(sameEmail("a@example.com", "b@example.com")).toBe(false);
    expect(sameEmail(undefined, undefined)).toBe(false);
  });
});
