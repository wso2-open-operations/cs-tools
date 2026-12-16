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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi, beforeEach } from "vitest";
import "@testing-library/jest-dom/vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const patchMock = vi.fn();
const getMock = vi.fn();

vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://example.test" },
}));
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ patch: patchMock, get: getMock }),
}));

import EditUserRolesDialog from "@features/csm-users/components/EditUserRolesDialog";

function renderDialog(currentRoles: string[] = []) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <EditUserRolesDialog open onClose={vi.fn()} userId="user-1" currentRoles={currentRoles} />
    </QueryClientProvider>,
  );
}

const save = () => screen.getByRole("button", { name: /^save$/i });

describe("EditUserRolesDialog", () => {
  beforeEach(() => {
    patchMock.mockReset();
    getMock.mockReset();
    getMock.mockResolvedValue({ roles: [{ key: "cs_engineer" }, { key: "escalator" }] });
  });

  it("renders a checkbox per grantable role with its friendly label", async () => {
    renderDialog();
    await waitFor(() => expect(getMock).toHaveBeenCalledWith("/roles/grantable"));

    expect(await screen.findByRole("checkbox", { name: "CS Engineer" })).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Escalator" })).toBeInTheDocument();
  });

  it("shows a held role as ticked and editable", async () => {
    renderDialog(["cs_engineer"]);

    const held = await screen.findByRole("checkbox", { name: "CS Engineer" });
    expect(held).toBeChecked();
    expect(held).toBeEnabled();
    expect(screen.getByRole("checkbox", { name: "Escalator" })).not.toBeChecked();
  });

  it("disables Save until a box differs from what the user holds, and again once it is put back", async () => {
    renderDialog(["cs_engineer"]);
    await screen.findByRole("checkbox", { name: "CS Engineer" });
    expect(save()).toBeDisabled();

    fireEvent.click(screen.getByRole("checkbox", { name: "Escalator" }));
    expect(save()).toBeEnabled();

    fireEvent.click(screen.getByRole("checkbox", { name: "Escalator" }));
    expect(save()).toBeDisabled();
  });

  it("sends a newly ticked role as add only", async () => {
    patchMock.mockResolvedValue({ added: ["escalator"], removed: [] });
    renderDialog(["cs_engineer"]);

    fireEvent.click(await screen.findByRole("checkbox", { name: "Escalator" }));
    fireEvent.click(save());

    await waitFor(() =>
      expect(patchMock).toHaveBeenCalledWith("/users/user-1/roles", { add: ["escalator"], remove: undefined }),
    );
    expect(await screen.findByText(/granted: escalator\./i)).toBeInTheDocument();
  });

  it("sends an unticked held role as remove only, and never the roles left alone", async () => {
    patchMock.mockResolvedValue({ added: [], removed: ["cs_engineer"] });
    renderDialog(["cs_engineer", "escalator"]);

    fireEvent.click(await screen.findByRole("checkbox", { name: "CS Engineer" }));
    fireEvent.click(save());

    await waitFor(() =>
      expect(patchMock).toHaveBeenCalledWith("/users/user-1/roles", { add: undefined, remove: ["cs_engineer"] }),
    );
    expect(await screen.findByText(/revoked: cs engineer\./i)).toBeInTheDocument();
  });

  it("grants and revokes in one save", async () => {
    patchMock.mockResolvedValue({ added: ["escalator"], removed: ["cs_engineer"] });
    renderDialog(["cs_engineer"]);

    fireEvent.click(await screen.findByRole("checkbox", { name: "CS Engineer" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Escalator" }));
    fireEvent.click(save());

    await waitFor(() =>
      expect(patchMock).toHaveBeenCalledWith("/users/user-1/roles", {
        add: ["escalator"],
        remove: ["cs_engineer"],
      }),
    );
    expect(await screen.findByText(/granted: escalator; revoked: cs engineer\./i)).toBeInTheDocument();
  });

  it("names what changed and what failed on a partial failure, and leaves the failed box as it was changed", async () => {
    patchMock.mockResolvedValue({ added: ["cs_engineer"], removed: [], failed: ["escalator"] });
    renderDialog();

    fireEvent.click(await screen.findByRole("checkbox", { name: "CS Engineer" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Escalator" }));
    fireEvent.click(save());

    expect(await screen.findByText(/granted: cs engineer; failed: escalator/i)).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Escalator" })).toBeChecked();
    expect(save()).toBeEnabled();
  });

  it("shows an error message when the request fails outright", async () => {
    patchMock.mockRejectedValue(new Error("network error"));
    renderDialog();

    fireEvent.click(await screen.findByRole("checkbox", { name: "CS Engineer" }));
    fireEvent.click(save());

    expect(await screen.findByText("network error")).toBeInTheDocument();
  });

  it("shows an error with a retry action when the portal-roles fetch fails", async () => {
    getMock.mockReset();
    getMock.mockRejectedValueOnce(new Error("network error"));
    getMock.mockResolvedValueOnce({ roles: [{ key: "cs_engineer" }] });
    renderDialog();

    await screen.findByText(/failed to load portal roles/i);
    fireEvent.click(screen.getByRole("button", { name: /retry/i }));

    await screen.findByRole("checkbox", { name: "CS Engineer" });
  });
});
