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

import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import "@testing-library/jest-dom/vitest";
import { UpdateDetailsDialog } from "@features/updates/pages/CsmUpdatesPage";
import { formatReleasedDate } from "@features/updates/utils/updateReport";
import type { UpdateDescription } from "@features/updates/types/updates";

function description(overrides: Partial<UpdateDescription>): UpdateDescription {
  return {
    updateLevel: 29,
    productName: "wso2am",
    productVersion: "4.7.0",
    channel: "full",
    updateType: "security",
    updateNumber: 20980,
    timestamp: Date.UTC(2026, 10, 4, 12, 0, 0),
    securityAdvisories: [],
    ...overrides,
  };
}

function renderDialog(descriptions: UpdateDescription[]) {
  return render(
    <UpdateDetailsDialog
      open
      onClose={() => {}}
      levelKey="29"
      updateType="security"
      descriptions={descriptions}
    />,
  );
}

describe("UpdateDetailsDialog released date", () => {
  it("shows the released date next to the update number, as the report does", () => {
    const desc = description({});
    renderDialog([desc]);

    const released = screen.getByTestId("update-released-20980");
    expect(released).toHaveTextContent(`Released: ${formatReleasedDate(desc.timestamp)}`);
    expect(formatReleasedDate(desc.timestamp)).not.toBe("—");
  });

  it("shows each update number's own date when a level holds several", () => {
    const first = description({ updateNumber: 20980, timestamp: Date.UTC(2026, 10, 4, 12) });
    const second = description({ updateNumber: 21307, timestamp: Date.UTC(2026, 11, 1, 12) });
    renderDialog([first, second]);

    expect(screen.getByTestId("update-released-20980")).toHaveTextContent(
      formatReleasedDate(first.timestamp),
    );
    expect(screen.getByTestId("update-released-21307")).toHaveTextContent(
      formatReleasedDate(second.timestamp),
    );
  });

  it("shows a dash when the update carries no timestamp", () => {
    renderDialog([description({ timestamp: 0 })]);

    const released = screen.getByTestId("update-released-20980");
    expect(within(released).getByText("Released: —")).toBeInTheDocument();
  });
});

describe("formatReleasedDate", () => {
  it("returns a dash for a missing or invalid timestamp", () => {
    expect(formatReleasedDate(0)).toBe("—");
    expect(formatReleasedDate(-1)).toBe("—");
    expect(formatReleasedDate(Number.NaN)).toBe("—");
  });

  it("formats a valid timestamp as a day, month and year", () => {
    // Local noon, so the day is the 4th in every time zone the tests may run in.
    const text = formatReleasedDate(new Date(2026, 10, 4, 12).getTime());
    expect(text).toMatch(/2026/);
    expect(text).toMatch(/04/);
  });
});
