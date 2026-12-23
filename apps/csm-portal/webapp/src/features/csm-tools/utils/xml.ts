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

import { fail, ok, type ToolResult } from "./result";

const ELEMENT_NODE = 1;
const TEXT_NODE = 3;

/**
 * Pretty-prints one parsed node. Comments, processing instructions and CDATA
 * sections are not carried over, and attribute values are written as parsed
 * (not re-escaped): this is a reading aid, not a serializer.
 */
export function formatXmlNode(node: Node, depth: number, pad: string): string {
  const prefix = pad.repeat(depth);
  if (node.nodeType === TEXT_NODE) {
    const t = (node.textContent ?? "").trim();
    return t ? prefix + t : "";
  }
  if (node.nodeType !== ELEMENT_NODE) return "";

  const el = node as Element;
  const tag = el.tagName;
  const attrs = Array.from(el.attributes)
    .map((a) => ` ${a.name}="${a.value}"`)
    .join("");

  const children = Array.from(el.childNodes)
    .map((c) => formatXmlNode(c, depth + 1, pad))
    .filter((s) => s !== "");

  if (children.length === 0) return `${prefix}<${tag}${attrs}/>`;

  // A single text child stays on one line.
  if (children.length === 1 && el.childNodes[0].nodeType === TEXT_NODE) {
    return `${prefix}<${tag}${attrs}>${(el.childNodes[0].textContent ?? "").trim()}</${tag}>`;
  }

  return `${prefix}<${tag}${attrs}>\n${children.join("\n")}\n${prefix}</${tag}>`;
}

export type XmlIndent = 2 | 4;

export function beautifyXml(input: string, indent: XmlIndent = 2): ToolResult {
  const val = input.trim();
  if (!val) return ok("");
  const doc = new DOMParser().parseFromString(val, "application/xml");
  const parseError = doc.querySelector("parsererror");
  if (parseError) {
    return fail(`Invalid XML: ${(parseError.textContent ?? "").split("\n")[0]}`);
  }
  return ok(formatXmlNode(doc.documentElement, 0, " ".repeat(indent)));
}

export function minifyXml(input: string): ToolResult {
  const val = input.trim();
  if (!val) return ok("");
  const doc = new DOMParser().parseFromString(val, "application/xml");
  if (doc.querySelector("parsererror")) return fail("Invalid XML: cannot minify.");
  return ok(new XMLSerializer().serializeToString(doc).replace(/>\s+</g, "><").trim());
}
