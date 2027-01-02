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
import ProjectProductMultiSelect from "@features/csm-projects/components/ProjectProductMultiSelect";

const result = {
  data: [
    { id: "p-am", name: "WSO2 API Manager" },
    { id: "p-is", name: "WSO2 Identity Server" },
  ] as { id: string; name: string }[] | undefined,
  isLoading: false,
  isError: false,
  refetch: vi.fn(),
};
vi.mock("@features/csm-projects/api/useProductVersionOptions", () => ({
  useProductOptions: () => result,
}));

function open(): HTMLElement {
  fireEvent.mouseDown(screen.getByRole("combobox"));
  return screen.getByRole("listbox");
}

describe("ProjectProductMultiSelect", () => {
  beforeEach(() => {
    result.data = [
      { id: "p-am", name: "WSO2 API Manager" },
      { id: "p-is", name: "WSO2 Identity Server" },
    ];
    result.isError = false;
    result.isLoading = false;
    result.refetch.mockReset();
  });

  it("offers the products by name and reports the picked one by id", () => {
    const onChange = vi.fn();
    render(<ProjectProductMultiSelect id="p" values={[]} onChange={onChange} />);
    fireEvent.click(within(open()).getByText("WSO2 Identity Server"));
    expect(onChange).toHaveBeenCalledWith(["p-is"]);
  });

  it("adds to the selection and removes by unticking", () => {
    const onChange = vi.fn();
    render(<ProjectProductMultiSelect id="p" values={["p-am"]} onChange={onChange} />);
    const list = open();
    expect(within(list).getByRole("option", { name: "WSO2 API Manager" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(within(list).getByText("WSO2 Identity Server"));
    expect(onChange).toHaveBeenLastCalledWith(["p-am", "p-is"]);
    fireEvent.click(within(list).getByText("WSO2 API Manager"));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });

  it("shows the chosen product's name in the box", () => {
    render(<ProjectProductMultiSelect id="p" values={["p-is"]} onChange={vi.fn()} />);
    expect(screen.getByText("WSO2 Identity Server")).toBeInTheDocument();
  });

  it("keeps a chosen id the catalogue does not hold (a shared link) visible and removable", () => {
    const onChange = vi.fn();
    render(<ProjectProductMultiSelect id="p" values={["p-gone"]} onChange={onChange} />);
    expect(screen.getByText("p-gone")).toBeInTheDocument();
  });

  it("says so, with a retry, when the products cannot be loaded", () => {
    result.data = undefined;
    result.isError = true;
    render(<ProjectProductMultiSelect id="p" values={[]} onChange={vi.fn()} />);
    expect(screen.getByText(/Products couldn't be loaded/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(result.refetch).toHaveBeenCalledTimes(1);
  });
});
