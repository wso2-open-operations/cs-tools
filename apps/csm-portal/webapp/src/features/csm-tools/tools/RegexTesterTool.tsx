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

import { alpha, Alert, Box, Checkbox, FormControlLabel, FormGroup, TextField, Typography } from "@wso2/oxygen-ui";
import { useState, type ChangeEvent, type JSX } from "react";
import { REGEX_TIMEOUT_MS, useRegexRun } from "@features/csm-tools/hooks/useRegexRun";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ToolTextField from "@features/csm-tools/components/ToolTextField";
import { REGEX_MAX_MATCHES, type RegexFlags } from "@features/csm-tools/utils/regex";

const FLAG_LABELS: ReadonlyArray<{ flag: keyof RegexFlags; label: string }> = [
  { flag: "g", label: "g (global)" },
  { flag: "i", label: "i (ignore case)" },
  { flag: "m", label: "m (multiline)" },
  { flag: "s", label: "s (dot matches newline)" },
];

export default function RegexTesterTool(): JSX.Element {
  const [pattern, setPattern] = useState("");
  const [text, setText] = useState("");
  const [flags, setFlags] = useState<RegexFlags>({ g: true, i: false, m: false, s: false });

  const outcome = useRegexRun(pattern, flags, text);
  const result = outcome.status === "done" ? outcome.result : null;
  const run = result?.ok ? result.value : null;

  return (
    <ToolPanel title="Regex Tester" description="Tries a JavaScript regular expression against some text.">
      <TextField
        label="Pattern"
        value={pattern}
        placeholder="pattern"
        onChange={(e: ChangeEvent<HTMLInputElement>) => setPattern(e.target.value)}
        error={result !== null && !result.ok}
        slotProps={{ htmlInput: { spellCheck: false, autoCapitalize: "off", autoCorrect: "off" } }}
        sx={{ "& input": { fontFamily: "monospace" } }}
      />
      <FormGroup row aria-label="Flags">
        {FLAG_LABELS.map(({ flag, label }) => (
          <FormControlLabel
            key={flag}
            label={label}
            control={
              <Checkbox
                checked={flags[flag]}
                onChange={(e) => setFlags((f) => ({ ...f, [flag]: e.target.checked }))}
              />
            }
          />
        ))}
      </FormGroup>
      <ToolTextField
        label="Test string"
        value={text}
        onChange={setText}
        placeholder="Paste text to test against"
        minRows={6}
        maxRows={16}
      />
      {outcome.status === "running" && (
        <Typography variant="body2" color="text.secondary" role="status">
          Testing...
        </Typography>
      )}
      {outcome.status === "timeout" && (
        <Alert severity="warning" role="alert">
          This pattern took longer than {REGEX_TIMEOUT_MS / 1000} seconds on this text and was stopped. It may backtrack
          without end (for example nested repeats such as (a+)+); simplify it or shorten the text.
        </Alert>
      )}
      {result && !result.ok && (
        <Alert severity="error" role="alert">
          {result.error}
        </Alert>
      )}
      {run && (
        <>
          <Typography variant="body2" role="status">
            {run.matches.length} match{run.matches.length === 1 ? "" : "es"} found
            {run.truncated ? ` (stopped at ${REGEX_MAX_MATCHES})` : ""}
          </Typography>
          <Box>
            <Typography variant="subtitle2" component="h3" gutterBottom>
              Highlighted
            </Typography>
            <Box
              tabIndex={0}
              aria-label="Test string with matches highlighted"
              sx={{
                p: 1.5,
                border: 1,
                borderColor: "divider",
                borderRadius: 1,
                fontFamily: "monospace",
                fontSize: 13,
                whiteSpace: "pre-wrap",
                wordBreak: "break-word",
                maxHeight: 320,
                overflow: "auto",
              }}
            >
              {run.segments.map((segment, i) =>
                segment.matched ? (
                  <Box
                    key={i}
                    component="mark"
                    sx={{
                      color: "inherit",
                      bgcolor: (theme) => alpha(theme.palette.warning.main, 0.4),
                      borderRadius: 0.5,
                    }}
                  >
                    {segment.text}
                  </Box>
                ) : (
                  <span key={i}>{segment.text}</span>
                ),
              )}
            </Box>
          </Box>
          <Box>
            <Typography variant="subtitle2" component="h3" gutterBottom>
              Matches
            </Typography>
            {run.matches.length === 0 ? (
              <Typography variant="body2" color="text.secondary">
                No matches
              </Typography>
            ) : (
              <Box
                component="ol"
                sx={{ m: 0, pl: 3, display: "flex", flexDirection: "column", gap: 0.5, maxHeight: 320, overflow: "auto" }}
              >
                {run.matches.map((match, i) => (
                  <li key={i}>
                    <Typography component="code" variant="body2" sx={{ fontFamily: "monospace", whiteSpace: "pre-wrap" }}>
                      {match.value === "" ? "(empty)" : match.value}
                    </Typography>
                    <Typography component="span" variant="caption" color="text.secondary">
                      {" "}
                      at index {match.index}
                    </Typography>
                    {match.groups.map((group, gi) =>
                      group === undefined ? null : (
                        <Typography key={gi} component="span" variant="caption" color="text.secondary">
                          {" "}
                          group {gi + 1}: <code>{group}</code>
                        </Typography>
                      ),
                    )}
                  </li>
                ))}
              </Box>
            )}
          </Box>
        </>
      )}
    </ToolPanel>
  );
}
