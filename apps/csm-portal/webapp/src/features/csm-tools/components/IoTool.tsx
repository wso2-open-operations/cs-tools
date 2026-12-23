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

import { Alert, Box, Button } from "@wso2/oxygen-ui";
import { useMemo, useState, type JSX, type ReactNode } from "react";
import CopyButton from "@features/csm-tools/components/CopyButton";
import ToolTextField from "@features/csm-tools/components/ToolTextField";
import type { ToolResult } from "@features/csm-tools/utils/result";

interface IoLabels {
  inputLabel: string;
  outputLabel: string;
  inputPlaceholder: string;
  outputPlaceholder: string;
}

interface IoToolViewProps extends IoLabels {
  input: string;
  onInputChange: (value: string) => void;
  output: string;
  error: string;
  /** Options that change the conversion (indent, mode). */
  controls?: ReactNode;
}

/** The two boxes, the error line and the Copy / Clear row. State lives with the caller. */
export function IoToolView({
  inputLabel,
  outputLabel,
  inputPlaceholder,
  outputPlaceholder,
  input,
  onInputChange,
  output,
  error,
  controls,
}: IoToolViewProps): JSX.Element {
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Box sx={{ display: "grid", gap: 2, gridTemplateColumns: { xs: "1fr", md: "1fr 1fr" } }}>
        <ToolTextField
          label={inputLabel}
          value={input}
          onChange={onInputChange}
          placeholder={inputPlaceholder}
          error={Boolean(error)}
        />
        <ToolTextField label={outputLabel} value={output} placeholder={outputPlaceholder} readOnly />
      </Box>
      {error && (
        <Alert severity="error" role="alert">
          {error}
        </Alert>
      )}
      <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
        {controls}
        <CopyButton label="Copy output" text={output} />
        <Box sx={{ flexGrow: 1 }} />
        <Button size="small" color="error" variant="text" disabled={!input} onClick={() => onInputChange("")}>
          Clear
        </Button>
      </Box>
    </Box>
  );
}

interface IoToolProps extends IoLabels {
  /** Pure conversion of the input; run on every change, never sent anywhere. */
  transform: (input: string) => ToolResult;
  controls?: ReactNode;
}

/**
 * Input on the left, output on the right, converted as you type. A blank
 * input shows nothing rather than an error; a failed conversion shows its
 * message under the boxes and leaves the output empty.
 */
export default function IoTool({ transform, controls, ...labels }: IoToolProps): JSX.Element {
  const [input, setInput] = useState("");
  const result = useMemo(() => (input.trim() ? transform(input) : null), [input, transform]);
  return (
    <IoToolView
      {...labels}
      input={input}
      onInputChange={setInput}
      output={result?.ok ? result.value : ""}
      error={result && !result.ok ? result.error : ""}
      controls={controls}
    />
  );
}
