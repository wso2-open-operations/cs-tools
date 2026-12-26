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
import { useEffect, useRef, useState, type JSX } from "react";
import { Link as RouterLink, useLocation, useNavigate } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { useNavTransition } from "@hooks/useNavTransition";
import { useSearchCloudOrganizations } from "@features/csm-wso2-cloud/api/useSearchCloudOrganizations";
import CloudSearchBar from "@features/csm-wso2-cloud/components/CloudSearchBar";
import { WSO2_CLOUD_BASE } from "@features/csm-wso2-cloud/config/wso2CloudNavItems";
import { ORG_SEARCH_HINT, parseOrgSearch } from "@features/csm-wso2-cloud/utils/orgSearch";
import { searchFromState, searchState } from "@features/csm-wso2-cloud/utils/searchState";

const COLUMNS = ["Handle", "Name", "Organization ID", "Region"];

/**
 * Find an organisation by its exact handle or its id, through WSO2 Cloud's Directory
 * API. That API has no partial, name or email search, so a search finds at most one
 * organisation; a submitted search that finds it opens it directly. The query lives in
 * the history entry's state, not the URL (a handle is personal data; see `searchState`),
 * and an organisation opened from here carries it back, so Back returns to the same result.
 */
export default function CloudOrganizationsPage(): JSX.Element {
  const navigate = useNavTransition();
  const navigateNow = useNavigate();
  const location = useLocation();
  const query = searchFromState(location.state);
  const parsed = parseOrgSearch(query);
  const { data, isLoading, isFetching, isError, error, refetch } = useSearchCloudOrganizations(query);
  const organizations = data ?? [];

  // The search a submission asked to open on an exact match. Only a submitted
  // search sets it, so reaching this page through Back with an exact query in
  // the URL lists it instead of bouncing straight back into the organisation.
  // It is state, not a ref, so submitting the same query again runs the effect
  // below; `n` makes every submission a new value. `handled` remembers the last
  // submission acted on, so a later refetch (on window focus, say) never opens
  // anything on its own.
  const [exactFor, setExactFor] = useState<{ query: string; n: number } | null>(null);
  const handled = useRef(0);
  // Counts every submission and is never reset, so an empty search in
  // between cannot make a later submission reuse a number already handled.
  const submissions = useRef(0);
  const returnState = { from: location.pathname, fromState: searchState(query) };

  useEffect(() => {
    if (!exactFor || handled.current === exactFor.n || exactFor.query !== query || isFetching || !data) return;
    handled.current = exactFor.n;
    // Every match is exact (the API has no partial search), so a found organisation opens.
    if (data.length === 1) {
      navigate(`${WSO2_CLOUD_BASE}/organizations/${data[0].id}`, {
        state: { from: location.pathname, fromState: searchState(query) },
      });
    }
  }, [exactFor, data, isFetching, query, navigate, location.pathname]);

  const handleSearch = (q: string) => {
    submissions.current += 1;
    setExactFor(q.length > 0 ? { query: q, n: submissions.current } : null);
    // The same query again leaves the URL and the query key as they are, so a failed
    // lookup would never run again: ask for it. A found one is not looked up again.
    if (q === query && isError) void refetch();
    // A new history entry, so browser Back returns to the previous search.
    navigateNow(location.pathname, { state: searchState(q) });
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
      <Box>
        <Typography variant="h5">Organizations</Typography>
        <Typography variant="body2" color="text.secondary">
          Find a WSO2 Cloud organisation to view, upgrade or delete it.
        </Typography>
      </Box>

      <Box sx={{ display: "flex", flexDirection: "column", gap: 0.75 }}>
        <CloudSearchBar
          key={query}
          initialValue={query}
          label="Find an organization"
          placeholder="Exact handle or organization ID"
          onSearch={handleSearch}
        />
        <Typography variant="caption" color="text.secondary">
          {ORG_SEARCH_HINT}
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
                      {parsed.kind === "invalid" ? parsed.reason : "Enter an organization's exact handle or ID to find it."}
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
                      message={error?.message || "Failed to find the organization."}
                      error={error}
                      onRetry={() => void refetch()}
                    />
                  </TableCell>
                </TableRow>
              ) : organizations.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={COLUMNS.length} align="center" sx={{ py: 4 }}>
                    <Typography variant="body2" color="text.secondary">
                      No WSO2 Cloud organization has the {parsed.kind === "id" ? "ID" : "handle"} "{query.trim()}".
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                organizations.map((o) => (
                  <TableRow
                    key={o.id}
                    hover
                    onClick={() => navigate(`${WSO2_CLOUD_BASE}/organizations/${o.id}`, { state: returnState })}
                    sx={{ cursor: "pointer" }}
                  >
                    <TableCell sx={{ maxWidth: 240 }}>
                      {/* A real link, so the organisation can also be opened from the keyboard. */}
                      <Link
                        component={RouterLink}
                        to={`${WSO2_CLOUD_BASE}/organizations/${o.id}`}
                        state={returnState}
                        onClick={(e) => e.stopPropagation()}
                        variant="body2"
                        noWrap
                        title={o.handle}
                        sx={{ display: "block" }}
                      >
                        {o.handle}
                      </Link>
                    </TableCell>
                    <TableCell sx={{ maxWidth: 280 }}>
                      <Typography variant="body2" noWrap title={o.name}>
                        {o.name}
                      </Typography>
                    </TableCell>
                    <TableCell sx={{ maxWidth: 320 }}>
                      <Typography variant="body2" noWrap title={o.id} sx={{ fontFamily: "monospace" }}>
                        {o.id}
                      </Typography>
                    </TableCell>
                    <TableCell>{o.region.toUpperCase()}</TableCell>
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
