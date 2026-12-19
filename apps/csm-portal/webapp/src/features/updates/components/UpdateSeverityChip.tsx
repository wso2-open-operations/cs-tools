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

import { alpha, Chip, useTheme } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { getAdvisorySeverityColor } from "@features/updates/utils/severity";

interface UpdateSeverityChipProps {
  /** Raw severity label; renders nothing when empty. */
  severity: string | null | undefined;
}

/**
 * Severity chip shown next to the update-type chip. Known severities use the
 * theme palette; unknown values render in a neutral style.
 */
export default function UpdateSeverityChip({
  severity,
}: UpdateSeverityChipProps): JSX.Element | null {
  const theme = useTheme();
  const label = severity?.trim();
  if (!label) return null;
  const color = getAdvisorySeverityColor(label);
  const main = color ? theme.palette[color].main : theme.palette.text.secondary;
  const text = color ? theme.palette[color].dark : theme.palette.text.secondary;
  return (
    <Chip
      label={label}
      size="small"
      aria-label={`Severity: ${label}`}
      sx={{
        height: 22,
        fontSize: "0.72rem",
        fontWeight: 600,
        bgcolor: alpha(main, 0.15),
        color: text,
        border: `1px solid ${alpha(main, 0.35)}`,
      }}
    />
  );
}
