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
  extractInlineImageIds,
  extractInlineImageRefId,
  IMAGE_REMOVED_MESSAGE,
  IMAGE_UNAVAILABLE_MESSAGE,
  isInlineImageRefSrc,
  resolveInlineImages,
  toHyphenatedUuid,
  type InlineImageState,
} from "./inlineImages";

describe("resolveInlineImages", () => {
  const SN = "600228c11b4bbe100bb3da47b04bcb2c";
  const html = `<p>Error 1:</p><img src="sys_attachment.do?sys_id=${SN}" alt="one.png" class="inline-image" /><img src="https://example.com/logo.png">`;

  it("finds each referenced image once and skips ordinary URLs", () => {
    expect(extractInlineImageIds(html + html)).toEqual([SN]);
  });

  it("puts the data URL in place of the reference", () => {
    const out = resolveInlineImages(html, new Map<string, InlineImageState>([[SN, "data:image/png;base64,AAA"]]));
    expect(out).toContain(`src="data:image/png;base64,AAA"`);
    expect(out).toContain(`alt="one.png"`);
    expect(out).not.toContain("sys_attachment.do");
    expect(out).toContain(`src="https://example.com/logo.png"`);
  });

  it("hides a loading image without its unusable src", () => {
    const out = resolveInlineImages(html, new Map());
    expect(out).not.toContain("sys_attachment.do");
    expect(out).toContain("visibility:hidden");
  });

  it("says why an image cannot be shown", () => {
    expect(resolveInlineImages(html, new Map([[SN, null]]))).toContain(IMAGE_UNAVAILABLE_MESSAGE);
    expect(resolveInlineImages(html, new Map<string, InlineImageState>([[SN, "removed"]]))).toContain(
      IMAGE_REMOVED_MESSAGE,
    );
  });

  it("never reads a src inside another attribute's value, so no attribute can be added", () => {
    // A src written inside alt: the image's own src is an ordinary path and is left alone.
    const attack = `<img alt=" src='/${SN}' onerror=alert(1) " src="/missing">`;
    expect(extractInlineImageIds(attack)).toEqual([]);
    for (const state of [undefined, "data:image/png;base64,AAA"] as InlineImageState[]) {
      expect(resolveInlineImages(attack, new Map([[SN, state]]))).toBe(attack);
    }
    // A real reference with such an alt: the alt stays one attribute value.
    const tricky = `<img alt="x&quot; onerror=&quot;alert(1)" src="/${SN}">`;
    expect(resolveInlineImages(tricky, new Map())).toBe(
      `<img alt="x&quot; onerror=&quot;alert(1)" style="visibility:hidden!important">`,
    );
    expect(resolveInlineImages(tricky, new Map([[SN, "data:x"]]))).toBe(
      `<img src="data:x" alt="x&quot; onerror=&quot;alert(1)">`,
    );
    // A single-quoted value holding a double quote is re-quoted with it escaped.
    expect(resolveInlineImages(`<img alt='a" onerror="b' src="/${SN}">`, new Map([[SN, "data:x"]]))).toBe(
      `<img src="data:x" alt="a&quot; onerror=&quot;b">`,
    );
  });

  it("adds the loading style to the image's own style", () => {
    const styled = `<img src="/${SN}" style="max-width: 100%; display: block;">`;
    expect(resolveInlineImages(styled, new Map())).toBe(
      `<img style="max-width: 100%; display: block;visibility:hidden!important">`,
    );
    expect(resolveInlineImages(styled, new Map([[SN, "data:x"]]))).toBe(
      `<img src="data:x" style="max-width: 100%; display: block">`,
    );
  });

  it("gives one id for upper- and lowercase forms of the same image", () => {
    const upper = SN.toUpperCase();
    expect(extractInlineImageIds(`<img src="/${upper}.iix"><img src="/${SN}.iix"><img src="${upper}">`)).toEqual([SN]);
  });
});

const HEX = "0123456789abcdef0123456789abcdef";
const UUID = "01234567-89ab-cdef-0123-456789abcdef";

describe("isInlineImageRefSrc", () => {
  it("accepts .iix references and bare attachment ids", () => {
    expect(isInlineImageRefSrc(`/${HEX}.iix`)).toBe(true);
    expect(isInlineImageRefSrc(`https://host.example/${HEX}.iix`)).toBe(true);
    expect(isInlineImageRefSrc(`/${UUID}`)).toBe(true);
    expect(isInlineImageRefSrc(HEX)).toBe(true);
  });

  it("accepts ServiceNow sys_attachment.do images", () => {
    expect(isInlineImageRefSrc(`sys_attachment.do?sys_id=${HEX}`)).toBe(true);
    expect(isInlineImageRefSrc(`/sys_attachment.do?sys_id=${HEX}`)).toBe(true);
    expect(isInlineImageRefSrc(`https://sn.example/sys_attachment.do?view=true&sys_id=${HEX}`)).toBe(true);
  });

  it("leaves ordinary image URLs alone", () => {
    expect(isInlineImageRefSrc("https://example.com/logo.png")).toBe(false);
    expect(isInlineImageRefSrc(`https://example.com/${UUID}`)).toBe(false);
    expect(isInlineImageRefSrc(`/${UUID}?size=2`)).toBe(false);
    expect(isInlineImageRefSrc(`https://example.com/my_sys_attachment.do?sys_id=${HEX}`)).toBe(false);
    expect(isInlineImageRefSrc("sys_attachment.do?sys_id=not-hex")).toBe(false);
  });
});

describe("extractInlineImageRefId", () => {
  it("reads the id of a .iix reference", () => {
    expect(extractInlineImageRefId(`/${HEX}.iix`)).toBe(HEX);
    expect(extractInlineImageRefId(`https://host.example/${HEX}.iix?x=1`)).toBe(HEX);
  });

  it("gives a hyphenated UUID as 32 lowercase hex characters", () => {
    expect(extractInlineImageRefId(`/${UUID.toUpperCase()}`)).toBe(HEX);
  });

  it("reads the sys_id of a ServiceNow image, which hyphenates to the attachment id", () => {
    const src = "sys_attachment.do?sys_id=600228c11b4bbe100bb3da47b04bcb2c";
    expect(extractInlineImageRefId(src)).toBe("600228c11b4bbe100bb3da47b04bcb2c");
    expect(toHyphenatedUuid(extractInlineImageRefId(src))).toBe("600228c1-1b4b-be10-0bb3-da47b04bcb2c");
  });
});

describe("toHyphenatedUuid", () => {
  it("hyphenates 32 hex characters and leaves anything else unchanged", () => {
    expect(toHyphenatedUuid(HEX)).toBe(UUID);
    expect(toHyphenatedUuid(UUID)).toBe(UUID);
    expect(toHyphenatedUuid("not-an-id")).toBe("not-an-id");
  });
});
