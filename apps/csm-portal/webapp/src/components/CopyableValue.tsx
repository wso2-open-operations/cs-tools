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

import { Box, IconButton, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Check, Copy } from "@wso2/oxygen-ui-icons-react";
import { useEffect, useState, type JSX } from "react";

interface CopyableValueProps {
  /** What the value is, for the button's accessible name ("Asgardeo ID"). */
  label: string;
  /** The value shown and copied; a dash-style "Not available" is shown when absent. */
  value?: string | null;
}

type CopyState = "idle" | "copied" | "failed";

const RESET_MS = 2000;

/**
 * A monospace value with a copy icon beside it, for an id someone has to paste
 * elsewhere. Shows "Not available" (and no icon) when there is no value. The
 * icon turns into a tick for a moment after copying, and says so when the
 * browser refuses the clipboard.
 */
export default function CopyableValue({ label, value }: CopyableValueProps): JSX.Element {
  const [state, setState] = useState<CopyState>("idle");

  useEffect(() => {
    if (state === "idle") return undefined;
    const timer = window.setTimeout(() => setState("idle"), RESET_MS);
    return () => window.clearTimeout(timer);
  }, [state]);

  if (!value) {
    return (
      <Typography variant="body2" color="text.secondary">
        Not available
      </Typography>
    );
  }

  const copy = async (): Promise<void> => {
    try {
      await navigator.clipboard.writeText(value);
      setState("copied");
    } catch {
      setState("failed");
    }
  };

  const tip = state === "copied" ? "Copied" : state === "failed" ? "Couldn't copy" : "Copy";

  return (
    <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, minWidth: 0 }}>
      <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
        {value}
      </Typography>
      <Tooltip title={tip}>
        <IconButton size="small" aria-label={`${tip} ${label}`} onClick={() => void copy()}>
          {state === "copied" ? <Check size={14} /> : <Copy size={14} />}
        </IconButton>
      </Tooltip>
    </Box>
  );
}
