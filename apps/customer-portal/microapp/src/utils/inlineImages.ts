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

// Which inline <img> sources are attachment references, and their ids, as the
// webapp decides them (webapp/src/features/support/utils/support.ts).

/**
 * A `src` that is exactly an attachment id: an optional leading slash, a
 * hyphenated UUID or 32 hex characters, and an optional `.iix` suffix, nothing
 * else. Migrated content carries inline images in this shape. Kept exact so an
 * ordinary image URL is never mistaken for an attachment reference.
 */
const BARE_ATTACHMENT_SRC =
  /^\/?([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}|[a-f0-9]{32})(?:\.iix)?$/i;

/**
 * A ServiceNow inline image, `sys_attachment.do?sys_id=<32 hex>` (relative or on
 * a ServiceNow host). Migrated comments still carry this shape; the sys_id is the
 * id of the case attachment holding the image, which the inline route serves.
 * The webapp does not handle this shape yet.
 */
const SN_ATTACHMENT_SRC = /(?:^|\/)sys_attachment\.do\?(?:[^#]*&)?sys_id=([a-f0-9]{32})(?:[&#]|$)/i;

/** Whether an inline image `src` is an attachment reference to load through the backend. */
export function isInlineImageRefSrc(src: string): boolean {
  const s = src.trim();
  return s.includes(".iix") || BARE_ATTACHMENT_SRC.test(s) || SN_ATTACHMENT_SRC.test(s);
}

/**
 * The attachment id in an inline image `src` (`/<id>.iix`, `https://host/<id>.iix`
 * or a bare `/<uuid>`). A hyphenated UUID is returned as 32 lowercase hex
 * characters, so both forms of the same image share one id.
 */
export function extractInlineImageRefId(src: string): string {
  const s = src.trim();
  const fromPath = s.match(/\/([a-f0-9]{32})\.iix(?:\?|#|$)/i);
  if (fromPath) return fromPath[1].toLowerCase();
  const fromServiceNow = s.match(SN_ATTACHMENT_SRC);
  if (fromServiceNow) return fromServiceNow[1].toLowerCase();
  const bare = s.match(BARE_ATTACHMENT_SRC);
  if (bare && bare[1].includes("-")) return bare[1].replace(/-/g, "").toLowerCase();
  const tail =
    s
      .replace(/\.iix$/i, "")
      .split("/")
      .pop()
      ?.trim() ?? "";
  if (/^[a-f0-9]{32}$/i.test(tail)) return tail.toLowerCase();
  return s
    .replace(/^\//, "")
    .replace(/\.iix$/i, "")
    .trim();
}

/**
 * Entity-service and the backend accept only the hyphenated form of an id, while
 * an inline image reference may carry the bare 32 hex characters.
 */
export function toHyphenatedUuid(id: string): string {
  const hex = id.trim().toLowerCase();
  return /^[a-f0-9]{32}$/.test(hex)
    ? `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
    : id;
}

/** What a reader sees in place of an inline image that could not be shown. */
export const IMAGE_REMOVED_MESSAGE = "This image was removed.";
export const IMAGE_UNAVAILABLE_MESSAGE = "This image is not available.";

// An <img> tag read attribute by attribute: a quoted value is consumed whole, so
// text inside one attribute (`alt=" src='…' "`) can never be taken for another.
const IMG_TAG = /<img\b((?:\s+[^\s"'>/=]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'=<>`]+))?)*)\s*\/?>/gi;
const ATTRIBUTE = /([^\s"'>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;

type Attribute = { name: string; value?: string };

function parseAttributes(text: string): Attribute[] {
  return Array.from(text.matchAll(ATTRIBUTE), (m) => ({ name: m[1], value: m[2] ?? m[3] ?? m[4] }));
}

function srcOf(attributes: Attribute[]): string {
  return attributes.find((a) => a.name.toLowerCase() === "src")?.value ?? "";
}

/**
 * An <img> tag rebuilt from its attributes, each value double-quoted with any
 * double quote in it escaped, so no value can end early and add an attribute.
 */
function imgTag(attributes: Attribute[]): string {
  const text = attributes
    .map(({ name, value }) => (value === undefined ? ` ${name}` : ` ${name}="${value.replace(/"/g, "&quot;")}"`))
    .join("");
  return `<img${text}>`;
}

/** The attachment ids of the inline images in an HTML string, each once. As the webapp's extractIixAttachmentIds. */
export function extractInlineImageIds(html: string): string[] {
  const ids: string[] = [];
  for (const match of html.matchAll(IMG_TAG)) {
    const src = srcOf(parseAttributes(match[1]));
    if (!isInlineImageRefSrc(src)) continue;
    const id = extractInlineImageRefId(src);
    if (id && !ids.includes(id)) ids.push(id);
  }
  return ids;
}

/** Replacement for an inline image that could not be shown. Never carries the original src. */
function unavailableImageHtml(refId: string, removed: boolean): string {
  const id = refId.replace(/[^a-zA-Z0-9-]/g, "");
  const message = removed ? IMAGE_REMOVED_MESSAGE : IMAGE_UNAVAILABLE_MESSAGE;
  return `<span data-unresolved="true" data-attachment-id="${id}" style="display:inline-block;padding:4px 8px;border:1px dashed currentColor;border-radius:4px;opacity:0.7;font-size:0.85em">${message}</span>`;
}

/** Where each inline image stands: its data URL, `null` (cannot be shown), "removed", or `undefined` while it loads. */
export type InlineImageState = string | null | "removed" | undefined;

/**
 * The HTML with every inline image reference resolved, as the webapp's
 * useResolvedInlineImageHtml does: an image that loaded gets its data URL as
 * src, one that cannot be shown becomes a short note, and one still loading is
 * kept without its src (so nothing is fetched from the unusable original) and
 * hidden. Ordinary image URLs are left as they are.
 */
export function resolveInlineImages(html: string, states: ReadonlyMap<string, InlineImageState>): string {
  return html.replace(IMG_TAG, (match, attributeText: string) => {
    const attributes = parseAttributes(attributeText);
    const src = srcOf(attributes);
    if (!isInlineImageRefSrc(src)) return match;
    const refId = extractInlineImageRefId(src);
    const state = states.get(refId);
    if (state === null || state === "removed") return unavailableImageHtml(refId, state === "removed");
    const others = attributes.filter((a) => !["src", "style"].includes(a.name.toLowerCase()));
    const style = attributes
      .find((a) => a.name.toLowerCase() === "style")
      ?.value?.trim()
      .replace(/;$/, "");
    if (state === undefined) {
      // Still loading: no src (nothing is fetched from the unusable original), and
      // hidden, added to the image's own style (!important, so a style it keeps cannot show it).
      return imgTag([
        ...others,
        { name: "style", value: style ? `${style};visibility:hidden!important` : "visibility:hidden!important" },
      ]);
    }
    return imgTag([{ name: "src", value: state }, ...others, ...(style ? [{ name: "style", value: style }] : [])]);
  });
}
