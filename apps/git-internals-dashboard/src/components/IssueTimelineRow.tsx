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

import { Box } from "@mui/material";
import type { Item } from "@api/types";
import { RelativeTime } from "@components/RelativeTime";
import { SlaBadge } from "@components/SlaBadge";
import { productLabel } from "@lib/filters";
import { gridTemplate, ROW_COLUMN_GAP, type IssueRowVariant } from "@lib/grid";
import { useRowLayout } from "@lib/layout";
import { tierLabel } from "@lib/palette";
import { prettifyStatus } from "@lib/sla";
import { safeHttpUrl } from "@lib/url";

const MONO = "var(--font-mono)";

interface IssueTimelineRowProps {
  item: Item;
  variant?: IssueRowVariant;
  /** The item's tier has no resolution SLA: only its acknowledgement clock applies. */
  ackOnly?: boolean;
}

/** The resolution state: its badge and time, or for a tier with no resolution SLA a muted note. */
function ResolutionState({ item, ackOnly }: { item: Item; ackOnly: boolean }) {
  if (ackOnly) {
    return (
      <Box component="span" sx={{ fontSize: 12, color: "var(--sla-fg3)" }}>
        No resolution SLA
      </Box>
    );
  }
  return <SlaBadge standing={item.resolution} clock="resolution" />;
}

/** The issue number and title as one link to the GitHub issue; plain text when the item has no usable URL. */
function IssueLink({ item, stacked }: { item: Item; stacked: boolean }) {
  const href = safeHttpUrl(item.htmlUrl);
  const linked = href !== "#";
  const number = (
    <Box component="span" sx={{ flexShrink: 0, fontWeight: 600, lineHeight: 1, color: "var(--sla-primary)", fontFamily: MONO, fontSize: 12.5 }}>
      #{item.issueNumber}
    </Box>
  );
  const title = (
    <Box
      component="span"
      sx={{
        fontSize: 13,
        ...(stacked
          ? { overflowWrap: "anywhere" }
          : { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }),
      }}
    >
      {item.title}
    </Box>
  );
  const clamp = stacked
    ? { display: "-webkit-box", WebkitBoxOrient: "vertical", WebkitLineClamp: 2, overflow: "hidden" } as const
    : { display: "flex", alignItems: "center", gap: "10px" } as const;
  return (
    <Box
      component={linked ? "a" : "span"}
      {...(linked
        ? { href, target: "_blank", rel: "noopener noreferrer", title: "Open issue on GitHub", "aria-label": `#${item.issueNumber} ${item.title}` }
        : {})}
      sx={{ minWidth: 0, color: "inherit", textDecoration: "none", ...clamp, ...(linked && { "&:hover": { color: "var(--sla-primary)" } }) }}
    >
      {number}
      {stacked && " "}
      {title}
    </Box>
  );
}

const mutedMono = { fontSize: 12, color: "var(--sla-fg3)", fontFamily: MONO } as const;

/** One work item in a list: a table row (from lg), a two-line block below that. */
export function IssueTimelineRow({ item, variant = "compact", ackOnly = false }: IssueTimelineRowProps) {
  const layout = useRowLayout();

  if (layout === "stacked") {
    return (
      <Box role="listitem" sx={{ px: 2, py: 1.5, borderBottom: "1px solid var(--sla-border-soft)", "&:last-of-type": { borderBottom: "none" } }}>
        <IssueLink item={item} stacked />
        <Box sx={{ mt: 0.75, display: "flex", flexWrap: "wrap", alignItems: "center", gap: "4px 10px", fontSize: 12.5, color: "var(--sla-fg2)" }}>
          <Box component="span" sx={{ display: "inline-flex", alignItems: "center", gap: "6px" }}>
            <Box component="span" sx={{ fontSize: 11, color: "var(--sla-fg3)" }}>Resolution</Box>
            <ResolutionState item={item} ackOnly={ackOnly} />
          </Box>
          <Box component="span" sx={{ display: "inline-flex", alignItems: "center", gap: "6px" }}>
            <Box component="span" sx={{ fontSize: 11, color: "var(--sla-fg3)" }}>Acknowledgement</Box>
            <SlaBadge standing={item.acknowledgement} clock="acknowledgement" />
          </Box>
          <Box component="span" sx={{ borderRadius: "6px", border: "1px solid var(--sla-border)", px: 0.75, fontSize: 11, fontWeight: 600, fontFamily: MONO }}>
            {tierLabel(item.priority)}
          </Box>
          <span>{productLabel(item)}</span>
        </Box>
      </Box>
    );
  }

  return (
    <Box
      role="row"
      sx={{
        display: "grid",
        alignItems: "center",
        columnGap: ROW_COLUMN_GAP,
        px: "22px",
        py: 1.5,
        gridTemplateColumns: gridTemplate(variant),
        borderBottom: "1px solid var(--sla-border-soft)",
        "&:last-of-type": { borderBottom: "none" },
      }}
    >
      <Box role="cell" sx={{ minWidth: 0 }}>
        <IssueLink item={item} stacked={false} />
      </Box>

      <Box role="cell" data-clock="resolution" sx={{ minWidth: 0 }}>
        <ResolutionState item={item} ackOnly={ackOnly} />
      </Box>

      <Box role="cell" data-clock="acknowledgement" sx={{ minWidth: 0 }}>
        <SlaBadge standing={item.acknowledgement} clock="acknowledgement" />
      </Box>

      <Box role="cell" sx={{ fontSize: 11, fontWeight: 600, color: "var(--sla-fg2)", fontFamily: MONO }}>
        {item.priority == null ? "—" : tierLabel(item.priority)}
      </Box>

      <Box role="cell" title={productLabel(item)} sx={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", fontSize: 12.5, color: "var(--sla-fg2)" }}>
        {productLabel(item)}
      </Box>

      <Box role="cell" sx={{ minWidth: 0 }}>
        <Box
          component="span"
          title={prettifyStatus(item.status)}
          sx={{ display: "block", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", width: "fit-content", maxWidth: "100%", borderRadius: "6px", px: 1.25, py: "3px", fontSize: 11.5, fontWeight: 500, bgcolor: "var(--sla-surface-track)", color: "var(--sla-fg2)" }}
        >
          {prettifyStatus(item.status)}
        </Box>
      </Box>

      {/* Age (compact) / Created and Updated (full) */}
      {variant === "full" ? (
        <>
          <Box role="cell" sx={mutedMono}>
            <RelativeTime iso={item.openedOn} />
          </Box>
          <Box role="cell" sx={mutedMono}>
            <RelativeTime iso={item.updatedOn} />
          </Box>
        </>
      ) : (
        <Box role="cell" sx={mutedMono}>
          <RelativeTime iso={item.openedOn} />
        </Box>
      )}
    </Box>
  );
}
