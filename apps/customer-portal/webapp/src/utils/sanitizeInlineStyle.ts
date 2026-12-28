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

/** A sign in front of a number, anywhere outside a colour. No kept value is negative. */
const NEGATIVE_NUMBER = /(?:^|[\s(,])[-+]\s*[0-9.]/;

/** One whitespace separated token, with brackets and quotes kept whole. */
function tokenize(value: string): string[] {
  const tokens: string[] = [];
  let current = "";
  let depth = 0;
  for (const ch of value) {
    if (ch === "(") depth += 1;
    if (ch === ")") depth -= 1;
    if (/\s/.test(ch) && depth === 0) {
      if (current) tokens.push(current);
      current = "";
    } else {
      current += ch;
    }
  }
  if (current) tokens.push(current);
  return tokens;
}

const PX_PER_UNIT: Record<string, number> = { px: 1, pt: 4 / 3, em: 16, rem: 16 };
const LENGTH_TOKEN = /^(\d+(?:\.\d+)?|\.\d+)(px|pt|em|rem|%)?$/i;

interface Limit {
  /** Largest length in px (em and rem count as 16px, pt as 4/3 px). */
  maxPx: number;
  /** Largest percentage, or undefined when a percentage is not accepted. */
  maxPercent?: number;
  /** Smallest length in px, default 0. */
  minPx?: number;
  minPercent?: number;
}

/** True for an unsigned number with an optional known unit that sits inside the limit. */
function isLengthWithin(token: string, limit: Limit): boolean {
  const match = LENGTH_TOKEN.exec(token);
  if (!match) return false;
  const amount = Number(match[1]);
  const unit = (match[2] ?? "").toLowerCase();
  if (unit === "") return amount === 0;
  if (unit === "%") {
    return limit.maxPercent !== undefined && amount <= limit.maxPercent && amount >= (limit.minPercent ?? 0);
  }
  const px = amount * PX_PER_UNIT[unit];
  return px <= limit.maxPx && px >= (limit.minPx ?? 0);
}

const BOX_LIMIT: Limit = { maxPx: 32, maxPercent: 100 };
const BORDER_WIDTH_LIMIT: Limit = { maxPx: 32 };
const RADIUS_LIMIT: Limit = { maxPx: 100, maxPercent: 50 };
const SIZE_LIMIT: Limit = { maxPx: 2000, maxPercent: 100 };
const FONT_SIZE_LIMIT: Limit = { maxPx: 48, minPx: 8, maxPercent: 300, minPercent: 50 };
const LINE_HEIGHT_LIMIT: Limit = { maxPx: 64, maxPercent: 300 };
const LETTER_SPACING_LIMIT: Limit = { maxPx: 8 };
const VERTICAL_ALIGN_LIMIT: Limit = { maxPx: 16 };

const FONT_SIZE_KEYWORDS = new Set([
  "xx-small", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large", "smaller", "larger",
]);
const VERTICAL_ALIGN_KEYWORDS = new Set([
  "baseline", "sub", "super", "top", "text-top", "middle", "bottom", "text-bottom",
]);
const BORDER_WIDTH_KEYWORDS = new Set(["thin", "medium", "thick"]);
const BORDER_STYLE_KEYWORDS = new Set([
  "none", "hidden", "dotted", "dashed", "solid", "double", "groove", "ridge", "inset", "outset",
]);
const TEXT_DECORATION_KEYWORDS = new Set([
  "none", "underline", "overline", "line-through", "solid", "double", "dotted", "dashed", "wavy",
]);
const FONT_WEIGHT_KEYWORDS = new Set(["normal", "bold", "bolder", "lighter"]);
const PLAIN_WORDS = /^[a-z-]+(?: [a-z-]+)*$/i;

function all(tokens: string[], min: number, max: number, test: (token: string) => boolean): boolean {
  return tokens.length >= min && tokens.length <= max && tokens.every(test);
}

function isBorderWidth(token: string): boolean {
  return BORDER_WIDTH_KEYWORDS.has(token.toLowerCase()) || isLengthWithin(token, BORDER_WIDTH_LIMIT);
}

/** Checks the numbers and keywords of one declaration. The value has already passed the character checks. */
function isAllowedNumericForm(property: string, value: string): boolean {
  const tokens = tokenize(value);
  const lower = value.toLowerCase();
  if (property.startsWith("margin")) {
    return all(tokens, 1, 4, (t) => t.toLowerCase() === "auto" || isLengthWithin(t, BOX_LIMIT));
  }
  if (property.startsWith("padding")) return all(tokens, 1, 4, (t) => isLengthWithin(t, BOX_LIMIT));
  switch (property) {
    case "font-size":
      return tokens.length === 1 && (FONT_SIZE_KEYWORDS.has(lower) || isLengthWithin(value, FONT_SIZE_LIMIT));
    case "line-height":
      return (
        tokens.length === 1 &&
        (lower === "normal" || (/^(?:\d+(?:\.\d+)?|\.\d+)$/.test(value) && Number(value) <= 3) || isLengthWithin(value, LINE_HEIGHT_LIMIT))
      );
    case "letter-spacing":
      return tokens.length === 1 && (lower === "normal" || isLengthWithin(value, LETTER_SPACING_LIMIT));
    case "width":
    case "height":
    case "min-width":
    case "max-width":
      return tokens.length === 1 && (lower === "auto" || lower === "none" || isLengthWithin(value, SIZE_LIMIT));
    case "vertical-align":
      return tokens.length === 1 && (VERTICAL_ALIGN_KEYWORDS.has(lower) || isLengthWithin(value, VERTICAL_ALIGN_LIMIT));
    case "font-weight":
      return tokens.length === 1 && (FONT_WEIGHT_KEYWORDS.has(lower) || /^[1-9]00$/.test(value));
    case "border-spacing":
      return all(tokens, 1, 2, (t) => isLengthWithin(t, BORDER_WIDTH_LIMIT));
    case "border-collapse":
      return lower === "collapse" || lower === "separate";
    case "border-radius":
    case "border-top-left-radius":
    case "border-top-right-radius":
    case "border-bottom-left-radius":
    case "border-bottom-right-radius":
      return all(tokens, 1, 4, (t) => isLengthWithin(t, RADIUS_LIMIT));
    case "border-width":
      return all(tokens, 1, 4, isBorderWidth);
    case "border-color":
      return all(tokens, 1, 4, (t) => PLAIN_COLOUR.test(t));
    case "border-style":
      return all(tokens, 1, 4, (t) => BORDER_STYLE_KEYWORDS.has(t.toLowerCase()));
    case "text-decoration":
      return all(tokens, 1, 3, (t) => TEXT_DECORATION_KEYWORDS.has(t.toLowerCase()) || PLAIN_COLOUR.test(t));
    case "font-family":
      return !/\d\s*(?:px|pt|em|rem|%)/i.test(value);
    default:
      break;
  }
  if (property.endsWith("-width")) return tokens.length === 1 && isBorderWidth(value);
  if (property.endsWith("-style")) return tokens.length === 1 && BORDER_STYLE_KEYWORDS.has(lower);
  if (property.endsWith("-color")) return tokens.length === 1 && PLAIN_COLOUR.test(value);
  if (property === "border" || property.startsWith("border-")) {
    // The border shorthands: any of a width, a style and a colour.
    return all(
      tokens,
      1,
      3,
      (t) => isBorderWidth(t) || BORDER_STYLE_KEYWORDS.has(t.toLowerCase()) || PLAIN_COLOUR.test(t),
    );
  }
  // Remaining keyword properties (text-align, font-style, white-space, list-style-type, text-transform,
  // word-break, overflow-wrap): plain words only, no numbers.
  return PLAIN_WORDS.test(value);
}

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
  if (NEGATIVE_NUMBER.test(value.replace(/(?:rgba?|hsla?)\([^)]*\)/gi, ""))) return false;
  return isAllowedNumericForm(property, value);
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
