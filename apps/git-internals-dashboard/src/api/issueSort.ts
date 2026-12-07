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

// The items read's `sort`/`order` values, as in the CSM Product Dashboard API.
export type IssueSortField =
  | "slaPercentage"
  | "acknowledgementPercentage"
  | "resolutionPercentage"
  | "created"
  | "updated";
export type IssueSortOrder = "asc" | "desc";

const ISSUE_SORT_FIELDS: readonly IssueSortField[] = [
  "slaPercentage",
  "acknowledgementPercentage",
  "resolutionPercentage",
  "created",
  "updated",
];

export const DEFAULT_ISSUE_SORT: { field: IssueSortField; order: IssueSortOrder } = {
  field: "resolutionPercentage",
  order: "desc",
};

/** Maps an unknown or legacy URL `sort` value to the default field instead of sending it to the API. */
export function parseIssueSortField(value: string | null): IssueSortField {
  return value != null && (ISSUE_SORT_FIELDS as readonly string[]).includes(value)
    ? (value as IssueSortField)
    : DEFAULT_ISSUE_SORT.field;
}

/** Maps an unknown URL `order` value to the default direction instead of sending it to the API. */
export function parseIssueSortOrder(value: string | null): IssueSortOrder {
  return value === "asc" || value === "desc" ? value : DEFAULT_ISSUE_SORT.order;
}
