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
import type { BeIncidentDetail } from "./incidents";

// ---------------------------------------------------------------------------
// Incident specialist handoff (`POST /incidents/{id}/specialist-handoffs`).
// Reproduces the "Escalate to Special Ops" workflow: hands an in-progress
// incident (Choreo or Asgardeo only — anything else is a 409) to the
// specialist group for that service, opens a `[Runbook Task]` incident task,
// and files an internal GitHub issue. The GitHub step is best-effort: it
// never gates the ServiceNow state, so a 200 can still carry
// `githubIssueError` — always check it and surface it distinctly rather than
// reporting a clean success.
// ---------------------------------------------------------------------------

export type BeHandoffReasonCode = "no-runbook" | "runbook-not-working";

/** A sub-team's key, e.g. "choreo-runtime-team". Teams are data
 * (`GET /specialist-handoff-teams`), not a fixed list. */
export type BeHandoffEscalationTeam = string;

/** One `GET /specialist-handoff-teams` entry: `key` is sent as the handoff's
 * `escalationTeam`, `label` is shown. */
export interface BeSpecialistHandoffTeam {
  key: BeHandoffEscalationTeam;
  label: string;
}

export interface BeSpecialistHandoffTeamsResponse {
  teams: BeSpecialistHandoffTeam[];
}

export interface BeHandOffIncidentPayload {
  reasonCode: BeHandoffReasonCode;
  /** A team key from `GET /specialist-handoff-teams`; a team the incident's
   * service has no route for is ignored (the service's default team is used). */
  escalationTeam?: BeHandoffEscalationTeam;
  /** Defaults to `true` on the backend when omitted. */
  createGithubIssue?: boolean;
}

export interface BeHandoffTaskRef {
  id: string;
  number: string;
  subject: string;
}

export interface BeHandoffGithubIssueRef {
  url: string;
  number: number;
  repo: string;
}

export interface BeIncidentHandoffResult {
  assignmentGroup: BeEntityRef;
  previousAssignmentGroup: BeEntityRef | null;
  reasonCode: BeHandoffReasonCode | string;
  reasonDescription: string;
  escalationTeam: BeHandoffEscalationTeam | string | null;
  task: BeHandoffTaskRef;
  githubIssue: BeHandoffGithubIssueRef | null;
  /**
   * Non-null when the ServiceNow state committed successfully but the
   * internal GitHub issue could not be created (e.g. `"GitHub issue creation
   * failed (401)"`). The handoff itself still succeeded — never treat this
   * response as a failure — but the receiving specialist team's GitHub
   * intake was missed, so this must be surfaced distinctly, not silently
   * swallowed.
   */
  githubIssueError: string | null;
  incident: BeIncidentDetail;
}

/** `POST /incidents/{id}/specialist-handoffs` response. */
export interface BeHandOffIncidentResponse {
  message: string;
  handoff: BeIncidentHandoffResult;
}

/**
 * Summary of a specialist handoff, embedded on `GET /incidents/{id}` as
 * `specialistHandoff` (`null` when the incident was never handed off — either
 * through this API or the ServiceNow UI button; the read side derives it from
 * the incident's own journal/assignment-group state either way).
 */
export interface BeSpecialistHandoffSummary {
  reasonCode: BeHandoffReasonCode | string;
  reasonDescription: string;
  escalationTeam: BeHandoffEscalationTeam | string | null;
  handedOffAt: string;
  handedOffBy: string;
  assignmentGroup: BeEntityRef;
  task: {
    id?: string;
    number: string;
    subject: string;
    state?: string | null;
    stateLabel?: string | null;
  };
  githubIssueUrl: string | null;
  /**
   * Whether this incident's product files a GitHub issue on a handoff at all:
   * `true` only for a product with a repository (Choreo, Asgardeo). A missing
   * issue is flagged only then.
   */
  githubIssueExpected?: boolean;
}
