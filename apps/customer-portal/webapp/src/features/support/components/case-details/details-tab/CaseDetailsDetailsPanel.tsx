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

import { NESTED_LIST_SX } from "@components/rich-text-editor/nestedListSx";
import type { CaseDetailsDetailsPanelProps } from "@features/support/types/supportComponents";
import {
  Autocomplete,
  Box,
  Button,
  Checkbox,
  Chip,
  Divider,
  Stack,
  TextField,
  Tooltip,
  Typography,
  alpha,
  useTheme,
} from "@wso2/oxygen-ui";
import {
  Calendar,
  CircleCheck,
  Clock,
  Package,
  Tag,
  Building2,
  Info,
  Lock,
  Mail,
  FileText,
  ExternalLink,
  Pencil,
  MessageSquare,
} from "@wso2/oxygen-ui-icons-react";
import { type JSX, useState, useMemo } from "react";
import { Link, useLocation, useParams } from "react-router";
import useGetProjectContacts from "@features/settings/api/useGetProjectContacts";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import { usePatchCase } from "@features/support/api/usePatchCase";
import { useGetCaseFeedback } from "@features/support/api/useGetCaseFeedback";
import { customerWatcherEmails, diffWatchList, isCustomerWatcher, isRegisteredContact } from "@features/support/utils/watchList";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useSuccessBanner } from "@context/success-banner/SuccessBannerContext";
import DOMPurify from "dompurify";
import { DESCRIPTION_PURIFY_CONFIG } from "@utils/common";
import { getSeverityLegendColor } from "@features/dashboard/utils/dashboard";
import AssignedEngineerDisplay from "@case-details-details/AssignedEngineerDisplay";
import CaseDetailsCard from "@case-details-details/CaseDetailsCard";
import CaseEscalationLevelsCard from "@case-details-details/CaseEscalationLevelsCard";
import ApiErrorState from "@components/error/ApiErrorState";
import TechnicalTeamBadge from "@components/TechnicalTeamBadge";
import { stripStaffNameMarker } from "@utils/staffNameMarker";
import { joinStaffName } from "@utils/staffNameMarker";
import {
  formatValue,
  formatUtcToLocalNoTimezone,
  formatDateOnly,
  getAssignedEngineerLabel,
  getStatusColor,
  mapSeverityToDisplay,
  resolveColorFromTheme,
  isSecurityReportAnalysisType,
  stripHtml,
} from "@features/support/utils/support";

/**
 * CaseDetailsDetailsPanel displays case overview, product & environment, and customer information
 * in three stacked cards using data from useGetCaseDetails API.
 *
 * @param {CaseDetailsDetailsPanelProps} props - Case details data and error state.
 * @returns {JSX.Element} The details panel or error state.
 */
export default function CaseDetailsDetailsPanel({
  data,
  isError,
  error,
  isEngagement = false,
  isServiceRequest = false,
  projectId: propProjectId,
  caseId = "",
}: CaseDetailsDetailsPanelProps): JSX.Element {
  const theme = useTheme();
  const { projectId: paramProjectId = "" } = useParams<{ projectId: string }>();
  const projectId = propProjectId ?? paramProjectId;
  const location = useLocation();

  const [isEditingWatchList, setIsEditingWatchList] = useState(false);
  const [pendingWatchList, setPendingWatchList] = useState<string[]>([]);
  const [savedWatchList, setSavedWatchList] = useState<string[] | null>(null);
  // The list the current edit started from. The save sends only the difference
  // to it (see diffWatchList), so a watcher added elsewhere meanwhile is kept.
  const [watchListBaseline, setWatchListBaseline] = useState<string[]>([]);

  const { data: contactsData, isLoading: isContactsLoading, isError: isContactsError } = useGetProjectContacts(projectId);
  const { data: userDetails, isLoading: isUserDetailsLoading } = useGetUserDetails();
  const isCurrentUserLead =
    isContactsLoading || isUserDetailsLoading
      ? undefined
      : contactsData?.find(
          (c) => c.email?.toLowerCase() === userDetails?.email?.toLowerCase(),
        )?.isLead ?? false;
  // The watch list is grouped by who is a project contact (customers) and who
  // is not (the internal team), not by the user's own type. Null until the
  // contacts load, when the watcher's internal flag decides instead.
  const customerEmails = useMemo(
    () => (contactsData ? customerWatcherEmails(contactsData) : null),
    [contactsData],
  );
  const contactOptions = useMemo(
    () =>
      (contactsData ?? [])
        .filter((c) => c.isCsAdmin || c.isCsIntegrationUser || c.isPortalUser || !c.isSecurityContact)
        .map((c) => ({
          label: joinStaffName(c.firstName, c.lastName) || c.email,
          value: c.email,
          // An invited contact cannot be added to a watch list until they have
          // registered, i.e. signed in to the app once.
          needsRegistration: !isRegisteredContact(c),
        }))
        .sort((a, b) => a.label.localeCompare(b.label)),
    [contactsData],
  );

  const { showError } = useErrorBanner();
  const { showSuccess } = useSuccessBanner();
  const { mutate: patchCase, isPending: isPatchPending } = usePatchCase(projectId, caseId);
  const isClosed = data?.status?.label?.trim().toLowerCase() === "closed";
  const { data: feedback } = useGetCaseFeedback(caseId, isClosed);

  const handleEditWatchList = () => {
    const current = savedWatchList ?? (data?.watchList ?? [])
      .map((w) => w.email ?? w.userName ?? w.name ?? "")
      .filter(Boolean);
    setPendingWatchList(current);
    setWatchListBaseline(current);
    setIsEditingWatchList(true);
  };

  const handleSaveWatchList = () => {
    const change = diffWatchList(watchListBaseline, pendingWatchList);
    if (change.addWatchers.length === 0 && change.removeWatchers.length === 0) {
      // Nothing changed: no request, and nothing to claim was updated.
      setIsEditingWatchList(false);
      return;
    }
    const optimisticList = [...pendingWatchList];
    setSavedWatchList(optimisticList);
    patchCase({
      ...(change.addWatchers.length > 0 && { addWatchers: change.addWatchers }),
      ...(change.removeWatchers.length > 0 && { removeWatchers: change.removeWatchers }),
    }, {
      onSuccess: () => {
        setIsEditingWatchList(false);
        setSavedWatchList(null);
        showSuccess("Watch list updated successfully");
      },
      onError: () => {
        setSavedWatchList(null);
        showError("Failed to update watch list. Please try again.");
      },
    });
  };
  const basePath = location.pathname.includes("/operations/")
    ? "operations"
    : "support";

  const isSecurityReportAnalysis = isSecurityReportAnalysisType(data?.type);
  const overviewTitle = isSecurityReportAnalysis
    ? "Security Report Analysis Overview"
    : isEngagement
      ? "Engagement Overview"
      : isServiceRequest
        ? "Service Request Overview"
        : "Case Overview";
  const overviewIdLabel = isSecurityReportAnalysis
    ? "Security Report Analysis ID"
    : isEngagement
      ? "Engagement ID"
      : isServiceRequest
        ? "Request number"
        : "Case ID";

  const productDisplayName = data?.deployedProduct?.label?.trim?.()?.length
    ? data.deployedProduct.label
    : (data?.product?.label ?? null);
  const relatedChangeRequest = data?.changeRequests?.[0];

  if (isError) {
    return (
      <ApiErrorState
        error={error}
        fallbackMessage="Something went wrong while loading case details."
        containerSx={{ py: 10 }}
      />
    );
  }

  const statusLabel = data?.status?.label ?? null;
  const severityLabel = data?.severity?.label ?? null;
  const statusColorPath = getStatusColor(statusLabel ?? undefined);
  const resolvedStatusColor = resolveColorFromTheme(statusColorPath, theme);

  const assignedEngineer = data?.assignedEngineer;

  const labelSx = {
    variant: "body2" as const,
    color: "text.secondary",
    sx: { mb: 0.5 },
  };

  const valueSx = { variant: "body2" as const, color: "text.primary" };

  const twoColumnGridSx = {
    display: "grid",
    gridTemplateColumns: { xs: "1fr", md: "1fr 1fr" },
    gap: 3,
  };

  return (
    <Stack spacing={3}>
      {/* Section 1: Overview */}
      <CaseDetailsCard
        title={overviewTitle}
        icon={<Info size={20} aria-hidden />}
        rightAction={
          isServiceRequest ? (
            <Button
              component={Link}
              to={
                relatedChangeRequest
                  ? `/projects/${projectId}/${basePath}/change-requests/${relatedChangeRequest.id}`
                  : ""
              }
              state={{
                returnTo: location.pathname + location.search,
              }}
              variant="text"
              size="small"
              startIcon={<ExternalLink size={14} />}
              disabled={!relatedChangeRequest}
              sx={{ minHeight: "unset", p: 0, textTransform: "none" }}
            >
              View related change request
            </Button>
          ) : null
        }
      >
        <Box sx={twoColumnGridSx}>
          <Box>
            <Typography {...labelSx}>{overviewIdLabel}</Typography>
            <Typography {...valueSx}>{formatValue(data?.number)}</Typography>
          </Box>
          {data?.internalId ? (
            <Box>
              <Typography {...labelSx}>Sequence ID</Typography>
              <Typography {...valueSx}>
                {formatValue(data.internalId)}
              </Typography>
            </Box>
          ) : null}
          <Box>
            <Typography {...labelSx}>Status</Typography>
            <Stack direction="row" spacing={0.75} alignItems="center">
              <Box
                sx={{
                  width: 8,
                  height: 8,
                  borderRadius: "50%",
                  bgcolor: resolvedStatusColor,
                  flexShrink: 0,
                }}
              />
              <Typography variant="caption" color="text.secondary">
                {formatValue(statusLabel)}
              </Typography>
            </Stack>
          </Box>
          {!isEngagement && !isSecurityReportAnalysis && !isServiceRequest && (
            <Box>
              <Typography {...labelSx}>Severity</Typography>
              <Chip
                label={mapSeverityToDisplay(severityLabel ?? undefined)}
                size="small"
                variant="outlined"
                sx={{
                  bgcolor: alpha(
                    getSeverityLegendColor(severityLabel ?? undefined),
                    0.1,
                  ),
                  color: getSeverityLegendColor(severityLabel ?? undefined),
                  borderColor: alpha(
                    getSeverityLegendColor(severityLabel ?? undefined),
                    0.3,
                  ),
                  fontWeight: 500,
                  px: 0,
                  height: 20,
                  fontSize: "0.75rem",
                  "& .MuiChip-label": {
                    pl: "6px",
                    pr: "6px",
                  },
                }}
              />
            </Box>
          )}
          {isEngagement ? (
            data?.engagementType && (
              <Box>
                <Typography {...labelSx}>Engagement Type</Typography>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <Tag
                    size={16}
                    color={theme.palette.text.secondary}
                    aria-hidden
                  />
                  <Typography {...valueSx}>
                    {formatValue(data.engagementType)}
                  </Typography>
                </Stack>
              </Box>
            )
          ) : (
            (!isServiceRequest || data?.issueType) && (
              <Box>
                <Typography {...labelSx}>Category</Typography>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <Tag
                    size={16}
                    color={theme.palette.text.secondary}
                    aria-hidden
                  />
                  <Typography {...valueSx}>
                    {formatValue(data?.issueType)}
                  </Typography>
                </Stack>
              </Box>
            )
          )}
          {data?.createdBy ? (
            <Box>
              <Typography {...labelSx}>Created by</Typography>
              <Stack direction="row" alignItems="center" spacing={0.75}>
                <Typography {...valueSx}>
                  {formatValue(stripStaffNameMarker(data.createdBy))}
                </Typography>
                {data.createdByIsInternal && <TechnicalTeamBadge />}
              </Stack>
            </Box>
          ) : null}
          {data?.relatedCase?.id ? (
            <Box>
              <Typography {...labelSx}>Related Case</Typography>
              <Link
                to={`/projects/${projectId}/support/cases/${data.relatedCase.id}`}
                state={{ returnTo: location.pathname + location.search }}
              >
                <Typography {...valueSx} color="primary.main">
                  {formatValue(data.relatedCase.label)}
                </Typography>
              </Link>
            </Box>
          ) : null}
          <Box>
            <Typography {...labelSx}>Created Date</Typography>
            <Stack direction="row" alignItems="center" spacing={1}>
              <Calendar
                size={16}
                color={theme.palette.text.secondary}
                aria-hidden
              />
              <Typography {...valueSx}>
                {formatDateOnly(data?.createdOn)}
              </Typography>
            </Stack>
          </Box>
          <Box>
            <Typography {...labelSx}>Last Updated</Typography>
            <Stack direction="row" alignItems="center" spacing={1}>
              <Clock
                size={16}
                color={theme.palette.text.secondary}
                aria-hidden
              />
              <Typography {...valueSx}>
                {formatDateOnly(data?.updatedOn)}
              </Typography>
            </Stack>
          </Box>
          {isServiceRequest && data?.duration ? (
            <Box>
              <Typography {...labelSx}>Duration</Typography>
              <Typography {...valueSx}>{formatValue(data.duration)}</Typography>
            </Box>
          ) : null}
          {/* Related change request action is rendered in the card header (top-right) */}
          {isServiceRequest &&
          (data?.engagementStartDate || data?.engagementEndDate) ? (
            <>
              <Box>
                <Typography {...labelSx}>Engagement start</Typography>
                <Typography {...valueSx}>
                  {formatDateOnly(data?.engagementStartDate ?? null)}
                </Typography>
              </Box>
              <Box>
                <Typography {...labelSx}>Engagement end</Typography>
                <Typography {...valueSx}>
                  {formatDateOnly(data?.engagementEndDate ?? null)}
                </Typography>
              </Box>
            </>
          ) : null}
          {isServiceRequest && data?.assignedTeam ? (
            <Box>
              <Typography {...labelSx}>Assigned team</Typography>
              <Typography {...valueSx}>
                {formatValue(data.assignedTeam)}
              </Typography>
            </Box>
          ) : null}
          {isServiceRequest && (data?.catalog || data?.catalogItem) ? (
            <>
              <Box>
                <Typography {...labelSx}>Catalog</Typography>
                <Typography {...valueSx}>
                  {formatValue(data?.catalog ?? null)}
                </Typography>
              </Box>
              <Box>
                <Typography {...labelSx}>Catalog item</Typography>
                <Typography {...valueSx}>
                  {formatValue(data?.catalogItem ?? null)}
                </Typography>
              </Box>
            </>
          ) : null}
          {isSecurityReportAnalysis ? (
            <>
              <Box>
                <Typography {...labelSx}>Assigned Engineer</Typography>
                {getAssignedEngineerLabel(assignedEngineer) ? (
                  <AssignedEngineerDisplay
                    assignedEngineer={assignedEngineer}
                  />
                ) : (
                  <Typography {...valueSx}>Not available</Typography>
                )}
              </Box>
              <Box>
                <Typography {...labelSx}>Engineer Email</Typography>
                {data?.engineerEmail ? (
                  <Stack direction="row" alignItems="center" spacing={1}>
                    <Mail
                      size={16}
                      color={theme.palette.text.secondary}
                      aria-hidden
                    />
                    <Typography {...valueSx}>{data.engineerEmail}</Typography>
                  </Stack>
                ) : (
                  <Typography {...valueSx}>Not available</Typography>
                )}
              </Box>
            </>
          ) : (
            getAssignedEngineerLabel(assignedEngineer) && (
              <Box>
                <Typography {...labelSx}>Assigned Engineer</Typography>
                <AssignedEngineerDisplay assignedEngineer={assignedEngineer} />
              </Box>
            )
          )}
        </Box>
      </CaseDetailsCard>

      {isServiceRequest ? (
        <CaseDetailsCard
          title="Description"
          icon={<FileText size={20} aria-hidden />}
        >
          {data?.description ? (
            <Box
              component="div"
              sx={{
                typography: "body2",
                color: "text.primary",
                "& p": { mb: 0.5 },
                "& p:last-child": { mb: 0 },
                ...NESTED_LIST_SX,
                "& code": {
                  display: "block",
                  p: 1,
                  bgcolor: "action.hover",
                  fontSize: "0.875rem",
                  whiteSpace: "pre-wrap",
                  overflowWrap: "break-word",
                },
              }}
              // biome-ignore lint/security/noDangerouslySetInnerHtml: sanitized with DOMPurify
              dangerouslySetInnerHTML={{
                __html: DOMPurify.sanitize(data.description, DESCRIPTION_PURIFY_CONFIG),
              }}
            />
          ) : (
            <Typography {...valueSx}>Nothing</Typography>
          )}
        </CaseDetailsCard>
      ) : (
        data?.variables &&
        data.variables.length > 0 && (
          <CaseDetailsCard
            title="Request details"
            icon={<FileText size={20} aria-hidden />}
          >
            <Stack spacing={2}>
              {data.variables.map((v, i) => (
                <Box key={`${v.name}-${i}`}>
                  <Typography {...labelSx}>{formatValue(v.name)}</Typography>
                  <Typography {...valueSx} sx={{ whiteSpace: "pre-wrap" }}>
                    {stripHtml(v.value ?? "") || formatValue(v.value)}
                  </Typography>
                </Box>
              ))}
            </Stack>
          </CaseDetailsCard>
        )
      )}

      {/* Section 2: Escalation Levels */}
      {!isEngagement && !isServiceRequest && !isSecurityReportAnalysis && caseId && (
        <CaseEscalationLevelsCard
          caseId={caseId}
          currentLevelId={data?.escalationLevel?.id}
          isLead={isCurrentUserLead}
        />
      )}

      {/* Section 3: Product & Environment */}
      {!isEngagement && (
        <CaseDetailsCard
          title="Product & Environment"
          icon={<Package size={20} aria-hidden />}
        >
          <Box sx={twoColumnGridSx}>
            {isSecurityReportAnalysis && (
              <Box>
                <Typography {...labelSx}>Report Type</Typography>
                {typeof data?.type === "object" && data?.type?.label ? (
                  <Typography {...valueSx}>{data.type.label}</Typography>
                ) : typeof data?.type === "string" ? (
                  <Typography {...valueSx}>{data.type}</Typography>
                ) : (
                  <Typography {...valueSx}>Not available</Typography>
                )}
              </Box>
            )}
            <Box>
              <Typography {...labelSx}>Product Name</Typography>
              <Typography {...valueSx}>
                {formatValue(productDisplayName)}
              </Typography>
            </Box>
            {data?.deployedProduct?.version ? (
              <Box>
                <Typography {...labelSx}>Production Version</Typography>
                <Typography {...valueSx}>
                  {data.deployedProduct.version}
                </Typography>
              </Box>
            ) : null}
            <Box>
              <Typography {...labelSx}>Environment Type</Typography>
              <Typography {...valueSx}>
                {formatValue(data?.deployment?.label)}
              </Typography>
            </Box>
          </Box>
        </CaseDetailsCard>
      )}

      {/* Section 4: Closed Case Details (only when case is closed) */}
      {isClosed && (
        <CaseDetailsCard
          title={
            isServiceRequest ? "Closed Request Details" : "Closed Case Details"
          }
          icon={<CircleCheck size={20} aria-hidden />}
        >
          <Box sx={twoColumnGridSx}>
            <Box>
              <Typography {...labelSx}>Closed On</Typography>
              <Stack direction="row" alignItems="center" spacing={1}>
                <Calendar
                  size={16}
                  color={theme.palette.text.secondary}
                  aria-hidden
                />
                <Typography {...valueSx}>
                  {formatUtcToLocalNoTimezone(data?.closedOn)}
                </Typography>
              </Stack>
            </Box>
            <Box>
              <Typography {...labelSx}>Closed By</Typography>
              <Typography {...valueSx}>
                {formatValue(
                  data?.closedBy?.label ?? data?.closedBy?.name ?? null,
                )}
              </Typography>
            </Box>
          </Box>
        </CaseDetailsCard>
      )}

      {/* Section 4b: Customer Feedback (only when feedback has been submitted) */}
      {isClosed && feedback && (
        <CaseDetailsCard
          title="Customer Feedback"
          icon={<MessageSquare size={20} aria-hidden />}
        >
          <Stack spacing={1.5}>
            <Stack direction="row" spacing={2} alignItems="center">
              <Box
                component="img"
                src={feedback.emoji.selectedImage}
                alt={feedback.emoji.name}
                sx={{ width: 40, height: 40, objectFit: "contain", flexShrink: 0 }}
              />
              <Typography variant="body1" color="text.primary" sx={{ fontWeight: 600 }}>
                {feedback.emoji.name}
              </Typography>
            </Stack>
            {feedback.chips && feedback.chips.length > 0 && (
              <Stack direction="row" flexWrap="wrap" gap={1} sx={{ ml: 7 }}>
                {feedback.chips.map((chip) => (
                  <Chip
                    key={chip}
                    label={chip}
                    size="small"
                    variant="outlined"
                    sx={{ fontSize: "0.75rem" }}
                  />
                ))}
              </Stack>
            )}
            {feedback.additionalComment && (
              <Typography {...valueSx} sx={{ whiteSpace: "pre-wrap", ml: 7 }}>
                <Typography component="span" color="text.secondary" sx={{ fontWeight: 500 }}>
                  Details:{" "}
                </Typography>
                {feedback.additionalComment}
              </Typography>
            )}
            <Divider sx={{ my: 0.5 }} />
            <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
              Submitted by {feedback.createdBy} on {formatUtcToLocalNoTimezone(feedback.createdOn)}
            </Typography>
          </Stack>
        </CaseDetailsCard>
      )}

      {/* Section 5: Customer Information */}
      <CaseDetailsCard
        title="Customer Information"
        icon={<Building2 size={20} aria-hidden />}
      >
        <Box sx={twoColumnGridSx}>
          <Box>
            <Typography {...labelSx}>Organization</Typography>
            <Typography {...valueSx}>
              {formatValue(data?.account?.label)}
            </Typography>
          </Box>
          <Box>
            <Typography {...labelSx}>Account Type</Typography>
            <Chip
              label={formatValue(data?.account?.type)}
              size="small"
              variant="outlined"
              sx={{
                borderColor: "transparent",
                bgcolor: "action.hover",
                height: 20,
                fontSize: "0.75rem",
              }}
            />
          </Box>
          {!isSecurityReportAnalysis && (
            <>
              <Box>
                <Typography {...labelSx}>Project</Typography>
                <Typography {...valueSx}>
                  {formatValue(data?.project?.label)}
                </Typography>
              </Box>
              {getAssignedEngineerLabel(assignedEngineer) && (
                <Box>
                  <Typography {...labelSx}>Assigned Engineer</Typography>
                  <AssignedEngineerDisplay
                    assignedEngineer={assignedEngineer}
                  />
                </Box>
              )}
            </>
          )}
        </Box>
      </CaseDetailsCard>

      {/* Section 6: Watch List */}
      <CaseDetailsCard
        title="Watch List"
        icon={<Mail size={20} aria-hidden />}
        rightAction={
          !isEditingWatchList ? (
            <Button
              variant="text"
              size="small"
              startIcon={<Pencil size={14} />}
              onClick={handleEditWatchList}
              disabled={!caseId || data?.status?.label?.toLowerCase() === "closed"}
              sx={{ minHeight: "unset", p: 0, textTransform: "none" }}
            >
              Edit
            </Button>
          ) : null
        }
      >
        {isEditingWatchList ? (() => {
          type WatchOption = { label: string; value: string; locked?: boolean; needsRegistration?: boolean };
          // The account's 4 stakeholder watchers (CSM, technical owner, ...) —
          // the backend always re-adds these on the next write regardless of
          // what's submitted, so offering a working remove control for them
          // would be a lie. Matched by email/userName against the case's own
          // (pre-edit) watch list, since that's the only place `locked` is
          // known — a watcher just added in this same editing session was
          // never locked.
          const lockedEmails = new Set(
            (data?.watchList ?? [])
              .filter((w) => w.locked)
              .map((w) => w.email ?? w.userName ?? "")
              .filter(Boolean),
          );
          // Watchers who are not project contacts (the internal team) cannot be
          // removed by a customer either.
          const internalEmails = new Set(
            (data?.watchList ?? [])
              .filter((w) => !isCustomerWatcher(w.email ?? w.userName, !!w.isInternal, customerEmails))
              .map((w) => w.email ?? w.userName ?? "")
              .filter(Boolean),
          );
          const isLocked = (email: string) => lockedEmails.has(email) || internalEmails.has(email);
          // Registration comes from every contact, including those the option
          // list leaves out (e.g. security-only), so a fallback option for an
          // invited watcher stays blocked from re-selection once unchecked.
          // A registered row wins over an invited one for the same person.
          const registeredEmails = new Set(
            (contactsData ?? []).filter((c) => isRegisteredContact(c)).map((c) => c.email),
          );
          const unregisteredEmails = new Set(
            (contactsData ?? []).filter((c) => !registeredEmails.has(c.email)).map((c) => c.email),
          );
          const options: WatchOption[] = [...contactOptions];
          for (const watcher of data?.watchList ?? []) {
            const email = watcher.email ?? watcher.userName;
            if (email && !options.some((option) => option.value === email)) {
              options.push({
                label: stripStaffNameMarker(watcher.name) || email,
                value: email,
                needsRegistration: unregisteredEmails.has(email),
              });
            }
          }
          for (const email of pendingWatchList) {
            if (!options.some((option) => option.value === email)) options.push({ label: email, value: email });
          }
          options.sort((a, b) => a.label.localeCompare(b.label, undefined, { sensitivity: "base" }));
          const selectedOptions = pendingWatchList.map((email) => ({
            ...options.find((option) => option.value === email)!,
            locked: isLocked(email),
          }));
          const stakeholderLockHint = "Automatically watching as an account stakeholder — cannot be removed";
          const internalLockHint = "Support engineers cannot be removed from the watch list.";
          // Why an option in the list cannot be toggled, if it cannot: an invited
          // contact cannot be added (but one already on the list can be
          // removed), and a locked watcher cannot be removed.
          const disabledReason = (option: WatchOption): string | null => {
            const selected = pendingWatchList.includes(option.value);
            if (option.needsRegistration && !selected) {
              return "Invitation pending: they can be added once they've logged in to the portal for the first time.";
            }
            if (selected && isLocked(option.value)) {
              return lockedEmails.has(option.value) ? stakeholderLockHint : internalLockHint;
            }
            return null;
          };
          const renderWatcherLabel = (option: WatchOption) => (
            <Box component="span" sx={{ display: "inline-flex", alignItems: "center", gap: 0.75 }}>
              {stripStaffNameMarker(option.label)}
              {data?.watchList?.some((watcher) => (watcher.email === option.value || watcher.userName === option.value) && !isCustomerWatcher(option.value, !!watcher.isInternal, customerEmails)) && <TechnicalTeamBadge />}
            </Box>
          );
          return (
            <Box>
            <Autocomplete<WatchOption, true>
              multiple
              disableCloseOnSelect
              loading={isContactsLoading}
              loadingText="Loading..."
              options={options}
              getOptionLabel={(option) => option.label}
              value={selectedOptions}
              // An invited contact cannot be checked, but one already on the
              // watch list can still be unchecked.
              getOptionDisabled={(option) => disabledReason(option) !== null}
              onChange={(_event, newValue) => {
                const selectedEmails = newValue
                  .filter((option) => !option.needsRegistration || pendingWatchList.includes(option.value))
                  .map((option) => option.value);
                setPendingWatchList([...new Set([...selectedEmails, ...pendingWatchList.filter(isLocked)])]);
              }}
              isOptionEqualToValue={(option, val) => option.value === val.value}
              renderOption={(props, option, { selected }) => {
                const { key, ...rest } = props;
                const reason = disabledReason(option);
                const blocked = reason !== null;
                const row = (
                  <>
                    <Checkbox
                      size="small"
                      checked={selected}
                      disabled={blocked}
                      sx={{ mr: 1, p: 0.5 }}
                    />
                    {renderWatcherLabel(option)}
                  </>
                );
                return (
                  <li key={key} {...rest}>
                    {blocked ? (
                      // MUI turns pointer events off on a disabled option, so the
                      // tooltip's own wrapper switches them back on to be hoverable.
                      <Tooltip describeChild title={reason}>
                        <Box component="span" sx={{ display: "inline-flex", alignItems: "center", pointerEvents: "auto" }}>
                          {row}
                        </Box>
                      </Tooltip>
                    ) : (
                      row
                    )}
                  </li>
                );
              }}
              renderTags={(tagValue, getTagProps) =>
                tagValue.map((option, index) => {
                  const { key, onDelete, ...tagProps } = getTagProps({ index });
                  if (option.locked) {
                    // tabIndex is overridden to 0 (MUI's own getTagProps
                    // defaults a chip with no onDelete to -1, i.e.
                    // unreachable by keyboard) so a keyboard/screen-reader
                    // user can actually focus this chip and hear why it
                    // can't be removed -- mouse-only hover was previously the
                    // only way to learn that. By default MUI's Tooltip uses
                    // `title` as the wrapped child's accessible *label*
                    // (aria-label), which would replace the chip's real name;
                    // `describeChild` switches it to aria-describedby instead,
                    // so the tooltip only adds a description alongside the
                    // name. That means the chip needs its own explicit
                    // aria-label (option.label, the person's name) since the
                    // tooltip no longer supplies one.
                    return (
                      <Tooltip
                        key={key}
                        title={lockedEmails.has(option.value) ? stakeholderLockHint : internalLockHint}
                        describeChild
                      >
                        <Chip
                          label={renderWatcherLabel(option)}
                          size="small"
                          icon={<Lock size={12} aria-hidden />}
                          {...tagProps}
                          tabIndex={0}
                          aria-label={stripStaffNameMarker(option.label)}
                          sx={{ opacity: 0.6, "& .MuiChip-icon": { ml: "6px" } }}
                        />
                      </Tooltip>
                    );
                  }
                  return (
                    <Chip key={key} label={renderWatcherLabel(option)} size="small" onDelete={onDelete} {...tagProps} />
                  );
                })
              }
              renderInput={(params) => (
                <TextField
                  {...params}
                  label="Watch List"
                  placeholder="Add watchers..."
                  size="small"
                  error={isContactsError}
                  helperText={isContactsError ? "Could not load users. Please refresh and try again." : undefined}
                />
              )}
            />
            <Stack direction="row" spacing={1} justifyContent="flex-end" sx={{ mt: 1 }}>
              <Button
                variant="text"
                size="small"
                onClick={() => setIsEditingWatchList(false)}
                sx={{ minHeight: "unset", textTransform: "none" }}
                disabled={isPatchPending}
              >
                Cancel
              </Button>
              <Button
                variant="text"
                size="small"
                color="primary"
                onClick={handleSaveWatchList}
                sx={{ minHeight: "unset", textTransform: "none" }}
                loading={isPatchPending}
              >
                Save
              </Button>
            </Stack>
            </Box>
          );
        })() : (() => {
          const watchers = data?.watchList ?? [];
          const displayItems = (savedWatchList
            ? savedWatchList.map((email) => {
                const watcher = watchers.find((w) => w.email === email || w.userName === email);
                return {
                  key: email,
                  label: contactOptions.find((o) => o.value === email)?.label ?? watcher?.name ?? email,
                  isInternal: !isCustomerWatcher(email, !!watcher?.isInternal, customerEmails),
                };
              })
            : watchers
                .filter((w) => w.email ?? w.userName ?? w.name)
                .map((w) => ({
                  key: w.email ?? w.userName ?? w.name ?? "",
                  label: w.name ?? w.userName ?? w.email ?? "",
                  isInternal: !isCustomerWatcher(w.email ?? w.userName, !!w.isInternal, customerEmails),
                })))
            .map((item) => ({ ...item, label: stripStaffNameMarker(item.label) || item.key }))
            .sort((a, b) => a.label.localeCompare(b.label, undefined, { sensitivity: "base" }));
          const customers = displayItems.filter((item) => !item.isInternal);
          const engineers = displayItems.filter((item) => item.isInternal);
          const renderMembers = (members: typeof displayItems) => (
            <Stack direction="row" flexWrap="wrap" gap={1}>
              {members.map(({ key, label, isInternal }) => (
                <Chip
                  key={key}
                  label={
                    <Box component="span" sx={{ display: "inline-flex", alignItems: "center", gap: 0.75 }}>
                      {label}
                      {isInternal && <TechnicalTeamBadge />}
                    </Box>
                  }
                  size="small"
                  variant="outlined"
                  sx={{ borderColor: "transparent", bgcolor: "action.hover", height: 24, fontSize: "0.75rem" }}
                />
              ))}
            </Stack>
          );
          return displayItems.length > 0 ? (
            <Stack gap={2} aria-label="Watch list">
              {customers.length > 0 && renderMembers(customers)}
              {customers.length > 0 && engineers.length > 0 && <Divider />}
              {engineers.length > 0 && renderMembers(engineers)}
            </Stack>
          ) : (
            <Typography variant="body2" color="text.secondary">No watchers added</Typography>
          );
        })()}
      </CaseDetailsCard>
    </Stack>
  );
}
