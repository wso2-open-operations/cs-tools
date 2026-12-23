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

import { MenuItem, TextField, ToggleButton, ToggleButtonGroup } from "@wso2/oxygen-ui";
import { useCallback, useState, type ChangeEvent, type JSX } from "react";
import IoTool from "@features/csm-tools/components/IoTool";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import { beautifyJson, minifyJson, type JsonIndent } from "@features/csm-tools/utils/json";

type Mode = "beautify" | "minify";

export default function JsonBeautifyTool(): JSX.Element {
  const [mode, setMode] = useState<Mode>("beautify");
  const [indent, setIndent] = useState<JsonIndent>(2);
  const transform = useCallback(
    (input: string) => (mode === "minify" ? minifyJson(input) : beautifyJson(input, indent)),
    [mode, indent],
  );

  return (
    <ToolPanel title="JSON Beautify" description="Formats JSON with indentation, or minifies it.">
      <IoTool
        inputLabel="Input (JSON)"
        outputLabel={mode === "minify" ? "Output (minified)" : "Output (formatted)"}
        inputPlaceholder="Paste JSON here"
        outputPlaceholder="Formatted JSON appears here"
        transform={transform}
        controls={
          <>
            <ToggleButtonGroup
              size="small"
              exclusive
              value={mode}
              aria-label="Output style"
              onChange={(_, next: Mode | null) => {
                if (next) setMode(next);
              }}
            >
              <ToggleButton value="beautify">Beautify</ToggleButton>
              <ToggleButton value="minify">Minify</ToggleButton>
            </ToggleButtonGroup>
            {mode === "beautify" && (
              <TextField
                select
                label="Indent"
                value={indent}
                onChange={(e: ChangeEvent<HTMLInputElement>) => setIndent(Number(e.target.value) as JsonIndent)}
                sx={{ minWidth: 130 }}
              >
                <MenuItem value={2}>2 spaces</MenuItem>
                <MenuItem value={4}>4 spaces</MenuItem>
              </TextField>
            )}
          </>
        }
      />
    </ToolPanel>
  );
}
