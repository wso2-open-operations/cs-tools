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
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  Link,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ExternalLink, Link as LinkIcon, Unlink } from "@wso2/oxygen-ui-icons-react";
import { useRef, useState, type JSX } from "react";
import { useLocation } from "react-router";
import RelativeTime from "@components/RelativeTime";
import SemanticChip from "@components/SemanticChip";
import OriginatingCaseIcon from "@features/csm-cases/components/OriginatingCaseIcon";
import {
  productDiscussionLinkErrorMessage,
  useUnlinkProductDiscussion,
} from "@features/csm-cases/api/useProductDiscussionLinks";
import type { ProductDiscussionSummary } from "@features/csm-cases/types/productWorkItems";
import {
  NonStandardColumnHint,
} from "@features/csm-cases/components/ProductDiscussionSlaStanding";
import { useCaseRouteOverride } from "@context/case-tabs/CaseRouteOverrideContext";
import { useNavTransition } from "@hooks/useNavTransition";
import {
  productPriorityLabel,
  productPriorityRole,
  productResponseSlaName,
} from "@features/csm-cases/utils/productDiscussionInfo";
import {
  isOriginatingHere,
  productDiscussionStatusColor,
  productDiscussionStatusLabel,
  productDiscussionSlaPercentText,
  productLinkStateLabel,
  productSlaLabel,
  sortProductDiscussions,
  worstProductDiscussionSla,
} from "@features/csm-cases/utils/productWorkItems";

const visuallyHidden = {
  position: "absolute",
  width: "1px",
  height: "1px",
  m: "-1px",
  p: 0,
  overflow: "hidden",
  clip: "rect(0 0 0 0)",
  whiteSpace: "nowrap",
  border: 0,
} as const;

const PRODUCT_DISCUSSIONS_COLUMNS = [
  "Discussion",
  "Status",
  "Priority",
  "SLA",
  "Last activity",
  "Linked on",
];

/** Confirm dialog; its own component so the mutation exists only while it is open. */
export function UnlinkProductDiscussionDialog({
  caseId,
  item,
  onClose,
}: {
  caseId: string;
  item: ProductDiscussionSummary;
  onClose: () => void;
}): JSX.Element {
  const unlink = useUnlinkProductDiscussion(caseId);
  const inFlight = useRef(false);
  const submit = (): void => {
    if (unlink.isPending || inFlight.current) return;
    inFlight.current = true;
    unlink.mutate(
      { workItemId: item.id },
      {
        onSuccess: onClose,
        onSettled: () => {
          inFlight.current = false;
        },
      },
    );
  };
  return (
    <Dialog open onClose={unlink.isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <DialogTitle>Unlink product discussion?</DialogTitle>
      <DialogContent>
        <Typography variant="body2">
          {`Unlink ${item.github.repository}#${item.github.issueNumber} from this case? A work note is added to the case. Nothing is posted on GitHub.`}
        </Typography>
        {unlink.isError && (
          <Alert severity="error" sx={{ mt: 1.5 }}>
            {productDiscussionLinkErrorMessage(unlink.error, "Could not unlink the product discussion. Try again.")}
          </Alert>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={unlink.isPending}>
          Cancel
        </Button>
        <Button
          color="error"
          variant="contained"
          loading={unlink.isPending}
          onClick={submit}
        >
          Unlink
        </Button>
      </DialogActions>
    </Dialog>
  );
}

export function LinkExistingButton({ onClick }: { onClick: () => void }): JSX.Element {
  return (
    <Button
      size="small"
      variant="outlined"
      startIcon={<LinkIcon size={14} />}
      onClick={onClick}
      sx={{ textTransform: "none" }}
    >
      Link existing discussion
    </Button>
  );
}

/** When this case was linked to the discussion (this case's own link, else the item's). */
function linkedOnFor(item: ProductDiscussionSummary, caseId: string): string | null | undefined {
  return item.linkedCases?.find((c) => c.id === caseId)?.linkedOn ?? item.linkedOn;
}

interface ProductDiscussionsTableProps {
  items: ProductDiscussionSummary[];
  /** UUID of the case whose linked product discussions are listed. */
  caseId: string;
  /** Show the unlink control (caller: write permission and case not closed). */
  canWrite?: boolean;
}

/**
 * The product discussions linked to a case, as a table; a row opens the product
 * discussion's own page (a tab inside a case tab). Open discussions come first,
 * then the most recent activity.
 */
export function ProductDiscussionsTable({
  items,
  caseId,
  canWrite = false,
}: ProductDiscussionsTableProps): JSX.Element {
  // Always the REAL router: inside a case tab the override's navigate only
  // opens a tab and never updates the URL (reload, copied links and browser
  // Back would stay on the case). The real route goes through
  // `CaseDetailRouteSync`, which opens the tab while the case tab stays alive.
  // The override is read only for where this table is "now" (from/parentState).
  const navigate = useNavTransition();
  const routedLocation = useLocation();
  const routeOverride = useCaseRouteOverride();
  const from = `${routeOverride?.pathname ?? routedLocation.pathname}${routeOverride?.search ?? routedLocation.search}`;
  const parentState = (routeOverride ? routeOverride.state : routedLocation.state) ?? null;
  const openIssue = (id: string): void =>
    navigate(`/product-discussions/${encodeURIComponent(id)}`, { state: { from, parentState } });

  const [unlinkTarget, setUnlinkTarget] = useState<ProductDiscussionSummary | null>(null);
  const sorted = sortProductDiscussions(items);

  return (
    <>
      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer>
          <Table size="small" sx={{ width: "100%", "& .MuiTableCell-root": { borderColor: "divider" } }}>
            <TableHead>
              <TableRow sx={{ bgcolor: "action.hover" }}>
                {PRODUCT_DISCUSSIONS_COLUMNS.map((column) => (
                  <TableCell key={column} sx={{ whiteSpace: "nowrap" }}>
                    {column}
                  </TableCell>
                ))}
                <TableCell sx={{ width: "1%" }}>
                  <Box component="span" sx={visuallyHidden}>
                    Actions
                  </Box>
                </TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {sorted.map((item) => {
                const linkNote = productLinkStateLabel(item.linkState);
                const { owner, repository, issueNumber } = item.github;
                const originatingHere = isOriginatingHere(item, caseId);
                const priority = productPriorityLabel(item.priority);
                const worstSla = worstProductDiscussionSla(item.responseSla, item.sla);
                const linkedOn = linkedOnFor(item, caseId);
                const slaPercent = productDiscussionSlaPercentText(worstSla);
                const slaText =
                  worstSla && slaPercent
                    ? `${worstSla === item.responseSla ? productResponseSlaName(worstSla.priority ?? item.priority) : "Resolution"} SLA: ${productSlaLabel(worstSla.state)} · ${slaPercent} of budget used`
                    : undefined;
                return (
                  <TableRow
                    key={item.id}
                    hover
                    onClick={() => openIssue(item.id)}
                    sx={{ cursor: "pointer" }}
                  >
                    <TableCell sx={{ maxWidth: 360 }}>
                      <Box sx={{ display: "flex", flexDirection: "column", minWidth: 0, maxWidth: 360 }}>
                        <Tooltip title={`${owner}/${repository}#${issueNumber} · ${item.number} · ${item.title}`}>
                          <Link
                            component="button"
                            type="button"
                            variant="body2"
                            aria-label={`Open product discussion ${repository}#${issueNumber}`}
                            onClick={(e) => {
                              e.stopPropagation();
                              openIssue(item.id);
                            }}
                            sx={{ alignSelf: "flex-start" }}
                          >
                            {repository}#{issueNumber}
                          </Link>
                        </Tooltip>
                        <Typography variant="caption" color="text.secondary" noWrap sx={{ maxWidth: 360 }}>
                          {item.title}
                        </Typography>
                      </Box>
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      <Box sx={{ display: "flex", flexDirection: "column", gap: 0.25, alignItems: "flex-start" }}>
                        <Chip
                          size="small"
                          variant="outlined"
                          color={productDiscussionStatusColor(item)}
                          label={productDiscussionStatusLabel(item)}
                        />
                        {linkNote && (
                          <Typography variant="caption" color="text.secondary">
                            {linkNote}
                          </Typography>
                        )}
                        <NonStandardColumnHint item={item} />
                      </Box>
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {priority ? <SemanticChip role={productPriorityRole(item.priority)} label={priority} /> : "—"}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {worstSla && slaPercent ? (
                        <Tooltip title={slaText}>
                          <Typography
                            variant="body2"
                            component="span"
                            aria-label={slaText}
                            data-sla-state={worstSla.state}
                            sx={{
                              fontWeight: worstSla.state === "BREACHED" ? 600 : undefined,
                              color:
                                worstSla.state === "BREACHED"
                                  ? "error.main"
                                  : worstSla.state === "AT_RISK"
                                    ? "warning.main"
                                    : undefined,
                            }}
                          >
                            {slaPercent}
                          </Typography>
                        </Tooltip>
                      ) : (
                        "—"
                      )}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {item.lastActivityOn ? <RelativeTime iso={item.lastActivityOn} /> : "—"}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {linkedOn ? <RelativeTime iso={linkedOn} /> : "—"}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }} align="right">
                      <Tooltip title="Open discussion">
                        <IconButton
                          size="small"
                          aria-label="Open discussion"
                          onClick={(e) => {
                            e.stopPropagation();
                            openIssue(item.id);
                          }}
                          onKeyDown={(e) => e.stopPropagation()}
                        >
                          <ExternalLink size={14} />
                        </IconButton>
                      </Tooltip>
                      {originatingHere ? (
                        <OriginatingCaseIcon />
                      ) : (
                        canWrite && (
                          <Tooltip title="Unlink from this case">
                            <IconButton
                              size="small"
                              aria-label="Unlink from this case"
                              onClick={(e) => {
                                e.stopPropagation();
                                setUnlinkTarget(item);
                              }}
                              onKeyDown={(e) => e.stopPropagation()}
                            >
                              <Unlink size={14} />
                            </IconButton>
                          </Tooltip>
                        )
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </TableContainer>
      </Box>

      {unlinkTarget && (
        <UnlinkProductDiscussionDialog
          caseId={caseId}
          item={unlinkTarget}
          onClose={() => setUnlinkTarget(null)}
        />
      )}
    </>
  );
}

export default ProductDiscussionsTable;
