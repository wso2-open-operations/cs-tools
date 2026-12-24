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

import { Box, ToggleButton, ToggleButtonGroup, Typography } from "@wso2/oxygen-ui";
import { useId, useMemo, useState, type JSX } from "react";
import { IoToolView } from "@features/csm-tools/components/IoTool";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import type { CodecMode } from "@features/csm-tools/utils/codecMode";
import type { ToolResult } from "@features/csm-tools/utils/result";

/** What one direction of a codec needs: the pure conversion and its box text. */
export interface CodecDirection {
  transform: (input: string) => ToolResult;
  inputLabel: string;
  outputLabel: string;
  inputPlaceholder: string;
  outputPlaceholder: string;
}

export interface EncodeDecodeToolProps {
  title: string;
  description: string;
  encode: CodecDirection;
  decode: CodecDirection;
  /** The direction shown first. Defaults to encode. */
  initialMode?: CodecMode;
}

/**
 * One tool for both directions of a codec. The Encode / Decode toggle swaps
 * the direction and carries the current output over as the new input, so
 * encoding and then decoding gives back the original. An empty or failed
 * output clears the input, but the input it replaced is kept for one step:
 * switching straight back restores it, and any edit drops it. The mode and the text are component state
 * only: never in the URL, storage or logs.
 */
export default function EncodeDecodeTool({
  title,
  description,
  encode,
  decode,
  initialMode = "encode",
}: EncodeDecodeToolProps): JSX.Element {
  const [mode, setMode] = useState<CodecMode>(initialMode);
  const [input, setInput] = useState("");
  // The input a switch could not carry over, for an immediate switch back.
  const [stash, setStash] = useState<string | null>(null);
  const direction = mode === "encode" ? encode : decode;
  const labelId = useId();

  const result = useMemo(() => (input.trim() ? direction.transform(input) : null), [input, direction]);
  const output = result?.ok ? result.value : "";
  const error = result && !result.ok ? result.error : "";

  const switchMode = (next: CodecMode): void => {
    if (next === mode) return;
    if (stash !== null) {
      setInput(stash);
      setStash(null);
    } else {
      setInput(output);
      setStash(output === "" && input !== "" ? input : null);
    }
    setMode(next);
  };

  const editInput = (value: string): void => {
    setStash(null);
    setInput(value);
  };

  return (
    <ToolPanel title={title} description={description}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
        <Typography variant="body2" id={labelId}>
          Direction
        </Typography>
        <ToggleButtonGroup
          size="small"
          exclusive
          value={mode}
          aria-labelledby={labelId}
          onChange={(_, next: CodecMode | null) => {
            if (next) switchMode(next);
          }}
        >
          <ToggleButton value="encode">Encode</ToggleButton>
          <ToggleButton value="decode">Decode</ToggleButton>
        </ToggleButtonGroup>
      </Box>
      <IoToolView
        inputLabel={direction.inputLabel}
        outputLabel={direction.outputLabel}
        inputPlaceholder={direction.inputPlaceholder}
        outputPlaceholder={direction.outputPlaceholder}
        input={input}
        onInputChange={editInput}
        output={output}
        error={error}
      />
    </ToolPanel>
  );
}
