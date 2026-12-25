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

import { HTTP_STATUSES, type HttpStatus } from "./httpStatusData";

export const HTTP_CATEGORY_LABEL: Readonly<Record<number, string>> = {
  1: "1xx Informational",
  2: "2xx Success",
  3: "3xx Redirection",
  4: "4xx Client Error",
  5: "5xx Server Error",
};

export interface HttpStatusGroup {
  category: number;
  label: string;
  statuses: HttpStatus[];
}

/** Statuses whose code, name or description contains the text (any case), grouped by class. */
export function filterHttpStatuses(query: string): HttpStatusGroup[] {
  const q = query.toLowerCase();
  const filtered = q
    ? HTTP_STATUSES.filter(
        (s) =>
          s.code.toString().includes(q) ||
          s.name.toLowerCase().includes(q) ||
          s.description.toLowerCase().includes(q),
      )
    : HTTP_STATUSES;
  const groups: HttpStatusGroup[] = [];
  for (const status of filtered) {
    const category = Math.floor(status.code / 100);
    let group = groups[groups.length - 1];
    if (!group || group.category !== category) {
      group = { category, label: HTTP_CATEGORY_LABEL[category], statuses: [] };
      groups.push(group);
    }
    group.statuses.push(status);
  }
  return groups;
}
