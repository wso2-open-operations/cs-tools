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

// ---------------------------------------------------------------------------
// SRE alerts (`/sre-alerts/*`): the alerts stored in entity-service's own alert
// table, each with a UUID `id` and a human number (`ALT000000042`). Not the
// ServiceNow incident_alert behind `/alerts/{id}`.
// ---------------------------------------------------------------------------

export type BeSreAlertTier = "priority" | "standard";

export type BeSreAlertIncidentFilter = "all" | "linked" | "unlinked";

export type BeSreAlertSortField = "receivedOn" | "number" | "severity" | "environment" | "service";

export interface BeSreAlertSearchPayload {
  filters?: {
    searchQuery?: string;
    environments?: string[];
    services?: string[];
    severities?: string[];
    sources?: string[];
    tiers?: BeSreAlertTier[];
    incident?: BeSreAlertIncidentFilter;
    /** UUID: only the alerts of this incident. */
    incidentId?: string;
    /** RFC3339, inclusive. */
    receivedFrom?: string;
    /** RFC3339, exclusive. */
    receivedTo?: string;
  };
  sortBy?: { field: BeSreAlertSortField; order: "asc" | "desc" };
  pagination?: { offset: number; limit: number };
}

/** One alert as the list returns it. Source, service, environment and metric name are "" (never null) when unset. */
export interface BeSreAlert {
  id: string;
  number: string;
  source: string;
  service: string;
  environment: string;
  metricName: string;
  /** Null when the source sent none. */
  severity: string | null;
  /** Null when the source sent none. */
  category: string | null;
  tier: BeSreAlertTier;
  receivedOn: string;
  createdOn: string;
  /** The incident the alert was grouped into; null when it isn't linked to one. */
  incident: BeSreAlertIncident | null;
}

/** The incident an SRE alert is linked to (the alert's incident_id), as the alert endpoints embed it. */
export interface BeSreAlertIncident {
  id: string;
  number: string;
  subject: string;
  /** Incident state enum text, e.g. NEW, IN_PROGRESS, RESOLVED, CLOSED, CANCELED. */
  state: string;
  priority: string | null;
  impact: string;
  urgency: string;
  openedOn: string | null;
}

/** A field an SRE alert's payload did not carry, and the default its source's transform used instead. */
export interface BeSreAlertDefaultedField {
  field: "service" | "metric_name" | "severity" | "category" | "environment";
  value: string;
}

export interface BeSreAlertDetail extends BeSreAlert {
  /** The source's own id for the alert, shared by its repeats; null when the source sent none. */
  alertIdentifier: string | null;
  /** The key the alert's queue message was stored under: the gateway's request id, else <queue>/<message id>. Null on alerts stored before it was kept. */
  deliveryId: string | null;
  /** The fields the payload did not carry and the default used for each, in the order filled; empty when it carried them all. */
  defaultedFields: BeSreAlertDefaultedField[];
  /** The source's request body as text, kept on every alert of a message; null when no body was stored. */
  rawBody: string | null;
}

export interface BeSreAlertSearchResponse {
  alerts: BeSreAlert[];
  total: number;
  offset: number;
  limit: number;
}

/**
 * Why an incident's deployment panel lists alerts or not: `listed` (its first alert names a deployment; the list may
 * still be empty), `no_alerts` (no alert is linked), `no_deployment` (the first alert has a blank service or
 * environment) or `default_service` (the incident is on the default service, so its service name is no deployment).
 */
export type BeDeploymentAlertsStatus = "listed" | "no_alerts" | "no_deployment" | "default_service";

/** `GET /incidents/{id}/deployment-alerts`: other alerts from the same deployment around the incident's first alert. */
export interface BeIncidentDeploymentAlerts {
  status: BeDeploymentAlertsStatus;
  /** The deployment's service, lower case and trimmed; empty unless `status` is `listed`. */
  service: string;
  /** The deployment's environment, lower case and trimmed; empty unless `status` is `listed`. */
  environment: string;
  windowStart: string | null;
  windowEnd: string | null;
  /** Oldest first, at most 100; never the incident's own alerts. */
  alerts: BeSreAlert[];
  /** Every match; can exceed `alerts.length`. */
  total: number;
}

/** One alert a smart incident's root cause names as its evidence. */
export interface BeSmartEvidenceAlert {
  alertId: string;
  alertNumber: string;
}

/** A root cause of a smart incident, ranked by the AI analysis (1 = most likely). */
export interface BeSmartRootCause {
  rank: number;
  description: string;
  /** 0-100. */
  confidenceScore: number;
  evidence: BeSmartEvidenceAlert[];
}

/** An alert grouped into a smart incident, with the per-alert incident it raised (if any). */
export interface BeSmartIncidentMember {
  alertId: string;
  alertNumber: string;
  source: string;
  metricName: string;
  severity: string;
  receivedOn: string | null;
  incidentId?: string;
  incidentNumber?: string;
  incidentState?: string;
}

/** The smart incident side of an incident: what the AI grouped and why. */
export interface BeSmartIncidentDetail {
  title: string;
  summary: string;
  reasoning: string;
  aiGenerated: boolean;
  /** True for the group of alerts the analysis could not place under a root cause. */
  leftover: boolean;
  mode: string;
  analysisStatus: string;
  service: string;
  environment: string;
  windowStart: string;
  windowEnd: string;
  rootCauses: BeSmartRootCause[];
  members: BeSmartIncidentMember[];
}

/** A smart incident an incident's alerts were grouped into. */
export interface BeSmartIncidentRef {
  incidentId: string;
  number: string;
  subject: string;
  state: string;
}

/**
 * `GET /incidents/{id}/smart-incident`: `smartIncident` is set when the incident is a smart incident; `partOf` lists
 * the smart incidents that grouped this incident's alerts (resolving one resolves this incident too).
 */
export interface BeIncidentSmartIncident {
  incidentId: string;
  smartIncident: BeSmartIncidentDetail | null;
  partOf: BeSmartIncidentRef[] | null;
}

/** Distinct filter values of the alerts received in the last 30 days. */
export interface BeSreAlertFacets {
  environments: string[];
  services: string[];
  severities: string[];
  sources: string[];
}
