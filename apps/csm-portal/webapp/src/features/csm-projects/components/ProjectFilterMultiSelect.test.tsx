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
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import ProjectFilterMultiSelect from "@features/csm-projects/components/ProjectFilterMultiSelect";

const OPTIONS = ["a", "b", "c", "d"].map((id) => ({ id, label: `Option ${id}` }));

function open(): HTMLElement {
  fireEvent.mouseDown(screen.getByRole("combobox"));
  return screen.getByRole("listbox");
}

describe("ProjectFilterMultiSelect selection limit", () => {
  it("lets options be picked below the limit", () => {
    const onChange = vi.fn();
    render(<ProjectFilterMultiSelect id="f" options={OPTIONS} values={["a"]} onChange={onChange} maxSelected={3} />);
    fireEvent.click(within(open()).getByText("Option b"));
    expect(onChange).toHaveBeenCalledWith(["a", "b"]);
    expect(screen.queryByText(/You can choose up to/)).not.toBeInTheDocument();
  });

  it("disables the unselected options at the limit, says so, and never reports more than the limit", () => {
    const onChange = vi.fn();
    render(<ProjectFilterMultiSelect id="f" options={OPTIONS} values={["a", "b"]} onChange={onChange} maxSelected={2} />);
    const list = open();
    expect(within(list).getByRole("option", { name: "Option c" })).toHaveAttribute("aria-disabled", "true");
    expect(within(list).getByRole("option", { name: "Option a" })).not.toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText("You can choose up to 2.")).toBeInTheDocument();
    // A browser blocks a click on a disabled option (pointer-events: none, which jsdom does
    // not apply); even if one gets through, what is reported never passes the limit.
    fireEvent.click(within(list).getByText("Option c"));
    for (const [reported] of onChange.mock.calls) expect(reported).toEqual(["a", "b"]);
  });

  it("still lets a selected option be removed at the limit", () => {
    const onChange = vi.fn();
    render(<ProjectFilterMultiSelect id="f" options={OPTIONS} values={["a", "b"]} onChange={onChange} maxSelected={2} />);
    fireEvent.click(within(open()).getByText("Option a"));
    expect(onChange).toHaveBeenCalledWith(["b"]);
  });

  it("defaults the limit to the search's own, 100", () => {
    const many = Array.from({ length: 101 }, (_, i) => ({ id: `id${i}`, label: `Opt ${i}` }));
    render(<ProjectFilterMultiSelect id="f" options={many} values={many.slice(0, 100).map((o) => o.id)} onChange={vi.fn()} />);
    expect(screen.getByText("You can choose up to 100.")).toBeInTheDocument();
  });
});
