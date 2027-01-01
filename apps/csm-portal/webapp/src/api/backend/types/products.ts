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

import type { BeEntityRef } from "./cases";
import type { BePagination, BeSearchResponseBase } from "./shared";

// ---------------------------------------------------------------------------
// Products + product versions
// ---------------------------------------------------------------------------

export type BeProductClass = "software" | "service" | "internal_app";

export type BeProductSupportStatus =
  | "available"
  | "extended"
  | "deprecated"
  | "discontinued";

export interface BeProduct {
  id: string;
  name?: string;
  class?: BeProductClass;
  createdAt?: string;
  updatedAt?: string;
}

export interface BeProductSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
}

export interface BeProductSearchResponse extends BeSearchResponseBase {
  products: BeProduct[];
}

export interface BeProductVersion {
  id: string;
  productId?: string;
  version?: string;
  currentSupportStatus?: BeProductSupportStatus;
  releaseDate?: string;
  supportEolDate?: string;
  earliestPossibleSupportEolDate?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface BeProductVersionSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
}

export interface BeProductVersionSearchResponse extends BeSearchResponseBase {
  productVersions: BeProductVersion[];
}

/**
 * `POST /deployed-products/projects/search` — resolves which projects are
 * running a given product version, for the EOL/product-version announcement
 * flow's audience. The result already excludes Restricted/Suspended projects
 * and Cloud Support/Cloud Evaluation Support subscriptions unconditionally
 * (see entity-service's own doc comment on this endpoint) — there is
 * deliberately no exclude filter on this payload for the caller to set.
 */
export interface BeProjectsByProductVersionSearchPayload {
  pagination?: BePagination;
  productId: string;
  productVersionId: string;
}

export interface BeProjectsByProductVersionSearchResponse extends BeSearchResponseBase {
  projects: BeEntityRef[];
}
