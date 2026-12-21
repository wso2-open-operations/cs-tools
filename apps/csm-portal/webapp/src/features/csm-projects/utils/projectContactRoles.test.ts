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
import { projectContactRoleLabels } from "@features/csm-projects/utils/projectContactRoles";

describe("projectContactRoleLabels", () => {
  it("shows Admin for a customer_admin account role without the project ADMIN role", () => {
    expect(
      projectContactRoleLabels({
        roles: ["PORTAL_USER", "SECURITY_CONTACT"],
        accountRoles: ["customer", "customer_admin", "external"],
      }),
    ).toEqual(["Admin", "Portal User", "Security User"]);
  });

  it("shows Admin for a partner_admin account role without the project ADMIN role", () => {
    expect(
      projectContactRoleLabels({
        roles: ["PORTAL_USER"],
        accountRoles: ["partner", "partner_admin", "external"],
      }),
    ).toEqual(["Admin", "Portal User"]);
  });

  it("shows Admin for a project ADMIN role alone", () => {
    expect(
      projectContactRoleLabels({ roles: ["ADMIN", "PORTAL_USER"], accountRoles: ["customer"] }),
    ).toEqual(["Admin", "Portal User"]);
  });

  it("shows Admin once when both the project and account signals are present", () => {
    expect(
      projectContactRoleLabels({
        roles: ["ADMIN"],
        accountRoles: ["customer_admin", "partner_admin"],
      }),
    ).toEqual(["Admin"]);
  });

  it("does not show Admin when neither signal is present", () => {
    expect(
      projectContactRoleLabels({
        roles: ["PORTAL_USER"],
        accountRoles: ["customer", "partner", "external"],
      }),
    ).toEqual(["Portal User"]);
  });

  it("matches admin roles case-insensitively and ignores whitespace", () => {
    expect(
      projectContactRoleLabels({ roles: ["PORTAL_USER"], accountRoles: ["  Customer_Admin "] }),
    ).toEqual(["Admin", "Portal User"]);
    expect(
      projectContactRoleLabels({ roles: ["PORTAL_USER"], accountRoles: [" PARTNER_ADMIN"] }),
    ).toEqual(["Admin", "Portal User"]);
    expect(projectContactRoleLabels({ roles: [" admin "] })).toEqual(["Admin"]);
  });

  it("treats undefined accountRoles as no global admin", () => {
    expect(projectContactRoleLabels({ roles: ["PORTAL_USER"], accountRoles: undefined })).toEqual([
      "Portal User",
    ]);
  });

  it("keeps Admin first and leaves the other chips unchanged", () => {
    expect(
      projectContactRoleLabels({
        roles: ["BUSINESS_CONTACT", "LEAD_USER", "PORTAL_USER", "SECURITY_CONTACT"],
        accountRoles: ["customer_admin"],
      }),
    ).toEqual(["Admin", "Lead", "Portal User", "Security User", "Business Contact"]);
    expect(
      projectContactRoleLabels({
        roles: ["LEAD_USER"],
        isCsIntegrationUser: true,
        accountRoles: ["partner_admin"],
      }),
    ).toEqual(["Admin", "Lead", "System User"]);
  });

  it("shows Admin from the project ADMIN role, once", () => {
    expect(
      projectContactRoleLabels({
        roles: ["ADMIN", "PORTAL_USER"],
        accountRoles: ["customer_admin"],
      }),
    ).toEqual(["Admin", "Portal User"]);
  });

  it("shows only Admin for a project admin with no portal role", () => {
    expect(projectContactRoleLabels({ roles: ["ADMIN"] })).toEqual(["Admin"]);
  });

  it("shows only Business Contact for BUSINESS_CONTACT alone", () => {
    expect(
      projectContactRoleLabels({
        roles: ["BUSINESS_CONTACT"],
        accountRoles: ["partner", "external"],
      }),
    ).toEqual(["Business Contact"]);
  });

  it("shows only Portal User for PORTAL_USER alone", () => {
    expect(projectContactRoleLabels({ roles: ["PORTAL_USER"] })).toEqual(["Portal User"]);
  });

  it("shows System User for an integration user with no roles", () => {
    expect(projectContactRoleLabels({ roles: [], isCsIntegrationUser: true })).toEqual([
      "System User",
    ]);
  });

  it("shows Admin for an admin account role with no project roles", () => {
    expect(projectContactRoleLabels({ roles: [], accountRoles: ["customer_admin"] })).toEqual([
      "Admin",
    ]);
  });

  it("shows a system user without Portal User or Security User", () => {
    expect(
      projectContactRoleLabels({
        roles: ["PORTAL_USER", "SECURITY_CONTACT", "LEAD_USER"],
        isCsIntegrationUser: true,
      }),
    ).toEqual(["Lead", "System User"]);
  });

  it("shows no chips for a contact with no roles", () => {
    expect(projectContactRoleLabels({ roles: [] })).toEqual([]);
    expect(projectContactRoleLabels({})).toEqual([]);
  });

  it("shows no chips for a role the portal has no chip for", () => {
    expect(projectContactRoleLabels({ roles: ["viewer"] })).toEqual([]);
  });
});
