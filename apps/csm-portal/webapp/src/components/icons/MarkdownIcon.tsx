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

import type { JSX, SVGProps } from "react";

export interface MarkdownIconProps extends Omit<SVGProps<SVGSVGElement>, "width" | "height"> {
  /** Width in px; the height follows the mark's 208:128 aspect ratio. */
  size?: number;
}

/** The standard Markdown mark (the icon package has none). Inherits the text colour. */
export default function MarkdownIcon({ size = 16, ...svgProps }: MarkdownIconProps): JSX.Element {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 208 128"
      width={size}
      height={(size * 128) / 208}
      aria-hidden="true"
      focusable="false"
      {...svgProps}
    >
      <rect width="198" height="118" x="5" y="5" ry="10" stroke="currentColor" strokeWidth="10" fill="none" />
      <path d="M30 98V30h20l20 25 20-25h20v68H90V59L70 84 50 59v39zm125 0l-30-33h20V30h20v35h20z" fill="currentColor" />
    </svg>
  );
}
