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

import { Alert, Box, Button, Paper, Typography } from "@wso2/oxygen-ui";
import { useEffect, useMemo, useState, type JSX } from "react";
import CopyButton from "@features/csm-tools/components/CopyButton";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ToolTextField from "@features/csm-tools/components/ToolTextField";
import { decodeJwt, type JwtExpiry } from "@features/csm-tools/utils/jwt";

const MAX_TIMER_MS = 2 ** 31 - 1;

function formatDate(at: Date): string {
  return `${at.toLocaleString()} (${at.toISOString()})`;
}

function ExpiryNotice({ expiry }: { expiry: JwtExpiry }): JSX.Element {
  switch (expiry.kind) {
    case "expired":
      return <Alert severity="error">Expired: the exp claim is {formatDate(expiry.at)}.</Alert>;
    case "active":
      return <Alert severity="info">Not expired: the exp claim is {formatDate(expiry.at)}.</Alert>;
    case "invalid":
      return <Alert severity="warning">The exp claim is not a valid number of seconds.</Alert>;
    default:
      return <Alert severity="info">No expiry (exp) claim found in the payload.</Alert>;
  }
}

function Part({
  title,
  copyLabel,
  text,
  wrap,
}: {
  title: string;
  copyLabel: string;
  text: string;
  wrap?: boolean;
}): JSX.Element {
  return (
    <Paper variant="outlined" sx={{ display: "flex", flexDirection: "column", minWidth: 0 }}>
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          px: 1.5,
          py: 0.75,
          bgcolor: "action.hover",
          borderBottom: 1,
          borderColor: "divider",
        }}
      >
        <Typography variant="subtitle2" component="h3">
          {title}
        </Typography>
        <CopyButton label={copyLabel} text={text} variant="text" />
      </Box>
      <Box
        component="pre"
        tabIndex={0}
        aria-label={title}
        sx={{
          m: 0,
          p: 1.5,
          fontFamily: "monospace",
          fontSize: 13,
          overflow: "auto",
          whiteSpace: wrap ? "pre-wrap" : "pre",
          wordBreak: wrap ? "break-all" : "normal",
        }}
      >
        {text}
      </Box>
    </Paper>
  );
}

export default function JwtDecodeTool(): JSX.Element {
  const [token, setToken] = useState("");
  // The clock is state, read when the text changes: the React Compiler would
  // keep a `new Date()` taken during render forever.
  const [now, setNow] = useState(() => new Date());
  const result = useMemo(() => (token.trim() ? decodeJwt(token, now) : null), [token, now]);

  const decodedExpiry = result?.ok ? result.value.expiry : null;
  const activeUntil = decodedExpiry?.kind === "active" ? decodedExpiry.at.getTime() : null;
  // One timer, set for the moment the token expires, so the notice turns to
  // "Expired" by itself. A delay past the timer limit is taken in steps.
  useEffect(() => {
    if (activeUntil === null) return undefined;
    const delay = Math.min(Math.max(0, activeUntil - Date.now()) + 1, MAX_TIMER_MS);
    const timer = window.setTimeout(() => setNow(new Date()), delay);
    return () => window.clearTimeout(timer);
  }, [activeUntil, now]);

  const onChange = (value: string): void => {
    setNow(new Date());
    setToken(value);
  };

  const decoded = result?.ok ? result.value : null;
  const header = decoded ? decoded.headerText : "";
  const payload = decoded ? decoded.payloadText : "";

  return (
    <ToolPanel
      title="JWT Decode"
      description="Shows a token's header and payload and whether its exp claim has passed. The signature is not verified, so a decoded token is not shown to be genuine."
      localOnly
    >
      <ToolTextField
        label="JWT token"
        value={token}
        onChange={onChange}
        placeholder="Paste your JWT here"
        error={result !== null && !result.ok}
        minRows={4}
        maxRows={10}
      />
      {result && !result.ok && (
        <Alert severity="error" role="alert">
          {result.error}
        </Alert>
      )}
      {decoded && (
        <>
          <ExpiryNotice expiry={decoded.expiry} />
          <Box sx={{ display: "grid", gap: 2, gridTemplateColumns: { xs: "1fr", md: "1fr 1fr" } }}>
            <Part title="Header" copyLabel="Copy header" text={header} />
            <Part title="Payload" copyLabel="Copy payload" text={payload} />
          </Box>
          <Part title="Signature (not verified)" copyLabel="Copy signature" text={decoded.signature} wrap />
        </>
      )}
      <Box>
        <Button size="small" color="error" variant="text" disabled={!token} onClick={() => setToken("")}>
          Clear
        </Button>
      </Box>
    </ToolPanel>
  );
}
