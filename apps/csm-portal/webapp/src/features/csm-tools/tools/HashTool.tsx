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

import { Alert, Box, Button, Stack } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ToolTextField from "@features/csm-tools/components/ToolTextField";
import ValueRow from "@features/csm-tools/components/ValueRow";
import { useAsyncTransform } from "@features/csm-tools/hooks/useAsyncTransform";
import { hashAll, type HashRow } from "@features/csm-tools/utils/hash";
import { ok, type ToolResult } from "@features/csm-tools/utils/result";

// Only an empty box is blank here: spaces and line breaks are text with a hash of their own.
async function hashResult(input: string): Promise<ToolResult<HashRow[]>> {
  return ok(await hashAll(input));
}

export default function HashTool(): JSX.Element {
  const { input, result, setInput } = useAsyncTransform(hashResult, (value) => value === "");
  const rows = result?.ok ? result.value : [];
  return (
    <ToolPanel
      title="Hash"
      description="MD5, SHA-1, SHA-256 and SHA-512 of the text (UTF-8). MD5 and SHA-1 are for checking a value, not for protecting one."
    >
      <ToolTextField
        label="Input"
        value={input}
        onChange={setInput}
        placeholder="Enter text to hash"
        minRows={5}
        maxRows={12}
      />
      {result && !result.ok && <Alert severity="error">{result.error}</Alert>}
      {rows.length > 0 && (
        <Stack spacing={1} aria-label="Hashes">
          {rows.map((row) => (
            <ValueRow
              key={row.algorithm}
              label={row.algorithm}
              value={row.hash}
              copyLabel={`Copy ${row.algorithm}`}
            />
          ))}
        </Stack>
      )}
      <Box>
        <Button size="small" color="error" variant="text" disabled={!input} onClick={() => setInput("")}>
          Clear
        </Button>
      </Box>
    </ToolPanel>
  );
}
