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

import { Box, Link, Skeleton, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import OverviewCard, {
  OverviewCell as Cell,
  OverviewLink as LinkText,
} from "@features/csm-cases/components/OverviewCard";
import OriginatingCaseIcon from "@features/csm-cases/components/OriginatingCaseIcon";
import type { ProductDiscussionContent, ProductDiscussionDetail } from "@features/csm-cases/types/productWorkItems";
import {
  creatorOf,
  gitIssueUrl,
  splitProductLabel,
} from "@features/csm-cases/utils/productDiscussionInfo";
import { productDiscussionStatusLabel } from "@features/csm-cases/utils/productWorkItems";
import { formatAbsoluteForUser } from "@utils/dateTime";

const DASH = "—";

function text(value: string | null | undefined): string {
  return value?.trim() ? value : DASH;
}

interface ProductDiscussionOverviewProps {
  item: ProductDiscussionDetail;
  /** Router state for the linked case's own Back button: it returns here. */
  caseLinkState: unknown;
  /** The GitHub content (Product / Version / Update level come from its `issueInfo`). */
  content?: ProductDiscussionContent;
  /** True while the content has not loaded yet: those three cells show a placeholder. */
  contentLoading?: boolean;
}

/**
 * The product discussion's facts band, the same collapsible Overview card as the
 * case page's. Every value comes from untrusted GitHub text or the backend and
 * is rendered as plain text; a missing value shows a dash. The product facts come from
 * the GitHub content: a placeholder while it loads, a dash when it could not be loaded.
 */
export default function ProductDiscussionOverview({
  item,
  caseLinkState,
  content,
  contentLoading = false,
}: ProductDiscussionOverviewProps): JSX.Element {
  const [collapsed, setCollapsed] = useState(false);
  const info = content?.issueInfo;
  const { product, version } = splitProductLabel(info?.product);
  const issueName = `${item.github.owner}/${item.github.repository}#${item.github.issueNumber}`;
  const issueUrl = gitIssueUrl(item.github);
  const createdBy = creatorOf({ openedByEmail: item.openedByEmail, issueInfo: info });
  // Every active link, originating first; an older backend sends only `case`.
  const linkedCases: { id: string; number: string; originating: boolean }[] =
    item.linkedCases && item.linkedCases.length > 0
      ? [...item.linkedCases].sort((a, b) => Number(b.originating) - Number(a.originating))
      : item.case
        ? [{ ...item.case, originating: item.linkSource === "CREATION" }]
        : [];
  const collapsedSummary = [
    `${item.github.repository}#${item.github.issueNumber}`,
    product,
    productDiscussionStatusLabel(item),
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <OverviewCard
      collapsed={collapsed}
      onToggleCollapsed={() => setCollapsed((v) => !v)}
      collapsedSummary={collapsedSummary}
      toggleLabel={collapsed ? "Show product discussion details" : "Hide product discussion details"}
    >
      {!collapsed && (
        <Box
          sx={{
            px: 2,
            pb: 2,
            pt: 0.5,
            borderTop: 1,
            borderColor: "divider",
            display: "grid",
            gridTemplateColumns: {
              xs: "repeat(2, minmax(0, 1fr))",
              md: "repeat(4, minmax(0, 1fr))",
            },
            gap: 2,
          }}
        >
          <Cell label="Product">
            {contentLoading ? (
              <Skeleton variant="text" width="60%" data-testid="overview-content-placeholder" />
            ) : (
              <Typography variant="body2" noWrap>
                {text(product)}
              </Typography>
            )}
          </Cell>
          <Cell label="Product version">
            {contentLoading ? (
              <Skeleton variant="text" width="60%" data-testid="overview-content-placeholder" />
            ) : (
              <Typography variant="body2" noWrap>
                {text(version)}
              </Typography>
            )}
          </Cell>
          <Cell label="Update level">
            {contentLoading ? (
              <Skeleton variant="text" width="60%" data-testid="overview-content-placeholder" />
            ) : (
              <Typography variant="body2" noWrap>
                {text(info?.updateLevel)}
              </Typography>
            )}
          </Cell>
          <Cell label="Git Issue">
            {issueUrl ? (
              <Link
                href={issueUrl}
                target="_blank"
                rel="noopener noreferrer"
                variant="body2"
                noWrap
                sx={{ display: "block" }}
                aria-label={`Git issue ${issueName} on GitHub`}
              >
                {issueName}
              </Link>
            ) : (
              <Typography variant="body2" noWrap>
                {issueName}
              </Typography>
            )}
          </Cell>
          <Cell label="Created by">
            {contentLoading && !createdBy ? (
              <Skeleton variant="text" width="60%" data-testid="overview-content-placeholder" />
            ) : (
              <Typography variant="body2" noWrap>
                {text(createdBy)}
              </Typography>
            )}
          </Cell>
          <Cell label="Created on">
            <Typography variant="body2" noWrap>
              {formatAbsoluteForUser(item.createdOn) ?? DASH}
            </Typography>
          </Cell>
          <Cell label={`Linked cases (${linkedCases.length})`}>
            {linkedCases.length > 0 ? (
              <Box sx={{ display: "flex", flexWrap: "wrap", alignItems: "center", columnGap: 1.5, rowGap: 0.5 }}>
                {linkedCases.map((c) => (
                  <Box key={c.id} sx={{ display: "inline-flex", alignItems: "center", gap: 0.5 }}>
                    <LinkText to={`/cases/${c.id}`} state={caseLinkState}>
                      {c.number}
                    </LinkText>
                    {c.originating && <OriginatingCaseIcon />}
                  </Box>
                ))}
              </Box>
            ) : (
              <Typography variant="body2" noWrap>
                {DASH}
              </Typography>
            )}
          </Cell>
          <Cell label="Last synced">
            <Typography variant="body2" noWrap>
              {formatAbsoluteForUser(item.lastSyncedOn) ?? DASH}
            </Typography>
          </Cell>
        </Box>
      )}
    </OverviewCard>
  );
}
