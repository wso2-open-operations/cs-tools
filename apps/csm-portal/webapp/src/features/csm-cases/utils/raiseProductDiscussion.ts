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

import { PRIORITY_P0, PRIORITY_P1, PRIORITY_P2, PRIORITY_P3 } from "@features/csm-cases/utils/githubIssueOptions";
import type { RaiseProductDiscussionDialogProps } from "@features/csm-cases/components/RaiseProductDiscussionDialog";
import type {
  ProductDiscussionDetail,
  ProductDiscussionSummary,
} from "@features/csm-cases/types/productWorkItems";

// Legacy gate (git internals off): git issues may only be raised while the case is in a state SN's own
// gate allows — CaseGithubIssueUtils.isCaseActionable's ALLOWED_CASE_STATES
// ('1', '10', '1002', '1003', '1006': Open, Work in progress, [a legacy SN
// state id with no CSM-side equivalent], Waiting on WSO2, Reopened).
// Notably this does NOT include Awaiting info — anything outside this
// list (Awaiting info, Solution proposed, Closed) blocks the action.
// `caseDetail.state` is the normalized label (see `uiStateFromBe`) — this
// must match the real `CaseState` values (there is no "waiting_on_client"
// state).
export const GIT_ISSUE_ALLOWED_STATES: readonly string[] = [
  "open",
  "work_in_progress",
  "waiting_on_wso2",
  "reopened",
];

/** GitHub priority label values of the raise dialog (CreateGithubIssueDialog's priority
 * options), keyed by the P-number a discussion's `priority` carries. */
const PRIORITY_LABEL_BY_P: Record<string, string> = {
  P0: PRIORITY_P0,
  P1: PRIORITY_P1,
  P2: PRIORITY_P2,
  P3: PRIORITY_P3,
};

/** What to prefill when raising a follow-up to a (closed) discussion: a Discussion titled
 * "Follow-up: <title>", the same priority when it has a matching option, and the original
 * discussion as a related internal issue. */
export function followUpInitialValues(
  item: ProductDiscussionSummary | ProductDiscussionDetail,
): NonNullable<RaiseProductDiscussionDialogProps["initialValues"]> {
  const p = item.priority?.trim().toUpperCase() ?? "";
  return {
    issueTypeLabel: "Type/Discussion",
    title: `Follow-up: ${item.title}`,
    priorityLevel: PRIORITY_LABEL_BY_P[p],
    relatedInternalIssues: [
      {
        owner: item.github.owner,
        repository: item.github.repository,
        issueNumber: item.github.issueNumber,
        title: item.title,
        htmlUrl: item.github.htmlUrl ?? undefined,
      },
    ],
  };
}

/** Why a product discussion cannot be raised on this case, or null. Mirrors the action bar.
 * With `opts.gitInternals` the gate is Work in progress + Ongoing; otherwise it is the
 * legacy GIT_ISSUE_ALLOWED_STATES list. */
export function raiseProductDiscussionDisabledReason(
  caseDetail: { state?: string | null; workState?: string | null },
  opts?: { gitInternals?: boolean },
): string | null {
  if (caseDetail.state === "closed") return "This case is closed — it's read-only.";
  // With git internals on, a discussion can only be opened while the case is
  // Work in progress and the work is Ongoing (same gate as public comments).
  if (opts?.gitInternals) {
    if (caseDetail.state !== "work_in_progress" || caseDetail.workState !== "ongoing") {
      return "Product discussions can only be opened while the case is Work in progress (Ongoing).";
    }
    return null;
  }
  if (!GIT_ISSUE_ALLOWED_STATES.includes(caseDetail.state ?? "")) {
    return "Git issues can only be raised while the case is Open, Work in progress, Waiting on WSO2, or Reopened.";
  }
  return null;
}
