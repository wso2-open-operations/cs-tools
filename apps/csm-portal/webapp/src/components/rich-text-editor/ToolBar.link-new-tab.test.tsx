// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License. You may obtain a copy of the License
// at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
// implied.  See the License for the specific language governing
// permissions and limitations under the License.

import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { useEffect } from "react";
import { LexicalComposer } from "@lexical/react/LexicalComposer";
import { RichTextPlugin } from "@lexical/react/LexicalRichTextPlugin";
import { ContentEditable } from "@lexical/react/LexicalContentEditable";
import { LexicalErrorBoundary } from "@lexical/react/LexicalErrorBoundary";
import { LinkPlugin } from "@lexical/react/LexicalLinkPlugin";
import { OnChangePlugin } from "@lexical/react/LexicalOnChangePlugin";
import { useLexicalComposerContext } from "@lexical/react/LexicalComposerContext";
import { $generateHtmlFromNodes } from "@lexical/html";
import { LinkNode } from "@lexical/link";
import {
  $getRoot,
  $createParagraphNode,
  $createTextNode,
  $createRangeSelection,
  $setSelection,
  $isTextNode,
} from "lexical";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { ErrorBannerProvider } from "@context/error-banner/ErrorBannerContext";
import Editor from "./Editor";
import Toolbar from "./ToolBar";
import { buildBannerHtml, parseBannerHtml, EMPTY_BANNER_CONTENT } from "@features/csm-admin/banners/bannerHtml";

vi.mock("@context/error-banner/ErrorBannerContext", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@context/error-banner/ErrorBannerContext")>()),
  useErrorBanner: () => ({ showError: vi.fn(), clearError: vi.fn(), showErrorBanner: vi.fn() }),
}));
vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ warn: vi.fn(), error: vi.fn(), info: vi.fn(), debug: vi.fn() }),
}));

const LINE = "Read the docs here";
const WORD_START = LINE.indexOf("docs");
const WORD_END = WORD_START + "docs".length;

const SeedSelectedWordPlugin = () => {
  const [editor] = useLexicalComposerContext();
  useEffect(() => {
    editor.update(() => {
      const root = $getRoot();
      root.clear();
      const paragraph = $createParagraphNode();
      const text = $createTextNode(LINE);
      paragraph.append(text);
      root.append(paragraph);
      if ($isTextNode(text)) {
        const selection = $createRangeSelection();
        selection.anchor.set(text.getKey(), WORD_START, "text");
        selection.focus.set(text.getKey(), WORD_END, "text");
        $setSelection(selection);
      }
    });
  }, [editor]);
  return null;
};

function renderToolbarHarness(onChange: (html: string) => void, allowLinkNewTab = true) {
  return render(
    <ThemeProvider theme={createTheme()}>
      <ErrorBannerProvider>
        <LexicalComposer
          initialConfig={{
            namespace: "ToolBarLinkNewTabTest",
            nodes: [LinkNode],
            onError: (error: Error) => {
              throw error;
            },
            editable: true,
          }}
        >
          <RichTextPlugin
            contentEditable={<ContentEditable data-testid="editable" />}
            placeholder={null}
            ErrorBoundary={LexicalErrorBoundary}
          />
          <Toolbar allowLinkNewTab={allowLinkNewTab} />
          <LinkPlugin />
          <SeedSelectedWordPlugin />
          <OnChangePlugin
            onChange={(_editorState, editor) => {
              editor.getEditorState().read(() => {
                onChange($generateHtmlFromNodes(editor));
              });
            }}
          />
        </LexicalComposer>
      </ErrorBannerProvider>
    </ThemeProvider>,
  );
}

async function submitLink(newTab: boolean): Promise<HTMLAnchorElement> {
  const onChange = vi.fn();
  renderToolbarHarness(onChange);
  // Let the seed plugin's update (text selection) land before opening the popover.
  await waitFor(() => expect(onChange).toHaveBeenCalled());

  fireEvent.click(screen.getByRole("button", { name: "Link" }));
  fireEvent.change(screen.getByLabelText("URL"), { target: { value: "https://example.com/page" } });
  const checkbox = screen.getByRole("checkbox", { name: "Open in new tab" });
  if (newTab) fireEvent.click(checkbox);
  fireEvent.click(screen.getByRole("button", { name: "Add Link" }));

  await waitFor(() => {
    const html = onChange.mock.calls.at(-1)?.[0] as string;
    expect(html).toContain("<a ");
  });
  const container = document.createElement("div");
  container.innerHTML = onChange.mock.calls.at(-1)?.[0] as string;
  const anchor = container.querySelector("a");
  expect(anchor).not.toBeNull();
  return anchor as HTMLAnchorElement;
}

describe("ToolBar link popover: Open in new tab", () => {
  it("renders an unchecked Open in new tab checkbox in the link popover", async () => {
    renderToolbarHarness(() => {});
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    const checkbox = await screen.findByRole("checkbox", { name: "Open in new tab" });
    expect(checkbox).not.toBeChecked();
  });

  it("does not render the checkbox unless allowLinkNewTab is set", async () => {
    renderToolbarHarness(() => {}, false);
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    await screen.findByLabelText("URL");
    expect(screen.queryByRole("checkbox", { name: "Open in new tab" })).toBeNull();
  });

  it("adds a plain link, as before, when allowLinkNewTab is not set", async () => {
    const onChange = vi.fn();
    renderToolbarHarness(onChange, false);
    await waitFor(() => expect(onChange).toHaveBeenCalled());
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    fireEvent.change(screen.getByLabelText("URL"), { target: { value: "https://example.com/page" } });
    fireEvent.click(screen.getByRole("button", { name: "Add Link" }));
    await waitFor(() => expect(onChange.mock.calls.at(-1)?.[0]).toContain("<a "));
    const container = document.createElement("div");
    container.innerHTML = onChange.mock.calls.at(-1)?.[0] as string;
    const anchor = container.querySelector("a");
    expect(anchor?.getAttribute("href")).toBe("https://example.com/page");
    expect(anchor?.hasAttribute("target")).toBe(false);
  });

  it("clears the checkbox and URL when the popover is dismissed and reopened", async () => {
    renderToolbarHarness(() => {});
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    fireEvent.change(screen.getByLabelText("URL"), { target: { value: "https://example.com/page" } });
    fireEvent.click(await screen.findByRole("checkbox", { name: "Open in new tab" }));
    expect(screen.getByRole("checkbox", { name: "Open in new tab" })).toBeChecked();

    fireEvent.keyDown(screen.getByLabelText("URL"), { key: "Escape" });
    await waitFor(() => expect(screen.queryByLabelText("URL")).toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    expect(await screen.findByRole("checkbox", { name: "Open in new tab" })).not.toBeChecked();
    expect(screen.getByLabelText("URL")).toHaveValue("");
  });

  it("exports target=_blank and rel=noopener noreferrer when checked", async () => {
    const anchor = await submitLink(true);
    expect(anchor.getAttribute("href")).toBe("https://example.com/page");
    expect(anchor.getAttribute("target")).toBe("_blank");
    expect(anchor.getAttribute("rel")).toBe("noopener noreferrer");
    expect(anchor.textContent).toBe("docs");
  });

  it("exports no target when unchecked", async () => {
    const anchor = await submitLink(false);
    expect(anchor.getAttribute("href")).toBe("https://example.com/page");
    expect(anchor.hasAttribute("target")).toBe(false);
    // Lexical's own default for a link with no explicit rel.
    expect(anchor.getAttribute("rel")).toBe("noreferrer");
  });
});

describe("banner round trip keeps a new-tab link", () => {
  it("keeps target=_blank through save, reopen in the editor and re-save", async () => {
    const authored = '<p>See <a href="https://example.com/page" target="_blank" rel="noopener noreferrer">docs</a></p>';
    const saved = buildBannerHtml({ ...EMPTY_BANNER_CONTENT, type: "custom", message: authored }, "b1");
    const reopened = parseBannerHtml(saved);
    expect(reopened.message).toContain('target="_blank"');

    const emitted: string[] = [];
    const { unmount } = render(<Editor value={reopened.message} onChange={(h) => emitted.push(h)} />);
    await waitFor(() => expect(emitted.length).toBeGreaterThan(0));
    const fromEditor = emitted[emitted.length - 1];

    const resaved = buildBannerHtml({ ...reopened, message: fromEditor }, "b1");
    const container = document.createElement("div");
    container.innerHTML = resaved;
    const anchor = container.querySelector("a");
    expect(anchor?.getAttribute("target")).toBe("_blank");
    expect(anchor?.getAttribute("rel")).toBe("noopener noreferrer");
    unmount();
  });
});
