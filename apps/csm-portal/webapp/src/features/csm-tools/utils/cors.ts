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

export const CORS_METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"] as const;
export type CorsMethod = (typeof CORS_METHODS)[number];

/** Max-Age is a count of whole seconds: digits only, or empty to leave the header out. */
export function isValidMaxAge(raw: string): boolean {
  const v = raw.trim();
  return v === "" || /^\d+$/.test(v);
}

export interface CorsOptions {
  origin: string;
  methods: ReadonlyArray<CorsMethod>;
  allowHeaders: string;
  exposeHeaders: string;
  maxAge: string;
  credentials: boolean;
}

/** The response headers for the chosen options, one per line; empty fields are left out. */
export function buildCorsHeaders(o: CorsOptions): string {
  const origin = o.origin.trim() || "*";
  // Listed in the fixed order above, whatever order they were ticked in.
  const methods = CORS_METHODS.filter((m) => o.methods.includes(m)).join(", ");
  const allowHeaders = o.allowHeaders.trim();
  const expose = o.exposeHeaders.trim();
  const maxAge = o.maxAge.trim();

  let out = `Access-Control-Allow-Origin: ${origin}\n`;
  if (methods) out += `Access-Control-Allow-Methods: ${methods}\n`;
  if (allowHeaders) out += `Access-Control-Allow-Headers: ${allowHeaders}\n`;
  if (expose) out += `Access-Control-Expose-Headers: ${expose}\n`;
  if (maxAge && isValidMaxAge(maxAge)) out += `Access-Control-Max-Age: ${maxAge}\n`;
  if (o.credentials) out += "Access-Control-Allow-Credentials: true\n";
  return out.trim();
}
