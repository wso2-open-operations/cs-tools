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

import { useMediaQuery, useTheme } from "@mui/material";

type Breakpoint = "sm" | "md" | "lg";

/** Whether the viewport is at least the breakpoint's width. */
export function useBreakpointUp(key: Breakpoint): boolean {
  const theme = useTheme();
  return useMediaQuery(theme.breakpoints.up(key));
}

/** Which issue list a row belongs to: the /issues page (full) or the dashboard's attention list (compact). */
export type IssueRowVariant = "full" | "compact";

/** How issue rows are laid out, for both variants: stacked two-line blocks below lg, the wide table from lg. */
export type RowLayout = "stacked" | "wide";

export function useRowLayout(): RowLayout {
  return useBreakpointUp("lg") ? "wide" : "stacked";
}
