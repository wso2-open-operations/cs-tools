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

import { Box, Tooltip } from "@wso2/oxygen-ui";
import { GitBranchPlus } from "@wso2/oxygen-ui-icons-react";
import type { JSX } from "react";

export const ORIGINATING_CASE_LABEL = "Created from this case";

/**
 * Marks the case a product discussion was created from: a small (12px) icon
 * in `text.secondary` with a tooltip. Focusable so keyboard users get the tooltip, named for screen
 * readers, and it swallows clicks and keys so a clickable row does not open.
 */
export default function OriginatingCaseIcon(): JSX.Element {
  return (
    <Tooltip title={ORIGINATING_CASE_LABEL} arrow>
      <Box
        component="span"
        role="img"
        aria-label={ORIGINATING_CASE_LABEL}
        tabIndex={0}
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => e.stopPropagation()}
        sx={{
          display: "inline-flex",
          alignItems: "center",
          color: "text.secondary",
          borderRadius: 0.5,
          "&:focus-visible": { outline: "2px solid", outlineColor: "primary.main", outlineOffset: 2 },
        }}
      >
        <GitBranchPlus size={12} aria-hidden />
      </Box>
    </Tooltip>
  );
}
