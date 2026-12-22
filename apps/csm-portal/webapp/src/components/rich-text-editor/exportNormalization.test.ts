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
import {
  stripWhitespaceStyleAndUnwrapSpans,
  stripWhitespaceStyleFromHtml,
  stripLexicalTableStylingFromHtml,
  markNestedListItemsInHtml,
} from "./richTextEditor";

describe("stripWhitespaceStyleAndUnwrapSpans", () => {
  const parse = (html: string) => new DOMParser().parseFromString(html, "text/html");

  it("unwraps a bare span with only the whitespace style to a plain text node", () => {
    const dom = parse('<p><span style="white-space: pre-wrap;">plain text</span></p>');

    const changed = stripWhitespaceStyleAndUnwrapSpans(dom);

    expect(changed).toBe(true);
    expect(dom.querySelector("span")).toBeNull();
    expect(dom.querySelector("p")?.textContent).toBe("plain text");
    expect(dom.querySelector("p")?.innerHTML).toBe("plain text");
  });

  it("removes only the white-space style from a formatted element, keeping its class", () => {
    const dom = parse(
      '<p><strong class="editor-text-bold" style="white-space: pre-wrap;">BOLD</strong></p>',
    );

    const changed = stripWhitespaceStyleAndUnwrapSpans(dom);

    expect(changed).toBe(true);
    const strong = dom.querySelector("strong");
    expect(strong).not.toBeNull();
    expect(strong?.getAttribute("style")).toBeNull();
    expect(strong?.className).toBe("editor-text-bold");
    expect(strong?.textContent).toBe("BOLD");
  });

  it("preserves other style properties (e.g. text-transform) while removing only white-space", () => {
    const dom = parse(
      '<p><span style="white-space: pre-wrap; text-transform: uppercase;">shout</span></p>',
    );

    const changed = stripWhitespaceStyleAndUnwrapSpans(dom);

    expect(changed).toBe(true);
    const span = dom.querySelector("span");
    expect(span).not.toBeNull(); // not unwrapped -- still has a style attribute
    expect(span?.style.whiteSpace).toBe("");
    expect(span?.style.textTransform).toBe("uppercase");
  });

  it("does not unwrap a span that has other attributes besides style", () => {
    const dom = parse(
      '<p><span style="white-space: pre-wrap;" data-foo="bar">text</span></p>',
    );

    const changed = stripWhitespaceStyleAndUnwrapSpans(dom);

    expect(changed).toBe(true);
    const span = dom.querySelector("span");
    expect(span).not.toBeNull();
    expect(span?.getAttribute("style")).toBeNull();
    expect(span?.getAttribute("data-foo")).toBe("bar");
  });

  it("does not touch an element with no white-space style", () => {
    const dom = parse('<p><a href="https://example.com" style="color: red;">link</a></p>');

    const changed = stripWhitespaceStyleAndUnwrapSpans(dom);

    expect(changed).toBe(false);
    expect(dom.querySelector("a")?.getAttribute("style")).toBe("color: red;");
  });

  it("handles multiple independent runs in the same document", () => {
    const dom = parse(
      '<p><span style="white-space: pre-wrap;">A</span> plain <span style="white-space: pre-wrap;">B</span></p>',
    );

    const changed = stripWhitespaceStyleAndUnwrapSpans(dom);

    expect(changed).toBe(true);
    expect(dom.querySelectorAll("span").length).toBe(0);
    expect(dom.querySelector("p")?.textContent).toBe("A plain B");
  });

  it("returns false on a document with no white-space styles", () => {
    const dom = parse("<p>plain text, no styling at all</p>");

    const changed = stripWhitespaceStyleAndUnwrapSpans(dom);

    expect(changed).toBe(false);
  });
});

describe("stripWhitespaceStyleFromHtml", () => {
  it("strips the style and unwraps the span, returning a serialized string", () => {
    const html = '<p><span style="white-space: pre-wrap;">hello</span></p>';

    const out = stripWhitespaceStyleFromHtml(html);

    expect(out).toBe("<p>hello</p>");
  });

  it("preserves a double-space run and leading/trailing spaces within the text itself", () => {
    const html = '<p><span style="white-space: pre-wrap;"> hello  world </span></p>';

    const out = stripWhitespaceStyleFromHtml(html);

    // The style is gone, but the actual characters in the text node are untouched --
    // the container-level CSS is what re-establishes the rendering guarantee.
    expect(out).toBe("<p> hello  world </p>");
  });

  it("returns the exact same string reference when there is no white-space style (fast-path bail)", () => {
    const html = "<p>plain text</p>";

    const out = stripWhitespaceStyleFromHtml(html);

    expect(out).toBe(html);
  });

  it("performs well on a large document with many text runs", () => {
    const buildDoc = (runs: number): string => {
      const parts: string[] = [];
      for (let i = 0; i < runs; i++) {
        parts.push(
          `<p><span style="white-space: pre-wrap;">Paragraph ${i} plain text run. </span>`,
          `<strong class="editor-text-bold" style="white-space: pre-wrap;">bold ${i}</strong>`,
          `<span style="white-space: pre-wrap;"> more padding text to make this realistically large. </span></p>`,
        );
      }
      return parts.join("");
    };
    // (The default 5s test timeout is itself a machine-dependent budget: the
    // generous one below only exists so a loaded runner cannot trip it.)
    // Best of a few runs: a one-off GC pause or a busy shared runner inflates a
    // single sample, but not the fastest of several.
    const bestOfMs = (html: string, attempts = 2): number => {
      let best = Infinity;
      for (let n = 0; n < attempts; n++) {
        const start = performance.now();
        stripWhitespaceStyleFromHtml(html);
        best = Math.min(best, performance.now() - start);
      }
      return best;
    };

    const RUNS = 5000;
    const SMALL_RUNS = RUNS / 4;
    const html = buildDoc(RUNS);
    const smallHtml = buildDoc(SMALL_RUNS);
    expect(html.length).toBeGreaterThan(1_000_000);

    // Correctness on the large document.
    const out = stripWhitespaceStyleFromHtml(html);
    expect(out).not.toContain("white-space");
    expect((out.match(/<span/g) ?? []).length).toBe(0);
    expect((out.match(/<strong/g) ?? []).length).toBe(RUNS);

    // Scaling, not wall-clock: an absolute millisecond budget depends on the
    // machine (it failed on a shared CI runner while passing locally). What
    // this guards is that the work stays linear in the number of runs, so a
    // document 4x larger must cost roughly 4x as much. An accidental quadratic
    // pass would cost roughly 16x; the bound sits between the two.
    stripWhitespaceStyleFromHtml(smallHtml); // warm-up (parser/JIT)
    const smallMs = bestOfMs(smallHtml);
    const largeMs = bestOfMs(html);
    expect(largeMs / smallMs).toBeLessThan(10);
  }, 30_000);
});

describe("stripLexicalTableStylingFromHtml", () => {
  it("strips the fixed per-cell width (and border/valign/textAlign/background) Lexical bakes into every cell on export", () => {
    const html =
      '<table><tbody><tr>' +
      '<th style="border: 1px solid black; width: 75px; vertical-align: top; text-align: start; background-color: #f2f3f5;">Product</th>' +
      '<td style="border: 1px solid black; width: 75px; vertical-align: top; text-align: start;">API Manager</td>' +
      '</tr></tbody></table>';

    const out = stripLexicalTableStylingFromHtml(html);

    expect(out).not.toContain("style=");
    expect(out).toContain("<th>Product</th>");
    expect(out).toContain("<td>API Manager</td>");
  });

  it("removes the <colgroup>'s own <col style=\"width:...\"> entries", () => {
    const html =
      '<table><colgroup><col style="width: 75px;"><col style="width: 75px;"></colgroup>' +
      "<tbody><tr><td>A</td><td>B</td></tr></tbody></table>";

    const out = stripLexicalTableStylingFromHtml(html);

    expect(out).not.toContain("colgroup");
    expect(out).not.toContain("<col");
  });

  it("keeps colSpan/rowSpan attributes -- only style is presentational cruft", () => {
    const html = '<table><tbody><tr><td colspan="2" style="width: 75px;">Merged</td></tr></tbody></table>';

    const out = stripLexicalTableStylingFromHtml(html);

    expect(out).toContain('colspan="2"');
    expect(out).not.toContain("style=");
  });

  it("returns the exact same string reference when there is no table (fast-path bail)", () => {
    const html = "<p>plain text</p>";

    const out = stripLexicalTableStylingFromHtml(html);

    expect(out).toBe(html);
  });

  it("preserves a source-authored style declaration outside Lexical's own set", () => {
    const html =
      '<table><tbody><tr>' +
      '<td style="border: 1px solid black; width: 75px; color: red;">Flagged</td>' +
      "</tr></tbody></table>";

    const out = stripLexicalTableStylingFromHtml(html);

    expect(out).toContain('style="color: red"');
    expect(out).not.toContain("border");
    expect(out).not.toContain("width");
  });
});

describe("markNestedListItemsInHtml", () => {
  it("adds list-style-type: none to a nested-list wrapper item, keeping other attributes", () => {
    const html = '<ul><li value="1">a</li><li value="2" class="editor-list-item-nested"><ul><li value="1">b</li></ul></li></ul>';
    expect(markNestedListItemsInHtml(html)).toBe(
      '<ul><li value="1">a</li><li value="2" class="editor-list-item-nested" style="list-style-type: none"><ul><li value="1">b</li></ul></li></ul>',
    );
  });

  it("appends to an existing style, is idempotent and leaves other HTML alone", () => {
    const once = markNestedListItemsInHtml('<ul><li class="editor-list-item-nested" style="color: red"><ul><li>b</li></ul></li></ul>');
    expect(once).toContain('style="color: red; list-style-type: none"');
    expect(markNestedListItemsInHtml(once)).toBe(once);
    const plain = "<p>a</p><ul><li>x</li></ul>";
    expect(markNestedListItemsInHtml(plain)).toBe(plain);
  });
});
