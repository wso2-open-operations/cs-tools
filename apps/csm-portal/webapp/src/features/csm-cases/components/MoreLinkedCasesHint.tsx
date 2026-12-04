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

import { Box, Typography } from "@wso2/oxygen-ui";
import type { JSX } from "react";

const visuallyHidden = {
  position: "absolute",
  width: "1px",
  height: "1px",
  m: "-1px",
  p: 0,
  overflow: "hidden",
  clip: "rect(0 0 0 0)",
  whiteSpace: "nowrap",
  border: 0,
} as const;

/** A small " +N" after the originating case when the issue is linked to more cases. */
export default function MoreLinkedCasesHint({
  linkedCases,
}: {
  linkedCases?: readonly unknown[] | null;
}): JSX.Element | null {
  const more = (linkedCases?.length ?? 0) - 1;
  if (more < 1) return null;
  const label = `and ${more} more linked case${more === 1 ? "" : "s"}`;
  return (
    <Typography component="span" variant="caption" color="text.secondary" title={label}>
      <span aria-hidden="true">{` +${more}`}</span>
      <Box component="span" sx={visuallyHidden}>
        {label}
      </Box>
    </Typography>
  );
}
