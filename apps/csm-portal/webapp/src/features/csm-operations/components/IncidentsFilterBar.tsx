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
  Checkbox,
  DatePickers,
  Divider,
  FormControlLabel,
  Grid,
  IconButton,
  InputAdornment,
  Paper,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown, ChevronUp, ListFilter, Search, X } from "@wso2/oxygen-ui-icons-react";
import { useMemo, useState, type JSX } from "react";
import type { BeIncidentPriority } from "@api/backend/types";
import { useTeams } from "@features/csm-dashboard/api/useTeams";
import {
  countActiveIncidentFilters,
  incidentPriorityLabel,
  incidentStateLabel,
  INCIDENT_FILTER_CATEGORIES,
  INCIDENT_PRIORITIES,
  INCIDENT_STATES,
  type IncidentFilters,
} from "@features/csm-operations/utils/incidents";
import {
  readIncidentFiltersFromUrl,
  writeIncidentFiltersToUrl,
} from "@features/csm-operations/utils/incidentsFiltersUrl";
import IncidentProductMultiSelect from "@features/csm-operations/components/IncidentProductMultiSelect";
import SavedViewsMenu from "@features/csm-operations/components/SavedViewsMenu";
import MultiSelectField from "@components/MultiSelectField";
import OperationsAdvancedFilters from "@features/csm-operations/components/OperationsAdvancedFilters";
import {
  countAdvancedRows,
  dateAdvancedField,
  multiAdvancedField,
  yesAdvancedField,
  type OperationsAdvancedField,
} from "@features/csm-operations/utils/operationsAdvancedFields";
import OperationsAnyOfGroups, { type AnyOfFieldDef } from "@features/csm-operations/components/OperationsAnyOfGroups";
import { completeAnyOfGroups } from "@features/csm-operations/utils/operationsAnyOf";
import AsyncEntityMultiSelect from "@components/AsyncEntityMultiSelect";
import { useSearchItServices } from "@api/useSearchItServices";
import { useServiceNames } from "@api/useServiceNames";
import { useSearchIncidentExtraGroups } from "@api/useSearchGroups";
import AsyncAssignedUserIdMultiSelect from "@features/csm-cases/components/AsyncAssignedUserIdMultiSelect";

const { DatePicker, LocalizationProvider } = DatePickers;

/**
 * "YYYY-MM-DD" to a local-midnight Date (avoids the UTC-parse day-shift
 * `new Date(dateString)` can cause depending on the viewer's timezone) —
 * this is purely how the calendar widget itself displays the picked day; the
 * picked day is then interpreted as a UTC calendar date on the wire (see
 * the "(UTC)" field labels below and `incidentDateOnlyToUTCStart`/`-End`),
 * matching how the change-requests tab's date pickers already work.
 */
function parseDateOnly(value: string): Date | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!match) return null;
  const date = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  return Number.isNaN(date.getTime()) ? null : date;
}

/** Local-midnight Date back to "YYYY-MM-DD", matching IncidentFilters'
 * createdStartDate/createdEndDate wire format. */
function formatDateOnly(date: Date): string {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, "0");
  const d = String(date.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

/** Today's UTC calendar date, as a local-midnight Date (see `parseDateOnly`)
 * — the upper bound for both created-date fields, since incidents can't be
 * created in the future. */
function todayUTCDateOnly(): Date {
  const now = new Date();
  return new Date(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
}

interface IncidentsFilterBarProps {
  filters: IncidentFilters;
  onChange: (next: IncidentFilters) => void;
  onReset: () => void;
  isFiltersOpen: boolean;
  onFiltersToggle: () => void;
}

/**
 * The Service picker, with the selected services' names looked up by id so a
 * service restored from the URL or a saved view is shown by name, not id.
 */
function ServiceFilterMultiSelect(props: {
  id: string;
  label: string;
  placeholder: string;
  values: string[];
  onChange: (next: string[]) => void;
}): JSX.Element {
  const names = useServiceNames(props.values);
  const knownLabels = useMemo(() => Object.fromEntries(names), [names]);
  return (
    <AsyncEntityMultiSelect
      {...props}
      useSearch={useSearchItServices}
      getId={(svc) => svc.id}
      getLabel={(svc) => svc.name ?? svc.id}
      knownLabels={knownLabels}
      compactSelectedValues
    />
  );
}

/**
 * Search + filters bar for the Incidents tab: state, priority, category,
 * service, assignee, product, SRE team, SLA-violated, and the created and
 * updated date ranges (see `IncidentSearchPayload.filters` in openapi.yaml).
 * Category and the updated range are PostgreSQL-only on the backend. The
 * created-date bounds are inclusive and interpreted in
 * UTC by the backend, so both date fields are labelled "(UTC)" rather than
 * silently letting a viewer in another timezone assume their own — picking
 * "1 May" here means the UTC calendar day, not midnight in the viewer's
 * timezone.
 */
export default function IncidentsFilterBar({
  filters,
  onChange,
  onReset,
  isFiltersOpen,
  onFiltersToggle,
}: IncidentsFilterBarProps): JSX.Element {
  const activeCount = countActiveIncidentFilters(filters);
  const hasActive = activeCount > 0;

  // Recomputed every render (not memoized) — a `useMemo(..., [])` would
  // freeze this at the component's mount date and stop matching "today" for
  // any session left open across a UTC midnight.
  const today = todayUTCDateOnly();
  const createdEndDate = parseDateOnly(filters.createdEndDate);
  const createdStartDate = parseDateOnly(filters.createdStartDate);
  const fromMaxDate = createdEndDate && createdEndDate < today ? createdEndDate : today;

  const priorityOptions = useMemo(
    () =>
      INCIDENT_PRIORITIES.map((p) => ({
        value: p,
        label: incidentPriorityLabel(p),
      })),
    [],
  );

  // SRE Team: incidents are SRE-owned, so this is scoped to the `sre-abt`
  // team family and listed the way the cases list lists its CRE teams. It
  // matches the record's assignment group (the team's group id) (unlike the cases list's own "SRE Team" filter, which is
  // deliberately scoped to `cre-abt` per an explicit, later-flagged-as-
  // likely-mistaken product instruction — see `CasesFilterBar.tsx`'s
  // `sreTeamOptions`. This is a fresh field on a different resource, not a
  // copy of that decision).
  const { data: teams } = useTeams(true, "sre-abt");
  // The extra assignment groups an incident may carry (the security operations
  // group) are appended after the teams, deduped by id. A loading or failed
  // request just yields no extras: the team options never wait on it.
  const { data: extraGroups } = useSearchIncidentExtraGroups("", true);
  const sreTeamOptions = useMemo(() => {
    const options = (teams ?? [])
      .filter(
        (t): t is typeof t & { sreGroupId: string } =>
          Boolean(t.sreGroupId) && t.family === "sre-abt",
      )
      .map((t) => ({ value: t.sreGroupId, label: t.name }));
    const seen = new Set(options.map((o) => o.value));
    for (const g of extraGroups ?? []) {
      if (seen.has(g.id)) continue;
      seen.add(g.id);
      options.push({ value: g.id, label: g.name });
    }
    return options;
  }, [teams, extraGroups]);

  const stateOptions = useMemo(
    () => INCIDENT_STATES.map((st) => ({ value: st, label: incidentStateLabel(st) })),
    [],
  );
  const categoryOptions = useMemo(
    () =>
      INCIDENT_FILTER_CATEGORIES.map((c) => ({
        value: c,
        label: c
          .toLowerCase()
          .split("_")
          .map((w) => w.charAt(0).toUpperCase() + w.slice(1))
          .join(" "),
      })),
    [],
  );

  // Value pickers shared by the Advanced rows and the OR-group conditions, so
  // a field is chosen the same way wherever it appears.
  const pickers = useMemo(() => {
    type P = { id: string; values: string[]; onChange: (values: string[]) => void };
    return {
      state: ({ id, values, onChange: set }: P) => (
        <MultiSelectField id={id} label="Value(s)" values={values} options={stateOptions} onChange={set} />
      ),
      priority: ({ id, values, onChange: set }: P) => (
        <MultiSelectField id={id} label="Value(s)" values={values} options={priorityOptions} onChange={set} />
      ),
      category: ({ id, values, onChange: set }: P) => (
        <MultiSelectField id={id} label="Value(s)" values={values} options={categoryOptions} onChange={set} />
      ),
      service: ({ id, values, onChange: set }: P) => (
        <ServiceFilterMultiSelect
          id={id}
          label="Value(s)"
          placeholder="Search services…"
          values={values}
          onChange={set}
        />
      ),
      group: ({ id, values, onChange: set }: P) => (
        <MultiSelectField id={id} label="Value(s)" values={values} options={sreTeamOptions} onChange={set} />
      ),
      assignee: ({ id, values, onChange: set }: P) => (
        <AsyncAssignedUserIdMultiSelect id={id} values={values} onChange={set} />
      ),
    };
  }, [stateOptions, priorityOptions, categoryOptions, sreTeamOptions]);

  // Advanced offers every filter as a Field / Operator / Value row, as on the
  // service request list; each row reads and writes the same state the quick
  // grid does, so a filter set either way shows in both.
  const advancedFields = useMemo<OperationsAdvancedField<IncidentFilters>[]>(
    () => [
      multiAdvancedField<IncidentFilters>({ key: "state", label: "State", prop: "states", render: pickers.state }),
      multiAdvancedField<IncidentFilters>({ key: "priority", label: "Priority", prop: "priorities", render: pickers.priority }),
      multiAdvancedField<IncidentFilters>({ key: "category", label: "Category", prop: "categories", render: pickers.category }),
      multiAdvancedField<IncidentFilters>({ key: "service", label: "Service", prop: "serviceIds", render: pickers.service }),
      multiAdvancedField<IncidentFilters>({ key: "group", label: "SRE Team", prop: "sreTeamIds", render: pickers.group }),
      multiAdvancedField<IncidentFilters>({ key: "assignee", label: "Assignee", prop: "assigneeIds", render: pickers.assignee }),
      multiAdvancedField<IncidentFilters>({
        key: "product",
        label: "Product",
        prop: "products",
        render: ({ id, values, onChange: set }) => (
          <IncidentProductMultiSelect id={id} label="Value(s)" values={values} onChange={set} />
        ),
      }),
      yesAdvancedField<IncidentFilters>({
        key: "slaViolated",
        label: "SLA violated",
        prop: "slaViolated",
        render: ({ id, values, onChange: set }) => (
          <MultiSelectField
            id={id}
            label="Value"
            values={values}
            options={[{ value: "true", label: "Yes" }]}
            onChange={(next) => set(next.slice(-1))}
          />
        ),
      }),
      yesAdvancedField<IncidentFilters>({
        key: "smartOnly",
        label: "Smart incident",
        prop: "smartOnly",
        render: ({ id, values, onChange: set }) => (
          <MultiSelectField
            id={id}
            label="Value"
            values={values}
            options={[{ value: "true", label: "Yes" }]}
            onChange={(next) => set(next.slice(-1))}
          />
        ),
      }),
      dateAdvancedField<IncidentFilters>({ key: "created", label: "Created", from: "createdStartDate", to: "createdEndDate" }),
      dateAdvancedField<IncidentFilters>({ key: "updated", label: "Updated", from: "updatedStartDate", to: "updatedEndDate" }),
    ],
    [pickers],
  );
  // OR-group conditions: the fields the search accepts inside a group.
  const anyOfFields = useMemo<AnyOfFieldDef[]>(
    () => [
      { field: "state", label: "State", render: pickers.state },
      { field: "priority", label: "Priority", render: pickers.priority },
      { field: "category", label: "Category", render: pickers.category },
      { field: "businessServiceId", label: "Service", render: pickers.service },
      { field: "assignmentGroupId", label: "SRE Team", render: pickers.group },
      { field: "assignedUserId", label: "Assignee", render: pickers.assignee },
    ],
    [pickers],
  );
  const advancedCount =
    countAdvancedRows(advancedFields, filters) + completeAnyOfGroups(filters.anyOf).length;
  const [mode, setMode] = useState<"quick" | "advanced">("quick");

  const handlePriorityChange = (next: BeIncidentPriority[]): void => {
    onChange({ ...filters, priorities: next });
  };

  /**
   * `minDate`/`maxDate` only constrain the calendar popup — MUI's DatePicker
   * still fires `onChange` for an out-of-range value typed directly into the
   * field, so each handler re-checks the same bound here before accepting it,
   * rather than trusting the picker's UI-only validation.
   */
  const handleCreatedStartChange = (date: unknown): void => {
    if (!(date instanceof Date) || Number.isNaN(date.getTime())) {
      onChange({ ...filters, createdStartDate: "" });
      return;
    }
    if (date > fromMaxDate) return;
    onChange({ ...filters, createdStartDate: formatDateOnly(date) });
  };

  const handleCreatedEndChange = (date: unknown): void => {
    if (!(date instanceof Date) || Number.isNaN(date.getTime())) {
      onChange({ ...filters, createdEndDate: "" });
      return;
    }
    if (date > today) return;
    if (createdStartDate && date < createdStartDate) return;
    onChange({ ...filters, createdEndDate: formatDateOnly(date) });
  };

  return (
    <Paper sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
        <Box sx={{ position: "relative", flex: 1, minWidth: 240 }}>
          <TextField
            fullWidth
            size="small"
            placeholder="Search by number or subject…"
            value={filters.search}
            onChange={(e) => onChange({ ...filters, search: e.target.value })}
            slotProps={{
              input: {
                startAdornment: (
                  <InputAdornment position="start">
                    <Search size={16} />
                  </InputAdornment>
                ),
                endAdornment: filters.search ? (
                  <InputAdornment position="end">
                    <IconButton
                      size="small"
                      edge="end"
                      onClick={() => onChange({ ...filters, search: "" })}
                      aria-label="Clear search"
                    >
                      <X size={16} />
                    </IconButton>
                  </InputAdornment>
                ) : undefined,
              },
            }}
          />
        </Box>

        <SavedViewsMenu
          currentQs={writeIncidentFiltersToUrl(filters).toString()}
          canonicalizeQs={(qs) =>
            writeIncidentFiltersToUrl(readIncidentFiltersFromUrl(new URLSearchParams(qs))).toString()
          }
          activeCount={activeCount}
          hasSearch={filters.search.trim().length > 0}
          onApply={(qs) => onChange(readIncidentFiltersFromUrl(new URLSearchParams(qs)))}
          listKey="incidents"
        />

        <Button
          variant="outlined"
          size="small"
          color="primary"
          onClick={onFiltersToggle}
          startIcon={<ListFilter size={16} />}
          endIcon={isFiltersOpen ? <ChevronUp size={16} /> : <ChevronDown size={16} />}
        >
          {hasActive ? `Filters (${activeCount})` : "Filters"}
        </Button>
        {hasActive && (
          <Button
            variant="text"
            size="small"
            color="primary"
            onClick={onReset}
            startIcon={<X size={16} />}
          >
            Clear filters
          </Button>
        )}
      </Box>

      {isFiltersOpen && (
        <>
          <Divider />
          <Box role="group" aria-label="Filter mode" sx={{ display: "flex", alignSelf: "flex-start" }}>
            <Button
              size="small"
              variant={mode === "quick" ? "contained" : "outlined"}
              color={mode === "quick" ? "primary" : "inherit"}
              aria-pressed={mode === "quick"}
              onClick={() => setMode("quick")}
              sx={{ borderTopRightRadius: 0, borderBottomRightRadius: 0 }}
            >
              Quick filters
            </Button>
            <Button
              size="small"
              variant={mode === "advanced" ? "contained" : "outlined"}
              color={mode === "advanced" ? "primary" : "inherit"}
              aria-pressed={mode === "advanced"}
              onClick={() => setMode("advanced")}
              sx={{ borderTopLeftRadius: 0, borderBottomLeftRadius: 0, ml: "-1px" }}
            >
              {advancedCount > 0 ? `Advanced (${advancedCount})` : "Advanced"}
            </Button>
          </Box>
          {mode === "advanced" ? (
            <>
              <OperationsAdvancedFilters
                idPrefix="incident"
                fields={advancedFields}
                filters={filters}
                onChange={onChange}
              />
              <Divider />
              <OperationsAnyOfGroups
                idPrefix="incident"
                fields={anyOfFields}
                groups={filters.anyOf}
                onChange={(anyOf) => onChange({ ...filters, anyOf })}
              />
            </>
          ) : (
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, sm: 6, md: 4 }}>
              <MultiSelectField
                id="incident-filter-state"
                label="State"
                values={filters.states}
                options={stateOptions}
                onChange={(next) => onChange({ ...filters, states: next })}
              />
            </Grid>
            <Grid size={{ xs: 12, sm: 6, md: 4 }}>
              <MultiSelectField
                id="incident-filter-priority"
                label="Priority"
                values={filters.priorities}
                options={priorityOptions}
                onChange={handlePriorityChange}
              />
            </Grid>

            <Grid size={{ xs: 12, sm: 6, md: 4 }}>
              <ServiceFilterMultiSelect
                id="incident-filter-service"
                label="Service"
                placeholder="Search services…"
                values={filters.serviceIds}
                onChange={(next) => onChange({ ...filters, serviceIds: next })}
              />
            </Grid>

            <Grid size={{ xs: 12, sm: 6, md: 4 }}>
              <IncidentProductMultiSelect
                values={filters.products}
                onChange={(next) => onChange({ ...filters, products: next })}
              />
            </Grid>

            <Grid size={{ xs: 12, sm: 6, md: 4 }}>
              <MultiSelectField
                id="incident-filter-sre-team"
                label="SRE Team"
                values={filters.sreTeamIds}
                options={sreTeamOptions}
                onChange={(next) => onChange({ ...filters, sreTeamIds: next })}
              />
            </Grid>

            <Grid
              size={{ xs: 12, sm: 6, md: 4 }}
              sx={{ display: "flex", alignItems: "center", height: 40 }}
            >
              <FormControlLabel
                control={
                  <Checkbox
                    id="incident-filter-sla-violated"
                    size="small"
                    checked={filters.slaViolated}
                    onChange={(e) => onChange({ ...filters, slaViolated: e.target.checked })}
                  />
                }
                label="SLA violated"
              />
            </Grid>

            <Grid
              size={{ xs: 12, sm: 6, md: 4 }}
              sx={{ display: "flex", alignItems: "center", height: 40 }}
            >
              <FormControlLabel
                control={
                  <Checkbox
                    id="incident-filter-smart-only"
                    size="small"
                    checked={filters.smartOnly}
                    onChange={(e) => onChange({ ...filters, smartOnly: e.target.checked })}
                  />
                }
                label="Smart incidents only"
              />
            </Grid>

            <Grid size={{ xs: 12, sm: 6, md: 3 }}>
              <LocalizationProvider dateAdapter={AdapterDateFns}>
                <DatePicker
                  label="Created from (UTC)"
                  value={createdStartDate}
                  maxDate={fromMaxDate}
                  onChange={handleCreatedStartChange}
                  slotProps={{
                    textField: { size: "small", fullWidth: true },
                    field: { clearable: true },
                  }}
                />
              </LocalizationProvider>
            </Grid>

            <Grid size={{ xs: 12, sm: 6, md: 3 }}>
              <LocalizationProvider dateAdapter={AdapterDateFns}>
                <DatePicker
                  label="Created to (UTC)"
                  value={createdEndDate}
                  minDate={createdStartDate ?? undefined}
                  maxDate={today}
                  onChange={handleCreatedEndChange}
                  slotProps={{
                    textField: { size: "small", fullWidth: true },
                    field: { clearable: true },
                  }}
                />
              </LocalizationProvider>
            </Grid>
          </Grid>
          )}
          {activeCount > 0 && (
            <Box sx={{ display: "flex", justifyContent: "flex-end" }}>
              <Typography variant="caption" color="text.secondary">
                {activeCount} {activeCount === 1 ? "filter" : "filters"} active
              </Typography>
            </Box>
          )}
        </>
      )}
    </Paper>
  );
}
