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
import { describe, expect, it } from "vitest";
import {
  escapeHtml,
  hasVisibleContent,
  isBlankHtml,
  looksLikeHtml,
  sanitizeAnnouncementHtml,
  sanitizeBannerHtml,
  sanitizeDescriptionHtml,
  sanitizeEditorHtml,
  sanitizeRichTextHtml,
  sanitizeRichTextHtmlWithoutImages,
  sanitizeStructuredHtml,
  sanitizeStyledPreviewHtml,
  stripLightModeInlineStyles,
} from "./sanitizeHtml";

describe("sanitizeRichTextHtml", () => {
  it("forces rel=noopener noreferrer on target=_blank anchors when target is preserved", () => {
    // DOMPurify's default ALLOWED_ATTR doesn't include `target`, so a bare
    // `sanitizeRichTextHtml()` call already strips it (and with it, the need
    // for a hardening `rel`) — this exercises the module-load hook itself via
    // a config that keeps `target`, which is what any caller opting into
    // `target="_blank"` output (e.g. a future ADD_ATTR override) would rely on.
    const out = DOMPurify.sanitize(
      '<a href="https://example.com" target="_blank">link</a>',
      { ADD_ATTR: ["target"] },
    );
    expect(out).toContain('rel="noopener noreferrer"');
  });

  it("keeps target=_blank on links but always with rel=noopener noreferrer", () => {
    const out = sanitizeRichTextHtml(
      '<a href="https://example.com" target="_blank">link</a>',
    );
    expect(out).toContain('target="_blank"');
    expect(out).toContain('rel="noopener noreferrer"');
  });

  it("drops any other link target", () => {
    const out = sanitizeRichTextHtml('<a href="https://example.com" target="_top">link</a>');
    expect(out).not.toContain("target=");
  });

  it("strips script tags", () => {
    const out = sanitizeRichTextHtml("<p>hi</p><script>alert(1)</script>");
    expect(out).not.toContain("<script>");
  });

  it("keeps tables and code blocks", () => {
    const out = sanitizeRichTextHtml("<table><tr><td>x</td></tr></table><code>y</code>");
    expect(out).toContain("<table>");
    expect(out).toContain("<code>");
  });

  it("leaves no in-app link markers in its output", () => {
    // `replaceCallRequestLinks` / `replaceSnLinks` add these markers after
    // sanitising, from validated ids only, so the sanitiser output carries none.
    const out = sanitizeRichTextHtml(
      '<span data-call-request-sysid="7a43e2d4-3b2a-4b50-9140-4c6aa5e45a41" data-sn-link-type="alert" data-sn-link-id="x" role="button" tabindex="0">CTASK0012345</span>',
    );
    expect(out).toBe("<span>CTASK0012345</span>");
  });
});

describe("sanitizeRichTextHtml strict comment profile", () => {
  it("strips <style> blocks", () => {
    const out = sanitizeRichTextHtml("<p>hi</p><style>body{display:none}</style>");
    expect(out).not.toContain("<style");
    expect(out).not.toContain("display:none");
  });

  it("strips forms and form controls", () => {
    const out = sanitizeRichTextHtml(
      '<form action="https://example.com"><input name="q"><button>Go</button><select><option>a</option></select><textarea>t</textarea></form>',
    );
    for (const tag of ["<form", "<input", "<button", "<select", "<textarea"]) {
      expect(out).not.toContain(tag);
    }
  });

  it("strips javascript: hrefs", () => {
    const out = sanitizeRichTextHtml('<a href="javascript:alert(1)">x</a>');
    expect(out).not.toContain("javascript:");
  });

  it("strips event handlers", () => {
    const out = sanitizeRichTextHtml(
      '<img src=x onerror=alert(1)><p onclick="alert(1)">a</p><div onmouseover="alert(1)">b</div>',
    );
    expect(out).not.toMatch(/\son[a-z]+=/i);
    expect(out).not.toContain("alert(1)");
  });

  it("strips formaction and inline style attributes", () => {
    const out = sanitizeRichTextHtml(
      '<button formaction="https://example.com/x">b</button><p style="position:fixed;top:0">s</p>',
    );
    expect(out).not.toContain("formaction");
    expect(out).not.toContain("style=");
  });

  it("strips svg, math, iframe, object and embed", () => {
    const out = sanitizeRichTextHtml(
      '<svg><circle/></svg><math><mi>x</mi></math><iframe src="https://example.com"></iframe><object data="x"></object><embed src="x">',
    );
    for (const tag of ["<svg", "<math", "<iframe", "<object", "<embed"]) {
      expect(out).not.toContain(tag);
    }
  });

  it("drops non-http(s)/mailto hrefs", () => {
    expect(sanitizeRichTextHtml('<a href="data:image/png;base64,AAAA">x</a>')).not.toContain("href=");
    expect(sanitizeRichTextHtml('<a href="ftp://example.com/x">x</a>')).not.toContain("href=");
  });

  it.each([
    ["base64 svg", "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="],
    ["base64 svg, upper case", "DATA:IMAGE/SVG+XML;BASE64,PHN2Zz48L3N2Zz4="],
    ["base64 svg with a charset parameter", "data:image/svg+xml;charset=utf-8;base64,PHN2Zz48L3N2Zz4="],
    ["non-base64 svg", "data:image/svg+xml,%3Csvg%3E%3C/svg%3E"],
    ["utf8 svg", "data:image/svg+xml;utf8,%3Csvg%3E%3C/svg%3E"],
  ])("removes the href of an anchor that points at a %s data URI", (_label, href) => {
    const out = sanitizeRichTextHtml(`<p><a href="${href}">x</a></p>`);
    expect(out).not.toContain("href=");
    expect(out).not.toContain("data:");
    expect(out).toContain("x</a>");
  });

  it.each([
    "https://example.com/p.png",
    "http://example.com/p.png",
    "blob:https://example.com/00000000-0000-0000-0000-000000000000",
    "//example.com/p.png",
    "/other/path.png",
  ])("strips an <img> whose src is not an attachment reference: %s", (src) => {
    const out = sanitizeRichTextHtml(`<p>a<img src="${src}" alt="x">b</p>`);
    expect(out).toBe("<p>ab</p>");
  });

  it.each([
    "00000000-0000-0000-0000-000000000000",
    "/00000000-0000-0000-0000-000000000000",
    "00000000000000000000000000000000",
    "/00000000000000000000000000000000",
    "/00000000000000000000000000000000.iix",
    "00000000000000000000000000000000.iix",
    "/00000000-0000-0000-0000-000000000000.iix",
    "/ABCDEF00000000000000000000000000.IIX",
  ])("keeps an attachment-reference <img>: %s", (src) => {
    expect(sanitizeRichTextHtml(`<img src="${src}" alt="x">`)).toContain(`src="${src}"`);
  });

  it.each([
    ["a query", "https://files.example.com/0123456789abcdef0123456789abcdef.iix?x=1"],
    ["a fragment", "https://files.example.com/0123456789abcdef0123456789abcdef.iix#f"],
    ["a path prefix", "https://files.example.com/a/b/0123456789abcdef0123456789abcdef.iix"],
    ["a path prefix and a query", "https://files.example.com/a/b/0123456789abcdef0123456789abcdef.iix?x=1&y=2"],
    ["a path prefix and a fragment", "https://files.example.com/a/0123456789abcdef0123456789abcdef.iix#f"],
  ])("rewrites a legacy absolute .iix image URL with %s to the bare reference", (_label, src) => {
    const out = sanitizeRichTextHtml(`<img src="${src}" alt="x">`);
    expect(out).toContain('src="/0123456789abcdef0123456789abcdef.iix"');
    expect(out).not.toContain("files.example.com");
  });

  it.each([
    "https://files.example.com/0123456789abcdef0123456789abcdef.iix/extra",
    "https://files.example.com/0123456789abcdef0123456789abcdef.iix.png",
    "https://files.example.com/0123456789abcdef0123456789abcdefx.iix",
    "https://files.example.com/a/0123456789abcdef0123456789abcde.iix",
    "https://files.example.com/?p=/0123456789abcdef0123456789abcdef.iix",
    "https://files.example.com/#/0123456789abcdef0123456789abcdef.iix",
    "https://files.example.com/a b/0123456789abcdef0123456789abcdef.iix",
  ])("still removes a legacy-looking image URL that does not end in an id: %s", (src) => {
    expect(sanitizeRichTextHtml(`<p>a<img src="${src}" alt="x">b</p>`)).toBe("<p>ab</p>");
  });

  it("rewrites a legacy absolute .iix image URL to its attachment reference", () => {
    const out = sanitizeRichTextHtml(
      '<img src="https://files.example.com/00000000000000000000000000000000.iix" alt="x">',
    );
    expect(out).toContain('src="/00000000000000000000000000000000.iix"');
    expect(out).not.toContain("files.example.com");
  });

  it("keeps safe formatting, lists, links, images and tables", () => {
    const out = sanitizeRichTextHtml(
      '<p><strong>bold</strong> <em>it</em></p><ul><li>one</li></ul>' +
        '<a href="https://example.com/a" title="t">link</a> <a href="mailto:jane.doe@example.com">mail</a>' +
        '<img src="/00000000-0000-0000-0000-000000000000" alt="i" width="10">' +
        '<table><thead><tr><th colspan="2">h</th></tr></thead><tbody><tr><td>c</td></tr></tbody></table>',
    );
    expect(out).toContain("<strong>bold</strong>");
    expect(out).toContain("<li>one</li>");
    expect(out).toContain('href="https://example.com/a"');
    expect(out).toContain('href="mailto:jane.doe@example.com"');
    expect(out).toContain('src="/00000000-0000-0000-0000-000000000000"');
    expect(out).toContain("<table>");
    expect(out).toContain('colspan="2"');
  });

  it("hardens target=_blank links with rel=noopener noreferrer", () => {
    const out = sanitizeRichTextHtml('<a href="https://example.com" target="_blank">x</a>');
    expect(out).toContain('rel="noopener noreferrer"');
  });

  it("keeps the editor's nested-list wrapper marker on an li, with a fixed style and no other class or style", () => {
    const out = sanitizeRichTextHtml(
      '<ul><li class="editor-text-bold" style="color:red">a</li>' +
        '<li class="editor-list-item-nested other" style="color:red"><ul><li>b</li></ul></li></ul>' +
        '<p class="editor-list-item-nested" style="color:red">c</p><span class="other">d</span>',
    );
    expect(out).toBe(
      '<ul><li style="color: red">a</li>' +
        '<li class="editor-list-item-nested" style="list-style-type: none; counter-increment: list-item 0"><ul><li>b</li></ul></li></ul>' +
        '<p style="color: red">c</p><span>d</span>',
    );
    // Sanitiser output is stable under a second pass.
    expect(sanitizeRichTextHtml(out)).toBe(out);
  });

  it("keeps the nested wrapper from taking a number, so the next outer item keeps its own", () => {
    // Editor ordered-list output: the wrapper carries value="2" and the next item value="2" too.
    const out = sanitizeRichTextHtml(
      '<ol><li value="1">a</li>' +
        '<li value="2" class="editor-list-item-nested"><ol><li value="1">b</li></ol></li>' +
        '<li value="2">c</li></ol>',
    );
    const doc = new DOMParser().parseFromString(out, "text/html");
    const wrapper = doc.querySelector("li.editor-list-item-nested") as HTMLElement;
    // value is dropped from the wrapper, so the counter must not advance on the wrapper.
    expect(wrapper.hasAttribute("value")).toBe(false);
    expect(wrapper.getAttribute("style")).toContain("counter-increment: list-item 0");
    expect(wrapper.getAttribute("style")).toContain("list-style-type: none");
    expect(doc.querySelectorAll("body > ol > li:not(.editor-list-item-nested)")).toHaveLength(2);
    // Ordinary items keep the number the editor wrote.
    expect(doc.querySelector("body > ol > li:last-child")?.getAttribute("value")).toBe("2");
  });
});

describe("comment profile scope", () => {
  it("is not applied to incident description HTML, which keeps its own inline-style allowlist", () => {
    const cell = '<table><tbody><tr><td style="text-align:center">x</td></tr></tbody></table>';
    expect(sanitizeStructuredHtml(cell)).toContain("text-align:center");
    // The comment profile keeps its own, wider property allowlist (spaced form).
    expect(sanitizeRichTextHtml(cell)).toContain("text-align: center");
  });

  it("is not applied to announcement or description HTML, which keep the default policy", () => {
    const html = '<p style="color:red;position:fixed">x</p>';
    expect(sanitizeAnnouncementHtml(html)).toContain("position:fixed");
    expect(sanitizeDescriptionHtml(html)).toContain("position:fixed");
    expect(sanitizeRichTextHtml(html)).toContain("color: red");
    expect(sanitizeRichTextHtml(html)).not.toContain("position");
  });
});

describe("sanitizeEditorHtml", () => {
  it("applies the default policy, keeping what the editor emits as it is", () => {
    const out = sanitizeEditorHtml(
      '<ol start="3"><li>a</li></ol><pre><code class="language-js">x</code></pre>' +
        '<p style="text-align:center;padding-inline-start:40px">c</p><sub>s</sub><mark>m</mark>' +
        '<img src="https://example.com/a.png" alt="x"><script>alert(1)</script><p onclick="alert(1)">p</p>',
    );
    expect(out).toContain('<ol start="3">');
    expect(out).toContain('class="language-js"');
    expect(out).toContain('style="text-align:center;padding-inline-start:40px"');
    expect(out).toContain("<sub>s</sub>");
    expect(out).toContain("<mark>m</mark>");
    expect(out).toContain('src="https://example.com/a.png"');
    expect(out).not.toContain("<script");
    expect(out).not.toMatch(/\son[a-z]+=/i);
  });
});

describe("sanitizeDescriptionHtml", () => {
  it("strips tables and code blocks", () => {
    const out = sanitizeDescriptionHtml(
      "<p>desc</p><table><tr><td>x</td></tr></table><pre><code>y</code></pre>",
    );
    expect(out).toContain("<p>desc</p>");
    expect(out).not.toContain("<table>");
    expect(out).not.toContain("<pre>");
    expect(out).not.toContain("<code>");
  });
});

describe("isBlankHtml", () => {
  it("is true for an empty paragraph", () => {
    expect(isBlankHtml("<p></p>")).toBe(true);
  });

  it("is false for a description with text", () => {
    expect(isBlankHtml("<p>Some description</p>")).toBe(false);
  });
});

describe("hasVisibleContent", () => {
  it("is false for what an empty or cleared editor sends", () => {
    expect(hasVisibleContent("")).toBe(false);
    expect(hasVisibleContent("<p></p>")).toBe(false);
    expect(hasVisibleContent("<p><br></p>")).toBe(false);
    expect(hasVisibleContent("<p>&nbsp;</p>")).toBe(false);
  });

  it("is true for text", () => {
    expect(hasVisibleContent("<p>Some description</p>")).toBe(true);
  });

  it("counts an image-only body as content, where isBlankHtml does not", () => {
    const imageOnly = '<p><img src="data:image/png;base64,AAAA" alt=""></p>';
    expect(isBlankHtml(imageOnly)).toBe(true);
    expect(hasVisibleContent(imageOnly)).toBe(true);
    expect(hasVisibleContent('<IMG SRC="/abc123.iix">')).toBe(true);
  });
});

describe("stripLightModeInlineStyles", () => {
  it("removes a pure-white inline background declaration", () => {
    const out = stripLightModeInlineStyles(
      '<div style="background-color: #ffffff; color: red;">x</div>',
    );
    expect(out).not.toContain("background-color");
    expect(out).toContain("color: red");
  });

  it("removes a near-white rgb background", () => {
    const out = stripLightModeInlineStyles(
      '<div style="background: rgb(250, 250, 250);">x</div>',
    );
    expect(out).not.toContain("rgb(250");
  });

  it("removes a dark text color declaration", () => {
    const out = stripLightModeInlineStyles('<span style="color: #000000;">x</span>');
    expect(out).not.toContain("color");
  });

  it("leaves other declarations untouched", () => {
    const out = stripLightModeInlineStyles(
      '<div style="border: 1px solid #333; padding: 4px;">x</div>',
    );
    expect(out).toContain("border: 1px solid #333");
    expect(out).toContain("padding: 4px");
  });

  it("handles single-quoted style attributes the same as double-quoted", () => {
    const out = stripLightModeInlineStyles(
      "<div style='background: #ffffff; color: red;'>x</div>",
    );
    expect(out).not.toContain("background");
    expect(out).toContain("color: red");
  });

  it("does not treat a bright #1xxxxx/#2xxxxx color as dark", () => {
    const blue = stripLightModeInlineStyles('<span style="color: #1f75fe;">x</span>');
    expect(blue).toContain("color: #1f75fe");
    const cyan = stripLightModeInlineStyles('<span style="color: #2fffff;">x</span>');
    expect(cyan).toContain("color: #2fffff");
  });

  it("removes a light pastel background (e.g. a ServiceNow call-note highlight)", () => {
    const out = stripLightModeInlineStyles(
      '<div style="background-color: #bce4e8; padding: 0.01em 16px;">x</div>',
    );
    expect(out).not.toContain("background-color");
    expect(out).toContain("padding: 0.01em 16px");
  });

  it("removes a mid-gray background whose contrast against light text is below WCAG AA", () => {
    // #808080 (luminance ~0.216) contrasts with white text at ~3.95:1, below
    // the 4.5:1 AA minimum for normal text — a fixed 0.55 luminance cutoff
    // missed this; the contrast-derived threshold must catch it.
    const out = stripLightModeInlineStyles(
      '<div style="background-color: #808080;">x</div>',
    );
    expect(out).not.toContain("background-color");
  });

  it("still removes near-white backgrounds (no regression)", () => {
    const hex = stripLightModeInlineStyles('<div style="background-color: #f4f4f4;">x</div>');
    expect(hex).not.toContain("background-color");
    const rgb = stripLightModeInlineStyles('<div style="background: rgb(250, 250, 250);">x</div>');
    expect(rgb).not.toContain("rgb(250");
  });

  it("leaves a dark/saturated background alone", () => {
    const out = stripLightModeInlineStyles(
      '<div style="background-color: #1a1a1a; color: red;">x</div>',
    );
    expect(out).toContain("background-color: #1a1a1a");
    expect(out).toContain("color: red");
  });
});

describe("escapeHtml", () => {
  it("escapes the HTML-significant characters", () => {
    expect(escapeHtml(`&<>"'`)).toBe("&amp;&lt;&gt;&quot;&#039;");
  });

  it("escapes the ampersand first, so an escaped entity is not double-escaped wrongly", () => {
    expect(escapeHtml("a & <b>")).toBe("a &amp; &lt;b&gt;");
  });
});


describe("looksLikeHtml", () => {
  it("detects real markup", () => {
    expect(looksLikeHtml("<p>hi</p>")).toBe(true);
    expect(looksLikeHtml("<table><tr><td>a</td></tr></table>")).toBe(true);
    expect(looksLikeHtml("line one<br>line two")).toBe(true);
  });

  it("leaves plain text with angle brackets alone", () => {
    expect(looksLikeHtml("Use <token> in the command")).toBe(false);
    expect(looksLikeHtml("if a <b and c> d")).toBe(false);
    expect(looksLikeHtml("1 < 2 and 3 > 2")).toBe(false);
    expect(looksLikeHtml("kubectl get pod <pod-name> -n <namespace>")).toBe(false);
  });
});

describe("sanitizeStructuredHtml", () => {
  it("keeps table structure and text emphasis", () => {
    const out = sanitizeStructuredHtml(
      '<table><tbody><tr><td style="font-weight:bold;width:30%">k</td><td>v</td></tr></tbody></table>',
    );
    expect(out).toContain("<table>");
    expect(out).toContain("font-weight:bold");
    expect(out).toContain("width:30%");
  });

  it("drops style elements (and their CSS text), images and form controls", () => {
    const out = sanitizeStructuredHtml(
      '<style>body{display:none}</style><img src="https://t.example/p.png"><form action="https://x"><input name="a"><button>go</button></form><p>ok</p>',
    );
    expect(out).not.toMatch(/<style|<img|<form|<input|<button/i);
    expect(out).not.toContain("display:none");
    expect(out).toContain("<p>ok</p>");
  });

  it("filters inline CSS to the allowlist (no background, colour, url(), position)", () => {
    const out = sanitizeStructuredHtml(
      '<p style="background:url(https://t.example/x);color:red;position:fixed;font-style:italic;width:calc(100% - 1px)">x</p>',
    );
    expect(out).toContain("font-style:italic");
    expect(out).not.toMatch(/background|color|position|url\(|calc/i);
  });

  it("removes the style attribute when nothing is allowed", () => {
    expect(sanitizeStructuredHtml('<p style="color:red">x</p>')).toBe("<p>x</p>");
  });

  it("opens safe links in a new tab and strips javascript: links", () => {
    const out = sanitizeStructuredHtml('<a href="https://a.example/x">a</a><a href="javascript:alert(1)">b</a>');
    expect(out).toContain('href="https://a.example/x"');
    expect(out).toContain('target="_blank"');
    expect(out).toContain('rel="noopener noreferrer"');
    expect(out).not.toContain("javascript:");
  });

  it("does not change what the shared policy does elsewhere (hook is scoped)", () => {
    expect(DOMPurify.sanitize('<p style="color:red">x</p>')).toContain("color:red");
  });
});

describe("sanitizeAnnouncementHtml", () => {
  const anchors = (html: string): HTMLAnchorElement[] => [
    ...new DOMParser().parseFromString(html, "text/html").querySelectorAll("a"),
  ];

  it("keeps target=_blank and always sets rel=noopener noreferrer", () => {
    const [a, b] = anchors(
      sanitizeAnnouncementHtml(
        '<a href="https://x.test/a" target="_blank">a</a><a href="https://x.test/b" target="_blank" rel="opener">b</a>',
      ),
    );
    for (const link of [a, b]) {
      expect(link.getAttribute("target")).toBe("_blank");
      expect(link.getAttribute("rel")).toBe("noopener noreferrer");
    }
  });

  it("accepts the keyword in any case", () => {
    const [a] = anchors(sanitizeAnnouncementHtml('<a href="https://x.test" target="_BLANK">a</a>'));
    expect(a.getAttribute("target")).toBe("_blank");
  });

  it("leaves a link without a target alone", () => {
    const [a] = anchors(sanitizeAnnouncementHtml('<a href="https://x.test">a</a>'));
    expect(a.hasAttribute("target")).toBe(false);
  });

  it("drops any other target (_top, _parent, a frame name)", () => {
    const links = anchors(
      sanitizeAnnouncementHtml(
        '<a href="https://x.test/1" target="_top">1</a><a href="https://x.test/2" target="_parent">2</a><a href="https://x.test/3" target="frame">3</a>',
      ),
    );
    expect(links).toHaveLength(3);
    for (const link of links) expect(link.hasAttribute("target")).toBe(false);
  });

  it("keeps a target on links only, not on forms or image maps", () => {
    const out = sanitizeAnnouncementHtml(
      '<a href="https://x.test" target="_blank">a</a><form action="https://x.test" target="_blank"><input name="q"></form>' +
        '<map name="m"><area href="https://x.test" target="_blank" shape="rect" coords="0,0,1,1"></map>',
    );
    const doc = new DOMParser().parseFromString(out, "text/html");
    expect(doc.querySelector("a")?.getAttribute("target")).toBe("_blank");
    expect(doc.querySelectorAll("[target]")).toHaveLength(1);
  });

  it("still removes scripts, event handlers and javascript: links", () => {
    const out = sanitizeAnnouncementHtml(
      '<a href="javascript:alert(1)" target="_blank" onclick="alert(2)">x</a><script>alert(3)</script>',
    );
    expect(out).not.toMatch(/javascript:|onclick|<script/i);
    expect(out).toContain("x");
  });

  it("keeps the styling the default policy keeps", () => {
    expect(sanitizeAnnouncementHtml('<div style="padding:15px;border-radius:12px">x</div>')).toContain("border-radius:12px");
  });

  it("does not change how the shared policy treats target elsewhere", () => {
    expect(DOMPurify.sanitize('<a href="https://x.test" target="_blank">a</a>')).not.toContain("target=");
  });

  it("returns exactly what the default sanitizer returns for HTML with no link target", () => {
    for (const html of [
      "plain text & more",
      "a < b and c > d",
      "",
      "<p>Hi &amp; bye</p>",
      '<a href="https://x.test">no target</a>',
      '<div style="padding:15px;border-radius:12px"><span>x</span></div><script>alert(1)</script>',
      "<table><tbody><tr><td>13</td></tr></tbody></table>",
      '<p>the word target in text, <a href="https://x.test">link</a></p>',
    ]) {
      expect(sanitizeAnnouncementHtml(html)).toBe(DOMPurify.sanitize(html));
    }
  });
});

describe("sanitizeBannerHtml", () => {
  it("removes popover attributes, which would draw over the portal in the top layer", () => {
    const out = sanitizeBannerHtml(
      '<button popovertarget="p1" popovertargetaction="show">Open</button><div id="p1" popover="manual">Panel</div>',
    );
    expect(out).not.toMatch(/popover/i);
    expect(out).toContain("Open");
    expect(out).toContain("Panel");
  });

  it("still removes style elements and forms, and keeps a new-tab link safe", () => {
    const out = sanitizeBannerHtml(
      '<style>body{display:none}</style><form action="/x"><input name="a"></form><a href="https://example.com" target="_blank">go</a>',
    );
    expect(out).not.toMatch(/<style|<form|<input/i);
    expect(out).toContain('target="_blank"');
    expect(out).toContain('rel="noopener noreferrer"');
  });
});

const TINY_PNG = "data:image/png;base64,iVBORw0KGgo=";

describe("sanitizeRichTextHtml inline data images", () => {
  it.each([
    "data:image/png;base64,iVBORw0KGgo=",
    "data:image/jpeg;base64,/9j/4AAQSkZJRg==",
    "data:image/jpg;base64,/9j/4AAQSkZJRg==",
    "data:image/gif;base64,R0lGODlhAQABAAAAACw=",
    "data:image/webp;base64,UklGRgAAAABXRUJQ",
    "DATA:IMAGE/PNG;BASE64,iVBORw0KGgoAAAAN",
    "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=",
  ])("keeps a base64 image: %s", (src) => {
    expect(sanitizeRichTextHtml(`<p><img src="${src}" alt="x"></p>`)).toContain(`src="${src}"`);
  });

  it.each([
    ["non-base64 svg+xml", "data:image/svg+xml;utf8,%3Csvg%20xmlns%3D%27http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%27%3E%3C%2Fsvg%3E"],
    ["percent-encoded svg+xml", "data:image/svg+xml,%3Csvg%3E%3C/svg%3E"],
    ["svg+xml with bad padding", "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4"],
    ["svg+xml with invalid chars", "data:image/svg+xml;base64,PHN2<Zz48L3N2Zz4="],
    ["text/html", "data:text/html;base64,PGI+eDwvYj4="],
    ["non-base64", "data:image/png,iVBORw0KGgo"],
    ["bad padding", "data:image/png;base64,iVBORw0KGgo"],
    ["invalid chars", "data:image/png;base64,iVB<>ORw0K"],
    ["inner whitespace", "data:image/png;base64,iVBO Rw0K"],
    ["trailing junk", "data:image/png;base64,iVBORw0K\" onerror=\"x"],
    ["empty payload", "data:image/png;base64,"],
    ["javascript", "javascript:alert(1)"],
    ["remote https", "https://example.com/p.png"],
    ["remote http", "http://example.com/p.png"],
  ])("drops an image with %s source", (_label, src) => {
    const out = sanitizeRichTextHtml(`<p>a<img src='${src}' alt="x">b</p>`);
    expect(out).not.toContain("<img");
  });

  it("keeps a data image next to a dropped remote image", () => {
    const out = sanitizeRichTextHtml(
      `<p><img src="https://example.com/p.png"><img src="${TINY_PNG}" alt="k"></p>`,
    );
    expect(out.match(/<img/g)).toHaveLength(1);
    expect(out).toContain(TINY_PNG);
    expect(out).not.toContain("example.com");
  });
});

describe("sanitizeRichTextHtmlWithoutImages", () => {
  it("drops a data image too", () => {
    expect(sanitizeRichTextHtmlWithoutImages(`<p>a<img src="${TINY_PNG}">b</p>`)).toBe("<p>ab</p>");
  });

  it.each([
    "/0123456789abcdef0123456789abcdef.iix",
    "0123456789abcdef0123456789abcdef",
    "/00000000-0000-0000-0000-000000000000",
    "https://files.example.com/0123456789abcdef0123456789abcdef.iix",
    "https://files.example.com/a/b/0123456789abcdef0123456789abcdef.iix?x=1",
    "https://example.com/p.png",
  ])("drops every image, whatever its source: %s", (src) => {
    expect(sanitizeRichTextHtmlWithoutImages(`<p>a<img src="${src}" alt="x">b</p>`)).toBe("<p>ab</p>");
  });

  it("keeps the rest of the comment profile", () => {
    const out = sanitizeRichTextHtmlWithoutImages(
      '<p><strong>bold</strong> <a href="https://example.com/a">link</a></p><ul><li>one</li></ul><script>window.x=1</script>',
    );
    expect(out).toContain("<strong>bold</strong>");
    expect(out).toContain('href="https://example.com/a"');
    expect(out).toContain("<li>one</li>");
    expect(out).not.toContain("script");
  });

  it("leaves the image-keeping sanitiser unchanged", () => {
    expect(sanitizeRichTextHtml(`<img src="/0123456789abcdef0123456789abcdef.iix" alt="x">`)).toContain(`src="/0123456789abcdef0123456789abcdef.iix"`);
  });
});

// Invented advisory-style body: every value below is fictional.
const SVG_DATA = "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=";
const FORMATTED_ADVISORY_HTML =
  '<h2 style="color: #b00020; text-align: center">Advisory EX-0001</h2>' +
  '<p>Severity: <span style="background-color: #ffe0e0; color: #b00020; font-weight: bold; padding: 2px 6px; border-radius: 4px">High</span></p>' +
  '<table border="1" cellpadding="4" cellspacing="0" width="100%" style="border-collapse: collapse; border: 1px solid #999999">' +
  "<caption>Affected builds</caption>" +
  '<colgroup><col width="30%" span="1"><col style="width: 70%"></colgroup>' +
  '<thead><tr><th bgcolor="#eeeeee" style="text-align: left">Build</th><th valign="top" align="left">Status</th></tr></thead>' +
  '<tbody><tr><td colspan="1" rowspan="1" style="padding: 4px 8px">1.2.3</td><td>Fixed</td></tr></tbody></table>' +
  '<ol start="3"><li value="7">Apply the update</li><li>Restart</li></ol>' +
  "<hr><p><del>old note</del> <small>fine print</small> <sub>1</sub><sup>2</sup> <mark>key</mark> <time>2026-01-01</time></p>" +
  '<pre style="white-space: pre-wrap; word-break: break-all"><code>run -v</code></pre>' +
  '<p><a href="https://example.com/advisory" target="_blank">Details</a></p>' +
  `<p><img src="${TINY_PNG}" alt="raster" width="16" height="16"><img src="${SVG_DATA}" alt="vector" title="v" width="16"></p>`;

describe("sanitizeRichTextHtml keeps formatting", () => {
  const doc = () => new DOMParser().parseFromString(sanitizeRichTextHtml(FORMATTED_ADVISORY_HTML), "text/html");

  it("keeps headings, coloured badges, tables with borders and column widths, lists, rules, code and links", () => {
    const d = doc();
    expect(d.querySelector("h2")?.getAttribute("style")).toBe("color: #b00020; text-align: center");
    expect(d.querySelector("p span")?.getAttribute("style")).toContain("background-color: #ffe0e0");
    expect(d.querySelector("p span")?.getAttribute("style")).toContain("border-radius: 4px");
    const table = d.querySelector("table");
    expect(table?.getAttribute("border")).toBe("1");
    expect(table?.getAttribute("cellpadding")).toBe("4");
    expect(table?.getAttribute("cellspacing")).toBe("0");
    expect(table?.getAttribute("width")).toBe("100%");
    expect(table?.getAttribute("style")).toContain("border-collapse: collapse");
    expect(d.querySelector("caption")?.textContent).toBe("Affected builds");
    expect(d.querySelectorAll("colgroup col")).toHaveLength(2);
    expect(d.querySelector("col")?.getAttribute("width")).toBe("30%");
    expect(d.querySelector("col + col")?.getAttribute("style")).toBe("width: 70%");
    expect(d.querySelector("th")?.getAttribute("bgcolor")).toBe("#eeeeee");
    expect(d.querySelector("th + th")?.getAttribute("valign")).toBe("top");
    expect(d.querySelector("td")?.getAttribute("colspan")).toBe("1");
    expect(d.querySelector("ol")?.getAttribute("start")).toBe("3");
    expect(d.querySelector("li")?.getAttribute("value")).toBe("7");
    expect(d.querySelector("hr")).not.toBeNull();
    for (const tag of ["del", "small", "sub", "sup", "mark", "time"]) expect(d.querySelector(tag)).not.toBeNull();
    expect(d.querySelector("pre")?.getAttribute("style")).toContain("white-space: pre-wrap");
    expect(d.querySelector("pre code")?.textContent).toBe("run -v");
    const link = d.querySelector("a");
    expect(link?.getAttribute("href")).toBe("https://example.com/advisory");
    expect(link?.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("keeps a raster and an svg base64 image, with their size, alt and title", () => {
    const imgs = Array.from(doc().querySelectorAll("img"));
    expect(imgs).toHaveLength(2);
    expect(imgs[0].getAttribute("src")).toBe(TINY_PNG);
    expect(imgs[0].getAttribute("width")).toBe("16");
    expect(imgs[1].getAttribute("src")).toBe(SVG_DATA);
    expect(imgs[1].getAttribute("title")).toBe("v");
  });

  it("does not turn the svg image source into an svg element", () => {
    expect(doc().querySelector("svg")).toBeNull();
  });
});

describe("sanitizeRichTextHtml refuses what the formatting allowlist does not cover", () => {
  const sanitize = sanitizeRichTextHtml;

  it("removes layering and layout properties but keeps the safe ones beside them", () => {
    const out = sanitize('<p style="position:fixed;top:0;left:0;z-index:9;display:none;opacity:0;color:red">x</p>');
    expect(out).toBe('<p style="color: red">x</p>');
  });

  it("drops a background url() and keeps the colour", () => {
    const out = sanitize('<p style="color:red;background-image:url(https://example.com/x.png)">x</p>');
    expect(out).toBe('<p style="color: red">x</p>');
    expect(sanitize('<p style="background:url(https://example.com/x.png)">x</p>')).toBe("<p>x</p>");
    expect(sanitize('<p style="background-color:url(https://example.com/x.png)">x</p>')).toBe("<p>x</p>");
    expect(sanitize('<p style="background:red">x</p>')).toBe("<p>x</p>");
  });

  it.each([
    ["negative margin", "margin:-20px"],
    ["negative margin side", "margin-left:0 -5px"],
    ["expression()", "width:expression(alert(1))"],
    ["var()", "color:var(x)"],
    ["backslash escape", "color:\\72 ed"],
    ["comment", "color:red/**/"],
    ["important", "color:red !important"],
    ["javascript", "color:javascript:alert(1)"],
    ["import", "color:@import"],
    ["image-set", "width:image-set(x 1x)"],
    ["too long", `font-family:${"a".repeat(201)}`],
    ["unbalanced quote", 'font-family:"a'],
    ["unknown function", "width:calc(100% - 1px)"],
    ["content", 'content:"x"'],
    ["cursor", "cursor:pointer"],
    ["pointer-events", "pointer-events:none"],
    ["transform", "transform:scale(9)"],
    ["clip", "clip:rect(0,0,0,0)"],
    ["float", "float:left"],
    ["visibility", "visibility:hidden"],
  ])("drops the declaration: %s", (_label, declaration) => {
    expect(sanitize(`<p style="${declaration}">x</p>`)).toBe("<p>x</p>");
  });

  it("keeps positive margins and padding", () => {
    expect(sanitize('<p style="margin: 0 auto 8px; padding-left: 4px">x</p>')).toBe(
      '<p style="margin: 0 auto 8px; padding-left: 4px">x</p>',
    );
  });

  it("removes a javascript: href but keeps the link text", () => {
    const out = sanitize('<a href="javascript:alert(1)">go</a>');
    expect(out).not.toContain("javascript");
    expect(out).toContain("go");
  });

  it("removes event handlers", () => {
    const out = sanitize('<img src="' + TINY_PNG + '" onerror="alert(1)"><p onclick="alert(1)">a</p>');
    expect(out).not.toMatch(/\son[a-z]+=/i);
  });

  it("removes forms, inputs and buttons, a remote image and svg elements", () => {
    const out = sanitize(
      '<form action="https://example.com"><input name="a"><button>go</button></form>' +
        '<img src="https://example.com/p.png"><svg><circle r="1"></circle></svg><p>ok</p>',
    );
    expect(out).not.toMatch(/<form|<input|<button|<img|<svg|<circle/i);
    expect(out).toContain("ok");
  });

  it("drops id, class, data-* and the unlisted attributes", () => {
    const out = sanitize('<p id="a" class="b" data-x="1" contenteditable="true" tabindex="0" hidden>x</p>');
    expect(out).toBe("<p>x</p>");
  });

  it("limits the table and list attributes to their own element and a plain value", () => {
    expect(sanitize('<p border="1" cellpadding="2" start="3" value="4" span="2" valign="top" bgcolor="red">x</p>')).toBe("<p>x</p>");
    expect(sanitize('<table border="javascript:1"><tbody><tr><td bgcolor="red;x">a</td></tr></tbody></table>')).toBe(
      "<table><tbody><tr><td>a</td></tr></tbody></table>",
    );
    expect(sanitize('<ol start="x"><li value="1e9">a</li></ol>')).toBe("<ol><li>a</li></ol>");
  });

  it("removes stylesheet, link, meta and base elements", () => {
    const out = sanitize('<style>p{color:red}</style><link rel="stylesheet" href="https://example.com/a.css"><meta http-equiv="refresh" content="0"><base href="https://example.com/"><p>x</p>');
    expect(out).toBe("<p>x</p>");
  });
});

describe("announcement renderers keep the same advisory formatting", () => {
  it.each([
    ["sanitizeAnnouncementHtml", sanitizeAnnouncementHtml],
    ["sanitizeBannerHtml", sanitizeBannerHtml],
    ["sanitizeStyledPreviewHtml", sanitizeStyledPreviewHtml],
    ["sanitizeRichTextHtml", sanitizeRichTextHtml],
  ])("%s keeps heading colour, table borders, column widths, rules, code and base64 images", (_name, fn) => {
    const d = new DOMParser().parseFromString(fn(FORMATTED_ADVISORY_HTML), "text/html");
    expect(d.querySelector("h2")?.getAttribute("style")).toContain("#b00020");
    expect(d.querySelector("table")?.getAttribute("border")).toBe("1");
    expect(d.querySelectorAll("colgroup col")).toHaveLength(2);
    expect(d.querySelector("hr")).not.toBeNull();
    expect(d.querySelector("pre")?.getAttribute("style")).toContain("white-space");
    expect(d.querySelector("ol")?.getAttribute("start")).toBe("3");
    const srcs = Array.from(d.querySelectorAll("img")).map((i) => i.getAttribute("src"));
    expect(srcs).toEqual([TINY_PNG, SVG_DATA]);
  });
});

describe("inline style value limits", () => {
  const kept = (declaration: string) => sanitizeRichTextHtml(`<p style="${declaration}">x</p>`) !== "<p>x</p>";

  it.each([
    "color", "background-color", "font-size", "line-height", "letter-spacing", "width", "height", "min-width",
    "max-width", "vertical-align", "border", "border-top", "border-width", "border-top-width", "border-radius",
    "border-top-left-radius", "border-spacing", "padding", "padding-left", "margin", "margin-top",
  ])("never keeps a negative value for %s", (property) => {
    for (const value of ["-1px", "-0.5em", "-10%", "-5", "1px -2px", "-0px"]) {
      if (property.includes("color")) continue;
      expect(kept(`${property}:${value}`), `${property}:${value}`).toBe(false);
    }
  });

  it.each([
    ["padding:32px", true], ["padding:33px", false], ["padding:2rem", true], ["padding:2.1em", false],
    ["padding:100%", true], ["padding:101%", false], ["padding:2px 4px 8px 12px", true], ["padding:1px 2px 3px 4px 5px", false],
    ["padding:24pt", true], ["padding:25pt", false], ["padding-top:9999px", false],
    ["margin:32px", true], ["margin:33px", false], ["margin:0 auto", true], ["margin-left:auto", true], ["margin:100%", true], ["margin:150%", false],
    ["border-width:32px", true], ["border-width:33px", false], ["border-width:thick", true], ["border-top-width:99px", false], ["border-width:50%", false],
    ["border:1px solid #999999", true], ["border:40px solid red", false], ["border:1px solid", true], ["border:1px solid red dotted", false],
    ["border-radius:100px", true], ["border-radius:101px", false], ["border-radius:50%", true], ["border-radius:51%", false],
    ["border-spacing:32px", true], ["border-spacing:33px", false], ["border-collapse:collapse", true], ["border-collapse:wide", false],
    ["font-size:8px", true], ["font-size:7px", false], ["font-size:48px", true], ["font-size:49px", false], ["font-size:3rem", true],
    ["font-size:3.1rem", false], ["font-size:0.5em", true], ["font-size:0.4em", false], ["font-size:300%", true], ["font-size:301%", false],
    ["font-size:50%", true], ["font-size:49%", false], ["font-size:12pt", true], ["font-size:37pt", false], ["font-size:large", true],
    ["font-size:enormous", false], ["font-size:12", false],
    ["line-height:3", true], ["line-height:3.1", false], ["line-height:1.5", true], ["line-height:64px", true], ["line-height:65px", false],
    ["line-height:normal", true], ["line-height:300%", true], ["line-height:301%", false], ["line-height:4em", true], ["line-height:4.1em", false],
    ["letter-spacing:8px", true], ["letter-spacing:9px", false], ["letter-spacing:0.5em", true], ["letter-spacing:0.6em", false],
    ["letter-spacing:normal", true], ["letter-spacing:5%", false],
    ["width:2000px", true], ["width:2001px", false], ["width:100%", true], ["width:101%", false], ["width:auto", true], ["width:125rem", true],
    ["width:126rem", false], ["height:99999px", false], ["height:2000px", true], ["min-width:3000px", false], ["max-width:none", true],
    ["max-width:100%", true], ["max-width:5000px", false],
    ["vertical-align:middle", true], ["vertical-align:top", true], ["vertical-align:16px", true], ["vertical-align:17px", false],
    ["vertical-align:50%", false], ["vertical-align:sideways", false],
    ["width:10vw", false], ["width:10ch", false], ["padding:10cm", false], ["font-size:12vh", false], ["width:10", false],
    ["width:abc", false], ["padding:1px;", true], ["font-weight:bold", true], ["font-weight:700", true], ["font-weight:9999", false],
    ["text-decoration:underline", true], ["text-decoration:underline red", true], ["text-decoration:blink5", false],
    ["text-align:center", true], ["text-align:5px", false], ["white-space:pre-wrap", true], ["list-style-type:decimal", true],
    ["font-family:Arial, sans-serif", true], ["font-family:12px", false],
  ])("%s is kept: %s", (declaration, expected) => {
    expect(kept(declaration)).toBe(expected);
  });

  it("keeps the badge, the table border and the column widths of the advisory fixture", () => {
    const out = sanitizeRichTextHtml(
      '<span style="background-color: #ffe0e0; color: #b00020; padding: 2px 6px; border-radius: 4px; font-size: 0.9em">High</span>' +
        '<table style="border-collapse: collapse; border: 1px solid #999999; width: 100%"><colgroup><col style="width: 30%"></colgroup></table>',
    );
    expect(out).toContain("padding: 2px 6px");
    expect(out).toContain("font-size: 0.9em");
    expect(out).toContain("border: 1px solid #999999");
    expect(out).toContain("width: 30%");
  });
});
