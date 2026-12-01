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

import { useRef, type ReactNode } from "react";
import { Box, MenuItem } from "@mui/material";
import { Outlet, useMatch } from "react-router";
import { useOverview } from "@api/hooks";
import type { Overview } from "@api/types";
import { FetchProgressBar, FetchProgressProvider } from "@components/FetchProgressBar";
import { FilterSelect } from "@components/FilterSelect";
import { IssueSearchBox } from "@components/IssueSearchBox";
import { UserProfile } from "@components/UserProfile";
import { useFetchProgressActive } from "@lib/fetchProgress";
import { useBreakpointUp } from "@lib/layout";
import { useHeaderScrollPadding } from "@lib/useHeaderScrollPadding";
import { NO_PRIORITY_VALUE, priorityOptionsFrom, productOptionsFrom, toFilterList, useGlobalFilters } from "@lib/filters";

/** The header's global Product/Priority selects, whose option lists come from the overview's own `options`. */
function GlobalFilterSelects({ overview }: { overview: Overview | undefined }) {
  const { product, priority, setFilter } = useGlobalFilters();

  const productOptions = productOptionsFrom(overview?.options.products);
  const priorityOptions = priorityOptionsFrom(overview?.options.priorities);

  return (
    <Box sx={{ display: "flex", alignItems: "center", gap: "10px", width: { xs: "100%", sm: "auto" } }}>
      <FilterSelect label="Product filter" value={product ?? "all"} onChange={(v) => setFilter("products", v === "all" ? "" : v)}>
        <MenuItem value="all">All Products</MenuItem>
        {productOptions.map((p) => (
          <MenuItem key={p.value} value={p.value}>
            {p.label}
          </MenuItem>
        ))}
      </FilterSelect>

      <FilterSelect label="Priority filter" value={priority ?? "all"} onChange={(v) => setFilter("priorities", v === "all" ? "" : v)}>
        <MenuItem value="all">All Priorities</MenuItem>
        {priorityOptions.map((p) => (
          <MenuItem key={p.value} value={p.value}>
            {p.label}
          </MenuItem>
        ))}
        <MenuItem value={NO_PRIORITY_VALUE}>No priority</MenuItem>
      </FilterSelect>
    </Box>
  );
}

/** The WSO2 pulse mark shown in the top nav bar. */
function Logo() {
  return <Box component="img" src="/wso2-pulse.svg" alt="WSO2" sx={{ height: 34, width: 34, display: "block" }} />;
}

/** The signed-in app frame: top nav with global product/priority filters, routed content below. */
export default function AppShell({ children }: { children?: ReactNode }) {
  return (
    <FetchProgressProvider>
      <AppShellContent>{children}</AppShellContent>
    </FetchProgressProvider>
  );
}

function AppShellContent({ children }: { children?: ReactNode }) {
  const progressActive = useFetchProgressActive();
  const onIssuesPage = useMatch("/issues");
  const { product, priority } = useGlobalFilters();
  // Off /issues this is the dashboard's own filtered overview (same query
  // key, so one request); on /issues, whose dropdowns own the filter keys, it
  // is the unfiltered overview that page also reads.
  const { data: overview } = useOverview(
    onIssuesPage ? {} : { products: toFilterList(product), priorities: toFilterList(priority) },
  );

  // Below sm the header is static.
  const roomy = useBreakpointUp("sm");
  const headerRef = useRef<HTMLElement>(null);
  useHeaderScrollPadding(headerRef, roomy);

  return (
    // No bgcolor here — Oxygen UI's MuiCssBaseline override paints the
    // Acrylic radial-gradient body backdrop (see theme/global.css); an
    // opaque background on this wrapper would hide it completely.
    <Box sx={{ minHeight: "100vh", color: "var(--sla-fg)" }}>
      <FetchProgressBar active={progressActive} />
      <Box
        component="header"
        ref={headerRef}
        sx={{
          position: { xs: "static", sm: "sticky" },
          top: 0,
          zIndex: 20,
          borderBottom: "1px solid var(--sla-border)",
          // Opaque, so the content scrolling under it does not show through.
          bgcolor: "var(--sla-card-solid)",
        }}
      >
        <Box
          sx={{
            mx: "auto",
            maxWidth: 1480,
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            columnGap: "20px",
            rowGap: "10px",
            px: { xs: "16px", sm: "28px" },
            py: { xs: "10px", sm: "14px" },
          }}
        >
          {/* Below sm: row 1 is this brand and the avatar, row 2 the filters. */}
          <Box sx={{ mr: "auto", minWidth: 0, display: "flex", alignItems: "center", gap: 1.5, order: 1 }}>
            <Logo />
            <Box sx={{ minWidth: 0 }}>
              <Box sx={{ fontSize: 16, fontWeight: 600, letterSpacing: "-0.01em" }}>Git Internals Dashboard</Box>
              <Box sx={{ fontSize: 12, color: "var(--sla-fg3)" }}>Product discussions raised by CS: SLA status</Box>
            </Box>
          </Box>

          <Box sx={{ order: { xs: 3, sm: 2 }, display: "flex", flexBasis: { xs: "100%", sm: "auto" } }}>
            {onIssuesPage ? <IssueSearchBox /> : <GlobalFilterSelects overview={overview} />}
          </Box>

          <Box sx={{ order: { xs: 2, sm: 3 }, ml: { xs: "auto", sm: 0 }, display: "flex", alignItems: "center", gap: "10px", pl: { sm: 1 } }}>
            <UserProfile />
          </Box>
        </Box>
      </Box>

      <Box component="main" sx={{ mx: "auto", maxWidth: 1480, px: { xs: "16px", sm: "28px" }, pb: "60px", pt: 3 }}>
        {children ?? <Outlet />}
      </Box>
    </Box>
  );
}
