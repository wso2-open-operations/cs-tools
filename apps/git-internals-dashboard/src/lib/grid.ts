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

import type { IssueRowVariant } from "@lib/layout";

// Shared grid templates so issue-list headers and rows stay aligned.
export type { IssueRowVariant };

/** Space between the grid's columns. */
export const ROW_COLUMN_GAP = "12px";

// The Issue column keeps at least 240px and takes the spare width; Resolution
// and Acknowledgement are 190px; Created/Updated/Age are 84px and left-aligned
// like every other column; Product and Status shrink before anything overlaps.
// Both lists are laid out as a table only from lg ("wide"), stacked below.
// full    = Issue | Resolution | Acknowledgement | Priority | Product | Status | Created | Updated
//           (/issues)
// compact = Issue | Resolution | Acknowledgement | Priority | Product | Status | Age
//           (attention list)
export const gridTemplate = (variant: IssueRowVariant): string =>
  variant === "full"
    ? "minmax(240px, 1fr) 190px 190px 64px minmax(0, 150px) minmax(0, 140px) 84px 84px"
    : "minmax(240px, 1fr) 190px 190px 64px minmax(0, 150px) minmax(0, 140px) 84px";
