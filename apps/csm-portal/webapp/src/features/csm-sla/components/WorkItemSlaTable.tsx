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

import type { JSX } from "react";
import { useGetWorkItemSlas } from "@features/csm-sla/api/useGetWorkItemSlas";
import { WorkItemSlaCard } from "@features/csm-sla/components/WorkItemSlaCard";

interface WorkItemSlaTableProps {
  workItemId: string;
  /** Noun used in the empty and error copy, e.g. "case" or "incident". */
  workItemLabel: string;
}

/**
 * Table of a work item's SLA records (a case or an incident), shown on the SLA
 * tab of its detail page. Only ever mounted while the SLA tab is active, so
 * the fetch runs as soon as this component renders.
 */
export function WorkItemSlaTable({
  workItemId,
  workItemLabel,
}: WorkItemSlaTableProps): JSX.Element {
  const { data, isLoading, isError, isFetching, dataUpdatedAt, refetch } =
    useGetWorkItemSlas(workItemId);
  const slas = data?.slas ?? [];
  return (
    <WorkItemSlaCard
      slas={slas}
      count={data?.count ?? slas.length}
      isLoading={isLoading}
      isError={isError}
      isFetching={isFetching}
      dataUpdatedAt={dataUpdatedAt}
      onRefresh={() => void refetch()}
      workItemLabel={workItemLabel}
    />
  );
}

export default WorkItemSlaTable;
