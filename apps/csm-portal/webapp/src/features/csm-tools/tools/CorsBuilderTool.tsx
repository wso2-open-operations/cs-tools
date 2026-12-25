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

import { Alert, Box, Checkbox, FormControlLabel, FormGroup, FormLabel, TextField } from "@wso2/oxygen-ui";
import { useState, type ChangeEvent, type JSX } from "react";
import CopyButton from "@features/csm-tools/components/CopyButton";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ToolTextField from "@features/csm-tools/components/ToolTextField";
import { buildCorsHeaders, CORS_METHODS, isValidMaxAge, type CorsMethod, type CorsOptions } from "@features/csm-tools/utils/cors";

const INITIAL: CorsOptions = {
  origin: "*",
  methods: ["GET", "POST", "OPTIONS"],
  allowHeaders: "Content-Type, Authorization",
  exposeHeaders: "",
  maxAge: "86400",
  credentials: false,
};

export default function CorsBuilderTool(): JSX.Element {
  const [options, setOptions] = useState<CorsOptions>(INITIAL);
  const set = <K extends keyof CorsOptions>(key: K, value: CorsOptions[K]): void =>
    setOptions((o) => ({ ...o, [key]: value }));
  const text =
    (key: "origin" | "allowHeaders" | "exposeHeaders" | "maxAge") =>
    (e: ChangeEvent<HTMLInputElement>): void =>
      set(key, e.target.value);

  const toggleMethod = (method: CorsMethod, on: boolean): void =>
    set("methods", on ? [...options.methods, method] : options.methods.filter((m) => m !== method));

  const headers = buildCorsHeaders(options);
  const wildcardWithCredentials = options.credentials && (options.origin.trim() || "*") === "*";

  return (
    <ToolPanel title="CORS Builder" description="Builds the CORS response headers for the options chosen.">
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2, maxWidth: 560 }}>
        <TextField
          label="Access-Control-Allow-Origin"
          value={options.origin}
          placeholder="* or https://app.example.com"
          onChange={text("origin")}
        />
        <Box component="fieldset" sx={{ border: 0, m: 0, p: 0 }}>
          <FormLabel component="legend">Access-Control-Allow-Methods</FormLabel>
          <FormGroup row>
            {CORS_METHODS.map((method) => (
              <FormControlLabel
                key={method}
                label={method}
                control={
                  <Checkbox
                    checked={options.methods.includes(method)}
                    onChange={(e) => toggleMethod(method, e.target.checked)}
                  />
                }
              />
            ))}
          </FormGroup>
        </Box>
        <TextField
          label="Access-Control-Allow-Headers"
          value={options.allowHeaders}
          placeholder="Content-Type, Authorization"
          onChange={text("allowHeaders")}
        />
        <TextField
          label="Access-Control-Expose-Headers (optional)"
          value={options.exposeHeaders}
          placeholder="X-Custom-Header"
          onChange={text("exposeHeaders")}
        />
        <TextField
          label="Access-Control-Max-Age (seconds)"
          type="text"
          // Text, so the raw typed string (such as "1e") reaches the validator; a number input hides it.
          slotProps={{ htmlInput: { inputMode: "numeric" } }}
          error={!isValidMaxAge(options.maxAge)}
          helperText={isValidMaxAge(options.maxAge) ? undefined : "Use a whole number of seconds, such as 86400. The header is left out until it is."}
          value={options.maxAge}
          onChange={text("maxAge")}
          sx={{ width: 220 }}
        />
        <FormControlLabel
          label="Access-Control-Allow-Credentials: true"
          control={
            <Checkbox checked={options.credentials} onChange={(e) => set("credentials", e.target.checked)} />
          }
        />
        {wildcardWithCredentials && (
          <Alert severity="warning">
            Browsers refuse a wildcard origin on a credentialed request. Name the origin instead of *.
          </Alert>
        )}
      </Box>
      <ToolTextField label="Response headers" value={headers} readOnly minRows={4} maxRows={10} />
      <Box>
        <CopyButton label="Copy headers" text={headers} />
      </Box>
    </ToolPanel>
  );
}
