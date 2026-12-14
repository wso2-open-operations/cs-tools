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
import { describe, expect, it } from "vitest";
import "@testing-library/jest-dom/vitest";
import { useState, type JSX } from "react";
import OperationsAdvancedFilters from "@features/csm-operations/components/OperationsAdvancedFilters";
import type { OperationsAdvancedField } from "@features/csm-operations/utils/operationsAdvancedFields";

interface Filters {
  inIds: string[];
  notInIds: string[];
}

const PROJECT_ID = "00000000-0000-0000-0000-000000000000";

/**
 * Stands in for the async pickers: it learns a value's name only when the user
 * picks it, and, like them, keeps that name in its own state. Its option list
 * never contains the selected id, as with a server-searched list.
 */
function CachingPicker({
  values,
  onChange,
}: {
  values: string[];
  onChange: (next: string[]) => void;
}): JSX.Element {
  const [names, setNames] = useState<Record<string, string>>({});
  return (
    <div>
      <button
        type="button"
        onClick={() => {
          setNames({ [PROJECT_ID]: "Acme Corp" });
          onChange([PROJECT_ID]);
        }}
      >
        Pick Acme Corp
      </button>
      <span data-testid="selected">{values.map((v) => names[v] ?? v).join(", ")}</span>
    </div>
  );
}

const fields: OperationsAdvancedField<Filters>[] = [
  {
    key: "project",
    label: "Project",
    ops: [
      { op: "in", label: "is one of" },
      { op: "notIn", label: "is not one of" },
    ],
    read: (f) => [
      { op: "in", values: f.inIds },
      { op: "notIn", values: f.notInIds },
    ],
    write: (f, op, values) => (op === "in" ? { ...f, inIds: values } : { ...f, notInIds: values }),
    renderValue: ({ values, onChange }) => <CachingPicker values={values} onChange={onChange} />,
  },
];

function Harness(): JSX.Element {
  const [filters, setFilters] = useState<Filters>({ inIds: [], notInIds: [] });
  return (
    <OperationsAdvancedFilters idPrefix="t" fields={fields} filters={filters} onChange={setFilters} />
  );
}

describe("OperationsAdvancedFilters", () => {
  it("keeps showing the name of a value picked on a new row, not its id", () => {
    render(<Harness />);
    fireEvent.click(screen.getByRole("button", { name: "Add filter" }));
    fireEvent.click(screen.getByRole("button", { name: "Pick Acme Corp" }));

    expect(screen.getByTestId("selected")).toHaveTextContent("Acme Corp");
    expect(screen.getByTestId("selected")).not.toHaveTextContent(PROJECT_ID);
  });

  it("keeps showing the name when the operator of a row is changed", () => {
    render(<Harness />);
    fireEvent.click(screen.getByRole("button", { name: "Add filter" }));
    fireEvent.click(screen.getByRole("button", { name: "Pick Acme Corp" }));
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Operator" }));
    fireEvent.click(screen.getByRole("option", { name: "is not one of" }));

    expect(screen.getByTestId("selected")).toHaveTextContent("Acme Corp");
    expect(screen.getByTestId("selected")).not.toHaveTextContent(PROJECT_ID);
  });

  it("keeps showing the name of a value picked on the second of two identical new rows", () => {
    render(<Harness />);
    fireEvent.click(screen.getByRole("button", { name: "Add filter" }));
    fireEvent.click(screen.getByRole("button", { name: "Add filter" }));
    fireEvent.click(screen.getAllByRole("button", { name: "Pick Acme Corp" })[1]);

    const shown = screen.getAllByTestId("selected").map((el) => el.textContent);
    expect(shown).toContain("Acme Corp");
    expect(shown).not.toContain(PROJECT_ID);
  });
});
