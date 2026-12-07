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

import { Box, Tooltip } from "@mui/material";
import { useNow } from "@lib/now";
import { formatAbsoluteTimestamp, formatRelativeTime } from "@lib/time";

interface RelativeTimeProps {
  iso: string | null | undefined;
}

/** Relative timestamp ("7h ago"), with the exact timestamp shown on hover. No tooltip when iso itself is absent. */
export function RelativeTime({ iso }: RelativeTimeProps) {
  const tickerNow = useNow();
  const text = formatRelativeTime(iso, tickerNow);
  const span = (
    <Box component="span" sx={{ whiteSpace: "nowrap" }}>
      {text}
    </Box>
  );

  if (iso == null) return span;

  return (
    <Tooltip title={formatAbsoluteTimestamp(iso) ?? "Unknown time"} placement="top" arrow>
      {span}
    </Tooltip>
  );
}
