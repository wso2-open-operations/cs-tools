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

import { Box, Chip } from "@mui/material";
import type { ClockStanding, SlaClock } from "@api/types";
import { badgeSx, bucketColor, bucketLabel, fmtSlaTime, slaDetail } from "@lib/sla";

const MONO = "var(--font-mono)";

/** A clock's state badge with its time text in SLA hours ("Overdue by 36h"); the percentage and budget are in its tooltip. An em dash when there is no standing. */
export function SlaBadge({ standing, clock }: { standing: ClockStanding | null | undefined; clock: SlaClock }) {
  if (!standing) return <span style={{ color: "var(--sla-fg3)" }}>—</span>;
  const { bucket, sla } = standing;
  const sx = badgeSx(bucket);
  const time = fmtSlaTime(bucket, sla);
  return (
    <Box component="span" title={slaDetail(bucket, sla) || undefined} sx={{ display: "inline-flex", alignItems: "center", gap: "8px", whiteSpace: "nowrap" }}>
      <Chip
        label={bucketLabel(bucket, clock)}
        variant="outlined"
        size="small"
        sx={{ fontWeight: 500, borderColor: sx.borderColor, backgroundColor: sx.backgroundColor, color: sx.color }}
      />
      {time && (
        <Box component="span" sx={{ fontFamily: MONO, fontSize: 11.5, fontWeight: 600, color: bucketColor(bucket) }}>
          {time}
        </Box>
      )}
    </Box>
  );
}
