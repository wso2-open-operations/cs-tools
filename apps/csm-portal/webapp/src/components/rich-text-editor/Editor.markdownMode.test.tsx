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
import { describe, expect, it, vi, beforeAll } from "vitest";
import "@testing-library/jest-dom/vitest";
import { useState } from "react";
import { $createParagraphNode, $createTextNode, $getRoot, $getSelection, $isRangeSelection, FORMAT_TEXT_COMMAND, type LexicalEditor } from "lexical";
import { $createTableCellNode, $createTableNode, $createTableRowNode, TableCellHeaderStates } from "@lexical/table";
import { $createListItemNode, $createListNode } from "@lexical/list";
import { $createLinkNode } from "@lexical/link";
import { $createCodeNode } from "@lexical/code";
import Editor from "./Editor";
import { markdownToHtmlGitHub } from "@utils/renderMarkdown";
import { sanitizeGitHubHtml } from "@utils/sanitizeGitHubHtml";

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

const MD = [
  "## Heading",
  "",
  "A paragraph with **bold** and _italic_ and ~~strike~~ and `code` and a [link](https://example.com).",
  "",
  "- first",
  "- second",
  "",
  "1. one",
  "2. two",
  "",
  "> a quote",
  "",
  "```",
  "const a = 1;",
  "```",
].join("\n");

const EXPECTED = [
  "## Heading",
  "",
  "A paragraph with **bold** and *italic* and ~~strike~~ and `code` and a [link](https://example.com).",
  "",
  "- first",
  "- second",
  "",
  "1. one",
  "2. two",
  "",
  "> a quote",
  "",
  "```",
  "const a = 1;",
  "```",
].join("\n");

const getLexical = () =>
  (screen.getByTestId("case-description-editor") as HTMLElement & { __lexicalEditor: LexicalEditor }).__lexicalEditor;

const lastCall = (spy: ReturnType<typeof vi.fn>): string => spy.mock.calls[spy.mock.calls.length - 1]?.[0] as string;

describe("Editor format=markdown", () => {
  it("round-trips GitHub Markdown and is idempotent", async () => {
    const spy = vi.fn();
    const { unmount } = render(<Editor format="markdown" value={MD} onChange={spy} />);
    await waitFor(() => expect(spy).toHaveBeenCalled());
    const out = lastCall(spy);
    expect(out).toBe(EXPECTED);
    expect(out).toContain("**bold**");
    expect(out).toContain("- first");
    expect(out).toContain("1. one");
    expect(out).toContain("[link](https://example.com)");
    expect(out).toContain("```");
    unmount();

    const again = vi.fn();
    render(<Editor format="markdown" value={out} onChange={again} />);
    await waitFor(() => expect(again).toHaveBeenCalled());
    expect(lastCall(again)).toBe(out);
  });

  it("keeps a single newline inside a paragraph stable across import and export", async () => {
    const spy = vi.fn();
    render(<Editor format="markdown" value={"line one\nline two"} onChange={spy} />);
    await waitFor(() => expect(spy).toHaveBeenCalled());
    expect(JSON.stringify(lastCall(spy))).toBe(JSON.stringify("line one\nline two"));
  });

  it("exports content built programmatically", async () => {
    const spy = vi.fn();
    render(<Editor format="markdown" onChange={spy} />);
    const editor = getLexical();
    act(() => {
      editor.update(() => {
        const root = $getRoot();
        root.clear();
        const p = $createParagraphNode();
        const bold = $createTextNode("bold");
        bold.toggleFormat("bold");
        p.append($createTextNode("a "), bold);
        const list = $createListNode("bullet");
        const li = $createListItemNode();
        li.append($createTextNode("item"));
        list.append(li);
        const p2 = $createParagraphNode();
        const link = $createLinkNode("https://example.com");
        link.append($createTextNode("site"));
        p2.append(link);
        const code = $createCodeNode();
        code.append($createTextNode("x = 1"));
        root.append(p, list, p2, code);
      });
    });
    await waitFor(() => expect(lastCall(spy)).toContain("```"));
    const out = lastCall(spy);
    expect(out).toContain("a **bold**");
    expect(out).toContain("- item");
    expect(out).toContain("[site](https://example.com)");
    expect(out).toContain("```\nx = 1\n```");
  });

  it("escapes literal '<' and entity-looking '&' in typed text so it survives GitHub rendering", async () => {
    const spy = vi.fn();
    const { unmount } = render(<Editor format="markdown" onChange={spy} />);
    act(() => {
      getLexical().update(() => {
        const root = $getRoot();
        root.clear();
        const p = $createParagraphNode();
        const code = $createTextNode("<code>");
        code.toggleFormat("code");
        p.append($createTextNode("set <property>, returns List<String> &amp; done "), code);
        const block = $createCodeNode();
        block.append($createTextNode("<xml>&amp;</xml>"));
        root.append(p, block);
      });
    });
    await waitFor(() => expect(lastCall(spy)).toContain("&#60;property>"));
    const out = lastCall(spy);
    expect(out).toContain("List&#60;String>");
    expect(out).toContain("&#38;amp;");
    expect(out).toContain("`<code>`");
    expect(out).toContain("<xml>&amp;</xml>");
    const div = document.createElement("div");
    div.innerHTML = sanitizeGitHubHtml(markdownToHtmlGitHub(out));
    expect(div.textContent).toContain("set <property>, returns List<String> &amp; done");
    unmount();

    const again = vi.fn();
    render(<Editor format="markdown" value={out} onChange={again} />);
    await waitFor(() => expect(again).toHaveBeenCalled());
    expect(lastCall(again)).toBe(out);
    expect(getLexical().getEditorState().read(() => $getRoot().getTextContent())).toContain("<property>");
  });

  it("does not escape inside a bare URL", async () => {
    const spy = vi.fn();
    render(<Editor format="markdown" onChange={spy} />);
    act(() => {
      getLexical().update(() => {
        const root = $getRoot();
        root.clear();
        const p = $createParagraphNode();
        p.append($createTextNode("see https://docs.example.com/a_b_c/page and snake_case"));
        root.append(p);
      });
    });
    await waitFor(() => expect(lastCall(spy)).toContain("snake"));
    expect(lastCall(spy)).toBe("see https://docs.example.com/a_b_c/page and snake\\_case");
  });

  it("composes '<' escaping with bare URL handling in one text node", async () => {
    const spy = vi.fn();
    render(<Editor format="markdown" onChange={spy} />);
    act(() => {
      getLexical().update(() => {
        const root = $getRoot();
        root.clear();
        const p = $createParagraphNode();
        p.append($createTextNode("<tag> https://x.test/a_b_c snake_case"));
        root.append(p);
      });
    });
    await waitFor(() => expect(lastCall(spy)).toContain("snake"));
    expect(lastCall(spy)).toBe("&#60;tag> https://x.test/a_b_c snake\\_case");
  });

  it("keeps a bare URL stable on import and export (source to rich toggle)", async () => {
    const spy = vi.fn();
    render(<Editor format="markdown" value="https://docs.example.com/a_b_c/page" onChange={spy} />);
    await waitFor(() => expect(spy).toHaveBeenCalled());
    expect(lastCall(spy)).toBe("https://docs.example.com/a_b_c/page");
  });

  it("keeps a bold bare URL unescaped", async () => {
    const spy = vi.fn();
    render(<Editor format="markdown" onChange={spy} />);
    act(() => {
      getLexical().update(() => {
        const root = $getRoot();
        root.clear();
        const p = $createParagraphNode();
        const t = $createTextNode("https://x.test/a_b");
        t.toggleFormat("bold");
        p.append(t);
        root.append(p);
      });
    });
    await waitFor(() => expect(lastCall(spy)).toContain("x.test"));
    expect(lastCall(spy)).toBe("**https://x.test/a_b**");
  });

  it("shows only Markdown-expressible toolbar controls", () => {
    render(<Editor format="markdown" onImageUpload={vi.fn()} onAttachmentClick={vi.fn()} />);
    for (const name of [
      "Underline", "Align Left", "Align Center", "Align Right", "Justify", "Indent", "Outdent", "Upload Image", "Attach File",
    ]) {
      expect(screen.queryByRole("button", { name }), name).toBeNull();
    }
    for (const name of [
      "Bold", "Italic", "Strikethrough", "Bullet List", "Numbered List", "Link", "Inline Code", "Code Block",
    ]) {
      expect(screen.getByRole("button", { name }), name).toBeInTheDocument();
    }
    const select = screen.getByRole("combobox", { name: "Font variant" }) as HTMLSelectElement;
    expect(Array.from(select.options).map((o) => o.textContent)).toEqual([
      "Heading 1", "Heading 2", "Heading 3", "Heading 4", "Heading 5", "Heading 6", "Paragraph", "Quote",
    ]);
  });

  it("keeps the full toolbar by default", () => {
    render(<Editor onImageUpload={vi.fn()} onAttachmentClick={vi.fn()} />);
    for (const name of ["Underline", "Align Left", "Indent", "Upload Image", "Attach File"]) {
      expect(screen.getByRole("button", { name }), name).toBeInTheDocument();
    }
  });

  it("keeps typed text in order when a controlled parent feeds the value back", async () => {
    const Controlled = () => {
      const [v, setV] = useState("");
      return (
        <>
          <Editor format="markdown" value={v} onChange={setV} />
          <output data-testid="controlled-value">{v}</output>
        </>
      );
    };
    render(<Controlled />);
    const editor = getLexical();
    for (const ch of "Hello") {
      await act(async () => {
        editor.update(() => {
          let sel = $getSelection();
          if (!$isRangeSelection(sel)) {
            $getRoot().selectEnd();
            sel = $getSelection();
          }
          if ($isRangeSelection(sel)) sel.insertText(ch);
        });
        await new Promise((r) => setTimeout(r, 20));
      });
    }
    expect(editor.getEditorState().read(() => $getRoot().getTextContent())).toBe("Hello");
    expect(screen.getByTestId("controlled-value")).toHaveTextContent("Hello");
  });

  it("exports a table as a GFM table", async () => {
    const spy = vi.fn();
    render(<Editor format="markdown" onChange={spy} />);
    const editor = getLexical();
    act(() => {
      editor.update(() => {
        const cell = (text: string, header: boolean) => {
          const c = $createTableCellNode(header ? TableCellHeaderStates.ROW : TableCellHeaderStates.NO_STATUS);
          const p = $createParagraphNode();
          p.append($createTextNode(text));
          c.append(p);
          return c;
        };
        const table = $createTableNode();
        const r1 = $createTableRowNode();
        r1.append(cell("Col1", true), cell("Col2", true));
        const r2 = $createTableRowNode();
        r2.append(cell("v1", false), cell("v2", false));
        table.append(r1, r2);
        $getRoot().clear();
        $getRoot().append(table);
      });
    });
    await waitFor(() => expect(lastCall(spy)).toContain("| Col1 | Col2 |"));
    const out = lastCall(spy);
    expect(out).toContain("| --- | --- |");
    expect(out).toContain("| v1 | v2 |");
  });

  it("swallows underline in Markdown mode but not in default mode", () => {
    const { unmount } = render(<Editor format="markdown" />);
    let handled = false;
    act(() => {
      handled = getLexical().dispatchCommand(FORMAT_TEXT_COMMAND, "underline");
    });
    expect(handled).toBe(true);
    act(() => {
      handled = getLexical().dispatchCommand(FORMAT_TEXT_COMMAND, "highlight");
    });
    expect(handled).toBe(true);
    act(() => {
      handled = getLexical().dispatchCommand(FORMAT_TEXT_COMMAND, "bold");
    });
    expect(handled).toBe(false);
    unmount();

    render(<Editor />);
    act(() => {
      handled = getLexical().dispatchCommand(FORMAT_TEXT_COMMAND, "underline");
    });
    expect(handled).toBe(false);
  });
});
