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
  AdapterDateFns,
  Box,
  Button,
  Card,
  DatePickers,
  FormControl,
  InputLabel,
  MenuItem,
  Select,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import { useReducer, useRef, useState, type JSX } from "react";
import { useLocation, useNavigate } from "react-router";
import { BackendApiError } from "@api/backend/client";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useGetOutageMetadata, usePostOutage } from "@features/csm-operations/api/useOutages";
import { useSearchConfigurationItems } from "@api/useSearchConfigurationItems";
import { useSearchIncidentsForSelect } from "@features/csm-operations/api/useSearchIncidentsForSelect";
import { useGetIncident } from "@features/csm-operations/api/useGetIncident";
import AsyncEntitySelect from "@components/AsyncEntitySelect";
import OutagePublicationNotice from "@features/csm-operations/components/OutagePublicationNotice";
import OutageNotificationFields, {
  type OutageNotificationValues,
} from "@features/csm-operations/components/OutageNotificationFields";
import { outageTypeLabel } from "@features/csm-operations/utils/outages";
import { incidentStateLabel, isIncidentOver } from "@features/csm-operations/utils/incidents";
import { formatDateTimeLocal, parseDateTimeLocal, zonedInputToBackendUtc } from "@utils/dateTime";
import type { BeConfigurationItem, BeCreateOutagePayload, BeIncident, BeOutageType } from "@api/backend/types";

const UNSET = "";
const OUTAGE_TYPES: BeOutageType[] = ["outage", "degradation", "planned"];

function configurationItemLabel(c: BeConfigurationItem): string {
  return c.name || c.id;
}

function incidentSearchLabel(i: BeIncident): string {
  return [i.number, i.subject].filter(Boolean).join(" — ") || i.id || "";
}

const OPERATIONS_OUTAGES_PATH = "/operations?tab=outages";

/**
 * Create-outage form against `POST /outages` (ServiceNow data source only).
 * A range-entry form, not the ServiceNow Start/Stop button pair the SN form
 * itself uses: `end` is optional here (omit for an ongoing outage; close it
 * later with a PATCH from the detail page). Supports being opened bare
 * (`/operations/outages/new`) or anchored from an incident's own "Create
 * outage" action (`state: { from, incidentId, configurationItemId }`) —
 * both pre-fills are additive best-effort, not required to be perfect: the
 * engineer can still change either before submitting.
 */
export default function CreateOutagePage(): JSX.Element {
  const navigate = useNavigate();
  const { showError } = useErrorBanner();
  const postOutage = usePostOutage();
  const { data: metadata } = useGetOutageMetadata();

  const backState = useLocation().state as
    | { from?: string; incidentId?: string; configurationItemId?: string }
    | undefined;
  const backTarget = backState?.from ?? OPERATIONS_OUTAGES_PATH;

  const [type, setType] = useState<BeOutageType | typeof UNSET>(UNSET);
  const [begin, setBegin] = useState("");
  const [end, setEnd] = useState("");
  const [shortDescription, setShortDescription] = useState("");
  const [configurationItemId, setConfigurationItemId] = useState(
    backState?.configurationItemId ?? "",
  );
  const [incidentId, setIncidentId] = useState(backState?.incidentId ?? "");
  const [externalCommunication, setExternalCommunication] = useState("");
  const [internalCommunication, setInternalCommunication] = useState("");
  const [acknowledged, setAcknowledged] = useState(false);
  // Unticked by default, as on ServiceNow's form: an outage mails no one until
  // someone opts it in.
  const [notifications, setNotifications] = useState<OutageNotificationValues>({
    notifyInternalStakeholders: false,
    outageCommunication: false,
    impact: "",
    state: "",
  });
  const [touched, setTouched] = useState(false);
  // *** A HALF-TYPED BEGIN NEVER REACHES onChange. *** MUI X's field only
  // publishes once every section of a date is filled; until then it keeps the
  // typed sections to itself, so `begin` stays "" and would read as "start
  // now". beginIncomplete covers the case it DOES publish (an Invalid Date
  // when a complete value is partly edited); the hidden input behind the field
  // covers the other, since it is "" only while every section is empty.
  const [beginIncomplete, setBeginIncomplete] = useState(false);
  const beginInputRef = useRef<HTMLInputElement>(null);
  // Re-renders after a submit-time check fails, so the End helper text is
  // recomputed against the current time rather than the last render's.
  const [, rerender] = useReducer((n: number) => n + 1, 0);

  const beginDate = parseDateTimeLocal(begin);
  const endDate = parseDateTimeLocal(end);
  // A blank begin becomes "now" on submit, so an end already in the past
  // would land before it.
  const effectiveBegin = begin.trim() ? beginDate : new Date();
  const endBeforeBegin =
    !!effectiveBegin && !!endDate && endDate.getTime() < effectiveBegin.getTime();

  // An outage created from an incident that is already over must carry an end
  // time: backdating one for the record is fine, an open one is not (the
  // backend refuses it too).
  const linkedIncident = useGetIncident(incidentId || undefined).data;
  const endRequired = !!incidentId && isIncidentOver(linkedIncident?.state) && !endDate;

  const isTypeValid = type !== UNSET;
  // The picker shows wall-clock in the user's timezone; the contract is UTC.
  const beginUtc = zonedInputToBackendUtc(begin);

  // *** BEGIN IS NOT REQUIRED UP FRONT. *** The single action supplies "now"
  // when the field is empty, so demanding it before submit would block the
  // one-press flow this page exists for. A begin that HAS been typed still
  // has to be a real instant -- that is the Planned and backdated case, and
  // silently replacing a half-typed value with now would be worse than
  // refusing it.
  const hasTypedBegin = begin.trim().length > 0;
  const isBeginValid = !beginIncomplete && (!hasTypedBegin || (!!beginDate && !!beginUtc));
  const isShortDescriptionValid = shortDescription.trim().length > 0;
  const needsAcknowledgement = !!configurationItemId && !acknowledged;
  const canSubmit =
    isTypeValid &&
    isBeginValid &&
    isShortDescriptionValid &&
    !endBeforeBegin &&
    !endRequired &&
    !needsAcknowledgement &&
    !postOutage.isPending;

  // *** ONE ACTION: BEGIN THE OUTAGE. *** ServiceNow's form pairs "Begin
  // Outage" with Save; this page has no Save, because an outage being created
  // here is one that is starting. The button stamps now and submits in the
  // same press.
  //
  // It does NOT force "now" over a begin that was typed. Planned outages are
  // scheduled ahead and an outage is routinely noticed minutes after it
  // started; overwriting either would publish a start time that never
  // happened, and duration is published on the public status page.
  const handleSubmit = (): void => {
    if (!canSubmit) {
      setTouched(true);
      return;
    }

    // The field may hold sections the page has never seen; refuse rather than
    // replace them with now.
    if (!hasTypedBegin && (beginInputRef.current?.value ?? "").trim() !== "") {
      setBeginIncomplete(true);
      setTouched(true);
      return;
    }

    // canSubmit was computed at the last render. With Begin blank, "now" has
    // moved on since then, and an End that was still ahead of it may not be
    // any more -- so the begin this submit will send is checked again here,
    // at the same minute precision it is sent with.
    const nowLocal = formatDateTimeLocal(new Date());
    const submitBegin = hasTypedBegin ? beginDate : parseDateTimeLocal(nowLocal);
    if (submitBegin && endDate && endDate.getTime() < submitBegin.getTime()) {
      setTouched(true);
      rerender();
      return;
    }

    const resolvedBegin = beginUtc ?? zonedInputToBackendUtc(nowLocal);
    if (!resolvedBegin) {
      setTouched(true);
      return;
    }

    const payload: BeCreateOutagePayload = {
      type: type as BeOutageType,
      begin: resolvedBegin,
      shortDescription: shortDescription.trim(),
    };
    const endUtc = end ? zonedInputToBackendUtc(end) : null;
    if (endUtc) payload.end = endUtc;
    if (configurationItemId) payload.configurationItemId = configurationItemId;
    if (incidentId) payload.incidentId = incidentId;
    if (externalCommunication.trim()) payload.externalCommunication = externalCommunication.trim();
    if (internalCommunication.trim()) payload.internalCommunication = internalCommunication.trim();
    if (configurationItemId) payload.acknowledgePublicPublication = acknowledged;
    if (notifications.notifyInternalStakeholders) payload.notifyInternalStakeholders = true;
    if (notifications.outageCommunication) payload.outageCommunication = true;
    if (notifications.impact.trim()) payload.impact = notifications.impact.trim();
    if (notifications.state.trim()) payload.state = notifications.state.trim();

    postOutage.mutate(payload, {
      onSuccess: (created) =>
        navigate(`/operations/outages/${created.outage.id}`, {
          state: { from: backTarget },
        }),
      onError: (err) => {
        // 409 here is the publication-acknowledgement gate (or, less often,
        // a write-permission refusal) — the real backend message names the
        // cloud, worth surfacing verbatim rather than a generic fallback.
        const msg =
          err instanceof BackendApiError && err.status < 500 && err.message
            ? err.message
            : "Could not create the outage. Please try again.";
        showError(msg, err);
      },
    });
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
        New outage
      </Typography>

      <Card variant="outlined" sx={{ p: 3 }}>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
          <Typography variant="subtitle2">Outage details</Typography>

          <TextField
            label="Short description"
            value={shortDescription}
            onChange={(e) => setShortDescription(e.target.value)}
            onBlur={() => setTouched(true)}
            fullWidth
            required
            error={touched && !isShortDescriptionValid}
            helperText={
              touched && !isShortDescriptionValid
                ? "Required — this is what appears on the public status page if this outage publishes."
                : undefined
            }
            disabled={postOutage.isPending}
            placeholder="Short summary of the outage"
          />

          <Box sx={{ display: "flex", gap: 2, flexWrap: "wrap" }}>
            <FormControl
              fullWidth
              size="small"
              required
              disabled={postOutage.isPending}
              sx={{ flex: "1 1 220px" }}
              error={touched && !isTypeValid}
            >
              <InputLabel id="outage-type-label" shrink>
                Type
              </InputLabel>
              <Select
                labelId="outage-type-label"
                label="Type"
                value={type}
                displayEmpty
                onChange={(e) => setType(e.target.value as BeOutageType)}
              >
                <MenuItem value={UNSET}>
                  <Typography component="span" color="text.secondary">
                    -- Select --
                  </Typography>
                </MenuItem>
                {(metadata?.types.map((t) => t.value as BeOutageType) ?? OUTAGE_TYPES).map((t) => (
                  <MenuItem key={t} value={t}>
                    {outageTypeLabel(t)}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
          </Box>

          <DatePickers.LocalizationProvider dateAdapter={AdapterDateFns}>
            <Box sx={{ display: "flex", gap: 2, flexWrap: "wrap" }}>
              <Box sx={{ flex: "1 1 220px" }}>
                <DatePickers.DateTimePicker
                  label="Begin (optional)"
                  value={beginDate}
                  inputRef={beginInputRef}
                  onChange={(next) => {
                    const complete = next instanceof Date && !Number.isNaN(next.getTime());
                    setBegin(complete ? formatDateTimeLocal(next) : "");
                    // null is a cleared field (start now); anything else that is
                    // not a complete date is a partial edit.
                    setBeginIncomplete(!complete && next !== null);
                  }}
                  slotProps={{
                    textField: {
                      size: "small",
                      fullWidth: true,
                      error: touched && !isBeginValid,
                      helperText:
                        touched && !isBeginValid
                          ? "Finish the date and time, or clear it to start now."
                          : "Leave blank to start now. Set it for a planned outage, or one that began earlier.",
                    },
                  }}
                />
              </Box>
              <Box sx={{ flex: "1 1 220px" }}>
                <DatePickers.DateTimePicker
                  label={endRequired ? "End" : "End (leave blank if ongoing)"}
                  value={endDate}
                  onChange={(next) =>
                    setEnd(
                      next instanceof Date && !Number.isNaN(next.getTime())
                        ? formatDateTimeLocal(next)
                        : "",
                    )
                  }
                  slotProps={{
                    textField: {
                      size: "small",
                      fullWidth: true,
                      required: endRequired,
                      error: endBeforeBegin,
                      helperText: endBeforeBegin
                        ? begin.trim()
                          ? "End must be after begin."
                          : "End must be after now, since begin is blank."
                        : endRequired
                          ? `${linkedIncident?.number ?? "The incident"} is ${incidentStateLabel(linkedIncident?.state ?? "RESOLVED")}, so this outage needs an end time.`
                          : undefined,
                    },
                  }}
                />
              </Box>
            </Box>
          </DatePickers.LocalizationProvider>

          <OutageNotificationFields
            value={notifications}
            onChange={setNotifications}
            disabled={postOutage.isPending}
          />

          <Typography variant="caption" color="text.secondary">
            Linking
          </Typography>
          <Box sx={{ display: "flex", gap: 2, flexWrap: "wrap" }}>
            <Box sx={{ flex: "1 1 260px" }}>
              <AsyncEntitySelect<BeConfigurationItem>
                id="outage-configuration-item"
                label="Configuration item"
                placeholder="Search configuration items…"
                value={configurationItemId}
                onChange={(next) => {
                  setConfigurationItemId(next);
                  if (!next) setAcknowledged(false);
                }}
                disabled={postOutage.isPending}
                useSearch={useSearchConfigurationItems}
                getId={(c) => c.id}
                getLabel={configurationItemLabel}
                helperText="Must be a Service offering — this is the field that decides whether the outage is publicly visible."
              />
            </Box>
            <Box sx={{ flex: "1 1 260px" }}>
              <AsyncEntitySelect<BeIncident>
                id="outage-incident"
                label="Related incident"
                placeholder="Search incidents…"
                value={incidentId}
                onChange={setIncidentId}
                disabled={postOutage.isPending}
                useSearch={useSearchIncidentsForSelect}
                getId={(i) => i.id!}
                getLabel={incidentSearchLabel}
              />
            </Box>
          </Box>

          <OutagePublicationNotice
            hasConfigurationItem={!!configurationItemId}
            monitoredClouds={metadata?.statusPageClouds}
            acknowledged={acknowledged}
            onAcknowledgedChange={setAcknowledged}
            disabled={postOutage.isPending}
          />

          <Typography variant="caption" color="text.secondary">
            Communications (optional — seeds the journal; more can be added after creation)
          </Typography>
          <TextField
            label="External communication"
            value={externalCommunication}
            onChange={(e) => setExternalCommunication(e.target.value)}
            fullWidth
            multiline
            minRows={2}
            disabled={postOutage.isPending}
            helperText="Visible on the public status page if this outage publishes."
          />
          <TextField
            label="Internal communication"
            value={internalCommunication}
            onChange={(e) => setInternalCommunication(e.target.value)}
            fullWidth
            multiline
            minRows={2}
            disabled={postOutage.isPending}
          />
        </Box>

        <Box sx={{ display: "flex", justifyContent: "flex-end", gap: 1.5, mt: 2.5 }}>
          <Button variant="outlined" onClick={() => navigate(backTarget)}>
            Cancel
          </Button>
          <Button
            variant="contained"
            onClick={handleSubmit}
            disabled={!canSubmit}
            loading={postOutage.isPending}
          >
            Begin outage
          </Button>
        </Box>
      </Card>
    </Box>
  );
}
