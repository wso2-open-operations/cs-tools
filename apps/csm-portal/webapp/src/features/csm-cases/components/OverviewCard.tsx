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

import { Box, Card, Typography } from "@wso2/oxygen-ui";
import { ChevronDown, ChevronUp } from "@wso2/oxygen-ui-icons-react";
import type { JSX, ReactNode } from "react";
import { Link as RouterLink } from "react-router";

export function OverviewCell({
  label,
  children,
  maxWidth,
}: {
  label: string;
  children: ReactNode;
  /** Caps the cell's width so long values (account/project names) still
   * truncate via `noWrap` when the cell sizes to its content instead of
   * stretching across a grid track — see the announcement flex row below. */
  maxWidth?: number | string;
}): JSX.Element {
  return (
    <Box
      sx={{
        display: "flex",
        flexDirection: "column",
        gap: 0.25,
        minWidth: 0,
        ...(maxWidth !== undefined ? { maxWidth } : {}),
      }}
    >
      <Typography
        variant="caption"
        color="text.secondary"
        sx={{ textTransform: "uppercase", letterSpacing: 0.4 }}
      >
        {label}
      </Typography>
      <Box sx={{ minWidth: 0 }}>{children}</Box>
    </Box>
  );
}

export function OverviewLink({
  to,
  state,
  children,
}: {
  to: string;
  /** Router state forwarded to the destination — e.g. `{ from: ... }` so a
   * case-to-case link (unlike Account/Project, which have no "Back" button
   * of their own to feed) can return to this page instead of falling
   * through to a hardcoded list route. */
  state?: unknown;
  children: ReactNode;
}): JSX.Element {
  return (
    // Real anchor (RouterLink) so account/project links are cmd/middle-clickable
    // and copyable, with plain left-click staying in-app.
    <Typography
      component={RouterLink}
      to={to}
      state={state}
      variant="body2"
      noWrap
      sx={(t) => ({
        // Block (not the default inline anchor) so `noWrap` actually clips with
        // an ellipsis inside the min-width:0 grid cell instead of overflowing
        // into the next column on a long project/account name.
        display: "block",
        cursor: "pointer",
        textDecoration: "none",
        // Brand orange (`primary.main`) on a light surface fails WCAG AA
        // (~2.5:1), and the darker `primary.dark` shade fails on the dark
        // surface (~4.0:1). Pick per colour scheme. `palette.mode` is unreliable
        // here: the app drives theming through MUI CssVars (`useColorScheme`),
        // where `palette.mode` stays pinned to the default scheme, so a
        // `mode === "dark"` check always resolved to the light branch. Scope the
        // dark colour with `applyStyles("dark", …)` instead — the same mechanism
        // the a11y button overrides use.
        color: t.palette.primary.dark,
        ...t.applyStyles("dark", {
          color: t.palette.primary.main,
        }),
        "&:hover": { textDecoration: "underline" },
        "&:focus-visible": {
          outline: "2px solid",
          outlineColor: "primary.main",
          outlineOffset: 2,
          borderRadius: 0.5,
        },
      })}
    >
      {children}
    </Typography>
  );
}

interface OverviewCardProps {
  collapsed: boolean;
  onToggleCollapsed: () => void;
  /** One-line digest shown in the slim header while collapsed. */
  collapsedSummary: string;
  /** Accessible name of the toggle button. */
  toggleLabel: string;
  /** The body; the caller renders it only while expanded. */
  children: ReactNode;
}

/**
 * The collapsible "Overview" card shell shared by the case page's facts band
 * (`CaseMetaBand`) and the product discussion page: an outlined card whose header
 * button toggles the body. Cells inside use {@link OverviewCell}.
 */
export default function OverviewCard({
  collapsed,
  onToggleCollapsed,
  collapsedSummary,
  toggleLabel,
  children,
}: OverviewCardProps): JSX.Element {
  return (
    <Card
      variant="outlined"
      sx={{
        backgroundColor: "background.default",
      }}
    >
      <Box
        component="button"
        type="button"
        onClick={onToggleCollapsed}
        aria-label={toggleLabel}
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          px: 2,
          py: collapsed ? 0.75 : 1,
          width: "100%",
          background: "none",
          border: "none",
          cursor: "pointer",
          color: "inherit",
          textAlign: "left",
          "&:hover": { bgcolor: "action.hover" },
        }}
      >
        {collapsed ? (
          <Typography
            variant="body2"
            color="text.secondary"
            noWrap
            sx={{ minWidth: 0, mr: 1 }}
          >
            {collapsedSummary}
          </Typography>
        ) : (
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{ textTransform: "uppercase", letterSpacing: 0.4, fontWeight: 600 }}
          >
            Overview
          </Typography>
        )}
        {collapsed ? <ChevronDown size={18} /> : <ChevronUp size={18} />}
      </Box>
      {children}
    </Card>
  );
}
