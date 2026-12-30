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

import { Box } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import MultiSelectField from "@components/MultiSelectField";
import ProjectProductMultiSelect from "@features/csm-projects/components/ProjectProductMultiSelect";
import ProjectProductVersionMultiSelect from "@features/csm-projects/components/ProjectProductVersionMultiSelect";
import { deploymentTypeLabel } from "@features/csm-projects/utils/deployments";
import {
  PROJECT_CLOSURE_STATES,
  PROJECT_DEPLOYMENT_TYPES,
  type ProjectFilters,
} from "@features/csm-projects/utils/projectFilters";

const CLOSURE_STATE_OPTIONS = PROJECT_CLOSURE_STATES.map((s) => ({ value: s, label: s }));
const DEPLOYMENT_TYPE_OPTIONS = PROJECT_DEPLOYMENT_TYPES.map((t) => ({ value: t, label: deploymentTypeLabel(t) }));

interface ProjectDefaultFiltersProps {
  filters: ProjectFilters;
  onChange: (next: ProjectFilters) => void;
}

/**
 * The projects list's always-visible filters: product, product version,
 * deployment type and project state. Product, version and deployment type
 * together match one deployment. The version picker offers the chosen
 * products' versions, so taking a product away takes its versions with it
 * (they are unknown here, so all go); adding one keeps them.
 */
export default function ProjectDefaultFilters({ filters, onChange }: ProjectDefaultFiltersProps): JSX.Element {
  const cell = { flex: "1 1 220px", minWidth: 0, maxWidth: 320 };
  return (
    <Box sx={{ display: "flex", flexWrap: "wrap", gap: 2, alignItems: "flex-start" }}>
      <Box sx={cell}>
        <ProjectProductMultiSelect
          id="projects-filter-product"
          label="Product"
          values={filters.productIds}
          onChange={(next) =>
            onChange({
              ...filters,
              productIds: next,
              productVersionIds: filters.productIds.some((id) => !next.includes(id)) ? [] : filters.productVersionIds,
            })
          }
        />
      </Box>
      <Box sx={cell}>
        <ProjectProductVersionMultiSelect
          id="projects-filter-product-version"
          label="Product version"
          productIds={filters.productIds}
          values={filters.productVersionIds}
          onChange={(next) => onChange({ ...filters, productVersionIds: next })}
        />
      </Box>
      <Box sx={cell}>
        <MultiSelectField
          id="projects-filter-deployment-type"
          label="Deployment type"
          values={filters.deploymentTypes}
          options={DEPLOYMENT_TYPE_OPTIONS}
          onChange={(next) => onChange({ ...filters, deploymentTypes: next })}
        />
      </Box>
      <Box sx={cell}>
        <MultiSelectField
          id="projects-filter-closure-state"
          label="Project state"
          values={filters.closureStates}
          options={CLOSURE_STATE_OPTIONS}
          onChange={(next) => onChange({ ...filters, closureStates: next })}
        />
      </Box>
    </Box>
  );
}
