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
  Chip,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { Link as RouterLink, useLocation, useSearchParams } from "react-router";

import { useDashboardDrilldown } from "@features/plg/api/hooks";
import type { DrilldownRegistration } from "@features/plg/api/types";
import { CompanyName, MaskedEmail, RevealButton } from "@features/plg/components/CompanyIdentity";
import { EmptyState, ErrorBlock, LoadingBlock } from "@features/plg/components/common";
import { parsePage, withPage, type DrilldownQuery } from "@features/plg/utils/drilldownRoute";
import { formatDate, humanizeEnum } from "@features/plg/utils/format";

const PAGE_SIZE = 25;

/** A cell that has nothing to say reads as a dash, not as an empty box. */
function orDash(value: string | null | undefined): string {
  return value && value.trim() ? value : "—";
}

/**
 * The registrations behind one chart segment.
 *
 * It lists the same cohort the chart counted (entry registrations in the same
 * period), so the total equals the number on the chart. It carries no names or
 * emails: those are masked here exactly as in the registrations list, and
 * revealed per organisation through the same audited lookup.
 */
export function DrilldownTable({ query, from }: { query: DrilldownQuery; from: string }): JSX.Element {
  const location = useLocation();
  // The page is in the address, so a reload or a shared link opens the same one.
  const [params, setParams] = useSearchParams();
  const page = parsePage(params);
  const { data, error, isFetching } = useDashboardDrilldown({
    ...query,
    from,
    pagination: { limit: PAGE_SIZE, offset: page * PAGE_SIZE },
  });

  if (error) return <ErrorBlock error={error} />;
  if (!data) return <LoadingBlock height={240} />;

  const href = (row: DrilldownRegistration) =>
    `/plg/organizations/${encodeURIComponent(row.moesifCompanyId ?? row.organizationId)}/${encodeURIComponent(row.product.code)}`;
  // The organisation's Back returns here, on this page, with this page's own state.
  const backState = { from: `${location.pathname}${location.search}`, parentState: location.state ?? null };

  return (
    <Stack spacing={1}>
      <Typography variant="body2" color="text.secondary">
        {data.total} {data.total === 1 ? "registration" : "registrations"}
      </Typography>
      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer sx={{ opacity: isFetching ? 0.6 : 1 }}>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>Organisation</TableCell>
                <TableCell>Product</TableCell>
                <TableCell>Registered</TableCell>
                <TableCell>Stage</TableCell>
                <TableCell>Region</TableCell>
                <TableCell>UTM campaign</TableCell>
                <TableCell>Email class</TableCell>
                <TableCell>Outcome</TableCell>
                <TableCell padding="checkbox" aria-label="Reveal" />
              </TableRow>
            </TableHead>
            <TableBody>
              {data.registrations.map((row) => (
                <TableRow key={row.orgPlatformId} hover>
                  <TableCell>
                    <Stack>
                      {/* A real link, so the keyboard reaches it; Reveal stays a separate button. */}
                      <Link component={RouterLink} to={href(row)} state={backState} underline="hover" color="inherit">
                        <CompanyName organizationId={row.organizationId} companyId={row.moesifCompanyId} fontWeight={600} />
                      </Link>
                      <MaskedEmail organizationId={row.organizationId} />
                    </Stack>
                  </TableCell>
                  <TableCell>
                    <Chip size="small" variant="outlined" label={row.product.name} sx={{ fontWeight: 600 }} />
                  </TableCell>
                  <TableCell>{formatDate(row.registeredOn)}</TableCell>
                  <TableCell>{row.stageName}</TableCell>
                  {/* Both are free text from the sign-up feed: capped so one long value cannot widen the table. */}
                  <TableCell sx={{ maxWidth: 160 }}>
                    <Typography variant="body2" noWrap title={row.region ?? undefined}>
                      {orDash(row.region)}
                    </Typography>
                  </TableCell>
                  <TableCell sx={{ maxWidth: 200 }}>
                    <Typography variant="body2" noWrap title={row.utmCampaign ?? undefined}>
                      {orDash(row.utmCampaign)}
                    </Typography>
                  </TableCell>
                  <TableCell>{row.emailClassification ? humanizeEnum(row.emailClassification) : "—"}</TableCell>
                  <TableCell>{row.eligibilityOutcome ? humanizeEnum(row.eligibilityOutcome) : "—"}</TableCell>
                  <TableCell padding="checkbox">
                    <RevealButton organizationId={row.organizationId} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </TableContainer>
        {data.registrations.length === 0 ? <EmptyState message="No registrations behind this segment" /> : null}
        <TablePagination
          component="div"
          count={data.total}
          page={page}
          rowsPerPage={PAGE_SIZE}
          rowsPerPageOptions={[PAGE_SIZE]}
          showFirstButton
          showLastButton
          onPageChange={(_, next) => setParams(withPage(params, next))}
        />
      </Box>
    </Stack>
  );
}
