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
import type { CsmCaseRow } from "@features/csm-cases/types/csmCases";
import { caseCsvHeader, caseCsvRow, caseOptionalCsvCell } from "./caseCsvColumns";
import { defaultCaseOptionalColumns, type CaseOptionalColumnId } from "./caseListColumns";

const fmt = (ts: string | undefined): string => (ts ? `fmt(${ts})` : "");

const ROW = {
  wso2CaseId: "CS0001",
  caseNumber: "42",
  subject: "Login fails",
  projectName: "Project A",
  product: "Asgardeo",
  caseType: "case",
  severity: "S2",
  issueType: "partial_outage",
  assignee: "Agent One",
  createdBy: "Reporter One",
  customer: "Acme",
  escalationLevel: "2",
  createdAt: "created",
  updatedAt: "updated",
  resolvedAt: "resolved",
  closedAt: "",
} as unknown as CsmCaseRow;

describe("case CSV export columns", () => {
  it("follows the chosen optional columns, in the list's order", () => {
    const chosen: CaseOptionalColumnId[] = ["customer", "product", "assignee"];
    expect(caseCsvHeader(chosen)).toEqual([
      "Case ID", "Subject", "Project", "Customer", "Product", "Assignee",
      "State", "Updated", "Created", "Resolved", "Closed",
    ]);
    expect(caseCsvRow(ROW, chosen, "Open", fmt)).toEqual([
      "CS0001/42", "Login fails", "Project A", "Acme", "Asgardeo", "Agent One",
      "Open", "fmt(updated)", "fmt(created)", "fmt(resolved)", "",
    ]);
  });

  it("does not repeat Created when it is a chosen column", () => {
    const chosen: CaseOptionalColumnId[] = ["createdAt", "product"];
    const header = caseCsvHeader(chosen);
    expect(header.filter((h) => h === "Created")).toHaveLength(1);
    expect(header).toEqual(["Case ID", "Subject", "Project", "Created", "Product", "State", "Updated", "Resolved", "Closed"]);
    expect(caseCsvRow(ROW, chosen, "Open", fmt)).toHaveLength(header.length);
  });

  it("keeps header and row the same width for every column choice", () => {
    const all: CaseOptionalColumnId[] = [
      "product", "type", "issueType", "severity", "assignee", "createdBy", "customer", "createdAt", "escalationLevel",
    ];
    const choices: CaseOptionalColumnId[][] = [[], ["product"], defaultCaseOptionalColumns(false), all];
    for (const chosen of choices) {
      expect(caseCsvRow(ROW, chosen, "Open", fmt)).toHaveLength(caseCsvHeader(chosen).length);
    }
  });

  it("writes each optional cell as the list shows it, blank when there is nothing", () => {
    expect(caseOptionalCsvCell("type", ROW, fmt)).toBe("Case");
    expect(caseOptionalCsvCell("issueType", ROW, fmt)).toBe("Partial outage");
    expect(caseOptionalCsvCell("severity", ROW, fmt)).toBe("S2");
    expect(caseOptionalCsvCell("escalationLevel", ROW, fmt)).toBe("EL2");
    const bare = { ...ROW, caseType: undefined, issueType: undefined, escalationLevel: "0" } as unknown as CsmCaseRow;
    expect(caseOptionalCsvCell("type", bare, fmt)).toBe("");
    expect(caseOptionalCsvCell("issueType", bare, fmt)).toBe("");
    expect(caseOptionalCsvCell("escalationLevel", bare, fmt)).toBe("");
  });

  it("uses the list's default columns when the view has no picker", () => {
    expect(defaultCaseOptionalColumns(false)).toEqual(["product", "type", "severity"]);
    expect(defaultCaseOptionalColumns(true)).toEqual(["product"]);
  });
});
