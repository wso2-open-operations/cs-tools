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

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import ProjectDefaultFilters from "@features/csm-projects/components/ProjectDefaultFilters";
import { EMPTY_PROJECT_FILTERS, type ProjectFilters } from "@features/csm-projects/utils/projectFilters";

// The pickers need the backend; stand each in with a button that picks a fixed value.
vi.mock("@features/csm-projects/components/ProjectProductMultiSelect", () => ({
  default: ({ values, onChange }: { values: string[]; onChange: (n: string[]) => void }) => (
    <>
      <button onClick={() => onChange([...values, "p2"])}>add product</button>
      <button onClick={() => onChange(values.slice(1))}>remove product</button>
    </>
  ),
}));
vi.mock("@features/csm-projects/components/ProjectProductVersionMultiSelect", () => ({ default: () => null }));

describe("ProjectDefaultFilters", () => {
  const withProduct: ProjectFilters = { ...EMPTY_PROJECT_FILTERS, productIds: ["p1"], productVersionIds: ["v1"] };

  it("keeps the versions when a product is added", () => {
    const onChange = vi.fn();
    render(<ProjectDefaultFilters filters={withProduct} onChange={onChange} />);
    fireEvent.click(screen.getByText("add product"));
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ productIds: ["p1", "p2"], productVersionIds: ["v1"] }));
  });

  it("takes the versions away with a removed product", () => {
    const onChange = vi.fn();
    render(<ProjectDefaultFilters filters={withProduct} onChange={onChange} />);
    fireEvent.click(screen.getByText("remove product"));
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ productIds: [], productVersionIds: [] }));
  });

  it("writes a deployment type and a project state", () => {
    const onChange = vi.fn();
    render(<ProjectDefaultFilters filters={EMPTY_PROJECT_FILTERS} onChange={onChange} />);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: /deployment type/i }));
    fireEvent.click(screen.getByRole("option", { name: "QA" }));
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ deploymentTypes: ["qa"] }));
  });
});
