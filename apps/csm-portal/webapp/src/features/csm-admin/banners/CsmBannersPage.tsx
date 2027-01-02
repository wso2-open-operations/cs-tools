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

import { useSavedApprovalRecipients } from "@features/csm-approvals/api/useSavedApprovalRecipients";
import ApprovalEmailOptions from "@features/csm-approvals/components/ApprovalEmailOptions";
import { approvalMessageTooLong } from "@features/csm-approvals/utils/approvalRecipients";
import ApprovalLinkDialog from "@features/csm-approvals/components/ApprovalLinkDialog";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Checkbox,
  FormControlLabel,
  IconButton,
  MenuItem,
  Paper,
  Stack,
  Switch,
  Tab,
  TablePagination,
  Tabs,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown, Pencil, Plus } from "@wso2/oxygen-ui-icons-react";
import { darken, lighten, useTheme, type Theme } from "@mui/material/styles";
import { useEffect, useMemo, useState, type ChangeEvent, type JSX, type KeyboardEvent } from "react";
import { Link as RouterLink, useLocation } from "react-router";
import {
  BANNER_TYPE_LABEL,
  EMPTY_BANNER_CONTENT,
  buildBannerHtml,
  colorsForBannerType,
  cssColorToHex,
  hasVisibleBannerHtml,
  messageKeepingTitle,
  parseBannerHtml,
  TEXT_BANNER_TYPES,
  type AlertTone,
  type BannerContent,
  type BannerType,
  type SeverityColors,
  type TextBannerType,
} from "@features/csm-admin/banners/bannerHtml";
import { nextStackOrder } from "@features/csm-admin/banners/bannerOrder";
import { fromApiTimestamp, scheduleError, scheduleLocksStatus, statusOnSchedule, toSavePortalBanner } from "@features/csm-admin/banners/bannerSave";
import { useCreatePortalBanner, usePortalBanners, useUpdatePortalBanner, type PortalBanner } from "@features/csm-admin/banners/usePortalBanners";
import Editor from "@components/rich-text-editor/Editor";
import { BE_MAX_PAGE_LIMIT } from "@constants/apiConstants";
import { isBlankHtml, sanitizeBannerHtml } from "@utils/sanitizeHtml";
import SemanticChip from "@components/SemanticChip";
import { useRequestBannerApproval } from "@features/csm-approvals/api/useApprovalMutations";
import type { BannerApproval } from "@features/csm-approvals/types/approvalRequests";
import {
  bannerApprovalChip,
  canRequestBannerApproval,
  isBannerPublishable,
} from "@features/csm-approvals/utils/approvalStatus";

type BannerStatus = "draft" | "published" | "unpublished";

interface Banner {
  id: string;
  status: BannerStatus;
  sortOrder: number;
  visibleInCustomerPortal: boolean;
  visibleInCsmPortal: boolean;
  html: string;
  startsOn: string;
  expiresOn: string;
  approval: BannerApproval | null;
}

interface BannerDraft extends BannerContent {
  status: BannerStatus;
  sortOrder: string;
  visibleInCustomerPortal: boolean;
  visibleInCsmPortal: boolean;
  startsOn: string;
  expiresOn: string;
}

const STATUS_LABEL: Record<BannerStatus, string> = {
  draft: "Draft",
  published: "Published",
  unpublished: "Unpublished",
};

/** The list's tabs: a banner's status, plus those waiting for an approver's decision. */
type BannerTab = BannerStatus | "pending_approval";

const TAB_LABEL: Record<BannerTab, string> = { ...STATUS_LABEL, pending_approval: "Pending Approval" };
const TAB_ORDER: BannerTab[] = ["published", "draft", "pending_approval", "unpublished"];

/** Whether a banner has an approval request waiting for a decision. */
function isAwaitingApproval(banner: { approval?: { status: string } | null }): boolean {
  return banner.approval?.status === "pending";
}

/** The tab a banner is listed under: waiting for approval, else its status. */
function tabOf(banner: { status: BannerStatus; approval?: { status: string } | null }): BannerTab {
  return isAwaitingApproval(banner) && banner.status !== "published" ? "pending_approval" : banner.status;
}

const CUSTOM_HTML_PLACEHOLDER =
  '<div style="background:#1f2937;color:#f9fafb;line-height:3rem;text-align:center">Planned maintenance tonight from 22:00 UTC</div>';

/** Said under the Custom box, so an admin knows what to paste and what to expect. */
const CUSTOM_HTML_HELP =
  "Paste your own HTML here to make a custom banner. Put the colours and layout in the HTML itself (inline styles work). " +
  "The banner strip is 3rem (48px) tall, so anything taller is cut off. " +
  "Scripts, forms and style tags are removed. To close the banner from your own button or link, add the data-close-banner attribute to it.";

const DEFAULT_ROWS_PER_PAGE = 20;
const ROWS_PER_PAGE_OPTIONS = [10, DEFAULT_ROWS_PER_PAGE, BE_MAX_PAGE_LIMIT];

/** Oxygen orange and the Acrylic Purple primary, used only as an outline. */
const CUSTOMER_TAG = "#ff7300";
const CSM_TAG = "#646cff";

function outlinedTag(color: string) {
  return { color, borderColor: color };
}

function toPageBanner(row: PortalBanner): Banner {
  return {
    id: row.id,
    status: row.status,
    sortOrder: row.sortOrder,
    visibleInCustomerPortal: row.visibleInCustomerPortal,
    visibleInCsmPortal: row.visibleInCsmPortal,
    html: row.html,
    startsOn: fromApiTimestamp(row.startsAt),
    expiresOn: fromApiTimestamp(row.expiresAt),
    approval: row.approval ?? null,
  };
}

/** A custom banner needs HTML that shows something once it is sanitised (text or a picture), not only markup. */
function isBlankBannerMessage(draft: BannerDraft): boolean {
  return draft.type === "custom" ? !hasVisibleBannerHtml(draft.message) : isBlankHtml(draft.message);
}

function emptyDraft(order: number): BannerDraft {
  return {
    ...EMPTY_BANNER_CONTENT,
    status: "draft",
    sortOrder: String(order),
    visibleInCustomerPortal: false,
    visibleInCsmPortal: false,
    startsOn: "",
    expiresOn: "",
  };
}

function draftFromBanner(banner: Banner): BannerDraft {
  const parsed = parseBannerHtml(banner.html);
  return {
    ...parsed,
    title: "",
    message:
      parsed.type === "image" ? "" : parsed.type === "custom" ? parsed.message : messageKeepingTitle(parsed.message, parsed.title),
    status: banner.status,
    sortOrder: String(banner.sortOrder),
    visibleInCustomerPortal: banner.visibleInCustomerPortal,
    visibleInCsmPortal: banner.visibleInCsmPortal,
    startsOn: banner.startsOn,
    expiresOn: banner.expiresOn,
  };
}

function FormatChoice({
  title,
  detail,
  selected,
  onClick,
}: {
  title: string;
  detail: string;
  selected: boolean;
  onClick: () => void;
}): JSX.Element {
  return (
    <Box
      component="button"
      type="button"
      aria-pressed={selected}
      aria-label={`Banner ${title}`}
      onClick={onClick}
      sx={(theme) => ({
        p: 1.25,
        borderRadius: 1,
        border: 2,
        borderColor: selected ? "primary.main" : "divider",
        bgcolor: selected ? "action.selected" : "background.paper",
        // A native button does not inherit the theme text colour, so the
        // title stays black in dark mode unless it is set here.
        color: "text.primary",
        cursor: "pointer",
        textAlign: "left",
        "&:hover": { borderColor: "primary.main", bgcolor: "action.hover" },
        ...theme.applyStyles("dark", {
          borderColor: selected ? theme.palette.primary.main : "rgba(255,255,255,0.45)",
          // A translucent tint, not a theme token: the selected token resolved to a
          // solid white card here, which hid the light text on it.
          bgcolor: selected ? "rgba(255,255,255,0.14)" : "rgba(255,255,255,0.06)",
          "&:hover": { borderColor: theme.palette.primary.main, bgcolor: "rgba(255,255,255,0.1)" },
        }),
      })}
    >
      <Typography variant="body2" color="text.primary" sx={{ fontWeight: 700 }}>
        {title}
      </Typography>
      <Typography variant="caption" color="text.secondary">
        {detail}
      </Typography>
    </Box>
  );
}

function BannerTypePicker({
  value,
  tones,
  onFormat,
  onTextType,
}: {
  value: BannerType;
  tones: SeverityColors;
  onFormat: (format: "image" | "text") => void;
  onTextType: (type: TextBannerType) => void;
}): JSX.Element {
  const isImage = value === "image";
  return (
    <Stack spacing={1.5}>
      <Typography variant="subtitle2" color="text.primary">Banner</Typography>
      <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
        <FormatChoice title="Image" detail="A picture. Clicking it opens the link." selected={isImage} onClick={() => onFormat("image")} />
        <FormatChoice title="Text" detail="A message. Pick a type below." selected={!isImage} onClick={() => onFormat("text")} />
      </Box>
      {!isImage && (
        <Stack spacing={0.75}>
          <Typography variant="subtitle2" color="text.primary">Types</Typography>
          {TEXT_BANNER_TYPES.map((type) => {
            const selected = value === type;
            const choose = (): void => onTextType(type);
            const onKeyDown = (event: KeyboardEvent): void => {
              if (event.key === "Enter" || event.key === " ") {
                event.preventDefault();
                choose();
              }
            };
            if (type === "custom") {
              return (
                <Box
                  key={type}
                  component="button"
                  type="button"
                  aria-pressed={selected}
                  aria-label="Banner type Custom"
                  onClick={choose}
                  sx={(theme) => ({
                    px: 1.5,
                    py: 1,
                    borderRadius: 1,
                    border: 2,
                    borderColor: selected ? "primary.main" : "divider",
                    bgcolor: "background.paper",
                    color: "text.primary",
                    cursor: "pointer",
                    textAlign: "left",
                    "&:hover": { borderColor: "primary.main" },
                    ...theme.applyStyles("dark", {
                      borderColor: selected ? theme.palette.primary.main : "rgba(255,255,255,0.45)",
                      bgcolor: "rgba(255,255,255,0.06)",
                    }),
                  })}
                >
                  <Typography variant="body2" color="text.primary" sx={{ fontWeight: 700 }}>
                    Custom
                  </Typography>
                  <Typography variant="caption" color="text.secondary">
                    Paste your own HTML to make the banner.
                  </Typography>
                </Box>
              );
            }
            return (
              <Alert
                key={type}
                severity={type}
                role="button"
                tabIndex={0}
                aria-pressed={selected}
                aria-label={`Banner type ${BANNER_TYPE_LABEL[type]}`}
                onClick={choose}
                onKeyDown={onKeyDown}
                sx={{
                  cursor: "pointer",
                  py: 0,
                  border: 2,
                  borderColor: selected ? "primary.main" : "divider",
                  backgroundColor: `${tones[type].backgroundColor} !important`,
                  backgroundImage: "none",
                  backdropFilter: "none",
                  WebkitBackdropFilter: "none",
                  // The strip stays the light banner colour in both schemes, so
                  // the name has to stay the dark tone colour. Dark mode would
                  // otherwise paint it light on that pale background.
                  color: `${tones[type].textColor} !important`,
                  "& .MuiAlert-message": { color: `${tones[type].textColor} !important` },
                  "& .MuiAlert-icon": { color: `${tones[type].iconColor} !important` },
                  boxShadow: selected ? 1 : 0,
                  "&:hover": { borderColor: "primary.main", boxShadow: 1 },
                }}
              >
                {BANNER_TYPE_LABEL[type]}
              </Alert>
            );
          })}
        </Stack>
      )}
    </Stack>
  );
}

/**
 * What an approver is shown for a banner: the stamped HTML, both audience
 * switches and the schedule. Order and status are not part of it.
 */
function approvalContentKey(d: BannerDraft, id: string): string {
  return JSON.stringify([buildBannerHtml(contentOf(d), id), d.visibleInCustomerPortal, d.visibleInCsmPortal, d.startsOn, d.expiresOn]);
}

function contentOf(draft: BannerDraft): BannerContent {
  if (draft.type === "image") {
    return {
      type: "image",
      title: "",
      message: "",
      textColor: draft.textColor,
      backgroundColor: draft.backgroundColor,
      iconColor: "",
      imageUrl: draft.imageUrl,
      linkUrl: draft.linkUrl,
      closeable: draft.closeable,
    };
  }
  return {
    type: draft.type,
    title: "",
    message: draft.message,
    textColor: draft.textColor,
    backgroundColor: draft.backgroundColor,
    iconColor: draft.iconColor,
    imageUrl: "",
    linkUrl: "",
    closeable: draft.closeable,
  };
}

function oxygenAlertColors(theme: Theme): SeverityColors {
  const tone = (name: "info" | "warning" | "error" | "success"): AlertTone => {
    const swatch =
      (theme as Theme & { colorSchemes?: { light?: { palette: Theme["palette"] } } }).colorSchemes?.light?.palette?.[name] ??
      theme.palette[name];
    const light = cssColorToHex(String(swatch.light), cssColorToHex(String(swatch.main), "#ed6c02"));
    const main = cssColorToHex(String(swatch.main), light);
    return {
      backgroundColor: cssColorToHex(lighten(light, 0.84), light),
      textColor: cssColorToHex(darken(light, 0.6), "#000000"),
      iconColor: main,
    };
  };
  return { info: tone("info"), warning: tone("warning"), error: tone("error"), success: tone("success") };
}

export default function CsmBannersPage(): JSX.Element {
  const theme = useTheme();
  const palette = useMemo(() => oxygenAlertColors(theme), [theme]);
  const bannersQuery = usePortalBanners();
  const createBanner = useCreatePortalBanner();
  const updateBanner = useUpdatePortalBanner();
  const location = useLocation();
  const requestApproval = useRequestBannerApproval();
  const [approvalFor, setApprovalFor] = useState<Banner | null>(null);
  // The dialog starts from the people the banner's last request was emailed to,
  // until the requester edits the list.
  const savedApprovalRecipients = useSavedApprovalRecipients("banner", approvalFor?.id, approvalFor !== null);
  const [editedApprovalRecipients, setApprovalRecipients] = useState<string[] | null>(null);
  const approvalRecipients = editedApprovalRecipients ?? savedApprovalRecipients;
  // The email is on by default; with it off the requester is shown the link to share.
  const [approvalSendEmail, setApprovalSendEmail] = useState(true);
  const [approvalMessage, setApprovalMessage] = useState("");
  const [linkFor, setLinkFor] = useState<string | null>(null);
  const [approvalError, setApprovalError] = useState("");
  const [approvalNotice, setApprovalNotice] = useState("");
  const banners = useMemo(() => (bannersQuery.data ?? []).map(toPageBanner), [bannersQuery.data]);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [draft, setDraft] = useState<BannerDraft>(() => emptyDraft(0));
  const [openedContentKey, setOpenedContentKey] = useState("");
  const [showErrors, setShowErrors] = useState(false);
  const [saveError, setSaveError] = useState("");
  const saving = createBanner.isPending || updateBanner.isPending;
  const [editorKey, setEditorKey] = useState(0);
  const [statusTab, setStatusTab] = useState<BannerTab>("published");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(DEFAULT_ROWS_PER_PAGE);
  const now = useMemo(() => new Date(), []);

  const sorted = useMemo(() => {
    const scheduled = banners.map((banner) => {
      const status = statusOnSchedule(banner.status, banner.startsOn, banner.expiresOn, now);
      if (status === banner.status) return banner;
      return {
        ...banner,
        status,
        ...(status === "unpublished" ? { visibleInCustomerPortal: false, visibleInCsmPortal: false } : {}),
      };
    });
    return [...scheduled].sort((a, b) => a.sortOrder - b.sortOrder || a.id.localeCompare(b.id));
  }, [banners, now]);
  const visible = useMemo(
    () => sorted.filter((banner) => tabOf(banner) === statusTab),
    [sorted, statusTab],
  );
  const pageBanners = visible.slice(page * rowsPerPage, page * rowsPerPage + rowsPerPage);
  useEffect(() => {
    const lastPage = Math.max(0, Math.ceil(visible.length / rowsPerPage) - 1);
    if (page > lastPage) setPage(lastPage);
  }, [page, rowsPerPage, visible.length]);
  const previewHtml = buildBannerHtml(contentOf(draft), editingId ?? "");
  const orderLocked = draft.status === "unpublished";
  // Publishing needs an approved request for this exact content; the backend
  // refuses (409) otherwise, so the option is only offered once one exists.
  const savedBanner = creating ? null : (banners.find((banner) => banner.id === editingId) ?? null);
  const editingApproval = savedBanner?.approval ?? null;
  // The draft's approval-relevant content differs from what the editor opened
  // with, so the saved approval no longer covers it.
  const contentChanged = !!savedBanner && openedContentKey !== "" && approvalContentKey(draft, savedBanner.id) !== openedContentKey;
  const publishAllowed = isBannerPublishable(editingApproval) && !contentChanged;
  const publishHelp = creating
    ? "Save it as a draft, then request approval to publish."
    : contentChanged
      ? "Content changed since it was approved. Save it as a draft and request approval again to publish."
      : editingApproval?.status === "pending"
      ? "Waiting for approval."
      : editingApproval?.status === "approved" && editingApproval.stale
        ? "The banner changed after it was approved. Request approval again to publish."
        : "Request approval from the banner list to publish.";
  const lockedStatus = scheduleLocksStatus(draft.startsOn, draft.expiresOn, now);
  const imageMissing = showErrors && draft.type === "image" && !draft.imageUrl.trim();
  const messageMissing = showErrors && draft.type !== "image" && isBlankBannerMessage(draft);
  const orderValue = Number(draft.sortOrder);
  const orderMissing =
    showErrors && !orderLocked && (draft.sortOrder.trim() === "" || !Number.isInteger(orderValue) || orderValue < 0);
  const scheduleMessage = showErrors ? scheduleError(draft.startsOn, draft.expiresOn) : "";

  const applyFormat = (format: "image" | "text"): void => {
    setDraft((current) => {
      if (format === "image") return { ...current, type: "image", ...colorsForBannerType("image", palette) };
      if (current.type !== "image") return current;
      return { ...current, type: "info", ...colorsForBannerType("info", palette) };
    });
  };

  const applyTextType = (type: TextBannerType): void => {
    setDraft((current) => {
      if (type === "custom" && current.type === "custom") return current;
      return { ...current, type, ...colorsForBannerType(type, palette) };
    });
  };

  const openNew = (): void => {
    setDraft({
      ...emptyDraft(nextStackOrder(sorted.map((banner) => ({ id: banner.id, sortOrder: banner.sortOrder, unpublished: banner.status === "unpublished" })))),
      type: "info",
      ...colorsForBannerType("info", palette),
    });
    setShowErrors(false);
    setSaveError("");
    setEditorKey((key) => key + 1);
    setCreating(true);
    setEditingId(crypto.randomUUID());
  };

  const openEdit = (banner: Banner): void => {
    const parsed = draftFromBanner(banner);
    const next = parsed.type === "custom" ? parsed : { ...parsed, ...colorsForBannerType(parsed.type, palette) };
    const locked = scheduleLocksStatus(next.startsOn, next.expiresOn, now);
    const opened = {
      ...next,
      ...(locked ? { status: locked } : {}),
      ...(locked === "unpublished" ? { visibleInCustomerPortal: false, visibleInCsmPortal: false } : {}),
    };
    setDraft(opened);
    setOpenedContentKey(approvalContentKey(opened, banner.id));
    setShowErrors(false);
    setSaveError("");
    setEditorKey((key) => key + 1);
    setCreating(false);
    setEditingId(banner.id);
  };

  const setStatus = (status: BannerStatus): void => {
    setDraft((current) => {
      const next = { ...current, status };
      if (status === "unpublished") {
        next.visibleInCustomerPortal = false;
        next.visibleInCsmPortal = false;
      }
      if (current.status === "unpublished" && status !== "unpublished" && editingId && !creating) {
        const others = sorted.filter((banner) => banner.id !== editingId && banner.status !== "unpublished");
        next.sortOrder = String(others.length);
      }
      return next;
    });
  };

  const save = (): void => {
    setShowErrors(true);
    const order = Number(draft.sortOrder);
    const orderBad = !orderLocked && (draft.sortOrder.trim() === "" || !Number.isInteger(order) || order < 0);
    if (orderBad) return;
    if (draft.type === "image" && !draft.imageUrl.trim()) return;
    if (draft.type !== "image" && isBlankBannerMessage(draft)) return;
    if (scheduleError(draft.startsOn, draft.expiresOn)) return;
    setShowErrors(false);
    setSaveError("");
    const id = editingId;
    if (!id || saving) return;
    const html = buildBannerHtml(contentOf(draft), creating ? "" : id);
    const status = statusOnSchedule(draft.status, draft.startsOn, draft.expiresOn, now);
    const input = toSavePortalBanner({
      status,
      sortOrder: order,
      visibleInCustomerPortal: draft.visibleInCustomerPortal,
      visibleInCsmPortal: draft.visibleInCsmPortal,
      html,
      startsOn: draft.startsOn,
      expiresOn: draft.expiresOn,
    });
    // A pending request survives a save that leaves the content as it was (an order
    // or status change), so the banner is still under Pending Approval; a content
    // change cancels it, and the banner is then listed by its status.
    const keepsPendingApproval = !creating && editingApproval?.status === "pending" && !contentChanged && status !== "published";
    const done = (): void => {
      setStatusTab(keepsPendingApproval ? "pending_approval" : status);
      setCreating(false);
      setEditingId(null);
    };
    const fail = (err: unknown): void => {
      setSaveError(err instanceof Error && err.message ? err.message : "Could not save the banner.");
    };
    if (creating) {
      createBanner.mutate(input, { onSuccess: done, onError: fail });
      return;
    }
    updateBanner.mutate({ id, input }, { onSuccess: done, onError: fail });
  };

  const setWhen = (key: "startsOn" | "expiresOn", value: string): void => {
    setDraft((current) => {
      const next = { ...current, [key]: value };
      const locked = scheduleLocksStatus(next.startsOn, next.expiresOn, now);
      if (locked === "unpublished") {
        return { ...next, status: "unpublished", visibleInCustomerPortal: false, visibleInCsmPortal: false };
      }
      if (locked) return { ...next, status: locked };
      return next;
    });
  };

  return (
    <Stack spacing={3}>
      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <Typography variant="h6">Banners</Typography>
        <Button variant="contained" startIcon={<Plus size={16} />} onClick={openNew} disabled={bannersQuery.isPending}>
          New banner
        </Button>
      </Box>

      <Tabs
        value={statusTab}
        onChange={(_, value: BannerTab) => {
          setStatusTab(value);
          setPage(0);
        }}
        sx={{ borderBottom: 1, borderColor: "divider" }}
      >
        {TAB_ORDER.map((status) => (
          <Tab
            key={status}
            value={status}
            label={`${TAB_LABEL[status]} (${sorted.filter((banner) => tabOf(banner) === status).length})`}
          />
        ))}
      </Tabs>

      <Stack spacing={2}>
        {bannersQuery.isPending && <Typography color="text.secondary">Loading banners…</Typography>}
        {bannersQuery.isError && (
          <Alert severity="error">{bannersQuery.error?.message || "Could not load banners."}</Alert>
        )}
        {!bannersQuery.isPending && !bannersQuery.isError && visible.length === 0 && (
          <Typography color="text.secondary">No {TAB_LABEL[statusTab].toLowerCase()} banners.</Typography>
        )}
        {pageBanners.map((banner) => {
          const type = parseBannerHtml(banner.html).type;
          const kind = type === "image" ? "Image" : "Text";
          return (
          <Paper
            key={banner.id}
            variant="outlined"
            sx={(theme) => ({
              borderRadius: 2,
              overflow: "hidden",
              border: "1px solid",
              borderColor: "rgba(0,0,0,0.32)",
              // palette.mode stays on the default scheme, so a mode check never
              // sees dark. applyStyles is what actually switches with the toggle.
              ...theme.applyStyles("dark", {
                borderColor: "rgba(255,255,255,0.78)",
              }),
              "&:hover": { borderColor: "primary.light" },
            })}
          >
            <Box
              data-testid={`banner-body-${banner.id}`}
              sx={{
                overflow: "hidden",
                // Keeps a banner with fixed-position content inside its own box.
                contain: "paint",
                "& [data-banner='1']": {
                  height: "3rem !important",
                  minHeight: "3rem !important",
                  maxHeight: "3rem !important",
                  paddingTop: "0 !important",
                  paddingBottom: "0 !important",
                },
                "& [data-banner-type='info'], & [data-banner-type='warning'], & [data-banner-type='error'], & [data-banner-type='success']": {
                  backgroundImage: "none",
                  backdropFilter: "none",
                  WebkitBackdropFilter: "none",
                },
                "& [data-banner-type='info']": { backgroundColor: `${palette.info.backgroundColor} !important` },
                "& [data-banner-type='warning']": { backgroundColor: `${palette.warning.backgroundColor} !important` },
                "& [data-banner-type='error']": { backgroundColor: `${palette.error.backgroundColor} !important` },
                "& [data-banner-type='success']": { backgroundColor: `${palette.success.backgroundColor} !important` },
                "& [data-banner-text] p, & [data-banner-text] div": { margin: "0 !important" },
              }}
              dangerouslySetInnerHTML={{ __html: sanitizeBannerHtml(banner.html) }}
            />
            <Box sx={{ display: "flex", alignItems: "center", gap: 1, px: 1.5, py: 1 }}>
              <IconButton size="small" aria-label="Edit" onClick={() => openEdit(banner)} sx={{ flex: "none" }}>
                <Pencil size={16} />
              </IconButton>
              <Stack direction="row" spacing={0.75} useFlexGap sx={{ flex: "1 1 auto", flexWrap: "wrap" }}>
                  <Chip size="small" variant="outlined" label={kind} sx={outlinedTag("text.primary")} />
                  {banner.status !== "unpublished" && banner.visibleInCustomerPortal && (
                    <Chip size="small" variant="outlined" label="Customer portal" sx={outlinedTag(CUSTOMER_TAG)} />
                  )}
                  {banner.status !== "unpublished" && banner.visibleInCsmPortal && (
                    <Chip size="small" variant="outlined" label="CSM portal" sx={outlinedTag(CSM_TAG)} />
                  )}
                  <SemanticChip
                    role={bannerApprovalChip(banner.approval).role}
                    label={bannerApprovalChip(banner.approval).label}
                    variant="outlined"
                  />
              </Stack>
              {banner.approval && banner.approval.status !== "cancelled" && (
                <Button
                  size="small"
                  variant="text"
                  component={RouterLink}
                  to={`/approvals/${banner.approval.id}`}
                  state={{ from: `${location.pathname}${location.search}` }}
                >
                  View approval
                </Button>
              )}
              {banner.status !== "published" &&
                canRequestBannerApproval(banner.approval) &&
                !banner.visibleInCustomerPortal &&
                !banner.visibleInCsmPortal && (
                  <Typography variant="caption" color="text.secondary">
                    To request approval, edit the banner, choose a portal and save it as a draft.
                  </Typography>
                )}
              {banner.status !== "published" &&
                canRequestBannerApproval(banner.approval) &&
                (banner.visibleInCustomerPortal || banner.visibleInCsmPortal) && (
                <Button
                  size="small"
                  variant="outlined"
                  onClick={() => {
                    setApprovalError("");
                    setApprovalRecipients(null);
                    setApprovalSendEmail(true);
                    setApprovalMessage("");
                    setApprovalFor(banner);
                  }}
                >
                  Request approval
                </Button>
              )}
            </Box>
          </Paper>
          );
        })}
      </Stack>
      {!bannersQuery.isPending && !bannersQuery.isError && (
        <TablePagination
          component="div"
          count={visible.length}
          page={page}
          onPageChange={(_, nextPage) => setPage(nextPage)}
          rowsPerPage={rowsPerPage}
          onRowsPerPageChange={(event: ChangeEvent<HTMLInputElement>) => {
            setRowsPerPage(parseInt(event.target.value, 10));
            setPage(0);
          }}
          rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
          showFirstButton
          showLastButton
        />
      )}

      {approvalNotice && (
        <Alert severity="success" onClose={() => setApprovalNotice("")}>
          {approvalNotice}
        </Alert>
      )}
      <ApprovalLinkDialog open={linkFor !== null} entityType="banner" entityId={linkFor ?? ""} onClose={() => setLinkFor(null)} />
      <Dialog open={approvalFor !== null} onClose={() => setApprovalFor(null)} maxWidth="sm" fullWidth>
        <DialogTitle>Request approval</DialogTitle>
        <DialogContent>
          <Typography variant="body2" sx={{ mb: 2 }}>
            Approvers can approve it from the portal, by email or with a link you share. The banner can be published
            once it is approved, and needs approval again if you change it afterwards.
          </Typography>
          <ApprovalEmailOptions
            sendEmail={approvalSendEmail}
            onSendEmailChange={setApprovalSendEmail}
            recipients={approvalRecipients}
            onRecipientsChange={setApprovalRecipients}
            message={approvalMessage}
            onMessageChange={setApprovalMessage}
            disabled={requestApproval.isPending}
          />
          {approvalError && (
            <Alert severity="error" sx={{ mt: 2 }}>
              {approvalError}
            </Alert>
          )}
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setApprovalFor(null)}>Cancel</Button>
          <Button
            variant="contained"
            disabled={requestApproval.isPending || approvalMessageTooLong(approvalSendEmail, approvalMessage)}
            onClick={() => {
              if (!approvalFor) return;
              requestApproval.mutate(
                {
                  bannerId: approvalFor.id,
                  sendEmail: approvalSendEmail,
                  extraRecipients: approvalRecipients,
                  message: approvalMessage,
                },
                {
                  onSuccess: (created) => {
                    // The request exists even when nobody was emailed (no approver
                    // role configured, or its lookup failed), so what the
                    // requester is told follows who was actually emailed.
                    const approversEmailed = approvalSendEmail && (created.recipients?.length ?? 0) > 0;
                    setLinkFor(approversEmailed ? null : approvalFor.id);
                    setApprovalFor(null);
                    setApprovalRecipients(null);
                    setApprovalSendEmail(true);
                    setApprovalMessage("");
                    if (approversEmailed) setApprovalNotice("Approval requested. Approvers have been notified.");
                    else if (approvalSendEmail)
                      setApprovalNotice("Approval requested, but no approver was emailed. Share the link with an approver.");
                  },
                  onError: (err) =>
                    setApprovalError(err instanceof Error && err.message ? err.message : "Could not request approval."),
                },
              );
            }}
          >
            {requestApproval.isPending ? "Requesting…" : "Request approval"}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog
        open={editingId !== null}
        onClose={() => {
          setCreating(false);
          setEditingId(null);
        }}
        maxWidth="lg"
        fullWidth
      >
        <DialogTitle>{creating ? "New banner" : "Edit banner"}</DialogTitle>
        <DialogContent
          dividers
          sx={(theme) => ({
            color: "text.primary",
            "& .MuiFormControlLabel-label, & .MuiInputBase-input, & .MuiSelect-select": {
              color: "text.primary",
            },
            // Acrylic dark fields are a faint black fill with a near-invisible
            // border, so the boxes disappear on the dialog.
            ...theme.applyStyles("dark", {
              "& .MuiOutlinedInput-root": {
                backgroundColor: "rgba(255,255,255,0.08)",
              },
              "& .MuiOutlinedInput-notchedOutline": {
                borderColor: "rgba(255,255,255,0.45)",
              },
              "& .MuiOutlinedInput-root:hover .MuiOutlinedInput-notchedOutline": {
                borderColor: "rgba(255,255,255,0.72)",
              },
              "& .MuiOutlinedInput-root.Mui-focused .MuiOutlinedInput-notchedOutline": {
                borderColor: theme.palette.primary.main,
              },
              "& .MuiOutlinedInput-root.Mui-disabled .MuiInputBase-input": {
                color: "rgba(255,255,255,0.6)",
                WebkitTextFillColor: "rgba(255,255,255,0.6)",
              },
              "& .MuiOutlinedInput-root.Mui-disabled .MuiOutlinedInput-notchedOutline": {
                borderColor: "rgba(255,255,255,0.28)",
              },
              "& .MuiInputLabel-root": {
                color: "rgba(255,255,255,0.86)",
              },
              "& .MuiInputLabel-root.Mui-focused": {
                color: theme.palette.primary.main,
              },
              "& .MuiInputLabel-root.Mui-disabled": {
                color: "rgba(255,255,255,0.55)",
              },
              "& .MuiFormHelperText-root": {
                color: "rgba(255,255,255,0.72)",
              },
              "& .MuiInputLabel-root.Mui-error, & .MuiFormHelperText-root.Mui-error": {
                color: theme.palette.error.main,
              },
              "& .MuiOutlinedInput-root.Mui-error .MuiOutlinedInput-notchedOutline": {
                borderColor: theme.palette.error.main,
              },
              "& input[type='datetime-local'], & input[type='color']": {
                colorScheme: "dark",
              },
            }),
          })}
        >
          <Box
            sx={{
              display: "grid",
              gridTemplateColumns: { xs: "1fr", md: "minmax(0, 1.15fr) minmax(280px, 0.85fr)" },
              gap: 3,
              pt: 1,
              alignItems: "start",
            }}
          >
            <Stack spacing={2}>
              <BannerTypePicker value={draft.type} tones={palette} onFormat={applyFormat} onTextType={applyTextType} />
              {draft.type === "image" ? (
                <>
                  <TextField
                    label="Image URL"
                    required
                    error={imageMissing}
                    value={draft.imageUrl}
                    helperText={imageMissing ? "Required" : "The picture fills the strip."}
                    onChange={(event) => setDraft({ ...draft, imageUrl: event.target.value })}
                  />
                  <TextField
                    label="Link URL"
                    value={draft.linkUrl}
                    helperText="Optional. Clicking the banner opens this address."
                    onChange={(event) => setDraft({ ...draft, linkUrl: event.target.value })}
                  />
                </>
              ) : (
                <>
                  {draft.type === "custom" ? (
                    <TextField
                      id="banner-html"
                      label="Banner HTML"
                      required
                      multiline
                      minRows={6}
                      maxRows={14}
                      error={messageMissing}
                      value={draft.message}
                      placeholder={CUSTOM_HTML_PLACEHOLDER}
                      helperText={messageMissing ? "Required. Paste the HTML for the banner." : CUSTOM_HTML_HELP}
                      onChange={(event) => setDraft((current) => ({ ...current, message: event.target.value }))}
                      slotProps={{ htmlInput: { spellCheck: false, autoCapitalize: "off", autoCorrect: "off" } }}
                      sx={{ "& textarea": { fontFamily: "monospace", fontSize: 13 } }}
                    />
                  ) : (
                  <Box>
                    <Typography
                      variant="body2"
                      component="label"
                      htmlFor="banner-message"
                      color={messageMissing ? "error" : "text.primary"}
                      sx={{ mb: 0.5, display: "block" }}
                    >
                      Message
                      <Box component="span" aria-hidden="true" sx={{ ml: 0.25 }}>
                        *
                      </Box>
                    </Typography>
                    <Box
                      sx={(theme) =>
                        messageMissing
                          ? {
                              "& .MuiPaper-outlined": {
                                borderColor: "error.main",
                                "&:hover:not(:focus-within)": { borderColor: "error.main" },
                                "&:focus-within": { borderColor: "error.main" },
                              },
                            }
                          : {
                              ...theme.applyStyles("dark", {
                                "& .MuiPaper-outlined": { borderColor: "rgba(255,255,255,0.45)" },
                              }),
                            }
                      }
                    >
                      <Editor
                        key={editorKey}
                        id="banner-message"
                        value={draft.message}
                        onChange={(html) => setDraft((current) => ({ ...current, message: html }))}
                        toolbarVariant="describeIssue"
                        allowLinkNewTab
                        minHeight={88}
                        maxHeight={180}
                        placeholder="Write the banner text"
                        showKeyboardHint={false}
                      />
                    </Box>
                    {messageMissing && (
                      <Typography variant="caption" color="error" sx={{ mt: 0.5, display: "block" }}>
                        Required
                      </Typography>
                    )}
                  </Box>
                  )}
                </>
              )}
              <FormControlLabel
                control={
                  <Checkbox
                    checked={draft.closeable}
                    onChange={(event) => setDraft({ ...draft, closeable: event.target.checked })}
                  />
                }
                label="Closeable"
              />
              <TextField
                label="Place in the stack"
                type="number"
                required={!orderLocked}
                disabled={orderLocked}
                error={orderMissing}
                value={draft.sortOrder}
                helperText={
                  orderMissing
                    ? draft.sortOrder.trim() === ""
                      ? "Required"
                      : "Enter a whole number, 0 or more."
                    : orderLocked
                      ? "Unpublished banners sit after the stack. The banner below this one takes its place."
                      : sorted.filter((banner) => banner.status !== "unpublished").length === 0
                        ? "This is the first banner, so it sits at the top."
                        : "0 is the top. A number already in use moves that banner and the ones below it down."
                }
                onChange={(event) => setDraft({ ...draft, sortOrder: event.target.value })}
              />
              <Box sx={{ display: "flex", flexWrap: "wrap", columnGap: 3, rowGap: 1, alignItems: "center" }}>
                <FormControlLabel
                  control={
                    <Switch
                      checked={draft.status !== "unpublished" && draft.visibleInCustomerPortal}
                      disabled={draft.status === "unpublished"}
                      onChange={(event) => setDraft({ ...draft, visibleInCustomerPortal: event.target.checked })}
                    />
                  }
                  label="Show on the customer portal"
                />
                <FormControlLabel
                  control={
                    <Switch
                      checked={draft.status !== "unpublished" && draft.visibleInCsmPortal}
                      disabled={draft.status === "unpublished"}
                      onChange={(event) => setDraft({ ...draft, visibleInCsmPortal: event.target.checked })}
                    />
                  }
                  label="Show on the CSM portal"
                />
              </Box>
              <TextField
                select
                label="Status"
                value={draft.status}
                disabled={lockedStatus !== null}
                helperText={
                  lockedStatus === "draft"
                    ? "This stays a draft until the start date."
                    : lockedStatus === "unpublished"
                      ? "The end date has passed, so this is unpublished."
                      : !publishAllowed
                        ? publishHelp
                        : undefined
                }
                onChange={(event) => setStatus(event.target.value as BannerStatus)}
              >
                <MenuItem value="draft">Draft — saved, not shown</MenuItem>
                <MenuItem value="published" disabled={!publishAllowed && (draft.status !== "published" || contentChanged)}>
                  Published — shown where the switches are on
                </MenuItem>
                <MenuItem value="unpublished">Unpublished — hidden on both portals</MenuItem>
              </TextField>
              <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 2 }}>
                <TextField
                  label="Starts"
                  type="datetime-local"
                  error={scheduleMessage !== ""}
                  value={draft.startsOn}
                  helperText={scheduleMessage || "Empty means it can show as soon as it is published."}
                  onChange={(event) => setWhen("startsOn", event.target.value)}
                  slotProps={{ inputLabel: { shrink: true } }}
                />
                <TextField
                  label="Ends"
                  type="datetime-local"
                  error={scheduleMessage !== ""}
                  value={draft.expiresOn}
                  helperText={scheduleMessage || "After this it becomes unpublished."}
                  onChange={(event) => setWhen("expiresOn", event.target.value)}
                  slotProps={{ inputLabel: { shrink: true } }}
                />
              </Box>
              {saveError && <Alert severity="error">{saveError}</Alert>}
            </Stack>
            <Paper
              variant="outlined"
              sx={(theme) => ({
                p: 2,
                position: { md: "sticky" },
                top: 8,
                color: "text.primary",
                ...theme.applyStyles("dark", { borderColor: "rgba(255,255,255,0.45)" }),
              })}
            >
              <Typography variant="subtitle1" color="text.primary">Preview</Typography>
              <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>
                This is the banner people will see.
              </Typography>
              <Box
                data-testid="banner-preview"
                sx={{
                  borderRadius: 1,
                  overflow: "hidden",
                  contain: "paint",
                  border: 1,
                  borderColor: "divider",
                  "& [data-banner='1']": {
                    height: "3rem !important",
                    minHeight: "3rem !important",
                    maxHeight: "3rem !important",
                    paddingTop: "0 !important",
                    paddingBottom: "0 !important",
                  },
                  "& [data-banner-text] p, & [data-banner-text] div": { margin: "0 !important" },
                }}
                dangerouslySetInnerHTML={{ __html: sanitizeBannerHtml(previewHtml) }}
              />
              <Accordion disableGutters elevation={0} sx={{ mt: 1, "&:before": { display: "none" } }}>
                <AccordionSummary expandIcon={<ChevronDown size={16} />}>
                  <Typography variant="body2" color="text.primary">Show HTML source</Typography>
                </AccordionSummary>
                <AccordionDetails>
                  <Box
                    component="pre"
                    sx={{
                      m: 0,
                      p: 1.5,
                      overflow: "auto",
                      whiteSpace: "pre-wrap",
                      wordBreak: "break-word",
                      fontSize: 12,
                      color: "text.primary",
                      bgcolor: "action.hover",
                      borderRadius: 1,
                    }}
                  >
                    {previewHtml}
                  </Box>
                </AccordionDetails>
              </Accordion>
            </Paper>
          </Box>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setEditingId(null)}>Cancel</Button>
          <Button variant="contained" onClick={save} disabled={saving}>
            {saving ? "Saving…" : "Save"}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
