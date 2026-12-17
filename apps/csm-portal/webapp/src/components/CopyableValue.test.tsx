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
import { afterEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import CopyableValue from "@components/CopyableValue";

const ID = "70aa5b28-c8ca-4fc7-9da4-6a9ebfaad99e";

function stubClipboard(writeText: (text: string) => Promise<void>): void {
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("CopyableValue", () => {
  it("shows Not available, and no copy button, when there is no value", () => {
    render(<CopyableValue label="Asgardeo ID" value={undefined} />);
    expect(screen.getByText("Not available")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("treats an empty string as no value", () => {
    render(<CopyableValue label="Asgardeo ID" value="" />);
    expect(screen.getByText("Not available")).toBeInTheDocument();
  });

  it("copies the value and says so", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    stubClipboard(writeText);
    render(<CopyableValue label="Asgardeo ID" value={ID} />);

    expect(screen.getByText(ID)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Copy Asgardeo ID" }));

    await waitFor(() => expect(screen.getByRole("button", { name: "Copied Asgardeo ID" })).toBeInTheDocument());
    expect(writeText).toHaveBeenCalledWith(ID);
  });

  it("says so when the browser refuses the clipboard", async () => {
    stubClipboard(vi.fn().mockRejectedValue(new Error("denied")));
    render(<CopyableValue label="Asgardeo ID" value={ID} />);

    fireEvent.click(screen.getByRole("button", { name: "Copy Asgardeo ID" }));

    await waitFor(() => expect(screen.getByRole("button", { name: "Couldn't copy Asgardeo ID" })).toBeInTheDocument());
  });
});
