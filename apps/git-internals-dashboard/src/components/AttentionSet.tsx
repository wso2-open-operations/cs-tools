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

import { useState } from "react";
import { Link } from "react-router";
import { Box, Skeleton } from "@mui/material";
import { useItems } from "@api/hooks";
import type { Item, PriorityTier } from "@api/types";
import { ErrorState } from "@components/ErrorState";
import { IssueList } from "@components/IssueList";
import { IssueTimelineRow } from "@components/IssueTimelineRow";
import { StaleDataAlert } from "@components/StaleDataAlert";
import { errorMessage } from "@lib/apiError";
import { isAckOnly, tiersWithoutResolution } from "@lib/sla";
import { acrylicSurfaceSx } from "@lib/surfaces";

const MONO = "var(--font-mono)";

type Category = "violated" | "atRisk";

const CHIPS: { key: Category; label: string; color: string; tint: string }[] = [
  { key: "violated", label: "Violated", color: "var(--sla-violated)", tint: "var(--sla-violated-tint)" },
  { key: "atRisk", label: "At risk", color: "var(--sla-at-risk)", tint: "var(--sla-at-risk-tint)" },
];

interface AttentionSetProps {
  /** The API's tier list, to tell a tier with no resolution SLA from one with a resolution clock. */
  tiers: PriorityTier[];
  products?: string[];
  priorities?: string[];
}

/** The most rows the API returns in one page. */
const FETCH_LIMIT = 100;

/** Max rows shown, applied after the chip filter so every chip combination still fills up to this many. */
const MAX_ROWS = 10;

/** Whether either of the item's clocks is in the given category. */
function inCategory(item: Item, key: Category): boolean {
  return item.acknowledgement.bucket === key || item.resolution.bucket === key;
}

/** Top-10 filterable list of violated/at-risk items (either clock), with toggleable category chips and a link to the full list. */
export function AttentionSet({ tiers, products, priorities }: AttentionSetProps) {
  const [active, setActive] = useState<Set<Category>>(new Set(["violated", "atRisk"]));

  // Capped summary, not a browse view: no pagination/sort controls of its
  // own, just a bounded top-N by SLA consumption. Fetches more than MAX_ROWS
  // because the chip filter below runs client-side and can drop rows. The full, paginated list
  // lives on the Issues page (bucket=attention).
  const { data, isError, error, errorUpdatedAt, refetch } = useItems({
    bucket: "attention",
    sort: "slaPercentage",
    limit: FETCH_LIMIT,
    products,
    priorities,
  });

  // Flips a category chip's on/off membership in the active filter set.
  const toggle = (key: Category) =>
    setActive((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });

  const failed = isError && data === undefined;
  const loading = data === undefined && !failed;
  const matching = (data?.items ?? []).filter((i) => CHIPS.some((ch) => active.has(ch.key) && inCategory(i, ch.key)));
  const rows = matching.slice(0, MAX_ROWS);

  const total = data?.total ?? 0;
  const fetched = data?.items.length ?? 0;
  // The heading always shows the server total; with a chip off, the rows are
  // the fetched ones that match the chips that are on.
  const chipsFilter = active.size < CHIPS.length;
  const showing = `showing ${matching.length}${CHIPS.filter((ch) => active.has(ch.key)).map((ch) => ` ${ch.label.toLowerCase()}`).join(" or ")}`;

  // The chips are an either-clock filter, which the issues page's per-clock
  // SLA dropdowns cannot express (they narrow each clock separately), so the
  // link always carries the attention scope.
  const viewAllParams = new URLSearchParams({ bucket: "attention" });
  for (const p of products ?? []) viewAllParams.append("products", p);
  for (const p of priorities ?? []) viewAllParams.append("priorities", p);
  const viewAllTo = `/issues?${viewAllParams.toString()}`;
  const noResolution = tiersWithoutResolution(tiers);

  return (
    <Box sx={{ ...acrylicSurfaceSx, overflow: "hidden", borderRadius: "16px", border: "1px solid var(--sla-border)", boxShadow: "0 1px 2px rgba(17,24,39,.04)" }}>
      <Box sx={{ display: "flex", flexWrap: "wrap", alignItems: "center", justifyContent: "space-between", gap: "14px", px: "22px", pb: 2, pt: 2.5 }}>
        <Box component="h2" sx={{ m: 0, fontSize: 15, fontWeight: 600, lineHeight: 1.2, letterSpacing: "-0.01em" }}>
          Needs attention
          {!loading && (
            <Box component="span" sx={{ ml: "6px", fontSize: 13, color: "var(--sla-fg3)", fontFamily: MONO }}>· {total} {total === 1 ? "issue" : "issues"}</Box>
          )}
        </Box>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
          <Box component={Link} to={viewAllTo} sx={{ mr: 1, fontSize: 12.5, fontWeight: 500, color: "var(--sla-primary)", "&:hover": { textDecoration: "underline" } }}>
            {loading ? "View all" : `View all ${total}`}
          </Box>
          {CHIPS.map((ch) => {
            const on = active.has(ch.key);
            return (
              <Box
                key={ch.key}
                component="button"
                type="button"
                aria-pressed={on}
                onClick={() => toggle(ch.key)}
                sx={{
                  display: "flex",
                  alignItems: "center",
                  gap: 0.75,
                  borderRadius: "8px",
                  px: "11px",
                  py: 0.75,
                  fontSize: 12.5,
                  fontWeight: 500,
                  cursor: "pointer",
                  border: `1px solid ${on ? ch.color : "var(--sla-border)"}`,
                  bgcolor: on ? ch.tint : "var(--sla-card)",
                  color: on ? ch.color : "var(--sla-fg3)",
                }}
              >
                <Box component="span" sx={{ height: 8, width: 8, borderRadius: "50%", bgcolor: ch.color, opacity: on ? 1 : 0.3 }} />
                {ch.label}
              </Box>
            );
          })}
          {chipsFilter && !loading && (
            <Box component="span" sx={{ fontSize: 12, color: "var(--sla-fg3)" }}>
              {showing}
            </Box>
          )}
        </Box>
      </Box>

      {isError && data !== undefined && (
        <StaleDataAlert key={errorUpdatedAt} message={errorMessage(error, "Failed to refresh issues")} />
      )}

      <IssueList
        label="Needs attention issues"
        variant="compact"
        header={
          <>
            <span role="columnheader">Issue</span>
            <span role="columnheader">Resolution</span>
            <span role="columnheader">Acknowledgement</span>
            <span role="columnheader">Priority</span>
            <span role="columnheader">Product</span>
            <span role="columnheader">Status</span>
            <span role="columnheader">Age</span>
          </>
        }
      >
        {rows.map((item) => (
          <IssueTimelineRow key={item.id} item={item} ackOnly={isAckOnly(item, noResolution)} />
        ))}
      </IssueList>

      {failed ? (
        <ErrorState compact message={errorMessage(error, "Failed to load issues")} onRetry={() => void refetch()} />
      ) : loading ? (
        <Box aria-busy sx={{ display: "flex", flexDirection: "column", gap: 1, px: "22px", py: 1.5 }}>
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} variant="rounded" data-testid="attention-skeleton" sx={{ height: 36, width: "100%" }} />
          ))}
        </Box>
      ) : rows.length === 0 ? (
        total > 0 ? (
          <Box sx={{ display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center", gap: 1.25, px: 2.5, py: 6 }}>
            <Box component="span" sx={{ fontSize: 14, fontWeight: 600, color: "var(--sla-fg2)" }}>{total > fetched ? `None of the top ${fetched} match these chips` : `None of the ${fetched} ${fetched === 1 ? "issue matches" : "issues match"} these chips`}</Box>
            <Box component={Link} to={viewAllTo} sx={{ fontSize: 12.5, color: "var(--sla-primary)", "&:hover": { textDecoration: "underline" } }}>
              View all {total} on the issues page
            </Box>
          </Box>
        ) : (
          <Box sx={{ display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center", gap: 1.25, px: 2.5, py: 6 }}>
            <Box component="span" sx={{ display: "flex", height: 40, width: 40, alignItems: "center", justifyContent: "center", borderRadius: "50%", bgcolor: "var(--sla-ok-tint)", fontSize: 20, fontWeight: 700, color: "var(--sla-ok)" }}>✓</Box>
            <Box component="span" sx={{ fontSize: 14, fontWeight: 600, color: "var(--sla-ok)" }}>No issues need attention</Box>
            <Box component="span" sx={{ fontSize: 12.5, color: "var(--sla-fg3)" }}>Nothing is violated or at risk for the current filters.</Box>
          </Box>
        )
      ) : null}
    </Box>
  );
}
