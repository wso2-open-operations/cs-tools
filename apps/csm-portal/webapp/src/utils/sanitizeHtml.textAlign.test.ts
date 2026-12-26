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

import { describe, expect, it } from "vitest";
import { $generateHtmlFromNodes } from "@lexical/html";
import { $createListItemNode, $createListNode, ListItemNode, ListNode } from "@lexical/list";
import { $createHeadingNode, $createQuoteNode, HeadingNode, QuoteNode } from "@lexical/rich-text";
import { $createParagraphNode, $createTextNode, $getRoot, createEditor, type ElementNode } from "lexical";
import { stripWhitespaceStyleFromHtml } from "@components/rich-text-editor/richTextEditor";
import { sanitizeRichTextHtml } from "./sanitizeHtml";

/** The HTML the editor exports for blocks aligned the way the toolbar aligns them. */
function exportAlignedBlocks(): string {
  const editor = createEditor({
    namespace: "TextAlignExport",
    nodes: [HeadingNode, QuoteNode, ListNode, ListItemNode],
    onError: (error: Error) => {
      throw error;
    },
  });
  editor.update(
    () => {
      const fill = <T extends ElementNode>(node: T, text: string): T => node.append($createTextNode(text));
      const paragraph = fill($createParagraphNode(), "paragraph").setFormat("center");
      const heading = fill($createHeadingNode("h2"), "heading").setFormat("justify");
      const quote = fill($createQuoteNode(), "quote").setFormat("right");
      const item = fill($createListItemNode(), "item").setFormat("end");
      $getRoot().append(paragraph, heading, quote, $createListNode("bullet").append(item));
    },
    { discrete: true },
  );
  return editor.read(() => stripWhitespaceStyleFromHtml($generateHtmlFromNodes(editor)));
}

describe("sanitizeRichTextHtml on editor output", () => {
  it("keeps the alignment the editor exports", () => {
    const exported = exportAlignedBlocks();
    const alignments = (html: string) =>
      Array.from(new DOMParser().parseFromString(html, "text/html").body.querySelectorAll<HTMLElement>("p, h2, blockquote, li")).map(
        (el) => [el.tagName, el.style.textAlign],
      );
    const expected = [
      ["P", "center"],
      ["H2", "justify"],
      ["BLOCKQUOTE", "right"],
      ["LI", "end"],
    ];
    expect(alignments(exported)).toEqual(expected);
    expect(alignments(sanitizeRichTextHtml(exported))).toEqual(expected);
  });
});
