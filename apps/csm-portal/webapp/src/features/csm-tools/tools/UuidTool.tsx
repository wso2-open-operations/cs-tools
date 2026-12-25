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
import { useState, type ChangeEvent, type JSX } from "react";
import CopyButton from "@features/csm-tools/components/CopyButton";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ValueRow from "@features/csm-tools/components/ValueRow";
import { clampUuidCount, generateUuids, UUID_MAX_COUNT } from "@features/csm-tools/utils/uuid";

export default function UuidTool(): JSX.Element {
  const [count, setCount] = useState("1");
  const [uuids, setUuids] = useState<string[]>([]);
  const [error, setError] = useState("");

  const generate = (): void => {
    const result = generateUuids(clampUuidCount(count));
    if (result.ok) {
      setUuids(result.value);
      setError("");
    } else {
      setUuids([]);
      setError(result.error);
    }
  };

  return (
    <ToolPanel title="UUID Generator" description="Random (version 4) UUIDs from the browser's secure random source.">
      <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
        <TextField
          label="Count"
          type="number"
          value={count}
          onChange={(e: ChangeEvent<HTMLInputElement>) => setCount(e.target.value)}
          slotProps={{ htmlInput: { min: 1, max: UUID_MAX_COUNT } }}
          helperText={`1 to ${UUID_MAX_COUNT}`}
          sx={{ width: 120 }}
        />
        <Button variant="contained" onClick={generate}>
          Generate
        </Button>
        {uuids.length > 1 && <CopyButton label="Copy all" text={uuids.join("\n")} />}
        <Box sx={{ flexGrow: 1 }} />
        <Button
          size="small"
          color="error"
          variant="text"
          disabled={uuids.length === 0 && !error}
          onClick={() => {
            setUuids([]);
            setError("");
          }}
        >
          Clear
        </Button>
      </Box>
      {error && <Alert severity="error">{error}</Alert>}
      {uuids.length > 0 && (
        <Stack spacing={1} aria-label="Generated UUIDs">
          {uuids.map((uuid, i) => (
            <ValueRow key={`${i}-${uuid}`} value={uuid} copyLabel={`Copy UUID ${i + 1}`} />
          ))}
        </Stack>
      )}
    </ToolPanel>
  );
}
