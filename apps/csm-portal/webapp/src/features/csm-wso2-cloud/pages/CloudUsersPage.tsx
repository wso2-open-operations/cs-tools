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
  Link,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { Link as RouterLink, useLocation, useNavigate } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { useNavTransition } from "@hooks/useNavTransition";
import { useSearchCloudUsers } from "@features/csm-wso2-cloud/api/useSearchCloudUsers";
import CloudSearchBar from "@features/csm-wso2-cloud/components/CloudSearchBar";
import { WSO2_CLOUD_BASE } from "@features/csm-wso2-cloud/config/wso2CloudNavItems";
import { searchFromState, searchState } from "@features/csm-wso2-cloud/utils/searchState";
import { USER_SEARCH_HINT, parseUserSearch } from "@features/csm-wso2-cloud/utils/userSearch";

const COLUMNS = ["Email", "Organization ID", "Region", "User ID"];

/**
 * Find a WSO2 Cloud user by their id, through WSO2 Cloud's Directory API, to lock,
 * disable or delete them. That API has no email, name or partial search, so a search
 * finds at most one user. The query lives in the history entry's state, not the URL (see `searchState`), and a
 * user opened from here carries it back, so Back returns to the same result.
 */
export default function CloudUsersPage(): JSX.Element {
  const navigate = useNavTransition();
  const navigateNow = useNavigate();
  const location = useLocation();
  const query = searchFromState(location.state);
  const parsed = parseUserSearch(query);
  const { data, isLoading, isError, error, refetch } = useSearchCloudUsers(query);
  const users = data ?? [];
  const returnState = { from: location.pathname, fromState: searchState(query) };

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
      <Box>
        <Typography variant="h5">Users</Typography>
        <Typography variant="body2" color="text.secondary">
          Find a WSO2 Cloud user to lock, disable or delete their account.
        </Typography>
      </Box>

      <Box sx={{ display: "flex", flexDirection: "column", gap: 0.75 }}>
        <CloudSearchBar
          key={query}
          initialValue={query}
          label="Find a user"
          placeholder="User ID"
          onSearch={(q) => {
            // The same ID again would not look it up again after a failure; ask for it.
            if (q === query && isError) void refetch();
            navigateNow(location.pathname, { state: searchState(q) });
          }}
        />
        <Typography variant="caption" color="text.secondary">
          {USER_SEARCH_HINT}
        </Typography>
      </Box>

      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer>
          <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
            <TableHead>
              <TableRow sx={{ bgcolor: "action.hover" }}>
                {COLUMNS.map((c) => (
                  <TableCell key={c}>{c}</TableCell>
                ))}
              </TableRow>
            </TableHead>
            <TableBody>
              {parsed.kind === "empty" || parsed.kind === "invalid" ? (
                <TableRow>
                  <TableCell colSpan={COLUMNS.length} align="center" sx={{ py: 4 }}>
                    <Typography variant="body2" color="text.secondary">
                      {parsed.kind === "invalid" ? parsed.reason : "Enter a user's ID to find them."}
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : isLoading ? (
                <TableRow>
                  {COLUMNS.map((c) => (
                    <TableCell key={c}>
                      <Skeleton variant="rounded" width="70%" height={18} />
                    </TableCell>
                  ))}
                </TableRow>
              ) : isError ? (
                <TableRow>
                  <TableCell colSpan={COLUMNS.length} align="center">
                    <QueryErrorState
                      message={error?.message || "Failed to find the user."}
                      error={error}
                      onRetry={() => void refetch()}
                    />
                  </TableCell>
                </TableRow>
              ) : users.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={COLUMNS.length} align="center" sx={{ py: 4 }}>
                    <Typography variant="body2" color="text.secondary">
                      No WSO2 Cloud user has the ID "{query.trim()}".
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                users.map((u) => (
                  <TableRow
                    key={u.id}
                    hover
                    onClick={() =>
                      navigate(`${WSO2_CLOUD_BASE}/users/${u.id}`, { state: returnState })
                    }
                    sx={{ cursor: "pointer" }}
                  >
                    <TableCell sx={{ maxWidth: 320 }}>
                      {/* A real link, so the user can also be opened from the keyboard. */}
                      <Link
                        component={RouterLink}
                        to={`${WSO2_CLOUD_BASE}/users/${u.id}`}
                        state={returnState}
                        onClick={(e) => e.stopPropagation()}
                        variant="body2"
                        noWrap
                        title={u.email}
                        sx={{ display: "block" }}
                      >
                        {u.email || "No email on file"}
                      </Link>
                    </TableCell>
                    <TableCell sx={{ maxWidth: 320 }}>
                      <Typography variant="body2" noWrap title={u.organizationId} sx={{ fontFamily: "monospace" }}>
                        {u.organizationId ?? "—"}
                      </Typography>
                    </TableCell>
                    <TableCell>{u.region ? u.region.toUpperCase() : "—"}</TableCell>
                    <TableCell sx={{ maxWidth: 320 }}>
                      <Typography variant="body2" noWrap title={u.id} sx={{ fontFamily: "monospace" }}>
                        {u.id}
                      </Typography>
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </TableContainer>
      </Box>
    </Box>
  );
}
