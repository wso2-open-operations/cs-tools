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

/** One namespace a registry token can access. */
export interface RegistryTokenPermission {
  namespace: string;
}

/**
 * One registry token as `GET /projects/{id}/registry-tokens` returns it.
 * Never carries a secret. `tokenType` is a plain string on purpose: the
 * registry service may send values this portal has never seen, and they are
 * shown as-is.
 */
export interface RegistryToken {
  id?: number;
  name: string;
  displayName?: string;
  /** ISO timestamp, as the registry service reports it. */
  creationTime?: string;
  tokenType?: string;
  createdFor?: string;
  createdBy?: string;
  /** Unix seconds; -1, 0 or absent means the token never expires. */
  expiresAt?: number;
  disable: boolean;
  /** Validity period in days. */
  duration: number;
  permissions: RegistryTokenPermission[];
}

export interface RegistryTokensResponse {
  tokens: RegistryToken[];
  total: number;
}

/** Derived on the client, never sent by the backend. */
export type RegistryTokenStatus = "Active" | "Expired" | "Disabled";
