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
const CDATA_NODE = 4;

const XML_WS_ONLY = /^[ \t\r\n]*$/;

function isXmlWs(code: number): boolean {
  return code === 0x20 || code === 0x09 || code === 0x0d || code === 0x0a;
}

/** Trims XML whitespace (space, tab, CR, LF) from both ends with linear scans. */
function trimXmlWs(text: string): string {
  let start = 0;
  let end = text.length;
  while (start < end && isXmlWs(text.charCodeAt(start))) start++;
  while (end > start && isXmlWs(text.charCodeAt(end - 1))) end--;
  return text.slice(start, end);
}

function escapeText(text: string): string {
  return text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function escapeAttr(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/"/g, "&quot;")
    .replace(/\t/g, "&#9;")
    .replace(/\n/g, "&#10;")
    .replace(/\r/g, "&#13;");
}

function openTag(el: Element): string {
  const attrs = Array.from(el.attributes)
    .map((a) => ` ${a.name}="${escapeAttr(a.value)}"`)
    .join("");
  return `<${el.tagName}${attrs}`;
}

/** The text of a CDATA section, written back as a CDATA section. */
function cdata(node: Node): string {
  return `<![CDATA[${node.textContent ?? ""}]]>`;
}

/** A node written back as it is, with no layout added: for xml:space="preserve" content. */
function serializeRaw(node: Node): string {
  if (node.nodeType === TEXT_NODE) return escapeText(node.textContent ?? "");
  if (node.nodeType === CDATA_NODE) return cdata(node);
  if (node.nodeType !== ELEMENT_NODE) return "";
  const el = node as Element;
  const inner = Array.from(el.childNodes).map(serializeRaw).join("");
  return inner ? `${openTag(el)}>${inner}</${el.tagName}>` : `${openTag(el)}/>`;
}

/** Whether xml:space on the element, or on its nearest ancestor that sets it, is "preserve". */
function preservesSpace(el: Element | null): boolean {
  for (let n = el; n; n = n.parentElement) {
    const v = n.getAttribute("xml:space");
    if (v) return v === "preserve";
  }
  return false;
}

/**
 * Pretty-prints one parsed node. Text and attribute values are escaped as they
 * are written, CDATA sections stay CDATA with their content untouched, and
 * an element with xml:space="preserve" is written as it is. Comments and
 * processing instructions are not carried over: this is a reading aid.
 * Call {@link stripFormattingWhitespace} on the document first.
 */
export function formatXmlNode(node: Node, depth: number, pad: string): string {
  const prefix = pad.repeat(depth);
  if (node.nodeType === TEXT_NODE) {
    const t = trimXmlWs(node.textContent ?? "");
    return t ? prefix + escapeText(t) : "";
  }
  if (node.nodeType === CDATA_NODE) return prefix + cdata(node);
  if (node.nodeType !== ELEMENT_NODE) return "";

  const el = node as Element;
  if (preservesSpace(el)) return prefix + serializeRaw(el);
  const tag = el.tagName;
  const open = openTag(el);

  const only = el.childNodes.length === 1 ? el.childNodes[0] : null;
  // A single text child stays on one line.
  if (only && only.nodeType === TEXT_NODE) {
    const raw = only.textContent ?? "";
    const t = trimXmlWs(raw);
    return `${prefix}${open}>${escapeText(t || raw)}</${tag}>`;
  }
  if (only && only.nodeType === CDATA_NODE) return `${prefix}${open}>${cdata(only)}</${tag}>`;

  const children = Array.from(el.childNodes)
    .map((c) => formatXmlNode(c, depth + 1, pad))
    .filter((s) => s !== "");

  if (children.length === 0) return `${prefix}${open}/>`;
  return `${prefix}${open}>\n${children.join("\n")}\n${prefix}</${tag}>`;
}

/**
 * Removes the whitespace that only lays the document out: a whitespace-only
 * text node between elements. Whitespace inside text or CDATA content, in
 * mixed content, and under xml:space="preserve" is data and stays.
 */
export function stripFormattingWhitespace(doc: Document): void {
  const root = doc.documentElement;
  if (!root) return;
  const doomed: Node[] = [];
  const walk = (el: Element): void => {
    if (preservesSpace(el)) return;
    const kids = Array.from(el.childNodes);
    const hasElement = kids.some((k) => k.nodeType === ELEMENT_NODE);
    const hasContent = kids.some(
      (k) => k.nodeType === CDATA_NODE || (k.nodeType === TEXT_NODE && !XML_WS_ONLY.test(k.textContent ?? "")),
    );
    for (const k of kids) {
      if (k.nodeType === ELEMENT_NODE) walk(k as Element);
      else if (k.nodeType === TEXT_NODE && hasElement && !hasContent && XML_WS_ONLY.test(k.textContent ?? "")) {
        doomed.push(k);
      }
    }
  };
  walk(root);
  for (const n of doomed) n.parentNode?.removeChild(n);
}

let errorNamespace: string | null | undefined;

/** The namespace this browser gives the element it puts in a document that failed to parse. */
function parserErrorNamespace(): string | null {
  if (errorNamespace === undefined) {
    const probe = new DOMParser().parseFromString("<", "application/xml");
    errorNamespace = probe.getElementsByTagName("parsererror")[0]?.namespaceURI ?? null;
  }
  return errorNamespace;
}

/**
 * The first line of the parser's complaint when the document failed to parse,
 * otherwise null. Only the browser's own error element counts: a valid
 * document may well contain an element that is called parsererror.
 */
export function xmlParseError(doc: Document): string | null {
  const ns = parserErrorNamespace();
  const found =
    ns === null ? doc.querySelector("parsererror") : doc.getElementsByTagNameNS(ns, "parsererror")[0] ?? null;
  return found ? (found.textContent ?? "").split("\n")[0] : null;
}

/** Pretty-prints a parsed document's root element. */
export function formatXmlDocument(doc: Document, pad: string): string {
  stripFormattingWhitespace(doc);
  return formatXmlNode(doc.documentElement, 0, pad);
}

export type XmlIndent = 2 | 4;

export function beautifyXml(input: string, indent: XmlIndent = 2): ToolResult {
  const val = input.trim();
  if (!val) return ok("");
  const doc = new DOMParser().parseFromString(val, "application/xml");
  const parseError = xmlParseError(doc);
  if (parseError !== null) return fail(`Invalid XML: ${parseError}`);
  return ok(formatXmlDocument(doc, " ".repeat(indent)));
}

export function minifyXml(input: string): ToolResult {
  const val = input.trim();
  if (!val) return ok("");
  const doc = new DOMParser().parseFromString(val, "application/xml");
  if (xmlParseError(doc) !== null) return fail("Invalid XML: cannot minify.");
  stripFormattingWhitespace(doc);
  return ok(new XMLSerializer().serializeToString(doc).trim());
}
