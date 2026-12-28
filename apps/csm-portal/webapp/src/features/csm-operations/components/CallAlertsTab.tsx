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
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Box,
  Button,
  Card,
  Chip,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import { BellOff, ChevronDown } from "@wso2/oxygen-ui-icons-react";
import { useQueryClient } from "@tanstack/react-query";
import { Fragment, useState, type JSX } from "react";
import { useIsCaseTabVisible } from "@context/case-tabs/CaseTabVisibilityContext";
import { BackendApiError } from "@api/backend/client";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import {
  callAlertChainsKey,
  useCallAlertChains,
  type CallAlertChain,
} from "@features/csm-operations/api/useCallAlertChains";
import StopCallAlertsDialog from "@features/csm-operations/components/StopCallAlertsDialog";
import {
  callOutcomeLabel,
  chainIsRunning,
  chainStatus,
  currentLevel,
  issueLabel,
  splitChains,
} from "@features/csm-operations/utils/callAlertChains";

interface CallAlertsTabProps {
  targetType: "case" | "incident";
  targetId: string;
  /** What the record is called in a sentence, e.g. "case" or "incident". */
  noun: string;
}

const TIME_FORMAT: Intl.DateTimeFormatOptions = {
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
};

function when(ts: string | undefined): string {
  return formatBackendTimestampForDisplay(ts, TIME_FORMAT) ?? "—";
}

const CHANNEL_LABELS: Record<string, string> = {
  call: "Calls",
  chat: "Chat cards",
  both: "Calls and chat cards",
  log: "Log only",
};

/** The chain's one-line context: ladder, priority, channel. */
function chainContext(chain: CallAlertChain): string {
  const parts = [`${chain.ladder} ladder`];
  if (chain.priority) parts.push(chain.priority);
  if (chain.channel) parts.push(CHANNEL_LABELS[chain.channel] ?? chain.channel);
  return parts.join(" · ");
}

function StatusChip({ chain }: { chain: CallAlertChain }): JSX.Element {
  const s = chainStatus(chain);
  return <Chip size="small" variant="outlined" color={s.color} label={s.label} />;
}

/** Started / next call / ended, in one line. */
function ChainTimes({ chain }: { chain: CallAlertChain }): JSX.Element {
  const parts = [`Started ${when(chain.startedAt)}`];
  if (chain.status === "running" && chain.nextAt) parts.push(`Next call ${when(chain.nextAt)}`);
  if (chain.status !== "running") {
    parts.push(`Ended ${when(chain.endedAt)}${chain.endReason ? `: ${chain.endReason}` : ""}`);
  }
  return (
    <Typography variant="body2" color="text.secondary">
      {parts.join(" · ")}
    </Typography>
  );
}

/** Each level, who it calls, when and how each call went. */
function LevelsTable({ chain }: { chain: CallAlertChain }): JSX.Element {
  const on = chain.status === "running" ? currentLevel(chain) : null;
  if (chain.levels.length === 0) {
    return (
      <Typography variant="body2" color="text.secondary">
        No calls were planned.
      </Typography>
    );
  }
  return (
    <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
      <TableContainer>
        <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
          <TableHead>
            <TableRow sx={{ bgcolor: "action.hover" }}>
              <TableCell>Level</TableCell>
              <TableCell>Who</TableCell>
              <TableCell>When</TableCell>
              <TableCell>Outcome</TableCell>
            </TableRow>
          </TableHead>
          <TableBody>
            {chain.levels.map((l) => {
              const rows = Math.max(l.calls.length, 1);
              const current = l.level === on;
              const levelCell = (
                <TableCell rowSpan={rows} sx={{ verticalAlign: "top", maxWidth: 220 }}>
                  <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
                    <Typography variant="body2" fontWeight={600}>
                      {l.level}
                    </Typography>
                    {current && <Chip size="small" color="error" variant="outlined" label="Now" />}
                  </Box>
                  <Typography variant="caption" color="text.secondary">
                    {l.role}
                  </Typography>
                  {l.issues?.map((code) => (
                    <Box key={code} sx={{ mt: 0.5 }}>
                      <Chip size="small" color="warning" variant="outlined" label={issueLabel(code)} />
                    </Box>
                  ))}
                </TableCell>
              );
              const rowSx = current ? { bgcolor: "action.selected" } : undefined;
              if (l.calls.length === 0) {
                return (
                  <TableRow key={l.level} sx={rowSx}>
                    {levelCell}
                    <TableCell colSpan={3}>
                      <Typography variant="body2" color="text.secondary">
                        Nobody to call
                      </Typography>
                    </TableCell>
                  </TableRow>
                );
              }
              return (
                <Fragment key={l.level}>
                  {l.calls.map((c, i) => (
                    <TableRow key={`${c.name}-${c.attempt}-${c.at}-${i}`} sx={rowSx}>
                      {i === 0 && levelCell}
                      <TableCell sx={{ maxWidth: 260 }}>
                        <Typography variant="body2" noWrap>
                          {c.name}
                          {c.attempt > 1 ? ` (attempt ${c.attempt})` : ""}
                        </Typography>
                      </TableCell>
                      <TableCell sx={{ whiteSpace: "nowrap" }}>{when(c.at)}</TableCell>
                      <TableCell>{callOutcomeLabel(c, chain.channel)}</TableCell>
                    </TableRow>
                  ))}
                </Fragment>
              );
            })}
          </TableBody>
        </Table>
      </TableContainer>
    </Box>
  );
}

/** One ladder's current (or latest) chain, in full. */
function ChainCard({ chain }: { chain: CallAlertChain }): JSX.Element {
  return (
    <Card
      component="section"
      aria-label={`${chain.status === "running" ? "Current" : "Latest"} ${chain.ladder} call chain`}
      sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}
    >
      <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
        <StatusChip chain={chain} />
        <Typography variant="body2" color="text.secondary">
          {chainContext(chain)}
        </Typography>
      </Box>
      <ChainTimes chain={chain} />
      <LevelsTable chain={chain} />
    </Card>
  );
}

/**
 * The Call alerts tab of a case or an incident: for each ladder that called
 * for it (an S0 case has both, CRE and SRE), where its call chain is (the
 * level now being called), who each level calls and how each call went, and
 * one Stop calls while any rings. Earlier chains are kept below, folded. When no
 * listed chain is running, a quieter "Stop calls anyway" stays, since a chain
 * can ring without a snapshot here. Rendered only for the people who may stop
 * calls; the backend refuses everyone else.
 */
export default function CallAlertsTab({ targetType, targetId, noun }: CallAlertsTabProps): JSX.Element {
  const { data, isLoading, isError, error } = useCallAlertChains(targetType, targetId);
  const queryClient = useQueryClient();
  const [stopOpen, setStopOpen] = useState(false);
  // The dialog portals outside the tab's panel: in a kept-alive case tab
  // that goes into the background it would stay over the other record, so
  // it closes then and stays closed on return (a routed page is always
  // visible). Adjusted during render, not in an effect.
  const visible = useIsCaseTabVisible();
  const [lastVisible, setLastVisible] = useState(visible);
  if (lastVisible !== visible) {
    setLastVisible(visible);
    if (!visible) setStopOpen(false);
  }

  if (isLoading) {
    return (
      <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1 }}>
        <Skeleton variant="text" width={240} />
        <Skeleton variant="rectangular" height={120} />
      </Card>
    );
  }
  if (isError) {
    const denied = error instanceof BackendApiError && (error.status === 401 || error.status === 403);
    return <Alert severity={denied ? "info" : "error"}>{denied ? "You don't have access to call alerts." : "Could not load the call alerts."}</Alert>;
  }
  const stopDialog = stopOpen && visible && (
    <StopCallAlertsDialog
      targetType={targetType}
      targetId={targetId}
      noun={noun}
      onClose={() => {
        setStopOpen(false);
        void queryClient.invalidateQueries({ queryKey: callAlertChainsKey(targetType, targetId) });
      }}
    />
  );
  // A chain can ring with no snapshot here (the reporter drops one when it
  // cannot deliver it), and a stop acts on the record, not on a listed chain.
  // So a quieter stop stays when the list shows nothing running.
  const quietStop = (
    <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
      <Typography variant="caption" color="text.secondary">
        Still getting calls? This list may not show every chain.
      </Typography>
      <Button variant="text" color="error" size="small" startIcon={<BellOff size={14} />} onClick={() => setStopOpen(true)}>
        Stop calls anyway
      </Button>
    </Box>
  );

  const chains = data ?? [];
  if (chains.length === 0) {
    return (
      <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1 }}>
        <Typography variant="body2" color="text.secondary">
          {`No call alerts for this ${noun} yet.`}
        </Typography>
        {quietStop}
        {stopDialog}
      </Card>
    );
  }

  const { shown, earlier } = splitChains(chains);
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      {/* One stop for the record: it ends the calls of both ladders. */}
      {chainIsRunning(chains) && (
        <Button
          variant="outlined"
          color="error"
          size="small"
          startIcon={<BellOff size={14} />}
          onClick={() => setStopOpen(true)}
          sx={{ alignSelf: "flex-end" }}
        >
          Stop calls
        </Button>
      )}
      {shown.map((c) => (
        <ChainCard key={c.ladder} chain={c} />
      ))}
      {!chainIsRunning(chains) && quietStop}

      {earlier.length > 0 && (
        <Box component="section" aria-label="Earlier call chains" sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
          <Typography variant="subtitle2">Earlier call chains</Typography>
          {earlier.map((c) => (
            <Accordion key={c.chainId} disableGutters variant="outlined">
              <AccordionSummary expandIcon={<ChevronDown size={16} />}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
                  <StatusChip chain={c} />
                  <Typography variant="body2" color="text.secondary">
                    {`${chainContext(c)} · started ${when(c.startedAt)}`}
                  </Typography>
                </Box>
              </AccordionSummary>
              <AccordionDetails sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
                <ChainTimes chain={c} />
                <LevelsTable chain={c} />
              </AccordionDetails>
            </Accordion>
          ))}
        </Box>
      )}

      {stopDialog}
    </Box>
  );
}
