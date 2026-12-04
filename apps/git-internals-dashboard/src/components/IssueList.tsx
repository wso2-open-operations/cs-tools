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

import { Children, type ReactNode } from "react";
import { Box } from "@mui/material";
import { gridTemplate, ROW_COLUMN_GAP, type IssueRowVariant } from "@lib/grid";
import { useRowLayout } from "@lib/layout";

interface IssueListProps {
  /** Accessible name of the table or list. */
  label: string;
  variant: IssueRowVariant;
  /** The header row's cells, each a columnheader; only shown when laid out as a table (from lg). */
  header: ReactNode;
  /** The issue rows. */
  children?: ReactNode;
}

/**
 * The issue rows with their semantics: a table with a column header row (from
 * lg), below that a list of two-line items and
 * no header row. Loading and empty
 * states belong outside it.
 */
export function IssueList({ label, variant, header, children }: IssueListProps) {
  const layout = useRowLayout();
  const hasRows = Children.count(children) > 0;

  if (layout === "stacked") {
    return hasRows ? (
      <Box role="list" aria-label={label} sx={{ borderTop: "1px solid var(--sla-border-soft)" }}>
        {children}
      </Box>
    ) : null;
  }

  return (
    <Box role="table" aria-label={label}>
      <Box role="rowgroup">
        <Box
          role="row"
          sx={{
            display: "grid",
            columnGap: ROW_COLUMN_GAP,
            borderTop: "1px solid var(--sla-border-soft)",
            borderBottom: "1px solid var(--sla-border-soft)",
            bgcolor: "var(--sla-surface-muted)",
            px: "22px",
            py: 1.25,
            fontSize: 11,
            fontWeight: 600,
            textTransform: "uppercase",
            letterSpacing: "0.05em",
            color: "var(--sla-fg3)",
            gridTemplateColumns: gridTemplate(variant),
          }}
        >
          {header}
        </Box>
      </Box>
      {hasRows && <Box role="rowgroup">{children}</Box>}
    </Box>
  );
}
