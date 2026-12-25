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
import CopyButton from "@features/csm-tools/components/CopyButton";

interface ValueRowProps {
  /** Short name of the value ("SHA-256"); omit for a bare list of values. */
  label?: string;
  value: string;
  /** What the copy button is called, for a screen reader. */
  copyLabel: string;
}

/** One value in monospace with its own copy button. */
export default function ValueRow({ label, value, copyLabel }: ValueRowProps): JSX.Element {
  return (
    <Box
      sx={{
        display: "flex",
        alignItems: "center",
        gap: 1.5,
        px: 1.5,
        py: 0.75,
        border: 1,
        borderColor: "divider",
        borderRadius: 1,
      }}
    >
      {label && (
        <Typography variant="caption" color="text.secondary" sx={{ width: 110, flexShrink: 0, fontWeight: 600 }}>
          {label}
        </Typography>
      )}
      <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all", flexGrow: 1, minWidth: 0 }}>
        {value}
      </Typography>
      <CopyButton label={copyLabel} text={value} />
    </Box>
  );
}
