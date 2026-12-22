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
import { UpdateLevelsTable } from "@features/updates/pages/CsmUpdatesPage";
import { formatReleasedDate, levelReleasedTimestamp } from "@features/updates/utils/updateReport";
import type { UpdateDescription, UpdateLevelGroup } from "@features/updates/types/updates";

// Local noon, so each day is the same in every time zone the tests may run in.
const NOV_04 = new Date(2026, 10, 4, 12).getTime();
const NOV_06 = new Date(2026, 10, 6, 12).getTime();
const OCT_20 = new Date(2026, 9, 20, 12).getTime();

function description(overrides: Partial<UpdateDescription>): UpdateDescription {
  return {
    updateLevel: 29,
    productName: "wso2am",
    productVersion: "4.7.0",
    channel: "full",
    updateType: "security",
    updateNumber: 20980,
    timestamp: NOV_04,
    securityAdvisories: [],
    ...overrides,
  };
}

function group(descriptions: UpdateDescription[], updateType = "security"): UpdateLevelGroup {
  return { updateType, updateDescriptionLevels: descriptions };
}

function renderTable(entries: [string, UpdateLevelGroup][], onView = vi.fn()) {
  render(<UpdateLevelsTable entries={entries} onView={onView} />);
  return onView;
}

describe("UpdateLevelsTable", () => {
  it("has a Released column", () => {
    renderTable([["29", group([description({})])]]);
    expect(screen.getByRole("columnheader", { name: "Released" })).toBeInTheDocument();
  });

  it("shows the date of the latest update number in each level", () => {
    renderTable([
      ["28", group([description({ updateLevel: 28, updateNumber: 20850, timestamp: OCT_20 })])],
      [
        "29",
        group([
          description({ updateNumber: 20980, timestamp: NOV_04 }),
          description({ updateNumber: 21307, timestamp: NOV_06 }),
        ]),
      ],
    ]);

    expect(screen.getByTestId("level-released-28")).toHaveTextContent(formatReleasedDate(OCT_20));
    expect(screen.getByTestId("level-released-29")).toHaveTextContent(formatReleasedDate(NOV_06));
  });

  it("uses the latest date even when the service lists it first", () => {
    renderTable([
      [
        "29",
        group([
          description({ updateNumber: 21307, timestamp: NOV_06 }),
          description({ updateNumber: 20980, timestamp: NOV_04 }),
        ]),
      ],
    ]);

    expect(screen.getByTestId("level-released-29")).toHaveTextContent(formatReleasedDate(NOV_06));
  });

  it("shows a dash when no update number in the level has a date", () => {
    renderTable([["30", group([description({ updateLevel: 30, updateNumber: 21400, timestamp: 0 })])]]);
    expect(screen.getByTestId("level-released-30")).toHaveTextContent("—");
  });

  it("keeps the level in the first cell and opens the level on View", () => {
    const onView = renderTable([["29", group([description({})])]]);
    const row = screen.getAllByRole("row")[1];
    expect(within(row).getAllByRole("cell")[0]).toHaveTextContent("29");

    fireEvent.click(within(row).getByRole("button", { name: "View" }));
    expect(onView).toHaveBeenCalledWith("29");
  });
});

describe("levelReleasedTimestamp", () => {
  it("returns the latest timestamp of the level's update numbers", () => {
    expect(
      levelReleasedTimestamp([description({ timestamp: NOV_04 }), description({ timestamp: NOV_06 })]),
    ).toBe(NOV_06);
  });

  it("ignores missing or invalid timestamps", () => {
    expect(
      levelReleasedTimestamp([
        description({ timestamp: 0 }),
        description({ timestamp: Number.NaN }),
        description({ timestamp: -1 }),
        description({ timestamp: NOV_04 }),
      ]),
    ).toBe(NOV_04);
  });

  it("returns 0 when nothing has a date, which formats as a dash", () => {
    expect(levelReleasedTimestamp([])).toBe(0);
    expect(levelReleasedTimestamp([description({ timestamp: 0 })])).toBe(0);
    expect(formatReleasedDate(levelReleasedTimestamp([]))).toBe("—");
  });
});
