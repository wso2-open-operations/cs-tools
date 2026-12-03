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
import "@testing-library/jest-dom/vitest";
import { sanitizeGitHubHtml } from "@utils/sanitizeGitHubHtml";

const UUID = "0f15cbcc-c36b-4310-af2f-404599013196";

function parse(html: string): HTMLElement {
  const div = document.createElement("div");
  div.innerHTML = html;
  return div;
}

describe("sanitizeGitHubHtml", () => {
  it("keeps a GitHub image with its width", () => {
    const out = parse(
      sanitizeGitHubHtml(`<img width="600" src="https://github.com/user-attachments/assets/${UUID}">`),
    );
    const img = out.querySelector("img");
    expect(img).not.toBeNull();
    expect(img).toHaveAttribute("width", "600");
    expect(img?.getAttribute("src")).toContain(UUID);
  });

  it("drops a non-numeric width", () => {
    const out = parse(sanitizeGitHubHtml('<img width="600px;x" src="https://example.com/a.png">'));
    expect(out.querySelector("img")?.hasAttribute("width")).toBe(false);
  });

  it("keeps details/summary without open", () => {
    const out = parse(sanitizeGitHubHtml("<details open><summary>x</summary>y</details>"));
    expect(out.querySelector("details")).not.toBeNull();
    expect(out.querySelector("summary")).toHaveTextContent("x");
    expect(out.querySelector("details")?.hasAttribute("open")).toBe(false);
  });

  it("strips scripts, handlers, styles, embeds and unsafe links", () => {
    const out = sanitizeGitHubHtml(
      [
        "<script>alert(1)</script>",
        '<img src="https://e.com/a.png" onerror="alert(1)">',
        '<p style="color:red">s</p>',
        '<a href="javascript:alert(1)">j</a>',
        '<a href="data:text/html,x">d</a>',
        '<iframe src="https://e.com"></iframe>',
        "<svg><circle/></svg>",
        '<form action="/x"><input></form>',
        '<p data-x="1" aria-label="l">t</p>',
      ].join(""),
    );
    const dom = parse(out);
    expect(dom.querySelector("script")).toBeNull();
    expect(dom.querySelector("[onerror]")).toBeNull();
    expect(dom.querySelector("[style]")).toBeNull();
    expect(dom.querySelector('a[href^="javascript:" i]')).toBeNull();
    expect(dom.querySelector('a[href^="data:" i]')).toBeNull();
    expect(dom.querySelector("iframe, svg, form, input")).toBeNull();
    expect(dom.querySelector("[data-x]")).toBeNull();
    expect(dom.querySelector("[aria-label]")).toBeNull();
  });

  it("adds target and rel to links", () => {
    const a = parse(sanitizeGitHubHtml('<a href="https://example.com">x</a>')).querySelector("a");
    expect(a).toHaveAttribute("target", "_blank");
    expect(a).toHaveAttribute("rel", "noopener noreferrer");
  });

  it("keeps only the md-table-wrap class", () => {
    const out = parse(sanitizeGitHubHtml('<div class="md-table-wrap"><span class="evil">a</span></div>'));
    expect(out.querySelector("div")).toHaveClass("md-table-wrap");
    expect(out.querySelector("span")?.hasAttribute("class")).toBe(false);
  });
});
