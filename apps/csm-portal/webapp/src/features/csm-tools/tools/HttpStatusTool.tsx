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

import { Box, TextField, Typography } from "@wso2/oxygen-ui";
import { useMemo, useState, type ChangeEvent, type JSX } from "react";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import { filterHttpStatuses } from "@features/csm-tools/utils/httpStatus";

const CATEGORY_COLOR: Readonly<Record<number, string>> = {
  1: "info.main",
  2: "success.main",
  3: "secondary.main",
  4: "warning.main",
  5: "error.main",
};

export default function HttpStatusTool(): JSX.Element {
  const [query, setQuery] = useState("");
  const groups = useMemo(() => filterHttpStatuses(query), [query]);

  return (
    <ToolPanel title="HTTP Status Reference" description="Status codes with what each one means.">
      <TextField
        label="Search by code, name or description"
        type="search"
        value={query}
        onChange={(e: ChangeEvent<HTMLInputElement>) => setQuery(e.target.value)}
        sx={{ maxWidth: 420 }}
      />
      {groups.length === 0 && (
        <Typography color="text.secondary" role="status">
          No matching status codes.
        </Typography>
      )}
      {groups.map((group) => (
        <Box key={group.category} component="section" aria-label={group.label}>
          <Typography variant="overline" component="h3" color="text.secondary">
            {group.label}
          </Typography>
          <Box component="ul" sx={{ listStyle: "none", m: 0, p: 0, display: "flex", flexDirection: "column", gap: 0.5 }}>
            {group.statuses.map((status) => (
              <Box
                key={status.code}
                component="li"
                sx={{
                  display: "flex",
                  flexWrap: "wrap",
                  alignItems: "baseline",
                  gap: 1.5,
                  px: 1.5,
                  py: 0.75,
                  border: 1,
                  borderColor: "divider",
                  borderLeft: 4,
                  borderLeftColor: CATEGORY_COLOR[group.category],
                  borderRadius: 1,
                }}
              >
                <Typography component="span" sx={{ fontFamily: "monospace", fontWeight: 700, width: 44 }}>
                  {status.code}
                </Typography>
                <Typography component="span" variant="body2" sx={{ fontWeight: 600, minWidth: 220 }}>
                  {status.name}
                </Typography>
                <Typography component="span" variant="body2" color="text.secondary" sx={{ flex: 1, minWidth: 200 }}>
                  {status.description}
                </Typography>
              </Box>
            ))}
          </Box>
        </Box>
      ))}
    </ToolPanel>
  );
}
