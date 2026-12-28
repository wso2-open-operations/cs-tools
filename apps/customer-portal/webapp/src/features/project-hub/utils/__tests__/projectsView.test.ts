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

import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { clearProjectsView, setProjectsView, useProjectsView } from "@features/project-hub/utils/projectsView";

const userDetails = vi.hoisted(() => ({ data: undefined as unknown }));
vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => ({ data: userDetails.data }),
}));

describe("useProjectsView", () => {
  beforeEach(() => {
    clearProjectsView();
  });

  it("keeps the pick when session storage refuses the write", () => {
    userDetails.data = { canViewAllProjects: true, contactProjectIds: ["p1"] };
    const spy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    const { result } = renderHook(() => useProjectsView());
    act(() => setProjectsView("all"));
    expect(result.current).toMatchObject({ view: "all", scope: undefined });
    spy.mockRestore();
  });

  it("does not let a stale stored pick override a newer one whose write failed", () => {
    userDetails.data = { canViewAllProjects: true, contactProjectIds: ["p1"] };
    const { result } = renderHook(() => useProjectsView());
    act(() => setProjectsView("mine"));
    const spy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    act(() => setProjectsView("all"));
    expect(result.current).toMatchObject({ view: "all", scope: undefined });
    spy.mockRestore();
    // A value another page load of this tab writes afterwards still wins.
    sessionStorage.setItem("projects-view", "mine");
    act(() => setProjectsView("mine"));
    expect(result.current).toMatchObject({ view: "mine", scope: "mine" });
  });

  it("starts staff who are a contact of a project on My projects", () => {
    userDetails.data = { canViewAllProjects: true, contactProjectIds: ["p1"] };
    const { result } = renderHook(() => useProjectsView());
    expect(result.current).toMatchObject({ canChoose: true, view: "mine", scope: "mine" });
    act(() => setProjectsView("all"));
    expect(result.current).toMatchObject({ view: "all", scope: undefined });
  });

  it("starts staff with no contact project on All projects, not an empty list", () => {
    userDetails.data = { canViewAllProjects: true, contactProjectIds: [] };
    const { result } = renderHook(() => useProjectsView());
    expect(result.current).toMatchObject({ view: "all", scope: undefined });
  });

  it("gives staff the choice and scopes the requests once they pick My projects", () => {
    userDetails.data = { canViewAllProjects: true, contactProjectIds: ["p1"] };
    const { result } = renderHook(() => useProjectsView());
    act(() => setProjectsView("all"));
    expect(result.current).toMatchObject({ canChoose: true, view: "all", scope: undefined });
    act(() => setProjectsView("mine"));
    expect(result.current).toMatchObject({ view: "mine", scope: "mine" });
  });

  it("never scopes or offers the choice to anyone else", () => {
    userDetails.data = { canViewAllProjects: false };
    const { result } = renderHook(() => useProjectsView());
    act(() => setProjectsView("mine"));
    expect(result.current).toMatchObject({ canChoose: false, view: "all", scope: undefined });
  });
});
