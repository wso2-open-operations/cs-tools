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

import { Box, Chip, Skeleton, TableCell, TableRow, Typography } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import type {
  RegistryToken,
  RegistryTokenStatus,
} from "@features/csm-projects/types/registryTokens";
import {
  REGISTRY_TOKEN_COLUMNS,
  deriveRegistryTokenStatus,
  registryTokenExpiryIso,
  registryTokenLabel,
} from "@features/csm-projects/utils/registryTokens";

const STATUS_COLOR: Record<RegistryTokenStatus, "success" | "warning" | "default"> = {
  Active: "success",
  Expired: "warning",
  Disabled: "default",
};

const DATE_OPTIONS: Intl.DateTimeFormatOptions = {
  year: "numeric",
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
  timeZoneName: "short",
};

/** A readable date-time in the user's timezone; the raw text when unparseable. */
function formatWhen(raw: string | null | undefined): string {
  if (!raw) return "—";
  return formatBackendTimestampForDisplay(raw, DATE_OPTIONS) ?? raw;
}

function textOrDash(value: string | undefined): string {
  return value?.trim() ? value : "—";
}

export function RegistryTokenSkeletonRows(): JSX.Element {
  return (
    <>
      {Array.from({ length: 3 }).map((_, i) => (
        <TableRow key={i}>
          {REGISTRY_TOKEN_COLUMNS.map((c) => (
            <TableCell key={c}>
              <Skeleton variant="rounded" width="70%" height={18} />
            </TableCell>
          ))}
        </TableRow>
      ))}
    </>
  );
}

export function RegistryTokenRow({
  token,
  nowMs,
}: {
  token: RegistryToken;
  nowMs?: number;
}): JSX.Element {
  const status = deriveRegistryTokenStatus(token, nowMs);
  const expiryIso = registryTokenExpiryIso(token.expiresAt);
  return (
    <TableRow hover>
      <TableCell sx={{ wordBreak: "break-word" }}>{registryTokenLabel(token)}</TableCell>
      <TableCell>{textOrDash(token.tokenType)}</TableCell>
      <TableCell sx={{ wordBreak: "break-all" }}>{textOrDash(token.createdFor)}</TableCell>
      <TableCell sx={{ wordBreak: "break-all" }}>{textOrDash(token.createdBy)}</TableCell>
      <TableCell>{formatWhen(token.creationTime)}</TableCell>
      <TableCell>{expiryIso ? formatWhen(expiryIso) : "No expiry"}</TableCell>
      <TableCell>
        <Chip size="small" variant="outlined" label={status} color={STATUS_COLOR[status]} />
      </TableCell>
      <TableCell>
        {token.permissions?.length ? (
          <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
            {token.permissions.map((p) => (
              <Chip key={p.namespace} size="small" variant="outlined" label={p.namespace} />
            ))}
          </Box>
        ) : (
          <Typography variant="body2" color="text.secondary">
            None
          </Typography>
        )}
      </TableCell>
    </TableRow>
  );
}
