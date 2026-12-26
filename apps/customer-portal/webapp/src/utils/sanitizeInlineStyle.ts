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


/**
 * Property-level filter for the inline `style` attribute of comment and
 * announcement HTML, plus per-element attribute rules for the table and list
 * attributes the profile keeps.
 *
 * Authors format bodies with colour, borders, column widths and spacing, so
 * those declarations are kept. A declaration survives only when its property is
 * on {@link STYLE_PROPERTY} and its value is plain: no url(), no custom
 * properties, no escapes, no comments, no `!important`, nothing that positions
 * or layers the element. Everything else is dropped declaration by declaration,
 * and the attribute goes when nothing is left.
 *
 * The customer portal and the CSM portal keep an identical copy of this file
 * (`utils/sanitizeInlineStyle.ts` in each app); change both together.
 */

const BOX_SIDES = "(?:-(?:top|right|bottom|left))?";

/** Properties whose declarations may stay. Anything not matched is dropped. */
const STYLE_PROPERTY = new RegExp(
  "^(?:" +
    [
      "color",
      "background-color",
      "font-size",
      "font-weight",
      "font-style",
      "font-family",
      "text-align",
      "text-decoration",
      "line-height",
      "letter-spacing",
      "white-space",
      "vertical-align",
      "width",
      "height",
      "min-width",
      "max-width",
      "list-style-type",
      "text-transform",
      "word-break",
      "overflow-wrap",
      `border${BOX_SIDES}`,
      `border${BOX_SIDES}-(?:color|style|width)`,
      "border-(?:top|bottom)-(?:left|right)-radius",
      "border-(?:radius|collapse|spacing)",
      `padding${BOX_SIDES}`,
      `margin${BOX_SIDES}`,
    ].join("|") +
    ")$",
);

const MAX_DECLARATION_VALUE_LENGTH = 200;

/** Words that never belong in a kept value, wherever they appear. */
const FORBIDDEN_VALUE = /url\(|image-set|expression|var\(|@import|\\|\/\*|!|javascript|<|>/i;

/** Characters a kept value may be made of. No `/`, `;`, `{`, `}`, `=` or `\`. */
const VALUE_CHARACTERS = /^[a-z0-9\s#%.,()+\-"']+$/i;

/** The only functions a kept value may call. */
const ALLOWED_FUNCTIONS = new Set(["rgb", "rgba", "hsl", "hsla"]);

const PLAIN_COLOUR =
  /^(?:#[0-9a-f]{3,8}|(?:rgba?|hsla?)\([0-9a-z\s.,%+-]+\)|[a-z]+)$/i;

const COLOUR_PROPERTIES = new Set(["color", "background-color"]);

/** Margins pull content out of its box; padding and the rest only push it in. */
const NEGATIVE_NUMBER = /(?:^|[\s(,])-\s*[0-9.]/;

/** Splits a declaration list on `;` outside quotes and brackets. Null when it does not balance. */
function splitDeclarations(style: string): string[] | null {
  const parts: string[] = [];
  let current = "";
  let quote = "";
  let depth = 0;
  for (const ch of style) {
    if (quote) {
      if (ch === quote) quote = "";
    } else if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === "(") {
      depth += 1;
    } else if (ch === ")") {
      depth -= 1;
      if (depth < 0) return null;
    } else if (ch === ";" && depth === 0) {
      parts.push(current);
      current = "";
      continue;
    }
    current += ch;
  }
  if (quote || depth !== 0) return null;
  parts.push(current);
  return parts;
}

function isAllowedValue(property: string, value: string): boolean {
  if (value === "" || value.length > MAX_DECLARATION_VALUE_LENGTH) return false;
  if (FORBIDDEN_VALUE.test(value) || !VALUE_CHARACTERS.test(value)) return false;
  for (const call of value.matchAll(/([a-z-]*)\s*\(/gi)) {
    if (!ALLOWED_FUNCTIONS.has(call[1].toLowerCase())) return false;
  }
  if (COLOUR_PROPERTIES.has(property)) return PLAIN_COLOUR.test(value);
  if (property.startsWith("margin") && NEGATIVE_NUMBER.test(value)) return false;
  return true;
}

/**
 * Returns the style attribute value reduced to the declarations that pass, or
 * an empty string when none do.
 */
export function filterInlineStyle(style: string): string {
  const declarations = splitDeclarations(style);
  if (!declarations) return "";
  const kept: string[] = [];
  for (const declaration of declarations) {
    const colon = declaration.indexOf(":");
    if (colon < 0) continue;
    const property = declaration.slice(0, colon).trim().toLowerCase();
    const value = declaration.slice(colon + 1).trim();
    if (STYLE_PROPERTY.test(property) && isAllowedValue(property, value)) {
      kept.push(`${property}: ${value}`);
    }
  }
  return kept.join("; ");
}

const DIGITS = /^\d{1,4}$/;
const LENGTH = /^\d{1,4}(?:\.\d{1,2})?(?:px|%)?$/i;
const COLOUR_ATTRIBUTE = /^(?:#[0-9a-f]{3,8}|[a-z]{3,20})$/i;

/**
 * Attributes kept only on the named elements, with the shape their value must
 * have. The sanitiser lets these names through on any element; this removes
 * them from the others and drops a malformed value.
 */
const SCOPED_ATTRIBUTES: Record<string, { tags: readonly string[]; valid: (value: string) => boolean }> = {
  value: { tags: ["LI"], valid: (v) => /^-?\d{1,6}$/.test(v) },
  start: { tags: ["OL"], valid: (v) => /^-?\d{1,6}$/.test(v) },
  border: { tags: ["TABLE"], valid: (v) => DIGITS.test(v) },
  cellpadding: { tags: ["TABLE"], valid: (v) => DIGITS.test(v) },
  cellspacing: { tags: ["TABLE"], valid: (v) => DIGITS.test(v) },
  bgcolor: { tags: ["TABLE", "TD", "TH"], valid: (v) => COLOUR_ATTRIBUTE.test(v) },
  valign: { tags: ["TD", "TH"], valid: (v) => /^(?:top|middle|bottom|baseline)$/i.test(v) },
  span: { tags: ["COL", "COLGROUP"], valid: (v) => DIGITS.test(v) },
};

/** Elements that may carry a `width` or `height` attribute as a plain length. */
const SIZED_TAGS = new Set(["TABLE", "TD", "TH", "COL", "COLGROUP", "IMG"]);

/**
 * Applies the inline style filter and the per-element attribute rules to one
 * element. Only ever removes or narrows what the sanitiser left in place.
 */
export function tightenFormattingAttributes(node: Element): void {
  if (node.hasAttribute("style")) {
    const kept = filterInlineStyle(node.getAttribute("style") ?? "");
    if (kept) node.setAttribute("style", kept);
    else node.removeAttribute("style");
  }
  for (const [name, rule] of Object.entries(SCOPED_ATTRIBUTES)) {
    if (!node.hasAttribute(name)) continue;
    const value = (node.getAttribute(name) ?? "").trim();
    if (rule.tags.includes(node.tagName) && rule.valid(value)) node.setAttribute(name, value);
    else node.removeAttribute(name);
  }
  for (const name of ["width", "height"]) {
    if (!node.hasAttribute(name)) continue;
    const value = (node.getAttribute(name) ?? "").trim();
    if (SIZED_TAGS.has(node.tagName) && LENGTH.test(value)) node.setAttribute(name, value);
    else node.removeAttribute(name);
  }
}
