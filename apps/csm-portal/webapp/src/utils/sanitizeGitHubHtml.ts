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

import DOMPurify from "dompurify";

const ALLOWED_TAGS = [
  "p", "br", "hr", "h1", "h2", "h3", "h4", "h5", "h6",
  "strong", "b", "em", "i", "s", "del", "ins", "mark", "small",
  "code", "pre", "blockquote", "ul", "ol", "li", "a", "img",
  "table", "thead", "tbody", "tfoot", "tr", "th", "td",
  "div", "span", "details", "summary", "sub", "sup", "kbd", "picture", "source",
];

const ALLOWED_ATTR = ["href", "src", "srcset", "alt", "title", "width", "height", "align", "class"];

const FORBID_TAGS = [
  "style", "script", "iframe", "object", "embed", "form", "input",
  "svg", "math", "video", "audio", "link", "meta", "base",
];

const DIMENSION = /^\d{1,4}%?$/;

// Own DOMPurify instance (a separate instance does not inherit the global hook
// registered in sanitizeHtml.ts), so this policy applies to GitHub-authored
// product discussion bodies only.
const githubPurify = typeof window !== "undefined" ? DOMPurify(window) : DOMPurify;
githubPurify.addHook("afterSanitizeAttributes", (node) => {
  if (node.hasAttribute("class") && node.getAttribute("class") !== "md-table-wrap") {
    node.removeAttribute("class");
  }
  for (const attr of ["width", "height"]) {
    if (node.hasAttribute(attr) && !DIMENSION.test(node.getAttribute(attr) ?? "")) {
      node.removeAttribute(attr);
    }
  }
  if (node.tagName === "A" && node.hasAttribute("href")) {
    node.setAttribute("target", "_blank");
    node.setAttribute("rel", "noopener noreferrer");
  }
  // Collapsed by default (not an allowed attribute anyway).
  if (node.tagName === "DETAILS") node.removeAttribute("open");
});

/**
 * Sanitize GitHub-flavoured Markdown output (raw HTML kept by
 * `markdownToHtmlGitHub`). Allows GitHub's usual markup (images with sizes,
 * `<details>`, tables, `<sub>`, ...) and nothing that scripts, styles, embeds
 * or submits. Links are limited to http(s), mailto and fragments. DOMPurify
 * still permits a `data:` URI on an `<img>` src (its built-in data-URI rule
 * for img/image/source/track etc. applies even with a custom
 * ALLOWED_URI_REGEXP); `data:` on `<a href>` is dropped.
 */
export function sanitizeGitHubHtml(html: string): string {
  return githubPurify.sanitize(html, {
    ALLOWED_TAGS,
    ALLOWED_ATTR,
    ALLOW_DATA_ATTR: false,
    ALLOW_ARIA_ATTR: false,
    FORBID_TAGS,
    FORBID_ATTR: ["style"],
    ALLOWED_URI_REGEXP: /^(?:https?:|mailto:|#)/i,
    // A custom ALLOWED_URI_REGEXP is applied to every attribute not listed as
    // URI-safe, which would drop "600"; these three are validated by the hook.
    ADD_URI_SAFE_ATTR: ["width", "height", "align"],
  });
}
