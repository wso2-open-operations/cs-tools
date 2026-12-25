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

import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import CopyButton from "./CopyButton";

describe("CopyButton", () => {
  let resolveWrite: (() => void) | null;
  beforeEach(() => {
    resolveWrite = null;
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText: vi.fn(() => new Promise<void>((r) => (resolveWrite = r))) },
      configurable: true,
    });
  });
  afterEach(() => vi.restoreAllMocks());

  it("says Copied, then returns to its label when the text changes", async () => {
    const { rerender } = render(<CopyButton label="Copy output" text="one" />);
    fireEvent.click(screen.getByRole("button", { name: "Copy output" }));
    await act(async () => resolveWrite?.());
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
    rerender(<CopyButton label="Copy output" text="two" />);
    expect(screen.getByRole("button", { name: "Copy output" })).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("");
  });

  it("ignores a copy that finishes after the text has changed", async () => {
    const { rerender } = render(<CopyButton label="Copy output" text="one" />);
    fireEvent.click(screen.getByRole("button", { name: "Copy output" }));
    rerender(<CopyButton label="Copy output" text="two" />);
    await act(async () => resolveWrite?.());
    expect(screen.getByRole("button", { name: "Copy output" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copied" })).not.toBeInTheDocument();
  });

  it("does not show Copied again when the text goes A to B and back to A", async () => {
    const { rerender } = render(<CopyButton label="Copy output" text="A" />);
    fireEvent.click(screen.getByRole("button", { name: "Copy output" }));
    await act(async () => resolveWrite?.());
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
    rerender(<CopyButton label="Copy output" text="B" />);
    rerender(<CopyButton label="Copy output" text="A" />);
    expect(screen.getByRole("button", { name: "Copy output" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copied" })).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("");
  });
});
