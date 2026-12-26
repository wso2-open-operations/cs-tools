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
 * Layout containment for the element that renders a rich text body. Rich text
 * keeps its inline sizes and spacing, so a wide table or a large block has to
 * scroll inside this element instead of spilling over the page around it.
 *
 * `overflow` provides the scrolling and `contain: paint` keeps positioned
 * content inside the same box. Both clip at the box edge, so focus rings of
 * links and images are drawn inside the element's own outline, and ordered
 * lists get enough padding for three digit numbers (the doubled selector wins
 * over a view's own narrower list padding).
 */
export const RICH_TEXT_CONTAINMENT_SX = {
  maxWidth: "100%",
  minWidth: 0,
  overflow: "auto",
  contain: "paint",
  "&& ol": { paddingInlineStart: "3em" },
  "& a:focus-visible, & [tabindex]:focus-visible": { outlineOffset: "-2px" },
} as const;
