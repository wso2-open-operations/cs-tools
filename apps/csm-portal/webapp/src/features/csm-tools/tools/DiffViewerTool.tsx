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

import { alpha, Alert, Box, Button, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ToolTextField from "@features/csm-tools/components/ToolTextField";
import { diffText, type DiffKind, type DiffResult } from "@features/csm-tools/utils/diff";

const PREFIX: Readonly<Record<DiffKind, string>> = { eq: "  ", add: "+ ", del: "- " };

export default function DiffViewerTool(): JSX.Element {
  const [left, setLeft] = useState("");
  const [right, setRight] = useState("");
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [error, setError] = useState("");

  const compare = (): void => {
    const result = diffText(left, right);
    if (result.ok) {
      setDiff(result.value);
      setError("");
    } else {
      setDiff(null);
      setError(result.error);
    }
  };

  const clear = (): void => {
    setLeft("");
    setRight("");
    setDiff(null);
    setError("");
  };

  return (
    <ToolPanel title="Diff Viewer" description="Compares two texts line by line (up to 2000 lines each).">
      <Box sx={{ display: "grid", gap: 2, gridTemplateColumns: { xs: "1fr", md: "1fr 1fr" } }}>
        <ToolTextField label="Original" value={left} onChange={setLeft} placeholder="Paste the original text" />
        <ToolTextField label="Modified" value={right} onChange={setRight} placeholder="Paste the modified text" />
      </Box>
      {error && (
        <Alert severity="error" role="alert">
          {error}
        </Alert>
      )}
      <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
        <Button variant="contained" onClick={compare}>
          Compare
        </Button>
        <Box sx={{ flexGrow: 1 }} />
        <Button size="small" color="error" variant="text" disabled={!left && !right && !diff} onClick={clear}>
          Clear
        </Button>
      </Box>
      {diff && (
        <Box>
          <Typography variant="body2" role="status" sx={{ mb: 1 }}>
            <Box component="span" sx={{ color: "success.main", fontWeight: 600 }}>
              +{diff.added} added
            </Box>
            {"  "}
            <Box component="span" sx={{ color: "error.main", fontWeight: 600 }}>
              -{diff.removed} removed
            </Box>
          </Typography>
          <Box
            component="pre"
            tabIndex={0}
            aria-label="Differences"
            sx={{
              m: 0,
              border: 1,
              borderColor: "divider",
              borderRadius: 1,
              fontFamily: "monospace",
              fontSize: 13,
              overflow: "auto",
              maxHeight: 480,
            }}
          >
            {diff.lines.map((line, i) => (
              <Box
                key={i}
                component="span"
                sx={{
                  display: "block",
                  px: 1.5,
                  whiteSpace: "pre-wrap",
                  wordBreak: "break-word",
                  bgcolor:
                    line.kind === "add"
                      ? (theme) => alpha(theme.palette.success.main, 0.18)
                      : line.kind === "del"
                        ? (theme) => alpha(theme.palette.error.main, 0.18)
                        : "transparent",
                }}
              >
                {PREFIX[line.kind]}
                {line.text}
              </Box>
            ))}
          </Box>
        </Box>
      )}
    </ToolPanel>
  );
}
