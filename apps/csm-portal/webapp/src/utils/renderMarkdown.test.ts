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
import { markdownToHtml, markdownToHtmlGitHub } from "@utils/renderMarkdown";

describe("markdownToHtmlGitHub", () => {
  it("keeps raw img, details, br and sub", () => {
    const out = markdownToHtmlGitHub(
      '<img src="https://e.com/a.png" width="10">\n\n<details><summary>s</summary>b</details>\n\nH<sub>2</sub>O<br>x',
    );
    expect(out).toContain("<img");
    expect(out).toContain("<details>");
    expect(out).toContain("<br>");
    expect(out).toContain("<sub>2</sub>");
  });

  it("still wraps tables", () => {
    expect(markdownToHtmlGitHub("| a |\n|---|\n| b |")).toContain('class="md-table-wrap"');
  });
});

describe("markdownToHtml (unchanged)", () => {
  it("escapes a raw img", () => {
    const out = markdownToHtml('<img src="https://e.com/a.png">');
    expect(out).not.toContain("<img");
    expect(out).toContain("&lt;img");
  });
});
