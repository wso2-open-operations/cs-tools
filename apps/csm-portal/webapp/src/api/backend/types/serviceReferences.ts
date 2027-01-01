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
import type { BePagination } from "./shared";

export interface BeItService {
  id: string;
  name?: string | null;
  class?: string | null;
  businessCriticality?: string | null;
  serviceClassification?: string | null;
  supportGroup?: BeEntityRef | null;
}

export interface BeItServiceSearchPayload {
  /** `ids` narrows to those services. Absent or empty means no id filter (the
   * whole catalogue), so callers must not send an empty list. Max 200. */
  filters?: { searchQuery?: string; ids?: string[] };
  pagination: BePagination;
}

export interface BeItServiceSearchResponse {
  services: BeItService[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeServiceOffering {
  id: string;
  name: string;
  service?: BeEntityRef | null;
}

export interface BeServiceOfferingSearchPayload {
  /** Narrow to offerings under a specific service (its portal UUID). */
  filters?: { serviceIds?: string[]; searchQuery?: string };
  pagination: BePagination;
}

export interface BeServiceOfferingSearchResponse {
  serviceOfferings: BeServiceOffering[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeConfigurationItem {
  id: string;
  name?: string | null;
  description?: string | null;
  class?: string | null;
}

export interface BeConfigurationItemSearchPayload {
  filters?: { searchQuery?: string };
  pagination: BePagination;
}

export interface BeConfigurationItemSearchResponse {
  configurationItems: BeConfigurationItem[];
  total: number;
  limit: number;
  offset: number;
}
