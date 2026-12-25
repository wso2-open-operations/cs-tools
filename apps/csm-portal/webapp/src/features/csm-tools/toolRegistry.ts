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

import { Binary, Braces, ChartColumn, Clock, Code, Dices, FileCode, GitCompare, Globe, Hash, Image, KeyRound, Link, Lock, Regex, ShieldCheck, Shuffle, type LucideIcon } from "@wso2/oxygen-ui-icons-react";
import {
  lazy,
  type ComponentType,
  type LazyExoticComponent,
} from "react";
import type { CodecMode } from "@features/csm-tools/utils/codecMode";

export type ToolGroupId = "encode-decode" | "format" | "generate" | "utilities";

export interface ToolGroup {
  id: ToolGroupId;
  label: string;
}

/** The groups in the order the list shows them. */
export const TOOL_GROUPS: ReadonlyArray<ToolGroup> = [
  { id: "encode-decode", label: "Encode / Decode" },
  { id: "format", label: "Format" },
  { id: "generate", label: "Generate" },
  { id: "utilities", label: "Utilities" },
];

export interface ToolDefinition {
  /** Path segment: /tools/<id>. Stable, so a link to a tool keeps working. */
  id: string;
  label: string;
  group: ToolGroupId;
  /** One line shown on the tool's tile and searched by the tile view. */
  description: string;
  icon: LucideIcon;
  /** Loaded when the tool is first opened, so the page itself stays small. */
  component: LazyExoticComponent<ComponentType<ToolComponentProps>>;
}

/** Props the page may pass a tool. Only the encode / decode tools read them. */
export interface ToolComponentProps {
  initialMode?: CodecMode;
}

/**
 * Ids of the encode and decode tools before each pair became one tool. An old
 * link or bookmark to `/tools/<old id>` goes to the merged tool with the
 * matching direction preselected.
 */
export const LEGACY_TOOL_REDIRECTS: Readonly<Record<string, { id: string; mode: CodecMode }>> = {
  "base64-encode": { id: "base64", mode: "encode" },
  "base64-decode": { id: "base64", mode: "decode" },
  "url-encode": { id: "url", mode: "encode" },
  "url-decode": { id: "url", mode: "decode" },
  "html-encode": { id: "html", mode: "encode" },
  "html-decode": { id: "html", mode: "decode" },
  "base64url-encode": { id: "base64url", mode: "encode" },
  "base64url-decode": { id: "base64url", mode: "decode" },
};

/**
 * Every tool. Adding one is a file under `tools/` (a default-exported
 * component whose logic lives in a pure util under `utils/`) and one line
 * here. Within a group the list shows tools in this order.
 */
export const TOOLS: ReadonlyArray<ToolDefinition> = [
  {
    id: "base64",
    label: "Base64",
    group: "encode-decode",
    description: "Encode text to Base64 or decode it back (UTF-8).",
    icon: Binary,
    component: lazy(() => import("./tools/Base64Tool")),
  },
  {
    id: "url",
    label: "URL",
    group: "encode-decode",
    description: "Percent-encode text for a URL or decode it back.",
    icon: Link,
    component: lazy(() => import("./tools/UrlTool")),
  },
  {
    id: "html",
    label: "HTML",
    group: "encode-decode",
    description: "Escape text as HTML entities or turn entities back into text.",
    icon: Code,
    component: lazy(() => import("./tools/HtmlTool")),
  },
  {
    id: "base64url",
    label: "Base64URL",
    group: "encode-decode",
    description: "Encode text as URL-safe Base64 (no padding) or decode it back.",
    icon: Binary,
    component: lazy(() => import("./tools/Base64UrlTool")),
  },
  {
    id: "jwt-decode",
    label: "JWT Decode",
    group: "encode-decode",
    description: "Read a token's header, payload and expiry. The signature is not verified.",
    icon: KeyRound,
    component: lazy(() => import("./tools/JwtDecodeTool")),
  },
  {
    id: "saml-decode",
    label: "SAML Decode",
    group: "encode-decode",
    description: "Decode a SAML request or response into readable XML.",
    icon: ShieldCheck,
    component: lazy(() => import("./tools/SamlDecodeTool")),
  },
  {
    id: "json-beautify",
    label: "JSON Beautify",
    group: "format",
    description: "Format or minify JSON, with a choice of indent.",
    icon: Braces,
    component: lazy(() => import("./tools/JsonBeautifyTool")),
  },
  {
    id: "xml-beautify",
    label: "XML Beautify",
    group: "format",
    description: "Format XML with clean indentation.",
    icon: FileCode,
    component: lazy(() => import("./tools/XmlBeautifyTool")),
  },
  {
    id: "hash",
    label: "Hash",
    group: "generate",
    description: "Compute MD5, SHA-1, SHA-256 and SHA-512 hashes of text.",
    icon: Hash,
    component: lazy(() => import("./tools/HashTool")),
  },
  {
    id: "password",
    label: "Password",
    group: "generate",
    description: "Generate a random password of a chosen length and strength.",
    icon: Lock,
    component: lazy(() => import("./tools/PasswordTool")),
  },
  {
    id: "uuid",
    label: "UUID",
    group: "generate",
    description: "Generate one or more random version 4 UUIDs.",
    icon: Dices,
    component: lazy(() => import("./tools/UuidTool")),
  },
  {
    id: "regex",
    label: "Regex Tester",
    group: "utilities",
    description: "Test a regular expression and see every match highlighted.",
    icon: Regex,
    component: lazy(() => import("./tools/RegexTesterTool")),
  },
  {
    id: "diff",
    label: "Diff Viewer",
    group: "utilities",
    description: "Compare two texts line by line.",
    icon: GitCompare,
    component: lazy(() => import("./tools/DiffViewerTool")),
  },
  {
    id: "timestamp",
    label: "Timestamp",
    group: "utilities",
    description: "Convert Unix time and dates in both directions.",
    icon: Clock,
    component: lazy(() => import("./tools/TimestampTool")),
  },
  {
    id: "http-status",
    label: "HTTP Status",
    group: "utilities",
    description: "Look up what an HTTP status code means.",
    icon: Globe,
    component: lazy(() => import("./tools/HttpStatusTool")),
  },
  {
    id: "cors",
    label: "CORS Builder",
    group: "utilities",
    description: "Build CORS response headers from a few options.",
    icon: Shuffle,
    component: lazy(() => import("./tools/CorsBuilderTool")),
  },
  {
    id: "image-editor",
    label: "Image Editor",
    group: "utilities",
    description: "Redact, crop, resize and annotate a screenshot.",
    icon: Image,
    component: lazy(() => import("./tools/ImageEditorTool")),
  },
  {
    id: "chart-designer",
    label: "Chart Designer",
    group: "utilities",
    description: "Draw a bar, line, area or pie chart from pasted data and download it.",
    icon: ChartColumn,
    component: lazy(() => import("./tools/ChartDesignerTool")),
  },
];

export function toolById(id: string | undefined): ToolDefinition | undefined {
  return TOOLS.find((tool) => tool.id === id);
}

export function toolsInGroup(group: ToolGroupId): ToolDefinition[] {
  return TOOLS.filter((tool) => tool.group === group);
}
