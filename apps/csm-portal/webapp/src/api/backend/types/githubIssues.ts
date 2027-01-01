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
// GitHub issue creation from a case — `POST /cases/{id}/github-issues`
// (ServiceNow data source only; the BFF forwards the body opaquely to the
// entity service, which validates and routes it to the SN scoped app).
// ---------------------------------------------------------------------------

/**
 * Why the issue is being filed. Selects the label set applied on the GitHub
 * issue and collapses the three legacy "open git issue" flows into one:
 * `default` (Open Git Issue), `migration` (Open Migration Git Issue),
 * `rd_ticket` (Open R&D ticket).
 */
export type BeCaseGithubIssueReason = "default" | "migration" | "rd_ticket";

/** Explicit owner/repo, overriding the product-based routing lookup on the SN side. */
export interface BeCaseGithubIssueRepoOverride {
  owner: string;
  repo: string;
}

/** `POST /cases/{id}/github-issues` request body. */
export interface BeCreateCaseGithubIssuePayload {
  reason: BeCaseGithubIssueReason;
  title: string;
  description: string;
  /** Explicit target repo; when omitted, the SN side routes by the case's product unit. */
  repoOverride?: BeCaseGithubIssueRepoOverride;
  /** Product update level, appended to the issue body. */
  updateLevel?: string;
  /** Link to a related public-facing GitHub issue, appended to the issue body. */
  publicIssueUrl?: string;
  /** When true: adds a `regression` label and tags the case as a regression. */
  regression?: boolean;
  /** When true: appends "Hotfix Required : Yes" to the issue body. */
  hotFixRequired?: boolean;
  /** Issue-type label to apply on GitHub: "Type/Patch", "Type/Discussion" or "Type/Feature". */
  issueTypeLabel?: string;
  /** Priority label for Discussion: Priority/Immediate(P0), Priority/High(P1), Priority/Medium(P2) or Priority/Low(P3). */
  priorityLevel?: string;
  /** Why the issue is P0, P1 or P2 (free text). Written to the issue body. */
  priorityJustification?: string;
  /** Steps to reproduce, written to the issue body. */
  reproducingSteps?: string;
  /** Why a hotfix is required (one of the dialog's fixed options). Sent only with hotFixRequired. */
  hotFixReason?: string;
  /** Related internal issue links or numbers, written to the issue body. */
  relatedInternalIssues?: string;
  /** Project onboarding status is In-Progress. Adds Affected/Onboarding. */
  onboardingInProgress?: boolean;
  /** Feature Request: business use case, written to the issue body. */
  businessUseCase?: string;
  /** Feature Request: related Git issue links or numbers, written to the issue body. */
  relatedGitIssues?: string;
}

/** `POST /cases/{id}/github-issues` response. */
export interface BeCreateCaseGithubIssueResponse {
  message?: string;
  issue?: {
    /** URL of the created GitHub issue. */
    url: string;
    /** GitHub issue number. */
    number: number;
    /** Repo the issue was created in. */
    repo: string;
  };
  /** Present only with GIT_INTERNALS_ENABLED=true. */
  kind?: "PRODUCT_DISCUSSION" | "UNTRACKED_PATCH";
  /** The registered product discussion; null for an untracked patch. Present only with GIT_INTERNALS_ENABLED=true. */
  workItem?: { id: string; number: string } | null;
}

/** `GET /products/github-repo` — the repository an issue for this product is filed in. */
export interface BeProductRepoMapping {
  productName: string;
  abbreviation?: string;
  owner: string;
  repository: string;
  githubLabel: string;
}

/**
 * `GET /announcements/audience/excluded-project-keys` response: the
 * read-only, backend-configured denylist of project keys that never receive
 * an "All customer projects" customer announcement (see
 * CSM_ANNOUNCEMENT_EXCLUDED_PROJECT_KEYS). Never null, even when nothing is
 * configured — always a real (possibly empty) array.
 */
export interface BeExcludedProjectKeysResponse {
  excludedProjectKeys: string[];
}
