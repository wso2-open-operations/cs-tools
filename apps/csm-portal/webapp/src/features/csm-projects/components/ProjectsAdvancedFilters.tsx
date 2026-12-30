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

import { Box, Chip } from "@wso2/oxygen-ui";
import { useMemo, type JSX } from "react";
import OperationsAdvancedFilters from "@features/csm-operations/components/OperationsAdvancedFilters";
import { projectAdvancedFields } from "@features/csm-projects/utils/projectAdvancedFields";
import { buildProjectFilterChips, type ProjectFilters } from "@features/csm-projects/utils/projectFilters";
import { useProductOptions, useProductVersionOptions } from "@features/csm-projects/api/useProductVersionOptions";
import { useUserNamesById } from "@features/csm-users/api/useUserNamesById";

interface ProjectsAdvancedFiltersProps {
  filters: ProjectFilters;
  onChange: (next: ProjectFilters) => void;
}

/** The projects list's Advanced filter panel: the shared Field / Operator /
 *  Value builder the change request and incident lists use. */
export default function ProjectsAdvancedFilters({
  filters,
  onChange,
}: ProjectsAdvancedFiltersProps): JSX.Element {
  // The version row offers the chosen products' versions, so the fields follow them.
  const productKey = filters.productIds.join(",");
  // eslint-disable-next-line react-hooks/exhaustive-deps -- productKey is the list's value
  const fields = useMemo(() => projectAdvancedFields(filters.productIds), [productKey]);
  return (
    <OperationsAdvancedFilters idPrefix="projects" fields={fields} filters={filters} onChange={onChange} />
  );
}

interface ProjectFilterChipsProps {
  filters: ProjectFilters;
  /** Whether the Advanced panel is open (and so already lists its filters). */
  panelOpen: boolean;
  onChange: (next: ProjectFilters) => void;
}

/** Active-filter chips under the filter bar, each removable on its own. */
export function ProjectFilterChips({
  filters,
  panelOpen,
  onChange,
}: ProjectFilterChipsProps): JSX.Element | null {
  // Only looked up while the chips are shown: with the panel open the owner
  // row's own picker names them.
  const ownerNames = useUserNamesById(panelOpen ? [] : filters.onboardingOwnerIds);
  // Product and version chips name what is chosen; read only while chips show them.
  const showsProducts = !panelOpen && filters.productIds.length > 0;
  const { data: products } = useProductOptions(showsProducts);
  const { data: versions } = useProductVersionOptions(showsProducts ? filters.productIds : []);
  const productName = new Map((products ?? []).map((p) => [p.id, p.name]));
  const versionLabel = new Map(versions.map((v) => [v.id, v.version]));
  const chips = buildProjectFilterChips(filters, !panelOpen, (id) => ownerNames.get(id), {
    product: (id) => productName.get(id),
    version: (id) => versionLabel.get(id),
  });
  if (chips.length === 0) return null;
  return (
    <Box sx={{ display: "flex", flexWrap: "wrap", gap: 1 }}>
      {chips.map((chip) => (
        <Chip key={chip.key} size="small" label={chip.label} onDelete={() => onChange(chip.onRemove(filters))} />
      ))}
    </Box>
  );
}
