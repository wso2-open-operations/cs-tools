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
// Deployments
// ---------------------------------------------------------------------------

export type BeDeploymentType =
  | "primary_production"
  | "staging"
  | "qa"
  | "stress"
  | "uat"
  | "development";

export interface BeDeployment {
  id: string;
  /** @deprecated The search/get response carries `project` (an id+name ref), not this
   * field — it is never populated by the backend. Kept only so any external caller
   * still typing against the old (wrong) shape doesn't break; use `project.id` instead. */
  projectId?: string;
  project?: BeEntityRef;
  name?: string;
  type?: BeDeploymentType;
  description?: string;
  createdBy?: string;
  createdOn?: string;
  updatedOn?: string;
  /**
   * Whether the deployment's products cannot reach WSO2, so its licences tell
   * them not to publish usage online. `null` when the entity service runs on
   * ServiceNow, which has no such field (and no way to set it).
   */
  airGapped?: boolean | null;
}

/** Body of `PUT /deployments/{id}/air-gapped`. */
export interface BeDeploymentAirGappedPayload {
  airGapped: boolean;
}

/** Response of `PUT /deployments/{id}/air-gapped`. */
export interface BeDeploymentAirGappedResponse {
  id: string;
  number?: string | null;
  airGapped: boolean;
  updatedOn: string;
  updatedBy: string;
}

/**
 * Detail-field update for `PATCH /deployments/{id}`. At least one field must be
 * present (BE rejects an empty body). `description: null` clears the value.
 * `active` is forbidden on this variant — use `BeDeploymentDeactivatePayload`.
 *
 * Per PR #957: the BE now accepts the string `type` enum directly, so
 * `typeKey` (the old integer) is gone.
 */
export type BeDeploymentDetailUpdatePayload = {
  name?: string;
  type?: BeDeploymentType;
  description?: string | null;
  active?: never;
} & ({ name: string } | { type: BeDeploymentType } | { description: string | null });

/** Deactivation for `PATCH /deployments/{id}`: `active` must be `false`, alone. */
export interface BeDeploymentDeactivatePayload {
  active: false;
  name?: never;
  type?: never;
  description?: never;
}

export type BeDeploymentUpdatePayload =
  | BeDeploymentDetailUpdatePayload
  | BeDeploymentDeactivatePayload;

export interface BeDeploymentUpdateResponse {
  message: string;
  deployment: {
    id: string;
    updatedOn: string;
    updatedBy: string;
  };
}

/**
 * Request body for `POST /deployments`. All four fields are required per the
 * BE contract (PR #957: `type` is the string enum, `typeKey` integer is gone).
 */
export interface BeDeploymentCreatePayload {
  projectId: string;
  name: string;
  type: BeDeploymentType;
  description: string;
}

export interface BeDeploymentCreateResponse {
  message: string;
  deployment: {
    id: string;
    projectId: string;
    name: string;
    type: BeDeploymentType;
    description: string;
    createdOn: string;
    createdBy: string;
  };
}

export interface BeDeploymentSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
  projectIds?: string[];
  deploymentTypes?: BeDeploymentType[];
}

export interface BeDeploymentSearchResponse extends BeSearchResponseBase {
  deployments: BeDeployment[];
}
