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

import type { BePagination } from "./shared";

// ---------------------------------------------------------------------------
// Product vulnerabilities (managed-cloud; ServiceNow data source only)
// ---------------------------------------------------------------------------

/** Priority enum for product vulnerabilities. */
export type BeVulnerabilityPriority =
  | "info"
  | "low"
  | "medium"
  | "high"
  | "critical"
  | "unknown";

/**
 * Single product vulnerability as returned by both the search list and the
 * `GET /products/vulnerabilities/{id}` detail endpoint.
 */
export interface BeProductVulnerabilityView {
  id: string;
  cveId?: string;
  vulnerabilityId?: string;
  /** Priority label from the upstream (e.g. "High", "Critical"). */
  priority?: string;
  productName?: string | null;
  productVersion?: string | null;
  componentName?: string;
  version?: string;
  type?: string;
  componentType?: string | null;
  updateLevel?: string | null;
  useCase?: string | null;
  justification?: string | null;
  resolution?: string | null;
}

export interface BeSearchProductVulnerabilitiesFilters {
  searchQuery?: string;
  priority?: BeVulnerabilityPriority;
  productName?: string;
  productVersion?: string;
}

export interface BeSearchProductVulnerabilitiesPayload {
  filters?: BeSearchProductVulnerabilitiesFilters;
  pagination?: BePagination;
}

/** Note: the vulnerabilities search response carries no `hasMore`. */
export interface BeSearchProductVulnerabilitiesResponse {
  productVulnerabilities: BeProductVulnerabilityView[];
  total: number;
  limit: number;
  offset: number;
}

/**
 * Generic `{id, label}` pair entity-service uses for reference/choice-list
 * metadata (e.g. `GetVulnerabilityMeta`'s severities). `id` here is a
 * string-encoded integer (the upstream's own severity id scheme), not a
 * `BeVulnerabilityPriority` enum value — see `vulnerabilityMetaToPriority`
 * in `csm-security-center/utils/vulnerabilities.ts` for the mapping.
 */
export interface BeChoiceListItem {
  id: string;
  label: string;
}

/** Response of `GET /products/vulnerabilities/meta`. */
export interface BeVulnerabilityMetaResponse {
  severities: BeChoiceListItem[];
  /** Distinct products with their distinct versions; names and versions are
   *  the exact stored strings, sorted, so they match the search's exact
   *  `productName` / `productVersion` filters. `versions` may be empty. */
  products?: BeVulnerabilityMetaProduct[];
}

export interface BeVulnerabilityMetaProduct {
  name: string;
  versions: string[];
}
