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

import { act, render, waitFor } from "@testing-library/react";
import { $getRoot, FORMAT_ELEMENT_COMMAND, type ElementFormatType, type LexicalEditor } from "lexical";
import { describe, expect, it, vi } from "vitest";
import Editor from "@components/rich-text-editor/Editor";
import { sanitizeRichTextHtml } from "@utils/sanitizeHtml";

vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn(), clearError: vi.fn(), showErrorBanner: vi.fn() }),
}));
vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ warn: vi.fn(), error: vi.fn(), info: vi.fn(), debug: vi.fn() }),
}));

/** The toolbar's alignment command, the editor's real export, then the display sanitiser. */
describe("alignment set in the editor survives display sanitising", () => {
  it.each<ElementFormatType>(["left", "center", "right", "justify"])("%s", async (format) => {
    const emitted: string[] = [];
    const { container } = render(
      <Editor
        value="<p>p</p><h2>h</h2><blockquote>q</blockquote><ul><li>a<ul><li>n</li></ul></li></ul>"
        onChange={(html) => emitted.push(html)}
      />,
    );
    await waitFor(() => expect(emitted.length).toBeGreaterThan(0));
    const editor = (
      container.querySelector('[contenteditable="true"]') as unknown as { __lexicalEditor: LexicalEditor }
    ).__lexicalEditor;

    await act(async () => {
      editor.update(
        () => {
          const texts = $getRoot().getAllTextNodes();
          const last = texts[texts.length - 1];
          const selection = $getRoot().select();
          selection.anchor.set(texts[0].getKey(), 0, "text");
          selection.focus.set(last.getKey(), last.getTextContentSize(), "text");
        },
        { discrete: true },
      );
      editor.dispatchCommand(FORMAT_ELEMENT_COMMAND, format);
    });

    const shown = new DOMParser().parseFromString(
      sanitizeRichTextHtml(emitted[emitted.length - 1]),
      "text/html",
    );
    for (const selector of ["p", "h2", "blockquote", "li"]) {
      const elements = Array.from(shown.body.querySelectorAll<HTMLElement>(selector));
      expect(elements.length).toBeGreaterThan(0);
      for (const element of elements) expect(element.style.textAlign).toBe(format);
    }
  });
});
