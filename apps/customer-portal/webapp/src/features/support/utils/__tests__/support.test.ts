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
import { describe, expect, it, vi } from "vitest";
import { DESCRIPTION_PURIFY_CONFIG } from "@utils/common";
import { sanitizeAnnouncementHtml } from "@features/announcements/utils/announcements";
import {
  downloadSizeOf,
  getAvailableCaseActions,
  getCallRequestStatusColor,
  getStatusColor,
  collapseCodeBlockWhitespace,
  collapseCommentSourceWhitespace,
  collapseHtmlSourceWhitespace,
  compareByCreatedOnThenId,
  computeMinScheduleDatetimeLocalForTimeZone,
  convertCodeTagsToHtml,
  dedupeAdjacentDuplicateMessages,
  deriveFilterLabels,
  extractInlineImageRefId,
  isInlineImageRefSrc,
  isNoveraOrBotSender,
  withSystemAuthor,
  SYSTEM_AUTHOR_LABEL,
  hasSingleCodeWrapper,
  hasSubmittableEditorContent,
  linkifyBareUrls,
  linkifyAndSanitizeComment,
  sanitizeCommentHtml,
  normalizeCaseTypeOptions,
  plainTextCommentToHtml,
  replaceInlineImageSources,
  resolveActionStateKey,
  stripCodeWrapper,
  toUtcEndOfDay,
  toUtcStartOfDay,
} from "@features/support/utils/support";

describe("extractInlineImageRefId", () => {
  it("extracts 32-char id from service-now style .iix paths", () => {
    expect(
      extractInlineImageRefId(
        "https://host/path/1234567890abcdef1234567890abcdef.iix?x=1",
      ),
    ).toBe("1234567890abcdef1234567890abcdef");
  });
});

describe("replaceInlineImageSources", () => {
  it("replaces matching inline image with preview url and keeps unmatched", () => {
    const html =
      "<p>Images</p><img src='/1234567890abcdef1234567890abcdef.iix' /><img src='/fedcba0987654321fedcba0987654321.iix' /><img src='/no-match.iix' />";
    const output = replaceInlineImageSources(html, [
      {
        id: "1234567890abcdef1234567890abcdef",
        previewUrl: "data:image/png;base64,AAA",
      },
    ]);

    expect(output).toContain('src="data:image/png;base64,AAA"');
    expect(output).toContain('src="/fedcba0987654321fedcba0987654321.iix"');
    expect(output).not.toContain("no-match");
  });

  it("matches a dashless .iix reference against a dashed attachment id (HAR regression)", () => {
    // comment.inlineAttachments[].id is a dashed UUID (entity-service converts
    // the ServiceNow sys_id before sending it), but a .iix src always carries
    // the dashless 32-char form -- a real case had this comparison fail for
    // every inline image, falling through to an unconverted fetch that 404'd.
    const html = '<img src="/9eee0466eb378750fcf5f5dabad0cd32.iix" />';
    const output = replaceInlineImageSources(html, [
      {
        id: "9eee0466-eb37-8750-fcf5-f5dabad0cd32",
        downloadUrl: "https://example.test/attachments/9eee0466-eb37-8750-fcf5-f5dabad0cd32/content",
      },
    ]);

    expect(output).toContain(
      'src="https://example.test/attachments/9eee0466-eb37-8750-fcf5-f5dabad0cd32/content"',
    );
  });
});

describe("code-wrapper helpers", () => {
  it("detects and strips only a single [code] wrapper", () => {
    const content = "[code]Hello[/code]";
    expect(hasSingleCodeWrapper(content)).toBe(true);
    expect(stripCodeWrapper(content)).toBe("Hello");
  });

  it("converts escaped or repeated [code] tags to html code blocks", () => {
    const content = "[code]A[/code][code]B[/code]";
    expect(convertCodeTagsToHtml(content)).toContain("<code>A</code>");
    expect(convertCodeTagsToHtml(content)).toContain("<code>B</code>");
  });
});

describe("hasSubmittableEditorContent", () => {
  it("accepts image-only rich text as submit-worthy", () => {
    expect(hasSubmittableEditorContent("<p><img src='x.png' /></p>")).toBe(true);
  });

  it("rejects empty html wrappers", () => {
    expect(hasSubmittableEditorContent("<p>   </p>")).toBe(false);
  });
});

describe("normalizeCaseTypeOptions", () => {
  it("filters announcement and merges query+incident as Case option", () => {
    const normalized = normalizeCaseTypeOptions([
      { id: "1", label: "Announcement" },
      { id: "2", label: "Incident" },
      { id: "3", label: "Query" },
      { id: "4", label: "Task" },
    ]);

    expect(normalized).toEqual([
      { label: "Task", value: "4" },
      { label: "Case", value: "2,3" },
    ]);
  });
});

describe("isNoveraOrBotSender", () => {
  it("still recognizes the literal name 'Novera'", () => {
    expect(isNoveraOrBotSender("Novera", "comment")).toBe(true);
  });

  it("still recognizes an explicit bot type", () => {
    expect(isNoveraOrBotSender("", "bot")).toBe(true);
  });

  // Regression: the real GET /conversations/{id}/messages response sends
  // createdBy: "" for a Novera reply, not the literal name "Novera" -- every
  // real human message in this feed has a non-empty createdBy, so an empty
  // one is itself the bot signal.
  it("treats an empty createdBy as Novera, even with an ordinary 'comment' type", () => {
    expect(isNoveraOrBotSender("", "comment")).toBe(true);
    expect(isNoveraOrBotSender(null, "comment")).toBe(true);
    expect(isNoveraOrBotSender(undefined, undefined)).toBe(true);
  });

  it("does not flag a real person's message", () => {
    expect(isNoveraOrBotSender("Alice", "comment")).toBe(false);
  });
});

describe("compareByCreatedOnThenId", () => {
  it("orders human comment before bot when timestamps tie", () => {
    const rows = [
      { id: "2", createdOn: "2026-02-01 10:00:00", createdBy: "Novera", type: "bot" },
      { id: "1", createdOn: "2026-02-01 10:00:00", createdBy: "Alice", type: "human" },
    ];
    rows.sort(compareByCreatedOnThenId);

    expect(rows.map((r) => r.id)).toEqual(["1", "2"]);
  });

  // Regression: the real conversation transcript stores a Novera reply with
  // createdBy: "" (not the name "Novera") and only whole-second timestamp
  // precision, so a user's question and Novera's answer often share an
  // identical createdOn -- without isNoveraOrBotSender recognizing the empty
  // createdBy, this tie fell through to an effectively arbitrary id compare,
  // and the bot's reply could render above the question that caused it.
  it("orders the user's question before Novera's empty-createdBy reply when timestamps tie", () => {
    const rows = [
      { id: "reply-1", createdOn: "2026-06-24T16:19:34Z", createdBy: "", type: "comment" },
      {
        id: "question-1",
        createdOn: "2026-06-24T16:19:34Z",
        createdBy: "Jane Doe",
        type: "comment",
      },
    ];
    rows.sort(compareByCreatedOnThenId);

    expect(rows.map((r) => r.id)).toEqual(["question-1", "reply-1"]);
  });
});

// Regression: digiops-cs#3424 — a chat's history showed the same question
// and answer twice, with identical timestamps, for the first exchange of a
// new conversation. Fixed at the display layer: collapse a message that
// exactly repeats the one immediately before it (same content, author and
// createdOn), regardless of why the duplicate row exists.
describe("dedupeAdjacentDuplicateMessages", () => {
  it("collapses a back-to-back exact duplicate (same content/author/createdOn)", () => {
    const rows = [
      { id: "1", content: "First question", createdBy: "customer@example.test", createdOn: "2026-10-11 08:19:00" },
      { id: "2", content: "First question", createdBy: "customer@example.test", createdOn: "2026-10-11 08:19:00" },
      { id: "3", content: "First answer", createdBy: "Novera", createdOn: "2026-10-11 08:19:05" },
      { id: "4", content: "First answer", createdBy: "Novera", createdOn: "2026-10-11 08:19:05" },
    ];

    expect(dedupeAdjacentDuplicateMessages(rows).map((m) => m.id)).toEqual([
      "1",
      "3",
    ]);
  });

  it("keeps two messages with identical text sent at genuinely different times", () => {
    const rows = [
      { id: "1", content: "ok", createdBy: "customer@example.test", createdOn: "2026-10-11 08:19:00" },
      { id: "2", content: "ok", createdBy: "customer@example.test", createdOn: "2026-10-11 08:25:00" },
    ];

    expect(dedupeAdjacentDuplicateMessages(rows).map((m) => m.id)).toEqual([
      "1",
      "2",
    ]);
  });

  it("keeps two different authors' messages even if content and timestamp coincide", () => {
    const rows = [
      { id: "1", content: "test", createdBy: "customer@example.test", createdOn: "2026-10-11 08:19:00" },
      { id: "2", content: "test", createdBy: "Novera", createdOn: "2026-10-11 08:19:00" },
    ];

    expect(dedupeAdjacentDuplicateMessages(rows).map((m) => m.id)).toEqual([
      "1",
      "2",
    ]);
  });

  it("does not collapse a non-adjacent repeat (e.g. the same question asked again later)", () => {
    const rows = [
      { id: "1", content: "test", createdBy: "customer@example.test", createdOn: "2026-10-11 08:19:00" },
      { id: "2", content: "Hi there!", createdBy: "Novera", createdOn: "2026-10-11 08:19:05" },
      { id: "3", content: "test", createdBy: "customer@example.test", createdOn: "2026-10-11 08:20:00" },
    ];

    expect(dedupeAdjacentDuplicateMessages(rows).map((m) => m.id)).toEqual([
      "1",
      "2",
      "3",
    ]);
  });

  it("returns an empty array unchanged", () => {
    expect(dedupeAdjacentDuplicateMessages([])).toEqual([]);
  });

  // Regression for a CodeRabbit finding on an earlier version of this
  // function (verified before acting on it): since createdOn here is only
  // whole-second resolution, an exact-match check with no scope limit could
  // have silently dropped a real, independent repeat anywhere in a long
  // conversation if it coincidentally landed in the same second as an
  // earlier turn. Scoping collapsing to the opening exchange closes that —
  // this asserts a later, genuinely-adjacent exact match past the opening
  // exchange survives untouched.
  it("keeps an exact adjacent match past the opening exchange (not eligible for collapsing there)", () => {
    const rows = [
      { id: "1", content: "question one", createdBy: "customer@example.test", createdOn: "2026-10-11 08:19:00" },
      { id: "2", content: "answer one", createdBy: "Novera", createdOn: "2026-10-11 08:19:05" },
      { id: "3", content: "question two", createdBy: "customer@example.test", createdOn: "2026-10-11 08:25:00" },
      { id: "4", content: "question two", createdBy: "customer@example.test", createdOn: "2026-10-11 08:25:00" },
    ];

    expect(dedupeAdjacentDuplicateMessages(rows).map((m) => m.id)).toEqual([
      "1",
      "2",
      "3",
      "4",
    ]);
  });
});

describe("linkifyBareUrls", () => {
  it("linkifies plain urls but skips href values", () => {
    const html = '<a href="https://already.linked">ok</a> visit https://wso2.com/docs';
    const output = linkifyBareUrls(html);

    expect(output).toContain('<a href="https://already.linked">ok</a>');
    expect(output).toContain(
      '<a href="https://wso2.com/docs" target="_blank" rel="noopener noreferrer"',
    );
  });

  it("never rewrites a url inside a tag attribute (img src)", () => {
    const html =
      '<p><img src="https://wso2.service-now.com/d29f3f669773c350182338f11153af3f.iix"></p>';

    expect(linkifyBareUrls(html)).toBe(html);
  });

  it("does not wrap text that is already inside an anchor", () => {
    const html = '<a href="https://wso2.com">https://wso2.com</a> and https://wso2.com/x';
    const output = linkifyBareUrls(html);

    expect(output.startsWith('<a href="https://wso2.com">https://wso2.com</a> and ')).toBe(true);
    expect(output.match(/<a /g)).toHaveLength(2);
  });
});

describe("sanitizeCommentHtml (strict comment profile)", () => {
  it("strips <style> blocks", () => {
    const out = sanitizeCommentHtml("<p>hi</p><style>body{display:none}</style>");
    expect(out).not.toContain("<style");
    expect(out).not.toContain("display:none");
  });

  it("strips forms and form controls", () => {
    const out = sanitizeCommentHtml(
      '<form action="https://example.com"><input name="q"><button>Go</button><select><option>a</option></select><textarea>t</textarea></form>',
    );
    for (const tag of ["<form", "<input", "<button", "<select", "<textarea"]) {
      expect(out).not.toContain(tag);
    }
  });

  it("strips javascript: hrefs", () => {
    expect(sanitizeCommentHtml('<a href="javascript:alert(1)">x</a>')).not.toContain("javascript:");
  });

  it("strips event handlers", () => {
    const out = sanitizeCommentHtml(
      '<img src=x onerror=alert(1)><p onclick="alert(1)">a</p><div onmouseover="alert(1)">b</div>',
    );
    expect(out).not.toMatch(/\son[a-z]+=/i);
    expect(out).not.toContain("alert(1)");
  });

  it("strips formaction and inline style attributes", () => {
    const out = sanitizeCommentHtml(
      '<button formaction="https://example.com/x">b</button><p style="position:fixed;top:0">s</p>',
    );
    expect(out).not.toContain("formaction");
    expect(out).not.toContain("style=");
  });

  it("strips svg, math, iframe, object and embed", () => {
    const out = sanitizeCommentHtml(
      '<svg><circle/></svg><math><mi>x</mi></math><iframe src="https://example.com"></iframe><object data="x"></object><embed src="x">',
    );
    for (const tag of ["<svg", "<math", "<iframe", "<object", "<embed"]) {
      expect(out).not.toContain(tag);
    }
  });

  it("drops non-http(s)/mailto hrefs", () => {
    expect(sanitizeCommentHtml('<a href="data:image/png;base64,AAAA">x</a>')).not.toContain("href=");
    expect(sanitizeCommentHtml('<a href="ftp://example.com/x">x</a>')).not.toContain("href=");
  });

  it.each([
    ["base64 svg", "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="],
    ["base64 svg, upper case", "DATA:IMAGE/SVG+XML;BASE64,PHN2Zz48L3N2Zz4="],
    ["base64 svg with a charset parameter", "data:image/svg+xml;charset=utf-8;base64,PHN2Zz48L3N2Zz4="],
    ["non-base64 svg", "data:image/svg+xml,%3Csvg%3E%3C/svg%3E"],
    ["utf8 svg", "data:image/svg+xml;utf8,%3Csvg%3E%3C/svg%3E"],
  ])("removes the href of an anchor that points at a %s data URI", (_label, href) => {
    const out = sanitizeCommentHtml(`<p><a href="${href}">x</a></p>`);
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
    expect(sanitizeCommentHtml(`<p>a<img src="${src}" alt="x">b</p>`)).toBe("<p>ab</p>");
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
    expect(sanitizeCommentHtml(`<img src="${src}" alt="x">`)).toContain(`src="${src}"`);
  });

  it.each([
    ["a query", "https://files.example.com/0123456789abcdef0123456789abcdef.iix?x=1"],
    ["a fragment", "https://files.example.com/0123456789abcdef0123456789abcdef.iix#f"],
    ["a path prefix", "https://files.example.com/a/b/0123456789abcdef0123456789abcdef.iix"],
    ["a path prefix and a query", "https://files.example.com/a/b/0123456789abcdef0123456789abcdef.iix?x=1&y=2"],
    ["a path prefix and a fragment", "https://files.example.com/a/0123456789abcdef0123456789abcdef.iix#f"],
  ])("rewrites a legacy absolute .iix image URL with %s to the bare reference", (_label, src) => {
    const out = sanitizeCommentHtml(`<img src="${src}" alt="x">`);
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
    expect(sanitizeCommentHtml(`<p>a<img src="${src}" alt="x">b</p>`)).toBe("<p>ab</p>");
  });

  it("rewrites a legacy absolute .iix image URL to its attachment reference", () => {
    const out = sanitizeCommentHtml(
      '<img src="https://files.example.com/00000000000000000000000000000000.iix" alt="x">',
    );
    expect(out).toContain('src="/00000000000000000000000000000000.iix"');
    expect(out).not.toContain("files.example.com");
  });

  it("keeps an already-resolved attachment URL only when it is on the allowlist", () => {
    const url = "https://files.example.com/download/00000000-0000-0000-0000-000000000000?v=1";
    const html = `<img src="${url}" alt="x">`;
    expect(sanitizeCommentHtml(html)).toBe("");
    expect(sanitizeCommentHtml(html, { allowedImageSrcs: new Set([url]) })).toContain(`src="${url}"`);
    expect(
      sanitizeCommentHtml('<img src="https://example.com/other.png">', {
        allowedImageSrcs: new Set([url]),
      }),
    ).toBe("");
  });

  it.each([
    "data:image/png;base64,iVBORw0KGgo=",
    "data:image/jpeg;base64,/9j/4AAQSkZJRg==",
    "data:image/jpg;base64,/9j/4AAQSkZJRg==",
    "data:image/gif;base64,R0lGODlhAQABAAAAACw=",
    "data:image/webp;base64,UklGRgAAAABXRUJQ",
    "DATA:IMAGE/PNG;BASE64,iVBORw0KGgoAAAAN",
    "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=",
  ])("keeps a base64 image by default: %s", (src) => {
    expect(sanitizeCommentHtml(`<p><img src="${src}" alt="x"></p>`)).toContain(`src="${src}"`);
    expect(sanitizeCommentHtml(`<p><img src="${src}" alt="x"></p>`, { allowDataImages: true })).toContain(
      `src="${src}"`,
    );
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
    ["trailing junk", 'data:image/png;base64,iVBORw0K" onerror="x'],
    ["empty payload", "data:image/png;base64,"],
    ["javascript", "javascript:alert(1)"],
    ["remote https", "https://example.com/p.png"],
    ["remote http", "http://example.com/p.png"],
  ])("drops an image with %s source", (_label, src) => {
    const out = sanitizeCommentHtml(`<p>a<img src='${src}' alt="x">b</p>`, { allowDataImages: true });
    expect(out).not.toContain("<img");
  });

  it("keeps a data image next to a dropped remote image", () => {
    const png = "data:image/png;base64,iVBORw0KGgo=";
    const out = sanitizeCommentHtml(`<p><img src="https://example.com/p.png"><img src="${png}" alt="k"></p>`);
    expect(out.match(/<img/g)).toHaveLength(1);
    expect(out).toContain(png);
    expect(out).not.toContain("example.com");
  });

  it("keeps safe formatting, lists, links, images and tables", () => {
    const out = sanitizeCommentHtml(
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

  it("keeps target=_blank only with rel=noopener noreferrer", () => {
    const out = sanitizeCommentHtml('<a href="https://example.com" target="_blank">x</a>');
    expect(out).toContain('target="_blank"');
    expect(out).toContain('rel="noopener noreferrer"');
    expect(sanitizeCommentHtml('<a href="https://example.com" target="_top">x</a>')).not.toContain("target=");
  });

  it("keeps the editor's nested-list wrapper marker on an li, with a fixed style and no other class or style", () => {
    const out = sanitizeCommentHtml(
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
    expect(sanitizeCommentHtml(out)).toBe(out);
  });

  it("is separate from the description policy that change requests and case descriptions use", () => {
    const html = '<p style="color:red">x</p><a href="/kb/1">k</a>';
    const description = DOMPurify.sanitize(html, DESCRIPTION_PURIFY_CONFIG);
    expect(description).toContain("color:red");
    expect(description).toContain('href="/kb/1"');
    const comment = sanitizeCommentHtml(html);
    expect(comment).toContain("color: red");
    expect(comment).not.toContain("href=");
  });
});

const TINY_PNG_B64 = "data:image/png;base64,iVBORw0KGgo=";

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
  `<p><img src="${TINY_PNG_B64}" alt="raster" width="16" height="16"><img src="${SVG_DATA}" alt="vector" title="v" width="16"></p>`;

describe("sanitizeCommentHtml keeps formatting", () => {
  const doc = () => new DOMParser().parseFromString(sanitizeCommentHtml(FORMATTED_ADVISORY_HTML), "text/html");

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
    expect(imgs[0].getAttribute("src")).toBe(TINY_PNG_B64);
    expect(imgs[0].getAttribute("width")).toBe("16");
    expect(imgs[1].getAttribute("src")).toBe(SVG_DATA);
    expect(imgs[1].getAttribute("title")).toBe("v");
  });

  it("does not turn the svg image source into an svg element", () => {
    expect(doc().querySelector("svg")).toBeNull();
  });
});

describe("sanitizeCommentHtml refuses what the formatting allowlist does not cover", () => {
  const sanitize = (html: string) => sanitizeCommentHtml(html);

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
    const out = sanitize('<img src="' + TINY_PNG_B64 + '" onerror="alert(1)"><p onclick="alert(1)">a</p>');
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
    ["sanitizeCommentHtml", sanitizeCommentHtml],
  ])("%s keeps heading colour, table borders, column widths, rules, code and base64 images", (_name, fn) => {
    const d = new DOMParser().parseFromString(fn(FORMATTED_ADVISORY_HTML), "text/html");
    expect(d.querySelector("h2")?.getAttribute("style")).toContain("#b00020");
    expect(d.querySelector("table")?.getAttribute("border")).toBe("1");
    expect(d.querySelectorAll("colgroup col")).toHaveLength(2);
    expect(d.querySelector("hr")).not.toBeNull();
    expect(d.querySelector("pre")?.getAttribute("style")).toContain("white-space");
    expect(d.querySelector("ol")?.getAttribute("start")).toBe("3");
    const srcs = Array.from(d.querySelectorAll("img")).map((i) => i.getAttribute("src"));
    expect(srcs).toEqual([TINY_PNG_B64, SVG_DATA]);
  });
});

describe("inline style value limits", () => {
  const kept = (declaration: string) => sanitizeCommentHtml(`<p style="${declaration}">x</p>`) !== "<p>x</p>";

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
    const out = sanitizeCommentHtml(
      '<span style="background-color: #ffe0e0; color: #b00020; padding: 2px 6px; border-radius: 4px; font-size: 0.9em">High</span>' +
        '<table style="border-collapse: collapse; border: 1px solid #999999; width: 100%"><colgroup><col style="width: 30%"></colgroup></table>',
    );
    expect(out).toContain("padding: 2px 6px");
    expect(out).toContain("font-size: 0.9em");
    expect(out).toContain("border: 1px solid #999999");
    expect(out).toContain("width: 30%");
  });
});

describe("linkifyAndSanitizeComment", () => {
  const mixedInputs = [
    'see https://example.com/a<img src=x onerror=alert(1)>',
    '<img alt="x>https://example.com/a" src=x onerror=alert(1)>',
    'https://example.com/a<style>p{display:none}</style><form><input name=q></form>',
    '<p title="https://example.com/a" onclick="alert(1)">https://example.com/b</p><svg onload=alert(1)>',
  ];

  it("linkifies a bare URL and keeps it as sanitiser-approved output", () => {
    const out = linkifyAndSanitizeComment("<p>visit https://example.com/docs now</p>");
    expect(out).toContain('href="https://example.com/docs"');
    expect(out).toContain('rel="noopener noreferrer"');
    expect(out).not.toContain("style=");
  });

  it.each(mixedInputs)("keeps only allowed markup next to a bare URL: %s", (input) => {
    const out = linkifyAndSanitizeComment(input);
    const doc = new DOMParser().parseFromString(out, "text/html");
    expect(doc.querySelector("style, form, input, button, svg, script, iframe")).toBeNull();
    for (const el of Array.from(doc.body.querySelectorAll("*"))) {
      for (const attr of Array.from(el.attributes)) {
        expect(attr.name.startsWith("on")).toBe(false);
        expect(attr.name).not.toBe("style");
      }
    }
    // Sanitiser-approved means a second pass changes nothing.
    expect(sanitizeCommentHtml(out)).toBe(out);
  });
});

// Regression tests: a Date with fewer than 4 digits in its year (reachable
// live from a partially-typed MUI DatePicker year section) used to
// serialize into a malformed, non-zero-padded RFC3339 string (e.g.
// "2-01-10T00:00:00Z") that entity-service's filter parser rejected with a
// 400. Month/day were already zero-padded; only the year was missed.
describe("toUtcStartOfDay", () => {
  it("zero-pads a short year to 4 digits", () => {
    // new Date(2, 0, 10) would NOT give year 2 -- the Date constructor
    // special-cases a 0-99 year argument as 1900+year. setFullYear has no
    // such special-casing, so it's the only way to construct a genuinely
    // short year for this test.
    const date = new Date(2026, 0, 10);
    date.setFullYear(2);
    expect(toUtcStartOfDay(date)).toBe("0002-01-10T00:00:00Z");
  });

  it("formats a normal 4-digit year unchanged", () => {
    const date = new Date(2026, 0, 10);
    expect(toUtcStartOfDay(date)).toBe("2026-01-10T00:00:00Z");
  });
});

// Regression test: a picker that doesn't know the real per-priority lead
// time must never be MORE permissive than the strictest real rule. Reported
// live: entity-service's severityBasedAllocationTime is currently always
// empty (no per-severity SLA-allocation-time table exists yet), so
// allocationMinutes is undefined for every case -- including a
// Catastrophic/P0 case, which ServiceNow's own CallRequestUtils requires at
// least 15 minutes' lead time for. The old "now + 1 minute" fallback let the
// picker accept a time the backend then rejected.
describe("computeMinScheduleDatetimeLocalForTimeZone", () => {
  const UTC = "UTC";

  it("falls back to the backend's own safe default (300 minutes) when allocationMinutes is undefined", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-10-11T09:00:00.000Z"));
    try {
      const result = computeMinScheduleDatetimeLocalForTimeZone(
        undefined,
        UTC,
      );
      // 09:00 + 300 minutes = 14:00, rounded up to the next 5-minute mark
      // (already on one).
      expect(result).toBe("2026-10-11T14:00");
    } finally {
      vi.useRealTimers();
    }
  });

  it("falls back to the same safe default for null/NaN/negative allocationMinutes", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-10-11T09:00:00.000Z"));
    try {
      const expected = "2026-10-11T14:00";
      expect(computeMinScheduleDatetimeLocalForTimeZone(null, UTC)).toBe(
        expected,
      );
      expect(computeMinScheduleDatetimeLocalForTimeZone(NaN, UTC)).toBe(
        expected,
      );
      expect(computeMinScheduleDatetimeLocalForTimeZone(-5, UTC)).toBe(
        expected,
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it("uses the real allocation when one is actually known", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-10-11T09:00:00.000Z"));
    try {
      // ServiceNow's own Catastrophic/P0 offset.
      const result = computeMinScheduleDatetimeLocalForTimeZone(15, UTC);
      expect(result).toBe("2026-10-11T09:15");
    } finally {
      vi.useRealTimers();
    }
  });

  it("never returns a time earlier than now + 1 minute, even with a real allocation", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-10-11T09:00:00.000Z"));
    try {
      const result = computeMinScheduleDatetimeLocalForTimeZone(0, UTC);
      expect(result >= "2026-10-11T09:01").toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("toUtcEndOfDay", () => {
  it("zero-pads a short year to 4 digits", () => {
    const date = new Date(2026, 0, 10);
    date.setFullYear(2);
    expect(toUtcEndOfDay(date)).toBe("0002-01-11T00:00:00Z");
  });

  it("formats a normal 4-digit year unchanged", () => {
    const date = new Date(2026, 0, 10);
    expect(toUtcEndOfDay(date)).toBe("2026-01-11T00:00:00Z");
  });
});

// Content migrated from the legacy data source carries inline images as a bare
// attachment id (`<img src="/<uuid>">`) with no `.iix` suffix.
describe("bare attachment-id srcs (migrated content)", () => {
  const UUID = "0f15cbcc-c36b-8310-af2f-404599013196";
  const HEX = UUID.replace(/-/g, "");

  it.each([
    ["hyphenated uuid with leading slash", `/${UUID}`, HEX],
    ["hyphenated uuid without leading slash", UUID, HEX],
    ["uppercase hyphenated uuid", `/${UUID.toUpperCase()}`, HEX],
    ["hyphenated uuid with .iix", `/${UUID}.iix`, HEX],
    ["32-hex id with leading slash", `/${HEX}`, HEX],
    ["32-hex id without leading slash", HEX, HEX],
    ["surrounding whitespace", `  /${UUID} `, HEX],
  ])("treats %s as an attachment reference", (_name, src, id) => {
    expect(isInlineImageRefSrc(src)).toBe(true);
    expect(extractInlineImageRefId(src)).toBe(id);
  });

  it("keeps existing .iix behaviour unchanged", () => {
    expect(isInlineImageRefSrc(`/${HEX}.iix`)).toBe(true);
    expect(extractInlineImageRefId(`/${HEX}.iix`)).toBe(HEX);
    expect(extractInlineImageRefId(`https://host/${HEX}.iix`)).toBe(HEX);
    expect(isInlineImageRefSrc("/no-match.iix")).toBe(true);
  });

  it.each([
    ["query string", `/${UUID}?x=1`],
    ["extra path segment", `/images/${UUID}`],
    ["absolute url", `https://host/${UUID}`],
    ["protocol-relative", `//${UUID}`],
    ["double leading slash", `//${HEX}`],
    ["other extension", `/${UUID}.png`],
    ["data uri", "data:image/png;base64,AAAA"],
    ["short hex", "/abc123"],
    ["malformed uuid", "/0f15cbcc-c36b-8310-af2f-40459901319"],
  ])("does not treat %s as an attachment reference", (_name, src) => {
    expect(isInlineImageRefSrc(src)).toBe(false);
  });

  it("replaces a bare-uuid src when the attachment id is the 32-hex form", () => {
    const out = replaceInlineImageSources(`<p><img src="/${UUID}"><br></p>`, [
      { id: HEX, previewUrl: "data:image/png;base64,AAA" },
    ]);
    expect(out).toContain('src="data:image/png;base64,AAA"');
  });

  it("leaves a bare-uuid src untouched when no attachment matches", () => {
    const out = replaceInlineImageSources(`<img src="/${UUID}">`, [
      { id: "ffffffffffffffffffffffffffffffff", previewUrl: "data:x" },
    ]);
    expect(out).toContain(`src="/${UUID}"`);
  });
});

describe("deriveFilterLabels", () => {
  it("words the state filter as Status, like every other list page", () => {
    expect(deriveFilterLabels("state")).toEqual({
      label: "Status",
      allLabel: "All Statuses",
    });
  });

  it("matches the label and all-option of the status filter", () => {
    expect(deriveFilterLabels("state")).toEqual(deriveFilterLabels("status"));
  });

  it("keeps capitalising and pluralising other ids", () => {
    expect(deriveFilterLabels("severity")).toEqual({
      label: "Severity",
      allLabel: "All Severities",
    });
    expect(deriveFilterLabels("impact")).toEqual({
      label: "Impact",
      allLabel: "All Impacts",
    });
    expect(deriveFilterLabels("caseType")).toEqual({
      label: "Case Type",
      allLabel: "All Case Types",
    });
    expect(deriveFilterLabels("createdBy")).toEqual({
      label: "Created By",
      allLabel: "All Users",
    });
    expect(deriveFilterLabels("status")).toEqual({
      label: "Status",
      allLabel: "All Statuses",
    });
  });
});

describe("collapseHtmlSourceWhitespace", () => {
  it("drops the newlines between laid-out block elements, \\r\\n included", () => {
    expect(collapseHtmlSourceWhitespace("<p>One</p>\r\n<p>Two</p>\r\n<p>Three</p>")).toBe(
      "<p>One</p><p>Two</p><p>Three</p>",
    );
  });

  it("joins a hand-wrapped paragraph and drops the indentation", () => {
    expect(
      collapseHtmlSourceWhitespace("<p>Wrapped by hand\r\n   at a fixed width.</p>\r\n<p>Next.</p>"),
    ).toBe("<p>Wrapped by hand at a fixed width.</p><p>Next.</p>");
  });

  it("joins hard-wrapped list items and drops the indentation", () => {
    const source =
      "<ul>\n  <li>First point\n    continues here.<br>\n    Second line.\n  </li>\n</ul>";
    expect(collapseHtmlSourceWhitespace(source)).toBe(
      "<ul><li>First point continues here.<br>Second line.</li></ul>",
    );
  });

  it("keeps a single space between inline elements that were on separate lines", () => {
    expect(collapseHtmlSourceWhitespace("<p>\n  Use <b>one</b>\n  <i>two</i> now\n</p>")).toBe(
      "<p>Use <b>one</b> <i>two</i> now</p>",
    );
  });

  it("leaves a <pre> block and a <code> snippet exactly as written", () => {
    const source =
      "<p>Run:</p>\n<pre>line one\n  line two</pre>\n<p>Then <code>a\nb</code> done</p>";
    expect(collapseHtmlSourceWhitespace(source)).toBe(
      "<p>Run:</p><pre>line one\n  line two</pre><p>Then <code>a\nb</code> done</p>",
    );
  });

  it("keeps a space either side of inline code that sat on its own lines", () => {
    expect(collapseHtmlSourceWhitespace("<p>\n  Set <code>x=1</code>\n  then restart\n</p>")).toBe(
      "<p>Set <code>x=1</code> then restart</p>",
    );
  });

  it("leaves plain text and editor output alone", () => {
    const text = "Line one\nLine two\n\nLine four";
    expect(collapseHtmlSourceWhitespace(text)).toBe(text);
    const editor = "<p>Two  spaces</p><p>Next<br>line</p>";
    expect(collapseHtmlSourceWhitespace(editor)).toBe(editor);
  });

  it("keeps the line breaks of a note that only mixes in a stray <br>", () => {
    const note = "Line one\nLine two<br>Line three";
    expect(collapseHtmlSourceWhitespace(note)).toBe(note);
  });

  it("trims a newline at the very start and end of the body", () => {
    expect(collapseHtmlSourceWhitespace("\r\n<p>One</p>\r\n")).toBe("<p>One</p>");
  });
});

describe("plainTextCommentToHtml", () => {
  it("converts a plain-text comment's real line breaks into <br>", () => {
    expect(
      plainTextCommentToHtml(
        "Hello,\n\nPlease let us know whether you need further support for this case. Please note that if you are unable to respond, the case will be closed off after one week.\n\nThanks,\nWSO2 Team",
      ),
    ).toBe(
      "Hello,<br><br>Please let us know whether you need further support for this case. Please note that if you are unable to respond, the case will be closed off after one week.<br><br>Thanks,<br>WSO2 Team",
    );
  });

  it("handles \\r\\n the same as \\n", () => {
    expect(plainTextCommentToHtml("Line one\r\nLine two")).toBe("Line one<br>Line two");
  });

  it("inserts a blank line after a greeting and before a sign-off even with only a single Enter", () => {
    expect(
      plainTextCommentToHtml(
        "Hello,\nPlease let us know whether you need further support for this case. Please note that if you are unable to respond, the case will be closed off after one week.\nThanks,\nWSO2 Team",
      ),
    ).toBe(
      "Hello,<br><br>Please let us know whether you need further support for this case. Please note that if you are unable to respond, the case will be closed off after one week.<br><br>Thanks,<br>WSO2 Team",
    );
  });

  it("does not add a second blank line when the author already left one", () => {
    expect(plainTextCommentToHtml("Hello,\n\nBody\n\nThanks,")).toBe("Hello,<br><br>Body<br><br>Thanks,");
  });

  it("does not add spacing around a sentence that merely starts with thanks", () => {
    expect(plainTextCommentToHtml("Line one\nThanks for your patience\nLine three")).toBe(
      "Line one<br>Thanks for your patience<br>Line three",
    );
  });

  it("does not treat a greeting-worded sentence with its own comma as an opening greeting", () => {
    expect(plainTextCommentToHtml("Hi, I checked the configuration,\nand it looks good.")).toBe(
      "Hi, I checked the configuration,<br>and it looks good.",
    );
  });

  it("adds a blank line before a sign-off with an escaped ampersand", () => {
    expect(plainTextCommentToHtml("Body\nThanks & Regards,")).toBe("Body<br><br>Thanks &amp; Regards,");
  });

  it("HTML-escapes a literal <, >, &, quote the author typed as plain text", () => {
    expect(plainTextCommentToHtml("Use < and > and & and \"quotes\" and it's")).toBe(
      "Use &lt; and &gt; and &amp; and &quot;quotes&quot; and it&#39;s",
    );
  });

  it("is a no-op for content that already contains real HTML markup", () => {
    const html = "<p>Already HTML\nwith a newline</p>";
    expect(plainTextCommentToHtml(html)).toBe(html);
  });

  it("is a no-op for content carrying a ServiceNow [code] marker, even with no HTML tags", () => {
    const withCode = "Intro\n[code]raw markup[/code]\nTail";
    expect(plainTextCommentToHtml(withCode)).toBe(withCode);
  });

  it("returns an empty string for empty/non-string input", () => {
    expect(plainTextCommentToHtml("")).toBe("");
    // @ts-expect-error -- exercising the runtime guard for non-string input
    expect(plainTextCommentToHtml(null)).toBe("");
  });
});

describe("collapseCodeBlockWhitespace / collapseCommentSourceWhitespace", () => {
  it("collapses only inside the [code] block and leaves the text around it alone", () => {
    const source =
      "Intro line\nnext line\n[code]<ul>\n  <li>One</li>\n</ul>[/code]\nTail text\nmore";
    expect(collapseCodeBlockWhitespace(source)).toBe(
      "Intro line\nnext line\n[code]<ul><li>One</li></ul>[/code]\nTail text\nmore",
    );
  });

  it("keeps the legacy escaped markers as written", () => {
    expect(collapseCodeBlockWhitespace("[\\code]<p>a</p>\n<p>b</p>[\\/code]")).toBe(
      "[\\code]<p>a</p><p>b</p>[\\/code]",
    );
  });

  it("leaves an inline [code] snippet with no markup, and its newlines, alone", () => {
    const source = "Run [code]line one\nline two[/code] now";
    expect(collapseCodeBlockWhitespace(source)).toBe(source);
  });

  it("also cleans laid-out HTML written outside the [code] blocks", () => {
    const source =
      "<div>\r\n  <p>Intro</p>\r\n</div>\r\n[code]<ul>\r\n  <li>One</li>\r\n</ul>[/code]\r\n<div>\r\n  <p>Outro</p>\r\n</div>";
    expect(collapseCodeBlockWhitespace(source)).toBe(
      "<div><p>Intro</p></div>[code]<ul><li>One</li></ul>[/code]<div><p>Outro</p></div>",
    );
  });

  it("judges a newline beside a block against its neighbours, so inline spacing survives", () => {
    const source =
      "<p>\r\n  See <b>this</b>\r\n[code]<b>that</b>[/code]\r\n  then stop\r\n</p>";
    expect(collapseCodeBlockWhitespace(source)).toBe(
      "<p>See <b>this</b> [code]<b>that</b>[/code] then stop</p>",
    );
  });

  it("does not let markup inside a block turn the plain text around it into laid-out HTML", () => {
    const source = "Line one\nLine two\n[code]<p>a</p>\n<p>b</p>[/code]\nLine three\nLine four";
    expect(collapseCodeBlockWhitespace(source)).toBe(
      "Line one\nLine two\n[code]<p>a</p><p>b</p>[/code]\nLine three\nLine four",
    );
  });

  it("still cleans each block when the text already holds the placeholder characters", () => {
    const source = "\uE000 note\n[code]<p>a</p>\n<p>b</p>[/code]";
    expect(collapseCodeBlockWhitespace(source)).toBe("\uE000 note\n[code]<p>a</p><p>b</p>[/code]");
  });

  it("picks the per-block or whole-body form by whether the body has [code] markers", () => {
    expect(collapseCommentSourceWhitespace("[code]<p>a</p>\n<p>b</p>[/code]\nplain\ntext")).toBe(
      "[code]<p>a</p><p>b</p>[/code]\nplain\ntext",
    );
    expect(collapseCommentSourceWhitespace("<p>a</p>\n<p>b</p>")).toBe("<p>a</p><p>b</p>");
    expect(collapseCommentSourceWhitespace("")).toBe("");
  });
});

describe("withSystemAuthor", () => {
  it("labels an author-less comment as System", () => {
    expect(withSystemAuthor({ createdBy: null }).createdBy).toBe(
      SYSTEM_AUTHOR_LABEL,
    );
    expect(withSystemAuthor({ createdBy: "  " }).createdBy).toBe(
      "System",
    );
    expect(withSystemAuthor<{ createdBy?: string | null }>({}).createdBy).toBe("System");
  });

  it("keeps real authors, full names and bot rows untouched", () => {
    const real = { createdBy: "jane.doe@example.com" };
    expect(withSystemAuthor(real)).toBe(real);
    const named = { createdBy: null, createdByFullName: "Jane Doe" };
    expect(withSystemAuthor(named)).toBe(named);
    const bot = { createdBy: "", type: "bot" };
    expect(withSystemAuthor(bot)).toBe(bot);
  });

  it("does not mutate its input", () => {
    const input = { createdBy: null };
    withSystemAuthor(input);
    expect(input.createdBy).toBeNull();
  });
});

describe("downloadSizeOf", () => {
  it("reads a number or a numeric string of bytes", () => {
    expect(downloadSizeOf(2400000)).toBe(2400000);
    expect(downloadSizeOf("2400000")).toBe(2400000);
  });

  it("is undefined when the size is not known", () => {
    for (const v of [undefined, null, "", "abc", 0, -5, Number.NaN]) {
      expect(downloadSizeOf(v)).toBeUndefined();
    }
  });
});

describe("resolveActionStateKey", () => {
  const caseStates = [
    { id: "3", label: "Closed" },
    { id: "10", label: "In Progress" },
  ];

  it("looks the state up by label when the project lists it", () => {
    expect(resolveActionStateKey("Closed", caseStates)).toBe(3);
  });

  it("sends the Waiting On WSO2 key even though the list no longer holds it", () => {
    expect(resolveActionStateKey("Waiting on WSO2", caseStates)).toBe(1003);
    expect(resolveActionStateKey("Reject Solution", caseStates)).toBe(1003);
    expect(resolveActionStateKey("Waiting on WSO2", undefined)).toBe(1003);
  });

  it("returns undefined for an action with no state", () => {
    expect(resolveActionStateKey("Open Related Case", caseStates)).toBeUndefined();
  });
});

describe("getAvailableCaseActions", () => {
  it("offers only Close on an Awaiting Info case by default", () => {
    expect(getAvailableCaseActions("Awaiting Info")).toEqual(["Closed"]);
  });

  it("adds Waiting on WSO2 on an Awaiting Info case for an internal user", () => {
    expect(getAvailableCaseActions("Awaiting Info", true)).toEqual([
      "Closed",
      "Waiting on WSO2",
    ]);
  });

  it("leaves every other status the same for an internal user", () => {
    for (const status of ["Open", "Work in Progress", "Reopened", "Solution Proposed", "Closed"]) {
      expect(getAvailableCaseActions(status, true)).toEqual(getAvailableCaseActions(status));
    }
  });
});

describe("getStatusColor", () => {
  it("gives In Progress the same orange as the dashboard's cases table", () => {
    expect(getStatusColor("In Progress")).toBe("warning.main");
    expect(getStatusColor("Work In Progress")).toBe("warning.main");
  });
});

describe("getCallRequestStatusColor", () => {
  it("keeps a call request shown as In Progress in the pending colour", () => {
    expect(getCallRequestStatusColor("In Progress")).toBe("warning.main");
    expect(getCallRequestStatusColor("Pending on WSO2")).toBe("warning.main");
  });
});

describe("sanitizeCommentHtml onlyResolvedImages", () => {
  it("drops a data image: only images resolved through the inline attachments are kept", () => {
    const html = '<p><img src="data:image/png;base64,iVBORw0KGgo=" alt="d"></p>';
    expect(sanitizeCommentHtml(html, { onlyResolvedImages: true })).toBe("<p></p>");
  });

  const resolved = "https://files.example.com/download/00000000-0000-0000-0000-000000000000?v=1";

  it("keeps an allowlisted resolved image and drops every other image", () => {
    const html =
      `<p>a<img src="${resolved}" alt="r"><img src="/0123456789abcdef0123456789abcdef.iix" alt="b">` +
      `<img src="0123456789abcdef0123456789abcdef" alt="c"><img src="https://files.example.com/x/0123456789abcdef0123456789abcdef.iix?x=1" alt="l">` +
      '<img src="data:image/png;base64,iVBORw0KGgo=" alt="d">b</p>';
    const out = sanitizeCommentHtml(html, {
      allowedImageSrcs: new Set([resolved]),
      allowDataImages: true,
      onlyResolvedImages: true,
    });
    expect(out).toContain(`src="${resolved}"`);
    expect(out.match(/<img/g)).toHaveLength(1);
    expect(out).not.toContain(".iix");
  });

  it("drops every image when nothing is allowlisted", () => {
    expect(
      sanitizeCommentHtml(`<p>a<img src="/0123456789abcdef0123456789abcdef.iix" alt="x">b</p>`, { onlyResolvedImages: true }),
    ).toBe("<p>ab</p>");
  });

  it("still keeps a bare reference without the option", () => {
    expect(sanitizeCommentHtml(`<img src="/0123456789abcdef0123456789abcdef.iix" alt="x">`)).toContain(`src="/0123456789abcdef0123456789abcdef.iix"`);
  });
});
