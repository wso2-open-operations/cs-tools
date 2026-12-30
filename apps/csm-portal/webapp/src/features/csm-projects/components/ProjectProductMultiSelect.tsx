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


import { useMemo, type JSX } from "react";
import ProjectFilterMultiSelect from "@features/csm-projects/components/ProjectFilterMultiSelect";
import { useProductOptions } from "@features/csm-projects/api/useProductVersionOptions";

interface ProjectProductMultiSelectProps {
  id: string;
  /** Selected product ids. */
  values: string[];
  onChange: (next: string[]) => void;
  /** The field's label; "Value(s)" inside the Advanced builder's row. */
  label?: string;
}

/** The projects list's Product value picker: pick one or more products, by name.
 *  Choosing products is what unlocks the Product version row. */
export default function ProjectProductMultiSelect({ id, values, onChange, label }: ProjectProductMultiSelectProps): JSX.Element {
  const { data, isLoading, isError, refetch } = useProductOptions(true);
  const options = useMemo(() => (data ?? []).map((p) => ({ id: p.id, label: p.name })), [data]);
  return (
    <ProjectFilterMultiSelect
      id={id}
      options={options}
      values={values}
      onChange={onChange}
      loading={isLoading}
      error={isError}
      onRetry={refetch}
      errorLabel="Products"
      label={label}
      placeholder="Pick a product…"
      noOptionsText="No products found"
    />
  );
}
