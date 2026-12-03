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
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import OriginatingCaseIcon from "./OriginatingCaseIcon";

describe("OriginatingCaseIcon", () => {
  it("is a named, focusable icon whose tooltip says 'Created from this case'", async () => {
    render(<OriginatingCaseIcon />);
    const icon = screen.getByRole("img", { name: "Created from this case" });
    expect(icon).toHaveAttribute("tabindex", "0");
    act(() => icon.focus());
    expect(icon).toHaveFocus();
    // MUI shows the tooltip on keyboard (focus-visible) focus, which jsdom does not model; hover opens the same one.
    fireEvent.mouseOver(icon);
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Created from this case");
  });

  it("does not let a click or key reach a clickable row", () => {
    const onClick = vi.fn();
    const onKeyDown = vi.fn();
    render(
      <div onClick={onClick} onKeyDown={onKeyDown}>
        <OriginatingCaseIcon />
      </div>,
    );
    const icon = screen.getByRole("img", { name: "Created from this case" });
    fireEvent.click(icon);
    fireEvent.keyDown(icon, { key: "Enter" });
    expect(onClick).not.toHaveBeenCalled();
    expect(onKeyDown).not.toHaveBeenCalled();
  });
});
