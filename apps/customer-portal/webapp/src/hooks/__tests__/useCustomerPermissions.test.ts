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

import { renderHook } from "@testing-library/react";
import { createElement, type ReactNode } from "react";
import { MemoryRouter, Route, Routes } from "react-router";
import { describe, expect, it, vi, beforeEach } from "vitest";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import {
  useCustomerPermissions,
  normalizeCustomerRoles,
  hasCustomerPermission,
  type CanonicalRole,
  type CustomerModule,
  type CustomerAction,
} from "../useCustomerPermissions";

vi.mock("@features/settings/api/useGetUserDetails");

const ALL_MODULES: CustomerModule[] = [
  "cases",
  "time_cards",
  "projects",
  "change_requests",
  "deployments",
  "deployment_products",
  "deployment_resources",
];

const ALL_ACTIONS: CustomerAction[] = ["create", "read", "update", "delete"];

describe("useCustomerPermissions & Permission Matrix", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  describe("Role Normalization", () => {
    it("normalizes ServiceNow role strings to canonical names", () => {
      const roles = normalizeCustomerRoles([
        "sn_customerservice.admin",
        "wso2_agent",
        "sn_customerservice.customer_admin",
        "sn_customerservice.customer",
        "sn_customerservice.partner_admin",
        "sn_customerservice.partner",
      ]);

      expect(roles).toEqual([
        "admin",
        "agent",
        "customer_admin",
        "customer_user",
        "partner_admin",
        "partner_user",
      ]);
    });

    it("handles empty and duplicate roles", () => {
      expect(normalizeCustomerRoles([])).toEqual([]);
      expect(normalizeCustomerRoles(undefined)).toEqual([]);
      expect(
        normalizeCustomerRoles(["admin", "sn_customerservice.admin"]),
      ).toEqual(["admin"]);
    });
  });

  describe("Permission Matrix Rules", () => {
    // snc_external / external is a customer-facing role that used to normalise
    // to itself and grant nothing, locking such a user out of the portal.
    it("external resolves to the customer persona", () => {
      expect(normalizeCustomerRoles(["snc_external"])[0]).toBe("customer_user");
      expect(normalizeCustomerRoles(["external"])[0]).toBe("customer_user");
    });

    // snc_internal used to become agent while the Postgres form became internal
    // and held nothing, so access depended on the data source.
    it("both internal wire forms agree and hold what agent holds", () => {
      expect(normalizeCustomerRoles(["snc_internal"])[0]).toBe("internal");
      expect(normalizeCustomerRoles(["internal"])[0]).toBe("internal");
      for (const mod of ALL_MODULES) {
        for (const act of ALL_ACTIONS) {
          expect(hasCustomerPermission(["internal"], mod, act)).toBe(
            hasCustomerPermission(["agent"], mod, act),
          );
        }
      }
    });

    it("Admin has full CRUD on every module except projects:update", () => {
      const roles: CanonicalRole[] = ["admin"];
      for (const mod of ALL_MODULES) {
        for (const act of ALL_ACTIONS) {
          const expected = !(mod === "projects" && act === "update");
          expect(hasCustomerPermission(roles, mod, act)).toBe(expected);
        }
      }
    });

    it("projects:update is held by customer_admin only", () => {
      const allRoles: CanonicalRole[] = [
        "admin",
        "agent",
        "internal",
        "customer_admin",
        "customer_user",
        "partner_admin",
        "partner_user",
      ];
      for (const role of allRoles) {
        expect(hasCustomerPermission([role], "projects", "update")).toBe(
          role === "customer_admin",
        );
      }
    });

    it("Agent has CRU on Cases/Timecards/CRs, Read-only on Projects, CRUD on Deployments", () => {
      const roles: CanonicalRole[] = ["agent"];

      // Cases: CRU, no D
      expect(hasCustomerPermission(roles, "cases", "create")).toBe(true);
      expect(hasCustomerPermission(roles, "cases", "read")).toBe(true);
      expect(hasCustomerPermission(roles, "cases", "update")).toBe(true);
      expect(hasCustomerPermission(roles, "cases", "delete")).toBe(false);

      // Time Cards: CRU, no D
      expect(hasCustomerPermission(roles, "time_cards", "create")).toBe(true);
      expect(hasCustomerPermission(roles, "time_cards", "read")).toBe(true);
      expect(hasCustomerPermission(roles, "time_cards", "update")).toBe(true);
      expect(hasCustomerPermission(roles, "time_cards", "delete")).toBe(false);

      // Projects: read only (update is customer_admin only)
      expect(hasCustomerPermission(roles, "projects", "create")).toBe(false);
      expect(hasCustomerPermission(roles, "projects", "read")).toBe(true);
      expect(hasCustomerPermission(roles, "projects", "update")).toBe(false);
      expect(hasCustomerPermission(roles, "projects", "delete")).toBe(false);

      // Change Requests: CRU, no D
      expect(hasCustomerPermission(roles, "change_requests", "create")).toBe(
        true,
      );
      expect(hasCustomerPermission(roles, "change_requests", "read")).toBe(true);
      expect(hasCustomerPermission(roles, "change_requests", "update")).toBe(
        true,
      );
      expect(hasCustomerPermission(roles, "change_requests", "delete")).toBe(
        false,
      );

      // Deployments, Products, Resources: CRUD
      for (const mod of [
        "deployments",
        "deployment_products",
        "deployment_resources",
      ] as const) {
        for (const act of ALL_ACTIONS) {
          expect(hasCustomerPermission(roles, mod, act)).toBe(true);
        }
      }

    });

    it("External roles have CRU on Cases, Read on Timecards/Projects/CRs, CRUD on Deployments", () => {
      const externalRoles: CanonicalRole[][] = [
        ["customer_user"],
        ["customer_admin"],
        ["partner_user"],
        ["partner_admin"],
      ];

      for (const roles of externalRoles) {
        // Cases: CRU, no D
        expect(hasCustomerPermission(roles, "cases", "create")).toBe(true);
        expect(hasCustomerPermission(roles, "cases", "read")).toBe(true);
        expect(hasCustomerPermission(roles, "cases", "update")).toBe(true);
        expect(hasCustomerPermission(roles, "cases", "delete")).toBe(false);

        // Timecards: Read Only
        expect(hasCustomerPermission(roles, "time_cards", "read")).toBe(true);
        expect(hasCustomerPermission(roles, "time_cards", "create")).toBe(false);
        expect(hasCustomerPermission(roles, "time_cards", "update")).toBe(false);
        expect(hasCustomerPermission(roles, "time_cards", "delete")).toBe(false);

        // Projects: Read Only, EXCEPT customer_admin also gets Update (the
        // AI-assistant settings are changeable only by a customer's own admin).
        const isCustomerAdminRole = roles.includes("customer_admin");
        expect(hasCustomerPermission(roles, "projects", "read")).toBe(true);
        expect(hasCustomerPermission(roles, "projects", "create")).toBe(false);
        expect(hasCustomerPermission(roles, "projects", "update")).toBe(
          isCustomerAdminRole,
        );
        expect(hasCustomerPermission(roles, "projects", "delete")).toBe(false);

        // Change Requests: Read Only
        expect(hasCustomerPermission(roles, "change_requests", "read")).toBe(
          true,
        );
        expect(hasCustomerPermission(roles, "change_requests", "create")).toBe(
          false,
        );
        expect(hasCustomerPermission(roles, "change_requests", "update")).toBe(
          false,
        );
        expect(hasCustomerPermission(roles, "change_requests", "delete")).toBe(
          false,
        );

        // Deployments, Products, Resources: CRUD
        for (const mod of [
          "deployments",
          "deployment_products",
          "deployment_resources",
        ] as const) {
          for (const act of ALL_ACTIONS) {
            expect(hasCustomerPermission(roles, mod, act)).toBe(true);
          }
        }

      }
    });

  });

  describe("Hook Functionality", () => {
    // A role name nothing emits normalises to itself and matches no matrix
    // entry, so it grants nothing. super_admin is now such a name.
    it("an unrecognised role grants nothing", () => {
      vi.mocked(useGetUserDetails).mockReturnValue({
        data: {
          id: "usr-1",
          email: "super@wso2.com",
          firstName: "Super",
          lastName: "Admin",
          timeZone: "UTC",
          roles: ["sn_customerservice.super_admin"],
        },
        isLoading: false,
        isError: false,
      } as ReturnType<typeof useGetUserDetails>);

      const { result } = renderHook(() => useCustomerPermissions());

      expect(result.current.isAdmin).toBe(false);
      expect(result.current.canCreateCase).toBe(false);
      expect(result.current.canManageContacts).toBe(false);
    });


    // isReadOnly is the backend's flag for an INTERNAL-type user (entity-service's
    // own user_type) who holds none of the deployment's configured write groups.
    // It must only ever narrow a write action, and must never narrow anything
    // for a genuine customer/partner -- see rbac.go's identical gate on the
    // backend.
    describe("isReadOnly", () => {
      it("hides every write action but leaves read untouched", () => {
        vi.mocked(useGetUserDetails).mockReturnValue({
          data: {
            id: "usr-1",
            email: "am@wso2.com",
            firstName: "Account",
            lastName: "Manager",
            timeZone: "UTC",
            roles: ["internal"],
            isReadOnly: true,
          },
          isLoading: false,
          isError: false,
        } as ReturnType<typeof useGetUserDetails>);

        const { result } = renderHook(() => useCustomerPermissions());

        expect(result.current.isReadOnly).toBe(true);
        expect(result.current.canCreateCase).toBe(false);
        expect(result.current.canUpdateCase).toBe(false);
        expect(result.current.canDeleteCase).toBe(false);
        expect(result.current.canManageContacts).toBe(false);
        // Read is unaffected -- "internal" already holds Read on every module.
        expect(result.current.can("cases", "read")).toBe(true);
        expect(result.current.canAccessTimeCards).toBe(true);
        expect(result.current.canAccessChangeRequests).toBe(true);
      });

      describe("per-project write access", () => {
        const readOnlyUser = (extra: Record<string, unknown> = {}) =>
          vi.mocked(useGetUserDetails).mockReturnValue({
            data: {
              id: "usr-9",
              email: "am@wso2.com",
              firstName: "Account",
              lastName: "Manager",
              timeZone: "UTC",
              roles: ["internal"],
              isReadOnly: true,
              ...extra,
            },
            isLoading: false,
            isError: false,
          } as ReturnType<typeof useGetUserDetails>);
        const atProject = (id?: string) => ({ children }: { children: ReactNode }) =>
          createElement(
            MemoryRouter,
            { initialEntries: [id ? `/projects/${id}` : "/"] },
            createElement(
              Routes,
              null,
              createElement(Route, { path: "projects/:projectId", element: children }),
              createElement(Route, { path: "*", element: children }),
            ),
          );

        it("stays read-only outside a project route even when ids are listed", () => {
          readOnlyUser({ writableProjectIds: ["proj-1"] });
          const { result } = renderHook(() => useCustomerPermissions(), { wrapper: atProject() });
          expect(result.current.canCreateCase).toBe(false);
        });

        it("allows writes inside a listed project", () => {
          readOnlyUser({ writableProjectIds: ["proj-1"] });
          const { result } = renderHook(() => useCustomerPermissions(), { wrapper: atProject("proj-1") });
          expect(result.current.isReadOnly).toBe(false);
          expect(result.current.canCreateCase).toBe(true);
          expect(result.current.canManageContacts).toBe(false); // role-based: internal is not an admin
        });

        it("stays read-only inside a project that is not listed", () => {
          readOnlyUser({ writableProjectIds: ["proj-1"] });
          const { result } = renderHook(() => useCustomerPermissions(), { wrapper: atProject("proj-2") });
          expect(result.current.isReadOnly).toBe(true);
          expect(result.current.canCreateCase).toBe(false);
        });

        it("stays read-only when the backend omits the list", () => {
          readOnlyUser();
          const { result } = renderHook(() => useCustomerPermissions(), { wrapper: atProject("proj-1") });
          expect(result.current.canCreateCase).toBe(false);
        });

        it("does not change a user who is not read-only", () => {
          vi.mocked(useGetUserDetails).mockReturnValue({
            data: { id: "u", email: "a@x.com", firstName: "A", lastName: "B", timeZone: "UTC", roles: ["agent"], writableProjectIds: ["proj-1"] },
            isLoading: false,
            isError: false,
          } as ReturnType<typeof useGetUserDetails>);
          const { result } = renderHook(() => useCustomerPermissions(), { wrapper: atProject("proj-2") });
          expect(result.current.canCreateCase).toBe(true);
        });
      });

      it("defaults to false (full access) when the backend omits the field -- the normal case for a genuine customer/partner, who entity-service never classifies INTERNAL", () => {
        vi.mocked(useGetUserDetails).mockReturnValue({
          data: {
            id: "usr-3",
            email: "agent@wso2.com",
            firstName: "Agent",
            lastName: "Smith",
            timeZone: "UTC",
            roles: ["agent"],
          },
          isLoading: false,
          isError: false,
        } as ReturnType<typeof useGetUserDetails>);

        const { result } = renderHook(() => useCustomerPermissions());

        expect(result.current.isReadOnly).toBe(false);
        expect(result.current.canCreateCase).toBe(true);
      });
    });
  });
});
