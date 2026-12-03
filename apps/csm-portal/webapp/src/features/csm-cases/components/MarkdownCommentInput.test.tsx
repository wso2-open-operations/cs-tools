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

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { $createTextNode, $getRoot, $isElementNode, type LexicalEditor } from "lexical";
import { beforeAll, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { MarkdownCommentInput } from "@features/csm-cases/components/MarkdownCommentInput";

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ warn: vi.fn(), error: vi.fn(), info: vi.fn(), debug: vi.fn() }),
}));

vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn(), clearError: vi.fn(), showErrorBanner: vi.fn() }),
}));

beforeAll(() => {
  if (!Range.prototype.getBoundingClientRect) {
    Range.prototype.getBoundingClientRect = () =>
      ({ x: 0, y: 0, width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0 }) as DOMRect;
  }
  if (!Range.prototype.getClientRects) {
    Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
  }
});

function Harness({
  initial = "",
  initialSource = false,
  onSubmit = vi.fn(),
  onValue,
  ...rest
}: {
  initial?: string;
  initialSource?: boolean;
  onSubmit?: (md: string) => void;
  onValue?: (md: string) => void;
  error?: string | null;
  maxChars?: number;
}) {
  const [value, setValue] = useState(initial);
  const [source, setSource] = useState(initialSource);
  return (
    <MarkdownCommentInput
      value={value}
      onChange={(v) => {
        setValue(v);
        onValue?.(v);
      }}
      sourceMode={source}
      onSourceModeChange={setSource}
      onSubmit={onSubmit}
      {...rest}
    />
  );
}

describe("MarkdownCommentInput", () => {
  it("disables Send when the text is blank", () => {
    render(<Harness initial="   " initialSource />);
    expect(screen.getByRole("button", { name: "Send to GitHub" })).toBeDisabled();
  });

  it("calls onSubmit with the trimmed Markdown when Send is clicked", () => {
    const onSubmit = vi.fn();
    render(<Harness initial={"  hello **there**  "} initialSource onSubmit={onSubmit} />);
    fireEvent.click(screen.getByRole("button", { name: "Send to GitHub" }));
    expect(onSubmit).toHaveBeenCalledWith("hello **there**");
  });

  it.each([
    ["Ctrl", { ctrlKey: true }],
    ["Meta", { metaKey: true }],
  ])("%s+Enter in the source textarea submits", (_n, mods) => {
    const onSubmit = vi.fn();
    render(<Harness initial="to send" initialSource onSubmit={onSubmit} />);
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Markdown source" }), { key: "Enter", ...mods });
    expect(onSubmit).toHaveBeenCalledWith("to send");
  });

  it("a plain Enter in the source textarea does not submit", () => {
    const onSubmit = vi.fn();
    render(<Harness initial="to send" initialSource onSubmit={onSubmit} />);
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Markdown source" }), { key: "Enter" });
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("refuses text over the cap, with a message and a disabled Send", () => {
    const onSubmit = vi.fn();
    render(<Harness initial={"x".repeat(12)} initialSource maxChars={10} onSubmit={onSubmit} />);
    expect(screen.getByText("Comments are limited to 10 characters (12 now).")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send to GitHub" })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Markdown source" }), { key: "Enter", ctrlKey: true });
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("shows the error prop with role alert", () => {
    render(<Harness initial="x" initialSource error="GitHub said no" />);
    expect(screen.getByRole("alert")).toHaveTextContent("GitHub said no");
  });

  it("shows the hint, submit label and Sending state", () => {
    const { rerender } = render(
      <MarkdownCommentInput value="x" onChange={vi.fn()} sourceMode onSourceModeChange={vi.fn()} onSubmit={vi.fn()} />,
    );
    expect(screen.getByText("Ctrl/Cmd + Enter to send")).toBeInTheDocument();
    rerender(
      <MarkdownCommentInput
        value="x"
        onChange={vi.fn()}
        sourceMode
        onSourceModeChange={vi.fn()}
        onSubmit={vi.fn()}
        submitting
      />,
    );
    expect(screen.getByRole("button", { name: "Sending…" })).toBeDisabled();
  });

  it("round-trips edits made in Markdown source back into the rich editor", async () => {
    const seen = vi.fn();
    render(<Harness initial="**bold**" onValue={seen} />);
    await waitFor(() => expect(seen).toHaveBeenCalled());

    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
    const area = screen.getByRole("textbox", { name: "Markdown source" });
    expect(area).toHaveValue("**bold**");

    const next = "- item\n\n[link](https://example.com)";
    fireEvent.change(area, { target: { value: next } });
    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));

    await waitFor(() => {
      expect(screen.getByTestId("case-description-editor").querySelector("li")).not.toBeNull();
      expect(screen.getByTestId("case-description-editor").querySelector("a")).not.toBeNull();
    });
    expect(seen.mock.calls[seen.mock.calls.length - 1]?.[0]).toBe(next);
  });

  it("captions the rich editor with the discussion hint and the source mode with the source hint", () => {
    render(<Harness initial="x" />);
    expect(screen.getAllByText("Comment on the GitHub discussion…").length).toBeGreaterThanOrEqual(1);
    expect(screen.queryByText("Markdown source — edit the raw Markdown directly.")).toBeNull();
    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
    expect(screen.getByText("Markdown source — edit the raw Markdown directly.")).toBeInTheDocument();
    expect(screen.queryByText("Comment on the GitHub discussion…")).toBeNull();
  });

  it.each(["a\nb", "a\n\nb"])("round-trips %j through the Markdown source toggle", async (md) => {
    const seen = vi.fn();
    render(<Harness initial={md} onValue={seen} />);
    await waitFor(() => expect(seen).toHaveBeenCalled());
    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
    expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue(md);
    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
    await waitFor(() => expect(screen.getByTestId("case-description-editor")).toBeInTheDocument());
    await waitFor(() => expect(seen.mock.calls[seen.mock.calls.length - 1]?.[0]).toBe(md));
  });

  it("keeps the Markdown source as the value after switching back until the user edits", async () => {
    const seen = vi.fn();
    render(<Harness initial="x" onValue={seen} />);
    await waitFor(() => expect(seen).toHaveBeenCalled());

    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
    const source = "<details>\n<summary>More</summary>\n\nhidden\n</details>\n\n- [ ] task\n  - nested";
    fireEvent.change(screen.getByRole("textbox", { name: "Markdown source" }), { target: { value: source } });
    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));

    const editorEl = await screen.findByTestId("case-description-editor");
    await waitFor(() => expect(editorEl.textContent).toContain("task"));
    const callsAfterSwitch = seen.mock.calls.length;
    expect(seen.mock.calls[callsAfterSwitch - 1]?.[0]).toBe(source);

    // Focus/selection alone is not an edit.
    const lexical = (editorEl as HTMLElement & { __lexicalEditor: LexicalEditor }).__lexicalEditor;
    await act(async () => {
      lexical.update(() => {
        $getRoot().selectEnd();
      });
    });
    expect(seen.mock.calls.length).toBe(callsAfterSwitch);
    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
    expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue(source);
    fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));

    // A real content edit in rich mode propagates.
    const editorEl2 = await screen.findByTestId("case-description-editor");
    await waitFor(() => expect(editorEl2.textContent).toContain("task"));
    const lexical2 = (editorEl2 as HTMLElement & { __lexicalEditor: LexicalEditor }).__lexicalEditor;
    await act(async () => {
      lexical2.update(() => {
        const last = $getRoot().getLastChild();
        if ($isElementNode(last)) last.append($createTextNode(" edited"));
      });
    });
    await waitFor(() => expect(seen.mock.calls.length).toBeGreaterThan(callsAfterSwitch));
    const latest = seen.mock.calls[seen.mock.calls.length - 1]?.[0] as string;
    expect(latest).not.toBe(source);
    expect(latest).toContain("edited");
  });

  it("has no internal-note switch and no underline, attach or image controls", () => {
    render(<Harness initial="x" />);
    expect(screen.queryByText("Internal note")).toBeNull();
    for (const name of ["Underline", "Attach File", "Upload Image"]) {
      expect(screen.queryByRole("button", { name }), name).toBeNull();
    }
  });

  it("toggles the maximize button label", () => {
    render(<Harness initial="x" initialSource />);
    fireEvent.click(screen.getByRole("button", { name: "Maximize comment editor" }));
    expect(screen.getByRole("button", { name: "Collapse comment editor" })).toBeInTheDocument();
  });
});
