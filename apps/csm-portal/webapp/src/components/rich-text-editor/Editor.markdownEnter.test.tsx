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

import { render, screen, act, waitFor } from "@testing-library/react";
import { beforeAll, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { $getRoot, $getSelection, $isRangeSelection, type LexicalEditor } from "lexical";
import Editor from "./Editor";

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

const getEditable = () => screen.getByTestId("case-description-editor");
const getLexical = () => (getEditable() as HTMLElement & { __lexicalEditor: LexicalEditor }).__lexicalEditor;

function pressEnter(init: KeyboardEventInit = {}): KeyboardEvent {
  const event = new KeyboardEvent("keydown", {
    key: "Enter",
    code: "Enter",
    keyCode: 13,
    bubbles: true,
    cancelable: true,
    ...init,
  } as KeyboardEventInit);
  act(() => {
    getEditable().dispatchEvent(event);
  });
  return event;
}

function type(text: string): void {
  act(() => {
    getLexical().update(
      () => {
        let sel = $getSelection();
        if (!$isRangeSelection(sel)) {
          $getRoot().selectEnd();
          sel = $getSelection();
        }
        if ($isRangeSelection(sel)) sel.insertText(text);
      },
      { discrete: true },
    );
  });
}

function caretToEnd(): void {
  act(() => {
    getLexical().update(() => $getRoot().selectEnd(), { discrete: true });
  });
}

function setup(props: Partial<React.ComponentProps<typeof Editor>> = {}, value?: string) {
  const onChange = vi.fn();
  render(<Editor format="markdown" showToolbar={false} value={value} onChange={onChange} {...props} />);
  const md = () => onChange.mock.calls.at(-1)?.[0] as string;
  return { onChange, md };
}

describe("Editor markdown mode Enter", () => {
  it("Enter inserts a line break inside the paragraph (single newline)", async () => {
    const { md } = setup();
    type("a");
    const ev = pressEnter();
    expect(ev.defaultPrevented).toBe(true);
    type("b");
    await waitFor(() => expect(md()).toBe("a\nb"));
    expect(getEditable().querySelectorAll("p")).toHaveLength(1);
  });

  it("Enter on an empty line starts a new paragraph", async () => {
    const { md } = setup();
    type("a");
    pressEnter();
    pressEnter();
    type("b");
    await waitFor(() => expect(md()).toBe("a\n\nb"));
    expect(getEditable().querySelectorAll("p")).toHaveLength(2);
  });

  it("Enter on an empty line between two lines splits into two paragraphs without a blank first line", async () => {
    const { md } = setup();
    type("a");
    pressEnter();
    pressEnter({ shiftKey: true });
    type("b");
    // Paragraph is now a<br><br>b; put the caret on the empty middle line (element offset 2).
    act(() => {
      getLexical().update(
        () => {
          const p = $getRoot().getFirstChild();
          if (p && "select" in p) (p as unknown as { select: (a: number, f: number) => void }).select(2, 2);
        },
        { discrete: true },
      );
    });
    pressEnter();
    await waitFor(() => expect(md()).toBe("a\n\nb"));
    expect(getEditable().querySelectorAll("p")).toHaveLength(2);
    expect(getEditable().querySelectorAll("br")).toHaveLength(0);
  });

  it("keeps Lexical's Enter in lists", async () => {
    const { md } = setup({}, "- item1");
    await waitFor(() => expect(md()).toBe("- item1"));
    caretToEnd();
    pressEnter();
    type("item2");
    await waitFor(() => expect(md()).toBe("- item1\n- item2"));
    pressEnter();
    pressEnter();
    type("after");
    await waitFor(() => expect(md()).toBe("- item1\n- item2\n\nafter"));
  });

  it("Shift+Enter still inserts a line break", async () => {
    const { md } = setup();
    type("a");
    pressEnter({ shiftKey: true });
    type("b");
    await waitFor(() => expect(md()).toBe("a\nb"));
  });

  it("Ctrl+Enter still submits", () => {
    const onSubmitKeyDown = vi.fn();
    setup({ onSubmitKeyDown, enterToSubmit: false });
    type("a");
    pressEnter({ ctrlKey: true });
    expect(onSubmitKeyDown).toHaveBeenCalled();
  });

  it("imports and exports a single newline as one paragraph with a <br>", async () => {
    const { md } = setup({}, "a\nb");
    await waitFor(() => expect(md()).toBe("a\nb"));
    expect(getEditable().querySelectorAll("p")).toHaveLength(1);
    expect(getEditable().querySelectorAll("p br")).toHaveLength(1);
  });

  it("imports and exports a blank line as two paragraphs", async () => {
    const { md } = setup({}, "a\n\nb");
    await waitFor(() => expect(md()).toBe("a\n\nb"));
    expect(getEditable().querySelectorAll("p")).toHaveLength(2);
  });

  it("HTML mode Enter still starts a new paragraph", async () => {
    const onChange = vi.fn();
    render(<Editor showToolbar={false} value="<p>Hi</p>" onChange={onChange} />);
    act(() => {
      getLexical().update(() => $getRoot().selectEnd(), { discrete: true });
    });
    pressEnter();
    await waitFor(() => expect((onChange.mock.calls.at(-1)?.[0] as string).match(/<p/g)?.length).toBe(2));
  });
});
