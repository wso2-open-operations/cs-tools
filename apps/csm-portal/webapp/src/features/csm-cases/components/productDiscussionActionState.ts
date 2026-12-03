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

import { createContext, useContext, useEffect, useRef, useState } from "react";
import {
  useCloseProductDiscussion,
  useMoveProductDiscussionToProductTeam,
} from "@features/csm-cases/api/useProductDiscussionActions";
import type {
  ProductGitHubCommand,
  ProductDiscussionDetail,
} from "@features/csm-cases/types/productWorkItems";
import {
  AWAITING_GITHUB_GRACE_MS,
  isAwaitingGithubFor,
  newRequestId,
  requestWasRefused,
} from "@features/csm-cases/utils/productWorkItems";
import { usePortalAccess } from "@context/current-user/usePortalAccess";

/** What the write-back controls share: one error slot (the last action's
 * error replaces the previous one) and one retry. */
export interface ProductDiscussionActionContext {
  setActionError: (message: string | null) => void;
  retry: (commandId: string) => void;
  retrying: boolean;
  /** Offered when the issue is closed: raise a new discussion that follows up on this one. */
  followUp?: { onRaise: () => void; disabledReason: string | null };
}

function hasPending(item: ProductDiscussionDetail, kind: ProductGitHubCommand["kind"]): boolean {
  return (item.commands ?? []).some((c) => c.kind === kind && c.status === "PENDING");
}

function pendingCloseState(item: ProductDiscussionDetail): boolean {
  return (item.commands ?? []).some(
    (c) => c.kind === "SET_STATE" && c.status === "PENDING" && c.targetState !== "OPEN",
  );
}

function lastFailed(
  item: ProductDiscussionDetail,
  kind: ProductGitHubCommand["kind"],
): ProductGitHubCommand | undefined {
  const newest = (item.commands ?? []).find((c) => c.kind === kind);
  return newest?.status === "FAILED" ? newest : undefined;
}

/** A cancellation older than this is not shown. */
export const CANCELLED_NOTICE_MAX_AGE_MS = 24 * 60 * 60 * 1000;

/** The newest command of a kind, when it ended CANCELLED within the last 24 hours. */
function lastCancelled(
  item: ProductDiscussionDetail,
  kind: ProductGitHubCommand["kind"],
  now: number,
): ProductGitHubCommand | undefined {
  const newest = (item.commands ?? []).find((c) => c.kind === kind);
  if (newest?.status !== "CANCELLED") return undefined;
  const at = Date.parse(newest.createdOn);
  return Number.isNaN(at) || now - at <= CANCELLED_NOTICE_MAX_AGE_MS ? newest : undefined;
}

function awaiting(
  item: ProductDiscussionDetail,
  kind: ProductGitHubCommand["kind"],
  now: number,
): boolean {
  // Only the newest command of a kind counts (commands are newest first).
  const newest = (item.commands ?? []).find((c) => c.kind === kind);
  return !!newest && isAwaitingGithubFor(item, newest, now);
}

/** One idempotency key per composed action. Kept while the outcome is unknown
 * (network failure, 5xx, 408, 429), so a true retry dedupes; dropped after
 * success and after a refusal. */
export function useComposedKey(): {
  keyFor: (input: string) => string;
  clear: () => void;
} {
  const ref = useRef<{ input: string; key: string } | null>(null);
  return {
    keyFor: (input) => {
      if (ref.current?.input !== input) ref.current = { input, key: newRequestId() };
      return ref.current.key;
    },
    clear: () => {
      ref.current = null;
    },
  };
}

/** One entry of the "Change state" menu. `disabledReason` is set exactly when
 * the entry cannot be used right now. */
export interface ProductDiscussionStateAction {
  key: "move" | "close";
  label: string;
  disabledReason: string | null;
  run: () => void;
}

export interface ProductDiscussionActionState {
  /** Only writers get the "Change state" menu. */
  canWrite: boolean;
  actions: ProductDiscussionStateAction[];
  /** True while a move, close or retry request is in flight. */
  busy: boolean;
  movePending: boolean;
  closePending: boolean;
  showAwaiting: boolean;
  moveFailed: ProductGitHubCommand | undefined;
  closeFailed: ProductGitHubCommand | undefined;
  /** The newest cancelled move / close / re-open, until dismissed (an informational notice). */
  moveCancelled: ProductGitHubCommand | undefined;
  closeCancelled: ProductGitHubCommand | undefined;
  dismissCancelled: (commandId: string) => void;
  followUp: { onRaise: () => void; disabledReason: string | null } | null;
  retry: (commandId: string) => void;
  confirm: {
    open: boolean;
    pending: boolean;
    onCancel: () => void;
    onConfirm: () => void;
  };
}

/**
 * The state-changing write-back of a product discussion ("Waiting on Product Team"
 * and "Close"): enable rules, pending / awaiting / failed state, idempotency
 * keys and the close confirmation. Rendered by `ProductDiscussionStateMenu` and
 * `ProductDiscussionActionStatus`, which share one instance through
 * `ProductDiscussionActionsProvider`.
 */
export function useProductDiscussionActionState(
  item: ProductDiscussionDetail,
  ctx: ProductDiscussionActionContext,
): ProductDiscussionActionState {
  const { canWrite } = usePortalAccess();
  const [confirmOpen, setConfirmOpen] = useState(false);
  // Refreshed whenever the commands change and when the waiting window ends.
  const [now, setNow] = useState(() => Date.now());
  const move = useMoveProductDiscussionToProductTeam(item.id);
  const close = useCloseProductDiscussion(item.id);
  const moveKey = useComposedKey();
  const closeKey = useComposedKey();
  const [dismissed, setDismissed] = useState<string[]>([]);

  const active = item.linkState === "ACTIVE";
  const movePending = hasPending(item, "SET_BOARD_STATUS");
  // One state command per issue: any pending or awaiting SET_STATE blocks Close.
  const closePending = pendingCloseState(item);
  const statePending = closePending;
  const moveAwaiting = awaiting(item, "SET_BOARD_STATUS", now);
  const stateAwaiting = awaiting(item, "SET_STATE", now);
  const moveFailed = lastFailed(item, "SET_BOARD_STATUS");
  const closeFailed = lastFailed(item, "SET_STATE");
  const shownCancelled = (kind: ProductGitHubCommand["kind"]): ProductGitHubCommand | undefined => {
    const c = lastCancelled(item, kind, now);
    return c && !dismissed.includes(c.id) ? c : undefined;
  };
  const moveCancelled = shownCancelled("SET_BOARD_STATUS");
  const closeCancelled = shownCancelled("SET_STATE");
  const busy = move.isPending || close.isPending || ctx.retrying;

  const canMove =
    canWrite && active && item.boardStatus === "WAITING_ON_CS" && !movePending && !moveAwaiting;
  const canClose =
    canWrite && active && item.github.state === "OPEN" && !statePending && !stateAwaiting;

  // Re-render when the "waiting for GitHub" window ends, so the entry returns
  // if the webhook never came (polling has stopped by then).
  const commands = item.commands;
  useEffect(() => {
    const at = Date.now();
    const expiries = (["SET_BOARD_STATUS", "SET_STATE"] as const)
      .map((kind) => (commands ?? []).find((c) => c.kind === kind))
      .filter((c): c is ProductGitHubCommand => !!c && isAwaitingGithubFor(item, c, at))
      .map((c) => Date.parse(c.deliveredOn as string) + AWAITING_GITHUB_GRACE_MS - at);
    // With nothing awaiting GitHub the 0 ms tick is still wanted: it moves `now`
    // (state, per the React Compiler clock rule) up to date after a refetch, so a
    // cancelled notice past CANCELLED_NOTICE_MAX_AGE_MS stops showing.
    const delay = expiries.length > 0 ? Math.min(...expiries) + 50 : 0;
    const t = setTimeout(() => setNow(Date.now()), delay);
    return () => clearTimeout(t);
  }, [commands, item]);

  // Forget a stale confirmation once Close is no longer available.
  if (confirmOpen && !canClose) setConfirmOpen(false);
  const doMove = (): void => {
    ctx.setActionError(null);
    move.mutate(
      { idempotencyKey: moveKey.keyFor("move") },
      {
        onSuccess: () => moveKey.clear(),
        onError: (e) => {
          if (requestWasRefused(e)) moveKey.clear();
          ctx.setActionError(e.message);
        },
      },
    );
  };
  const doClose = (): void => {
    ctx.setActionError(null);
    close.mutate(
      { idempotencyKey: closeKey.keyFor("close") },
      {
        onSuccess: () => {
          closeKey.clear();
          setConfirmOpen(false);
        },
        onError: (e) => {
          if (requestWasRefused(e)) closeKey.clear();
          ctx.setActionError(e.message);
          setConfirmOpen(false);
        },
      },
    );
  };

  const moveReason = !active
    ? "The GitHub link is no longer active"
    : movePending
      ? "A move is already pending"
      : moveAwaiting
        ? "Waiting for GitHub"
        : item.boardStatus !== "WAITING_ON_CS"
          ? "Only when waiting on CS"
          : null;
  const closeReason = !active
    ? "The GitHub link is no longer active"
    : item.github.state !== "OPEN"
      ? "Already closed"
      : statePending
        ? "A state change is already pending"
        : stateAwaiting
          ? "Waiting for GitHub"
          : null;
  // One request at a time: while one is in flight both items say so, and the
  // menu button itself stays enabled so focus never lands on a disabled button.
  const busyReason = busy ? "Another change is in progress" : null;

  return {
    canWrite,
    busy,
    movePending,
    closePending,
    showAwaiting: moveAwaiting || stateAwaiting,
    moveFailed,
    closeFailed,
    moveCancelled,
    closeCancelled,
    dismissCancelled: (commandId) => setDismissed((d) => (d.includes(commandId) ? d : [...d, commandId])),
    retry: ctx.retry,
    followUp: ctx.followUp ?? null,
    // A closed discussion offers no state change (a follow-up is raised instead).
    actions:
      item.github.state === "CLOSED"
        ? []
        : [
            {
              key: "move",
              label: "Waiting on Product Team",
              disabledReason: canMove ? busyReason : moveReason,
              run: doMove,
            },
            {
              key: "close",
              label: "Close",
              disabledReason: canClose ? busyReason : closeReason,
              run: () => setConfirmOpen(true),
            },
          ],
    confirm: {
      open: confirmOpen && canClose,
      pending: close.isPending,
      onCancel: () => !close.isPending && setConfirmOpen(false),
      onConfirm: doClose,
    },
  };
}

export const ProductDiscussionActionStateContext = createContext<ProductDiscussionActionState | null>(null);

/** The shared write-back state; null outside a `ProductDiscussionActionsProvider`. */
export function useProductDiscussionActionContext(): ProductDiscussionActionState | null {
  return useContext(ProductDiscussionActionStateContext);
}
