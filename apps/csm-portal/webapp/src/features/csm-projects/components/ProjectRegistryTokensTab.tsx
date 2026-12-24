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

import {
  Box,
  Paper,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useEffect, useMemo, useState, type JSX } from "react";
import QueryErrorState from "@components/QueryErrorState";
import { useGetProjectRegistryTokens } from "@features/csm-projects/api/useGetProjectRegistryTokens";
import {
  RegistryTokenRow,
  RegistryTokenSkeletonRows,
} from "@features/csm-projects/components/RegistryTokenRows";
import {
  REGISTRY_TOKEN_COLUMNS,
  filterRegistryTokens,
  sortRegistryTokensNewestFirst,
} from "@features/csm-projects/utils/registryTokens";

/** Current time in ms, refreshed every `intervalMs`; the timer is cleared on unmount. */
function useNowMs(intervalMs: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(t);
  }, [intervalMs]);
  return now;
}

const COLUMN_COUNT = REGISTRY_TOKEN_COLUMNS.length;

function MessageRow({ children }: { children: JSX.Element }): JSX.Element {
  return (
    <TableRow>
      <TableCell colSpan={COLUMN_COUNT} align="center" sx={{ py: 4 }}>
        {children}
      </TableCell>
    </TableRow>
  );
}

/**
 * Read-only list of a project's container registry tokens
 * (`GET /projects/{id}/registry-tokens`), newest first, so a CS engineer can
 * see who created each token and when without holding the project admin role.
 * No action of any kind is offered and no secret is ever shown. There is no
 * client-side role gate: the backend decides, and its message (403, 502, 503
 * and so on) is shown as an error state, never as an empty list.
 */
export default function ProjectRegistryTokensTab({
  projectId,
}: {
  projectId: string;
}): JSX.Element {
  const { data, isLoading, isError, isFetching, error, refetch } = useGetProjectRegistryTokens(projectId);
  const [query, setQuery] = useState("");

  const sorted = useMemo(() => sortRegistryTokensNewestFirst(data?.tokens ?? []), [data]);
  const shown = useMemo(() => filterRegistryTokens(sorted, query), [sorted, query]);

  const hasLoaded = !isLoading && !isError;
  const total = sorted.length;
  const errorMessage =
    error instanceof Error && error.message.trim()
      ? error.message
      : "Failed to load registry tokens.";
  // A minute tick so a token that expires while the tab stays open flips to
  // Expired without another registry request.
  const nowMs = useNowMs(60_000);

  let body: JSX.Element;
  if (isLoading) {
    body = <RegistryTokenSkeletonRows />;
  } else if (isError) {
    body = (
      <MessageRow>
        <QueryErrorState
          message={errorMessage}
          error={error}
          onRetry={() => void refetch()}
        />
      </MessageRow>
    );
  } else if (total === 0) {
    body = (
      <MessageRow>
        <Typography variant="body2" color="text.secondary">
          No registry tokens for this project.
        </Typography>
      </MessageRow>
    );
  } else if (shown.length === 0) {
    body = (
      <MessageRow>
        <Typography variant="body2" color="text.secondary">
          No registry tokens match the filter.
        </Typography>
      </MessageRow>
    );
  } else {
    body = (
      <>
        {shown.map((t, i) => (
          <RegistryTokenRow key={t.id ?? `${t.name}-${i}`} token={t} nowMs={nowMs} />
        ))}
      </>
    );
  }

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 2, flexWrap: "wrap" }}>
        <TextField
          id="registry-tokens-filter"
          size="small"
          label="Filter tokens"
          placeholder="Name, created for or created by"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          sx={{ minWidth: 280 }}
        />
        <Typography variant="body2" color="text.secondary" role="status" aria-live="polite">
          {hasLoaded
            ? `Showing ${shown.length} of ${total} tokens`
            : isError
              ? isFetching
                ? "Retrying registry tokens."
                : errorMessage
              : ""}
        </Typography>
      </Box>
      <Paper variant="outlined">
        <TableContainer>
          <Table size="small" aria-label="Registry tokens">
            <TableHead>
              <TableRow>
                {REGISTRY_TOKEN_COLUMNS.map((c) => (
                  <TableCell key={c}>{c}</TableCell>
                ))}
              </TableRow>
            </TableHead>
            <TableBody>{body}</TableBody>
          </Table>
        </TableContainer>
      </Paper>
    </Box>
  );
}
