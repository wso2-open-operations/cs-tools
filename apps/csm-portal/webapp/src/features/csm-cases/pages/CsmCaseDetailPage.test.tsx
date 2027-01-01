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

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useEffect, useRef, useState, type JSX } from "react";
import {
  MemoryRouter,
  Route,
  Routes,
  useLocation,
  useNavigate,
  type NavigateOptions,
  type To,
} from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "@testing-library/jest-dom/vitest";
import type { CsmCaseDetail } from "@features/csm-cases/types/csmCases";
import type { CsmTimeCard } from "@features/csm-timecards/types/timeCards";
import type { BeCaseState, BeCaseType } from "@api/backend/types";
import { sanitizeDescriptionHtml } from "@utils/sanitizeHtml";

// Git internals is on for these tests unless a test turns it off.
const gitInternalsEnabledMock = vi.fn(() => true);
vi.mock("@config/gitInternalsConfig", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@config/gitInternalsConfig")>()),
  isGitInternalsEnabled: () => gitInternalsEnabledMock(),
}));

// `@api/backend/client` -> `useAuthApiClient` -> `@config/apiConfig`, which
// throws at module load when `window.config` isn't set — not present under
// vitest. Same stub other page tests use (e.g. CsmAccountDetailPage.test.tsx).
vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://example.test" },
}));

// The backend client reads runtime config at module load, which isn't
// present under vitest. The page imports `BackendApiError` from it directly,
// so stub the module with a real class (so `instanceof` still works) — same
// approach as CsmChangeRequestDetailPage.test.tsx.
vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {
    status: number;
    constructor(status: number, message: string) {
      super(message);
      this.status = status;
    }
  },
}));

// Who may see the Call alerts tab: the same answer as "may stop this kind of
// record's calls" (askedFor records the kind asked about). The tab itself has
// its own tests (CallAlertsTab.test.tsx); here it is a probe.
const { callAlertPermission, askedFor, probeMounts } = vi.hoisted(() => ({
  probeMounts: { n: 0 },
  callAlertPermission: { data: false as boolean | undefined, isSuccess: true, isError: false, refetch: vi.fn() },
  askedFor: [] as (string | undefined)[],
}));
vi.mock("@features/csm-operations/api/useCallAlertStops", async (orig) => ({
  ...(await orig<typeof import("@features/csm-operations/api/useCallAlertStops")>()),
  useCallAlertStopPermission: (targetType?: string) => {
    askedFor.push(targetType);
    return callAlertPermission;
  },
}));
// Every chains read goes through this hook, so a spy on it shows whether any
// chains request was made for the case.
const { chainsHookCalls } = vi.hoisted(() => ({ chainsHookCalls: vi.fn() }));
vi.mock("@features/csm-operations/api/useCallAlertChains", async (orig) => ({
  ...(await orig<typeof import("@features/csm-operations/api/useCallAlertChains")>()),
  useCallAlertChains: (...args: unknown[]) => {
    chainsHookCalls(...args);
    return { data: undefined, isLoading: false, isError: false, error: null };
  },
}));
vi.mock("@features/csm-operations/components/CallAlertsTab", () => ({
  default: function Probe({ targetType, targetId }: { targetType: string; targetId: string }) {
    // The mount number shows when the tab was remounted (its open dialog would close with it).
    const [mount] = useState(() => ++probeMounts.n);
    return <div data-testid="call-alerts-tab-probe" data-mount={mount}>{`${targetType}:${targetId}`}</div>;
  },
}));

const navigateMock = vi.fn();
vi.mock("@hooks/useNavTransition", () => ({
  useNavTransition: () => navigateMock,
}));

vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({
    email: "jane.doe@example.com",
    name: "Jane Doe",
  }),
}));

const showErrorMock = vi.fn();
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: showErrorMock }),
}));
const CURRENT_USER_ID = "00000000-0000-0000-0000-00000000000c";
// The signed-in user's portal roles. Defaults to a CS engineer, who can
// do everything, so every test that isn't about role gating sees every control;
// the role-gating describe below overrides it per test.
const { currentUserRoles } = vi.hoisted(() => ({
  currentUserRoles: { value: ["cs_engineer"] as string[] },
}));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({
    user: {
      id: CURRENT_USER_ID,
      email: "jane.doe@example.com",
      roles: currentUserRoles.value,
    },
    isLoading: false,
    isError: false,
    error: null,
  }),
}));
vi.mock("@context/success-banner/SuccessBannerContext", () => ({
  useSuccessBanner: () => ({ showSuccess: vi.fn() }),
}));
vi.mock("@features/csm-recent/hooks/useRecentViews", () => ({
  useRecordRecentView: () => vi.fn(),
}));
vi.mock("@utils/useDarkMode", () => ({
  useDarkMode: () => false,
}));

// Builds a minimal but valid CsmCaseDetail whose `id` tracks the currently
// mutated case id, so the page gets past its loading/error gates (the
// `isLoading`/`isError`/`!data` early returns) for whichever case is active.
function buildCase(
  id: string,
  overrides?: {
    caseType?: BeCaseType;
    description?: string;
    state?: BeCaseState;
  },
): CsmCaseDetail {
  return {
    id,
    caseNumber: `CS-${id}`,
    subject: "Sample case subject",
    customer: "Acme Corp",
    accountId: "account-1",
    projectId: "project-1",
    projectName: "Acme Project",
    product: "WSO2 Identity Server",
    severity: "S2",
    state: overrides?.state ?? "open",
    assignee: "Unassigned",
    assigneeIsMe: false,
    slaClockType: "resolution",
    minutesToBreach: 120,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    description: overrides?.description ?? "<p>Sample description</p>",
    caseType: overrides?.caseType,
    assignmentGroup: "Support Team",
    customerContext: {
      accountName: "Acme Corp",
      tier: "enterprise",
      region: "US",
      primaryContact: "Jane Doe",
      primaryContactEmail: "jane.doe@example.com",
      accountManager: "John Smith",
      openCases: 1,
    },
    productContext: {
      product: "WSO2 Identity Server",
      version: "7.0",
      deployment: "prod-cluster",
      environment: "prod",
    },
    watchers: [],
    linkedItems: [],
    tags: [],
    timeLogs: [],
    audit: [],
    attachments: [],
    isWatching: false,
  };
}

const WATCHER_ID = "00000000-0000-0000-0000-000000000001";
const NEW_WATCHER_ID = "00000000-0000-0000-0000-000000000002";

const useGetCsmCaseDetailMock = vi.fn();
vi.mock("@features/csm-cases/api/useGetCsmCaseDetail", () => ({
  useGetCsmCaseDetail: (id: string | undefined) => useGetCsmCaseDetailMock(id),
}));

// A real (non-vi.fn-per-render) mock so a test can capture the onSuccess/
// onError options passed to `.mutate()` and invoke them later, simulating a
// response that arrives after the page has navigated elsewhere.
const requestCaseUpdateMutateMock = vi.fn();
afterEach(() => {
  requestCaseUpdateMutateMock.mockClear();
});
function defaultCaseDetailImpl(id: string | undefined): unknown {
  return {
    data: id ? buildCase(id) : undefined,
    isLoading: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
    isFetching: false,
    dataUpdatedAt: 0,
  };
}
useGetCsmCaseDetailMock.mockImplementation(defaultCaseDetailImpl);
// Reset to the shared default after every test — a test that swaps in its own
// implementation (e.g. to set caseType) must not leak that override into
// whichever test runs next.
afterEach(() => {
  useGetCsmCaseDetailMock.mockImplementation(defaultCaseDetailImpl);
});

const patchCaseMutateMock = vi.fn();
vi.mock("@features/csm-cases/api/usePatchCsmCase", () => ({
  usePatchCsmCase: () => ({
    mutate: patchCaseMutateMock,
    mutateAsync: vi.fn(),
    isPending: false,
  }),
  usePatchCsmCaseById: () => vi.fn(),
}));
vi.mock("@features/csm-cases/api/useFindMyOngoingCases", () => ({
  useFindMyOngoingCases: () => vi.fn(),
}));
const useGetCsmCaseCommentsMock = vi.fn();
// Defaults to a resolved promise so every pre-existing call site (the
// comment composer) keeps working unchanged; the Set-fix-ETA share tests
// override this per test to control success/rejection.
const postCommentMutateAsyncMock = vi.fn().mockResolvedValue(undefined);
vi.mock("@features/csm-cases/api/useCsmCaseComments", () => ({
  useGetCsmCaseComments: (id: string | undefined) =>
    useGetCsmCaseCommentsMock(id),
  usePostCsmCaseComment: () => ({
    mutateAsync: postCommentMutateAsyncMock,
    isPending: false,
  }),
  usePatchComment: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useDeleteComment: () => ({ mutateAsync: vi.fn(), isPending: false }),
}));
function defaultCommentsImpl(): unknown {
  return {
    data: [],
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
    isFetching: false,
  };
}
useGetCsmCaseCommentsMock.mockImplementation(defaultCommentsImpl);
// Same reset reasoning as useGetCsmCaseDetailMock above — a test that swaps
// in its own comments list must not leak it into the next test.
afterEach(() => {
  useGetCsmCaseCommentsMock.mockImplementation(defaultCommentsImpl);
});
vi.mock("@features/csm-cases/api/useCsmConversationMessages", () => ({
  useGetCsmConversationMessages: () => ({
    data: undefined,
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
    isFetching: false,
  }),
}));
vi.mock("@features/csm-cases/api/useCsmCaseActivities", () => ({
  useGetCsmCaseActivities: () => ({
    data: undefined,
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
    isFetching: false,
  }),
}));
// A vi.fn() (rather than a plain arrow function) so individual tests — the
// cross-case upload-scoping regression below — can override its return value
// per case, the same convention as `useGetCsmCaseDetailMock` above.
const usePostCsmCaseAttachmentMock = vi.fn();
usePostCsmCaseAttachmentMock.mockReturnValue({
  mutate: vi.fn(),
  mutateAsync: vi.fn(),
  isPending: false,
  isError: false,
  error: null,
  variables: undefined,
  uploadProgress: null,
});
const refetchCaseFeedbackMock = vi.fn();
const useGetCsmCaseFeedbackMock = vi.fn();
vi.mock("@features/csm-cases/api/useCsmCaseFeedback", () => ({
  useGetCsmCaseFeedback: (caseId: string | undefined, isClosed: boolean) => {
    useGetCsmCaseFeedbackMock(caseId, isClosed);
    return {
      data: undefined,
      isLoading: false,
      isError: false,
      refetch: refetchCaseFeedbackMock,
      isFetching: false,
    };
  },
}));
vi.mock("@features/csm-cases/api/useCsmCaseAttachments", () => ({
  useGetCsmDeletedCaseAttachments: () => ({
    data: undefined,
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
  }),
  useGetCsmCaseAttachments: () => ({
    data: undefined,
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
    isFetching: false,
    dataUpdatedAt: 0,
  }),
  usePostCsmCaseAttachment: () => usePostCsmCaseAttachmentMock(),
  useDownloadCsmCaseAttachment: () => vi.fn(),
  useDeleteCsmCaseAttachment: () => ({ mutate: vi.fn(), isPending: false }),
  useGetCsmCaseAttachmentPreviewSource: () => vi.fn(),
}));
vi.mock("@features/csm-cases/api/useCsmCaseCallRequests", () => ({
  useGetCsmCaseCallRequests: () => ({
    data: undefined,
    refetch: vi.fn(),
    isFetching: false,
  }),
}));
vi.mock("@features/csm-cases/api/useSearchCaseTasks", () => ({
  useSearchCaseTasks: () => ({ data: undefined }),
}));
vi.mock("@features/csm-cases/api/useSearchLinkedIncidents", () => ({
  useSearchLinkedIncidents: () => ({ data: undefined }),
}));
// Default: feature off (the route answered 404 -> data null, query succeeded).
const { productWorkItemsResult } = vi.hoisted(() => ({
  productWorkItemsResult: {
    value: { data: null, isSuccess: true } as {
      data: unknown;
      isSuccess: boolean;
      isPending?: boolean;
      error?: unknown;
    },
  },
}));
vi.mock("@features/csm-cases/api/useCaseProductWorkItems", () => ({
  useCaseProductWorkItems: () => productWorkItemsResult.value,
}));
// Probe: the tab's own behaviour is covered in CaseProductDiscussionsTab.test.tsx.
vi.mock("@features/csm-cases/components/CaseProductDiscussionsTab", () => ({
  CaseProductDiscussionsTab: (props: {
    caseId: string;
    canWrite: boolean;
    readOnlyReason: string | null;
    onRaise: () => void;
  }) => (
    <div
      data-testid="product-discussions-tab-probe"
      data-case-id={props.caseId}
      data-can-write={String(props.canWrite)}
      data-read-only-reason={props.readOnlyReason ?? ""}
    />
  ),
}));
vi.mock("@features/csm-cases/api/useSearchDeployments", () => ({
  useSearchDeployments: () => ({
    data: undefined,
    isLoading: false,
    refetch: vi.fn(),
    isFetching: false,
  }),
}));
// Controllable per-test so the onboarding chip's gate (`onboardingStatus` /
// `onboardingOwner`, both on the same project fetch already used elsewhere
// on this page) can be exercised without adding a new fetch mock per case.
const useGetProjectMock = vi.fn();
function defaultGetProjectImpl(): unknown {
  return { data: undefined, isLoading: false, refetch: vi.fn(), isFetching: false };
}
useGetProjectMock.mockImplementation(defaultGetProjectImpl);
afterEach(() => {
  useGetProjectMock.mockImplementation(defaultGetProjectImpl);
});
vi.mock("@features/csm-projects/api/useGetProject", () => ({
  useGetProject: (...args: unknown[]) => useGetProjectMock(...args),
}));
vi.mock("@features/csm-sla/api/useGetWorkItemSlas", () => ({
  useGetWorkItemSlas: () => ({ data: undefined }),
}));
const recalcCaseSlaMutateAsyncMock = vi.fn();
afterEach(() => {
  recalcCaseSlaMutateAsyncMock.mockReset();
});
vi.mock("@features/csm-sla/api/usePostCaseSlaRecalculation", () => ({
  usePostCaseSlaRecalculation: () => ({
    mutateAsync: recalcCaseSlaMutateAsyncMock,
    isPending: false,
  }),
}));
vi.mock("@features/csm-cases/api/useCreateCaseTask", () => ({
  useCreateCaseTask: () => ({ mutate: vi.fn(), isPending: false }),
}));
// The Git-issue success handler adds each tag with `mutateAsync`, so the stub
// exposes one shared mock the tests below can inspect.
const addTagMutateAsyncMock = vi.fn();
vi.mock("@features/csm-cases/api/useCaseTags", () => ({
  useAddCaseTag: () => ({
    mutate: vi.fn(),
    mutateAsync: addTagMutateAsyncMock,
    isPending: false,
  }),
  useRemoveCaseTag: () => ({
    mutate: vi.fn(),
    isPending: false,
    variables: undefined,
  }),
}));
const postGithubIssueMutateMock = vi.fn();
vi.mock("@features/csm-cases/api/useCsmCaseGithubIssue", () => ({
  usePostCaseGithubIssue: () => ({ mutate: postGithubIssueMutateMock, isPending: false }),
}));
// Mutable so the de-escalation tests below can name who may de-escalate.
const { escalationHistory } = vi.hoisted(() => ({
  escalationHistory: {
    value: {
      escalations: [],
      currentNotifiedUsers: [],
      teamLeads: [],
      deescalators: [],
    } as {
      escalations: never[];
      currentNotifiedUsers: never[];
      teamLeads: { id: string; email: string }[];
      deescalators: { id: string; email: string }[];
    },
  },
}));
vi.mock("@features/csm-cases/api/useGetCsmCaseEscalations", () => ({
  useGetCsmCaseEscalations: () => ({
    data: escalationHistory.value,
    isLoading: false,
    isError: false,
  }),
}));
vi.mock("@features/csm-cases/api/usePostCsmCaseEscalation", () => ({
  usePostCsmCaseEscalation: () => ({ mutate: vi.fn(), isPending: false }),
}));
vi.mock("@features/csm-cases/api/useRequestCaseUpdate", () => ({
  useRequestCaseUpdate: () => ({
    mutate: requestCaseUpdateMutateMock,
    isPending: false,
  }),
}));
// Two placeholder cards (shape doesn't matter beyond `.length` -- the tab
// label count is the only thing this page reads from the result;
// CaseTimeCardsPanel itself is stubbed below and never sees this data).
// `total` defaults to `cards.length` (no truncation); a test overriding this
// mock can set `total` higher than `cards.length` to simulate a truncated
// page and assert the tab count still reflects the real total.
const useCaseTimeCardsMock = vi.fn();
function defaultCaseTimeCardsImpl(): unknown {
  return { data: { cards: [{}, {}], total: 2, truncated: false } };
}
useCaseTimeCardsMock.mockImplementation(defaultCaseTimeCardsImpl);
afterEach(() => {
  useCaseTimeCardsMock.mockImplementation(defaultCaseTimeCardsImpl);
});
vi.mock("@features/csm-timecards/api/useTimeCards", () => ({
  usePostTimeCard: () => ({ mutate: vi.fn(), isPending: false }),
  useUpdateTimeCard: () => ({ mutate: vi.fn(), isPending: false }),
  useCaseTimeCards: (caseId: string | undefined) =>
    useCaseTimeCardsMock(caseId),
}));

// Simple presentational stubs — none of this test's assertions touch these.
// Probe, not `null`: the role-based-controls tests below need to see which
// lock props the page hands the composer (a work-note-only caller gets the
// public-reply lock and no attachments). The composer's own behaviour is
// covered in CsmCaseCommentInput.test.tsx.
vi.mock("@features/csm-cases/components/CsmCaseCommentInput", () => ({
  default: ({
    publicCommentDisabledReason,
    attachmentsDisabled,
  }: {
    publicCommentDisabledReason?: string | null;
    attachmentsDisabled?: boolean;
  }) => (
    <div
      data-testid="comment-input-probe"
      data-public-reason={publicCommentDisabledReason ?? ""}
      data-attachments-disabled={String(!!attachmentsDisabled)}
    />
  ),
}));
// Probe, not `null`: the change_case_type and request_update tests below
// need a way to open their dialogs the same way a real user would (via the
// action bar's menu). The two lifecycle buttons (request info / propose
// solution) exist for the no-public-comment confirm-gate tests further down
// — they carry a target state, same as a real "Change state" primary button
// would. CaseActionBar's own rendering/gating is covered in
// CaseActionBar.test.tsx.
vi.mock("@features/csm-cases/components/CaseActionBar", () => ({
  default: ({
    onAction,
    gitInternals,
  }: {
    onAction: (
      action: { secondary: string } | string,
      targetState?: string,
    ) => void;
    gitInternals?: boolean;
  }) => (
    <>
      <span data-testid="action-bar-git-internals">{String(gitInternals)}</span>
      <button type="button" onClick={() => onAction({ secondary: "change_case_type" })}>
        stub open change case type
      </button>
      <button type="button" onClick={() => onAction({ secondary: "request_update" })}>
        stub open request update
      </button>
      <button type="button" onClick={() => onAction({ secondary: "set_fix_eta" })}>
        stub open set fix eta
      </button>
      <button type="button" onClick={() => onAction({ secondary: "raise_git_issue" })}>
        stub open raise git issue
      </button>
      <button
        type="button"
        onClick={() => onAction("assign_to_me", "work_in_progress")}
      >
        stub assign to me
      </button>
      <button type="button" onClick={() => onAction("request_info", "awaiting_info")}>
        stub request info
      </button>
      <button
        type="button"
        onClick={() => onAction("propose_solution", "solution_proposed")}
      >
        stub propose solution
      </button>
      <button type="button" onClick={() => onAction("close", "closed")}>
        stub close
      </button>
    </>
  ),
  canAcknowledge: () => false,
}));
vi.mock("@features/csm-cases/components/AssignEngineerDialog", () => ({
  default: () => null,
}));
// Probe: the dialog's own fields and the log-retrieval checkbox are covered
// in ResolutionDialog.test.tsx. Here it only reports what the page passed.
vi.mock("@features/csm-cases/components/ResolutionDialog", () => ({
  default: ({
    kind,
    logRetrievalWarning,
  }: {
    kind: string;
    logRetrievalWarning?: { purgeGraceHours: number };
  }) => (
    <div
      data-testid="resolution-dialog"
      data-kind={kind}
      data-log-retrieval-warning={JSON.stringify(logRetrievalWarning ?? null)}
    />
  ),
}));
vi.mock("@features/csm-cases/components/ChangeSeverityDialog", () => ({
  default: () => null,
}));
// Probe, not `null`: the dialog's own three-step flow is covered in
// ChangeCaseTypeDialog.test.tsx. Here it just hands the page a finished
// submission so these tests can assert the resulting PATCH body(ies).
vi.mock("@features/csm-cases/components/ChangeCaseTypeDialog", () => ({
  default: ({
    onSubmit,
  }: {
    onSubmit: (
      submission:
        | { targetType: "engagement"; engagementType: string; engagementPaymentType: string }
        | { targetType: "case"; severity: string; issueType: string },
    ) => void;
  }) => (
    <>
      <button
        type="button"
        onClick={() =>
          onSubmit({
            targetType: "engagement",
            engagementType: "migration",
            engagementPaymentType: "paid",
          })
        }
      >
        stub transfer to engagement
      </button>
      <button
        type="button"
        onClick={() =>
          onSubmit({ targetType: "case", severity: "S2", issueType: "error" })
        }
      >
        stub transfer to case with severity
      </button>
    </>
  ),
}));
vi.mock("@features/csm-cases/components/SetAutocloseHoldDialog", () => ({
  default: () => null,
}));
vi.mock("@features/csm-cases/components/EditCaseDetailsDialog", () => ({
  default: () => null,
}));
vi.mock("@features/csm-cases/components/LinkIncidentDialog", () => ({
  default: () => null,
}));
vi.mock("@features/csm-cases/components/LinkCaseDialog", () => ({
  default: () => null,
}));
// Probe, not `null`: the regression tests below need to save from the dialog
// the way the real one does -- its onSaveDates, then (when sharing) its
// onPostComment, then onClose -- and assert what the page does with each. The
// dialog's own form/validation is covered in SetFixEtaDialog.test.tsx.
function FixEtaDialogProbe({
  onSaveDates,
  onPostComment,
  onClose,
}: {
  onSaveDates: (patch: Record<string, unknown>) => Promise<void>;
  onPostComment: (text: string) => Promise<void>;
  onClose: () => void;
}): JSX.Element {
  // Like the real dialog, never calls onClose after it was unmounted (the
  // page closed it because the engineer moved to another case), so a late
  // response can't close a different case's freshly opened dialog.
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const run = (text: string | null): void => {
    void onSaveDates({ bestCaseFixEta: "2099-06-16" })
      .then(() => (text === null ? undefined : onPostComment(text)))
      .then(
        () => {
          if (mounted.current) onClose();
        },
        () => undefined,
      );
  };
  return (
    <div data-testid="set-fix-eta-dialog-probe">
      <button type="button" onClick={() => run(null)}>
        stub save fix eta
      </button>
      <button
        type="button"
        onClick={() =>
          run(
            "ETA information for the report analysis will be as follows.\n\nProduct: WSO2 API Manager\nPublic git issue: https://github.com/example/example/issues/1\nBest Case Estimate: 2099-06-16",
          )
        }
      >
        stub save fix eta with share
      </button>
      <button
        type="button"
        onClick={() =>
          run("Tom & Jerry's <img src=x onerror=alert(1)>\n\nsecond paragraph")
        }
      >
        stub save fix eta with share (html input)
      </button>
    </div>
  );
}
vi.mock("@features/csm-cases/components/SetFixEtaDialog", () => ({
  default: FixEtaDialogProbe,
}));
vi.mock("@features/csm-cases/components/CreateTaskDialog", () => ({
  default: () => null,
}));
vi.mock("@features/csm-cases/components/AddTagDialog", () => ({
  default: () => null,
}));
// Probe, not `null`: the stale-callback regression test below needs a way to
// submit the dialog the same way a real user would (its own template-preview/
// custom-message UI is covered in RequestUpdateDialog.test.tsx).
vi.mock("@features/csm-cases/components/RequestUpdateDialog", () => ({
  default: ({ onSave }: { onSave: (payload: { stage: string }) => void }) => (
    <button type="button" onClick={() => onSave({ stage: "first" })}>
      stub save request update
    </button>
  ),
}));
vi.mock("@features/csm-cases/components/ChildCasesWidget", () => ({
  ChildCasesWidget: () => null,
}));
// Probe, not `null`: the viewer-role tests assert it isn't rendered for a role
// that can't use Operations (its incident search would 403).
vi.mock("@features/csm-cases/components/LinkedIncidentsListWidget", () => ({
  LinkedIncidentsListWidget: () => <div data-testid="linked-incidents-list-probe" />,
}));
vi.mock("@features/csm-cases/components/LinkedServiceRequestsWidget", () => ({
  // A probe, not a stub: whether createDisabled reflects canWrite (alongside
  // isClosed) is exactly what a CodeRabbit review caught missing once before
  // — see "gates the service-request create control on canWrite" below.
  LinkedServiceRequestsWidget: ({ createDisabled }: { createDisabled?: boolean }) => (
    <div
      data-testid="linked-service-requests-widget-probe"
      data-create-disabled={createDisabled ? "true" : "false"}
    />
  ),
}));
vi.mock("@features/csm-cases/components/LinkedChangeRequestsWidget", () => ({
  LinkedChangeRequestsWidget: () => (
    <div data-testid="linked-change-requests-widget-probe" />
  ),
}));
// Captures the props the page hands the dialog so a test can submit it the way
// the real dialog does (the dialog's own behaviour is covered in
// CreateGithubIssueDialog.test.tsx).
type GithubDialogProbeProps = {
  onSubmit: (payload: Record<string, unknown>) => void;
  onClose: () => void;
  [prop: string]: unknown;
};
let githubDialogProps: GithubDialogProbeProps | undefined;
vi.mock("@features/csm-cases/components/CreateGithubIssueDialog", () => ({
  CreateGithubIssueDialog: (props: GithubDialogProbeProps) => {
    githubDialogProps = props;
    return <div data-testid="create-github-issue-dialog-probe" />;
  },
}));
// Probe, not `null`: several tests below assert on the comments the page
// hands this feed (including the synthetic description entry — see
// `safeComments` in CsmCaseDetailPage), which needs the passed-through
// author name / body / role-chip-suppression to actually render. The feed's
// own layout/filtering/sorting is covered in CaseActivitiesFeed.test.tsx.
vi.mock("@features/csm-cases/components/CaseActivitiesFeed", () => ({
  default: function CaseActivitiesFeedProbe({
    comments,
    onEditComment,
    onDeleteComment,
    entryWindow,
  }: {
    entryWindow?: {
      limit: number;
      onStatusChange?: (s: { total: number; shown: number }) => void;
    };
    comments: Array<{
      id: string;
      authorName: string;
      authorRole: string;
      bodyHtml: string;
      synthetic?: boolean;
    }>;
    onEditComment?: unknown;
    onDeleteComment?: unknown;
  }) {
    // Stands in for the real feed's status report: pretend the case has 120
    // entries so the page's "Load all" button has something to hide/show.
    const shown = Math.min(entryWindow?.limit ?? 120, 120);
    const onStatusChange = entryWindow?.onStatusChange;
    useEffect(() => {
      onStatusChange?.({ total: 120, shown });
    }, [onStatusChange, shown]);
    return (
    <div
      data-testid="case-activities-feed-probe"
      data-limit={String(entryWindow?.limit)}
      data-can-edit={String(!!onEditComment)}
      data-can-delete={String(!!onDeleteComment)}
    >
      {comments.map((c) => (
        <div key={c.id} data-testid={`comment-${c.id}`}>
          <span>{c.authorName}</span>
          {!c.synthetic && c.authorRole !== "wso2_engineer" && (
            <span>{c.authorRole === "customer" ? "Customer" : c.authorRole}</span>
          )}
          <span dangerouslySetInnerHTML={{ __html: sanitizeDescriptionHtml(c.bodyHtml) }} />
        </div>
      ))}
    </div>
    );
  },
}));
vi.mock("@features/csm-cases/components/CaseMetaBand", () => ({
  default: () => null,
}));
// AttachmentsWidget renders as a probe (not a stub returning null) so the
// cross-case upload-scoping regression below can assert on the actual
// `uploading`/`uploadProgress` props this page passes down.
vi.mock("@features/csm-cases/components/CaseDetailWidgets", () => ({
  AttachmentsWidget: ({
    uploading,
    uploadProgress,
    uploadError,
  }: {
    uploading?: boolean;
    uploadProgress?: number | null;
    uploadError?: string | null;
  }) => (
    <div data-testid="attachments-widget-probe">
      {`uploading=${String(!!uploading)} uploadProgress=${String(uploadProgress ?? "null")} uploadError=${String(uploadError ?? "null")}`}
    </div>
  ),
  CustomerContextWidget: () => null,
  EscalationWidget: ({ onDeescalate }: { onDeescalate?: () => void }) => (
    <div data-testid="escalation-widget-probe" data-can-deescalate={String(!!onDeescalate)} />
  ),
  ProductContextWidget: () => null,
  // Stubbed to a probe rather than `null`: the tests below assert only that
  // the page mounts it for a service request and not for a plain case. The
  // widget's own rendering is covered in CaseDetailWidgets.test.tsx.
  RequestDetailsWidget: () => <div data-testid="request-details-widget" />,
  TagsWidget: () => null,
  // Probe, not `null`: the real widget enforces the per-record-type rules
  // (covered in CaseDetailWidgets.test.tsx). Here it just hands the page the
  // one-user change so these tests can see what the page does with it.
  WatchersWidget: ({
    entityKind,
    watchers,
    onChange,
    currentUserId,
  }: {
    entityKind: string;
    watchers: Array<{ id: string; name: string }>;
    onChange?: (change: { userId: string; action: "add" | "remove" }) => void;
    currentUserId?: string;
  }) => (
    <div
      data-testid="watchers-widget"
      data-entity-kind={entityKind}
      data-current-user-id={currentUserId ?? ""}
    >
      <button
        type="button"
        onClick={() => onChange?.({ userId: NEW_WATCHER_ID, action: "add" })}
      >
        stub add watcher
      </button>
      <button
        type="button"
        onClick={() => onChange?.({ userId: watchers[0].id, action: "remove" })}
      >
        stub remove watcher
      </button>
    </div>
  ),
}));
// Probe: the viewer-role tests assert the page hands it `readOnly` when the
// caller can't write (the backend 403s a call-request create/update).
vi.mock("@features/csm-cases/components/CallRequestsWidget", () => ({
  CallRequestsWidget: ({ readOnly }: { readOnly?: boolean }) => (
    <div data-testid="call-requests-widget-probe" data-read-only={String(!!readOnly)} />
  ),
}));
vi.mock("@features/csm-cases/components/TasksWidget", () => ({
  TasksWidget: () => null,
}));
vi.mock("@features/csm-sla/components/WorkItemSlaTable", () => ({
  WorkItemSlaTable: () => null,
}));

// The two components at the center of this regression: CaseTimeCardsPanel is
// stubbed to a button that opens the edit dialog for a fake card (mirroring
// the real `onEditTimeCard={setEditTimeCard}` wiring), and LogTimeCardDialog
// is stubbed to a probe that renders the `editingCard` id and `caseId` it was
// actually given — so the test can see whether the dialog is still mounted,
// and against which case, after a route change.
const FAKE_CARD: CsmTimeCard = {
  id: "card-1",
  caseId: "case-1",
  caseNumber: "CS-case-1",
  projectId: "project-1",
  projectName: "Acme Project",
  workDate: "2026-01-01",
  userId: "user-1",
  userName: "Jane Doe",
  state: "submitted",
  billable: true,
  totalMinutes: 60,
} as CsmTimeCard;

vi.mock("@features/csm-timecards/components/CaseTimeCardsPanel", () => ({
  default: ({
    onEditTimeCard,
  }: {
    onEditTimeCard: (card: CsmTimeCard) => void;
  }) => (
    <button type="button" onClick={() => onEditTimeCard(FAKE_CARD)}>
      Edit fake time card
    </button>
  ),
}));
vi.mock("@features/csm-timecards/components/LogTimeCardDialog", () => ({
  default: ({
    caseId,
    editingCard,
  }: {
    caseId: string;
    editingCard?: CsmTimeCard;
  }) => (
    <div data-testid="log-time-card-dialog-probe">
      {`editingCardId=${editingCard?.id ?? "none"} caseId=${caseId}`}
    </div>
  ),
}));

// Imported after the mocks above so the module picks them up.
import { BackendApiError } from "@api/backend/client";
import CsmCaseDetailPage from "@features/csm-cases/pages/CsmCaseDetailPage";

// Renders the real route pathname, so the test can assert the router itself
// actually transitioned (not just that the page re-rendered) — same
// convention as CsmAccountDetailPage.test.tsx's `LocationProbe`.
function LocationProbe(): JSX.Element {
  const location = useLocation();
  return <div data-testid="location-probe">{location.pathname}</div>;
}

/** Same idea as `LocationProbe`, surfacing the search string + hash too — for
 * the `?tab=` URL-sync and canonical-redirect tests below. */
function LocationSearchProbe(): JSX.Element {
  const location = useLocation();
  return (
    <div data-testid="location-search-probe">
      {location.pathname}
      {location.search}
      {location.hash}
    </div>
  );
}

// Fires a real `navigate("/cases/case-2")` from inside the router, the same
// way an in-app link (e.g. the sidebar's recent-cases list) would move the
// user from one case to another without unmounting this page — the route
// pattern is identical, only the `:caseId` param changes.
function NavigateToCaseTwoButton(): JSX.Element {
  const navigate = useNavigate();
  return (
    <button type="button" onClick={() => navigate("/cases/case-2")}>
      Go to case 2
    </button>
  );
}

function renderPage(): ReturnType<typeof render> {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/cases/case-1"]}>
        <NavigateToCaseTwoButton />
        <LocationProbe />
        <Routes>
          <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const DASHED_ID = "56f49f0a-eb1e-c310-fcf5-f5dabad0cdab";
const DASHLESS_ID = "56f49f0aeb1ec310fcf5f5dabad0cdab";

// `useNavTransition` is mocked module-wide (above) so the rest of this
// file's tests can assert on navigate-call arguments without a real router
// transition. For the dashless-id tests specifically we want to prove the
// router's own location actually changes, not just that the mock was
// invoked — so this bridges the mock to the real `useNavigate` from this
// render tree, and `LocationProbe` (already used elsewhere in this file)
// verifies the resulting location.
function NavigateBridge(): null {
  const navigate = useNavigate();
  navigateMock.mockImplementation((to: To, options?: NavigateOptions) =>
    navigate(to, options),
  );
  return null;
}

function renderPageAtCaseId(initialEntry: string): ReturnType<typeof render> {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <NavigateBridge />
        <LocationProbe />
        <Routes>
          <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

// The five real route mount points this page renders under (App.tsx) — all
// must sync `?tab=` the same way, not just the plain /cases/:caseId one. Each
// carries the `caseType` that makes IT the record's own canonical route (see
// `canonicalDetailPath`/`isMisrouted`), so the page renders straight through
// rather than bouncing through the canonical-redirect skeleton first.
const CASE_ROUTE_MOUNTS: Array<{
  name: string;
  path: string;
  caseId: string;
  caseType?: string;
}> = [
  { name: "cases", path: "/cases/:caseId", caseId: "case-1" },
  {
    name: "operations/service-requests",
    path: "/operations/service-requests/:caseId",
    caseId: "case-1",
    caseType: "service_request",
  },
  {
    name: "engagements",
    path: "/engagements/:caseId",
    caseId: "case-1",
    caseType: "engagement",
  },
  {
    name: "security-center/security-reports",
    path: "/security-center/security-reports/:caseId",
    caseId: "case-1",
    caseType: "security_report_analysis",
  },
  {
    name: "announcements",
    path: "/announcements/:caseId",
    caseId: "case-1",
    caseType: "announcement",
  },
];

function renderPageAt(
  initialEntry: string,
  routePath = "/cases/:caseId",
): ReturnType<typeof render> {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <LocationSearchProbe />
        <Routes>
          <Route path={routePath} element={<CsmCaseDetailPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("CsmCaseDetailPage — tab lives in the URL", () => {
  it("defaults to the Activities tab when ?tab= is absent", () => {
    renderPageAt("/cases/case-1");

    expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("restores the tab named in the URL on a direct/cold load", () => {
    renderPageAt("/cases/case-1?tab=attachments");

    expect(screen.getByRole("tab", { name: /attachments/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("falls back to Activities for an unrecognised ?tab= value, without crashing or looping", () => {
    renderPageAt("/cases/case-1?tab=not-a-real-tab");

    expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByTestId("location-search-probe")).toHaveTextContent(
      "tab=not-a-real-tab",
    );
  });

  it("writes the selected tab to ?tab= when switching tabs, replacing rather than pushing a new history entry", () => {
    renderPageAt("/cases/case-1");

    fireEvent.click(screen.getByRole("tab", { name: /details/i }));

    expect(screen.getByTestId("location-search-probe")).toHaveTextContent(
      "tab=details",
    );
  });

  it("shows the escalation widget in its own Escalation tab, not in Details", () => {
    renderPageAt("/cases/case-1?tab=details");
    expect(screen.queryByTestId("escalation-widget-probe")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: /escalation/i }));
    expect(screen.getByTestId("location-search-probe")).toHaveTextContent("tab=escalation");
    expect(screen.getByTestId("escalation-widget-probe")).toBeInTheDocument();
  });

  it("opens the Escalation tab from a ?tab=escalation link", () => {
    renderPageAt("/cases/case-1?tab=escalation");
    expect(screen.getByRole("tab", { name: /escalation/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("escalation-widget-probe")).toBeInTheDocument();
  });

  it("falls back to Activities for ?tab=tasks, the hidden tab with no rendered <Tab>", () => {
    renderPageAt("/cases/case-1?tab=tasks");

    expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // "tasks" isn't a rendered <Tab> at all (it's hidden from the strip).
    expect(
      screen.queryByRole("tab", { name: /^tasks$/i }),
    ).not.toBeInTheDocument();
  });

  it.each(CASE_ROUTE_MOUNTS)(
    // "Attachments" (not e.g. "SLAs") since it's the one tab every case type
    // in this list renders, including an announcement — which hides
    // related/sla/time/call-requests entirely (see the TAB_DEFS
    // filter and the isAnnouncement force-to-Activities effect).
    "syncs ?tab= the same way under the $name mount point",
    ({ path, caseId, caseType }) => {
      useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
        data: id ? { ...buildCase(id), caseType } : undefined,
        isLoading: false,
        isError: false,
        error: null,
        refetch: vi.fn(),
        isFetching: false,
        dataUpdatedAt: 0,
      }));

      renderPageAt(`${path.replace(":caseId", caseId)}?tab=attachments`, path);

      expect(
        screen.getByRole("tab", { name: /^attachments$/i }),
      ).toHaveAttribute("aria-selected", "true");

      // Restore the default mock so later tests aren't affected.
      useGetCsmCaseDetailMock.mockImplementation((defaultId: string | undefined) => ({
        data: defaultId ? buildCase(defaultId) : undefined,
        isLoading: false,
        isError: false,
        error: null,
        refetch: vi.fn(),
        isFetching: false,
        dataUpdatedAt: 0,
      }));
    },
  );
});

describe("CsmCaseDetailPage — Call alerts tab", () => {
  afterEach(() => {
    callAlertPermission.data = false;
    callAlertPermission.isSuccess = true;
    callAlertPermission.isError = false;
    callAlertPermission.refetch.mockReset();
    chainsHookCalls.mockReset();
    askedFor.length = 0;
  });

  it("asks only about a case's (CRE) calls, and the header has no Stop call alerts button", () => {
    callAlertPermission.data = true;
    renderPageAt("/cases/case-1");
    expect(askedFor.length).toBeGreaterThan(0);
    expect(new Set(askedFor)).toEqual(new Set(["case"]));
    expect(screen.getByRole("tab", { name: /call alerts/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /stop call alerts/i })).not.toBeInTheDocument();
  });

  it("is shown to someone who may stop calls, and opens from ?tab=call-alerts", () => {
    callAlertPermission.data = true;
    renderPageAt("/cases/case-1?tab=call-alerts");
    expect(screen.getByRole("tab", { name: /call alerts/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("call-alerts-tab-probe")).toHaveTextContent("case:case-1");
  });

  it("is hidden from everyone else, and a ?tab=call-alerts link falls back to Activities", async () => {
    renderPageAt("/cases/case-1?tab=call-alerts");
    expect(screen.queryByRole("tab", { name: /call alerts/i })).not.toBeInTheDocument();
    expect(screen.queryByTestId("call-alerts-tab-probe")).not.toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute("aria-selected", "true"),
    );
  });

  it("keeps a ?tab=call-alerts link while the answer loads, selecting nothing yet", () => {
    callAlertPermission.data = undefined;
    callAlertPermission.isSuccess = false;
    renderPageAt("/cases/case-1?tab=call-alerts");
    expect(screen.queryByRole("tab", { name: /call alerts/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("tab", { selected: true })).not.toBeInTheDocument();
    expect(screen.getByTestId("location-search-probe")).toHaveTextContent("tab=call-alerts");
  });

  it("when the permission check errors: shows the tab with a retryable error, keeps the ?tab link, fetches no chains", () => {
    callAlertPermission.data = undefined;
    callAlertPermission.isSuccess = false;
    callAlertPermission.isError = true;
    renderPageAt("/cases/case-1?tab=call-alerts");
    expect(screen.getByRole("tab", { name: /call alerts/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("We couldn't check whether you may see call alerts.")).toBeInTheDocument();
    expect(screen.queryByTestId("call-alerts-tab-probe")).not.toBeInTheDocument();
    expect(chainsHookCalls).not.toHaveBeenCalled();
    expect(screen.getByTestId("location-search-probe")).toHaveTextContent("tab=call-alerts");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(callAlertPermission.refetch).toHaveBeenCalledTimes(1);
  });

  it("remounts the Call alerts tab when the page moves to another case", async () => {
    callAlertPermission.data = true;
    renderPageAtCaseId("/cases/case-1?tab=call-alerts");
    const first = screen.getByTestId("call-alerts-tab-probe");
    expect(first).toHaveTextContent("case:case-1");
    const mount = first.getAttribute("data-mount");
    act(() => navigateMock("/cases/case-2?tab=call-alerts"));
    await waitFor(() => expect(screen.getByTestId("call-alerts-tab-probe")).toHaveTextContent("case:case-2"));
    expect(screen.getByTestId("call-alerts-tab-probe").getAttribute("data-mount")).not.toBe(mount);
  });

  it("is not offered on an announcement", () => {
    callAlertPermission.data = true;
    const detail = (id: string | undefined) => ({
      data: id ? { ...buildCase(id), caseType: "announcement" } : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    });
    useGetCsmCaseDetailMock.mockImplementation(detail);
    try {
      renderPageAt("/announcements/case-1?tab=call-alerts", "/announcements/:caseId");
      expect(screen.queryByRole("tab", { name: /call alerts/i })).not.toBeInTheDocument();
      expect(screen.queryByTestId("call-alerts-tab-probe")).not.toBeInTheDocument();
    } finally {
      useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
        ...detail(id),
        data: id ? buildCase(id) : undefined,
      }));
    }
  });
});

describe("CsmCaseDetailPage — canonical-route redirect carries ?tab= and #hash forward", () => {
  it("carries the current ?tab= and hash onto the canonical route when a case is opened on a non-canonical one", async () => {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? { ...buildCase(id), caseType: "service_request" } : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/cases/case-1?tab=attachments#entry-9"]}
        >
          <NavigateBridge />
          <LocationSearchProbe />
          <Routes>
            <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
            <Route
              path="/operations/service-requests/:caseId"
              element={<CsmCaseDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // `#entry-9` is a permalink fragment, so once the fixed
    // `permalinkForceRef` logic (see CsmCaseDetailPage.tsx) sees it on this
    // cold load it forces the tab to Activities regardless of the `?tab=`
    // the URL was opened with — same as any other cold load with a fragment,
    // canonical route or not. `setActiveTab`'s own `setSearchParams` call
    // doesn't preserve the hash, which is why it's gone from the settled
    // URL too; that's pre-existing behaviour of every tab switch, not new
    // here.
    await waitFor(() =>
      expect(screen.getByTestId("location-search-probe")).toHaveTextContent(
        "/operations/service-requests/case-1?tab=activities",
      ),
    );

    // Restore the default mock for every test after this one.
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? buildCase(id) : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
  });
});

describe("CsmCaseDetailPage — permalink fragment forces the Activities tab", () => {
  it("forces Activities on a cold load that already has a permalink fragment, even when ?tab= names a different tab", () => {
    renderPageAt("/cases/case-1?tab=attachments#entry-9");

    expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });
});

describe("CsmCaseDetailPage — dashless id normalization", () => {
  it("fetches the case detail with the dashed id and redirects the URL when the route carries a dashless id", async () => {
    useGetCsmCaseDetailMock.mockClear();
    navigateMock.mockClear();

    renderPageAtCaseId(`/cases/${DASHLESS_ID}`);

    // The underlying data-fetch hook must be called with the corrected,
    // dashed id, not the raw dashless one straight off the URL.
    expect(useGetCsmCaseDetailMock).toHaveBeenCalledWith(DASHED_ID);

    // Exercise the real router replacement: the address bar must actually
    // land on the dashed path, not just the mock being called with it.
    await waitFor(() =>
      expect(screen.getByTestId("location-probe")).toHaveTextContent(
        `/cases/${DASHED_ID}`,
      ),
    );
  });

  it("does not redirect or alter an already-dashed id", () => {
    useGetCsmCaseDetailMock.mockClear();
    navigateMock.mockClear();

    renderPageAtCaseId(`/cases/${DASHED_ID}`);

    expect(useGetCsmCaseDetailMock).toHaveBeenCalledWith(DASHED_ID);
    expect(navigateMock).not.toHaveBeenCalled();
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      `/cases/${DASHED_ID}`,
    );
  });
});

describe("CsmCaseDetailPage — tab label counts", () => {
  it("shows the time cards count on the 'Time tracking' tab, sourced from useCaseTimeCards", () => {
    renderPage();

    // Mocked useCaseTimeCards above returns 2 cards -- this was previously
    // always 0 because the count read `c.timeLogs.length`, and `timeLogs` is
    // hardcoded to `[]` in useGetCsmCaseDetail and never populated.
    expect(
      screen.getByRole("tab", { name: /time tracking \(2\)/i }),
    ).toBeInTheDocument();
  });

  it("shows the case's real total on a truncated time-cards page, not the fetched page size", () => {
    // A case with more time cards than the fetch page limit: only 2 cards
    // came back, but the case really has 9. The tab badge must read `total`,
    // not `cards.length`, or it under-reports the case's real count.
    useCaseTimeCardsMock.mockImplementation(() => ({
      data: { cards: [{}, {}], total: 9, truncated: true },
    }));

    renderPage();

    expect(
      screen.getByRole("tab", { name: /time tracking \(9\)/i }),
    ).toBeInTheDocument();
  });
});

describe("CsmCaseDetailPage — git internals off", () => {
  beforeEach(() => {
    gitInternalsEnabledMock.mockReturnValue(false);
    // The query is disabled while the flag is off: pending, never succeeded.
    productWorkItemsResult.value = { data: undefined, isSuccess: false, isPending: true };
  });
  afterEach(() => {
    gitInternalsEnabledMock.mockReturnValue(true);
    productWorkItemsResult.value = { data: null, isSuccess: true };
  });

  it("shows a Watchers tab and no Discussions tab while the disabled query stays pending", () => {
    renderPage();
    const names = screen.getAllByRole("tab").map((t) => t.textContent ?? "");
    expect(names.some((n) => /^watchers/i.test(n))).toBe(true);
    expect(names.some((n) => /^discussions/i.test(n))).toBe(false);
  });
});

describe("CsmCaseDetailPage — Product discussions tab", () => {
  afterEach(() => {
    productWorkItemsResult.value = { data: null, isSuccess: true };
  });

  it.each([
    ["while the list loads", { data: undefined, isSuccess: false, isPending: true }, "true"],
    ["after a server error", { data: undefined, isSuccess: false, error: { status: 500 } }, "true"],
    ["with a list", { data: [], isSuccess: true }, "true"],
    ["when the backend says the feature is off (404 -> null)", { data: null, isSuccess: true }, "false"],
    ["for a caller the list refuses (403)", { data: undefined, isSuccess: false, error: { status: 403 } }, "false"],
  ])("gives the action bar the git internals flag %s", (_, result, expected) => {
    productWorkItemsResult.value = result;
    renderPage();
    expect(screen.getByTestId("action-bar-git-internals")).toHaveTextContent(expected);
  });

  function tabNames(): string[] {
    return screen.getAllByRole("tab").map((t) => t.textContent ?? "");
  }

  it("lists the tabs in order, with Product discussions after Details and no Watchers tab", () => {
    productWorkItemsResult.value = { data: [{ id: "a" }], isSuccess: true };
    renderPage();
    const names = tabNames();
    const order = ["Activities", "Details", "Discussions", "Linked Items", "SLAs"];
    const positions = order.map((label) => names.findIndex((n) => n.startsWith(label)));
    expect(positions.every((i) => i >= 0)).toBe(true);
    expect([...positions].sort((x, y) => x - y)).toEqual(positions);
    expect(names.some((n) => /watchers/i.test(n))).toBe(false);
  });

  it("shows the count with two discussions, and the Linked Items count excludes them", () => {
    productWorkItemsResult.value = { data: [{ id: "a" }, { id: "b" }], isSuccess: true };
    renderPage();
    expect(screen.getByRole("tab", { name: "Discussions (2)" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Linked Items" })).toBeInTheDocument();
  });

  it("shows no count for an empty list", () => {
    productWorkItemsResult.value = { data: [], isSuccess: true };
    renderPage();
    expect(screen.getByRole("tab", { name: "Discussions" })).toBeInTheDocument();
  });

  it("is hidden when the feature is off (the list answers null)", () => {
    productWorkItemsResult.value = { data: null, isSuccess: true };
    renderPage();
    expect(screen.queryByRole("tab", { name: /^discussions/i })).toBeNull();
  });

  it("is hidden for a 403", () => {
    productWorkItemsResult.value = {
      data: undefined,
      isSuccess: false,
      error: Object.assign(new Error("forbidden"), { status: 403 }),
    } as never;
    renderPage();
    expect(screen.queryByRole("tab", { name: /^discussions/i })).toBeNull();
  });

  it("stays visible for another error", () => {
    productWorkItemsResult.value = {
      data: undefined,
      isSuccess: false,
      error: Object.assign(new Error("boom"), { status: 500 }),
    } as never;
    renderPage();
    expect(screen.getByRole("tab", { name: "Discussions" })).toBeInTheDocument();
  });

  it("is shown without a count while the list loads, and a deep link survives loading", () => {
    productWorkItemsResult.value = { data: undefined, isSuccess: false };
    renderPageAt("/cases/case-1?tab=product-discussions");
    expect(screen.getByRole("tab", { name: "Discussions" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByTestId("product-discussions-tab-probe")).toBeInTheDocument();
    expect(screen.getByTestId("location-search-probe")).toHaveTextContent("tab=product-discussions");
  });

  it("opens from ?tab=product-discussions and hands the case's write state to the tab", () => {
    productWorkItemsResult.value = { data: [{ id: "a" }], isSuccess: true };
    renderPageAt("/cases/case-1?tab=product-discussions");
    expect(screen.getByRole("tab", { name: /^discussions/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByTestId("product-discussions-tab-probe")).toHaveAttribute("data-case-id", "case-1");
  });

  it("falls back to Activities for ?tab=product-discussions once the feature is known to be off", async () => {
    productWorkItemsResult.value = { data: null, isSuccess: true };
    renderPageAt("/cases/case-1?tab=product-discussions");
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute("aria-selected", "true"),
    );
    expect(screen.queryByTestId("product-discussions-tab-probe")).toBeNull();
  });

  it("puts no product discussions or Patches under Linked Items", () => {
    productWorkItemsResult.value = { data: [{ id: "a" }, { id: "b" }], isSuccess: true };
    renderPageAt("/cases/case-1?tab=related");
    expect(screen.getByRole("tab", { name: /linked items/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByTestId("product-discussions-tab-probe")).toBeNull();
    expect(screen.queryByText("No product discussions linked to this case.")).toBeNull();
    expect(screen.queryByText(/^Patches/)).toBeNull();
  });

  it("an announcement has no Product discussions tab", () => {
    productWorkItemsResult.value = { data: [{ id: "a" }], isSuccess: true };
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? { ...buildCase(id), caseType: "announcement" } : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
    renderPageAt("/announcements/case-1", "/announcements/:caseId");
    expect(screen.queryByRole("tab", { name: /^discussions/i })).toBeNull();
    // Announcements had no Watchers tab, so Details shows no Watchers card either.
    fireEvent.click(screen.getByRole("tab", { name: /^details/i }));
    expect(screen.queryByTestId("watchers-widget")).toBeNull();
    useGetCsmCaseDetailMock.mockImplementation((defaultId: string | undefined) => ({
      data: defaultId ? buildCase(defaultId) : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
  });
});

describe("CsmCaseDetailPage — onboarding chip", () => {
  it("does not render when the project has no onboarding engagement", () => {
    useGetProjectMock.mockImplementation(() => ({
      data: { onboardingStatus: undefined, onboardingOwner: null },
      isLoading: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderPage();

    expect(screen.queryByText("Onboarding")).not.toBeInTheDocument();
  });

  it("does not render for a non-'In-Progress' onboarding status", () => {
    useGetProjectMock.mockImplementation(() => ({
      data: {
        onboardingStatus: "Not-Started",
        onboardingOwner: { id: "user-1", name: "Jane Doe", email: "jane.doe@example.com" },
      },
      isLoading: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderPage();

    expect(screen.queryByText("Onboarding")).not.toBeInTheDocument();
  });

  it("renders with the owner's name in the tooltip when onboarding is in progress", async () => {
    useGetProjectMock.mockImplementation(() => ({
      data: {
        onboardingStatus: "In-Progress",
        onboardingOwner: { id: "user-1", name: "Jane Doe", email: "jane.doe@example.com" },
      },
      isLoading: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderPage();

    const chip = screen.getByText("Onboarding");
    expect(chip).toBeInTheDocument();
    fireEvent.mouseOver(chip);
    expect(
      await screen.findByText("Onboarding owner: Jane Doe"),
    ).toBeInTheDocument();
  });

  it("renders with an 'Unassigned' tooltip when onboarding is in progress but no owner is set", async () => {
    useGetProjectMock.mockImplementation(() => ({
      data: { onboardingStatus: "In-Progress", onboardingOwner: null },
      isLoading: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderPage();

    const chip = screen.getByText("Onboarding");
    expect(chip).toBeInTheDocument();
    fireEvent.mouseOver(chip);
    expect(
      await screen.findByText("Onboarding owner: Unassigned"),
    ).toBeInTheDocument();
  });
});

describe("CsmCaseDetailPage — auto-closure hold chip", () => {
  function renderWithAutoclosure(
    autoclosureStep: string | undefined,
    autoclosureStateTime: string | undefined,
  ): void {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      ...(defaultCaseDetailImpl(id) as object),
      data: id
        ? { ...buildCase(id), autoclosureStep, autoclosureStateTime }
        : undefined,
    }));
    renderPage();
  }

  it("shows the hold chip with its date for a case that is on hold", () => {
    renderWithAutoclosure("ON_HOLD", "2099-06-15T00:00:00.000Z");

    // The held calendar day, not a date-time shifted into the viewer's
    // timezone (which reads as the previous evening west of UTC).
    expect(screen.getByText("On hold until Jun 15, 2099")).toBeInTheDocument();
  });

  it("shows no hold chip while the case is only counting down to auto-closure", () => {
    // FIRST_COMMENT / SECOND_COMMENT are later stages of the same sequence,
    // not a pause; their state time is when the next stage fires, so an "On
    // hold until" chip would be wrong for the thousands of cases sitting there.
    for (const step of ["FIRST_COMMENT", "SECOND_COMMENT", "DEFAULT"]) {
      renderWithAutoclosure(step, "2099-06-15T00:00:00.000Z");
      expect(screen.queryByText(/On hold until/)).not.toBeInTheDocument();
      expect(screen.queryByText("On auto-closure hold")).not.toBeInTheDocument();
      cleanup();
    }
  });

  it("shows no hold chip for a case with no auto-closure step at all", () => {
    renderWithAutoclosure(undefined, undefined);

    expect(screen.queryByText(/On hold until/)).not.toBeInTheDocument();
  });
});

describe("CsmCaseDetailPage — managed cloud and onboarding banners", () => {
  const MANAGED_TITLE = "This is a WSO2 Managed Cloud deployment";
  const ONBOARDING_TITLE = "Customer onboarding in progress";

  function mockProject(data: Record<string, unknown> | undefined): void {
    useGetProjectMock.mockImplementation(() => ({
      data,
      isLoading: false,
      refetch: vi.fn(),
      isFetching: false,
    }));
  }

  it("shows only the managed cloud banner for a managed cloud project", () => {
    mockProject({ subscriptionType: "managed_cloud_subscription" });
    renderPage();

    expect(screen.getByText(MANAGED_TITLE)).toBeInTheDocument();
    expect(
      screen.getByText(/Check with the WSO2 MS team instead/),
    ).toBeInTheDocument();
    expect(screen.getByText(/Do not move the case to Awaiting info/)).toBeInTheDocument();
    expect(screen.queryByText(ONBOARDING_TITLE)).not.toBeInTheDocument();
  });

  it("shows the onboarding banner with the owner's name when onboarding is in progress", () => {
    mockProject({
      onboardingStatus: "In-Progress",
      onboardingOwner: { id: "user-1", name: "Jane Doe", email: "jane.doe@example.com" },
    });
    renderPage();

    expect(screen.getByText(ONBOARDING_TITLE)).toBeInTheDocument();
    expect(screen.getByText(/onboarding owner \(Jane Doe\)/)).toBeInTheDocument();
    expect(screen.queryByText(MANAGED_TITLE)).not.toBeInTheDocument();
  });

  it("falls back to 'Unassigned' in the onboarding banner when no owner is set", () => {
    mockProject({ onboardingStatus: "In-Progress", onboardingOwner: null });
    renderPage();

    expect(screen.getByText(/onboarding owner \(Unassigned\)/)).toBeInTheDocument();
  });

  it("shows both banners when the project is managed cloud and onboarding is in progress", () => {
    mockProject({
      subscriptionType: "managed_cloud_subscription",
      onboardingStatus: "In-Progress",
    });
    renderPage();

    expect(screen.getByText(MANAGED_TITLE)).toBeInTheDocument();
    expect(screen.getByText(ONBOARDING_TITLE)).toBeInTheDocument();
    // Routine guidance must not announce assertively to screen readers.
    expect(screen.getByTestId("case-managed-cloud-banner")).toHaveAttribute("role", "status");
    expect(screen.getByTestId("case-onboarding-banner")).toHaveAttribute("role", "status");
  });

  it("shows no banner for a project that is neither", () => {
    mockProject({ subscriptionType: "subscription", onboardingStatus: undefined });
    renderPage();

    expect(screen.queryByText(MANAGED_TITLE)).not.toBeInTheDocument();
    expect(screen.queryByText(ONBOARDING_TITLE)).not.toBeInTheDocument();
  });

  it("shows no banner while the project has not loaded", () => {
    mockProject(undefined);
    renderPage();

    expect(screen.queryByText(MANAGED_TITLE)).not.toBeInTheDocument();
    expect(screen.queryByText(ONBOARDING_TITLE)).not.toBeInTheDocument();
  });

  it.each(["Completed", "Not-Applicable", "Not-Started"])(
    "shows no onboarding banner for onboarding status %s",
    (status) => {
      mockProject({ onboardingStatus: status });
      renderPage();

      expect(screen.queryByText(ONBOARDING_TITLE)).not.toBeInTheDocument();
    },
  );

  it("shows no banner on an announcement even when the project qualifies for both", () => {
    mockProject({
      subscriptionType: "managed_cloud_subscription",
      onboardingStatus: "In-Progress",
    });
    renderCaseDetailPage(
      "/announcements/case-1",
      "/announcements/:caseId",
      "announcement",
      "<p>Advisory</p>",
    );

    expect(screen.queryByText(MANAGED_TITLE)).not.toBeInTheDocument();
    expect(screen.queryByText(ONBOARDING_TITLE)).not.toBeInTheDocument();
  });
});

describe("CsmCaseDetailPage — time-card edit dialog reset on case change", () => {
  it("stops showing the previous case's edit dialog once the route moves to a new case", () => {
    renderPage();

    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/cases/case-1",
    );

    // Switch to the "Time tracking" tab, where CaseTimeCardsPanel (stubbed
    // above) lives, and open the edit dialog for a card on case-1.
    fireEvent.click(screen.getByRole("tab", { name: /time tracking/i }));
    fireEvent.click(
      screen.getByRole("button", { name: /edit fake time card/i }),
    );

    expect(screen.getByTestId("log-time-card-dialog-probe")).toHaveTextContent(
      "editingCardId=card-1 caseId=case-1",
    );

    // Navigate to a different case through a real router transition (same
    // route, only :caseId changes — this page stays mounted, so the
    // render-time reset block is what has to run).
    fireEvent.click(screen.getByRole("button", { name: /go to case 2/i }));

    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/cases/case-2",
    );

    // Without `setEditTimeCard(null)` in the reset block, the dialog would
    // still be mounted here, showing case-1's card while the rest of the
    // page has already moved on to case-2.
    expect(
      screen.queryByTestId("log-time-card-dialog-probe"),
    ).not.toBeInTheDocument();
  });
});

describe("CsmCaseDetailPage — upload progress scoped to the case it belongs to", () => {
  afterEach(() => {
    // Restore the shared mock's default (idle) return value so later tests
    // in this file aren't affected by an override left behind here.
    usePostCsmCaseAttachmentMock.mockReturnValue({
      mutate: vi.fn(),
      mutateAsync: vi.fn(),
      isPending: false,
      isError: false,
      error: null,
      variables: undefined,
      uploadProgress: null,
    });
  });

  it("does not show a case-1 upload in progress once the page has navigated to case-2", () => {
    // `postAttachment` is a single mutation object shared across renders of
    // this page — it doesn't know or care which case's AttachmentsWidget is
    // currently on screen. Simulate an upload still in flight for case-1
    // by returning pending state whose `variables.caseId` is "case-1".
    usePostCsmCaseAttachmentMock.mockReturnValue({
      mutate: vi.fn(),
      mutateAsync: vi.fn(),
      isPending: true,
      isError: false,
      error: null,
      variables: { caseId: "case-1", file: new File([], "x.txt") },
      uploadProgress: 42,
    });

    renderPage();

    // Switch to the Attachments tab on case-1: the in-flight upload belongs
    // here, so the widget should show it.
    fireEvent.click(screen.getByRole("tab", { name: /^attachments$/i }));
    expect(screen.getByTestId("attachments-widget-probe")).toHaveTextContent(
      "uploading=true uploadProgress=42 uploadError=null",
    );

    // Navigate to case-2 through a real router transition (same route, only
    // :caseId changes — this page stays mounted, and `postAttachment`'s
    // pending state is still for case-1's upload). Re-select the
    // Attachments tab, since the tab lives in the URL's `?tab=` and a plain
    // `/cases/case-2` navigation (no `?tab=`) resets it to the default.
    fireEvent.click(screen.getByRole("button", { name: /go to case 2/i }));
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/cases/case-2",
    );
    fireEvent.click(screen.getByRole("tab", { name: /^attachments$/i }));

    // Case-1's still-pending upload must not leak into case-2's widget.
    expect(screen.getByTestId("attachments-widget-probe")).toHaveTextContent(
      "uploading=false uploadProgress=null uploadError=null",
    );
  });

  it("does not show a case-1 upload error once the page has navigated to case-2", () => {
    // Same shared-mutation-object hazard as above, but for a failed upload:
    // `postAttachment.isError` stays true (React Query keeps the last
    // mutation's error state until the next mutate call) even after the
    // widget on screen has moved to a different case's attachments.
    usePostCsmCaseAttachmentMock.mockReturnValue({
      mutate: vi.fn(),
      mutateAsync: vi.fn(),
      isPending: false,
      isError: true,
      error: new Error("Could not upload the attachment."),
      variables: { caseId: "case-1", file: new File([], "x.txt") },
      uploadProgress: null,
    });

    renderPage();

    // Switch to the Attachments tab on case-1: the failed upload belongs
    // here, so the widget should show the error.
    fireEvent.click(screen.getByRole("tab", { name: /^attachments$/i }));
    expect(screen.getByTestId("attachments-widget-probe")).toHaveTextContent(
      "uploading=false uploadProgress=null uploadError=Could not upload the attachment.",
    );

    // Navigate to case-2 through a real router transition (same route, only
    // :caseId changes — this page stays mounted, and `postAttachment`'s
    // error state is still for case-1's failed upload).
    fireEvent.click(screen.getByRole("button", { name: /go to case 2/i }));
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/cases/case-2",
    );
    fireEvent.click(screen.getByRole("tab", { name: /^attachments$/i }));

    // Case-1's stale upload error must not leak into case-2's widget.
    expect(screen.getByTestId("attachments-widget-probe")).toHaveTextContent(
      "uploading=false uploadProgress=null uploadError=null",
    );
  });
});
// Fires real navigate() calls between case-1 and case-2, both directions —
// the A -> B -> A regression below needs a return trip, unlike
// NavigateToCaseTwoButton (one-way, used by the simpler dialog-reset tests).
function NavigateBetweenCasesButtons(): JSX.Element {
  const navigate = useNavigate();
  return (
    <>
      <button type="button" onClick={() => navigate("/cases/case-2")}>
        Go to case 2
      </button>
      <button type="button" onClick={() => navigate("/cases/case-1")}>
        Go to case 1
      </button>
    </>
  );
}

describe("CsmCaseDetailPage — request-update stale-callback guard", () => {
  it("ignores a request-update response that arrives after navigating away and back to the same case", () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/cases/case-1"]}>
          <NavigateBetweenCasesButtons />
          <LocationProbe />
          <Routes>
            <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Open the dialog and submit while still on case-1; capture the mutate
    // options instead of letting the mock resolve immediately, so the
    // response can be replayed later — simulating a slow network response.
    fireEvent.click(screen.getByRole("button", { name: /stub open request update/i }));
    fireEvent.click(screen.getByRole("button", { name: /stub save request update/i }));
    expect(requestCaseUpdateMutateMock).toHaveBeenCalledTimes(1);
    const [, mutateOptions] = requestCaseUpdateMutateMock.mock.calls[0] as [
      unknown,
      { onSuccess: () => void },
    ];

    // Navigate away and back to case-1 — a real round trip, not a no-op:
    // caseId is identical before and after, which is exactly what a plain
    // caseId comparison in the mutation guard can't tell apart from "never
    // left". The view token (bumped on every transition, including this
    // return trip) is what makes the guard correctly treat the pending
    // request as stale here.
    fireEvent.click(screen.getByRole("button", { name: /go to case 2/i }));
    fireEvent.click(screen.getByRole("button", { name: /go to case 1/i }));
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/cases/case-1",
    );

    // The delayed response for the *original* case-1 visit arrives now.
    act(() => {
      mutateOptions.onSuccess();
    });

    // A caseId-only guard would treat this as still current (case-1 ==
    // case-1) and show the success toast; the view-token guard correctly
    // drops it since this is a different visit to case-1 than the one that
    // submitted the request.
    expect(
      screen.queryByText(/update request posted/i),
    ).not.toBeInTheDocument();
  });
});

// An announcement's own body never arrives as the Activities feed's opening
// comment the way it does for every other case type — it has to be rendered
// directly (see the note above the description card in the page).
function renderCaseDetailPage(
  path: string,
  routePattern: string,
  caseType: BeCaseType | undefined,
  description: string,
  state?: BeCaseState,
): ReturnType<typeof render> {
  useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
    data: id ? buildCase(id, { caseType, description, state }) : undefined,
    isLoading: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
    isFetching: false,
    dataUpdatedAt: 0,
  }));
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path={routePattern} element={<CsmCaseDetailPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("CsmCaseDetailPage — announcement description rendering", () => {
  it("renders the case description inline in the activity timeline for an announcement, attributed to the creator with no role chip", () => {
    renderCaseDetailPage(
      "/announcements/case-1",
      "/announcements/:caseId",
      "announcement",
      "<p>Long advisory content</p>",
    );

    expect(screen.getByText("Long advisory content")).toBeInTheDocument();
    // Not just presence — the synthetic entry must render below the
    // Activity timeline heading, not above or interleaved with it.
    expect(
      screen
        .getByText("Activity timeline")
        .compareDocumentPosition(screen.getByText("Long advisory content")) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    // Rendered as a comment-like bubble attributed to the case creator
    // (falls back to the customer context's primary contact in this
    // fixture), not a visually distinct "Description" card.
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
    expect(screen.queryByText("Description")).not.toBeInTheDocument();
    // The synthetic entry carries `authorRole: "customer"` only to pick the
    // neutral avatar styling — the real role is unknown, so no role chip
    // ("Customer"/"WSO2"/etc.) should render for it.
    expect(screen.queryByText("Customer")).not.toBeInTheDocument();
  });

  it("also injects the description as a synthetic comment entry on the Activities tab for a non-announcement case whose description isn't echoed anywhere", () => {
    // A plain case reaches the same synthetic entry via
    // `descriptionEchoedInOriginComment` rather than the isAnnouncement
    // carve-out — with no comments loaded (the default mock), there's no
    // origin comment to echo the description, so it must still show up here
    // instead of leaving it findable only on the Details tab.
    renderCaseDetailPage(
      "/cases/case-1",
      "/cases/:caseId",
      "case",
      "<p>Long advisory content</p>",
    );

    expect(screen.getByText("Long advisory content")).toBeInTheDocument();
    expect(screen.queryByText("Description")).not.toBeInTheDocument();
  });

  it("does not inject a synthetic entry on the Activities tab for a non-announcement case whose origin comment already echoes the description", () => {
    useGetCsmCaseCommentsMock.mockImplementation(() => ({
      data: [
        {
          id: "comment-1",
          caseId: "case-1",
          authorName: "Jane Doe",
          authorRole: "customer",
          bodyHtml: "<p>Long advisory content</p>",
          createdAt: "2026-01-01T00:00:00Z",
        },
      ],
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderCaseDetailPage(
      "/cases/case-1",
      "/cases/:caseId",
      "case",
      "<p>Long advisory content</p>",
    );

    // Only the real comment's copy of the content renders, not a second
    // (synthetic) copy — the real comment already covers it.
    expect(screen.getAllByText("Long advisory content")).toHaveLength(1);
  });

  it("does not inject a synthetic entry for an announcement whose origin comment already echoes the description", () => {
    // Regression guard: `safeComments` gates purely on
    // `descriptionEchoedInOriginComment`, with no separate `isAnnouncement`
    // carve-out — if announcement creation ever starts producing a real
    // echoed origin comment (it doesn't today), this must still suppress the
    // synthetic entry rather than always appending it for announcements.
    useGetCsmCaseCommentsMock.mockImplementation(() => ({
      data: [
        {
          id: "comment-1",
          caseId: "case-1",
          authorName: "Jane Doe",
          authorRole: "customer",
          bodyHtml: "<p>Long advisory content</p>",
          createdAt: "2026-01-01T00:00:00Z",
        },
      ],
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderCaseDetailPage(
      "/announcements/case-1",
      "/announcements/:caseId",
      "announcement",
      "<p>Long advisory content</p>",
    );

    expect(screen.getAllByText("Long advisory content")).toHaveLength(1);
  });

  it("renders nothing when an announcement has a blank description", () => {
    renderCaseDetailPage(
      "/announcements/case-1",
      "/announcements/:caseId",
      "announcement",
      "",
    );

    expect(screen.queryByText("Description")).not.toBeInTheDocument();
  });
});

// The comment/work-note composer used to be suppressed outright for
// announcements (`isAnnouncement ? null : …`) — the entity now accepts
// replies on an announcement the same as any other open case (see the
// backend's announcement carve-out in CreateCaseComment), so the page must
// show the same collapsed-until-clicked composer toggle it already shows for
// a plain case, and only gate it on the case being closed.
describe("CsmCaseDetailPage — announcement comment composer", () => {
  it("shows the collapsed 'Add comment' toggle for an open announcement and reveals the composer on click", () => {
    renderCaseDetailPage(
      "/announcements/case-1",
      "/announcements/:caseId",
      "announcement",
      "<p>Advisory content</p>",
      "open",
    );

    const toggle = screen.getByRole("button", {
      name: /compose a reply to the customer/i,
    });
    expect(toggle).toBeEnabled();

    // Composer content itself is a mocked stub (see the CsmCaseCommentInput
    // mock above) — what this page owns is the reveal chrome around it: the
    // "Reply" header and its Cancel action only exist once composerOpen is
    // true.
    expect(screen.queryByText("Reply")).not.toBeInTheDocument();
    fireEvent.click(toggle);
    expect(screen.getByText("Reply")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /cancel/i }),
    ).toBeInTheDocument();
  });

  it("disables the 'Add comment' toggle for a closed announcement", () => {
    renderCaseDetailPage(
      "/announcements/case-1",
      "/announcements/:caseId",
      "announcement",
      "<p>Advisory content</p>",
      "closed",
    );

    const toggle = screen.getByRole("button", {
      name: /this case is closed — comments and work notes are read-only/i,
    });
    expect(toggle).toBeDisabled();
  });
});

describe("CsmCaseDetailPage — who may de-escalate", () => {
  const empty = { escalations: [], currentNotifiedUsers: [], teamLeads: [], deescalators: [] };
  afterEach(() => {
    currentUserRoles.value = ["cs_engineer"];
    escalationHistory.value = empty;
  });

  function showEscalatedCase(): void {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      ...(defaultCaseDetailImpl(id) as object),
      data: id ? { ...buildCase(id), escalationLevel: "2" } : undefined,
    }));
    renderPageAt("/cases/case-1?tab=escalation");
  }
  const canDeescalate = (): string | null =>
    screen.getByTestId("escalation-widget-probe").getAttribute("data-can-deescalate");
  const me = { id: CURRENT_USER_ID, email: "jane.doe@example.com" };

  it("a team lead with an escalation role may de-escalate", () => {
    escalationHistory.value = { ...empty, teamLeads: [me] };
    showEscalatedCase();
    expect(canDeescalate()).toBe("true");
  });

  it("a team lead with no escalation role may not", () => {
    currentUserRoles.value = ["viewer"];
    escalationHistory.value = { ...empty, teamLeads: [me] };
    showEscalatedCase();
    expect(canDeescalate()).toBe("false");
  });

  it("somebody an admin named may, with no escalation role", () => {
    currentUserRoles.value = ["viewer"];
    escalationHistory.value = { ...empty, deescalators: [me] };
    showEscalatedCase();
    expect(canDeescalate()).toBe("true");
  });

  it("somebody who is neither a team lead nor named may not, even with an escalation role", () => {
    showEscalatedCase();
    expect(canDeescalate()).toBe("false");
  });
});

describe("CsmCaseDetailPage — role-based controls", () => {
  afterEach(() => {
    currentUserRoles.value = ["cs_engineer"];
  });

  it("a CS engineer sees the action bar and the reply composer", () => {
    renderPage();
    expect(screen.getByRole("button", { name: /stub request info/i })).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /compose a reply|add an internal work note/i }),
    ).toBeInTheDocument();
  });

  it("a CS engineer's composer is not locked to internal notes", () => {
    renderPage();
    fireEvent.click(
      screen.getByRole("button", { name: /compose a reply|add an internal work note/i }),
    );
    const probe = screen.getByTestId("comment-input-probe");
    expect(probe.getAttribute("data-public-reason")).not.toMatch(/only add internal work notes/i);
    expect(probe).toHaveAttribute("data-attachments-disabled", "false");
  });

  it("a viewer is read-only: neither the action bar nor any composer", () => {
    currentUserRoles.value = ["viewer"];
    renderPage();
    expect(screen.queryByRole("button", { name: /stub request info/i })).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /compose a reply|add an internal work note/i }),
    ).not.toBeInTheDocument();
  });

  it("a worknote_creator has no action bar and can only add an internal work note", () => {
    // Includes the role set a viewer holds in practice: viewer plus a few
    // specialised read/act roles, with worknote_creator adding the one comment.
    for (const roles of [
      ["worknote_creator"],
      ["viewer", "escalator", "attachment_downloader", "usage_metrics_viewer", "timecard_approver", "worknote_creator"],
    ]) {
      currentUserRoles.value = roles;
      const { unmount } = renderPage();
      expect(screen.queryByRole("button", { name: /stub request info/i })).not.toBeInTheDocument();
      // Never offered a customer-visible reply, only the internal note.
      expect(screen.queryByRole("button", { name: /compose a reply/i })).not.toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: /add an internal work note/i }));
      // The composer is locked to internal notes, with no attachments.
      const probe = screen.getByTestId("comment-input-probe");
      expect(probe).toHaveAttribute(
        "data-public-reason",
        "You can only add internal work notes on this case.",
      );
      expect(probe).toHaveAttribute("data-attachments-disabled", "true");
      unmount();
    }
  });

  it("an escalator role alone does not unlock replying or changing the case", () => {
    currentUserRoles.value = ["escalator"];
    renderPage();
    expect(screen.queryByRole("button", { name: /stub request info/i })).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /compose a reply|add an internal work note/i }),
    ).not.toBeInTheDocument();
  });

  it("the Time tracking tab needs CS engineer, admin or the time-card approver role", () => {
    for (const role of ["viewer", "escalator", "attachment_downloader"]) {
      currentUserRoles.value = [role];
      const { unmount } = renderPage();
      expect(screen.queryByRole("tab", { name: /time tracking/i })).not.toBeInTheDocument();
      unmount();
    }
    for (const role of ["cs_engineer", "admin", "timecard_approver"]) {
      currentUserRoles.value = [role];
      const { unmount } = renderPage();
      expect(screen.getByRole("tab", { name: /time tracking/i })).toBeInTheDocument();
      unmount();
    }
  });

  it("a ?tab=time deep link falls back to Activities for a user without time-card access", () => {
    currentUserRoles.value = ["viewer"];
    renderPageAt("/cases/case-1?tab=time");
    expect(screen.queryByRole("tab", { name: /time tracking/i })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute("aria-selected", "true");
  });

  it("a ?tab=time deep link stays on Time tracking for a user with time-card access", () => {
    for (const role of ["cs_engineer", "timecard_approver"]) {
      currentUserRoles.value = [role];
      const { unmount } = renderPageAt("/cases/case-1?tab=time");
      expect(screen.getByRole("tab", { name: /time tracking/i })).toHaveAttribute("aria-selected", "true");
      unmount();
    }
  });

  it("windows the activity timeline to 50 entries, and 'Load all' (left of Refresh) lifts the window then hides", () => {
    renderPage();
    const feed = screen.getByTestId("case-activities-feed-probe");
    expect(feed).toHaveAttribute("data-limit", "50");

    const loadAll = screen.getByRole("button", { name: "Load all activity timeline entries" });
    const refresh = screen.getByRole("button", { name: "Refresh activity timeline" });
    // Immediately to the left of Refresh.
    expect(
      loadAll.compareDocumentPosition(refresh) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    fireEvent.click(loadAll);
    expect(screen.getByTestId("case-activities-feed-probe")).toHaveAttribute(
      "data-limit",
      "Infinity",
    );
    expect(
      screen.queryByRole("button", { name: "Load all activity timeline entries" }),
    ).not.toBeInTheDocument();
  });

  it("enables the case feedback query only for a closed case, and refresh never refetches it otherwise", () => {
    const withState = (state: string) =>
      useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
        ...(defaultCaseDetailImpl(id) as object),
        data: id ? { ...buildCase(id), state } : undefined,
      }));
    const refreshLabel = { name: "Refresh activity timeline" };

    withState("open");
    useGetCsmCaseFeedbackMock.mockClear();
    refetchCaseFeedbackMock.mockClear();
    let view = renderPage();
    expect(useGetCsmCaseFeedbackMock).toHaveBeenCalled();
    for (const call of useGetCsmCaseFeedbackMock.mock.calls) expect(call[1]).toBe(false);
    fireEvent.click(screen.getByRole("button", refreshLabel));
    expect(refetchCaseFeedbackMock).not.toHaveBeenCalled();
    view.unmount();

    // Case detail not loaded yet: stays disabled.
    useGetCsmCaseDetailMock.mockImplementation(() => ({
      ...(defaultCaseDetailImpl(undefined) as object),
      isLoading: true,
    }));
    useGetCsmCaseFeedbackMock.mockClear();
    view = renderPage();
    for (const call of useGetCsmCaseFeedbackMock.mock.calls) expect(call[1]).toBe(false);
    view.unmount();

    withState("closed");
    useGetCsmCaseFeedbackMock.mockClear();
    view = renderPage();
    expect(useGetCsmCaseFeedbackMock.mock.calls.at(-1)?.[1]).toBe(true);
    fireEvent.click(screen.getByRole("button", refreshLabel));
    expect(refetchCaseFeedbackMock).toHaveBeenCalledTimes(1);
  });

  it("a viewer's own note offers no edit or delete (both are write-only on the backend)", () => {
    for (const [role, expected] of [["viewer", "false"], ["cs_engineer", "true"]] as const) {
      currentUserRoles.value = [role];
      const { unmount } = renderPage();
      const feed = screen.getByTestId("case-activities-feed-probe");
      expect(feed).toHaveAttribute("data-can-edit", expected);
      expect(feed).toHaveAttribute("data-can-delete", expected);
      unmount();
    }
  });

  it("the Call requests tab is read-only for a viewer", () => {
    for (const [role, expected] of [["viewer", "true"], ["cs_engineer", "false"]] as const) {
      currentUserRoles.value = [role];
      const { unmount } = renderPage();
      fireEvent.click(screen.getByRole("tab", { name: /call requests/i }));
      expect(screen.getByTestId("call-requests-widget-probe")).toHaveAttribute("data-read-only", expected);
      unmount();
    }
  });

  it("linked incidents (an Operations read) are not requested or shown for a viewer", () => {
    currentUserRoles.value = ["viewer"];
    const { unmount } = renderPage();
    fireEvent.click(screen.getByRole("tab", { name: /linked items/i }));
    expect(screen.queryByTestId("linked-incidents-list-probe")).not.toBeInTheDocument();
    unmount();

    currentUserRoles.value = ["cs_engineer"];
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: /linked items/i }));
    expect(screen.getByTestId("linked-incidents-list-probe")).toBeInTheDocument();
  });

  it("a user with no roles sees no controls", () => {
    currentUserRoles.value = [];
    renderPage();
    expect(screen.queryByRole("button", { name: /stub request info/i })).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /compose a reply|add an internal work note/i }),
    ).not.toBeInTheDocument();
  });

  it("gates Export as PDF on canWrite", () => {
    currentUserRoles.value = ["cs_engineer"];
    const { unmount } = renderPage();
    expect(screen.getByRole("button", { name: /export as pdf/i })).toBeInTheDocument();
    unmount();

    currentUserRoles.value = ["viewer"];
    renderPage();
    expect(screen.queryByRole("button", { name: /export as pdf/i })).not.toBeInTheDocument();
  });

  it("the Recalculate SLA button on the SLA tab is admin-only", () => {
    currentUserRoles.value = ["admin"];
    const { unmount } = renderPageAt("/cases/case-1?tab=sla");
    expect(screen.getByRole("button", { name: /recalculate sla/i })).toBeInTheDocument();
    unmount();

    currentUserRoles.value = ["cs_engineer"];
    renderPageAt("/cases/case-1?tab=sla");
    expect(screen.queryByRole("button", { name: /recalculate sla/i })).not.toBeInTheDocument();
  });

  it("clicking Recalculate SLA triggers the recalculation", () => {
    currentUserRoles.value = ["admin"];
    recalcCaseSlaMutateAsyncMock.mockResolvedValue({ hasHistory: true, clocks: [] });
    renderPageAt("/cases/case-1?tab=sla");

    fireEvent.click(screen.getByRole("button", { name: /recalculate sla/i }));

    expect(recalcCaseSlaMutateAsyncMock).toHaveBeenCalledTimes(1);
  });

  it("gates the service-request create control on canWrite, not just isClosed", () => {
    currentUserRoles.value = ["viewer"];
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: /linked items/i }));
    expect(screen.getByTestId("linked-service-requests-widget-probe")).toHaveAttribute(
      "data-create-disabled",
      "true",
    );
  });
});

describe("CsmCaseDetailPage — Request details card", () => {
  function mockCaseType(caseType?: string): void {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? { ...buildCase(id), caseType } : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
  }

  afterEach(() => {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? buildCase(id) : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
  });

  it("renders the card in the Details tab of a service request", () => {
    mockCaseType("service_request");

    renderPageAt(
      "/operations/service-requests/case-1?tab=details",
      "/operations/service-requests/:caseId",
    );

    expect(screen.getByTestId("request-details-widget")).toBeInTheDocument();
  });

  it("does not render the card in the Details tab of a plain case", () => {
    mockCaseType(undefined);

    renderPageAt("/cases/case-1?tab=details");

    expect(
      screen.queryByTestId("request-details-widget"),
    ).not.toBeInTheDocument();
  });

  // Not covered here: a service request opened through the generic
  // /cases/:id route. The page's canonical-redirect gate bounces it to
  // /operations/service-requests/:id behind a skeleton before any tab body
  // renders, so `caseType`'s half of the signal can't be observed from that
  // entry point. It is the same `isServiceRequest` value either way — the
  // page computes it once (route || caseType) and this card reuses it.
});

describe("CsmCaseDetailPage — Watchers card in Details", () => {
  function openWatchers(): void {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id
        ? {
            ...buildCase(id),
            watchers: [
              {
                id: WATCHER_ID,
                name: "Jane Doe",
                email: "jane.doe@example.com",
              },
            ],
          }
        : undefined,
      isLoading: false,
      isError: false,
    }));
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: /^details$/i }));
  }

  describe("?tab=watchers", () => {
    const scrollIntoViewMock = vi.fn();
    let original: typeof Element.prototype.scrollIntoView;
    beforeEach(() => {
      original = Element.prototype.scrollIntoView;
      Element.prototype.scrollIntoView = scrollIntoViewMock;
      scrollIntoViewMock.mockReset();
    });
    afterEach(() => {
      Element.prototype.scrollIntoView = original;
    });

    it("opens Details, renders the watchers card there and scrolls to it once", async () => {
      renderPageAt("/cases/case-1?tab=watchers");
      expect(await screen.findByTestId("watchers-widget")).toBeInTheDocument();
      expect(screen.getByRole("tab", { name: /^details$/i })).toHaveAttribute("aria-selected", "true");
      await waitFor(() => expect(scrollIntoViewMock).toHaveBeenCalledTimes(1));
      expect(scrollIntoViewMock.mock.instances[0]).toBe(document.getElementById("case-watchers"));
      expect(screen.getByTestId("location-search-probe")).toHaveTextContent("tab=details");
    });

    it("does not scroll when Details is opened normally", () => {
      renderPageAt("/cases/case-1?tab=details");
      expect(screen.getByTestId("watchers-widget")).toBeInTheDocument();
      expect(scrollIntoViewMock).not.toHaveBeenCalled();
    });
  });

  it("renders the watch list as a case's, so the last-watcher rule applies", () => {
    openWatchers();
    expect(screen.getByTestId("watchers-widget")).toHaveAttribute(
      "data-entity-kind",
      "case",
    );
  });

  // Watchers is a card in Details with git internals on, and its own tab with it off.
  function openWatchersOfCase(state: "open" | "closed", gitInternals: boolean): void {
    gitInternalsEnabledMock.mockReturnValue(gitInternals);
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? buildCase(id, { state }) : undefined,
      isLoading: false,
      isError: false,
    }));
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: gitInternals ? /^details$/i : /watchers/i }));
  }

  describe.each([
    ["the Details card", true],
    ["the Watchers tab", false],
  ])("in %s", (_layout, gitInternals) => {
    afterEach(() => {
      gitInternalsEnabledMock.mockReturnValue(true);
    });

    it("offers Follow (hands the widget the viewer's id) on an open case", () => {
      openWatchersOfCase("open", gitInternals);
      expect(screen.getByTestId("watchers-widget").getAttribute("data-current-user-id")).not.toBe("");
    });

    it("offers no Follow/Unfollow on a closed case (the widget gets no viewer id)", () => {
      openWatchersOfCase("closed", gitInternals);
      expect(screen.getByTestId("watchers-widget")).toHaveAttribute("data-current-user-id", "");
    });
  });

  it("PATCHes only the added user, never a whole list that could drop a concurrent watcher", () => {
    openWatchers();
    fireEvent.click(screen.getByRole("button", { name: /stub add watcher/i }));

    expect(patchCaseMutateMock).toHaveBeenCalledWith(
      { addWatchers: [NEW_WATCHER_ID] },
      expect.anything(),
    );
    expect(patchCaseMutateMock).not.toHaveBeenCalledWith(
      expect.objectContaining({ watchList: expect.anything() }),
      expect.anything(),
    );
  });

  it("PATCHes only the removed user", () => {
    openWatchers();
    fireEvent.click(screen.getByRole("button", { name: /stub remove watcher/i }));

    expect(patchCaseMutateMock).toHaveBeenCalledWith(
      { removeWatchers: [WATCHER_ID] },
      expect.anything(),
    );
  });

  it("surfaces the backend's own message when the write is rejected, leaving the list untouched", () => {
    openWatchers();
    fireEvent.click(screen.getByRole("button", { name: /stub add watcher/i }));

    const handlers = patchCaseMutateMock.mock.calls.at(-1)?.[1] as {
      onError: (err: unknown) => void;
    };
    handlers.onError(
      new BackendApiError(400, 'watchList contains invalid UUID: "not-a-uuid"'),
    );

    expect(showErrorMock).toHaveBeenCalledWith(
      'watchList contains invalid UUID: "not-a-uuid"',
      expect.anything(),
    );
    // No optimistic write happened, so nothing needs unwinding: the widget is
    // still showing the server's list.
    expect(screen.getByTestId("watchers-widget")).toBeInTheDocument();
  });

  it("replaces the user id in the backend's message with 'that user'", () => {
    openWatchers();
    fireEvent.click(screen.getByRole("button", { name: /stub add watcher/i }));

    const handlers = patchCaseMutateMock.mock.calls.at(-1)?.[1] as {
      onError: (err: unknown) => void;
    };
    handlers.onError(
      new BackendApiError(
        400,
        "user 00000000-0000-0000-0000-000000000001 is not a contact on this case's project",
      ),
    );

    expect(showErrorMock).toHaveBeenCalledWith(
      "That user is not a contact on this case's project",
      expect.anything(),
    );
  });
});

describe("CsmCaseDetailPage — change case type", () => {
  it("PATCHes type, engagementType, and engagementPaymentType together for an engagement transfer", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /stub open change case type/i }));
    fireEvent.click(screen.getByRole("button", { name: /stub transfer to engagement/i }));

    expect(patchCaseMutateMock).toHaveBeenCalledWith(
      { type: "engagement", engagementType: "migration", engagementPaymentType: "paid" },
      expect.anything(),
    );
  });

  it("sends the type, severity and issue type in a single PATCH", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /stub open change case type/i }));
    fireEvent.click(screen.getByRole("button", { name: /stub transfer to case with severity/i }));

    // One atomic call: the backend requires severity and issueType alongside `type`,
    // and rejects a standalone severity patch on a case of any other type.
    expect(patchCaseMutateMock).toHaveBeenCalledWith(
      { type: "case", severity: "high", issueType: "error" },
      expect.anything(),
    );
    // and crucially no standalone severity follow-up, which the backend rejects
    // on a case whose type is not already Incident/Query.
    expect(patchCaseMutateMock).not.toHaveBeenCalledWith(
      { severity: "high" },
      expect.anything(),
    );
  });
});

describe("CsmCaseDetailPage — change case type: a refused transfer", () => {
  function submitTransferAndGetHandlers(): { onError: (err: unknown) => void } {
    // This file does not clear showErrorMock between tests, so a "generic message"
    // assertion could otherwise be satisfied by a call an earlier test made.
    showErrorMock.mockClear();
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /stub open change case type/i }));
    fireEvent.click(screen.getByRole("button", { name: /stub transfer to engagement/i }));
    return patchCaseMutateMock.mock.calls.at(-1)?.[1] as { onError: (err: unknown) => void };
  }

  it("shows the backend's own reason for a 4xx", () => {
    const handlers = submitTransferAndGetHandlers();
    handlers.onError(new BackendApiError(409, "This case has attachments that still point at its current type."));

    expect(showErrorMock).toHaveBeenCalledTimes(1);
    expect(showErrorMock).toHaveBeenCalledWith(
      "This case has attachments that still point at its current type.",
      expect.anything(),
    );
  });

  it("keeps the generic message for a server error, whose text is not for the engineer", () => {
    const handlers = submitTransferAndGetHandlers();
    handlers.onError(new BackendApiError(500, "pq: connection refused"));

    expect(showErrorMock).toHaveBeenCalledTimes(1);
    expect(showErrorMock).toHaveBeenCalledWith("Could not change the case type.", expect.anything());
  });

  it("keeps the generic message for an error that is not the backend's", () => {
    const handlers = submitTransferAndGetHandlers();
    handlers.onError(new Error("Failed to fetch"));

    expect(showErrorMock).toHaveBeenCalledTimes(1);
    expect(showErrorMock).toHaveBeenCalledWith("Could not change the case type.", expect.anything());
  });
});

describe("CsmCaseDetailPage — closing a log request asks to confirm the logs were downloaded", () => {
  let originalConfig: typeof window.config;

  function mockCase(overrides: Partial<CsmCaseDetail>): void {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? { ...buildCase(id), ...overrides } : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
  }

  function openCloseDialog(): HTMLElement {
    renderPageAt(
      "/operations/service-requests/case-1",
      "/operations/service-requests/:caseId",
    );
    fireEvent.click(screen.getByRole("button", { name: /stub close/i }));
    return screen.getByTestId("resolution-dialog");
  }

  beforeEach(() => {
    originalConfig = window.config;
    window.config = {
      ...(originalConfig ?? {}),
      CSM_PORTAL_LOG_REQUEST_PURGE_GRACE_HOURS: 72,
    } as typeof window.config;
  });

  afterEach(() => {
    window.config = originalConfig;
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? buildCase(id) : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
  });

  const logRequestTags = [
    { id: "t1", label: "urgent" },
    { id: "t2", label: "component-log-request" },
  ];

  it("passes the warning with the configured grace period for a tagged service request", () => {
    mockCase({ caseType: "service_request", tags: logRequestTags });

    const dialog = openCloseDialog();

    expect(dialog).toHaveAttribute("data-kind", "close");
    expect(dialog).toHaveAttribute(
      "data-log-retrieval-warning",
      JSON.stringify({ purgeGraceHours: 72 }),
    );
  });

  it("quotes 48 hours when the grace period is not configured", () => {
    window.config.CSM_PORTAL_LOG_REQUEST_PURGE_GRACE_HOURS = undefined;
    mockCase({ caseType: "service_request", tags: logRequestTags });

    expect(openCloseDialog()).toHaveAttribute(
      "data-log-retrieval-warning",
      JSON.stringify({ purgeGraceHours: 48 }),
    );
  });

  it("passes no warning for a service request without the tag", () => {
    mockCase({ caseType: "service_request", tags: [{ id: "t1", label: "urgent" }] });

    expect(openCloseDialog()).toHaveAttribute("data-log-retrieval-warning", "null");
  });

  it("passes the warning for a plain case carrying the tag, whose logs are deleted too", () => {
    mockCase({ tags: logRequestTags });

    renderPageAt("/cases/case-1");
    fireEvent.click(screen.getByRole("button", { name: /stub close/i }));

    expect(screen.getByTestId("resolution-dialog")).toHaveAttribute(
      "data-log-retrieval-warning",
      JSON.stringify({ purgeGraceHours: 72 }),
    );
  });

  it("passes no warning for a plain case without the tag", () => {
    mockCase({ tags: [{ id: "t1", label: "urgent" }] });

    renderPageAt("/cases/case-1");
    fireEvent.click(screen.getByRole("button", { name: /stub close/i }));

    expect(screen.getByTestId("resolution-dialog")).toHaveAttribute(
      "data-log-retrieval-warning",
      "null",
    );
  });
});

describe("CsmCaseDetailPage — Linked change requests widget only shows on service requests", () => {
  it("does not render LinkedChangeRequestsWidget for a plain case, even one carrying stale linkedChangeRequests data", () => {
    // A plain case should never carry `linkedChangeRequests` per the field's
    // own doc comment (SR-only), but the guard must not rely on that alone —
    // this proves the render gate itself, not just the data shape, keeps the
    // widget off a plain case.
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id
        ? {
            ...buildCase(id),
            caseType: "incident",
            linkedChangeRequests: [{ id: "cr-1", number: "CR-1", name: "Stale link" }],
          }
        : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));

    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: /linked items/i }));

    expect(
      screen.queryByTestId("linked-change-requests-widget-probe"),
    ).not.toBeInTheDocument();
  });

  it("renders LinkedChangeRequestsWidget for a service request", () => {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? { ...buildCase(id), caseType: "service_request" } : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));

    // A service request's canonical route is /operations/service-requests/:id
    // (see CASE_ROUTE_MOUNTS above) — mounting it on the plain /cases/:id
    // route instead would trip the canonical-redirect skeleton rather than
    // rendering the tabs.
    renderPageAt(
      "/operations/service-requests/case-1",
      "/operations/service-requests/:caseId",
    );
    fireEvent.click(screen.getByRole("tab", { name: /linked items/i }));

    expect(
      screen.getByTestId("linked-change-requests-widget-probe"),
    ).toBeInTheDocument();
  });
});

// "Assign to me" on a stale view: another engineer already moved the case to
// Work in progress. The assignment PATCH would land even though the follow-up
// state move is rejected, so the page must re-read the case and refuse before
// sending any write.
describe("CsmCaseDetailPage — Assign to me guards against a stale view", () => {
  beforeEach(() => {
    patchCaseMutateMock.mockClear();
    showErrorMock.mockClear();
  });

  function mockStaleView(fresh: unknown): ReturnType<typeof vi.fn> {
    const refetch = vi.fn().mockResolvedValue(fresh);
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      ...(defaultCaseDetailImpl(id) as object),
      refetch,
    }));
    return refetch;
  }

  it("sends no PATCH and names the engineer when the fresh case is already in progress with someone else", async () => {
    const refetch = mockStaleView({
      isError: false,
      data: {
        ...buildCase("case-1", { state: "work_in_progress" }),
        assignee: "John Smith",
        assigneeName: "John Smith",
        assigneeIsMe: false,
      },
    });
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: /stub assign to me/i }));

    await waitFor(() =>
      expect(showErrorMock).toHaveBeenCalledWith(
        "This case is already in progress with John Smith. Refresh to see the latest state.",
      ),
    );
    expect(refetch).toHaveBeenCalled();
    expect(patchCaseMutateMock).not.toHaveBeenCalled();
  });

  it("falls back to 'another engineer' when the assignee has no name", async () => {
    mockStaleView({
      isError: false,
      data: buildCase("case-1", { state: "work_in_progress" }),
    });
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: /stub assign to me/i }));

    await waitFor(() =>
      expect(showErrorMock).toHaveBeenCalledWith(
        "This case is already in progress with another engineer. Refresh to see the latest state.",
      ),
    );
    expect(patchCaseMutateMock).not.toHaveBeenCalled();
  });

  it("sends no PATCH when the fresh read fails, rather than writing blind", async () => {
    mockStaleView({
      isError: true,
      data: buildCase("case-1", { state: "open" }),
    });
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: /stub assign to me/i }));

    await waitFor(() =>
      expect(showErrorMock).toHaveBeenCalledWith(
        "Couldn't check the latest state of this case. Please try again.",
      ),
    );
    expect(patchCaseMutateMock).not.toHaveBeenCalled();
  });

  it("still assigns the case when the fresh read shows it is not in progress", async () => {
    mockStaleView({ isError: false, data: buildCase("case-1", { state: "open" }) });
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: /stub assign to me/i }));

    await waitFor(() =>
      expect(patchCaseMutateMock).toHaveBeenCalledWith(
        { assigneeEmail: "jane.doe@example.com" },
        expect.anything(),
      ),
    );
    expect(showErrorMock).not.toHaveBeenCalled();
  });
});

// Regression coverage for the "no public comment yet" confirm gate on the
// WIP -> Awaiting info / Solution proposed transitions (see
// `hasPublicComment` and `onAction` in the page). `comments` defaults to `[]`
// via `defaultCommentsImpl` above, so these tests don't need to override the
// comments mock unless they want a case that already has a public comment.
describe("CsmCaseDetailPage — no-public-comment confirm gate", () => {
  // `patchCaseMutateMock` is a module-level vi.fn() with no global reset, so
  // calls accumulate across every test in this file (other describe blocks
  // rely on that, asserting only that a call happened somewhere). This
  // block's "not PATCHed" assertions need a clean slate instead, or a
  // `{ state: "awaiting_info" }` call from an earlier test in this same
  // block would make a later "not called" check pass for the wrong reason.
  beforeEach(() => {
    patchCaseMutateMock.mockClear();
  });

  it("confirms before moving to Awaiting info when the case has no public comment yet", () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: /stub request info/i }));

    expect(
      screen.getByText(/no public comment on this case yet/i),
    ).toBeInTheDocument();
    expect(patchCaseMutateMock).not.toHaveBeenCalledWith(
      { state: "awaiting_info" },
      expect.anything(),
    );

    fireEvent.click(screen.getByRole("button", { name: /proceed anyway/i }));

    expect(patchCaseMutateMock).toHaveBeenCalledWith(
      { state: "awaiting_info" },
      expect.anything(),
    );
  });

  it("does not PATCH and closes the dialog when the engineer chooses to add a comment first", async () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: /stub request info/i }));
    fireEvent.click(
      screen.getByRole("button", { name: /add a comment first/i }),
    );

    // MUI's Dialog unmounts its content only once its close transition
    // finishes, so the title isn't gone from the DOM synchronously after the
    // click the way a plain conditional render's would be.
    await waitFor(() =>
      expect(
        screen.queryByText(/no public comment on this case yet/i),
      ).not.toBeInTheDocument(),
    );
    expect(patchCaseMutateMock).not.toHaveBeenCalledWith(
      { state: "awaiting_info" },
      expect.anything(),
    );
  });

  it("shows the propose-solution-specific copy for the Solution proposed transition", () => {
    renderPage();

    fireEvent.click(
      screen.getByRole("button", { name: /stub propose solution/i }),
    );

    expect(
      screen.getByText(/won't be told what the proposed solution is/i),
    ).toBeInTheDocument();
  });

  it("skips the confirm gate and PATCHes straight away when the case already has a public comment", () => {
    useGetCsmCaseCommentsMock.mockImplementation(() => ({
      data: [
        {
          id: "c-1",
          caseId: "case-1",
          authorName: "Jane Doe",
          authorRole: "customer",
          bodyHtml: "<p>Any update?</p>",
          createdAt: "2026-01-01T00:00:00Z",
          internal: false,
        },
      ],
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /stub request info/i }));

    expect(
      screen.queryByText(/no public comment on this case yet/i),
    ).not.toBeInTheDocument();
    expect(patchCaseMutateMock).toHaveBeenCalledWith(
      { state: "awaiting_info" },
      expect.anything(),
    );
  });

  it("still gates the transition when the case only has an internal work note, not a public comment", () => {
    useGetCsmCaseCommentsMock.mockImplementation(() => ({
      data: [
        {
          id: "c-1",
          caseId: "case-1",
          authorName: "Jane Doe",
          authorRole: "wso2_engineer",
          bodyHtml: "<p>Internal-only note for the team.</p>",
          createdAt: "2026-01-01T00:00:00Z",
          internal: true,
        },
      ],
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
      isFetching: false,
    }));

    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /stub request info/i }));

    expect(
      screen.getByText(/no public comment on this case yet/i),
    ).toBeInTheDocument();
  });
});

// Repro for digiops-cs#3111: saving a fix ETA leaves the dialog mounted. The
// PATCH succeeds (the ETA is stored and the SLA clock stops), but the page
// never closes the dialog on success the way its sibling dialogs (request
// update, add tag, create task) do.
describe("CsmCaseDetailPage — set fix ETA dialog closes on successful save", () => {
  beforeEach(() => {
    patchCaseMutateMock.mockClear();
  });

  it("closes the dialog after a save with share-with-customer off", async () => {
    renderPage();

    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    expect(screen.getByTestId("set-fix-eta-dialog-probe")).toBeInTheDocument();

    // Share-with-customer off: the payload carries estimates only, no
    // addPublicComment — exactly the reported repro path.
    fireEvent.click(screen.getByRole("button", { name: /^stub save fix eta$/i }));
    expect(patchCaseMutateMock).toHaveBeenCalledTimes(1);
    const [payload, mutateOptions] = patchCaseMutateMock.mock.calls[0] as [
      Record<string, unknown>,
      { onSuccess: () => void },
    ];
    expect(payload.addPublicComment).toBeUndefined();

    // The backend accepted the PATCH — ETA set, SLA stopped.
    await act(async () => {
      mutateOptions.onSuccess();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });

    expect(
      screen.queryByTestId("set-fix-eta-dialog-probe"),
    ).not.toBeInTheDocument();
  });
});

// "Share fix ETA with customer" posts the engineer's own (editable) text as a
// real public comment, after the estimates are saved by a separate PATCH. The
// PATCH never carries addPublicComment/product/publicTicket, so the estimates
// save on any data source regardless of whether the share can happen.
describe("CsmCaseDetailPage — fix ETA save then share-with-customer comment", () => {
  const flush = async (): Promise<void> => {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  };

  beforeEach(() => {
    patchCaseMutateMock.mockClear();
    postCommentMutateAsyncMock.mockClear();
    postCommentMutateAsyncMock.mockResolvedValue(undefined);
    showErrorMock.mockClear();
  });

  it("saves the ETA via PATCH, then posts the edited text as a customer-visible comment, then closes", async () => {
    renderPage();

    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    fireEvent.click(
      screen.getByRole("button", { name: /^stub save fix eta with share$/i }),
    );

    // Only the dates go in the PATCH.
    expect(patchCaseMutateMock).toHaveBeenCalledTimes(1);
    const [etaPayload, etaOptions] = patchCaseMutateMock.mock.calls[0] as [
      Record<string, unknown>,
      { onSuccess: () => void },
    ];
    expect(etaPayload).toEqual({ bestCaseFixEta: "2099-06-16" });

    // Sequential: nothing is posted until the PATCH succeeds, and the dialog
    // stays open meanwhile.
    await flush();
    expect(postCommentMutateAsyncMock).not.toHaveBeenCalled();
    expect(screen.getByTestId("set-fix-eta-dialog-probe")).toBeInTheDocument();

    act(() => {
      etaOptions.onSuccess();
    });
    await flush();

    expect(patchCaseMutateMock).toHaveBeenCalledTimes(1);
    expect(postCommentMutateAsyncMock).toHaveBeenCalledTimes(1);
    const [commentInput] = postCommentMutateAsyncMock.mock.calls[0] as [
      { bodyHtml: string; internal: boolean },
    ];
    expect(commentInput.internal).toBe(false);
    // The engineer's text, converted to the comment body format.
    expect(commentInput.bodyHtml).toBe(
      "<p>ETA information for the report analysis will be as follows.</p>" +
        "<p>Product: WSO2 API Manager<br>" +
        "Public git issue: https://github.com/example/example/issues/1<br>" +
        "Best Case Estimate: 2099-06-16</p>",
    );
    // Closed only after the comment succeeded.
    expect(
      screen.queryByTestId("set-fix-eta-dialog-probe"),
    ).not.toBeInTheDocument();
  });

  it("does not post anything when the ETA PATCH fails, and keeps the dialog open", async () => {
    renderPage();

    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    fireEvent.click(
      screen.getByRole("button", { name: /^stub save fix eta with share$/i }),
    );
    const [, etaOptions] = patchCaseMutateMock.mock.calls[0] as [
      unknown,
      { onError: (err: unknown) => void },
    ];
    const patchError = new Error("rejected");
    act(() => {
      etaOptions.onError(patchError);
    });
    await flush();

    expect(showErrorMock).toHaveBeenCalledWith("Could not set the fix ETA.", patchError);
    expect(postCommentMutateAsyncMock).not.toHaveBeenCalled();
    expect(screen.getByTestId("set-fix-eta-dialog-probe")).toBeInTheDocument();
  });

  it("reports a rejected comment post on its own and keeps the dialog open for a retry", async () => {
    const shareError = new Error("network error");
    postCommentMutateAsyncMock.mockRejectedValueOnce(shareError);
    renderPage();

    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    fireEvent.click(
      screen.getByRole("button", { name: /^stub save fix eta with share$/i }),
    );
    const [, etaOptions] = patchCaseMutateMock.mock.calls[0] as [
      unknown,
      { onSuccess: () => void },
    ];
    act(() => {
      etaOptions.onSuccess();
    });
    await flush();

    // The ETA's own success toast already fired. The share failure is reported
    // distinctly (a swallowed failure would leave the engineer believing the
    // customer was told) and the dialog stays open so the text isn't lost.
    expect(showErrorMock).toHaveBeenCalledWith(
      "Fix ETA saved, but could not share it with the customer.",
      shareError,
    );
    expect(screen.getByTestId("set-fix-eta-dialog-probe")).toBeInTheDocument();
  });

  it("never posts a comment when share-with-customer is off", async () => {
    renderPage();

    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    fireEvent.click(screen.getByRole("button", { name: /^stub save fix eta$/i }));
    const [, etaOptions] = patchCaseMutateMock.mock.calls[0] as [
      unknown,
      { onSuccess: () => void },
    ];
    act(() => {
      etaOptions.onSuccess();
    });
    await flush();
    expect(patchCaseMutateMock).toHaveBeenCalledTimes(1);
    expect(postCommentMutateAsyncMock).not.toHaveBeenCalled();
  });

  // The comment text is free-form and customer-visible: unescaped, a value
  // containing HTML would be stored as live markup rather than literal text.
  it("escapes HTML-significant characters in the posted comment text", async () => {
    renderPage();

    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    fireEvent.click(
      screen.getByRole("button", {
        name: /stub save fix eta with share \(html input\)/i,
      }),
    );
    const [, etaOptions] = patchCaseMutateMock.mock.calls[0] as [
      unknown,
      { onSuccess: () => void },
    ];
    act(() => {
      etaOptions.onSuccess();
    });
    await flush();

    const [commentInput] = postCommentMutateAsyncMock.mock.calls[0] as [
      { bodyHtml: string },
    ];
    expect(commentInput.bodyHtml).not.toContain("<img");
    expect(commentInput.bodyHtml).toBe(
      "<p>Tom &amp; Jerry&#039;s &lt;img src=x onerror=alert(1)&gt;</p><p>second paragraph</p>",
    );
  });
});

// A fix-ETA save is per-call `onSuccess` on a mutation that isn't cancelled
// when `caseId` changes (the page stays mounted across the transition), so
// case A's response can land while case B is on screen. Without a view-token
// guard, that stale success closes case B's freshly opened dialog and discards
// whatever was typed into it.
describe("CsmCaseDetailPage — fix-ETA stale-callback guard", () => {
  it("leaves a newly opened dialog alone when an earlier case's save resolves", async () => {
    patchCaseMutateMock.mockClear();
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/cases/case-1"]}>
          <NavigateBetweenCasesButtons />
          <LocationProbe />
          <Routes>
            <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Case-1: open the dialog and save. The PATCH is still in flight.
    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    fireEvent.click(screen.getByRole("button", { name: /^stub save fix eta$/i }));
    expect(patchCaseMutateMock).toHaveBeenCalledTimes(1);
    const [, case1Options] = patchCaseMutateMock.mock.calls[0] as [
      unknown,
      { onSuccess: () => void },
    ];

    // Move to case-2 and open its own fix-ETA dialog.
    fireEvent.click(screen.getByRole("button", { name: /go to case 2/i }));
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/cases/case-2",
    );
    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    expect(screen.getByTestId("set-fix-eta-dialog-probe")).toBeInTheDocument();

    // Case-1's response arrives now, with case-2 on screen.
    await act(async () => {
      case1Options.onSuccess();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });

    // Case-2's dialog belongs to a different view of the page — the stale
    // success must not close it out from under the engineer.
    expect(
      screen.getByTestId("set-fix-eta-dialog-probe"),
    ).toBeInTheDocument();
    // …and case-1's toast must not surface on case-2 either.
    expect(screen.queryByText(/fix eta updated/i)).not.toBeInTheDocument();
  });

  // The share PATCH is a real side effect the engineer asked for -- it must
  // still fire even once the view has gone stale, unlike the UI feedback
  // above. A stale view should only suppress a *display* consequence
  // (closing the dialog, a toast), never skip a request the engineer
  // actually requested.
  it("still posts the share comment for a stale ETA save, even though the view moved on", async () => {
    patchCaseMutateMock.mockClear();
    postCommentMutateAsyncMock.mockClear();
    postCommentMutateAsyncMock.mockResolvedValue(undefined);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/cases/case-1"]}>
          <NavigateBetweenCasesButtons />
          <LocationProbe />
          <Routes>
            <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Case-1: open the dialog and save with sharing on. The ETA PATCH is
    // still in flight.
    fireEvent.click(
      screen.getByRole("button", { name: /stub open set fix eta/i }),
    );
    fireEvent.click(
      screen.getByRole("button", { name: /^stub save fix eta with share$/i }),
    );
    expect(patchCaseMutateMock).toHaveBeenCalledTimes(1);
    const [, case1EtaOptions] = patchCaseMutateMock.mock.calls[0] as [
      unknown,
      { onSuccess: () => void },
    ];

    // Move to case-2 before case-1's ETA save resolves.
    fireEvent.click(screen.getByRole("button", { name: /go to case 2/i }));
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/cases/case-2",
    );

    // Case-1's ETA save resolves now, with case-2 on screen -- a stale view.
    await act(async () => {
      case1EtaOptions.onSuccess();
      await Promise.resolve();
    });

    // The stale view must not get case-1's own UI feedback...
    expect(screen.queryByText(/fix eta updated/i)).not.toBeInTheDocument();
    // ...but the share comment it requested must still have been posted.
    expect(postCommentMutateAsyncMock).toHaveBeenCalledTimes(1);
    const [commentInput] = postCommentMutateAsyncMock.mock.calls[0] as [
      { internal: boolean },
    ];
    expect(commentInput.internal).toBe(false);
  });
});

// Filing a Git issue from the case tags the case afterwards. The page used to
// build that list inline with a mistyped first tag, and no test ever drove the
// success handler, so these go through the real page: open the dialog the way
// the action menu does, submit it, and resolve the Git issue request.
describe("CsmCaseDetailPage — case tags added once a Git issue is filed", () => {
  type GithubIssueCallOptions = {
    onSuccess: (res: unknown) => void;
    onError: (err: unknown) => void;
  };

  beforeEach(() => {
    postGithubIssueMutateMock.mockReset();
    addTagMutateAsyncMock.mockReset();
    addTagMutateAsyncMock.mockResolvedValue(undefined);
    showErrorMock.mockClear();
    githubDialogProps = undefined;
    productWorkItemsResult.value = { data: null, isSuccess: true };
  });

  /** Opens the dialog, submits `payload`, and returns what the page sent to the Git issue request. */
  function submitGithubIssue(payload: Record<string, unknown>): {
    variables: Record<string, unknown>;
    options: GithubIssueCallOptions;
  } {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /stub open raise git issue/i }));
    expect(screen.getByTestId("create-github-issue-dialog-probe")).toBeInTheDocument();
    act(() => {
      githubDialogProps?.onSubmit(payload);
    });
    expect(postGithubIssueMutateMock).toHaveBeenCalledTimes(1);
    const [variables, options] = postGithubIssueMutateMock.mock.calls[0] as [
      Record<string, unknown>,
      GithubIssueCallOptions,
    ];
    return { variables, options };
  }

  const issueCreated = {
    message: "created",
    issue: { url: "https://github.com/example/example/issues/1", number: 1, repo: "example" },
  };

  const addedTags = (): unknown[] => addTagMutateAsyncMock.mock.calls.map(([label]) => label);

  it("does not prefill Subject or Description, and leaves Migration off for a non-migration case", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /stub open raise git issue/i }));
    expect(githubDialogProps).not.toHaveProperty("defaultTitle");
    expect(githubDialogProps).not.toHaveProperty("defaultDescription");
    expect(githubDialogProps?.defaultMigration).toBe(false);
  });

  it("sends the submitted payload for this case, and adds no tag until the issue exists", () => {
    const { variables } = submitGithubIssue({
      reason: "default",
      title: "A title",
      description: "A description",
    });

    expect(variables).toEqual({
      caseId: expect.any(String),
      idempotencyKey: expect.any(String),
      reason: "default",
      title: "A title",
      description: "A description",
    });
    expect(addTagMutateAsyncMock).not.toHaveBeenCalled();
  });

  it("reuses the key for an identical payload, mints a new one when edited, and a new one per opening", () => {
    const payload = { reason: "default", title: "t", description: "d" };
    renderPage();
    const open = (): void =>
      void fireEvent.click(screen.getByRole("button", { name: /stub open raise git issue/i }));
    const keys = (): unknown[] =>
      postGithubIssueMutateMock.mock.calls.map(([v]) => (v as { idempotencyKey: string }).idempotencyKey);

    open();
    act(() => githubDialogProps?.onSubmit(payload));
    act(() => githubDialogProps?.onSubmit({ ...payload }));
    act(() => githubDialogProps?.onSubmit({ ...payload, title: "edited" }));
    const [first, second, third] = keys();
    expect(typeof first).toBe("string");
    expect(second).toBe(first);
    expect(third).not.toBe(first);

    act(() => githubDialogProps?.onClose());
    open();
    act(() => githubDialogProps?.onSubmit(payload));
    expect(keys()[3]).not.toBe(first);
    expect(keys()[3]).not.toBe(third);
  });

  it("tags the case s_dip, and nothing else, for a plain Git issue", async () => {
    const { options } = submitGithubIssue({ reason: "default", title: "t", description: "d" });

    await act(async () => {
      options.onSuccess(issueCreated);
      await Promise.resolve();
    });

    expect(addedTags()).toEqual(["s_dip"]);
    expect(addedTags()).not.toContain("s_dp");
    expect(showErrorMock).not.toHaveBeenCalled();
  });

  it("tags the case patch, not s_dip, for a patch Git issue", async () => {
    const { options } = submitGithubIssue({
      reason: "default",
      issueTypeLabel: "Type/Patch",
      title: "t",
      description: "d",
    });

    await act(async () => {
      options.onSuccess(issueCreated);
      await Promise.resolve();
    });

    expect(addedTags()).toEqual(["patch"]);
    expect(showErrorMock).not.toHaveBeenCalled();
  });

  it("tags the case s_dip, not patch, for a discussion Git issue", async () => {
    const { options } = submitGithubIssue({
      reason: "default",
      issueTypeLabel: "Type/Discussion",
      title: "t",
      description: "d",
    });

    await act(async () => {
      options.onSuccess(issueCreated);
      await Promise.resolve();
    });

    expect(addedTags()).toEqual(["s_dip"]);
  });

  it("adds s_rg and migration after patch for a patch regression filed as a migration issue", async () => {
    const { options } = submitGithubIssue({
      reason: "migration",
      regression: true,
      issueTypeLabel: "Type/Patch",
      title: "t",
      description: "d",
    });

    await act(async () => {
      options.onSuccess(issueCreated);
      await Promise.resolve();
    });

    expect(addedTags()).toEqual(["patch", "s_rg", "migration"]);
  });

  it("also adds s_rg for a regression and migration for a migration issue, after s_dip", async () => {
    const { options } = submitGithubIssue({
      reason: "migration",
      regression: true,
      title: "t",
      description: "d",
    });

    await act(async () => {
      options.onSuccess(issueCreated);
      await Promise.resolve();
    });

    expect(addedTags()).toEqual(["s_dip", "s_rg", "migration"]);
  });

  describe("when the backend serves the product-discussion routes (git internals on)", () => {
    const featureOn = (): void => {
      productWorkItemsResult.value = { data: [], isSuccess: true };
    };

    it("adds no s_dip for a discussion issue", async () => {
      featureOn();
      const { options } = submitGithubIssue({ reason: "default", title: "t", description: "d" });
      await act(async () => {
        options.onSuccess(issueCreated);
        await Promise.resolve();
      });
      expect(addedTags()).toEqual([]);
    });

    it("adds no patch for a patch issue, but keeps s_rg and migration", async () => {
      featureOn();
      const { options } = submitGithubIssue({
        reason: "migration",
        regression: true,
        issueTypeLabel: "Type/Patch",
        title: "t",
        description: "d",
      });
      await act(async () => {
        options.onSuccess(issueCreated);
        await Promise.resolve();
      });
      expect(addedTags()).toEqual(["s_rg", "migration"]);
    });

    it.each([
      ["still loading", { data: undefined, isSuccess: false }],
      ["failed with another error", { data: undefined, isSuccess: false }],
    ])("falls back to the browser adding s_dip while the query is %s", async (_n, result) => {
      productWorkItemsResult.value = result;
      const { options } = submitGithubIssue({ reason: "default", title: "t", description: "d" });
      await act(async () => {
        options.onSuccess(issueCreated);
        await Promise.resolve();
      });
      expect(addedTags()).toEqual(["s_dip"]);
    });
  });

  it("shows the server's 503 message in the Git issue dialog", async () => {
    const message =
      "The issue was created on GitHub but could not be recorded yet. Please retry the same request.";
    const { options } = submitGithubIssue({ reason: "default", title: "t", description: "d" });
    await act(async () => {
      options.onError(new BackendApiError(503, message));
      await Promise.resolve();
    });
    expect(githubDialogProps?.error).toBe(message);
    expect(showErrorMock).not.toHaveBeenCalledWith("Could not raise the Git issue.", expect.anything());
    cleanup();

    postGithubIssueMutateMock.mockReset();
    const second = submitGithubIssue({ reason: "default", title: "t", description: "d" });
    await act(async () => {
      second.options.onError(new BackendApiError(500, "pq: boom"));
      await Promise.resolve();
    });
    expect(showErrorMock).toHaveBeenCalledWith("Could not raise the Git issue.", expect.anything());
  });

  it("adds no tag when the Git issue could not be created", async () => {
    for (const err of [new Error("upstream down"), new BackendApiError(422, "Product is not routable")]) {
      postGithubIssueMutateMock.mockReset();
      const { options } = submitGithubIssue({ reason: "default", title: "t", description: "d" });

      await act(async () => {
        options.onError(err);
        await Promise.resolve();
      });

      expect(addTagMutateAsyncMock).not.toHaveBeenCalled();
      cleanup();
    }
  });

  it("keeps adding the other tags, and names the one that failed, when one tag cannot be added", async () => {
    addTagMutateAsyncMock.mockImplementation(async (label: string) => {
      if (label === "s_rg") throw new Error("tag service unavailable");
    });
    const { options } = submitGithubIssue({
      reason: "migration",
      regression: true,
      title: "t",
      description: "d",
    });

    await act(async () => {
      options.onSuccess(issueCreated);
      await Promise.resolve();
    });

    expect(addedTags()).toEqual(["s_dip", "s_rg", "migration"]);
    expect(showErrorMock).toHaveBeenCalledTimes(1);
    expect(showErrorMock).toHaveBeenCalledWith(
      'The GitHub issue was created, but the case tag "s_rg" could not be added.',
      expect.any(Error),
    );
  });
});

describe("CsmCaseDetailPage — Back restores the list's own way back", () => {
  // A Cases list reached from a dashboard is `{ from: <dashboard> }`; its row
  // nests that as `parentState`, and Back must hand it back to the list, or
  // the list loses its own Back button.
  const LIST = "/cases?states=open";
  const DASHBOARD_STATE = { from: "/dashboard/my/d-1" };

  function renderWithState(pathname: string): void {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[{ pathname, state: { from: LIST, parentState: DASHBOARD_STATE } }]}>
          <NavigateBridge />
          <LocationProbe />
          <Routes>
            <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
            <Route path="/operations/service-requests/:caseId" element={<CsmCaseDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
  }

  afterEach(() => {
    navigateMock.mockReset();
    useGetCsmCaseDetailMock.mockImplementation(defaultCaseDetailImpl);
  });

  it("goes back to the list with the list's own state", () => {
    renderWithState("/cases/case-1");
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(navigateMock).toHaveBeenLastCalledWith(LIST, { state: DASHBOARD_STATE });
  });

  it("keeps the list's own state through the redirect to a case's proper route", async () => {
    useGetCsmCaseDetailMock.mockImplementation((id: string | undefined) => ({
      data: id ? { ...buildCase(id), caseType: "service_request" } : undefined,
      isLoading: false,
      isError: false,
      error: null,
      refetch: vi.fn(),
      isFetching: false,
      dataUpdatedAt: 0,
    }));
    renderWithState("/cases/case-1");
    await waitFor(() =>
      expect(screen.getByTestId("location-probe")).toHaveTextContent("/operations/service-requests/case-1"),
    );
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(navigateMock).toHaveBeenLastCalledWith(LIST, { state: DASHBOARD_STATE });
  });

  it("goes back with no state when the list had none", () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[{ pathname: "/cases/case-1", state: { from: LIST } }]}>
          <Routes>
            <Route path="/cases/:caseId" element={<CsmCaseDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(navigateMock).toHaveBeenLastCalledWith(LIST, { state: undefined });
  });
});
