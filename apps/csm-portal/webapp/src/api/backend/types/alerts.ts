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

/** `GET /alerts/{id}` response. Backs an alert reference embedded in an
 * incident's work notes/comments (see `snLinkRegistry`). */
export interface BeAlertDetail {
  id?: string;
  number?: string;
  environment?: string;
  metricName?: string;
  source?: string;
  category?: string;
  severity?: string;
  /** Opaque, free-form text — may be JSON; render with a parse-and-fall-back. */
  description?: string;
  /** ID of the linked incident, if any. */
  incidentId?: string;
  /** ID of the linked service, if any. */
  serviceId?: string;
  createdOn?: string;
}

/** `GET /smart-alerts/{id}` response. Backs a smart-alert reference embedded
 * in an incident's work notes/comments (see `snLinkRegistry`). */
export interface BeSmartAlertDetail {
  id?: string;
  /** ID of the linked alert, if any. */
  alertId?: string;
  /** Opaque identifier assigned by the originating alert source. */
  sourceAlertId?: string;
  alertStatus?: string;
  windowStatus?: string;
  severity?: string;
  urgency?: string;
  impact?: string;
  category?: string;
  source?: string;
  environment?: string;
  resourceName?: string;
  shortDescription?: string;
  /** Opaque, free-form text — may be JSON; render with a parse-and-fall-back. */
  details?: string;
  monitorUrl?: string;
  firedAt?: string;
  receivedAt?: string;
  fireCount?: number;
  /** ID of the linked incident, if any. */
  incidentId?: string;
}
