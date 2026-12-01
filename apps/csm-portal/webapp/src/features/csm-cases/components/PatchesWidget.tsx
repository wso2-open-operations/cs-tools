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

import { Box, Card, Typography } from "@wso2/oxygen-ui";
import { Package } from "@wso2/oxygen-ui-icons-react";
import type { JSX } from "react";
import { useCaseProductWorkItems } from "@features/csm-cases/api/useCaseProductWorkItems";

interface PatchesWidgetProps {
  /** UUID of the case whose patches are listed. */
  caseId: string;
}

/**
 * Placeholder for the case's patches (not available yet: no data, actions or
 * refresh). It follows the product discussions feature's visibility exactly: with
 * git internals off the product-discussions route answers 404 (the hook yields
 * `null`) and a 403 means not an internal caller, so in both cases nothing is
 * rendered, and nothing renders until the query has answered. It reads the same query as `ProductDiscussionsWidget`, so it adds no
 * request.
 */
export function PatchesWidget({ caseId }: PatchesWidgetProps): JSX.Element | null {
  const { data, isPending, isError, error } = useCaseProductWorkItems(caseId);

  if (isPending) return null;
  if (data === null) return null;
  if (isError && (error as { status?: number } | null)?.status === 403) return null;

  return (
    <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
        <Package size={16} />
        <Typography variant="subtitle2">Patches</Typography>
      </Box>
      <Typography variant="body2" color="text.secondary">
        Patches are not available yet.
      </Typography>
    </Card>
  );
}

export default PatchesWidget;
