import {
  Box,
  Button,
  Card,
  Chip,
  FormControlLabel,
  Grid,
  Stack,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useMemo, useState } from "react";
import { useNavigate } from "react-router";


import { useAcknowledge, useRegistrations } from "@features/plg/api/hooks";
import type { HealthState, LifecycleStage, RegistrationItem, SubscriptionTier } from "@features/plg/api/types";
import { EmptyState, ErrorBlock, LoadingBlock, PageHeader } from "@features/plg/components/common";
import { CompanyName, MaskedEmail, RevealButton } from "@features/plg/components/CompanyIdentity";
import { HealthSelect } from "@features/plg/components/HealthSelect";
import { StageSelect } from "@features/plg/components/StageSelect";
import { TierSelect } from "@features/plg/components/TierSelect";
import { formatDate, formatRelative } from "@features/plg/utils/format";

const PAGE_SIZE = 25;

/**
 * New registrations, one row per organisation with a chip per platform.
 *
 * "New" is the absence of an acknowledgement, not a status somebody has to
 * remember to change: a registration leaves this list the moment an engineer
 * claims it. Acknowledging a row claims each of its unacknowledged
 * registrations, and assigns the organisation's owner if it has none, since
 * ownership is per customer.
 */
export default function NewRegistrationsPage() {
  const navigate = useNavigate();
  const acknowledge = useAcknowledge();
  const [acknowledging, setAcknowledging] = useState<string | null>(null);
  const [acknowledgeFailure, setAcknowledgeFailure] = useState<Error | null>(null);

  const [unacknowledgedOnly, setUnacknowledgedOnly] = useState(true);
  const [query, setQuery] = useState("");
  const [stage, setStage] = useState<LifecycleStage | "">("");
  const [tier, setTier] = useState<SubscriptionTier | "">("");
  const [health, setHealth] = useState<HealthState | "">("");
  const [page, setPage] = useState(0);

  const request = useMemo(
    () => ({
      unacknowledgedOnly,
      filters: {
        query: query.trim() || undefined,
        lifecycleStages: stage ? [stage] : undefined,
        subscriptionTiers: tier ? [tier] : undefined,
        healthStates: health ? [health] : undefined,
      },
      pagination: { limit: PAGE_SIZE, offset: page * PAGE_SIZE },
    }),
    [unacknowledgedOnly, query, stage, tier, health, page],
  );

  const { data, isPending, error } = useRegistrations(request);

  const openOrganization = (item: RegistrationItem) =>
    navigate(`/plg/organizations/${encodeURIComponent(item.moesifCompanyId ?? item.organizationId)}`);

  // One call per registration: the route claims a single pairing. Every platform
  // is attempted even if an earlier one fails, so a failure leaves as few
  // half-claimed rows as possible; the failures are named in one message. Each
  // successful claim already refreshes the lists (useAcknowledge), so a
  // half-claimed row shows its remaining platforms as still new.
  const acknowledgeAll = async (item: RegistrationItem) => {
    setAcknowledging(item.organizationId);
    setAcknowledgeFailure(null);
    const failed: { name: string; error: unknown }[] = [];
    for (const p of item.platforms.filter((p) => p.isNew)) {
      try {
        await acknowledge.mutateAsync({ orgPlatformId: p.orgPlatformId });
      } catch (e) {
        failed.push({ name: p.product.name, error: e });
      }
    }
    if (failed.length > 0) {
      // The first failure's own message says why (a refusal, a conflict, a rate limit).
      const reason = failed.map((f) => f.error).find((e): e is Error => e instanceof Error && !!e.message)?.message;
      setAcknowledgeFailure(
        new Error(`Could not acknowledge ${failed.map((f) => f.name).join(", ")}: ${reason ?? "unknown error"}`),
      );
    }
    setAcknowledging(null);
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column" }}>
      {/* One root element, because csm-portal's AppLayout renders <Outlet /> into a
          column flex box. A fragment made each child of this page its own flex item,
          and MUI Card is overflow:hidden — so flexbox shrank the filter card and it
          clipped instead of the page scrolling. */}
      <PageHeader
        title="New registrations"
        subtitle="Registrations nobody has picked up yet, newest first"
      />

      <Card sx={{ p: 2, mb: 2 }}>
        <Grid container spacing={1.5} alignItems="center">
          <Grid size={{ xs: 12, md: 3 }}>
            <TextField
              fullWidth
              size="small"
              label="Search by organisation id"
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setPage(0);
              }}
            />
          </Grid>
          <Grid size={{ xs: 12, sm: 6, md: 2 }}>
            <StageSelect
              value={stage}
              onChange={(s) => {
                setStage(s);
                setPage(0);
              }}
            />
          </Grid>
          <Grid size={{ xs: 12, sm: 6, md: 2 }}>
            <TierSelect
              value={tier}
              onChange={(t) => {
                setTier(t);
                setPage(0);
              }}
            />
          </Grid>
          <Grid size={{ xs: 12, sm: 6, md: 2 }}>
            <HealthSelect
              value={health}
              onChange={(h) => {
                setHealth(h);
                setPage(0);
              }}
            />
          </Grid>
          <Grid size={{ xs: 12, sm: 6, md: 3 }}>
            <FormControlLabel
              control={
                <Switch
                  checked={unacknowledgedOnly}
                  onChange={(e) => {
                    setUnacknowledgedOnly(e.target.checked);
                    setPage(0);
                  }}
                />
              }
              label="Unacknowledged only"
            />
          </Grid>
        </Grid>
      </Card>

      {error ? <ErrorBlock error={error} /> : null}
      {acknowledgeFailure ? <ErrorBlock error={acknowledgeFailure} /> : null}
      {isPending && !data ? <LoadingBlock height={360} /> : null}

      {data ? (
        <Card>
          <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>Organisation</TableCell>
                  <TableCell>Entry Vector</TableCell>
                  <TableCell>Registered</TableCell>
                  <TableCell align="right">Action</TableCell>
                  <TableCell padding="checkbox" aria-label="Reveal" />
                </TableRow>
              </TableHead>
              <TableBody>
                {data.registrations.map((item) => (
                  <TableRow key={item.organizationId} hover>
                    <TableCell sx={{ cursor: "pointer" }} onClick={() => openOrganization(item)}>
                      <Stack>
                        <CompanyName
                          organizationId={item.organizationId}
                          companyId={item.moesifCompanyId}
                          fontWeight={600}
                        />
                        <MaskedEmail organizationId={item.organizationId} />
                      </Stack>
                    </TableCell>
                    <TableCell>
                      <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                        {item.platforms.map((p) => (
                          <Chip
                            key={p.orgPlatformId}
                            size="small"
                            variant="outlined"
                            label={p.product.name}
                            sx={{ fontWeight: 600 }}
                          />
                        ))}
                      </Stack>
                    </TableCell>
                    <TableCell>
                      <Typography variant="body2">{formatDate(item.registeredOn)}</Typography>
                      <Typography variant="caption" color="text.secondary">
                        {formatRelative(item.registeredOn)}
                      </Typography>
                    </TableCell>
                    <TableCell align="right">
                      <Stack direction="row" spacing={1} justifyContent="flex-end">
                        <Button
                          size="small"
                          variant="contained"
                          disabled={acknowledging !== null || !item.platforms.some((p) => p.isNew)}
                          onClick={() => void acknowledgeAll(item)}
                        >
                          Acknowledge
                        </Button>
                        <Button size="small" onClick={() => openOrganization(item)}>
                          Open
                        </Button>
                      </Stack>
                    </TableCell>
                    <TableCell padding="checkbox">
                      <RevealButton organizationId={item.organizationId} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>

          {data.registrations.length === 0 ? (
            <EmptyState message="Nothing waiting — every registration has been picked up" />
          ) : null}

          <TablePagination
            component="div"
            count={data.total}
            page={page}
            rowsPerPage={PAGE_SIZE}
            rowsPerPageOptions={[PAGE_SIZE]}
            onPageChange={(_, next) => setPage(next)}
          />
        </Card>
      ) : null}
    </Box>
  );
}
