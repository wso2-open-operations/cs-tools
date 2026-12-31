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


import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import ProjectProductVersionMultiSelect from "@features/csm-projects/components/ProjectProductVersionMultiSelect";

const versions = {
  data: [] as { id: string; productId: string; version: string }[],
  isLoading: false,
  isPending: false,
  isError: false,
  refetch: vi.fn(),
};
const products = { data: [] as { id: string; name: string }[] | undefined };
const lastProductIds: { current: string[] } = { current: [] };
vi.mock("@features/csm-projects/api/useProductVersionOptions", () => ({
  useProductVersionOptions: (ids: string[]) => {
    lastProductIds.current = ids;
    return versions;
  },
  useProductOptions: () => products,
}));

const IS = [
  { id: "v-is-52", productId: "p-is", version: "5.2.0" },
  { id: "v-is-53", productId: "p-is", version: "5.3.0" },
];
const AM = [{ id: "v-am-40", productId: "p-am", version: "4.0.0" }];

function open(): HTMLElement {
  fireEvent.mouseDown(screen.getByRole("combobox"));
  return screen.getByRole("listbox");
}

describe("ProjectProductVersionMultiSelect", () => {
  beforeEach(() => {
    versions.data = [];
    versions.isLoading = false;
    versions.isPending = false;
    versions.isError = false;
    versions.refetch.mockReset();
    products.data = [
      { id: "p-is", name: "WSO2 Identity Server" },
      { id: "p-am", name: "WSO2 API Manager" },
    ];
  });

  it("is disabled, and says why, until a product is chosen", () => {
    render(<ProjectProductVersionMultiSelect id="v" productIds={[]} values={[]} onChange={vi.fn()} />);
    expect(screen.getByRole("combobox")).toBeDisabled();
    expect(screen.getByLabelText("Select a product first")).toBeInTheDocument();
    expect(lastProductIds.current).toEqual([]);
  });

  it("offers the chosen product's versions and reports the picked one by id", () => {
    versions.data = IS;
    const onChange = vi.fn();
    render(<ProjectProductVersionMultiSelect id="v" productIds={["p-is"]} values={[]} onChange={onChange} />);
    expect(screen.getByRole("combobox")).toBeEnabled();
    expect(lastProductIds.current).toEqual(["p-is"]);
    fireEvent.click(within(open()).getByText("5.3.0"));
    expect(onChange).toHaveBeenCalledWith(["v-is-53"]);
  });

  it("groups the versions under each product's name when several are chosen", () => {
    versions.data = [...IS, ...AM];
    render(<ProjectProductVersionMultiSelect id="v" productIds={["p-is", "p-am"]} values={[]} onChange={vi.fn()} />);
    const list = open();
    expect(within(list).getByText("WSO2 Identity Server")).toBeInTheDocument();
    expect(within(list).getByText("WSO2 API Manager")).toBeInTheDocument();
  });

  it("does not group a single product's versions", () => {
    versions.data = IS;
    render(<ProjectProductVersionMultiSelect id="v" productIds={["p-is"]} values={[]} onChange={vi.fn()} />);
    expect(within(open()).queryByText("WSO2 Identity Server")).not.toBeInTheDocument();
  });

  it("drops a selected version whose product is no longer chosen, once the versions have loaded", () => {
    versions.data = IS;
    const onChange = vi.fn();
    render(<ProjectProductVersionMultiSelect id="v" productIds={["p-is"]} values={["v-is-52", "v-am-40"]} onChange={onChange} />);
    expect(onChange).toHaveBeenCalledWith(["v-is-52"]);
  });

  it("keeps the selection while the versions are still loading", () => {
    versions.data = [];
    versions.isLoading = true;
    versions.isPending = true;
    const onChange = vi.fn();
    render(<ProjectProductVersionMultiSelect id="v" productIds={["p-is"]} values={["v-is-52"]} onChange={onChange} />);
    expect(onChange).not.toHaveBeenCalled();
  });

  it("keeps the selection while the versions request is paused offline", () => {
    versions.data = [];
    versions.isLoading = false;
    versions.isPending = true;
    const onChange = vi.fn();
    render(<ProjectProductVersionMultiSelect id="v" productIds={["p-is"]} values={["v-is-52"]} onChange={onChange} />);
    expect(onChange).not.toHaveBeenCalled();
  });

  it("keeps the selection when the versions could not be loaded", () => {
    versions.isError = true;
    const onChange = vi.fn();
    render(<ProjectProductVersionMultiSelect id="v" productIds={["p-is"]} values={["v-is-52"]} onChange={onChange} />);
    expect(onChange).not.toHaveBeenCalled();
    expect(screen.getByText(/Versions couldn't be loaded/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(versions.refetch).toHaveBeenCalledTimes(1);
  });

  it("clears every selected version when no product is chosen any more", () => {
    const onChange = vi.fn();
    render(<ProjectProductVersionMultiSelect id="v" productIds={[]} values={["v-is-52"]} onChange={onChange} />);
    expect(onChange).toHaveBeenCalledWith([]);
  });
});
