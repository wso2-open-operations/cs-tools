import {
  Card,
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
import { useState, type JSX } from "react";
import { useNavigate } from "react-router";

import { useDashboardDrilldown } from "@features/plg/api/hooks";
import type { DrilldownRegistration } from "@features/plg/api/types";
import { CompanyName, MaskedEmail, RevealButton } from "@features/plg/components/CompanyIdentity";
import { EmptyState, ErrorBlock, LoadingBlock } from "@features/plg/components/common";
import { isoDaysAgo } from "@features/plg/components/period";
import type { DrilldownQuery } from "@features/plg/utils/drilldownRoute";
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
export function DrilldownTable({ query, days }: { query: DrilldownQuery; days: number }): JSX.Element {
  const navigate = useNavigate();
  const [page, setPage] = useState(0);
  const { data, error, isFetching } = useDashboardDrilldown({
    ...query,
    from: isoDaysAgo(days),
    pagination: { limit: PAGE_SIZE, offset: page * PAGE_SIZE },
  });

  if (error) return <ErrorBlock error={error} />;
  if (!data) return <LoadingBlock height={240} />;

  const open = (row: DrilldownRegistration) =>
    navigate(
      `/plg/organizations/${encodeURIComponent(row.moesifCompanyId ?? row.organizationId)}/${encodeURIComponent(row.product.code)}`,
    );

  return (
    <Stack spacing={1}>
      <Typography variant="body2" color="text.secondary">
        {data.total} {data.total === 1 ? "registration" : "registrations"}
      </Typography>
      <Card>
        <TableContainer sx={{ opacity: isFetching ? 0.6 : 1 }}>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>Organisation</TableCell>
                <TableCell>Product</TableCell>
                <TableCell>Registered</TableCell>
                <TableCell>Stage</TableCell>
                <TableCell>Region</TableCell>
                <TableCell>UTM source</TableCell>
                <TableCell>Email class</TableCell>
                <TableCell>Outcome</TableCell>
                <TableCell padding="checkbox" aria-label="Reveal" />
              </TableRow>
            </TableHead>
            <TableBody>
              {data.registrations.map((row) => (
                <TableRow key={row.orgPlatformId} hover>
                  <TableCell sx={{ cursor: "pointer" }} onClick={() => open(row)}>
                    <Stack>
                      <CompanyName organizationId={row.organizationId} companyId={row.moesifCompanyId} fontWeight={600} />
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
                    <Typography variant="body2" noWrap title={row.utmSource ?? undefined}>
                      {orDash(row.utmSource)}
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
          onPageChange={(_, next) => setPage(next)}
        />
      </Card>
    </Stack>
  );
}
