import {
  Box,
  Button,
  Card,
  Chip,
  Grid,
  Stack,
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


import { useOrganizations } from "@features/plg/api/hooks";
import { EmptyState, ErrorBlock, LoadingBlock, PageHeader } from "@features/plg/components/common";
import { CompanyName, MaskedEmail, RevealButton } from "@features/plg/components/CompanyIdentity";
import type { HealthState, LifecycleStage, SubscriptionTier, UserRef } from "@features/plg/api/types";
import { CSUserSelect } from "@features/plg/components/CSUserSelect";
import { HealthSelect } from "@features/plg/components/HealthSelect";
import { StageSelect } from "@features/plg/components/StageSelect";
import { TierSelect } from "@features/plg/components/TierSelect";
import { formatDate } from "@features/plg/utils/format";

const PAGE_SIZE = 25;

/**
 * The organisation list.
 *
 * Five columns: the organisation, its platforms, when it registered, who owns
 * it, and which address registered it. Filtering by product or tier matches an
 * organisation when any of its pairings match.
 */
/**
 * The two rows that are not engineers. Sentinel ids the query layer already
 * understands: "" is no owner filter at all, "UNASSIGNED" asks for pairings
 * nobody owns.
 */
const OWNER_FILTER_OPTIONS: UserRef[] = [
  { id: "", email: "", name: "Anyone" },
  { id: "UNASSIGNED", email: "", name: "Unassigned" },
];

export default function OrganizationsPage() {
  const navigate = useNavigate();

  const [query, setQuery] = useState("");
  const [tier, setTier] = useState<SubscriptionTier | "">("");
  const [health, setHealth] = useState<HealthState | "">("");
  const [stage, setStage] = useState<LifecycleStage | "">("");
  const [ownerId, setOwnerId] = useState("");
  const [ownerRef, setOwnerRef] = useState<UserRef | null>(null);
  // Bumped by Clear to remount the owner picker.
  //
  // The picker holds its own search term, and that term is state Clear has no
  // other way to reach: resetting ownerId alone left the dropdown still showing
  // the previous search — the field read "Anyone" and the table unfiltered,
  // while the list underneath was still the matches for whatever had been typed.
  // Remounting retires the child's state with the parent's, which an effect
  // syncing the two could always drift out of.
  const [pickerKey, setPickerKey] = useState(0);
  const [page, setPage] = useState(0);

  const request = useMemo(
    () => ({
      filters: {
        query: query.trim() || undefined,
        lifecycleStages: stage ? [stage] : undefined,
        subscriptionTiers: tier ? [tier] : undefined,
        healthStates: health ? [health] : undefined,
        ownerIds: ownerId && ownerId !== "UNASSIGNED" ? [ownerId] : undefined,
        unowned: ownerId === "UNASSIGNED" ? true : undefined,
      },
      pagination: { limit: PAGE_SIZE, offset: page * PAGE_SIZE },
      sortBy: "registered" as const,
      sortOrder: "desc" as const,
    }),
    [query, stage, tier, health, ownerId, page],
  );

  const { data, isPending, error } = useOrganizations(request);

  const resetTo = (setter: (value: string) => void) => (value: string) => {
    setter(value);
    setPage(0);
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column" }}>
      {/* One root element, because csm-portal's AppLayout renders <Outlet /> into a
          column flex box. A fragment made each child of this page its own flex item,
          and MUI Card is overflow:hidden — so flexbox shrank the filter card and it
          clipped instead of the page scrolling. */}
      <PageHeader
        title="Organisations"
        subtitle="Every customer that has registered for a Choreo Cloud platform"
      />

      <Card sx={{ p: 2, mb: 2 }}>
        <Grid container spacing={1.5}>
          <Grid size={{ xs: 12, md: 3 }}>
            <TextField
              fullWidth
              size="small"
              label="Search by organisation id"
              value={query}
              onChange={(e) => resetTo(setQuery)(e.target.value)}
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
          <Grid size={{ xs: 12, sm: 6, md: 2 }}>
            <CSUserSelect
              key={pickerKey}
              label="CS owner"
              value={ownerId}
              extraOptions={OWNER_FILTER_OPTIONS}
              selected={ownerRef}
              onChange={(id, user) => {
                resetTo(setOwnerId)(id);
                // Kept so the name survives once the picker's page moves on —
                // the chosen engineer is often not in the default 100.
                setOwnerRef(user && user.id !== "" && user.id !== "UNASSIGNED" ? user : null);
              }}
            />
          </Grid>
          <Grid
            size={{ xs: 12, md: 1 }}
            sx={{ display: "flex", alignItems: "center", justifyContent: "center" }}
          >
            <Button
              onClick={() => {
                setQuery("");
                setTier("");
                setHealth("");
                setStage("");
                setOwnerId("");
                // Without this the picker would keep offering the engineer it
                // last pinned, as an option nothing had selected.
                setOwnerRef(null);
                setPickerKey((n) => n + 1);
                setPage(0);
              }}
            >
              Clear
            </Button>
          </Grid>
        </Grid>
      </Card>

      {error ? <ErrorBlock error={error} /> : null}
      {isPending && !data ? <LoadingBlock height={400} /> : null}

      {data ? (
        <Card>
          <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>Organisation</TableCell>
                  <TableCell>Entry Vector</TableCell>
                  <TableCell>Registered</TableCell>
                  <TableCell>PLG CS owner</TableCell>
                  <TableCell>Registered email</TableCell>
                  <TableCell padding="checkbox" aria-label="Reveal" />
                </TableRow>
              </TableHead>
              <TableBody>
                {data.organizations.map((org) => (
                  <TableRow
                    key={org.id}
                    hover
                    sx={{ cursor: "pointer" }}
                    onClick={() => navigate(`/plg/organizations/${encodeURIComponent(org.moesifCompanyId ?? org.id)}`)}
                  >
                    <TableCell>
                      <CompanyName organizationId={org.id} companyId={org.moesifCompanyId} fontWeight={600} />
                    </TableCell>
                    <TableCell>
                      <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                        {org.platformStages.map((ps) => (
                          <Chip
                            key={ps.orgPlatformId}
                            size="small"
                            variant="outlined"
                            label={ps.product.name}
                            sx={{ fontWeight: 600 }}
                          />
                        ))}
                      </Stack>
                    </TableCell>
                    <TableCell>{formatDate(org.registeredOn)}</TableCell>
                    <TableCell>
                      {org.owner ? (
                        org.owner.name
                      ) : (
                        <Typography variant="body2" color="warning.main">
                          Unassigned
                        </Typography>
                      )}
                    </TableCell>
                    <TableCell>
                      <MaskedEmail organizationId={org.id} />
                    </TableCell>
                    <TableCell padding="checkbox">
                      <RevealButton organizationId={org.id} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>

          {data.organizations.length === 0 ? <EmptyState message="No organisations match these filters" /> : null}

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
