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

import { CREATE_FORM_MAX_ATTACHMENTS } from "@config/attachmentLimitsConfig";
import {
  Box,
  Button,
  Card,
  FormControl,
  FormHelperText,
  Grid,
  InputLabel,
  MenuItem,
  Select,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import { useMemo, useState, type JSX } from "react";
import { useLocation, useSearchParams } from "react-router";

import { BackendApiError } from "@api/backend/client";
import Editor from "@components/rich-text-editor/Editor";
import {
  preCreateImagesErrorMessage,
  usePreCreateInlineImages,
} from "@features/csm-cases/api/usePreCreateInlineImages";
import RequiredMark from "@components/RequiredMark";
import AttachmentsField from "@components/attachments/AttachmentsField";
import type { PendingAttachment } from "@components/attachments/pendingAttachment";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import CaseWatchListSection from "@features/csm-cases/components/CaseWatchListSection";
import { useCreateWatchList } from "@features/csm-cases/hooks/useCreateWatchList";
import ProjectSelectionField from "@features/csm-cases/components/ProjectSelectionField";
import { useSearchDeployments } from "@features/csm-cases/api/useSearchDeployments";
import { useDeployedProductOptions } from "@features/csm-cases/api/useDeployedProductOptions";
import { usePostCsmCase } from "@features/csm-cases/api/usePostCsmCase";
import { useReportDraftUploads } from "@features/csm-cases/api/useReportDraftUploads";
import EditorUploadProgress from "@components/rich-text-editor/EditorUploadProgress";
import { useNavTransition } from "@hooks/useNavTransition";

/** The rich-text editor emits `<p></p>` when empty; check the stripped text. */
function isEmptyHtml(html: string): boolean {
  return html.replace(/<[^>]*>/g, "").replace(/&nbsp;/g, " ").trim().length === 0;
}

/** Today as YYYY-MM-DD, for the auto-generated report title. */
function todayStamp(): string {
  const d = new Date();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  return `${d.getFullYear()}-${mm}-${dd}`;
}

export default function CreateSecurityReportPage(): JSX.Element {
  const navigate = useNavTransition();
  const { showError } = useErrorBanner();

  // When opened from a project's page (`/security-center/reports/new?projectId=…`),
  // the project is fixed and shown read-only, mirroring CsmCaseCreatePage's
  // `?projectId=` lock — the engineer can't accidentally file against the
  // wrong project. Opened without the param (the Security Center list entry),
  // the searchable picker is shown.
  const [searchParams] = useSearchParams();
  const lockedProjectId = searchParams.get("projectId") ?? "";

  // Set when opened from a project's page Create menu (state: { from:
  // "/customers/projects/:id" }), so Back/Cancel return there instead of the
  // hardcoded Security Center list, and the newly created report's own Back
  // button (reading this same convention) returns there too.
  const backState = useLocation().state as { from?: string } | undefined;
  const backTarget = backState?.from ?? "/security-center";

  const [projectId, setProjectId] = useState(lockedProjectId);
  const watchList = useCreateWatchList({ projectId, prefill: "security" });
  const [deploymentId, setDeploymentId] = useState("");
  const [deployedProductId, setDeployedProductId] = useState("");
  const [subject, setSubject] = useState("");
  // Once the engineer edits the subject we stop auto-regenerating it, so a later
  // product reselect doesn't clobber their text.
  const [subjectEdited, setSubjectEdited] = useState(false);
  const [description, setDescription] = useState("");
  const [attachments, setAttachments] = useState<PendingAttachment[]>([]);

  const descriptionImages = usePreCreateInlineImages(projectId || undefined);

  const deployments = useSearchDeployments(projectId || undefined);
  const deployedProducts = useDeployedProductOptions(deploymentId || undefined);
  const postCase = usePostCsmCase();
  // The report's files are uploaded BEFORE the case is created (as drafts of the
  // project), so a security report never exists without its report: a cancel or a
  // refresh while they upload leaves nothing behind.
  const reportDrafts = useReportDraftUploads(projectId || undefined);
  const [submitting, setSubmitting] = useState(false);

  // Auto-generate the report title as "{Deployment} - {Product} - {date}" when
  // the product is chosen (both names are loaded by then), matching the customer
  // portal. Event-driven so it stays editable and avoids a setState effect.
  const regenerateSubject = (depId: string, prodId: string): void => {
    if (subjectEdited) return;
    const depName = deployments.data?.find((d) => d.id === depId)?.name;
    const prodLabel = deployedProducts.data?.find((dp) => dp.id === prodId)?.label;
    if (depName && prodLabel) {
      setSubject(`${depName} - ${prodLabel} - ${todayStamp()}`.slice(0, 200));
    }
  };

  // Cascade resets: a parent change invalidates its children.
  const onProjectChange = (next: string): void => {
    setProjectId(next);
    watchList.reset();
    setDeploymentId("");
    setDeployedProductId("");
  };
  const onDeploymentChange = (next: string): void => {
    setDeploymentId(next);
    setDeployedProductId("");
  };
  const onDeployedProductChange = (next: string): void => {
    setDeployedProductId(next);
    regenerateSubject(deploymentId, next);
  };

  const hasOptionsError = deployments.isError || deployedProducts.isError;
  const retryOptions = (): void => {
    if (deployments.isError) void deployments.refetch();
    if (deployedProducts.isError) void deployedProducts.refetch();
  };

  // At least one file must be chosen. The files are uploaded before the report is
  // created and the backend refuses a report without one; the form says so first.
  const canSubmit = useMemo(
    () =>
      !!projectId &&
      !!deploymentId &&
      !!deployedProductId &&
      subject.trim().length > 0 &&
      !isEmptyHtml(description) &&
      attachments.length > 0 &&
      // Hold submit until the project's contacts load so pre-filled watchers are not dropped.
      !watchList.contactsLoading &&
      !submitting,
    [
      projectId,
      deploymentId,
      deployedProductId,
      subject,
      description,
      attachments,
      watchList.contactsLoading,
      submitting,
    ],
  );

  const handleSubmit = async (): Promise<void> => {
    if (!canSubmit) return;
    setSubmitting(true);
    // The description's images are stored first, under the project, so the
    // create request carries `/<attachment id>` references. If one cannot be
    // stored nothing is created and the form stays as it is.
    let descriptionHtml: string;
    try {
      descriptionHtml = await descriptionImages.uploadImages(description);
    } catch (err) {
      setSubmitting(false);
      showError(preCreateImagesErrorMessage(err));
      return;
    }
    // The report's files go before the case, and the case is created only once they
    // are stored: it names them, and the backend refuses a security report without.
    const report = await reportDrafts.upload(attachments);
    if (!report.ok) {
      setSubmitting(false);
      // Stopped by the person: nothing was created and there is nothing to report.
      if (!report.cancelled) {
        showError(`${report.message} The security report was not submitted; try again.`);
      }
      return;
    }
    try {
      const created = await postCase.mutateAsync({
        type: "security_report_analysis",
        ...watchList.watchListPayload,
        projectId,
        deploymentId,
        deployedProductId,
        subject: subject.trim(),
        description: descriptionHtml,
        attachmentIds: report.ids,
      });
      descriptionImages.release(description);
      navigate(`/security-center/security-reports/${created.id}`, {
        state: { from: backTarget },
      });
    } catch (err) {
      setSubmitting(false);
      // The backend surfaces real validation messages on 4xx; show them.
      const msg =
        err instanceof BackendApiError && err.status < 500 && err.message
          ? err.message
          : "Could not create the security report. Please try again.";
      showError(msg, err);
    }
  };

  return (
    <Box sx={{ width: "100%", px: 3, py: 3 }}>
      <Button
        variant="text"
        startIcon={<ArrowLeft size={16} />}
        onClick={() => navigate(backTarget)}
        sx={{ mb: 1 }}
      >
        Back
      </Button>
      <Typography variant="h5" sx={{ mb: 2 }}>
        New security report
      </Typography>

      <Card variant="outlined" sx={{ p: 3 }}>
        {hasOptionsError && (
          <Box
            sx={{
              mb: 2,
              display: "flex",
              alignItems: "center",
              gap: 1.5,
              flexWrap: "wrap",
            }}
          >
            <Typography variant="body2" color="error.main">
              Some dropdown options failed to load.
            </Typography>
            <Button size="small" variant="outlined" onClick={retryOptions}>
              Retry
            </Button>
          </Box>
        )}

        <Grid container spacing={2.5}>
          <Grid size={{ xs: 12, md: 4 }}>
            <ProjectSelectionField
              value={projectId}
              onChange={onProjectChange}
              lockedProjectId={lockedProjectId}
              required
            />
          </Grid>

          <Grid size={{ xs: 12, md: 4 }}>
            <FormControl fullWidth size="small" required>
              <InputLabel
                id="sra-deployment-label"
                shrink={deploymentId !== ""}
                sx={{ top: "0px !important" }}
              >
                Deployment
              </InputLabel>
              <Select
                labelId="sra-deployment-label"
                label="Deployment"
                value={deploymentId}
                onChange={(e) => onDeploymentChange(String(e.target.value))}
                disabled={!projectId || deployments.isLoading}
                notched={deploymentId !== ""}
              >
                {(deployments.data ?? []).map((d) => (
                  <MenuItem key={d.id} value={d.id}>
                    {d.name ?? d.id}
                  </MenuItem>
                ))}
              </Select>
              {!projectId ? (
                <FormHelperText>Select a project first</FormHelperText>
              ) : deployments.isLoading ? (
                <FormHelperText>Loading deployments…</FormHelperText>
              ) : (deployments.data ?? []).length === 0 ? (
                <FormHelperText>No deployments found for this project.</FormHelperText>
              ) : null}
            </FormControl>
          </Grid>

          <Grid size={{ xs: 12, md: 4 }}>
            <FormControl fullWidth size="small" required>
              <InputLabel
                id="sra-product-label"
                shrink={deployedProductId !== ""}
                sx={{ top: "0px !important" }}
              >
                Deployed product
              </InputLabel>
              <Select
                labelId="sra-product-label"
                label="Deployed product"
                value={deployedProductId}
                onChange={(e) => onDeployedProductChange(String(e.target.value))}
                disabled={!deploymentId || deployedProducts.isLoading}
                notched={deployedProductId !== ""}
              >
                {(deployedProducts.data ?? []).map((dp) => (
                  <MenuItem key={dp.id} value={dp.id}>
                    {dp.label}
                  </MenuItem>
                ))}
              </Select>
              {!deploymentId ? (
                <FormHelperText>Select a deployment first</FormHelperText>
              ) : deployedProducts.isLoading ? (
                <FormHelperText>Loading products…</FormHelperText>
              ) : (deployedProducts.data ?? []).length === 0 ? (
                <FormHelperText>No deployed products found for this deployment.</FormHelperText>
              ) : null}
            </FormControl>
          </Grid>

          <Grid size={{ xs: 12 }}>
            <TextField
              label="Subject"
              size="small"
              fullWidth
              required
              value={subject}
              onChange={(e) => {
                setSubjectEdited(true);
                setSubject(e.target.value.slice(0, 200));
              }}
              helperText={
                subject.length >= 160
                  ? `${subject.length}/200`
                  : "Auto-generated from deployment and product; edit if needed."
              }
            />
          </Grid>

          <Grid size={{ xs: 12 }}>
            <Typography
              id="sra-description-label"
              component="label"
              variant="caption"
              color="text.secondary"
              sx={{ display: "block", mb: 0.5 }}
            >
              Description
              <RequiredMark />
            </Typography>
            <Box role="group" aria-labelledby="sra-description-label">
              <Editor
                value={description}
                onChange={setDescription}
                placeholder="Describe the security report and what needs analysis…"
                minHeight={150}
                maxHeight="300px"
                toolbarVariant="full"
                disabled={submitting}
                onImageUpload={descriptionImages.onImageUpload}
                ariaRequired
              />
            </Box>
          </Grid>

          <Grid size={{ xs: 12 }}>
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ display: "block", mb: 0.5 }}
            >
              Attachments
              <RequiredMark />
            </Typography>
            <AttachmentsField
              attachments={attachments}
              onChange={setAttachments}
              onError={showError}
              required
              maxFiles={CREATE_FORM_MAX_ATTACHMENTS}
              disabled={submitting}
            />
            {/* The files going up before the report is created, with a Cancel. */}
            {reportDrafts.progress && (
              <EditorUploadProgress
                uploads={[
                  {
                    name: reportDrafts.progress.name,
                    percent: reportDrafts.progress.percent,
                    onCancel: reportDrafts.cancel,
                  },
                ]}
                waiting={reportDrafts.progress.waiting}
              />
            )}
          </Grid>
          <Grid size={{ xs: 12 }}>
            <CaseWatchListSection
              projectId={projectId}
              watchers={watchList.watchers}
              edits={watchList.edits}
              onEditsChange={watchList.setEdits}
              contacts={{
                isLoading: watchList.contacts.isLoading,
                isError: watchList.contacts.isError,
                refetch: () => void watchList.contacts.refetch(),
              }}
              noEligibleContacts={watchList.noEligibleContacts}
              disabled={submitting}
              noun="security report"
              includeSecurityContacts
            />
          </Grid>
        </Grid>

        <Box sx={{ display: "flex", justifyContent: "flex-end", gap: 1.5, mt: 2.5 }}>
          <Button variant="outlined" onClick={() => navigate(backTarget)}>
            Cancel
          </Button>
          <Button
            variant="contained"
            onClick={() => void handleSubmit()}
            disabled={!canSubmit}
          >
            {submitting ? "Creating…" : "Create security report"}
          </Button>
        </Box>
      </Card>
    </Box>
  );
}
