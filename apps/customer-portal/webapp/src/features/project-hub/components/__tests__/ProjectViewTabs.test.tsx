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

import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import ProjectViewTabs from "@features/project-hub/components/ProjectViewTabs";
import { clearProjectsView } from "@features/project-hub/utils/projectsView";

let mockUser: Record<string, unknown> | undefined;

vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => ({ data: mockUser }),
}));

describe("ProjectViewTabs", () => {
  afterEach(() => {
    clearProjectsView();
    mockUser = undefined;
  });

  it("offers My projects and All projects to staff", () => {
    mockUser = { canViewAllProjects: true, contactProjectIds: [] };
    render(<ProjectViewTabs />);
    expect(screen.getByRole("tab", { name: "My projects" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "All projects" })).toBeInTheDocument();
  });

  it("offers Owned projects instead of All projects to an account owner", () => {
    mockUser = { canViewAllProjects: true, isReadOnly: true, contactProjectIds: [] };
    render(<ProjectViewTabs />);
    expect(screen.getByRole("tab", { name: "My projects" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Owned projects" })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "All projects" })).not.toBeInTheDocument();
  });

  it("renders nothing for anyone else", () => {
    mockUser = { contactProjectIds: ["p1"] };
    const { container } = render(<ProjectViewTabs />);
    expect(container).toBeEmptyDOMElement();
  });
});
