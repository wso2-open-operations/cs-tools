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
  Divider,
  Grid,
  IconButton,
  InputAdornment,
  Paper,
  TextField,
} from "@wso2/oxygen-ui";
import { ChevronDown, ChevronUp, ListFilter, Search, X } from "@wso2/oxygen-ui-icons-react";
import { useMemo, type JSX } from "react";
import type { BeProblemState } from "@api/backend/types";
import { useTeams } from "@features/csm-dashboard/api/useTeams";
import {
  countActiveProblemFilters,
  PROBLEM_STATES,
  problemStateLabel,
  type ProblemFilters,
} from "@features/csm-operations/utils/problems";
import {
  readProblemFiltersFromUrl,
  writeProblemFiltersToUrl,
} from "@features/csm-operations/utils/problemsFiltersUrl";
import ServiceFilterMultiSelect from "@features/csm-operations/components/ServiceFilterMultiSelect";
import SavedViewsMenu from "@features/csm-operations/components/SavedViewsMenu";
import AsyncAssignedUserIdMultiSelect from "@features/csm-cases/components/AsyncAssignedUserIdMultiSelect";
import { INTERNAL_USER_ROLES } from "@features/csm-users/types/csmUsers";
import MultiSelectField from "@components/MultiSelectField";
import { useUrlSyncedText } from "@hooks/useUrlSyncedText";

interface ProblemsFilterBarProps {
  filters: ProblemFilters;
  onChange: (next: ProblemFilters) => void;
  onReset: () => void;
  isFiltersOpen: boolean;
  onFiltersToggle: () => void;
}

/**
 * Search + State + SRE Team + Assignee + Service filter bar for the Problem management tab. Kept
 * simple by design: the backend only accepts the fields in
 * `BeProblemFieldFilterField`, so check it before adding more filter fields.
 */
export default function ProblemsFilterBar({
  filters,
  onChange,
  onReset,
  isFiltersOpen,
  onFiltersToggle,
}: ProblemsFilterBarProps): JSX.Element {
  // The box keeps its own text: bound to the URL-backed filter it would jump
  // the cursor while editing mid-text (see useUrlSyncedText).
  const [searchText, changeSearchText] = useUrlSyncedText(filters.search, (search) =>
    onChange({ ...filters, search }),
  );

  const activeCount = countActiveProblemFilters(filters);
  const hasActive = activeCount > 0;

  const stateOptions = useMemo(
    () =>
      PROBLEM_STATES.map((s) => ({
        value: s,
        label: problemStateLabel(s),
      })),
    [],
  );

  const handleStateChange = (next: BeProblemState[]): void => {
    onChange({ ...filters, states: next });
  };

  // Problems are SRE-owned, so this control is scoped to the `sre-abt` team
  // family — see `IncidentsFilterBar`'s equivalent note on why this isn't
  // `cre-abt` (the cases list's own "SRE Team" control's family scoping).
  const { data: teams } = useTeams(true, "sre-abt");
  const sreTeamOptions = useMemo(
    () =>
      (teams ?? [])
        .filter(
          (t): t is typeof t & { sreGroupId: string } =>
            Boolean(t.sreGroupId) && t.family === "sre-abt",
        )
        .map((t) => ({ value: t.sreGroupId, label: t.name })),
    [teams],
  );

  return (
    <Paper sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
        <Box sx={{ position: "relative", flex: 1, minWidth: 240 }}>
          <TextField
            fullWidth
            size="small"
            placeholder="Search by number or subject…"
            value={searchText}
            onChange={(e) => changeSearchText(e.target.value)}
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
          currentQs={writeProblemFiltersToUrl(filters).toString()}
          canonicalizeQs={(qs) =>
            writeProblemFiltersToUrl(readProblemFiltersFromUrl(new URLSearchParams(qs))).toString()
          }
          activeCount={activeCount}
          hasSearch={filters.search.trim().length > 0}
          onApply={(qs) => onChange(readProblemFiltersFromUrl(new URLSearchParams(qs)))}
          listKey="problems"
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
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, sm: 6, md: 3 }}>
              <MultiSelectField
                id="problem-filter-state"
                label="State"
                values={filters.states}
                options={stateOptions}
                onChange={handleStateChange}
              />
            </Grid>
            <Grid size={{ xs: 12, sm: 6, md: 3 }}>
              <MultiSelectField
                id="problem-filter-sre-team"
                label="SRE Team"
                values={filters.sreTeamIds}
                options={sreTeamOptions}
                onChange={(next) => onChange({ ...filters, sreTeamIds: next })}
              />
            </Grid>
            <Grid size={{ xs: 12, sm: 6, md: 3 }}>
              {/* Id-valued picker (`assignedUserId` filters on the user id).
                  Scoped to active internal staff, so customer users never
                  appear as assignee choices. */}
              <AsyncAssignedUserIdMultiSelect
                id="problem-filter-assignee"
                label="Assignee"
                values={filters.assigneeIds}
                onChange={(next) => onChange({ ...filters, assigneeIds: next })}
                roleIds={INTERNAL_USER_ROLES}
                active
              />
            </Grid>
            <Grid size={{ xs: 12, sm: 6, md: 3 }}>
              <ServiceFilterMultiSelect
                id="problem-filter-service"
                label="Service"
                placeholder="Search services…"
                values={filters.serviceIds}
                onChange={(next) => onChange({ ...filters, serviceIds: next })}
              />
            </Grid>
          </Grid>
        </>
      )}
    </Paper>
  );
}
