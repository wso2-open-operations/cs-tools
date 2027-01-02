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

import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { BackendApiError, useBackendApi } from "@api/backend/client";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useAddTagToCase } from "@features/csm-cases/api/useCaseTags";
import { usePostCsmCase } from "@features/csm-cases/api/usePostCsmCase";
import { SECURITY_ANNOUNCEMENT_TAG_LABEL } from "@features/csm-announcements/components/CreateCustomerAnnouncementForm";
import {
  ANNOUNCEMENT_CASE_CREATE_CONCURRENCY_LIMIT,
  settleWithConcurrencyLimit,
} from "@features/csm-announcements/utils/settleWithConcurrencyLimit";
import { useListAnnouncementRequestDeliveries } from "@features/csm-announcements/api/useListAnnouncementRequestDeliveries";
import { usePublishClaim } from "@features/csm-announcements/api/usePublishClaim";
import { useRecordAnnouncementRequestDeliveries } from "@features/csm-announcements/api/useRecordAnnouncementRequestDeliveries";
import type {
  AnnouncementRequest,
  RecordAnnouncementRequestDeliveryEntry,
  SearchAnnouncementRequestDeliveriesResponse,
} from "@features/csm-announcements/types/announcementRequests";

interface Ledger {
  succeeded: string[];
  caseIds: Record<string, string>;
  failed: string[];
  failedTags: string[];
  failedTagCases: Record<string, string>;
}

/** Sorts the persisted deliveries into what the send must skip, retry or resend. */
function readLedger(deliveries: SearchAnnouncementRequestDeliveriesResponse["deliveries"]): Ledger {
  const ledger: Ledger = { succeeded: [], caseIds: {}, failed: [], failedTags: [], failedTagCases: {} };
  for (const d of deliveries) {
    if (d.status === "succeeded") {
      ledger.succeeded.push(d.projectId);
      if (d.caseId) ledger.caseIds[d.projectId] = d.caseId;
    } else if (d.status === "tag_failed") {
      // The case is real either way, so it must not be re-created by a future
      // fan-out pass; only its tag is retried.
      ledger.succeeded.push(d.projectId);
      ledger.failedTags.push(d.projectId);
      if (d.caseId) {
        ledger.caseIds[d.projectId] = d.caseId;
        ledger.failedTagCases[d.projectId] = d.caseId;
      }
    } else {
      ledger.failed.push(d.projectId);
    }
  }
  return ledger;
}

/**
 * Combines what this dialog already knows with a fresh read of the ledger. A
 * project this dialog saw succeed stays succeeded even if its ledger write
 * failed; anything the fresh read shows that the dialog missed (another
 * session reached it) is added, and a tag the other session fixed is no longer
 * pending.
 */
function mergeLedger(local: Ledger, fresh: Ledger): Ledger {
  const freshTagFixed = (id: string): boolean => fresh.succeeded.includes(id) && !fresh.failedTags.includes(id);
  const succeeded = [...new Set([...local.succeeded, ...fresh.succeeded])];
  const failedTags = [
    ...new Set([...local.failedTags.filter((id) => !freshTagFixed(id)), ...fresh.failedTags]),
  ];
  return {
    succeeded,
    caseIds: { ...local.caseIds, ...fresh.caseIds },
    failed: fresh.failed.filter((id) => !succeeded.includes(id)),
    failedTags,
    failedTagCases: { ...local.failedTagCases, ...fresh.failedTagCases },
  };
}

export interface PublishProgress {
  completed: number;
  total: number;
}

export interface UsePublishAnnouncementRequestResult {
  /** True while a fan-out (initial attempt or retry) is in flight. */
  publishing: boolean;
  /** Live counter for the current fan-out; `null` when nothing is in flight. */
  progress: PublishProgress | null;
  /** Every resolved project id that has a real case so far, across all attempts. */
  succeededProjectIds: string[];
  /** Only the projects still outstanding after the most recent attempt — call `handlePublish` again to retry just these. */
  failedProjectIds: string[];
  /**
   * Projects whose case was created but the mandatory security-announcement
   * tag failed to attach. Non-empty blocks `handlePublish` from reaching the
   * final `/publish` call for a security announcement — a case that's
   * missing its security tag once the request is `published` (terminal,
   * no further edits or sends) has no in-app way to fix afterward. Calling
   * `handlePublish` again retries just the tag attach for these, using the
   * case already created — it never creates another one.
   */
  failedTagProjectIds: string[];
  /** Set once every resolved project has a case and the backend has marked the request published. */
  published: AnnouncementRequest | null;
  handlePublish: () => Promise<void>;
  /**
   * Marks the request published using only the projects that have already
   * succeeded, permanently giving up on whatever's still in
   * `failedProjectIds` — for when one or more projects can never be
   * delivered to (a broken/invalid project id, an account that will never
   * accept a case) and waiting for a retry that will never succeed is
   * blocking every already-succeeded customer from being reachable via
   * "Post an update". The backend's own `/publish` call has no "every
   * project must have succeeded" requirement of its own — that rule lives
   * entirely in `handlePublish` above, so this is a deliberate, explicit
   * bypass of it, not a workaround. Requires at least one succeeded
   * project and, unlike `handlePublish`, does *not* retry or wait on
   * `failedProjectIds` at all — they keep their last-recorded "failed"
   * ledger status. Still refuses while `failedTagProjectIds` is non-empty:
   * a missing mandatory security tag is a content-completeness guarantee,
   * not just a delivery attempt count, so it can't be bypassed the same
   * way.
   */
  publishGivingUpOnFailed: () => Promise<void>;
  /**
   * False while `request` is `approved` and the delivery ledger hasn't been
   * loaded (and folded into local state) yet for this request id —
   * `handlePublish` refuses to run in that window, since `succeededProjectIds`
   * would still be empty and every already-succeeded project would be sent a
   * duplicate case. True for any other state (nothing to gate) or once
   * hydration has completed.
   */
  readyToPublish: boolean;
  /** True while ledger hydration is still loading for the current request. */
  hydratingDeliveries: boolean;
  /** True once ledger hydration has failed for the current request — call `retryHydration` to try again. */
  hydrationFailed: boolean;
  retryHydration: () => void;
}

/**
 * The real "send" for an `approved` announcement request: creates one real
 * case per id in `resolvedProjectIds` (the audience snapshot frozen at
 * submit time — see that field's own doc comment), then marks the request
 * `published` once every project has succeeded. This is the same
 * `settleWithConcurrencyLimit` fan-out `CreateCustomerAnnouncementForm`/
 * `CreateEolAnnouncementForm` already use for their own immediate-send
 * button (see those components' `handleSubmit`), pulled out here so the
 * pending-request dialog's Publish action gets the identical mechanism
 * rather than a re-implementation that could drift. Those two forms keep
 * their own copy until they're changed to create drafts instead of sending
 * immediately (a later PR) — this hook isn't extracted *from* them yet, just
 * built to the same shape so that extraction is a pure move once it happens.
 *
 * Unlike those forms' one-shot "succeeded or list the failures" ending, this
 * tracks cumulative success across attempts, so calling `handlePublish` again
 * after a partial failure only resends to the projects still outstanding —
 * already-succeeded projects are never sent a duplicate case.
 *
 * Every per-project outcome from each fan-out pass (initial attempt or
 * retry) is also recorded to a durable backend ledger
 * (`useRecordAnnouncementRequestDeliveries` — see entity-service's
 * `announcement_request_deliveries` table for the full "why"), and on
 * mount this hook reads that same ledger back
 * (`useListAnnouncementRequestDeliveries`) to seed its local state — so if
 * the dialog is closed mid-retry and reopened, `handlePublish` resumes from
 * exactly where it left off instead of resending a case to every resolved
 * project again. Hydration happens once (guarded by `hydratedRef`): a
 * background refetch of the deliveries list must never clobber progress
 * this hook's own fan-out has already made locally since that first load.
 */
export function usePublishAnnouncementRequest(
  request: AnnouncementRequest | null | undefined,
): UsePublishAnnouncementRequestResult {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  const { showError } = useErrorBanner();
  const postCase = usePostCsmCase();
  const addTag = useAddTagToCase();
  const recordDeliveries = useRecordAnnouncementRequestDeliveries();
  const publishClaim = usePublishClaim();
  // approved: the state a fan-out actually runs in. published: so a
  // just-completed request's dialog can still show its own final ledger —
  // handlePublish itself is a no-op by then (see its own early return).
  const deliveriesQuery = useListAnnouncementRequestDeliveries(
    request?.id,
    request?.state === "approved" || request?.state === "published",
  );

  const [publishing, setPublishing] = useState(false);
  const [progress, setProgress] = useState<PublishProgress | null>(null);
  const [succeededProjectIds, setSucceededProjectIds] = useState<string[]>([]);
  // The real case id created for each succeeded project, across every
  // attempt — this is what gets sent to /publish's caseIds so a later
  // "add update" fan-out (usePostAnnouncementUpdateComments) knows exactly
  // which cases to target, without re-deriving them.
  const [caseIdByProjectId, setCaseIdByProjectId] = useState<Record<string, string>>({});
  const [failedProjectIds, setFailedProjectIds] = useState<string[]>([]);
  const [failedTagProjectIds, setFailedTagProjectIds] = useState<string[]>([]);
  // The case id created for each project in failedTagProjectIds, so a retry
  // can call addTag directly on the case that already exists instead of
  // going through the case-create fan-out again (which would send a
  // duplicate case to a project that already has one).
  const [failedTagCaseIds, setFailedTagCaseIds] = useState<Record<string, string>>({});
  const failedTagCaseIdsRef = useRef(failedTagCaseIds);
  failedTagCaseIdsRef.current = failedTagCaseIds;
  const [published, setPublished] = useState<AnnouncementRequest | null>(null);

  // Seeds local state from the persisted ledger exactly once per request id
  // — see this hook's own doc comment for why a later background refetch
  // must not re-run this. Gated on `isSuccess`, not just `data` being
  // truthy: an errored fetch must never be treated as "hydrated" (that
  // would leave succeededProjectIds empty and let handlePublish resend a
  // case to every project, including ones that already succeeded in an
  // earlier session).
  // Seeds the local copies of the ledger (also used to refresh them from a
  // newer read once the claim is held). Empty pieces leave state untouched on
  // first hydration, as before.
  const applyLedger = (ledger: Ledger): void => {
    if (ledger.succeeded.length > 0) {
      setSucceededProjectIds(ledger.succeeded);
      setCaseIdByProjectId(ledger.caseIds);
    }
    if (ledger.failed.length > 0) setFailedProjectIds(ledger.failed);
    if (ledger.failedTags.length > 0) {
      setFailedTagProjectIds(ledger.failedTags);
      setFailedTagCaseIds(ledger.failedTagCases);
    }
  };
  const [hydratedRequestId, setHydratedRequestId] = useState<string | null>(null);
  const hydratedRequestIdRef = useRef<string | null>(null);
  useEffect(() => {
    if (!request?.id || !deliveriesQuery.isSuccess) return;
    if (hydratedRequestIdRef.current === request.id) return;
    hydratedRequestIdRef.current = request.id;
    setHydratedRequestId(request.id);

    applyLedger(readLedger(deliveriesQuery.data?.deliveries ?? []));
  }, [request?.id, deliveriesQuery.data, deliveriesQuery.isSuccess]);

  const readyToPublish =
    !request || request.state !== "approved" || hydratedRequestId === request.id;
  const hydratingDeliveries = !readyToPublish && !deliveriesQuery.isError;
  const hydrationFailed = !readyToPublish && deliveriesQuery.isError;
  const retryHydration = (): void => {
    void deliveriesQuery.refetch();
  };

  /**
   * Upserts this pass's outcomes to the durable ledger. Best-effort: a
   * failure here is logged (via showError, non-blocking) but never
   * re-throws — the real cases already exist or don't regardless of
   * whether this bookkeeping call itself succeeds, the same "don't imply
   * the send needs retrying" reasoning the final /publish call below
   * already uses for its own failure.
   */
  const recordDeliveryOutcomes = async (entries: RecordAnnouncementRequestDeliveryEntry[]): Promise<void> => {
    if (!request || entries.length === 0) return;
    try {
      await recordDeliveries.mutateAsync({ id: request.id, payload: { deliveries: entries } });
    } catch {
      showError(
        "Sent, but this progress couldn't be saved — if you close this dialog before finishing, you may need to resend to every project on reopen.",
      );
    }
  };

  // Takes the server-side claim before any case is created, and gives it back
  // when the send ends. Once the claim is held, the request and its delivery
  // ledger are read again and the send works from those, not from what the
  // dialog loaded: someone else may have sent to some projects, or edited the
  // text, since it opened.
  const handlePublish = async (): Promise<void> => {
    if (!request || request.state !== "approved" || publishing) return;
    if (!readyToPublish) return;
    if ((request.resolvedProjectIds ?? []).length === 0) {
      showError("This request has no resolved audience to publish to.");
      return;
    }
    setPublishing(true);
    let claimed: AnnouncementRequest;
    try {
      claimed = await publishClaim.claim(request.id);
    } catch (error) {
      setPublishing(false);
      showError(
        error instanceof BackendApiError && error.status === 409
          ? "Someone else is sending this announcement right now. Wait for them to finish, then reload."
          : "Couldn't start sending the announcement. Try again.",
      );
      return;
    }
    try {
      let ledger: Ledger;
      try {
        const fresh = await api.get<SearchAnnouncementRequestDeliveriesResponse>(
          `/announcement-requests/${encodeURIComponent(request.id)}/deliveries`,
        );
        ledger = mergeLedger(
          {
            succeeded: succeededProjectIds,
            caseIds: caseIdByProjectId,
            failed: failedProjectIds,
            failedTags: failedTagProjectIds,
            failedTagCases: failedTagCaseIdsRef.current,
          },
          readLedger(fresh?.deliveries ?? []),
        );
      } catch {
        setPublishing(false);
        showError("Couldn't check what was already sent. Try again.");
        return;
      }
      setSucceededProjectIds(ledger.succeeded);
      setCaseIdByProjectId(ledger.caseIds);
      setFailedProjectIds(ledger.failed);
      setFailedTagProjectIds(ledger.failedTags);
      setFailedTagCaseIds(ledger.failedTagCases);
      await sendToProjects(claimed, ledger);
    } finally {
      await publishClaim.release(request.id);
    }
  };

  const sendToProjects = async (current: AnnouncementRequest, ledger: Ledger): Promise<void> => {

    const allProjectIds = current.resolvedProjectIds ?? [];
    if (allProjectIds.length === 0) {
      showError("This request has no resolved audience to publish to.");
      return;
    }
    const pendingProjectIds = allProjectIds.filter((id) => !ledger.succeeded.includes(id));

    setPublishing(true);

    // Retry any security-tag attach that failed on an *earlier* call first —
    // the case already exists (see ledger.failedTagCases), so this calls addTag
    // directly rather than going through the case-create fan-out again
    // (which would send a duplicate case to a project that already has
    // one). This is attempted once per handlePublish call, same as the
    // case-create fan-out below never retries its own failures within the
    // same call — a tag that fails again here just blocks, it isn't looped.
    if (current.isSecurityAnnouncement && ledger.failedTags.length > 0) {
      const stillFailingTags: string[] = [];
      const tagRetryEntries: RecordAnnouncementRequestDeliveryEntry[] = [];
      for (const projectId of ledger.failedTags) {
        const caseId = ledger.failedTagCases[projectId];
        if (!caseId) continue;
        try {
          await addTag.mutateAsync({ caseId, label: SECURITY_ANNOUNCEMENT_TAG_LABEL });
          tagRetryEntries.push({ projectId, caseId, status: "succeeded" });
        } catch {
          stillFailingTags.push(projectId);
          tagRetryEntries.push({ projectId, caseId, status: "tag_failed" });
        }
      }
      setFailedTagProjectIds(stillFailingTags);
      await recordDeliveryOutcomes(tagRetryEntries);

      if (stillFailingTags.length > 0) {
        setPublishing(false);
        showError(
          `The security label still couldn't be attached for project${
            stillFailingTags.length === 1 ? "" : "s"
          } ${stillFailingTags.join(", ")}. Retry to try again — this won't resend the case${
            stillFailingTags.length === 1 ? "" : "s"
          }.`,
        );
        return;
      }
    }

    // Skip the fan-out entirely when every project already has a case from an
    // earlier attempt — but still fall through to the publish-marking call
    // below, since a retry here is exactly for the case where the fan-out
    // fully succeeded last time but *that* call failed. Returning early
    // instead (as this used to) left that state permanently stuck: nothing
    // was ever outstanding to retry, yet the request was never marked
    // published either.
    // Case ids for THIS call's /publish body: whatever succeeded in earlier
    // attempts (the ledger read after the claim, taken once at the
    // start of this call, like ledger.succeeded above) plus whatever the fan-out
    // below adds — never read back from state after setting it, since
    // React state updates aren't visible synchronously within this same
    // function body.
    const caseIdsForPublish: Record<string, string> = { ...ledger.caseIds };

    if (pendingProjectIds.length > 0) {
      setProgress({ completed: 0, total: pendingProjectIds.length });
      const newlyFailedTagIds: string[] = [];
      const newlyFailedTagCaseIds: Record<string, string> = {};
      const passEntries: RecordAnnouncementRequestDeliveryEntry[] = [];

      const results = await settleWithConcurrencyLimit(
        pendingProjectIds,
        ANNOUNCEMENT_CASE_CREATE_CONCURRENCY_LIMIT,
        async (projectId) => {
          const created = await postCase.mutateAsync({
            type: "announcement",
            projectId,
            subject: current.subject,
            description: current.description,
            isSecurityAnnouncement: current.isSecurityAnnouncement,
          });
          // The case genuinely exists the moment postCase succeeds,
          // independent of whether the security tag below then fails —
          // tracked unconditionally so a later tag-only retry (which
          // reuses this same case rather than recreating it) still has it.
          caseIdsForPublish[projectId] = created.id;
          if (current.isSecurityAnnouncement) {
            try {
              await addTag.mutateAsync({ caseId: created.id, label: SECURITY_ANNOUNCEMENT_TAG_LABEL });
            } catch {
              newlyFailedTagIds.push(projectId);
              newlyFailedTagCaseIds[projectId] = created.id;
              passEntries.push({ projectId, caseId: created.id, status: "tag_failed" });
              return created;
            }
          }
          passEntries.push({ projectId, caseId: created.id, status: "succeeded" });
          return created;
        },
        (completed, total) => setProgress({ completed, total }),
      );

      const newlySucceeded = pendingProjectIds.filter((_, i) => results[i].status === "fulfilled");
      const stillFailing = pendingProjectIds.filter((_, i) => results[i].status === "rejected");
      for (const projectId of stillFailing) {
        passEntries.push({ projectId, status: "failed" });
      }

      setSucceededProjectIds((prev) => [...prev, ...newlySucceeded]);
      setCaseIdByProjectId((prev) => ({ ...prev, ...caseIdsForPublish }));
      setFailedProjectIds(stillFailing);
      // ledger.failedTags is empty at this point (either there was nothing
      // to retry above, or the retry pass fully succeeded), so this is a
      // plain assignment, not a merge with what was just retried away.
      setFailedTagProjectIds(newlyFailedTagIds);
      setFailedTagCaseIds((prev) => ({ ...prev, ...newlyFailedTagCaseIds }));
      setProgress(null);
      await recordDeliveryOutcomes(passEntries);

      if (stillFailing.length > 0) {
        setPublishing(false);
        showError(
          `Sent to ${newlySucceeded.length} of ${pendingProjectIds.length} remaining project${
            pendingProjectIds.length === 1 ? "" : "s"
          } — failed for project${stillFailing.length === 1 ? "" : "s"} ${stillFailing.join(
            ", ",
          )}. Retry to resend just those.`,
        );
        return;
      }

      // A security announcement must not reach the terminal `published`
      // state (no further edits or sends possible after) with any case
      // still missing its security tag — block here and let the next call
      // retry just the tag (handled by the retry pass at the top of this
      // function), never re-creating the case.
      if (newlyFailedTagIds.length > 0) {
        setPublishing(false);
        showError(
          `Sent to ${newlySucceeded.length} of ${pendingProjectIds.length} remaining project${
            pendingProjectIds.length === 1 ? "" : "s"
          }, but the security label couldn't be attached for project${
            newlyFailedTagIds.length === 1 ? "" : "s"
          } ${newlyFailedTagIds.join(", ")}. Retry to try again — this won't resend the case${
            newlyFailedTagIds.length === 1 ? "" : "s"
          }.`,
        );
        return;
      }
    }

    try {
      const result = await api.post<{ caseIds: string[] }, AnnouncementRequest>(
        `/announcement-requests/${encodeURIComponent(current.id)}/publish`,
        { caseIds: Object.values(caseIdsForPublish) },
      );
      setPublished(result);
      queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.ANNOUNCEMENT_REQUEST_DETAIL, current.id],
      });
      queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.ANNOUNCEMENT_REQUESTS_SEARCH] });
      queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_ANNOUNCEMENTS] });
    } catch {
      // The cases are real and already sent either way — only the request's
      // own bookkeeping row failed to flip, so this must not imply the send
      // itself needs retrying (it would duplicate every case).
      showError(
        "Every project received the announcement, but marking the request published failed. Try again — it won't resend the cases.",
      );
    } finally {
      setPublishing(false);
    }
  };

  const publishGivingUpOnFailed = async (): Promise<void> => {
    if (!request || request.state !== "approved" || publishing) return;
    if (!readyToPublish) return;
    if (failedTagProjectIds.length > 0) return;
    if (succeededProjectIds.length === 0) return;

    setPublishing(true);
    try {
      const result = await api.post<{ caseIds: string[] }, AnnouncementRequest>(
        `/announcement-requests/${encodeURIComponent(request.id)}/publish`,
        { caseIds: Object.values(caseIdByProjectId) },
      );
      setPublished(result);
      queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.ANNOUNCEMENT_REQUEST_DETAIL, request.id],
      });
      queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.ANNOUNCEMENT_REQUESTS_SEARCH] });
      queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_ANNOUNCEMENTS] });
    } catch {
      // Same reasoning as handlePublish's own catch: the succeeded cases are
      // real either way, only the request's own bookkeeping row failed to
      // flip — retrying this call never resends anything.
      showError(
        "Marking the request published failed. Try again — it won't resend any cases.",
      );
    } finally {
      setPublishing(false);
    }
  };

  return {
    publishing,
    progress,
    succeededProjectIds,
    failedProjectIds,
    failedTagProjectIds,
    published,
    handlePublish,
    publishGivingUpOnFailed,
    readyToPublish,
    hydratingDeliveries,
    hydrationFailed,
    retryHydration,
  };
}
