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
// Deployed products (deployment ↔ product link)
// ---------------------------------------------------------------------------

/** Product version as embedded in a deployed-product record. */
export interface BeDeployedProductVersion {
  id: string;
  name: string;
  releasedDate?: string | null;
  supportEoLDate?: string | null;
}

/** A single update-level entry in a deployed product's update history. */
export interface BeProductUpdate {
  updateLevel: number;
  date: string;
  details?: string | null;
}

export interface BeDeployedProduct {
  id: string;
  deployment?: BeEntityRef;
  product?: BeEntityRef;
  version?: BeDeployedProductVersion | null;
  // SN-only sizing fields; the entity service returns them as numbers (and
  // always null for the Postgres data source).
  cores?: number | null;
  tps?: number | null;
  category?: string | null;
  /** Update-level history for this deployed product, oldest/newest order as
   * returned by the BE. Absent when the BE omits the field entirely. */
  updates?: BeProductUpdate[];
  createdOn?: string;
  updatedOn?: string;
}

export interface BeDeployedProductSearchPayload {
  pagination?: BePagination;
  /**
   * Restricts results to deployed products in one of these opaque category
   * codes (e.g. "pdp"). Optional, combines with (does not replace) the
   * deployment scoping the BFF injects server-side; omit for unfiltered
   * results.
   */
  productCategories?: string[];
}

export interface BeDeployedProductSearchResponse extends BeSearchResponseBase {
  deployedProducts: BeDeployedProduct[];
}

/**
 * Request body for `POST /deployments/{id}/products`. `versionId` is left out
 * for an internal_app product. Sizing fields are optional.
 */
export interface BeDeployedProductCreatePayload {
  projectId: string;
  productId: string;
  versionId?: string;
  cores?: number;
  tps?: number;
  description?: string;
  /**
   * Opaque category code ("pdp" | "ms" | "ps" | "cl" | "pc", case-insensitive
   * on write). Postgres-only -- never mirrored to ServiceNow. Omit to leave
   * it unset.
   */
  category?: string;
}

export interface BeDeployedProductCreateResponse {
  message?: string;
  deployedProduct?: {
    id: string;
    createdOn: string;
    createdBy: string;
  };
}

/**
 * Detail-field update for `PATCH /deployments/{deploymentId}/products/{productId}`.
 * At least one field required. All fields nullable (clears the value).
 * `active` is forbidden on this variant -- use `BeDeployedProductDeactivatePayload`.
 */
export interface BeDeployedProductDetailUpdatePayload {
  cores?: number | null;
  tps?: number | null;
  description?: string | null;
  /**
   * Whole-array replace: to add/edit/delete one update-history entry, read
   * the current full array (`BeDeployedProduct.updates`), mutate it
   * client-side, and send the complete resulting array back. There is no
   * per-entry endpoint.
   */
  updates?: BeProductUpdate[] | null;
  /**
   * Opaque category code ("pdp" | "ms" | "ps" | "cl" | "pc", case-insensitive
   * on write) -- unlike every other field on this payload, this one is
   * set-only: the BE has no way to clear it back to unset once set (the
   * underlying column is COALESCEd, not overwritten, on this field), so
   * `null` is not an accepted value here. Omit to leave it unchanged.
   */
  category?: string;
  active?: never;
}

/** Deactivation variant: `active` must be `false`, alone. */
export interface BeDeployedProductDeactivatePayload {
  active: false;
  cores?: never;
  tps?: never;
  description?: never;
  updates?: never;
}

export type BeDeployedProductUpdatePayload =
  | BeDeployedProductDetailUpdatePayload
  | BeDeployedProductDeactivatePayload;

export interface BeDeployedProductUpdateResponse {
  message?: string;
  deployedProduct?: {
    id: string;
    updatedOn: string;
    updatedBy: string;
  };
}
