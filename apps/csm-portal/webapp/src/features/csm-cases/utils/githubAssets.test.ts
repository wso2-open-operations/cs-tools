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
import {
  classifyGitHubAssetUrl,
  collectGitHubImageUrls,
  githubAssetProxyPath,
  rewriteGitHubAssetHtml,
  type GitHubAssetState,
} from "@features/csm-cases/utils/githubAssets";

const UUID = "0f15cbcc-c36b-4310-af2f-404599013196";
const UA = `https://github.com/user-attachments/assets/${UUID}`;
const REPO = `https://github.com/wso2/product-is/assets/123/${UUID}`;
const PRIV = `https://private-user-images.githubusercontent.com/12/34-${UUID}.png?jwt=abc`;
const USER_IMG = `https://user-images.githubusercontent.com/12/34-${UUID}.png`;

function dom(html: string): HTMLElement {
  const d = document.createElement("div");
  d.innerHTML = html;
  return d;
}

describe("classifyGitHubAssetUrl", () => {
  it.each([UA, REPO, PRIV, USER_IMG])("classifies %s as image", (u) => {
    expect(classifyGitHubAssetUrl(u)).toEqual({ kind: "image", url: u });
  });

  it("classifies files with a decoded name", () => {
    const a = `https://github.com/user-attachments/files/123/my%20doc.pdf`;
    expect(classifyGitHubAssetUrl(a)).toEqual({ kind: "file", url: a, name: "my doc.pdf" });
    const b = "https://github.com/wso2/product-is/files/9/log.txt";
    expect(classifyGitHubAssetUrl(b)).toEqual({ kind: "file", url: b, name: "log.txt" });
  });

  it.each([
    `http://github.com/user-attachments/assets/${UUID}`,
    `https://github.com.evil.com/user-attachments/assets/${UUID}`,
    `https://evilgithub.com/user-attachments/assets/${UUID}`,
    `https://user:pw@github.com/user-attachments/assets/${UUID}`,
    `https://github.com:8443/user-attachments/assets/${UUID}`,
    `https://github.com/user-attachments/assets/not-a-uuid`,
    `https://example.com/a.png`,
    `https://private-user-images.githubusercontent.com.evil.com/12/34-${UUID}.png`,
    "not a url",
  ])("rejects %s", (u) => {
    expect(classifyGitHubAssetUrl(u)).toBeNull();
  });
});

describe("githubAssetProxyPath", () => {
  it("encodes id and url", () => {
    expect(githubAssetProxyPath("a/b", "https://x/?y=1")).toBe(
      "/product-work-items/a%2Fb/github-assets?url=https%3A%2F%2Fx%2F%3Fy%3D1",
    );
  });
});

describe("collectGitHubImageUrls", () => {
  it("returns unique allowlisted srcs in order", () => {
    const html = `<img src="${REPO}"><img src="https://e.com/a.png"><img src="${UA}"><img src="${REPO}">`;
    expect(collectGitHubImageUrls(html)).toEqual([REPO, UA]);
  });
});

describe("rewriteGitHubAssetHtml", () => {
  const empty = new Map<string, GitHubAssetState>();

  it("uses the data URL for a resolved image and drops srcset", () => {
    const out = dom(
      rewriteGitHubAssetHtml(`<img src="${UA}" srcset="${UA} 2x" width="50" alt="a">`, new Map([[UA, "data:image/png;base64,AAAA"]])),
    );
    const img = out.querySelector("img");
    expect(img).toHaveAttribute("src", "data:image/png;base64,AAAA");
    expect(img).toHaveClass("gh-asset-img");
    expect(img).toHaveAttribute("width", "50");
    expect(img?.hasAttribute("srcset")).toBe(false);
  });

  it("shows a placeholder with the alt text while loading", () => {
    const out = dom(rewriteGitHubAssetHtml(`<img src="${UA}" alt="Screenshot">`, new Map([[UA, "loading"]])));
    const ph = out.querySelector(".gh-asset-placeholder");
    expect(ph).toHaveTextContent("Loading image: Screenshot");
    expect(ph).toHaveAttribute("aria-label", "Screenshot");
    expect(out.querySelector("img")).toBeNull();
    // Missing state behaves as loading.
    expect(dom(rewriteGitHubAssetHtml(`<img src="${UA}">`, empty)).querySelector(".gh-asset-placeholder")).toHaveTextContent("Loading image: image");
  });

  it("shows an unavailable note with a GitHub link on error", () => {
    const out = dom(rewriteGitHubAssetHtml(`<img src="${UA}">`, new Map([[UA, "error"]])));
    expect(out.querySelector(".gh-asset-unavailable")).toHaveTextContent("Image unavailable");
    const a = out.querySelector(".gh-asset-unavailable a");
    expect(a).toHaveAttribute("href", UA);
    expect(a).toHaveAttribute("rel", "noopener noreferrer");
    expect(a).toHaveTextContent("Open on GitHub");
  });

  it("leaves images from other hosts untouched", () => {
    const out = dom(rewriteGitHubAssetHtml('<img src="https://example.com/a.png" alt="x">', empty));
    expect(out.querySelector("img")).toHaveAttribute("src", "https://example.com/a.png");
  });

  it("removes a picture source pointing at an asset", () => {
    const out = dom(
      rewriteGitHubAssetHtml(
        `<picture><source srcset="${UA}"><source srcset="https://example.com/a.png"><img src="${UA}"></picture>`,
        new Map([[UA, "data:image/png;base64,AAAA"]]),
      ),
    );
    expect(out.querySelectorAll("source")).toHaveLength(1);
    expect(out.querySelector("source")).toHaveAttribute("srcset", "https://example.com/a.png");
  });

  it("turns a file link into a chip with the decoded name", () => {
    const href = "https://github.com/user-attachments/files/1/my%20log.txt";
    const out = dom(rewriteGitHubAssetHtml(`<p><a href="${href}">whatever</a></p>`, empty));
    const chip = out.querySelector("a.gh-attachment-chip");
    expect(chip).toHaveAttribute("href", href);
    expect(chip).toHaveAttribute("target", "_blank");
    expect(chip?.querySelector(".gh-attachment-chip-name")).toHaveTextContent("my log.txt");
    expect(chip?.querySelector("svg")).not.toBeNull();
  });

  it("turns a bare asset URL paragraph into a download chip plus GitHub link", () => {
    const out = dom(rewriteGitHubAssetHtml(`<p><a href="${UA}">${UA}</a></p>`, empty));
    const btn = out.querySelector("button.gh-attachment-chip");
    expect(btn).toHaveAttribute("data-gh-asset-download", UA);
    expect(btn).toHaveTextContent("Attachment");
    const link = out.querySelector("a.gh-asset-github-link");
    expect(link).toHaveAttribute("href", UA);
    expect(link).toHaveTextContent("Open on GitHub");
  });

  it("does not convert an asset link with other text around it", () => {
    const out = dom(rewriteGitHubAssetHtml(`<p>see <a href="${UA}">${UA}</a></p>`, empty));
    expect(out.querySelector("button")).toBeNull();
    expect(out.querySelector("a")).toHaveAttribute("href", UA);
  });
});
