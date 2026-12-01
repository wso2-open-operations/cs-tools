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

import { Box, Tooltip, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX, type ReactNode } from "react";
import OverviewCard, {
  OverviewCell as Cell,
  OverviewLink as LinkText,
} from "@features/csm-cases/components/OverviewCard";
import { tierLabel, tierColor } from "@features/csm-cases/utils/caseTier";
import type { CsmCaseDetail } from "@features/csm-cases/types/csmCases";
import { parentRecordPath } from "@features/csm-cases/utils/parentRecordRoute";
import SemanticChip from "@components/SemanticChip";
import UserRefLink from "@components/UserRefLink";
import DirectoryEntityChip from "@features/csm-admin/components/DirectoryEntityChip";
import DeploymentDetailsDialog from "@features/csm-projects/components/DeploymentDetailsDialog";
import type { BeDeploymentType } from "@api/backend/types";
import { announcementStateRole } from "@features/csm-announcements/utils/announcementState";
import { STATE_LABEL } from "@features/csm-dashboard/utils/abtDashboard";
import { formatDateOnlyForDisplay } from "@utils/dateTime";

interface CaseMetaBandProps {
  detail: CsmCaseDetail;
  collapsed: boolean;
  onToggleCollapsed: () => void;
}

// Same link styling as LinkText, but a real <button> for in-page actions
// (opening a dialog) rather than navigation — so it's keyboard-operable and
// announced as a button, not a link.
function LinkButton({
  onClick,
  children,
}: {
  onClick: () => void;
  children: ReactNode;
}): JSX.Element {
  return (
    <Typography
      component="button"
      type="button"
      onClick={onClick}
      variant="body2"
      noWrap
      sx={(t) => ({
        display: "block",
        // `<button>` is a form control: browsers give it an intrinsic
        // "auto" min-width that resolves to its content size and refuses to
        // shrink as a grid item, unlike the `<a>` LinkText renders — without
        // this it overflows into the next grid cell instead of truncating.
        minWidth: 0,
        width: "100%",
        cursor: "pointer",
        textAlign: "left",
        padding: 0,
        border: "none",
        background: "none",
        font: "inherit",
        textDecoration: "none",
        color: t.palette.primary.dark,
        ...t.applyStyles("dark", { color: t.palette.primary.main }),
        "&:hover": { textDecoration: "underline" },
        "&:focus-visible": {
          outline: "2px solid",
          outlineColor: "primary.main",
          outlineOffset: 2,
          borderRadius: 0.5,
        },
      })}
    >
      {children}
    </Typography>
  );
}

/**
 * Always-visible facts band shown directly under the case header. Engineers
 * see assignee, project type, deployment/product, who created the case, and
 * which account/project it belongs to without diving into a tab. The chevron in
 * the top-right collapses the band body into a slim header strip.
 */
export default function CaseMetaBand({
  detail: c,
  collapsed,
  onToggleCollapsed,
}: CaseMetaBandProps): JSX.Element {
  const product = c.productContext;
  const tier = c.customerContext.tier;
  // Some accounts carry no account type, which would render a meaningless "—"
  // chip. Hide the whole cell instead.
  const hasTier = !!(tier ?? "").trim();
  const [showDeployment, setShowDeployment] = useState(false);
  // So Back on the Account/Project/related-case/parent-case page returns here
  // instead of falling through to that page's own hardcoded list route (same
  // fix already applied to ChildCasesWidget/LinkedServiceRequestsWidget's row
  // navigation) — those destination pages read `location.state.from`.
  const backState = { from: `/cases/${c.id}` };
  const parentPath = parentRecordPath(c.parentCase);
  // Deployment/product/assignee are support-workflow facts (which environment,
  // who's triaging it) that don't apply to a read-only announcement broadcast —
  // mirrors the hidden SLA/time-tracking/call-request tabs and action bar.
  const isAnnouncement = c.caseType === "announcement";
  const isEngagement = c.caseType === "engagement";
  // Project type is encoded as the second " - "-delimited segment of the
  // project name (e.g. "Acme - Managed Cloud" → "Managed Cloud"). Temporary
  // until the backend exposes it as a first-class field.
  const projectType = c.projectName?.split(" - ")[1]?.trim() || "—";
  // One-line digest shown when the band is collapsed, so collapsing doesn't
  // hide every triage fact — project, deployment, product, and who owns the
  // case stay visible.
  const collapsedSummary = [
    c.projectName,
    ...(isAnnouncement ? [] : [product.deployment, product.product, c.assignee]),
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <OverviewCard
      collapsed={collapsed}
      onToggleCollapsed={onToggleCollapsed}
      collapsedSummary={collapsedSummary}
      toggleLabel={collapsed ? "Show case details" : "Hide case details"}
    >
      {!collapsed && (
        <Box
          sx={[
            { px: 2, pb: 2, pt: 0.5, borderTop: 1, borderColor: "divider" },
            isAnnouncement
              ? // Announcements only ever show up to 5 cells (Account, Tier,
                // Project, Project type, State); Tier is omitted when the
                // account has no tier, leaving 4. A flex row lets each cell
                // size to its content instead of stretching across a
                // 1/5-width grid track (which concentrated all the slack
                // into one gap before the last cell); `space-between` then
                // spreads that same slack evenly across the full row width,
                // with `gap` as the floor once cells wrap on narrow screens.
                { display: "flex", flexWrap: "wrap", justifyContent: "space-between", gap: 4 }
              : {
                  display: "grid",
                  // `minmax(0, 1fr)` everywhere: a plain `1fr` track's
                  // implicit minimum is content-based ("auto"), so a long
                  // value in one cell pushes into its neighbour instead of
                  // truncating.
                  gridTemplateColumns: {
                    xs: "repeat(2, minmax(0, 1fr))",
                    sm: "repeat(3, minmax(0, 1fr))",
                    md: "repeat(4, minmax(0, 1fr))",
                  },
                  gap: 2,
                },
          ]}
        >
          <Cell label="Account" maxWidth={isAnnouncement ? 240 : undefined}>
            {c.accountId ? (
              <LinkText to={`/customers/accounts/${c.accountId}`} state={backState}>
                {c.customer}
              </LinkText>
            ) : (
              <Typography variant="body2" noWrap>
                {c.customer}
              </Typography>
            )}
          </Cell>
          {hasTier && (
            <Cell label="Tier">
              <Box sx={{ minWidth: 0 }}>
                <SemanticChip role={tierColor(tier)} variant="outlined" label={tierLabel(tier)} />
              </Box>
            </Cell>
          )}
          {!isAnnouncement && (c.customerContext.creTeam || c.customerContext.sreTeam) && (
            <Cell label="CRE / SRE team">
              <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
                {c.customerContext.creTeam && (
                  <DirectoryEntityChip
                    id={c.customerContext.creTeam.id}
                    name={c.customerContext.creTeam.name}
                    routeBase="/admin/teams"
                  />
                )}
                {c.customerContext.sreTeam && (
                  <DirectoryEntityChip
                    id={c.customerContext.sreTeam.id}
                    name={c.customerContext.sreTeam.name}
                    routeBase="/admin/teams"
                  />
                )}
              </Box>
            </Cell>
          )}
          <Cell label="Project" maxWidth={isAnnouncement ? 240 : undefined}>
            {c.projectId ? (
              <LinkText to={`/customers/projects/${c.projectId}`} state={backState}>
                {c.projectName}
              </LinkText>
            ) : (
              <Typography variant="body2" noWrap>
                {c.projectName}
              </Typography>
            )}
          </Cell>
          <Cell label="Project type">
            <Typography variant="body2" noWrap>
              {projectType}
            </Typography>
          </Cell>
          {isEngagement && c.engagementType && (
            <Cell label="Engagement type">
              <Typography variant="body2" noWrap>
                {c.engagementType}
              </Typography>
            </Cell>
          )}
          {isAnnouncement && (
            <Cell label="State">
              <Box sx={{ minWidth: 0 }}>
                <SemanticChip
                  role={announcementStateRole(c.state)}
                  label={STATE_LABEL[c.state] ?? c.state}
                  variant="outlined"
                />
              </Box>
            </Cell>
          )}
          {!isAnnouncement && (
            <>
              <Cell label="Deployment">
                {product.deploymentId ? (
                  <LinkButton onClick={() => setShowDeployment(true)}>
                    {product.deployment}
                  </LinkButton>
                ) : (
                  <Typography variant="body2" noWrap>
                    {product.deployment ?? "—"}
                  </Typography>
                )}
              </Cell>
              <Cell label="Product">
                <Typography variant="body2" noWrap>
                  {product.product ?? "—"}
                </Typography>
              </Cell>
              <Cell label="Created by">
                <Typography variant="body2" noWrap>
                  <UserRefLink
                    name={c.createdBy ?? c.customerContext.primaryContact ?? "—"}
                    email={c.createdByEmail}
                    userId={c.createdByUser?.id}
                  />
                </Typography>
              </Cell>
              <Cell label="Assignee">
                <Typography variant="body2" noWrap>
                  {c.assigneeIsMe ? (
                    <strong>
                      <UserRefLink
                        name={c.assignee}
                        email={c.assigneeEmail}
                        userId={c.assigneeUser?.id}
                      />
                    </strong>
                  ) : (
                    <UserRefLink
                      name={c.assignee}
                      email={c.assigneeEmail}
                      userId={c.assigneeUser?.id}
                    />
                  )}
                </Typography>
              </Cell>
              {c.relatedCase && (
                <Cell label="Related case">
                  <LinkText to={`/cases/${c.relatedCase.id}`} state={backState}>
                    {c.relatedCase.caseNumber ?? c.relatedCase.id}
                  </LinkText>
                </Cell>
              )}
              {c.parentCase && (
                <Cell label="Parent case">
                  {parentPath ? (
                    <LinkText to={parentPath} state={backState}>
                      {c.parentCase.caseNumber ?? c.parentCase.id}
                    </LinkText>
                  ) : (
                    <Tooltip title="This parent record's type could not be resolved, so it can't be opened from here.">
                      <Typography variant="body2" noWrap color="text.secondary">
                        {c.parentCase.caseNumber ?? c.parentCase.id}
                      </Typography>
                    </Tooltip>
                  )}
                </Cell>
              )}
              {c.bestCaseFixEta != null && (
                <Cell label="Best case fix ETA">
                  <Typography variant="body2" noWrap>
                    {formatDateOnlyForDisplay(c.bestCaseFixEta)}
                  </Typography>
                </Cell>
              )}
              {c.mostLikelyFixEta != null && (
                <Cell label="Most likely fix ETA">
                  <Typography variant="body2" noWrap>
                    {formatDateOnlyForDisplay(c.mostLikelyFixEta)}
                  </Typography>
                </Cell>
              )}
              {c.worstCaseFixEta != null && (
                <Cell label="Worst case fix ETA">
                  <Typography variant="body2" noWrap>
                    {formatDateOnlyForDisplay(c.worstCaseFixEta)}
                  </Typography>
                </Cell>
              )}
            </>
          )}
        </Box>
      )}

      {showDeployment && product.deploymentId && (
        <DeploymentDetailsDialog
          deployment={{
            id: product.deploymentId,
            name: product.deployment,
            // DeploymentCategory and BeDeploymentType share the same string
            // literal values. Cast so the dialog receives the right type.
            type: product.deploymentCategory as BeDeploymentType | undefined,
          }}
          onClose={() => setShowDeployment(false)}
        />
      )}
    </OverviewCard>
  );
}
