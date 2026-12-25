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

import { Box, InputAdornment, TextField, Typography } from "@wso2/oxygen-ui";
import { Search } from "@wso2/oxygen-ui-icons-react";
import { useState, type JSX } from "react";
import { Link } from "react-router";
import { TOOL_GROUPS, TOOLS, type ToolDefinition } from "@features/csm-tools/toolRegistry";

/** Tools whose label or description contains the text, ignoring case and outer spaces. */
function filterTools(tools: ReadonlyArray<ToolDefinition>, query: string): ToolDefinition[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [...tools];
  return tools.filter(
    (tool) => tool.label.toLowerCase().includes(needle) || tool.description.toLowerCase().includes(needle),
  );
}

/**
 * The home of /tools: every tool as a tile under its group, with a search box.
 * The search text lives in this component's state only: it is not put in the
 * URL, saved or logged.
 */
export default function ToolsHome(): JSX.Element {
  const [query, setQuery] = useState("");
  const matches = filterTools(TOOLS, query);

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 3 }}>
      <TextField
        label="Search tools"
        type="search"
        size="small"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        sx={{ maxWidth: 420 }}
        slotProps={{
          input: {
            startAdornment: (
              <InputAdornment position="start">
                <Search size={16} aria-hidden />
              </InputAdornment>
            ),
          },
        }}
      />
      {matches.length === 0 && (
        <Typography role="status" color="text.secondary">
          No tools match your search.
        </Typography>
      )}
      {TOOL_GROUPS.map((group) => {
        const inGroup = matches.filter((tool) => tool.group === group.id);
        if (inGroup.length === 0) return null;
        return (
          <Box component="section" key={group.id} aria-labelledby={`tools-home-${group.id}`}>
            <Typography variant="overline" component="h2" id={`tools-home-${group.id}`} color="text.secondary">
              {group.label}
            </Typography>
            <Box
              component="ul"
              sx={{
                listStyle: "none",
                m: 0,
                p: 0,
                mt: 1,
                display: "grid",
                gap: 2,
                gridTemplateColumns: "repeat(auto-fill, minmax(240px, 1fr))",
              }}
            >
              {inGroup.map((tool) => (
                <li key={tool.id}>
                  <ToolTile tool={tool} />
                </li>
              ))}
            </Box>
          </Box>
        );
      })}
    </Box>
  );
}

function ToolTile({ tool }: { tool: ToolDefinition }): JSX.Element {
  const Icon = tool.icon;
  const labelId = `tool-tile-${tool.id}-label`;
  const descriptionId = `tool-tile-${tool.id}-description`;
  return (
    <Box
      component={Link}
      to={`/tools/${tool.id}`}
      aria-labelledby={labelId}
      aria-describedby={descriptionId}
      sx={{
        display: "flex",
        flexDirection: "column",
        gap: 1,
        height: "100%",
        p: 2,
        boxSizing: "border-box",
        color: "text.primary",
        textDecoration: "none",
        bgcolor: "background.paper",
        border: 1,
        borderColor: "divider",
        borderRadius: 1,
        "&:hover": { bgcolor: "action.hover", borderColor: "primary.main" },
        "&:focus-visible": { outline: "2px solid", outlineColor: "primary.main", outlineOffset: 2 },
      }}
    >
      <Box sx={{ color: "primary.main", display: "flex" }}>
        <Icon size={24} aria-hidden />
      </Box>
      <Typography id={labelId} variant="subtitle1" component="span" sx={{ fontWeight: 600 }}>
        {tool.label}
      </Typography>
      <Typography id={descriptionId} variant="body2" component="span" color="text.secondary">
        {tool.description}
      </Typography>
    </Box>
  );
}
