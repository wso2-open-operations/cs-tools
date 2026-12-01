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

import {
  Box,
  Button,
  Card,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Alert,
  Divider,
  ListItemText,
  Menu,
  MenuItem,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  CheckCircle,
  ChevronDown,
  Clock,
  MessageSquarePlus,
} from "@wso2/oxygen-ui-icons-react";
import { useState, type JSX, type ReactNode } from "react";
import { MarkdownCommentInput } from "@features/csm-cases/components/MarkdownCommentInput";
import { useAddProductDiscussionComment } from "@features/csm-cases/api/useProductDiscussionActions";
import {
  ProductDiscussionActionStateContext,
  useComposedKey,
  useProductDiscussionActionContext,
  useProductDiscussionActionState,
  type ProductDiscussionActionContext,
} from "@features/csm-cases/components/productDiscussionActionState";
import type {
  ProductGitHubCommand,
  ProductDiscussionDetail,
} from "@features/csm-cases/types/productWorkItems";
import { requestWasRefused } from "@features/csm-cases/utils/productWorkItems";
import { usePortalAccess } from "@context/current-user/usePortalAccess";

const MAX_COMMENT_CHARS = 60000;

export const PRODUCT_DISCUSSION_CLOSED_REASON =
  "This discussion is closed.";

const LINK_LOST_DETAIL: Record<string, string> = {
  INACCESSIBLE: "access was lost",
  DELETED: "deleted on GitHub",
  TRANSFERRED: "transferred to another repository",
};

/** Why the comment composer is not offered, or null when it is. The short
 * detail is the portal's own wording (`productLinkStateLabel` is already a
 * sentence fragment such as "No longer accessible", which would read doubled
 * inside this sentence). */
// eslint-disable-next-line react-refresh/only-export-components -- helper colocated with the composer it serves (fast-refresh DX only)
export function productDiscussionCommentDisabledReason(
  item: ProductDiscussionDetail,
  canWrite: boolean,
): string | null {
  if (!canWrite) return "You have read-only access";
  if (item.linkState !== "ACTIVE") {
    const detail = LINK_LOST_DETAIL[item.linkState] ?? String(item.linkState).toLowerCase();
    return `The GitHub discussion is no longer accessible (${detail})`;
  }
  if (item.github.state === "CLOSED") return PRODUCT_DISCUSSION_CLOSED_REASON;
  return null;
}

const COMPOSER_DASHED_SX = {
  justifyContent: "flex-start",
  textTransform: "none",
  gap: 0.5,
  py: 1.5,
  px: 2,
  color: "text.secondary",
  borderColor: "divider",
  borderStyle: "dashed",
} as const;

/** Comment composer of the activities tab, styled like the case's: a collapsed
 * dashed bar that opens a Markdown composer card. The draft, source mode and
 * idempotency key live in the page so they survive this unmounting. When the
 * user cannot comment, the reason takes the composer's place. */
export function ProductDiscussionComposer({
  item,
  open,
  onOpenChange,
  draft,
  onDraftChange,
  sourceMode,
  onSourceModeChange,
  composedKey,
}: {
  item: ProductDiscussionDetail;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  draft: string;
  onDraftChange: (md: string) => void;
  sourceMode: boolean;
  onSourceModeChange: (b: boolean) => void;
  /** Held by the page so a retry after an ambiguous failure reuses the key even if this unmounts. */
  composedKey: ReturnType<typeof useComposedKey>;
}): JSX.Element {
  const { canWrite } = usePortalAccess();
  const add = useAddProductDiscussionComment(item.id);
  const [error, setError] = useState<string | null>(null);
  const [resetKey, setResetKey] = useState(0);

  const actions = useProductDiscussionActionContext();

  const reason = productDiscussionCommentDisabledReason(item, canWrite);
  if (reason) {
    const closed = reason === PRODUCT_DISCUSSION_CLOSED_REASON;
    const followUp = actions?.followUp ?? null;
    return (
      <Box
        className="csm-print-hide"
        sx={{ border: 1, borderStyle: "dashed", borderColor: "divider", borderRadius: 1, py: 1.5, px: 2 }}
      >
        <Typography variant="body2" color="text.secondary">
          {reason}
        </Typography>
        {closed && actions && (
          <Box sx={{ display: "flex", gap: 1, flexWrap: "wrap", mt: 1 }}>
            {followUp && (
              <Tooltip title={followUp.disabledReason ?? ""}>
                <span>
                  <Button
                    size="small"
                    variant="text"
                    disabled={!!followUp.disabledReason}
                    onClick={followUp.onRaise}
                    sx={{ textTransform: "none" }}
                  >
                    Open follow-up discussion
                  </Button>
                </span>
              </Tooltip>
            )}
          </Box>
        )}
      </Box>
    );
  }

  if (!open) {
    return (
      <Button
        fullWidth
        variant="outlined"
        color="inherit"
        className="csm-print-hide"
        startIcon={<MessageSquarePlus size={18} />}
        onClick={() => {
          setError(null);
          onOpenChange(true);
        }}
        sx={{
          ...COMPOSER_DASHED_SX,
          "&:hover": {
            borderColor: "primary.main",
            borderStyle: "solid",
            backgroundColor: "action.hover",
          },
        }}
      >
        Comment on the GitHub discussion…
      </Button>
    );
  }

  const send = (body: string): void => {
    if (!body || add.isPending) return;
    setError(null);
    add.mutate(
      { body, idempotencyKey: composedKey.keyFor(body) },
      {
        onSuccess: () => {
          composedKey.clear();
          onDraftChange("");
          onSourceModeChange(false);
          setResetKey((k) => k + 1);
          onOpenChange(false);
        },
        onError: (e) => {
          if (requestWasRefused(e)) composedKey.clear();
          const code = (e as { payload?: { errorCode?: string } }).payload?.errorCode;
          setError(code === "discussion_closed" ? PRODUCT_DISCUSSION_CLOSED_REASON : e.message);
        },
      },
    );
  };

  return (
    <Card className="csm-print-hide" sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
        <Typography variant="subtitle2">Comment</Typography>
        <Button
          size="small"
          variant="text"
          color="inherit"
          disabled={add.isPending}
          onClick={() => {
            onDraftChange("");
            onSourceModeChange(false);
            setError(null);
            onOpenChange(false);
          }}
        >
          Cancel
        </Button>
      </Box>
      <MarkdownCommentInput
        autoFocus
        value={draft}
        onChange={onDraftChange}
        sourceMode={sourceMode}
        onSourceModeChange={onSourceModeChange}
        onSubmit={send}
        submitting={add.isPending}
        error={error}
        resetKey={resetKey}
        maxChars={MAX_COMMENT_CHARS}
      />
    </Card>
  );
}

/** Shares one write-back state (see `useProductDiscussionActionState`) between the
 * header's "Change state" menu and the pending / failed rows elsewhere. */
export function ProductDiscussionActionsProvider({
  item,
  ctx,
  children,
}: {
  item: ProductDiscussionDetail;
  ctx: ProductDiscussionActionContext;
  children: ReactNode;
}): JSX.Element {
  const state = useProductDiscussionActionState(item, ctx);
  return (
    <ProductDiscussionActionStateContext.Provider value={state}>
      {children}
    </ProductDiscussionActionStateContext.Provider>
  );
}

const STATE_ACTION_ICON = {
  move: <Clock size={16} />,
  close: <CheckCircle size={16} />,
};

/** "Change state" dropdown, styled like the case's: "Waiting on Product Team"
 * and "Close" (which opens a confirmation). A disabled item says why. Renders
 * nothing for a user who cannot write. */
export function ProductDiscussionStateMenu({ item }: { item: ProductDiscussionDetail }): JSX.Element | null {
  const state = useProductDiscussionActionContext();
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  if (!state || !state.canWrite) return null;
  const { confirm } = state;

  return (
    <>
      <Button
        size="small"
        variant="contained"
        color="primary"
        endIcon={<ChevronDown size={16} />}
        onClick={(e) => setAnchor(e.currentTarget)}
      >
        Change state
      </Button>
      <Menu
        anchorEl={anchor}
        open={!!anchor}
        onClose={() => setAnchor(null)}
        // Disabled items stay reachable with the arrow keys, so their reason
        // can be read by keyboard and screen-reader users too.
        slotProps={{ list: { disabledItemsFocusable: true } }}
      >
        {state.actions.map((a) => (
          <MenuItem
            key={a.key}
            disabled={!!a.disabledReason}
            onClick={() => {
              if (a.disabledReason) return;
              setAnchor(null);
              a.run();
            }}
            // MUI fades a disabled item to 38%; the reason must stay readable, so
            // the item keeps full opacity and only the icon and label are muted.
            sx={{ gap: 1.25, minHeight: 36, "&.Mui-disabled": { opacity: 1 } }}
          >
            <Box
              sx={{
                color: a.key === "close" ? "warning.main" : "primary.main",
                display: "flex",
                opacity: a.disabledReason ? 0.4 : 1,
              }}
            >
              {STATE_ACTION_ICON[a.key]}
            </Box>
            <ListItemText
              primary={a.label}
              secondary={a.disabledReason ?? undefined}
              slotProps={{
                primary: a.disabledReason ? { sx: { color: "text.disabled" } } : undefined,
                secondary: { variant: "caption", sx: { color: "text.secondary" } },
              }}
            />
          </MenuItem>
        ))}
        {state.followUp && item.github.state === "CLOSED" && [
          <Divider key="follow-up-divider" />,
          <MenuItem
            key="follow-up"
            disabled={!!state.followUp.disabledReason}
            onClick={() => {
              if (!state.followUp || state.followUp.disabledReason) return;
              setAnchor(null);
              state.followUp.onRaise();
            }}
            sx={{ gap: 1.25, minHeight: 36, "&.Mui-disabled": { opacity: 1 } }}
          >
            <Box sx={{ color: "primary.main", display: "flex", opacity: state.followUp.disabledReason ? 0.4 : 1 }}>
              <MessageSquarePlus size={16} />
            </Box>
            <ListItemText
              primary="Open follow-up discussion"
              secondary={state.followUp.disabledReason ?? undefined}
              slotProps={{
                primary: state.followUp.disabledReason ? { sx: { color: "text.disabled" } } : undefined,
                secondary: { variant: "caption", sx: { color: "text.secondary" } },
              }}
            />
          </MenuItem>,
        ]}
      </Menu>

      <Dialog
        open={confirm.open}
        onClose={confirm.onCancel}
        aria-labelledby="close-product-discussion-title"
      >
        <DialogTitle id="close-product-discussion-title">Close discussion</DialogTitle>
        <DialogContent>
          <Typography variant="body2">
            Close {item.github.owner}/{item.github.repository}#{item.github.issueNumber} on GitHub?
          </Typography>
        </DialogContent>
        <DialogActions>
          <Button
            autoFocus
            onClick={confirm.onCancel}
            disabled={confirm.pending}
            sx={{ textTransform: "none" }}
          >
            Cancel
          </Button>
          <Button
            variant="contained"
            color="error"
            onClick={confirm.onConfirm}
            disabled={confirm.pending}
            sx={{ textTransform: "none" }}
          >
            Close discussion
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}

function FailedRow({
  label,
  cmd,
}: {
  label: string;
  cmd: ProductGitHubCommand;
}): JSX.Element | null {
  const state = useProductDiscussionActionContext();
  if (!state) return null;
  return (
    <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
      <Typography variant="body2" color="error">
        {label} failed{cmd.lastError ? `: ${cmd.lastError}` : ""}
      </Typography>
      <Button
        size="small"
        variant="outlined"
        disabled={state.busy}
        onClick={() => state.retry(cmd.id)}
        sx={{ textTransform: "none" }}
      >
        Retry
      </Button>
    </Box>
  );
}

/** A cancelled move, close or re-open: informational (nothing to retry), until dismissed. */
function CancelledRow({ cmd }: { cmd: ProductGitHubCommand }): JSX.Element | null {
  const state = useProductDiscussionActionContext();
  if (!state) return null;
  return (
    <Alert severity="info" onClose={() => state.dismissCancelled(cmd.id)}>
      {cmd.lastError?.trim() ? `Not done: ${cmd.lastError.trim()}` : "This action was cancelled."}
    </Alert>
  );
}

/** Pending, "waiting for GitHub" and failed (with Retry) rows of the state
 * changes. Renders nothing for a non-writer or when there is nothing to say. */
export function ProductDiscussionActionStatus(): JSX.Element | null {
  const state = useProductDiscussionActionContext();
  if (!state || !state.canWrite) return null;
  const {
    movePending,
    closePending,
    showAwaiting,
    moveFailed,
    closeFailed,
    moveCancelled,
    closeCancelled,
  } = state;
  if (
    !movePending &&
    !closePending &&
    !showAwaiting &&
    !moveFailed &&
    !closeFailed &&
    !moveCancelled &&
    !closeCancelled
  ) {
    return null;
  }
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}>
      {movePending && (
        <Typography variant="body2" color="text.secondary">
          Move to WOW pending
        </Typography>
      )}
      {closePending && (
        <Typography variant="body2" color="text.secondary">
          Close pending
        </Typography>
      )}
      {showAwaiting && (
        <Typography variant="body2" color="text.secondary">
          Waiting for GitHub to confirm
        </Typography>
      )}
      {moveFailed && <FailedRow label="Move to WOW" cmd={moveFailed} />}
      {closeFailed && (
        <FailedRow label={closeFailed.targetState === "OPEN" ? "Re-open" : "Close"} cmd={closeFailed} />
      )}
      {moveCancelled && <CancelledRow cmd={moveCancelled} />}
      {closeCancelled && <CancelledRow cmd={closeCancelled} />}
    </Box>
  );
}
