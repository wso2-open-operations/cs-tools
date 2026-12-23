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

import { Alert, Box, Button, Stack, TextField } from "@wso2/oxygen-ui";
import { useMemo, useState, type ChangeEvent, type JSX } from "react";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ValueRow from "@features/csm-tools/components/ValueRow";
import { convertTimestamp } from "@features/csm-tools/utils/timestamp";

export default function TimestampTool(): JSX.Element {
  const [input, setInput] = useState("");
  // The clock is state, taken when the input changes or Now is pressed: the
  // React Compiler would keep a `Date.now()` read during render forever.
  const [nowMs, setNowMs] = useState(() => Date.now());
  const result = useMemo(() => (input.trim() ? convertTimestamp(input, nowMs) : null), [input, nowMs]);

  const change = (value: string): void => {
    setNowMs(Date.now());
    setInput(value);
  };

  return (
    <ToolPanel
      title="Timestamp Converter"
      description="Unix seconds or milliseconds, or any date string the browser can read."
    >
      <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
        <TextField
          label="Unix seconds/ms or date string"
          value={input}
          placeholder="1700000000 or 2024-01-15T10:30:00Z"
          onChange={(e: ChangeEvent<HTMLInputElement>) => change(e.target.value)}
          error={result !== null && !result.ok}
          slotProps={{ htmlInput: { spellCheck: false, autoComplete: "off" }, inputLabel: { shrink: true } }}
          sx={{ width: 360, maxWidth: "100%" }}
        />
        <Button variant="outlined" onClick={() => change(Math.floor(Date.now() / 1000).toString())}>
          Now
        </Button>
        <Button size="small" color="error" variant="text" disabled={!input} onClick={() => change("")}>
          Clear
        </Button>
      </Box>
      {result && !result.ok && (
        <Alert severity="error" role="alert">
          {result.error}
        </Alert>
      )}
      {result?.ok && (
        <Stack spacing={1} aria-label="Converted values">
          {result.value.map((row) => (
            <ValueRow key={row.label} label={row.label} value={row.value} copyLabel={`Copy ${row.label}`} />
          ))}
        </Stack>
      )}
    </ToolPanel>
  );
}
