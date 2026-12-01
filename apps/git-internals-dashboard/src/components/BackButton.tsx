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

import { Button } from "@mui/material";
import { Link, useNavigate, useSearchParams } from "react-router";

// Reached from inside the app (the browser history entry is not the first of
// the session: router's `idx` is above 0): go back in history, so the dashboard
// returns exactly as it was, filters included. The /issues page changes its URL
// with `replace`, so a deep-linked page keeps index 0 however it is filtered.
//
// Otherwise (a pasted or bookmarked link) link to the dashboard, carrying only
// the global dashboard filters; list-scoped params (the other /issues filter
// keys, bucket, q) are dropped so they can't leak into later drills. The
// dashboard's own filters are single-valued, so a key only carries over when
// /issues has it narrowed to exactly one value, and that value isn't the "no
// priority" sentinel (the dashboard's priority filter has no equivalent for
// "no priority").
export function BackButton() {
  const navigate = useNavigate();
  const [params] = useSearchParams();

  const next = new URLSearchParams();
  for (const key of ["products", "priorities"] as const) {
    const values = params.getAll(key);
    if (values.length === 1) next.set(key, values[0]);
  }
  const search = next.toString();
  const fromInsideApp = ((window.history.state as { idx?: number } | null)?.idx ?? 0) > 0;

  return (
    <Button
      {...(fromInsideApp ? { onClick: () => void navigate(-1) } : { component: Link, to: search ? `/?${search}` : "/" })}
      sx={{
        display: "inline-flex",
        alignItems: "center",
        gap: 0.75,
        borderRadius: "9px",
        border: "1px solid var(--sla-border)",
        bgcolor: "var(--sla-card)",
        px: 1.5,
        py: 1,
        fontSize: 13,
        fontWeight: 500,
        color: "var(--sla-fg2)",
        textTransform: "none",
        "&:hover": { borderColor: "var(--sla-fg3)", color: "var(--sla-fg)", bgcolor: "var(--sla-card)" },
      }}
    >
      ← Back to Dashboard
    </Button>
  );
}
