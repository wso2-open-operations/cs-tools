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

import { useState, type JSX } from "react";
import { BackendApiError } from "@api/backend/client";
import type { BeCreateCaseGithubIssueResponse } from "@api/backend/types";
import { isGitInternalsEnabled } from "@config/gitInternalsConfig";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useCaseProductWorkItems } from "@features/csm-cases/api/useCaseProductWorkItems";
import { useAddCaseTag } from "@features/csm-cases/api/useCaseTags";
import { usePostCaseGithubIssue } from "@features/csm-cases/api/useCsmCaseGithubIssue";
import { useGetCsmCaseDetail } from "@features/csm-cases/api/useGetCsmCaseDetail";
import {
  CreateGithubIssueDialog,
  type CreateGithubIssueDialogProps,
} from "@features/csm-cases/components/CreateGithubIssueDialog";
import { useOpenIdempotencyKey } from "@features/csm-cases/hooks/useOpenIdempotencyKey";
import { isMigrationEngagement } from "@features/csm-cases/utils/caseUpdateRequests";
import { githubIssueCaseTags } from "@features/csm-cases/utils/githubIssueCaseTags";
import { useGetProject } from "@features/csm-projects/api/useGetProject";
import { isCloudSupportSubscription } from "@features/csm-projects/utils/subscriptionType";

export interface RaiseProductDiscussionDialogProps {
  caseId: string;
  open: boolean;
  onClose: () => void;
  initialValues?: CreateGithubIssueDialogProps["initialValues"];
  /** Called after the issue was raised (the case page switches to Activities). */
  onRaised?: (res: BeCreateCaseGithubIssueResponse) => void;
}

/** The open dialog. Mounted only while open, so its state starts fresh each time. */
function OpenDialog({
  caseId,
  onClose,
  initialValues,
  onRaised,
}: Omit<RaiseProductDiscussionDialogProps, "open">): JSX.Element | null {
  const { data: c } = useGetCsmCaseDetail(caseId);
  const {
    data: caseProject,
    isError: isCaseProjectError,
    refetch: refetchCaseProject,
  } = useGetProject(c?.projectId);
  const addTag = useAddCaseTag(caseId);
  const { showError } = useErrorBanner();
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<BeCreateCaseGithubIssueResponse | null>(null);
  const postGithubIssue = usePostCaseGithubIssue();
  // Same query (same key) as the Product discussions card, so react-query shares
  // the request. Only a succeeded query with a list (not the 404 -> null
  // "feature off" answer) means the server writes the tags itself.
  const productWorkItems = useCaseProductWorkItems(
    c && c.caseType !== "announcement" ? c.id : undefined,
  );
  const serverManagesIssueTags = productWorkItems.isSuccess && productWorkItems.data != null;
  // One Idempotency-Key per open of the dialog, reused by every submit.
  const githubIssueKey = useOpenIdempotencyKey(true);

  if (!c) return null;

  return (
    <CreateGithubIssueDialog
      open
      submitting={postGithubIssue.isPending}
      error={error}
      createdIssue={result}
      initialValues={initialValues}
      confirmDetails={{
        account: c.customerContext?.accountName || c.customer,
        product: c.productCatalogueName || c.productContext?.product || c.product,
        productVersion: c.productContext?.version,
      }}
      defaultUpdateLevel={c.productContext.updateLevel}
      defaultMigration={isMigrationEngagement(c)}
      showRepoField={isCloudSupportSubscription(caseProject?.subscriptionType)}
      productName={c.productCatalogueName || c.product}
      onboardingInProgress={caseProject?.onboardingStatus === "In-Progress"}
      projectStatusPending={Boolean(c.projectId) && caseProject === undefined && !isCaseProjectError}
      projectStatusFailed={Boolean(c.projectId) && isCaseProjectError}
      onRetryProjectStatus={() => {
        void refetchCaseProject();
      }}
      onClose={() => {
        onClose();
        setError(null);
        setResult(null);
      }}
      onOpenConfirm={() => setError(null)}
      onSubmit={(payload) => {
        setError(null);
        postGithubIssue.mutate(
          { caseId: c.id, idempotencyKey: githubIssueKey(payload), ...payload },
          {
            onSuccess: (res) => {
              // The dialog shows its own "created" view with a clickable link
              // (see createdIssue) instead of closing immediately.
              onRaised?.(res);
              setResult(res);
              const tagLabels = githubIssueCaseTags(payload, { serverManagesIssueTags });
              // Each mutateAsync promise is handled on its own. Per-call
              // callbacks on mutate are replaced by the next call.
              void Promise.all(
                tagLabels.map(async (label) => {
                  try {
                    await addTag.mutateAsync(label);
                  } catch (err) {
                    showError(
                      `The GitHub issue was created, but the case tag "${label}" could not be added.`,
                      err,
                    );
                  }
                }),
              );
            },
            onError: (err) => {
              // Surface the backend's own message on 4xx (invalid state,
              // product not routable) inline in the dialog; fall back to a
              // generic banner for 5xx, except a 503, whose message tells
              // the user to retry the same request.
              if (
                err instanceof BackendApiError &&
                (err.status < 500 || (err.status === 503 && isGitInternalsEnabled())) &&
                err.message
              ) {
                setError(err.message);
              } else {
                showError("Could not raise the Git issue.", err);
              }
            },
          },
        );
      }}
    />
  );
}

/**
 * Raises an internal Git issue (a product discussion) from a case. Loads what
 * it needs by case id with the same hooks as the case page, so react-query
 * shares the requests. Renders nothing while closed.
 */
export function RaiseProductDiscussionDialog({
  open,
  ...rest
}: RaiseProductDiscussionDialogProps): JSX.Element | null {
  if (!open) return null;
  return <OpenDialog {...rest} />;
}
