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

import {
  Box,
  CircularProgress,
  List,
  ListItemButton,
  ListItemIcon,
  ListItemText,
  ListSubheader,
  Paper,
  Typography,
} from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import { Suspense, type JSX } from "react";
import { Link, Navigate, useLocation, useParams } from "react-router";
import ToolsHome from "@features/csm-tools/components/ToolsHome";
import { isCodecMode } from "@features/csm-tools/utils/codecMode";
import { LEGACY_TOOL_REDIRECTS, TOOL_GROUPS, toolById, toolsInGroup } from "@features/csm-tools/toolRegistry";

/**
 * Small developer and support utilities (encoders, decoders, formatters,
 * generators). Everything runs in the browser: pasted text is never sent
 * anywhere, saved, put in the URL or logged. Only the open tool's id is in the
 * path (`/tools/<id>`).
 */
export default function CsmToolsPage(): JSX.Element {
  const { toolId } = useParams<{ toolId?: string }>();
  const location = useLocation();

  // Bare /tools is the tile home: no tool is opened for the user.
  if (!toolId) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <Typography variant="h5" component="h1">
          Tools
        </Typography>
        <ToolsHome />
      </Box>
    );
  }

  const active = toolById(toolId);
  // An old encode or decode id opens the merged tool in the same direction. The
  // direction travels in router state, not the URL.
  const legacy = toolId && Object.hasOwn(LEGACY_TOOL_REDIRECTS, toolId) ? LEGACY_TOOL_REDIRECTS[toolId] : undefined;
  if (!active && legacy) {
    return <Navigate to={`/tools/${legacy.id}`} replace state={{ mode: legacy.mode }} />;
  }
  // An id that is no longer (or never was) a tool goes to the tile home.
  if (!active) return <Navigate to="/tools" replace />;
  const Tool = active.component;
  const stateMode = (location.state as { mode?: unknown } | null)?.mode;
  const initialMode = isCodecMode(stateMode) ? stateMode : undefined;

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Typography variant="h5" component="h1">
        Tools
      </Typography>
      <Box sx={{ display: "flex", gap: 3, flexDirection: { xs: "column", md: "row" }, alignItems: "flex-start" }}>
        <Paper
          component="nav"
          aria-label="Tools"
          variant="outlined"
          sx={{ width: { xs: "100%", md: 240 }, flexShrink: 0, pb: 1 }}
        >
          <List dense disablePadding>
            <ListItemButton component={Link} to="/tools">
              <ListItemIcon sx={{ minWidth: 28 }}>
                <ArrowLeft size={16} aria-hidden />
              </ListItemIcon>
              <ListItemText primary="All tools" />
            </ListItemButton>
          </List>
          {TOOL_GROUPS.map((group) => (
            <List
              key={group.id}
              dense
              disablePadding
              subheader={
                <ListSubheader
                  disableSticky
                  component="h2"
                  id={`tools-group-${group.id}`}
                  sx={{ bgcolor: "transparent", lineHeight: "32px", mt: 1, typography: "overline" }}
                >
                  {group.label}
                </ListSubheader>
              }
              aria-labelledby={`tools-group-${group.id}`}
            >
              {toolsInGroup(group.id).map((tool) => (
                <ListItemButton
                  key={tool.id}
                  component={Link}
                  to={`/tools/${tool.id}`}
                  selected={tool.id === active.id}
                  aria-current={tool.id === active.id ? "page" : undefined}
                >
                  <ListItemText primary={tool.label} />
                </ListItemButton>
              ))}
            </List>
          ))}
        </Paper>
        <Box sx={{ flex: 1, minWidth: 0, width: "100%" }}>
          <Suspense
            fallback={
              <Box sx={{ display: "flex", justifyContent: "center", py: 6 }}>
                <CircularProgress aria-label="Loading tool" />
              </Box>
            }
          >
            {/* Keyed by tool so switching starts from empty boxes: nothing pasted
                into one tool carries over into another. */}
            <Tool key={active.id} initialMode={initialMode} />
          </Suspense>
        </Box>
      </Box>
    </Box>
  );
}
